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
  поля» (правило статуса задаёт все поля решения), `id` и время — из Go, триггера `updated_at` нет; у `formats`
  умолчания нет (`'{}'` из `0005` всегда нарушал `pitches_formats_len`; страж `TestPitchesFormatsNoDefault`) — INSERT
  передаёт `formats` всегда.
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

- **Сборка.** `pitches.New(Deps{DB, Clock, Geo, Media, MediaTx, PitchAccess})` (nil-зависимость или nil-порт — паника);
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
  `pitches.city(name_normalized,id)`, `limit` 1–500 (≤ 0 — 100); `q` — `normQuery` (NUL до SQL, затем `NormalizeQuery`;
  общий с админкой), пусто — `400` по `query.q` (`minLength`, как у geo). «Мои площадки» — курсор v1, `page.Limit`.
- **sqlc.** Табличную функцию во `FROM` sqlc не разбирает (`table alias "n" does not exist`): `NearbyPitches` берёт
  кандидатов подзапросом `p.id IN (SELECT n.id FROM nearby_pitches(…) n)` и считает расстояние сам тем же
  `ST_Distance` по `geography`. Параметр с двумя приведениями пишется `sqlc.arg(x)::text::pitch_surface`: форма
  `@x::text::enum` ломает правку запроса (`syntax error at or near "xt"`).
- **Тесты.** `pitchestest` — порты `RelatedTo`, `FailingAccess`, посев `SeedCity`, `SeedDistrict`, `SeedUser`,
  `SeedCaptain` (Principal с допуском), `SeedPitch` (статус и поля решения прямым SQL), `SeedPhoto` (объект media
  цели `pitch_photo` в нужном состоянии и строка `pitch_photos`). `media/mediatest` и `media/jobs` модулю импортировать
  нельзя (`TestModuleImportsRespectBoundaries`, и в тестах): media-сервис тестов собирается из `platform/blob` (память +
  `DevSigner`) с боевой `pitches.Purpose()`, `intx` — с клиентом River только для вставки (`helpers_test.go`). Точки у границы 150 м — `ST_Project` в SQL, у
  границы 75 км — гаверсинус домена.

## Тексты поля (П10)

- `name`, `address`, `note` хранятся в NFC «как ввели» (`domain.storeText` = `freetext.CleanNFC`: «№» остаётся «№»,
  NFD собирается, крайние `unicode.IsSpace` обрезаны) — во всех точках: `ValidateNew`, `Merge`, `Diff` (сравнение «изменилось
  ли» — с хранимой формой). Содержимое `freetext.Check` проверяет по NFKC-копии, длину — по хранимой форме (обрезка шире
  `btrim` CHECK `0030` — CHECK не падает; страж `TestCreatePitchTextNFC`). Комментарии (жалоба, решения модератора) —
  `freetext.Clean` (NFKC), `players` — тоже.
- **Ключ поиска и дублей — NFKC-копия названия** (решение пользователя 08.12, `0031`): `name_normalized =
  normalize_text(normalize(name, NFKC))` — «㎡» → «м2», надстрочные и подстрочные цифры, буквы и цифры в кружках
  («Ⓐrena», «①»), полноширинные формы и лигатуры раскладываются в ключе, «№»/«No» совпадали и без NFKC (`unaccent`);
  хранение и отображение — NFC «как ввели». **Любой ввод, сравниваемый с `name_normalized`, — через NFKC в том же
  выражении** (`normalize_text(normalize($x, NFKC))`): поиск `q` — `NormalizeQuery`, сверка `confirm` слияния (R8,
  Task 10), будущие поиски админки. Голый `normalize_text($x)` против ключа — ошибка (страж `TestListCityNFKCKey`).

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
  оборачивается `%w`). Индекс — `pitch_edit_proposals_proposed_by_idx (proposed_by, created_at DESC, id DESC)` в
  `0030`, в порядке выдачи (страж `TestPitchEditProposalsByAuthorIndex`): новый порядок или фильтр запроса — сверить
  с индексом.

## Фото и жалобы (Task 6)

- **Цель и владелец.** `pitches.Purpose()` (`purpose.go`) — `pitch_photo`: public, JPEG/PNG/WebP, 15 МиБ, 40 Мп, `thumb`
  320 / `card` 960 / `full` 1920 (WebP с потерями q80), `OwnerTypes [pitch_photo]`, `ContentCheck` (прод — `CheckOff`);
  строка в `cmd/internal/mediapurposes.prodPurposes` (стражи `TestProdPurposes`, `TestE2EPurposes`, `TestPurpose`).
  Имя цели и тип владельца — `domain.PhotoPurpose`/`PhotoOwnerType` (корень — псевдоним). Пара `intx` — `{"pitches",
  "media"}` в `archtest.IntxPairs` (спека бэкенда §4.4 её уже перечисляет).
- **Права фото — одна функция** `app.canAddPhoto` (start, attach, `can_add_photo` R13): статус раньше прав (R18: не
  `pending`/`published` — `409 not_published`), `pending` — только автор, `published` — допуск в городе, иначе `403
  not_captain`, затем санкция; видимость (§3.6) — раньше всего (`404 not_found`).
- **Начать** (`StartPhotoUpload`): видимость, права и предел живых — `readTx` (транзакция только чтения на пуле, не
  `db.InTx`: порты «по делу» требуют `pgx.Tx`); единственная `db.InTx` запроса — внутри `media.NewUpload` (своя —
  500). Коды media (`503 media.unavailable` в `none`, лимиты) — как есть.
- **Завершить** (`AttachPhoto`): `ConfirmUpload` до транзакции → `db.InTx`: `LockPitch` → карточка и видимость под
  замком → права заново → `PhotoAttached` (строка этого объекта у поля — тот же ответ **до** предела, r1-m1; страж
  `TestAttachPhotoConcurrent/двойной_клик`) → живых < 3 (`LivePhotos`) → `InsertPhoto … ON CONFLICT (object_id) DO
  NOTHING` (`reviewed_at NULL`) → `AttachInTx` (отказ media откатывает строку). Ответ — снимок в транзакции, районы и
  изображения после коммита (`card`): сбой `Images` после коммита — 500 (как Task 4 m1).
- **Удалить** (`DeletePhoto`): `LockPitch` → не видно — `404 photo_not_found` → `DeleteMyPhoto` (`object_id`,
  `pitch_id`, `added_by_user`; нет — тот же 404; жалобы — каскадом) → `DetachInTx` (R16, без аудита). Санкции не
  мешают.
- **Жалоба** (`ReportPhoto`): `SharePitch` → `now` сразу после замка (R12) → видимость (`404 not_found`, раньше
  комментария) → `CheckReportComment` (`""` — нет комментария; 422 по `body.comment`) → `LivePhotoOfPitch` (нет или не
  живое — `404 photo_not_found`) → `INSERT … ON CONFLICT (object_id, reporter_id) WHERE resolved_at IS NULL DO NOTHING`
  — повтор и параллельная жалоба пары — `nil` (202). Санкции не проверяются, событий и аудита нет.
- **Подписчик** `pitches.photos` (`subscribers`, `media.object_rejected` и `media.object_taken_down`, `EveryEvent`; имя —
  ключ `event_inbox`, не менять; регистрация — `workerhost.Subscriptions`): чужой `owner_type` — `nil` (R15); без
  `object_id`/`owner_id` — ошибка; в tx доставки `LockPitch(owner_id)` (нет поля — `nil`) → `DeleteEndedPhoto` по
  `object_id` **и** `pitch_id` (строку чужого поля без его замка не трогает); `intx` не зовётся. Под ролью `worker`
  держится на колоночном `UPDATE (updated_at)` (`TestPhotoSubscriber` — `dbtest.NewPoolsAs(t, "worker")`).
- **Живой путь на S3** — `cmd/internal/mediapurposes/pitch_photo_e2e_s3_test.go` (`TestPitchPhotoE2ES3`): боевой
  реестр, ключи процессов R2, обработка — `media/jobs.ProcessWorker` (модулю pitches недоступен, поэтому тест не в
  `internal/pitches`); запуск — `bash scripts/s3.sh up` + `eval "$(bash scripts/s3.sh env)"`.

## HTTP (Task 7)

- **Ручки** — `pitches/httpapi` (`pitcheshttp.New(pitches.Service)`; нулевой `Handler` — 501): `pitches.go`
  (карточка, добавление, правка своего), `lists.go` (списки, «рядом»), `proposals.go`, `photos.go` (фото, жалоба,
  схемы `MediaImage`/`UploadTicket`). Сборка — `newPitches` в `cmd/api/main.go` на том же `geo.Service`, что geo и
  players, и `mediaKit` процесса (`mk.svc`, `mk.tx`); `PitchAccess` пуст до `matches`.
- **Тела частичной правки** (`updateMyPendingPitch`, `changes` у `proposePitchEdit`) — только из ctx: звено
  `pitcheshttp.RawBody` (в `ChiServerOptions.Middlewares` public) → `domain.ParsePatch`; ошибка формы — 400 по
  `body.<поле>` / `body.changes.<поле>` (валидатор обычно раньше). Сгенерированный `PitchUpdate` null не различает —
  не использовать ни на входе, ни в ответе: `changes` предложений отдаёт свой `proposalJSON` (`Patch.JSON`, очистка —
  `"note": null`).
- **Ответы:** `Cache-Control: private, no-store` у каждого; `createPitch` — 201 и `Location: /v1/pitches/{id}` (повтор
  по ключу отдаёт его же); `reportPitchPhoto` — 202 `{status: received}`; умолчания `PitchCreate` — флаги false,
  `bookable` true. Локаль сервису — `""`: операции не объявляют `Accept-Language`, район не переводится.
- **Точка «рядом»** — `checkPoint` до сервиса (NaN, ±Inf, диапазон → 400 по `query.lat`/`query.lon`).
  `reason_code` жалобы вне enum — 400 валидатора контракта по `body.reason_code`.
- **Тесты:** сквозные на настоящей сборке — `cmd/api/pitches_test.go` (`TestPitchesHTTP*`, `TestPitchesNoStore`,
  `TestPitchesSame404`, `TestPitchesRateLimitClasses`, `TestPitchesNoneStorage`): сборке `internal/httpapi` archtest
  не даёт `media/intx` и `pitchestest`. В `internal/httpapi/public` — маршруты (`TestPitchesStaticPathsRouted`) и
  подделка `nostubPitches` для `TestNoStubOperations`; без хендлера — `pitches/httpapi/handler_test.go`.

## Админка (Task 8 — чтения и сборка)

- **Сервис.** `pitches.NewAdmin(AdminDeps{DB, Clock, Geo, Media, MediaTx, StaffLinks})` (nil — паника; сценарии —
  `app.Admin` поверх `app.App`), ручки — `pitchesadmin.New(svc)` (nil — 501). Сотрудник — параметр `st` (ручка берёт
  `auth.StaffFrom`): сессия не `active`, `Reauth` или права нет — `403 auth.forbidden` и в сценарии (не доверяет
  конвейеру, `TestAdminStageDenied`); объект чужого города модератора (`Decide(право, город поля) != Allow`) — тот же
  404, что несуществующий (`not_found`, `proposal_not_found`); списки модератора — его города (не-nil копия
  `CityIDs`, скоуп по `GrantAllow`, а не по длине), `city_id` вне скоупа и поиск в чужом городе — пустая страница.
  Чтения — одна транзакция `REPEATABLE READ` только для чтения (`snapshotTx`): страница и подробности из одного снимка;
  изображения — `media.Images` после неё, одним вызовом на страницу; город — `geo.City(locale)`, выключенная страна —
  каноническое `geo_read_city_settings.city_name`. Язык — `i18n.Negotiate` в ручке; `locale` — параметр `Pitch` и поле
  `QueueFilter.Locale` (бриф интерфейса его не называл; Task 9 отдаёт ту же карточку).
- **Очередь** (`QueuePage` в `queries/admin_read.sql`) — четыре вида одним `UNION ALL` в CTE с общим порядком
  `(since, item_id)` и курсором `pitches.queue(since,id)` (`KindTime, KindUUID`); ключ элемента: `new`/`photos` — id
  поля, `edit` — id предложения, `photo_report` — id фото. Флаги §7.4 считаются в ветке `new` (фильтр `flag` — по ним же,
  до `LIMIT`): `duplicate_nearby` — `nearby_pitches` кроме самого поля, `no_photo` — только при `photos_available`,
  `far_from_center` — `ST_Distance(p.location, s.centroid, false) > FarFlagM` (сфера, как гаверсинус домена). Без
  хранилища ветки `photos`/`photo_report` пусты. `photos` — `published`/`closed` с живыми непросмотренными фото;
  причины жалоб — `QueueReportReasons` **без комментариев** (Р36; страж `TestPhotoReportItemNoComments` в
  `pitches/admin` — поиск текста в JSON у всех ролей). Ник удалённого — `nil` (`identity_read_users.nickname` отдаёт
  заглушку `deleted-…`, её не показываем).
- **Поиск `q`** (очередь, `searchPitchesAdmin` и публичный `ListCity` — с Task 9) — один `normQuery`: NUL
  выбрасывается до SQL (не буква; Postgres отвергает NUL в тексте — было бы 500), затем `NormalizeQuery` (NFKC).
- **Карточка** — флаги в Go из того же снимка: похожие непусты, живых фото нет при хранилище, `center_distance_m >
  FarFlagM`; без хранилища фото пусты. `can_merge = Grant(merge) != GrantDeny`. `city_currency` карточки и предложения —
  `geo_read_city_settings.currency` в `AdminReadPitch`/`AdminReadProposal` (валюта страны города, в ней сохранится
  новая цена; есть и при выключенной стране, когда `geo.City` города не видит), а не `currency` строки (страж
  `TestCardCityCurrency` в `pitches/admin`, ответ сверяется со схемой контракта). **Предложение** — строки
  `domain.EditRows(текущие поля, ParsePatch(changes))` (через `Diff`: совпавшее с текущим скрыто). **Жалобы** —
  право `pitches.photo_reports.read` (поддержке — 403), фото — `LivePhotoOfPitch` (иначе `photo_not_found`).
- **Сборка admin-api (R17).** `assemble` реестр не проверяет; сервер: `assemble` → `newMedia` → `wirePitches(&a, mk,
  log)` (хендлер в `assembly.pitches`, зависимости — `assembly.pitchesDeps`; Task 10 — регистрация действий здесь) →
  `a.validate()`; команды оператора — `assemble` → `a.validate()`; тестовый помощник `testEnv.assemble` зовёт
  `validate()`. Тесты `internal/httpapi/admin` идут на подставном `AdminService` (`livePitches`): archtest не даёт
  сборке `httpapi` импортировать `media/intx` и `pitchestest`; сценарии — `internal/pitches/admin_test.go` (роль
  `admin`, `newEnvAs`), JSON ручек — `internal/pitches/admin`, собранный сервер — `cmd/admin-api/pitches_wiring_test.go`.

## Решения модератора (Task 9)

- **Каркас.** Решение по полю — `app.decidePitch`: `staffFor(moderate)` (нет права вовсе — 403) → одна `db.InTx`:
  `LockPitch` → строка под замком → `Decide(moderate, город) != Allow` — тот же 404 → версия (≠ — `409
  version_conflict`; у решений по фото версии нет — граница «что видел модератор») → переход (`409
  invalid_transition`) → U5 → запись, события и аудит в той же tx. Ответ — `Admin.Pitch` (снимок) после коммита на языке
  `Actor.Locale` (поле `Actor` сверх брифа: ручки решений объявляют `Accept-Language`). Решение по предложению —
  `decideProposal`: поле предложения отдельным чтением без замка (`ProposalPitch`) → `LockPitch` → `LockProposal` (не
  pending — `409 proposal_closed`); порядок «предложение раньше поля» даёт `40P01` (страж `TestAcceptVsClose`).
- **U5 (Р29)** — `checkSelf` у publish, reject и решений по предложениям: `StaffLinks.LinkedUser` в транзакции решения
  (связь, внесённая, пока решение ждёт замок учётки, видна — `TestSelfAction`); совпала с автором — `409 self_action`;
  версия учётки ≠ `Staff.Version` — 403 (R38). `uuid.Nil` (связи нет) ни с кем не совпадает — удалённый автор не даёт
  ложного U5. Правка, закрытие, фото — без U5.
- **Поля решения.** `rejected` пишет `reviewed_*` (контракт `AdminPitchDecision.reviewed_at` — «опубликовано или
  отклонено»); `closed` сохраняет `reviewed_*` публикации. Комментарии решений — `domain.CheckDecisionComment`
  (`freetext.Clean`, пусто — нет, `other` без комментария — `422 body.comment required`, > 1000 — `length`; класс
  символов — `displayname.OK` по копии, где `\n` заменён пробелом: переводы строк можно, управляющие (и `\r`), bidi и
  невидимые вне эмодзи — `format`; мат, ссылки, телефоны не проверяются — пишет сотрудник; решение пользователя 09.12,
  страж `TestCheckDecisionComment`; четыре вызова — `decide.go` ×3, `merge.go`):
  отклонения поля — в `reject_comment`, предложения — в `comment` (только у `rejected`; принятие и закрытие его не
  пишут), закрытия — только `reason` аудита (колонки нет).
- **Правка и принятие** — общий `mergeChecked` (тот же, что у правки автора): правила §3.3 на слитом, 75 км, район и
  валюта — только для присланного; без изменений — 200 без записи (R10). Принятие: `ParsePatch(changes)` → `Diff`
  пуст — `422 nothing_to_change` → `mergeChecked` по `Diff`; правило поля — по `body.changes.<поле>`
  (`adminErrorAt`). Закрытие — `CloseOpenProposals` под замком поля и `edit_decided {closed}` на каждое.
- **Фото и жалобы.** `MarkPhotosReviewed` — только перечисленные фото поля с `reviewed_at IS NULL` (publish и review);
  снятие — `LockPitchPhoto` → `CountOpenReports` → `DeletePitchPhoto` (жалобы каскадом) → `TakeDownInTx`; «оставить» —
  `DismissReports` по `created_at <= until`, закрыто ≥ 1 — фото просмотрено; 0 — без аудита.
- **Аудит** (`scope_city_id` = город поля): `pitches.{published,rejected,updated,closed,proposal_accepted,
  proposal_rejected,photo_taken_down,photos_reviewed,photo_reports_dismissed}`; правка и принятие — `auditFields`
  (`fields` по алфавиту и значения нетекстовых, цена — с валютой); код причины — ключом `reason_code` (`close_code`
  маскировал бы `audit.Mask`: слово `code` без справочного соседа).
- **Тесты.** Сценарии — `decide_test.go`, `photo_admin_test.go` (настоящий `staff.LinkedPlayerTx`, учётки `staff_accounts`
  — `e.member`), стражи замков — `locks_test.go` на `pitchestest.HoldPitch`/`WaitLockWaiters` (ветки игрока — пул под
  ролью `api` на той же базе, `e.playerSvc`). `WaitLockWaiters` по сроку откатывает транзакции `HoldPitch` своего пула
  до `t.Fatal`. Конвейер — `httpapi/admin` `TestPitchesDecisionRoutes` на подделке: успех подделки проводит пустую
  `db.InTx` (идемпотентность отвергает успех мутации без транзакции — 500).

## Слияние вдвоём (Task 10)

- **Запрос** (`RequestMerge`, `mergePitch` → `202 ApprovalAccepted`): право `pitches.pitches.merge` не `deny` (сценарий
  сам, не только конвейер; `staffFor` не годится — у владельца и админа право `dual`) → `CheckDecisionComment` → одна
  `db.InTx` (её ждёт `Idempotency-Key`): `MergeSide` исходного без замка (нет — `404 not_found`) → основного (нет —
  `422 merge_invalid`) → пара (`mergeable`: исходное `published`/`pending`, основное `published`, один город, не само
  исходное — иначе `422 merge_invalid`) → `confirmed` (R8: `normalize_text(normalize($confirm, NFKC)) =
  name_normalized AND name_normalized <> ''`, NUL выбрасывается до SQL — иначе `422 confirm_mismatch`) → версии (`409
  version_conflict`) → `approvals.Service.Request`. Поле не меняется. Ручка без `RegisterApprovals` — 501.
- **Payload** (R9, `v: 1`): `approvals.Initiator` (`init_id`, `init_ver`), `source_id`, `target_id`, `city_id`
  (`Target` → `(uuid.Nil, city_id)`), версии, `reason_code`/`comment` — только если заданы. Названий полей нет.
- **Исполнитель** (`execMerge` под savepoint, `LockActors`): `LockPitch` обоих **по возрастанию id** (встречное B→A
  ждёт тот же первый замок, ничего не держа; порядок «исходное, потом основное» — `40P01` на каждом прогоне, страж
  `TestMergeCrossed`) → `MergeSide` обоих под замком → версии и `mergeable` как при запросе, иначе голый
  `approvals.ErrStale` (`failed`, `platform.approval_stale`; основное уже слито — stale) → `MarkMerged`
  (`reviewed_*` не трогает: слитый `pending` остаётся «не опубликованным», R6) → `DeletePitchPhotos` + `DetachInTx` →
  `CloseOpenProposals` + `edit_decided {closed}` → `pitches.merged {pitch_id, into_pitch_id, city_id}` → аудит
  `pitches.merged` от подтверждающего (`approver`: подпись решения), `after` — статус, `merged_into_id`, версия, число
  фото и предложений, `initiator_id`, `approval_id` (`ApprovalIDFrom`), `reason_code`; комментарий — в `reason`.
- **Цепочки слияний** (спека §3.10 п. 6): A→B, затем B→C — возможны (`mergeable` смотрит только статус основного на
  момент исполнения), поэтому `merged_into_id` у A может указывать на `merged`. Клиент и `matches` идут по
  `merged_into_id` до первого не-`merged` поля, а не на один шаг. Цикла нет: основное обязано быть `published`.
- **Сборка.** `pitchesadmin.Handler.RegisterApprovals(reg, svc)` — в `wirePitches` до `a.validate()` (R17); тестовые
  сборки `httpapi/admin` (`newIdentityStaffEnv`) регистрируют подделку `livePitches` так же. Сквозной путь на настоящих
  хуках staff, повтор по ключу и `?q=%FF` — `cmd/admin-api` `TestServerMergePitch`.
- **`q` и невалидный UTF-8.** Валидатор контракта пропускает `?q=%FF` до ручки; `normQuery` отвечает `400 query.q`
  до SQL (Postgres — `22021`, было бы 500; страж `TestQueryInvalidUTF8`). `confirm` приходит из JSON — декодер
  заменяет невалидные байты на U+FFFD.

## Соседям: поле матча (план matches 1, Task 3)

- **`pitches/intx.UseInTx`** (`internal/app/use.go`, SQL — `SharePitch` и `UsePitch`; пара `{"matches", "pitches"}`) — поле
  матча в транзакции вызывающего: `FOR SHARE` отдельным оператором, затем статус и видимость. Можно `published` — всем и
  `pending` — автору и «по делу»; `rejected`, `closed`, `merged`, чужое на проверке и несуществующее — одна
  `ErrPitchUnavailable`, даже если карточку поля смотрящий видит. Сбой порта — своя ошибка (500).
- **Правило видимости одно** — `visibleTo` (`internal/app/read.go`) у карточки и у `UseInTx`; порты `intx.Deps.PitchAccess` —
  те же, что у `pitches.Deps`. Страж замка — `TestUseInTxVsReject` (настоящее отклонение под ролью `admin`, оба порядка).
