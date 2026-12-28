package app

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/teams/teamstest"
)

// noDeadlock — ошибка не взаимная блокировка 40P01 (стражи порядка замков, Review Focus 2).
func noDeadlock(t *testing.T, what string, err error) {
	t.Helper()
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "40P01" {
		t.Fatalf("%s: взаимная блокировка: %v", what, err)
	}
}

// TestAcceptVsDisband — Review Focus 2 (§3.16): принятие передачи и роспуск над одной командой в обоих порядках
// очереди на замок команды (HoldTeam → первая ветка → вторая → release). Итог — одно из двух: принятие раньше —
// awaiting_permit, затем роспуск закрывает передачу; роспуск раньше — принятие ErrTransferClosed. Без 40P01 (порядок
// «команда → передача»; «передача раньше команды» в AcceptTransfer — 40P01 в порядке «роспуск, затем принятие»).
func TestAcceptVsDisband(t *testing.T) {
	t.Parallel()
	for _, acceptFirst := range []bool{true, false} {
		name := "disband_first"
		if acceptFirst {
			name = "accept_first"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newTransferEnv(t)
			ctx := context.Background()
			m := e.user("ad_m", false)
			tid, capID := e.squad("ad", false, m)
			tr := e.start(tid, capID, m)
			var teamName string
			var version int64
			if err := e.owner.QueryRow(ctx, `SELECT name, version FROM teams WHERE id = $1`, tid).Scan(&teamName,
				&version); err != nil {
				t.Fatal(err)
			}
			release := teamstest.HoldTeam(t, e.owner, tid)
			var wg sync.WaitGroup
			var acceptErr, disbandErr error
			accept := func() { _, acceptErr = e.a.AcceptTransfer(ctx, m, tr.ID, visible(), "") }
			disband := func() { _, disbandErr = e.a.Disband(ctx, capID, tid, version, teamName, "ru") }
			first, second := disband, accept
			if acceptFirst {
				first, second = accept, disband
			}
			wg.Go(first)
			teamstest.WaitLockWaiters(t, e.owner, 1)
			wg.Go(second)
			teamstest.WaitLockWaiters(t, e.owner, 2)
			release()
			wg.Wait()
			noDeadlock(t, "принятие", acceptErr)
			noDeadlock(t, "роспуск", disbandErr)
			if disbandErr != nil {
				t.Fatalf("роспуск: %v", disbandErr)
			}
			if acceptFirst && acceptErr != nil || !acceptFirst && !errors.Is(acceptErr, ErrTransferClosed) {
				t.Fatalf("принятие: %v", acceptErr)
			}
			if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'cancelled'`,
				tr.ID); n != 1 {
				t.Fatal("передача не закрыта роспуском")
			}
		})
	}
}

// TestAcceptVsApproveApplication — Review Focus 2: принятие без допуска (teams → users → заявка города FOR UPDATE)
// ∥ одобрение модератором открытой заявки того же игрока в том же городе. Одобрение identity
// (ApproveCaptainApplication) берёт строку заявки FOR UPDATE, затем учётку сотрудника FOR SHARE и пишет допуск —
// users и teams не запирает; здесь его замки повторяет транзакция владельца базы: заявка FOR UPDATE → допуск и
// approved → COMMIT, пока принятие ждёт строку заявки. Итог — принятие видит допуск (ErrAlreadyPermitted) и завершает
// передачу в той же транзакции; без 40P01.
func TestAcceptVsApproveApplication(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m := e.user("aa_m", false)
	tid, capID := e.squad("aa", false, m)
	var appID string
	if err := e.owner.QueryRow(ctx, `INSERT INTO captain_applications (id, user_id, city_id, proposed_format, phone,
		status, created_at, updated_at) VALUES (gen_random_uuid(), $1, $2, '7×7', '+79990001122', 'pending', now(),
		now()) RETURNING id::text`, m, e.city).Scan(&appID); err != nil {
		t.Fatal(err)
	}
	tr := e.start(tid, capID, m)

	approve, err := e.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = approve.Rollback(context.Background()) }()
	if _, err := approve.Exec(ctx, `SELECT id FROM captain_applications WHERE id = $1 FOR UPDATE`, appID); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var acceptErr error
	var got Transfer
	wg.Go(func() { got, acceptErr = e.a.AcceptTransfer(ctx, m, tr.ID, visible(), "") })
	teamstest.WaitLockWaiters(t, e.owner, 1)
	if _, err := approve.Exec(ctx, `INSERT INTO role_assignments (user_id, role, scope_type, scope_id, application_id)
		VALUES ($1, 'captain', 'city', $2, $3)`, m, e.city, appID); err != nil {
		t.Fatal(err)
	}
	if _, err := approve.Exec(ctx, `UPDATE captain_applications SET status = 'approved', reviewed_at = now(),
		reviewed_by_label = 'Модератор' WHERE id = $1`, appID); err != nil {
		t.Fatal(err)
	}
	if err := approve.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wg.Wait()
	noDeadlock(t, "принятие", acceptErr)
	if acceptErr != nil || got.Status != TransferAccepted {
		t.Fatalf("принятие после одобрения: %+v %v", got, acceptErr)
	}
	if captain, _ := e.captainOf(tid); captain != m {
		t.Fatal("капитан не сменился")
	}
}
