package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// fieldUserID, ruleConflict — капитан не может быть вице (контракт setTeamViceCaptain: body.user_id, правило conflict).
const (
	fieldUserID  = "user_id"
	ruleConflict = "conflict"
)

// SetVice — назначить, сменить или снять вице (спека §3.9, П4, Р30, П6). До транзакции: город команды и geo.City
// (карточка ответа; не виден — ErrNotFound). В одной db.InTx: замок команды → только капитан → не archived → версия →
// кандидат: капитан — 422 body.user_id conflict; не активный (или скрытый, Р48) член — ErrNotFound (контракт); пороги
// возраста не проверяются (П6) → vice_captain_id, version + 1 → teams.vice_changed {from, to}. nil снимает; тот же вице
// (или снять, когда вице нет) — без записи и события.
func (a *App) SetVice(ctx context.Context, actorID, teamID uuid.UUID, viceID *uuid.UUID, version int64,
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
		if viceID != nil {
			if *viceID == st.CaptainID {
				return &domain.FieldError{Field: fieldUserID, Rule: ruleConflict}
			}
			ok, err := q.IsActiveVisibleMember(ctx, teamsdb.IsActiveVisibleMemberParams{TeamID: teamID, UserID: *viceID})
			if err != nil {
				return fmt.Errorf("teams: кандидат в вице: %w", err)
			}
			if !ok {
				return ErrNotFound
			}
		}
		if !sameID(st.ViceCaptainID, viceID) {
			if _, err := setVice(ctx, q, TeamRef{ID: teamID, CityID: cityID}, st.ViceCaptainID, viceID,
				a.d.Clock.Now()); err != nil {
				return err
			}
		}
		row, err = readTeam(ctx, q, teamID, actorID)
		return err
	})
	if err != nil {
		return Team{}, err
	}
	return a.assemble(row, city, actorID), nil
}

// setVice — запись вице (version + 1) и teams.vice_changed {from, to} в транзакции сценария (вызывающий уже держит
// замок команды): назначение, снятие при уходе или удалении вице (Task 6). Возвращает новую версию команды.
func setVice(ctx context.Context, q *teamsdb.Queries, r TeamRef, from, to *uuid.UUID, now time.Time) (int64, error) {
	v, err := q.SetVice(ctx, teamsdb.SetViceParams{ViceID: to, Now: now, ID: r.ID})
	if err != nil {
		return 0, fmt.Errorf("teams: вице: %w", err)
	}
	r.Version = v
	if _, err := events.Publish(ctx, ViceChanged(r, from, to)); err != nil {
		return 0, err
	}
	return v, nil
}

func sameID(a, b *uuid.UUID) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
