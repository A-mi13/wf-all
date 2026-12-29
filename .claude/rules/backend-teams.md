---
paths:
  - "backend/internal/teams/**"
---

# Модуль teams (команды, составы, обращения, ссылка-приглашение, согласие капитана)

Спека — `docs/superpowers/specs/2026-12-09-teams-design.md`; решения (R1–R23) — план
`docs/superpowers/plans/2026-12-09-teams-1-core.md`, капитанство (R1–R25 плана 2) —
`docs/superpowers/plans/2026-12-16-teams-2-captaincy.md`.

- **Владение (спека §5, §10.3, `archtest.Schema`).** Таблицы `teams`, `team_slug_history`, `team_members`,
  `team_join_requests`, `team_invite_links`, `team_captain_consents`, `captaincy_transfers`, `team_captaincy_claims` пишет
  только `teams`;
  соседи (`matches`, `stats`) читают команду и состав только через `teams_read_teams` и `teams_read_members` (колонки —
  контракт модуля: удалить или переименовать — то же, что сломать API). Чужое `teams` читает только из представлений
  владельцев (`identity_read_users`, `players_read_profiles`, `geo_read_city_settings`). Схема —
  `migrations/{0032_teams,0034_teams_captaincy}.sql` (README миграций, разделы `0032`, `0034`): `id` и время — из Go (умолчаний и триггера `updated_at`
  нет), FK — `RESTRICT` (команда не удаляется — `archived`), CHECK пар «статус — поля» и лимита по формату, ключ
  названия по NFKC-копии, пустой текст — только `NULL` (описание, сообщение заявки). slug — сперва строкой
  `team_slug_history` (`ON CONFLICT DO NOTHING RETURNING`, отложенный FK), затем `teams` с ним: история хранит все slug
  команды, включая текущий (Р57).
- **Порядок замков (спека §3.16) — один на модуль, без исключений.** Сценарий над командой: (1) строка `teams`
  **отдельным оператором** `SELECT id FROM teams WHERE id = $1 FOR UPDATE` (проверка ролей, статуса и лимита — уже под
  ним, следующими операторами: `backend-schema.md`, «замок и чтение другой — двумя операторами»); (2) `team_members`;
  (3) обращения — `team_join_requests`, `team_invite_links`, `captaincy_transfers`, `team_captaincy_claims`. Порядок
  «обращение раньше команды» запрещён (`accept` ∥ `disband` дали бы `40P01`): сценарий по id обращения сначала находит
  его команду чтением без замка, затем берёт замок команды, затем — обращение (и перепроверяет, что оно той же команды и
  ещё открыто). Сценарий игрока по нескольким командам (удаление аккаунта, смена города) — строки `teams` по
  возрастанию `id`. `identity/intx` — после замков `teams` (порядок «`teams` → `users`»). Порт `teams.city_captaincy`
  читает без замков (единственность держит индекс `teams_one_per_captain_per_city`).
- **Тексты — никогда в события, аудит и логи (спека §3.15, Р38).** Название, описание, сообщение заявки, прежние
  названия — ни в `outbox`, ни в `audit_log` (`before`/`after` — коды и нетекстовые значения: формат, лимит, пороги,
  цвета, статус, `fields` — имена полей), ни в журнал. Код ссылки — тоже: в базе только `code_hash` и `code_enc`.
  Дата рождения и возраст чужого человека — никогда наружу, только признаки (`too_young`, `too_old`, `age_unknown`,
  `fits_age`).
- **Единый 404.** Несуществующая команда, чужое или не найденное обращение — тот же `404 teams.not_found` (то же тело и
  заголовки, та же работа с базой на каждой ветке); недействительный код ссылки (нет, отозван, истёк, погашен, команда
  не `active`, неверная форма) — один `404 teams.invite_invalid`; модератор чужого города в админке —
  `404 teams.not_found`.
- **Ленивое истечение (R3).** `pending` с `expires_at <= now` читается как `expired` (списки; принятие —
  `409 teams.request_closed`; превью ссылки — `404 invite_invalid`). Сценарий, создающий новое обращение пары, под
  замком команды сперва переводит просроченное открытое в `expired`, иначе `team_join_requests_open_key` не пустит новое
  (`23505` → `500`). У истёкшего `decided_at = expires_at` везде (решение контроллера, раунд 1 Task 7): ленивое чтение
  (`requestRows`), `ExpireStaleOfPair`, роспуск (`CloseOpenRequests`), подписчик удаления аккаунта. Событий
  ленивое истечение не публикует; остаток раз в сутки закрывает сверка `teams.reconcile` — с событием `expired`.
- **Скрытые места не держат (R9, Р48).** Человек в периоде удаления (`identity_read_users.hidden`) не виден в составах
  ни одной роли, не входит в `hidden_count`, `active_count`, `recruiting` и лимит; отмена удаления возвращает его даже
  сверх лимита (никого не выкидываем, у капитана `over_limit`), новое принятие при `активных не скрытых >= roster_limit` —
  `409 teams.roster_full`. Правило одно — счёт «активные не скрытые» (`teams_read_teams.active_count` считает так же).
- **Права ролей БД (R22, R5 плана 2; `platform/grants/grants.sql`, страж `TestTeamsGrants`)** — таблица в спеке §5.3.
  `DELETE` — только `worker` на `team_captain_consents`; `worker` на `teams` — колоночный `UPDATE` (статус, пауза, архив,
  капитан, вице, версия — не название и не настройки); код ссылки (`code_hash`, `code_enc`) не видят ни `admin`, ни
  `worker` — у обоих на `team_invite_links` колоночные `SELECT` и `UPDATE (revoked_at)`; `worker` передач и запросов не
  создаёт, `admin` не создаёт запросов. Новое право — веткой (или парой колоночного блока `colgrants`) там же и случаем
  в `TestTeamsGrants`.

## Команда (Task 5)

- **Устройство.** Корень `teams` — `Service`, `Deps`, ошибки-значения (`service.go`), события (`events.go`),
  `ParseConsent` (`consent.go`, `API_TEAMS_CAPTAIN_CONSENT`), порт `CrestEntitlement` и `NoCrest()`. Сценарии —
  `internal/app` (корень не импортирует: сигнальные ошибки, `*domain.FieldError`, `*app.TooSoonError` → коды в
  `clientError`; правило поля — `422 validation.failed` по `body.<поле>`, срок — `available_at`). SQL — `queries/` →
  `internal/store/teamsdb` (элемент `teams` в `sqlc.yaml`, без общего `querier.go`). Посев и замки тестов —
  `teamstest` (`SeedCity`, `SeedUser`, `SeedPermit`, `SeedRestriction`, `SeedProfile`, `SeedTeam`, `SeedMember`,
  `SeedConsent`, `SeedRequest`, `SeedLink`, `SetStatus`, `Born`, `HoldTeam`, `WaitLockWaiters`).
- **Форма сценария над командой.** До транзакции — город команды (`TeamCity` без замка) и `geo.City` (город не виден —
  `404 teams.not_found`; у создания — `403 forbidden_role`). Затем одна `db.InTx`: `LockTeam` → `TeamState` → роль по
  `captain_id`/`vice_captain_id` (не член — `403 forbidden_role`: команда видна всем) → статус → версия → правила →
  запись `version + 1` → события в той же tx → карточка `ReadTeams` в той же tx. Порядок проверок у правки — роль,
  статус, версия, поля (повтор роспуска на архивной — `team_not_active`, а не `version_conflict`).
- **Создание.** Город — `identity_read_users.city_id`; флаг (`flags.NewStore(tx).Enabled`, R7), допуск
  (`identity_read_captain_permits`), санкция (`identity_read_restrictions`), место капитана — под транзакцией; гонка
  ловится индексами (`23505` `teams_city_name_key` → `name_taken`, `teams_one_per_captain_per_city` →
  `captain_elsewhere_in_city`; `uniqueToCode`), не замком. slug — `claimSlug` (до 50 кандидатов; свой прежний slug при
  переименовании назад занимается снова, без суффикса).
- **Согласие капитана (R6, поправки 1, 5).** Строка журнала пишется, только если капитан взрослый
  (`identity_read_users.adult`; возраст неизвестен — не взрослый) и текущая версия непуста; тогда версия обязательна
  при любом `visible` (`422 required`: `body.captain_visibility` у создания, `body.text_version` у
  `setTeamCaptainVisibility`), `visible: true` не текущей версии — `422 consent_outdated`, `visible: false` — с
  присланной. Ник постороннему — только `domain.CaptainVisible` по последней строке пары и не в периоде удаления; член
  видит капитана всегда (кроме периода удаления), сам капитан — себя. `organizer` — у строки капитана всегда, позиция,
  номер и дата — капитану и вице и не у скрытого. Поля «только капитану» — роль по активному членству смотрящего (в
  распущенной команде ролей нет ни у кого).
- **Правка.** Описание чистит сервис (`CleanDescription`, пусто — `NULL`); лимит — `RosterLimitOK` по активным не
  скрытым; пороги раз в сутки — `thresholds_changed_at` пишется только при их изменении; `no_longer_eligible` — только
  при смене порогов, из активных не скрытых, без капитана и вице. Ничего не изменилось — без записи и события.
- **Переименование** (`classifyName`/`writeName`, общие с админкой): та же хранимая форма — без записи (и при
  исчерпанной квоте); тот же ключ уникальности и тот же непустой скелет `domain.Respelling` (буквы и цифры любой
  письменности: ключ `normalize_text` у греческого, CJK, `і` пуст или частичен) — исправление (`RespellTeam`:
  `version + 1`, `renamed`, без квоты, `renamed_at` и slug прежние); иначе квота 90 дней, `claimSlug`,
  `renamed_at = now`. Правило поля — раньше квоты.
- **События** — только id и коды: `created {team_id, city_id, captain_id}`, `updated {fields, source: team}`, `renamed
  {source}`, `disbanded {archive_reason}`, `member_joined {user_id, path}`, `member_left {user_id, status, reason}`,
  `vice_changed {from, to}`; golden — `testdata/*.golden.json` (`-update`, затем prettier).

## Состав и видимость (Task 6)

- **Состав (`Members`, R21, Р48).** Строки — `RosterMembers` (активные не скрытые, кроме капитана, по нику;
  `is_public` — только `players_read_profiles`, своей копии условий нет). Посторонний (не активный член) — публичные
  с ником, ролью и id, прочие — числом `HiddenCount`; член — все; капитан и вице — плюс `Details` (позиция, номер, дата
  вступления; `false` — этих полей в ответе нет). Человек в периоде удаления не виден и не считается нигде; распущенная
  команда — пустой состав, капитан — как в карточке. Город команды не виден (страна выключена) — `404 not_found`, как у
  карточки: `cityVisible`/`visibleTeam` у состава, правки члена, удаления и выхода (ревью раунда 1, m2).
- **Правка члена, удаление, выход** — под замком команды (`LockTeam` → `team_members`). Цель — активный **не скрытый**
  член (скрытого не видно никому — `404 not_found`); выход сам — любое активное членство. Номер — `23505
  team_members_shirt_key` → `409 shirt_number_taken`; номер ушедшего свободен (индекс — по активным). Код причины
  удаления (`TeamRemoveReason`) — только в событии `member_left {status: removed, reason}`: колонка `leave_reason`
  хранит `removed` (CHECK). Ушёл или удалён вице — `setVice(nil)` в той же tx (`version + 1`, `vice_changed`), затем
  `member_left` с новой версией. Распущенная — `409 team_not_active`; пауза — можно (Р60). Капитан неархивной команды
  не выходит (`409 captain_cannot_leave`).
- **Списки.** Запрос страницы отдаёт id и ключи курсора, карточки — `ReadTeams` одним запросом (порядок — по id
  страницы). Город — `CityTeamPage`: `active` и `paused`, курсор `page.EncodeKeyset` (`teams.city(name_normalized,id)`,
  `string, uuid`), `recruiting` — `active` и активных не скрытых меньше лимита, `fits_my_age` — тот же предикат, что
  `domain.FitsAge` (возраст — `ViewerAge` из `identity_read_users`); невидимый город — пустая страница. «Мои» —
  активные членства, кроме `archived`. История — все членства, курсор page v1 `(joined_at, id)`; роль в истории —
  `captain`, если игрок капитан команды сейчас, `vice` — у активного вице, иначе `member` (прошлые роли не хранятся).
  Команда в невидимом городе в списки не попадает (карточку без города не собрать): у истории — фильтром в `MyHistory`
  (`geo_read_city_settings.country_enabled`), чтобы страница не пустела при живом курсоре; у «моих» — пропуском после
  geo (страниц нет). Пауза в «моих» и в списке города — со статусом `paused`.

## Вступление (Task 7)

- **Устройство.** Сценарии — `internal/app/{link,invite,request,join}.go`, SQL — `queries/{links,requests}.sql`;
  перешифровка кодов — пакет `teams/rekey` (`Run(ctx, Deps{Pool, Ring, Log}, dryRun)`, команда `api teams rekey` —
  Task 9). Посев — `teamstest.TestRing`, `SeedLinkCode` (настоящий код под кольцом), `SeedInvitation`, `SeedRequest`,
  `InviteAAD`. Списки обращений принимают `status` (`""` — все; контракт — параметр `status`), курсор page v1
  `(created_at, id)`.
- **Одна функция условий (`joinLocked`, спека §3.7, §12)** — под уже взятым замком команды на всех путях (ссылка,
  заявка, принятие приглашения и заявки, встречные обращения Р55): статус (`CanDecideOpen` у решения по открытому,
  иначе `CanCreateRequest`; R10) → флаг (R7) → уже член → `domain.Ineligibility` (возраст на сегодня) → при вступлении
  лимит по активным не скрытым (R9) → членство и `member_joined {path}`. Создание заявки — те же проверки без лимита.
  Приглашение капитаном возраст и профиль **не** проверяет (Р46): ответ не должен быть оракулом возраста.
- **Обращение по id** — `RequestRef` чтением без замка (команда) → `LockTeam` → `LockRequest` (§3.16; страж
  `TestAcceptVsDisband`). Повтор «принять» уже принятого — текущее членство раньше лимита (Б-04). Адресат в бане или
  периоде удаления капитану и вице не виден: нет в списках, `accept`/`decline`/`cancel` — `404 not_found` раньше условий
  вступления; `account_restricted` получает только сам игрок о себе (поправка 2). Новое обращение пары — после
  `ExpireStaleOfPair` (R3); повтор после отказа — 7 дней от `decided_at` последнего `declined` того же вида
  (`TooSoonError` → `available_at`). Пустое сообщение — `NULL`; текста сообщения нет в событиях. Вступление по ссылке
  (уже член или `direct`) закрывает свою открытую заявку игрока `accepted` с `join_decided` (ревью I1): иначе капитан
  «принял» бы её позже и вернул ушедшего.
- **Код ссылки (R18).** В базе — `code_hash` (sha256 кода) и `code_enc` (`Seal`, aad `app.LinkAAD` =
  `teams.invite:<team_id>`), открытого кода нет нигде (база, события, журнал, тексты ошибок). Чтение под старым ключом
  перешифровывает в своей `db.InTx` условным `ResealLink` (hash и ключ прочитанные): 0 строк — ссылку перевыпустили,
  перечитать (`rekey` — `Skipped`); ключ ушёл из кольца — `404 invite_invalid` и запись журнала с `team_id`, `key_id`.
  Недействительный код на превью — один `ErrInviteInvalid` на все случаи; вступление по ссылке на паузе —
  `team_not_active`, распущенной — `invite_invalid`.
- **События обращений** — `join_requested {request_id, user_id, source}`, `join_decided {decision, reason}`
  (`accepted`, `declined` с кодом, `withdrawn`, `expired`), `invited {invitation_id, user_id, invited_by}`,
  `invitation_decided {invitation_id, user_id, invited_by, decision}` (`accepted`, `declined`, `cancelled`, `expired`;
  `invited_by: null` — позвавшего нет); версия агрегата — текущая версия команды (обращения её не меняют). Роспуск, архив
  и удаление аккаунта закрывают обращения без `join_decided|invitation_decided`.

## Порты и подписчик (Task 8)

- **`teams.city_captaincy`** (`captaincy.go`, `CityCaptaincyCheck()`): `CaptainBlocksCity` в транзакции вызывающего
  (подача заявки — `api`, решение — `admin`), без замков; препятствие — капитан неархивной команды города, кроме паузы
  `captain_permit_revoked` (Р50). Прод-сборки `cmd/{api,admin-api}/captaincy_prod.go` — `players.ProfileCompleteCheck()`
  и `teams.CityCaptaincyCheck()`; `UnavailableCheck` в прод-сборках больше нет, e2e-сборки (`wf_e2e`) — без изменений.
- **`teams.related`** (`related.go`, `RelatedAccess()`): один запрос `RelatedFacts` — общий активный состав
  неархивной команды или смотрящий — капитан/вице неархивной команды с открытой непросроченной заявкой игрока
  (`kind = request`, любой `source`; приглашение карточку не открывает, Р47). П10 применяет порт (R5), fail-closed:
  игрок не `adult` (возраст неизвестен — тоже) и смотрящий не доказанно несовершеннолетний (`age_years IS NULL OR
  adult`) — `core`, иначе `related`. Срок заявки — `now()` транзакции (порту часы не передаются). В `players.Deps`
  порт подключает Task 9 (`cmd/api/main.go`).
- **Подписчик `teams.members`** (`subscribers`, ключ `event_inbox` — не менять) на `identity.user_deleted`
  (`EveryEvent`, регистрация — `workerhost.Subscriptions`) → `app.AccountDeleted` в транзакции доставки под ролью
  `worker`: команды его активных членств и открытых обращений — `LockTeam` по возрастанию id, роль перечитана под
  замком — где он капитан, не трогается (ведёт `teams.captaincy`); членство — `left/account_deleted` (0 строк — уже закрыто:
  удалён из состава раньше, повтор), вице — снят (`version + 1`, `vice_changed`), `member_left`, команда на паузе
  `captain_deleted`/`captain_banned` — пересчёт сразу (`recomputeCaptainless`: ушёл последний — авто-архив; m1 волны 3
  плана 2); затем его открытые
  обращения — `cancelled/account_deleted` (просроченные — `expired`), сообщения всех его заявок — `NULL`, журнал
  согласий по командам, где он не капитан, — `DELETE`. Стражи — `TestUserDeletedSubscriber`, `TestUserDeletedVsRemove`
  (членства раньше команды — `40P01`).

## HTTP (Task 9)

- **Ручки** — `teams/httpapi` (`teams.go`, `members.go`, `links.go`, `requests.go`, `captaincy.go`, `city.go`) на `teams.Service`, без логики домена:
  тело → вход сервиса (R4: `null` — `nil`, очистить), ответ → схема (`Details=false` — без позиции, номера и даты;
  срезы — `[]`, не `null`), ошибки сервиса — как есть (коды и 422 по полю переводит `clientError` корня). Нулевой
  `Handler` — 501 на все 43; временных списков заглушек нет (`TestNoStubOperations` строгий).
- **Статусы и заголовки.** `TeamJoinOutcome` (`inviteToTeam`, `joinTeamByInvite`, `requestToJoinTeam`) — `201`, если
  `Created`, иначе `200` (Р55); `createTeam` — `201` и `Location` (повтор по ключу отдаёт его же — `savedHeaders`);
  `Cache-Control: private, no-store` у каждого ответа с телом, `no-store` — у `issueTeamInviteLink`/`getTeamInviteLink`
  (тело выпуска не хранится в `idempotency_keys` — `x-idempotency: no-store`, повтор — `409 replay_unavailable`).
- **Код ссылки** — на вход только заголовком `X-WF-Invite-Code` (превью, анонимно, лимит `team_invite_preview` по IP
  гостя: за BFF — `X-WF-Client-IP`) и телом `joinTeamByInvite`; в журнал запроса и ошибок не попадает (страж
  `TestTeamsInviteCodeNotLogged`). Адрес ссылки — `/t/<slug>#invite=<код>`: код во фрагменте, браузер не шлёт его на
  сервер веба (CDN, хостинг, Referer, кэш); его читает клиент.
- **Язык.** `Accept-Language` объявлен только у `createTeam` и `setTeamCaptainVisibility` — язык текста согласия в журнале
  (`i18n.Negotiate`, нет — язык страны города); прочим — `""`: название города в ответах teams всегда на языке страны.
- **Сборка** — `cmd/api`: `newTeams` (тот же `geo.Service`, `API_WEB_PUBLIC_ORIGIN`, кольцо `API_TEAMS_INVITE_KEYS` и
  `teams.ParseConsent(API_TEAMS_CAPTAIN_CONSENT)` — до базы, негодное — отказ старта), `newPlayers` с
  `CardAccess: teams.RelatedAccess()`; команда `api teams rekey [--dry-run]` (`teams/rekey.Run`, итог — `printTeamsRekey`,
  нечитаемые — код выхода 1). Сквозные тесты на сборке процесса — `cmd/api/teams_test.go` (`!wf_e2e`: порты условий
  капитанства прод-сборки).

## Админка (Task 10)

- **Устройство.** Корень — `AdminService`, `AdminDeps{DB, Clock, Geo, StaffLinks}`, `NewAdmin`, `ErrSelfAction`
  (`admin.go`, `adminError`: `app.ErrForbidden` → 403 `auth.forbidden`, `ErrBadQuery` → 400 `query.q`, прочее —
  `clientError`); сценарии — `internal/app/{admin_read,admin_decide}.go` (`app.Admin` без кольца ссылок: код сотруднику
  не нужен); SQL — `queries/admin.sql` (код ссылки не выбирается никогда: роль `admin` видит у `team_invite_links` только
  `team_id, mode, created_at, expires_at, revoked_at`, R22); ручки — `teams/admin` (`New(svc)`, нулевой — 501;
  запросы «капитан пропал» — `claims.go`); сборка — `cmd/admin-api` `assemble` (`assembly.teams`, `Options.Teams`).
- **Права.** Чтение — `teams.teams.read`, решения — `teams.teams.moderate`; права нет вовсе или сессия не active — 403;
  модератор чужого города — `404 teams.not_found` (карточка и решения; проверка под замком — раньше версии и U5);
  фильтр чужого города в таблице — пустая страница; `can_moderate` — `Grant(moderate) != Deny`.
- **Таблица и карточка.** Поиск `q` — `strpos(name_normalized, normalize_text(NFKC q))` (NUL выбрасывается, невалидный
  UTF-8 и пустая форма — 400 `query.q`), курсор page v2 `teams.admin(name_normalized,id)`; город — `cityView` (название
  на языке страны), город не виден geo — каноническое из `geo_read_city_settings`. Карточка — снимок REPEATABLE READ:
  весь активный состав со скрытыми (`hidden`, Р48), капитан удалён — `deleted` и псевдоним, история slug новыми
  первыми (R16), открытые непросроченные заявки и приглашения числом, `link_active`; возраста нет.
- **Решения** (`moderate`): одна `db.InTx` — `LockTeam` → право в городе → U5 (`StaffLinks.LinkedUser` после замка
  команды; связанная учётка — активный член, скрытый тоже, — `409 self_action`; версия учётки ≠ `st.Version` — 403) →
  версия → действие, событие и аудит (`scope_city_id` = город; `reason_code`, `version`, `status`, `fields` — без
  текстов). Ответ — карточка после коммита. Статус archived — по контракту: архив архивной — 200 без записи (проверка
  раньше версии); очистка и переименование архивной разрешены (карточку распущенной видят все). Очистка — пусто — 200
  без записи; переименование — `claimSlug` (строка истории раньше `teams.slug`), `renamed_at = now`, лимит 90 дней не
  проверяется, то же название — без записи, исправление написания — `renamed_at` и slug прежние, 23505 —
  `name_taken`. Архив — `archiveLocked` (общий с `Disband`): `moderator`, члены `left/team_archived`, обращения
  `cancelled/team_archived`, ссылка гаснет, `disbanded` и `member_left`. Стражи — `TestAdminTeamsScope`, `TestAdminSelfAction` (барьер), `TestAdminForceRename`,
  `TestAdminArchive`, `TestAdminClearDescription`, `TestAdminTeamCard`.

## Капитанство (план 2)

Схема — `0033` (identity), `0034` (README миграций).

- **Статус команды** (R13, Task 4) — только `recomputeLocked(ctx, tx, q, st, now)` (`internal/app/status.go`, функция
  пакета, не метод `App`: её зовут и сценарии, и воркер со сверкой) под уже взятым замком команды. Факты —
  `CaptainFacts` (`queries/captaincy.sql`, один запрос по `identity_read_users`, `identity_read_restrictions`,
  `identity_read_captain_permits`), порядок — `domain.PauseReason`: удалён или в периоде удаления → `captain_deleted`;
  живая строка `login` (не `users.status`: срочный бан истекает раньше чистки) → `captain_banned`; нет допуска в городе
  команды или ограничение `captain` → `captain_permit_revoked`; `away_since` → `captain_away`; иначе `active`. Причина
  изменилась — `SetTeamStatus` (`version + 1`) и `teams.paused {pause_reason}` (и при смене только причины) или
  `teams.resumed`; не изменилась — ничего. `away_since` пересчёт не трогает: «пропал» переживает другую паузу.
  Пауза ничего не закрывает (новых обращений нет — `CanCreateRequest`, открытые решаются — `CanDecideOpen`; заявка с
  карточки при встречном приглашении принимает его и на паузе — F2).
- **Авто-архив** (П9): `domain.Abandoned` — капитан удалён или бессрочный бан (`login` без `until`) и нет других
  активных не скрытых членов → `archiveLocked(abandoned, team_abandoned)` (как роспуск: члены `left`, обращения
  `cancelled/team_abandoned`, ссылка гаснет колоночным `UPDATE (revoked_at)` — код не выбирается). Период удаления —
  не архив (отмена вернёт капитана). `Leave` и `RemoveMember` на паузе `captain_deleted`/`captain_banned` пересчитывают
  статус сразу после ухода (`afterLeave`). `ArchiveTeam` сбрасывает `pause_reason` и `away_since` (F1, CHECK
  `teams_status_paused`).
- **Правка на паузе** (`editable`): `updateTeam` и `renameTeam` — при `active` и `paused/captain_away` (капитан ведёт
  команду); прочие паузы — `409 team_not_active`.
- **Кандидат в капитаны** (Р53) — `candidacy(ctx, q, st, userID)` → `domain.CaptainCandidacy`: `not_member` (не
  активный член или скрыт), `banned` (то же правило `login`), `restricted`, `captain_elsewhere_in_city` (капитан другой
  неархивной команды города — **включая** приостановленную, в отличие от порта `teams.city_captaincy`, Р50),
  `no_permit`. Одна функция для передачи, подписчика, смены города и превью.
- **«Пропал»** — `domain.ClaimBasis`: пауза без капитана → `team_paused`; иначе `captain_inactive` ровно с начала суток
  UTC после `last_active_on + 60 дней` (граница и `available_at` совпадают, Р59). Удалённого капитана нет в
  `identity_read_last_active` — его основание — пауза `captain_deleted`, день активности не нужен.
- **slug** (F4): после 50 кандидатов — запасной `<база>-<6 знаков base36 из id>` (`domain.SlugFallback`), ошибка —
  только если занят и он.
- **Передача** (R9, R10, Task 5; `internal/app/transfer.go`): сценарий по id передачи — `TransferRef` без замка → команда
  видна → `lockState` → `LockTransfer` (той же команды) FOR UPDATE; порядок «передача раньше команды» — `40P01`
  (`TestAcceptVsDisband`). Ленивое истечение `pending` (`expires_at <= now` — `expired`; в базу — `ExpireStaleTransfer`
  при старте новой и `CloseTransfer` при закрытии системой: `decided_at` = срок, `expires_at = NULL`). Принятие:
  выбор о нике (`checkVisibility`, хранится в передаче) → `candidacy`: `not_member` — `transfer_closed`,
  `banned`/`restricted` → `restricted`, `captain_elsewhere_in_city` — `handover_ineligible` без вызова identity;
  только `no_permit` — другая `awaiting_permit` того же города (R4) — `captain_elsewhere_in_city`, иначе
  `Identity.SubmitHandoverApplicationInTx` (город команды): `ErrAlreadyPermitted` — снова `candidacy` и завершение,
  `*intx.HandoverIneligibleError` — его причины и `available_at`, `ErrUserNotFound`/`ErrUserDeleted` —
  `transfer_closed`; `23505 captaincy_transfers_application_idx` (уникальный, одна живая передача на заявку) —
  `captain_elsewhere_in_city`. `Deps.Identity` обязателен: `teams.New` без него — паника (`TestNewWithoutIdentityPanics`);
  в тестах модуля — `teamstest.Identity` (порты разрешают всё).
- **Одна точка смены капитана** — `completeTransferLocked` (`complete.go`, функция пакета): вице-принимающий снят →
  `SetCaptain` (`away_since` и пауза `captain_away` снимаются; `23505 teams_one_per_captain_per_city` —
  `errCaptainElsewhere`) → удалённый прежний капитан — `left/account_deleted` (журнал его согласий здесь не трогается:
  у `api` нет `DELETE`, стирает подписчик `teams.captaincy` на `user_deleted`) → `accepted` → выбор из передачи в журнал (`transfer` или `claim`) → открытый
  запрос — `withdrawn/captain_changed` → `captain_changed {from, to, via}` → пересчёт статуса против причины **до**
  смены (снятие `captain_away` публикует он).
- **Закрытие при уходе и архиве** (R12): `afterLeave` (выход, удаление из состава) и `AccountDeleted` зовут
  `closeCaptaincyFor` — передачи к ушедшему `cancelled` (`awaiting_permit` — `intx.ClearHandoverInTx`: пометка снята,
  заявка, созданная передачей, отозвана), его запрос — `withdrawn` (`left_team`, `account_deleted`); `archiveLocked`
  (теперь с `tx`) — все открытые передачи и запросы (`team_archived`, авто-архив — `team_abandoned`) после событий
  роспуска. Стражи — `TestTransfer*`, `TestDisbandClosesCaptaincy`, `TestCaptaincyVisibility`,
  `TestCompleteTransferLocked`, `TestAccountDeletedClosesCaptaincy`, `TestAcceptVsDisband`,
  `TestAcceptVsApproveApplication` (`internal/app`), `TestTransferClientErrors` (корень, коды контракта).
- **События** (спека §9; все — с `team_id`, `city_id`): `captain_changed {from, to, via}`, `transfer_started {transfer_id,
  from, to, source}`, `transfer_decided {transfer_id, from_user_id, to_user_id, status, failure_code}`,
  `captaincy_claimed {claim_id, claimant_id, basis}`, `claim_decided {claim_id, claimant_id, status, close_reason}`,
  `paused {pause_reason}`, `resumed`. Id участников — адресаты для `notify`: новый путь публикации их заполняет.
- **Стражи** пересчёта — `TestRecomputeLocked`, `TestRecomputeAbandoned`, `TestCandidacy` (`internal/app`, роль
  `worker`), `TestUpdatePausedAway`, `TestLastMemberLeavesPaused`, `TestArchivePausedTeam`,
  `TestRequestToJoinPausedWithInvitation`, `TestSlugFallback`.

## Подписчики и сверка (план 2, Task 6)

- **Подписчик `teams.captaincy`** (`subscribers/captaincy.go`, ключ `event_inbox` — не менять; `EveryEvent`, роль
  `worker`, только `tx` доставки; регистрация — `workerhost.Subscriptions` через `Subscriptions(d)`, рядом с прежней
  `teams.members`) на 8 событий identity (R14): `restrictions_changed`, `user_deletion_scheduled`,
  `user_deletion_cancelled` → `app.OnUserChanged` (неархивные команды, где он капитан, по возрастанию id, роль
  перечитана под замком → `recomputeLocked`); `user_deleted` → `app.CaptainAccountDeleted` (то же + `DELETE` журнала
  согласий **по `user_id` без фильтра** — включая архивные и команды, где он уже не капитан: фильтр при гонке двух
  подписок со сменой капитана оставил бы строки навсегда; решение 17.12); `captain_permit_granted` →
  `app.OnPermitGranted`; `captain_permit_revoked` → `app.OnPermitChanged` (команды города); `captain_application_decided
  {rejected}` и `captain_application_withdrawn` → `app.OnApplicationClosed` (`rejected` / `failed/application_withdrawn`;
  `approved` — ничего, доводит `permit_granted`). Пустой id в payload — ошибка доставки.
- **Допуск выдан** (`OnPermitGranted`, Review Focus 1): команды передач заявки (`AwaitingTransferTeams`, чтение без
  замка) ∪ команды игрока в городе — замки по возрастанию id; затем передачи `LockAwaitingTransfers` (только в
  запертых командах) по `created_at` → `resolveAwaitingLocked`: `candidacy` пусто — `completeTransferLocked` под
  `SAVEPOINT` (23505 одного капитана в городе — своя команда принимающего между проверкой и записью — откат к точке и
  `failed/captain_elsewhere_in_city`, не ошибка доставки), иначе `failed` с первой причиной (R15); затем пересчёт команд
  города, где он капитан. Отменённая/закрытая передача не находится — без изменений; допуск не трогается (Р41).
  `identity/intx` не зовётся (кроме `ClearHandoverInTx` в `archiveLocked` при авто-архиве). Стражи —
  `TestRecomputeOnIdentityEvents`, `TestUserDeletedCaptain`, `TestPermitGrantedCompletesTransfer`,
  `TestPermitGrantedStaleTransfer`, `TestApplicationClosedFailsTransfer`, `TestCaptaincyBadPayload`,
  `TestPermitGrantedVsRemove` (передачи раньше команд — `40P01` в порядке «удаление первым»),
  `TestPermitGrantedOwnTeamRace`.
- **Сверка `teams.reconcile`** (R23; `jobs/reconcile.go` — вид, очередь `maintenance`, `ByPeriod` сутки, периодика
  `RunOnStart`, `WorkerDeps{Pool, Log, Clock}`; логика — `app.Reconcile`): сначала `DeleteDeletedConsents` (журнал
  удалённых аккаунтов); затем неархивные команды пачками по `ReconcileBatch` (200) по id, **каждая — своя
  `db.InTx`** (`reconcileTeam`): замок команды → просроченные заявки и приглашения (`expires_at <= now`) — `expired`,
  `decided_at = expires_at`, `join_decided|invitation_decided {expired}` (`DecisionExpired`) → просроченная передача —
  `transfer_decided {expired}` → `awaiting_permit` с уже решённой заявкой (`identity_read_captain_applications`) — тем же
  `resolveAwaitingLocked` → `recomputeLocked`. Ошибка команды — строка журнала (`team_id`, ошибка) и `Failed`, дальше;
  отмена ctx — ошибка наружу. Итог `ReconcileReport{Teams, Changed, Archived, Expired, ConsentsDeleted, Failed}` —
  в журнал задачи. Регистрация — `workerhost` (`realWorkers`, `periodicJobs`), периодика — и `cmd/admin-api`
  `riverConfig`, вид — `queue.WorkerKinds`. Стражи — `TestReconcile`, `TestReconcileCanceled`, `TestReconcileEmpty`
  (`internal/app`), `TestReconcileWorker`, `TestReconcileArgs` (`jobs`).

## Запрос «пропал» и решения (план 2, Task 7)

- **Устройство.** Сценарии — `internal/app/{claim,resume,admin_claims}.go`, SQL — `queries/claims.sql`; корень —
  `Service.{Claim,WithdrawClaim,Resume}`, `AdminService.{ListClaims,ApproveClaim,RejectClaim}`, `ClaimNotAllowedError`
  (409 `claim_not_allowed` + `available_at`), `ErrClaimExists`, `PermDecideClaims` (`teams.captaincy.decide`); событие
  `teams.captaincy_claimed {claim_id, claimant_id, basis}` (версия команды не меняется).
- **Запрос** (R16): одна `db.InTx` — замок команды → `archived` — `404` → роль (`claimantRole`: не капитан; активный не
  скрытый член; вице есть — только он; вице скрыт или в живом бане `login` — отсутствует (`viceAbsent`, правило
  `CaptainFacts`, не `users.status`): любой такой член, кроме него; иначе `403 forbidden_role`) → основание
  `claimBasis` (пауза без капитана — `team_paused` без чтения активности; иначе `identity_read_last_active` → `domain.ClaimBasis`; нет строки — удалён,
  нулевой день) → открытый есть — `claim_exists` (и 23505 `team_captaincy_claims_open_key`) → выбор о нике
  (необязателен; дан — правила `checkVisibility`, хранится в `consent_*` запроса, язык — страны города). День визита —
  никуда, кроме `domain.ClaimBasis`: наружу только начало суток (Р59). Отзыв — заявитель (чужой — `404` до транзакции),
  `pending` → `withdrawn` без `close_reason`, `claim_decided`. Порядок замков у сценариев по id запроса — `ClaimRef` без
  замка → `LockTeam` → `LockClaim` (стражи `TestWithdrawClaimVsDisband`, `TestApproveClaimVsArchive`, оба порядка).
- **`resumeTeam`** (R18): только капитан, `archived` — `team_not_active`; флага нет — карточка без записи; иначе
  `ClearAway` (флаг и пауза `captain_away` одним оператором — CHECK `teams_away`, версию не трогает) → `recomputeLocked`
  против причины до снятия (статус, версия и `resumed` — только пересчётом; другая пауза остаётся).
- **Решения** (R17, `decideClaim`): право `decide` (нет вовсе — 403) → `ClaimRef` → одна `db.InTx`: `LockTeam` → право
  в городе (чужой — `404`) → U5 (`checkSelf`) → `LockClaim`, не `pending` — `request_closed`. Одобрение: просроченная
  передача — `expired`, открытая — `transfer_exists`; передача `pending` от **текущего** `captain_id` (удалённого —
  тоже) к заявителю (`source = claim`, `claim_id`, выбор о нике из запроса, 7 дней), `approved` с подписью, события
  `claim_decided`, `transfer_started {source: claim}`, аудит `teams.claim_approved {claim_id, transfer_id, version}`.
  Отказ: код вне `TeamCaptaincyClaimRejectReason` — 400 `body.reason_code` до транзакции; `rejected`, `reject_reason`,
  аудит `teams.claim_rejected {claim_id, reject_reason}`. Капитана меняет только принятие передачи в `api` (Р52).
  Принятие без тела берёт выбор из передачи (устаревший `visible: true` — `consent_outdated`).
- **Список** — `teams.teams.read`, скоуп в SQL (`all_cities`/`city_ids`), фильтр города или команды вне скоупа — пустая
  страница; `pending` — `(created_at, id)` старые первыми, курсор `teams.claims.pending(created_at,id)`; решённые
  (`status`) — `(decided_at DESC, id DESC)`, `teams.claims.decided(decided_at,id)`; `team_name` — `display_name`,
  роль заявителя — по команде сейчас. Стражи — `TestClaim*`, `TestWithdrawClaim`, `TestResume`, `TestAdminClaims*`,
  `TestAdminApproveClaim`, `TestAdminRejectClaim`, `TestClaimThenTransferFlow` (`internal/app`), `TestClaimClientErrors`
  (корень).

## Смена города (план 2, Task 8)

- **Устройство.** `internal/app/city.go`, SQL — `CityChangeTeams`, `SetAway` (`queries/captaincy.sql`); корень —
  `Service.{PreviewCityChange,ChangeCity}`, `ErrCityChangeNeedsChoices`, `ErrChoiceUnavailable`, `CityFieldError`
  (`query.city_id` у превью, `body.city_id` и `body.captaincy_choices` у смены; `enum` — города нет или страна
  выключена, ответ вне списка; `conflict` — лишний или повторный `team_id`). `identity.city_not_found` операции teams не
  отдают; `ErrUserNotFound`/`ErrUserDeleted` identity — `401 auth.unauthenticated`.
- **Порядок `ChangeCity`** (R19): geo до транзакции → одна `db.InTx`: замки `CityChangeTeams` по возрастанию `id` → город
  игрока и его команды в нём перечитаны **под замками** (две вкладки: вторая видит новый город) → тот же город — ответы не
  нужны и не применяются → проверка **всех** ответов → записи → `ChangeCityInTx` (после замков команд). Порядок отказов:
  нет ответа на команду или её замок не взят (капитаном стал после чтения набора) — `needs_choices`; лишний или
  повторный — 422; вице нет или `candidacy` с причинами (не член, скрыт, забанен, без допуска, капитан в городе) и 23505
  при записи — `choice_unavailable`.
- **Превью.** `vice: null` — вице нет или он в периоде удаления (`hidden`: в составе его не видит никто, Р48);
  забаненный вице остаётся с `available: false`.
- **Действия.** `stay_remote` — ничего; `pause` — `away_since = now` и `recomputeLocked`; `transfer_to_vice` —
  `cancelTransfersOfTeam` и `completeTransferLocked` с передачей без id (`tr.ID = uuid.Nil`: строки нет, закрывать и
  публиковать `transfer_decided` нечего), `via = city_change`, без строки журнала согласий (Р43).
- **Передачи к игроку** (Р42, решение 28.12). `awaiting_permit` и её заявку смена города не трогает, в превью их нет,
  ответа не нужно; но замок команды такой передачи `ChangeCity` берёт (вместе со своими, до `ChangeCityInTx`): под ним же
  идёт любой `intx.ClearHandoverInTx`, поэтому открытой заявки в прежнем городе не остаётся в обоих порядках (не закрыто:
  игрок принял передачу между чтением набора и замками, и её тут же отменили).
- **Команд в текущем городе не больше одной** (`teams_one_per_captain_per_city`), список — форма контракта; тесты на двух
  командах снимают индекс в своём клоне (`allowTwoTeams`). Стражи — `TestPreviewCityChange`, `TestChangeCity*`
  (`internal/app`), `TestCityChangeClientErrors` (корень).

## HTTP части 2 (план 2, Task 9)

- **`changeMyCity` → `Me`** (R20): `teamshttp.New(svc, me)`, `MeSource` — ручка `getMe` identity того же процесса; `Me`
  читается **после** коммита смены (до — старый город), при отказе не читается. Без сервиса или `MeSource` — паника
  сборки. Чтение — на ctx без отмены со сроком 5 с: обрыв запроса после коммита ответа не теряет
  (`TestChangeMyCityAnswersAfterCancel`). Сбой самого чтения `Me` — его ошибка при уже сменённом городе; повтор с тем
  же ключом — `409 replay_unavailable`.
- **Ответ решений админки** (`moderate`, `decideClaim`) — то же чтение после коммита без отмены, `rereadTimeout`
  (`TestTeamsDecisionAnswersAfterCancel`, `internal/httpapi/admin`).
- **Сборка** — `cmd/api` `newTeams`: `identity/intx` на том же пуле, клиенте River (`run` создаёт его один раз — и для
  `buildIdentity`) и `captainChecks()`, что у ручек identity (`TestCaptainChecksProdBuild`); отказ `intx.New` — отказ
  старта. `internal/httpapi/public` импортировать `identity/intx` не может (archtest): там сервис настоящий, кроме
  `ChangeCity` (`nostubTeams`).
- **Коды.** Причину вне перечисления (`claimTeamCaptaincy`, `rejectCaptaincyClaim`) и ответ вне списка
  (`changeMyCity`, поле `body.captaincy_choices.0.choice`) отвергает валидатор — `400`; `422` сервиса до клиента не
  доходит. Пустой `captaincy_choices` у капитана — `409 needs_choices`, у не капитана — `200`. Аккаунт удалён, а сессия
  ещё в кэше — `401` сценария; забаненный вице с сессией в кэше — `403 forbidden_role`.
- **Стражи** — `TestTeamsCaptaincyHTTP` (каждый код `x-error-codes` десяти операций получен на настоящем сервисе),
  `TestChangeMyCityReturnsMe`, `TestTeamsAbsentViceHTTP`, `TestTeamsCaptaincyIdempotent`, `TestTeamsCaptaincyFullFlow`
  (`cmd/api`), `TestAdminClaimsHTTP` (`internal/httpapi/admin`), `TestAdminClaimsWired`, `TestAdminArchiveClosesHandover`
  (`cmd/admin-api`).

## Соседям: матчи (план matches 1, Task 3)

- **`teams/intx.HoldTeamInTx`** (`internal/app/hold.go`, SQL — `queries/intx.sql`; пара `{"matches", "teams"}`) — команда
  матча в транзакции вызывающего: `ShareTeam` (`FOR SHARE`) отдельным оператором, затем `HoldTeamFacts`. Одним оператором
  нельзя: бан и период удаления лежат в таблицах identity и пришли бы из снимка до ожидания (`TestHoldTeamSeesViceBanned`;
  статус и пауза — в самой строке команды, их база перечитывает, поэтому `TestHoldTeamVsPause` этой ошибки не ловит). Два
  матча одной команды друг друга не ждут, сценарии teams (`FOR UPDATE`) ждут коммита матча. Роли — `api`, `worker`, `admin`.
- **Кто ведёт матчи — только методы `TeamHold`**, своей копии правила у `matches` нет: `Leader` — `active`: живой капитан или
  живой вице; пауза `captain_away`: живой капитан; прочие паузы: живой вице; архив: никто. `CanCreate` — только `active`.
  `HasLeader` (спека matches §3.9) живость капитана не спрашивает: его бан или удаление доходит до команды паузой, и до неё
  матчи не отменяются. Живой — не в периоде удаления и без действующей строки `login` (правило `CaptainFacts`).
- **`Service.VisibleCaptains`** — ник капитана постороннему: `ReadTeams` и `captainPublic` — те же запрос и правило, что у
  карточки; новое условие видимости — только в `captainPublic`. Больше 100 разных id — ошибка (500), а не обрезанный ответ.
