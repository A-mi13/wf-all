package app

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/teamstest"
)

// deleted — аккаунт анонимизирован (status deleted) без события.
func (e *wenv) deleted(uid uuid.UUID) {
	e.t.Helper()
	e.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, uid)
}

// application — заявка identity со статусом status (approved, rejected, withdrawn) для передачи awaiting_permit.
func (e *wenv) application(appID, userID uuid.UUID, status string) {
	e.t.Helper()
	e.exec(`INSERT INTO captain_applications (id, user_id, city_id, status, reviewed_at, rejection_code, closed_at,
		created_at, updated_at)
		VALUES ($1, $2, $3, $4::text::application_status,
		        CASE WHEN $4 IN ('approved', 'rejected') THEN now() END,
		        CASE WHEN $4 = 'rejected' THEN 'insufficient_info' END,
		        CASE WHEN $4 <> 'pending' THEN now() END, now(), now())`, appID, userID, e.city, status)
}

func (e *wenv) teamState(teamID uuid.UUID) string {
	e.t.Helper()
	status, reason, _ := e.state(teamID)
	return status + "/" + reason
}

func (e *wenv) transferState(trID uuid.UUID) string {
	e.t.Helper()
	var st, code string
	if err := e.owner.QueryRow(context.Background(), `SELECT status::text, coalesce(failure_code, '') FROM
		captaincy_transfers WHERE id = $1`, trID).Scan(&st, &code); err != nil {
		e.t.Fatal(err)
	}
	return st + "/" + code
}

// TestReconcile — R23 под ролью worker: (1) удалённый капитан без события — одиночная команда archived/abandoned, с
// членами — paused/captain_deleted; истёкший бан при отозванном допуске — captain_permit_revoked (спека §12);
// (2) просроченные заявка (срок ровно now), приглашение и передача — expired, decided_at = expires_at, по событию
// {expired}; живая заявка (срок now + 1 с) не тронута; (3) журнал согласий удалённого (и в распущенной команде) — стёрт;
// (4) ошибка одной команды (подсаженный CHECK) — в отчёт и журнал, остальные сверены; (5) awaiting_permit с решённой
// заявкой: approved — капитан сменился, rejected — rejected, withdrawn — failed/application_withdrawn. Повтор — 0
// изменений и событий; CHECK снят — команда сверена.
func TestReconcile(t *testing.T) {
	t.Parallel()
	e := newWorkerEnv(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)

	// (1)
	soloCap := e.user("rc_solo", true)
	solo := e.team(teamstest.Team{CaptainID: soloCap})
	gone := e.user("rc_gone", true)
	withM := e.team(teamstest.Team{CaptainID: gone})
	e.member(withM, e.user("rc_gone_m", false))
	e.deleted(soloCap)
	e.deleted(gone)
	expired := e.user("rc_exp", false)
	revoked := e.team(teamstest.Team{CaptainID: expired})
	e.member(revoked, e.user("rc_exp_m", false))
	e.exec(`INSERT INTO user_restrictions (id, user_id, capability, until, source_id, created_at)
		VALUES ($1, $2, 'login', now() - interval '1 second', $3, now() - interval '1 day')`, id.New(), expired, id.New())

	// (2)
	capE := e.user("rc_cap_e", true)
	expTeam := e.team(teamstest.Team{CaptainID: capE})
	trE := e.user("rc_tr_e", false)
	e.member(expTeam, trE)
	reqExact, err := teamstest.SeedRequest(ctx, e.owner, expTeam, e.user("rc_req", false), "request", now)
	if err != nil {
		t.Fatal(err)
	}
	reqLive, err := teamstest.SeedRequest(ctx, e.owner, expTeam, e.user("rc_live", false), "request", now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	inv, err := teamstest.SeedInvitation(ctx, e.owner, expTeam, e.user("rc_inv", false), capE, now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	trExp, err := teamstest.SeedTransfer(ctx, e.owner, expTeam, capE, trE, "pending", now.Add(-time.Minute), uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}

	// (3) журнал удалённого: активная команда и распущенная
	oldTeam := e.team(teamstest.Team{CaptainID: gone, Status: domain.StatusArchived})
	for _, tid := range []uuid.UUID{withM, oldTeam} {
		if err := teamstest.SeedConsent(ctx, e.owner, tid, gone, true, "v1", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}

	// (4) команда, которую подсаженный CHECK не пускает на паузу
	broken := e.user("rc_broken", true)
	brokenTeam := e.team(teamstest.Team{CaptainID: broken})
	e.member(brokenTeam, e.user("rc_broken_m", false))
	e.deleted(broken)
	e.exec(`ALTER TABLE teams ADD CONSTRAINT rc_broken CHECK (id <> '` + brokenTeam.String() +
		`'::uuid OR status = 'active') NOT VALID`)

	// (5)
	awaitTeams := map[string]uuid.UUID{}
	awaitTrs := map[string]uuid.UUID{}
	awaitTo := map[string]uuid.UUID{}
	for _, st := range []string{"approved", "rejected", "withdrawn", "pending"} {
		c := e.user("rc_aw_cap_"+st, true)
		tid := e.team(teamstest.Team{CaptainID: c})
		to := e.user("rc_aw_to_"+st, st == "approved")
		e.member(tid, to)
		appID := id.New()
		e.application(appID, to, st)
		trID, err := teamstest.SeedTransfer(ctx, e.owner, tid, c, to, "awaiting_permit", time.Time{}, appID)
		if err != nil {
			t.Fatal(err)
		}
		awaitTeams[st], awaitTrs[st], awaitTo[st] = tid, trID, to
	}

	log := slog.New(slog.DiscardHandler)
	rep, err := Reconcile(ctx, e.as, now, log)
	if err != nil {
		t.Fatal(err)
	}
	// команд: solo, withM, revoked, expTeam, brokenTeam и 4 с передачами; распущенная не сверяется
	want := ReconcileReport{Teams: 9, Changed: 6, Archived: 1, Expired: 3, ConsentsDeleted: 2, Failed: 1}
	if rep != want {
		t.Fatalf("отчёт %+v, ждали %+v", rep, want)
	}
	for _, c := range []struct {
		tid  uuid.UUID
		want string
	}{
		{solo, "archived/"}, {withM, "paused/captain_deleted"}, {revoked, "paused/captain_permit_revoked"},
		{expTeam, "active/"}, {brokenTeam, "active/"},
	} {
		if got := e.teamState(c.tid); got != c.want {
			t.Errorf("команда: %s, ждали %s", got, c.want)
		}
	}
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND archive_reason = 'abandoned'`, solo); n != 1 {
		t.Error("одиночная команда удалённого — не abandoned")
	}
	for _, r := range []uuid.UUID{reqExact, inv} {
		if n := e.count(`SELECT count(*) FROM team_join_requests WHERE id = $1 AND status = 'expired'
			AND decided_at = expires_at`, r); n != 1 {
			t.Errorf("обращение %s не expired с decided_at = expires_at", r)
		}
	}
	if n := e.count(`SELECT count(*) FROM team_join_requests WHERE id = $1 AND status = 'pending'`, reqLive); n != 1 {
		t.Error("живая заявка тронута")
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'expired' AND expires_at IS NULL
		AND decided_at = $2`, trExp, now.Add(-time.Minute)); n != 1 {
		t.Error("передача не expired с decided_at = срок")
	}
	for _, c := range []struct{ typ, key, id string }{
		{"teams.join_decided", "request_id", reqExact.String()},
		{"teams.invitation_decided", "invitation_id", inv.String()},
		{"teams.transfer_decided", "transfer_id", trExp.String()},
	} {
		if n := e.count(`SELECT count(*) FROM outbox WHERE event_type = $1 AND payload->>$2 = $3
			AND coalesce(payload->>'decision', payload->>'status') = 'expired'`, c.typ, c.key, c.id); n != 1 {
			t.Errorf("%s {expired}: %d", c.typ, n)
		}
	}
	if n := e.count(`SELECT count(*) FROM team_captain_consents WHERE user_id = $1`, gone); n != 0 {
		t.Errorf("журнал удалённого: %d строк", n)
	}
	if got := e.transferState(awaitTrs["approved"]); got != "accepted/" {
		t.Errorf("approved: передача %s", got)
	}
	var captain uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT captain_id FROM teams WHERE id = $1`, awaitTeams["approved"]).Scan(
		&captain); err != nil || captain != awaitTo["approved"] {
		t.Errorf("approved: капитан %v (%v)", captain, err)
	}
	for st, want := range map[string]string{"rejected": "rejected/", "withdrawn": "failed/application_withdrawn",
		"pending": "awaiting_permit/"} {
		if got := e.transferState(awaitTrs[st]); got != want {
			t.Errorf("%s: передача %s, ждали %s", st, got, want)
		}
	}

	// (3) повтор — 0 изменений и событий (сломанная команда — снова ошибка)
	events := e.count(`SELECT count(*) FROM outbox`)
	rep, err = Reconcile(ctx, e.as, now, log)
	if err != nil {
		t.Fatal(err)
	}
	if want := (ReconcileReport{Teams: 8, Failed: 1}); rep != want {
		t.Fatalf("повтор: %+v, ждали %+v", rep, want)
	}
	if n := e.count(`SELECT count(*) FROM outbox`); n != events {
		t.Fatalf("повтор опубликовал события: %d → %d", events, n)
	}
	e.exec(`ALTER TABLE teams DROP CONSTRAINT rc_broken`)
	if rep, err = Reconcile(ctx, e.as, now, log); err != nil || rep.Changed != 1 || rep.Failed != 0 {
		t.Fatalf("после снятия CHECK: %+v, %v", rep, err)
	}
	if got := e.teamState(brokenTeam); got != "paused/captain_deleted" {
		t.Fatalf("сломанная команда после снятия CHECK: %s", got)
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided expired", "teams.transfer_decided accepted", "teams.transfer_decided rejected", "teams.transfer_decided failed", "teams.invitation_decided expired")
}

// TestReconcileCanceled — отмена ctx посреди сверки (команда под чужим замком) — ошибка наружу (River повторит), а не
// «ошибка одной команды» в журнал с успешным итогом.
func TestReconcileCanceled(t *testing.T) {
	t.Parallel()
	e := newWorkerEnv(t)
	tid := e.team(teamstest.Team{CaptainID: e.user("rx_cap", true)})
	release := teamstest.HoldTeam(t, e.owner, tid)
	defer release()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := Reconcile(ctx, e.as, time.Now().UTC(), slog.New(slog.DiscardHandler))
		done <- err
	}()
	teamstest.WaitLockWaiters(t, e.owner, 1)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("сверка при отмене ctx: %v, ждали context.Canceled", err)
	}
}

// TestReconcileEmpty — пустая база (RunOnStart на новом стенде): нулевой отчёт без ошибки.
func TestReconcileEmpty(t *testing.T) {
	t.Parallel()
	e := newWorkerEnv(t)
	rep, err := Reconcile(context.Background(), e.as, time.Now().UTC(), slog.New(slog.DiscardHandler))
	if err != nil || rep != (ReconcileReport{}) {
		t.Fatalf("пустая база: %+v, %v", rep, err)
	}
}
