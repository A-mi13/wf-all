package app

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// LeaveAccountDeleted — причина ухода удалённого аккаунта (TeamLeaveReason).
const LeaveAccountDeleted = "account_deleted"

// AccountDeleted — удаление аккаунта, часть 1 (спека §3.15, Р39, Р61; подписчик teams.members в транзакции доставки
// tx под ролью worker): строки teams, где игрок активный член не капитаном или куда у него открытые обращения, — FOR
// UPDATE по возрастанию id (§3.16); под замком роль перечитана: капитан — команда не трогается (строку капитана ведёт
// CaptainAccountDeleted, подписчик teams.captaincy); членство активно — left (account_deleted), был вице — снят
// (version + 1, teams.vice_changed), teams.member_left, передачи к нему закрыты и его запрос «пропал» отозван
// (closeCaptaincyFor, R12 плана 2), команда на паузе без капитана — пересчёт (recomputeCaptainless); затем его
// открытые обращения — cancelled (account_deleted), сообщения всех его заявок — NULL, журнал согласий по командам, где
// он не капитан, — удалён. Повтор — без изменений и событий. left — сколько членств закрыто.
func AccountDeleted(ctx context.Context, tx pgx.Tx, userID uuid.UUID, now time.Time) (left int, err error) {
	q := teamsdb.New(tx)
	teamIDs, err := q.AccountTeams(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("teams: команды удалённого: %w", err)
	}
	for _, teamID := range teamIDs {
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return left, err
		}
		if isCaptain(st, userID) {
			continue
		}
		n, err := q.LeaveAccountDeleted(ctx, teamsdb.LeaveAccountDeletedParams{Now: now, TeamID: teamID, UserID: userID})
		if err != nil {
			return left, fmt.Errorf("teams: членство удалённого: %w", err)
		}
		if n == 0 {
			continue
		}
		left++
		ref := TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}
		if isVice(st, userID) {
			if ref.Version, err = setVice(ctx, q, ref, st.ViceCaptainID, nil, now); err != nil {
				return left, err
			}
		}
		if _, err := events.Publish(ctx, MemberLeft(ref, userID, MemberStatusLeft, LeaveAccountDeleted)); err != nil {
			return left, err
		}
		// R12 плана 2: передачи к нему — cancelled (снятие пометки заявки), его запрос «пропал» — withdrawn
		if err := closeCaptaincyFor(ctx, tx, q, teamID, userID, now, ClaimCloseAccountDeleted); err != nil {
			return left, err
		}
		// m1 волны 3: команда на паузе без капитана — пересчёт сразу (ушёл последний член — авто-архив), как afterLeave
		if err := recomputeCaptainless(ctx, tx, q, st, now); err != nil {
			return left, err
		}
	}
	if err := q.CancelAccountRequests(ctx, teamsdb.CancelAccountRequestsParams{Now: now, UserID: userID}); err != nil {
		return left, fmt.Errorf("teams: обращения удалённого: %w", err)
	}
	if err := q.ClearAccountMessages(ctx, userID); err != nil {
		return left, fmt.Errorf("teams: сообщения удалённого: %w", err)
	}
	if err := q.DeleteAccountConsents(ctx, userID); err != nil {
		return left, fmt.Errorf("teams: журнал согласий удалённого: %w", err)
	}
	return left, nil
}

// CaptainAccountDeleted — удаление аккаунта, строка капитана (F3, R14, подписчик teams.captaincy в транзакции доставки
// под ролью worker): пересчёт неархивных команд, где он капитан (OnUserChanged: одиночная — авто-архив abandoned, иначе
// пауза captain_deleted), затем журнал его согласий — DELETE по user_id по всем командам, включая архивные и те, где он
// уже не капитан (решение 17.12: фильтр «где он капитан» при гонке двух подписок user_deleted со сменой капитана оставил
// бы строки навсегда). Повтор — без изменений. consents — сколько строк журнала удалено.
func CaptainAccountDeleted(ctx context.Context, tx pgx.Tx, userID uuid.UUID, now time.Time) (consents int64, err error) {
	if err := OnUserChanged(ctx, tx, userID, now); err != nil {
		return 0, err
	}
	n, err := teamsdb.New(tx).DeleteUserConsents(ctx, userID)
	if err != nil {
		return 0, fmt.Errorf("teams: журнал согласий удалённого капитана: %w", err)
	}
	return n, nil
}

// recomputeCaptainless — после ухода члена команды st (снимок до ухода) на паузе без капитана (captain_deleted,
// captain_banned) — пересчёт статуса: ушёл последний член — авто-архив сразу, не ждать сверки (R13, m1 волны 3).
func recomputeCaptainless(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
	now time.Time,
) error {
	if st.Status != domain.StatusPaused || st.PauseReason == nil ||
		*st.PauseReason != domain.PauseCaptainDeleted && *st.PauseReason != domain.PauseCaptainBanned {
		return nil
	}
	cur, err := q.TeamState(ctx, st.ID)
	if err != nil {
		return fmt.Errorf("teams: команда: %w", err)
	}
	_, err = recomputeLocked(ctx, tx, q, cur, now)
	return err
}
