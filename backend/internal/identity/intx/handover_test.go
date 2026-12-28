package intx_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/identity/identitytest"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
)

// Заявка «принимает команду» через пакет intx (план teams 2, Task 3): сверка транзакции и роли прода вызывающих.
// Правило условий и пометка — internal/app (handover_test.go).

// handoverSeed — игрок города home (страны включены) и id второго города away.
func handoverSeed(t *testing.T, owner *pgxpool.Pool, nick string) (uid, home, away uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	exec(t, owner, `UPDATE countries SET is_enabled = true`)
	if err := owner.QueryRow(ctx, `SELECT id FROM cities WHERE slug = 'stavropol'`).Scan(&home); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `SELECT id FROM cities WHERE slug = 'mihaylovsk'`).Scan(&away); err != nil {
		t.Fatal(err)
	}
	if err := owner.QueryRow(ctx, `INSERT INTO users (email, email_verified_at, nickname, birth_date, locale, city_id)
		VALUES ($1, now(), $2, '2000-01-01', 'ru', $3) RETURNING id`, nick+"@example.com", nick, home).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	return uid, home, away
}

// tx не из ctx (другой db.InTx или ctx без транзакции) — ErrTxMismatch до любых записей.
func TestSubmitHandoverTxMismatch(t *testing.T) {
	t.Parallel()
	pools := dbtest.NewPoolsAs(t, "api")
	log := slog.New(slog.DiscardHandler)
	ins, err := river.NewClient(riverpgxv5.New(pools.As), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	x, err := intx.New(intx.Deps{Pool: pools.As, Clock: clocktest.New(testNow), Geo: geo.New(pools.As), River: ins,
		Log: log, CaptainChecks: identitytest.AllowAll()})
	if err != nil {
		t.Fatal(err)
	}
	uid, _, away := handoverSeed(t, pools.Owner, "ho_mismatch")
	ctx := context.Background()
	if err := db.InTx(ctx, pools.As, func(ctx context.Context, tx pgx.Tx) error {
		if err := db.InTx(context.Background(), pools.As, func(_ context.Context, other pgx.Tx) error {
			if _, err := x.SubmitHandoverApplicationInTx(ctx, other, uid, away, uuid.New(), uuid.New()); !errors.Is(err, intx.ErrTxMismatch) {
				t.Errorf("tx другого db.InTx: %v", err)
			}
			if err := intx.ClearHandoverInTx(ctx, other, uuid.New(), uuid.New(), testNow); !errors.Is(err, intx.ErrTxMismatch) {
				t.Errorf("снятие, tx другого db.InTx: %v", err)
			}
			return nil
		}); err != nil {
			return err
		}
		if _, err := x.SubmitHandoverApplicationInTx(context.Background(), tx, uid, away, uuid.New(), uuid.New()); !errors.Is(err, intx.ErrTxMismatch) {
			t.Errorf("ctx без транзакции: %v", err)
		}
		if err := intx.ClearHandoverInTx(context.Background(), tx, uuid.New(), uuid.New(), testNow); !errors.Is(err, intx.ErrTxMismatch) {
			t.Errorf("снятие, ctx без транзакции: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pools.Owner, `SELECT count(*) FROM captain_applications`) + count(t, pools.Owner, `SELECT count(*) FROM outbox`); n != 0 {
		t.Fatal("после отказов что-то записано")
	}
	// под ролью api с портами — заявка подаётся (сборка intx с CaptainChecks)
	transfer, team := uuid.New(), uuid.New()
	var app uuid.UUID
	if err := db.InTx(ctx, pools.As, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		app, err = x.SubmitHandoverApplicationInTx(ctx, tx, uid, away, transfer, team)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pools.Owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND city_id = $2
		AND team_handover = $3 AND team_handover_team_id = $4 AND status = 'pending'`, app, away, transfer, team); n != 1 {
		t.Fatal("заявка передачи под api")
	}
	var he *intx.HandoverIneligibleError
	if err := db.InTx(ctx, pools.As, func(ctx context.Context, tx pgx.Tx) error {
		_, err := x.SubmitHandoverApplicationInTx(ctx, tx, uuid.New(), away, uuid.New(), uuid.New())
		return err
	}); !errors.Is(err, intx.ErrUserNotFound) || errors.As(err, &he) {
		t.Fatalf("нет аккаунта: %v", err)
	}
}

// R3 под ролями вызывающих (api — отмена передачи, admin — роспуск и архив модератором, worker — подписчики и сверка):
// помеченная этой передачей — пометка снята (версия + 1, без события); помеченная другой и решённая — без изменений;
// созданная передачей — withdrawn, событие captain_application_withdrawn, письма нет; нет заявки — ничего. 42501 нет.
func TestClearHandover(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"api", "admin", "worker"} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			pools := dbtest.NewPoolsAs(t, role)
			uid, home, away := handoverSeed(t, pools.Owner, "ho_clear_"+role)
			ctx := context.Background()
			transfer, other, team := uuid.New(), uuid.New(), uuid.New()
			ins := func(city uuid.UUID, status string, mark uuid.UUID, created bool) uuid.UUID {
				var id uuid.UUID
				if err := pools.Owner.QueryRow(ctx, `INSERT INTO captain_applications (user_id, city_id, status,
					reviewed_at, reviewed_by_label, team_handover, team_handover_team_id, handover_created)
					VALUES ($1, $2, $3::application_status, CASE WHEN $3 = 'approved' THEN now() END,
					CASE WHEN $3 = 'approved' THEN 'Модератор' END, $4, $5, $6) RETURNING id`,
					uid, city, status, mark, team, created).Scan(&id); err != nil {
					t.Fatal(err)
				}
				return id
			}
			mine := ins(home, "pending", transfer, false)
			foreign := ins(away, "pending", other, false)
			approved := ins(home, "approved", transfer, false)
			clearOne := func(app uuid.UUID) {
				t.Helper()
				if err := db.InTx(ctx, pools.As, func(ctx context.Context, tx pgx.Tx) error {
					return intx.ClearHandoverInTx(ctx, tx, app, transfer, testNow)
				}); err != nil {
					t.Fatalf("снятие %v: %v", app, err)
				}
			}
			for _, app := range []uuid.UUID{mine, foreign, approved, uuid.New()} {
				clearOne(app)
			}
			if n := count(t, pools.Owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'pending'
				AND team_handover IS NULL AND team_handover_team_id IS NULL AND version = 2`, mine); n != 1 {
				t.Fatal("пометка этой передачи не снята")
			}
			if n := count(t, pools.Owner, `SELECT count(*) FROM captain_applications WHERE version = 1
				AND team_handover IS NOT NULL AND id IN ($1, $2)`, foreign, approved); n != 2 {
				t.Fatal("чужая пометка или решённая заявка изменены")
			}
			if n := count(t, pools.Owner, `SELECT count(*) FROM outbox`); n != 0 {
				t.Fatal("снятие пометки пишет событие")
			}
			// заявка, созданная передачей (город away свободен — mine и approved в home, foreign снят ниже)
			exec(t, pools.Owner, `DELETE FROM captain_applications WHERE id = $1`, foreign)
			created := ins(away, "pending", transfer, true)
			clearOne(created)
			if n := count(t, pools.Owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'withdrawn'
				AND closed_at = $2 AND version = 2`, created, testNow); n != 1 {
				t.Fatal("заявка передачи не отозвана")
			}
			if n := count(t, pools.Owner, `SELECT count(*) FROM outbox WHERE event_type = $1 AND aggregate_id = $2
				AND aggregate_version = 2 AND payload->>'city_id' = $3::text`, identity.EventCaptainApplicationWithdrawn,
				created, away); n != 1 {
				t.Fatal("события отзыва нет")
			}
			if n := count(t, pools.Owner, `SELECT count(*) FROM river_job`); n != 0 {
				t.Fatal("отзыв передачей шлёт письмо")
			}
		})
	}
}
