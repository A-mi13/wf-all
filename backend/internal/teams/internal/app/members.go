package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Сигнальные ошибки состава; корень переводит их в коды спеки §6.4.
var (
	ErrCaptainCannotLeave = errors.New("teams: капитан не выходит из команды")
	ErrShirtNumberTaken   = errors.New("teams: номер занят в составе")
	ErrNotMember          = errors.New("teams: игрок не активный член команды")
)

// keyShirt — уникальный номер среди активных (0004): нарушение — 409 shirt_number_taken.
const keyShirt = "team_members_shirt_key"

// Поля тел состава (TeamMemberUpdate, TeamMemberRemove).
const (
	fieldPosition    = "position"
	fieldShirtNumber = "shirt_number"
	fieldReasonCode  = "reason_code"
)

// positions — PlayerPosition (enum player_position); removeReasons — TeamRemoveReason (R13).
var (
	positions     = []string{"GK", "DEF", "MID", "FWD", "ANY"}
	removeReasons = []string{"inactive", "conduct", "roster_change", "other"}
)

// MemberUpdate — тело updateTeamMember (R4): оба поля, nil — снять.
type MemberUpdate struct {
	Position    *string
	ShirtNumber *int
}

// UpdateMember — позиция и номер члена (спека §3.7, Р12, R4). До транзакции: команда есть и её город виден (иначе
// ErrNotFound, как у карточки). Одна db.InTx: замок команды → капитан или вице (иначе
// ErrForbiddenRole) → не archived (иначе ErrTeamNotActive; пауза — можно, Р60) → цель — активный не скрытый член
// (иначе ErrNotFound) → номер 1–99 и позиция из PlayerPosition (иначе 422) → запись (23505 номера —
// ErrShirtNumberTaken). Ответ — строка цели глазами капитана или вице. Версию команды не меняет (R4).
func (a *App) UpdateMember(ctx context.Context, actorID, teamID, userID uuid.UUID, in MemberUpdate) (MemberView, error) {
	if in.ShirtNumber != nil && (*in.ShirtNumber < domain.ShirtMin || *in.ShirtNumber > domain.ShirtMax) {
		return MemberView{}, &domain.FieldError{Field: fieldShirtNumber, Rule: domain.RuleRange}
	}
	if in.Position != nil && !slices.Contains(positions, *in.Position) {
		return MemberView{}, &domain.FieldError{Field: fieldPosition, Rule: domain.RuleEnum}
	}
	if err := a.visibleTeam(ctx, teamID); err != nil {
		return MemberView{}, err
	}
	var out MemberView
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) && !isVice(st, actorID) {
			return ErrForbiddenRole
		}
		if st.Status == domain.StatusArchived {
			return ErrTeamNotActive
		}
		if err := visibleMember(ctx, q, teamID, userID); err != nil {
			return err
		}
		var shirt *int16
		if in.ShirtNumber != nil {
			n := smallint(*in.ShirtNumber)
			shirt = &n
		}
		if _, err := q.UpdateMemberFields(ctx, teamsdb.UpdateMemberFieldsParams{Position: in.Position, ShirtNumber: shirt,
			Now: a.d.Clock.Now(), TeamID: teamID, UserID: userID}); err != nil {
			if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" &&
				pgErr.ConstraintName == keyShirt {
				return ErrShirtNumberTaken
			}
			return fmt.Errorf("teams: позиция и номер: %w", err)
		}
		out, err = a.leadViewOf(ctx, q, teamID, actorID, userID)
		return err
	})
	if err != nil {
		return MemberView{}, err
	}
	return out, nil
}

// leadViewOf — строка члена userID глазами капитана или вице actorID (капитан — с organizer, как в карточке).
func (a *App) leadViewOf(ctx context.Context, q *teamsdb.Queries, teamID, actorID, userID uuid.UUID) (MemberView, error) {
	row, err := readTeam(ctx, q, teamID, actorID)
	if err != nil {
		return MemberView{}, err
	}
	if userID == row.CaptainID {
		return a.captainView(row, actorID, viewerRole(row, actorID)), nil
	}
	rows, err := q.RosterMembers(ctx, teamsdb.RosterMembersParams{TeamID: teamID, CaptainID: row.CaptainID})
	if err != nil {
		return MemberView{}, fmt.Errorf("teams: состав: %w", err)
	}
	for _, r := range rows {
		if r.UserID == userID {
			return memberView(r, row.ViceCaptainID, true), nil
		}
	}
	return MemberView{}, ErrNotFound
}

// visibleMember — цель — активный член не в периоде удаления (скрытого не видно никому, R21); иначе ErrNotFound.
func visibleMember(ctx context.Context, q *teamsdb.Queries, teamID, userID uuid.UUID) error {
	hidden, err := q.ActiveMember(ctx, teamsdb.ActiveMemberParams{TeamID: teamID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && hidden {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("teams: членство: %w", err)
	}
	return nil
}

// RemoveMember — удаление члена (спека §3.7, Р5, Р30). До транзакции: команда есть и её город виден. Одна db.InTx: замок команды → капитан или вице (иначе
// ErrForbiddenRole) → не archived → себя нельзя никому, капитана — вице (ErrForbiddenRole) → код причины из
// TeamRemoveReason (иначе 422 body.reason_code enum) → цель — активный не скрытый член (иначе ErrNotFound: повтор
// удаления — тоже) → removed (removed_by, leave_reason removed) → удалённый был вице — вице снят (version + 1,
// teams.vice_changed) → teams.member_left {removed, код}.
func (a *App) RemoveMember(ctx context.Context, actorID, teamID, userID uuid.UUID, reasonCode string) error {
	if err := a.visibleTeam(ctx, teamID); err != nil {
		return err
	}
	return db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) && !isVice(st, actorID) {
			return ErrForbiddenRole
		}
		if st.Status == domain.StatusArchived {
			return ErrTeamNotActive
		}
		if userID == actorID || isCaptain(st, userID) {
			return ErrForbiddenRole
		}
		if !slices.Contains(removeReasons, reasonCode) {
			return &domain.FieldError{Field: fieldReasonCode, Rule: domain.RuleEnum}
		}
		if err := visibleMember(ctx, q, teamID, userID); err != nil {
			return err
		}
		now := a.d.Clock.Now()
		if err := q.RemoveMembership(ctx, teamsdb.RemoveMembershipParams{RemovedBy: actorID, Now: now, TeamID: teamID,
			UserID: userID}); err != nil {
			return fmt.Errorf("teams: удаление из состава: %w", err)
		}
		return a.afterLeave(ctx, tx, q, teamID, st, userID, MemberStatusRemoved, reasonCode)
	})
}

// Leave — выход из команды (спека §3.7, Р30). До транзакции: команда есть и её город виден (иначе ErrNotMember).
// Одна db.InTx: замок команды → капитан неархивной команды —
// ErrCaptainCannotLeave → не активный член — ErrNotMember (404) → left (self) → вице — снят (version + 1,
// teams.vice_changed) → teams.member_left {left, self}. Выйти можно и из команды на паузе.
func (a *App) Leave(ctx context.Context, userID, teamID uuid.UUID) error {
	if err := a.visibleTeam(ctx, teamID); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrNotMember
		}
		return err
	}
	return db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if errors.Is(err, ErrNotFound) {
			return ErrNotMember
		}
		if err != nil {
			return err
		}
		if isCaptain(st, userID) && st.Status != domain.StatusArchived {
			return ErrCaptainCannotLeave
		}
		if _, err := q.ActiveMember(ctx, teamsdb.ActiveMemberParams{TeamID: teamID, UserID: userID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotMember
			}
			return fmt.Errorf("teams: членство: %w", err)
		}
		if err := q.LeaveMembership(ctx, teamsdb.LeaveMembershipParams{Now: a.d.Clock.Now(), TeamID: teamID,
			UserID: userID}); err != nil {
			return fmt.Errorf("teams: выход из команды: %w", err)
		}
		return a.afterLeave(ctx, tx, q, teamID, st, userID, MemberStatusLeft, LeaveSelf)
	})
}

// afterLeave — ушедший был вице — вице снят (version + 1, teams.vice_changed); затем teams.member_left с версией
// команды после изменений; передачи к нему закрыты, его запрос «пропал» отозван (closeCaptaincyFor, R12 плана 2);
// команда на паузе без капитана (captain_deleted, captain_banned) — пересчёт статуса сразу:
// ушёл последний член — авто-архив в этой же транзакции, не ждать сверки (R13 плана 2, отказ 3 ревью плана).
func (a *App) afterLeave(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, teamID uuid.UUID, st teamsdb.TeamStateRow,
	userID uuid.UUID, status, reason string,
) error {
	now := a.d.Clock.Now()
	ref := TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}
	if isVice(st, userID) {
		v, err := setVice(ctx, q, ref, st.ViceCaptainID, nil, now)
		if err != nil {
			return err
		}
		ref.Version = v
	}
	if _, err := events.Publish(ctx, MemberLeft(ref, userID, status, reason)); err != nil {
		return err
	}
	// R12 плана 2: передачи к ушедшему — cancelled, его запрос «пропал» — withdrawn/left_team
	if err := closeCaptaincyFor(ctx, tx, q, teamID, userID, now, ClaimCloseLeftTeam); err != nil {
		return err
	}
	if st.Status != domain.StatusPaused || st.PauseReason == nil ||
		*st.PauseReason != domain.PauseCaptainDeleted && *st.PauseReason != domain.PauseCaptainBanned {
		return nil
	}
	cur, err := q.TeamState(ctx, teamID)
	if err != nil {
		return fmt.Errorf("teams: команда: %w", err)
	}
	_, err = recomputeLocked(ctx, tx, q, cur, now)
	return err
}
