// Package jobs — задачи players у воркера (спека players §3.8, план R8): сверка удалённых. Сборка — cmd/internal/workerhost,
// периодика — у обоих бинарников, которые могут стать лидером River (workerhost и cmd/admin-api).
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"wf/backend/internal/platform/queue"
	"wf/backend/internal/players/internal/store/playersdb"
)

// ReconcileBatch — пачка сверки: пользователей за один DELETE (R8).
const ReconcileBatch = 500

// reconcileEvery — интервал периодики и окно уникальности вида (длиннее — глотало бы запуски).
const reconcileEvery = 24 * time.Hour

var errVersion = errors.New("players/jobs: неизвестная версия аргументов")

// ReconcileDeletedArgs — сверка удалённых (§3.8, спека бэкенда §6.5): данных нет, только версия.
type ReconcileDeletedArgs struct {
	V int `json:"v"`
}

// Kind — вид задачи.
func (ReconcileDeletedArgs) Kind() string { return "players.reconcile_deleted" }

// InsertOpts — очередь maintenance, одна задача вида в сутки (как периодика).
func (ReconcileDeletedArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Maintenance, MaxAttempts: 5, UniqueOpts: river.UniqueOpts{ByPeriod: reconcileEvery}}
}

// Periodic — периодика players: сверка раз в сутки. Подключают оба бинарника, которые могут стать лидером River
// (cmd/internal/workerhost и cmd/admin-api, страж TestPeriodicSameInBothBinaries); исполняет воркер. Новый срез и
// задача на вызов; ID = вид.
func Periodic() []*river.PeriodicJob {
	return []*river.PeriodicJob{river.NewPeriodicJob(river.PeriodicInterval(reconcileEvery),
		func() (river.JobArgs, *river.InsertOpts) { return ReconcileDeletedArgs{V: 1}, nil },
		&river.PeriodicJobOpts{ID: ReconcileDeletedArgs{}.Kind(), RunOnStart: true})}
}

// WorkerDeps — зависимости исполнителей players у воркера: пул роли worker и журнал (итоги — только числа).
type WorkerDeps struct {
	Pool *pgxpool.Pool
	Log  *slog.Logger
}

// AddWorkers — исполнитель players.reconcile_deleted (maintenance). Нет пула или журнала — ошибка сборки (отказ старта).
func AddWorkers(w *river.Workers, d WorkerDeps) error {
	r, err := NewReconcileWorker(d)
	if err != nil {
		return err
	}
	river.AddWorker(w, r)
	return nil
}

// ReconcileWorker — исполнитель players.reconcile_deleted.
type ReconcileWorker struct {
	river.WorkerDefaults[ReconcileDeletedArgs]
	d WorkerDeps
}

// NewReconcileWorker — исполнитель сверки.
func NewReconcileWorker(d WorkerDeps) (*ReconcileWorker, error) {
	if d.Pool == nil || d.Log == nil {
		return nil, errors.New("players/jobs: сверка без пула или журнала")
	}
	return &ReconcileWorker{d: d}, nil
}

// Timeout — срок задачи (строка players.reconcile_deleted в queue.WorkerKinds).
func (*ReconcileWorker) Timeout(*river.Job[ReconcileDeletedArgs]) time.Duration {
	return 10 * time.Minute
}

// Work — проход сверки пачками по ReconcileBatch.
func (w *ReconcileWorker) Work(ctx context.Context, job *river.Job[ReconcileDeletedArgs]) error {
	if job.Args.V != 1 {
		return fmt.Errorf("%w: players.reconcile_deleted v=%d", errVersion, job.Args.V)
	}
	st, err := ReconcileDeleted(ctx, w.d.Pool, ReconcileBatch)
	if err != nil {
		return err
	}
	if st != (ReconcileStats{}) {
		w.d.Log.InfoContext(ctx, "players: сверка удалённых", "profiles", st.Profiles, "consents", st.Consents)
	}
	return nil
}

// ReconcileStats — итог сверки: удалено строк профилей и журнала согласий.
type ReconcileStats struct {
	Profiles, Consents int64
}

// ReconcileDeleted — R8: профили и журналы согласий пользователей со статусом deleted (identity_read_users), пачками по
// batch пользователей, каждая пачка — один DELETE без замка (у роли worker нет UPDATE, FOR UPDATE ей недоступен);
// проход по таблице — до пустой пачки. Подписчик players.profiles, удаливший те же строки параллельно, безвреден.
func ReconcileDeleted(ctx context.Context, pool *pgxpool.Pool, batch int) (ReconcileStats, error) {
	if batch < 1 || batch > ReconcileBatch {
		return ReconcileStats{}, fmt.Errorf("players/jobs: пачка сверки %d вне 1..%d", batch, ReconcileBatch)
	}
	q := playersdb.New(pool)
	lim := int32(batch)
	var st ReconcileStats
	for {
		n, err := q.DeleteDeletedProfiles(ctx, lim)
		if err != nil {
			return st, fmt.Errorf("players/jobs: сверка профилей: %w", err)
		}
		if n == 0 {
			break
		}
		st.Profiles += n
	}
	for {
		n, err := q.DeleteDeletedConsents(ctx, lim)
		if err != nil {
			return st, fmt.Errorf("players/jobs: сверка журнала согласий: %w", err)
		}
		if n == 0 {
			break
		}
		st.Consents += n
	}
	return st, nil
}
