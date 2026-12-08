package pitches_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/media/intx"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/blob"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/ratelimit"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
)

// testNow — часы сценариев (UTC, без дробей секунды: сравнение с timestamptz без округлений).
var testNow = time.Date(2026, 12, 4, 18, 40, 0, 0, time.UTC)

// center — центр города env (pitchestest.City по умолчанию).
var center = domain.Point{Lat: 45.0, Lon: 41.9}

// env — сервис под ролью прода (api или admin) на своём клоне базы: owner — посев и проверки.
type env struct {
	owner   *pgxpool.Pool
	as      *pgxpool.Pool
	clock   *clocktest.Fake
	media   media.Service
	mediaTx *intx.Tx
	inbox   blob.Store // входящее хранилища в памяти: «загрузка по билету» — Put по upload_id
	city    uuid.UUID  // город включённой страны XA, валюта RUB, центр center
}

func newEnv(t *testing.T) *env {
	t.Helper()
	return newEnvAs(t, "api")
}

// newEnvAs — env под ролью прода role (api — сервис игрока, admin — админские сценарии).
func newEnvAs(t *testing.T, role string) *env {
	t.Helper()
	p := dbtest.NewPoolsAs(t, role)
	clk := clocktest.New(testNow)
	// хранилище в памяти (билеты, HEAD входящего, чтения) и intx на том же пуле с клиентом River только для вставки;
	// цель — боевая pitches.Purpose(); mediatest модулю недоступен (archtest)
	signer, err := blob.NewDevSigner([]byte("pitches-test-dev-sign-key-0123456789"), mediaBaseURL, clk)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := media.NewRegistry(pitches.Purpose())
	if err != nil {
		t.Fatal(err)
	}
	buckets := blob.NewMemoryBuckets()
	log := slog.New(slog.DiscardHandler)
	ms, err := media.New(media.Deps{Pool: p.As, Clock: clk, Registry: reg,
		Blob: blob.Opened{Buckets: buckets, Presigner: signer, Purger: blob.NoopPurger{}, Dev: signer,
			PublicBaseURL: mediaBaseURL + "/_media/pub/", Available: true},
		Limiter: ratelimit.NewPG(p.As, clk, ratelimit.Players), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	ins, err := river.NewClient(riverpgxv5.New(p.As), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	mtx, err := intx.New(intx.Deps{Clock: clk, Registry: reg, River: ins, PublicBaseURL: mediaBaseURL + "/_media/pub/",
		Log: log})
	if err != nil {
		t.Fatal(err)
	}
	e := &env{owner: p.Owner, as: p.As, clock: clk, media: ms, mediaTx: mtx, inbox: buckets.In}
	e.city = e.seedCity(t, pitchestest.City{Code: "XA", Enabled: true})
	return e
}

type svcOpt func(*pitches.Deps)

func withAccess(a ...pitches.PitchAccess) svcOpt { return func(d *pitches.Deps) { d.PitchAccess = a } }

// noStorage — media в режиме none (Available = false; билет и «завершить» — 503, как media.service), чтения — как у
// настоящего.
type noStorage struct{ media.Service }

func (noStorage) Available() bool { return false }

func (noStorage) NewUpload(context.Context, string, media.OwnerRef, media.Uploader, media.Declared) (media.Ticket, error) {
	return media.Ticket{}, media.ErrUnavailable
}

func (noStorage) ConfirmUpload(context.Context, uuid.UUID, media.OwnerRef, media.Uploader) error {
	return media.ErrUnavailable
}

func withoutStorage() svcOpt {
	return func(d *pitches.Deps) { d.Media = noStorage{d.Media} }
}

func (e *env) svc(opts ...svcOpt) pitches.Service {
	d := pitches.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), Media: e.media, MediaTx: e.mediaTx}
	for _, o := range opts {
		o(&d)
	}
	return pitches.New(d)
}

func (e *env) seedCity(t *testing.T, c pitchestest.City) uuid.UUID {
	t.Helper()
	id, err := pitchestest.SeedCity(context.Background(), e.owner, c)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) district(t *testing.T, city uuid.UUID, name string) uuid.UUID {
	t.Helper()
	id, err := pitchestest.SeedDistrict(context.Background(), e.owner, city, name)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// captain — игрок с допуском капитана в городе env.
func (e *env) captain(t *testing.T, nick string) *auth.Principal {
	t.Helper()
	return e.captainIn(t, nick, e.city)
}

func (e *env) captainIn(t *testing.T, nick string, city uuid.UUID) *auth.Principal {
	t.Helper()
	p, err := pitchestest.SeedCaptain(context.Background(), e.owner, nick, city)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// player — игрок без допуска.
func (e *env) player(t *testing.T, nick string) *auth.Principal {
	t.Helper()
	uid, err := pitchestest.SeedUser(context.Background(), e.owner, nick)
	if err != nil {
		t.Fatal(err)
	}
	return &auth.Principal{UserID: uid, Status: "active"}
}

// restricted — копия p с санкцией captain.
func restricted(p *auth.Principal) *auth.Principal {
	c := *p
	c.Restrictions = []string{"captain"}
	return &c
}

func (e *env) pitch(t *testing.T, p pitchestest.Pitch) uuid.UUID {
	t.Helper()
	if p.CityID == uuid.Nil {
		p.CityID = e.city
	}
	if p.Lat == 0 && p.Lon == 0 {
		p.Lat, p.Lon = center.Lat, center.Lon
	}
	id, err := pitchestest.SeedPitch(context.Background(), e.owner, p)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// mediaBaseURL — адрес хранилища в памяти тестов.
const mediaBaseURL = "http://media.test"

// photo — фото поля (pitchestest.SeedPhoto): объект media в состоянии st и строка pitch_photos; id объекта.
func (e *env) photo(t *testing.T, pitchID, by uuid.UUID, st media.State, at time.Time) uuid.UUID {
	t.Helper()
	oid, err := pitchestest.SeedPhoto(context.Background(), e.owner, pitchID, by, st, at)
	if err != nil {
		t.Fatal(err)
	}
	return oid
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

// outboxEvent — событие outbox агрегата.
type outboxEvent struct {
	Type    string
	Version int64
	Payload map[string]any
}

func (e *env) events(t *testing.T, aggregateID uuid.UUID) []outboxEvent {
	t.Helper()
	rows, err := e.owner.Query(context.Background(), `SELECT event_type, aggregate_version, payload FROM outbox
		WHERE aggregate_id = $1 ORDER BY aggregate_version`, aggregateID)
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

// problem — ответ клиенту; не ProblemError — Fatal.
func problem(t *testing.T, err error) httpx.Problem {
	t.Helper()
	pe, ok := errors.AsType[httpx.ProblemError](err)
	if !ok {
		t.Fatalf("ошибка %v — не ProblemError", err)
	}
	return pe.Problem()
}

// wantCode — ошибка с кодом code и статусом status.
func wantCode(t *testing.T, err error, status int, code string) {
	t.Helper()
	if err == nil {
		t.Fatalf("нет ошибки, ждали %d %s", status, code)
	}
	if p := problem(t, err); p.Status != status || p.Code != code {
		t.Fatalf("ответ %d %s, ждали %d %s", p.Status, p.Code, status, code)
	}
}

// wantField — 422 validation.failed по одному полю body.<field> с правилом rule.
func wantField(t *testing.T, err error, field, rule string) {
	t.Helper()
	p := problem(t, err)
	if p.Status != http.StatusUnprocessableEntity || p.Code != httpx.CodeValidationFailed || len(p.Errors) != 1 ||
		p.Errors[0].Field != "body."+field || p.Errors[0].Code != rule {
		t.Fatalf("ответ %+v, ждали 422 validation.failed body.%s %s", p, field, rule)
	}
}

// fields — годные поля нового поля в точке at.
func fields(at domain.Point) domain.Fields {
	return domain.Fields{Name: "Школа №25, коробка", Address: "ул. Ленина, 25", Location: at,
		Surface: domain.SurfaceArtificial, Kind: domain.KindOutdoor, Formats: []domain.Format{domain.Format5x5},
		Bookable: true}
}

// north — точка в d метрах к северу от p по сфере домена (гаверсинус: вдоль меридиана расстояние = R·Δφ).
func north(p domain.Point, d float64) domain.Point {
	const earthRadiusM = 6_371_008.8
	return domain.Point{Lat: p.Lat + d/earthRadiusM*180/math.Pi, Lon: p.Lon}
}

func ptr[T any](v T) *T { return &v }

// deref — значение указателя для сообщений (nil — "<nil>").
func deref[T any](p *T) any {
	if p == nil {
		return "<nil>"
	}
	return *p
}
