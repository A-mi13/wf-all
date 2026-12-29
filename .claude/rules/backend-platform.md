---
paths:
  - "backend/internal/platform/**"
  - "backend/cmd/worker/**"
  - "backend/internal/*/subscribers/**"
  - "backend/internal/*/jobs/**"
  - "backend/internal/*/internal/app/**"
---

# Платформа: транзакции, события, очереди, аудит

- Транзакция платформы — `db.InTx(ctx, pool, fn)`: всегда новая, кладёт tx в ctx; оттуда её читают только `events.Publish`, `audit.Write`. Вне `InTx` они возвращают `db.ErrNoTx`. Идемпотентность tx из ctx не читает — получает аргументом хука (ниже).
- Идемпотентность (`idempotency.Middleware`, спека §6.4) вставляет ключ хуком `db.WithTxHook` первой операцией транзакции ручки; `after` хука узнаёт исход (коммит/откат), ответ сохраняется только при коммите. Ручка с `Idempotency-Key` — ровно одна закоммиченная `db.InTx` (повтор после отката можно, вторая после коммита или вложенная — 500); успех вернуть только после коммита, иначе 500 «без транзакции». Чтения до неё — без транзакции. Повтор отдаёт сохранённые статус, тело и только заголовки `savedHeaders` (`Content-Type`, `Location`, `ETag`, `Vary`, `Content-Language`, `Cache-Control`); `Set-Cookie` — никогда. Новый заголовок ответа мутации в контракте — добавить в `savedHeaders` (страж `TestReplaySameRequest`), иначе повтор его потеряет.
  Ключ — `(user_id, key)`, где `user_id` — id субъекта `auth.SubjectFrom` (игрок или сотрудник; колонки вида нет —
  UUIDv7 не совпадают). Таблица — параметр `Config.Table` (`idempotency.Table`): `Players` (нулевое значение) —
  `idempotency_keys` у public API, `Staff` — `staff_idempotency_keys` у admin-api (ответы сотрудников с ПД; права на неё
  только у роли `admin`); неизвестная — паника при сборке. Запросы — пары `X`/`StaffX` в `queries/idempotency.sql`,
  равные текстом после замены имени таблицы (страж `TestStaffQueriesMirrorPublic`). Чистка — `idempotency.DeleteExpired(ctx, db, таблица)` пулом
  роли с правами на таблицу: `Players` — воркер (`CleanupWorker`, River, раз в час), `Staff` — тикер admin-api (шаг
  `staff/jobs.Cleaner.Tick`). Операция с `x-idempotency: no-store` (ответ с секретами) хранит только хэш и статус: повтор —
  `409 idempotency.replay_unavailable`; `Cache-Control: no-store` ставит хендлер.
- События — только id и непрофильные значения, без персональных данных; у агрегата `version`, подписчик в режиме `LatestState` отбрасывает устаревшие версии (§6.5).
- Подписчик события — `events.Subscription` с явным `Delivery` (`EveryEvent` | `LatestState`), регистрируется в `Subscriptions(log, ins)` в `cmd/internal/workerhost/registry.go` (журнал — подписчикам, которым он нужен, например `media.uploaders`; `ins` — клиент River только для вставки, создаётся раньше реестра: подписчик ставит задачи в транзакции доставки); обработчик идемпотентен по `event_inbox` сам собой, пишет только в своей транзакции `tx`. Доставка на подписку, которой нет в реестре этого воркера (воркер другого релиза при выкатке), — обычная ошибка с повтором, а затем «мёртвая» задача (видна, переигрывается), не отмена; отменяется только задача на событие, уже удалённое чисткой. Переигровка — `worker events replay --type T --subscriber S --since RFC3339`.
  Импорт городов оператором — `worker geo import --country RU`: синхронно в процессе, без задачи River, под ролью `worker`; время журнала — часы машины оператора со сдвигом к `now()` базы (`geojobs.OperatorClock`), не `clock.System` ноутбука; задача `geo.import` ставится только через `jobs.NewImportArgs`.
- Задача River объявляет очередь из `platform/queue` (`events`, `lifecycle`, `notify`, `mail`, `stats`, `media`, `maintenance`, `import` — импорт GeoNames, до 30 мин: не держит слоты `maintenance`; `WORKER_GEO_IMPORT_ENABLED=false` — очереди нет в карте River, вид зарегистрирован, задача ждёт) в `InsertOpts`; очереди `default` нет. Аргументы — с полем версии `V`, без ПД, уникальность — `UniqueOpts`. River в воркере работает на неотменяемом ctx: по SIGTERM сначала останавливается relay, затем `queue.Stop` — мягкая остановка (15 с, `WorkerRiverSoftStop`) и, не уложившись, `StopAndCancel` (5 с): relay 5 + 15 + 5 = 25 с ≤ `StopBudget` между SIGTERM и SIGKILL. `WORKER_RELAY_BATCH` ≥ 1 и `WORKER_RELAY_POLL` > 0 проверяются на старте воркера.
- Периодика платформы — только `platform/periodic.Jobs()` (новый срез и новые задачи на вызов): её подключают и воркер, и
  admin-api — лидер River один на схему и ставит периодику по своему списку (P27), исполняет воркер (River не проверяет
  исполнителя у периодической вставки; страж `TestLeaderWithoutWorkersEnqueuesPlatformJobs` под ролью `admin`). Новая
  чистка платформы — в `Jobs()`, не в `cmd/worker`. Периодика модуля — его `jobs.Periodic()`, у обоих бинарников:
  `append(periodic.Jobs(), identityjobs.Periodic()...)` (и `mediajobs`, `playersjobs`, `teamsjobs`, `matchesjobs`, `notifyjobs` — `.Periodic()`) в `cmd/internal/workerhost` и `cmd/admin-api` (платформа модули не
  импортирует, поэтому `TestLeaderWithoutWorkers…` её не видит; страж — `TestPeriodicSameInBothBinaries` в
  `workerhost` и `cmd/admin-api` против общего эталона; план I-2, R7). Чистки, которым нужны права `admin` (`staff_*`, `approvals`,
  `staff_idempotency_keys`, `staff_rate_limits`), — не River, а тикер в процессе admin-api (`staff/jobs.Cleaner`: `Tick` = `App.Cleanup` +
  `ExpireDue` + `PurgeDecided` + `idempotency.DeleteExpired(…, Staff)` + `ratelimit.DeleteExpired(…, Staff)`).
  Исполняющий клиент River — только `queue.ClientConfig(очереди, исполнители, периодика, журнал)` у обоих бинарников
  (`riverConfig` в `cmd/internal/workerhost` и `cmd/admin-api`), клиент только для вставки — `queue.InsertConfig(журнал)`; свой
  `river.Config{…}` вне `platform/queue` (литерал, `new`, переменная типа) не собирать — страж
  `archtest.TestRiverConfigOnlyInQueue` (тесты `*_test.go` — исключение): общая часть —
  `queue.MaintenanceConfig` (сроки чистки выполненных, отменённых и «мёртвых» задач, порог рескьюера — умолчания River
  v0.47–v0.50, заданные явно), потому что обслуживание делает лидер схемы, а лидером может стать любой из двух. Стражи —
  `TestMaintenanceConfig`, `TestMaintenanceMatchesRiverDefaults` (сверка с `WithDefaults` River),
  `TestMaintenanceDiff` (`queue`), `TestWorkerRiverMaintenance` (`workerhost`), `TestAdminRiverMaintenance` (все поля `river.Config`, кроме `Queues`, `Workers`, `PeriodicJobs`, `Logger`, равны у обоих). При подъёме River —
  changelog (`JobSnooze`, `UniqueOpts`, рескьюер, `AddWorkerArgs`) и линия миграций `riverpgxv5`; разошедшееся умолчание
  красит `TestMaintenanceMatchesRiverDefaults`, миграцию схемы линии без нашего `00NN_river_vK.sql` —
  `TestRiverMigrationLineCovered` (`queue`; через `rivermigrate.AllVersions`; v1 — таблица версий River `river_migration`, у нас её нет: версии ведёт goose;
  пустая для Postgres версия — `SELECT 1;`, как v8, — файла не требует); исполняемый SQL наших файлов (без строк-комментариев) равен SQL линии текущего River — `TestRiverMigrationTextMatchesRiver` (River поправил SQL выпущенной версии — новая миграция goose, слитый файл не править).
- HTTP-бинарник с фоном — `server.RunService(ctx, name, cfg, logOut, build)`: `build(log, pool)` → `Service{Handler,
  Background}`. Фон стартует после сборки и открытия порта на ctx без отмены сервиса; остановка — дренаж HTTP, затем отмена
  фона и ожидание (фон сам мягко останавливает River — `queue.Stop`), последним — закрытие пула. Фон вернулся до отмены
  (ошибка или nil) — HTTP гасится, `RunService` возвращает ошибку (стражи `service_test.go`). `RunHTTP` — обёртка без фона
  (`cmd/api` без встроенного воркера). У admin-api: HTTP-дренаж `ADMIN_SHUTDOWN_TIMEOUT` (10 с по умолчанию, стенд 8 с) + River мягко `config.AdminRiverSoftStop` (10 с) + жёстко `config.HardStop` (5 с) ≤ `config.StopBudget` (25 с из окна Render 30 с; стражи `TestAdminShutdownBudget`, `TestRenderYAMLStopBudget`). Воркер: relay со сроком `config.WorkerRelayStop` (5 с, `events.ErrRelayStopTimeout`), River мягко 15 с + жёстко 5 с. Api со встроенным воркером (`API_EMBED_WORKER=true`, только dev-стенд): `RunService` с `Background` = `workerhost.Run`, дренаж `API_SHUTDOWN_TIMEOUT` (стенд 8 с) + relay `config.APIEmbeddedRelayStop` (2 с) + River мягко `config.APIEmbeddedRiverSoftStop` (8 с) + жёстко 5 с = `config.APIEmbeddedStopTime(drain)` ≤ `StopBudget` (стражи `TestEmbeddedShutdownBudget`, `TestRenderYAMLStopBudget`). `HTTPConfig.Ready` — до порта (admin-api: `migrate.WaitSchema`, `<PREFIX>_DB_SCHEMA_WAIT` 10 мин; 42501/42P01 — «отстаёт»; команды оператора — одна проверка). Слоты очередей > пул − 3 — WARN `queue.WarnPool` при старте.
- Код воркера — только `backend/cmd/internal/workerhost` (спека `2026-11-16-embedded-worker-design.md` §2): `Load` и
  `Prepare` — проверки до базы, `Run` — ожидание схемы, River, relay, остановка по `Stop`; реестры (`Subscriptions`,
  исполнители, заглушки `AddForeign`, `riverConfig`). Два способа запуска: отдельный `cmd/worker` (прод, сроки
  `workerhost.ServiceStop`) и встроенный режим `cmd/api` (`API_EMBED_WORKER=true`, только dev-стенд: те же `WORKER_*`
  до базы, сверка кольца identity с `API_IDENTITY_SECRET_KEYS` по ID ключей, второй пул под ролью `worker`, журнал api с
  `component=worker`). `slog.SetDefault` — только в бинарнике. Отмена ctx при открытии пула воркера (`cmd/worker`,
  `wpool` встроенного режима) и в `Run` до `Start` River — `nil` (штатная остановка, код 0). Пул api/admin-api в
  `server.RunService` так не умеет: SIGTERM до порта (`db.Open`, `Ready`, `Listen`) даёт код 1 — известное ограничение,
  отдельная задача платформы (итоговое ревью встроенного воркера, m9).
- Виды задач исполняющих бинарников — списки `queue.WorkerKinds()` и `queue.AdminKinds()` (имя и срок исполнителя).
  Рескьюер лидера River (задача `running` дольше часа) ищет исполнителя вида в СВОЁМ клиенте и без него выбрасывает
  задачу (`discarded`), поэтому каждый бинарник регистрирует виды другого заглушками `queue.AddForeign` (срок — как у
  настоящего исполнителя; исполнять заглушка отказывается). Новый вид — строка в своём списке, иначе падают
  `TestWorkerKinds` / `TestAdminKinds` (реестр сверяется со списком через `testkit/rivertest.Kinds`, сроки — с
  исполнителями); стражи рескьюера — `TestRescuerKeepsAdminJobs`, `TestRescuerKeepsWorkerJobs`, `TestForeignTimeoutRespected`.
  Очередь каждого вида — среди очередей своего бинарника и не у чужого (`TestWorkerKindsQueues`, `TestAdminKindsQueues`):
  иначе задачу взяла бы заглушка, а её ошибка сожгла бы попытку. Выкатывать worker и admin-api вместе.
- Аудит — `audit.Write(ctx, entry)` в транзакции действия; чтение чувствительного — `audit.WriteRead`. ПД в `Before`/`After` маскирует `audit.Mask` по словам ключа (camelCase/PascalCase делятся на слова: `contactEmail`, `contact_email`, `ContactEmail` — одно и то же); не маскируется ключ, оканчивающийся на `at`/`count`/`left`/`verified`/`enabled`/`required`. Маскирование по ключу, а не по содержимому: свободный текст с ПД (комментарии, описания) в `Before`/`After` класть нельзя. Новые чувствительные слова — в списки слов и пар в `audit/mask.go`.
  Автор — ровно один: `ActorUserID` (игрок) или `ActorStaffID` (сотрудник), без автора — `ActorRole`
  `system|operator|anonymous`; `ActorLabel` — снимок отображаемого имени (журнал показывает его); `ScopeCityID` —
  город записи (по нему модератор видит журнал своих городов). Два автора — `ErrInvalidEntry`. Журнал читается
  только `audit.List` и `audit.Get` (фильтры, скоуп модератора `CityIDs`+`OwnStaffID`, курсор `audit.log(created_at,id)`).
  `ActionPrefix` — по сегментам, без шаблонов LIKE: на «.» или «_» — начало строки (`staff.`, `platform.approval_`);
  иначе — само действие и его подвиды через точку (`staff.login` не ловит `staff.login_failed`).
  `CityIDs == nil` — без ограничения городом (глобальная роль); модератору вызывающий ВСЕГДА передаёт не-nil срез
  (копия `append(make([]uuid.UUID, 0, len(s.CityIDs)), s.CityIDs...)`), скоуп выбирается по `GrantScoped`, а не по
  `len`: модератор без городов видит только свои записи, а не весь журнал. IP
  наружу — подсетью `audit.MaskIP` (/24, /48). Слово `code` в ключе — секрет, кроме кода-справочника
  (`country_code`, `error_code`: список `publicCode`). Ключ целиком из `publicKey` не маскируется: `phone_prefix`
  (префикс телефона страны «+7» — код страны, не ПД; m7 ревью G6); узко — `phone`, `contact_phone_prefix` как раньше.
  Роль обязательна всегда; `insert` повторяет CHECK `audit_log` из 0020 (роль из списка, служебная ⇔ нет автора, у
  сотрудника — роль сотрудника и `ActorLabel` 1–120 символов) и отвергает нарушение `ErrInvalidEntry` до SQL: поменял
  CHECK — поменяй списки ролей в `audit/audit.go`; расхождение списков и CHECK ловит `TestActorRolesMatchCheck`
  (`audit/roles_test.go`). `Entry.ID` задан — запись получает его (ссылка из письма); одна
  запись — `audit.Get` (поля и маска IP как в `List`, нет — `ok=false`).

## Край платформы (план 3/3)

- Текущее время — только `clock.Clock` (в тестах `clocktest.Fake`); длительности и таймауты —
  `start := time.Now()` … `time.Since(start)` (монотонные часы).
- Ошибка, которую должен увидеть клиент (лимит, антибот, идемпотентность, флаг), — `httpx.ProblemError`
  (`httpx.NewError(статус, httpx.Code…)`); код строкой — падение стража `TestProblemCodesAreConstants`.
  Остаток попыток (неверный код или пароль) — `.WithAttemptsLeft(n)`: новая ошибка, поле `attempts_left` (0 тоже
  уходит); `Retry-After` — только заголовком (`Problem.RetryAfter`, в теле `retry_after` нет;
  `.WithRetryAfter(d)` — секунды вверх, не меньше 1). Прочие поля тела — тоже копирующими `With…` (исходная ошибка не
  меняется): `.WithReasons(…)` (`reasons`: `password_weak`, `captain_ineligible`), `.WithMethods(…)` (`methods` вторых
  факторов, `mfa_required`), `.WithAvailableAt(t)` (`available_at` UTC: `nickname_change_too_soon`),
  `.WithBlockedUntil(t)` (`blocked_until` UTC у `account_blocked`; бессрочно — поля нет), `.WithLimit(code)` (`limit` у
  `matches.limit_reached`); пустые поля не уходят. Исключение — `.WithFreeWindows(w)` (`free_windows` у
  `matches.pitch_busy`, UTC): пустой список уходит как `[]` («в эти сутки места нет»), окна неизвестны — не вызывать.
- Почта игрока и сотрудника — только `emailaddr.Normalize` (одна каноническая ASCII-форма: NFKC, нижний регистр,
  dot-atom ≤ 64, IDN → A-label с белым списком, невидимые — отказ, ≤ 254 байт; `ok=false` — не адрес); её же
  повторяет CHECK `users_email_format` (`0025`, плюс заглушка `deleted+<uuid>@invalid`; предпроверка наката —
  дословно, страж `TestIdentityEmailPrecheckMatchesCheck`); `emailaddr.Domain` — домен, `IsInvisible` — невидимые
  символы (правила ника).
- Заголовки ПД админки (`X-WF-Access-Reason`, `X-WF-Lookup-*`) — только `platform/pdheader` (план players R2): функции
  над сырой строкой typed-параметра (`AccessReason`, `Lookup(raw, поле, предел, pdheader.Bytes|Runes)`, `VisibleText`,
  `Invalid`); битая кодировка — 400, иначе 422 по полю `header.X-WF-…`; значения — только в памяти и `audit_log.reason`.
- Второй фактор и коды — `platform/otp` (без БД и часов: время передаёт вызывающий): TOTP RFC 6238 (SHA-1, 6 цифр,
  30 с, ±1 шаг) — `Verify(secret, code, now, lastUsed)` отдаёт принятый шаг (вызывающий пишет его в `last_used_step`,
  шаг ≤ lastUsed не принимается); резервные коды и код приглашения — `NewCode`/`NewRecoveryCodes` (`xxxxx-xxxxx`,
  base32 RFC 4648 строчными), ввод — `NormalizeRecoveryCode`/`NormalizeCode`; MAC и хранение кодов — у модуля.
- Город по IP — `platform/ipgeo` (`Open(API_IPGEO_DB)`: пусто — `ipgeo.None`; файл не MMDB городов — ошибка старта);
  `Lookup` → `ok=false` на служебных адресах (частные, CGNAT 100.64/10, 0/8, петля, link-local, multicast) и вне базы
  — город лишь подсказка; игроку — только имя города, не IP. `Closer` закрывать после дренажа HTTP и остановки фона
  (иначе SIGSEGV у maxminddb).
- Почта — только задача `mail.SendArgs{V: 1, Mail: "<модуль>.<письмо>", Ref: id}` (на другую версию воркер
  вернёт ошибку, задача уйдёт в повтор и после `MaxAttempts` станет «мёртвой»); адрес находит
  `mail.Composer` модуля, текст — `i18n.Catalog.Text` (`backend/locales`, ключи ru = en). `mail.SMTP.Send` закрывает
  соединение по отмене ctx (остановка River, срок задачи): висящий SMTP не держит остановку до своего таймаута 20 с
  (`TestSMTPSendHonorsCancel`). `mail.NewSMTP`: TLS `none` — только петля (`127.0.0.1`/`::1`/`localhost`) без логина, иначе отказ старта (стражи `TestNewSMTPRejectsPlainRemote`/`…WithAuth`/`TestNewSMTPMailpit`); клиент умеет только STARTTLS (465/2465 не подходят); `SMTPConfig.Log` — журнал сервиса для предупреждений конфигурации. Письма сотрудников — не `mail.SendArgs`, а `staff.NewMailArgs` на очереди
  `queue.Staff`: их исполняет River-клиент admin-api (SMTP `ADMIN_MAIL_*`), не воркер (`backend-staff.md`, «Фон»).
- Пароли — `password.Check` + `password.Hasher` (argon2id под семафором; `password.DefaultParams()` — минимум OWASP);
  «нет почты» — `VerifyDummy`. Пароль приводится к NFKC; длиннее `password.MaxInputBytes` (1024 байта) —
  `ErrTooLong` до хэширования; хэш из базы с параметрами выше потолков (m 256 МиБ, t 10, p 16) или солью < 16 байт —
  `ErrMalformed`.
- Секреты в базе — `keys.Ring` из `*_SECRET_KEYS`: `Seal(данные, aad = id строки)` → шифротекст и `key_id` (хранить
  рядом), `Open(ct, key_id, aad)`; пустой aad — `keys.ErrNoAAD`. Хэш-коды — `MAC(key_id, метка, сообщение)` (своя
  метка на назначение, сравнение — `hmac.Equal`). Новые строки — `CurrentID()`; старый ключ убирают из окружения,
  когда счёт строк с этим `key_id` = 0; `Has` — есть ли ключ в кольце. Перешифровка секретов сотрудников и
  двухфазная ротация `ADMIN_STAFF_SECRET_KEYS` — `admin-api staff rekey` (`docs/deploy-dev.md`, раздел «admin-api»);
  кольца identity — `api identity rekey [--dry-run]` под ролью api (у воркера нет прав на секреты; R28 плана I-2,
  `backend-identity.md`).
- Когда требовать PoW — `risk.Assessor`; требование — `humancheck.Require` (403 с задачей).
- Тесты механизмов с SQL — под ролью прода: `dbtest.NewPoolsAs(t, "api"|"worker"|"admin")`.
- Пагинация — пакет `page`, свой курсор модули не пишут: v1 `Encode/Decode` — keyset по `(created_at, id)`;
  v2 `EncodeKeyset/DecodeKeyset` — произвольный порядок: `page.Keyset{Set: "<модуль>.<список>(<поле>,…)", Values}` и
  `Kind`ы полей (`int64 | string | time.Time | uuid.UUID`, строго по Kinds, иначе паника); отпечаток Set и Kinds
  отсекает курсор чужого списка и старого набора полей. Негодный курсор — `page.ErrBadCursor` (400 по `query.cursor`);
  `page.Limit`: 20 по умолчанию, максимум 100. Поменял поля сортировки или их порядок — поменяй Set и Kinds.
- Язык ответа по `Accept-Language` — только `i18n.Negotiate(header, supported)` (q-веса, `*` пропускается, регион
  отбрасывается, мусорная запись пропускается, заголовок длиннее 1 КБ — языка нет; `supported` — первичные
  подтеги (`ru`, `en`)); свой разбор заголовка модули не пишут. «Нет языка» (`ok=false`) решает вызывающий: `i18n.Default` не подставляется.
- Версии нативного приложения — пакет `appversion`: чтение `Reader.Get` (нет строки — `ok=false`, не ошибка),
  сравнение только `appversion.Compare` (semver `MAJOR.MINOR.PATCH`, строкой версии не сравнивать), перед записью —
  `appversion.Validate` (формат, `min ≤ recommended`, `https://` в нижнем регистре без пробельных и управляющих
  символов в любом месте — в том числе U+00A0, U+0085, C1, — и точный хост стора платформы; CHECK `0021` — защита в
  глубину); нарушения —
  `ValidationError` с полями контракта, ручка переводит их в 400 `validation.failed` (все сразу —
  `httpx.NewFieldErrors`). Запись из админки — `appversion.Put(ctx, tx, v, now)` в транзакции вызывающего (строка
  под `FOR UPDATE` — «было», те же значения — без записи, иначе правка с `version + 1`; не заведена — вставка `ON CONFLICT DO NOTHING`, опередила параллельная — перечитать под `FOR UPDATE` и править с её «было»), список — `appversion.List`;
  событие — `appversion.ChangedEvent` (агрегат `app_versions`, `id.Named`), его и аудит пишет ручка в той же tx.
- Флаги функций — `flags.Store`: чтение модулями `Enabled`/`Require`; админка — `List` и `Update(ctx, tx, key,
  version, globally, cities)` (оптимистичная `version`: не та — `ErrStale`, и при неизменных значениях; параллельная
  правка той же версии ждёт замок `LockFlags` и видит version + 1 → `ErrStale`, `WHERE version` в `UPDATE` — защита в
  глубину; города — множество `flags.CitySet`; ничего не меняется — без записи); событие — `flags.ChangedEvent` (агрегат `feature_flag`, `flags.FlagID`). Города флага
  проверяет `httpapi/admin` через `geo.Service.ExistingCityIDs` (R19): `platform` модули не импортирует.
  Правила флагов — таблица `rules` в `flags/rules.go` (`flags.RuleOf`; модуль добавляет строку своим коммитом, как
  права в `perm`): `GlobalOnly` — непустой список городов → `ErrGlobalOnly` до любого запроса (ручка — `422
  platform.flag_global_only` своей предпроверкой раньше `ExistingCityIDs`; `Enabled` такого флага смотрит только
  `enabled_globally` — города в строке, записанные в обход `Update`, не включают его); `Requires` — только между `GlobalOnly` (страж
  `TestRulesConsistent`). `Update` берёт строки флага, его зависимости и зависимых **одним** запросом `LockFlags`
  (`ORDER BY key FOR UPDATE`) — замки по одному в разном порядке у двух `PATCH` дают `40P01` (страж
  `TestUpdateRequiresConcurrent`); итог, нарушающий зависимость (незаведённая строка зависимости — выключена), —
  `*flags.RequiresError` без записи (ручка — `409 platform.flag_requires`, `detail` = `Error()`). Чтение
  (`EnabledGlobally`, `Enabled`, `Require`) считает флаг с `Requires` выключенным при выключенной зависимости (R12).
- `*auth.Principal` из `auth.From(ctx)` — общий для всех запросов сессии (кэш отдаёт один указатель): срезы
  `Roles` и `Restrictions` не изменять (append, sort, запись по индексу).
- Сотрудник admin-api — `*auth.Staff` из `auth.StaffFrom(ctx)` (`Grants`, `CityIDs` только читать). Право —
  `Decide(perm, cityID)`: `Allow` — исполнить, `NeedsApproval` — только запросом подтверждения вдвоём, `Deny` —
  403; `Can` = «можно сразу» (для `Dual` — false). Вне стадии `active` или под `Reauth` — `Deny` на всё. Модули
  проверяют права так, не импортируя `staff`. Механизмы, которым всё равно, игрок или сотрудник (идемпотентность,
  лимиты), берут `auth.SubjectFrom`.
- Ключ лимита — только `ratelimit.IPKey` / `SubjectKey` / `SessionDeviceKey` / `BFFDeviceKey` / `EmailKey`
  (`<вид>:<класс>:<значение>`; виды `ip`, `user`, `staff`, `device`, `email`): счётчик, который сценарий ведёт
  сам через `Limiter`, попадает в то же пространство, что и `ratelimit.Middleware`.
  Таблица счётчиков — параметр `ratelimit.NewPG(db, clock, ratelimit.Table)` (план B, R2), как у идемпотентности:
  `Players` — `rate_limits` публичного API (`cmd/api`, чистит воркер `CleanupWorker`), `Staff` — `staff_rate_limits`
  admin-api (`assemble` в `cmd/admin-api` — один лимитер на сценарии, конвейер и команды оператора; права только у
  `admin`, у `admin` на `rate_limits` — ничего; чистит тикер `staff/jobs.Cleaner` через
  `ratelimit.DeleteExpired(ctx, pool, clock, Staff)`); неизвестная — паника при сборке. Запросы — пары `X`/`StaffX` в
  `queries/ratelimit.sql`, равные текстом после замены имени таблицы (страж `TestStaffQueriesMirrorPublic` на
  `testkit/sqlmirror`, общий с идемпотентностью). Тесты лимитов admin-api — `ratelimit.Staff` под ролью `admin`.
- В логи — только строки и ошибки: `logx` маскирует ПД (почту, телефоны) только в них; структуры, `Stringer`
  и срезы не маскируются — с ПД их в лог не класть.
- Права сотрудников — каталог и матрица `platform/perm` (`docs/05-ролевая-модель.md`): ключ
  `<модуль>.<ресурс>.<действие>`, значение `auth.Grant` (`Deny`, `Allow`, `Scoped`, `Dual`), `Mutating` — право
  меняет состояние. Модуль добавляет свои строки в `perm/catalog.go` своим коммитом (до спеки модуля —
  `draft`), затем `./task gen` (таблица docs/05 и `contracts/openapi/admin/permissions.json`; расхождение ловят
  `gen:check` и тесты `perm`, они же — инварианты матрицы). Права роли — `perm.Grants(role)`: копия, без черновых и
  `Deny`. Ручки и сценарии проверяют право, а не роль.
- Право над объектом города (город, район, запись журнала, заявка, жалоба) — обёртка `city(…)` в `perm/catalog.go`
  (`Permission.CityBound`): `scoped` бывает только у таких прав (тест `TestCityBound` перечисляет их явно). `scoped`
  без `{cityId}` в пути конвейер пропускает — список фильтрует по `auth.Staff.CityIDs`, изменение проверяет город
  цели через `Decide(ключ, cityID)`.

## Подтверждение вдвоём (`platform/approvals`, спека сотрудников §4.8, D17, P13)

- **Регистрация** — при сборке admin-api, до старта сервера: `reg.Register(approvals.Action{Name, Permission,
  Permit, Exec, Target})` (имя `<модуль>.<действие>`, право из каталога `perm` и не черновое, дубль — паника),
  `reg.SetInitiatorCheck` (один раз, регистрирует staff), затем `reg.Validate()`. Без проверки инициатора
  `Approve` не исполняет ничего (ошибка, запрос остаётся `pending`). `Actions()` — имена по алфавиту (подписи D21).
- **Право запроса** — `Permit(payload)` (nil → `Permission`) вычисляется в `Request` и хранится в
  `approvals.permission`; подтверждающий сверяется с ним, а не с пересчётом по payload или текущей роли инициатора.
  `Request` — в транзакции модуля (`tx` аргументом, ctx из её `db.InTx`): payload — JSON-объект с целым `v ≥ 1`,
  инициатор `Decide(право, город цели) != Deny`, иначе `ErrForbidden`; аудит `platform.approval_requested` без
  payload (в нём свободный текст).
- **Метаданные:** `Request`, `Approve`, `Reject`, `Cancel` принимают `approvals.Meta{IP, UserAgent}` (модуль — из
  своего `staff.Meta`, ручки 10b — из запроса): IP и UA человека — в аудит запроса и решения; у решений системы
  (просрочка, гашение) — пусто.
- **Кто решает:** сессия `active` без `Reauth`; первым — `Decide(сохранённое право, scope_city_id) != Deny`
  (`ErrForbidden` до любых других ответов: без права не видно состояние запроса и клик ничего не меняет — даже
  просроченный не переводится в `expired`); затем не инициатор и не цель (`ErrSelf`, CHECK `approvals_two_hands`);
  затем `pending` и срок. Отмена — только инициатор; чужой запрос — `ErrNotFound` (существование не раскрывается).
  Входящие (`List` `incoming`) — те же правила в SQL; ожидающий с вышедшим сроком в списках — `expired` (в фильтре
  `pending` и счётчике меню его нет).
- **`InitiatorCheck(ctx, tx, approvals.Approval)`** получает запрос целиком (право, город, payload, `RequestedAt`).
  Контракт: отказать (`Fail`/`ErrStale`), если инициатор не `active`, без права запроса в городе запроса, **или с
  момента `requested_at` выключался, сбрасывался или менял роль — даже если снова активен с тем же правом** (staff
  кладёт версию учётки инициатора в payload при `Request` и сравнивает с текущей). Платформа о версиях учёток не
  знает; на этот контракт опирается `CancelByInitiator` (ниже).
- **Одна транзакция на решение (D8):** строка `FOR UPDATE`; срок вышел (`now >= expires_at`) — `expired` от
  `system` коммитится, наружу `ErrClosed`; проверка инициатора отказала (`Fail`/`ErrStale`) — `failed` с
  `error = initiator_changed` коммитится, наружу `ErrStale`. Под `Idempotency-Key` это та самая единственная
  закоммиченная `db.InTx`: 409 сохраняется в ключ.
- **Исполнитель — под savepoint:** пишет только свои таблицы, аудит и события — через ctx. Бизнес-отказ —
  `return approvals.Fail(err)` (или `ErrStale`): savepoint откатывает все его изменения (и аудит), `failed` с
  кодом ошибки (`ProblemError.Code` / `Code()`; ошибка без кода — общий `execution_failed`, её текст в строку и
  аудит не пишется: в нём бывают ПД) коммитится, наружу — исходная `err`
  (`errors.Is(err, staff.ErrLastOwner)`). Ошибка без `Fail` или паника — откат всего, запрос `pending` (500).
  `approvals.ErrInitiatorChanged` (обёртка `ErrStale`) — отказ исполнителя из-за изменившегося инициатора:
  наружу `ErrStale`, у `failed` — `error = initiator_changed`; голый `ErrStale` — `platform.approval_stale`.
- **Действие модуля не из `staff`** (R5, R21): payload — `v` + встроенный `approvals.Initiator` (`InitiatorOf(s)`:
  `init_id`, `init_ver` из `auth.Staff.Version`), `Action.LockActors: true`. Платформа после замка строки и проверки
  инициатора, до savepoint зовёт хук `Registry.SetActorLock` (один, регистрирует `staff`): `FOR SHARE` учёток
  инициатора и подтверждающего по id; `Fail(ErrInitiatorChanged)` — `failed` (`initiator_changed`), иная ошибка —
  откат, `pending`. `LockActors` без хука — отказ `Validate`, в `Approve` — сбой (fail-closed). Исполнитель (и хук)
  получает копию принципала подтверждающего с `Label` = `decided_by_label` (подпись решения из `Approve`, не загрузки
  сессии) — ей и подписывать аудит модуля; id исполняемого запроса — `approvals.ApprovalIDFrom(ctx)` (в аудит
  модуля как `approval_id`). Стражи — `approvals/actor_lock_test.go`, гонка с выключением инициатора — `staff` и
  `httpapi/admin` `TestCountryRulesInitiatorDisabledConcurrently` (второй — на настоящем `geo.country_rules`).
  Действия geo (`geo.country_rules`, `geo.country_create`, право `geo.countries.rules`) регистрирует
  `geo/admin.Handler.RegisterApprovals(reg, svc)` — в сборке до `reg.Validate()`.
- Детерминированный uuid сущности без своей строки (агрегат флага, версий приложения, объект задачи импорта) —
  `id.Named(space, name)` (UUIDv5, R18; golden — `TestNamedUUIDGolden`). Журнал по списку объектов —
  `audit.ListParams.ObjectIDs` (nil — без фильтра, пустой не-nil — ни одной записи).
- **Каждое решение** — аудит `platform.approval_<status>` (`executed|rejected|cancelled|expired|failed`; актор —
  решивший, у просрочки и гашения — `system`, комментарий — в `Reason`) и событие `platform.approval_decided`
  (агрегат `approval`, версия 1) в той же транзакции.
- **`CancelByInitiator(ctx, tx, staffID)`** — staff зовёт при выключении, сбросе доступа и смене роли
  инициатора, в своей транзакции: его `pending` → `cancelled` от `system`, `initiator_changed`. Запросы о нём не
  гасятся (их отсекает версия цели в исполнителе). `SKIP LOCKED`: строку под замком параллельного решения гашение
  пропускает — ожидание дало бы взаимную блокировку «замок учётки → гашение» ∥ «замок запроса → проверка
  инициатора». Если то решение откатится (чужой approve → `ErrSelf`, чужой cancel → 404, 500), запрос останется
  `pending` — его отсечёт `InitiatorCheck` при следующем подтверждении по контракту выше (страж
  `TestSkippedCancelFailsAfterReactivation`). Порядок замков: строка `approvals` раньше строк модуля.
- **Чистка** — тикер admin-api (`staff/jobs.Cleaner.Tick`, раз в час): `ExpireDue` (порции `SKIP LOCKED`, своя транзакция на порцию; у истёкшего
  `decided_at = expires_at` — и у тика, и у клика approve/reject/cancel, как в списках) и
  `PurgeDecided(ctx, approvals.DecidedRetention)` (решённые старше 180 суток; `pending` не трогает).

## Хранилище файлов (`platform/blob`, спека media §6, план media 26.11)

- **Модель.** `blob.Buckets{In, Pub, Priv}` — три `Store` (`Put`/`Get`/`Head`/`Delete`/`List`; `Delete` отсутствующего
  — не ошибка, `Get`/`Head` нет ключа — `blob.ErrNotFound`); ключ — `blob.ValidKey` (нижний регистр, цифры, `/._-`, до
  400 символов: предел LMDB у Garage), префикс `List` — `ValidPrefix`. `Presigner`: `PresignUpload(UploadSpec{Key,
  ContentType, Bytes, TTL})` → `UploadForm{URL, Fields, ExpiresAt, MaxBytes}` — только подписанный `POST` с политикой
  точного размера и типа, файл последним полем `file` (R3; `PUT` нет ни в S3, ни в FS); `PresignGet(key, ttl,
  responseCacheControl)` — только бакет `priv`. `Purger` — сброс CDN, пока везде `blob.NoopPurger` (R10).
- **Открытие.** Ключи `*_BLOB_*` и `*_MEDIA_PUBLIC_BASE_URL` процесса — `config.LoadBlob(prefix, environ)` (проверка
  набора ключей режима, `fs` при `WF_BUILD_KIND=prod` — ошибка старта с именем ключа); хранилище — `blobopen.Open(ctx,
  config.Blob, clock)` → `blob.Opened{Buckets, Presigner, Purger, Dev, PublicBaseURL, Available}`, в сеть не ходит.
  `blobopen` — отдельный пакет, а не `blob.Open`: `blob/s3` импортирует `blob`, обратный импорт — цикл. Режимы:
  `fs` (dev, e2e: `NewFSBuckets(root)` с каталогами `in|pub|priv` и `DevSigner` — HMAC `*_BLOB_DEV_SIGN_KEY`, пути
  `/_blob/in`, `/_media/*` на `*_BLOB_FS_BASE_URL`, их отдаёт `media/httpdev`), `s3` (`blob/s3`: `aws-sdk-go-v2`,
  `UsePathStyle`, контрольные суммы `WhenRequired`, подписи — отдельным клиентом на `*_BLOB_S3_PUBLIC_ENDPOINT`: SigV4
  включает хост; R9), `none` (`Available=false`, бакетов нет — модуль отвечает `503 media.unavailable`, задачи файлов
  отменяются). Memory (`NewMemoryBuckets`) — только тесты.
- **Ключи процессов S3** (R2): api и admin — `in` {read, write}, `priv` {read}; worker — все три {read, write}; `owner` —
  ни у кого. Писать и удалять в `pub`/`priv` может только воркер. Dev и CI — `bash scripts/s3.sh up` (Garage, те же
  права) и `eval "$(bash scripts/s3.sh env)"`; интеграционные тесты берут `blobtest.S3Env(t)` (нет `WF_TEST_S3_ENDPOINT`
  — пропуск, при `CI=true` — падение, R13). Контракт `Store` — `blobtest.Contract` для всех реализаций.
- **Лимит тела** (R16): `httpx.LimitBody(n, except ...httpx.BodyLimit)`, `BodyLimit{Method, Prefix, Max}` — совпали метод
  и префикс пути (до «/» или конца) — свой предел, иначе `n`; `chi` запрещает `Use` после маршрутов, поэтому исключения
  передаются списком в общий конвейер, а не middleware маршрута. Сейчас: FS `POST /_blob/in` (максимум реестра целей +
  64 КиБ) и тестовая прямая загрузка admin-api (5 МиБ, `E2EBodyLimits`); операции владельцев (ассеты `economy`) добавят
  свой `BodyLimit` в своих планах.
