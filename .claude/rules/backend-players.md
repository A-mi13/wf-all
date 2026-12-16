---
paths:
  - "backend/internal/players/**"
---

# Модуль players (профиль игрока, карточка, публичность)

Спека — `docs/superpowers/specs/2026-12-01-players-design.md`; решения плана (R1–R10) и общие ограничения —
`docs/superpowers/plans/2026-12-01-players.md`. Задачи плана дополняют этот файл своими разделами.

- **Владение (спека §5, `archtest.Schema`).** Таблицы `player_profiles` и `player_public_consents` пишет только
  `players`; соседи читают позиции, уровень и `is_public` только через `players_read_profiles` (без свободного текста и
  роста). Чужое `players` читает только из представлений владельцев: `identity_read_users` (`status`, `hidden`,
  `adult`, `age_years`, ник), `geo_read_city_settings`; ник ссылки — `identity.ResolveNickname` (транзакция вызывающего,
  удалённый — `ok=false`). Права ролей БД — ветка players в `platform/grants/grants.sql` (§5.3): `api` — профиль без
  `DELETE`, журнал согласий только дописывается; `worker` — `SELECT, DELETE` (анонимизация, сверка); `admin` — чтение и
  колоночный `UPDATE (display_name, favourite_club, motto, version, updated_at)`. Новое право записи — веткой там же и
  случаем в `grants_test.go` (`TestPlayersGrants`).
- **Публичность — одно правило в представлении.** `is_public` = согласие (`public_since`) ∧ `adult` ∧ не скрыт ∧ не
  `banned` ∧ глобальный флаг `players_public_profiles` (нет строки — `false`) — только `players_read_profiles`
  (`0029`); сервис читает `is_public` оттуда, своей копии условий в Go и SQL модуля нет. «Публичен по согласию, но не
  действует» (`visibility.public = true`, `effective = false`) — `public_since IS NOT NULL` при `is_public = false`.
  Публичный профиль всегда заполнен — CHECK `player_profiles_public_complete`.
- **Единый 404.** Нет игрока, скрыт, не публичен, несовершеннолетний, удалён, забанен (в админке — и без города, и чужой
  город модератора) — один ответ `404 players.not_found` без различимых признаков: то же тело и заголовки, та же работа
  с базой на каждой ветке (без дополнительных запросов в одной из них — время ответа не выдаёт причину).
- **ПД (спека §1.4, §9).** Дата рождения — никогда наружу; возраст — числом лет из `identity_read_users.age_years`, в
  чужой и публичной карточке только при `show_age` (публичной — ещё и `age` в `public_fields`), у себя — всегда.
  Значения полей профиля — не в событиях, не в аудите, не в логах: в событиях и аудите — имена полей и причина. Журнал
  согласий — без IP и UA, наружу — только дата последнего согласия.
- **Порядок `preferred_times`** — порядок сетки (значений типа `play_time`: `weekday_morning … weekend_evening`); сервис
  нормализует при записи (домен сравнивает массивы с учётом порядка, `changedFields`). «Не указано» — пустой массив, не
  `NULL`. Новое значение `play_time` — строка и в CHECK `player_profiles_times_distinct` (`0029`).
- **Профиль пишется в одной транзакции** ручки с `Idempotency-Key`: заготовка `INSERT … ON CONFLICT DO NOTHING`, затем
  `SELECT … FOR UPDATE`, слияние и проверка слитого, запись с `version + 1`; журнал согласий, событие и аудит — в той же
  транзакции. Нарушение CHECK (`23514`) переводится в `422 validation.failed`, не `500`.
- **Устройство сервиса (Task 4).** `players.New(Deps) Service` собирает `internal/app`, поэтому `app` корень не
  импортирует: типы ответов (`Profile`, `Card`, `PublicCard`, `ConsentText`, `VisibilityInput`), события и их
  конструкторы живут в `app`, корень даёт их псевдонимами; `app` возвращает сигнальные ошибки (`app.ErrNotFound`…) и
  `*domain.FieldError`, корень (`clientError`) переводит их в `players.Err*` (`*httpx.Error` по `codes.go`) и в `422
  validation.failed` по `body.<поле>`. Новая ошибка сценария — сигнал в `app` + строка `codeErrors` в корне. Админские
  сценарии (Task 6) — так же: `app/admin.go`, в корне `NewAdmin` и псевдонимы.
- **Порядок проверок.** `SetVisibility`: отзыв (без условий; у скрытого — no-op) → флаг (`flags.NewStore(tx)`, строки нет —
  выключен) → `adult` (`ReadPlayer` отдельным оператором после `FOR UPDATE`) → заполненность → версия согласия (пустая
  текущая — всегда `consent_outdated`) → `ValidPublicFields` → то же состояние (версия и набор без учёта порядка) — без
  записи; иначе профиль, строка журнала (`granted` из скрытого, `fields_changed` из публичного; `public_since` = дата
  последнего согласия), событие последним. `Card`: нет/скрыт/забанен — 404 до портов; сам — `own` (порты не
  спрашиваются); иначе спрашиваются все порты `CardAccess.Access` (уровень `AccessNone` `""` | `AccessCore` `core` |
  `AccessRelated`), итог — наибольший из их уровней и `public` (если `is_public`) по старшинству `domain.Access` (none <
  core < public < related < own); `none` — 404 (наружу не уходит); ошибка порта или иное значение (`own`, `public`,
  неизвестное) — 500 с именем порта (fail-closed). `core` — только ядро (П10, правило применяет сам порт `teams.related`):
  `domain.Project` не отдаёт необязательных полей и возраста. `PublicCard`: до базы — только дешёвые границы
  ника (не пусто, UTF-8, ≤ 64 после NFKC, без управляющих) — 404; правила формы identity не повторять, их решает
  `ResolveNickname`; `ReadPlayer` зовётся и для неразрешённого ника (`uuid.Nil`) — одна работа на ветках 404.
- **Массив `play_time[]`** pgx без регистрации типа не читает: в SQL — `preferred_times::text[]`, запись —
  `(@preferred_times::text[])::play_time[]`.
- **Админка (Task 6, спека §7).** `players.NewAdmin(AdminDeps{DB, Clock, StaffLinks}) AdminService` — сценарии
  `internal/app/admin.go` под ролью `admin`, хендлер `players/admin` (`playersadmin.New`, сборка — `cmd/admin-api`).
  Сотрудник — `auth.StaffFrom(ctx)`: права нет вовсе — `403`; игрок не найден, `deleted`, без города или
  `Decide(право, город игрока) != Allow` — единый `404 players.not_found` (один `ReadPlayer` на каждой ветке; поиск зовёт
  его и для неразрешённого ника с `uuid.Nil`). Заголовки ПД — `platform/pdheader` (ник — ≤ 64 **рун**, `pdheader.Runes`).
  Журнал: `players.profile_read` и `players.lookup` — `audit.WriteRead` с причиной заголовка в `reason` (поиск без
  результата — запись без объекта, `after {"result":"not_found"}`; ника в записи нет; профиль 404 — без записи);
  `players.fields_cleared` — `after {fields, reason_code, version?}`, комментарий сотрудника — в `reason` (свободный
  текст в `before/after` нельзя), прежнего текста нет. Очистка — одна `db.InTx`: игрок → `LockProfile` (строки нет — всё
  пусто, заготовку `admin` не создаёт: `INSERT` у него нет) → `StaffLinks.LinkedUser` (связь и версия под `FOR SHARE`
  учётки) → своя учётка `409 players.self_action` → версия ≠ `auth.Staff.Version` — `403` → `ClearProfileFields` (только
  три колонки + `version`, `updated_at` — колоночный `UPDATE` роли `admin`) → событие `fields_cleared` → аудит. Уже пустые
  поля — `200` без записи версии и события, журнал пишется. `other` без комментария (пусто или пробелы) — `422
  body.comment required`.
- **HTTP-слой (Task 5).** `players/httpapi`: `New(players.Service) Handler`, нулевой — 501. PATCH профиля
  разбирается по `json.RawMessage` (`parsePatch`, R1): поля нет — не `Set`, `null` — `Set+Null`, значение — `Set+V`;
  `show_age: null` — `false` (контракт). Сырое тело кладёт в ctx звено `RawBody` chi-обёртки public
  (`ChiServerOptions.Middlewares`) — только у `updateMyPlayerProfile` (`operationId` сравнивается без учёта регистра:
  oapi-codegen зашивает его с заглавной); strict-сервер тело не отдаёт, без звена — 500 (`errNoRawBody`). Новое поле
  `PlayerProfileUpdate` — имя в `patchFields` и строка `opt` (страж `TestPatchFieldsMatchContract`).
- **Кэш:** свои операции и `getPlayerCard` — `Cache-Control: private, no-store`; `getPublicPlayerCard` — `no-store`
  (кэш только у страницы веба). Стражи — `TestOwnNoStore`, `TestPublicCardNoStore`.
- **Ник в пути публичной карточки** — валидатор контракта проверяет параметры пути после percent-decoding
  (`httpx.Routes`), поэтому предел 64 символа — схема (`maxLength: 64`): длиннее — 400 `validation.failed`
  `path.nickname` `maxLength`; неверная форма в пределе — единый 404 сервиса (`TestPublicCardEncodedNickname`: 20
  кириллических букв — 200, 65 — 400).
- **Вид клиента в журнале согласий** — только `peer.From(ctx).ViaBFF` (`web`, иначе `mobile`), не тело и не principal
  (`TestPlayersHTTPClientKind`). Язык города — `i18n.Negotiate(Accept-Language)`; нет поддерживаемого — `""`.
- **Конфиг:** `API_PUBLIC_PROFILE_CONSENT` (`<версия 1–32>|<https>`) и `API_WEB_PUBLIC_ORIGIN` (`http(s)://хост[:порт]`
  без пути) — строки `config.API.Players`; разбор — `players.ParseConsent` / `ParseWebOrigin` в `cmd/api` до базы,
  ошибка — с именем ключа. На стенде origin — в панели (`sync: false`: `*ORIGIN*` считается адресом); в
  `deploy/server/api.env.example` origin только комментарием (CI копирует шаблон и стартует api).
- **Тесты конвейера public:** сборка — `newCoreEnv(t, withPlayers(geo))` (`public/players_http_test.go`); посев — SQL
  (`seedPlayer`): `playerstest` из `httpapi` не импортируется (archtest проверяет и тестовые импорты); запрос,
  нарушающий контракт, — через `invalid(…)` мимо `e.v`.
- **Удаление (Task 7, спека §3.8, R8).** Период отмены (`pending_deletion`) — данные не трогаем (карточку скрывает
  `hidden`). `identity.user_deleted` → подписчик `players.profiles` (`players/subscribers`, имя — ключ `event_inbox`, не
  менять; `EveryEvent`) в транзакции доставки удаляет журнал согласий и профиль игрока; пустой `user_id` — ошибка
  payload. Сверка — `players.reconcile_deleted` (`players/jobs`, очередь `maintenance`, периодика раз в сутки, уникальность
  `ByPeriod` сутки, аргументы `{v: 1}`): профили и журналы пользователей со статусом `deleted` по `identity_read_users`
  пачками по `ReconcileBatch` (500) **без замка** — `DELETE … WHERE user_id IN (SELECT … LIMIT n)` до пустой пачки
  (`FOR UPDATE`/`SKIP LOCKED` требуют `UPDATE`, у `worker` его нет); параллельный подписчик безвреден. SQL —
  `queries/cleanup.sql`. Регистрация — `cmd/internal/workerhost` (`Subscriptions`, `realWorkers`, `periodicJobs`: один код у
  отдельного воркера и встроенного режима api), периодика — и в `riverConfig` `cmd/admin-api`; вид — строка в
  `queue.WorkerKinds()`. Стражи — `TestSubscriberDeletesProfileAndConsents`, `TestReconcileDeleted` (под ролью `worker`),
  `TestWorkerKinds`, `TestWorkerSubscriptions`, `TestPeriodicSameInBothBinaries` (оба бинарника).
- **Тесты.** Посев — `playerstest` (`SeedCity` — коды стран не из справочника, например `XQ`; `SeedUser`, `SeedProfile`),
  порты — `RelatedTo`, `CoreTo` (уровень для пары), `BadLevel` (всегда заданное значение — fail-closed),
  `FailingAccess`; откат «после журнала» — триггер на `outbox` (`failOutbox` в тестах корня), не хук в коде. Golden событий — `testdata/events` (`-update`, затем prettier).
