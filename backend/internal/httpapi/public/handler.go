package public

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	geohttp "wf/backend/internal/geo/httpapi"
	"wf/backend/internal/httpapi/public/oapi"
	identityhttp "wf/backend/internal/identity/httpapi"
	matcheshttp "wf/backend/internal/matches/httpapi"
	notifyhttp "wf/backend/internal/notify/httpapi"
	pitcheshttp "wf/backend/internal/pitches/httpapi"
	"wf/backend/internal/platform/apidocs"
	"wf/backend/internal/platform/appversion"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/humancheck"
	"wf/backend/internal/platform/idempotency"
	"wf/backend/internal/platform/peer"
	"wf/backend/internal/platform/ratelimit"
	playershttp "wf/backend/internal/players/httpapi"
	teamshttp "wf/backend/internal/teams/httpapi"
)

// Options — зависимости публичного API; cmd/api собирает их из конфига.
type Options struct {
	Docs           bool          // Swagger UI и контракт на /docs (config.HTTP.DocsEnabled)
	RequestTimeout time.Duration // крайний срок запроса; 0 — 15 с
	Peer           peer.Config
	DB             *pgxpool.Pool // ключи идемпотентности
	Tokens         auth.Verifier
	Sessions       auth.SessionLoader
	Limiter        ratelimit.Limiter
	RateRules      ratelimit.Rules
	Geo            geo.Service       // справочник городов (geo.New)
	AppVersions    appversion.Reader // минимальные версии приложения (appversion.NewReader)
	// Identity — ручки identity (identityhttp.New); нулевое значение — 501 на каждую операцию (план I-1, R2)
	Identity identityhttp.Handler
	// Players — ручки players (playershttp.New на players.New с тем же geo, что Geo); нулевое значение — 501 на каждую
	// операцию
	Players playershttp.Handler
	// Pitches — ручки pitches (pitcheshttp.New на pitches.New с тем же geo, что Geo, и media процесса); нулевое значение
	// — 501 на каждую операцию
	Pitches pitcheshttp.Handler
	// Teams — ручки teams (teamshttp.New на teams.New с тем же geo, что Geo, и ручками Identity — ответ changeMyCity);
	// нулевое значение — 501 на каждую операцию
	Teams teamshttp.Handler
	// Matches — ручки matches; нулевое значение — 501 на каждую операцию
	Matches matcheshttp.Handler
	// Notify — ручки notify; операций в контракте ещё нет
	Notify notifyhttp.Handler
	// WellKnown — файлы /.well-known до веба (identityhttp.WellKnown, R14 плана I-2); nil — каталога нет (404)
	WellKnown http.Handler
	// Media — dev-пути хранилища fs вне контракта (media/httpdev, спека media §6.3): POST /_blob/in со своим пределом
	// тела (R16) и GET /_media/*; nil — путей нет (s3, none). Задаёт cmd/api только при fs.
	Media DevMedia
	// E2E — тестовые ручки сборки wf_e2e под /_e2e/ (cmd/api/media_e2e.go), вне контракта, за общим конвейером
	// (сессия игрока, идемпотентность); nil — прод-сборка: маршрута нет.
	E2E http.Handler
}

// DevMedia — dev-пути хранилища fs (*httpdev.Handler; httpapi импортирует у модуля только корень, httpapi и admin).
type DevMedia interface {
	http.Handler
	// UploadLimit — предел тела POST /_blob/in: файл цели и поля формы (R16).
	UploadLimit() int64
}

const defaultRequestTimeout = 15 * time.Second

// devUploadPath — форма загрузки dev-хранилища (httpdev.UploadPath).
const devUploadPath = "/_blob/in"

// devMediaPrefix — чтение файлов dev-хранилища (httpdev).
const devMediaPrefix = "/_media/"

// bodyLimits — исключения из общего лимита тела (R16): форма загрузки dev-хранилища при fs.
func bodyLimits(o Options) []httpx.BodyLimit {
	if o.Media == nil {
		return nil
	}
	return []httpx.BodyLimit{{Method: http.MethodPost, Prefix: devUploadPath, Max: o.Media.UploadLimit()}}
}

// NewHandler собирает публичный API на общей HTTP-платформе: конвейер спеки §6.1 стоит до
// strict-хендлера. Забытая зависимость или класс x-rate-limit без правила — отказ старта.
func NewHandler(log *slog.Logger, o Options) (http.Handler, error) {
	spec, err := oapi.GetSpec()
	if err != nil {
		return nil, fmt.Errorf("public: контракт: %w", err)
	}
	return newHandler(log, o, spec)
}

// newHandler — сборка на заданном контракте; в работе это всегда oapi.GetSpec (NewHandler).
func newHandler(log *slog.Logger, o Options, spec *openapi3.T) (http.Handler, error) {
	if o.DB == nil || o.Tokens == nil || o.Sessions == nil || o.Limiter == nil || o.RateRules == nil ||
		o.Geo == nil || o.AppVersions == nil {
		return nil, errors.New("public: не заданы зависимости (DB, Tokens, Sessions, Limiter, RateRules, Geo, AppVersions)")
	}
	// класс default (операции без x-rate-limit) есть, политики валидны: невалидная дала бы
	// ошибку Allow, а ratelimit.Middleware при ошибке пропускает — лимит молча не работал бы
	if err := o.RateRules.Validate(); err != nil {
		return nil, fmt.Errorf("public: %w", err)
	}
	if err := o.Peer.Validate(); err != nil {
		return nil, err
	}
	if unknown := ratelimit.UnknownClasses(spec, o.RateRules); len(unknown) > 0 {
		return nil, fmt.Errorf("public: классы rate limit без правил: %v", unknown)
	}
	// класс из API_RATE_LIMITS, которого нет ни в умолчаниях, ни в контракте, — опечатка
	if stray := ratelimit.StrayClasses(spec, o.RateRules); len(stray) > 0 {
		return nil, fmt.Errorf("public: классы rate limit не из правил по умолчанию и не из x-rate-limit контракта (опечатка в API_RATE_LIMITS?): %v", stray)
	}
	title := spec.Info.Title
	routes, err := httpx.Routes(spec)
	if err != nil {
		return nil, err
	}
	timeout := o.RequestTimeout
	if timeout <= 0 {
		timeout = defaultRequestTimeout
	}
	requestErr := httpx.RequestErrorHandler(log)
	// identity — o.Identity, players — o.Players, pitches — o.Pitches, teams — o.Teams,
	// matches — o.Matches, notify — o.Notify; нереализованные операции — 501
	// (pendingOps в тестах nostub)
	srv := Server{Handler: geohttp.New(o.Geo), identityHandler: o.Identity, playersHandler: o.Players,
		pitchesHandler: o.Pitches, teamsHandler: o.Teams, matchesHandler: o.Matches, notifyHandler: o.Notify,
		versions: o.AppVersions}
	// RequestInfo — User-Agent запроса в ctx операций identity (strict-сервер его не передаёт)
	strict := oapi.NewStrictHandlerWithOptions(srv, []oapi.StrictMiddlewareFunc{identityhttp.RequestInfo}, oapi.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  requestErr,
		ResponseErrorHandlerFunc: httpx.ResponseErrorHandler(log),
	})
	// конвейер — спека §6.1
	router := httpx.NewRouter(log,
		peer.Middleware(o.Peer),
		// несколько строк Accept-Language — одна (RFC 9110 §5.3): сгенерированный код принимает у
		// заголовка-параметра ровно одну строку, на вторую ответил бы 400
		httpx.CombineHeaders("Accept-Language"),
		httpx.LimitBody(httpx.MaxBodyBytes, bodyLimits(o)...),
		httpx.Timeout(timeout),
		routes,
		auth.Middleware(o.Tokens, o.Sessions, log),
		httpx.ValidateRequests(httpx.ValidateOptions{Authenticated: auth.Authenticated, WWWAuthenticate: "Bearer"}),
		ratelimit.Middleware(o.Limiter, o.RateRules, log),
		humancheck.Middleware(),
		idempotency.Middleware(o.DB, idempotency.Config{}, log),
	)
	if o.Docs {
		// /docs не в контракте: валидатор такие маршруты пропускает дальше, к роутеру
		specJSON, err := oapi.GetSpecJSON()
		if err != nil {
			return nil, fmt.Errorf("public: контракт: %w", err)
		}
		apidocs.Mount(router, title, specJSON)
	}
	if o.WellKnown != nil {
		// /.well-known/* не в контракте: как /docs — мимо валидатора (маршрута контракта нет) и без лимитов auth
		router.Handle(identityhttp.WellKnownPrefix+"*", o.WellKnown)
	}
	if o.E2E != nil {
		router.Handle("/_e2e/*", o.E2E)
	}
	h := oapi.HandlerWithOptions(strict, oapi.ChiServerOptions{
		BaseRouter: router,
		// без маршрута контракта (пустой сегмент {param}) хендлер недостижим: RequireRoute — на хендлере,
		// NotFoundWithoutRoute — на ошибке биндинга параметра. RequireRoute — защита в глубину:
		// на текущем контракте интеграционно не воспроизводится (пустой обязательный параметр падает
		// на биндинге раньше), его стережёт юнит-тест httpx.TestRequireRoute.
		// playershttp.RawBody — сырое тело PATCH профиля в ctx до strict-разбора: null и «не прислано» сгенерированный
		// тип не различает (план players, R1); pitcheshttp.RawBody — то же для правки своего поля и предложения правки
		// (план pitches, R3)
		Middlewares: []oapi.MiddlewareFunc{httpx.RequireRoute, playershttp.RawBody, pitcheshttp.RawBody},
		// ErrorHandlerFunc — ошибки биндинга параметров в chi-обёртке; по умолчанию oapi-codegen
		// отвечает text/plain с текстом ошибки
		ErrorHandlerFunc: httpx.NotFoundWithoutRoute(requestErr),
	})
	if o.Media == nil {
		return h, nil
	}
	// dev-пути fs не в контракте и вне звеньев сессии и идемпотентности, как у S3: он Authorization и Idempotency-Key
	// не читает, а здесь живой Bearer с ключом дал бы 500 «успех без транзакции», просроченный — 401 (ревью Task 11 m1).
	// Свой роутер: peer, лимит тела (форма загрузки — свой предел, R16) и таймаут; прочее — в конвейер (Mount "/").
	// Подпись — единственная защита.
	dev := httpx.NewRouter(log,
		peer.Middleware(o.Peer),
		httpx.LimitBody(httpx.MaxBodyBytes, bodyLimits(o)...),
		httpx.Timeout(timeout),
	)
	dev.Handle(devUploadPath, o.Media)
	dev.Handle(devMediaPrefix+"*", o.Media)
	top := chi.NewRouter()
	top.Handle(devUploadPath, dev)
	top.Handle(devMediaPrefix+"*", dev)
	top.Mount("/", h)
	return top, nil
}
