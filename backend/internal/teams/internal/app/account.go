package app

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// LeaveAccountDeleted — причина ухода удалённого аккаунта (TeamLeaveReason).
const LeaveAccountDeleted = "account_deleted"

// AccountDeleted — удаление аккаунта, часть 1 (спека §3.15, Р39, Р61; подписчик teams.members в транзакции доставки
// tx под ролью worker): строки teams, где игрок активный член не капитаном или куда у него открытые обращения, — FOR
// UPDATE по возрастанию id (§3.16); под замком роль перечитана: капитан — команда не трогается (план 2); членство
// активно — left (account_deleted), был вице — снят (version + 1, teams.vice_changed), teams.member_left, передачи к нему
// закрыты и его запрос «пропал» отозван (closeCaptaincyFor, R12 плана 2); затем его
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
