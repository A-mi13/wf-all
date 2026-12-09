package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"log/slog"
	"maps"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/cmd/internal/mediapurposes"
	"wf/backend/internal/geo"
	"wf/backend/internal/httpapi/public"
	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/appversion"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/blob"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/ratelimit"
	"wf/backend/internal/platform/testkit/apitest"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/platform/token"
)

// Ручки pitches через весь конвейер public (план pitches, Task 7; спека §6.2–§6.3) на сборке процесса: newMedia и
// newPitches — как в run, под ролью api, хранилище — та же фабрика (fs во временном каталоге или none). Ответы и
// запросы сверяются с контрактом (e.v). Здесь, а не в internal/httpapi/public: сборке сервера (internal/httpapi)
// archtest не даёт импортировать media/intx и pitchestest — без них настоящий сервис pitches не собрать.

// pitchesAt — «сейчас» тестов pitches.
var pitchesAt = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

// pitchesEnv — api с ручками pitches; сессия — токен настоящего Issuer и загрузчик-подделка с Principal (допуск
// капитана в городе env, санкция captain).
type pitchesEnv struct {
	h        http.Handler
	v        *apitest.Validator
	clk      *clocktest.Fake
	owner    *pgxpool.Pool
	iss      *token.Issuer
	sessions sync.Map // session_id → *auth.Principal
	sids     sync.Map // user_id → session_id
	city     uuid.UUID
}

// newPitchesEnv — сборка в режиме хранилища mode (fs, none); opts правят Options до NewHandler (лимитер).
func newPitchesEnv(t *testing.T, mode string, opts ...func(*public.Options, dbtest.Pools, *clocktest.Fake)) *pitchesEnv {
	t.Helper()
	clk := clocktest.New(pitchesAt)
	pools := dbtest.NewPoolsAs(t, "api")
	reg, err := mediapurposes.Registry()
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	kit, err := newMedia(log, pools.As, openTestBlob(t, mode, clk), reg, clk, ratelimit.Unlimited, ratelimit.DefaultRules())
	if err != nil {
		t.Fatal(err)
	}
	keys, err := token.ParseKeys([]string{testSeed})
	if err != nil {
		t.Fatal(err)
	}
	e := &pitchesEnv{v: apitest.New(t, oapi.GetSpec), clk: clk, owner: pools.Owner, iss: token.NewIssuer(keys, clk)}
	g := geo.New(pools.As)
	o := public.Options{
		DB:     pools.As,
		Tokens: e.iss,
		Sessions: auth.SessionLoaderFunc(func(_ context.Context, sid uuid.UUID) (*auth.Principal, error) {
			p, ok := e.sessions.Load(sid)
			if !ok {
				return nil, auth.ErrSessionInvalid
			}
			return p.(*auth.Principal), nil
		}),
		Limiter:     ratelimit.Unlimited,
		RateRules:   ratelimit.DefaultRules(),
		Geo:         g,
		AppVersions: appversion.NewReader(pools.As),
		Pitches:     newPitches(pools.As, clk, g, kit),
		Media:       kit.devMedia(log),
	}
	for _, opt := range opts {
		opt(&o, pools, clk)
	}
	if e.h, err = public.NewHandler(log, o); err != nil {
		t.Fatal(err)
	}
	if e.city, err = pitchestest.SeedCity(context.Background(), pools.Owner, pitchestest.City{Code: "PT", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	return e
}

// player — игрок nick с сессией: captain — допуск капитана в городе env, restricted — санкция captain; id и токен.
func (e *pitchesEnv) player(t *testing.T, nick string, captain, restricted bool) (uuid.UUID, string) {
	t.Helper()
	uid, err := pitchestest.SeedUser(context.Background(), e.owner, nick)
	if err != nil {
		t.Fatal(err)
	}
	p := &auth.Principal{UserID: uid, SessionID: uuid.Must(uuid.NewV7()), Status: "active"}
	if captain {
		p.Roles = []auth.Role{{Name: "captain", ScopeType: "city", ScopeID: e.city}}
	}
	if restricted {
		p.Restrictions = []string{"captain"}
	}
	e.sessions.Store(p.SessionID, p)
	e.sids.Store(uid, p.SessionID)
	return uid, e.token(t, uid)
}

// token — свежий access-токен сессии игрока uid (после сдвига часов старый истекает).
func (e *pitchesEnv) token(t *testing.T, uid uuid.UUID) string {
	t.Helper()
	sid, ok := e.sids.Load(uid)
	if !ok {
		t.Fatalf("сессии игрока %s нет", uid)
	}
	tok, _, err := e.iss.Access(uid, sid.(uuid.UUID))
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// pitchesRequest — запрос с телом JSON, bearer tok и новым Idempotency-Key у мутации.
func pitchesRequest(method, path, body, tok string) *http.Request {
	r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if tok != "" {
		r.Header.Set("Authorization", "Bearer "+tok)
	}
	if method != http.MethodGet {
		r.Header.Set("Idempotency-Key", uuid.NewString())
	}
	return r
}

// do — запрос через весь конвейер со сверкой запроса и ответа с контрактом.
func (e *pitchesEnv) do(t *testing.T, method, path, body, tok string) *httptest.ResponseRecorder {
	t.Helper()
	return e.v.Do(t, e.h, pitchesRequest(method, path, body, tok))
}

// invalid — запрос, нарушающий контракт (его отвергает валидатор сервера), мимо сверки теста: e.v его не пропустил бы.
func (e *pitchesEnv) invalid(method, path, body, tok string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, pitchesRequest(method, path, body, tok))
	return rec
}

// pitchesOK — ответ status (2xx) с Cache-Control: private, no-store; тело JSON.
func pitchesOK(t *testing.T, step string, rec *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("%s: ждали %d, получили %d %s", step, status, rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "private, no-store" {
		t.Errorf("%s: Cache-Control %q", step, got)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("%s: тело %q: %v", step, rec.Body.String(), err)
	}
	return m
}

// wantProblem — статус и код Problem; field — поле ошибки валидации ("" — не проверять).
func wantProblem(t *testing.T, what string, rec *httptest.ResponseRecorder, status int, code, field string) {
	t.Helper()
	var p struct {
		Code   string `json:"code"`
		Errors []struct {
			Field string `json:"field"`
		} `json:"errors"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != status || p.Code != code {
		t.Fatalf("%s: ждали %d %s, получили %d %s", what, status, code, rec.Code, rec.Body.String())
	}
	if field != "" && !slices.ContainsFunc(p.Errors, func(f struct {
		Field string `json:"field"`
	}) bool {
		return f.Field == field
	}) {
		t.Fatalf("%s: нет поля %s в %s", what, field, rec.Body.String())
	}
}

// seed — поле посевом владельцем базы (город env, точка около центра 45.0, 41.9).
func (e *pitchesEnv) seed(t *testing.T, p pitchestest.Pitch) uuid.UUID {
	t.Helper()
	p.CityID = e.city
	if p.Lat == 0 && p.Lon == 0 {
		p.Lat, p.Lon = 45.01, 41.91
	}
	id, err := pitchestest.SeedPitch(context.Background(), e.owner, p)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// exec — SQL владельцем базы.
func (e *pitchesEnv) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.owner.Exec(context.Background(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// count — число из запроса владельцем базы.
func (e *pitchesEnv) count(t *testing.T, q string, args ...any) int {
	t.Helper()
	var n int
	if err := e.owner.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// photo — живое фото поля посевом (объект media цели pitch_photo в состоянии st).
func (e *pitchesEnv) photo(t *testing.T, pitchID, by uuid.UUID, st media.State) uuid.UUID {
	t.Helper()
	id, err := pitchestest.SeedPhoto(context.Background(), e.owner, pitchID, by, st, pitchesAt)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// createBody — тело createPitch в городе env; extra — дополнительные поля JSON (с ведущей запятой).
func (e *pitchesEnv) createBody(lat float64, extra string) string {
	return fmt.Sprintf(`{"name":"Школа №25, коробка","address":"ул. Ленина, 25, во дворе школы",`+
		`"location":{"lat":%v,"lon":41.91},"city_id":"%s","surface":"artificial","kind":"outdoor","formats":["6x6","5x5"]%s}`,
		lat, e.city, extra)
}

// create — поле через createPitch (201); id.
func (e *pitchesEnv) create(t *testing.T, tok, extra string) uuid.UUID {
	t.Helper()
	m := pitchesOK(t, "createPitch", e.do(t, http.MethodPost, "/v1/pitches", e.createBody(45.01, extra), tok), http.StatusCreated)
	return uuid.MustParse(m["id"].(string))
}

// pitchPNG — маленький PNG для загрузки по билету.
func pitchPNG(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, 8, 6))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// upload — «начать» (201 билет) и, если put, файл формой по билету (dev-путь fs); upload_id.
func (e *pitchesEnv) upload(t *testing.T, pitchID uuid.UUID, tok string, put bool) uuid.UUID {
	t.Helper()
	data := pitchPNG(t)
	m := pitchesOK(t, "startPitchPhotoUpload", e.do(t, http.MethodPost, "/v1/pitches/"+pitchID.String()+"/photos/uploads",
		fmt.Sprintf(`{"content_type":"image/png","bytes":%d}`, len(data)), tok), http.StatusCreated)
	uploadID := uuid.MustParse(m["upload_id"].(string))
	if !put {
		return uploadID
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fields := m["fields"].(map[string]any)
	for _, name := range []string{blob.FieldKey, blob.FieldContentType, blob.FieldPolicy, blob.FieldSignature} {
		if err := mw.WriteField(name, fields[name].(string)); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := mw.CreateFormFile("file", "pitch.png")
	if err == nil {
		_, err = fw.Write(data)
	}
	if err == nil {
		err = mw.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(m["url"].(string))
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, u.RequestURI(), &body)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("форма загрузки: %d %s", rec.Code, rec.Body.String())
	}
	return uploadID
}

// createPitch: 201, Location и Cache-Control, валюта страны города, умолчания; коды x-error-codes; повтор с тем же
// Idempotency-Key — сохранённый ответ с тем же Location, поле одно.
func TestPitchesHTTPCreate(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "fs")
	_, a := e.player(t, "pt_create_a", true, false)
	_, c := e.player(t, "pt_create_c", false, false)
	_, r := e.player(t, "pt_create_r", true, true)
	q, qt := e.player(t, "pt_create_q", true, false)

	rec := e.do(t, http.MethodPost, "/v1/pitches",
		e.createBody(45.01, `,"note":"Вход со стороны стадиона","price_per_hour_minor":250000`), a)
	m := pitchesOK(t, "createPitch", rec, http.StatusCreated)
	if loc := rec.Header().Get("Location"); loc != "/v1/pitches/"+m["id"].(string) {
		t.Fatalf("Location %q, id %v", loc, m["id"])
	}
	if m["status"] != "pending" || m["currency"] != "RUB" || m["added_by_me"] != true || m["can_add_photo"] != true ||
		m["bookable"] != true || m["has_lighting"] != false || m["note"] != "Вход со стороны стадиона" ||
		fmt.Sprint(m["formats"]) != "[5x5 6x6]" || len(m["photos"].([]any)) != 0 || len(m["shoes"].([]any)) == 0 {
		t.Fatalf("карточка нового поля: %v", m)
	}
	get := pitchesOK(t, "getPitch", e.do(t, http.MethodGet, "/v1/pitches/"+m["id"].(string), "", a), http.StatusOK)
	if get["id"] != m["id"] || get["version"] != m["version"] {
		t.Fatalf("карточка: %v", get)
	}

	wantProblem(t, "без допуска", e.do(t, http.MethodPost, "/v1/pitches", e.createBody(45.01, ""), c),
		http.StatusForbidden, pitches.CodeNotCaptain, "")
	wantProblem(t, "санкция", e.do(t, http.MethodPost, "/v1/pitches", e.createBody(45.01, ""), r),
		http.StatusForbidden, "identity.restricted", "")
	wantProblem(t, "дальше 75 км", e.do(t, http.MethodPost, "/v1/pitches", e.createBody(45.8, ""), a),
		http.StatusUnprocessableEntity, pitches.CodeTooFarFromCity, "")
	wantProblem(t, "чужой район", e.do(t, http.MethodPost, "/v1/pitches",
		e.createBody(45.01, `,"district_id":"`+uuid.NewString()+`"`), a),
		http.StatusUnprocessableEntity, pitches.CodeDistrictNotFound, "")
	wantProblem(t, "нет города", e.do(t, http.MethodPost, "/v1/pitches",
		strings.Replace(e.createBody(45.01, ""), e.city.String(), uuid.NewString(), 1), a),
		http.StatusUnprocessableEntity, pitches.CodeCityNotFound, "")
	wantProblem(t, "название из пробелов", e.do(t, http.MethodPost, "/v1/pitches",
		strings.Replace(e.createBody(45.01, ""), "Школа №25, коробка", "   ", 1), a),
		http.StatusUnprocessableEntity, httpx.CodeValidationFailed, "body.name")
	wantProblem(t, "бесплатно с ценой", e.do(t, http.MethodPost, "/v1/pitches",
		e.createBody(45.01, `,"free":true,"price_per_hour_minor":100`), a),
		http.StatusUnprocessableEntity, httpx.CodeValidationFailed, "body.price_per_hour_minor")
	wantProblem(t, "currency в теле", e.invalid(http.MethodPost, "/v1/pitches", e.createBody(45.01, `,"currency":"USD"`), a),
		http.StatusBadRequest, httpx.CodeValidationFailed, "")
	for i := range 5 {
		e.seed(t, pitchestest.Pitch{By: q, Name: fmt.Sprintf("На проверке %d", i)})
	}
	wantProblem(t, "шестое на проверке", e.do(t, http.MethodPost, "/v1/pitches", e.createBody(45.01, ""), qt),
		http.StatusConflict, pitches.CodeTooManyPending, "")

	// повтор с тем же ключом после обрыва — сохранённый ответ, Location тот же, второго поля нет
	key := uuid.NewString()
	send := func() *httptest.ResponseRecorder {
		req := pitchesRequest(http.MethodPost, "/v1/pitches", e.createBody(45.02, ""), a)
		req.Header.Set("Idempotency-Key", key)
		return e.v.Do(t, e.h, req)
	}
	first, again := send(), send()
	if first.Code != http.StatusCreated || again.Code != http.StatusCreated ||
		again.Header().Get("Idempotency-Replayed") != "true" ||
		again.Header().Get("Location") != first.Header().Get("Location") ||
		!reflect.DeepEqual(pitchesOK(t, "повтор", again, http.StatusCreated), pitchesOK(t, "первый", first, http.StatusCreated)) {
		t.Fatalf("повтор: %d %d %v", first.Code, again.Code, again.Header())
	}
	if n := e.count(t, `SELECT count(*) FROM pitches WHERE location = ST_SetSRID(ST_MakePoint(41.91, 45.02), 4326)::geography`); n != 1 {
		t.Fatalf("полей после повтора: %d", n)
	}
}

// updateMyPendingPitch: null очищает, отсутствующее не трогается (R3 через звено RawBody всего конвейера); {} и city_id
// — 400 валидатора; коды x-error-codes.
func TestPitchesHTTPUpdate(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "fs")
	a, at := e.player(t, "pt_upd_a", true, false)
	_, bt := e.player(t, "pt_upd_b", true, false)
	r, rt := e.player(t, "pt_upd_r", true, true)
	id := e.create(t, at, `,"note":"Вход со стороны стадиона","has_parking":true`)
	path := "/v1/pitches/" + id.String()

	m := pitchesOK(t, "note: null", e.do(t, http.MethodPatch, path, `{"note":null}`, at), http.StatusOK)
	if _, ok := m["note"]; !ok || m["note"] != nil || m["name"] != "Школа №25, коробка" || m["has_parking"] != true {
		t.Fatalf("note: null: %v", m)
	}
	if n := e.count(t, `SELECT count(*) FROM pitches WHERE id = $1 AND note IS NULL`, id); n != 1 {
		t.Fatal("note в базе не очищена")
	}
	m = pitchesOK(t, "has_lighting", e.do(t, http.MethodPatch, path, `{"has_lighting":true}`, at), http.StatusOK)
	if m["note"] != nil || m["has_lighting"] != true || m["has_parking"] != true {
		t.Fatalf("отсутствующее поле тронуто: %v", m)
	}
	wantProblem(t, "пустое тело", e.invalid(http.MethodPatch, path, `{}`, at), http.StatusBadRequest,
		httpx.CodeValidationFailed, "")
	wantProblem(t, "city_id", e.invalid(http.MethodPatch, path, `{"city_id":"`+e.city.String()+`"}`, at),
		http.StatusBadRequest, httpx.CodeValidationFailed, "")
	wantProblem(t, "не автор", e.do(t, http.MethodPatch, path, `{"has_lighting":false}`, bt), http.StatusNotFound,
		pitches.CodeNotFound, "")
	wantProblem(t, "дальше 75 км", e.do(t, http.MethodPatch, path, `{"location":{"lat":45.8,"lon":41.9}}`, at),
		http.StatusUnprocessableEntity, pitches.CodeTooFarFromCity, "")
	wantProblem(t, "чужой район", e.do(t, http.MethodPatch, path, `{"district_id":"`+uuid.NewString()+`"}`, at),
		http.StatusUnprocessableEntity, pitches.CodeDistrictNotFound, "")
	wantProblem(t, "название из пробелов", e.do(t, http.MethodPatch, path, `{"name":"   "}`, at),
		http.StatusUnprocessableEntity, httpx.CodeValidationFailed, "body.name")
	pub := e.seed(t, pitchestest.Pitch{By: a, Status: "published"})
	wantProblem(t, "опубликовано", e.do(t, http.MethodPatch, "/v1/pitches/"+pub.String(), `{"has_lighting":true}`, at),
		http.StatusConflict, pitches.CodeNotPending, "")
	own := e.seed(t, pitchestest.Pitch{By: r})
	wantProblem(t, "санкция", e.do(t, http.MethodPatch, "/v1/pitches/"+own.String(), `{"has_lighting":true}`, rt),
		http.StatusForbidden, "identity.restricted", "")
}

// requestIDField — request_id тела Problem (у каждого ответа свой).
var requestIDField = regexp.MustCompile(`"request_id":"[^"]*"`)

// Единый 404 (§3.6): нет поля, чужое pending, чужое rejected, merged неопубликованного — побайтно одно тело (кроме
// request_id) и одни заголовки (кроме даты).
func TestPitchesSame404(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "fs")
	a, _ := e.player(t, "pt_404_a", true, false)
	_, bt := e.player(t, "pt_404_b", true, false)
	target := e.seed(t, pitchestest.Pitch{By: a, Status: "published", Name: "Основное"})
	if rec := e.do(t, http.MethodGet, "/v1/pitches/"+target.String(), "", bt); rec.Code != http.StatusOK {
		t.Fatalf("проверка вхолостую: опубликованное — %d %s", rec.Code, rec.Body.String())
	}
	ids := map[string]uuid.UUID{
		"нет поля":         uuid.Must(uuid.NewV7()),
		"чужое pending":    e.seed(t, pitchestest.Pitch{By: a}),
		"чужое rejected":   e.seed(t, pitchestest.Pitch{By: a, Status: "rejected"}),
		"merged без пуб.":  e.seed(t, pitchestest.Pitch{By: a, Status: "merged", MergedInto: target}),
		"merged опублик.*": e.seed(t, pitchestest.Pitch{By: a, Status: "merged", MergedInto: target, Reviewed: true}),
	}
	var base *httptest.ResponseRecorder
	for _, name := range slices.Sorted(maps.Keys(ids)) {
		rec := e.do(t, http.MethodGet, "/v1/pitches/"+ids[name].String(), "", bt)
		if strings.HasSuffix(name, "*") {
			// слитое опубликованное видно всем вошедшим (R6) — проверка, что 404 выше не от общего сбоя
			pitchesOK(t, name, rec, http.StatusOK)
			continue
		}
		wantProblem(t, name, rec, http.StatusNotFound, pitches.CodeNotFound, "")
		if base == nil {
			base = rec
			continue
		}
		strip := func(r *httptest.ResponseRecorder) string {
			return requestIDField.ReplaceAllString(r.Body.String(), `"request_id":""`)
		}
		if strip(rec) != strip(base) {
			t.Errorf("%s: тело %s, первое — %s", name, rec.Body.String(), base.Body.String())
		}
		got, want := maps.Clone(rec.Header()), maps.Clone(base.Header())
		delete(got, "Date")
		delete(want, "Date")
		if !maps.EqualFunc(got, want, slices.Equal) {
			t.Errorf("%s: заголовки %v, первое — %v", name, got, want)
		}
	}
}

// Списки и «рядом»: только опубликованные, фильтры, курсор, свои поля всех статусов; коды x-error-codes. Ответ
// GET /v1/pitches/nearby — NearbyPitchList по контракту: роутер chi не отдаёт его getPitch.
func TestPitchesHTTPLists(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "fs")
	a, at := e.player(t, "pt_list_a", true, false)
	_, bt := e.player(t, "pt_list_b", true, false)
	alpha := e.seed(t, pitchestest.Pitch{By: a, Status: "published", Name: "Альфа", Lat: 45.01, Lon: 41.91})
	e.seed(t, pitchestest.Pitch{By: a, Status: "published", Name: "Бета", Kind: "covered", Lat: 45.05, Lon: 41.95})
	mine := e.seed(t, pitchestest.Pitch{By: a, Name: "Своё на проверке", Lat: 45.0101, Lon: 41.9101})
	e.seed(t, pitchestest.Pitch{By: a, Status: "rejected", Name: "Отклонённое", Lat: 45.06, Lon: 41.96})
	city := "/v1/cities/" + e.city.String() + "/pitches"

	names := func(m map[string]any) []string {
		var out []string
		for _, it := range m["items"].([]any) {
			out = append(out, it.(map[string]any)["name"].(string))
		}
		return out
	}
	m := pitchesOK(t, "listCityPitches", e.do(t, http.MethodGet, city, "", bt), http.StatusOK)
	if got := names(m); !slices.Equal(got, []string{"Альфа", "Бета"}) || m["next_cursor"] != nil {
		t.Fatalf("город: %v %v", got, m["next_cursor"])
	}
	if got := names(pitchesOK(t, "kind", e.do(t, http.MethodGet, city+"?kind=covered", "", bt), http.StatusOK)); !slices.Equal(got, []string{"Бета"}) {
		t.Fatalf("kind=covered: %v", got)
	}
	m = pitchesOK(t, "limit=1", e.do(t, http.MethodGet, city+"?limit=1", "", bt), http.StatusOK)
	next, _ := m["next_cursor"].(string)
	if next == "" || !slices.Equal(names(m), []string{"Альфа"}) {
		t.Fatalf("первая страница: %v", m)
	}
	m = pitchesOK(t, "cursor", e.do(t, http.MethodGet, city+"?limit=1&cursor="+url.QueryEscape(next), "", bt), http.StatusOK)
	if !slices.Equal(names(m), []string{"Бета"}) || m["next_cursor"] != nil {
		t.Fatalf("вторая страница: %v", m)
	}
	wantProblem(t, "q из знаков", e.do(t, http.MethodGet, city+"?q=%21%21%21", "", bt), http.StatusBadRequest,
		httpx.CodeValidationFailed, "query.q")
	wantProblem(t, "битый курсор", e.do(t, http.MethodGet, city+"?cursor=bm9wZQ", "", bt), http.StatusBadRequest,
		httpx.CodeValidationFailed, "query.cursor")
	wantProblem(t, "нет города", e.do(t, http.MethodGet, "/v1/cities/"+uuid.NewString()+"/pitches", "", bt),
		http.StatusNotFound, pitches.CodeCityNotFound, "")

	near := "/v1/pitches/nearby?city_id=" + e.city.String() + "&lat=45.01&lon=41.91"
	ids := func(m map[string]any) []string {
		var out []string
		for _, it := range m["items"].([]any) {
			out = append(out, it.(map[string]any)["id"].(string))
		}
		return out
	}
	if got := ids(pitchesOK(t, "nearby автор", e.do(t, http.MethodGet, near, "", at), http.StatusOK)); !slices.Equal(got,
		[]string{alpha.String(), mine.String()}) {
		t.Fatalf("рядом у автора: %v", got)
	}
	if got := ids(pitchesOK(t, "nearby другой", e.do(t, http.MethodGet, near, "", bt), http.StatusOK)); !slices.Equal(got,
		[]string{alpha.String()}) {
		t.Fatalf("рядом у другого: %v", got)
	}
	wantProblem(t, "nearby нет города", e.do(t, http.MethodGet,
		"/v1/pitches/nearby?city_id="+uuid.NewString()+"&lat=45.01&lon=41.91", "", bt), http.StatusNotFound,
		pitches.CodeCityNotFound, "")
	wantProblem(t, "nearby NaN", e.invalid(http.MethodGet,
		"/v1/pitches/nearby?city_id="+e.city.String()+"&lat=NaN&lon=41.91", "", bt), http.StatusBadRequest,
		httpx.CodeValidationFailed, "query.lat")

	m = pitchesOK(t, "listMyPitches", e.do(t, http.MethodGet, "/v1/me/pitches", "", at), http.StatusOK)
	if len(m["items"].([]any)) != 4 {
		t.Fatalf("мои поля: %v", names(m))
	}
	for _, it := range m["items"].([]any) {
		s := it.(map[string]any)
		if (s["status"] == "rejected") != (s["rejection"] != nil) {
			t.Errorf("rejection у %v: %v", s["status"], s["rejection"])
		}
	}
	if len(pitchesOK(t, "чужие мои", e.do(t, http.MethodGet, "/v1/me/pitches", "", bt), http.StatusOK)["items"].([]any)) != 0 {
		t.Fatal("в «Мои площадки» — чужие поля")
	}
	m = pitchesOK(t, "мои limit=1", e.do(t, http.MethodGet, "/v1/me/pitches?limit=1", "", at), http.StatusOK)
	if m["next_cursor"] == nil {
		t.Fatalf("мои поля limit=1: %v", m)
	}
}

// proposePitchEdit, listMyPitchEditProposals, withdrawPitchEditProposal: null у note в changes — сохраняется очистка
// (в ответе, в списке и в базе); коды x-error-codes.
func TestPitchesHTTPProposals(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "fs")
	a, at := e.player(t, "pt_prop_a", true, false)
	_, bt := e.player(t, "pt_prop_b", true, false)
	_, ct := e.player(t, "pt_prop_c", false, false)
	_, rt := e.player(t, "pt_prop_r", true, true)
	pub := e.seed(t, pitchestest.Pitch{By: a, Status: "published"})
	e.exec(t, `UPDATE pitches SET note = 'Вход со стороны стадиона' WHERE id = $1`, pub)
	path := "/v1/pitches/" + pub.String() + "/edit-proposals"

	m := pitchesOK(t, "proposePitchEdit", e.do(t, http.MethodPost, path, `{"changes":{"note":null,"has_lighting":true}}`, bt),
		http.StatusCreated)
	ch := m["changes"].(map[string]any)
	if v, ok := ch["note"]; !ok || v != nil || ch["has_lighting"] != true || len(ch) != 2 || m["status"] != "pending" {
		t.Fatalf("предложение: %v", m)
	}
	pid := m["id"].(string)
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE id = $1 AND changes -> 'note' = 'null'::jsonb`, pid); n != 1 {
		t.Fatal("в базе changes без note: null")
	}
	wantProblem(t, "второе открытое", e.do(t, http.MethodPost, path, `{"changes":{"has_parking":true}}`, bt),
		http.StatusConflict, pitches.CodeEditPendingExists, "")
	pending := e.seed(t, pitchestest.Pitch{By: a})
	wantProblem(t, "не опубликовано", e.do(t, http.MethodPost, "/v1/pitches/"+pending.String()+"/edit-proposals",
		`{"changes":{"has_parking":true}}`, at), http.StatusConflict, pitches.CodeNotPublished, "")
	wantProblem(t, "без допуска", e.do(t, http.MethodPost, path, `{"changes":{"has_parking":true}}`, ct),
		http.StatusForbidden, pitches.CodeNotCaptain, "")
	wantProblem(t, "санкция", e.do(t, http.MethodPost, path, `{"changes":{"has_parking":true}}`, rt),
		http.StatusForbidden, "identity.restricted", "")
	wantProblem(t, "совпало с текущим", e.do(t, http.MethodPost, path, `{"changes":{"has_lighting":false}}`, at),
		http.StatusUnprocessableEntity, pitches.CodeNothingToChange, "")
	wantProblem(t, "дальше 75 км", e.do(t, http.MethodPost, path, `{"changes":{"location":{"lat":45.8,"lon":41.9}}}`, at),
		http.StatusUnprocessableEntity, pitches.CodeTooFarFromCity, "")
	wantProblem(t, "чужой район", e.do(t, http.MethodPost, path, `{"changes":{"district_id":"`+uuid.NewString()+`"}}`, at),
		http.StatusUnprocessableEntity, pitches.CodeDistrictNotFound, "")
	wantProblem(t, "название из пробелов", e.do(t, http.MethodPost, path, `{"changes":{"name":"   "}}`, at),
		http.StatusUnprocessableEntity, httpx.CodeValidationFailed, "body.changes.name")
	wantProblem(t, "нет поля", e.do(t, http.MethodPost, "/v1/pitches/"+uuid.NewString()+"/edit-proposals",
		`{"changes":{"has_parking":true}}`, at), http.StatusNotFound, pitches.CodeNotFound, "")
	wantProblem(t, "city_id в changes", e.invalid(http.MethodPost, path, `{"changes":{"city_id":"`+e.city.String()+`"}}`, at),
		http.StatusBadRequest, httpx.CodeValidationFailed, "")

	m = pitchesOK(t, "listMyPitchEditProposals", e.do(t, http.MethodGet, "/v1/me/pitch-edit-proposals", "", bt), http.StatusOK)
	items := m["items"].([]any)
	if len(items) != 1 || m["next_cursor"] != nil {
		t.Fatalf("мои предложения: %v", m)
	}
	if v, ok := items[0].(map[string]any)["changes"].(map[string]any)["note"]; !ok || v != nil {
		t.Fatalf("в списке changes без note: null: %v", items[0])
	}
	withdraw := "/v1/pitch-edit-proposals/" + pid + "/withdraw"
	wantProblem(t, "чужое", e.do(t, http.MethodPost, withdraw, "", at), http.StatusNotFound, pitches.CodeProposalNotFound, "")
	wantProblem(t, "нет предложения", e.do(t, http.MethodPost, "/v1/pitch-edit-proposals/"+uuid.NewString()+"/withdraw", "", bt),
		http.StatusNotFound, pitches.CodeProposalNotFound, "")
	m = pitchesOK(t, "withdrawPitchEditProposal", e.do(t, http.MethodPost, withdraw, "", bt), http.StatusOK)
	if m["status"] != "withdrawn" || m["decided_at"] == nil {
		t.Fatalf("отозвано: %v", m)
	}
	if v, ok := m["changes"].(map[string]any)["note"]; !ok || v != nil {
		t.Fatalf("после отзыва changes без note: null: %v", m)
	}
	wantProblem(t, "уже отозвано", e.do(t, http.MethodPost, withdraw, "", bt), http.StatusConflict, pitches.CodeProposalClosed, "")
}

// Фото: «начать» → форма по билету → «завершить» (повтор того же upload_id — тот же ответ) → удалить; коды
// x-error-codes обеих операций и удаления.
func TestPitchesHTTPPhotos(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "fs")
	a, at := e.player(t, "pt_photo_a", true, false)
	b, bt := e.player(t, "pt_photo_b", true, false)
	_, ct := e.player(t, "pt_photo_c", false, false)
	_, rt := e.player(t, "pt_photo_r", true, true)
	id := e.create(t, at, "")
	photos := "/v1/pitches/" + id.String() + "/photos"

	up := e.upload(t, id, at, true)
	attach := `{"upload_id":"` + up.String() + `"}`
	m := pitchesOK(t, "attachPitchPhoto", e.do(t, http.MethodPost, photos, attach, at), http.StatusOK)
	ph := m["photos"].([]any)
	if len(ph) != 1 || ph[0].(map[string]any)["id"] != up.String() || ph[0].(map[string]any)["added_by_me"] != true {
		t.Fatalf("фото после «завершить»: %v", m["photos"])
	}
	if st := ph[0].(map[string]any)["image"].(map[string]any)["state"]; st != "processing" {
		t.Fatalf("состояние фото: %v", st)
	}
	if again := pitchesOK(t, "attach повтор", e.do(t, http.MethodPost, photos, attach, at), http.StatusOK); len(again["photos"].([]any)) != 1 {
		t.Fatalf("повтор «завершить»: %v", again["photos"])
	}

	pub := e.seed(t, pitchestest.Pitch{By: a, Status: "published"})
	pubUploads := "/v1/pitches/" + pub.String() + "/photos/uploads"
	png := `{"content_type":"image/png","bytes":2048}`
	wantProblem(t, "чужое pending", e.do(t, http.MethodPost, photos+"/uploads", png, bt), http.StatusNotFound, pitches.CodeNotFound, "")
	wantProblem(t, "без допуска", e.do(t, http.MethodPost, pubUploads, png, ct), http.StatusForbidden, pitches.CodeNotCaptain, "")
	wantProblem(t, "санкция", e.do(t, http.MethodPost, pubUploads, png, rt), http.StatusForbidden, "identity.restricted", "")
	rejected := e.seed(t, pitchestest.Pitch{By: a, Status: "rejected"})
	wantProblem(t, "отклонено", e.do(t, http.MethodPost, "/v1/pitches/"+rejected.String()+"/photos/uploads", png, at),
		http.StatusConflict, pitches.CodeNotPublished, "")
	wantProblem(t, "отклонено attach", e.do(t, http.MethodPost, "/v1/pitches/"+rejected.String()+"/photos",
		`{"upload_id":"`+uuid.NewString()+`"}`, at), http.StatusConflict, pitches.CodeNotPublished, "")
	wantProblem(t, "тип", e.do(t, http.MethodPost, pubUploads, `{"content_type":"image/gif","bytes":2048}`, bt),
		http.StatusUnprocessableEntity, media.CodeUnsupportedType, "")
	wantProblem(t, "размер", e.do(t, http.MethodPost, pubUploads, `{"content_type":"image/png","bytes":16777216}`, bt),
		http.StatusUnprocessableEntity, media.CodeTooLarge, "")
	full := e.seed(t, pitchestest.Pitch{By: a, Status: "published", Name: "Три фото"})
	for range 3 {
		e.photo(t, full, a, media.StateReady)
	}
	wantProblem(t, "четвёртое начать", e.do(t, http.MethodPost, "/v1/pitches/"+full.String()+"/photos/uploads", png, bt),
		http.StatusConflict, pitches.CodePhotoLimit, "")
	wantProblem(t, "четвёртое завершить", e.do(t, http.MethodPost, "/v1/pitches/"+full.String()+"/photos",
		`{"upload_id":"`+uuid.NewString()+`"}`, bt), http.StatusConflict, pitches.CodePhotoLimit, "")

	pubPhotos := "/v1/pitches/" + pub.String() + "/photos"
	wantProblem(t, "не загружен", e.do(t, http.MethodPost, pubPhotos, `{"upload_id":"`+e.upload(t, pub, bt, false).String()+`"}`, bt),
		http.StatusConflict, media.CodeUploadIncomplete, "")
	wantProblem(t, "нет загрузки", e.do(t, http.MethodPost, pubPhotos, `{"upload_id":"`+uuid.NewString()+`"}`, bt),
		http.StatusConflict, media.CodeObjectUnavailable, "")

	// удаление: своё — карточка без фото; повтор и чужое — 404 photo_not_found
	m = pitchesOK(t, "deletePitchPhoto", e.do(t, http.MethodDelete, photos+"/"+up.String(), "", at), http.StatusOK)
	if len(m["photos"].([]any)) != 0 {
		t.Fatalf("после удаления: %v", m["photos"])
	}
	wantProblem(t, "удалено", e.do(t, http.MethodDelete, photos+"/"+up.String(), "", at), http.StatusNotFound,
		pitches.CodePhotoNotFound, "")
	other := e.photo(t, pub, a, media.StateReady)
	wantProblem(t, "чужое фото", e.do(t, http.MethodDelete, pubPhotos+"/"+other.String(), "", bt), http.StatusNotFound,
		pitches.CodePhotoNotFound, "")

	// окно «завершить» прошло (expires_at + 1 ч) — 410; токен после сдвига часов — новый
	late := e.upload(t, pub, bt, true)
	e.clk.Advance(3 * time.Hour)
	wantProblem(t, "окно прошло", e.do(t, http.MethodPost, pubPhotos, `{"upload_id":"`+late.String()+`"}`, e.token(t, b)),
		http.StatusGone, media.CodeUploadExpired, "")
}

// reportPitchPhoto: 202 {status: received} и при повторе той же пары (строка одна); санкция не мешает; коды
// x-error-codes; reason_code вне перечисления — 400 валидатора по body.reason_code.
func TestPitchesHTTPReports(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "fs")
	a, _ := e.player(t, "pt_rep_a", true, false)
	_, bt := e.player(t, "pt_rep_b", false, false)
	_, rt := e.player(t, "pt_rep_r", true, true)
	pub := e.seed(t, pitchestest.Pitch{By: a, Status: "published"})
	photo := e.photo(t, pub, a, media.StateReady)
	path := "/v1/pitches/" + pub.String() + "/photos/" + photo.String() + "/reports"

	for _, step := range []string{"жалоба", "повтор"} {
		m := pitchesOK(t, step, e.do(t, http.MethodPost, path, `{"reason_code":"people","comment":"На фото мой ребёнок"}`, bt),
			http.StatusAccepted)
		if m["status"] != "received" || len(m) != 1 {
			t.Fatalf("%s: %v", step, m)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1`, photo); n != 1 {
		t.Fatalf("жалоб после повтора: %d", n)
	}
	pitchesOK(t, "санкция не мешает", e.do(t, http.MethodPost, path, `{"reason_code":"offensive"}`, rt), http.StatusAccepted)
	wantProblem(t, "нет фото", e.do(t, http.MethodPost, "/v1/pitches/"+pub.String()+"/photos/"+uuid.NewString()+"/reports",
		`{"reason_code":"people"}`, bt), http.StatusNotFound, pitches.CodePhotoNotFound, "")
	hidden := e.seed(t, pitchestest.Pitch{By: a})
	hiddenPhoto := e.photo(t, hidden, a, media.StateReady)
	wantProblem(t, "поле не видно", e.do(t, http.MethodPost, "/v1/pitches/"+hidden.String()+"/photos/"+hiddenPhoto.String()+"/reports",
		`{"reason_code":"people"}`, bt), http.StatusNotFound, pitches.CodeNotFound, "")
	wantProblem(t, "перевод строки", e.do(t, http.MethodPost, path, `{"reason_code":"other","comment":"раз\nдва"}`, bt),
		http.StatusUnprocessableEntity, httpx.CodeValidationFailed, "body.comment")
	wantProblem(t, "причина вне перечисления", e.invalid(http.MethodPost, path, `{"reason_code":"Spam!"}`, bt),
		http.StatusBadRequest, httpx.CodeValidationFailed, "body.reason_code")
}

// Cache-Control: private, no-store — у ответа каждой из 13 операций (спека §6.2).
func TestPitchesNoStore(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "fs")
	a, at := e.player(t, "pt_ns_a", true, false)
	_, bt := e.player(t, "pt_ns_b", true, false)
	pub := e.seed(t, pitchestest.Pitch{By: a, Status: "published"})
	pubPhoto := e.photo(t, pub, a, media.StateReady)
	ops := map[string]bool{}
	call := func(op string, status int, method, path, body, tok string) map[string]any {
		t.Helper()
		ops[op] = true
		return pitchesOK(t, op, e.do(t, method, path, body, tok), status)
	}
	id := call("createPitch", http.StatusCreated, http.MethodPost, "/v1/pitches", e.createBody(45.01, `,"note":"Калитка"`), at)["id"].(string)
	pitch := "/v1/pitches/" + id
	call("getPitch", http.StatusOK, http.MethodGet, pitch, "", at)
	call("updateMyPendingPitch", http.StatusOK, http.MethodPatch, pitch, `{"note":null}`, at)
	call("listCityPitches", http.StatusOK, http.MethodGet, "/v1/cities/"+e.city.String()+"/pitches", "", at)
	call("findNearbyPitches", http.StatusOK, http.MethodGet, "/v1/pitches/nearby?city_id="+e.city.String()+"&lat=45.01&lon=41.91", "", at)
	call("listMyPitches", http.StatusOK, http.MethodGet, "/v1/me/pitches", "", at)
	pid := call("proposePitchEdit", http.StatusCreated, http.MethodPost, "/v1/pitches/"+pub.String()+"/edit-proposals",
		`{"changes":{"has_parking":true}}`, bt)["id"].(string)
	call("listMyPitchEditProposals", http.StatusOK, http.MethodGet, "/v1/me/pitch-edit-proposals", "", bt)
	call("withdrawPitchEditProposal", http.StatusOK, http.MethodPost, "/v1/pitch-edit-proposals/"+pid+"/withdraw", "", bt)
	ops["startPitchPhotoUpload"] = true // pitchesOK внутри upload
	up := e.upload(t, uuid.MustParse(id), at, true)
	call("attachPitchPhoto", http.StatusOK, http.MethodPost, pitch+"/photos", `{"upload_id":"`+up.String()+`"}`, at)
	call("deletePitchPhoto", http.StatusOK, http.MethodDelete, pitch+"/photos/"+up.String(), "", at)
	call("reportPitchPhoto", http.StatusAccepted, http.MethodPost, "/v1/pitches/"+pub.String()+"/photos/"+pubPhoto.String()+"/reports",
		`{"reason_code":"people"}`, bt)
	if want := pitchesOps(t); !slices.Equal(slices.Sorted(maps.Keys(ops)), want) {
		t.Fatalf("проверены %v, операции pitches контракта — %v", slices.Sorted(maps.Keys(ops)), want)
	}
}

// pitchesOps — operationId операций тега pitches публичного контракта по алфавиту.
func pitchesOps(t *testing.T) []string {
	t.Helper()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if slices.Equal(op.Tags, []string{"pitches"}) {
				out = append(out, lowerOpID(op.OperationID))
			}
		}
	}
	slices.Sort(out)
	return out
}

// lowerOpID — operationId контракта: oapi-codegen вшивает его в спеку с заглавной буквы (имя метода).
func lowerOpID(id string) string {
	if id == "" {
		return id
	}
	return strings.ToLower(id[:1]) + id[1:]
}

// Классы лимитов (спека §6.3): x-rate-limit операций — классы Task 1; на живом лимитере с умолчаниями жалобы
// (photo_report: 10 в час, всплеск 5) шестая подряд — 429, через интервал (6 мин) — снова 202; правка (pitch_write:
// 30 в час, всплеск 10) одиннадцатая подряд — 429.
func TestPitchesRateLimitClasses(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"createPitch": "pitch_write", "updateMyPendingPitch": "pitch_write",
		"proposePitchEdit": "pitch_write", "withdrawPitchEditProposal": "pitch_write", "attachPitchPhoto": "pitch_write",
		"deletePitchPhoto": "pitch_write", "startPitchPhotoUpload": "media_upload", "reportPitchPhoto": "photo_report",
		"listCityPitches": "", "findNearbyPitches": "", "getPitch": "", "listMyPitches": "", "listMyPitchEditProposals": ""}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if !slices.Equal(op.Tags, []string{"pitches"}) {
				continue
			}
			got, _ := op.Extensions["x-rate-limit"].(string)
			if w, ok := want[lowerOpID(op.OperationID)]; !ok || got != w {
				t.Errorf("%s: x-rate-limit %q, ждали %q", op.OperationID, got, w)
			}
		}
	}

	e := newPitchesEnv(t, "fs", func(o *public.Options, p dbtest.Pools, clk *clocktest.Fake) {
		o.Limiter = ratelimit.NewPG(p.As, clk, ratelimit.Players)
	})
	a, at := e.player(t, "pt_rl_a", true, false)
	_, bt := e.player(t, "pt_rl_b", false, false)
	pub := e.seed(t, pitchestest.Pitch{By: a, Status: "published"})
	report := "/v1/pitches/" + pub.String() + "/photos/" + e.photo(t, pub, a, media.StateReady).String() + "/reports"
	for i := 1; i <= 6; i++ {
		rec := e.do(t, http.MethodPost, report, `{"reason_code":"people"}`, bt)
		if i <= 5 && rec.Code != http.StatusAccepted || i == 6 && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("жалоба %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	e.clk.Advance(6 * time.Minute)
	if rec := e.do(t, http.MethodPost, report, `{"reason_code":"people"}`, bt); rec.Code != http.StatusAccepted {
		t.Fatalf("жалоба через интервал: %d %s", rec.Code, rec.Body.String())
	}
	pending := "/v1/pitches/" + e.seed(t, pitchestest.Pitch{By: a}).String()
	for i := 1; i <= 11; i++ {
		rec := e.do(t, http.MethodPatch, pending, `{"has_lighting":true}`, at)
		if i <= 10 && rec.Code != http.StatusOK || i == 11 && rec.Code != http.StatusTooManyRequests {
			t.Fatalf("правка %d: %d %s", i, rec.Code, rec.Body.String())
		}
	}
}

// Режим хранилища none (П6, стенд): «начать» и «завершить» — 503 media.unavailable, can_add_photo: false; удаление
// своего фото работает.
func TestPitchesNoneStorage(t *testing.T) {
	t.Parallel()
	e := newPitchesEnv(t, "none")
	a, at := e.player(t, "pt_none_a", true, false)
	id := e.create(t, at, "")
	pitch := "/v1/pitches/" + id.String()
	if m := pitchesOK(t, "getPitch", e.do(t, http.MethodGet, pitch, "", at), http.StatusOK); m["can_add_photo"] != false {
		t.Fatalf("can_add_photo без хранилища: %v", m["can_add_photo"])
	}
	wantProblem(t, "начать", e.do(t, http.MethodPost, pitch+"/photos/uploads", `{"content_type":"image/png","bytes":2048}`, at),
		http.StatusServiceUnavailable, media.CodeUnavailable, "")
	wantProblem(t, "завершить", e.do(t, http.MethodPost, pitch+"/photos", `{"upload_id":"`+uuid.NewString()+`"}`, at),
		http.StatusServiceUnavailable, media.CodeUnavailable, "")
	photo := e.photo(t, id, a, media.StateReady)
	m := pitchesOK(t, "deletePitchPhoto", e.do(t, http.MethodDelete, pitch+"/photos/"+photo.String(), "", at), http.StatusOK)
	if len(m["photos"].([]any)) != 0 {
		t.Fatalf("после удаления: %v", m["photos"])
	}
}
