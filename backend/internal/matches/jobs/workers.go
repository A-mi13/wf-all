// Package jobs — задачи matches у воркера. Сборка — cmd/internal/workerhost, периодика — у обоих бинарников, которые
// могут стать лидером River (workerhost и cmd/admin-api).
package jobs

import (
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"wf/backend/internal/matches/internal/tasks"
	"wf/backend/internal/platform/clock"
)

// WorkerDeps — зависимости исполнителей matches у воркера: пул роли worker, журнал, часы и клиент River только для вставки.
type WorkerDeps struct {
	Pool  *pgxpool.Pool
	Log   *slog.Logger
	Clock clock.Clock
	River tasks.Inserter
}

// AddWorkers — исполнители matches. Видов пока нет: новый вид — вместе со строкой в queue.WorkerKinds (страж
// TestWorkerKinds).
func AddWorkers(*river.Workers, WorkerDeps) error { return nil }
