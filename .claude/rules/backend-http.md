---
paths:
  - "backend/internal/httpapi/**"
  - "backend/internal/*/httpapi/**"
  - "backend/internal/*/admin/**"
  - "backend/internal/platform/httpx/**"
  - "backend/internal/platform/apidocs/**"
  - "backend/internal/platform/health/**"
  - "backend/internal/platform/server/**"
  - "backend/cmd/api/**"
  - "backend/cmd/admin-api/**"
---

# HTTP-слой

- Сгенерированные типы API — `internal/httpapi/{public,admin}/oapi`; `httpapi/{public,admin}.Server` встраивает хендлеры модулей; операции платформы (тег `platform`) реализует сам. Тег операции в контракте = модуль-реализатор (`apitest.TagViolations`).
- Ошибки клиенту — `httpx.WriteProblem` с кодом `<модуль>.<ошибка>`; клиенты переводят по `code`, `title` — техническая сводка, не для показа. Код ошибки платформы — константа в `internal/platform/httpx/codes.go` (и в `PlatformCodes`) вместе с контрактом и локалями (`.claude/rules/contracts.md`); литерал кода ловит `TestProblemCodesAreConstants` — он обходит все пакеты `internal/platform/*`; вне httpx код ошибки — только константа `httpx.Code…`. Коды модуля (`<модуль>.<ошибка>`) — константы в корневом пакете модуля (`internal/geo/codes.go`: `Code…` и списки `PublicCodes`, `AdminCodes`), перечисляются в `x-error-codes` его операций; сверка в обе стороны — `TestGeoCodesDocumented` (`internal/httpapi/public`) и `TestGeoAdminCodesDocumented` (`internal/httpapi/admin`), следующий модуль добавляет такой же тест и свой префикс в `TestAdminCodePrefixesKnown`. Проверка хендлера сверх схемы (`q` из одних знаков, явная проверка точки до PostGIS) — `httpx.NewFieldError(поле, правило)`: 400 `validation.failed` с полем, как у валидатора.
- Параметры пути валидатор (`httpx.ValidateRequests`) и `Route.Param` видят после percent-decoding — как хендлер: `httpx.Routes` раскодирует их при сохранении маршрута (роутер kin-openapi отдаёт кодировку), `maxLength`/`pattern`/`format` считаются по раскодированному (стражи `TestValidatePathParamDecoded`, `TestRouteParam`); так же сверяет запросы `testkit/apitest`.
- Swagger UI — `internal/platform/apidocs` на `/docs` (контракт — `/docs/openapi.json`), включается `API_DOCS_ENABLED` / `ADMIN_DOCS_ENABLED` (`config.HTTP.DocsEnabled`, по умолчанию выкл.); `/docs` вне контракта — валидатор пропускает его к роутеру. Swagger UI грузится с jsDelivr; версия и SRI-хэши — в `apidocs.go`, обновлять вместе.
- Пробы — `/healthz`, `/readyz` (`platform/health`) вне контракта; в admin-api они стоят до IP-аллоулиста намеренно (health-check хостинга ходит не из сетей админки). `/v1/health` удалён из обоих контрактов (public — спека `geo` §4.4, admin — план сотрудников R13; исключения — `contracts/oasdiff-err-ignore-{public,admin}.txt`). Проверка связи клиентов — запрос контракта (веб — `listCities` с `limit=1`, админка — `GET /v1/staff/me`).

## Конвейер public (спека §6.1)

peer → склейка строк заголовка `Accept-Language` (`httpx.CombineHeaders`: сгенерированный код принимает у заголовка-параметра одну строку) → лимит тела → таймаут → `httpx.Routes` → `auth.Middleware` (на операции без bearer в `security` —
`Route.AcceptsBearer` — `Authorization` не читает) → `httpx.ValidateRequests` (вход — из
`security` операции) → `ratelimit.Middleware` (класс — `x-rate-limit` операции) → `humancheck.Middleware`
→ `idempotency.Middleware` → strict-хендлер. Principal — `auth.From(ctx)`; IP — `peer.From(ctx)`; права
на ресурс — в `app/` модуля. Новый класс `x-rate-limit` — сначала правило в `ratelimit.DefaultRules`,
иначе API не стартует.

- Перед peer `httpx.NewRouter` ставит `request_id`, лог доступа и recover; пробы — до роутера. Лог доступа пишет
  `route` — шаблон маршрута chi (`/v1/public/players/{nickname}`), а не сырой путь (ник, id и ключи файлов в журнал
  хостинга не попадают); без маршрута — `unmatched`, под внешним `Mount` public — `/*` (страж
  `TestAccessLogWritesRoutePattern`).
- `/.well-known/*` (AASA и `assetlinks.json` до веба, спека identity §9.4, К4) — вне контракта: `public.Options.WellKnown`
  (`identityhttp.WellKnown(API_WELLKNOWN_APPLE_APP_IDS, API_WELLKNOWN_ANDROID)`) монтируется на роутер, как `/docs`:
  маршрута контракта нет — валидатор и `ratelimit.Middleware` его пропускают (лимитов класса `auth` нет); пустой
  конфиг файла — 404 (страж `TestWellKnownMounted`); битый `API_WELLKNOWN_ANDROID` (нет пакета; отпечаток не 32 байта
  hex через «:») — ошибка `WellKnown(…) (http.Handler, error)`, `cmd/api` отказывает в старте до базы (стражи
  `TestWellKnownRejectsBadAndroid`, `TestRunRejectsBadWellKnownAndroid`).
- Вне контракта на роутере public (как `/.well-known`): `Options.Media` (`public.DevMedia` = `*httpdev.Handler`, только
  при `*_BLOB_BACKEND=fs`) — `/_blob/in` со своим пределом тела (`httpx.LimitBody(n, BodyLimit{Method, Prefix, Max})`:
  метод и путь до «/» или конца, R16 плана media) и `/_media/*`; `Options.E2E` — тестовые ручки сборки `wf_e2e` под
  `/_e2e/*` (nil в прод-сборке). `/_e2e/*` — за общим конвейером: `auth.Middleware` и `idempotency.Middleware` работают
  и без маршрута контракта. Dev-пути — вне него, как S3: верхний `chi`-роутер отдаёт `/_blob/in` и `/_media/*` своему
  `httpx.NewRouter` (peer, лимит тела, таймаут), остальное — `Mount("/")` конвейера; `Authorization` и `Idempotency-Key`
  там не читаются (стражи `TestDevMediaMounted`, `TestDevMediaOutsidePipeline`, `TestProdBuildHasNoE2ERoutes`;
  `backend-media.md`, Task 11).
- `idempotency.Middleware` читает тело до ручки: `http.MaxBytesError` — `413 request.too_large` (как без ключа), прочая
  ошибка чтения — `400 request.invalid` (`TestBodyTooLargeIs413`).
- Сессии игроков — `identity.NewSessionLoader(pool, clock)` под `auth.NewCachedLoader` (5 с) в `cmd/api`: отзыв,
  бан и истечение доходят до запросов не позже чем через 5 с (`TestAccessAfterLogout`).
- Нестроковый или пустой `x-rate-limit` — ошибка старта (`ratelimit.UnknownClasses`), а не тихий `default`.
- Страж `TestNoStubOperations` (public) идёт с живой сессией подделки, у которой есть строки `users`/`sessions` в
  базе (`withFakeSession`); операции обходятся по отсортированным id, `logout` — последним (он гасит эту сессию).
  «Не дошёл до хендлера» = 401 **с** `WWW-Authenticate`: его ставят только `auth.Middleware` и валидатор, 401 хендлеров
  (`identity.refresh_invalid`, `errSessionGone`) — без него. Добавить заголовок в `httpx.WriteError` — страж начнёт
  ложно краснеть: тогда нужен другой признак.

## Конвейер admin-api (спека сотрудников §5.1)

peer → IP-аллоулист (`ADMIN_IP_ALLOWLIST`; пусто — выключен; вне списка — `403 auth.ip_not_allowed` на всё, включая
статику и `/docs`) → склейка `Accept-Language` → лимит тела → таймаут → `httpx.Routes` → `Cache-Control: no-store` на
ответах маршрутов контракта → сессия сотрудника по cookie (только маршруты контракта) → CSRF → `httpx.ValidateRequests`
(вход — `auth.AuthenticatedStaff`) → права `x-permission` → `ratelimit.MiddlewareBy(…, rateClass)` → побудка api (`wake.go`) →
`idempotency.Middleware` → strict-хендлер. Без `auth.Middleware` и `humancheck`. Сборка — `internal/httpapi/admin` (`handler.go`, звенья — по
файлам `allowlist.go`, `session.go`, `csrf.go`, `permission.go`, `static.go`).

- **Лимиты** (итоговое ревью I-4, I1): умолчания admin-api — `ratelimit.AdminRules()` (`DefaultRules` со всплеском
  `default.user` 120: полная загрузка раздела одним сотрудником; public — 60), `ADMIN_RATE_LIMITS` — поверх них
  (`rateRules` в `cmd/admin-api`, страж `TestRunUsesAdminRules`). Фоновый GET (`X-WF-Background: 1`, ровно «1») операции
  без своего `x-rate-limit` считается классом `staff_background` (`ratelimit.ClassStaffBackground`: сотрудник 60/мин,
  всплеск 60 — полная загрузка раздела даёт 3 счётчика меню, главная до 7 фоновых; IP как у default) — опрос счётчиков не тратит обычный лимит. Класс решает заголовок, а не операция
  (`rateClass` в `session.go`); мутация с заголовком и операция со своим классом (`staff_auth`) — как есть. Без
  правила `staff_background` — отказ старта. Стражи — `TestBackgroundRequestsOwnRateClass`,
  `TestBackgroundClassOnlyForGET`, `TestBackgroundKeepsOwnClass`, `TestAdminRules` (`ratelimit`).
- **Побудка api** (`wake.go`, только dev-стенд, `ADMIN_WAKE_API_URL`; спека встроенного воркера §8.1): звено снаружи
  `idempotency.Middleware` (не `db.WithTxHook`: хук на ctx один — перекрыл бы хук идемпотентности); после `next` на
  ответ 2xx мутирующей операции контракта (метод не GET/HEAD/OPTIONS) — `Waker.Poke`: фоновый `GET <url>/healthz` на
  `context.Background()` со сроком 60 с, не чаще раза в 5 с и один в полёте, ошибки — в журнал (только хост). Пусто —
  выключено; `admin.ValidateWakeURL` (https, без пути, запроса и логина) — до базы. Команды оператора не будят.
- **Сессия** (P7, R9): имя cookie — только `admin.CookieName(secure)` (`__Host-wf_admin_session`; без
  `ADMIN_COOKIE_SECURE` — dev-имя `wf_admin_session`). Cookie есть → сначала `Limiter.Over(ratelimit.IPKey("staff_auth",
  ip))`: исчерпан — `429 ratelimit.exceeded` без проверки cookie. Невалидный токен (`auth.ErrSessionInvalid` или
  негативный кэш: 5 с по SHA-256 токена, не больше 10 000 записей) → `Limiter.Add` по тому же ключу, ответ стирает
  cookie (`Max-Age=0`), запрос идёт дальше анонимно (валидатор даст 401 там, где нужен вход). Токен только что
  заменён новым (`auth.ErrSessionReplaced`: параллельный запрос со старым токеном вернулся после второго фактора,
  unlock или recovery-codes/ack) — тоже дальше анонимно, но cookie **не** стирается (в браузере уже новая), отказ
  не считается в лимите и не кладётся в негативный кэш (страж `TestReplacedTokenKeepsCookie`). Сбой загрузчика — 500.
  Положительного кэша нет. `X-WF-Background: 1` → `LoadStaff(…, background=true)`. Сотрудник — `auth.WithStaff` до
  лимита и идемпотентности.
- **CSRF**: любой метод, кроме GET/HEAD/OPTIONS/TRACE, — ровно один `Origin`, равный `ADMIN_ORIGIN`, и `X-WF-Admin: 1`,
  иначе `403 auth.csrf_failed` до разбора тела; анонимные мутации тоже. `ADMIN_ORIGIN` — в форме заголовка `Origin`
  (`admin.ValidateOrigin`: схема http/https, хост в нижнем регистре и только ASCII — IDN в A-label `xn--…`, без пути и
  стандартного порта), аллоулист без `/0` (`admin.ValidateAllowlist`) — проверка на старте, до подключения к базе.
  `admin.ValidateCookieSecure(origin, secure)`: https-origin и `ADMIN_COOKIE_SECURE=false` — отказ старта (cookie без
  `Secure` и без `__Host-` — только dev по http); http-origin и `ADMIN_COOKIE_SECURE=true` — только на loopback
  (`127.0.0.1`, `[::1]`, `localhost`: Secure-cookie по http браузер принимает лишь от них), иначе отказ старта с
  подсказкой — вход без сессии и петля логина (`TestCookieSecureOnHTTPNeedsLoopback`); зовётся в `cmd/admin-api/main.go` рядом с `ValidateOrigin`, до
  подключения к базе, и ещё раз в `NewHandler`.
- **Права** (`x-permission`): правила строятся из контракта на старте — операция без `x-permission`, ключ вне каталога
  или черновой, `handler` без `x-permission-any` — отказ старта; маршрут без правила в работе — 500 в лог (fail-closed).
  `anonymous` — пропуск, но `Idempotency-Key` снимается: анонимная мутация не идёт под идемпотентностью даже с
  живой cookie (сотрудник в ctx остаётся — D9 у входа; страж `TestStaffAnonymousNoIdempotency`); `session` — любая стадия; `self`, ключ и `handler` — только `active`: `mfa_pending` → `401
  auth.unauthenticated`, `setup` → `403 auth.setup_required`, `Reauth` → `401 auth.reauth_required`. Ключ: `{cityId}` в
  пути — `Staff.Decide(ключ, город) != Deny` (`Route.Param`); без города — `Grant != Deny` (scoped-список фильтрует
  ручка; `Decide(ключ, uuid.Nil)` дал бы Deny). `handler` — хоть одно право из `x-permission-any` не `Deny`, точно решает
  сценарий. Нет права — `403 auth.forbidden`.
- **Статика** (`ADMIN_STATIC_DIR`; пусто — не отдаётся): `NotFound` роутера — вне `/v1/*` файл каталога или
  `index.html` (SPA), нет файла в `assets/` — 404; `/v1/*` — 404 Problem; только GET/HEAD. Файл — через
  `os.OpenInRoot` (выход за каталог невозможен). Заголовки: CSP, `X-Content-Type-Options: nosniff`,
  `Referrer-Policy: no-referrer`; `index.html` — `no-store`, `assets/` — `immutable`, прочее — `no-cache`. `img-src` CSP —
  `'self' data:` и origin `Options.MediaBaseURL` (домен медиа из `blob.Opened.PublicBaseURL`; `none` — без него; негодный
  адрес или «;», пробел, запятая, кавычка — отказ старта; страж `TestAdminCSPMediaDomain`).
- **Тестовые ручки** `Options.E2E` (сборка `wf_e2e`) — под `/_e2e/*` за конвейером (аллоулист, CSRF, лимит тела с
  `Options.E2EBodyLimits`); звено сессии их не видит (только маршруты контракта) — сессию и идемпотентность ставят сами
  ручки (`cmd/internal/mediae2e`; страж конвейера — `TestE2ERoutesMounted`).
- **Защита в глубину**: chi сопоставляет `{param}` с пустым сегментом (`PUT /v1/staff/accounts//role`), маршрутизатор
  контракта — нет, и `httpx.Route` не ставится. В `ChiServerOptions` обоих API стоят `httpx.RequireRoute` (на хендлере) и
  `httpx.NotFoundWithoutRoute` (на ошибке биндинга): запрос без `Route` — `404 http.not_found`, хендлер не вызывается.
- `admin.Server` встраивает `*staff/admin.Handler` и `*geo/admin.Handler` указателями через псевдонимы (`staffHandler`,
  `geoHandler`: оба типа называются `Handler`; методы — с указателем-получателем); `Options.Staff`/`Options.Geo`
  обязательны. Заглушек в собранном сервере нет (страж `TestNoStubOperations`: каждая операция контракта на
  собранных staff, geo, identity, players и подтверждениях отвечает не 501; список `pendingOps` плана B удалён в его
  Task 16, список identity admin — в Task 12 плана I-4, R1, `pendingPlayers` admin — в Task 6 плана players: admin
  строгий, списки `pendingMatches` и `pendingNotify` пусты до задач контрактов; `pendingPitches` admin плана pitches (R11) удалён в его Task 10 — тесты идут на подделке
  `livePitches` с действием `pitches.merge` в реестре (нулевой `*pitches/admin.Handler` — 501, тесты конвейера); public
  `pitches/httpapi.Handler` (`public.Options.Pitches` = `pitcheshttp.New(pitches.New(…))`, сборка — `newPitches` в
  `cmd/api`) реализован в Task 7, его `pendingPitches` удалён; в `testOptions` public — подделка `nostubPitches`
  (`pitches.New` требует `media/intx`, которого сборке `internal/httpapi` archtest не даёт), сквозные тесты ручек на
  настоящем сервисе и media — `cmd/api/pitches_test.go`; звенья `RawBody` обоих — в `ChiServerOptions.Middlewares`,
  R3). `public.Server` встраивает
  `identity/httpapi.Handler`, `admin.Server` — `*identity/admin.Handler` (с Task 17 плана I-2) через псевдоним
  `identityHandler` — нулевой отвечает `501 http.not_implemented`. В public временный `pendingOps` = ровно `pendingI3`
  (14 операций I-3; `TestCoreOpsNotStub`) с `pendingOpsAtFreeze`, хэшем и стражем истечения `TestPendingOpsExpire`
  (план identity I-1, R2, R17) — их удаляет последняя задача плана I-3. `players`: `public.Server` встраивает
  `players/httpapi.Handler` (`Options.Players`), `admin.Server` — `*players/admin.Handler` (`Options.Players` =
  `playersadmin.New(players.NewAdmin(…))`, nil — нулевой) через псевдонимы `playersHandler`; нулевые отвечают 501;
  `pendingPlayers` удалён: admin — Task 6, public — Task 5 плана players. Тест прав и `TestNoStubOperations`
  идут на настоящем `livePlayers`. Тест прав admin передаёт
  обязательные заголовки операций (`opsHeaders`: `X-WF-Lookup-Email`, `X-WF-Lookup-Nickname`, `X-WF-Access-Reason` — иначе валидатор отвечает 400
  до права); кодировку заголовков стережёт `TestLookupHeadersEncoding`. Значения `X-WF-Lookup-Email`,
  `X-WF-Lookup-Nickname` и `X-WF-Access-Reason` (ПД не в URL — план I-1, R19) декодирует модуль, а не конвейер, общим
  `platform/pdheader` (план players R2; identity — `identity/admin/headers.go` поверх него): percent-decoding, битая
  кодировка — 400, управляющие и невидимые — 422 `format`, предел почты — 254 байта, ника — 64 руны; в журнал сервера и ошибки они не
  попадают — причина только в `audit_log.reason`, почта — нигде (спека identity §7.1).
  нулевые хендлеры и нулевой `Server{}` (тесты конвейера; cmd/admin-api с 10c собирает настоящие) —
  `501 http.not_implemented` без паники. Strict-middleware — `o.Staff.Middleware()` (операции тега staff: перевод
  ошибок `staffadmin.Problem`, User-Agent и токен cookie в ctx, нулевой хендлер — 501; `.claude/rules/backend-staff.md`)
  и `requestMeta` (внешний: `approvals.WithMeta(ctx, approvals.Meta{IP: peer, UserAgent: httpx.UserAgent(r)})` — UA
  не длиннее 512 байт, страж `TestDecisionHugeUserAgent` — в ctx операций платформы и geo: geo читает
  `approvals.MetaFrom`, страж `TestGeoOperationsCarryMeta`; `meta` staff их не видит; `auth.ErrSessionInvalid`
  операции — 401 и стирание cookie `clearSessionCookie`, как у Middleware staff, стражи
  `TestDecisionRevokedSessionClearsCookie`, `TestApproveSessionRevokedUnderLockClearsCookie`); операция — метод вида `(ctx, oapi.<Операция>RequestObject) (ответ, error)` (`staffadmin.IsOperation`:
  служебные методы той же формы, `Label`, — не операции). Cookie собранного хендлера staff (`CookieConfig`) обязана
  совпасть с `CookieName(CookieSecure)`/`CookieSecure` конвейера — иначе отказ старта (`TestNewHandlerCookieMismatch`).
- **Сборка geo** (`cmd/admin-api`, `assemble`, Task 16 плана B): `geoadmin.New(geo.New(pool), geoadmin.Deps{Pool, Clock,
  River, Log})` — `River` тот же клиент вставки, что `staff.Deps.River`; `geoH.RegisterApprovals(reg, svc)` — в тот же
  реестр и сервис, что staff, до `reg.Validate()` (действия geo — `LockActors`: без хука staff отказ старта). Стражи на
  настоящей сборке — `TestAssembleRegistersGeoActions` (без хука staff `assemble` вернул бы ошибку `Validate`), `TestStartupWiring`
  (`cmd/admin-api`); инвариант «`LockActors` без хука — отказ `Validate`» — `approvals/actor_lock_test.go`. Тест прав по всем операциям идёт на настоящем хендлере geo (`liveGeo`): модератор чужого города
  на `updateGeoCity` — 403 сценария.
- **Сборка identity** (`cmd/admin-api`, `assemble`, план I-2 Task 17): `identityadmin.New(identity.New(pool),
  identityadmin.Deps{Pool, Clock, River, Log})` (`River` — тот же клиент вставки: письма identity — `mail.SendArgs` в
  очередь `mail`, исполняет воркер; кольца identity у admin-api нет) → `Options.Identity`; `ih.RegisterApprovals(reg, svc)`
  (действие `identity.mfa_reset`, `LockActors`) — до `reg.Validate()`. `admin.Server` встраивает `*identityHandler`:
  `Options.Identity == nil` — нулевой `&identityadmin.Handler{}` (501 на каждую операцию; тесты конвейера). Стражи —
  `TestAssembleRegistersIdentityActions` (`cmd/admin-api`); тест прав идёт на настоящем `liveIdentity`, `TestNoStubOperations`
  — на `newIdentityStaffEnv` (geo и identity в реестре staff).
- **Операции платформы** (`server.go`, Task 10b): `Options.Approvals` (`ApprovalService` — `*approvals.Service`)
  задаётся ровно вместе с собранным `Options.Staff` (иначе отказ старта, `TestNewHandlerApprovalsWiring`); подпись
  решившего — `Staff.Label` (перечитывает учётку и сессию: выключен или сессия погашена — 401 со стиранием cookie,
  роль сменилась — 403, до записей).
  approve — `200` только `executed`; неудача исполнения — ошибка с кодом при закоммиченном `failed`: `ErrStale` (и
  `ErrInitiatorChanged`) — 409 `platform.approval_stale`, бизнес-отказ — код из `approveStaffCodes` (= `staff.*`
  `x-error-codes` approve, `TestApproveCodesMatchContract`), иной `staff.*` и отказ без кода — 500; отказ с кодом
  исполнителя модуля не из staff (`geo.*`: код — в `error` запроса) — 409 `platform.approval_stale` (`approveProblem`,
  R4 плана B: бизнес-кодов модулей у approve нет, `TestApproveStaffCodesAreCommittedFailed`). Приглашение,
  чьи почта или имя к подтверждению не проходят текущие правила, — тоже `ErrStale` (`failed`, переподать;
  `TestApproveInviteInvalidPayloadFails`). Ошибки решений (approve, reject, cancel) — только `decisionProblem`
  (approve — через `approveProblem`): `auth.ErrSessionInvalid` уходит обёрнутой к `requestMeta` (401 со стиранием),
  остальное — `staffadmin.Problem`; `auth.ErrSessionReplaced` (подпись решившего или `checkActor` под замком
  исполнителя) — 401 **без** стирания cookie, запрос `pending` (стражи `TestDecisionReplacedSessionKeepsCookie`,
  `TestApproveSessionReplacedUnderLockKeepsCookie`). Журнал: скоуп модератора по `GrantScoped` (не-nil копия `CityIDs` + `OwnStaffID`), `from ≥ to`
  — 400 `query.from` `range`; `action_prefix` — по сегментам (`backend-platform.md`). Версии приложения и флаги
  (`versions.go`, `flags.go`, план B Task 15): одна `db.InTx` под ключом — запись, событие, аудит сотрудника
  (`st.Label` сессии); без изменений — 200 без события и аудита; несуществующий город флага — 422 до транзакции.
- Тесты: cookie в запросе ставится руками (`net/http/cookiejar` не шлёт Secure-cookie по http, P24); проход конвейера
  — 501 нулевых хендлеров (журнал — 200); `{cityId}` — на подменённом контракте (`admin.Permissions` в
  `export_test.go`); в тесте всех операций модератор своего и чужого города — по ручной таблице `cityRows` (операция с
  `{cityId}` без строки — падение, `TestCityRowsGuard`). Права по всем операциям × 9 субъектов — `TestPermissionsAllOperations` (ожидания ключей — из
  `perm.Matrix`, `handler` — ручная таблица `handlerRoles`, сверка — `TestHandlerRolesMatchMatrix`; новая операция
  контракта без строки `opsBase` — падение). Сквозные тесты на настоящих сценариях — `newStaffEnv` (подтверждения
  собраны как в 10c; `e.v` — сверка с контрактом; `e.commits` — трассировщик пула сценариев: `onCommit` после COMMIT
  транзакции с ключом идемпотентности — обрыв запроса сразу после коммита).
