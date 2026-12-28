# Teams, план 2 — капитанство: передача, пауза и пересчёт статуса, «капитан пропал», смена города — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or
> superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

> **Формат — бриф задач, без кода реализации** (решение пользователя 13.10.2026, память `plan-format-brief`). Каждая
> задача: цель, риск, файлы, точные интерфейсы, тесты (имя → вход → ожидаемое), подсадка, «Done when», ловушки, «Не
> трогай». Как писать SQL, Go и TS — решает исполнитель по TDD, спеке и `.claude/rules/`. Авторитет: спека → «Решения
> плана» (R) → тексты задач. Где задача расходится со спекой без ссылки на R — права спека, задача — ошибка плана
> (сообщить контроллеру).

**Goal:** часть 2 модуля `teams` по спеке (П5, §16 «План 2»): правки `identity` (заявка «принимает команду»,
`identity/intx.SubmitHandoverApplicationInTx`/`ClearHandoverInTx`, очередь, активность учётки), миграции `0033`
(identity) и `0034` (teams: `captaincy_transfers` заново, `team_captaincy_claims`, гранты), передача капитанства,
функция пересчёта статуса команды с подписчиками identity и авто-архивом `abandoned`, «капитан пропал» с решениями
модератора, `resumeTeam`, смена города `PATCH /v1/me/city`, суточная сверка `teams.reconcile`, ручки части 2 (снятие
`pendingTeams2`), экраны «Запросы капитанства» и пометка заявок в «Капитанах», документы; плюс четыре пункта «Передачи
плану 2» финального ревью плана 1.

**Не здесь:** отложенные minor плана 1 (веб «фрагмент» m1–m6, T10–T12 minor — мелочи веба и админки, не капитанство;
остаются в журнале плана 1); герб (`economy`); пуши о передаче и паузе (`notify` — здесь события); санкции модерации
(`moderation.sanction_applied → teams` — спека бэкенда §4.6, модуль `moderation`); вопрос пользователя о названиях на
нелатинской/некириллической письменности (ключ `normalize_text` пуст) — отдельная задача.

**Architecture:**
- **Слои.** `teams` (6) зовёт `identity` (1) только корнем и `identity/intx` (пара `{"teams","identity"}` уже в
  `archtest.IntxPairs`). `identity` о `teams` не знает: заявка хранит id передачи и команды без FK (спека §10.5).
- **Одна функция статуса** (Р49): `domain.PauseReason(facts)` — чистая; `app.recomputeLocked` читает факты капитана
  под замком команды, пишет `status`/`pause_reason`, события `teams.paused|resumed`, авто-архив `abandoned` (П9). Её
  зовут подписчики identity, `resumeTeam`, смена города, завершение передачи и сверка. Событие — повод пересчитать, а не
  значение статуса.
- **Одна функция «может стать капитаном»** (Р53): `domain.CaptainCandidacy(facts) []string` (причины) — для прямого
  принятия передачи, подписчика завершения, `transfer_to_vice` и `previewCityChange.vice.available`.
- **Одна точка смены капитана** — `app.completeTransferLocked` (принятие с допуском, подписчик `captain_permit_granted`,
  `transfer_to_vice` при смене города): `captain_id`, вице, флаг `away_since`, согласие, пересчёт статуса, событие
  `teams.captain_changed`.
- **Замки** (спека §3.16, правило `backend-teams.md`): `teams` `FOR UPDATE` → `team_members` → обращения, ссылка,
  передачи, запросы; несколько команд — по возрастанию `id`; `identity/intx` — **после** замков `teams` (identity берёт
  `users`, затем `captain_applications`).
- **Тексты не уходят в события, аудит и логи** (Р38) — как в плане 1.

**Tech Stack:** Go 1.27 (chi, pgx v5, sqlc, goose, River), PostgreSQL 18, OpenAPI (redocly, oapi-codegen), React 19 +
Vite 8 + TanStack Router/Query (админка), Vitest, MSW, Playwright. Новых зависимостей нет.

**Spec:** `docs/superpowers/specs/2026-12-09-teams-design.md` (ред. 4; дальше «спека») — §3.10–§3.14, §3.11 Р49, §3.15
(строка капитана), §4, §5.1–§5.3 (часть 2), §6 (часть 2), §7 (часть 2), §9 (часть 2), §10.5, §11.1, §12–§14.
Спека бэкенда `docs/superpowers/specs/2026-10-01-backend-architecture-design.md` §4.3–§4.6, §6.4–§6.5; спека identity
`docs/superpowers/specs/2026-11-13-identity-design.md` §3.12, §10.2. План 1 —
`docs/superpowers/plans/2026-12-09-teams-1-core.md` (образец формы; «Передача плану 2» — источник пунктов F1–F4 ниже).

**Предусловие старта.** Ветка `spec/teams-2` от `origin/main` 0ad0d70 (план 1 слит PR #25, стенд: goose 32, таблицы
`team*` пусты — 16.12). Последняя миграция — `0032_teams.sql`; новые — `0033_identity_handover.sql`,
`0034_teams_captaincy.sql`.

## Global Constraints

- **Правила репо** — `CLAUDE.md`, `.claude/rules/{backend,backend-schema,backend-platform,backend-http,backend-identity,backend-teams,contracts,env,admin,admin-ui,admin-teams,admin-identity}.md`.
  TDD: сначала падающий тест; каждый новый страж — подсадкой (`node scripts/plant.mjs …`, в отчёт — что подсажено и
  какой тест упал).
- **Риск задачи** (`.claude/agents/wf-implementer.md`): A — Task 1, 3–9; B — Task 2, 10; C — Task 11.
- **Коммиты** — контроллер (субагенты не коммитят): пути и сообщение — в «Коммит» отчёта; одна строка по-русски без
  тела; `git add <пути> && git commit -m "…" -- <пути>`. Никогда `git add -A/.`, `commit -a`, `stash`, `reset`,
  `clean`, `checkout -- .`. `docs/WF_…_2026_10_19.md`, `docs/screens/`, `product/concept/` — не коммитить и не править.
- **Код:** комментарии по-русски, идентификаторы по-английски, LF. Время — `clock.Clock` (тесты — `clocktest.Fake`),
  id — `id.New()`. Строки UI — только `apps/admin/messages/{ru,en}.json` (правило 6).
- **Константы домена** (спека §11.1; `teams/internal/domain`): срок передачи **7** дней (`pending`; у
  `awaiting_permit` срока нет — до решения по заявке); «пропал» — последняя активность капитана старше **60** дней;
  `available_at` отказа `claim_not_allowed` — **начало суток UTC, следующих за** `last_active_on + 60 дней`, и запрос
  разрешается **ровно с этого момента** (Р59: точность до суток, граница и подсказка совпадают — ревью плана I7).
- **Лимиты** (контракт заморожен планом 1, `x-rate-limit`): `startCaptaincyTransfer`, `cancelCaptaincyTransfer`,
  `claimTeamCaptaincy`, `withdrawTeamCaptaincyClaim`, `resumeTeam`, `changeMyCity` — `team_write`;
  `acceptCaptaincyTransfer`, `declineCaptaincyTransfer` — `team_join`; чтения — `default`. Классы не меняются.
- **Единый 404:** чужая или несуществующая передача и запрос — `404 teams.not_found`, как команда; модератор чужого
  города — `404 teams.not_found`.
- **Транзакции:** мутирующая ручка — ровно одна `db.InTx`; `geo.Service` — до неё; события (`events.Publish`) и аудит —
  в той же транзакции; `identity/intx` — внутри неё, после замков `teams`. `23505`/`23514` — коды модуля, не `500`.
- **ПД:** дата рождения, возраст, время последнего визита чужого человека — никогда наружу (Р59 — только сутки); в
  событиях — id и коды; в аудите — коды и нетекстовые значения.
- **Права ролей БД** — R5 через `grants.sql`/`grants_test.go`; проверки — под ролью прода (`dbtest.NewPoolsAs`).
  Подписчики и сверка — роль `worker`; публичные сценарии — `api`; админка — `admin`.
- **Тесты:** исполнитель гоняет тесты своих пакетов из `backend/` с `-p 2` и `GOMAXPROCS=12` (машина пользователя —
  память `heavy-runs-half-load`), `go vet` пакета; фронт — `pnpm --filter admin test -- <пути>`, eslint/prettier своих
  файлов. Полные `./task backend:test`, `./task admin:test`, `./task admin:e2e` — контроллер в конце волны, облегчённо и
  последовательно. Тесты с базой — `t.Parallel()`, `dbtest.Main`.
- **Кодогенерация:** `sqlc generate` — в волне одна задача (W1 — Task 1: `identitydb` меняется от новых колонок
  `captain_applications` под `SELECT *` — коммитится с миграцией; W2 — Task 3; W3 — Task 4→5; W4 — Task 6→7; W5 — Task
  8→9). `./task gen` (бандлы, oapi, TS-типы; внутри — `sqlc generate`) — только Task 2, **после коммита Task 1**
  (волна 1 последовательна, ревью плана I2); дальше не запускается.
  Два pnpm-процесса разом не запускать: pnpm в волне — одна задача (W1 — Task 2, W2 — Task 10).
- **Стражи взаимоблокировки** — как в плане 1: `teamstest.HoldTeam` + `teamstest.WaitLockWaiters`; подсадка
  неверного порядка обязана давать `40P01` на каждом прогоне (`-count=5` в отчёте).
- **Ворота контроллера перед ревью** (CLAUDE.md): «Done when» задачи, `gofmt -l`/`prettier --check` по путям, сверка
  `git status` со списком путей; фронтовая задача — `admin:typecheck`.

## Решения плана (R)

| # | Решение | Основание | Правка спеки (Task 11) |
| --- | --- | --- | --- |
| R1 | **Две миграции.** `0033_identity_handover.sql` (владелец — `identity`): `captain_applications` + `team_handover uuid` и `team_handover_team_id uuid` (без FK между модулями, CHECK «оба NULL или оба не NULL»), индекс очереди `captain_applications_queue_idx` → `(city_id, (team_handover IS NULL), created_at, id) WHERE status = 'pending'`; `+ handover_created boolean NOT NULL DEFAULT false` (заявка создана самой передачей — отказ 1 ревью плана, R3); `users + last_seen_on date` — день последней активности: пишут вход и обновление токена (не чаще раза в сутки; дата — `(@now AT TIME ZONE 'UTC')::date` из часов приложения), **переживает выход и чистку сессий** (отозванные сессии удаляются через 30 дней, `cleanup.sql:35-43` — ревью плана I6); представление `identity_read_last_active (user_id, last_active_on date)` = `coalesce(last_seen_on, last_login_at::date, created_at::date)` (NULL не бывает), удалённых нет; представление `identity_read_captain_applications (id, user_id, city_id, status)` — teams сверяет передачи `awaiting_permit` с заявкой (R23, ревью плана I8). `0034_teams_captaincy.sql` (владелец — `teams`): `captaincy_transfers` пересоздаётся (`DROP` + `CREATE` под предохранителем «таблица пуста»), новая `team_captaincy_claims`, гранты R5. Спека называет одну `0033` — модульная граница важнее номера. | §5.1, §10.5; владение миграцией по модулю (`archtest`) | §5.1 |
| R2 | **Пометка заявки хранит и команду.** `team_handover` — id передачи (спека §10.5), `team_handover_team_id` — id команды: без него админка и `listMyCaptainApplications` не покажут, какую команду принимает игрок (identity `teams` не читает — слой ниже). Контракт: `CaptainApplication.team_handover` (public) и `IdentityCaptainApplication.team_handover` (admin) — `{transfer_id, team_id} \| null`, обязательное nullable поле; название команды клиент берёт из `getTeam`. | §7.3 «с пометкой», §10.5 (ревью m11) | §10.5 |
| R3 | **`ClearHandoverInTx` — функция пакета, не метод.** `intx.ClearHandoverInTx(ctx, tx pgx.Tx, applicationID, transferID uuid.UUID, now time.Time) error` (`now` — часы вызывающего; teams зовёт её при закрытии своей передачи `awaiting_permit` — живая на заявку одна, R4): снимает пометку, только если `team_handover = transferID` (одна живая передача на заявку — R4, уникальный индекс R6); заявка не `pending` — ничего; заявка создана самой передачей (`handover_created`) **или её город уже не текущий город игрока** (ревью Task 3 I-2) — не просто снять пометку, а отозвать (`withdrawn`, событие `captain_application_withdrawn`, без письма): иначе модератор выдал бы допуск в чужом городе без команды; без River, geo и портов — зовётся из воркера (подписчик собирается до клиента River). `SubmitHandoverApplicationInTx` — метод `*intx.Tx` (нужны geo, часы, порты условий): `intx.Deps` + `CaptainChecks []identity.CaptainCheck` (обязательны те же, что у `identity.Deps`, `ValidateCaptainChecks`). | спека §10.5 даёт `ClearHandoverInTx(tx, applicationID)`; `intx.New` требует River (`intx.go:41`) | §10.5 (сигнатура) |
| R4 | **Открытая заявка в городе команды уже есть** (спека §3.10 п. 2): `SubmitHandoverApplicationInTx` ставит пометку на неё (`team_handover`, `team_handover_team_id` = новые, `version + 1`), события нет; новая заявка — событие `captain_application_submitted`. **Одна живая передача на заявку** (решение контроллера 16.12 по ревью Task 3 I-1, вместо «две передачи на одну заявку»): принять передачу команды города, пока у игрока есть другая передача `awaiting_permit` команды **того же города**, — `409 handover_ineligible {reasons: [captain_elsewhere_in_city]}` (капитаном двух команд одного города он не станет всё равно); поэтому у заявки не бывает двух живых передач, и пометка всегда принадлежит единственной живой. | Р53, индекс одной открытой заявки на город | — |
| R5 | **Гранты (расширение R22 плана 1).** `teams`: `worker` — колоночный `UPDATE (status, pause_reason, away_since, archived_at, archive_reason, captain_id, vice_captain_id, version, updated_at)` (пересчёт, авто-архив, завершение передачи); `team_invite_links`: `worker` — `SELECT (team_id, revoked_at, expires_at)`, `UPDATE (revoked_at)` (авто-архив гасит ссылку; шифротекст воркеру не нужен); `team_captain_consents`: `worker` + `INSERT` (выбор из передачи переносится при завершении, §5.3); `captaincy_transfers`: `api` S,I,U; `admin` S,I,U (одобрение запроса, архив); `worker` S,U; `team_captaincy_claims`: `api` S,I,U; `admin` S,U; `worker` S,U. `DELETE` — нигде, кроме прежнего `worker` на согласиях. identity: прав не добавляет (`api`, `admin` — I,U на `captain_applications`, `worker` — U есть). | §5.3 | §5.3 (матрица) |
| R6 | **`captaincy_transfers` (0034).** `id uuid PK`, `team_id`, `from_user_id`, `to_user_id` (все `RESTRICT`), `source text` (`captain`, `claim`), `claim_id uuid NULL REFERENCES team_captaincy_claims`, `status team_transfer_status` (`pending, accepted, declined, cancelled, expired, awaiting_permit, failed, rejected`), `expires_at timestamptz NULL` (`pending` — обязателен; иначе `NULL`, CHECK), `application_id uuid NULL` (без FK; `awaiting_permit` ↔ не `NULL` у `awaiting_permit`, сохраняется после), `failure_code text NULL` (CHECK `failed` ↔ не `NULL`), `consent_visible boolean NULL`, `consent_version text NULL`, `consent_locale text NULL` (выбор о нике принимающего: все три вместе), `created_at`, `decided_at` (CHECK открыта ↔ `NULL`); индексы: одна открытая на команду `(team_id) WHERE status IN ('pending','awaiting_permit')`, `(application_id) WHERE status = 'awaiting_permit'` (**уникальный** — одна живая передача на заявку, R4; правка неслитой `0034` на месте делает Task 5, ревью Task 3 r1), `(to_user_id) WHERE status IN (…открытые)`. Тип `application_status` больше не нужен `teams`. | §4, §5.1 | §5.1 (колонки) |
| R7 | **`team_captaincy_claims` (0034).** Спека §5.2 + `consent_visible`, `consent_version`, `consent_locale` (выбор заявителя из `TeamCaptaincyClaimCreate.captain_visibility`, контракт заморожен), `reject_reason text` (`TeamCaptaincyClaimRejectReason`), `close_reason text` (`captain_changed`, `left_team`, `team_archived`, `team_abandoned`, `account_deleted` — система закрыла как `withdrawn`); статусы — `text` с CHECK (`pending, approved, rejected, withdrawn`); одна открытая на команду. | §5.2, контракт | §5.2 |
| R8 | **Выбор о нике в передаче.** Принимающий даёт его в `acceptCaptaincyTransfer` (тело) или заранее в `claimTeamCaptaincy`; одобрение запроса копирует выбор в передачу; тело принятия его перекрывает. Правила записи — те же, что у `createTeam` (R6 плана 1: взрослый, версия непуста; `visible: true` со старой версией — `422 consent_outdated`); выбор нужен и не дан — `422 validation.failed` `body.captain_visibility` `required`. Хранится в передаче; строка журнала `team_captain_consents` (`source` = `transfer` или `claim`) пишется **при завершении** (подписчик — `worker`, R5). Язык текста (`locale`) — `Accept-Language` у этих операций не объявлен (спека §6.2), поэтому язык страны города команды (`consentLocale` плана 1 без заголовка). `transfer_to_vice` выбора не спрашивает — новый капитан скрыт до `setTeamCaptainVisibility` (Р43). | Р43, §5.3 | — |
| R9 | **Кто может начать и принять передачу.** Начать — капитан, команда не `archived` (`paused` можно: капитан на `captain_away` или без допуска передаёт команду — это и есть выход из паузы); архивная — `409 team_not_active`; принимающий — активный не скрытый член, не капитан (иначе `404 not_found`); себе — `422 validation.failed` `body.to_user_id` `conflict`; открытая есть — `409 transfer_exists`. Принять или отклонить — только `to_user`, передача `pending` и не просрочена (лениво, как R3 плана 1), иначе `409 transfer_closed`; чужая — `404`. Отменить — текущий капитан, `pending` или `awaiting_permit` (R3: снять пометку). | §3.10, контракт | — |
| R10 | **Принятие: ветки** (Р53, Р54). Под замком команды `domain.CaptainCandidacy`: причины без `no_permit` (`restricted`, `captain_elsewhere_in_city`, `banned`, `not_member`) — `409 handover_ineligible {reasons}` (коды `CaptainIneligibility`: `banned` → `restricted`, `not_member` → передача уже закрыта — R12); только `no_permit` → `SubmitHandoverApplicationInTx(город команды)`: отказ identity — `409 handover_ineligible {reasons, available_at?}` (причины identity как есть), успех — `awaiting_permit`, `application_id`, `expires_at = NULL`, событие `transfer_decided {status: awaiting_permit}`; нет причин — `completeTransferLocked`. Нарушение `teams_one_per_captain_per_city` (23505) при завершении — игрок между проверкой и записью создал свою команду в городе (отказ 2 ревью плана): в ручке — `409 handover_ineligible {reasons: [captain_elsewhere_in_city]}`, в подписчике и сверке — `failed/captain_elsewhere_in_city` (SAVEPOINT вокруг завершения), не `500` и не бесконечный повтор. | §3.10 | — |
| R11 | **Завершение передачи** (`completeTransferLocked`, одна функция): `captain_id = to`, новый капитан был вице — вице `NULL` (`vice_changed`); прежний капитан остаётся членом (удалён — `left/account_deleted`, его согласия по команде — `DELETE`); `away_since = NULL`; согласие из передачи → журнал (R8); пересчёт статуса (R13); открытый запрос «пропал» команды → `withdrawn/captain_changed` (иначе модератор одобрил бы передачу от нового капитана); событие `teams.captain_changed {from, to, via}` (`via`: `transfer`, `city_change`). | §3.10, Р52 | §9 (поле `via`) |
| R12 | **Уход принимающего закрывает его обращения капитанства.** `leaveTeam`, `removeTeamMember`, подписчик `user_deleted`, роспуск и архив: открытые передачи к нему → `cancelled` (`awaiting_permit` — `ClearHandoverInTx`), его открытый запрос «пропал» → `withdrawn` (`left_team` / `account_deleted` / `team_archived`; при авто-архиве — `team_abandoned`). Роспуск и архив закрывают **все** открытые передачи (`cancelled`) и запросы (`withdrawn/team_archived`) команды. | §3.13 (передачи, запросы закрываются), Р51 | — |
| R13 | **Пересчёт статуса** (Р49, `domain.PauseReason`). Порядок: капитан `deleted` или `hidden` → `captain_deleted`; живая строка `login` в `identity_read_restrictions` (бан — по правилу identity `captain_rules.sql:5`, не `users.status`: срочный бан истекает раньше, чем чистка сменит статус; ревью плана I5) → `captain_banned`; нет живого допуска в городе команды или живое ограничение `captain` → `captain_permit_revoked`; `away_since IS NOT NULL` → `captain_away`; иначе `active`. Авто-архив `abandoned` (П9): капитан `deleted` **или** бессрочный бан (`login` без `until` в `identity_read_restrictions`) и нет других активных не скрытых членов → `archiveLocked(abandoned, team_abandoned)`. Смена статуса — `version + 1`, `teams.paused {pause_reason}` / `teams.resumed`; смена только причины паузы — тоже `teams.paused`. Пауза ничего не закрывает (Р31: новых обращений нет по R10 плана 1, открытые решаются). **Правка на паузе** (Р44, Р60; ревью плана I9): `captain_away` — `updateTeam` и `renameTeam` разрешены (капитан ведёт команду); прочие паузы — `409 team_not_active`. Последний член ушёл (`leaveTeam`, `removeTeamMember`) с паузы без капитана — пересчёт сразу (авто-архив, не ждать сверки; отказ 3 ревью плана). | §3.11 | — |
| R14 | **Подписчик `teams.captaincy`** (новый, `worker`): `restrictions_changed`, `user_deletion_scheduled`, `user_deletion_cancelled`, `user_deleted` → пересчёт неархивных команд, где пользователь капитан (по `id`); `user_deleted` дополнительно — журнал согласий по командам, где `captain_id` = он, **включая архивные** («Передача плану 2» m8, F3); `captain_permit_granted {application_id}` → передачи `awaiting_permit` этой заявки: **сначала замки всех затронутых команд по возрастанию `id`** (команды передач и команды капитана в городе), затем обработка передач по `created_at` (ревью плана m2): `CaptainCandidacy` — пусто → `completeTransferLocked`, иначе `failed` с первой причиной (`failure_code`); затем пересчёт команд пользователя в этом городе; `captain_permit_revoked` → пересчёт команд пользователя в городе; `captain_application_decided {rejected}` → `rejected`; `captain_application_withdrawn` → `failed/application_withdrawn`. Подписчик `teams.members` плана 1 не трогается (ключ `event_inbox`). Повтор события — без изменений и ошибок. | §3.10 п. 3, §3.11 | — |
| R15 | **`failure_code` передачи** (открытый список в контракте): `application_withdrawn`, `not_member`, `captain_elsewhere_in_city`, `banned` + `restricted`, `no_permit` (допуск отозвали до доставки) — описание схемы `CaptaincyTransfer` дополняется (Task 2). | контракт `schemas.yaml:1306` | §6.1 |
| R16 | **«Пропал»** (§3.12): заявитель — вице; нет вице — любой активный не скрытый член; капитан — `403 forbidden_role`; вице есть, заявитель не вице — `403`. Основание: пауза `captain_banned|captain_deleted|captain_permit_revoked` → `team_paused`; иначе `now >= available_at`, где `available_at` = начало суток UTC после `last_active_on + 60 дней` (разрешение наступает ровно на границе суток, а не в точный момент — иначе перебором узнают время визита, Р59; ревью плана I7) → `captain_inactive`; иначе `409 claim_not_allowed {available_at}` (Global Constraints). Открытый запрос есть — `409 claim_exists`. `captain_visibility` — по R8 (`422 consent_outdated`). Архивная — `404 not_found` (в `x-error-codes` операции нет `team_not_active`; у распущенной команды запросов нет). | §3.12, контракт | — |
| R17 | **Решения модератора** (`teams.captaincy.decide`, U5 как R17 плана 1): порядок — замок команды → право в городе (чужой — `404`) → U5 (`409 self_action`) → запрос `pending` (иначе `409 request_closed`) → действие. Одобрить: открытая передача есть — `409 transfer_exists`; иначе передача `pending` от **текущего** `captain_id` к заявителю, `source = claim`, `claim_id`, выбор о нике из запроса, срок 7 дней; запрос `approved`; события `claim_decided`, `transfer_started`; аудит `teams.claim_approved`. Отклонить — `reject_reason`, аудит `teams.claim_rejected`. Список — `teams.teams.read` в скоупе; **аддитивно `team_id`** в query `listCaptaincyClaims` (карточка команды показывает открытый запрос, спека §7.3 «решение в карточке»). | §3.12, §7.2–§7.3 | §7.2 (параметр) |
| R18 | **`resumeTeam`** — только капитан; снимает `away_since` и пересчитывает; архивная — `409 team_not_active`; флага нет — `200` без записи (идемпотентно); пауза по другой причине остаётся. | §3.11, контракт | — |
| R19 | **Смена города.** `previewCityChange {city_id}`: город невидим — `422 validation.failed` `query.city_id`; `captain_of` — неархивные команды, где игрок капитан, в **текущем** городе; тот же город — пусто, и `changeMyCity` в тот же город ответов не требует (`200` без изменений; ревью плана m4); `vice.available` — `CaptainCandidacy` вице без причин. `changeMyCity`: geo до транзакции (`422` `body.city_id`) → `db.InTx`: замки этих команд по `id` → **набор перечитать под замками** (игрок мог стать капитаном ещё одной команды города между чтением и замками — новая без ответа → `409 city_change_needs_choices`; ревью плана m9) → нет ответа на какую-то — `409 city_change_needs_choices` (списка в теле нет — клиент берёт `previewCityChange`), лишний или повторный `team_id` — `422` `body.captaincy_choices`, `transfer_to_vice` без доступного вице — `409 choice_unavailable` → действия (`transfer_to_vice` — открытые передачи команды `cancelled`, затем `completeTransferLocked(via = city_change)` без согласия; `pause` — `away_since = now`, пересчёт; `stay_remote` — ничего) → `intx.ChangeCityInTx` → ответ — `Me` из identity (`teamshttp` получает источник `GetMe`, R20). Отказ на любом шаге — ничего не записано. | §3.14 | — |
| R20 | **Ответ `changeMyCity` = `Me` identity.** `teamshttp.New(svc teams.Service, me MeSource)`, `type MeSource interface{ GetMe(ctx, oapi.GetMeRequestObject) (oapi.GetMeResponseObject, error) }` — собирается в `internal/httpapi/public` из обработчика identity (тот же `ctx` с учёткой). Teams не собирает `Me` сам. | контракт `changeMyCity → Me` | — |
| R21 | **`identity.ChangeCityInTx` не отзывает заявку «принимает команду»** (Р42): `CityWithdrawApplications` — `AND team_handover IS NULL`. | §10.5 | — |
| R22 | **Очередь заявок с пометкой первыми** (§10.5): `pending` — `ORDER BY (team_handover IS NULL), created_at, id`; курсор — новый набор `identity.captain_queue_pending_v2(handover_first, created_at, id)` (старый курсор — `400 validation.failed` `query.cursor`, как любой чужой). | §10.5 | — |
| R23 | **Сверка `teams.reconcile`** (Р61, R3 плана 1) — суточная периодическая задача `worker` по образцу `players/jobs/reconcile.go`: (1) неархивные команды — пересчёт статуса пачками по `id`, каждая в своей транзакции (ловит пропущенные события и строки капитанов, удалённых между PR 1 и PR 2); (2) открытые заявки, приглашения, передачи с `expires_at <= now` → `expired`, `decided_at = expires_at`, события `join_decided|invitation_decided|transfer_decided {expired}`; (3) журнал согласий удалённых капитанов — `DELETE`; (4) передачи `awaiting_permit`, чья заявка (`identity_read_captain_applications`) уже не `pending`, — доводятся тем же кодом, что подписчик (`approved` → кандидат и завершение, `rejected` → `rejected`, `withdrawn` → `failed/application_withdrawn`): страховка от гонки принятия с решением модератора (ревью плана I8). Каждая команда — своя транзакция, замок команды раньше строк обращений (§3.16, ревью плана m8). Повтор — без изменений. Регистрируется в `workerhost` и в периодике `cmd/admin-api` (страж `TestPeriodicSameInBothBinaries`). | §3.6, §3.11 | — |
| R24 | **Пункты финального ревью плана 1 (F1–F4):** F1 `ArchiveTeam` обнуляет `pause_reason`, `away_since` (CHECK `teams_status_paused`) — Task 4; F2 `RequestToJoin` на паузе с открытым приглашением принимает приглашение (проверка статуса — после поиска встречного обращения, как у `acceptOpen`: `CanDecideOpen`) — Task 4; F3 журнал согласий архивных команд удалённого капитана — R14, Task 6; F4 slug после 50 вариантов — запасной суффикс `-<6 знаков base36 из id>` вместо `500` — Task 4. | «Передача плану 2» плана 1 | — |
| R25 | **Контракт identity заморожен хэшем** (`contracts/test/identity-freeze.test.mjs`): добавление `team_handover` (R2) — новые хэши и запись в журнал передачи нативщику `.superpowers/sdd/2026-11-13-identity-1/native-handoff.md` (Task 2; файл вне репозитория). | правило стража `:5-7` | — |

## Review Focus

Нестандартные условия, которые спека подразумевает, а §12 не называет; тест — в задаче-владельце.

1. **Событие о допуске приходит, когда передача уже не та.** Передачу отменили, команду распустили, принимающий
   вышел или стал капитаном другой команды города, пока модератор решал заявку: `captain_permit_granted` → капитан **не
   меняется**; отменённая и закрытая — без изменений, живая `awaiting_permit` — `failed` с кодом; допуск остаётся
   (Р41). Повтор события — то же. Task 6 (`TestPermitGrantedStaleTransfer`).
2. **Принятие передачи ∥ роспуск ∥ одобрение заявки.** Принимающий принимает в момент, когда капитан распускает
   команду, — одно из двух, ни `500`, ни `40P01`; принятие ∥ модератор одобряет заявку «принимает команду» (identity
   берёт заявку, teams — команду и `users`) — без взаимоблокировки. Task 5 (`TestAcceptVsDisband`,
   `TestAcceptVsApproveApplication`).
3. **Период удаления капитана и отмена.** `user_deletion_scheduled` → `paused/captain_deleted`; отмена → прежний
   статус, включая `captain_away`, если флаг стоял (флаг переживает чужую причину); бан во время периода удаления и его
   снятие — без «залипания». Task 4 (`TestPauseReasonOrder`), Task 6 (`TestRecomputeOnIdentityEvents`).
4. **Смена города — всё или ничего.** Капитан двух команд старого города, ответ на одну — `409
   city_change_needs_choices`, город не сменился, паузы и передачи нет; `transfer_to_vice`, когда вице за это время
   вышел, — `409 choice_unavailable`, ничего не записано. Task 8 (`TestChangeCityAtomic`).
5. **Граница «пропал 60 дней».** Активность 60 дней назад, 60 дней + 1 с, 60 дней + 23 ч — ещё нельзя, `available_at`
   — начало следующих суток UTC (одно и то же для всех трёх: перебором время визита не узнать); в `available_at` —
   можно; капитан на `captain_away` и неактивен — можно (`captain_inactive`); капитан вышел из аккаунта и сессию
   вычистили через 30 дней — отметка дня осталась (`users.last_seen_on`, R1). Task 4 (`TestClaimBasisBounds`),
   Task 3 (`TestLastSeenSurvivesCleanup`).

---

## Порядок и волны

| Волна | Задачи (параллельно — по непересекающимся путям) | Ворота |
| --- | --- | --- |
| 1 | Task 1 (миграции `0033`, `0034`, гранты, владение, `identitydb`) → Task 2 (контракт: аддитивные правки, хэш identity, `./task gen`) — последовательно | `go test` migrations, grants, archtest; `./task gen` без диффа; contracts-тесты; `migrate up → down → up` |
| 2 | Task 3 (identity: intx, очередь, пометка, смена города, активность) ∥ Task 10 (экраны на моках) | `go test ./internal/identity/...`; `pnpm --filter admin test -- src/features/teams src/features/captains` |
| 3 | Task 4 → Task 5 (одним исполнителем: домен, статус, F1–F4; передача) | `go test ./internal/teams/...`; `./task backend:test` |
| 4 | Task 6 → Task 7 (одним исполнителем: подписчики и сверка; «пропал», `resumeTeam`, решения модератора) | `./task backend:test` |
| 5 | Task 8 → Task 9 (одним исполнителем: смена города; ручки, сборки, снятие `pendingTeams2`) | `./task backend:test`, `./task admin:test`, `./task admin:e2e` |
| 6 | Task 11 (документы, сводка нативщику, ручная проверка) → финальное ревью ветки → волна → `./task ci` → PR | — |

Ритм (память `work-cadence`): сессия 1 — волны 1–2; сессия 2 — волна 3; сессия 3 — волна 4; сессия 4 — волны 5–6.

**Общие файлы и владельцы** (остальным — «Не трогай»):
- `backend/migrations/**`, `platform/grants/*`, `archtest/ownership.go`, `backend/migrations/README.md` (разделы `0033`,
  `0034`) — Task 1.
- `contracts/openapi/**`, `contracts/test/**`, `apps/admin/src/api/gen/**`, бандлы, `backend/internal/httpapi/*/oapi/*`
  — Task 2 (единственный `./task gen`).
- `backend/internal/identity/**`, `.claude/rules/backend-identity.md` — Task 3.
- `backend/sqlc.yaml` — не меняется (элементы `identity` и `teams` есть).
- `backend/internal/teams/internal/domain/**` — Task 4 (дальше баги — в отчёт, правит контроллер).
- `backend/internal/teams/{service.go,codes.go,events.go}`, `teams/internal/app/**`, `teams/queries/**` — Task 4 → 5,
  затем Task 6 → 7, затем Task 8 (одна задача в волне — один исполнитель цепочки).
- `backend/internal/teams/subscribers/**`, `backend/internal/teams/jobs/**`, `cmd/internal/workerhost/*`,
  `cmd/admin-api/maintenance*` (периодика) — Task 6.
- `backend/internal/teams/{httpapi,admin}/**`, `backend/internal/httpapi/{public,admin}/*`, `cmd/api/*`,
  `cmd/admin-api/main.go` — Task 9 (список периодики в нём, `main.go:602`, — Task 6 волной раньше; ревью плана m7).
- `.claude/rules/backend-teams.md` — Task 4–9 дописывают раздел «Капитанство (план 2)» по порядку цепочки.
- `apps/admin/src/**`, `apps/admin/messages/*`, `.claude/rules/{admin-teams,admin-identity}.md` — Task 10.
- `docs/**`, `CLAUDE.md`, спека teams — Task 11.

---
## Task 1: Миграции `0033` (identity) и `0034` (teams), гранты, владение, справочник миграций

**Риск:** A (пересоздание таблицы на живой схеме под предохранителем, права ролей, CHECK пар «статус — поля»).

**Цель:** R1, R5–R7, спека §5.1–§5.3 (часть 2), §10.5: колонки пометки и индекс очереди в `captain_applications`,
представление активности, `captaincy_transfers` заново, `team_captaincy_claims`, гранты, строки владения, разделы
`0033`/`0034` в `backend/migrations/README.md`.

**Files:**
- Create: `backend/migrations/0033_identity_handover.sql`, `backend/migrations/0034_teams_captaincy.sql`,
  `backend/migrations/{identity_0033_test.go,teams_0034_test.go}`
- Modify: `backend/internal/platform/grants/{grants.sql,grants_test.go}`, `backend/internal/archtest/ownership.go`,
  `backend/migrations/README.md`, `backend/internal/identity/internal/store/identitydb/*` (только `sqlc generate`:
  новые колонки под `SELECT *` — поведение не меняется; ревью плана I2)

**Шаг 1 (до кода, в отчёт):** `git grep -n "captaincy_transfers" -- backend` — кто читает таблицу кроме `0004`,
`0032`, `grants.sql` (ожидается: никто; `teamsdb` её не знает); CHECK-и `captain_applications` (`0025:468-483`)
разрешают `NULL` полей формы (`proposed_*`, `play_frequency`, `contact_link`, `note`, `phone`) — заявка «принимает
команду» формы не имеет (если нет — в отчёт, решает контроллер); `sqlc` разбирает новый тип `team_transfer_status`.

**`0033_identity_handover.sql`** (Up):
1. `captain_applications`: `+ team_handover uuid`, `+ team_handover_team_id uuid`, `+ handover_created boolean NOT
   NULL DEFAULT false`; CHECK `captain_applications_handover_pair` (`(team_handover IS NULL) = (team_handover_team_id
   IS NULL)`).
2. Индекс очереди: `DROP INDEX captain_applications_queue_idx`; `CREATE INDEX captain_applications_queue_idx ON
   captain_applications (city_id, (team_handover IS NULL), created_at, id) WHERE status = 'pending'` (R22).
3. `users`: `+ last_seen_on date`; заполнение существующих — `greatest(last_login_at, max(sessions.last_seen_at))::date`
   (стенд: учётки есть, сессии ещё не вычищены).
4. `CREATE VIEW identity_read_last_active AS SELECT id AS user_id, coalesce(last_seen_on, last_login_at::date,
   created_at::date) AS last_active_on FROM users WHERE status <> 'deleted'` (R1).
5. `CREATE VIEW identity_read_captain_applications AS SELECT id, user_id, city_id, status FROM captain_applications`
   (R1, R23).
Down: `DROP VIEW` (оба), прежний индекс, `DROP CONSTRAINT`, `DROP COLUMN` (без предохранителя: колонки новые, пометки
теряются — откат только до выпуска).

**`0034_teams_captaincy.sql`** (Up):
0. Предохранитель: `captaincy_transfers` пуста, иначе `RAISE EXCEPTION '0034: в captaincy_transfers есть строки —
   пересоздание рассчитано на пустую (план teams-2, R6)'`.
1. `CREATE TYPE team_transfer_status AS ENUM ('pending','accepted','declined','cancelled','expired',
   'awaiting_permit','failed','rejected')`.
2. `team_captaincy_claims` (R7): `id uuid PK`, `team_id` `RESTRICT`, `claimant_id` → `users` `RESTRICT`, `basis text`
   (CHECK `captain_inactive, team_paused`), `reason_code text` (CHECK `captain_unreachable, team_stalled, other`),
   `status text` (CHECK `pending, approved, rejected, withdrawn`), `reject_reason text` (CHECK
   `captain_active, not_eligible, insufficient_info, other`; `(status = 'rejected') = (reject_reason IS NOT NULL)`),
   `close_reason text` (CHECK `captain_changed, left_team, team_archived, team_abandoned, account_deleted`; только при
   `withdrawn`),
   `consent_visible boolean`, `consent_version text`, `consent_locale text` (CHECK «все три вместе»; версия 1–64,
   локаль `^[a-z]{2}$`), `decided_by_staff_id uuid` (без FK — как `captain_applications.reviewed_by_staff_id`),
   `decided_by_label text` (1–120), `decided_at`, `created_at`; CHECK `(status = 'pending') = (decided_at IS NULL)`,
   `(decided_by_staff_id IS NOT NULL) = (status IN ('approved','rejected'))`; индексы: уникальный открытый `(team_id)
   WHERE status = 'pending'`, очередь `(created_at, id) WHERE status = 'pending'`, `(claimant_id) WHERE status =
   'pending'`.
3. `DROP TABLE captaincy_transfers`; `CREATE TABLE captaincy_transfers` по R6 (FK `team_id`, `from_user_id`,
   `to_user_id` → `RESTRICT`; `claim_id` → `team_captaincy_claims` `RESTRICT`; CHECK: `source` (`captain`, `claim`) и
   `(source = 'claim') = (claim_id IS NOT NULL)`; `from_user_id <> to_user_id`; `(status = 'pending') = (expires_at IS
   NOT NULL)`; `status = 'awaiting_permit'` → `application_id IS NOT NULL`; `(status = 'failed') = (failure_code IS NOT
   NULL)`; `(status IN ('pending','awaiting_permit')) = (decided_at IS NULL)`; выбор о нике — три поля вместе); индексы
   R6.
4. CHECK `team_join_requests_close_reason` (`0032:194-196`) — пересоздать с `team_abandoned` (авто-архив закрывает
   обращения этим кодом через общий `archiveLocked`; ревью плана I4).
Down: предохранитель (обе таблицы пусты; закрытых `team_abandoned` нет) → `DROP` новых, тип, прежний CHECK, прежняя
`captaincy_transfers` по `0004` (с каскадами и умолчаниями, как была).

**Гранты (R5):** ветки `WHEN` до `ELSE` для `team_captaincy_claims`, переписать ветку `captaincy_transfers`; колоночные —
расширить блок `worker` на `teams` (`grants.sql:206-209`) до списка R5, добавить `worker` на `team_invite_links`
(`SELECT (team_id, revoked_at, expires_at)`, `UPDATE (revoked_at)`), `worker` `INSERT` на `team_captain_consents`;
комментарий «план teams-2, R5».

**Владение:** `team_captaincy_claims` — `table("teams")`; `identity_read_last_active`, `identity_read_captain_applications` — `{View, "identity", true}`;
тип `team_transfer_status` — `teams`.

**Tests:**
- `TestIdentityHandoverColumns` (`identity_0033_test.go`): пометка без команды и команда без пометки — 23514
  `captain_applications_handover_pair`; индекс очереди — по `pg_indexes` с выражением `(team_handover IS NULL)`.
- `TestIdentityLastActiveView`: `last_seen_on` есть — он; нет, есть вход — день входа; ничего — день `created_at`;
  удалённой учётки нет; заполнение при миграции — по наибольшему из входа и сессий.
- `TestIdentityCaptainApplicationsView`: колонки `id, user_id, city_id, status` — и только они (ни формы, ни телефона).
- `TestJoinRequestCloseAbandoned`: заявка `cancelled/team_abandoned` — проходит после `0034`; `team_foo` — 23514.
- `TestTeamsCaptaincyMigrationGuard`: `DownTo(33)`, строка `captaincy_transfers` по схеме `0004`, `UpTo(34)` — ошибка с
  текстом предохранителя, версия осталась 33.
- `TestTeamsCaptaincyChecks`: по строке на каждый CHECK (имя ограничения в ошибке): `pending` без `expires_at`;
  `awaiting_permit` без `application_id`; `failed` без `failure_code`; `source = claim` без `claim_id`; себе;
  открытая с `decided_at`; выбор о нике неполный; запрос `rejected` без `reject_reason`; `close_reason` при `pending`.
- `TestTeamsCaptaincyUniqueness`: две открытые передачи команды (`pending` + `awaiting_permit`) — 23505; после
  `cancelled` — проходит; два открытых запроса команды — 23505.
- `TestTeamsCaptaincyDown`: Up → Down на пустой — `captaincy_transfers` по `0004` (колонки, тип `application_status`,
  индекс `captaincy_transfers_open_key`); Up снова — зелёный.
- `TestTeamsGrants` (дополнить, роли прода): `worker` `UPDATE teams SET status, pause_reason, captain_id` — проходит,
  `UPDATE name` — `42501`; `worker` `UPDATE team_invite_links SET revoked_at` — проходит, `SELECT code_enc` — `42501`;
  `worker` `INSERT team_captain_consents` — проходит; `admin` `INSERT captaincy_transfers` — проходит, `DELETE` — `42501`;
  `api` `UPDATE team_captaincy_claims` — проходит, `DELETE` — `42501`.
- archtest: `TestEverySchemaObjectHasOwner`, `TestModuleQueriesRespectOwnership` — зелёные.

**Подсадка:** убрать предохранитель `0034` → `TestTeamsCaptaincyMigrationGuard` красный; убрать `status` из колоночного
`UPDATE` `worker` → `TestTeamsGrants` красный; убрать `created_at::date` из `coalesce` → `TestIdentityLastActiveView`
(«ничего») красный.

**Done when:** `go test -p 2 ./migrations/... ./internal/platform/grants/... ./internal/archtest/...` зелёный; `migrate
up → down → up` на `wf_dev`; `sqlc generate` выполнен, дифф — только `identitydb` (новые поля структур), повторно — без
диффа; `go build ./...`.

**Ловушки:** `application_status` не удалять (identity); локальная dev-база `wf` после Task 1 накатывается вперёд, не
пересоздаётся; гранты на тип не нужны.

**Не трогай:** Go-код `identity`, `teams`; `contracts/**` (Task 2).

**Коммит:** «teams 2: миграции 0033 и 0034 — пометка заявки, активность, передачи, запросы капитанства, гранты».

---
## Task 2: Контракт — пометка заявки в identity, фильтр запросов по команде, коды неудачи передачи, снятие пометки «не построено»

**Риск:** B (замороженный срез identity, нативщик строит по контракту).

**Цель:** R2, R15, R17, R25: аддитивные правки контракта и единственный `./task gen` плана.

**Files:**
- Modify: `contracts/openapi/public/identity/schemas.yaml` (`CaptainApplication` + `team_handover`, новая схема
  `CaptainTeamHandover {transfer_id: uuid, team_id: uuid}`), `contracts/openapi/admin/identity/schemas.yaml`
  (`IdentityCaptainApplication` + `team_handover` → `IdentityCaptainTeamHandover` того же вида; карточка
  `IdentityCaptainApplicationCard` получает поле через свою композицию — сверить), `contracts/openapi/admin/teams/paths.yaml`
  (`listCaptaincyClaims` + query `team_id: uuid`, необязательный), `contracts/openapi/public/teams/{paths,schemas}.yaml`
  (описание `CaptaincyTransfer.failure_code` + `restricted`, `no_permit`; описание `changeMyCity` — `422
  validation.failed` по `body.captaincy_choices` (лишний или повторный `team_id`, R19) и «`409
  city_change_needs_choices` — без списка, перечитать `previewCityChange`»; у 10 операций части 2 и 3 admin убрать
  префикс «Ещё не построено (план teams-2): 501 http.not_implemented.»), бандлы `contracts/openapi/{public,admin}.yaml`,
  `backend/internal/httpapi/{public,admin}/oapi/*`, `apps/admin/src/api/gen/**`, `apps/web/src/api/gen/**` (если
  генерируется), `contracts/test/{teams,identity,identity-freeze}.test.mjs`
- Вне репозитория: запись в `.superpowers/sdd/2026-11-13-identity-1/native-handoff.md` (дата, поле `team_handover` в
  `CaptainApplication` и `IdentityCaptainApplication`, смысл — R2)

**Поля:**
- `team_handover` — `required`, `nullable` (`oneOf`/`allOf` с `null` — как соседние nullable-ссылки файла); описание:
  «заявка подана при принятии передачи капитанства команды (teams); название команды — `getTeam`; `null` — обычная
  заявка». Пример — в `examples` операций `listMyCaptainApplications`, `listCaptainApplications`, `getCaptainApplication`.
- `listCaptaincyClaims.team_id` — «только запросы этой команды (карточка команды)»; пример запроса.

**Tests (`contracts/test`):**
- `teams.test.mjs`: таблица `PUBLIC` — у 10 операций части 2 `part` снимается (все 43 — «построены»; тест «ровно 33
  части 1 и 10 части 2» → «ровно 43, ни одна не начинается с `PART2`»); `ADMIN` — 8 операций без пометки;
  `listCaptaincyClaims` — параметр `team_id` (uuid, не обязателен); описание `failure_code` называет все 6 кодов (R15).
- `identity.test.mjs`: `CaptainApplication.team_handover` и `IdentityCaptainApplication.team_handover` — обязательные
  nullable, схема `{transfer_id, team_id}` с `additionalProperties: false`.
- `identity-freeze.test.mjs`: новые `PUBLIC_IDENTITY_SHA256`, `ADMIN_IDENTITY_SHA256` (R25); комментарий — дата и
  «план teams-2, R2».
- `pnpm --filter @wf/contracts test` зелёный; `./task gen` повторно — без диффа.

**Подсадка:** вернуть префикс `PART2` одной операции → `teams.test.mjs` красный; убрать `team_handover` из `required` →
`identity.test.mjs` красный.

**Done when:** `pnpm --filter @wf/contracts test`; `./task gen` без диффа повторно; `go build ./...` в `backend/`
(сгенерированный strict-интерфейс: у admin `ListCaptaincyClaimsParams.TeamId` — заглушки 501 компилируются);
`pnpm --filter admin typecheck`.

**Ловушки:** `go test` бэкенда после правки контракта может покраснеть в стражах `nostub` (описание без `PART2`, а
хендлеры ещё 501) — тексты описаний стражи бэкенда не читают; если читают — в отчёт, правит Task 9 (список
`pendingTeams2` живёт до Task 9). Схема `Problem` не трогается (заморожена; коды `handover_ineligible`,
`claim_not_allowed` описаны в операциях).

**Не трогай:** `backend/**` кроме сгенерированного `oapi`; `apps/admin/src/**` кроме `api/gen` и одной правки — `team_handover:
null` в фабрике `captainApplication()` и литералах заявок `src/test/identity.ts` (и `src/shots/fixtures.ts`, если там
литералы): без неё `admin typecheck` красный (ревью плана I3); пометку с id добавляет Task 10.

**Коммит:** «teams 2: контракт — пометка заявки «принимает команду», фильтр запросов по команде, коды неудачи передачи».

---
## Task 3: identity — заявка «принимает команду», снятие пометки, очередь, смена города без отзыва, представление пометки

**Риск:** A (чужой модуль под транзакцией teams, порядок замков `users` → `captain_applications`, очередь модератора).

**Цель:** спека §10.5, Р42, Р51, R2–R4, R21, R22: `identity/intx.SubmitHandoverApplicationInTx`,
`intx.ClearHandoverInTx`, пометка в ответах public и admin, очередь с пометкой первыми, `ChangeCityInTx` не отзывает
заявку с пометкой.

**Files:**
- Modify: `backend/internal/identity/intx/{intx.go,intx_test.go}`, `backend/internal/identity/internal/app/{captaincy.go,
  captain_admin.go,city.go,app.go,refresh.go,sessions.go}` + тесты, `backend/internal/identity/queries/{captaincy.sql,captain_admin.sql,city.sql,
  refresh.sql,users.sql}` (`last_seen_on` — ревью плана r1-m4),
  `identitydb` (gen), `backend/internal/identity/httpapi/*` и `backend/internal/identity/admin/*` (отображение поля
  `team_handover` — где собираются `CaptainApplication` и `IdentityCaptainApplication`), `.claude/rules/backend-identity.md`
  (раздел «Заявка «принимает команду» (teams 2)»)
- Create: `backend/internal/identity/intx/handover.go`, `backend/internal/identity/internal/app/handover.go` + тесты

**Interfaces (Produces):**
```go
package intx
type Deps struct { Pool *pgxpool.Pool; Clock clock.Clock; Geo geo.Service; River *river.Client[pgx.Tx]; Log *slog.Logger
    CaptainChecks []identity.CaptainCheck } // новое поле; New проверяет ValidateCaptainChecks
type HandoverIneligibleError struct { Reasons []string; AvailableAt *time.Time } // Reasons — CaptainIneligibility по ReasonOrder
func (e *HandoverIneligibleError) Error() string
var ErrAlreadyPermitted error // допуск в городе уже есть (гонка): вызывающий завершает передачу сам
// SubmitHandoverApplicationInTx — заявка в капитаны в городе cityID (город команды, Р42) с пометкой передачи; возвращает
// id новой или помеченной открытой заявки (R4). Замки: users, затем captain_applications. Ошибки: *HandoverIneligibleError,
// ErrAlreadyPermitted, ErrUserDeleted (период удаления или удалён), ErrCityNotFound, ErrTxMismatch.
func (t *Tx) SubmitHandoverApplicationInTx(ctx context.Context, tx pgx.Tx, userID, cityID, transferID, teamID uuid.UUID) (uuid.UUID, error)
// ClearHandoverInTx — снять пометку transferID с заявки applicationID, если она pending и помечена именно им (R3); иначе
// ничего. Без зависимостей: зовут api, admin-api и воркер.
func ClearHandoverInTx(ctx context.Context, tx pgx.Tx, applicationID, transferID uuid.UUID, now time.Time) error
```

**Поведение `SubmitHandoverApplicationInTx`:** `sameTx` → `lockUser` (период удаления, удалён — `ErrUserDeleted`) →
**открытая заявка игрока в `cityID` `FOR UPDATE`** (до правила: если модератор как раз решает её, ждём его коммита и
правило видит уже выданный допуск или отказ — ревью плана I8; порядок `users` → заявка сохраняется) →
`evaluateCaptaincy(cityID)` с портами `CaptainChecks` → `Permitted` — `ErrAlreadyPermitted`; причины (кроме «заявка уже
есть») или пауза 7 дней — `*HandoverIneligibleError{Reasons, AvailableAt}` → открытая заявка в `cityID` есть — пометка
на ней (R4, `version + 1`, без события) → иначе `InsertCaptainApplication` с пометкой, `handover_created = true` и пустой формой, событие
`captain_application_submitted`, аудит `ActionCaptainApplicationSubmitted` (автор — игрок). Отказ не оставляет записей
(SAVEPOINT, как `SetRestrictionsInTx`).

**Прочее:** `CityWithdrawApplications` — `AND team_handover IS NULL` (R21); очередь `pending` — R22 (новый набор
курсора, страж курсоров identity — новое имя; признак пометки в ключе — `KindInt64` 0/1: булева вида у `page.Keyset` нет,
`keyset.go:22-25`); `users.last_seen_on` — `= (@now AT TIME ZONE 'UTC')::date` (часы приложения `clock`, не `current_date` базы — тесты с подменёнными часами и пояс базы; ревью плана r1-m1) при входе (`TouchUserLogin`) и при обновлении токена
(`RefreshTouchSession` или соседний запрос в той же транзакции; `WHERE last_seen_on IS DISTINCT FROM` ту же дату — одна
запись в сутки; R1, ревью плана I6); `ClearHandoverInTx` для `handover_created` — отзыв (R3); `team_handover {transfer_id, team_id}` в `CaptainApplication` и
`IdentityCaptainApplication` (R2; карточка — то же поле); одобрение и отказ заявки — без изменений (условия — по
`r.CityID`, т. е. городу команды); отзыв игроком и запросом удаления — как есть (teams узнаёт событием).

**Tests:**
- `TestSubmitHandoverNew` (роль `api`, `db.InTx` с `ctx`): заявка в городе B у игрока из города A — `pending`, пометка,
  `city_id = B`, событие `submitted`; ответ `listMyCaptainApplications` — `team_handover` с обоими id.
- `TestSubmitHandoverMarksOpen` (R4): открытая заявка в городе B есть — та же заявка помечена, новой нет, версия + 1;
  вторая передача на ту же заявку — пометка новая.
- `TestSubmitHandoverIneligible`: 15 лет при `min_signup_age` 16 → `Reasons = [too_young]`; отклонён 3 дня назад —
  `AvailableAt` = отклонение + 7 дней; ограничение `captain` → `[restricted]`; профиль не заполнен (порт) →
  `[profile_incomplete]`; ни одной записи в `captain_applications` и `outbox`.
- `TestSubmitHandoverPermitted`: допуск в B уже есть → `ErrAlreadyPermitted`.
- `TestSubmitHandoverTxMismatch`: tx не из `ctx` → `ErrTxMismatch`.
- `TestClearHandover`: помеченная этой передачей — пометка снята; помеченная другой — без изменений; `approved` — без
  изменений; созданная передачей (`handover_created`) — `withdrawn`, событие `captain_application_withdrawn`, письма
  нет; под ролями `api`, `admin`, `worker` — без `42501`.
- `TestSubmitHandoverVsApprove` (ревью плана I8; барьер `hooks` между замком заявки модератором и его коммитом):
  одобрение открытой заявки игрока посередине → `ErrAlreadyPermitted`; отклонение посередине →
  `*HandoverIneligibleError{AvailableAt}` (пауза 7 дней); без `40P01` и без пометки на решённой заявке.
- `TestLastSeenSurvivesCleanup` (R1, Review Focus 5): обновление токена → `last_seen_on` сегодня; второе за сутки —
  без записи; выход, сдвиг часов на 31 день, чистка сессий — `identity_read_last_active` отдаёт день последнего
  обновления, а не день входа.
- `TestChangeCityKeepsHandover` (R21): открытые заявки города A (обычная) и B (с пометкой); смена города на C — обычная
  `withdrawn` с письмом, помеченная — `pending`.
- `TestCaptainQueueHandoverFirst` (R22): три заявки города, пометка у самой поздней — она первая; страница 1 → курсор →
  страница 2 без пропусков и повторов; старый курсор — `400`.
- `TestApproveHandoverPublishesApplication`: одобрение помеченной — `captain_permit_granted` с `application_id` (для
  подписчика teams).

**Подсадка:** без `AND team_handover IS NULL` → `TestChangeCityKeepsHandover` красный; `ClearHandoverInTx` без условия
`team_handover = transferID` → `TestClearHandover` красный; очередь без выражения пометки → `TestCaptainQueueHandoverFirst`
красный.

**Done when:** `go test -p 2 ./internal/identity/... ./internal/archtest/...` зелёный; `go vet ./internal/identity/...`;
`git grep -n "intx.New(" -- backend` — все сборки передают `CaptainChecks` (сейчас ни одна прод-сборка `intx` не
собирает — Task 9 добавит в `cmd/api`; тестовые — дополнить).

**Ловушки:** `evaluateCaptaincy` с портами зовётся под транзакцией teams — порт `teams.city_captaincy` читает
`teams` той же транзакции (принимающий не капитан этой команды — порт ok); `api` пишет `captain_applications` (гранты
есть); письмо «заявка отозвана при смене города» — только обычным.

**Не трогай:** `backend/internal/teams/**`, `cmd/**`, `contracts/**`.

**Коммит:** «identity: заявка «принимает команду» — intx, пометка, очередь, смена города без отзыва».

---
## Task 4: Домен капитанства, пересчёт статуса с авто-архивом, исправления F1, F2, F4

**Риск:** A (статус команды решает, кто может вступать и вести команду; авто-архив необратим).

**Цель:** R13, R16 (основание запроса), Р49, Р53, П9, R24 (F1, F2, F4): чистые функции домена, `recomputeLocked`,
события `teams.paused|resumed`, `abandoned` через общий `archiveLocked`.

**Files:**
- Create: `backend/internal/teams/internal/domain/{captaincy.go,captaincy_test.go}`,
  `backend/internal/teams/internal/app/{status.go,status_test.go}`, `teams/queries/captaincy.sql`
- Modify: `teams/internal/domain/join.go` (константы причин паузы), `teams/internal/app/{events.go,disband.go,request.go,
  slug.go,update.go,rename.go,members.go}` + тесты (правка на паузе, пересчёт после ухода — ревью плана r1-m4), `teams/queries/teams.sql` (`TeamState` + `pause_reason`, `away_since`; `ArchiveTeam` —
  F1), `teamsdb` (gen), `backend/internal/teams/events.go` (переэкспорт), `.claude/rules/backend-teams.md` (раздел
  «Капитанство (план 2)»: статус, кандидат, авто-архив)

**Interfaces (Produces):**
```go
package domain
const (PauseCaptainDeleted = "captain_deleted"; PauseCaptainBanned = "captain_banned"
    PauseCaptainPermitRevoked = "captain_permit_revoked"; PauseCaptainAway = "captain_away")
const (TransferTTL = 7 * 24 * time.Hour; InactiveAfter = 60 * 24 * time.Hour)
type CaptainFacts struct { Deleted, Hidden, Banned, BannedForever, PermitLive, CaptainRestricted, Away bool }
func PauseReason(f CaptainFacts) string            // "" — активна; порядок R13
func Abandoned(f CaptainFacts, othersActive int) bool // (Deleted || BannedForever) && othersActive == 0
type CandidateFacts struct { ActiveMember, Hidden, Banned, CaptainRestricted, PermitLive, CaptainElsewhere bool }
// CaptainCandidacy — причины в порядке not_member (не активный член или скрыт — в составе не считается; ревью плана m3),
// banned, restricted, captain_elsewhere_in_city, no_permit; пусто — может.
func CaptainCandidacy(f CandidateFacts) []string
const (CandidacyNotMember = "not_member"; CandidacyBanned = "banned"; CandidacyRestricted = "restricted"
    CandidacyCaptainElsewhere = "captain_elsewhere_in_city"; CandidacyNoPermit = "no_permit")
// ClaimBasis — основание запроса «пропал» (R16); нельзя — "" и момент, с которого можно (начало суток UTC после
// lastActiveOn + 60 дней); можно ровно с этого момента (ревью плана I7).
func ClaimBasis(pauseReason string, lastActiveOn, now time.Time) (basis string, availableAt time.Time)
const (ClaimBasisTeamPaused = "team_paused"; ClaimBasisCaptainInactive = "captain_inactive")

package app
// Функции пакета, не методы *App (как archiveLocked): их зовут воркер и сверка, у которых App нет — app.New требует
// кольцо кодов и geo (ревью плана I1).
// recomputeLocked — под замком команды: факты капитана → статус и причина; abandoned — архив. Возвращает итоговый статус.
func recomputeLocked(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow, now time.Time) (string, error)
// candidacy — факты кандидата в команде st (Р53), одна функция для передачи, подписчика, смены города, превью.
func candidacy(ctx context.Context, q *teamsdb.Queries, st teamsdb.TeamStateRow, userID uuid.UUID) ([]string, error)
// события
const (EventPaused = "teams.paused"; EventResumed = "teams.resumed")
type PausedPayload struct { TeamID, CityID uuid.UUID; PauseReason string }
type ResumedPayload struct { TeamID, CityID uuid.UUID }
const LeaveTeamAbandoned = "team_abandoned"; const ArchiveAbandoned = "abandoned"
```

**Поведение:**
- `captaincy.sql`: `CaptainFacts(team_id)` — один запрос по `identity_read_users` (`deleted`, `hidden`),
  `identity_read_captain_permits` (город команды), `identity_read_restrictions` (`captain`; `Banned` — живая строка
  `login`, `BannedForever` — она же без `until`; не `users.status` — R13, ревью плана I5), `teams.away_since` и число активных не скрытых членов, кроме капитана; `CandidateFacts(team_id, user_id)` —
  членство, скрыт, бан (то же правило, что `CaptainFacts.Banned`: живая строка `login`; ревью плана r1-m6), ограничение
  `captain`, допуск в городе команды, капитан другой неархивной команды города
  (**включая** приостановленную — Р53, в отличие от порта Р50); `SetTeamStatus(id, status, pause_reason, now)`.
- `recomputeLocked`: `Abandoned` → `archiveLocked(abandoned, team_abandoned)`; иначе причина изменилась — `UPDATE`,
  `version + 1`, событие (R13); не изменилась — ничего.
- Правка на паузе `captain_away` (R13, ревью плана I9): `Update` (`update.go:104`) и `Rename` (`rename.go:50`) —
  разрешены при `active` или `paused/captain_away`; прочие паузы — `409 team_not_active` (Р60).
- `Leave`, `RemoveMember`: команда на паузе `captain_deleted`/`captain_banned` — после ухода `recomputeLocked`
  (последний член ушёл — авто-архив сразу; R13, отказ 3 ревью плана).
- F1: `ArchiveTeam` ставит `pause_reason = NULL`, `away_since = NULL`.
- F2: `RequestToJoin` — сперва встречное открытое приглашение пары (как `acceptOpen`, правило `CanDecideOpen`), затем
  `CanCreateRequest` для новой заявки.
- F4: `claimSlug` — после `slugAttempts` вариантов запасной `<база>-<6 знаков base36 из id>` (тот же помощник, что
  пустой транслит, R8 плана 1), затем ошибка — только если занят и он.

**Tests:**
- `TestPauseReasonOrder` (домен, таблица): удалён + бан → `captain_deleted`; скрыт → `captain_deleted`; бан без
  допуска → `captain_banned`; без допуска + `Away` → `captain_permit_revoked`; ограничение `captain` при допуске →
  `captain_permit_revoked`; только `Away` → `captain_away`; ничего → `""`.
- `TestAbandoned`: удалён и 0 других → да; удалён и 1 другой → нет; бессрочный бан и 0 → да; бан со сроком и 0 → нет;
  скрыт (период удаления) и 0 → нет (отмена вернёт капитана).
- `TestCaptainCandidacy`: каждая причина по отдельности и порядок нескольких; приостановленная команда
  `captain_permit_revoked` того же города — `captain_elsewhere_in_city` (Р53).
- `TestClaimBasisBounds` (Review Focus 5): пауза `captain_banned` → `team_paused` при любой активности; `captain_away` +
  активность 61 день назад → `captain_inactive`; `now` = `lastActiveOn + 60 дн`, `+ 1 с`, `+ 23 ч 59 мин` → нельзя, один и
  тот же `availableAt` = начало следующих суток UTC; `now = availableAt` → `captain_inactive`; свойство на 1000 случайных
  `now`: разрешено ⇔ `now >= availableAt`, и `availableAt` не зависит от времени внутри дня.
- `TestRecomputeLocked` (`dbtest`, роль `worker`): каждый переход посевом фактов → статус, причина, версия + 1, одно
  событие; повтор — без события; удалённый капитан один — `archived/abandoned`, ссылка отозвана, обращения закрыты,
  `member_left {team_abandoned}`; **у одиночной команды открытые приглашение и заявка** — закрыты
  `cancelled/team_abandoned` без 23514 (ревью плана I4); флаг `away_since` переживает бан и возвращается после его
  снятия (Review Focus 3); срочный бан истёк (строка `login` с `until` в прошлом, `users.status` ещё `banned`) —
  не `captain_banned` (ревью плана I5).
- `TestUpdatePausedAway` (ревью плана I9): `captain_away` — правка и переименование капитаном `200`; `captain_banned` —
  вице правит → `409 team_not_active`.
- `TestLastMemberLeavesPaused` (отказ 3): пауза `captain_deleted`, единственный член выходит → `archived/abandoned`
  в той же транзакции.
- `TestArchivePausedTeam` (F1): роспуск команды на паузе `captain_away` и архив модератором команды на паузе —
  `archived`, без 23514.
- `TestRequestToJoinPausedWithInvitation` (F2): пауза, открытое приглашение игроку → заявка принимает приглашение
  (`200 member`); без приглашения — `409 team_not_active`.
- `TestSlugFallback` (F4): 50 занятых вариантов → запасной суффикс, команда создана.

**Подсадка:** поменять местами бан и удаление в `PauseReason` → `TestPauseReasonOrder` красный; считать скрытого
капитана как удалённого в `Abandoned` → `TestAbandoned` красный; убрать `pause_reason = NULL` из `ArchiveTeam` →
`TestArchivePausedTeam` красный.

**Done when:** `go test -p 2 ./internal/teams/...` зелёный; `sqlc generate` без диффа повторно.

**Ловушки:** `recomputeLocked` пишет `teams` колонками R5 (подписчик — `worker`); `archiveLocked` под `worker` гасит
ссылку колоночным `UPDATE (revoked_at)` — запрос не должен выбирать `code_enc`; передачи и запросы `archiveLocked`
закрывает Task 5 (здесь — только F1).

**Не трогай:** `teams/httpapi/**`, `teams/admin/**`, `teams/subscribers/**`, `cmd/**`, `identity/**`.

**Коммит:** «teams 2: домен капитанства, пересчёт статуса и авто-архив, архив на паузе, заявка на паузе, запасной slug».

---
## Task 5: Передача капитанства — начать, отменить, принять, отклонить, завершение, закрытие при уходе и архиве

**Риск:** A (смена капитана, чужой модуль в транзакции, три пути завершения). **После Task 4 тем же исполнителем.**

**Цель:** спека §3.10, Р33, Р34, Р42, Р43, Р51–Р54, R8–R12: сценарии передачи, `getTeamCaptaincy`,
`completeTransferLocked`, закрытие передач и запросов уходом принимающего, роспуском и архивом.

**Files:**
- Create: `backend/internal/teams/internal/app/{transfer.go,transfer_test.go,complete.go,complete_test.go,
  transfer_locks_test.go}`, `teams/queries/transfers.sql`
- Modify: `backend/migrations/{0034_teams_captaincy.sql,teams_0034_test.go}` (индекс `captaincy_transfers_application_idx` — `UNIQUE`, R6; правка неслитой миграции на месте, локальная база `wf` — `migrate down` до 33 и `up`), `teams/internal/app/{app.go,events.go,disband.go,members.go,account.go,admin_decide.go}` + тесты,
  `backend/internal/teams/{service.go,events.go}`, `teamsdb` (gen), `teamstest/seed.go` (`SeedTransfer`, `SeedClaim`),
  `.claude/rules/backend-teams.md` (раздел «Капитанство»: передача, одна точка смены капитана, закрытие при уходе)

**Interfaces (Produces):**
```go
package teams // корень: псевдонимы app, как в плане 1
type Transfer struct { ID, TeamID, FromUserID, ToUserID uuid.UUID; Status string; FailureCode *string
    ExpiresAt *time.Time; CreatedAt time.Time; DecidedAt *time.Time }
type Claim struct { ID, TeamID uuid.UUID; Basis, ReasonCode, Status string; CreatedAt time.Time; DecidedAt *time.Time }
type Captaincy struct { Transfer *Transfer; Claim *Claim } // сценарии запроса — Task 7
// Service + :
StartTransfer(ctx context.Context, actorID, teamID, toUserID uuid.UUID) (Transfer, error)
CancelTransfer(ctx context.Context, actorID, transferID uuid.UUID) (Transfer, error)
AcceptTransfer(ctx context.Context, userID, transferID uuid.UUID, vis *VisibilityInput, locale string) (Transfer, error)
DeclineTransfer(ctx context.Context, userID, transferID uuid.UUID) (Transfer, error)
Captaincy(ctx context.Context, viewerID, teamID uuid.UUID) (Captaincy, error)
// Deps + : Identity *intx.Tx (обязателен; nil — отказ сборки New)
var (ErrTransferExists, ErrTransferClosed error) // 409 teams.transfer_exists / transfer_closed
type HandoverIneligibleError struct { Reasons []string; AvailableAt *time.Time } // 409 teams.handover_ineligible

package app
// функция пакета (ревью плана I1), как recomputeLocked; 23505 teams_one_per_captain_per_city → errCaptainElsewhere (R10)
func completeTransferLocked(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
    tr teamsdb.CaptaincyTransfer, now time.Time, via string) error // via: "transfer" | "city_change"
// closeCaptaincyFor — R12: открытые передачи к userID → cancelled (+ ClearHandoverInTx), его открытый запрос → withdrawn.
func closeCaptaincyFor(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, teamID, userID uuid.UUID, now time.Time, closeReason string) error
const (EventCaptainChanged = "teams.captain_changed"; EventTransferStarted = "teams.transfer_started"
    EventTransferDecided = "teams.transfer_decided"; EventClaimDecided = "teams.claim_decided")
type ClaimDecidedPayload struct { TeamID, CityID, ClaimID uuid.UUID; Status string; CloseReason *string }
type CaptainChangedPayload struct { TeamID, CityID, From, To uuid.UUID; Via string }
type TransferStartedPayload struct { TeamID, CityID, TransferID, From, To uuid.UUID; Source string }
type TransferDecidedPayload struct { TeamID, CityID, TransferID uuid.UUID; Status string; FailureCode *string }
```

**Поведение:**
- Чтение передачи по id — до замков (найти команду), затем `lockState` и перечитать передачу `FOR UPDATE` (правило
  замков плана 1). Ленивое истечение `pending` (`expires_at <= now`) — читается `expired`; принятие и отклонение
  просроченной — `409 transfer_closed`.
- `StartTransfer` — R9; `expires_at = now + TransferTTL`; событие `transfer_started {source: captain}`.
- `AcceptTransfer` — R10, R8 (проверка выбора о нике — `checkVisibility` плана 1 с полями `body.captain_visibility`):
  `ErrAlreadyPermitted` из identity — снова `candidacy` и завершение в той же транзакции; `*intx.HandoverIneligibleError`
  → `HandoverIneligibleError` (`reasons`, `available_at`).
- `DeclineTransfer` → `declined`; `CancelTransfer` → `cancelled` (`awaiting_permit` — `intx.ClearHandoverInTx`).
- `completeTransferLocked` — R11, затем `recomputeLocked` (Task 4); передача `accepted`, `decided_at`.
- `Captaincy` — только **открытые** передача и запрос (контракт: «открытая передача и запрос»); видят активные не скрытые члены; посторонний вошедший — `403 forbidden_role`; невидимая
  команда — `404`.
- R12: `Leave`, `RemoveMember`, `AccountDeleted` (подписчик плана 1) зовут `closeCaptaincyFor`; `archiveLocked` —
  все открытые передачи `cancelled` (+ снятие пометки) и запросы `withdrawn/team_archived`, события
  `transfer_decided`, `claim_decided` (имя — Task 7; здесь константа заводится).

**Tests:**
- `TestTransferStart`: капитан → `201`, срок 7 дней; вице → `403 forbidden_role`; к себе → `422 conflict`; к
  не члену и к скрытому → `404`; вторая открытая → `409 transfer_exists`; архивная → `409 team_not_active`; пауза
  `captain_away` → проходит.
- `TestTransferAcceptWithPermit`: допуск в городе команды → `accepted`, `captain_id` = принимающий, прежний — член,
  был вице новый капитан — вице `NULL`, событие `captain_changed {via: transfer}` и `vice_changed`; строка журнала
  согласий `source = transfer` с выбором; пауза `captain_away` прежнего снята.
- `TestTransferAcceptWithoutPermit`: допуска нет → `awaiting_permit`, `application_id` = заявка identity в **городе
  команды** (принимающий живёт в другом — Р42), `expires_at = NULL`, капитан прежний, выбор о нике сохранён в передаче,
  строки журнала ещё нет.
- `TestTransferAcceptIneligible`: принимающий 15 лет при `min_signup_age` 16 → `409 handover_ineligible {reasons:
  [too_young]}`, передача `pending`, заявки нет; отклонён 3 дня назад → `available_at`; капитан другой команды города
  (в том числе на паузе `captain_permit_revoked`) → `{reasons: [captain_elsewhere_in_city]}` без вызова identity.
- `TestTransferConcurrentSameCity` (ревью Task 3 r1, барьер `hooks` между проверкой teams и `SubmitHandoverApplicationInTx`):
  игрок в двух вкладках принимает передачи команд X и Y одного города без допуска — одна `awaiting_permit`, вторая
  `409 handover_ineligible {reasons: [captain_elsewhere_in_city]}` (23505 уникального индекса R6 → код), не `500`; у заявки
  одна живая передача.
- `TestTransferOneLivePerApplication` (R4, ревью Task 3 I-1): у игрока передача `awaiting_permit` команды X города A;
  принятие передачи команды Y того же города → `409 handover_ineligible {reasons: [captain_elsewhere_in_city]}`, пометка
  заявки — X; отмена X → заявка, созданная передачей, `withdrawn` (`ClearHandoverInTx`); ошибка `intx.ErrUserNotFound` —
  не `500` (передача ревью Task 3).
- `TestTransferAcceptConsent`: взрослый без `captain_visibility` при непустой версии → `422 required`; со старой версией
  и `visible: true` → `422 consent_outdated`; пустая версия в конфиге — выбор не
  нужен и не пишется.
- `TestTransferExpiredLazily`: `pending` через 7 дней + 1 с → `409 transfer_closed` на принятие; `Captaincy` — `null`.
- `TestTransferCancelAwaiting`: отмена `awaiting_permit` → `cancelled`, пометка заявки снята (`team_handover NULL`),
  заявка остаётся `pending`.
- `TestTransferClosedByLeave` (R12): принимающий вышел → передача `cancelled`; удалён капитаном — то же;
  `user_deleted` принимающего — то же; его открытый запрос → `withdrawn/left_team`.
- `TestDisbandClosesCaptaincy`: роспуск с `awaiting_permit` и открытым запросом → `cancelled` + пометка снята,
  запрос `withdrawn/team_archived`.
- `TestAcceptVsDisband` (Review Focus 2, `transfer_locks_test.go`): `HoldTeam` → принятие (1) → роспуск (2) → `release`;
  итог — одно из двух, без `40P01`; подсадка «передача раньше команды» в `AcceptTransfer` → `40P01` на каждом прогоне.
- `TestAcceptVsApproveApplication` (Review Focus 2): принятие без допуска (teams → `users` → `captain_applications`) ∥
  одобрение модератором открытой заявки того же игрока в том же городе (identity: заявка → …) — без `40P01`
  (`-count=5`); если identity при одобрении берёт `users` после заявки — исполнитель фиксирует порядок в отчёте, решает
  контроллер.
- `TestCaptaincyVisibility`: член — `200`; посторонний — `403`; невидимая команда — `404`.
- `TestTransferCompleteOwnTeamRace` (R10, отказ 2 ревью плана): принимающий создал свою команду в городе между
  `candidacy` и записью (подсадка через `hooks` или прямой посев внутри транзакции) → `409 handover_ineligible {reasons:
  [captain_elsewhere_in_city]}`, не `500`; та же гонка в подписчике (Task 6) — `failed`.

**Подсадка:** не снимать вице при завершении → `TestTransferAcceptWithPermit` красный; звать identity при
`captain_elsewhere_in_city` → `TestTransferAcceptIneligible` (в identity есть строка) красный; не закрывать передачу
при выходе → `TestTransferClosedByLeave` красный.

**Done when:** `go test -p 2 ./internal/teams/...` зелёный (корень — через `teams.New` с `Identity` из
`intx.New` теста); `sqlc generate` без диффа.

**Ловушки:** `intx` зовётся только с `tx` той же `db.InTx`, что в `ctx` (`ErrTxMismatch`); `SubmitHandover…` после
замка команды; удалённый прежний капитан — его членство `left/account_deleted` (иначе состав держит «надгробие» как
активного).

**Не трогай:** `teams/httpapi/**`, `teams/admin/**`, `teams/subscribers/**`, `cmd/**`, `identity/**`,
`teams/internal/domain/**` (баги — в отчёт).

**Коммит:** «teams 2: передача капитанства — начать, принять, отклонить, отменить, завершение, закрытие при уходе».

---
## Task 6: Подписчик `teams.captaincy` на события identity, строка капитана в `user_deleted`, сверка `teams.reconcile`

**Риск:** A (воркер меняет капитана и статус без человека; пропущенные события; повторы).

**Цель:** спека §3.10 п. 3, §3.11, Р49, Р51, Р61, П9, R13, R14, R23, F3: подписчик, задача сверки, регистрация в обоих
бинарниках.

**Files:**
- Create: `backend/internal/teams/subscribers/{captaincy.go,captaincy_test.go,captaincy_locks_test.go}`,
  `backend/internal/teams/jobs/{reconcile.go,reconcile_test.go}`, `backend/internal/teams/internal/app/{reconcile.go,
  identity_events.go}` + тесты, `teams/queries/reconcile.sql`
- Modify: `teams/internal/app/account.go` (строка капитана, F3), `backend/internal/teams/subscribers/identity.go`
  (`Subscriptions` возвращает обе подписки), `backend/internal/platform/queue/foreign.go` (`WorkerKinds` + вид),
  `backend/cmd/internal/workerhost/{registry.go,registry_test.go}`, `backend/cmd/admin-api/{main.go,maintenance_test.go}`
  (периодика — только список `periodicJobs`/`riverConfig`, ничего больше), `teamsdb` (gen),
  `.claude/rules/backend-teams.md` (раздел «Подписчики и сверка»)

**Interfaces (Produces):**
```go
package subscribers
const SubscriberCaptaincy = "teams.captaincy" // ключ event_inbox — не менять
// Subscriptions: прежняя teams.members (user_deleted) + teams.captaincy на 7 событий identity (R14), events.EveryEvent.
func Subscriptions(d Deps) []events.Subscription

package jobs
type ReconcileArgs struct{ V int }                // Kind() = "teams.reconcile"; очередь queue.Maintenance; UniqueOpts ByPeriod 24 ч
func Periodic() []*river.PeriodicJob              // RunOnStart: true, как players
type WorkerDeps struct{ Pool *pgxpool.Pool; Log *slog.Logger; Clock clock.Clock }
func AddWorkers(w *river.Workers, d WorkerDeps) error

package app // точки входа подписчика и сверки (tx доставки или своя под worker)
func OnUserChanged(ctx context.Context, tx pgx.Tx, userID uuid.UUID, now time.Time) error      // пересчёт команд-капитанства
func OnPermitChanged(ctx context.Context, tx pgx.Tx, userID, cityID uuid.UUID, now time.Time) error
func OnPermitGranted(ctx context.Context, tx pgx.Tx, applicationID, userID, cityID uuid.UUID, now time.Time) error
func OnApplicationClosed(ctx context.Context, tx pgx.Tx, applicationID uuid.UUID, status, failureCode string, now time.Time) error
func Reconcile(ctx context.Context, pool *pgxpool.Pool, now time.Time, log *slog.Logger) (ReconcileReport, error)
type ReconcileReport struct{ Teams, Changed, Archived, Expired, ConsentsDeleted int }
```

**Поведение:**
- Подписчик — R14; замки команд по возрастанию `id`, `lockState` → пересчёт/завершение; передачи заявки — по
  `created_at`; ни одного обращения к `identity/intx` с River (только `intx.ClearHandoverInTx` при авто-архиве —
  через `archiveLocked`).
- `user_deleted`: прежняя подписка `teams.members` (члены, не капитан) **не меняется**; новая `teams.captaincy` для
  команд, где он капитан: пересчёт (одиночная → `abandoned`; иначе `captain_deleted`) и `DELETE` журнала согласий по
  **всем** командам с `captain_id` = он, включая архивные (F3). Порядок доставки двух подписок не важен.
- `captain_permit_granted`: передачи `awaiting_permit` с `application_id` — `candidacy`: пусто → `completeTransferLocked`
  (выбор о нике из передачи → журнал); иначе `failed` с первой причиной (R15; `no_permit` — допуск уже отозвали);
  затем пересчёт команд, где он капитан в этом городе (`captain_permit_revoked` → активна).
- Сверка (R23): пачки по 200 команд по `id`, каждая команда — своя транзакция (`worker`), ошибка одной — в журнал и
  дальше (как `players`), итог — `ReconcileReport` в журнал; истечение — `decided_at = expires_at`, события
  `join_decided|invitation_decided {expired}`, `transfer_decided {expired}`.

**Tests:**
- `TestRecomputeOnIdentityEvents` (`dbtest.NewPoolsAs(t, "worker")`, доставка через `events` тестового реестра): бан
  капитана (`restrictions_changed`) → `paused/captain_banned`; снятие → `active`; `user_deletion_scheduled` →
  `captain_deleted`; `user_deletion_cancelled` → прежний статус (с флагом `away_since` — `captain_away`, Review Focus
  3); `captain_permit_revoked` → `captain_permit_revoked`; бан → отзыв допуска → истечение бана (`restrictions_changed`
  от чистки identity `expireBanTx`; без события — тот же итог даёт `Reconcile`) → команда
  `paused/captain_permit_revoked` (спека §12); новый допуск (`captain_permit_granted` без передачи) →
  `active`; повтор каждого события — без новых событий.
- `TestUserDeletedCaptain` (F3, П9): капитан один в команде → `archived/abandoned`, `member_left {team_abandoned}`;
  капитан с членами → `paused/captain_deleted`; журнал согласий капитана стёрт по активной и по ранее распущенной
  команде; подписчик `teams.members` по-прежнему не трогает строку капитана.
- `TestPermitGrantedCompletesTransfer`: `awaiting_permit` → `accepted`, капитан сменился, журнал согласий с выбором из
  передачи (`source = transfer`, для запроса — `claim`), `captain_changed`.
- `TestPermitGrantedStaleTransfer` (Review Focus 1): передачу отменили до события — без изменений; принимающий вышел
  — передача уже `cancelled` (R12), без изменений; принимающий стал капитаном другой команды города →
  `failed/captain_elsewhere_in_city`, капитан прежний, допуск остался; команда распущена — без изменений; повтор
  события — без изменений.
- `TestApplicationClosedFailsTransfer`: `captain_application_decided {rejected}` → `rejected`;
  `captain_application_withdrawn` (игрок отозвал или запрос удаления) → `failed/application_withdrawn`; событие по
  чужой заявке без передачи — ничего.
- `TestReconcile`: (1) команда с удалённым капитаном без события (посев напрямую) → `abandoned`; (2) просроченные
  заявка, приглашение, передача → `expired`, `decided_at = expires_at`, по событию на каждое; (3) повтор — 0
  изменений; (4) ошибка одной команды (подсаженный CHECK) не останавливает остальные; (5) передача `awaiting_permit`,
  чья заявка уже `approved` (событие потеряно — гонка ревью плана I8), → капитан сменился; заявка `rejected` →
  передача `rejected`; `withdrawn` → `failed/application_withdrawn`.
- `TestPermitGrantedVsRemove` (`captaincy_locks_test.go`): `HoldTeam` → `RemoveMember` принимающего (1) → доставка
  `captain_permit_granted` (2) → `release`; итог — передача `cancelled` (удаление первым) или капитан сменился и
  удаление отклонено (`403`: удалять капитана нельзя), без `40P01`; подсадка «передачи раньше команды» в подписчике →
  `40P01`.
- workerhost: `TestWorkerSubscriptions` (подписка `teams.captaincy` на 7 типов), `TestWorkerKinds`,
  `TestWorkerKindsQueues`, `TestPeriodicSameInBothBinaries`; `admin-api` `maintenance_test` — вид в периодике;
  `jobs`: `Kind`, `InsertOpts`, ID периодики (по образцу `players/jobs/reconcile_test.go:132-171`).

**Подсадка:** не перепроверять кандидата при `permit_granted` → `TestPermitGrantedStaleTransfer` красный; удалять
журнал только по неархивным → `TestUserDeletedCaptain` красный; одна транзакция на всю сверку → `TestReconcile` (4)
красный.

**Done when:** `go test -p 2 ./internal/teams/... ./cmd/internal/workerhost/... ./cmd/worker/... ./cmd/admin-api/...`
зелёный.

**Ловушки:** подписчик пишет только в `tx` доставки; роль `worker` — только колонки R5 (`UPDATE name` упадёт `42501` —
так и задумано); `RunOnStart` сверки на старте воркера не должен падать на пустой базе.

**Не трогай:** `teams/httpapi/**`, `teams/admin/**`, `cmd/api/**`, `identity/**`.

**Коммит:** «teams 2: подписчик капитанства, строка капитана при удалении, суточная сверка».

---
## Task 7: «Капитан пропал» — запрос и отзыв, `resumeTeam`, решения модератора (бэкенд)

**Риск:** A (утечка времени визита, скоуп модератора, U5, передача по решению сотрудника). **После Task 6 тем же
исполнителем.**

**Цель:** спека §3.11 (`resumeTeam`), §3.12, §7.1–§7.2 (часть 2), Р35, Р52, Р59, R7, R8, R16–R18.

**Files:**
- Create: `backend/internal/teams/internal/app/{claim.go,claim_test.go,resume.go,resume_test.go,admin_claims.go,
  admin_claims_test.go}`, `teams/queries/claims.sql`
- Modify: `backend/internal/teams/{service.go,admin.go,events.go}`, `teams/internal/app/events.go`, `teamsdb` (gen),
  `.claude/rules/backend-teams.md` (раздел «Запрос «пропал» и решения»)

**Interfaces (Produces):**
```go
package teams
// Claim — тип заводит Task 5 (поля контракта TeamCaptaincyClaim); здесь — сценарии
type ClaimInput struct { ReasonCode string; Visibility *VisibilityInput }
// Service + :
Claim(ctx context.Context, userID, teamID uuid.UUID, in ClaimInput, locale string) (Claim, error)
WithdrawClaim(ctx context.Context, userID, claimID uuid.UUID) (Claim, error)
Resume(ctx context.Context, actorID, teamID uuid.UUID, locale string) (Team, error)
var (ErrClaimExists error)                                  // 409 teams.claim_exists
type ClaimNotAllowedError struct{ AvailableAt time.Time }  // 409 teams.claim_not_allowed + available_at
// AdminService + :
ListClaims(ctx context.Context, st *auth.Staff, f AdminClaimFilter) (AdminClaimPage, error)
ApproveClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID) (AdminClaim, error)
RejectClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID, reasonCode string) (AdminClaim, error)
type AdminClaimFilter struct { CityID, TeamID *uuid.UUID; Status string; Cursor string; Limit int } // Status "" → pending
const PermDecideClaims = "teams.captaincy.decide"
// события
const EventCaptaincyClaimed = "teams.captaincy_claimed" // EventClaimDecided и ClaimDecidedPayload — Task 5
type ClaimedPayload struct { TeamID, CityID, ClaimID, ClaimantID uuid.UUID; Basis string }
```

**Поведение:**
- `Claim` — R16 под замком команды: активность капитана — `identity_read_last_active` (в ответ и в лог — никогда,
  только `available_at` из `domain.ClaimBasis`); выбор о нике — R8 (хранится в запросе); событие `captaincy_claimed`.
- `WithdrawClaim` — заявитель, `pending` → `withdrawn`; иначе `409 request_closed`; чужой — `404`.
- `Resume` — R18.
- Админка — R17; каркас — `moderate` плана 1 с правом `PermDecideClaims` (у чтения — `PermRead`); `AdminClaim` —
  поля `AdminCaptaincyClaim` контракта (`team_name`, `claimant {user_id, nickname, role}`, `decided_by_label`), ник —
  из `identity_read_users`, возраст — нет; список: модератор — его города, фильтр чужого города — пустая страница,
  `team_id` — R17; курсор `(created_at, id)` старые первыми у `pending`, у решённых — `(decided_at DESC, id)`.
  Одобрение — передача по R17 (вставка под ролью `admin`, гранты R5), аудит `teams.claim_approved` (`claim_id`,
  `transfer_id`, версия команды); отклонение — аудит `teams.claim_rejected` (`reject_reason`). Тексты — никогда.

**Tests:**
- `TestClaimAllowed`: пауза `captain_banned` → вице `201 {basis: team_paused}`; нет вице, рядовой → `201`; вице есть,
  рядовой → `403`; капитан → `403`; посторонний вошедший (команда видима) → `403 forbidden_role`; архивная → `404`.
- `TestClaimInactive`: активный капитан, визит 59 дней назад → `409 claim_not_allowed`, `available_at` — начало суток
  (часы, минуты, секунды нулевые); часы сдвинуты на `available_at - 1 с` → по-прежнему `409` с тем же `available_at`;
  ровно `available_at` → `201 {basis: captain_inactive}`; `captain_away` + 61 день → `201`.
- `TestClaimExists`: второй запрос → `409 claim_exists`; после отзыва — проходит.
- `TestClaimConsent`: `visible: true` со старой версией → `422 consent_outdated`; выбор сохранён в запросе.
- `TestResume`: `captain_away` → `active`, `teams.resumed`; без флага → `200` без события; флаг при бане → флаг снят,
  статус `captain_banned`; вице → `403`; архивная → `409 team_not_active`.
- `TestAdminClaimsScope`: модератор чужого города — список пуст, одобрение → `404`; поддержка — список `200`,
  решения → `403 auth.forbidden`; фильтр `team_id`.
- `TestAdminApproveClaim`: передача `pending` от текущего капитана (в том числе удалённого — «надгробие») к заявителю,
  `source = claim`, выбор о нике из запроса; запрос `approved`; события и аудит без текстов; открытая передача есть —
  `409 transfer_exists`; запрос уже решён — `409 request_closed`; U5 → `409 self_action`.
- `TestAdminRejectClaim`: `rejected`, `reject_reason`; неверный код → `400 validation.failed` (контракт, Task 9);
  повтор → `409 request_closed`.
- `TestClaimThenTransferFlow`: запрос → одобрение → заявитель принимает передачу (Task 5) → капитан сменился, запрос
  остаётся `approved`, повторных запросов нет.

**Подсадка:** отдавать точный `available_at` без округления → `TestClaimInactive` красный; брать `from_user_id` из
запроса, а не `captain_id` команды → `TestAdminApproveClaim` красный; пропустить проверку города → `TestAdminClaimsScope`
красный.

**Done when:** `go test -p 2 ./internal/teams/...` зелёный; `sqlc generate` без диффа.

**Ловушки:** `available_at` — `ClaimBasis`, а не `last_active_on + 60 дней`; модератор одобряет, но не делает капитаном
(Р52) — капитан меняется только принятием в `api`.

**Не трогай:** `teams/httpapi/**`, `teams/admin/**` (Task 9), `cmd/**`, `identity/**`.

**Коммит:** «teams 2: запрос «капитан пропал», возврат из паузы, решения модератора».

---
## Task 8: Смена города игроком — превью и смена с ответами по командам

**Риск:** A (несколько команд и чужой модуль в одной транзакции; всё или ничего).

**Цель:** спека §3.14, Р36, Р41, Р43, Р44, Р53, R19, R21.

**Files:**
- Create: `backend/internal/teams/internal/app/{city.go,city_test.go,city_locks_test.go}`
- Modify: `backend/internal/teams/service.go`, `teams/queries/captaincy.sql` (команды-капитанство игрока в городе),
  `teamsdb` (gen), `.claude/rules/backend-teams.md` (раздел «Смена города»)

**Interfaces (Produces):**
```go
package teams
type CityChangeTeam struct { TeamID uuid.UUID; Name string; Vice *CityChangeVice }
type CityChangeVice struct { UserID uuid.UUID; Available bool }
type CityChangePreview struct { CaptainOf []CityChangeTeam; ChoicesRequired bool }
type CityChoice struct { TeamID uuid.UUID; Choice string } // stay_remote | transfer_to_vice | pause
// Service + :
PreviewCityChange(ctx context.Context, userID, cityID uuid.UUID, locale string) (CityChangePreview, error)
ChangeCity(ctx context.Context, userID, cityID uuid.UUID, choices []CityChoice) error
var (ErrCityChangeNeedsChoices, ErrChoiceUnavailable error) // 409 teams.city_change_needs_choices / choice_unavailable
type CityFieldError = FieldError // 422 validation.failed по query.city_id / body.city_id / body.captaincy_choices
```

**Поведение:** R19. Город — `geo.Service` до транзакции (невидим или страна выключена — `422` по полю операции, не
`identity.city_not_found`: страж `TestCrossModuleCodesNotInIdentityOps`); текущий город игрока — `identity_read_users`;
`ChangeCity` в одной `db.InTx`: замки команд по `id` → проверки → действия → `Identity.ChangeCityInTx` (ошибки identity
`ErrCityNotFound` → `422 body.city_id`, `ErrUserDeleted` → `401` по правилу identity — сверить, как отвечает
`ChangeCityInTx` в своих тестах). `transfer_to_vice`: передача-запись не создаётся (капитан меняется по выбору самого
капитана), открытые передачи команды → `cancelled` (+ снятие пометки), `completeTransferLocked(via = city_change)` без
выбора о нике.

**Tests** (посев двух команд капитана в одном городе живая схема не пускает — `teams_one_per_captain_per_city`:
`TestPreviewCityChange` и `TestChangeCityAtomic` снимают индекс в своём клоне, `allowTwoTeams`; исправлено 28.12):
- `TestPreviewCityChange`: капитан двух команд в городе A и одной в B (переехал раньше) — в превью две команды A;
  вице с допуском — `available: true`; вице без допуска — `false`; вице — капитан другой команды города A — `false`;
  нет вице — `vice: null`; тот же город — пусто, `choices_required: false`; невидимый город — `422 query.city_id`.
- `TestChangeCityChoices`: `pause` → `paused/captain_away`, `away_since`; `stay_remote` → без изменений команды;
  `transfer_to_vice` → капитан — вице, прежний — член, вице `NULL`, `captain_changed {via: city_change}`, новый капитан
  скрыт (`captain_visibility_needed = true`); город игрока сменён, `identity.city_changed`.
- `TestChangeCityAtomic` (Review Focus 4): ответ на одну из двух команд → `409 city_change_needs_choices`, город прежний,
  команды без изменений, событий нет; `transfer_to_vice` при вице без допуска → `409 choice_unavailable`, ничего не
  записано (в том числе пауза второй команды из того же запроса); `team_id` чужой команды в ответах → `422`.
- `TestChangeCityNoTeams`: игрок не капитан → `ChangeCityInTx`, открытая обычная заявка прежнего города `withdrawn`,
  заявка с пометкой — нет (R21, интеграция с Task 3).
- `TestChangeCitySameCity` (ревью плана m4): капитан команды города A меняет город на A без ответов → `200`, ничего не
  записано.
- `TestChangeCityNewCaptaincyUnderLock` (ревью плана m9): между чтением набора и замками игрок стал капитаном
  команды города — первой (посев через `hooks` между шагами) → `409 city_change_needs_choices`, город прежний.
- `TestChangeCityVsTransferAccept` (`city_locks_test.go`): `HoldTeam` → смена города с `transfer_to_vice` (1) → вице
  принимает открытую передачу этой же команды (2) → `release`; итог — капитан один, вторая операция — `409
  transfer_closed`, а если первым прошло принятие — `422 body.captaincy_choices` (исправлено 28.12: R19), без `40P01`.

**Подсадка** (исправлено 28.12 по отчёту Task 8): звать `ChangeCityInTx` до замков команд →
`TestChangeCityVsHandoverCancel/cancel_first` красный (открытая заявка в прежнем городе; `40P01` не бывает — принятие
запирает `users` вице, а не капитана); писать паузу до проверки всех ответов **и коммитить при отказе** →
`TestChangeCityAtomic` красный (без коммита мутант выживает: отказ откатывает транзакцию).

**Done when:** `go test -p 2 ./internal/teams/...` зелёный; `sqlc generate` без диффа.

**Ловушки:** допуск прежнего города не отзывается (Р41) — `stay_remote` остаётся рабочим; капитан в городе B (уже
переехал раньше) при переезде B → C ответа по командам A не даёт (спрашиваются только команды **текущего** города).

**Не трогай:** `teams/httpapi/**`, `teams/admin/**`, `cmd/**`, `identity/**`.

**Коммит:** «teams 2: смена города — превью и ответы по командам».

---
## Task 9: Ручки части 2 (public и admin), сборки `cmd/api` и `cmd/admin-api`, снятие `pendingTeams2`

**Риск:** A (HTTP-граница: коды, поля `Problem`, ответ `Me` из identity, сборка `intx` с портами). **После Task 8 тем
же исполнителем.**

**Цель:** 10 операций public и 3 admin части 2 по сгенерированному strict-интерфейсу; `teams.Deps.Identity` в
`cmd/api`; `MeSource` (R20); удаление `pendingTeams2` (R1 плана 1).

**Files:**
- Create: `backend/internal/teams/httpapi/{captaincy.go,city.go}` + тесты, `backend/internal/teams/admin/claims.go` +
  тест, `backend/cmd/api/teams_captaincy_test.go`, `backend/cmd/admin-api/teams_claims_wiring_test.go`
- Modify: `teams/httpapi/handler.go` (заглушки → настоящие, `New(svc, me)`), `teams/admin/handler.go`,
  `backend/internal/httpapi/public/{handler.go,server.go}` (`MeSource` из обработчика identity),
  `backend/cmd/api/main.go` (`intx.New(intx.Deps{…, CaptainChecks: captainChecks()})` → `teams.Deps.Identity`; River —
  тот же клиент, что у identity), `backend/cmd/admin-api/main.go` (если `AdminDeps` что-то получает — сверить; архив
  зовёт `intx.ClearHandoverInTx` без сборки), удалить `backend/internal/httpapi/public/pending_teams2_test.go`,
  `backend/internal/httpapi/admin/pending_teams2_test.go` и их ветки в `TestPendingTeamsExpire`/`TestNoStubOperations`,
  `backend/internal/teams/teams.go` (doc пакета: «часть 2 — 501» снять), `.claude/rules/backend-teams.md` (раздел
  «HTTP части 2»), `.claude/rules/contracts.md` (упоминание `pendingTeams2` — снять)

**Interfaces:**
- Consumes: `teams.Service` (Task 5, 7, 8), `teams.AdminService` (Task 7), `intx.New` с `CaptainChecks` (Task 3).
- Produces: `teamshttp.New(svc teams.Service, me teamshttp.MeSource) Handler`;
  `type MeSource interface{ GetMe(ctx context.Context, req oapi.GetMeRequestObject) (oapi.GetMeResponseObject, error) }`.

**Поведение:** ошибки — `clientError` плана 1 + новые: `HandoverIneligibleError` → `WithReasons`/`WithAvailableAt`,
`ClaimNotAllowedError` → `WithAvailableAt`; `TeamCaptaincy` — `{transfer, claim}` (оба `null`, если нет);
`claimTeamCaptaincy` — неверный `reason_code` — `400 validation.failed` `body.reason_code` (как в контракте);
`rejectCaptaincyClaim` — так же; `changeMyCity` — `200 Me` из `MeSource` после коммита; `Cache-Control: private,
no-store` у каждого ответа с телом; `startCaptaincyTransfer`, `claimTeamCaptaincy` — `201`.

**Tests:**
- `TestTeamsCaptaincyHTTP` (`cmd/api`, настоящая сборка, валидатор контракта на ответах): каждая из 10 операций —
  успех и каждый код из её `x-error-codes`; `acceptCaptaincyTransfer` без допуска → `200 {status: awaiting_permit}`, в
  `listMyCaptainApplications` — заявка с `team_handover`; `handover_ineligible` — с `reasons`, `claim_not_allowed` —
  с `available_at`.
- `TestChangeMyCityReturnsMe`: ответ — схема `Me`, `city_id` новый; `409 city_change_needs_choices` — город прежний.
- `TestTeamsCaptaincyFullFlow` (`cmd/api` + встроенный воркер или прямой вызов подписчика): передача без допуска →
  модератор одобряет заявку (admin-сервис identity) → доставка `captain_permit_granted` → `getTeam` показывает нового
  капитана.
- admin: `TestAdminClaimsHTTP` — три операции, права по ролям (`TestPermissionsAllOperations`), `team_id`,
  `x-permission` у ответа сверено; `teams_claims_wiring_test.go` — собранный admin-api отвечает не 501.
- `TestNoStubOperations` (public и admin) — без `pendingTeams2`; ни одна операция `teams` не отвечает 501;
  `TestPendingTeamsExpire` — удалён вместе со списками (или сужен, если в нём живут другие списки — сверить).
- `TestCaptainChecksProdBuild`: `intx` в прод-сборке `cmd/api` собран с теми же портами, что `identity`.

**Подсадка:** не передавать `available_at` у `claim_not_allowed` → `TestTeamsCaptaincyHTTP` красный; собрать `intx` без
`CaptainChecks` → `TestCaptainChecksProdBuild` (или отказ старта) красный; отдавать `Me` до коммита →
`TestChangeMyCityReturnsMe` (город в `Me` прежний) красный.

**Done when:** `go test -p 2 ./internal/teams/... ./internal/httpapi/... ./cmd/api/... ./cmd/admin-api/...` зелёный;
`go test -tags wf_e2e -run 'TestCaptainChecksE2EBuild' ./cmd/api ./cmd/admin-api` зелёный; `git grep -n
"pendingTeams2\|PART2\|не построено (план teams-2)" -- backend contracts .claude` — пусто (кроме истории в планах).

**Ловушки:** встроенный воркер `cmd/api` получает подписчик и сверку через `workerhost` (Task 6) — не дублировать;
`intx.New` требует River — в `cmd/api` клиент River создаётся до сборки модулей (сверить порядок в `main.go`).

**Не трогай:** `teams/internal/**` (баги — в отчёт), `identity/**`, `apps/**`, `contracts/**`.

**Коммит:** «teams 2: ручки капитанства и смены города, сборки, снятие pendingTeams2».

---
## Task 10: Экраны админки — «Запросы капитанства», решение в карточке команды, пометка в «Капитанах»

**Риск:** B. **Волна 2, на моках MSW** (контракт — Task 2, бэкенд — Task 7, 9).

**Цель:** спека §7.3 (часть 2), R2, R17: вкладка запросов в разделе «Команды», блок открытого запроса в карточке с
«Одобрить»/«Отклонить», пометка «принимает команду» в очереди и карточке заявки раздела «Капитаны».

**Files:**
- Create: `apps/admin/src/features/teams/{ClaimsPage.tsx,ClaimsTable.tsx,ClaimBlock.tsx,ClaimRejectDialog.tsx}` +
  тесты, `apps/admin/src/test/teamsClaims.ts` (фикстуры и обработчики MSW)
- Modify: `apps/admin/src/features/teams/{TeamsPage.tsx,TeamPage.tsx,queries.ts,mutations.ts,labels.ts}`,
  `apps/admin/src/app/{paths.ts,routes.tsx}` (`/teams/claims`), `apps/admin/src/features/captains/{CaptainsList.tsx,
  ApplicationDrawer.tsx,labels.ts}` + тесты, `apps/admin/src/test/{teams.ts,identity.ts}` (поле `team_handover`),
  `apps/admin/src/shots/fixtures.ts`, `apps/admin/messages/{ru,en}.json`, `.claude/rules/{admin-teams,admin-identity}.md`

**Поведение:**
- «Команды»: над таблицей — переключатель разделов «Команды» / «Запросы капитанства» (ссылки-вкладки, не фильтр статуса;
  вкладка видна при `teams.teams.read`); `ClaimsPage` — таблица (команда — ссылка на карточку, заявитель и его роль,
  основание, причина, создан), фильтр статуса (по умолчанию `pending`), города — как в таблице команд; строка открывает
  карточку команды.
- Карточка команды: блок «Запрос капитанства» — открытый запрос (`listCaptaincyClaims?team_id=…&status=pending`),
  основание и причина кодами-подписями; «Одобрить» (подтверждение: «Будет создана передача капитанства заявителю; капитаном
  он станет, когда подтвердит») и «Отклонить» (`ClaimRejectDialog`, причина из `TeamCaptaincyClaimRejectReason`) — только
  при `teams.captaincy.decide` в городе команды; `409 transfer_exists` — текст «У команды уже есть открытая передача»;
  `self_action`, `request_closed` — тексты `errors.teams.*`.
- «Капитаны»: в очереди у заявки с `team_handover` — чип «Принимает команду» в колонке ника (такие заявки сервер отдаёт
  первыми, клиент порядок не меняет); в `ApplicationDrawer` — строка «Принимает команду» со ссылкой на `/teams/$teamId`
  (название — `getTeam` админки; нет права `teams.teams.read` — ссылка без названия, текст «Команда»).

**Tests:**
- `ClaimsPage.test.tsx`: список `pending`, переход по строке; модератор без `decide` — кнопок нет (в карточке); пустое
  состояние.
- `ClaimBlock.test.tsx`: одобрение → запрос `approveCaptaincyClaim` с `Idempotency-Key`, блок исчезает, карточка
  перезапрошена; `409 transfer_exists` — текст; отклонение с причиной; поддержка — блок без кнопок.
- `CaptainsPage.test.tsx` (дополнить): чип у заявки с пометкой; `ApplicationDrawer.test.tsx` — ссылка на команду.
- `labels.test.ts` (существующий страж подписей) — новые ключи в `ru` и `en`.
- Снимки: `./task admin:shots -- teams/claims teams/<id> captains --out .superpowers/sdd/<сессия>/shots/t10/` — для
  ревьюера (1440/390, тёмная и светлая).

**Подсадка:** показывать кнопки без проверки права в городе → `ClaimBlock.test.tsx` красный; не слать
`Idempotency-Key` → тот же тест красный.

**Done when:** `pnpm --filter admin test -- src/features/teams src/features/captains src/i18n`; eslint и prettier своих
файлов; контроллер — `admin:typecheck`.

**Ловушки:** `team_handover` в фикстурах identity нужен у **всех** заявок (`null` у обычных) — иначе валидатор моков
упадёт; строки — только `messages`.

**Не трогай:** `apps/admin/src/api/gen/**` (Task 2), `apps/web/**`, `backend/**`.

**Коммит:** «admin: запросы капитанства, решение в карточке команды, пометка «принимает команду»».

---

## Task 11: Документы, сводка нативщику, ручная проверка

**Риск:** C.

**Шаги:**
1. **Спека teams** — правки по столбцу «Правка спеки» таблицы R (R1, R2, R3, R5, R6, R7, R11, R15, R17), §13 («отметка
   активности» — закрыто R1: `users.last_seen_on`, день; пишут вход и обновление токена, переживает чистку сессий), Р36 и
   §3.14 — «`409 city_change_needs_choices` **без списка**, клиент перечитывает `previewCityChange`» (контракт;
   ревью плана m5), Р59 — «разрешение с начала суток `available_at`» (R16), §14 —
   «Исполнено» плана 2; спека identity §10.2 (сигнатуры R3, `CaptainChecks` в `intx.Deps`), §3.12 (заявка с пометкой);
   спека бэкенда §4.4 (`ChangeCityInTx`, `SubmitHandoverApplicationInTx`, `ClearHandoverInTx` — teams), §4.6 (события
   teams части 2 и `teams.captaincy` в «кто слушает»); `docs/05` §7.1 — без «операции — план teams 2»;
   `backend/migrations/README.md` — если Task 1 не дописала; `CLAUDE.md` «File structure» — `teams/jobs`, подписчик
   капитанства, раздел правил.
2. **Сводка нативщику** (текстом в отчёт; файл вне репозитория): 10 операций части 2 построены (`501` больше нет);
   `team_handover` в `CaptainApplication`; `failure_code` (6 значений); смена города — сначала `previewCityChange`,
   `409 city_change_needs_choices` без списка; выбор о нике в `acceptCaptaincyTransfer`/`claimTeamCaptaincy`;
   `available_at` у `claim_not_allowed` — сутки; события для будущего `notify`.
3. **Ручная проверка на машине** (api + admin-api + worker, Postgres): передача с допуском и без (заявка в «Капитанах»
   с пометкой, одобрение → новый капитан), пауза баном капитана и снятие, запрос «пропал» → одобрение → принятие, смена
   города с тремя ответами. Итог — в отчёт.

**Done when:** `git grep -n "план teams-2\|pendingTeams2\|ещё не построено" -- docs .claude backend contracts` — только
история в планах; отчёт шагов 2–3.

**Коммит:** «teams 2: документы».

---

## Финал ветки

Финальное ревью ветки (`wf-reviewer`, 4 области: схема, гранты и identity; передача, статус и подписчики; «пропал»,
смена города и HTTP; экраны) → одна волна → узкая перепроверка → полный `./task ci` облегчённо → пуш и PR — по просьбе
пользователя. **До мержа PR** (автодеплой `checksPass`): контроллер проверяет на Neon, что `captaincy_transfers` пуста
(иначе предохранитель `0034` остановит выкатку) и goose = 32; новых ключей окружения у плана нет.

## Передача другим планам

- **`notify`:** события §9 части 2 (`captain_changed {via}`, `transfer_started|decided`, `paused`, `resumed`,
  `captaincy_claimed`, `claim_decided`), пуш «вам передают команду», «команда на паузе».
- **`moderation`:** `sanction_applied → teams` (спека бэкенда §4.6) — санкция сама поставит ограничение identity, а
  teams узнает через `restrictions_changed` (R14); отдельный подписчик не нужен — проверить в спеке `moderation`.
- **`matches`:** статус `paused` — новых матчей нет (Р31); читать `teams_read_teams.status`.
- **Вопросы пользователю (не в этом плане):** названия на нелатинской/некириллической письменности (ключ
  `normalize_text` пуст → `name_taken`); m-R1 плана 1 (гласные-знаки в «исправлении написания»).

## Self-review

**Покрытие спеки (часть 2):**

| Раздел спеки | Задачи |
| --- | --- |
| §0 П3, П7, П9, Р9, Р10, Р31–Р36, Р41–Р44, Р49–Р54, Р59–Р61 | R1–R25; П3 — Task 3, 5; П9 — Task 4, 6; Р49 — Task 4; Р53 — Task 4, 5, 8 |
| §1.5 отступления (identity) | Task 1, 3; документы — Task 11 |
| §3.10 передача | Task 3 (identity), Task 5, Task 6 (завершение подписчиком) |
| §3.11 пауза и пересчёт | Task 4 (функция), Task 6 (подписчики, сверка), Task 7 (`resumeTeam`) |
| §3.12 «пропал» | Task 4 (основание), Task 7 |
| §3.13 роспуск (передачи, запросы) | Task 4 (F1), Task 5 (закрытие) |
| §3.14 смена города | Task 3 (R21), Task 8, Task 9 (`Me`) |
| §3.15 строка капитана, журнал | Task 6 (F3) |
| §3.16 замки | Global Constraints; Task 5, 6, 8 (стражи) |
| §4 состояния | Task 1 (CHECK), Task 4–7 |
| §5 модель, гранты | Task 1 (R1, R5–R7) |
| §6 контракт части 2 | Task 2 (аддитивно), Task 9 (ручки) |
| §7 админка части 2 | Task 7 (бэкенд), Task 9 (ручки), Task 10 (экраны) |
| §9 события части 2 | Task 4 (`paused`, `resumed`), Task 5 (`captain_changed`, `transfer_*`, `claim_decided`), Task 7 (`captaincy_claimed`) |
| §10.5 правки identity | Task 1, 2, 3 |
| §11.1 константы | Global Constraints, Task 4 |
| §12 тесты и стражи | распределены (статус — Task 4, 6; одиночная команда — Task 4, 6; гонки — Task 5, 6, 8) |
| §13 активность учётки | R1, Task 1 |
| §14 документы | Task 11 |
| §16 этапы плана 2 | identity — Task 1–3; передача — 5; пауза и подписчики — 4, 6; «пропал» и решения — 7; смена города — 8; экраны — 10; документы — 11 |
| «Передача плану 2» плана 1 | `0034` — Task 1; identity §10.5 — Task 3; F1, F2, F4 — Task 4; F3 — Task 6; сверка со сроками — Task 6; `pendingTeams2` — Task 9 |

**Согласованность имён и типов:** `domain.PauseReason`, `Abandoned`, `CaptainCandidacy`, `ClaimBasis`, константы
`Pause*`, `Candidacy*`, `ClaimBasis*` — Task 4, потребители — 5–8; `recomputeLocked`, `candidacy` — Task 4, потребители
— 5–8; `completeTransferLocked`, `closeCaptaincyFor`, `Transfer`, `Claim`, `Captaincy`, `EventClaimDecided` — Task 5,
потребители — 6–8; `intx.SubmitHandoverApplicationInTx`, `ClearHandoverInTx`, `HandoverIneligibleError`,
`ErrAlreadyPermitted`, `Deps.CaptainChecks` — Task 3, потребители — 5, 9; `teams.Deps.Identity` — Task 5, сборка —
Task 9; `subscribers.SubscriberCaptaincy`, `jobs.Periodic` — Task 6; `PermDecideClaims`, `AdminClaimFilter` — Task 7,
ручки — Task 9; `CityChoice`, `PreviewCityChange`, `ChangeCity` — Task 8, ручки — Task 9; `teamshttp.MeSource` —
Task 9; поле `team_handover` — контракт Task 2, бэкенд Task 3, экраны Task 10; `listCaptaincyClaims.team_id` —
контракт Task 2, бэкенд Task 7, экран Task 10.

**Review Focus:** 5 пунктов, тесты — в задачах-владельцах: 1 — Task 6, 2 — Task 5, 3 — Task 4 и 6, 4 — Task 8, 5 —
Task 4.

**Пропорция:** 11 задач, 6 волн; бэкенд — 8 (A — 8: Task 1, 3–9), контракт — 1 (B), экраны — 1 (B), документы — 1.
Самые крупные — Task 5 (передача — одна точка смены капитана на три пути) и Task 6 (подписчик на 7 событий и сверка):
делить их — значит развести правила, которые спека требует держать одной функцией (Р49, Р53).
