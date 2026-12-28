// Package subscribers — подписчики matches на события других модулей. Регистрирует их воркер:
// cmd/internal/workerhost.Subscriptions.
package subscribers

import (
	"log/slog"

	"wf/backend/internal/matches/internal/tasks"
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

// Subscriptions — подписки matches; пока пусто.
func Subscriptions(Deps) []events.Subscription { return nil }
