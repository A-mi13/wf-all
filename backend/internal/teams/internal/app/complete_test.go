package app

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
	"wf/backend/internal/teams/teamstest"
)

// TestCompleteTransferLocked — R11 под ролью worker (подписчик и сверка завершают awaiting_permit): прежний капитан
// удалён — его членство left/account_deleted и его согласия по команде удалены; выбор из передачи — строка журнала
// (source claim у передачи по запросу); открытый запрос — withdrawn/captain_changed; пауза captain_deleted снята
// пересчётом (resumed); передача accepted.
func TestCompleteTransferLocked(t *testing.T) {
	t.Parallel()
	e := newWorkerEnv(t)
	ctx := context.Background()
	gone, m, r := e.user("ct_cap", true), e.user("ct_m", true), e.user("ct_r", false)
	tid := e.team(teamstest.Team{CaptainID: gone, Status: domain.StatusPaused, PauseReason: domain.PauseCaptainDeleted})
	e.member(tid, m)
	e.member(tid, r)
	if err := teamstest.SeedConsent(ctx, e.owner, tid, gone, true, "v0", time.Time{}); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone)
	// одобренный запрос r — основание передачи source claim; открытый запрос m — закроется сменой капитана
	approved := id.New()
	e.exec(`INSERT INTO team_captaincy_claims (id, team_id, claimant_id, basis, reason_code, status, decided_by_staff_id,
		decided_by_label, decided_at, created_at) VALUES ($1, $2, $3, 'team_paused', 'other', 'approved', $4,
		'Модератор', now(), now())`, approved, tid, m, id.New())
	open, err := teamstest.SeedClaim(ctx, e.owner, tid, r)
	if err != nil {
		t.Fatal(err)
	}
	trID := id.New()
	e.exec(`INSERT INTO captaincy_transfers (id, team_id, from_user_id, to_user_id, source, claim_id, status,
		application_id, consent_visible, consent_version, consent_locale, created_at)
		VALUES ($1, $2, $3, $4, 'claim', $5, 'awaiting_permit', $6, true, 'v1', 'ru', now())`,
		trID, tid, gone, m, approved, id.New())

	if err := db.InTx(ctx, e.as, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, tr, err := lockTransfer(ctx, q, tid, trID)
		if err != nil {
			return err
		}
		return completeTransferLocked(ctx, tx, q, st, tr, statusNow, ViaTransfer)
	}); err != nil {
		t.Fatal(err)
	}
	checks := []struct {
		what string
		sql  string
		args []any
	}{
		{"капитан и статус", `SELECT count(*) FROM teams WHERE id = $1 AND captain_id = $2 AND status = 'active'
			AND pause_reason IS NULL`, []any{tid, m}},
		{"удалённый прежний — left/account_deleted", `SELECT count(*) FROM team_members WHERE team_id = $1
			AND user_id = $2 AND status = 'left' AND leave_reason = 'account_deleted'`, []any{tid, gone}},
		// журнал удалённого стирает подписчик user_deleted по user_id (F3, решение 17.12), не завершение передачи
		{"согласие удалённого не тронуто", `SELECT count(*) FROM team_captain_consents WHERE team_id = $1
			AND user_id = $2`, []any{tid, gone}},
		{"журнал source claim", `SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND user_id = $2
			AND source = 'claim' AND visible AND text_version = 'v1' AND locale = 'ru'`, []any{tid, m}},
		{"запрос закрыт сменой капитана", `SELECT count(*) FROM team_captaincy_claims WHERE id = $1
			AND status = 'withdrawn' AND close_reason = 'captain_changed'`, []any{open}},
		{"передача accepted", `SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'accepted'
			AND decided_at IS NOT NULL`, []any{trID}},
		{"resumed", `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.resumed'`,
			[]any{tid}},
		{"member_left удалённого", `SELECT count(*) FROM outbox WHERE aggregate_id = $1
			AND event_type = 'teams.member_left' AND payload->>'reason' = 'account_deleted'`, []any{tid}},
	}
	for _, c := range checks {
		if n := e.count(c.sql, c.args...); n != 1 {
			t.Errorf("%s: %d", c.what, n)
		}
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided accepted", "teams.claim_decided withdrawn")
}

// TestCompleteTransferDeletedCaptainAPI — передача от удалённого капитана, принятая под ролью api (у api нет DELETE на
// журнале согласий, grants.sql): завершение без 42501, прежний капитан — left/account_deleted, его строка журнала не
// трогается (её стирает подписчик user_deleted, решение 17.12).
func TestCompleteTransferDeletedCaptainAPI(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	gone, m := e.user("da_cap", true), e.user("da_m", true)
	tid := e.team(teamstest.Team{CaptainID: gone, Status: domain.StatusPaused, PauseReason: domain.PauseCaptainDeleted})
	e.member(tid, m)
	if err := teamstest.SeedConsent(ctx, e.owner, tid, gone, true, "v0", time.Time{}); err != nil {
		t.Fatal(err)
	}
	trID, err := teamstest.SeedTransfer(ctx, e.owner, tid, gone, m, "pending", statusNow.Add(time.Hour), uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone)

	got, err := e.a.AcceptTransfer(ctx, m, trID, visible(), "")
	if err != nil {
		t.Fatalf("принятие под api: %v", err)
	}
	if got.Status != TransferAccepted {
		t.Fatalf("передача %+v", got)
	}
	if captain, _ := e.captainOf(tid); captain != m {
		t.Fatalf("капитан %v", captain)
	}
	if n := e.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'left'
		AND leave_reason = 'account_deleted'`, tid, gone); n != 1 {
		t.Fatal("удалённый прежний капитан не left/account_deleted")
	}
	if n := e.count(`SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND user_id = $2`, tid, gone); n != 1 {
		t.Fatalf("строк журнала удалённого %d, ждали 1", n)
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided accepted")
}

// TestAccountDeletedClosesCaptaincy — R12, подписчик user_deleted (роль worker): открытая передача к удалённому —
// cancelled (awaiting_permit — заявка, созданная передачей, отозвана под ролью worker), его открытый запрос —
// withdrawn/account_deleted.
func TestAccountDeletedClosesCaptaincy(t *testing.T) {
	t.Parallel()
	e := newWorkerEnv(t)
	ctx := context.Background()
	capID, m := e.user("ad_cap", true), e.user("ad_m", false)
	tid := e.team(teamstest.Team{CaptainID: capID})
	e.member(tid, m)
	// awaiting_permit с заявкой, созданной передачей: снятие пометки под ролью worker отзывает её (R3)
	appID := id.New()
	trID, err := teamstest.SeedTransfer(ctx, e.owner, tid, capID, m, "awaiting_permit", time.Time{}, appID)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO captain_applications (id, user_id, city_id, status, team_handover, team_handover_team_id,
		handover_created, created_at, updated_at) VALUES ($1, $2, $3, 'pending', $4, $5, true, now(), now())`,
		appID, m, e.city, trID, tid)
	claim, err := teamstest.SeedClaim(ctx, e.owner, tid, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InTx(ctx, e.as, func(ctx context.Context, tx pgx.Tx) error {
		_, err := AccountDeleted(ctx, tx, m, statusNow)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'cancelled'`, trID); n != 1 {
		t.Fatal("передача к удалённому не закрыта")
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'withdrawn'`, appID); n != 1 {
		t.Fatal("заявка передачи не отозвана")
	}
	if n := e.count(`SELECT count(*) FROM team_captaincy_claims WHERE id = $1 AND status = 'withdrawn'
		AND close_reason = 'account_deleted'`, claim); n != 1 {
		t.Fatal("запрос удалённого не отозван")
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided cancelled", "teams.claim_decided withdrawn")
}
