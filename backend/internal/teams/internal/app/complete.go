package app

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// consentSourceClaim, consentSourceTransfer — источник строки журнала согласий при завершении передачи (R8).
const (
	consentSourceTransfer = "transfer"
	consentSourceClaim    = "claim"
)

// completeTransferLocked — завершение открытой передачи tr команды st под замками команды и передачи (R11; одна точка
// смены капитана — ручка, подписчик, сверка, смена города): новый капитан был вице — вице снят (version + 1,
// teams.vice_changed) → captain_id = to, away_since = NULL (version + 1; 23505 teams_one_per_captain_per_city —
// errCaptainElsewhere) → прежний капитан удалён — его членство left/account_deleted, teams.member_left (журнал его
// согласий стирает подписчик user_deleted — у api нет DELETE) → передача accepted → выбор о нике из передачи — строка журнала (source transfer или claim) →
// открытый запрос «пропал» — withdrawn/captain_changed → teams.captain_changed {from, to, via} → пересчёт статуса
// (R13). via: transfer | city_change. tr.ID = uuid.Nil — строки передачи нет (transfer_to_vice при смене города): закрывать
// и публиковать transfer_decided нечего. Функция пакета, не метод App (ревью плана I1).
func completeTransferLocked(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
	tr teamsdb.CaptaincyTransfer, now time.Time, via string,
) error {
	prev, err := q.CaptainFacts(ctx, st.ID)
	if err != nil {
		return fmt.Errorf("teams: прежний капитан: %w", err)
	}
	ref := TeamRef{ID: st.ID, CityID: st.CityID, Version: st.Version}
	if isVice(st, tr.ToUserID) {
		if ref.Version, err = setVice(ctx, q, ref, st.ViceCaptainID, nil, now); err != nil {
			return err
		}
	}
	v, err := q.SetCaptain(ctx, teamsdb.SetCaptainParams{CaptainID: tr.ToUserID, Now: now, ID: st.ID})
	if err != nil {
		if isUnique(err, keyOnePerCaptain) {
			return errCaptainElsewhere
		}
		return fmt.Errorf("teams: новый капитан: %w", err)
	}
	ref.Version = v
	from := st.CaptainID
	if prev.Deleted {
		n, err := q.LeaveAccountDeleted(ctx, teamsdb.LeaveAccountDeletedParams{Now: now, TeamID: st.ID, UserID: from})
		if err != nil {
			return fmt.Errorf("teams: членство удалённого капитана: %w", err)
		}
		// журнал согласий удалённого стирает подписчик user_deleted (teams.captaincy, по user_id, F3): у api DELETE нет
		if n > 0 {
			if _, err := events.Publish(ctx, MemberLeft(ref, from, MemberStatusLeft, LeaveAccountDeleted)); err != nil {
				return err
			}
		}
	}
	if tr.ID != uuid.Nil {
		if _, err := q.CloseTransfer(ctx, teamsdb.CloseTransferParams{Status: TransferAccepted, Now: now,
			ID: tr.ID}); err != nil {
			return fmt.Errorf("teams: передача принята: %w", err)
		}
	}
	if tr.ConsentVisible != nil && tr.ConsentVersion != nil && tr.ConsentLocale != nil {
		source := consentSourceTransfer
		if tr.Source == TransferSourceClaim {
			source = consentSourceClaim
		}
		if err := q.InsertConsent(ctx, teamsdb.InsertConsentParams{ID: id.New(), TeamID: st.ID, UserID: tr.ToUserID,
			Visible: *tr.ConsentVisible, TextVersion: *tr.ConsentVersion, Source: source, Locale: *tr.ConsentLocale,
			Now: now}); err != nil {
			return fmt.Errorf("teams: согласие нового капитана: %w", err)
		}
	}
	if tr.ID != uuid.Nil {
		if _, err := events.Publish(ctx, TransferDecided(ref, tr.ID, tr.FromUserID, tr.ToUserID, TransferAccepted, nil)); err != nil {
			return err
		}
	}
	claims, err := q.OpenClaimsOfTeam(ctx, st.ID)
	if err != nil {
		return fmt.Errorf("teams: открытый запрос: %w", err)
	}
	if err := withdrawClaims(ctx, q, ref, claims, ClaimCloseCaptainChanged, now); err != nil {
		return err
	}
	if _, err := events.Publish(ctx, CaptainChanged(ref, from, tr.ToUserID, via)); err != nil {
		return err
	}
	cur, err := q.TeamState(ctx, st.ID)
	if err != nil {
		return fmt.Errorf("teams: команда: %w", err)
	}
	// пересчёт сравнивает с причиной до смены капитана: SetCaptain снял captain_away без события — снятие или новую
	// причину паузы публикует пересчёт
	cur.Status, cur.PauseReason = st.Status, st.PauseReason
	_, err = recomputeLocked(ctx, tx, q, cur, now)
	return err
}

// withdrawClaims — открытые запросы «пропал» закрыты системой (withdrawn с причиной), teams.claim_decided на каждый.
func withdrawClaims(ctx context.Context, q *teamsdb.Queries, ref TeamRef, ids []uuid.UUID, reason string,
	now time.Time,
) error {
	for _, cid := range ids {
		claimant, err := q.WithdrawClaim(ctx, teamsdb.WithdrawClaimParams{CloseReason: reason, Now: now, ID: cid})
		if err != nil {
			return fmt.Errorf("teams: закрытие запроса: %w", err)
		}
		if _, err := events.Publish(ctx, ClaimDecided(ref, cid, claimant, ClaimWithdrawn, &reason)); err != nil {
			return err
		}
	}
	return nil
}

// closeCaptaincyFor — уход игрока userID из команды (R12: выход, удаление из состава, удаление аккаунта) под замком
// команды: открытые передачи к нему — cancelled (просроченная — expired; awaiting_permit — снятие пометки заявки,
// intx.ClearHandoverInTx), его открытый запрос «пропал» — withdrawn с closeReason.
func closeCaptaincyFor(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, teamID, userID uuid.UUID, now time.Time,
	closeReason string,
) error {
	st, err := q.TeamState(ctx, teamID)
	if err != nil {
		return fmt.Errorf("teams: команда: %w", err)
	}
	trs, err := q.OpenTransfersTo(ctx, teamsdb.OpenTransfersToParams{TeamID: teamID, UserID: userID})
	if err != nil {
		return fmt.Errorf("teams: передачи к ушедшему: %w", err)
	}
	for _, t := range trs {
		if err := closeTransfer(ctx, tx, q, st, teamsdb.CaptaincyTransfer{ID: t.ID,
			Status: teamsdb.TeamTransferStatus(t.Status), ApplicationID: t.ApplicationID}, TransferCancelled,
			now); err != nil {
			return err
		}
	}
	claims, err := q.OpenClaimsBy(ctx, teamsdb.OpenClaimsByParams{TeamID: teamID, UserID: userID})
	if err != nil {
		return fmt.Errorf("teams: запрос ушедшего: %w", err)
	}
	return withdrawClaims(ctx, q, TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}, claims, closeReason, now)
}

// closeAllCaptaincy — роспуск и архив (R12): все открытые передачи команды — cancelled (снятие пометки заявки), все
// открытые запросы — withdrawn с closeReason (team_archived; авто-архив — team_abandoned).
func closeAllCaptaincy(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, ref TeamRef, now time.Time,
	closeReason string,
) error {
	st := teamsdb.TeamStateRow{ID: ref.ID, CityID: ref.CityID, Version: ref.Version}
	if err := cancelTransfersOfTeam(ctx, tx, q, st, now); err != nil {
		return err
	}
	claims, err := q.OpenClaimsOfTeam(ctx, ref.ID)
	if err != nil {
		return fmt.Errorf("teams: запросы команды: %w", err)
	}
	return withdrawClaims(ctx, q, ref, claims, closeReason, now)
}

// cancelTransfersOfTeam — все открытые передачи команды st под её замком — cancelled (просроченная — expired; у
// awaiting_permit снята пометка заявки): роспуск, архив, transfer_to_vice при смене города.
func cancelTransfersOfTeam(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
	now time.Time,
) error {
	trs, err := q.OpenTransfersOfTeam(ctx, st.ID)
	if err != nil {
		return fmt.Errorf("teams: передачи команды: %w", err)
	}
	for _, t := range trs {
		if err := closeTransfer(ctx, tx, q, st, teamsdb.CaptaincyTransfer{ID: t.ID,
			Status: teamsdb.TeamTransferStatus(t.Status), ApplicationID: t.ApplicationID}, TransferCancelled,
			now); err != nil {
			return err
		}
	}
	return nil
}
