// Package jobs — задачи teams у воркера (план teams 2, R23): суточная сверка teams.reconcile. Сборка —
// cmd/internal/workerhost, периодика — у обоих бинарников, которые могут стать лидером River (workerhost и
// cmd/admin-api).
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/teams/internal/app"
)

// reconcileEvery — интервал периодики и окно уникальности вида (длиннее — глотало бы запуски).
const reconcileEvery = 24 * time.Hour

var errVersion = errors.New("teams/jobs: неизвестная версия аргументов")

// ReconcileArgs — сверка teams (R23, спека бэкенда §6.5): данных нет, только версия.
type ReconcileArgs struct {
	V int `json:"v"`
}

// Kind — вид задачи.
func (ReconcileArgs) Kind() string { return "teams.reconcile" }

// InsertOpts — очередь maintenance, одна задача вида в сутки (как периодика).
func (ReconcileArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Maintenance, MaxAttempts: 5, UniqueOpts: river.UniqueOpts{ByPeriod: reconcileEvery}}
}

// Periodic — периодика teams: сверка раз в сутки и при старте. Подключают оба бинарника, которые могут стать лидером
// River (cmd/internal/workerhost и cmd/admin-api, страж TestPeriodicSameInBothBinaries); исполняет воркер. Новый срез
// и задача на вызов; ID = вид.
func Periodic() []*river.PeriodicJob {
	return []*river.PeriodicJob{river.NewPeriodicJob(river.PeriodicInterval(reconcileEvery),
		func() (river.JobArgs, *river.InsertOpts) { return ReconcileArgs{V: 1}, nil },
		&river.PeriodicJobOpts{ID: ReconcileArgs{}.Kind(), RunOnStart: true})}
}

// WorkerDeps — зависимости исполнителей teams у воркера: пул роли worker, журнал (итоги — только числа и id) и часы.
type WorkerDeps struct {
	Pool  *pgxpool.Pool
	Log   *slog.Logger
	Clock clock.Clock
}

// AddWorkers — исполнитель teams.reconcile (maintenance). Нет пула, журнала или часов — ошибка сборки (отказ старта).
func AddWorkers(w *river.Workers, d WorkerDeps) error {
	r, err := NewReconcileWorker(d)
	if err != nil {
		return err
	}
	river.AddWorker(w, r)
	return nil
}

// ReconcileWorker — исполнитель teams.reconcile.
type ReconcileWorker struct {
	river.WorkerDefaults[ReconcileArgs]
	d WorkerDeps
}

// NewReconcileWorker — исполнитель сверки.
func NewReconcileWorker(d WorkerDeps) (*ReconcileWorker, error) {
	if d.Pool == nil || d.Log == nil || d.Clock == nil {
		return nil, errors.New("teams/jobs: сверка без пула, журнала или часов")
	}
	return &ReconcileWorker{d: d}, nil
}

// Timeout — срок задачи (строка teams.reconcile в queue.WorkerKinds). Прерванная сверка повторяется: сделанное по
// командам уже закоммичено.
func (*ReconcileWorker) Timeout(*river.Job[ReconcileArgs]) time.Duration {
	return 10 * time.Minute
}

// Work — проход сверки; итог — в журнал.
func (w *ReconcileWorker) Work(ctx context.Context, job *river.Job[ReconcileArgs]) error {
	if job.Args.V != 1 {
		return fmt.Errorf("%w: teams.reconcile v=%d", errVersion, job.Args.V)
	}
	r, err := app.Reconcile(ctx, w.d.Pool, w.d.Clock.Now(), w.d.Log)
	if err != nil {
		return err
	}
	w.d.Log.InfoContext(ctx, "teams: сверка", "teams", r.Teams, "changed", r.Changed, "archived", r.Archived,
		"expired", r.Expired, "consents_deleted", r.ConsentsDeleted, "failed", r.Failed)
	return nil
}
