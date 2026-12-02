package subscribers_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/players/playerstest"
	"wf/backend/internal/players/subscribers"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

// seedPlayer — игрок с профилем и двумя строками журнала согласий (granted, revoked); id.
func seedPlayer(t *testing.T, p dbtest.Pools, nick string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	uid, err := playerstest.SeedUser(ctx, p.Owner, playerstest.User{Nickname: nick})
	if err != nil {
		t.Fatal(err)
	}
	if err := playerstest.SeedProfile(ctx, p.Owner, uid, playerstest.Profile{Primary: "MID"}); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Owner.Exec(ctx, `INSERT INTO player_public_consents (id, user_id, action, consent_version,
		public_fields, client_kind, created_at)
		VALUES ($1, $3, 'granted', 'v1', '{}', 'web', now()), ($2, $3, 'revoked', NULL, '{}', 'mobile', now())`,
		uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7()), uid); err != nil {
		t.Fatal(err)
	}
	return uid
}

// rows — строк профиля и журнала согласий игрока (пулом владельца).
func rows(t *testing.T, p dbtest.Pools, uid uuid.UUID) (profiles, consents int) {
	t.Helper()
	if err := p.Owner.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM player_profiles WHERE user_id = $1),
		(SELECT count(*) FROM player_public_consents WHERE user_id = $1)`, uid).Scan(&profiles, &consents); err != nil {
		t.Fatal(err)
	}
	return profiles, consents
}

// envelope — identity.user_deleted, как его получает подписчик (payload — JSON конструктора identity).
func envelope(t *testing.T, ev events.Event) events.Envelope {
	t.Helper()
	raw, err := json.Marshal(ev.Payload)
	if err != nil {
		t.Fatal(err)
	}
	return events.Envelope{ID: uuid.Must(uuid.NewV7()), Type: ev.Type, SchemaVersion: ev.SchemaVersion,
		AggregateType: ev.AggregateType, AggregateID: ev.AggregateID, AggregateVersion: ev.AggregateVersion, Payload: raw}
}

// §3.8, R8: identity.user_deleted → в транзакции доставки под ролью worker удалены профиль и журнал согласий игрока
// (анонимизация identity игровые поля больше не стирает — передача ревью Task 2); чужой игрок не тронут; повтор события —
// без ошибки; payload без user_id — ошибка, ничего не удалено.
func TestSubscriberDeletesProfileAndConsents(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	ctx := context.Background()
	user, other := seedPlayer(t, p, "gone_player"), seedPlayer(t, p, "kept_player")

	reg, err := events.NewRegistry(subscribers.Subscriptions(subscribers.Deps{Log: slog.New(slog.DiscardHandler)})...)
	if err != nil {
		t.Fatal(err)
	}
	sub, ok := reg.Get(subscribers.SubscriberProfiles, identity.EventUserDeleted)
	if !ok || sub.Delivery != events.EveryEvent || subscribers.SubscriberProfiles != "players.profiles" {
		t.Fatalf("подписка players.profiles на identity.user_deleted: %+v, %v", sub, ok)
	}
	deliver := func(e events.Envelope) error {
		return db.InTx(ctx, p.As, func(ctx context.Context, tx pgx.Tx) error { return sub.Handle(ctx, tx, e) })
	}

	if err := deliver(envelope(t, identity.UserDeleted(identity.UserRef{ID: uuid.Nil, Version: 3}))); err == nil {
		t.Fatal("payload без user_id принят")
	}
	if pr, c := rows(t, p, user); pr != 1 || c != 2 {
		t.Fatalf("после ошибки payload: профилей %d, согласий %d — ждали 1 и 2", pr, c)
	}
	broken := envelope(t, identity.UserDeleted(identity.UserRef{ID: user, Version: 3}))
	broken.Payload = json.RawMessage(`{"user_id":`)
	if err := deliver(broken); err == nil {
		t.Fatal("битый payload принят")
	}

	for version := int64(5); version <= 6; version++ { // второе событие (другой id) — без ошибки
		if err := deliver(envelope(t, identity.UserDeleted(identity.UserRef{ID: user, Version: version}))); err != nil {
			t.Fatalf("доставка v%d: %v", version, err)
		}
		if pr, c := rows(t, p, user); pr != 0 || c != 0 {
			t.Fatalf("v%d: профилей %d, согласий %d — ждали 0", version, pr, c)
		}
		if pr, c := rows(t, p, other); pr != 1 || c != 2 {
			t.Fatalf("v%d: чужой игрок тронут: профилей %d, согласий %d", version, pr, c)
		}
	}
}
