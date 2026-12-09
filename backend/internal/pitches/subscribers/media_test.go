package subscribers_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/pitches/subscribers"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/testkit/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

var at = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// kit — пулы под ролью worker (подписчики доставляет воркер) и посев владельцем.
type kit struct {
	p    dbtest.Pools
	reg  *events.Registry
	city uuid.UUID
	user uuid.UUID
}

func newKit(t *testing.T) *kit {
	t.Helper()
	p := dbtest.NewPoolsAs(t, "worker")
	ctx := context.Background()
	reg, err := events.NewRegistry(subscribers.Subscriptions(subscribers.Deps{Log: slog.New(slog.DiscardHandler)})...)
	if err != nil {
		t.Fatal(err)
	}
	city, err := pitchestest.SeedCity(ctx, p.Owner, pitchestest.City{Code: "XA", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	user, err := pitchestest.SeedUser(ctx, p.Owner, "sub_author")
	if err != nil {
		t.Fatal(err)
	}
	return &kit{p: p, reg: reg, city: city, user: user}
}

func (k *kit) pitch(t *testing.T, p pitchestest.Pitch) uuid.UUID {
	t.Helper()
	p.CityID, p.By, p.Lat, p.Lon = k.city, k.user, 45.0, 41.9
	id, err := pitchestest.SeedPitch(context.Background(), k.p.Owner, p)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (k *kit) photo(t *testing.T, pitchID uuid.UUID) uuid.UUID {
	t.Helper()
	oid, err := pitchestest.SeedPhoto(context.Background(), k.p.Owner, pitchID, k.user, media.StateReady, at)
	if err != nil {
		t.Fatal(err)
	}
	return oid
}

func (k *kit) rows(t *testing.T, oid uuid.UUID) int {
	t.Helper()
	var n int
	if err := k.p.Owner.QueryRow(context.Background(), `SELECT count(*) FROM pitch_photos WHERE object_id = $1`,
		oid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// deliver — обработчик подписки pitches.photos на событие typ в транзакции доставки под ролью worker (как
// events.deliver: db.InTx на пуле воркера, tx — параметром).
func (k *kit) deliver(t *testing.T, typ string, payload any) error {
	t.Helper()
	sub, ok := k.reg.Get(subscribers.SubscriberPhotos, typ)
	if !ok {
		t.Fatalf("нет подписки %s на %s", subscribers.SubscriberPhotos, typ)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	env := events.Envelope{ID: uuid.Must(uuid.NewV7()), Type: typ, SchemaVersion: 1, AggregateType: media.AggregateObject,
		AggregateVersion: 3, OccurredAt: at, Payload: raw}
	return db.InTx(context.Background(), k.p.As, func(ctx context.Context, tx pgx.Tx) error {
		return sub.Handle(ctx, tx, env)
	})
}

func rejected(oid, pitchID uuid.UUID, ownerType string) media.ObjectRejectedPayload {
	return media.ObjectRejectedPayload{ObjectID: oid, Purpose: "pitch_photo", OwnerType: ownerType, OwnerID: pitchID,
		RejectCode: media.RejectContentRejected}
}

func takenDown(oid, pitchID uuid.UUID) media.ObjectPayload {
	return media.ObjectPayload{ObjectID: oid, Purpose: "pitch_photo", OwnerType: pitches.PhotoOwnerType, OwnerID: pitchID}
}

// Спека §3.5, §5.3 (ревью R1-I1): под ролью worker доставка media.object_rejected и media.object_taken_down берёт
// FOR UPDATE поля (колоночное UPDATE (updated_at)) — без 42501 — и удаляет строку pitch_photos; открытая жалоба на
// снятое фото уходит каскадом и под worker (DELETE жалоб нет ни у кого — ссылочный триггер от владельца; Task 6,
// ревью); повтор — без ошибки.
func TestPhotoSubscriber(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	pub := k.pitch(t, pitchestest.Pitch{Status: "published"})
	bad, gone, kept := k.photo(t, pub), k.photo(t, pub), k.photo(t, pub)
	if _, err := k.p.Owner.Exec(context.Background(), `INSERT INTO pitch_photo_reports (id, object_id, reporter_id,
		reason_code, comment, created_at) VALUES (gen_random_uuid(), $1, $2, 'people', 'Там дети', $3)`, gone, k.user, at); err != nil {
		t.Fatal(err)
	}

	for range 2 { // второй раз — повтор события: строки уже нет
		if err := k.deliver(t, media.EventObjectRejected, rejected(bad, pub, pitches.PhotoOwnerType)); err != nil {
			t.Fatalf("object_rejected: %v", err)
		}
		if err := k.deliver(t, media.EventObjectTakenDown, takenDown(gone, pub)); err != nil {
			t.Fatalf("object_taken_down: %v", err)
		}
	}
	if k.rows(t, bad) != 0 || k.rows(t, gone) != 0 {
		t.Fatal("строки отклонённого или снятого фото остались")
	}
	var reports int
	if err := k.p.Owner.QueryRow(context.Background(), `SELECT count(*) FROM pitch_photo_reports`).Scan(&reports); err != nil || reports != 0 {
		t.Fatalf("жалоб на снятое фото: %d %v", reports, err)
	}
	if k.rows(t, kept) != 1 {
		t.Fatal("чужая строка фото удалена")
	}
}

// Review Focus 3: чужой owner_type — без действий (R15); строки нет, поля нет, поле merged (фото сняты при слиянии) —
// без ошибки и без изменений; payload без object_id — ошибка (повтор River, а не тихий пропуск).
func TestPhotoSubscriberForeignAndMissing(t *testing.T) {
	t.Parallel()
	k := newKit(t)
	pub := k.pitch(t, pitchestest.Pitch{Status: "published"})
	merged := k.pitch(t, pitchestest.Pitch{Status: "merged", MergedInto: pub, Reviewed: true})
	ph := k.photo(t, pub)

	for name, c := range map[string]struct {
		typ     string
		payload any
	}{
		"чужой owner_type":  {media.EventObjectRejected, rejected(ph, pub, "catalog_item")},
		"нет строки":        {media.EventObjectTakenDown, takenDown(uuid.New(), pub)},
		"нет поля":          {media.EventObjectRejected, rejected(uuid.New(), uuid.New(), pitches.PhotoOwnerType)},
		"поле merged":       {media.EventObjectTakenDown, takenDown(uuid.New(), merged)},
		"фото другого поля": {media.EventObjectTakenDown, takenDown(ph, merged)},
	} {
		if err := k.deliver(t, c.typ, c.payload); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if k.rows(t, ph) != 1 {
			t.Fatalf("%s: строка фото тронута", name)
		}
	}
	if err := k.deliver(t, media.EventObjectRejected, map[string]any{"owner_type": pitches.PhotoOwnerType,
		"owner_id": pub}); err == nil {
		t.Fatal("payload без object_id принят")
	}
}

// Подписки: pitches.photos на оба события снятия, каждое событие.
func TestSubscriptions(t *testing.T) {
	t.Parallel()
	subs := subscribers.Subscriptions(subscribers.Deps{Log: slog.New(slog.DiscardHandler)})
	if len(subs) != 2 {
		t.Fatalf("подписки: %+v", subs)
	}
	for i, typ := range []string{media.EventObjectRejected, media.EventObjectTakenDown} {
		if s := subs[i]; s.Subscriber != "pitches.photos" || s.EventType != typ || s.Delivery != events.EveryEvent ||
			s.Handle == nil {
			t.Fatalf("подписка %d: %+v", i, s)
		}
	}
}
