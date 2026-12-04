package rawbody_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"wf/backend/internal/pitches/internal/rawbody"
	"wf/backend/internal/platform/httpx"
)

// spec — две операции на одном пути: PATCH (в списке звена) и POST (вне списка). operationId PATCH — с заглавной
// буквы, как его вшивает oapi-codegen: звено сравнивает без учёта регистра.
func spec(t *testing.T) *openapi3.T {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData([]byte(`{
  "openapi": "3.0.3",
  "info": {"title": "t", "version": "1"},
  "paths": {"/v1/things/{id}": {
    "parameters": [{"name": "id", "in": "path", "required": true, "schema": {"type": "string"}}],
    "patch": {"operationId": "UpdateThing", "responses": {"200": {"description": "ok"}}},
    "post": {"operationId": "otherThing", "responses": {"200": {"description": "ok"}}}
  }}
}`))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

// readSpy — тело запроса, которое помнит, читали ли его.
type readSpy struct {
	r    io.Reader
	read bool
}

func (s *readSpy) Read(p []byte) (int, error) {
	s.read = true
	return s.r.Read(p)
}

// result — что увидел хендлер за звеном.
type result struct {
	raw    []byte
	rawErr error
	body   string
}

// serve прогоняет запрос через Routes контракта и звено с одной операцией в списке.
func serve(t *testing.T, method string, body io.Reader) (result, *httptest.ResponseRecorder) {
	t.Helper()
	routes, err := httpx.Routes(spec(t))
	if err != nil {
		t.Fatal(err)
	}
	var got result
	h := routes(rawbody.Middleware("updateThing")(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got.raw, got.rawErr = rawbody.From(r.Context())
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		got.body = string(b)
	})))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), method, "/v1/things/1", body))
	return got, rec
}

// Операция из списка (регистр operationId не важен): сырое тело — в ctx, и хендлер читает тело заново целиком.
func TestMiddlewareKeepsBodyOfListedOperation(t *testing.T) {
	t.Parallel()
	const body = `{"name":"Школа №25","note":null}`
	got, rec := serve(t, http.MethodPatch, strings.NewReader(body))
	if rec.Code != http.StatusOK {
		t.Fatalf("ответ %d %s", rec.Code, rec.Body)
	}
	if got.rawErr != nil || string(got.raw) != body {
		t.Fatalf("From: %q, %v — ждали тело запроса", got.raw, got.rawErr)
	}
	if got.body != body {
		t.Fatalf("тело за звеном %q — ждали прочитать его заново", got.body)
	}
}

// Операция вне списка: звено тело не читает и в ctx не кладёт — From отвечает ошибкой, хендлер получает тело как есть.
func TestMiddlewareSkipsOtherOperations(t *testing.T) {
	t.Parallel()
	spy := &readSpy{r: strings.NewReader(`{"x":1}`)}
	routes, err := httpx.Routes(spec(t))
	if err != nil {
		t.Fatal(err)
	}
	var readBeforeHandler bool
	var rawErr error
	h := routes(rawbody.Middleware("updateThing")(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		readBeforeHandler = spy.read
		_, rawErr = rawbody.From(r.Context())
	})))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/v1/things/1", spy))
	if readBeforeHandler {
		t.Fatal("звено прочитало тело операции вне списка")
	}
	if !errors.Is(rawErr, rawbody.ErrNotWired) {
		t.Fatalf("From вне списка: %v — ждали ErrNotWired", rawErr)
	}
}

// Без звена (сборка его не подключила) From — ошибка, а не пустое тело: ручка ответит 500, а не «ничего не прислано».
func TestFromWithoutMiddleware(t *testing.T) {
	t.Parallel()
	raw, err := rawbody.From(context.Background())
	if !errors.Is(err, rawbody.ErrNotWired) || raw != nil {
		t.Fatalf("From без звена: %q, %v — ждали ErrNotWired", raw, err)
	}
}
