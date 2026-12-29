package public_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strings"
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
	"wf/backend/internal/matches"
	"wf/backend/internal/pitches"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/flags"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/humancheck"
	"wf/backend/internal/platform/ipgeo"
	"wf/backend/internal/platform/keys"
	"wf/backend/internal/platform/password"
	"wf/backend/internal/platform/peer"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/ratelimit"
	"wf/backend/internal/platform/risk"
	"wf/backend/internal/platform/testkit/apitest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/platform/token"
	"wf/backend/internal/players"
	playershttp "wf/backend/internal/players/httpapi"
	"wf/backend/internal/teams"
	teamshttp "wf/backend/internal/teams/httpapi"
)

// minVersionPath — анонимная операция класса default без базы (версии — подделка): на ней стоят
// стражи конвейера; раньше — /v1/health, удалён из контракта (спека geo §4.4).
const minVersionPath = "/v1/app/min-version?platform=ios"

// testOptions — рабочий набор зависимостей: лимиты пропускают всё, сессий нет, ключ токенов —
// новый на каждый тест, база — чистая (идемпотентность), geo и версии — подделки.
func testOptions(t *testing.T) public.Options {
	t.Helper()
	seed, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	k, err := token.ParseKeys([]string{seed})
	if err != nil {
		t.Fatal(err)
	}
	pool := dbtest.NewPool(t)
	g := &fakeGeo{}
	tokens := token.NewIssuer(k, clock.System)
	idh := liveIdentity(t, pool, tokens)
	return public.Options{
		DB:          pool,
		Tokens:      tokens,
		Identity:    idh,
		Sessions:    auth.NoSessions,
		Limiter:     ratelimit.Unlimited,
		RateRules:   ratelimit.DefaultRules(),
		Geo:         g,
		AppVersions: &fakeVersions{},
		// players — настоящие ручки на подделке geo (тот же geo, что Options.Geo, как в cmd/api)
		Players: playershttp.New(players.New(players.Deps{DB: pool, Clock: clock.System, Geo: g})),
		// pitches — подделка сервиса (настоящий собирается только в cmd/api: archtest, pitches_http_test.go)
		Pitches: nostubPitchesHandler,
		// teams — настоящие ручки на подделке geo (как players), кроме смены города (nostubTeams); сквозные тесты на
		// сборке процесса — cmd/api/teams_test.go, teams_captaincy_test.go
		Teams: teamshttp.New(nostubTeams{teams.New(teams.Deps{DB: pool, Clock: clock.System, Geo: g, InviteKeys: inviteRing(t),
			Identity: newOf(teams.Deps{}.Identity)})}, idh),
	}
}

// nostubTeams — настоящий сервис teams, у которого подменена только смена города: операции identity в его транзакции
// (identity/intx) сборке internal/httpapi archtest импортировать не даёт — Deps.Identity здесь пустой, и ChangeCity на
// нём упала бы паникой. Смена города на настоящей сборке — TestTeamsCaptaincyHTTP, TestChangeMyCityReturnsMe (cmd/api).
type nostubTeams struct{ teams.Service }

func (nostubTeams) ChangeCity(context.Context, uuid.UUID, uuid.UUID, []teams.CityChoice) error {
	return teams.ErrCityChangeNeedsChoices
}

// newOf — пустое значение типа указателя, пакет которого здесь импортировать нельзя.
func newOf[T any](*T) *T { return new(T) }

// inviteRing — кольцо кодов ссылок teams из одного случайного ключа (teams.New без кольца паникует).
func inviteRing(t *testing.T) *keys.Ring {
	t.Helper()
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

// Страж спеки §12.4: операцию с тегом <модуль> реализует хендлер этого модуля.
func TestOperationsImplementedByTaggedModule(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	ops, err := apitest.Operations(spec)
	if err != nil {
		t.Fatal(err)
	}
	if len(ops) == 0 {
		t.Fatal("в контракте нет операций — страж проверяет вхолостую")
	}
	owners := apitest.Owners(reflect.TypeOf(public.Server{}), apitest.ModuleOf)
	for _, v := range apitest.TagViolations(ops, owners) {
		t.Error(v)
	}
}

// Валидатор пропускает маршрут не из контракта — 404 отвечает роутер в формате Problem.
func TestUnknownRouteIsProblemThroughValidator(t *testing.T) {
	t.Parallel()
	h, err := public.NewHandler(slog.New(slog.DiscardHandler), testOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/nope", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"http.not_found"`) {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// Страж проводки: лимит тела и валидатор стоят в цепочке хендлера — тело больше
// httpx.MaxBodyBytes отвергается до strict-хендлера, даже у операции без тела.
func TestOversizedBodyIsRejected(t *testing.T) {
	t.Parallel()
	h, err := public.NewHandler(slog.New(slog.DiscardHandler), testOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(strings.Repeat("a", httpx.MaxBodyBytes+1))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, minVersionPath, body))
	if rec.Code != http.StatusRequestEntityTooLarge || !strings.Contains(rec.Body.String(), `"code":"request.too_large"`) {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
}

// Страж спеки §12.4 «коды ошибок задокументированы»: коды платформы (httpx.PlatformCodes)
// и x-error-codes-common контракта совпадают в обе стороны.
func TestPlatformCodesDocumented(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	v, err := apitest.CommonCodeViolations(spec, httpx.PlatformCodes)
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range v {
		t.Error(msg)
	}
}

// Спека сотрудников §5.1 (D18): коды конвейера admin-api и подтверждений (httpx.AdminPlatformCodes)
// в публичный контракт не попадают — ни в общие коды, ни в коды операций.
func TestAdminCodesNotInPublic(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	byOp, err := apitest.OperationCodes(spec)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(spec.Extensions["x-error-codes-common"])
	if err != nil {
		t.Fatal(err)
	}
	var common []string
	if err := json.Unmarshal(b, &common); err != nil {
		t.Fatal(err)
	}
	byOp["x-error-codes-common"] = common
	for where, codes := range byOp {
		for _, c := range codes {
			if slices.Contains(httpx.AdminPlatformCodes, c) {
				t.Errorf("%s: код админки %s в публичном контракте", where, c)
			}
		}
	}
}

// Страж «коды модуля задокументированы» (.claude/rules/backend-http.md): geo.PublicCodes и x-error-codes
// операций с тегом geo публичного контракта совпадают в обе стороны. Админские коды geo сверяет
// TestGeoAdminCodesDocumented (internal/httpapi/admin) с geo.AdminCodes.
func TestGeoCodesDocumented(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var documented []string
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if !slices.Equal(op.Tags, []string{"geo"}) {
				continue
			}
			raw, ok := op.Extensions["x-error-codes"]
			if !ok {
				t.Fatalf("%s: нет x-error-codes", op.OperationID)
			}
			// значение расширения — json.RawMessage или []any, в зависимости от загрузчика
			b, err := json.Marshal(raw)
			if err != nil {
				t.Fatal(err)
			}
			var codes []string
			if err := json.Unmarshal(b, &codes); err != nil {
				t.Fatalf("%s: x-error-codes — не список строк: %v", op.OperationID, err)
			}
			documented = append(documented, codes...)
		}
	}
	slices.Sort(documented)
	documented = slices.Compact(documented)
	want := slices.Sorted(slices.Values(geo.PublicCodes))
	if !slices.Equal(documented, want) {
		t.Fatalf("x-error-codes операций geo %v, geo.PublicCodes %v", documented, want)
	}
}

// Swagger (/docs) — только по флагу: без него маршрута нет, ответ — обычный 404 Problem.
// С флагом контракт отдаётся ровно тот, что вшит в бинарник.
func TestDocsOnlyWhenEnabled(t *testing.T) {
	t.Parallel()
	get := func(h http.Handler, path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, path, nil))
		return rec
	}
	off, err := public.NewHandler(slog.New(slog.DiscardHandler), testOptions(t))
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(off, "/docs"); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"http.not_found"`) {
		t.Fatalf("без флага: status = %d, body = %s", rec.Code, rec.Body.String())
	}
	o := testOptions(t)
	o.Docs = true
	on, err := public.NewHandler(slog.New(slog.DiscardHandler), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(on, "/docs"); rec.Code != http.StatusOK {
		t.Fatalf("/docs: status = %d", rec.Code)
	}
	want, err := oapi.GetSpecJSON()
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(on, "/docs/openapi.json"); rec.Code != http.StatusOK || rec.Body.String() != string(want) {
		t.Fatalf("/docs/openapi.json: status = %d", rec.Code)
	}
}

// Конвейер собран: на анонимной операции Authorization не читается (битый токен — запрос идёт
// анонимно), rate limit — до хендлера; на операции с bearer аутентификация стоит до rate limit.
func TestPipelineWired(t *testing.T) {
	t.Parallel()
	get := func(h http.Handler, authz string) *httptest.ResponseRecorder {
		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, minVersionPath, nil)
		if authz != "" {
			r.Header.Set("Authorization", authz)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	o := testOptions(t)
	h, err := public.NewHandler(slog.New(slog.DiscardHandler), o)
	if err != nil {
		t.Fatal(err)
	}
	// min-version — security: []: клиент с истёкшим токеном в заголовке не получает 401
	if rec := get(h, "Bearer garbage"); rec.Code != http.StatusOK {
		t.Fatalf("анонимная операция, битый токен: %d %s — ждали 200", rec.Code, rec.Body.String())
	}

	o.Limiter = denyAll{}
	h, err = public.NewHandler(slog.New(slog.DiscardHandler), o)
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(h, ""); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("лимит: %d %v", rec.Code, rec.Header())
	}

	// Порядок на операции с bearer — обязательным и опциональным ([{}, {bearer: []}]): в контракте
	// такой операции пока нет, поэтому security у min-version подменяется. Аутентификация стоит до
	// rate limit — это принятый порядок спеки §6.1, а не защита: битый токен получает 401, не
	// расходуя лимит, и перебор токенов лимитом не сдерживается (остаток M-3 — спека identity).
	for name, sec := range map[string]openapi3.SecurityRequirements{
		"обязательный bearer": {{"bearer": {}}},
		"опциональный bearer": {{}, {"bearer": {}}},
	} {
		spec, err := oapi.GetSpec()
		if err != nil {
			t.Fatal(err)
		}
		spec.Paths.Find("/v1/app/min-version").Get.Security = &sec
		h, err := public.NewHandlerWithSpec(slog.New(slog.DiscardHandler), o, spec)
		if err != nil {
			t.Fatal(err)
		}
		if rec := get(h, "Bearer garbage"); rec.Code != http.StatusUnauthorized ||
			!strings.Contains(rec.Body.String(), `"code":"auth.unauthenticated"`) {
			t.Fatalf("%s, битый токен при исчерпанном лимите: %d %s — ждали 401 (auth до ratelimit)",
				name, rec.Code, rec.Body.String())
		}
	}
}

// Render за Cloudflare (пир 10.x / без локального прокси): все клиенты приходят от одного пира
// балансировщика с одним узлом CDN правее в X-Forwarded-For. С заголовком CDN клиенты не делят
// лимит по IP; второй запрос того же клиента — 429 (лимит действительно считается по адресу из
// заголовка).
func TestRateLimitByClientIPHeader(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	o.Peer = peer.Config{
		TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")},
		ClientIPHeader: "CF-Connecting-IP",
	}
	o.Limiter = ratelimit.NewPG(o.DB, clock.System, ratelimit.Players)
	o.RateRules = ratelimit.DefaultRules()
	d := o.RateRules[ratelimit.DefaultClass]
	d.IP = ratelimit.Policy{Limit: 1, Period: time.Hour}
	o.RateRules[ratelimit.DefaultClass] = d
	h, err := public.NewHandler(slog.New(slog.DiscardHandler), o)
	if err != nil {
		t.Fatal(err)
	}
	get := func(client string) int {
		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, minVersionPath, nil)
		r.RemoteAddr = "10.0.0.5:4000"
		r.Header.Set("X-Forwarded-For", client+", 104.16.0.1")
		r.Header.Set("CF-Connecting-IP", client)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Code
	}
	if code := get("203.0.113.7"); code != http.StatusOK {
		t.Fatalf("первый клиент: %d", code)
	}
	if code := get("198.51.100.8"); code != http.StatusOK {
		t.Fatalf("второй клиент за тем же узлом CDN: %d — лимит общий", code)
	}
	if code := get("203.0.113.7"); code != http.StatusTooManyRequests {
		t.Fatalf("первый клиент повторно: %d — ждали 429", code)
	}
}

type denyAll struct{}

func (denyAll) Allow(context.Context, string, ratelimit.Policy) (ratelimit.Result, error) {
	return ratelimit.Result{RetryAfter: 5 * time.Second}, nil
}
func (denyAll) Add(context.Context, string, ratelimit.Policy) error          { return nil }
func (denyAll) Over(context.Context, string, ratelimit.Policy) (bool, error) { return true, nil }

// Без зависимостей хендлер не собирается: забытый в main лимитер, токены, geo или версии — отказ старта.
func TestNewHandlerRequiresDependencies(t *testing.T) {
	t.Parallel()
	full := testOptions(t)
	for name, mutate := range map[string]func(*public.Options){
		"без базы":     func(o *public.Options) { o.DB = nil },
		"без токенов":  func(o *public.Options) { o.Tokens = nil },
		"без сессий":   func(o *public.Options) { o.Sessions = nil },
		"без лимитера": func(o *public.Options) { o.Limiter = nil },
		"без правил":   func(o *public.Options) { o.RateRules = nil },
		"без geo":      func(o *public.Options) { o.Geo = nil },
		"без версий":   func(o *public.Options) { o.AppVersions = nil },
		"нет класса default": func(o *public.Options) {
			o.RateRules = ratelimit.Rules{"auth": ratelimit.DefaultRules()["auth"]} // нет default
		},
		"невалидная политика": func(o *public.Options) {
			r := ratelimit.DefaultRules()
			d := r[ratelimit.DefaultClass]
			d.IP = ratelimit.Policy{Limit: 5} // без периода: Allow ошибался бы, а лимит молча не работал
			r[ratelimit.DefaultClass] = d
			o.RateRules = r
		},
	} {
		o := full
		mutate(&o)
		if _, err := public.NewHandler(slog.New(slog.DiscardHandler), o); err == nil {
			t.Errorf("%s: собрано", name)
		}
	}
}

// Опечатка класса в API_RATE_LIMITS (atuh вместо auth) — отказ старта с именем класса, а не
// переопределение, которое молча ни на что не действует.
func TestNewHandlerRejectsStrayRateClass(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	r, err := ratelimit.ParseRules("atuh.ip=30/1m:10", ratelimit.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	o.RateRules = r
	if _, err := public.NewHandler(slog.New(slog.DiscardHandler), o); err == nil || !strings.Contains(err.Error(), "atuh") {
		t.Fatalf("err = %v", err)
	}
}

// Страж: каждый класс x-rate-limit контракта описан в правилах по умолчанию (иначе API не
// стартует). С findNearestCity (geo_nearest) x-rate-limit в контракте есть — пустой список значит,
// что страж проверяет вхолостую.
func TestRateLimitClassesKnown(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	// при пустых правилах UnknownClasses перечисляет все операции с x-rate-limit
	if len(ratelimit.UnknownClasses(spec, ratelimit.Rules{})) == 0 {
		t.Fatal("в контракте нет ни одной операции с x-rate-limit — страж проверяет вхолостую")
	}
	for _, v := range ratelimit.UnknownClasses(spec, ratelimit.DefaultRules()) {
		t.Error(v)
	}
}

// Защита в глубину: chi сопоставляет {param} с пустым сегментом, а маршрутизатор контракта — нет,
// поэтому без httpx.Route конвейер (валидатор, лимит, идемпотентность) пропущен. Такой запрос не
// доходит до хендлера: у обязательного параметра пути (slug) пустое значение — ошибка биндинга, её
// отвечает httpx.NotFoundWithoutRoute (404 http.not_found). Тест идёт через это звено; звено
// httpx.RequireRoute интеграционно на текущем контракте не воспроизвести — его стережёт юнит-тест
// httpx.TestRequireRoute.
func TestEmptyPathParamNeverReachesHandler(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	geoFake := &fakeGeo{}
	o.Geo = geoFake
	h, err := public.NewHandler(slog.New(slog.DiscardHandler), o)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/v1/cities/by-slug/", nil))
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"http.not_found"`) {
		t.Fatalf("status = %d, body = %s", rec.Code, rec.Body.String())
	}
	if len(geoFake.calls) != 0 {
		t.Fatalf("хендлер вызван: %v", geoFake.calls)
	}
}

// Страж «коды модуля задокументированы» для identity (спека identity §6.5, план I-1): коды identity.* в x-error-codes
// операций с тегом identity публичного контракта и identity.PublicCodes совпадают в обе стороны. Админские коды —
// TestIdentityAdminCodesDocumented (internal/httpapi/admin), коды для операций других модулей — CrossModuleCodes
// (TestCrossModuleCodesNotInIdentityOps).
func TestIdentityCodesDocumented(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	ops, err := apitest.Operations(spec)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, op := range ops {
		if op.Tag == "identity" {
			n++
		}
	}
	if n == 0 {
		t.Fatal("в контракте нет операций тега identity — страж проверяет вхолостую")
	}
	var documented []string
	for _, c := range tagCodes(t, spec, "identity") {
		if strings.HasPrefix(c, "identity.") {
			documented = append(documented, c)
		}
	}
	if want := slices.Sorted(slices.Values(identity.PublicCodes)); !slices.Equal(documented, want) {
		t.Fatalf("коды identity.* операций identity %v, identity.PublicCodes %v", documented, want)
	}
}

// Страж «коды модуля задокументированы» для pitches (спека pitches §6.4; план pitches, Task 1): коды pitches.* в
// x-error-codes операций тега pitches публичного контракта и pitches.PublicCodes совпадают в обе стороны; кодов
// pitches.* у операций других модулей нет. Админские коды — TestPitchesAdminCodesDocumented (internal/httpapi/admin).
func TestPitchesPublicCodesDocumented(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var documented []string
	for _, c := range tagCodes(t, spec, "pitches") {
		if strings.HasPrefix(c, "pitches.") {
			documented = append(documented, c)
		}
	}
	if len(documented) == 0 {
		t.Fatal("в контракте нет кодов pitches.* у операций тега pitches — страж проверяет вхолостую")
	}
	if want := slices.Sorted(slices.Values(pitches.PublicCodes)); !slices.Equal(documented, want) {
		t.Fatalf("коды pitches.* операций pitches %v, pitches.PublicCodes %v", documented, want)
	}
	byOp, err := apitest.OperationCodes(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if slices.Equal(op.Tags, []string{"pitches"}) {
				continue
			}
			for _, c := range byOp[op.OperationID] {
				if strings.HasPrefix(c, "pitches.") {
					t.Errorf("%s: код %s у операции другого модуля", op.OperationID, c)
				}
			}
		}
	}
}

// Страж «коды модуля задокументированы» для teams (спека teams §6.4; план teams 1, Task 2): коды teams.* в
// x-error-codes операций тега teams публичного контракта и teams.PublicCodes совпадают в обе стороны; кодов teams.* у
// операций других модулей нет. Админские коды — TestTeamsAdminCodesDocumented (internal/httpapi/admin).
func TestTeamsPublicCodesDocumented(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var documented []string
	for _, c := range tagCodes(t, spec, "teams") {
		if strings.HasPrefix(c, "teams.") {
			documented = append(documented, c)
		}
	}
	if len(documented) == 0 {
		t.Fatal("в контракте нет кодов teams.* у операций тега teams — страж проверяет вхолостую")
	}
	if want := slices.Sorted(slices.Values(teams.PublicCodes)); !slices.Equal(documented, want) {
		t.Fatalf("коды teams.* операций teams %v, teams.PublicCodes %v", documented, want)
	}
	byOp, err := apitest.OperationCodes(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if slices.Equal(op.Tags, []string{"teams"}) {
				continue
			}
			for _, c := range byOp[op.OperationID] {
				if strings.HasPrefix(c, "teams.") {
					t.Errorf("%s: код %s у операции другого модуля", op.OperationID, c)
				}
			}
		}
	}
}

// Страж «коды модуля задокументированы» для matches (спека matches §6.3; план matches 1, Task 1б): коды matches.* в
// x-error-codes операций тега matches публичного контракта и matches.PublicCodes совпадают в обе стороны; кодов matches.*
// у операций других модулей нет. Админские коды — TestMatchesAdminCodesDocumented (internal/httpapi/admin).
func TestMatchesPublicCodesDocumented(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var documented []string
	for _, c := range tagCodes(t, spec, "matches") {
		if strings.HasPrefix(c, "matches.") {
			documented = append(documented, c)
		}
	}
	if len(documented) == 0 {
		t.Fatal("в контракте нет кодов matches.* у операций тега matches — страж проверяет вхолостую")
	}
	if want := slices.Sorted(slices.Values(matches.PublicCodes)); !slices.Equal(documented, want) {
		t.Fatalf("коды matches.* операций matches %v, matches.PublicCodes %v", documented, want)
	}
	byOp, err := apitest.OperationCodes(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if slices.Equal(op.Tags, []string{"matches"}) {
				continue
			}
			for _, c := range byOp[op.OperationID] {
				if strings.HasPrefix(c, "matches.") {
					t.Errorf("%s: код %s у операции другого модуля", op.OperationID, c)
				}
			}
		}
	}
}

// Страж «коды модуля задокументированы» для players (спека players §6.4; план players, Task 1): коды players.* в
// x-error-codes операций тега players публичного контракта и players.PublicCodes совпадают в обе стороны; кодов
// players.* у операций других модулей нет. Админские коды — TestPlayersAdminCodesDocumented (internal/httpapi/admin).
func TestPlayersPublicCodesDocumented(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var documented []string
	for _, c := range tagCodes(t, spec, "players") {
		if strings.HasPrefix(c, "players.") {
			documented = append(documented, c)
		}
	}
	if len(documented) == 0 {
		t.Fatal("в контракте нет кодов players.* у операций тега players — страж проверяет вхолостую")
	}
	if want := slices.Sorted(slices.Values(players.PublicCodes)); !slices.Equal(documented, want) {
		t.Fatalf("коды players.* операций players %v, players.PublicCodes %v", documented, want)
	}
	byOp, err := apitest.OperationCodes(spec)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if slices.Equal(op.Tags, []string{"players"}) {
				continue
			}
			for _, c := range byOp[op.OperationID] {
				if strings.HasPrefix(c, "players.") {
					t.Errorf("%s: код %s у операции другого модуля", op.OperationID, c)
				}
			}
		}
	}
}

// План I-1, R9: коды identity.CrossModuleCodes (identity.restricted) отдают операции других модулей; у операций тега
// identity их нет — ограничение captain в заявке приходит причиной restricted в reasons (спека §6.6).
func TestCrossModuleCodesNotInIdentityOps(t *testing.T) {
	t.Parallel()
	if len(identity.CrossModuleCodes) == 0 {
		t.Fatal("identity.CrossModuleCodes пуст — страж проверяет вхолостую")
	}
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range tagCodes(t, spec, "identity") {
		if slices.Contains(identity.CrossModuleCodes, c) {
			t.Errorf("код других модулей %s в x-error-codes операции identity", c)
		}
	}
}

// tagCodes — коды x-error-codes всех операций контракта с этим тегом, по алфавиту без повторов.
func tagCodes(t *testing.T, spec *openapi3.T, tag string) []string {
	t.Helper()
	var out []string
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if !slices.Equal(op.Tags, []string{tag}) {
				continue
			}
			b, err := json.Marshal(op.Extensions["x-error-codes"])
			if err != nil {
				t.Fatal(err)
			}
			var codes []string
			if err := json.Unmarshal(b, &codes); err != nil {
				t.Fatalf("%s: x-error-codes — не список строк: %v", op.OperationID, err)
			}
			out = append(out, codes...)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// liveIdentity — настоящий identity на базе теста (план I-2, Task 8, I9): задачи 10–18 реализуют операции на нём,
// не трогая сборку. Кольца — новые на тест, хэшер — параметры по умолчанию, PoW — настоящий, город по IP — нет.
func liveIdentity(t *testing.T, pool *pgxpool.Pool, tokens *token.Issuer) identityhttp.Handler {
	t.Helper()
	ring := func() *keys.Ring {
		s, err := keys.Generate()
		if err != nil {
			t.Fatal(err)
		}
		r, err := keys.NewRing([]string{s})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	powKey, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	pow, err := humancheck.NewPoW(pool, clock.System, humancheck.PoWConfig{Keys: []string{powKey}, TTL: time.Minute,
		MaxNumber: 1000})
	if err != nil {
		t.Fatal(err)
	}
	hasher, err := password.NewHasher(password.DefaultParams(), 1)
	if err != nil {
		t.Fatal(err)
	}
	limiter := ratelimit.NewPG(pool, clock.System, ratelimit.Players)
	assessor, err := risk.NewAssessor(limiter, risk.DefaultPolicies())
	if err != nil {
		t.Fatal(err)
	}
	legal, err := identity.ParseLegalDocuments("terms=2026-11-01|https://example.com/terms,privacy=2026-11-01|https://example.com/privacy")
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	ins, err := river.NewClient(riverpgxv5.New(pool), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	h, err := identityhttp.New(identity.Deps{Pool: pool, Clock: clock.System, Secrets: ring(), Devices: ring(),
		Hasher: hasher, Limiter: limiter, LimiterTx: pgLimiterTx, Risk: assessor, Human: pow, Geo: geo.New(pool), Flags: flags.NewStore(pool),
		IPGeo: ipgeo.None, Legal: legal, Tokens: tokens, River: ins, Attestor: identity.AttestOff{},
		Providers: identity.NoProviders{}, TOTPIssuer: "WF test", Log: log, CaptainChecks: allowCaptainChecks()})
	if err != nil {
		t.Fatal(err)
	}
	return h
}

// pgLimiterTx — LimiterTx сборок identity в тестах: тот же ratelimit.PG на соединении транзакции.
func pgLimiterTx(tx pgx.Tx) ratelimit.Limiter {
	return ratelimit.NewPG(tx, clock.System, ratelimit.Players)
}
