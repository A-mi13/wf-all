// Package subscribers — подписчики pitches на события других модулей (спека pitches §3.5, §10.4). Регистрирует их
// воркер: cmd/internal/workerhost.Subscriptions.
package subscribers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/events"
)

// SubscriberPhotos — подписчик снятия и отклонения фото поля (имя — ключ event_inbox и --subscriber переигровки; не
// менять).
const SubscriberPhotos = "pitches.photos"

var errPayload = errors.New("pitches/subscribers: событие media без object_id или owner_id")

// Deps — зависимости подписчиков: журнал воркера (итог — только id и числа).
type Deps struct {
	Log *slog.Logger
}

// Subscriptions — подписки pitches: media.object_rejected и media.object_taken_down (снято из другого места, например
// moderation), каждое событие.
func Subscriptions(d Deps) []events.Subscription {
	h := photoEnded(d.Log)
	return []events.Subscription{
		{Subscriber: SubscriberPhotos, EventType: media.EventObjectRejected, Delivery: events.EveryEvent, Handle: h},
		{Subscriber: SubscriberPhotos, EventType: media.EventObjectTakenDown, Delivery: events.EveryEvent, Handle: h},
	}
}

// ownerPayload — общая часть payload media.object_rejected и media.object_taken_down.
type ownerPayload struct {
	ObjectID  uuid.UUID `json:"object_id"`
	OwnerType string    `json:"owner_type"`
	OwnerID   uuid.UUID `json:"owner_id"`
}

// photoEnded — спека §3.5: объект фото стал конечным (отклонён воркером или снят) — строка pitch_photos удаляется в
// транзакции доставки: FOR UPDATE поля-владельца отдельным оператором (§3.13; у worker — колоночное UPDATE
// (updated_at), grants.sql) → DELETE строки этого поля по object_id. Чужой owner_type — без действий (R15); поля или
// строки нет (поле слито — фото сняты при слиянии, повтор события) — без изменений. Объект уже конечный — media/intx
// не зовётся.
func photoEnded(log *slog.Logger) events.Handler {
	return func(ctx context.Context, tx pgx.Tx, e events.Envelope) error {
		var p ownerPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return fmt.Errorf("pitches/subscribers: %s: %w", e.Type, err)
		}
		if p.OwnerType != domain.PhotoOwnerType {
			return nil
		}
		if p.ObjectID == uuid.Nil || p.OwnerID == uuid.Nil {
			return errPayload
		}
		q := pitchesdb.New(tx)
		if _, err := q.LockPitch(ctx, p.OwnerID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return fmt.Errorf("pitches/subscribers: замок поля: %w", err)
		}
		n, err := q.DeleteEndedPhoto(ctx, pitchesdb.DeleteEndedPhotoParams{ObjectID: p.ObjectID, PitchID: p.OwnerID})
		if err != nil {
			return fmt.Errorf("pitches/subscribers: удаление фото: %w", err)
		}
		if log != nil && n > 0 {
			log.InfoContext(ctx, "pitches: фото поля снято", "event_id", e.ID, "event_type", e.Type,
				"object_id", p.ObjectID, "pitch_id", p.OwnerID)
		}
		return nil
	}
}
