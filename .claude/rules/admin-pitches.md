---
paths:
  - "apps/admin/src/features/pitches/**"
  - "apps/admin/src/test/pitches*"
---

# Админка: «Площадки» (модуль pitches)

Ядро — `admin.md`; спека pitches §3.5.1–3.5.2, §3.10, §7.2–7.4; план pitches Task 11 (очередь и карточка — чтение),
Task 12 (решения, предложение правки, слияние — дополняет это правило).

## Раздел
- Пункт «Площадки» — группа `nav.groups.players` после «Капитанов» (R14; это «Очереди» макета 07): `/pitches`
  (`paths.pitches`), право `pitches.pitches.read`, значок `pitch`, `g l`, счётчик `nav.counts.pitches`. Карточка —
  `/pitches/$pitchId` (`paths.pitch`), предложение правки — `/pitches/edits/$proposalId` (`paths.pitchEdit`, экран
  `ProposalPage`). На телефоне раздел открыт целиком (не `staff.*`). Модератору сервер сужает до своих городов: чужое — 404
  (карточка) или нет в очереди и поиске.
- Счётчик — `usePitchQueueCount()` (`['pitches','count']`, вся очередь без `kind`, `limit=100`, `...background()`,
  60 с; «99+» — 100 строк или `next_cursor`). Та же подписка даёт `useQueuePhotosAvailable()` — `photos_available`
  страницы: экран знает о хранилище до ответа своей очереди; неизвестно — вкладки фото видны.
  `defaultHandlers` отвечает пустой очередью с `photos_available: true`.
- Ключи — под `PITCHES_KEY = ['pitches']` (`queries.ts`): `count`, `queue` (фильтр), `card` (id), `reports` (поле, фото),
  `proposal` (id), `search` (город, q); `useInvalidatePitches()` перечитывает всё после решения. Права —
  `READ_PERMISSION`, `MODERATE_PERMISSION`, `PHOTO_REPORTS_PERMISSION` там же.

## Очередь (`PitchesPage`, `QueueTable`)
- Вкладки `Tabs` — search-параметр `tab` (`new|edit|photos|photo_report`; без него — «Все», как считает счётчик;
  «Все» — первой: на телефоне вкладки не прокручиваются);
  чипы флага `flag`, город `city` (модератору — только `me.city_ids`, остальным — все города; без `geo.cities.read`
  фильтра нет), поиск `q` — без букв и цифр не уходит (`isMeaningfulQuery`, R7: сервер ответил бы 400). Ключи —
  `KEYS` в `search.ts` (`FILTER_SEARCH_KEYS`).
- Без хранилища (`photos_available: false`) — нет вкладок «Новые фото», «Жалобы на фото» и чипа «Без фото»;
  значение из адреса не действует (`effectiveSearch`).
- Столбец «Флаг»: у `new` — флаги (`StatusChip`: «Чисто» — success, остальные — warning), у `edit` — «Предложение
  правки», у `photos` — число фото, у `photo_report` — число жалоб и причины с количеством (комментариев в очереди нет,
  Р36), у `people` — подсказка срока «снимаем в течение суток». «Добавил» у `photos` — ники добавивших, у
  `photo_report` — прочерк (жалобщики анонимны). «Открыть» — карточка поля, у `edit` — `paths.pitchEdit`. У `photos`
  и `photo_report` под названием — миниатюры (непросмотренные фото / фото с жалобой); решения по ним — в карточке.

## Карточка (`PitchPage`)
- Поля, «Что нашёл алгоритм» / «Замечаний нет» (`FlagsBlock`; у дубля — имя и расстояние
  ближайшего поля на проверке или опубликованного из `similar`), «Похожие рядом» (`SimilarList`: название — переход в
  карточку, статус, расстояние), фото (`PhotoStrip`; без хранилища блока нет), координаты с копированием и «Открыть на
  карте» — `mapLink(lat, lon)` (`mapLink.ts`, одна константа шаблона OpenStreetMap: `?mlat=<lat>&mlon=<lon>#map=17/
  <lat>/<lon>`, Р32; российские сервисы не используем — решение пользователя 08.12), `<a target="_blank" rel="noopener
  noreferrer">` с пометкой «откроется в новой вкладке» для читалки.
- Комментарии жалоб на фото — `usePhotoReports(pitchId, photoId, cityId)` только при `pitches.photo_reports.read` в
  городе поля (у поддержки права нет — запроса нет совсем), `gcTime: 0` (возможны ПД изображённого). Ошибка чтения жалоб
  — строка под фото, фото остаются.
- 404 `pitches.not_found` и id не uuid — заголовок «Площадка не найдена или вне ваших городов». Цена — `useMoney` с
  экспонентой из `geo/currencies.ts`; валюты нет в списке сборки — минорные единицы с кодом, без догадки.

## Решения (Task 12)
- Мутации — `mutations.ts`: `useAdminMutation` (ключ идемпотентности — на действие), все под `DECIDE_KEY`
  (`['pitches','decide']`: пока одно решение идёт, остальные кнопки `disabled`), `gcTime: 0`, после любого ответа —
  `useInvalidatePitches()`; слияние после 202 ещё и `useInvalidateApprovals()`. Опоздавшее решение
  (`useStaleDecision`: `version_conflict`, `invalid_transition`, `not_found`, `photo_not_found`, `proposal_closed`,
  `proposal_not_found`) — тост по коду и закрытое окно; повтор тем же ключом после 500 или обрыва — `409
  idempotency.replay_unavailable` (решение записано, ответ потерян) — так же, тост `pitches.toasts.outdated` «Данные
  устарели, обновите»; прочее (`self_action`, правила полей, сеть) — текст в окне (`Form`) или тост у кнопок без окна;
  карточку перечитывает `onSettled` после любого исхода, и после 500. Комментарий — без пробелов по краям, пустой не
  уходит.
- Подвал карточки `DecisionBar` (регион «Решение по площадке», при `pitches.pitches.moderate` в городе поля): у
  `pending` — «Принять и опубликовать» (`photo_ids` — ровно показанные фото отрисованной карточки, без хранилища — `[]`;
  свежий ответ не перечитывается) и «Отклонить» (`RejectDialog`; флаг `duplicate_nearby` — причина `duplicate` заранее)
  с подписью для автора; у `published` — «Изменить» (`EditDialog`: уходят версия и только изменённые поля; цена — в
  единицах валюты страны города `city_currency` (в ней сервер сохранит новую цену; есть и у бесплатного поля без
  цены) через `decisions.ts` `minorToMajor`/`majorToMinor`; цена в прежней валюте страны (`currency ≠ city_currency`) в
  поле не подставляется и, пока поле не тронуто (`dirtyFields.price`), не уходит; валюты нет в списке сборки — поля цены
  нет; район — при `geo.cities.read`; без изменений после обрезки — окно закрывается без запроса и без тоста) и
  «Закрыть поле» (`CloseDialog`). Окна получают карточку на момент открытия (версия и «было»).
- Окна причины — общий `ReasonDialog` (`RejectDialog.tsx`): код из списка, комментарий; `other` без комментария (или из
  пробелов) — кнопка `disabled`, запроса нет. Коды и подписи — `labels.ts` (`REJECT_CODES`, `CLOSE_CODES`,
  `TAKE_DOWN_CODES`, `EDIT_REJECT_CODES`, `MERGE_REASONS`, `useDecisionLabels`).
- Фото (`PhotoStrip`): «Снять» у каждого (`TakeDownDialog`, у `people` — подсказка срока), «Оставить все» — у
  `published`/`closed` с непросмотренными показанными (`reviewPitchPhotos` с их id; у `pending` их отметит публикация).
  «Показанное» — один предикат `shownPhotoUrl` (`decisions.ts`: `ready` и url варианта) для миниатюры и `photo_ids`
  обеих кнопок: фото в обработке (заглушка «Фото обрабатывается») не отмечается и ждёт следующего захода (Р33, §3.5.1). Жалобы —
  `ReportsPanel` (регион «Жалобы на фото от …»): «Оставить» → `dismissPitchPhotoReports` с `reported_until` =
  `newestReport(items)` — исходная строка самой новой показанной жалобы (сравнение секунд и доли цифрами, не через
  `Date`: миллисекунды отрезали бы показанную жалобу). Без `pitches.photo_reports.read` списка и «Оставить» нет.
- Слияние: `can_merge` сервера → «Объединить с существующей» (`pending`/`published`) и «Объединить с этой» у
  опубликованных похожих (`SimilarList onMerge`); `MergeDialog` — основное из похожих или поиском
  (`usePitchSearch`: `searchPitchesAdmin`, `status=published`, `q` — `isMeaningfulQuery`), версия основного — из его
  карточки (`usePitch(id, enabled)`), подтверждение названием — `normalizeName` (`decisions.ts`: NFKC, регистр, ё/е,
  только буквы и цифры; пустая форма — подсказка переименовать, отправить нельзя; сервер сверяет сам, R8), 202 —
  «Запрос отправлен второму сотруднику» в окне. Без `can_merge` у опубликованного с флагом дубля — подсказка
  «Объединяет админ: сообщите ему оба поля».
- Карточка ещё показывает «Решение» (`decision`: кто проверил, причина и комментарий отказа, закрытие), у `merged` —
  «Открыть основное поле», «Открытые предложения» (переход на `paths.pitchEdit`).
- Предложение `ProposalPage`: `DataTable` «Поле · Сейчас · Предлагают» (`changedRows` — совпавшие скрыты и на клиенте;
  значения — в форме `PitchUpdate`: район по справочнику при `geo.cities.read`, цена — `useMoney` по `city_currency`
  предложения, карточку поля экран не запрашивает),
  «Принять» (`pitch_version`; строк нет — `disabled`, отказ с `no_change` заранее), «Отклонить» (`ReasonDialog`).
- «Подтверждения»: `pitches.merge` — `summarizePayload` даёт `pitchSourceId`, `pitchTargetId`, `reason`, `comment`;
  `ApprovalsList` рисует «Дубль»/«Основное» названиями из карточек ссылками (при `pitches.pitches.read`, иначе
  «Площадка <id>» без запроса), исполненный запрос перечитывает `PITCHES_KEY`.

## Тесты и моки
- `pitchesServer()` (`src/test/pitches.ts`): очередь (`kind`, `flag`, `city_id`, `q`, курсор, `scope` — города
  модератора, `photosAvailable`), карточка (нет или чужой город — 404), жалобы (`reports` по id фото; `seen.reports` —
  страж «без права не запрашиваются»), поиск полей города (`searchPitchesAdmin`, для Task 12); `seen.background` —
  фоновые запросы счётчика; решения (Task 12) — меняют `state` как сервер, пишутся в `seen.decisions` (операция, id,
  фото, тело, `Idempotency-Key`), `answer[op]` — свой ответ (ошибка); предложения — `proposals` (`editProposal()`),
  `seen.proposals`. Миниатюры — `data:` (CSP `img-src 'self' data:`), сеть не нужна.
- Права: `mePitches` (владелец), `meModPitches` (scoped), `meSupportPitches` (чтение без комментариев жалоб).
- Снимки — `?shots-fixture=pitches` (`src/shots/fixtures.ts`): очередь всех видов и карточка `/pitches/<PITCH_ID>`
  (с решениями: `moderate`, у не-модератора `merge: dual` и `can_merge`), бесплатное опубликованное поле без цены
  `/pitches/<OTHER_PITCH_ID>`, предложение `/pitches/edits/<PROPOSAL_ID>` (со сменой цены), слияние во «Входящих»
  `/approvals`. Окно снимается `?shots-click=<подпись кнопки>` (`admin-ui.md`), поведение окон держат тесты.
