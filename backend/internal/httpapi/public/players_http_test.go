package public_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/geo"
	"wf/backend/internal/httpapi/public"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/peer"
	"wf/backend/internal/platform/ratelimit"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/players"
	playershttp "wf/backend/internal/players/httpapi"
)

// Ручки players через весь конвейер public (план players, Task 5; спека players §6.2–§6.3): настоящий сервис players на
// базе теста, geo — тот же сервис, что Options.Geo; ответы сверяются с контрактом (e.v).

// playersConsent, playersOrigin — текст согласия и origin веба сборки тестов.
var playersConsent = players.ConsentText{Version: "2026-12-01", URL: "https://wf.example/legal/public-profile-consent"}

const playersOrigin = "https://wf.example"

// withPlayers — ручки players на geo g (nil — geo.New на базе теста); Options.Geo — тот же g.
func withPlayers(g geo.Service) coreOption {
	return func(o *public.Options, clk *clocktest.Fake) {
		if g == nil {
			g = geo.New(o.DB)
		}
		o.Geo = g
		o.Players = playershttp.New(players.New(players.Deps{DB: o.DB, Clock: clk, Geo: g, Consent: playersConsent,
			WebOrigin: playersOrigin}))
	}
}

// seedPlayer — игрок в городе city (возраст 26 или 16 — minor), статус status ("" — active) и, если primary не пусто,
// строка профиля: основная позиция, девиз, согласие на показ всем (public) с полями motto и age.
func seedPlayer(t *testing.T, e *coreEnv, nick string, city uuid.UUID, minor bool, status, primary string, public bool) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	years := "26 years"
	if minor {
		years = "16 years"
	}
	var uid uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO users (email, email_verified_at, nickname, birth_date, locale, city_id)
		VALUES ('u' || md5($1) || '@example.com', now(), $1, (now() - $2::interval)::date, 'ru', $3) RETURNING id`, nick, years, city).
		Scan(&uid); err != nil {
		t.Fatal(err)
	}
	var err error
	switch status {
	case "":
	case "pending_deletion":
		_, err = e.pool.Exec(ctx, `UPDATE users SET status = 'pending_deletion', status_before_deletion = 'active',
			deletion_requested_at = now(), purge_at = now() + interval '30 days' WHERE id = $1`, uid)
	default:
		_, err = e.pool.Exec(ctx, `UPDATE users SET status = $2::user_status WHERE id = $1`, uid, status)
	}
	if err != nil {
		t.Fatal(err)
	}
	if primary == "" {
		return uid
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO player_profiles (user_id, primary_position, motto, show_age, public_since,
		public_consent_version, public_fields, created_at, updated_at)
		VALUES ($1, $2::player_position, 'Играю до последнего свистка', true, CASE WHEN $3::boolean THEN now() END,
		CASE WHEN $3::boolean THEN '2026-12-01' END, ARRAY['motto', 'age'], now(), now())`, uid, primary, public); err != nil {
		t.Fatal(err)
	}
	return uid
}

// jsonOf — тело ответа JSON.
func jsonOf(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("тело %q: %v", rec.Body.String(), err)
	}
	return m
}

// wantField — 4xx validation.failed по полю field.
func wantField(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, field string) {
	t.Helper()
	wantCode(t, what, rec, status, "validation.failed")
	if !strings.Contains(rec.Body.String(), `"`+field+`"`) {
		t.Errorf("%s: нет поля %s в %s", what, field, rec.Body.String())
	}
}

// Каждая операция players — 200 по контракту и коды x-error-codes; трёхсостояния PATCH (null очищает, отсутствие не
// трогает), `{}` и неизвестное поле — 400 валидатора.
func TestPlayersHTTP(t *testing.T) {
	t.Parallel()
	e := newCoreEnv(t, withPlayers(nil))
	city := captaincyCity(t, e)
	a, ta := captaincyPlayer(t, e, "pl_http_a", city)
	_, tb := captaincyPlayer(t, e, "pl_http_b", city)

	// getMyPlayerProfile: профиля нет — умолчания
	m := e.ok(t, "getMy", e.do(t, http.MethodGet, "/v1/me/player-profile", "", ta))
	if m["profile_complete"] != false || m["avatar"] != nil || m["share_url"] != nil {
		t.Fatalf("умолчания: %v", m)
	}
	if c := m["visibility"].(map[string]any)["consent"].(map[string]any); c["current_version"] != playersConsent.Version ||
		c["url"] != playersConsent.URL {
		t.Fatalf("текст согласия: %v", c)
	}

	// updateMyPlayerProfile: первое сохранение
	m = e.ok(t, "patch", e.do(t, http.MethodPatch, "/v1/me/player-profile",
		`{"primary_position":"MID","secondary_position":"DEF","motto":"Играю до последнего свистка","height_cm":181,"show_age":true}`, ta))
	if m["primary_position"] != "MID" || m["motto"] != "Играю до последнего свистка" || m["profile_complete"] != true {
		t.Fatalf("после правки: %v", m)
	}
	// null очищает, остальное не тронуто
	m = e.ok(t, "motto null", e.do(t, http.MethodPatch, "/v1/me/player-profile", `{"motto":null}`, ta))
	if m["motto"] != nil || m["height_cm"] != float64(181) || m["secondary_position"] != "DEF" || m["show_age"] != true {
		t.Fatalf("motto: null: %v", m)
	}
	// show_age: null — как false (контракт)
	if m = e.ok(t, "show_age null", e.do(t, http.MethodPatch, "/v1/me/player-profile", `{"show_age":null}`, ta)); m["show_age"] != false {
		t.Fatalf("show_age: null: %v", m)
	}
	wantCode(t, "пустое тело", invalid(t, e, http.MethodPatch, "/v1/me/player-profile", `{}`, ta), http.StatusBadRequest,
		"validation.failed")
	wantCode(t, "неизвестное поле", invalid(t, e, http.MethodPatch, "/v1/me/player-profile", `{"nickname":"x"}`, ta),
		http.StatusBadRequest, "validation.failed")
	wantField(t, "пустой девиз", e.do(t, http.MethodPatch, "/v1/me/player-profile", `{"motto":""}`, ta),
		http.StatusUnprocessableEntity, "body.motto")
	wantField(t, "вторая = основной", e.do(t, http.MethodPatch, "/v1/me/player-profile", `{"secondary_position":"MID"}`, ta),
		http.StatusUnprocessableEntity, "body.secondary_position")

	// setMyPlayerVisibility: коды ошибок
	wantCode(t, "старая версия", e.do(t, http.MethodPut, "/v1/me/player-profile/visibility",
		`{"public":true,"consent_version":"2026-01-01","public_fields":["motto"]}`, ta),
		http.StatusUnprocessableEntity, players.CodeConsentOutdated)
	wantCode(t, "не заполнен", e.do(t, http.MethodPut, "/v1/me/player-profile/visibility",
		`{"public":true,"consent_version":"2026-12-01","public_fields":[]}`, tb),
		http.StatusConflict, players.CodeProfileIncomplete)
	minor := seedPlayer(t, e, "pl_http_minor", city, true, "", "GK", false)
	wantCode(t, "несовершеннолетний", e.do(t, http.MethodPut, "/v1/me/player-profile/visibility",
		`{"public":true,"consent_version":"2026-12-01","public_fields":[]}`, e.session(t, minor)),
		http.StatusConflict, players.CodePublicNotAllowed)
	m = e.ok(t, "visibility", e.do(t, http.MethodPut, "/v1/me/player-profile/visibility",
		`{"public":true,"consent_version":"2026-12-01","public_fields":["motto","height_cm"]}`, ta))
	if v := m["visibility"].(map[string]any); v["public"] != true || v["effective"] != true ||
		m["share_url"] != playersOrigin+"/p/pl_http_a" {
		t.Fatalf("показ всем: %v", m)
	}

	// getPlayerCard: своя, чужая публичная, несуществующая и не публичная — один 404
	if m = e.ok(t, "card own", e.do(t, http.MethodGet, "/v1/players/"+a.String(), "", ta)); m["access"] != "own" {
		t.Fatalf("своя карточка: %v", m)
	}
	m = e.ok(t, "card public", e.do(t, http.MethodGet, "/v1/players/"+a.String(), "", tb))
	if m["access"] != "public" || m["height_cm"] != float64(181) || m["avatar"] != nil {
		t.Fatalf("чужая публичная: %v", m)
	}
	if _, ok := m["secondary_position"]; !ok {
		t.Fatalf("ядро карточки без secondary_position: %v", m)
	}
	missing := e.do(t, http.MethodGet, "/v1/players/"+uuid.Must(uuid.NewV7()).String(), "", tb)
	hidden := e.do(t, http.MethodGet, "/v1/players/"+minor.String(), "", tb)
	wantCode(t, "card missing", missing, http.StatusNotFound, players.CodeNotFound)
	wantCode(t, "card not public", hidden, http.StatusNotFound, players.CodeNotFound)
	if withoutRequestID(missing) != withoutRequestID(hidden) {
		t.Errorf("404 различаются: %s / %s", missing.Body.String(), hidden.Body.String())
	}

	// getPublicPlayerCard
	m = e.ok(t, "public card", e.do(t, http.MethodGet, "/v1/public/players/PL_HTTP_A", "", ""))
	if m["nickname"] != "pl_http_a" || m["via_old_nickname"] != false || m["height_cm"] != float64(181) {
		t.Fatalf("публичная карточка: %v", m)
	}
	if _, ok := m["user_id"]; ok {
		t.Fatalf("user_id у гостя: %v", m)
	}
	wantCode(t, "public missing", e.do(t, http.MethodGet, "/v1/public/players/nobody_here", "", ""),
		http.StatusNotFound, players.CodeNotFound)

	// флаг выключен — включить нельзя (последним: флаг глобальный)
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE feature_flags SET enabled_globally = false WHERE key = 'players_public_profiles'`); err != nil {
		t.Fatal(err)
	}
	wantCode(t, "флаг выключен", e.do(t, http.MethodPut, "/v1/me/player-profile/visibility",
		`{"public":true,"consent_version":"2026-12-01","public_fields":["motto"]}`, ta),
		http.StatusConflict, players.CodePublicDisabled)
}

// Повтор PATCH с тем же Idempotency-Key — сохранённый ответ с теми же заголовками, запись одна.
func TestPlayersHTTPReplay(t *testing.T) {
	t.Parallel()
	e := newCoreEnv(t, withPlayers(nil))
	_, tok := captaincyPlayer(t, e, "pl_replay", captaincyCity(t, e))
	key := uuid.NewString()
	patch := func() *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(context.Background(), http.MethodPatch, "/v1/me/player-profile",
			strings.NewReader(`{"primary_position":"FWD","motto":null}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Idempotency-Key", key)
		return e.v.Do(t, e.h, r)
	}
	first, again := patch(), patch()
	if first.Code != http.StatusOK || again.Code != http.StatusOK || again.Header().Get("Idempotency-Replayed") != "true" ||
		!reflect.DeepEqual(jsonOf(t, again), jsonOf(t, first)) {
		t.Fatalf("повтор: %d %d %v %s", first.Code, again.Code, again.Header(), again.Body.String())
	}
	wantPrivate(t, "повтор", again)
	if n := count(t, e.pool, `SELECT count(*) FROM player_profiles WHERE version = 2`); n != 1 {
		t.Fatalf("профиль записан не один раз: version = 2 у %d строк", n)
	}
}

// Свои данные и карточка для вошедшего — Cache-Control: private, no-store (спека §6.2).
func TestOwnNoStore(t *testing.T) {
	t.Parallel()
	e := newCoreEnv(t, withPlayers(nil))
	a, ta := captaincyPlayer(t, e, "pl_own", captaincyCity(t, e))
	for _, c := range []struct{ what, method, path, body string }{
		{"getMyPlayerProfile", http.MethodGet, "/v1/me/player-profile", ""},
		{"updateMyPlayerProfile", http.MethodPatch, "/v1/me/player-profile", `{"primary_position":"GK"}`},
		{"setMyPlayerVisibility", http.MethodPut, "/v1/me/player-profile/visibility",
			`{"public":true,"consent_version":"2026-12-01","public_fields":[]}`},
		{"getPlayerCard", http.MethodGet, "/v1/players/" + a.String(), ""},
	} {
		rec := e.do(t, c.method, c.path, c.body, ta)
		e.ok(t, c.what, rec)
		wantPrivate(t, c.what, rec)
	}
}

// Публичная карточка — Cache-Control: no-store: API её не кэширует, граница отзыва — у веба (спека §6.2, ревью C1).
func TestPublicCardNoStore(t *testing.T) {
	t.Parallel()
	e := newCoreEnv(t, withPlayers(nil))
	seedPlayer(t, e, "pl_nostore", captaincyCity(t, e), false, "", "MID", true)
	rec := e.do(t, http.MethodGet, "/v1/public/players/pl_nostore", "", "")
	e.ok(t, "public card", rec)
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control %q", got)
	}
}

// Единый 404 публичной карточки: нет ника, скрыт (удаляется), несовершеннолетний, удалён, забанен, не публичен,
// неверная форма ника — побайтно одно тело (кроме request_id) и одни заголовки (кроме даты).
func TestPublicCardSame404(t *testing.T) {
	t.Parallel()
	e := newCoreEnv(t, withPlayers(nil))
	city := captaincyCity(t, e)
	seedPlayer(t, e, "pl_hidden", city, false, "pending_deletion", "MID", true)
	seedPlayer(t, e, "pl_minor", city, true, "", "MID", true)
	seedPlayer(t, e, "pl_deleted", city, false, "deleted", "MID", true)
	seedPlayer(t, e, "pl_banned", city, false, "banned", "MID", true)
	seedPlayer(t, e, "pl_private", city, false, "", "MID", false)
	seedPlayer(t, e, "pl_visible", city, false, "", "MID", true)
	if rec := e.do(t, http.MethodGet, "/v1/public/players/pl_visible", "", ""); rec.Code != http.StatusOK {
		t.Fatalf("проверка вхолостую: публичный игрок — %d %s", rec.Code, rec.Body.String())
	}
	var (
		base     *httptest.ResponseRecorder
		baseName string
	)
	for _, nick := range []string{"nobody_here", "pl_hidden", "pl_minor", "pl_deleted", "pl_banned", "pl_private",
		"a%01b", "%E2%80%AE", "%D0%BD%D0%B8%D0%BA%20x"} {
		rec := e.do(t, http.MethodGet, "/v1/public/players/"+nick, "", "")
		wantCode(t, nick, rec, http.StatusNotFound, players.CodeNotFound)
		if base == nil {
			base, baseName = rec, nick
			continue
		}
		if withoutRequestID(rec) != withoutRequestID(base) {
			t.Errorf("%s: тело %s, у %s — %s", nick, rec.Body.String(), baseName, base.Body.String())
		}
		got, want := maps.Clone(rec.Header()), maps.Clone(base.Header())
		delete(got, "Date")
		delete(want, "Date")
		if !maps.EqualFunc(got, want, func(a, b []string) bool { return strings.Join(a, "\n") == strings.Join(b, "\n") }) {
			t.Errorf("%s: заголовки %v, у %s — %v", nick, got, baseName, want)
		}
	}
	// длиннее 64 символов — 400 валидатора по схеме (maxLength 64), а не 404 сервиса
	wantField(t, "длиннее 64 символов", invalid(t, e, http.MethodGet,
		"/v1/public/players/"+strings.Repeat("a", 65), "", ""), http.StatusBadRequest, "path.nickname")
}

// Ник в пути — в percent-encoding (кириллица — 6 символов на букву), валидатор проверяет его после декодирования, как
// получит хендлер: ник из 20 кириллических букв (предел identity, 120 символов кодировки) открывает карточку, 65 букв —
// 400 validation.failed path.nickname maxLength по схеме (maxLength 64).
func TestPublicCardEncodedNickname(t *testing.T) {
	t.Parallel()
	e := newCoreEnv(t, withPlayers(nil))
	const nick = "футболистзвездаполей" // 20 букв
	seedPlayer(t, e, nick, captaincyCity(t, e), false, "", "MID", true)
	m := e.ok(t, "20 кириллических букв", e.do(t, http.MethodGet, "/v1/public/players/"+url.PathEscape(nick), "", ""))
	if m["nickname"] != nick {
		t.Fatalf("карточка: %v", m)
	}
	long := url.PathEscape(strings.Repeat("ж", 65))
	rec := invalid(t, e, http.MethodGet, "/v1/public/players/"+long, "", "")
	wantField(t, "65 кириллических букв", rec, http.StatusBadRequest, "path.nickname")
	if !strings.Contains(rec.Body.String(), `"code":"maxLength"`) {
		t.Errorf("65 кириллических букв: правило не maxLength: %s", rec.Body.String())
	}
}

// bffSecret — секрет BFF тестов (≥ 32 символов).
var bffSecret = strings.Repeat("s", 32)

// bffPeer — доверенный BFF: httptest шлёт с 192.0.2.1.
var bffPeer = peer.Config{BFFNets: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}, BFFSecrets: []string{bffSecret}}

// viaBFF — запрос от BFF веба с IP гостя client.
func viaBFF(r *http.Request, client string) *http.Request {
	r.Header.Set(peer.HeaderBFFSecret, bffSecret)
	r.Header.Set(peer.HeaderClientIP, client)
	return r
}

// getPublicPlayerCard — класс public_read по IP гостя из X-WF-Client-IP доверенного BFF (спека §6.3): лимит класса 1 —
// второй запрос того же гостя 429, другой гость за тем же BFF — не 429. Класс default (60/мин) второй запрос
// пропустил бы.
func TestPublicCardRateLimitClass(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	o.Peer = bffPeer
	o.Limiter = ratelimit.NewPG(o.DB, clock.System, ratelimit.Players)
	o.RateRules = ratelimit.DefaultRules()
	r := o.RateRules["public_read"]
	r.IP = ratelimit.Policy{Limit: 1, Period: time.Hour}
	o.RateRules["public_read"] = r
	h, err := public.NewHandler(slog.New(slog.DiscardHandler), o)
	if err != nil {
		t.Fatal(err)
	}
	get := func(client string) int {
		r := viaBFF(httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/public/players/nobody_here", nil), client)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	if first, second := get("203.0.113.10"), get("203.0.113.10"); first != http.StatusNotFound || second != http.StatusTooManyRequests {
		t.Fatalf("тот же гость: %d, %d — ждали 404, 429", first, second)
	}
	if other := get("203.0.113.11"); other != http.StatusNotFound {
		t.Fatalf("другой гость за тем же BFF: %d — лимит не по IP гостя", other)
	}
}

// client_kind журнала согласий — по peer: через BFF — web, иначе mobile.
func TestPlayersHTTPClientKind(t *testing.T) {
	t.Parallel()
	e := newCoreEnv(t, withPlayers(nil), func(o *public.Options, _ *clocktest.Fake) { o.Peer = bffPeer })
	uid, tok := captaincyPlayer(t, e, "pl_kind", captaincyCity(t, e))
	e.ok(t, "patch", e.do(t, http.MethodPatch, "/v1/me/player-profile", `{"primary_position":"DEF"}`, tok))
	put := func(body string, bff bool) {
		r := httptest.NewRequestWithContext(context.Background(), http.MethodPut, "/v1/me/player-profile/visibility",
			strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tok)
		r.Header.Set("Idempotency-Key", uuid.NewString())
		if bff {
			viaBFF(r, "203.0.113.20")
		}
		e.ok(t, body, e.v.Do(t, e.h, r))
	}
	put(`{"public":true,"consent_version":"2026-12-01","public_fields":[]}`, false)
	put(`{"public":false,"public_fields":[]}`, true)
	for action, want := range map[string]string{"granted": "mobile", "revoked": "web"} {
		var got string
		if err := e.pool.QueryRow(context.Background(), `SELECT client_kind::text FROM player_public_consents
			WHERE user_id = $1 AND action = $2`, uid, action).Scan(&got); err != nil || got != want {
			t.Errorf("%s: client_kind %q %v, ждали %q", action, got, err, want)
		}
	}
}

// localeGeo — geo, который запоминает язык запроса города.
type localeGeo struct {
	geo.Service
	locales []string
}

func (g *localeGeo) City(ctx context.Context, id uuid.UUID, locale string) (geo.CityDetails, error) {
	g.locales = append(g.locales, locale)
	return g.Service.City(ctx, id, locale)
}

// Accept-Language → язык города карточки (как geo): первый поддерживаемый, регион отбрасывается; нет заголовка или
// поддерживаемого — "" (язык страны).
func TestPlayersHTTPLocale(t *testing.T) {
	t.Parallel()
	g := &localeGeo{}
	e := newCoreEnv(t, func(o *public.Options, clk *clocktest.Fake) {
		g.Service = geo.New(o.DB)
		withPlayers(g)(o, clk)
	})
	uid := seedPlayer(t, e, "pl_locale", captaincyCity(t, e), false, "", "MID", true)
	for _, path := range []string{"/v1/public/players/pl_locale", "/v1/players/" + uid.String()} {
		g.locales = nil
		for _, lang := range []string{"en-US,en;q=0.9", "", "xx", "fr;q=0.9, ru;q=0.8"} {
			r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil)
			r.Header.Set("Authorization", "Bearer "+e.witness)
			if lang != "" {
				r.Header.Set("Accept-Language", lang)
			}
			e.ok(t, path+" "+lang, e.v.Do(t, e.h, r))
		}
		if got := strings.Join(g.locales, ","); got != "en,,,ru" {
			t.Errorf("%s: языки города %q", path, got)
		}
	}
}

// requestIDField — поле request_id тела Problem (у каждого ответа своё).
var requestIDField = regexp.MustCompile(`"request_id":"[^"]*"`)

// withoutRequestID — тело ответа без значения request_id.
func withoutRequestID(rec *httptest.ResponseRecorder) string {
	return requestIDField.ReplaceAllString(rec.Body.String(), `"request_id":""`)
}

// invalid — запрос, нарушающий контракт (его отвергает валидатор сервера), мимо сверки теста с контрактом: e.v
// такой запрос не пропустил бы.
func invalid(t *testing.T, e *coreEnv, method, path, body, bearer string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	if method != http.MethodGet {
		r.Header.Set("Idempotency-Key", uuid.NewString())
	}
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	return rec
}
