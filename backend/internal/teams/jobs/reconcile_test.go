package jobs_test

import (
	"context"
	"log/slog"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/platform/testkit/rivertest"
	"wf/backend/internal/teams/jobs"
	"wf/backend/internal/teams/teamstest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

// Исполнитель River под ролью worker: пустая база (RunOnStart на новом стенде) — без ошибки; команда с удалённым
// капитаном и членом — пауза captain_deleted; неизвестная версия аргументов — ошибка без изменений.
func TestReconcileWorker(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	ctx := context.Background()
	w, err := jobs.NewReconcileWorker(jobs.WorkerDeps{Pool: p.As, Log: slog.New(slog.DiscardHandler),
		Clock: clocktest.New(time.Now().UTC())})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Work(ctx, &river.Job[jobs.ReconcileArgs]{Args: jobs.ReconcileArgs{V: 1}}); err != nil {
		t.Fatalf("пустая база: %v", err)
	}
	city, err := teamstest.SeedCity(ctx, p.Owner, teamstest.City{Code: "XJ", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	capID, err := teamstest.SeedUser(ctx, p.Owner, teamstest.User{Nick: "jw_cap", CityID: city})
	if err != nil {
		t.Fatal(err)
	}
	m, err := teamstest.SeedUser(ctx, p.Owner, teamstest.User{Nick: "jw_m", CityID: city})
	if err != nil {
		t.Fatal(err)
	}
	if err := teamstest.SeedPermit(ctx, p.Owner, capID, city); err != nil {
		t.Fatal(err)
	}
	tid, err := teamstest.SeedTeam(ctx, p.Owner, teamstest.Team{CityID: city, CaptainID: capID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := teamstest.SeedMember(ctx, p.Owner, tid, m, "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Owner.Exec(ctx, `UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`,
		capID); err != nil {
		t.Fatal(err)
	}
	state := func() (s string) {
		if err := p.Owner.QueryRow(ctx, `SELECT status || '/' || coalesce(pause_reason, '') FROM teams WHERE id = $1`,
			tid).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if err := w.Work(ctx, &river.Job[jobs.ReconcileArgs]{Args: jobs.ReconcileArgs{V: 2}}); err == nil {
		t.Fatal("v=2 принята")
	}
	if s := state(); s != "active/" {
		t.Fatalf("v=2 изменила команду: %s", s)
	}
	if err := w.Work(ctx, &river.Job[jobs.ReconcileArgs]{Args: jobs.ReconcileArgs{V: 1}}); err != nil {
		t.Fatal(err)
	}
	if s := state(); s != "paused/captain_deleted" {
		t.Fatalf("после сверки %s", s)
	}
}

// Вид, очередь maintenance, уникальность по виду на сутки (окно = интервал периодики), срок исполнителя; периодика —
// одна задача раз в сутки и при старте (ID = вид), новая на вызов; AddWorkers — ровно один исполнитель, без пула,
// журнала или часов — ошибка сборки (образец — players/jobs).
func TestReconcileArgs(t *testing.T) {
	t.Parallel()
	a := jobs.ReconcileArgs{}
	o := a.InsertOpts()
	if a.Kind() != "teams.reconcile" || o.Queue != queue.Maintenance || o.UniqueOpts.ByPeriod != 24*time.Hour ||
		o.UniqueOpts.ByArgs || (&jobs.ReconcileWorker{}).Timeout(nil) != 10*time.Minute {
		t.Fatalf("вид %q, опции %+v", a.Kind(), o)
	}
	ps, again := jobs.Periodic(), jobs.Periodic()
	if len(ps) != 1 || len(again) != 1 || ps[0] == again[0] {
		t.Fatal("Periodic — одна задача, новая на вызов")
	}
	opts := reflect.ValueOf(ps[0]).Elem().FieldByName("opts").Elem()
	if id := opts.FieldByName("ID").String(); id != "teams.reconcile" || !opts.FieldByName("RunOnStart").Bool() {
		t.Fatalf("ID периодики %q, RunOnStart %v", id, opts.FieldByName("RunOnStart").Bool())
	}
	// River расписание не отдаёт: интервал — чтением поля через reflect (как в players/jobs)
	sched := reflect.ValueOf(ps[0]).Elem().FieldByName("scheduleFunc")
	if !sched.IsValid() || sched.IsNil() {
		t.Fatal("у river.PeriodicJob нет scheduleFunc — River поменял устройство")
	}
	interval := sched.Elem().Elem().FieldByName("interval")
	if !interval.IsValid() || time.Duration(interval.Int()) != 24*time.Hour {
		t.Fatalf("интервал периодики %v, ждали сутки", interval)
	}

	log := slog.New(slog.DiscardHandler)
	clk := clocktest.New(time.Now())
	// пул ленивый: сборке исполнителя база не нужна
	lazy, err := pgxpool.New(context.Background(), "postgres://w@127.0.0.1:1/wf?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(lazy.Close)
	for name, d := range map[string]jobs.WorkerDeps{"пула": {Log: log, Clock: clk}, "журнала": {Pool: lazy, Clock: clk},
		"часов": {Pool: lazy, Log: log}} {
		if _, err := jobs.NewReconcileWorker(d); err == nil {
			t.Fatalf("без %s — сборка прошла", name)
		}
	}
	w := river.NewWorkers()
	if err := jobs.AddWorkers(w, jobs.WorkerDeps{Pool: lazy, Log: log, Clock: clk}); err != nil {
		t.Fatal(err)
	}
	if got := rivertest.Kinds(w); !reflect.DeepEqual(got, []string{"teams.reconcile"}) {
		t.Fatalf("исполнители %v", got)
	}
}
