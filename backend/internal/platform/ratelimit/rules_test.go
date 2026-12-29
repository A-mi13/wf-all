package ratelimit_test

import (
	"slices"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"wf/backend/internal/platform/ratelimit"
)

func TestDefaultRulesValid(t *testing.T) {
	t.Parallel()
	r := ratelimit.DefaultRules()
	for _, class := range []string{"default", "auth", "geo_nearest", "staff_auth"} {
		cp, ok := r[class]
		if !ok {
			t.Fatalf("нет класса %s", class)
		}
		for _, p := range []ratelimit.Policy{cp.IP, cp.User, cp.Device} {
			if err := p.Validate(); err != nil {
				t.Fatalf("%s: %v", class, err)
			}
		}
	}
	if r["default"].IP.Limit == 0 {
		t.Fatal("default без лимита по IP")
	}
}

// Спека geo §4.2: автоопределение города — свой класс geo_nearest, только по IP (ручка анонимная):
// 30 запросов в минуту со всплеском 10. Правило — раньше класса в контракте: иначе API не стартует
// (ratelimit.UnknownClasses).
func TestDefaultRulesGeoNearest(t *testing.T) {
	t.Parallel()
	cp, ok := ratelimit.DefaultRules()["geo_nearest"]
	if !ok {
		t.Fatal("нет класса geo_nearest")
	}
	want := ratelimit.ClassPolicy{IP: ratelimit.Policy{Limit: 30, Period: time.Minute, Burst: 10}}
	if cp != want {
		t.Fatalf("geo_nearest = %+v, want %+v", cp, want)
	}
}

// Спека сотрудников §4.6, §5.1: вход в админку и шаги второго фактора (/v1/staff/auth/*) — класс
// staff_auth: по IP 30 в минуту со всплеском 15, по сотруднику 20 в минуту со всплеском 10. Тот же
// IP-ключ считает отказы сессии (перебор cookie). Правило — раньше класса в контракте admin: иначе
// admin-api не стартует (ratelimit.UnknownClasses).
func TestDefaultRulesStaffAuth(t *testing.T) {
	t.Parallel()
	cp, ok := ratelimit.DefaultRules()["staff_auth"]
	if !ok {
		t.Fatal("нет класса staff_auth")
	}
	want := ratelimit.ClassPolicy{
		IP:   ratelimit.Policy{Limit: 30, Period: time.Minute, Burst: 15},
		User: ratelimit.Policy{Limit: 20, Period: time.Minute, Burst: 10},
	}
	if cp != want {
		t.Fatalf("staff_auth = %+v, want %+v", cp, want)
	}
	if err := ratelimit.DefaultRules().Validate(); err != nil {
		t.Fatal(err)
	}
}

// Фоновые запросы сотрудника (X-WF-Background: 1 у GET — счётчики меню, плитки главной) — свой класс
// staff_background: не тратят обычный лимит сотрудника. Умолчания admin-api (AdminRules) — общие правила со
// всплеском default.user 120 (полная загрузка раздела — me, счётчики и 2–5 чтений); public не меняется.
func TestAdminRules(t *testing.T) {
	t.Parallel()
	bg, ok := ratelimit.DefaultRules()[ratelimit.ClassStaffBackground]
	if !ok {
		t.Fatalf("нет класса %s", ratelimit.ClassStaffBackground)
	}
	wantBG := ratelimit.ClassPolicy{
		IP:   ratelimit.Policy{Limit: 600, Period: time.Minute, Burst: 120},
		User: ratelimit.Policy{Limit: 60, Period: time.Minute, Burst: 60},
	}
	if bg != wantBG {
		t.Fatalf("%s = %+v, want %+v", ratelimit.ClassStaffBackground, bg, wantBG)
	}
	adm := ratelimit.AdminRules()
	if err := adm.Validate(); err != nil {
		t.Fatal(err)
	}
	if got, want := adm[ratelimit.DefaultClass].User, (ratelimit.Policy{Limit: 300, Period: time.Minute, Burst: 120}); got != want {
		t.Fatalf("admin default.user = %+v, want %+v", got, want)
	}
	pub := ratelimit.DefaultRules()
	if got, want := pub[ratelimit.DefaultClass].User, (ratelimit.Policy{Limit: 300, Period: time.Minute, Burst: 60}); got != want {
		t.Fatalf("public default.user = %+v, want %+v", got, want)
	}
	for class, cp := range pub {
		if class != ratelimit.DefaultClass && adm[class] != cp {
			t.Fatalf("admin %s = %+v, общее %+v", class, adm[class], cp)
		}
	}
	if adm[ratelimit.DefaultClass].IP != pub[ratelimit.DefaultClass].IP || adm[ratelimit.DefaultClass].Device != pub[ratelimit.DefaultClass].Device {
		t.Fatal("admin default: ip и device должны совпадать с общими")
	}
}

// Спека identity §6.4: классы входа и аккаунта — auth_send (письма с кодами), auth_refresh (обновление токена:
// за CGNAT много людей), auth_check (доступность ника), account_secure (чувствительные операции аккаунта); auth
// не меняется. Правила — раньше классов в контракте: иначе API не стартует (ratelimit.UnknownClasses).
func TestDefaultRulesIdentityClasses(t *testing.T) {
	t.Parallel()
	m := func(limit, burst int) ratelimit.Policy {
		return ratelimit.Policy{Limit: limit, Period: time.Minute, Burst: burst}
	}
	want := map[string]ratelimit.ClassPolicy{
		"auth":           {IP: m(60, 20), Device: m(20, 10)},
		"auth_send":      {IP: m(10, 5), User: m(5, 3), Device: m(5, 3)},
		"auth_refresh":   {IP: m(300, 60), Device: m(30, 10)},
		"auth_check":     {IP: m(60, 20), Device: m(30, 10)},
		"account_secure": {IP: m(60, 20), User: m(10, 5)},
	}
	r := ratelimit.DefaultRules()
	for class, w := range want {
		if got, ok := r[class]; !ok || got != w {
			t.Errorf("%s = %+v (есть: %v), want %+v", class, got, ok, w)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

// Спека media §3.11, R19: билеты — 30 в час игроку и 60 в час адресу (x-rate-limit операции владельца), 100 в сутки
// игроку (счёт в NewUpload); объём — 200 МиБ в сутки по заявленным байтам (предел для подсчёта запросом в NewUpload).
func TestDefaultRulesMediaClasses(t *testing.T) {
	t.Parallel()
	want := map[string]ratelimit.ClassPolicy{
		"media_upload": {
			IP:   ratelimit.Policy{Limit: 60, Period: time.Hour},
			User: ratelimit.Policy{Limit: 30, Period: time.Hour},
		},
		"media_upload_day": {User: ratelimit.Policy{Limit: 100, Period: 24 * time.Hour}},
		"media_bytes_day":  {User: ratelimit.Policy{Limit: 200 << 20, Period: 24 * time.Hour}},
	}
	r := ratelimit.DefaultRules()
	for class, w := range want {
		if got, ok := r[class]; !ok || got != w {
			t.Errorf("%s = %+v (есть: %v), want %+v", class, got, ok, w)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

// Спека players §6.3 (план players, Task 1, значения — Task 5 «Interfaces»): profile_write — 30 в минуту игроку,
// public_read — 600 в минуту адресу гостя (анонимная публичная карточка, краулеры превью из общих пулов адресов).
func TestDefaultRulesPlayersClasses(t *testing.T) {
	t.Parallel()
	want := map[string]ratelimit.ClassPolicy{
		"profile_write": {User: ratelimit.Policy{Limit: 30, Period: time.Minute, Burst: 10}},
		"public_read":   {IP: ratelimit.Policy{Limit: 600, Period: time.Minute, Burst: 120}},
	}
	r := ratelimit.DefaultRules()
	for class, w := range want {
		if got, ok := r[class]; !ok || got != w {
			t.Errorf("%s = %+v (есть: %v), want %+v", class, got, ok, w)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

// Спека teams §6.3 (план teams 1, Task 2, Global Constraints): team_write — 20 в час игроку, всплеск 5; team_invite —
// 30 в час, всплеск 10; team_join — 20 в час, всплеск 5; team_manage — 120 в час, всплеск 30 (Р62); team_invite_preview
// — анонимное превью ссылки, 60 в минуту с адреса, всплеск 20 (против перебора кодов).
func TestDefaultRulesTeamsClasses(t *testing.T) {
	t.Parallel()
	want := map[string]ratelimit.ClassPolicy{
		"team_write":          {User: ratelimit.Policy{Limit: 20, Period: time.Hour, Burst: 5}},
		"team_invite":         {User: ratelimit.Policy{Limit: 30, Period: time.Hour, Burst: 10}},
		"team_join":           {User: ratelimit.Policy{Limit: 20, Period: time.Hour, Burst: 5}},
		"team_manage":         {User: ratelimit.Policy{Limit: 120, Period: time.Hour, Burst: 30}},
		"team_invite_preview": {IP: ratelimit.Policy{Limit: 60, Period: time.Minute, Burst: 20}},
	}
	r := ratelimit.DefaultRules()
	for class, w := range want {
		if got, ok := r[class]; !ok || got != w {
			t.Errorf("%s = %+v (есть: %v), want %+v", class, got, ok, w)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

// Спека matches §6.3 (план matches 1, «Принятые решения»): match_write — ведущий, 120 в час, всплеск 30; match_join —
// игрок, 60 в час, всплеск 20; pitch_busy — занятость поля, 120 в час, всплеск 30.
func TestDefaultRulesMatchesClasses(t *testing.T) {
	t.Parallel()
	want := map[string]ratelimit.ClassPolicy{
		"match_write": {User: ratelimit.Policy{Limit: 120, Period: time.Hour, Burst: 30}},
		"match_join":  {User: ratelimit.Policy{Limit: 60, Period: time.Hour, Burst: 20}},
		"pitch_busy":  {User: ratelimit.Policy{Limit: 120, Period: time.Hour, Burst: 30}},
	}
	r := ratelimit.DefaultRules()
	for class, w := range want {
		if got, ok := r[class]; !ok || got != w {
			t.Errorf("%s = %+v (есть: %v), want %+v", class, got, ok, w)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

// Спека pitches §6.3 (план pitches, Task 1, Global Constraints): pitch_write — 30 в час игроку, всплеск 10;
// photo_report — 10 в час игроку, всплеск 5 (жалоба на фото — редкое действие).
func TestDefaultRulesPitchesClasses(t *testing.T) {
	t.Parallel()
	want := map[string]ratelimit.ClassPolicy{
		"pitch_write":  {User: ratelimit.Policy{Limit: 30, Period: time.Hour, Burst: 10}},
		"photo_report": {User: ratelimit.Policy{Limit: 10, Period: time.Hour, Burst: 5}},
	}
	r := ratelimit.DefaultRules()
	for class, w := range want {
		if got, ok := r[class]; !ok || got != w {
			t.Errorf("%s = %+v (есть: %v), want %+v", class, got, ok, w)
		}
	}
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestParseRules(t *testing.T) {
	t.Parallel()
	got, err := ratelimit.ParseRules("auth.ip=10/1m:5, default.device=off, upload.user=30/1h", ratelimit.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	if got["auth"].IP != (ratelimit.Policy{Limit: 10, Period: time.Minute, Burst: 5}) {
		t.Fatalf("auth.ip = %+v", got["auth"].IP)
	}
	if got["default"].Device != (ratelimit.Policy{}) {
		t.Fatalf("off не выключил: %+v", got["default"].Device)
	}
	if got["upload"].User != (ratelimit.Policy{Limit: 30, Period: time.Hour}) {
		t.Fatalf("новый класс: %+v", got["upload"])
	}
	if got["default"].IP != ratelimit.DefaultRules()["default"].IP {
		t.Fatal("незатронутое правило изменилось")
	}
	// база не меняется
	if ratelimit.DefaultRules()["auth"].IP.Limit == 10 {
		t.Fatal("ParseRules изменил базу")
	}
	if got, _ := ratelimit.ParseRules("", ratelimit.DefaultRules()); len(got) != len(ratelimit.DefaultRules()) {
		t.Fatal("пустая строка — должны остаться умолчания")
	}
	for _, bad := range []string{"auth.ip", "auth.cookie=1/1m", "auth.ip=x/1m", "auth.ip=1/xx", "auth.ip=0/1m", "Auth.ip=1/1m", "auth.ip=1/1m:-2"} {
		if _, err := ratelimit.ParseRules(bad, ratelimit.DefaultRules()); err == nil {
			t.Errorf("%q принято", bad)
		}
	}
}

// Rules.Validate — проверка на старте api: все политики всех классов и обязательный default.
func TestRulesValidate(t *testing.T) {
	t.Parallel()
	if err := ratelimit.DefaultRules().Validate(); err != nil {
		t.Fatalf("умолчания отвергнуты: %v", err)
	}
	noDefault := ratelimit.DefaultRules()
	delete(noDefault, ratelimit.DefaultClass)
	if noDefault.Validate() == nil {
		t.Fatal("правила без default приняты")
	}
	for _, cp := range []ratelimit.ClassPolicy{
		{IP: ratelimit.Policy{Limit: -1, Period: time.Second}},
		{User: ratelimit.Policy{Limit: 1}},
		{Device: ratelimit.Policy{Limit: 1, Period: time.Second, Burst: -1}},
	} {
		r := ratelimit.DefaultRules()
		r["upload"] = cp
		if r.Validate() == nil {
			t.Fatalf("принята невалидная политика %+v", cp)
		}
	}
}

// База — переданная карта, а не свежий DefaultRules: ParseRules её не трогает.
func TestParseRulesKeepsBase(t *testing.T) {
	t.Parallel()
	base := ratelimit.DefaultRules()
	if _, err := ratelimit.ParseRules("auth.ip=10/1m", base); err != nil {
		t.Fatal(err)
	}
	if base["auth"].IP != ratelimit.DefaultRules()["auth"].IP {
		t.Fatalf("база изменилась: %+v", base["auth"].IP)
	}
}

// Страж: класс x-rate-limit в контракте без политики — ошибка конфигурации (проверяет тест
// хендлеров на настоящих контрактах, Task 19).
func TestUnknownClasses(t *testing.T) {
	t.Parallel()
	spec, err := openapi3.NewLoader().LoadFromData([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get: {operationId: a, x-rate-limit: auth, responses: {"200": {description: ok}}}
  /b:
    get: {operationId: b, x-rate-limit: nope, responses: {"200": {description: ok}}}
  /c:
    get: {operationId: c, responses: {"200": {description: ok}}}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := ratelimit.UnknownClasses(spec, ratelimit.DefaultRules())
	if len(got) != 1 || got[0] != "GET /b: x-rate-limit nope" {
		t.Fatalf("got %v", got)
	}
}

// Нестроковый или пустой x-rate-limit (P22, остаток фундамента 3/3) — нарушение: раньше такая
// операция молча уходила в класс default (Route.Extension даёт ""), и опечатка в контракте
// (x-rate-limit: 5, x-rate-limit: "") снимала с ручки её лимит без единого сигнала.
func TestUnknownClassesNonString(t *testing.T) {
	t.Parallel()
	spec, err := openapi3.NewLoader().LoadFromData([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /num:
    get: {operationId: num, x-rate-limit: 5, responses: {"200": {description: ok}}}
  /empty:
    get: {operationId: empty, x-rate-limit: "", responses: {"200": {description: ok}}}
  /list:
    post: {operationId: list, x-rate-limit: [auth], responses: {"200": {description: ok}}}
  /ok:
    get: {operationId: ok, x-rate-limit: auth, responses: {"200": {description: ok}}}
  /none:
    get: {operationId: none, responses: {"200": {description: ok}}}
`))
	if err != nil {
		t.Fatal(err)
	}
	got := ratelimit.UnknownClasses(spec, ratelimit.DefaultRules())
	want := []string{
		"GET /empty: x-rate-limit — не непустая строка",
		"GET /num: x-rate-limit — не непустая строка",
		"POST /list: x-rate-limit — не непустая строка",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q\nwant %q", got, want)
	}
}

// Класс правил, которого нет ни в DefaultRules, ни в x-rate-limit контракта, — опечатка в
// API_RATE_LIMITS / ADMIN_RATE_LIMITS: переопределение молча не действовало бы.
func TestStrayClasses(t *testing.T) {
	t.Parallel()
	spec, err := openapi3.NewLoader().LoadFromData([]byte(`
openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /a:
    get: {operationId: a, x-rate-limit: match, responses: {"200": {description: ok}}}
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := ratelimit.ParseRules("atuh.ip=30/1m:10,match.ip=5/1m,auth.ip=30/1m,zzz.user=off", ratelimit.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	// auth — из DefaultRules, хоть контракт его и не использует; match — из контракта
	if got := ratelimit.StrayClasses(spec, r); !slices.Equal(got, []string{"atuh", "zzz"}) {
		t.Fatalf("got %v", got)
	}
	if got := ratelimit.StrayClasses(spec, ratelimit.DefaultRules()); len(got) != 0 {
		t.Fatalf("умолчания: %v", got)
	}
}
