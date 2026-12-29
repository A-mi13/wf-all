//go:build !wf_e2e

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/internal/geo"
	"wf/backend/internal/httpapi/public"
	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/identity"
	identityhttp "wf/backend/internal/identity/httpapi"
	"wf/backend/internal/platform/appversion"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/flags"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/humancheck"
	"wf/backend/internal/platform/ipgeo"
	"wf/backend/internal/platform/keys"
	"wf/backend/internal/platform/peer"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/ratelimit"
	"wf/backend/internal/platform/testkit/apitest"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/platform/token"
	"wf/backend/internal/players"
	"wf/backend/internal/teams"
	teamshttp "wf/backend/internal/teams/httpapi"
	"wf/backend/internal/teams/teamstest"
)

// Ручки teams через весь конвейер public на сборке процесса (план teams 1, Task 9; спека teams §6.2–§6.3): newTeams,
// newPlayers (порт teams.related), buildIdentity с captainChecks — как в run, под ролью api; сессии — настоящий
// загрузчик identity по строкам sessions. Запросы и ответы сверяются с контрактом (e.v).

// teamsConsent — текст согласия капитана в сборке тестов (R6).
const teamsConsent = "2026-12-09|https://wf.example/legal/captain-visibility"

// teamsEnv — api с ручками teams, players и identity.
type teamsEnv struct {
	h      http.Handler
	v      *apitest.Validator
	owner  *pgxpool.Pool
	iss    *token.Issuer
	city   uuid.UUID
	ring   *keys.Ring
	log    *syncBuffer
	tokens sync.Map // ник → access-токен (mustUser)
}

// teamsOpts — правка сборки: Options до NewHandler, сервис teams (nil — настоящий newTeams) и трассировщик запросов
// пула api (nil — без него).
type teamsOpts struct {
	options func(*public.Options, *pgxpool.Pool)
	svc     func(pool *pgxpool.Pool) teams.Service
	tracer  pgx.QueryTracer
}

func newTeamsEnv(t *testing.T, o teamsOpts) *teamsEnv {
	t.Helper()
	ctx := context.Background()
	pools := dbtest.NewPoolsAs(t, "api")
	if o.tracer != nil {
		cfg := pools.As.Config()
		cfg.ConnConfig.Tracer = o.tracer
		traced, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(traced.Close)
		pools.As = traced
	}
	jwt, err := token.ParseKeys([]string{testSeed})
	if err != nil {
		t.Fatal(err)
	}
	ring := teamstest.TestRing(t)
	e := &teamsEnv{v: apitest.New(t, oapi.GetSpec), owner: pools.Owner, iss: token.NewIssuer(jwt, clock.System),
		ring: ring, log: &syncBuffer{}}
	log := slog.New(slog.NewTextHandler(e.log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	g := geo.New(pools.As)
	consent, err := teams.ParseConsent(teamsConsent)
	if err != nil {
		t.Fatal(err)
	}
	ins, err := river.NewClient(riverpgxv5.New(pools.As), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	idh := buildTestIdentity(t, log, pools.As, g, e.iss, ins)
	th, err := newTeams(log, pools.As, clock.System, g, consent, "https://wf.example", ring, ins, idh)
	if err != nil {
		t.Fatal(err)
	}
	if o.svc != nil {
		th = teamshttp.New(o.svc(pools.As), idh)
	}
	opts := public.Options{
		DB:          pools.As,
		Tokens:      e.iss,
		Sessions:    identity.NewSessionLoader(pools.As, clock.System),
		Limiter:     ratelimit.Unlimited,
		RateRules:   ratelimit.DefaultRules(),
		Geo:         g,
		AppVersions: appversion.NewReader(pools.As),
		Identity:    idh,
		Players:     newPlayers(pools.As, clock.System, g, players.ConsentText{}, ""),
		Teams:       th,
	}
	if o.options != nil {
		o.options(&opts, pools.As)
	}
	if e.h, err = public.NewHandler(log, opts); err != nil {
		t.Fatal(err)
	}
	if e.city, err = teamstest.SeedCity(ctx, pools.Owner, teamstest.City{Code: "TM", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return e
}

// buildTestIdentity — ручки identity как в run (buildIdentity, прод-порты условий капитанства captainChecks).
func buildTestIdentity(t *testing.T, log *slog.Logger, pool *pgxpool.Pool, g geo.Service, iss *token.Issuer,
	ins *river.Client[pgx.Tx],
) identityhttp.Handler {
	t.Helper()
	ring := func() *keys.Ring {
		k, err := keys.Generate()
		if err != nil {
			t.Fatal(err)
		}
		r, err := keys.NewRing([]string{k})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	pow, err := humancheck.NewPoW(pool, clock.System, humancheck.PoWConfig{Keys: []string{testSeed}, TTL: time.Minute,
		MaxNumber: 1000})
	if err != nil {
		t.Fatal(err)
	}
	legal, err := identity.ParseLegalDocuments("terms=0.1.0|https://example.com/terms,privacy=0.1.0|https://example.com/privacy")
	if err != nil {
		t.Fatal(err)
	}
	limiter := ratelimit.NewPG(pool, clock.System, ratelimit.Players)
	h, err := buildIdentity(log, pool, identity.Deps{Clock: clock.System, Secrets: ring(), Devices: ring(),
		Limiter: limiter, LimiterTx: func(tx pgx.Tx) ratelimit.Limiter { return ratelimit.NewPG(tx, clock.System, ratelimit.Players) },
		Human: pow, Geo: g, Flags: flags.NewStore(pool), IPGeo: ipgeo.None, Legal: legal, Tokens: iss,
		TOTPIssuer: "WF test", CaptainChecks: captainChecks(), River: ins})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// player — игрок nick города env (born лет назад; 0 — 1990 год) с живой сессией; id и access-токен. captain — допуск
// капитана в городе, profile — заполненный профиль (основная позиция).
func (e *teamsEnv) player(t *testing.T, nick string, born int, captain, profile bool) (uuid.UUID, string) {
	t.Helper()
	ctx := context.Background()
	u := teamstest.User{Nick: nick, CityID: e.city}
	if born > 0 {
		u.Birth = teamstest.Born(born)
	} else {
		u.Birth = time.Date(1990, 5, 1, 0, 0, 0, 0, time.UTC)
	}
	uid, err := teamstest.SeedUser(ctx, e.owner, u)
	if err != nil {
		t.Fatal(err)
	}
	if captain {
		if err := teamstest.SeedPermit(ctx, e.owner, uid, e.city); err != nil {
			t.Fatal(err)
		}
	}
	if profile {
		if err := teamstest.SeedProfile(ctx, e.owner, uid, true, false); err != nil {
			t.Fatal(err)
		}
	}
	sid := uuid.Must(uuid.NewV7())
	if _, err := e.owner.Exec(ctx, `INSERT INTO sessions (id, user_id, client_kind, auth_method, reauth_at, ip, created_at,
		last_seen_at, idle_expires_at, absolute_expires_at) VALUES ($1, $2, 'mobile', 'password', now(), '203.0.113.7',
		now(), now(), now() + interval '30 days', now() + interval '180 days')`, sid, uid); err != nil {
		t.Fatal(err)
	}
	tok, _, err := e.iss.Access(uid, sid)
	if err != nil {
		t.Fatal(err)
	}
	return uid, tok
}

// do — запрос через весь конвейер со сверкой запроса и ответа с контрактом; мутация — с новым Idempotency-Key.
func (e *teamsEnv) do(t *testing.T, method, path, body, tok string) *httptest.ResponseRecorder {
	t.Helper()
	return e.v.Do(t, e.h, pitchesRequest(method, path, body, tok))
}

// doKey — мутация с заданным Idempotency-Key (повтор).
func (e *teamsEnv) doKey(t *testing.T, method, path, body, tok, key string) *httptest.ResponseRecorder {
	t.Helper()
	r := pitchesRequest(method, path, body, tok)
	r.Header.Set("Idempotency-Key", key)
	return e.v.Do(t, e.h, r)
}

// raw — запрос мимо сверки теста (нарушает контракт или нужен свой адрес и заголовки).
func (e *teamsEnv) raw(r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}

// seedTeam — команда посевом владельцем базы (город env).
func (e *teamsEnv) seedTeam(t *testing.T, tm teamstest.Team) uuid.UUID {
	t.Helper()
	tm.CityID = e.city
	id, err := teamstest.SeedTeam(context.Background(), e.owner, tm)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// str — строковое поле JSON-объекта по пути ключей.
func str(m map[string]any, keys ...string) string {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur = mm[k]
	}
	s, _ := cur.(string)
	return s
}

func createBody(name, version string) string {
	return `{"name":"` + name + `","primary_format":"6x6","roster_limit":14,"min_age":16,` +
		`"captain_visibility":{"visible":true,"text_version":"` + version + `"}}`
}

// Сквозной сценарий части 1 на настоящем сервисе: каждая операция — успех со сверкой контракта и Cache-Control;
// коды, у которых есть поля Problem: join_ineligible (reasons), rename_too_soon (available_at); 201/200 исходов (Р55),
// повтор createTeam тем же ключом — 201 и тот же Location (savedHeaders).
func TestTeamsHTTP(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	_, capTok := e.player(t, "th_cap", 0, true, true)
	p2, p2Tok := e.player(t, "th_p2", 0, false, true)
	_, p3Tok := e.player(t, "th_p3", 0, false, true)
	_, p4Tok := e.player(t, "th_p4", 0, false, true)
	_, p5Tok := e.player(t, "th_p5", 0, false, true)
	_, noProfileTok := e.player(t, "th_noprof", 0, false, false)
	_, strangerTok := e.player(t, "th_str", 0, false, true)

	key := uuid.NewString()
	rec := e.doKey(t, http.MethodPost, "/v1/teams", createBody("Быки", "2026-12-09"), capTok, key)
	team := pitchesOK(t, "createTeam", rec, http.StatusCreated)
	teamID, slug, loc := str(team, "id"), str(team, "slug"), rec.Header().Get("Location")
	if loc != "/v1/teams/"+teamID || !strings.Contains(slug, "byki") {
		t.Fatalf("createTeam: Location %q, slug %q", loc, slug)
	}
	again := e.doKey(t, http.MethodPost, "/v1/teams", createBody("Быки", "2026-12-09"), capTok, key)
	if again.Code != http.StatusCreated || again.Header().Get("Location") != loc || str(pitchesOK(t, "повтор", again, 201), "id") != teamID {
		t.Fatalf("повтор createTeam тем же ключом: %d %q", again.Code, again.Header().Get("Location"))
	}
	base := "/v1/teams/" + teamID
	pitchesOK(t, "getTeam", e.do(t, http.MethodGet, base, "", strangerTok), http.StatusOK)
	if got := pitchesOK(t, "getTeamBySlug", e.do(t, http.MethodGet, "/v1/teams/by-slug/"+slug, "", strangerTok), 200); str(got, "id") != teamID {
		t.Fatalf("getTeamBySlug: %v", got)
	}
	pitchesOK(t, "getTeamCaptainConsent", e.do(t, http.MethodGet, "/v1/teams/captain-consent", "", capTok), 200)
	upd := pitchesOK(t, "updateTeam", e.do(t, http.MethodPut, base, `{"version":1,"primary_format":"6x6","roster_limit":14,`+
		`"min_age":16,"max_age":null,"description":"Играем по средам","colors":{"primary":"red","secondary":"white"}}`, capTok), 200)
	if upd["team"] == nil {
		t.Fatalf("updateTeam: %v", upd)
	}
	pitchesOK(t, "setTeamCaptainVisibility", e.do(t, http.MethodPut, base+"/captain-visibility",
		`{"visible":true,"text_version":"2026-12-09"}`, capTok), 200)
	pitchesOK(t, "getTeamMembers", e.do(t, http.MethodGet, base+"/members", "", strangerTok), 200)

	// приглашение по нику: создано — 201, повтор — 200 тем же приглашением (Р55)
	inv := pitchesOK(t, "inviteToTeam", e.do(t, http.MethodPost, base+"/invitations", `{"nickname":"th_p2"}`, capTok), 201)
	invID := str(inv, "invitation", "id")
	if str(inv, "outcome") != "invitation" || invID == "" {
		t.Fatalf("inviteToTeam: %v", inv)
	}
	if r := pitchesOK(t, "inviteToTeam повтор", e.do(t, http.MethodPost, base+"/invitations", `{"nickname":"th_p2"}`, capTok), 200); str(r, "invitation", "id") != invID {
		t.Fatalf("повтор приглашения: %v", r)
	}
	pitchesOK(t, "listTeamInvitations", e.do(t, http.MethodGet, base+"/invitations?status=pending", "", capTok), 200)
	pitchesOK(t, "listMyTeamInvitations", e.do(t, http.MethodGet, "/v1/me/team-invitations", "", p2Tok), 200)
	pitchesOK(t, "acceptTeamInvitation", e.do(t, http.MethodPost, "/v1/team-invitations/"+invID+"/accept", "", p2Tok), 200)
	pitchesOK(t, "updateTeamMember", e.do(t, http.MethodPut, base+"/members/"+p2.String(),
		`{"position":"MID","shirt_number":10}`, capTok), 200)
	pitchesOK(t, "setTeamViceCaptain", e.do(t, http.MethodPut, base+"/vice-captain",
		`{"user_id":"`+p2.String()+`","version":`+e.version(t, base, capTok)+`}`, capTok), 200)

	// второе приглашение — отмена капитаном; третье — отказ приглашённого
	inv3 := str(pitchesOK(t, "inviteToTeam p3", e.do(t, http.MethodPost, base+"/invitations", `{"nickname":"th_p3"}`, capTok), 201), "invitation", "id")
	pitchesOK(t, "cancelTeamInvitation", e.do(t, http.MethodPost, "/v1/team-invitations/"+inv3+"/cancel", "", capTok), 200)
	inv4 := str(pitchesOK(t, "inviteToTeam p4", e.do(t, http.MethodPost, base+"/invitations", `{"nickname":"th_p4"}`, capTok), 201), "invitation", "id")
	pitchesOK(t, "declineTeamInvitation", e.do(t, http.MethodPost, "/v1/team-invitations/"+inv4+"/decline", "", p4Tok), 200)

	// ссылка direct: выпуск — 201, чтение, превью гостю, вступление — 200 member; без профиля — join_ineligible
	link := pitchesNoStore(t, "issueTeamInviteLink", e.do(t, http.MethodPost, base+"/invite-link", `{"mode":"direct"}`, capTok), 201)
	code := str(link, "code")
	if !strings.HasSuffix(str(link, "url"), "/t/"+slug+"#invite="+code) {
		t.Fatalf("адрес ссылки — код во фрагменте: %v", link)
	}
	pitchesNoStore(t, "getTeamInviteLink", e.do(t, http.MethodGet, base+"/invite-link", "", capTok), 200)
	pv := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/team-invites/preview", nil)
	pv.Header.Set("X-WF-Invite-Code", code)
	pitchesOK(t, "previewTeamInvite", e.v.Do(t, e.h, pv), 200)
	inelig := e.do(t, http.MethodPost, "/v1/team-invites/join", `{"code":"`+code+`"}`, noProfileTok)
	wantProblem(t, "join без профиля", inelig, http.StatusConflict, teams.CodeJoinIneligible, "")
	if !strings.Contains(inelig.Body.String(), `"reasons":["profile_incomplete"]`) {
		t.Fatalf("join_ineligible без reasons: %s", inelig.Body.String())
	}
	if r := pitchesOK(t, "joinTeamByInvite", e.do(t, http.MethodPost, "/v1/team-invites/join", `{"code":"`+code+`"}`, p3Tok), 200); str(r, "outcome") != "member" {
		t.Fatalf("join direct: %v", r)
	}
	if rec := e.do(t, http.MethodDelete, base+"/invite-link", "", capTok); rec.Code != http.StatusNoContent {
		t.Fatalf("revokeTeamInviteLink: %d %s", rec.Code, rec.Body.String())
	}

	// заявки: подать — 201, отказ капитана; новая заявка другого — принять; отзыв своей
	req4 := pitchesOK(t, "requestToJoinTeam", e.do(t, http.MethodPost, base+"/join-requests", `{"message":"Свободен по средам"}`, p4Tok), 201)
	pitchesOK(t, "listTeamJoinRequests", e.do(t, http.MethodGet, base+"/join-requests?status=pending", "", capTok), 200)
	pitchesOK(t, "listMyTeamJoinRequests", e.do(t, http.MethodGet, "/v1/me/team-join-requests", "", p4Tok), 200)
	pitchesOK(t, "declineTeamJoinRequest", e.do(t, http.MethodPost, "/v1/team-join-requests/"+str(req4, "request", "id")+"/decline",
		`{"reason_code":"not_a_fit"}`, capTok), 200)
	req5 := str(pitchesOK(t, "requestToJoinTeam p5", e.do(t, http.MethodPost, base+"/join-requests", `{}`, p5Tok), 201), "request", "id")
	pitchesOK(t, "acceptTeamJoinRequest", e.do(t, http.MethodPost, "/v1/team-join-requests/"+req5+"/accept", "", capTok), 200)
	reqS := str(pitchesOK(t, "requestToJoinTeam stranger", e.do(t, http.MethodPost, base+"/join-requests", `{}`, strangerTok), 201), "request", "id")
	pitchesOK(t, "withdrawTeamJoinRequest", e.do(t, http.MethodPost, "/v1/team-join-requests/"+reqS+"/withdraw", "", strangerTok), 200)

	// состав: удаление и выход — 204
	if rec := e.do(t, http.MethodPost, base+"/leave", "", p5Tok); rec.Code != http.StatusNoContent {
		t.Fatalf("leaveTeam: %d %s", rec.Code, rec.Body.String())
	}
	p3row := e.do(t, http.MethodGet, base+"/members", "", capTok)
	var members struct {
		Members []struct {
			UserID   string `json:"user_id"`
			Nickname string `json:"nickname"`
		} `json:"members"`
	}
	_ = json.Unmarshal(p3row.Body.Bytes(), &members)
	i := slices.IndexFunc(members.Members, func(m struct {
		UserID   string `json:"user_id"`
		Nickname string `json:"nickname"`
	}) bool {
		return m.Nickname == "th_p3"
	})
	if i < 0 {
		t.Fatalf("th_p3 нет в составе: %s", p3row.Body.String())
	}
	if rec := e.do(t, http.MethodPost, base+"/members/"+members.Members[i].UserID+"/remove", `{"reason_code":"inactive"}`, capTok); rec.Code != http.StatusNoContent {
		t.Fatalf("removeTeamMember: %d %s", rec.Code, rec.Body.String())
	}

	// списки
	pitchesOK(t, "listCityTeams", e.do(t, http.MethodGet, "/v1/cities/"+e.city.String()+"/teams?limit=20", "", strangerTok), 200)
	pitchesOK(t, "listMyTeams", e.do(t, http.MethodGet, "/v1/me/teams", "", p2Tok), 200)
	pitchesOK(t, "listMyTeamHistory", e.do(t, http.MethodGet, "/v1/me/team-history", "", p2Tok), 200)

	// переименование: свежая команда — 200; переименованная только что — rename_too_soon с available_at
	renamed := e.seedTeam(t, teamstest.Team{CaptainID: e.mustUser(t, "th_cap2", true), Name: "Орлы"})
	capRenamedTok := e.tokenOf(t, "th_cap2")
	pitchesOK(t, "renameTeam", e.do(t, http.MethodPost, "/v1/teams/"+renamed.String()+"/rename", `{"name":"Соколы","version":1}`, capRenamedTok), 200)
	soon := e.do(t, http.MethodPost, "/v1/teams/"+renamed.String()+"/rename", `{"name":"Ястребы","version":2}`, capRenamedTok)
	wantProblem(t, "второе переименование", soon, http.StatusConflict, teams.CodeRenameTooSoon, "")
	if !strings.Contains(soon.Body.String(), `"available_at":"`) {
		t.Fatalf("rename_too_soon без available_at: %s", soon.Body.String())
	}

	// роспуск — последним
	pitchesOK(t, "disbandTeam", e.do(t, http.MethodPost, base+"/disband",
		`{"version":`+e.version(t, base, capTok)+`,"confirm_name":"Быки"}`, capTok), 200)
}

// version — текущая версия команды из карточки (getTeam).
func (e *teamsEnv) version(t *testing.T, base, tok string) string {
	t.Helper()
	m := pitchesOK(t, "версия команды", e.do(t, http.MethodGet, base, "", tok), 200)
	return strconv.Itoa(int(m["version"].(float64)))
}

// mustUser — игрок nick с сессией (взрослый, профиль; captain — допуск); id. Токен — tokenOf.
func (e *teamsEnv) mustUser(t *testing.T, nick string, captain bool) uuid.UUID {
	t.Helper()
	id, tok := e.player(t, nick, 0, captain, true)
	e.tokens.Store(nick, tok)
	return id
}

func (e *teamsEnv) tokenOf(t *testing.T, nick string) string {
	t.Helper()
	tok, ok := e.tokens.Load(nick)
	if !ok {
		t.Fatalf("нет токена %s", nick)
	}
	return tok.(string)
}

// pitchesNoStore — ответ status с Cache-Control: no-store (код ссылки); тело JSON.
func pitchesNoStore(t *testing.T, step string, rec *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("%s: ждали %d, получили %d %s", step, status, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("%s: Cache-Control %q, ждали no-store", step, got)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("%s: тело %q: %v", step, rec.Body.String(), err)
	}
	return m
}

// Спека §12, Р56: тело выпуска ссылки (с кодом) не сохраняется в idempotency_keys — только хэш запроса и статус;
// повтор тем же ключом — 409 idempotency.replay_unavailable; ответ — Cache-Control: no-store.
func TestTeamsInviteLinkNoStore(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	capID, capTok := e.player(t, "ns_cap", 0, true, true)
	teamID := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	path := "/v1/teams/" + teamID.String() + "/invite-link"
	key := uuid.NewString()
	link := pitchesNoStore(t, "issueTeamInviteLink", e.doKey(t, http.MethodPost, path, `{"mode":"request"}`, capTok, key), 201)
	var status *int
	var body []byte
	if err := e.owner.QueryRow(context.Background(), `SELECT response_status, response_body::text::bytea FROM idempotency_keys
		WHERE user_id = $1 AND key = $2`, capID, key).Scan(&status, &body); err != nil {
		t.Fatal(err)
	}
	if status == nil || *status != http.StatusCreated || body != nil {
		t.Fatalf("idempotency_keys: статус %v, тело %q — ждали 201 без тела", status, body)
	}
	if n := e.countWhere(t, `SELECT count(*) FROM idempotency_keys WHERE response_body::text LIKE '%' || $1 || '%'`, str(link, "code")); n != 0 {
		t.Fatalf("код ссылки в idempotency_keys: %d строк", n)
	}
	wantProblem(t, "повтор выпуска тем же ключом", e.doKey(t, http.MethodPost, path, `{"mode":"request"}`, capTok, key),
		http.StatusConflict, httpx.CodeIdempotencyReplayUnavailable, "")
	pitchesNoStore(t, "getTeamInviteLink", e.do(t, http.MethodGet, path, "", capTok), 200)
}

func (e *teamsEnv) countWhere(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := e.owner.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// previewRequest — анонимное превью с адреса remote (ip:port) и заголовками пар имя-значение.
func previewRequest(remote string, hdr ...string) *http.Request {
	r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/team-invites/preview", nil)
	r.RemoteAddr = remote
	for i := 0; i+1 < len(hdr); i += 2 {
		r.Header.Set(hdr[i], hdr[i+1])
	}
	return r
}

// realLimiter — лимитер игроков на пуле сборки (умолчания DefaultRules: team_invite_preview — IP 60/мин, всплеск 20) на
// остановленных часах: корзина не пополняется (GCRA — запрос в секунду), поэтому первый 429 — ровно 21-й запрос при любой
// скорости прогона. Лимитер берёт время только из своих часов; остальная сборка — на clock.System.
func realLimiter(o *public.Options, pool *pgxpool.Pool) {
	o.Limiter = ratelimit.NewPG(pool, clocktest.New(time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)), ratelimit.Players)
}

// Анонимное превью (§3.4, Р56): без токена и с мусорным Bearer — 200 (Authorization не читается); код в query без
// заголовка — 400 validation.failed по header.X-WF-Invite-Code; лимит team_invite_preview по IP: всплеск исчерпан —
// 429, другой адрес — свой счётчик.
func TestTeamsPreviewAnonymous(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{options: realLimiter})
	capID, _ := e.player(t, "pv_cap", 0, true, true)
	teamID := e.seedTeam(t, teamstest.Team{CaptainID: capID, Name: "Волки"})
	code, err := teamstest.SeedLinkCode(context.Background(), e.owner, e.ring, teamID, capID, "request", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	pv := e.v.Do(t, e.h, previewRequest("198.51.100.1:5000", "X-WF-Invite-Code", code))
	if got := pitchesOK(t, "превью без токена", pv, 200); str(got, "team", "name") != "Волки" {
		t.Fatalf("превью: %v", got)
	}
	pitchesOK(t, "превью с мусорным Bearer", e.raw(previewRequest("198.51.100.1:5000", "X-WF-Invite-Code", code,
		"Authorization", "Bearer мусор")), 200)
	q := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/team-invites/preview?code="+code, nil)
	q.RemoteAddr = "198.51.100.1:5000"
	wantProblem(t, "код в query", e.raw(q), http.StatusBadRequest, httpx.CodeValidationFailed, "header.X-WF-Invite-Code")
	// свой адрес .2 — свежий счётчик (запросы выше шли с .1); часы лимитера стоят — первый 429 ровно на 21-м из 61
	first429 := 0
	for i := 1; i <= 61; i++ {
		rec := e.raw(previewRequest("198.51.100.2:5000", "X-WF-Invite-Code", code))
		if rec.Code == http.StatusTooManyRequests {
			first429 = i
			break
		}
	}
	if first429 != 21 {
		t.Fatalf("всплеск 20 с одного адреса: первый 429 на %d, ждали 21 (0 — за 61 запрос ни одного)", first429)
	}
	if rec := e.raw(previewRequest("198.51.100.3:5000", "X-WF-Invite-Code", code)); rec.Code != http.StatusOK {
		t.Fatalf("другой адрес — свой счётчик: %d", rec.Code)
	}
}

// Лимит превью — по IP гостя (поправка 4): за BFF (адрес из BFFNets и верный секрет) ключ — X-WF-Client-IP, два гостя —
// разные счётчики; без секрета заголовок не читается — счётчик адреса соединения.
func TestTeamsPreviewRateLimitByClientIP(t *testing.T) {
	t.Parallel()
	secret := strings.Repeat("s", 40) // секрет BFF прогона (≥ 32 символов)
	e := newTeamsEnv(t, teamsOpts{options: func(o *public.Options, pool *pgxpool.Pool) {
		realLimiter(o, pool)
		o.Peer = peer.Config{BFFNets: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}, BFFSecrets: []string{secret}}
	}})
	capID, _ := e.player(t, "bff_cap", 0, true, true)
	teamID := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	code, err := teamstest.SeedLinkCode(context.Background(), e.owner, e.ring, teamID, capID, "request", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	burst := func(remote string, hdr func(i int) []string) int {
		for i := 1; i <= 25; i++ {
			rec := e.raw(previewRequest(remote, append([]string{"X-WF-Invite-Code", code}, hdr(i)...)...))
			if rec.Code == http.StatusTooManyRequests {
				return i
			}
		}
		return 0
	}
	viaBFF := func(guest string) func(int) []string {
		return func(int) []string { return []string{peer.HeaderBFFSecret, secret, peer.HeaderClientIP, guest} }
	}
	if n := burst("192.0.2.10:5000", viaBFF("203.0.113.5")); n != 21 {
		t.Fatalf("гость 203.0.113.5 через BFF: первый 429 на %d, ждали 21", n)
	}
	if n := burst("192.0.2.10:5000", viaBFF("203.0.113.6")); n != 21 {
		t.Fatalf("гость 203.0.113.6 через BFF — свой счётчик: первый 429 на %d, ждали 21", n)
	}
	// без секрета: X-WF-Client-IP меняется на каждом запросе, но не читается — общий счётчик адреса соединения
	if n := burst("198.51.100.9:5000", func(i int) []string {
		return []string{peer.HeaderClientIP, "203.0.113." + strconv.Itoa(10+i)}
	}); n != 21 {
		t.Fatalf("без секрета заголовок не читается: первый 429 на %d, ждали 21", n)
	}
}

// Код ссылки не попадает в журнал (поправка 7): ни заголовок X-WF-Invite-Code превью, ни тело joinTeamByInvite, ни
// ошибки (недействительный код — 404) — журнал сборки на уровне Debug.
func TestTeamsInviteCodeNotLogged(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	capID, capTok := e.player(t, "lg_cap", 0, true, true)
	_, pTok := e.player(t, "lg_p", 0, false, true)
	teamID := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	link := pitchesNoStore(t, "issue", e.do(t, http.MethodPost, "/v1/teams/"+teamID.String()+"/invite-link", `{"mode":"direct"}`, capTok), 201)
	code := str(link, "code")
	pitchesOK(t, "превью", e.raw(previewRequest("198.51.100.1:5000", "X-WF-Invite-Code", code)), 200)
	pitchesOK(t, "вступление", e.do(t, http.MethodPost, "/v1/team-invites/join", `{"code":"`+code+`","message":"Привет"}`, pTok), 200)
	bad := "Qm9vdHN0cmFwLWNvZGUtWQ"
	wantProblem(t, "превью чужого кода", e.raw(previewRequest("198.51.100.1:5000", "X-WF-Invite-Code", bad)), 404, teams.CodeInviteInvalid, "")
	wantProblem(t, "вступление чужим кодом", e.do(t, http.MethodPost, "/v1/team-invites/join", `{"code":"`+bad+`"}`, pTok), 404, teams.CodeInviteInvalid, "")
	logs := e.log.String()
	if !strings.Contains(logs, "/v1/team-invites/") {
		t.Fatalf("журнал доступа пуст — проверка вхолостую:\n%s", logs)
	}
	for _, c := range []string{code, bad} {
		if strings.Contains(logs, c) {
			t.Fatalf("код ссылки %s в журнале:\n%s", c, logs)
		}
	}
}

// Флаг teams выключен (R7) — 409 teams.feature_disabled (не 403 feature.disabled), чтения работают.
func TestTeamsFeatureDisabledHTTP(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	capID, capTok := e.player(t, "ff_cap", 0, true, true)
	teamID := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	_, newCapTok := e.player(t, "ff_cap2", 0, true, true)
	if _, err := e.owner.Exec(context.Background(), `UPDATE feature_flags SET enabled_globally = false,
		enabled_city_ids = '{}' WHERE key = 'teams'`); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "createTeam при выключенном флаге", e.do(t, http.MethodPost, "/v1/teams", createBody("Рыси", "2026-12-09"), newCapTok),
		http.StatusConflict, teams.CodeFeatureDisabled, "")
	pitchesOK(t, "getTeam при выключенном флаге", e.do(t, http.MethodGet, "/v1/teams/"+teamID.String(), "", capTok), 200)
}

// R6: getTeamCaptainConsent — версия и ссылка из API_TEAMS_CAPTAIN_CONSENT, private no-store; createTeam с текущей
// версией и visible — капитан виден постороннему; со старой версией и visible — 422 teams.consent_outdated.
func TestTeamsCaptainConsentHTTP(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	_, capTok := e.player(t, "cc_cap", 0, true, true)
	_, oldTok := e.player(t, "cc_old", 0, true, true)
	_, strTok := e.player(t, "cc_str", 0, false, true)
	c := pitchesOK(t, "getTeamCaptainConsent", e.do(t, http.MethodGet, "/v1/teams/captain-consent", "", strTok), 200)
	if str(c, "current_version") != "2026-12-09" || str(c, "url") != "https://wf.example/legal/captain-visibility" {
		t.Fatalf("согласие: %v", c)
	}
	team := pitchesOK(t, "createTeam", e.do(t, http.MethodPost, "/v1/teams", createBody("Рыси", "2026-12-09"), capTok), 201)
	seen := pitchesOK(t, "getTeam посторонним", e.do(t, http.MethodGet, "/v1/teams/"+str(team, "id"), "", strTok), 200)
	if str(seen, "captain", "nickname") != "cc_cap" {
		t.Fatalf("капитан с живым согласием скрыт от постороннего: %v", seen["captain"])
	}
	wantProblem(t, "createTeam со старой версией", e.do(t, http.MethodPost, "/v1/teams", createBody("Барсы", "2026-11-01"), oldTok),
		http.StatusUnprocessableEntity, teams.CodeConsentOutdated, "")
}

// Собранный cmd/api: заявка в капитаны от капитана неархивной команды того же города — 409 identity.captain_ineligible
// с причиной captain_elsewhere_in_city (порт teams.city_captaincy подключён), не checks_unavailable.
func TestTeamsCaptainChecksWired(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	capID, capTok := e.player(t, "cw_cap", 0, false, true)
	e.seedTeam(t, teamstest.Team{CaptainID: capID})
	rec := e.do(t, http.MethodPost, "/v1/captain-applications",
		`{"proposed_format":"6×6 по средам","contact_link":"https://t.me/cw_cap","phone":"+79181234567"}`, capTok)
	wantProblem(t, "заявка капитана команды города", rec, http.StatusConflict, identity.CodeCaptainIneligible, "")
	var p struct {
		Reasons []string `json:"reasons"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if !slices.Contains(p.Reasons, "captain_elsewhere_in_city") || slices.Contains(p.Reasons, "checks_unavailable") {
		t.Fatalf("причины %v", p.Reasons)
	}
}

// Порт teams.related в players (§10.2, Р47, П10): соигрок открывает карточку непубличного игрока — 200 related;
// взрослый капитан — карточку 15-летнего заявителя — core (enum PlayerCardAccess сверяет валидатор контракта).
func TestTeamsRelatedCardHTTP(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	ctx := context.Background()
	capID, capTok := e.player(t, "rc_cap", 0, true, true)
	mateID, _ := e.player(t, "rc_mate", 0, false, true)
	kidID, _ := e.player(t, "rc_kid", 15, false, true)
	teamID := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	if _, err := teamstest.SeedMember(ctx, e.owner, teamID, mateID, "member"); err != nil {
		t.Fatal(err)
	}
	if _, err := teamstest.SeedRequest(ctx, e.owner, teamID, kidID, "request", time.Time{}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		target uuid.UUID
		want   string
	}{{mateID, "related"}, {kidID, "core"}} {
		card := pitchesOK(t, "карточка "+c.want, e.do(t, http.MethodGet, "/v1/players/"+c.target.String(), "", capTok), 200)
		if got := str(card, "access"); got != c.want {
			t.Fatalf("карточка %s: access %q, ждали %q", c.target, got, c.want)
		}
	}
}

// --- ручки поверх подделки сервиса: заголовки и коды x-error-codes каждой операции ---

// teamsOp — запрос операции, годный по схеме контракта.
type teamsOp struct{ method, path, body, header string }

const (
	opTeam = "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10"
	opUser = "0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90"
	opInv  = "/v1/team-invitations/0193c3e6-8c3f-7e52-ad4f-6a7b8c9d0e21"
	opReq  = "/v1/team-join-requests/0193c3e7-9d40-7f63-be50-7b8c9d0e1f32"
	opTr   = "/v1/captaincy-transfers/0193c3e8-ae51-7074-8f61-8c9d0e1f2a43"
	opCity = "7a1d4c2e-3b5f-4e6a-9c8d-1f2e3a4b5c6d"
)

// teamsOps — все 43 операции тега teams (спека §6.2): часть 1 — 33, часть 2 (капитанство) — 10; недостающая — падение
// TestTeamsNoStore.
var teamsOps = map[string]teamsOp{
	"createTeam":               {http.MethodPost, "/v1/teams", createBody("Быки", "2026-12-09"), ""},
	"getTeam":                  {http.MethodGet, opTeam, "", ""},
	"getTeamBySlug":            {http.MethodGet, "/v1/teams/by-slug/stavropol-byki", "", ""},
	"getTeamCaptainConsent":    {http.MethodGet, "/v1/teams/captain-consent", "", ""},
	"updateTeam":               {http.MethodPut, opTeam, `{"version":3,"primary_format":"6x6","roster_limit":14,"min_age":null,"max_age":null,"description":null,"colors":null}`, ""},
	"renameTeam":               {http.MethodPost, opTeam + "/rename", `{"name":"Быки-2","version":3}`, ""},
	"disbandTeam":              {http.MethodPost, opTeam + "/disband", `{"version":3,"confirm_name":"Быки"}`, ""},
	"listCityTeams":            {http.MethodGet, "/v1/cities/3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47/teams", "", ""},
	"listMyTeams":              {http.MethodGet, "/v1/me/teams", "", ""},
	"listMyTeamHistory":        {http.MethodGet, "/v1/me/team-history", "", ""},
	"getTeamMembers":           {http.MethodGet, opTeam + "/members", "", ""},
	"setTeamCaptainVisibility": {http.MethodPut, opTeam + "/captain-visibility", `{"visible":false,"text_version":"2026-12-09"}`, ""},
	"updateTeamMember":         {http.MethodPut, opTeam + "/members/" + opUser, `{"position":null,"shirt_number":null}`, ""},
	"removeTeamMember":         {http.MethodPost, opTeam + "/members/" + opUser + "/remove", `{"reason_code":"inactive"}`, ""},
	"leaveTeam":                {http.MethodPost, opTeam + "/leave", "", ""},
	"setTeamViceCaptain":       {http.MethodPut, opTeam + "/vice-captain", `{"user_id":null,"version":3}`, ""},
	"issueTeamInviteLink":      {http.MethodPost, opTeam + "/invite-link", `{"mode":"request"}`, ""},
	"getTeamInviteLink":        {http.MethodGet, opTeam + "/invite-link", "", ""},
	"revokeTeamInviteLink":     {http.MethodDelete, opTeam + "/invite-link", "", ""},
	"previewTeamInvite":        {http.MethodGet, "/v1/team-invites/preview", "", "Qm9vdHN0cmFwLWNvZGUtMQ"},
	"joinTeamByInvite":         {http.MethodPost, "/v1/team-invites/join", `{"code":"Qm9vdHN0cmFwLWNvZGUtMQ"}`, ""},
	"inviteToTeam":             {http.MethodPost, opTeam + "/invitations", `{"nickname":"kosta_10"}`, ""},
	"listTeamInvitations":      {http.MethodGet, opTeam + "/invitations", "", ""},
	"cancelTeamInvitation":     {http.MethodPost, opInv + "/cancel", "", ""},
	"listMyTeamInvitations":    {http.MethodGet, "/v1/me/team-invitations", "", ""},
	"acceptTeamInvitation":     {http.MethodPost, opInv + "/accept", "", ""},
	"declineTeamInvitation":    {http.MethodPost, opInv + "/decline", "", ""},
	"requestToJoinTeam":        {http.MethodPost, opTeam + "/join-requests", `{}`, ""},
	"listTeamJoinRequests":     {http.MethodGet, opTeam + "/join-requests", "", ""},
	"acceptTeamJoinRequest":    {http.MethodPost, opReq + "/accept", "", ""},
	"declineTeamJoinRequest":   {http.MethodPost, opReq + "/decline", `{"reason_code":"other"}`, ""},
	"listMyTeamJoinRequests":   {http.MethodGet, "/v1/me/team-join-requests", "", ""},
	"withdrawTeamJoinRequest":  {http.MethodPost, opReq + "/withdraw", "", ""},

	"startCaptaincyTransfer":     {http.MethodPost, opTeam + "/captaincy-transfers", `{"to_user_id":"` + opUser + `"}`, ""},
	"cancelCaptaincyTransfer":    {http.MethodPost, opTr + "/cancel", "", ""},
	"acceptCaptaincyTransfer":    {http.MethodPost, opTr + "/accept", `{}`, ""},
	"declineCaptaincyTransfer":   {http.MethodPost, opTr + "/decline", "", ""},
	"getTeamCaptaincy":           {http.MethodGet, opTeam + "/captaincy", "", ""},
	"claimTeamCaptaincy":         {http.MethodPost, opTeam + "/captaincy-claims", `{"reason_code":"captain_unreachable"}`, ""},
	"withdrawTeamCaptaincyClaim": {http.MethodPost, "/v1/team-captaincy-claims/0193c3e9-bf62-7185-9072-9d0e1f2a3b54/withdraw", "", ""},
	"resumeTeam":                 {http.MethodPost, opTeam + "/resume", "", ""},
	"previewCityChange":          {http.MethodGet, "/v1/me/city-change-preview?city_id=" + opCity, "", ""},
	"changeMyCity":               {http.MethodPatch, "/v1/me/city", `{"city_id":"` + opCity + `","captaincy_choices":[]}`, ""},
}

// stubService — teams.Service: каждый метод отдаёт err (nil — правдоподобный успех по схеме); мутация без ошибки —
// пустая db.InTx на pool (под Idempotency-Key успех без закоммиченной транзакции — 500).
type stubService struct {
	err  error
	pool *pgxpool.Pool
}

func (s stubService) done(ctx context.Context) error {
	if s.err != nil {
		return s.err
	}
	return db.InTx(ctx, s.pool, func(context.Context, pgx.Tx) error { return nil })
}

var (
	stubAt      = time.Date(2026, 12, 10, 18, 30, 0, 0, time.UTC)
	stubSummary = teams.Summary{ID: uuid.MustParse("0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10"), Slug: "stavropol-byki",
		Name: "Быки", DisplayName: "Быки Ставрополь", City: teams.TeamCity{ID: uuid.New(), Slug: "stavropol", Name: "Ставрополь"},
		PrimaryFormat: "6x6", RosterLimit: 14, Status: "active", CreatedAt: stubAt, Version: 3}
	stubTeam   = teams.Team{Summary: stubSummary, Captain: teams.MemberView{Hidden: true, Role: "captain"}}
	stubMember = teams.Membership{TeamID: stubSummary.ID, UserID: uuid.MustParse(opUser), Role: "member", Status: "active",
		JoinedAt: stubAt}
	stubInv = teams.Invitation{ID: uuid.New(), Team: stubSummary, Status: "pending", CreatedAt: stubAt,
		ExpiresAt: stubAt.AddDate(0, 0, 14)}
	stubReq = teams.JoinRequest{ID: uuid.New(), Team: stubSummary, Source: "request", Status: "pending", CreatedAt: stubAt,
		ExpiresAt: stubAt.AddDate(0, 0, 30)}
	stubLink     = teams.InviteLink{Code: "Qm9vdHN0cmFwLWNvZGUtMQ", Mode: "request", CreatedAt: stubAt, ExpiresAt: stubAt.AddDate(0, 0, 30)}
	stubExpires  = stubAt.AddDate(0, 0, 7)
	stubTransfer = teams.Transfer{ID: uuid.New(), TeamID: stubSummary.ID, FromUserID: uuid.New(),
		ToUserID: uuid.MustParse(opUser), Status: "pending", ExpiresAt: &stubExpires, CreatedAt: stubAt}
	stubClaim = teams.Claim{ID: uuid.New(), TeamID: stubSummary.ID, Basis: "captain_inactive",
		ReasonCode: "captain_unreachable", Status: "pending", CreatedAt: stubAt}
)

func (s stubService) Create(ctx context.Context, _ uuid.UUID, _ teams.CreateInput, _ string) (teams.Team, error) {
	return stubTeam, s.done(ctx)
}

func (s stubService) Get(context.Context, uuid.UUID, uuid.UUID, string) (teams.Team, error) {
	return stubTeam, s.err
}

func (s stubService) GetBySlug(context.Context, uuid.UUID, string, string) (teams.Team, error) {
	return stubTeam, s.err
}

func (s stubService) Update(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ teams.UpdateInput, _ string) (teams.UpdateResult, error) {
	return teams.UpdateResult{Team: stubTeam}, s.done(ctx)
}

func (s stubService) Rename(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ string, _ int64, _ string) (teams.Team, error) {
	return stubTeam, s.done(ctx)
}

func (s stubService) Disband(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ int64, _ string, _ string) (teams.Team, error) {
	return stubTeam, s.done(ctx)
}

func (s stubService) SetCaptainVisibility(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ teams.VisibilityInput, _ string) (teams.Team, error) {
	return stubTeam, s.done(ctx)
}

func (s stubService) SetVice(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ *uuid.UUID, _ int64, _ string) (teams.Team, error) {
	return stubTeam, s.done(ctx)
}

func (s stubService) CaptainConsent() teams.ConsentText { return teams.ConsentText{} }

func (s stubService) VisibleCaptains(context.Context, []uuid.UUID) (map[uuid.UUID]teams.CaptainName, error) {
	return map[uuid.UUID]teams.CaptainName{}, s.err
}

func (s stubService) Members(context.Context, uuid.UUID, uuid.UUID) (teams.Members, error) {
	return teams.Members{Captain: stubTeam.Captain}, s.err
}

func (s stubService) UpdateMember(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ uuid.UUID, _ teams.MemberUpdate) (teams.MemberView, error) {
	return teams.MemberView{Hidden: true, Role: "member"}, s.done(ctx)
}

func (s stubService) RemoveMember(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ uuid.UUID, _ string) error {
	return s.done(ctx)
}

func (s stubService) Leave(ctx context.Context, _ uuid.UUID, _ uuid.UUID) error { return s.done(ctx) }

func (s stubService) ListCity(context.Context, uuid.UUID, uuid.UUID, teams.ListFilter, string) (teams.SummaryPage, error) {
	return teams.SummaryPage{}, s.err
}

func (s stubService) ListMine(context.Context, uuid.UUID, string) ([]teams.Summary, error) {
	return nil, s.err
}

func (s stubService) History(context.Context, uuid.UUID, string, int, string) (teams.HistoryPage, error) {
	return teams.HistoryPage{}, s.err
}

func (s stubService) IssueLink(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ string) (teams.InviteLink, error) {
	return stubLink, s.done(ctx)
}

func (s stubService) Link(context.Context, uuid.UUID, uuid.UUID) (teams.InviteLink, error) {
	return stubLink, s.err
}

func (s stubService) RevokeLink(ctx context.Context, _ uuid.UUID, _ uuid.UUID) error {
	return s.done(ctx)
}

func (s stubService) PreviewInvite(context.Context, string, string) (teams.InvitePreview, error) {
	return teams.InvitePreview{Team: teams.TeamPreview{Name: "Быки", DisplayName: "Быки Ставрополь", CityName: "Ставрополь",
		PrimaryFormat: "6x6", ActiveCount: 9}, Mode: "request", Valid: true}, s.err
}

func (s stubService) JoinByInvite(ctx context.Context, _ uuid.UUID, _ string, _ *string) (teams.JoinOutcome, error) {
	return teams.JoinOutcome{Outcome: "member", Membership: &stubMember}, s.done(ctx)
}

func (s stubService) Invite(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ string) (teams.JoinOutcome, error) {
	return teams.JoinOutcome{Outcome: "invitation", Invitation: &stubInv}, s.done(ctx)
}

func (s stubService) TeamInvitations(context.Context, uuid.UUID, uuid.UUID, string, string, int) (teams.InvitationPage, error) {
	return teams.InvitationPage{}, s.err
}

func (s stubService) CancelInvitation(ctx context.Context, _ uuid.UUID, _ uuid.UUID) (teams.Invitation, error) {
	return stubInv, s.done(ctx)
}

func (s stubService) MyInvitations(context.Context, uuid.UUID, string, string, int) (teams.InvitationPage, error) {
	return teams.InvitationPage{}, s.err
}

func (s stubService) AcceptInvitation(ctx context.Context, _ uuid.UUID, _ uuid.UUID) (teams.Membership, error) {
	return stubMember, s.done(ctx)
}

func (s stubService) DeclineInvitation(ctx context.Context, _ uuid.UUID, _ uuid.UUID) (teams.Invitation, error) {
	return stubInv, s.done(ctx)
}

func (s stubService) RequestToJoin(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ *string) (teams.JoinOutcome, error) {
	return teams.JoinOutcome{Outcome: "request", Request: &stubReq}, s.done(ctx)
}

func (s stubService) TeamRequests(context.Context, uuid.UUID, uuid.UUID, string, string, int) (teams.RequestPage, error) {
	return teams.RequestPage{}, s.err
}

func (s stubService) AcceptRequest(ctx context.Context, _ uuid.UUID, _ uuid.UUID) (teams.Membership, error) {
	return stubMember, s.done(ctx)
}

func (s stubService) DeclineRequest(ctx context.Context, _ uuid.UUID, _ uuid.UUID, _ string) (teams.JoinRequest, error) {
	return stubReq, s.done(ctx)
}

func (s stubService) MyRequests(context.Context, uuid.UUID, string, string, int) (teams.RequestPage, error) {
	return teams.RequestPage{}, s.err
}

func (s stubService) WithdrawRequest(ctx context.Context, _ uuid.UUID, _ uuid.UUID) (teams.JoinRequest, error) {
	return stubReq, s.done(ctx)
}

func (s stubService) StartTransfer(ctx context.Context, _, _, _ uuid.UUID) (teams.Transfer, error) {
	return stubTransfer, s.done(ctx)
}

func (s stubService) CancelTransfer(ctx context.Context, _, _ uuid.UUID) (teams.Transfer, error) {
	return stubTransfer, s.done(ctx)
}

func (s stubService) AcceptTransfer(ctx context.Context, _, _ uuid.UUID, _ *teams.VisibilityInput, _ string) (teams.Transfer, error) {
	return stubTransfer, s.done(ctx)
}

func (s stubService) DeclineTransfer(ctx context.Context, _, _ uuid.UUID) (teams.Transfer, error) {
	return stubTransfer, s.done(ctx)
}

func (s stubService) Captaincy(context.Context, uuid.UUID, uuid.UUID) (teams.Captaincy, error) {
	return teams.Captaincy{Transfer: &stubTransfer, Claim: &stubClaim}, s.err
}

func (s stubService) Claim(ctx context.Context, _, _ uuid.UUID, _ teams.ClaimInput, _ string) (teams.Claim, error) {
	return stubClaim, s.done(ctx)
}

func (s stubService) WithdrawClaim(ctx context.Context, _, _ uuid.UUID) (teams.Claim, error) {
	return stubClaim, s.done(ctx)
}

func (s stubService) Resume(ctx context.Context, _, _ uuid.UUID, _ string) (teams.Team, error) {
	return stubTeam, s.done(ctx)
}

func (s stubService) PreviewCityChange(context.Context, uuid.UUID, uuid.UUID, string) (teams.CityChangePreview, error) {
	return teams.CityChangePreview{}, s.err
}

func (s stubService) ChangeCity(ctx context.Context, _, _ uuid.UUID, _ []teams.CityChoice) error {
	return s.done(ctx)
}

// stubRequest — запрос операции с токеном tok (кроме превью) и новым Idempotency-Key у мутации.
func stubRequest(op teamsOp, tok string) *http.Request {
	r := pitchesRequest(op.method, op.path, op.body, tok)
	if op.header != "" {
		r.Header.Del("Authorization")
		r.Header.Set("X-WF-Invite-Code", op.header)
	}
	return r
}

// Cache-Control у каждого ответа с телом всех 43 операций (спека §6.2): код ссылки — no-store, прочее —
// private, no-store; ответ без тела (204) — без заголовка. Ответы сверяются с контрактом.
func TestTeamsNoStore(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{svc: func(p *pgxpool.Pool) teams.Service { return stubService{pool: p} }})
	_, tok := e.player(t, "st_p", 0, false, true)
	ops, err := opCodes(t)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for id := range ops {
		op, ok := teamsOps[id]
		if !ok {
			continue
		}
		n++
		rec := e.v.Do(t, e.h, stubRequest(op, tok))
		cc := rec.Header().Get("Cache-Control")
		switch {
		case rec.Code == http.StatusNoContent:
			if cc != "" || rec.Body.Len() != 0 {
				t.Errorf("%s: 204 с Cache-Control %q или телом", id, cc)
			}
		case rec.Code >= 300:
			t.Errorf("%s: %d %s", id, rec.Code, rec.Body.String())
		case id == "issueTeamInviteLink" || id == "getTeamInviteLink":
			if cc != "no-store" {
				t.Errorf("%s: Cache-Control %q, ждали no-store", id, cc)
			}
		case cc != "private, no-store":
			t.Errorf("%s: Cache-Control %q, ждали private, no-store", id, cc)
		}
	}
	if n != 43 || len(teamsOps) != 43 {
		t.Fatalf("проверено %d операций из %d строк таблицы, ждали 43", n, len(teamsOps))
	}
}

// Коды x-error-codes каждой операции доходят до клиента статусом и кодом ошибки сервиса (ручка их не
// переводит и не теряет); код из контракта, которого сервис отдать не может, — падение.
func TestTeamsHTTPErrorCodes(t *testing.T) {
	t.Parallel()
	byCode := map[string]*httpx.Error{"validation.failed": httpx.NewError(http.StatusUnprocessableEntity, httpx.CodeValidationFailed)}
	for _, err := range []*httpx.Error{teams.ErrNotFound, teams.ErrForbiddenRole, teams.ErrVersionConflict,
		teams.ErrCaptainElsewhere, teams.ErrNameTaken, teams.ErrRenameTooSoon, teams.ErrRosterLimitInvalid,
		teams.ErrThresholdsTooSoon, teams.ErrTeamNotActive, teams.ErrFeatureDisabled, teams.ErrConsentOutdated,
		teams.ErrCaptainCannotLeave, teams.ErrShirtNumberTaken, teams.ErrInviteInvalid, teams.ErrPlayerNotFound,
		teams.ErrAlreadyMember, teams.ErrInviteCooldown, teams.ErrRequestCooldown, teams.ErrRequestClosed,
		teams.ErrRosterFull, teams.ErrJoinIneligible, teams.ErrRestricted, teams.ErrTransferExists, teams.ErrTransferClosed,
		teams.ErrHandoverIneligible, teams.ErrClaimExists, teams.ErrClaimNotAllowed, teams.ErrCityChangeNeedsChoices,
		teams.ErrChoiceUnavailable} {
		byCode[err.Problem().Code] = err
	}
	ops, err := opCodes(t)
	if err != nil {
		t.Fatal(err)
	}
	stub := &switchService{}
	e := newTeamsEnv(t, teamsOpts{svc: func(p *pgxpool.Pool) teams.Service { stub.pool = p; return stub }})
	_, tok := e.player(t, "ec_p", 0, false, true)
	checked := 0
	for id, op := range teamsOps {
		for _, code := range ops[id] {
			want, ok := byCode[code]
			if !ok {
				t.Errorf("%s: код %s из x-error-codes — сервис teams его не отдаёт", id, code)
				continue
			}
			stub.set(want)
			rec := e.raw(stubRequest(op, tok))
			var p struct {
				Code string `json:"code"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &p)
			if rec.Code != want.Problem().Status || p.Code != code {
				t.Errorf("%s / %s: %d %s", id, code, rec.Code, rec.Body.String())
			}
			checked++
		}
	}
	if checked < 130 {
		t.Fatalf("проверено %d пар «операция — код»", checked)
	}
}

// switchService — stubService с ошибкой, которую тест меняет между запросами (запросы идут по одному).
type switchService struct {
	mu sync.Mutex
	stubService
}

func (s *switchService) set(err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
}

// opCodes — x-error-codes операций по operationId контракта (lowerCamel; во вшитой спеке — с заглавной).
func opCodes(t *testing.T) (map[string][]string, error) {
	t.Helper()
	raw, err := apitest.OperationCodes(mustSpec(t))
	out := make(map[string][]string, len(raw))
	for id, codes := range raw {
		out[strings.ToLower(id[:1])+id[1:]] = codes
	}
	return out, err
}

func mustSpec(t *testing.T) *openapi3.T {
	t.Helper()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	return spec
}
