package subscribers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/app"
)

// SubscriberCaptaincy — подписчик капитанства на события identity (план teams 2, R14; имя — ключ event_inbox и
// --subscriber переигровки; не менять).
const SubscriberCaptaincy = "teams.captaincy"

var errEmptyID = errors.New("teams/subscribers: в событии identity пустой id")

// captaincySubscriptions — teams.captaincy (R14, спека §3.10 п. 3, §3.11), каждое событие (EveryEvent), в транзакции
// доставки под ролью worker: события аккаунта — пересчёт команд, где он капитан (user_deleted — ещё и журнал согласий,
// F3); допуск выдан — доведение передач заявки и пересчёт команд города; допуск отозван — пересчёт команд города;
// заявка отклонена или отозвана — передачи заявки rejected или failed. Повтор — без изменений.
func captaincySubscriptions(log *slog.Logger, c clock.Clock) []events.Subscription {
	sub := func(typ string, h func(ctx context.Context, tx pgx.Tx, raw json.RawMessage, now time.Time) error) events.Subscription {
		return events.Subscription{Subscriber: SubscriberCaptaincy, EventType: typ, Delivery: events.EveryEvent,
			Handle: func(ctx context.Context, tx pgx.Tx, e events.Envelope) error {
				if err := h(ctx, tx, e.Payload, c.Now()); err != nil {
					return fmt.Errorf("teams/subscribers: %s: %w", e.Type, err)
				}
				return nil
			}}
	}
	userChanged := func(ctx context.Context, tx pgx.Tx, raw json.RawMessage, now time.Time) error {
		var p identity.UserPayload
		if err := decode(raw, &p, &p.UserID); err != nil {
			return err
		}
		return app.OnUserChanged(ctx, tx, p.UserID, now)
	}
	return []events.Subscription{
		sub(identity.EventRestrictionsChanged, userChanged),
		sub(identity.EventUserDeletionScheduled, userChanged),
		sub(identity.EventUserDeletionCancelled, userChanged),
		sub(identity.EventUserDeleted, func(ctx context.Context, tx pgx.Tx, raw json.RawMessage, now time.Time) error {
			var p identity.UserPayload
			if err := decode(raw, &p, &p.UserID); err != nil {
				return err
			}
			n, err := app.CaptainAccountDeleted(ctx, tx, p.UserID, now)
			if err == nil && log != nil && n > 0 {
				log.InfoContext(ctx, "teams: журнал согласий удалённого капитана стёрт", "consents", n)
			}
			return err
		}),
		sub(identity.EventCaptainPermitGranted, func(ctx context.Context, tx pgx.Tx, raw json.RawMessage,
			now time.Time,
		) error {
			var p identity.CaptainPermitPayload
			if err := decode(raw, &p, &p.UserID, &p.CityID, &p.ApplicationID); err != nil {
				return err
			}
			return app.OnPermitGranted(ctx, tx, p.ApplicationID, p.UserID, p.CityID, now)
		}),
		sub(identity.EventCaptainPermitRevoked, func(ctx context.Context, tx pgx.Tx, raw json.RawMessage,
			now time.Time,
		) error {
			var p identity.CaptainPermitPayload
			if err := decode(raw, &p, &p.UserID, &p.CityID); err != nil {
				return err
			}
			return app.OnPermitChanged(ctx, tx, p.UserID, p.CityID, now)
		}),
		sub(identity.EventCaptainApplicationDecided, func(ctx context.Context, tx pgx.Tx, raw json.RawMessage,
			now time.Time,
		) error {
			var p identity.CaptainApplicationDecidedPayload
			if err := decode(raw, &p, &p.ApplicationID); err != nil {
				return err
			}
			if p.Decision != app.TransferRejected {
				return nil // одобрение доводит captain_permit_granted той же транзакции identity
			}
			return app.OnApplicationClosed(ctx, tx, p.ApplicationID, app.TransferRejected, "", now)
		}),
		sub(identity.EventCaptainApplicationWithdrawn, func(ctx context.Context, tx pgx.Tx, raw json.RawMessage,
			now time.Time,
		) error {
			var p identity.CaptainApplicationPayload
			if err := decode(raw, &p, &p.ApplicationID); err != nil {
				return err
			}
			return app.OnApplicationClosed(ctx, tx, p.ApplicationID, app.TransferFailed,
				app.FailureApplicationWithdrawn, now)
		}),
	}
}

// decode — payload события в v; каждый из required — непустой id (иначе errEmptyID: повтор, затем «мёртвая» задача).
func decode(raw json.RawMessage, v any, required ...*uuid.UUID) error {
	if err := json.Unmarshal(raw, v); err != nil {
		return err
	}
	for _, id := range required {
		if *id == uuid.Nil {
			return errEmptyID
		}
	}
	return nil
}
