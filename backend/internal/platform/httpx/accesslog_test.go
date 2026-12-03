package httpx_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"wf/backend/internal/platform/httpx"
)

// Журнал доступа пишет шаблон маршрута, а не сырой путь: ник публичной карточки (GET /v1/public/players/{nickname})
// и прочие значения из пути в журнал хостинга не попадают (финальное ревью players, B m1). Нет маршрута — "unmatched".
// Роутер монтируется и сам, и под внешним chi (public: top.Mount("/", h)) — шаблон склеивается из обоих; без маршрута
// под Mount остаётся шаблон внешнего роутера ("/*"), сырого пути нет и там.
func TestAccessLogWritesRoutePattern(t *testing.T) {
	const nick = "kosta_10"
	cases := []struct {
		name, path, want string
		mounted          bool
	}{
		{"маршрут", "/v1/public/players/" + nick, "route=/v1/public/players/{nickname}", false},
		{"маршрут под Mount", "/v1/public/players/" + nick, "route=/v1/public/players/{nickname}", true},
		{"нет маршрута", "/nope/" + nick, "route=unmatched", false},
		{"нет маршрута под Mount", "/nope/" + nick, "route=/* ", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var logs bytes.Buffer
			r := httpx.NewRouter(slog.New(slog.NewTextHandler(&logs, nil)))
			r.Get("/v1/public/players/{nickname}", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
			var h http.Handler = r
			if c.mounted {
				top := chi.NewRouter()
				top.Mount("/", r)
				h = top
			}
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), http.MethodGet, c.path, nil))
			out := logs.String()
			if strings.Contains(out, nick) || !strings.Contains(out, c.want) || !strings.Contains(out, "msg=http") {
				t.Fatalf("журнал доступа: %s; ждали %q без %q", out, c.want, nick)
			}
		})
	}
}
