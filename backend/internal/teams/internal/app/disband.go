package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/freetext"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// fieldConfirmName — поле подтверждения роспуска (TeamDisband.confirm_name, R19).
const fieldConfirmName = "confirm_name"

// Disband — роспуск капитаном (спека §3.13, Р32, R19). До транзакции: город команды и geo.City (карточка ответа; не
// виден — ErrNotFound). В одной db.InTx, замки по §3.16: команда → только капитан → не archived (повтор —
// ErrTeamNotActive) → версия → confirm_name совпадает с названием (NFC-формы после CleanNFC; иначе 422 mismatch) →
// archived (disbanded), version + 1 → активные члены → left (team_disbanded) → открытые обращения закрываются
// (cancelled team_disbanded; просроченные — expired, R3) → живая ссылка гаснет → teams.disbanded и teams.member_left на
// каждого ушедшего. Название и место капитана в городе освобождаются (индексы — по неархивным), slug остаётся.
func (a *App) Disband(ctx context.Context, actorID, teamID uuid.UUID, version int64, confirmName,
	locale string,
) (Team, error) {
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("teams: город команды: %w", err)
	}
	_, city, err := a.cityOrNotFound(ctx, cityID, locale)
	if err != nil {
		return Team{}, err
	}
	now := a.d.Clock.Now()
	var row teamsdb.ReadTeamsRow
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) {
			return ErrForbiddenRole
		}
		if st.Status == domain.StatusArchived {
			return ErrTeamNotActive
		}
		if st.Version != version {
			return ErrVersionConflict
		}
		if freetext.CleanNFC(confirmName) != freetext.CleanNFC(st.Name) {
			return &domain.FieldError{Field: fieldConfirmName, Rule: domain.RuleMismatch}
		}
		if _, err := archiveLocked(ctx, tx, q, teamID, cityID, now, ArchiveDisbanded, LeaveTeamDisbanded); err != nil {
			return err
		}
		row, err = readTeam(ctx, q, teamID, actorID)
		return err
	})
	if err != nil {
		return Team{}, err
	}
	return a.assemble(row, city, actorID), nil
}

// archiveLocked — общая часть роспуска капитаном и архива модератором (§3.13, П9) под уже взятым замком команды и после
// проверок сценария: archived с причиной archiveReason, version + 1 → активные члены → left (leaveReason) → открытые
// обращения закрываются (cancelled с leaveReason; просроченные — expired, R3) → живая ссылка гаснет → teams.disbanded
// {archive_reason} и teams.member_left на каждого ушедшего (по id) → открытые передачи cancelled (пометка заявки снята),
// запросы «пропал» withdrawn (R12 плана 2). Замки — §3.16: teams → team_members → обращения.
// Возвращает новую версию команды.
func archiveLocked(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, teamID, cityID uuid.UUID, now time.Time,
	archiveReason, leaveReason string,
) (int64, error) {
	v, err := q.ArchiveTeam(ctx, teamsdb.ArchiveTeamParams{Now: now, Reason: archiveReason, ID: teamID})
	if err != nil {
		return 0, fmt.Errorf("teams: роспуск: %w", err)
	}
	left, err := q.LeaveAllActive(ctx, teamsdb.LeaveAllActiveParams{Now: now, Reason: leaveReason, TeamID: teamID})
	if err != nil {
		return 0, fmt.Errorf("teams: состав при роспуске: %w", err)
	}
	if err := q.CloseOpenRequests(ctx, teamsdb.CloseOpenRequestsParams{Now: now, Reason: leaveReason,
		TeamID: teamID}); err != nil {
		return 0, fmt.Errorf("teams: обращения при роспуске: %w", err)
	}
	if err := q.RevokeLink(ctx, teamsdb.RevokeLinkParams{Now: now, TeamID: teamID}); err != nil {
		return 0, fmt.Errorf("teams: ссылка при роспуске: %w", err)
	}
	ref := TeamRef{ID: teamID, CityID: cityID, Version: v}
	if _, err := events.Publish(ctx, Disbanded(ref, archiveReason)); err != nil {
		return 0, err
	}
	slices.SortFunc(left, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
	for _, uid := range left {
		if _, err := events.Publish(ctx, MemberLeft(ref, uid, MemberStatusLeft, leaveReason)); err != nil {
			return 0, err
		}
	}
	// передачи и запросы капитанства (R12): все открытые закрываются; запрос — team_archived (авто-архив — team_abandoned)
	claimReason := ClaimCloseTeamArchived
	if leaveReason == LeaveTeamAbandoned {
		claimReason = ClaimCloseTeamAbandoned
	}
	if err := closeAllCaptaincy(ctx, tx, q, ref, now, claimReason); err != nil {
		return 0, err
	}
	return v, nil
}
