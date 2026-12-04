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
  `/pitches/$pitchId` (`paths.pitch`), предложение правки — `/pitches/edits/$proposalId` (`paths.pitchEdit`, маршрут —
  Task 12). На телефоне раздел открыт целиком (не `staff.*`). Модератору сервер сужает до своих городов: чужое — 404
  (карточка) или нет в очереди и поиске.
- Счётчик — `usePitchQueueCount()` (`['pitches','count']`, вся очередь без `kind`, `limit=100`, `...background()`,
  60 с; «99+» — 100 строк или `next_cursor`). Та же подписка даёт `useQueuePhotosAvailable()` — `photos_available`
  страницы: экран знает о хранилище до ответа своей очереди; неизвестно — вкладки фото видны.
  `defaultHandlers` отвечает пустой очередью с `photos_available: true`.
- Ключи — под `PITCHES_KEY = ['pitches']` (`queries.ts`): `count`, `queue` (фильтр), `card` (id), `reports` (поле, фото);
  `useInvalidatePitches()` перечитывает всё после решения.

## Очередь (`PitchesPage`, `QueueTable`)
- Вкладки `Tabs` — search-параметр `tab` (`new|edit|photos|photo_report`; без него — «Все», как считает счётчик);
  чипы флага `flag`, город `city` (модератору — только `me.city_ids`, остальным — все города; без `geo.cities.read`
  фильтра нет), поиск `q` — без букв и цифр не уходит (`isMeaningfulQuery`, R7: сервер ответил бы 400). Ключи —
  `KEYS` в `search.ts` (`FILTER_SEARCH_KEYS`).
- Без хранилища (`photos_available: false`) — нет вкладок «Новые фото», «Жалобы на фото» и чипа «Без фото»;
  значение из адреса не действует (`effectiveSearch`).
- Столбец «Флаг»: у `new` — флаги (`StatusChip`: «Чисто» — success, остальные — warning), у `edit` — «Предложение
  правки», у `photos` — число фото, у `photo_report` — число жалоб и причины с количеством (комментариев в очереди нет,
  Р36), у `people` — подсказка срока «снимаем в течение суток». «Добавил» у `photos` — ники добавивших, у
  `photo_report` — прочерк (жалобщики анонимны). «Открыть» — карточка поля, у `edit` — `paths.pitchEdit`.

## Карточка (`PitchPage`)
- Только чтение (Task 11): поля, «Что нашёл алгоритм» / «Замечаний нет» (`FlagsBlock`; у дубля — имя и расстояние
  ближайшего поля на проверке или опубликованного из `similar`), «Похожие рядом» (`SimilarList`: название — переход в
  карточку, статус, расстояние), фото (`PhotoStrip`; без хранилища блока нет), координаты с копированием и «Открыть на
  карте» — `mapLink(lat, lon)` (`mapLink.ts`, одна константа шаблона Яндекс.Карт, `pt=<lon>,<lat>`, Р32), `<a
  target="_blank" rel="noopener noreferrer">` с пометкой «откроется в новой вкладке» для читалки.
- Комментарии жалоб на фото — `usePhotoReports(pitchId, photoId, cityId)` только при `pitches.photo_reports.read` в
  городе поля (у поддержки права нет — запроса нет совсем), `gcTime: 0` (возможны ПД изображённого). Ошибка чтения жалоб
  — строка под фото, фото остаются.
- 404 `pitches.not_found` и id не uuid — заголовок «Площадка не найдена или вне ваших городов». Цена — `useMoney` с
  экспонентой из `geo/currencies.ts`; валюты нет в списке сборки — минорные единицы с кодом, без догадки.

## Тесты и моки
- `pitchesServer()` (`src/test/pitches.ts`): очередь (`kind`, `flag`, `city_id`, `q`, курсор, `scope` — города
  модератора, `photosAvailable`), карточка (нет или чужой город — 404), жалобы (`reports` по id фото; `seen.reports` —
  страж «без права не запрашиваются»), поиск полей города (`searchPitchesAdmin`, для Task 12); `seen.background` —
  фоновые запросы счётчика. Миниатюры — `data:` (CSP `img-src 'self' data:`), сеть не нужна.
- Права: `mePitches` (владелец), `meModPitches` (scoped), `meSupportPitches` (чтение без комментариев жалоб).
- Снимки — `?shots-fixture=pitches` (`src/shots/fixtures.ts`): очередь всех видов и карточка `/pitches/<PITCH_ID>`.
