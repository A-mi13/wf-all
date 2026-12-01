package players_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/players"
	"wf/backend/internal/players/playerstest"
)

// testNow — часы сценариев (UTC, без дробей секунды: сравнение с timestamptz без округлений).
var testNow = time.Date(2026, 12, 1, 18, 40, 0, 0, time.UTC)

const consentV = "2026-12-01"

// env — сервис под ролью api на своём клоне базы: owner — посев и проверки.
type env struct {
	owner *pgxpool.Pool
	as    *pgxpool.Pool
	clock *clocktest.Fake
	city  uuid.UUID // город включённой страны XQ (порог 18)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	p := dbtest.NewPoolsAs(t, "api")
	e := &env{owner: p.Owner, as: p.As, clock: clocktest.New(testNow)}
	e.city = e.seedCity(t, playerstest.City{Code: "XQ", Majority: 18, Enabled: true})
	return e
}

type svcOpt func(*players.Deps)

func withAccess(a ...players.CardAccess) svcOpt {
	return func(d *players.Deps) { d.CardAccess = a }
}

func withConsent(c players.ConsentText) svcOpt { return func(d *players.Deps) { d.Consent = c } }

func withOrigin(o string) svcOpt { return func(d *players.Deps) { d.WebOrigin = o } }

func (e *env) svc(opts ...svcOpt) players.Service {
	d := players.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as),
		Consent: players.ConsentText{Version: consentV, URL: "https://example.com/consent"}}
	for _, o := range opts {
		o(&d)
	}
	return players.New(d)
}

func (e *env) seedCity(t *testing.T, c playerstest.City) uuid.UUID {
	t.Helper()
	id, err := playerstest.SeedCity(context.Background(), e.owner, c)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// user — игрок в городе env (взрослый: 2000-01-01).
func (e *env) user(t *testing.T, nick string) uuid.UUID {
	t.Helper()
	return e.seedUser(t, playerstest.User{Nickname: nick, CityID: e.city})
}

func (e *env) seedUser(t *testing.T, u playerstest.User) uuid.UUID {
	t.Helper()
	id, err := playerstest.SeedUser(context.Background(), e.owner, u)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) profile(t *testing.T, uid uuid.UUID, p playerstest.Profile) {
	t.Helper()
	if err := playerstest.SeedProfile(context.Background(), e.owner, uid, p); err != nil {
		t.Fatal(err)
	}
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.owner.Exec(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (e *env) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := e.owner.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// outboxEvent — событие outbox игрока.
type outboxEvent struct {
	Type    string
	Version int64
	Payload map[string]any
}

func (e *env) events(t *testing.T, uid uuid.UUID) []outboxEvent {
	t.Helper()
	rows, err := e.owner.Query(context.Background(), `SELECT event_type, aggregate_version, payload FROM outbox
		WHERE aggregate_id = $1 ORDER BY aggregate_version`, uid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []outboxEvent
	for rows.Next() {
		var ev outboxEvent
		var raw []byte
		if err := rows.Scan(&ev.Type, &ev.Version, &raw); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &ev.Payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// consents — действия журнала согласий игрока по порядку записи.
func (e *env) consents(t *testing.T, uid uuid.UUID) []string {
	t.Helper()
	rows, err := e.owner.Query(context.Background(), `SELECT action FROM player_public_consents WHERE user_id = $1
		ORDER BY id`, uid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var a string
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

// failOutbox — сбой публикации события type (триггер на outbox): «падение после всего, кроме события».
func (e *env) failOutbox(t *testing.T, eventType string) {
	t.Helper()
	e.exec(t, `CREATE FUNCTION test_fail_outbox() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'test: outbox'; END $$`)
	e.exec(t, `CREATE TRIGGER test_fail_outbox BEFORE INSERT ON outbox FOR EACH ROW
		WHEN (NEW.event_type = '`+eventType+`') EXECUTE FUNCTION test_fail_outbox()`)
}

// fieldProblem — 422 validation.failed по полю; иначе Fatal.
func fieldProblem(t *testing.T, err error) httpx.FieldError {
	t.Helper()
	pe, ok := errors.AsType[httpx.ProblemError](err)
	if !ok {
		t.Fatalf("ошибка %v — не ProblemError", err)
	}
	p := pe.Problem()
	if p.Status != http.StatusUnprocessableEntity || p.Code != httpx.CodeValidationFailed || len(p.Errors) != 1 {
		t.Fatalf("ответ %+v, ждали 422 validation.failed с одним полем", p)
	}
	return p.Errors[0]
}

func ptr[T any](v T) *T { return &v }
