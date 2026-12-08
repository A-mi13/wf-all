---
paths:
  - "backend/internal/pitches/**"
---

# Модуль pitches (поля, фото, предложения правки, жалобы на фото)

Спека — `docs/superpowers/specs/2026-12-03-pitches-design.md`; решения плана (R1–R18) и общие ограничения —
`docs/superpowers/plans/2026-12-03-pitches.md`. Задачи плана дополняют этот файл своими разделами.

- **Владение (спека §5, `archtest.Schema`).** Таблицы `pitches`, `pitch_photos`, `pitch_edit_proposals`,
  `pitch_photo_reports` пишет только `pitches`; соседи читают поле только через `pitches_read_pitches` (колонки —
  контракт модуля: удалить или переименовать — то же, что сломать API; `note` и решений модератора там нет) и
  функцию `nearby_pitches` (кандидаты в дубли: `pending` и `published`; «опубликованные и свои на проверке» — фильтр
  запроса модуля поверх неё). Чужое `pitches` читает только из представлений владельцев (`media_read_objects`,
  `identity_read_users`, `geo_read_city_settings`). Права ролей БД — ветка pitches в `platform/grants/grants.sql`
  (§5.3): строк поля и предложений не удаляет никто, жалоб — тоже (уходят каскадом от фото); `worker` — `SELECT` и
  колоночный `UPDATE (updated_at)` на `pitches` только ради замка подписчика `media`. Новое право — веткой там же и
  случаем в `grants_test.go` (`TestPitchesGrants`). Схема — `migrations/0030_pitches.sql`: CHECK пар «статус —
  поля» (правило статуса задаёт все поля решения), `id` и время — из Go, триггера `updated_at` нет.
- **Порядок замков (спека §3.13) — один на модуль.** Сценарий, меняющий поле, его предложения или фото: (1) строка
  `pitches` **отдельным оператором** `SELECT id FROM pitches WHERE id = $1 FOR UPDATE` (`FOR SHARE` — у
  `proposePitchEdit`, жалобы и `UseInTx`: им нужен только неизменный статус), всё прочее — следующими операторами уже
  под замком (`backend-schema.md`: «замок и чтение другой — двумя операторами»); два поля (слияние) — по возрастанию
  `id`; (2) строки `pitch_edit_proposals`, `pitch_photos`, `pitch_photo_reports` этого поля; (3) объект `media`
  (`media/intx` берёт его замок сам). Подписчик событий `media` и исполнитель слияния — так же. Порядок «предложение
  раньше поля» запрещён (`accept` ∥ `close` дали бы `40P01`): решение по предложению сначала находит поле отдельным
  чтением без замка, затем берёт замок поля, затем — предложение.
- **Аудит без свободного текста (спека §3.8).** В `before`/`after` всех действий модуля — `fields` (имена изменённых
  полей) и значения только нетекстовых: `surface`, `kind`, `formats`, флаги, `bookable`, `free`, цена и валюта,
  `district_id`, `location`, статус. `name`, `address`, `note` — только именем поля; комментарии решений (отклонения,
  предложения, закрытия, слияния) — в `reason`; комментарий жалобы — ни в аудит, ни в логи, при решении стирается
  (CHECK `pitch_photo_reports_comment`). В событиях — только id, коды и имена полей.
- **Единый 404.** Поле, которое пользователю не видно (спека §3.6: `pending` — автор, «по делу», модератор;
  `rejected` — только автор; `merged` — как исходное: опубликованное, `reviewed_at IS NOT NULL`, — все вошедшие,
  иначе как `pending`), — тот же `404 pitches.not_found`, что и несуществующее: то же тело и заголовки, та же работа с
  базой на каждой ветке. В админке модератор чужого города — тоже `404`.
- **«Живое» фото (R5).** Предел 3, обложка, флаг `no_photo`, `can_add_photo` считают строку `pitch_photos`, чей
  объект в `media_read_objects.state IN ('uploaded', 'processing', 'ready')`; предел держит сервис под `FOR UPDATE`
  поля (база не может: состояние объекта — в чужой таблице). Ответ `photos` — `media.Service.Images`: отклонённые и
  снятые туда не попадают.
- **Без хранилища (П6, режим `none` — стенд).** `startPitchPhotoUpload`/`attachPitchPhoto` → `503 media.unavailable`
  (отдаёт `media`); удаление и снятие проходят штатно; `can_add_photo = false` при `!media.Service.Available()`;
  флаг очереди `no_photo` не вычисляется, ответ очереди несёт `photos_available: false`. Поле, очередь и решения
  работают без фото.

## Сервис игрока (Task 4)

- **Сборка.** `pitches.New(Deps{DB, Clock, Geo, Media, PitchAccess})` (nil-зависимость или nil-порт — паника);
  сценарии — `internal/app`, корень переводит сигнальные ошибки в `*httpx.Error` (`codeErrors` в `service.go`),
  `*domain.FieldError` — в `422 validation.failed` по `body.<поле>`; типы ответов — псевдонимы `app` 1:1 со схемами
  контракта. Санкция — `pitches.ErrRestricted` (`403 identity.restricted`); допуск — только из сессии
  (`Principal.HasRole("captain", "city", cityID)`), в транзакции не перечитывается (спека §3.1).
- **Создание.** До транзакции: `geo.City` (нет или страна выключена — `422 city_not_found`), права, `ValidateNew`,
  75 км, район из `Districts`, валюта `CityDetails.Currency` только при цене. В `db.InTx`: `LockPendingQuota`
  (`pg_advisory_xact_lock(hashtextextended('pitches.pending:' || user_id, 0))` — тот же ключ держит страж
  `TestCreatePitchPendingLimit`) → `CountPending` → `InsertPitch` → `pitches.submitted` → чтение карточки.
- **Правка автора.** Город поля — чтением до транзакции (`AuthorPitchCity`: чужое = нет строки = 404), замок —
  `LockAuthorPitch` (`… AND submitted_by = $2 FOR UPDATE`: чужая строка не блокируется). Проверки с городом — только
  для присланного: 75 км — если точка изменилась, район — если прислан значением (архивный — 422; карточка архивный
  отдаёт `null`, поэтому «тот же» id клиент прислать не может), валюта — при изменении цены (Review Focus 2). Город
  не виден, а проверке он нужен, — `404 not_found`.
- **Чтения.** Карточка — транзакция только чтения (порты «по делу» получают её); районы — `geo.City` после неё (не
  виден город — `district: null`), фото и обложки — `media.Images` после неё. Обложка (`cover_id`) — первое живое фото
  в `ready`; нулевой uuid — обложки нет (sqlc не выводит NULL у `LEFT JOIN LATERAL`). Список города — курсор v2
  `pitches.city(name_normalized,id)`, `limit` 1–500 (≤ 0 — 100); `q` — `NormalizeQuery`, пусто — `400` по `query.q`
  (`minLength`, как у geo). «Мои площадки» — курсор v1, `page.Limit`.
- **sqlc.** Табличную функцию во `FROM` sqlc не разбирает (`table alias "n" does not exist`): `NearbyPitches` берёт
  кандидатов подзапросом `p.id IN (SELECT n.id FROM nearby_pitches(…) n)` и считает расстояние сам тем же
  `ST_Distance` по `geography`. Параметр с двумя приведениями пишется `sqlc.arg(x)::text::pitch_surface`: форма
  `@x::text::enum` ломает правку запроса (`syntax error at or near "xt"`).
- **Тесты.** `pitchestest` — порты `RelatedTo`, `FailingAccess`, посев `SeedCity`, `SeedDistrict`, `SeedUser`,
  `SeedCaptain` (Principal с допуском), `SeedPitch` (статус и поля решения прямым SQL). `media/mediatest` модулю
  импортировать нельзя (`TestModuleImportsRespectBoundaries`): media-сервис тестов собирается из `platform/blob`
  (память + `DevSigner`), объекты — своим SQL (`helpers_test.go`). Точки у границы 150 м — `ST_Project` в SQL, у
  границы 75 км — гаверсинус домена.

## Тексты поля (П10)

- `name`, `address`, `note` хранятся в NFC «как ввели» (`domain.storeText` = `freetext.CleanNFC`: «№» остаётся «№»,
  NFD собирается, крайние `unicode.IsSpace` обрезаны) — во всех точках: `ValidateNew`, `Merge`, `Diff` (сравнение «изменилось
  ли» — с хранимой формой). Содержимое `freetext.Check` проверяет по NFKC-копии, длину — по хранимой форме (обрезка шире
  `btrim` CHECK `0030` — CHECK не падает; страж `TestCreatePitchTextNFC`). Комментарии (жалоба, решения модератора) —
  `freetext.Clean` (NFKC), `players` — тоже. Поиск и дубли — `normalize_text(name)` как есть: «№» и «No» дают один
  ключ, «㎡» и надстрочные цифры — нет (отчёт П10, решение — у пользователя).

## Предложения правок (Task 5)

- **Предложить** (`ProposeEdit`): город поля — чтением до транзакции (`PitchCity`); в `db.InTx` — `SharePitch`
  (`FOR SHARE` отдельным оператором) → карточка под замком → не видно (§3.6) — `404 not_found` раньше статуса и прав →
  не `published` — `409 not_published` → допуск и санкция → `domain.Diff` (пусто — `422 nothing_to_change`) →
  `domain.Merge` на слитом (75 км и район — только для присланного) → своё открытое (`own_open_proposal`) — `409
  edit_pending_exists` → `InsertProposal` (`changes = Diff(...).JSON()`) → 23505 `pitch_edit_proposals_open_key` — тот
  же `409` (двойной клик с разными ключами; страж `TestProposeEditDoubleClick` — внешняя транзакция держит
  незакоммиченную строку пары) → `pitches.edit_proposed`. Правило поля — `422` по `body.changes.<поле>`
  (`clientErrorAt`).
- **Отозвать** (`WithdrawProposal`): поле предложения — чтением до замков (`MyProposalPitch`: чужое = нет строки =
  `404 proposal_not_found`); в транзакции — `LockPitch` (`FOR UPDATE` поля, §3.13 п. 1) → `LockMyProposal` → не
  `pending` — `409 proposal_closed` → `withdrawn`, `decided_at`, `version + 1`; события нет (спека §9).
- **Мои предложения** (`ListMyProposals`): курсор v1 `(created_at, id)`, `page.Limit`, `pitch_name` — текущее название
  поля; хранимые `changes` — тем же `domain.ParsePatch` (R3), не разобрались — 500 (не `422`: `FieldError` не
  оборачивается `%w`). Индекса `(proposed_by, created_at)` в `0030` нет — при росте таблицы добавить миграцией.
