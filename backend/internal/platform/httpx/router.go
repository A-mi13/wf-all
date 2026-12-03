package httpx

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// NewRouter — роутер с общим набором middleware. mws — middleware бинарника после общих
// (лимит тела, валидация по контракту); добавить их позже нельзя: chi запрещает Use после
// маршрутов. Бинарники только монтируют свои маршруты.
func NewRouter(log *slog.Logger, mws ...func(http.Handler) http.Handler) chi.Router {
	r := chi.NewRouter()
	r.Use(middleware.RequestID, accessLog(log), recoverer(log))
	r.Use(mws...)
	// chi собирает цепочку middleware лениво — только при первой регистрации
	// маршрута (Handle/Get/...). Без этого вызова, пока в роутере нет ни одного
	// маршрута, 404/405 идут в NotFoundHandler/MethodNotAllowedHandler мимо
	// RequestID/лога/recoverer напрямую из Mux.ServeHTTP.
	_ = r.With()
	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, r, http.StatusMethodNotAllowed, CodeMethodNotAllowed, "")
	})
	return r
}

// unmatchedRoute — значение route журнала доступа, когда chi не нашёл маршрут (404 вне маршрутов, статика админки
// через NotFound): сырой путь в журнал не пишется, а пустая строка неотличима от потерянного поля.
const unmatchedRoute = "unmatched"

// accessLog — журнал доступа: шаблон маршрута chi (`/v1/public/players/{nickname}`), а не r.URL.Path — значения из
// пути (ник публичной карточки, id) в журнал хостинга не попадают (финальное ревью players, B m1). Шаблон известен
// только после обработки: chi дописывает его в RouteContext при сопоставлении. Под внешним Mount (public) без
// маршрута остаётся шаблон внешнего роутера — "/*".
func accessLog(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			route := chi.RouteContext(r.Context()).RoutePattern()
			if route == "" {
				route = unmatchedRoute
			}
			log.InfoContext(r.Context(), "http",
				"method", r.Method, "route", route, "status", ww.Status(),
				"duration_ms", time.Since(start).Milliseconds(),
				"request_id", middleware.GetReqID(r.Context()))
		})
	}
}

func recoverer(log *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if v := recover(); v != nil {
					if v == http.ErrAbortHandler { //nolint:errorlint // так сигналит net/http
						panic(v)
					}
					log.ErrorContext(r.Context(), "panic", "value", v, "stack", string(debug.Stack()))
					WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "")
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}
