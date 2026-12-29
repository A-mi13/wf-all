# Notify, план Н1 — «Каркас и готовые модули»: устройства, входящие, настройки, отправка (FCM и письма), подписчики identity, teams, pitches, players, блок в админке — Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or
> superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

> **Формат — бриф задач, без кода реализации** (решение пользователя 13.10.2026, память `plan-format-brief`). Каждая
> задача: цель, риск, файлы, интерфейсы, поведение, режимы отказа (уровень A), тесты, подсадка, «Done when», «Не трогай».
> Как писать SQL, Go и TS — решает исполнитель по TDD, спеке и `.claude/rules/`. Авторитет: спека → «Решения плана» (R) →
> тексты задач. Где задача расходится со спекой без ссылки на R — права спека, задача — ошибка плана (сообщить контроллеру).

**Goal:** этап Н1 модуля `notify` по спеке (§16): контракт всего модуля; миграции `0038`–`0040`, права, правки `identity` и `teams`; домен
(группы, тишина, сроки, правила писем); запись во входящие по событиям `identity`, `players`, `pitches`, `teams` — 26 видов §4.1–4.2; тексты
ru/en с правами получателя; устройства и удаление аккаунта; отправка через FCM с повторами и запасным письмом без ссылок; входящие и
настройки; блок «Уведомления» в карточке игрока админки.

**Не здесь.** План Н2: все виды §4.3 (матчи), напоминания §3.8, рассылки города и «Позвать город» §3.9, сводка новых команд
(`city_new_teams`), виды задач `notify.city_fanout` и `notify.city_digest`, сквозной сценарий матча. От них здесь — контракт (`getCityCall`,
`callCityToMatch` отвечают `501`), таблица `notification_city_fanouts` и чистые правила (R1). Веб-пуш — спека веба. Живая проверка пуша на
телефоне — раздел «После ключей», код от неё не зависит.

**Architecture:**
- **Слой 9** (`archtest.Layers["notify"] = 9` уже есть). Корень `notify` — `Service`, `AdminService`, коды, порты. Сценарии —
  `internal/app`; чистые правила — `internal/domain` (ни базы, ни часов, ни случайности); тексты — `internal/text`; контракт отправителя —
  листовой `internal/push`, реализация FCM — `internal/fcm`; аргументы задач — листовой `internal/tasks`; sqlc — `internal/store/notifydb`.
  Ручки — `httpapi`, `admin`; фон — `jobs`, `subscribers`, письма — `mail`; посев тестов — `notifytest`. Образец — `teams`.
- **Два независимых шага.** Подписчик пишет запись и задачу в транзакции доставки; всё, что зависит от «сейчас» (настройки, тишина, живость
  повода, имена), решает задача отправки и перечитывает при каждой попытке.
- **Одна точка записи** — `app.Record`; **одна точка письма** — `app.mailLocked`; **одна точка исхода** — `app.Finish`.
- **Текста в базе нет:** вид, id и коды; заголовок и тело строит `internal/text` для входящих, пуша и письма одной функцией.

**Tech Stack:** Go 1.27 (chi, pgx v5, sqlc, goose, River 0.50), PostgreSQL 18, OpenAPI, React 19 + Vite 8 + TanStack Query, Vitest, MSW.
Новая зависимость — `golang.org/x/oauth2` (токен доступа Google, Task 2).

**Spec:** `docs/superpowers/specs/2026-12-28-notify-design.md` (ред. 3, §0.1 утверждён пользователем 28.12.2026; дальше «спека»). Рабочие
материалы — `.superpowers/sdd/2026-12-28-notify-spec/{input,review-r0,review-r1,plan-review-r0,progress}.md`. Соседний план —
`docs/superpowers/plans/2026-12-28-matches-1-core.md` (дальше «план матчей»; его задачи — `m1а`…`m13`, задачи этого плана в общих таблицах —
`n1`…`n12`, у разделённых — с буквой: `n5а`, `n7в`). СБ — `docs/superpowers/specs/2026-10-01-backend-architecture-design.md`.

**Предусловие старта.** teams 2 слит в `main`; выполнен Шаг 0 плана матчей — он вносит заглушки обоих модулей. Task 1 и 2 — сразу после Шага
0; Task 3 и дальше — после зелёного CI PR-шва матчей (`0035`–`0037` в ветке).

## Global Constraints

- **Правила репо** — `CLAUDE.md`, `.claude/rules/{backend,backend-schema,backend-platform,backend-http,backend-identity,
  backend-teams,contracts,env,admin,admin-ui,admin-identity}.md`; новое правило — `.claude/rules/backend-notify.md` (создаёт Task 5а;
  остальные сдают свой раздел текстом в отчёте, вписывает контроллер). TDD: сначала падающий тест; каждый страж — подсадкой через `node
  scripts/plant.mjs … --expect "<имя теста>"`.
- **Риск** (`.claude/agents/wf-implementer.md`): A — Task 1, 2, 4–11; B — Task 3, 12. У задач A исполнитель до первого теста переносит в
  отчёт «Режимы отказа» брифа и дополняет их.
- **Коммиты** — контроллер, по путям: пути и сообщение — в «Коммит» отчёта. В той же папке и ветке идут матчи: их файлы не включать и не
  править. До зелёного CI шва (на GitHub, а не местного прогона) коммитов `notify` нет.
- **Код:** комментарии по-русски, идентификаторы по-английски, LF. Время — `clock.Clock` (`clocktest.Fake` в тестах), id — `id.New()`.
  «Сейчас» приходит в домен параметром.
- **Числа** — один файл `internal/domain/rules.go` (спека §11.3), литералов в других местах нет: тишина 23–8 и 22–8; «не раньше 06:00» и
  «утренний матч — до 10:00»; ночь «Р» 23–6; разброс после тишины 2–12 мин; серия 15 мин; повторы 10, 20, 40… с, потолок 30 мин; письмо
  через 10 мин от первой попытки; брошенная отправка — 2 мин; запрос к FCM 10 с, задача 30 с; `ttl` ≤ 28 суток; больше 50 получателей —
  разброс до минуты; сроки 90, 30 и 90 суток; городские 1 и 3; напоминания и их пределы — для Н2.
- **Приватность.** В `params`, `dedup_key`, `group_key`, аргументах River, `river_job.errors`, журнале, аудите и текстах ошибок — только id,
  коды, числа и время. Ника, названия, текста уведомления, адреса почты, суммы и FID там нет. Тело ответа FCM в ошибку не попадает: он
  повторяет адресата. FID живёт в `push_devices`, в запросе к FCM и в теле запроса регистрации.
- **Транзакции.** Мутирующая ручка — ровно одна закоммиченная `db.InTx`; ответ собирается **внутри** неё, поэтому чтения после коммита (и
  потери ответа при обрыве) у модуля нет (R7). Подписчик пишет только в `tx` доставки, задачи ставит вставляющим клиентом River в ней же.
  Сеть (FCM) — всегда вне транзакции.
- **Запись итога после сети — на ctx без отмены.** FCM ответил «принято», а ctx задачи отменён (остановка воркера, срок 30 с) — отметка
  `sent` пишется на `context.WithoutCancel(ctx)` со сроком 5 с. Иначе повтор отправит второй раз (Review Focus 1).
- **Замок игрока** — `pg_advisory_xact_lock` ключа `notify.player:<user_id>` (запрос `LockPlayer`): счёт серии, вставка отправок, правка
  настроек. Замок и чтение под ним — двумя операторами (`backend-schema.md`). Порядок: замок игрока → `notifications` →
  `notification_deliveries`; у регистрации устройства — свои ключи FID и сессии по возрастанию.
- **Пакет компилируется после каждой записи файла.** Параллельные задачи одного Go-пакета пишут в разные файлы; подсадки в общем пакете — по
  очереди, через контроллера. Чужой красный тест — в отчёт, не в правку.
- **Права ролей БД** — `platform/grants/grants.sql` (спека §5.3); тесты — под ролью прода (`dbtest.NewPoolsAs`): ручки — `api`, фон и
  подписчики — `worker`, админка — `admin`. Запросы текста идут под **обеими** ролями, `api` и `worker`.
- **Тесты с базой** — на живой схеме: `t.Parallel()`, `dbtest.Main`; гонки — барьером на настоящих замках (`notifytest.HoldPlayer`,
  `WaitLockWaiters`), `-count=5`; `sleep` запрещён. FCM — `httptest`, почта — `mail.Memory`.
- **Прогоны:** только свои пакеты, из `backend/`, `-p 2`, `GOMAXPROCS=12` (память `heavy-runs-half-load`). Полные `./task backend:test`,
  `./task admin:test` — контроллер в воротах общей волны.
- **Кодогенерация и pnpm.** `sqlc generate`, `./task gen` и pnpm — по одному держателю на общую волну **обоих** планов (таблица волн единого
  расписания). Весь SQL модуля пишут Task 5а и 5б: не хватает запроса — в отчёт, а не своей генерацией.
- **`0038`–`0040` замораживаются** коммитом Task 4: не хватает столбца — новая миграция, номер выдаёт контроллер по общей очереди с матчами
  (`0041+`).
- **Ворота контроллера перед ревью** (`CLAUDE.md`): «Done when», `gofmt -l`/`prettier --check` по путям, `git status` против списка.

## Решения плана (R)

| # | Решение | Основание |
| --- | --- | --- |
| R1 | **Чистые правила — на весь модуль, виды — этапа Н1.** Домен знает 11 групп, четыре срочности, утренний матч и таблицу писем целиком; каталог `Kinds()` содержит 26 видов §4.1–4.2 (без `city_new_teams`). Строки §4.3 добавит Н2 вместе с текстом и подпиской: иначе страж «у каждого вида есть шаблон и событие» пришлось бы ослабить. | спека §12 «Каталог» |
| R2 | **`dedup_key` повторяемых поводов — id события, а не `aggregate_version`.** Вступление, выход и удаление из состава версию команды **не меняют** (`teams/internal/app/join.go:201`, `members.go:218`): игрока приняли, исключили и приняли снова при той же версии — вторая запись молча пропала бы. Повтор доставки отсекает `event_inbox`. Где у повода свой id, ключ — он: таблицы в Task 7а и 7б. | §3.1 спеки неверен для `teams` |
| R3 | **Пустой id.** Три события `teams`, записанные до выката teams 2, приходят без `from_user_id`, `to_user_id`, `claimant_id`, `invited_by`: этот получатель пропускается, доставка успешна. Любой другой обязательный id пуст — ошибка доставки, как у соседних подписчиков. | поручение; `teams/subscribers` `decode` |
| R4 | **«Скрыт, забанен, удалён»** — `identity_read_users.hidden` или живая строка `login` в `identity_read_restrictions`, а не `users.status = banned`: срочный бан истекает раньше чистки. Одно условие в одном запросе, им пользуются запись, отправка и письмо. | правило `teams` `CaptainFacts`, `backend-identity.md` R42 |
| R5 | **Кто совершил действие.** В событиях `teams`, `pitches`, `players` поля `by_user_id` нет — оно только у матчей. Исключения записаны в столбце «Кому» (принявший, распустивший капитан, новый капитан). Остаток: капитан, снявший паузу, сам увидит во входящих «Команда снова играет» — без пуша. | §3.1 против §4.2 |
| R6 | **Контракт отправителя — листовой пакет `internal/push`** (`Push`, `Sender`, ошибки, `None`, `Memory`), корень даёт псевдонимы и `NewSender(cfg)`. `workerhost` не может импортировать `notify/internal/fcm` (правило `internal` Go), а корень и `fcm` не должны ссылаться друг на друга. | §10 «клиент внутри модуля» |
| R7 | **Ответ мутации собирается в её транзакции** (`RETURNING` и чтения под замком игрока): отдельного чтения после коммита нет, отмена ctx после коммита ответа не портит. | ошибка I8 плана матчей |
| R8 | **Исполнителей подключает Task 10б.** `jobs.AddWorkers`, `jobs.Periodic` и `subscribers.Subscriptions` вызывает реестр воркера с Шага 0; как только в них появится вид или подписка, краснеют `TestWorkerKinds`, `TestPeriodicSameInBothBinaries`. Поэтому Task 7–9 пишут исполнителей и подписки с конструкторами и тестами, но возвращаемые списки не трогают; включает всё разом Task 10б. | стражи `workerhost` |
| R9 | **В Н1 три вида задач:** `notify.push`, `notify.sweep` (только брошенные отправки), `notify.cleanup`. `city_fanout` и `city_digest` — Н2: вид без исполнителя красит `TestWorkerKinds`. | §10 говорит «пять» |
| R10 | **Захват отправки.** Под замком игрока строка устройства берётся, если её нет **или** она в состоянии `sending` и при этом есть `error_code` либо `last_attempt_at` старше 2 минут. `sent` и `failed` не берутся **никогда**, сколько бы времени ни прошло. Свежая `sending` без кода — кто-то шлёт прямо сейчас: задача откладывается на минуту. Так задача, возвращённая рескьюером, не дублирует задачу обхода, а телефон, принявший пуш, не получает его второй раз, пока другой ждёт повтора. | §3.4, ревью r1 N1, ревью плана I1 |
| R11 | **Ссылок в письмах Н1 нет.** Страниц настроек и объектов в вебе нет, а `/t/<slug>` — приглашение в команду: капитану она ничего не даёт, а slug — это название, которого ребёнок видеть не должен. Каждое письмо говорит «Открой приложение». `WORKER_NOTIFY_WEB_ORIGIN` заводится и проверяется при старте по §11.1, но в Н1 его никто не читает; ссылки принесёт спека веба. | §3.7 против кода; ревью плана I3 |
| R12 | **Админка — с причиной доступа.** `getPlayerNotificationState` требует `X-WF-Access-Reason` и пишет чтение в журнал (`notify.state_read`), как карточка, в которой стоит: тишина, устройства и время уведомлений — персональные данные. Экран причину уже знает. `404` — тот же `players.not_found`. | §7 молчит; правило `players` |
| R13 | **Тело настроек.** `quiet_hours` — целиком (`enabled`, `from`, `to` вместе), прочие поля независимы. Согласие пишет язык из `Accept-Language`, без него — `users.locale`. Строка журнала — когда меняется значение или версия текста, не на каждый повтор. | §3.6, §6.1 |
| R14 | **Пустая серия.** Заявки уже разобраны, а запись осталась: текст «Заявки в «Быки» разобраны», а не «0 заявок ждут». Отдельный ключ `body_none`. | §3.5 «по текущему состоянию» |
| R15 | **Отменённый сброс 2FA.** Пуш мог уйти раньше отмены, `outcome` тогда не поправить. Подписчик ставит `params.cancelled = true`, запись говорит «Сброс отменён». | §3.5, §9 |
| R16 | **Тексты — на «ты»** (письма `identity` — на «вы»); правило записывает `backend-notify.md`. | §3.5 |
| R17 | **Флаг `notify_push`** заводит `0040`: выключен, `GlobalOnly`. С выключенным флагом письма группы «Аккаунт» уходят с первого дня (Р16 спеки) — это видимое поведение сразу после слияния, поэтому шаг до слияния («Финал», п. 5) обязателен. | §11.2 |
| R18 | **Имя первой версии текста городского согласия** — `2026-12-28` (константа домена). Сам текст зашит в приложение; без него и без Н2 городские группы ничего не шлют. | §3.6, §11.3 |
| R19 | **Причина письма не хранится, а выводится** одной функцией `domain.ReasonNow`: `push_muted` → `ReasonMuted`, группа выключена → `ReasonGroupOff`, иначе `ReasonNoPush`. Ею пользуются и шаг 4 отправки, и сборщик письма. `ReasonPushDisabled` добавляет только шаг 4: письма, поставленные по ней, разрешены и при `ReasonNoPush`. `MailAlways` при живом пуше — тоже `ReasonNoPush`; «Отключить все» гасит и его. | §3.7; ревью плана m1 |
| R20 | **Исход решают строки доставки, а не последний шаг.** Есть пуш `sent` — исход `sent` и письма нет, даже если на повторе группа уже выключена, устройств нет или пришла более новая запись серии; иначе есть письмо — `mailed`; иначе — то, что дал шаг. Правило — в `app.Finish`. Без него поддержка прочла бы «игрок сам выключил» о пуше, который телефон получил. | §3.4; ревью плана m3 |
| R21 | **`Retry-After` длиннее десяти минут** не задерживает письмо: ставим его сразу, как только ясно, что пуш за десять минут не пройдёт, а к FCM до срока не ходим. Будить задачу на десятой минуте, как предлагало ревью, — значит хранить срок FCM ещё одним столбцом. | §3.4 «Письмо не ждёт»; ревью плана m4 |
| R22 | **Вид обязан сказать, что он показывает и кому:** таблица видимости Task 6 и тест, который идёт по `Kinds()`. Вида нет в таблице — красный. Так Н2 и следующие модули не принесут ник или поле в пуш ребёнку незаметно. | §3.5; ревью плана I4 |

## Принятые решения (были «Решить контроллеру»)

Решил контроллер (`progress.md`, 28.12, в том числе по ревью плана r0); исполнитель их не пересматривает.

| Вопрос | Решение |
| --- | --- |
| Порядок задач матчей | `m13` — после контракта `n3` и ключа флага из `n4`; `sqlc` в общей волне 3 — сначала `n5а`, `n5б`, затем `m7`. Внесено в план матчей |
| Причина доступа и журнал у блока админки (R12) | Да |
| Ссылки в письмах (R11) | В Н1 ссылок нет ни в одном письме. Прежнее «кроме команды» отменено: `/t/<slug>` называет команду ребёнку и ведёт на страницу приглашения |
| Ключ повторов — id события (R2) | Да; спеку §3.1 правит Task 4 |
| Письма «Аккаунта» идут сразу после слияния, до включения флага (R17) | Да. Отдельного выключателя писем нет: это новый механизм. Вместо него — обязательный шаг **до слияния** («Финал», п. 5) |
| События `teams` до выката без новых id (R3) | Получатель пропускается; второго пути через `teams_read_transfers` нет |
| Размер задач | 5, 7, 9 и 10 разделены (5а–5б, 7а–7в, 9а–9б, 10а–10б); у 11 — точка отреза `settings.go` |
| §0.1 спеки (И1–И11) | Утверждены пользователем 28.12.2026 |

## Review Focus

Условия, которые спека подразумевает, а §12 не называет. Тест — у задачи-владельца.

1. **FCM принял, воркер умирает.** Ctx отменён между ответом FCM и записью в базу: устройство помечено `sent`, повтор не шлёт второй раз.
   Task 9б (`TestSentSurvivesCancel`).
2. **Одно устройство приняло, второе ждёт повтора.** Повторы — сколько бы их ни было и сколько бы ни прошло времени — трогают только второе;
   `outcome` ставится один раз. Task 9а (`TestCaptureTable`), 9б (`TestTwoDevicesPartial`).
3. **Настройки поменяли, пока пуш ждёт утра.** «Отключить все», выключенная группа, новая тишина, смена города и возраста, выключенный флаг
   читаются при отправке. Task 9а (`TestSettingsReadAtSend`).
4. **Доставка события откатилась после постановки задачи.** Ни записи, ни задачи `notify.push`. Task 7а (`TestInboxRollback`).
5. **Телефон сменил хозяина, пока пуш ждал.** Отложенный пуш прежнего игрока не уходит на чужой вход. Task 9а
   (`TestDeviceMovedWhileWaiting`).
6. **Текст ошибки.** Поддельный FCM кладёт FID и заголовок пуша в тело каждого ответа — ни в `river_job.errors`, ни в журнале их нет. Task 2
   (`TestFCMErrorsHaveNoFID`), Task 10б (`TestNoPrivateDataAnywhere`, на настоящем клиенте FCM).
7. **Настройки сменились между повторами, а один телефон пуш уже принял.** Исход — `sent`, письма нет. Task 5а (`TestFinishRules`), 9а
   (`TestSentWinsOnRetry`).

## Шаг 0 — что нужно `notify` от общих точек сборки

Шаг 0 делает контроллер по плану матчей (таблица «Шаг 0»). Уточнения для `notify` в ней учтены:

- `notify/admin/handler.go` нужен: в контракте admin есть операция модуля; псевдоним `notifyHandler` — указателем.
- `notify/internal/tasks/tasks.go`: `Inserter` с **двумя** методами — `InsertTx` и `InsertManyTx` (подписи `*river.Client[pgx.Tx]`): роспуск
  команды ставит до 50 задач сразу. У матчей в `Inserter` один метод.
- Единственный запрос `notify/queries/locks.sql` — `LockPlayer` (`pg_advisory_xact_lock(hashtextextended(…))`), а не замок строки
  `notifications`: таблицы `0009` удаляет `0040`.
- Пар `IntxPairs` у `notify` нет.

## Единое расписание двух планов

**Этот раздел — единственный источник** порядка волн, держателей и ворот для обоих планов; план матчей ссылается сюда и держит только свои
строки. Меняет его контроллер, здесь. Одновременно работает **не больше четырёх** агентов на оба плана. «→» внутри клетки — следующая задача
начинается, когда предыдущая сдана и есть место.

| Волна | Матчи | `notify` | `sqlc` | pnpm, `gen` | Ворота |
| --- | --- | --- | --- | --- | --- |
| 0 | Шаг 0 | — | контроллер | контроллер | «Done when» Шага 0 |
| 1 | m1а, m2 | n1, n2 | m2 | m1а | контракты; `migrate up → down → up`; `go build ./...` |
| 1б | m1б, m3 → **PR-шов** | досдача и ревью n1, n2 | m3 | m1б | `./task gen` без диффа; `./task backend:test`; `./task ci` — после сдачи n1, n2 |
| 2 | m4, m5а, m5б | n3 | m5б | n3 | части `gen` без `sqlc` — без диффа; `go test ./internal/matches/... ./internal/httpapi/...` |
| 2б | m5б (конец); m13 — после ключа флага | n4: ключ флага → «окно миграций» | m5б | n4 → m13 | `migrate up → down → up`; `./task gen` без диффа; `go test ./migrations/... ./internal/httpapi/...` |
| 3 | m6, m7; m13 (конец) → m11а | n5а → n5б | n5а → n5б → m7 | m13 | `./task backend:test`, `./task admin:test` |
| 4 | m8а, m12 | n6, n7а → n8, n7в | m8а | — | `./task backend:test`, `./task admin:e2e` |
| 5 | m8б, m9 | n9а, n11 → n7б, n10а | m9 | — | `./task backend:test` |
| 6 | m10, m11б | n9б, n12 | m10 | n12 | `./task gen` без диффа; `./task backend:test`, `./task admin:test`, `./task admin:e2e` |
| 7 | финальное ревью матчей | n10б | — | — | `./task gen` без диффа; `./task backend:test`, `./task admin:e2e` |
| 8 | общий PR: волна правок → `./task ci` → PR | финальное ревью `notify` | контроллер | контроллер | — |

- **Каждая волна зелёная сама по себе.** Контракт n3 ключа `notify_push` не содержит; ключ, подписи, строка `feature_flags` и правило
  появляются в одной задаче — n4, поэтому `TestFlagKeysMatchContract` зелёный и после волны 2, и после 2б.
- **Ворота шва (волна 1б).** `./task ci` идёт по рабочей папке, где лежат и незакоммиченные n1, n2 с новой зависимостью в `go.mod`: до
  прогона обе задачи сданы целиком и их «Done when» зелёный. Местный прогон — не доказательство для шва: судят по CI на GitHub, там только
  коммиты шва. Коммиты n1, n2 — после него.
- **Волна 3.** Начинают n5а, m6, m7 и конец m13 — четверо; m11а берёт место m13. m7, пока `sqlc` у `notify`, делает проверку `EXCLUDE` и
  файлы без SQL. m13 никто не ждёт до ворот волны 4.
- **Волны 4 и 5.** Первыми — четыре задачи до «→», остальные две — на освободившиеся места.

**Зависимости `notify`** (что нужно на самом деле; номер волны — только удобный порядок): {n1, шов} → n3 → n4 → n5а → {n5б, n6, n7а, n7в};
{n2, n5а} → n9а; {n5а, n6} → n10а; n7а → n7б; n5б → {n8, n12}; {n6, n8} → n11; {n6, n9а} → n9б; {n7б, n7в, n8, n9б, n10а, n11} → n10б. Самая
длинная цепочка — n3 → n4 → n5а → n5б → n8 → n11 → n10б. **Кода матчей `notify` не ждёт нигде после шва** — только общих файлов и
держателей.

**Общий файл берёт тот, кто готов первым;** второй начинает его после коммита первого. Порядок в таблице выше — ожидаемый, а не
обязательный:

| Общие файлы | Кто их правит |
| --- | --- |
| `cmd/internal/workerhost/*`, `queue/foreign.go`, `cmd/admin-api/maintenance_test.go` | m9, m10; n10б |
| `cmd/api/*`, `internal/httpapi/public/*` (кроме `oapi`) | m11б; n11 |
| `cmd/admin-api/main.go`, `internal/httpapi/admin/*` (кроме `oapi`) | m12; n12 |
| `apps/admin/messages/*`, `apps/admin/src/shots/fixtures.ts` | n4 (подписи флага), m13, n12 — вместе с pnpm |

**Если одна сторона задержалась,** вторая не стоит:

1. **Шов — единственная жёсткая точка:** без него нет ни контракта (n3), ни миграций (`0038` не раньше `0037`). До него — n1 и n2.
2. **Матчи встали после шва.** `notify` идёт по своим зависимостям и занимает их места. n10б **не ждёт** m9 и m10: берёт файлы воркера
   первой, а матчи добавят свои строки поверх (число `len(want)` в стражах прибавляют к текущему). Так же n11 — до m11б, n12 — до m12.
   Ворота волны гоняются на том, что сдано; недоделанная задача лежит в рабочем дереве собирающейся.
3. **`sqlc` у вставшей задачи.** Недописанные `.sql` исполнитель убирает в scratchpad, генерация повторно даёт пустой дифф, держатель уходит
   дальше. То же с pnpm: сам контракт `notify` m13 не нужен, и если n3 или n4 встали, m13 начинает без них. Наоборот — n5б ещё не начата, а
   m7 упёрлась в SQL: держатель идёт m7, n5б — после неё.
4. **Н1 готов, матчи — нет.** После любых ворот ветка пригодна к слиянию (обязательный шаг «Финал», п. 5 — почты стенда и письма — остаётся): операции, которых нет, отвечают `501`, флаг `matches` выключен.
   Общий PR раньше конца матчей — решение пользователя, контроллер приносит ему вопрос со списком готового.

**Окно миграций (n4).** `sqlc` и шаблон тестовой базы читают весь каталог `migrations/`: недописанный файл ломает оба плана. Черновики
`0038`–`0040` — в scratchpad; контроллер предупреждает m5б, исполнитель кладёт три файла одним действием, гоняет тесты миграций и отпускает
окно. Пока окно открыто, m5б не запускает ни `sqlc`, ни тестов с базой.

**Файлы и владельцы `notify`** (остальным задачам модуля — «Не трогай»):

| Файлы | Владелец | Соседство с матчами |
| --- | --- | --- |
| `contracts/**`, `apps/*/src/api/gen/**`, `internal/httpapi/*/oapi/**` | n3, затем n4 (только ключ флага), позже контроллер | m1а — до шва |
| `ratelimit/rules.go` | n3 | m1б — до шва, m12 правит только комментарий |
| `apps/web/messages/*`; `apps/admin/messages/*` | n3; n3 → n4 → n12 | m13 — между n4 и n12 |
| `migrations/**`, `grants.sql`, `ownership.go`, `flags/rules.go` | n4 | m2 — до шва |
| `platform/config/**`, `.env.example`, `render.yaml`, `deploy/server/**`, `backend/go.mod` | n2 | матчи не трогают |
| `internal/app/{app,types,params,person,settings_load,outcome}.go`, `notify/ports.go`, `queries/{record,facts,alive,push,sweep}.sql`, `jobs`, `subscribers`: `Deps` | n5а, позже контроллер | — |
| `notify/{service,admin}.go` (типы и заглушки), `internal/app/types_api.go`, `queries/{devices,inbox,settings,cleanup,admin}.sql` | n5б; тела методов — n8, n11, n12 | — |
| `notifydb` | n5а, затем n5б | — |
| `internal/text/**`, `backend/locales/*` (`notify.*`) | n6; строки писем `notify.mail.*` — n10а | матчи не трогают |
| `internal/app/record.go`, `subscribers/{all,identity,players,pitches,mfa}.go`; `subscribers/teams.go`; `internal/app/alive.go` | n7а; n7б (и строка в `all.go`); n7в | — |
| `internal/app/{push_steps,mail_enqueue}.go`; `internal/app/{push,push_send,sweep}.go`, `jobs/{push,sweep}.go` | n9а; n9б | — |
| `identity/mail_addresses.go`, `notify/mail/**` | n10а | матчи не трогают |
| `jobs/{workers,periodic}.go`, `subscribers/subscribers.go`, документы | n10б | — |
| `docs/{01,02}`, СБ, `design/README.md`, спека `notify` | n4 (СБ §4.1, спека §3.1), n10б (остальное) | m3 — до шва |

## Task 1: Домен — каталог видов, группы, тишина, срочность, серии, повторы, правила писем

**Риск:** A (ночной пуш ребёнку, письмо против воли человека). **Общая волна 1; без базы, `sqlc` и pnpm.**

**Цель:** спека §3.4 (серия, повторы, `ttl`), §3.6, §3.7, §4.1–4.2 (вид, группа, срочность, сроки), §11.3; Р5, Р6, Р9, Р10, Р16; R1, R2,
R18, R19. Правила §3.8–3.9 — только константы.

**Files:** Create `backend/internal/notify/internal/domain/{rules.go,groups.go,kinds.go,quiet.go,series.go,mailrule.go,keys.go}` +
`_test.go` к каждому.

**Interfaces (Produces):**
```go
package domain
type Group string            // 11 кодов §3.6
type GroupInfo struct { Code Group; DefaultPush, Toggle, HasEmail, City bool }
func Groups() []GroupInfo    // порядок экрана настроек; Toggle = false ровно у match_changes и account
type Urgency int             // Sharp (С) | Fast (Р) | Important (В) | Normal (О)
type Target string           // team | match | pitch | account | captain_application | city
type Kind struct { Code string; Group Group; Urgency Urgency; Target Target
    PushFor time.Duration    // срок годности от времени события; 0 — срок даёт повод (execute_at) или пуша нет
    Push, Mail, MailAlways, Series bool }
func Kinds() []Kind; func KindOf(code string) (Kind, bool)
func CityKinds() []string    // виды городских групп — не входят в число непрочитанных; в Н1 пусто

type Clock struct { Hour, Minute int }
type Quiet struct { Enabled bool; From, To Clock }
type Settings struct { PushMuted, ImportantEmail bool; Quiet Quiet; OpenToCityCalls bool
    Push, Email map[Group]bool } // только отличия от умолчаний
func DefaultSettings() Settings
func (s Settings) PushOn(g Group, adult bool) bool      // §3.6: умолчание, тумблер, городское — только взрослому
func EffectiveQuiet(s Settings, adult bool) Quiet        // ребёнку — не уже 22:00–08:00
type Occasion struct { … } // поля закрыты; вид не о матче — Occasion{}; «утренний» — старт раньше 10:00 по поясу матча
func MatchAt(startsAt time.Time, zone *time.Location) Occasion
func MatchMoved(newStart time.Time, zone *time.Location, early bool) Occasion
// DeliverAt — когда можно слать: now либо конец тишины (для «С» и «Р» — свои правила §3.6) плюс Jitter(userID).
func DeliverAt(now time.Time, loc *time.Location, u Urgency, q Quiet, adult bool, o Occasion, userID uuid.UUID) time.Time
func Jitter(userID uuid.UUID) time.Duration              // 2–12 мин, постоянен у игрока
func SeriesWait(now time.Time, lastPush *time.Time) time.Duration // 0 — можно
func RetryDelay(attempt int) time.Duration               // 10, 20, 40 … потолок 30 мин
func TTL(now, pushUntil time.Time) time.Duration         // не больше 28 суток
type MailReason int // ReasonNoPush | ReasonGroupOff | ReasonMuted | ReasonPushDisabled (флаг, отправитель none)
func ReasonNow(s Settings, k Kind, adult bool) MailReason // R19: ReasonMuted, ReasonGroupOff, иначе ReasonNoPush
func MailAllowed(k Kind, r MailReason, s Settings) bool  // таблица §3.7
func DedupKey(kind string, parts ...string) string       // «вид:часть:часть», ≤ 160
func SeriesKey(kind string, target uuid.UUID) string     // team_requests:<команда>
const CityConsentVersion = "2026-12-28"; func KnownConsent(v string) bool
```

**Поведение:**
- **Каталог Н1** — 26 видов: 12 из §4.1 и 14 из §4.2 (без `city_new_teams`). `Push = false` у видов «—» в «Каналах»; у `team_join_declined`,
  `account_pitch_edit_decided`, `team_invite_decided` пуш зависит от исхода — решает запись (Task 7а, 7б).
- **Тишина** — интервал по местным часам через полночь или внутри суток; конец — «08:00 местной даты», а не «плюс девять часов». Время,
  которого нет из-за перевода часов, — первое существующее после него. `Enabled = false` действует только у взрослого.
- **«С»** взрослому — сразу; ребёнку ночью — с 06:00, если матч утренний, иначе с 08:00. **«Р»** взрослому: внутри его тишины и 23:00–06:00
  — до 06:00, внутри тишины, но вне 23–06, — сразу; ребёнку — как «С». **«В»** и **«О»** — до конца тишины.
- **`MailAllowed`** — ровно таблица §3.7: `match_changes` и `account` требуют `ImportantEmail`; группа с тумблером — `push` и `email`
  включены, и только при `ReasonNoPush`. У `Kind.Mail = false` — всегда нет.

**Режимы отказа:** возраст неизвестен → ребёнок; пояс города с переводом часов в обе стороны; `From = To` — `Quiet` не создаётся; взрослый
поставил тишину 10:00–09:00; ребёнок с сохранённой взрослой тишиной 01:00–05:00 → 22:00–08:00; `pushUntil` раньше `now`.

**Tests:**
- `TestCatalogComplete`: 26 кодов списком в тесте; у каждого — группа из `Groups()`, цель, срочность; `Mail` — ровно пять видов «Пм»,
  `MailAlways` — один `team_claim_filed`; `TestGroups` — 11 кодов, две без тумблера, городские выключены.
- `TestDeliverAtTable`: срочность × возраст × час 0–23 × (утренний, нет) — ожидания таблицей §3.6, выписанной руками.
- `TestQuietAcrossDST`: Рига, 28.03.2027 и 31.10.2027; `TestEffectiveQuiet`; `TestJitterRange` (property: 2–12 мин, постоянен).
- `TestMailAllowedTable`: 3 группы × 4 причины × «Письма о важном» × тумблеры — все строки §3.7; `TestReasonNow`: «Отключить все» важнее
  выключенной группы; всё включено — `ReasonNoPush`.
- `TestRetryDelay`: сумма первых шести — 630 с (письмо на седьмой попытке); `TestTTL`: 29 суток → 28; `TestSeriesWait`: ровно 15 мин —
  можно.

**Подсадка:** считать `adult = false` взрослым в `DeliverAt` → `TestDeliverAtTable`; конец тишины — `now + 9ч` → `TestQuietAcrossDST` (ночь
перевода даёт 07:00 или 09:00); письмо при выключенной группе → `TestMailAllowedTable`; потолок `ttl` убрать → `TestTTL`.

**Done when:** `go test ./internal/notify/internal/domain/...`; `go vet` пакета; импорты — stdlib и `uuid` (`go list -deps` в отчёте).

**Ловушки:** база поясов вшита (`time/tzdata`); час считать `time.Date` в поясе; `Kinds()` и `Groups()` — новый срез на вызов.

**Не трогай:** всё вне `notify/internal/domain/**`.

**Коммит:** «notify: домен — виды, группы, тихие часы, серии, правила писем».

## Task 2: Отправитель — контракт, FCM HTTP v1, `none`, память; ключи окружения

**Риск:** A (секрет сервисного аккаунта, разбор ответов решает судьбу устройства). **Общая волна 1; без базы.**

**Цель:** спека §3.4 («Ответы FCM», приоритет, замена, `ttl`), §10 (порт `Sender`), §11.1; Р2; R6.

**Files:**
- Create: `backend/internal/notify/internal/push/{push.go,none.go,memory.go}` + тесты,
  `backend/internal/notify/internal/fcm/{client.go,message.go,errors.go}` + тесты, `backend/internal/notify/sender.go` + тест
- Modify: `backend/internal/platform/config/config.go` (структура `WorkerNotify`) и
  `config/{config_test.go,render_stand_test.go,server_compose_test.go}`; `backend/.env.example`,
  `deploy/server/{worker.env.example,README.md}`, `render.yaml`, `docs/{versions.md,deploy-dev.md}`, `.claude/rules/env.md`;
  `backend/{go.mod,go.sum}`

**Interfaces (Produces):**
```go
package push // лист: stdlib и uuid
type Level int // LevelHigh | LevelNormal (Android) — вместе с Interruption: "time-sensitive" | "active" | "passive"
type Push struct { FID, Platform, Title, Body, Channel, CollapseID string; Level Level; Interruption string
    TTL time.Duration; Badge int; Data map[string]string } // String() и LogValue() — без FID и текста
type Sender interface { Send(ctx context.Context, p Push) (messageID string, err error); Enabled() bool }
var ErrUnregistered, ErrRejected, ErrSenderMismatch, ErrUnauthorized error
type RetryError struct { After time.Duration; Code string } // 429 — After из заголовка или минута; 5xx, сеть — After = 0
func Code(err error) string  // код для notification_deliveries.error_code и журнала
type Memory struct { … }     // тесты: ответы очередью, хук OnSend(func(Push))
func None() Sender

package notify
type SenderConfig struct { Kind, CredentialsB64 string
    HTTPClient *http.Client } // nil — свой; через него идут и отправка, и обмен ключа на токен. Образец — geoHTTP в workerhost.Load
func NewSender(c SenderConfig) (Sender, error) // Kind: none | fcm; негодный ключ — ошибка без содержимого ключа

package config
type WorkerNotify struct { Sender string `env:"NOTIFY_SENDER" envDefault:"none"`
    FCMCredentials string `env:"NOTIFY_FCM_CREDENTIALS"`; WebOrigin string `env:"NOTIFY_WEB_ORIGIN"` }
```

**Поведение:**
- **Запрос** — `POST {base}/v1/projects/{project}/messages:send`, адресат — поле `fid`; `project_id` — из ключа. Адрес Google — константа,
  переменной окружения для него нет: тест, в том числе из `workerhost`, подставляет `HTTPClient` с транспортом, который уводит запросы на
  `httptest`. Срок запроса — 10 с на ctx, один клиент на отправитель.
- **Сообщение:** `notification {title, body}`; `data` — `notification_id`, `kind`, `target_type`, `target_id`; Android — `priority`, `ttl`,
  `notification.{channel_id, tag, visibility: PRIVATE}`; APNs — `apns-collapse-id`, `apns-expiration`, `apns-priority`, `aps.{badge,
  interruption-level, thread-id}`.
- **Ответы** — таблица §3.4. Решает `error.details[].errorCode`, а не статус: `404` без `UNREGISTERED` — `ErrRejected`. `SENDER_ID_MISMATCH`
  — `ErrSenderMismatch`; `401` и прочие `403` — `ErrUnauthorized`. `Retry-After` — секунды или дата, потолок — час.
- **Токен** — `golang.org/x/oauth2/google`, область `firebase.messaging`, кэш до истечения. Отказ выдачи `4xx` — `ErrUnauthorized`, `5xx` и
  сеть — `RetryError`.
- **Окружение** (спека §11.1): незнакомый `SENDER` — отказ старта; `fcm` без ключа — отказ; `WEB_ORIGIN` — пусто или `https://…` без пути.
  `render.yaml`: `none`, ключ — `sync: false`. Рабочий `backend/.env` дописывает контроллер скриптом.

**Режимы отказа:** ключ в base64 с переводом строки; ключ не сервисного аккаунта; ответ — HTML прокси; ответ длиннее 64 КиБ; `200` без
`name`; ctx отменён посреди запроса; часы машины отстают; два запроса разом при истёкшем токене — один обмен.

**Tests** (поддельный Google — `httptest`, проверяет форму запроса):
- `TestFCMMessageShape`: iOS и Android × четыре уровня — JSON-golden; сервер отвергает `ttl` больше 28 суток и сообщение с `token`.
- `TestFCMErrorMap`: по строке на каждый ответ §3.4, в том числе `404` с HTML, `404` с `UNREGISTERED`, `429` с секундами, датой и без
  заголовка, `403` двух видов, обрыв соединения.
- `TestFCMErrorsHaveNoFID`: сервер возвращает FID, заголовок и ключ в теле — в `err.Error()`, `%+v` и журнале их нет.
- `TestSenderUsesGivenClient`: оба запроса, за токеном и отправка, прошли через `SenderConfig.HTTPClient`; сеть не тронута.
- `TestFCMTokenCachedOnce`; `TestFCMTokenDenied`; `TestPushStringHidesFID`; `TestNewSenderConfig` (ключ не попадает в ошибку).
- `config`: `TestWorkerNotifyEnv`; `TestServerEnvExamplesKnownKeys`, `TestRenderYAMLSecretsNotInFile` — с новыми ключами;
  `TestNotifyKeysOnlyWorker` — у `API_*` и `ADMIN_*` ключа Firebase нет.

**Подсадка:** удалять по голому `404` (`ErrUnregistered` по статусу) → `TestFCMErrorMap`; тело ответа в тексте ошибки →
`TestFCMErrorsHaveNoFID`; `SENDER_ID_MISMATCH` как `ErrUnauthorized` → `TestFCMErrorMap`; токен брать клиентом по умолчанию →
`TestSenderUsesGivenClient`; `envDefault:"fcm"` → `TestWorkerNotifyEnv`.

**Done when:** `go test ./internal/notify/... ./internal/platform/config/...`; `go build ./...`; `go mod tidy` без лишнего диффа.

**Ловушки:** `go get` тянет `cloud.google.com/go/compute/metadata` — строка о версии и лицензии в `docs/versions.md`; библиотека печатает
ответ сервера токенов в ошибку — заменить своей; свой клиент библиотека берёт из ctx (`oauth2.HTTPClient`); `workerhost` не трогать (сборка
— Task 10б). Сдать целиком до `./task ci` шва: `go.mod` лежит в той же папке.

**Не трогай:** `notify/internal/{domain,app}/**`, `cmd/**`, `platform/{mail,queue}/**`.

**Коммит:** «notify: отправитель FCM, none и память; ключи окружения воркера».

## Task 3: Контракт всего модуля (public и admin), коды, лимиты, нулевые хендлеры

**Риск:** B (замораживается для нативщика). **Общая волна 2, держит pnpm; коммит — после зелёного CI шва.**

**Цель:** спека §6, §7, §8 (описания); R1, R12, R13. После задачи каждая операция отвечает `501`. Ключ `notify_push` здесь **не**
появляется: он приходит вместе со строкой `feature_flags` в Task 4, иначе волна сдаётся красной.

**Files:**
- Create: `contracts/openapi/public/notify/{paths,schemas}.yaml`, `contracts/openapi/admin/notify/{paths,schemas}.yaml`,
  `contracts/test/notify.test.mjs`, `backend/internal/notify/{codes.go,codes_test.go}`,
  `backend/internal/httpapi/{public,admin}/pending_notify_test.go`
- Modify: `contracts/openapi/{public,admin}/root.yaml` (секция `notify`), `contracts/test/admin.test.mjs` (операция модуля);
  `backend/internal/platform/ratelimit/rules.go` + тест; `backend/internal/notify/{httpapi,admin}/handler.go`;
  `backend/internal/httpapi/{public,admin}/{handler_test.go,nostub_test.go}`, `backend/internal/httpapi/admin/permissions_test.go`;
  `apps/{web,admin}/messages/{ru,en}.json`; `.claude/rules/contracts.md`; сгенерированное

**Операции public (9, тег `notify`)** — таблица §6.2 спеки; сверх неё:

| operationId | Ответ | Класс | `x-error-codes` |
| --- | --- | --- | --- |
| `registerMyPushDevice` | 200 `PushDevice` | `notify_write` | — |
| `unregisterMyPushDevice` | 204 | `notify_write` | — |
| `listMyNotifications` (`cursor`, `limit`, `unread`), `getMyUnreadCount` | 200 | — | — |
| `markMyNotificationsRead` | 200 `UnreadCount` | `notify_write` | — |
| `getMyNotificationSettings` | 200 `NotificationSettings` | — | — |
| `updateMyNotificationSettings` (`Accept-Language`) | 200 `NotificationSettings` | `notify_write` | `notify.consent_outdated`, `notify.minor_restricted` |
| `getCityCall` | 200 `CityCall` | — | `notify.match_not_found`, `notify.forbidden_role` |
| `callCityToMatch` | 201 `CityCall` | `city_call` | оба выше и `notify.city_call_{too_early,done,unavailable}` |

**Операция admin:** `getPlayerNotificationState` — `GET /v1/players/profiles/{userId}/notifications`, `x-permission: players.profiles.read`,
заголовок `AccessReason` (R12), `x-error-codes: [players.not_found]`, поля §7.

**Схемы** — §6.1 дословно. Описание каждой операции говорит нативщику правило из §8: когда регистрировать, что `title` и `body` готовы к
показу, что «пуш мог не дойти», чем `ids` отличается от `up_to_id`. Описания двух операций Н2 начинаются с «Ещё не построено (план
notify-2): 501 http.not_implemented». Перечисления — `x-extensible-enum: true`; у `kind` — открытая строка, не `enum`: новый вид не требует
контракта. `installation_id` — 16–256 знаков, `^[A-Za-z0-9_:-]+$`, пометка «в ответах не бывает».

**Лимиты:** `notify_write` — `User` 30 в минуту, всплеск 10; `city_call` — 10 в час.

**Заглушки:** `pendingNotify` public — 9 операций, admin — 1; замороженное множество с SHA-256 и `TestPendingNotifyExpire` по образцу
`pending_matches_test.go`. Task 11 оставит две операции Н2, Task 12 удалит список admin.

**Tests:** `notify.test.mjs` — операции (метод, путь, тег, ответ, класс, точный `x-error-codes`, `Idempotency-Key` у мутаций,
`Cache-Control: private, no-store`); ни в одной схеме ответа нет `installation_id`, `fid`, `params`; коды групп — 11, у `match_changes` и
`account` в примере `locked: true`; у ответа admin нет `title`, `body`, `items`; «Ещё не построено» — ровно у двух.
`TestNotifyPublicCodesDocumented`; `TestNoStubOperations`, `TestPendingNotifyExpire`, `TestPermissionsAllOperations` (строка `opsBase` и
`opsHeaders`); `UnknownClasses` пуст.

**Подсадка:** `installation_id` в `PushDevice` → `notify.test.mjs`; убрать операцию из `pendingNotify` → `TestNoStubOperations`; код
`city_call_done` не в `PublicCodes` → `TestNotifyPublicCodesDocumented`.

**Done when:** `pnpm --filter @wf/contracts test`; `./task gen` повторно — без диффа (запускает контроллер); `go build ./... && go vet
./internal/httpapi/... ./cmd/...`; `go test -p 2 ./internal/notify ./internal/httpapi/... ./internal/platform/ratelimit/...`; `pnpm --filter
admin typecheck`. Красных стражей после задачи нет, `TestFlagKeysMatchContract` тоже зелёный.

**Ловушки:** `./task gen` тянет `sqlc`, а он в этой волне у m5б — исполнитель гоняет части без `sqlc` (список — Global Constraints плана
матчей); web-локали `en` — пустые строки, админские — перевод; секции `# --- notify ---` уже размечены Шагом 0.

**Не трогай:** `backend/migrations/**`, `flags/rules.go`, `FeatureFlagKey`, секции `matches`, `apps/admin/src/{app,features}/**`.

**Коммит:** «notify: контракт модуля, коды, лимиты, заглушки».

## Task 4: Миграции `0038`–`0040`, права, владение, флаг `notify_push` целиком

**Риск:** A (схема замораживается; чужие представления; FID в правах ролей). **Общая волна 2б, после Task 3: сначала ключ флага (pnpm),
затем «окно миграций»; `sqlc` не нужен.**

**Цель:** спека §5, §10 (представления), §11.2, §13 п. 1; R2, R17.

**Шаг 1 (до кода, в отчёт).** (а) На стенде пусты `push_tokens`, `notifications`, `notification_preferences`, `notification_settings` —
проверяет контроллер, результат в поручении. (б) `git grep` подтверждает: их никто не читает. (в) Текст `teams_read_teams` взять из `0036`,
а не из `0032`: `display_name`, `slug`, `colors` уже там.

**Files:**
- Create: `backend/migrations/{0038_identity_read_sessions,0039_teams_read_notify,0040_notify}.sql`,
  `backend/migrations/{identity_0038,teams_0039,notify_0040}_test.go`
- Modify (флаг, первым делом): `contracts/openapi/admin/platform/schemas.yaml` (`FeatureFlagKey` + `notify_push`),
  `contracts/test/admin.test.mjs` (список флагов), `apps/admin/messages/{ru,en}.json` (`flags.notify_push.{title,note}`); бандл, `oapi`,
  `gen:admin` — частями, без `sqlc`. Затем pnpm и локали отданы m13
- Modify: `platform/grants/{grants.sql,grants_test.go}`, `archtest/ownership.go`, `platform/flags/{rules.go,rules_test.go}`,
  `backend/migrations/README.md`; СБ §4.1 (таблицы и представления); спека `notify` §3.1 (ключ повторов, R2); спеки `identity` и `teams` —
  по строке о новых представлениях

**Содержание:**
1. **`0038`** — `identity_read_sessions(session_id, user_id, expires_at)`: `revoked_at IS NULL`, `expires_at = least(idle_expires_at,
   absolute_expires_at)`; срок с «сейчас» представление не сравнивает.
2. **`0039`** — `teams_read_requests` (`kind`, `status` — `text`; без `message`, `source`, причин), `teams_read_transfers`,
   `teams_read_claims` — столбцы §10; `CREATE OR REPLACE VIEW teams_read_teams` + `created_at` **последним**.
3. **`0040`** — предохранитель (четыре таблицы пусты, иначе `RAISE EXCEPTION '0040: …'`; тот же — в Down по новым шести), удаление старых
   таблиц и типов `notification_category`, `notification_channel`; таблицы §5.2 со всеми CHECK поимённо; индексы §5.2; `INSERT
   'notify_push'` (выключен). Down возвращает таблицы `0003` и `0009` в точности.
   - Уникальность отправок — `NULLS NOT DISTINCT`: второе письмо о той же записи невозможно.
   - `outcome` — `CHECK` по списку §5.2 и «только при заданном `push_until`»; у `params` — объект и `octet_length ≤ 2048`.
   - Частичный индекс брошенных отправок: `notification_deliveries (last_attempt_at)` где `state = 'sending' AND error_code IS NULL` — сверх
     §5.2, его читает `notify.sweep` раз в минуту.
   - `push_devices (user_id)` — отдельный индекс: `session_id` и `fid` уникальны, а отправка ищет по игроку.
4. **Права** — таблица §5.3; колоночные `admin` — парами `colgrants`; `UPDATE (read_at)` у `api`.
5. **Флаг** — ключ контракта, подписи, строка `0040` и `flags/rules.go` (`notify_push: {GlobalOnly: true}`) в **одном** коммите: порознь
   красный `TestFlagKeysMatchContract`. Между первой частью и окном он красный только в рабочей папке, матчам это не мешает.

**Режимы отказа:** строка в старой таблице; откат с данными; `admin` читает `fid`; `worker` не может удалить запись удалённого игрока; `api`
ставит `outcome`; представление отдаёт отозванную сессию; порядок столбцов `teams_read_teams` сдвинут — ломается sqlc соседей.

**Tests:**
- `TestNotifyMigrationGuard` (строка в `notifications` схемы `0009` → отказ, версия 39), `TestNotifyMigrationDown` (снимок схемы после `up →
  down` равен версии 39, повторный `up` зелёный).
- `TestNotifyChecks`: по строке на каждый CHECK, имя ограничения в ошибке; списки `outcome`, `platform`, `channel`, `state` равны спискам в
  тесте (с кодом их сверит Task 5а).
- `TestDeliveriesOneMail`: две строки `email` одной записи — `23505`; `TestDeviceUnique`: FID и сессия.
- `TestReadSessionsView`: отозванная, истёкшая по бездействию, живая; столбцов ровно три. `TestTeamsReadNotifyViews`: столбцы ровно §10, у
  `teams_read_teams` прежние не сдвинуты, `message` и причин нет нигде.
- `TestNotifyGrants` (роли прода): каждая клетка §5.3; `admin SELECT fid` — `42501`; `api UPDATE outcome` — `42501`, `read_at` — проходит;
  `worker INSERT notification_consents` — `42501`; `SELECT … FOR UPDATE` там, где он нужен Task 9а.
- `TestSweepIndexPredicate`: предикат частичного индекса — по `pg_indexes`.
- `TestFlagKeysMatchContract`, `src/i18n/labels.test.ts` — с новым ключом; `rules_test.go`: `notify_push` городу не включить.

**Подсадка:** убрать предохранитель → `TestNotifyMigrationGuard`; `NULLS NOT DISTINCT` убрать → `TestDeliveriesOneMail`; убрать `revoked_at
IS NULL` → `TestReadSessionsView`; дать `admin` табличный `SELECT` на `push_devices` → `TestNotifyGrants`; `created_at` не последним →
`TestTeamsReadNotifyViews`; убрать `INSERT` флага → `TestFlagKeysMatchContract`.

**Done when:** `pnpm --filter @wf/contracts test`, `pnpm --filter admin test -- src/i18n` (до передачи pnpm); `go test -p 2 ./migrations/...
./internal/platform/{grants,flags}/... ./internal/archtest/... ./internal/httpapi/admin/...`; `migrate up → down → up` на `wf_dev`; `go
build ./...`; контроллер после окна — `./task gen` без диффа.

**Ловушки:** sqlc разбирает грамматику PG 17; умолчаний и триггеров нет; FK на `users` — `RESTRICT`; запрос `LockPlayer` Шага 0 от таблиц не
зависит и переживает удаление.

**Не трогай:** `contracts/**`, кроме ключа флага, `internal/{teams,identity,matches}/**`, миграции `0035`–`0037`.

**Коммит:** «notify: миграции 0038–0040, представления identity и teams, права, флаг notify_push».

## Task 5а: Каркас, люди, параметры, SQL записи, текста и отправки

**Риск:** A (общие типы следующих задач, условие «скрыт или забанен»). **Общая волна 3, держит `sqlc`.**

**Цель:** запросы и типы, после которых Task 6, 7а, 7в, 9а идут параллельно и SQL не пишут. Спека §3.1, §3.2, §3.4, §3.5, §5.2; R4, R9, R10,
R19, R20.

**Files:**
- Create: `backend/internal/notify/queries/{record,facts,alive,push,sweep}.sql`; `backend/internal/notify/ports.go`;
  `backend/internal/notify/internal/app/{app.go,types.go,params.go,person.go,settings_load.go,outcome.go,testmain_test.go}` + тесты;
  `backend/internal/notify/notifytest/{seed.go,locks.go,sender.go}`; `.claude/rules/backend-notify.md`
- Modify: `backend/internal/notify/{jobs,subscribers}/*.go` (поля `WorkerDeps`, `Deps`), `internal/tasks/tasks.go`; `notifydb` (gen)

**Interfaces (Produces):**
```go
package notify // ports.go
type Addresses interface { Address(ctx context.Context, userID uuid.UUID) (address string, ok bool, err error) } // identity, Task 10а

package tasks // лист
type Push struct { V int; NotificationID uuid.UUID; After int64 } // notify.push; уникальность — по аргументам; After — Task 9б, обход
type Sweep struct{ V int }; type Cleanup struct{ V int }       // ByPeriod: минута и сутки
const MailKind = "notify.message" // вид письма: здесь, потому что notify/mail импортирует app, а ставит письмо app

package app
type Person struct { ID, CityID uuid.UUID; Locale string; Loc *time.Location; Adult, Blocked bool } // Blocked — R4; CityID пуст — города нет
func People(ctx context.Context, q *notifydb.Queries, ids []uuid.UUID) (map[uuid.UUID]Person, error)
func LoadSettings(ctx context.Context, q *notifydb.Queries, userID uuid.UUID) (domain.Settings, error) // строки нет — умолчания
type Note struct { ID, UserID uuid.UUID; Kind string; Params Params; Target Target; GroupKey *string
    CreatedAt time.Time; ReadAt, PushUntil *time.Time; Outcome *string }

type Code string // код из закрытого списка Codes(); свободной строки в Params нет
type Params struct { // закрытый набор Н1; новое поле — новая строка здесь и в TestParamsClosed
    TeamID, PitchID, CityID, UserID *uuid.UUID // UserID — о ком запись: вошёл, вышел, ответил, новый капитан
    RequestID, InvitationID, TransferID, ClaimID, ProposalID, ApplicationID, ResetID *uuid.UUID
    Decision Code      // approved | rejected | accepted | declined | withdrawn | expired | cancelled | awaiting_permit | failed | published | closed
    Field Code         // name | description — account_team_moderated
    ExecuteAt *time.Time; Cancelled bool } // сброс 2FA

type Channel int // Inbox | Push | Mail — объявлен здесь, а не в text: иначе цикл импорта
type Texts interface { Render(ctx context.Context, q *notifydb.Queries, to Person, ch Channel, notes []Note) ([]Text, error) } // Task 6
type Text struct { NoteID uuid.UUID; Title, Body string; OK bool } // OK = false — вида или шаблона нет, строку пропустить
type Alive interface { Alive(ctx context.Context, q *notifydb.Queries, n Note, now time.Time) (bool, error) }  // Task 7в
// Finish — единственная точка исхода (R20): пишет, только если outcome пуст; есть строка пуша sent — sent, есть строка письма —
// mailed, иначе — переданный. Возвращает записанное.
func Finish(ctx context.Context, tx pgx.Tx, noteID uuid.UUID, outcome string) (string, error)

package notifytest
func SeedCity(…), SeedUser(…), SeedSession(…), SeedTeam(…), SeedMember(…), SeedRequest(…), SeedTransfer(…), SeedClaim(…), SeedPitch(…)
func SeedDevice(…), SeedNote(…), SeedDelivery(…), SetPref(…), SetSettings(…)
func HoldPlayer(t testing.TB, pool *pgxpool.Pool, userID uuid.UUID) (release func()); func HoldKey(…) (release func()); func WaitLockWaiters(…)
func FakeTexts() app.Texts-совместимая подделка; func FakeAlive(bool)
```

**SQL** (в скобках — кто пользуется):
- `record.sql` (7а, 7б): вставка пачкой `ON CONFLICT (user_id, dedup_key) DO NOTHING RETURNING`; ведущие команды, активный состав, бывший
  состав по трём причинам ухода; состоит ли игрок; отметка `params.cancelled`.
- `facts.sql` (6, 9а, 10а, 11, 12): люди, команды с ролью смотрящего (капитан, вице, член), поля, города, открытые заявки команды числом и
  последняя — **только не скрытых и не забаненных**; каждый — одним запросом по массиву id. Настройки и предпочтения игрока; счётчик
  непрочитанных до 100 без видов `@city_kinds` (значок iOS и Task 11).
- `alive.sql` (7в): по запросу на условие «жив, пока» §4.1–4.2.
- `push.sql`, `sweep.sql` (9а, 9б): запись с получателем, живые устройства игрока (`allowed`, сессия с `expires_at > @now`), удаление
  устройства по ответу FCM, последний пуш серии **кроме своего**, более новая запись серии, строки доставки записи, вставка и повторная
  отметка `sending`, итоги, исход, брошенные отправки пачкой.

**Поведение:** `People` — одно место, где «скрыт, забанен, удалён» (R4), возраст и пояс читаются из `identity_read_users`,
`identity_read_restrictions`, `geo_read_city_settings`. Списки `outcome`, `state`, `channel` в коде равны CHECK `0040`. Поля `params`
записываются без пустых; `schedule_version` и прочее для матчей добавит Н2.

**Режимы отказа:** срочный бан истёк, а `users.status` ещё `banned` — человек не заблокирован; город не задан; страна выключена; `params` с
лишним полем или незнакомым кодом; массив id пуст; одна команда у многих записей — один запрос; `Finish` вторым вызовом.

**Tests** (роли `api` и `worker` — каждый запрос текста):
- `TestPeople`: таблица — живой, период удаления, удалён, бессрочный бан, истёкший срочный бан, без города, возраст неизвестен.
- `TestQueriesUnderRoles`: каждый запрос задачи исполняется под своей ролью (`dbtest.NewPoolsAs`), иначе `42501` всплыл бы в чужой задаче.
- `TestFinishRules`: {нет строк, `sent`, `failed`, письмо, `sent` и письмо} × {`muted`, `no_device`, `superseded`, `expired`} → исход по
  R20; второй вызов ничего не меняет.
- `TestParamsClosed`: `json.Decoder` с `DisallowUnknownFields`; список полей выписан в тесте руками; ни у одного поля нет типа `string`
  (reflect), у `Code` — только значения `Codes()`. `TestTaskArgsNoStrings`: в аргументах задач только `int` и `uuid`.
- `TestOutcomeListsMatchChecks`; `TestLoadSettingsDefaults`.

**Подсадка:** `users.status = 'banned'` вместо живой строки `login` → `TestPeople` («истёкший срочный бан»); поле `Name string` в `Params` →
`TestParamsClosed`; `Finish` без проверки строки `sent` → `TestFinishRules`.

**Done when:** `go test -p 2 ./internal/notify/... ./internal/archtest/...`; `go build ./... && go vet ./internal/notify/... ./cmd/...`;
`sqlc generate` повторно — без диффа.

**Ловушки:** `teams/teamstest`, `players/playerstest` и подобные импортировать нельзя **даже из тестов**
(`TestModuleImportsRespectBoundaries` видит и `TestImports`): `notifytest` сеет чужие строки своим SQL под владельцем базы, события берёт
конструкторами корневых пакетов; сквозные тесты на настоящих сценариях соседей — только в `cmd/*` (Task 10б, 11). `@now::timestamptz` в
арифметике — через `sqlc.arg`.

**Не трогай:** `internal/{domain,push,fcm}/**`, `backend/migrations/**`, `internal/httpapi/**`, `cmd/**`.

**Коммит:** «notify: каркас, люди и параметры, запросы записи и отправки, посев тестов».

## Task 5б: SQL устройств, входящих, настроек, чистки и админки; интерфейсы сервисов

**Риск:** A (`fid` в запросах, полнота удаления). **Сразу после 5а, держит `sqlc`; тот же исполнитель, если контекст меньше 250 тыс.**

**Цель:** запросы и типы для Task 8, 11, 12. Спека §3.3, §3.6, §5.3, §6.1, §7; R12, R13.

**Files:**
- Create: `backend/internal/notify/queries/{devices,inbox,settings,cleanup,admin}.sql`; `backend/internal/notify/{service.go,admin.go}`
  (сигнатуры, псевдонимы, заглушки методов); `backend/internal/notify/internal/app/{types_api.go,queries_api_test.go}`
- Modify: `notifydb` (gen)

**Interfaces (Produces):**
```go
package notify
type Service interface { // методы — Task 8 (устройства) и Task 11
    RegisterDevice(ctx context.Context, p *auth.Principal, in DeviceInput) (Device, error)
    UnregisterDevice(ctx context.Context, p *auth.Principal) error
    List(ctx context.Context, userID uuid.UUID, in ListInput) (Page, error)
    Unread(ctx context.Context, userID uuid.UUID) (Unread, error)
    MarkRead(ctx context.Context, userID uuid.UUID, in ReadInput) (Unread, error)
    Settings(ctx context.Context, userID uuid.UUID) (SettingsView, error)
    UpdateSettings(ctx context.Context, userID uuid.UUID, in SettingsInput, acceptLanguage string) (SettingsView, error) }
type Deps struct { DB *pgxpool.Pool; Clock clock.Clock; Catalog *i18n.Catalog; Log *slog.Logger }
type AdminService interface { PlayerState(ctx context.Context, userID uuid.UUID, reason string) (PlayerState, error) }
```

**SQL:**
- `devices.sql` (8): замки по двум ключам; строка с тем же FID **и** той же сессией — обновление с прежним `id`; удаление прежних строк и
  вставка; удаление по сессиям.
- `cleanup.sql` (8): порции чистки; удалённые игроки, у которых ещё есть строки, по пяти таблицам; удаление всех строк игрока.
- `inbox.sql`, `settings.sql` (11): страница по `(created_at, id)`, прочтение по id и до записи; `UPSERT` только присланных полей, журнал
  согласий.
- `admin.sql` (12): устройства без FID (столбцы поимённо), последний пуш с исходом, выключенные группы.

**Поведение:** методы `Service` и `AdminService` возвращают `errNotBuilt` (наружу не выходит: ручки ещё нулевые).

**Режимы отказа:** `admin` без права на `fid`; пустой список сессий; две записи одной миллисекунды на границе страницы; порция чистки ровно
по размеру.

**Tests:** `TestAPIQueriesUnderRoles` (`api`, `worker`, `admin` — каждый запрос под своей ролью); `TestInboxPagePlan`: 5 000 записей игрока
— страница и счётчик идут по индексам §5.2; `TestAdminQueriesHaveNoFID`: в полях строк `admin.sql` нет `Fid` (reflect).

**Подсадка:** счётчик без условия `read_at IS NULL` → `TestInboxPagePlan`; `SELECT *` устройств в `admin.sql` → `TestAPIQueriesUnderRoles`
(`42501`).

**Done when:** `go test -p 2 ./internal/notify/... ./internal/archtest/...`; `go build ./... && go vet ./internal/notify/... ./cmd/...`;
`sqlc generate` повторно — без диффа. В отчёте — «`sqlc` свободен»: контроллер передаёт его m7.

**Не трогай:** `queries/{record,facts,alive,push,sweep}.sql` и файлы Task 5а (не хватает — в отчёт), `backend/migrations/**`, `cmd/**`.

**Коммит:** «notify: запросы устройств, входящих, настроек и чистки, интерфейсы сервисов».

## Task 6: Тексты — одна функция для входящих, пуша и письма

**Риск:** A (чужой ник и название на экране блокировки). **После Task 5а; рядом с Task 7а. SQL не пишет.**

**Цель:** спека §3.5 (кроме таблицы матчей — Н2), столбец «В тексте» §4.1–4.2; Р4; R14–R16, R22.

**Files:** Create `backend/internal/notify/internal/text/{render.go,facts.go,rights.go,kinds.go}` + тесты, `visibility_test.go` (таблица
видимости); Modify `backend/locales/{ru,en}.json` (ветка `notify.*`).

**Interfaces:** `text.New(cat *i18n.Catalog, log *slog.Logger) *Renderer`, реализует `app.Texts` (`app.Channel` — Task 5а);
`text.Keys(kind string) []string` — ключи вида для стража.

**Поведение:**
- **Состояние — сейчас:** имена, названия, роли, число заявок читаются при вызове, пачкой, по запросу на вид данных на страницу.
- **Ник** виден, если получатель **сейчас** ведёт эту команду или состоит в ней вместе с этим игроком; иначе «Игрок», «Новый капитан».
  Скрытый и удалённый — «Удалённый игрок», хотя представление отдаёт ник скрытого.
- **Несовершеннолетнему** в пуше и письме `team_invited` и `team_transfer_offered` — без названия: «Тебя зовут в команду». Во входящих
  название есть. Возраст неизвестен — как у ребёнка.
- **Никогда:** причина отказа, исключения, паузы, ограничения; сообщение заявки; описание. Составу о паузе — без причины.
- **Серия** `team_join_requested`: число открытых заявок; одна — с ником; ноль — `body_none` (R14).
- **Варианты:** `account_mfa_reset` с `cancelled` (R15); `team_paused` капитану и составу; `team_captain_changed` — новому капитану свой
  текст «Ты капитан команды» (`params.UserID` = получатель), а не его же ник; `account_team_moderated` — название или описание
  (`params.Field`). `team_transfer_closed` — по `params.Decision`: `declined`, `awaiting_permit`, `cancelled`, `expired`, `failed`,
  `rejected`. Статус берём **из записи, а не из представления**: там передача потом бывает `accepted`, варианта для него нет, и строка
  пропала бы из входящих. `team_claim_decided` — `rejected`, `withdrawn`. Ключи — `notify.<вид>.{title,body}` и суффиксы вариантов.
- **Нет вида, шаблона или объекта** — `OK = false`, в журнале — вид и id записи; страница не падает.
- Название команды в заголовок не попадает: 40 знаков названия плюс слова не помещаются в 40.

**Таблица видимости (R22)** — что вид вправе показать. Живёт в `visibility_test.go`, по строке на вид; колонки — четыре факта. «Ник по
праву» — ведущему и соигроку, постороннему — «Игрок»; «Вх» — ребёнку только во входящих, взрослому везде.

| Виды | Ник | Команда | Поле | Город |
| --- | --- | --- | --- | --- |
| `account_restrictions`, `account_mfa_reset`, `account_profile_cleared`, `account_team_moderated`, `team_transfer_closed`, `team_claim_filed`, `team_claim_decided`, `team_vice_removed`, `team_paused`, `team_resumed` | — | — | — | — |
| `account_captain_application` | — | — | — | да |
| `account_pitch_decided`, `account_pitch_edit_decided` | — | — | да | — |
| `team_claim_approved`, `team_join_accepted`, `team_join_declined`, `team_removed`, `team_vice_assigned`, `team_disbanded` | — | да | — | — |
| `team_invited`, `team_transfer_offered` | — | Вх | — | — |
| `team_join_requested` | по праву (одна заявка) | да | — | — |
| `team_invite_decided`, `team_member_joined`, `team_member_left`, `team_captain_changed` | по праву | — | — | — |

**Режимы отказа:** игрок сменил язык на неподдерживаемый — `ru`; команда распущена; поле слито; автор в периоде удаления; получатель вышел
из команды; название с фигурными скобками и `#` (ICU); 100 записей одной команды; два вида данных у одной записи.

**Tests** (`api` и `worker`):
- `TestVisibilityTable`: **перебор `domain.Kinds()`** × вариант × `Inbox`, `Push`, `Mail` × (взрослый, ребёнок, возраст неизвестен) ×
  (ведущий, соигрок, посторонний) на уникальных метках ника, команды, поля и города: в тексте ровно те метки, что разрешает таблица. Вида
  нет в таблице — красный: новый вид Н2 и следующих модулей обязан сказать, что он показывает и кому.
- `TestEveryKindRenders`: каждый вид `Kinds()` × каждый вариант × `ru`, `en` × канал — непустые заголовок ≤ 40 и тело ≤ 120 на самых длинных
  названии, нике и городе; перебор по `Kinds()`, а не по списку.
- `TestNickFollowsRights`: заявитель и капитан; капитан передал команду → в старой записи «Игрок»; соигрок вышел; скрытый.
- `TestMinorInviteHasNoName`: ребёнок, неизвестный возраст, взрослый × три канала.
- `TestTextIsCurrent`: сменили ник, название, язык — старая запись говорит новое. `TestTransferClosedKeepsStatus`: передача отклонена, потом
  начата новая и принята — старая запись по-прежнему «отклонена» и видна. `TestCaptainChangedSelf`.
- `TestNoReasonAnywhere`: события с кодами причин (`captain_banned`, `not_a_fit`, `offensive`, `duplicate`) → ни кода, ни его перевода в
  тексте; `TestSeriesCount`: 0, 1, 2, 5, 21 и скрытый заявитель не считается.
- `TestPageQueries`: 100 записей пяти видов — не больше пяти запросов фактов (трассировщик пула).
- `TestUnknownKindSkipped`: запись незнакомого вида — `OK = false`, соседние строки целы.

**Подсадка:** убрать строку вида из таблицы → `TestVisibilityTable`; ник заявителя постороннему → `TestVisibilityTable`; роль смотрящего
взять из `params`, а не из фактов → `TestNickFollowsRights`; название в пуше ребёнку → `TestMinorInviteHasNoName`; удалить ключ `en` одного
варианта → `TestEveryKindRenders`; считать скрытых заявителей → `TestSeriesCount`; статус передачи из представления →
`TestTransferClosedKeepsStatus`.

**Done when:** `go test -p 2 ./internal/notify/internal/text/... ./internal/platform/i18n/...`; `prettier --check backend/locales`.

**Ловушки:** каталог требует все аргументы (`RequireAllArguments`) — вариант без имени не должен их упоминать; множественные числа — ICU
`plural`; ошибка базы — ошибка, а не `OK = false`: иначе сбой молча опустошил бы входящие.

**Не трогай:** `internal/app/**`, `queries/**`, ветки локалей `identity.*`, `mail.*`.

**Коммит:** «notify: тексты уведомлений ru и en с правами получателя».

## Task 7а: Запись — `app.Record`, сброс 2FA, события `identity`, `players`, `pitches`

**Риск:** A (кому и сколько раз; события дважды и не по порядку). **После Task 5а; рядом с Task 6.**

**Цель:** спека §3.1, §3.2, §4.1, §9, §3.10 (первые четыре строки); Р1, Р7; R2, R4, R5, R8, R15.

**Files:** Create `backend/internal/notify/internal/app/record.go` + тест,
`backend/internal/notify/subscribers/{all.go,identity.go,players.go,pitches.go,mfa.go}` + тесты, `subscribers/inbox_table_test.go` (каркас
таблицы случаев: событие → получатели, вид, ключ, `push_until`, задача; строки Task 7б добавляет в своём файле). Список, который возвращает
`Subscriptions`, — Task 10б (R8): здесь `All(d Deps) []events.Subscription`.

**Interfaces (Produces):**
```go
package subscribers // ключи event_inbox — не менять
const (SubscriberInbox = "notify.inbox"; SubscriberMfaReset = "notify.mfa_reset") // notify.accounts — Task 8
func All(d Deps) []events.Subscription // после 7б: 23 типа EveryEvent у inbox (здесь — 6), 2 типа LatestState у mfa_reset

package app
type Draft struct { UserID uuid.UUID; Kind string; Params Params; TargetID *uuid.UUID; Dedup string; GroupKey *string
    Push bool; PushUntil *time.Time } // Push = false — только входящие
// Record — единственная точка записи: отсев People (R4), одна строка на человека (первая по порядку), вставка, задачи.
func Record(ctx context.Context, tx pgx.Tx, ins tasks.Inserter, now time.Time, drafts []Draft) (int, error)
```

**Виды: событие → кому, ключ, пуш** (сверх таблицы §4.1):

| Событие | Вид → получатель | Ключ после вида |
| --- | --- | --- |
| `identity.captain_application_decided` | `account_captain_application` → `user_id` | `application_id` |
| `identity.restrictions_changed` (не `banned`) | `account_restrictions` → `user_id` | id события |
| `identity.mfa_reset_scheduled` / `_cancelled` | `account_mfa_reset` → `user_id`; отмена — `Finish(stale)` и `cancelled` | `reset_id` |
| `players.fields_cleared` | `account_profile_cleared` → `user_id` | id события |
| `pitches.published`, `pitches.rejected` | `account_pitch_decided` → `submitted_by` | id события |
| `pitches.edit_decided` | `account_pitch_edit_decided` → `proposed_by`; `closed` — без пуша | `proposal_id` |

**Поведение:**
- `push_until` = `occurred_at` + срок вида, у сброса 2FA — `execute_at`; уже прошёл — запись есть, задачи нет.
- Задача `notify.push` — той же `tx`, `InsertManyTx`; больше 50 получателей — `ScheduledAt` со сдвигом до минуты по id игрока; приоритет
  River — по срочности: 2 — «В», 3 — «О».
- Обязательный id пуст — ошибка доставки. Исключения R3 — только у `teams` (Task 7б).

**Режимы отказа:** повтор доставки; «отменён» раньше «назначен»; получатель забанен срочным баном, который истёк; `params` больше 2 КБ;
событие недельной давности из переигровки; ошибка после вставки записей.

**Tests** (роль `worker`, доставка через `events.DeliverWorker` и реестр теста):
- `TestInboxTable`: по строке на каждый случай таблицы выше → получатели, вид, ключ, есть ли `push_until` и задача.
- `TestDeliverTwice`; `TestInboxRollback` (ошибка в той же `tx` после `Record` → ни записи, ни строки `river_job`); `TestBlockedGetNothing`;
  `TestReplayedOldEvent` (запись без задачи); `TestRecordFirstWins` (два `Draft` одному человеку — первый).
- `TestMfaResetOrder`: обе очерёдности; отмена после `outcome = sent` ставит `cancelled`, исход не трогает.
- `TestParamsHaveNoText`: у всех записей теста значения `params` — uuid, код из списка, время, `true`.

**Подсадка:** `EveryEvent` вместо `LatestState` у сброса 2FA → `TestMfaResetOrder`; отсев по `users.status` вместо `People` →
`TestBlockedGetNothing` («истёкший срочный бан»); задачи ставить вне `tx` → `TestInboxRollback`.

**Done when:** `go test -p 2 ./internal/notify/subscribers/... ./internal/notify/internal/app/... -run '<свои тесты>'`; `go vet
./internal/notify/...`.

**Ловушки:** задачи ставит `d.River`, а не исполняющий клиент; таблица случаев рассчитана на второй файл строк — каркас без списка «все
виды», его проверяет Task 7б.

**Не трогай:** `internal/text/**`, `queries/**`, `Subscriptions()` и `cmd/**`, `internal/app/{alive,devices,push}*.go`.

**Коммит:** «notify: запись во входящие, события identity, players и pitches».

## Task 7б: Подписки на `teams` — 17 типов, 20 видов

**Риск:** A (события без новых полей; кто узнаёт об уходе и роспуске). **После Task 7а.**

**Цель:** спека §3.2, §4.1 (строки команды), §4.2; Р7; R2, R3, R5.

**Files:** Create `backend/internal/notify/subscribers/{teams.go,teams_test.go,catalog_test.go}`; Modify `subscribers/all.go` (одна строка).

**Виды: событие → кому, ключ, пуш** (сверх таблиц §4.1–4.2; порядок строк внутри события — важность):

| Событие | Вид → получатель | Ключ после вида |
| --- | --- | --- |
| `teams.renamed`, `teams.updated` (`source = moderator`) | `account_team_moderated` → ведущие; `Field` — `name` или `description` | id события |
| `teams.transfer_started` | `team_transfer_offered` → `to`; `source = claim` — ещё `team_claim_approved` → `from` | `transfer_id` |
| `teams.transfer_decided` | `team_transfer_closed` → по статусу (§4.1), статус события — в `Decision`; `accepted` — никому | `transfer_id`, статус |
| `teams.captaincy_claimed` | `team_claim_filed` → капитан из `teams_read_teams` | `claim_id` |
| `teams.claim_decided` | `team_claim_decided`: `rejected` → заявитель и капитан (без пуша), `withdrawn` без причины → капитан (без пуша) | `claim_id` |
| `teams.join_requested` | `team_join_requested` → ведущие; серия команды | `request_id` |
| `teams.member_joined` | `request` → `team_join_accepted` игроку; `link` → `team_member_joined` ведущим; `create`, `invite` — ничего | id события |
| `teams.join_decided` | `declined`, `expired` (без пуша) → `team_join_declined`; прочее — ничего | `request_id` |
| `teams.invited` | `team_invited` → `user_id` | `invitation_id` |
| `teams.invitation_decided` | `accepted`, `declined` (без пуша) → `team_invite_decided` тому, кто позвал | `invitation_id` |
| `teams.member_left` | `removed` → `team_removed` игроку; `left`/`self` → `team_member_left` ведущим; прочие причины — ничего | id события |
| `teams.vice_changed` | `team_vice_assigned` → `to`; `team_vice_removed` → `from`, если в составе и не капитан | id события |
| `teams.captain_changed` | `team_captain_changed` → сначала новый капитан (без пуша, свой текст), затем состав; `city_change` — без `from` | id события |
| `teams.paused` | `team_paused` → капитан (пуш, кроме `captain_away`), состав — без пуша | id события |
| `teams.resumed` | `team_resumed` → состав, без пуша | id события |
| `teams.disbanded` | `team_disbanded` → бывший состав; при `archive_reason = disbanded` капитан исключён **и из бывшего состава** | id события |

**Поведение:** пустой `from_user_id`, `to_user_id`, `claimant_id`, `invited_by` — получатель пропущен, доставка успешна (R3); прочий пустой
id — ошибка доставки.

**Режимы отказа:** команда уже распущена к приходу `member_joined`; капитан сменился между событием и доставкой; игрока приняли, исключили и
приняли при той же версии; капитан распустил команду сам — он же есть среди бывших членов.

**Tests:**
- `TestInboxTable` — строки `teams`: по одной на каждый случай таблицы, включая капитана при трёх `archive_reason`.
- `TestCatalogSubscribed`: каждый вид `domain.Kinds()` создаётся хотя бы одним случаем таблиц 7а и 7б; каждый тип из `All()` есть в
  `EventTypes()` своего модуля; тип `teams.*`, `pitches.*`, `players.*`, **`identity.*`**, которого нет ни в подписках, ни в списке «не
  шлём, потому что …» с причиной, — красный. У `identity` в списке, например: `password_changed`, `mfa_changed` — пишет сам `identity`;
  `sessions_revoked`, `user_deleted` — слушает `notify.accounts`.
- `TestOldTeamsEvents`: четыре payload без новых полей — пропущен только этот получатель, остальные записаны; пустой `user_id` — ошибка.
- `TestRejoinSameVersion`: принят → исключён → принят при той же `aggregate_version` — две записи «Ты в команде» (R2).
- `TestOneNotePerPerson`: новый капитан — ещё и член состава: одна запись и без пуша. `TestDisbandedByCaptain`: распустившему — ничего.

**Подсадка:** ключ `member_joined` из `aggregate_version` → `TestRejoinSameVersion`; пустой `invited_by` не проверять → `TestOldTeamsEvents`
(вставка с нулевым id нарушит внешний ключ); убрать подписку `teams.resumed` или причину у `identity.nickname_changed` →
`TestCatalogSubscribed`; состав раньше нового капитана (он получит пуш) → `TestOneNotePerPerson`; капитана исключать только из ведущих →
`TestDisbandedByCaptain`.

**Done when:** `go test -p 2 ./internal/notify/subscribers/...`; `go vet ./internal/notify/...`.

**Ловушки:** бывший состав — строки с тремя `leave_reason` роспуска, а не все `left` (архив — конечное состояние, второго роспуска не
бывает); `teams.member_left` при роспуске приходит на каждого — это не повод; `join_decided {accepted}` ничего не шлёт.

**Не трогай:** `internal/app/**`, `queries/**`, файлы Task 7а, кроме строки в `all.go`; `cmd/**`.

**Коммит:** «notify: запись во входящие по событиям teams».

## Task 7в: Условия «жив, пока»

**Риск:** A (пуш о том, чего уже нет). **После Task 5а; рядом с Task 7а.**

**Цель:** столбец «жив, пока» §4.1–4.2, шаг 3 §3.4.

**Files:** Create `backend/internal/notify/internal/app/{alive.go,alive_test.go}`. **Interfaces:** `func NewAlive() Alive`.

**Поведение** — по текущим представлениям: передача `pending` и срок не вышел; запрос капитанства открыт; есть открытые заявки не скрытых;
приглашение открыто; он в составе или не в составе; он вице; команда на паузе или не распущена; сброс 2FA не отменён. Вид без условия —
всегда жив, и это записано в карте явно. Объекта нет — не жив. Вида нет в карте — ошибка.

**Режимы отказа:** срок передачи вышел, а `status` ещё `pending`; единственный заявитель скрыт; команда распущена; объекта нет.

**Tests** (роль `worker`): `TestAliveTable` — **перебор `domain.Kinds()`**: у каждого вида в таблице теста две строки, «жив» и «нет», либо
явная пометка «условия нет»; вид без строки — красный. `TestAliveDeadline`: ровно срок передачи — не жив.

**Подсадка:** убрать вид из карты → `TestAliveTable`; `pending` без сравнения срока → `TestAliveDeadline`; считать заявку скрытого →
`TestAliveTable`.

**Done when:** `go test -p 2 ./internal/notify/internal/app/... -run Alive`; `go vet ./internal/notify/...`.

**Не трогай:** всё, кроме двух своих файлов.

**Коммит:** «notify: условия, при которых повод уведомления ещё жив».

## Task 8: Устройства, выход и удаление аккаунта, чистка

**Риск:** A (чужие уведомления на телефоне; полнота удаления). **После Task 5б.**

**Цель:** спека §3.3, §3.10 (выход, вход другого, удаление), §5.3 «Сроки», §9 (`notify.accounts`), §11.4 (`notify.cleanup`); Р3; R7, R8.

**Files:** Create `backend/internal/notify/internal/app/{devices.go,accounts.go,cleanup.go}` + тесты,
`backend/internal/notify/subscribers/accounts.go` + тест, `backend/internal/notify/jobs/cleanup.go` + тест; Modify
`backend/internal/notify/service.go` — только тела `RegisterDevice`, `UnregisterDevice`.

**Interfaces (Produces):**
```go
package app
func (a *App) RegisterDevice(ctx context.Context, p *auth.Principal, in DeviceInput) (Device, error)
func (a *App) UnregisterDevice(ctx context.Context, p *auth.Principal) error
func SessionsRevoked(ctx context.Context, tx pgx.Tx, sessionIDs []uuid.UUID) (int64, error)
func AccountDeleted(ctx context.Context, tx pgx.Tx, userID uuid.UUID) error
func Cleanup(ctx context.Context, pool *pgxpool.Pool, now time.Time, log *slog.Logger) (CleanupReport, error)

package subscribers
const SubscriberAccounts = "notify.accounts"
func Accounts(d Deps) []events.Subscription // sessions_revoked, user_deleted — EveryEvent

package jobs
func NewCleanupWorker(d WorkerDeps) (*CleanupWorker, error) // maintenance, 10 мин
```

**Поведение:**
- **Регистрация** — одна `db.InTx`: два advisory-замка (`notify.fid:<sha256 FID>`, `notify.session:<id>`) по возрастанию значения → строка с
  этим FID **и** этой сессией есть — обновить её, `id` и `created_at` прежние: по `id` устройства отправка помнит, кому пуш уже ушёл, и
  новый `id` дал бы второй пуш; иначе — удалить строки с этим FID **или** этой сессией и вставить новую. `registered_at` обновляется всегда.
  `notifications_allowed = false` — строка есть. Сессию берём только из `Principal`, не из тела.
- **Снятие** — устройство своей сессии; не было — успех.
- **`sessions_revoked`** — удалить устройства по `session_ids`; пустой список — ничего. **`user_deleted`** — все строки игрока: устройства,
  записи (доставки — каскадом), предпочтения, настройки, согласия. `notification_city_fanouts.called_by` остаётся: `id` — «надгробие» (спека
  §3.10).
- **Чистка** — порциями, каждая своя транзакция, шаги независимы (`errors.Join`): записи и рассылки старше 90 суток, доставки — 30,
  устройства без живой сессии или с `registered_at` старше 90 суток, строки удалённых аккаунтов (пропущенное событие). Граница строгая.
  Отчёт — числа.

**Режимы отказа:** один телефон, два аккаунта подряд без выхода; два запроса регистрации разом; регистрация после отзыва сессии; повтор с
тем же `Idempotency-Key`; событие удаления раньше регистрации; удаление идёт, а доставка пишет запись тому же игроку; чистка оборвана на
середине.

**Tests** (`api`, `worker`):
- `TestDeviceMovesToNewUser`: FID игрока А → вход Б без разрешения → строка одна, у Б, `allowed = false`; у А живых устройств нет.
- `TestRegisterReplacesOwn`: новый FID той же сессии — строка одна, новая; тот же FID и сессия — `id` и `created_at` прежние, меняются
  `registered_at` и `allowed`, строка доставки `sent` по-прежнему указывает на живое устройство.
- `TestRegisterSameFIDConcurrent` (`-count=5`): тест держит advisory-ключ FID, две регистрации встают на нём (`WaitLockWaiters(2)`),
  отпускает — обе успешны, строка одна.
- `TestSessionsRevokedSubscriber`: 100 сессий, чужие целы. `TestRegisterAfterRevoke`: строка появилась, живых — ноль, чистка удалила.
- `TestUserDeletedWipesAll`: таблицы берутся из `pg_constraint` (все FK таблиц модуля на `users`), строка посеяна в каждой; после события —
  ноль везде, кроме `notification_city_fanouts`; соседний игрок цел.
- `TestDeletedMissedEvent`: удалённый без события — вычищен чисткой. `TestCleanupBounds`: ровно срок остаётся, на секунду старше — нет;
  порция + 1. `TestForeignDevice`: чужую сессию через ручку не снять.

**Подсадка:** не удалять строку прежнего хозяина FID → `TestDeviceMovesToNewUser` (`23505`); убрать advisory-замки →
`TestRegisterSameFIDConcurrent` (ожидающих на замке нет, `WaitLockWaiters` упадёт по сроку); повторную регистрацию делать удалением и
вставкой → `TestRegisterReplacesOwn`; забыть `notification_consents` в `AccountDeleted` → `TestUserDeletedWipesAll`; `>=` вместо `>` на
границе → `TestCleanupBounds`.

**Done when:** `go test -p 2 ./internal/notify/internal/app/... ./internal/notify/subscribers/... ./internal/notify/jobs/... -run '<свои
тесты>'`; `go vet ./internal/notify/...`.

**Ловушки:** FID в журнал и в текст ошибки `23505` (`pgconn.PgError.Detail` содержит значение ключа!) не попадает — ошибку вставки
оборачивать без `Detail`; у `worker` на `push_devices` нет `INSERT` и `UPDATE`; `DELETE` по порции — с `id IN (SELECT … LIMIT)`.

**Не трогай:** `queries/**`, `internal/app/{record,alive,push,inbox}*.go`, `subscribers/all.go`, `jobs.AddWorkers`, `jobs.Periodic`,
`cmd/**`.

**Коммит:** «notify: устройства, выход и удаление аккаунта, чистка».

## Task 9а: Отправка — решение: шаги 1–6, серия, захват, постановка письма

**Риск:** A (пуш ночью, пуш чужому, второй пуш). **После Task 2 и 5а; `Texts` не нужен, `Alive` — подделка.**

**Цель:** спека §3.4 (шаги 1–6, кроме городского предела — Н2), §3.6 (чтение при отправке), §3.7 (когда ставить письмо), §3.10; Р5, Р6, Р9,
Р16; R10, R19, R20.

**Files:** Create `backend/internal/notify/internal/app/{push_steps.go,mail_enqueue.go}` + тесты.

**Interfaces (Produces):**
```go
package app
type PushDeps struct { Pool *pgxpool.Pool; Clock clock.Clock; Log *slog.Logger; River tasks.Inserter; Sender push.Sender
    Texts Texts; Alive Alive; FlagOn func(context.Context) (bool, error) }
type Next struct { Done bool; Snooze time.Duration; Err error } // ровно одно; Err — код без тела
type SendPlan struct { Note Note; To Person; Kind domain.Kind; Settings domain.Settings; Targets []SendTarget } // захваченные строки
type SendTarget struct { DeliveryID, DeviceID uuid.UUID; FID, Platform string; FirstAttempt time.Time } // String() — без FID
func prepareSend(ctx context.Context, d PushDeps, noteID uuid.UUID) (*SendPlan, Next, error) // план пуст — решает Next
func captureDue(state, errorCode string, lastAttempt, now time.Time) bool // R10, чистая функция
type MailResult int // MailQueued | MailExists | MailDenied; первые два — исход mailed
// mailLocked — единственная точка письма: есть строка пуша sent (кроме MailAlways) — MailDenied; domain.MailAllowed → строка email
// (уже есть — MailExists) → mail.send {tasks.MailKind, id записи} с приоритетом 4.
func mailLocked(ctx context.Context, tx pgx.Tx, d PushDeps, n Note, k domain.Kind, r domain.MailReason, s domain.Settings) (MailResult, error)
```

**Поведение** — шаги 1–6 §3.4; уточнения:
- **Шаги 1–5** — чтения без транзакции на каждой попытке заново: запись, получатель, `Alive`, настройки, устройства, флаг, тишина. Запись с
  `outcome` — выход. Любой выход с исходом — через `Finish` (R20): один телефон уже принял пуш — исход `sent`, письма нет, что бы ни
  показали шаги 2–6 на повторе.
- **Шаг 4, порядок причин:** `domain.ReasonNow(настройки, вид, взрослый)` даёт `ReasonMuted` или `ReasonGroupOff`; флаг выключен или
  `!Sender.Enabled()` → `ReasonPushDisabled`; нет живого устройства → `ReasonNoPush`. Письмо поставлено или уже стоит — `mailed`, нельзя —
  `muted`, `muted`, `off`, `no_device`. `MailAlways` при живом пуше — причина `ReasonNoPush`, письмо ставится, задача идёт дальше.
- **Шаг 5:** тишина кончится не раньше `push_until` — письмо (`ReasonNoPush`) или `expired`.
- **Шаг 6** — `db.InTx`: `LockPlayer` → запись перечитана → серия (более новая запись серии с `push_until` — `superseded`; последний пуш
  моложе 15 минут — отложить) → захват строк (R10): решает `captureDue` в Go, запросы только читают и пишут. Захватить нечего: есть свежая
  `sending` — отложить на минуту, все строки конечные —
  сначала `mailLocked(ReasonNoPush)`, затем `Finish(failed)` (с `sent` или `mailed` он сам запишет их; случай «один телефон `400`, со второго
  вышли раньше десятой минуты» — в `TestMailRules`).

**Режимы отказа:** воркер убит до захвата; рескьюер вернул задачу через час рядом с задачей обхода; настройка сменилась, пока задача ждала;
первый телефон принял, а человек выключил группу; срок записи — ровно «сейчас»; строка `failed` двухминутной давности.

**Tests** (роль `worker`; `push.Memory`, подменные часы):
- `TestPushSteps`: таблица — по строке на каждый исход §5.2, кроме `capped` и `sent`; граница `now = push_until` — `expired`.
- `TestCaptureTable`: строки нет, `sending` с кодом, `sending` 1 мин 59 с и 2 мин 1 с, `sent` 3 мин и сутки, `failed` 3 мин с кодом →
  берётся или нет; `sent` и `failed` — никогда.
- `TestSentWinsOnRetry` (Review Focus 7): есть строка `sent`; «Отключить все», группа, удалённое второе устройство, более новая запись серии
  — исход `sent`, строки `email` нет.
- `TestSettingsReadAtSend` (Review Focus 3): задача отложена до 08:07; за это время «Отключить все», группа, новая тишина, возраст, город,
  флаг — по случаю на каждое. `TestDeviceMovedWhileWaiting` (Review Focus 5); `TestNoSessionNoPush`: сессия истекла молча.
- `TestSeriesOnePush` (`-count=5`): две заявки разом — тест держит замок игрока, обе задачи встают на нём, отпускает: одна захватила строки,
  другая `superseded` или отложена; через 15 минут — не больше одной ещё.
- `TestMailRules`: пять видов с «Пм» × причины §3.7 — строка `email` и задача с приоритетом 4; второй раз — `MailExists` и исход `mailed`;
  `team_claim_filed` — и письмо, и захваченный пуш, а при «Отключить все» — ни того, ни другого.

**Подсадка:** убрать из `captureDue` проверку `state = 'sending'` → `TestCaptureTable`; читать настройки в момент записи →
`TestSettingsReadAtSend`; убрать `LockPlayer` → `TestSeriesOnePush` (ожидающих на замке нет); не проверять сессию при выборе устройств →
`TestNoSessionNoPush`; `now <= push_until` → `TestPushSteps`; `mailLocked` без проверки строки `sent` → `TestSentWinsOnRetry`.

**Done when:** `go test -p 2 ./internal/notify/internal/app/... -run '<свои тесты>'`; `-count=5` у `TestSeriesOnePush`; `go vet
./internal/notify/...`.

**Ловушки:** письмо ставить `InsertTx` с `&river.InsertOpts{Priority: 4}` — очередь `mail` придёт из `SendArgs`; вид письма —
`tasks.MailKind`, `notify/mail` импортировать нельзя (цикл); условия, которые подсаживаем, держать в Go: `sqlc` у другого держателя.

**Не трогай:** `queries/**`, `internal/{text,fcm,domain}/**`, `internal/app/{record,alive,devices,inbox,settings,outcome}.go`, `cmd/**`.

**Коммит:** «notify: решение об отправке — шаги, серии, захват, постановка письма».

## Task 9б: Отправка — FCM, разбор ответов, повторы, брошенные отправки

**Риск:** A (двойной пуш, вечные повторы). **После Task 9а и 6.**

**Цель:** спека §3.4 (шаг 7, «Ответы FCM», падение воркера), §3.7 (письмо через 10 минут), §3.10; Р6, Р13; R8–R10, R20, R21.

**Files:** Create `backend/internal/notify/internal/app/{push.go,push_send.go,sweep.go}` + тесты,
`backend/internal/notify/jobs/{push.go,sweep.go}` + тесты.

**Interfaces (Produces):**
```go
package app
func PushOne(ctx context.Context, d PushDeps, noteID uuid.UUID) Next // prepareSend → отправка → итог
func SweepAbandoned(ctx context.Context, d PushDeps) (int, error)

package jobs
func NewPushWorker(d WorkerDeps) (*PushWorker, error)   // очередь notify; Timeout 30 с; MaxAttempts 1000; NextRetry — domain.RetryDelay
func NewSweepWorker(d WorkerDeps) (*SweepWorker, error) // очередь notify, приоритет 1; Timeout 1 мин
```

**Поведение:**
- `Next.Snooze` → `river.JobSnooze` (попыток не тратит), `Next.Err` → повтор по `NextRetry`.
- **Шаг 7** — до пяти устройств одновременно, у каждого запрос 10 с. Итог — одной транзакцией на ctx без отмены: `sent` и `message_id`;
  `ErrUnregistered` — удалить устройство; отказ — `failed` с кодом; `RetryError` — строка остаётся `sending` с `error_code`. Ни одного
  устройства не осталось — шаг 4 заново. Повторов не ждём — `Finish`: хоть одно приняло — `sent`; все отказали — письмо или `failed`.
- **`Retry-After`** (R21): `429` — квота проекта, а не телефона, поэтому ждёт вся задача: `Snooze` = наибольший `After`, но не дальше
  `push_until`; FCM до срока не зовём. Срок уходит за десятую минуту от первой попытки — `mailLocked` ставится **сразу**: пуш за эти десять
  минут всё равно не пройдёт. Так же ждёт любой ответ с `After > 0` (`503`, сервер токенов); `5xx` и сеть без срока — `Next.Err`.
- **Письмо не ждёт:** есть устройства в повторе, ни одно не приняло и с первой попытки прошло 10 минут — `mailLocked`, повторы дальше.
  `push_until` вышел — `mailLocked(ReasonNoPush)`, затем `Finish(failed)`: `sent` или `mailed` он выберет сам.
- **`ErrUnauthorized`** — `ERROR` в журнал (тревога), устройства целы. **Значок** iOS — непрочитанные без городских.
- **`SweepAbandoned`** — строки `sending` без `error_code` старше 2 минут у записей без `outcome` → новая `notify.push`, у которой `After` =
  `last_attempt_at` брошенной попытки (секунды unix): два обхода подряд видят ту же попытку и ставят одну задачу, следующая брошенная
  попытка — новую. Это «номер попытки» §3.4 без счётчика в базе.

**Режимы отказа:** воркер убит между захватом и ответом, между ответом и записью; FCM лежит дольше `push_until`; ответ медленнее 10 с на
всех устройствах; `Retry-After` в час при первой же попытке; запись удалена вместе с аккаунтом посреди отправки.

**Tests** (роль `worker`; `push.Memory`, подменные часы):
- `TestPushTwiceOneSend`: повтор задачи после `sent` — ноль отправок.
- `TestTwoDevicesPartial` (Review Focus 2): первое приняло, второе отвечает `503` **четыре раза подряд, часы между повторами сдвигаются
  больше чем на 2 минуты** — у первого за всё время ровно одна отправка, у второго пять, исход один. Второй случай: первое — `failed`
  (`400`) — тоже одна.
- `TestSentSurvivesCancel` (Review Focus 1): хук `OnSend` отменяет ctx и возвращает успех → строка `sent`, второй прогон — ноль.
- `TestFCMAnswers`: каждый ответ Task 2 × одно и два устройства → строка, исход, устройство цело или удалено, `Next`.
- `TestMailAfterTenMinutes`: `503` подряд → письмо на седьмой попытке, пуш продолжается. `TestRetryAfterHour`: `429` с часом → письмо сразу,
  следующий запрос к FCM — не раньше часа; `429` с минутой → письма нет, пока не прошло 10 минут; одно устройство приняло — письма нет
  вовсе.
- `TestSweepAbandoned`: `sending` 3 минуты — новая задача и отправка; с кодом `UNAVAILABLE` — нет; два обхода — одна задача; возвращённая
  через час прежняя задача — ноль отправок.
- `TestNoteDeletedMidSend`: аккаунт удалён между захватом и ответом — задача завершена без ошибки.
- `TestPushArgsAndErrorsPrivate`: аргументы, `Next.Err`, журнал — без ника, названия, FID.

**Подсадка:** писать итог на ctx задачи → `TestSentSurvivesCancel`; `captureDue` без `state` → `TestTwoDevicesPartial` (первый же повтор
шлёт принявшему телефону); обходу брать строки с `error_code` → `TestSweepAbandoned`; письмо только по десятой минуте при `After` в час →
`TestRetryAfterHour`.

**Done when:** `go test -p 2 ./internal/notify/internal/app/... ./internal/notify/jobs/... -run '<свои тесты>'`; `go vet
./internal/notify/...`.

**Ловушки:** River уникальность по аргументам считает и выполненные задачи (сутки) — поэтому `After` в аргументах; `JobSnooze(d)` с
отрицательным `d` паникует; `MaxAttempts` — `smallint`.

**Не трогай:** `queries/**`, `internal/{text,fcm,domain}/**`, файлы Task 9а (баг — в отчёт), `jobs.AddWorkers`, `cmd/**`.

**Коммит:** «notify: отправка пушей — ответы FCM, повторы, брошенные отправки».

## Task 10а: Письма — адрес из `identity` и сборщик `notify.message`

**Риск:** A (адрес почты, письмо против воли человека). **После Task 5а и 6; `Alive` в тестах — подделка.**

**Цель:** спека §3.7, §10 (`MailAddresses`); Р14; R11, R19.

**Files:**
- Create: `backend/internal/identity/{mail_addresses.go,mail_addresses_test.go}`, `backend/internal/notify/mail/{composer.go,
  composer_test.go}`
- Modify: `backend/locales/{ru,en}.json` (ветка `notify.mail.*`)

**Interfaces (Produces):**
```go
package identity
func NewMailAddresses(pool *pgxpool.Pool) *MailAddresses
func (m *MailAddresses) Address(ctx context.Context, userID uuid.UUID) (address string, ok bool, err error) // ok = false: удалён, период удаления, нет

package mail // notify/mail
type Deps struct { Pool *pgxpool.Pool; Clock clock.Clock; Texts app.Texts; Alive app.Alive; Addresses notify.Addresses; Catalog *i18n.Catalog }
func Register(r *pmail.Registry, d Deps) error // вид — tasks.MailKind
```

**Поведение:**
- **Адрес** — существующий запрос `MailUserByID` (`sqlc` не нужен); `ok = false` — только `pending_deletion`, `deleted` и нет строки.
  `banned` адрес отдаёт: срочный бан мог истечь раньше чистки (R4), действующий отсекает `People`.
- **Письмо:** запись → получатель → `Alive` → `domain.MailAllowed` с **текущими** настройками → текст канала `Mail` → адрес. Причину сборщик
  **выводит** — `domain.ReasonNow` (R19): в базе она не хранится. Тема — заголовок; тело — тело уведомления, «Открой приложение», словами —
  где выключить такие письма, `mail.footer`. **Ссылок нет** (R11).
- Записи нет, повод устарел, получатель закрыт, письмо выключено — `mail.ErrSkip`; ошибка базы — ошибка. В тексте ошибки — вид и id записи.

**Режимы отказа:** письмо поставлено, а человек выключил «Письма о важном» или все пуши; срочный бан истёк, статус ещё `banned`; аккаунт в
периоде удаления; у вида нет шаблона.

**Tests:**
- `TestMailAddresses`: пять статусов и нет строки — адреса нет только у последних трёх из шести случаев.
- `TestComposeTable`: пять видов × `ru`, `en` × взрослый и ребёнок. `TestMailRechecks`: каждая причина `ErrSkip`, «Отключить все» после
  постановки — `ErrSkip` у `account`; сбой базы — не `ErrSkip`.
- `TestMailHasNoLinks`: ни в одном письме, текст и HTML, нет `http`, `/t/` и slug; `team_transfer_offered` ребёнку — ни названия, ни slug ни
  в теме, ни в теле.

**Подсадка:** `Address` отдаёт адрес при `pending_deletion` → `TestMailAddresses`; не перечитывать настройки → `TestMailRechecks`; дописать
slug в тело → `TestMailHasNoLinks`.

**Done when:** `go test -p 2 ./internal/notify/mail/... ./internal/identity -run 'MailAddresses'`; `go vet ./internal/notify/...
./internal/identity/...`; `prettier --check backend/locales`.

**Не трогай:** `notify/internal/**`, `identity/internal/**`, ветки локалей, кроме `notify.mail.*`; `cmd/**`.

**Коммит:** «notify: письма — адрес из identity и сборщик».

## Task 10б: Сборка воркера, реестры, сквозные проверки, документы

**Риск:** A (реестры двух бинарников, утечка в журнале). **Последняя задача бэкенда: после Task 7б, 7в, 8, 9б, 10а, 11. Матчей не ждёт —
только общих файлов (правило «кто готов первым»).**

**Цель:** спека §10 (платформа), §11.1, §11.4, §12 (сквозное), §14; R8, R9, R11.

**Files:**
- Create: `backend/cmd/internal/workerhost/{notify.go,notify_test.go}`
- Modify: `backend/internal/notify/jobs/{workers,periodic}.go`, `backend/internal/notify/subscribers/subscribers.go` (включить всё);
  `backend/cmd/internal/workerhost/{registry.go,workerhost.go,registry_test.go}`; `backend/internal/platform/queue/foreign.go`;
  `backend/cmd/admin-api/maintenance_test.go`; документы §14 спеки, кроме сделанного в Task 2–4: `docs/{01-домен-и-правила,
  02-архитектура}.md`, СБ (§4.6, §9.1, §9.2, §9.4, §11, §13), `design/README.md`, `.claude/rules/backend-platform.md` (письма `notify` в
  очереди `mail` с приоритетом 4, брошенные отправки возвращает `notify.sweep`); спека `notify` §3.7, §11.1 и Р14 — «в Н1 писем со ссылками
  нет, строки и адрес сайта — со спекой веба», §14 — убрать «рескьюер через 2 минуты»

**Поведение:**
- **Сборка.** `Prepare` читает `config.WorkerNotify` и строит отправитель **до базы** — негодный ключ останавливает старт. HTTP-клиент FCM —
  экспортируемое поле `Base.NotifyHTTP *http.Client` (`nil` — свой): тест ставит его между `Load` и `Prepare`, `Prepare` передаёт в
  `SenderConfig.HTTPClient`. Подписи `Load` и `Prepare` не меняются: `cmd/api/embed.go` и `cmd/worker` не трогаем. `Run` собирает `notify`
  на пуле воркера и вставляющем клиенте.
- Включаются три исполнителя, две периодики (`notify.sweep` — минута, `notify.cleanup` — сутки, обе `RunOnStart`) и 27 подписок.
  `WorkerKinds`: `notify.push` 30 с, `notify.sweep` 1 мин, `notify.cleanup` 10 мин. Вид письма — в реестре `mail`.
- Строка старта воркера называет вид отправителя (`none`, `fcm`), не ключ. `WORKER_NOTIFY_WEB_ORIGIN` проверяется, но никуда не идёт.

**Режимы отказа:** ключ задан, а `SENDER = none`; переигровка событий (`worker events replay`) без ключей Firebase и почты работает; прежний
воркер встретил новый вид письма; admin-api стал лидером River.

**Tests:**
- `TestMailAddressesOnlyInWorkerhost` — разбор импортов и вызовов: `cmd/api` и `cmd/admin-api` функцию не зовут.
- `TestWorkerKinds`, `TestWorkerKindsQueues`, `TestPeriodicSameInBothBinaries` (оба), `TestWorkerSubscriptions` (все 27),
  `TestWorkerMailsNotify`, `TestRescuerKeepsWorkerJobs`.
- `TestNotifyEndToEnd` (`cmd/internal/workerhost`, настоящий River на тестовой базе, **настоящий клиент FCM**: `Base.NotifyHTTP` с
  транспортом, который уводит запросы к Google и за токеном на `httptest`): заявка в команду **настоящим сценарием** `teams` → событие →
  запись → пуш капитану → `sent`; то же без устройства у передачи капитанства → письмо в `mail.Memory`, без ссылки, хотя `WORKER_NOTIFY_WEB_ORIGIN` задан (`Prepared.sender` для этого — интерфейс `mail.Sender`, сейчас конкретный
  `*mail.SMTP`, `workerhost.go:66`); флаг выключен — письмо есть, запроса к FCM нет.
- `TestNoPrivateDataAnywhere` (Review Focus 6): после сквозного прогона с отказами FCM, в теле которых FID и заголовок, — поиск ника,
  названия команды, текста, почты и FID в `notifications`, `notification_deliveries`, `river_job` (`args`, `errors`, `metadata`) и журнале —
  не найдены; `fid` есть только в `push_devices`.
- `TestStartRejectsBadCredentials`: негодный ключ — отказ до подключения к базе, ключа в ошибке нет.

**Подсадка:** убрать строку `notify.sweep` из `WorkerKinds` → `TestWorkerKinds`; забыть периодику → `TestPeriodicSameInBothBinaries`;
дописать тело ответа FCM в ошибку клиента → `TestNoPrivateDataAnywhere`; не передать `NotifyHTTP` в `NewSender` → `TestNotifyEndToEnd`.

**Done when:** `go test -p 2 ./internal/notify/... ./internal/identity ./internal/platform/queue/... ./cmd/internal/workerhost/...
./cmd/worker/... ./cmd/admin-api/...`; `go vet -tags wf_e2e ./cmd/...`; `git grep -n errNotBuilt -- backend/internal/notify` — пусто (Task
12 ещё не сдан — остаётся только `admin.go`).

**Ловушки:** `RunOnStart` на пустой базе не падает; `TestWorkerRiverMaintenance` считает периодики суммой списков; число `len(want)` в обоих
`TestPeriodicSameInBothBinaries` могли уже изменить матчи — прибавить к текущему, а не к 10; в `docs/01`, `docs/02` не переносить правила Н2
как построенные.

**Не трогай:** `notify/internal/**`, `notify/mail/**` (баги — в отчёт), `contracts/**`, `cmd/api/**`, секции матчей в реестрах.

**Коммит:** «notify: сборка воркера, сквозные проверки, документы».

## Task 11: Входящие, настройки, публичные ручки, сборка `cmd/api`

**Риск:** A (чужие записи, согласие, защита ребёнка). **После Task 6 и 8, общая волна 5; `cmd/api` и `httpapi/public` делит с m11б — первым
берёт тот, кто готов.**

**Точка отреза:** контекст перевалил за 300 тыс. — `settings.go` в `app` и `httpapi` с тестами (`TestPatchKeepsOthers`,
`TestCityConsentJournal`, `TestMinorSettings`, `TestLockedGroups`) берёт новый исполнитель. Устройства, входящие и сборка `cmd/api` сдаются
без него, две операции настроек остаются в `pendingNotify` до его сдачи.

**Цель:** спека §3.6, §6.1–6.3, §3.5 (показ); Р4, Р15; R7, R13. Семь операций; две остаются `501` до Н2.

**Files:**
- Create: `backend/internal/notify/internal/app/{inbox.go,settings.go}` + тесты, `backend/internal/notify/httpapi/{devices.go,inbox.go,
  settings.go}` + тесты, `backend/cmd/api/notify_test.go`
- Modify: `backend/internal/notify/service.go` (тела методов), `backend/internal/notify/httpapi/handler.go` (`New(svc)`; нулевой — `501`);
  `backend/cmd/api/main.go` (`newNotify`, каталог `i18n.Load(locales.FS)` — до базы); `backend/internal/httpapi/public/{
  pending_notify_test.go,nostub_test.go,fakes_test.go}`

**Поведение:**
- **Список** — курсор page v1 `(created_at, id)`, новые сверху, фильтр `unread`; тексты пачкой канала `Inbox`; строка без шаблона
  пропускается, курсор — по последней **прочитанной из базы**, а не показанной: иначе страница из одних пропусков оборвала бы список.
- **Счётчик** — 0–99 и `more`, без городских видов. **Прочитать** — `ids` либо `up_to_id`, обе или ни одной — `422`; чужой id — молча;
  `up_to_id` чужой или нет — ничего не прочитано. Ответ — счётчик из той же транзакции.
- **Настройки** — 11 групп по порядку `Groups()`; `push`, `email` — `{enabled, locked}`; закрыты: обе группы без тумблера, городские у
  ребёнка (`enabled: false`). `timezone` — пояс города; города нет — `UTC`. `minimum` — у несовершеннолетнего.
- **Правка** — одна `db.InTx`: `LockPlayer` → `People` → проверки → `UPSERT` присланного → журнал согласий → ответ. Незнакомая группа,
  закрытый тумблер, канал без тумблера, `from = to`, пустое тело — `422 validation.failed` по полю. Включение городской: ребёнку — `422
  notify.minor_restricted`; без версии или с незнакомой — `422 notify.consent_outdated`; строка журнала — в той же транзакции. Тишина
  ребёнка уже минимума или `enabled: false` — `minor_restricted`. Группа названа дважды — `422`.
- Все ответы — `Cache-Control: private, no-store`; гость — `401`.

**Режимы отказа:** два телефона правят разные поля; повтор с тем же ключом после обрыва; ребёнок стал взрослым между чтением и правкой; язык
заголовка неподдерживаемый; прочитать во время прихода новых; запись удалена чисткой между страницами.

**Tests** (роль `api`; HTTP — `cmd/api` на настоящей сборке с валидатором контракта):
- `TestListPaging` (property: страницы по 1, 7, 100 — каждая запись ровно раз, пропущенный вид внутри); `TestUnreadCount`: 99, 100, 101;
  городской вид, подставленный тестом в `@city_kinds`, не считается.
- `TestReadUpTo`: пришедшее после верхней записи остаётся непрочитанным; `TestReadForeign`: чужой id в `ids` и `up_to_id` — чужая запись
  цела, ответ — `200`.
- `TestPatchKeepsOthers` (`-count=5`): два телефона под замком игрока правят тишину и группу — обе правки на месте.
- `TestCityConsentJournal`: да, повтор да, новая версия (список известных версий тест подставляет), нет — четыре запроса, три строки; язык —
  из заголовка. Включить без строки журнала нельзя: `INSERT` журнала с ошибкой — тумблер не изменился.
- `TestMinorSettings`: ребёнок, неизвестный возраст, день совершеннолетия; сохранённая взрослая тишина 01:00–05:00 показана ребёнку как
  22:00–08:00. `TestLockedGroups`.
- `TestNotifyHTTP`: каждая операция — успех и каждый код `x-error-codes`; `TestNotifyForeignUser` — чужой ничего не видит и не меняет;
  `TestNotifyIdempotency` — обрыв после коммита, повтор отдаёт сохранённый ответ; `TestInstallationIDNotLogged`: FID нет ни в журнале
  запроса, ни в `idempotency_keys`, ни в ответе; `TestNotifyWriteRateClass`.
- `TestPendingNotifyExpire`, `TestNoStubOperations`: осталось ровно две операции, и это операции с пометкой «Ещё не построено».

**Подсадка:** `UPSERT` всех столбцов вместо присланных → `TestPatchKeepsOthers`; согласие отдельной транзакцией или без журнала →
`TestCityConsentJournal`; `up_to_id` без сравнения `id` при равном `created_at` → `TestReadUpTo` (две записи одной миллисекунды); убрать
`user_id` из условия прочтения → `TestReadForeign`; курсор по показанной строке → `TestListPaging`.

**Done when:** `go test -p 2 ./internal/notify/... ./internal/httpapi/public/... ./cmd/api/... -run '<свои тесты>'`; `go vet ./cmd/...
./internal/httpapi/...`; `go vet -tags wf_e2e ./cmd/api`.

**Ловушки:** `internal/httpapi/public` видит у модуля только корень, `httpapi` и `admin`; `cmd/api` ключа Firebase не читает и `Sender` не
собирает; сервис — на пуле `api`, текст — под его правами; `TestNoStubOperations` требует годные тела для `opsBase` — они уже есть (Task 3).

**Не трогай:** `internal/{text,domain}/**`, `internal/app/{record,push,devices}*.go`, `queries/**`, `cmd/internal/workerhost/**`.

**Коммит:** «notify: входящие, настройки, публичные ручки».

## Task 12: Админка — «Уведомления» в карточке игрока

**Риск:** B (одно чтение; персональные данные). **Общая волна 6, держит pnpm; после Task 5б. `httpapi/admin` и `cmd/admin-api/main.go` делит
с m12, `apps/admin/messages` и `shots` — с m13: первым берёт тот, кто готов.**

**Цель:** спека §7; R12. Блок отвечает поддержке на «Не приходят уведомления».

**Files:**
- Create: `backend/internal/notify/internal/app/admin.go` + тест, `backend/internal/notify/admin/state.go` + тест,
  `backend/cmd/admin-api/notify_wiring_test.go`; `apps/admin/src/features/players/{NotificationsBlock.tsx,NotificationsBlock.test.tsx,
  notificationQueries.ts}`
- Modify: `backend/internal/notify/{admin.go,admin/handler.go}` (`New(svc)`), `backend/internal/httpapi/admin/{fakes_test.go,
  nostub_test.go}`, удалить `backend/internal/httpapi/admin/pending_notify_test.go`; `backend/cmd/admin-api/main.go` (`assemble`);
  `apps/admin/src/features/players/{ProfilePage.tsx,ProfilePage.test.tsx,profileLabels.ts,players.module.css}`,
  `apps/admin/src/test/players.ts`, `apps/admin/src/shots/fixtures.ts`, `apps/admin/messages/{ru,en}.json` (тексты блока и подпись действия
  `audit.actions.notify.state_read`), `apps/admin/src/features/audit/labels.test.ts` (нет — создать), `.claude/rules/admin-identity.md`

**Поведение:**
- **Сервер.** Право `players.profiles.read`; игрока нет, удалён, без города, чужой город модератора — один `404 players.not_found` с той же
  работой с базой (образец — `players` `AdminProfile`). Причина — `pdheader.AccessReason`; чтение — `audit.WriteRead` (`notify.state_read`,
  объект — игрок, `scope_city_id` — его город, причина — в `reason`), без содержимого ответа.
- `devices[]` — платформа, разрешение, дата; `last_push` — последняя запись с исходом: вид, исход, код ошибки отправки, время попытки;
  `muted_groups` — выключенные человеком, а не выключенные по умолчанию; `quiet_hours` — действующие; `push_enabled` — флаг.
- **Экран.** Блок «Уведомления» после «Показ всем»: один запрос с той же причиной (`ONE_READ`, ключ без причины), своя загрузка и своя
  ошибка — карточка от него не зависит. Первой строкой — вывод словами: «Пуши выключены на сервере», «Игрок отключил все пуши», «Нет
  устройства», «На телефоне нет разрешения», «Последний пуш: ушёл / не прошёл …»; ниже — факты. Незнакомый исход, вид или платформа —
  «Другое значение».

**Tests:** `TestAdminStateScope` (четыре роли × свой, чужой, без города, удалён), `TestAdminStateFields` (роль `admin`; в JSON нет `fid`,
текстов, id записей), `TestAdminStateJournal` (одна запись с причиной; битая причина — `400`/`422`, записи нет), `TestNoStubOperations` и
`TestPermissionsAllOperations` без списков; `NotificationsBlock.test.tsx` — каждый вывод словами и порядок их важности, ошибка блока не
роняет карточку, один запрос после фокуса окна и `online`, причины нет в ключе и storage; `labels.test.ts` — у `notify.state_read` в
«Журнале действий» есть подпись на `ru` и `en`, а не голый код; локали `ru` и `en`; снимок `./task admin:shots -- players/<id> --out
.superpowers/sdd/<сессия>/shots/n12/`.

**Подсадка:** чужой город модератору — `403` вместо `404` → `TestAdminStateScope`; `SELECT *` устройств → `TestAdminStateFields` (`42501`);
убрать подпись действия → `labels.test.ts`; `staleTime` по умолчанию → `NotificationsBlock.test.tsx` («один запрос»).

**Done when:** `go test -p 2 ./internal/notify/... ./internal/httpapi/admin/... ./cmd/admin-api/... -run '<свои тесты>'`; `pnpm --filter
admin test -- src/features/players src/features/audit src/i18n`; eslint и prettier своих файлов; контроллер — `admin:typecheck`.

**Ловушки:** `cmd/admin-api/main.go` `riverConfig` не трогать — периодику включает Task 10б; у роли `admin` колоночный `SELECT` — запрос
перечисляет столбцы; `ProfilePage` держит фокус на заголовке — блок его не забирает.

**Не трогай:** `apps/admin/src/api/gen/**`, `apps/admin/src/features/matches/**`, `cmd/admin-api/maintenance_test.go`.

**Коммит:** «notify: состояние уведомлений в карточке игрока».

## Финал: ревью и слияние

1. **Документы по готовому коду** (контроллер): `CLAUDE.md` — «File structure» (`internal/notify`, правило `backend-notify`),
   `backend/migrations/README.md` — сверка, `docs/deploy-dev.md` — на стенде письма «через 10 минут», повторы и утренние пуши опаздывают: он
   засыпает через 15 минут без запросов и догоняет при следующем. Это не поломка.
2. **Сводка нативщику** (текстом): семь операций построены, две отвечают `501`; правила §8; `kind` — открытая строка; пуш мог не дойти —
   читать входящие при каждом запуске.
3. **Ручная проверка на машине** (api + admin-api + worker, `none`, Mailpit): заявка в команду, приглашение ребёнку, передача капитанства
   без устройства → письмо без ссылок, «Отключить все», тишина, выход, вход другим, удаление аккаунта, блок в карточке.
4. **Ревью** `wf-reviewer` по областям: запись и тексты; отправка и письма; устройства, настройки и HTTP; миграции и права — и
   `spec-reviewer` параллельно → одна волна правок → узкая перепроверка → `./task ci` → общий PR с матчами по команде.
5. **До слияния — обязательный шаг контроллера; без ответа пользователя не сливать.** Слияние — это автодеплой, после него письма пойдут
   сразу, при выключенном `notify_push` и `SENDER=none`. Отправленное не отзывается, а отдельного выключателя нет: отключить почту значит
   отключить и коды входа. На Neon, только чтением:
   - [ ] старые таблицы пусты, goose стоит на последней миграции матчей;
   - [ ] сколько аккаунтов с настоящими почтами (домен не тестовый; в отчёт — числа, не адреса);
   - [ ] сколько открытых передач капитанства и запросов «капитан пропал», у скольких срок уже вышел: суточная сверка закроет их и это тоже
     письма;
   - [ ] пользователю показаны эти числа и список того, что начнёт приходить (группа «Аккаунт», при включённых «Письмах о важном»):

   | Вид | Кому и когда |
   | --- | --- |
   | `team_transfer_offered` | тому, кому передают команду |
   | `team_claim_approved` | прежнему капитану: модератор разрешил передать команду |
   | `team_transfer_closed` | одной или обеим сторонам: передачу отклонили, отменили или срок вышел |
   | `team_claim_filed` | капитану: команду просят передать; уходит и при работающих пушах |
   | `team_claim_decided` | заявителю: запрос отклонён |

   Писем о прошлом не будет: опубликованные события второй раз не приходят. Ответ пользователя — в `progress.md`.
6. **После слияния** — goose не ниже 40, флаг `notify_push` выключен, в журнале воркера — отправитель `none`.

## После ключей (не в Н1)

Начинается, когда пользователь завёл проект Firebase для разработки, а нативщик — сборку с FID (спека §13 п. 2, 3; §15).

- [ ] Ключ с правом только отправлять — в `WORKER_NOTIFY_FCM_CREDENTIALS` окружения воркера, `WORKER_NOTIFY_SENDER=fcm`; в чат, репозиторий
  и журнал ключ не попадает.
- [ ] FCM принимает `fid` на iOS и Android. Не принимает — правка в одном месте, `fcm/message.go`.
- [ ] FID приходит приложению **без** разрешения на уведомления: на этом держится защита чужого телефона (§3.3). Не приходит — вернуться к
  спеке.
- [ ] Какой код у FID из чужого проекта. `UNREGISTERED` вместо `SENDER_ID_MISMATCH` — устройство не удалять, а помечать (ответ 5 ревью r1).
- [ ] `collapse-id` и `tag` заменяют показанное; что видно после ночи без сети.
- [ ] Флаг `notify_push` на стенде включает контроллер, на проде — только пользователь.

## Что остаётся Н2

Все виды §4.3 и их подписки на golden-файлах матчей; таблица «Что видно о матче» §3.5; напоминания и ответ на перенос в `notify.sweep`;
`notify.city_fanout`, `notify.city_digest`, `city_new_teams` (`teams_read_teams.created_at` уже есть); предел `capped`; `getCityCall`,
`callCityToMatch`; порт `MatchShares` (`matches.NewShares`); сквозной сценарий матча; проверки §13 п. 6, 7. Перенос и приглашения — с планом
2 матчей, вызовы — с планом 3.

## Self-review

**Покрытие спеки (этап Н1):**

| Пункт спеки | Задачи |
| --- | --- |
| §3.1 запись; §3.2 кому; §9 подписчики | Task 7а (`Record`, `identity`, `players`, `pitches`, сброс 2FA), 7б (`teams`), 8 (`notify.accounts`); включение — Task 10б |
| §3.3 устройство | Task 5б (SQL), 8 (регистрация, выход, удаление), 9а (проверка сессии при отправке) |
| §3.4 отправка, ответы FCM, падение воркера | Task 2 (клиент, разбор), 5а (`Finish`), 7в («жив, пока»), 9а (шаги, серия, захват), 9б (отправка, повторы, обход); `capped` — Н2 |
| §3.5 текст, ники, запреты | Task 6 (и таблица видимости); таблица матчей — Н2 |
| §3.6 настройки, тишина, согласие | Task 1 (правила), 5а (`LoadSettings`), 11 (ручки, журнал), 9а (чтение при отправке) |
| §3.7 письма | Task 1 (таблица, причина), 9а (постановка), 9б (через 10 минут), 10а (сборка, адрес); ссылки — спека веба (R11) |
| §3.8, §3.9 напоминания, город | Н2; константы и группы — Task 1, таблица рассылок — Task 4 |
| §3.10 «что бывает не так» | Task 7а (порядок, повтор), 8 (выход, удаление), 9а (настройки), 9б (воркер, FCM); матчи — Н2 |
| §4.1 12 видов; §4.2 14 видов из 15 | Task 1 (каталог), 6 (текст), 7а и 7б (подписки), 7в («жив, пока»); `city_new_teams` и §4.3 — Н2 |
| §5 модель, права, сроки | Task 4; чистка — Task 8 |
| §6 контракт, коды, лимиты | Task 3; поведение — Task 8, 11 |
| §7 админка | Task 3 (контракт), 12 |
| §8 нативщику | Task 3 (описания), финал |
| §10 правки соседей, порты | Task 4 (представления), 10а (`MailAddresses`), 10б (реестры); поля событий teams — уже в коде; `MatchShares` — Н2 |
| §11 окружение, флаг, константы, задачи | Task 2; 4; 1; 9б, 8 и 10б |
| §12 тесты | распределены: приватность — 6, 7а, 9б, 10а, 10б; гонки — 8, 9а, 11; ночь — 1, 9а; права — 4, 5а, 5б |
| §13 проверки | п. 1 — Task 4; п. 2, 3 — «После ключей»; п. 4 — Task 7а и 9б (приоритеты), под рассылкой — Н2; п. 5 — Шаг 0; п. 6, 7 — Н2 |
| §14 документы | Task 2, 4, 5а, 10б, финал |

**Все 26 видов и 23 типа событий** `notify.inbox` перечислены в таблицах Task 7а (6 и 6) и 7б (20 и 17); `TestCatalogSubscribed` не даст
потерять вид или тип.

**Ошибки, найденные ревью плана матчей, — проверены здесь:** у каждой подсадки назван тест и причина, по которой он упадёт, а стражи замков
краснеют на каждом прогоне (`WaitLockWaiters`), а не «иногда»; столбцы и индексы для «уже сделано» и обхода — в Task 4 до заморозки; чтения
после коммита нет (R7), запись после сети — на ctx без отмены; сервисы, которых в admin-api не собрать, в `AdminDeps` не входят (нужны пул,
часы и флаги); пути параллельных задач не пересекаются (таблица владельцев).

**Размер:** 17 поручений. Самые крупные — Task 11 (точка отреза — `settings.go`), 9б (`sweep.go` с тестами) и 5а.
