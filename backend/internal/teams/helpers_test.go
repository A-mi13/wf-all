package teams_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/keys"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// testNow — часы сценариев (UTC, без дробей секунды: сравнение с timestamptz без округлений).
var testNow = time.Date(2026, 12, 14, 18, 30, 0, 0, time.UTC)

// consentV1 — текст согласия капитана в конфиге тестов (R6).
var consentV1 = teams.ConsentText{Version: "2026-12-09", URL: "https://wf.example/legal/captain"}

// env — сервис под ролью api на своём клоне базы: owner — посев и проверки.
type env struct {
	owner *pgxpool.Pool
	as    *pgxpool.Pool
	clock *clocktest.Fake
	city  uuid.UUID // город включённой страны XA (min_signup_age 14, совершеннолетие 18)
	ring  *keys.Ring
	idtx  *intx.Tx // обязательный Deps.Identity (порты условий — разрешают всё)
}

func newEnv(t *testing.T) *env {
	t.Helper()
	p := dbtest.NewPoolsAs(t, "api")
	e := &env{owner: p.Owner, as: p.As, clock: clocktest.New(testNow), ring: teamstest.TestRing(t)}
	e.city = e.seedCity(t, teamstest.City{Code: "XA", Enabled: true})
	e.idtx = teamstest.Identity(t, e.as, e.clock)
	return e
}

// svc — сервис с текстом согласия consentV1.
func (e *env) svc() teams.Service { return e.svcWith(consentV1) }

func (e *env) svcWith(c teams.ConsentText) teams.Service {
	return teams.New(teams.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), Consent: c, InviteKeys: e.ring,
		WebOrigin: "https://wf.example", Identity: e.idtx})
}

func (e *env) seedCity(t *testing.T, c teamstest.City) uuid.UUID {
	t.Helper()
	id, err := teamstest.SeedCity(context.Background(), e.owner, c)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// user — игрок города env (взрослый, 30 лет) с заполненным профилем; u — поверх умолчаний.
func (e *env) user(t *testing.T, u teamstest.User) uuid.UUID {
	t.Helper()
	if u.Birth.IsZero() {
		u.Birth = teamstest.Born(30)
	}
	uid, err := teamstest.SeedUser(context.Background(), e.owner, u)
	if err != nil {
		t.Fatal(err)
	}
	if err := teamstest.SeedProfile(context.Background(), e.owner, uid, true, false); err != nil {
		t.Fatal(err)
	}
	return uid
}

// player — взрослый игрок города env.
func (e *env) player(t *testing.T, nick string) uuid.UUID {
	t.Helper()
	return e.user(t, teamstest.User{Nick: nick, CityID: e.city})
}

// captain — взрослый игрок города env с живым допуском в нём.
func (e *env) captain(t *testing.T, nick string) uuid.UUID {
	t.Helper()
	uid := e.player(t, nick)
	e.permit(t, uid, e.city)
	return uid
}

func (e *env) permit(t *testing.T, uid, city uuid.UUID) {
	t.Helper()
	if err := teamstest.SeedPermit(context.Background(), e.owner, uid, city); err != nil {
		t.Fatal(err)
	}
}

// team — команда посевом (город env по умолчанию).
func (e *env) team(t *testing.T, tm teamstest.Team) uuid.UUID {
	t.Helper()
	if tm.CityID == uuid.Nil {
		tm.CityID = e.city
	}
	id, err := teamstest.SeedTeam(context.Background(), e.owner, tm)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) member(t *testing.T, teamID, uid uuid.UUID, role string) {
	t.Helper()
	if _, err := teamstest.SeedMember(context.Background(), e.owner, teamID, uid, role); err != nil {
		t.Fatal(err)
	}
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.owner.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (e *env) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.owner.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// createIn — тело createTeam: 7x7, лимит 10, выбор «показывать» текущей версии.
func createIn(name string) teams.CreateInput {
	return teams.CreateInput{Name: name, Settings: teams.Settings{Format: "7x7", RosterLimit: 10},
		Visibility: &teams.VisibilityInput{Visible: true, TextVersion: consentV1.Version}}
}

// create — команда через сервис; падение теста на ошибке.
func (e *env) create(t *testing.T, s teams.Service, uid uuid.UUID, in teams.CreateInput) teams.Team {
	t.Helper()
	tm, err := s.Create(context.Background(), uid, in, "ru")
	if err != nil {
		t.Fatalf("create %q: %v", in.Name, err)
	}
	return tm
}

// problem — ответ клиенту ошибки (ProblemError); не ProblemError — Status 500.
func problem(err error) httpx.Problem {
	if pe, ok := errors.AsType[httpx.ProblemError](err); ok {
		return pe.Problem()
	}
	return httpx.Problem{Status: http.StatusInternalServerError}
}

// wantCode — ошибка — ответ status с кодом code (и полем field/rule, если заданы).
func wantCode(t *testing.T, err error, status int, code string) httpx.Problem {
	t.Helper()
	p := problem(err)
	if p.Status != status || p.Code != code {
		t.Fatalf("ответ %d %q (%v), ждали %d %q", p.Status, p.Code, err, status, code)
	}
	return p
}

// wantField — 422 validation.failed по полю field с правилом rule.
func wantField(t *testing.T, err error, field, rule string) {
	t.Helper()
	p := wantCode(t, err, http.StatusUnprocessableEntity, httpx.CodeValidationFailed)
	if len(p.Errors) != 1 || p.Errors[0].Field != field || p.Errors[0].Code != rule {
		t.Fatalf("поля %+v, ждали %s %s", p.Errors, field, rule)
	}
}

func ptr[T any](v T) *T { return &v }

// renames — число событий teams.renamed команды.
func (e *env) renames(t *testing.T, teamID uuid.UUID) int {
	t.Helper()
	return e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_type = 'team' AND aggregate_id = $1
		AND event_type = $2`, teamID, teams.EventRenamed)
}

// events — типы событий outbox агрегата team по порядку записи.
func (e *env) events(t *testing.T, teamID uuid.UUID) []string {
	t.Helper()
	rows, err := e.owner.Query(context.Background(), `SELECT event_type FROM outbox WHERE aggregate_type = 'team'
		AND aggregate_id = $1 ORDER BY id`, teamID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
