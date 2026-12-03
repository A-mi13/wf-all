package jobs_test

import (
	"context"
	"log/slog"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/platform/testkit/rivertest"
	"wf/backend/internal/players/jobs"
	"wf/backend/internal/players/playerstest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

// seed — игрок со статусом status; withProfile — строка профиля; consents — строк журнала согласий; id.
func seed(t *testing.T, p dbtest.Pools, nick, status string, withProfile bool, consents int) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	uid, err := playerstest.SeedUser(ctx, p.Owner, playerstest.User{Nickname: nick, Status: status})
	if err != nil {
		t.Fatal(err)
	}
	if withProfile {
		if err := playerstest.SeedProfile(ctx, p.Owner, uid, playerstest.Profile{Primary: "GK"}); err != nil {
			t.Fatal(err)
		}
	}
	for range consents {
		if _, err := p.Owner.Exec(ctx, `INSERT INTO player_public_consents (id, user_id, action, consent_version,
			public_fields, client_kind, created_at) VALUES ($1, $2, 'granted', 'v1', '{}', 'web', now())`,
			uuid.Must(uuid.NewV7()), uid); err != nil {
			t.Fatal(err)
		}
	}
	return uid
}

// rows — строк профиля и журнала согласий игрока (пулом владельца).
func rows(t *testing.T, p dbtest.Pools, uid uuid.UUID) (profiles, consents int) {
	t.Helper()
	if err := p.Owner.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM player_profiles WHERE user_id = $1),
		(SELECT count(*) FROM player_public_consents WHERE user_id = $1)`, uid).Scan(&profiles, &consents); err != nil {
		t.Fatal(err)
	}
	return profiles, consents
}

// §3.8, R8: сверка под ролью worker (без 42501: только SELECT, DELETE и чтение identity_read_users) удаляет профили и
// журналы согласий пользователей со статусом deleted — пачками (размер 2 при трёх профилях и пяти строках журнала —
// несколько проходов); живой, забаненный и игрок в периоде отмены не тронуты (данные не трогаем до анонимизации);
// удалённый без профиля, но с журналом — журнал удалён. Повтор — ничего не находит, без ошибки.
func TestReconcileDeleted(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	ctx := context.Background()
	gone := []uuid.UUID{seed(t, p, "gone_one", "deleted", true, 2), seed(t, p, "gone_two", "deleted", true, 1),
		seed(t, p, "gone_three", "deleted", true, 0)}
	journalOnly := seed(t, p, "gone_journal", "deleted", false, 2)
	kept := []uuid.UUID{seed(t, p, "live_one", "", true, 2), seed(t, p, "pending_one", "pending_deletion", true, 1),
		seed(t, p, "banned_one", "banned", true, 1)}

	st, err := jobs.ReconcileDeleted(ctx, p.As, 2)
	if err != nil {
		t.Fatal(err)
	}
	if st.Profiles != 3 || st.Consents != 5 {
		t.Fatalf("сверка: %+v, ждали профилей 3, согласий 5", st)
	}
	for _, uid := range append(gone, journalOnly) {
		if pr, c := rows(t, p, uid); pr != 0 || c != 0 {
			t.Fatalf("удалённый %s: профилей %d, согласий %d — ждали 0", uid, pr, c)
		}
	}
	for i, uid := range kept {
		if pr, c := rows(t, p, uid); pr != 1 || c == 0 {
			t.Fatalf("неудалённый %d тронут: профилей %d, согласий %d", i, pr, c)
		}
	}
	if st, err := jobs.ReconcileDeleted(ctx, p.As, jobs.ReconcileBatch); err != nil || st != (jobs.ReconcileStats{}) {
		t.Fatalf("повтор: %+v, %v", st, err)
	}
	if jobs.ReconcileBatch != 500 {
		t.Fatalf("пачка %d, ждали 500 (R8)", jobs.ReconcileBatch)
	}
	if _, err := jobs.ReconcileDeleted(ctx, p.As, 0); err == nil {
		t.Fatal("пачка 0 принята")
	}
}

// Исполнитель River: задача сверки под ролью worker удаляет данные удалённого; неизвестная версия аргументов — ошибка
// без удаления.
func TestReconcileWorker(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	ctx := context.Background()
	gone := seed(t, p, "gone_worker", "deleted", true, 1)
	w, err := jobs.NewReconcileWorker(jobs.WorkerDeps{Pool: p.As, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Work(ctx, &river.Job[jobs.ReconcileDeletedArgs]{Args: jobs.ReconcileDeletedArgs{V: 2}}); err == nil {
		t.Fatal("v=2 принята")
	}
	if pr, c := rows(t, p, gone); pr != 1 || c != 1 {
		t.Fatalf("v=2: строки удалены (%d, %d)", pr, c)
	}
	if err := w.Work(ctx, &river.Job[jobs.ReconcileDeletedArgs]{Args: jobs.ReconcileDeletedArgs{V: 1}}); err != nil {
		t.Fatal(err)
	}
	if pr, c := rows(t, p, gone); pr != 0 || c != 0 {
		t.Fatalf("после задачи: профилей %d, согласий %d", pr, c)
	}
}

// Вид, очередь maintenance, уникальность по виду на сутки (окно = интервал периодики), срок исполнителя; периодика —
// одна задача раз в сутки (ID = вид), новая на вызов; AddWorkers — ровно один исполнитель, без пула или журнала —
// ошибка сборки.
func TestReconcileArgs(t *testing.T) {
	t.Parallel()
	a := jobs.ReconcileDeletedArgs{}
	o := a.InsertOpts()
	if a.Kind() != "players.reconcile_deleted" || o.Queue != queue.Maintenance || o.UniqueOpts.ByPeriod != 24*time.Hour ||
		o.UniqueOpts.ByArgs || (&jobs.ReconcileWorker{}).Timeout(nil) != 10*time.Minute {
		t.Fatalf("вид %q, опции %+v", a.Kind(), o)
	}
	ps, again := jobs.Periodic(), jobs.Periodic()
	if len(ps) != 1 || len(again) != 1 || ps[0] == again[0] {
		t.Fatal("Periodic — одна задача, новая на вызов")
	}
	opts := reflect.ValueOf(ps[0]).Elem().FieldByName("opts").Elem()
	if id := opts.FieldByName("ID").String(); id != "players.reconcile_deleted" {
		t.Fatalf("ID периодики %q", id)
	}
	// River расписание не отдаёт: интервал — чтением поля через reflect (как ID в periodicIDs workerhost)
	sched := reflect.ValueOf(ps[0]).Elem().FieldByName("scheduleFunc")
	if !sched.IsValid() || sched.IsNil() {
		t.Fatal("у river.PeriodicJob нет scheduleFunc — River поменял устройство")
	}
	interval := sched.Elem().Elem().FieldByName("interval")
	if !interval.IsValid() || time.Duration(interval.Int()) != 24*time.Hour {
		t.Fatalf("интервал периодики %v, ждали сутки", interval)
	}

	log := slog.New(slog.DiscardHandler)
	if _, err := jobs.NewReconcileWorker(jobs.WorkerDeps{Log: log}); err == nil {
		t.Fatal("без пула — сборка прошла")
	}
	// пул ленивый: сборке исполнителя база не нужна
	lazy, err := pgxpool.New(context.Background(), "postgres://w@127.0.0.1:1/wf?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lazy.Close)
	if _, err := jobs.NewReconcileWorker(jobs.WorkerDeps{Pool: lazy}); err == nil {
		t.Fatal("без журнала — сборка прошла")
	}
	w := river.NewWorkers()
	if err := jobs.AddWorkers(w, jobs.WorkerDeps{Pool: lazy, Log: log}); err != nil {
		t.Fatal(err)
	}
	if got := rivertest.Kinds(w); !reflect.DeepEqual(got, []string{"players.reconcile_deleted"}) {
		t.Fatalf("исполнители %v", got)
	}
}
