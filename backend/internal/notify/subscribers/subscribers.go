// Package subscribers — подписчики notify на события других модулей. Регистрирует их воркер:
// cmd/internal/workerhost.Subscriptions.
package subscribers

import (
	"log/slog"

	"wf/backend/internal/notify/internal/tasks"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/events"
)

// Deps — зависимости подписчиков: журнал воркера, часы и клиент River только для вставки (задачи — в транзакции
// доставки).
type Deps struct {
	Log   *slog.Logger
	Clock clock.Clock
	River tasks.Inserter
}

// Subscriptions — подписки notify; пока пусто.
func Subscriptions(Deps) []events.Subscription { return nil }
