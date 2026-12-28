---
paths:
  - "apps/admin/src/features/teams/**"
  - "apps/admin/src/test/teams*"
---

# Админка: «Команды» (модуль teams)

Ядро — `admin.md`; спека teams §7.1–§7.3, R16, R17, R21, R23; план teams 1, Task 11 (часть 1). Образец раздела
модерации — `admin-pitches.md`. Часть 2 (вкладка «Запросы капитанства», решения по ним) — план teams 2, Task 10.

## Раздел
- Пункт «Команды» — группа `nav.groups.players` после «Площадок»: `/teams` (`paths.teams`), право `teams.teams.read`,
  значок `kit` (`team` уже у «Игроков»), `g t`; счётчика нет. Карточка — `/teams/$teamId` (`paths.team`). На телефоне
  раздел открыт целиком (не `staff.*`). Модератору сервер сужает до своих городов: чужое — 404 (карточка) или нет в
  таблице.
- Ключи — под `TEAMS_KEY = ['teams']` (`queries.ts`): `list` (фильтр), `card` (id), `claims` (`list` — фильтр, `team` — id
  команды); `useInvalidateTeams()` перечитывает всё после решения. Права — `READ_PERMISSION`, `MODERATE_PERMISSION`,
  `DECIDE_PERMISSION` (`teams.captaincy.decide`) там же. `defaultHandlers` отвечает пустой таблицей `GET /v1/teams` и
  пустым `GET /v1/captaincy-claims` (карточка спрашивает открытый запрос).
- Разделы — ссылки-вкладки `TeamsSections` (`TeamsPage.tsx`; `nav` «Разделы «Команд»», `aria-current="page"`, при
  `teams.teams.read`) над таблицей: «Команды» (`/teams`) и «Запросы капитанства» (`/teams/claims`, `paths.teamClaims`;
  статичный путь важнее `$teamId`). Каркас рисует на `/teams/claims` возврат «Команды» (вложенный адрес раздела).

## Таблица (`TeamsPage`, `TeamsTable`)
- Вкладки `Tabs` — search-параметр `status` (`active|paused|archived`; без него — «Все», первой); город `city`
  (модератору — только `me.city_ids`, остальным — все города; без `geo.cities.read` фильтра нет), поиск `q` — без букв и
  цифр не уходит (`isMeaningfulQuery`: сервер ответил бы 400). Ключи — `KEYS` в `search.ts` (`FILTER_SEARCH_KEYS`).
- Столбцы «Команда · Город · Капитан · Формат · Состав · Статус», «Открыть: <название>» — карточка. Капитан с удалённой
  учёткой — «Удалённый игрок» (сервер отдаёт псевдоним; `useTeamLabels().player`). Перечисления открытые — незнакомое
  значение «Другое значение».

## Карточка (`TeamPage`)
- «Команда» (статус с причиной паузы или архива, адрес в вебе с копированием, город, капитан, формат, «N из лимита»,
  возраст, цвета, описание, создана), «Открытые обращения» (заявки и приглашения числом, есть ли живая ссылка — код
  сотруднику не показывается), «История адресов» (все slug с датой, текущий — пометкой: R16, прежних названий нет),
  «Состав» (`RosterTable`: ник, роль, позиция — подписи `players.positions`, номер, дата вступления; скрытый член в
  периоде удаления — пометка «Удаляет аккаунт»; возраста нет).
- 404 `teams.not_found` и id не uuid — заголовок «Команда не найдена или вне ваших городов».

## Действия (`DecisionBar`)
- Только при `can_moderate` сервера (`teams.teams.moderate` в городе команды; решает сервер), регион «Действия
  модератора»: «Очистить описание» (если описание есть), «Переименовать» (и у архивной), «В архив» (`actions.archive`;
  кроме архивной). Все — под `DECIDE_KEY` (`['teams','decide']`: пока одно идёт, кнопки `disabled`), `gcTime: 0`,
  после любого ответа — `useInvalidateTeams()`. Перенос фокуса на панель ждёт закрытия окна: карточка может
  перечитаться под ним.
- Окна получают карточку **на момент открытия** (снимок в состоянии `DecisionBar`): уходит её `version`, даже если
  карточка перечиталась (страж `DecisionBar.test` «version — показанной при открытии окна»). Причина —
  `TeamModerationReason` (`MODERATION_REASONS` в `labels.ts`), обязательна. Переименование — название без пробелов по
  краям, 2–40 кодовых точек (`RenameDialog`), иначе ошибка поля. «В архив» — `ConfirmDialog` с вводом названия
  (точное совпадение, регистр важен) и причиной в `FormProvider`.
- Ответы (`useStaleDecision`, `mutations.ts`): `409 teams.version_conflict` и `404 teams.not_found` — тост по коду,
  окно закрыто, карточка перечитана; `409 idempotency.replay_unavailable` — тост `teams.toasts.outdated`; прочее
  (`self_action`, `name_taken`, правила поля) — текст в окне, введённое цело.

## Запросы капитанства (план teams 2, Task 10; спека §3.12, §7.3, R17)
- `ClaimsPage`/`ClaimsTable`: `DataTable` «Команда · Заявитель · Основание · Причина · Создан» по
  `listCaptaincyClaims` (порядок — сервера), чипы статуса (`CLAIM_STATUSES`, `pending` — по умолчанию, в адрес не
  пишется), город — `CityFilter` таблицы команд; ключи — `CLAIM_KEYS` в `search.ts` (`FILTER_SEARCH_KEYS`). Строка и
  название команды (`Button variant="link"`, `stopPropagation`) открывают карточку команды. Пусто — «Открытых запросов
  нет».
- `ClaimBlock` в карточке (сбоку, первым): открытый запрос `useTeamClaim` (`team_id` + `status=pending`, `limit=1`) —
  заявитель с ролью, основание, причина (подписи `useTeamLabels().claimBasis/claimReason`, незнакомое — «Другое
  значение»), когда подан; нет запроса — блока нет, ошибка — `ErrorState`. «Одобрить» (окно с последствием) и
  «Отклонить» (`ClaimRejectDialog`, причина `CLAIM_REJECT_REASONS`, обязательна) — только при
  `can(me, DECIDE_PERMISSION, team.city.id)` (страж — `ClaimBlock.test` «decide только в своём городе»); мутации
  `useApproveClaim`/`useRejectClaim` — под `DECIDE_KEY` с `Idempotency-Key`, после ответа — `useInvalidateTeams()`.
  `409 teams.request_closed` — как устаревшее (`useStaleDecision`: тост, окно закрыто); `transfer_exists`,
  `self_action` — текст в окне. Блок исчез, фокус на body — на `h1` карточки (`titleRef`).

## Тесты и моки
- `teamsServer()` (`src/test/teams.ts`): таблица (`city_id`, `status`, `q`, курсор, `scope` — города модератора,
  `holdList` — ворота, `list` — свой ответ), карточка (нет или чужой город — 404), решения меняют `state`, как сервер
  (версия + 1), и пишутся в `seen.decisions` (операция, id, тело, `Idempotency-Key`), `answer[op]` — свой ответ.
  Фикстуры — `adminTeam()` (со скрытым членом и двумя адресами), `OTHER_CITY_TEAM`, `PAUSED_TEAM`, `ARCHIVED_TEAM`.
- Запросы — `claimsServer()` (`src/test/teamsClaims.ts`): список (`status` — по умолчанию `pending`, `city_id`,
  `team_id`, `scope`, порядок сервера, курсор), решения (не `pending` — `409 request_closed`, чужое — 404) в
  `seen.decisions` с ключом, `answer[op]`; фикстуры `adminClaim()`, `OTHER_CITY_CLAIM`, `PAUSED_CLAIM`, `REJECTED_CLAIM`.
- Права: `meTeams` (владелец), `meModTeams` (scoped), `meSupportTeams` (только чтение), `meModNoDecide` (без
  `teams.captaincy.decide`), `meReadAllDecideOwn` (читает все города, решает в своём).
- Снимки — `?shots-fixture=teams` (`src/shots/fixtures.ts`): таблица всех статусов и карточка `/teams/<TEAM_ID>`;
  окно архива — `&shots-click=В архив`; запросы — `/teams/claims`, блок запроса — в карточке `/teams/<TEAM_ID>`.
