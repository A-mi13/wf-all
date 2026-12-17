// Package subscribers — подписчики teams на события других модулей (спека teams §3.15). Регистрирует их воркер:
// cmd/internal/workerhost.Subscriptions.
package subscribers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/app"
)

// SubscriberMembers — подписчик удаления аккаунта (имя — ключ event_inbox и --subscriber переигровки; не менять).
const SubscriberMembers = "teams.members"

var errPayload = errors.New("teams/subscribers: identity.user_deleted без user_id")

// Deps — зависимости подписчиков: журнал воркера (итог — только числа), часы (nil — clock.System).
type Deps struct {
	Log   *slog.Logger
	Clock clock.Clock
}

// Subscriptions — подписки teams: удаление аккаунта (identity.user_deleted, каждое событие).
func Subscriptions(d Deps) []events.Subscription {
	c := d.Clock
	if c == nil {
		c = clock.System
	}
	return append([]events.Subscription{{Subscriber: SubscriberMembers, EventType: identity.EventUserDeleted,
		Delivery: events.EveryEvent, Handle: userDeleted(d.Log, c)}}, captaincySubscriptions(d.Log, c)...)
}

// userDeleted — спека §3.15, часть 1 (Р61): app.AccountDeleted в транзакции доставки; команды, где он капитан, — план 2.
// Повтор безвреден: второй проход ничего не находит.
func userDeleted(log *slog.Logger, c clock.Clock) events.Handler {
	return func(ctx context.Context, tx pgx.Tx, e events.Envelope) error {
		var p identity.UserPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return fmt.Errorf("teams/subscribers: identity.user_deleted: %w", err)
		}
		if p.UserID == uuid.Nil {
			return errPayload
		}
		left, err := app.AccountDeleted(ctx, tx, p.UserID, c.Now())
		if err != nil {
			return err
		}
		if log != nil && left > 0 {
			log.InfoContext(ctx, "teams: аккаунт удалён", "event_id", e.ID, "memberships_left", left)
		}
		return nil
	}
}
