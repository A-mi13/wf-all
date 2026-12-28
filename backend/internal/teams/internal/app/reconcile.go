package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// ReconcileBatch — пачка команд сверки (R23).
const ReconcileBatch = 200

// ReconcileReport — итог сверки: команд просмотрено, изменено (без авто-архива), авто-архивировано, истекло обращений
// и передач, удалено строк журнала согласий удалённых, команд с ошибкой (в журнале — по строке на каждую).
type ReconcileReport struct {
	Teams, Changed, Archived, Expired, ConsentsDeleted, Failed int
}

// Reconcile — суточная сверка teams (R23, Р61, роль worker; страховка от потерянных событий). Сначала журнал согласий
// удалённых аккаунтов — DELETE (п. 3). Затем неархивные команды пачками по ReconcileBatch по id, каждая — своя
// транзакция (reconcileTeam: замок команды раньше обращений): ошибка одной — в журнал (id и ошибка, без текстов) и
// дальше; отмена ctx — наружу (River повторит, закоммиченные команды остаются). Повтор — без изменений.
func Reconcile(ctx context.Context, pool *pgxpool.Pool, now time.Time, log *slog.Logger) (ReconcileReport, error) {
	var rep ReconcileReport
	q := teamsdb.New(pool)
	n, err := q.DeleteDeletedConsents(ctx)
	if err != nil {
		return rep, fmt.Errorf("teams: сверка журнала согласий: %w", err)
	}
	rep.ConsentsDeleted = int(n)
	after := uuid.Nil
	for {
		ids, err := q.ReconcileTeamPage(ctx, teamsdb.ReconcileTeamPageParams{After: after, Lim: ReconcileBatch})
		if err != nil {
			return rep, fmt.Errorf("teams: сверка, пачка команд: %w", err)
		}
		for _, teamID := range ids {
			rep.Teams++
			var res teamResult
			err := db.InTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error {
				var err error
				res, err = reconcileTeam(ctx, tx, teamID, now)
				return err
			})
			if err != nil {
				if ctx.Err() != nil {
					return rep, fmt.Errorf("teams: сверка прервана: %w", errors.Join(ctx.Err(), err))
				}
				rep.Failed++
				log.ErrorContext(ctx, "teams: сверка команды", "team_id", teamID, "err", err)
				continue
			}
			rep.Expired += res.expired
			switch {
			case res.archived:
				rep.Archived++
			case res.changed:
				rep.Changed++
			}
		}
		if len(ids) < ReconcileBatch {
			return rep, nil
		}
		after = ids[len(ids)-1]
	}
}

// teamResult — что сверка сделала с командой.
type teamResult struct {
	changed, archived bool
	expired           int
}

// reconcileTeam — сверка одной команды в транзакции tx (R23): замок команды (архивная — ничего) → просроченные открытые
// заявки и приглашения — expired (decided_at = срок), join_decided|invitation_decided {expired} → просроченная передача
// — expired, transfer_decided {expired} → передачи awaiting_permit с уже решённой заявкой — тем же кодом, что подписчик
// (resolveAwaitingLocked) → пересчёт статуса (R13; удалённый капитан без событий — пауза или авто-архив).
func reconcileTeam(ctx context.Context, tx pgx.Tx, teamID uuid.UUID, now time.Time) (teamResult, error) {
	var res teamResult
	q := teamsdb.New(tx)
	st, err := lockState(ctx, q, teamID)
	if err != nil {
		return res, err
	}
	if st.Status == domain.StatusArchived {
		return res, nil
	}
	ref := TeamRef{ID: st.ID, CityID: st.CityID, Version: st.Version}
	reqs, err := q.ExpireTeamRequests(ctx, teamsdb.ExpireTeamRequestsParams{TeamID: teamID, Now: now})
	if err != nil {
		return res, fmt.Errorf("teams: истечение обращений: %w", err)
	}
	for _, r := range reqs {
		ev := JoinDecided(ref, r.ID, r.UserID, DecisionExpired, nil)
		if r.Kind == kindInvite {
			ev = InvitationDecided(ref, r.ID, r.UserID, r.InvitedBy, DecisionExpired)
		}
		if _, err := events.Publish(ctx, ev); err != nil {
			return res, err
		}
	}
	trs, err := q.ExpireTeamTransfers(ctx, teamsdb.ExpireTeamTransfersParams{TeamID: teamID, Now: now})
	if err != nil {
		return res, fmt.Errorf("teams: истечение передачи: %w", err)
	}
	for _, tr := range trs {
		if _, err := events.Publish(ctx, TransferDecided(ref, tr.ID, tr.FromUserID, tr.ToUserID, TransferExpired,
			nil)); err != nil {
			return res, err
		}
	}
	res.expired = len(reqs) + len(trs)
	awaiting, err := q.AwaitingDecidedOfTeam(ctx, teamID)
	if err != nil {
		return res, fmt.Errorf("teams: передачи с решённой заявкой: %w", err)
	}
	for _, a := range awaiting {
		cur, err := q.TeamState(ctx, teamID)
		if err != nil {
			return res, fmt.Errorf("teams: команда: %w", err)
		}
		if err := resolveAwaitingLocked(ctx, tx, q, cur, a.CaptaincyTransfer, a.ApplicationStatus, now); err != nil {
			return res, err
		}
	}
	cur, err := q.TeamState(ctx, teamID)
	if err != nil {
		return res, fmt.Errorf("teams: команда: %w", err)
	}
	status, err := recomputeLocked(ctx, tx, q, cur, now)
	if err != nil {
		return res, err
	}
	res.archived = status == domain.StatusArchived
	if !res.archived {
		after, err := q.TeamState(ctx, teamID)
		if err != nil {
			return res, fmt.Errorf("teams: команда: %w", err)
		}
		res.changed = after.Version != st.Version || res.expired > 0 || len(awaiting) > 0
	}
	return res, nil
}
