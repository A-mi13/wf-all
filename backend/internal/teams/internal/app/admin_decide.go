package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/audit"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Решения модератора о команде (спека §7.2, П9, Р8, Р38; план teams 1, Task 10, R16, R17, R23). Каждое — одна db.InTx
// (ручка под Idempotency-Key): замок команды первым (LockTeam, затем TeamState — §3.16) → право moderate в её городе
// (не Allow — тот же ErrNotFound, что несуществующая) → U5 (R17; версия учётки ≠ снимку сессии — ErrForbidden) →
// версия (у архива сперва «уже archived» — 200 без записи, решение контроллера по контракту) → действие, событие и
// аудит в той же транзакции. Статус archived очистке и переименованию не мешает (контракт: карточку распущенной видят
// все). Ответ — карточка сотрудника отдельным чтением после коммита. Тексты (название, описание) — ни в аудит, ни в
// события (Р38).

// Действия журнала (audit_log.action), тип объекта и ключи before/after (коды и нетекстовые значения).
const (
	ActionDescriptionCleared = "teams.description_cleared"
	ActionForceRenamed       = "teams.force_renamed"
	ActionArchived           = "teams.archived"
	objectTeam               = "team"
	auditKeyReasonCode       = "reason_code" // справочный код (audit.Mask не маскирует)
	auditKeyVersion          = "version"
	auditKeyStatus           = "status"
	auditKeyFields           = "fields"
	fieldDescription         = "description"
)

// rereadTimeout — срок чтения ответа после коммита решения (moderate, decideClaim). Читается на ctx без отмены: обрыв
// клиента или срок запроса сразу после коммита иначе дали бы 500 при выполненном решении, а повтор тем же ключом —
// replay_unavailable.
const rereadTimeout = 5 * time.Second

// moderate — каркас решения: право moderate (нет вовсе — ErrForbidden), одна db.InTx с замком команды, правом в
// городе и U5, затем fn; после коммита — карточка сотрудника (rereadTimeout).
func (a *Admin) moderate(ctx context.Context, st *auth.Staff, teamID uuid.UUID,
	fn func(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, ts teamsdb.TeamStateRow) error,
) (AdminTeam, error) {
	if err := staffFor(st, PermModerate); err != nil {
		return AdminTeam{}, err
	}
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		ts, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if st.Decide(PermModerate, ts.CityID) != auth.Allow {
			return ErrNotFound
		}
		if err := a.checkSelf(ctx, tx, q, st, teamID); err != nil {
			return err
		}
		return fn(ctx, tx, q, ts)
	})
	if err != nil {
		return AdminTeam{}, uniqueToCode(err)
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rereadTimeout)
	defer cancel()
	return a.Team(rctx, st, teamID)
}

// checkSelf — U5 (R17): связь «сотрудник → учётка игрока», перечитанная портом под замком учётки в транзакции решения
// (после замка команды: порядок «teams → staff_accounts»); связанная учётка — активный член команды (скрытый тоже) —
// ErrSelfAction; версия учётки ≠ снимку сессии (роль, города, выключение, связь после загрузки сессии) — ErrForbidden.
func (a *Admin) checkSelf(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st *auth.Staff, teamID uuid.UUID) error {
	linked, version, err := a.links.LinkedUser(ctx, tx, st.StaffID)
	if err != nil {
		return fmt.Errorf("teams: связь сотрудника: %w", err)
	}
	if linked != uuid.Nil {
		_, err := q.ActiveMember(ctx, teamsdb.ActiveMemberParams{TeamID: teamID, UserID: linked})
		if err == nil {
			return ErrSelfAction
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("teams: членство связанной учётки: %w", err)
		}
	}
	if version != st.Version {
		return ErrForbidden
	}
	return nil
}

// entry — запись журнала сотрудника: scope_city_id — город команды (журнал модератора своих городов).
func entry(ctx context.Context, st *auth.Staff, action string, teamID, cityID uuid.UUID, before, after map[string]any,
) audit.Entry {
	m := approvals.MetaFrom(ctx)
	return audit.Entry{ActorStaffID: st.StaffID, ActorRole: st.Role, ActorLabel: st.Label, Action: action,
		ObjectType: objectTeam, ObjectID: teamID, ScopeCityID: cityID, Before: before, After: after, IP: m.IP,
		UserAgent: m.UserAgent}
}

// ClearDescription — clearTeamDescription (Р8): description = NULL, version + 1, teams.updated {fields: [description],
// source: moderator}, аудит teams.description_cleared {reason_code, version}; описания уже нет — 200 без записи.
func (a *Admin) ClearDescription(ctx context.Context, st *auth.Staff, teamID uuid.UUID, reasonCode string,
	version int64,
) (AdminTeam, error) {
	return a.moderate(ctx, st, teamID, func(ctx context.Context, _ pgx.Tx, q *teamsdb.Queries,
		ts teamsdb.TeamStateRow,
	) error {
		if ts.Version != version {
			return ErrVersionConflict
		}
		if ts.Description == nil {
			return nil
		}
		v, err := q.ClearDescription(ctx, teamsdb.ClearDescriptionParams{Now: a.d.Clock.Now(), ID: teamID})
		if err != nil {
			return fmt.Errorf("teams: очистка описания: %w", err)
		}
		ref := TeamRef{ID: teamID, CityID: ts.CityID, Version: v}
		if _, err := events.Publish(ctx, Updated(ref, []string{fieldDescription}, SourceModerator)); err != nil {
			return err
		}
		return audit.Write(ctx, entry(ctx, st, ActionDescriptionCleared, teamID, ts.CityID,
			map[string]any{auditKeyVersion: ts.Version},
			map[string]any{auditKeyReasonCode: reasonCode, auditKeyVersion: v, auditKeyFields: []string{fieldDescription}}))
	})
}

// ForceRename — forceRenameTeam (Р8, R16): CleanName (правило — 422 body.name), classifyName: то же название — 200
// без записи; исправление написания (тот же ключ) — name, display_name, version + 1, renamed_at и slug прежние; иначе
// новый slug тем же claimSlug, что Rename (строка истории раньше teams.slug), name, display_name, renamed_at = сейчас
// (капитан не вернёт название сразу), version + 1; лимит 90 дней не проверяется; занято в городе — 23505 →
// ErrNameTaken. teams.renamed {source: moderator}, аудит teams.force_renamed {reason_code, version} без названий —
// у переименования и исправления одинаково. Город (slug и название на языке страны) — до транзакции, как у Rename.
func (a *Admin) ForceRename(ctx context.Context, st *auth.Staff, teamID uuid.UUID, name, reasonCode string,
	version int64,
) (AdminTeam, error) {
	if err := staffFor(st, PermModerate); err != nil {
		return AdminTeam{}, err
	}
	c, err := teamsdb.New(a.d.DB).AdminTeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminTeam{}, ErrNotFound
	}
	if err != nil {
		return AdminTeam{}, fmt.Errorf("teams: город команды: %w", err)
	}
	city, err := a.adminCity(ctx, c.CityID, c.CityName, c.CitySlug, nil)
	if err != nil {
		return AdminTeam{}, err
	}
	return a.moderate(ctx, st, teamID, func(ctx context.Context, _ pgx.Tx, q *teamsdb.Queries,
		ts teamsdb.TeamStateRow,
	) error {
		if ts.Version != version {
			return ErrVersionConflict
		}
		clean, fe := domain.CleanName(name)
		if fe != nil {
			return fe
		}
		kind, err := classifyName(ctx, q, teamID, ts.Name, clean)
		if err != nil || kind == nameSame {
			return err
		}
		v, err := writeName(ctx, q, teamID, kind, city, clean, a.d.Clock.Now())
		if err != nil {
			return err
		}
		if _, err := events.Publish(ctx, Renamed(TeamRef{ID: teamID, CityID: ts.CityID, Version: v},
			SourceModerator)); err != nil {
			return err
		}
		return audit.Write(ctx, entry(ctx, st, ActionForceRenamed, teamID, ts.CityID,
			map[string]any{auditKeyVersion: ts.Version},
			map[string]any{auditKeyReasonCode: reasonCode, auditKeyVersion: v}))
	})
}

// Archive — archiveTeam (П9, §3.13): уже archived — 200 с карточкой без записи, события и аудита (контракт; проверка
// раньше версии: повтор со старой версией — тоже 200); иначе версия → archiveLocked (как роспуск: archive_reason
// moderator, члены left/team_archived, обращения cancelled/team_archived, ссылка гаснет, teams.disbanded и
// teams.member_left) → аудит teams.archived {reason_code, status, version}.
func (a *Admin) Archive(ctx context.Context, st *auth.Staff, teamID uuid.UUID, reasonCode string,
	version int64,
) (AdminTeam, error) {
	return a.moderate(ctx, st, teamID, func(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries,
		ts teamsdb.TeamStateRow,
	) error {
		if ts.Status == domain.StatusArchived {
			return nil
		}
		if ts.Version != version {
			return ErrVersionConflict
		}
		v, err := archiveLocked(ctx, tx, q, teamID, ts.CityID, a.d.Clock.Now(), ArchiveModerator, LeaveTeamArchived)
		if err != nil {
			return err
		}
		return audit.Write(ctx, entry(ctx, st, ActionArchived, teamID, ts.CityID,
			map[string]any{auditKeyStatus: ts.Status, auditKeyVersion: ts.Version},
			map[string]any{auditKeyReasonCode: reasonCode, auditKeyStatus: domain.StatusArchived, auditKeyVersion: v}))
	})
}
