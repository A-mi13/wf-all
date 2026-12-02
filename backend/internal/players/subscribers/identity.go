// Package subscribers — подписчики players на события других модулей (спека players §3.8). Регистрирует их воркер:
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
	"wf/backend/internal/platform/events"
	"wf/backend/internal/players/internal/store/playersdb"
)

// SubscriberProfiles — подписчик удаления аккаунта (имя — ключ event_inbox и --subscriber переигровки; не менять).
const SubscriberProfiles = "players.profiles"

var errPayload = errors.New("players/subscribers: identity.user_deleted без user_id")

// Deps — зависимости подписчиков: журнал воркера (итог — только числа).
type Deps struct {
	Log *slog.Logger
}

// Subscriptions — подписки players: удаление аккаунта (identity.user_deleted, каждое событие).
func Subscriptions(d Deps) []events.Subscription {
	return []events.Subscription{{Subscriber: SubscriberProfiles, EventType: identity.EventUserDeleted,
		Delivery: events.EveryEvent, Handle: userDeleted(d.Log)}}
}

// userDeleted — §3.8: в транзакции доставки удаляются профиль и журнал согласий игрока (анонимизация identity игровых
// полей не касается). Повтор безвреден: второй проход ничего не находит; то же делает сверка players.reconcile_deleted.
func userDeleted(log *slog.Logger) events.Handler {
	return func(ctx context.Context, tx pgx.Tx, e events.Envelope) error {
		var p identity.UserPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return fmt.Errorf("players/subscribers: identity.user_deleted: %w", err)
		}
		if p.UserID == uuid.Nil {
			return errPayload
		}
		q := playersdb.New(tx)
		consents, err := q.DeleteUserConsents(ctx, p.UserID)
		if err != nil {
			return fmt.Errorf("players/subscribers: журнал согласий: %w", err)
		}
		profiles, err := q.DeleteUserProfile(ctx, p.UserID)
		if err != nil {
			return fmt.Errorf("players/subscribers: профиль: %w", err)
		}
		if log != nil && (profiles > 0 || consents > 0) {
			log.InfoContext(ctx, "players: аккаунт удалён", "event_id", e.ID, "profiles_deleted", profiles,
				"consents_deleted", consents)
		}
		return nil
	}
}
