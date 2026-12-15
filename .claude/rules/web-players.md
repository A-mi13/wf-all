---
paths:
  - "apps/web/src/api/**"
  - "apps/web/src/app/p/**"
  - "apps/web/src/app/t/**"
  - "apps/web/src/app/.well-known/**"
  - "apps/web/src/proxy.ts"
  - "apps/web/e2e/**"
  - "apps/web/playwright.prod-card.config.ts"
---

# Веб: карточка игрока /p/<ник>, приглашение в команду /t/<slug>, превью, ссылки в приложение

Спека — `docs/superpowers/specs/2026-12-01-players-design.md` §3.6, §8; проверки Next 16.4 (шаг 1) — отчёт Task 9
`.superpowers/sdd/2026-12-01-players/task-9-report.md`.

## Серверный клиент API (`src/api/server.ts`)
- Только сервер: `import 'server-only'`; типы API (`gen/public`) — только в серверных файлах.
- Каждый запрос — как BFF: `X-WF-BFF-Secret` (`WEB_BFF_SECRET`, пусто — не ставится), `X-WF-Client-IP`,
  `Accept-Language` по локали страницы. Запрос к API — `cache: 'no-store'`, никогда `next: { revalidate }`: отзыв
  согласия действует со следующего запроса (ревью спеки C1).
- **IP гостя обязателен, когда CDN дал валидный адрес** (ревью Task 5): без `X-WF-Client-IP` все гости веба делят
  один лимит `public_read` на адресе BFF. Адрес — только из `WEB_CLIENT_IP_HEADER` (`src/api/client-ip.ts`, правила
  `peer.fromCDN` API: одна строка, голый публичный IP, IPv4-mapped → IPv4); `X-Forwarded-For` не читается никогда.
- Тело ответа-ошибки дочитывать (`arrayBuffer()`), не `body.cancel()`: в собранном Next 16.4 `cancel()` у fetch не
  завершается, и ответ страницы висит.

## Страница и превью
- `dynamic = 'force-dynamic'`, без ISR и SWR. Решение о редиректе — поле API `via_old_nickname` → `redirect()` (307),
  не сравнение строк. Ник > 64 символов (кодовые точки) — 404 без запроса к API (API ответил бы 400).
- **Сегмент `[nickname]`**: странице Next отдаёт его percent-encoded — раскодировать один раз (`decodeSegment`);
  `opengraph-image` получает уже раскодированным — не раскодировать.
- `Cache-Control` страницы ставит Next: `private, no-cache, no-store, …` на 200, 404 и 307. В `proxy.ts` его не
  ставить — перезапишет `no-store` у 404 и 307 (proxy не знает статус). У превью — явно: 200 — `public,
  max-age=60`, 404 — `no-store` (без заголовка `ImageResponse` ставит свой).
- `X-Robots-Tag: noindex, nofollow` — `src/proxy.ts` на `/p/*`; `robots` в `generateMetadata`.
- `og:image` — абсолютный от `WEB_PUBLIC_ORIGIN` (`metadataBase`, `meta.ts` `previewBase`). Пусто или не http(s) —
  `openGraph.images: []`: og:image нет вовсе (без `metadataBase` Next в проде подставил бы `http://localhost:<порт>`).
- Стандартный аватар — иконка `avatar` из `@wf/icons` (`PlayerAvatar`, цвет — классами по роли слоя); в превью —
  та же иконка, цвет атрибутом из `tokens` (Satori не знает CSS). Своих SVG и картинок аватара в вебе нет.
- Кнопки магазинов — `store_url` из `getAppMinVersion` (ios, android; `apiServer.getAppMinVersion`, `no-store`),
  только https; ошибка, не-200 или пусто — кнопки нет, страница не падает (`Promise.allSettled`); на 404 карточки
  ручку версий не звать. «Открыть в приложении» нет: своей схемы у приложения нет, а Universal Link на тот же
  домен из открытой страницы iOS не перехватывает.
- В превью и `og:*` — только ядро (ник, позиция, уровень, город); необязательные поля — только на странице.
- Ник в превью — одной строкой, кегль `meta.ts` `nickFontSize` = `min(96, ⌊664 / символов⌋)` (худший случай 1 em на
  символ; самые широкие буквы Oswald 600 в Satori — до 0,97 em). Колонка текста — ровно `NICK_BOX`; меняется
  раскладка превью — пересчитать `NICK_BOX` (e2e проверяет пиксели правее внутреннего края карточки).
- Шрифты дизайна (`@fontsource`) и сброс `body { margin: 0 }` — в `src/app/p/layout.tsx` и `p.css`: их получают и
  карточка, и её 404.
- Шрифты превью — `.woff` (Satori не читает `.woff2`) из `fonts/`, путь от `process.cwd()` (`new URL(…,
  import.meta.url)` Turbopack не отдаёт fs); каждое подмножество — своё имя семейства, `fontFamily` — список
  (под одним именем Satori второй файл не использует). Новый файл — и в `outputFileTracingIncludes` (нужен только
  сборке `output: 'standalone'`; стенд — `next start` из `apps/web` с полным деревом, ревью Task 9 m4). Рядом —
  тексты лицензии `OFL-oswald.txt`, `OFL-manrope.txt` (байт в байт `LICENSE` пакетов `@fontsource`, OFL 1.1 требует
  их при распространении шрифтов; `NOTICE`): обновили шрифты из пакетов — сверить и тексты.
- Логи веба без ПД: ни ника, ни IP, ни секрета в `console.*` и текстах ошибок (`unexpected(status)`).
- **Превью не ходит в сеть.** Для символа вне переданных шрифтов `next/og` сам запрашивает `fonts.googleapis.com` с
  этим текстом (ник — ПД третьему лицу), эмодзи — с CDN, а при сбое пишет текст в stderr; отключить это у
  `ImageResponse` нельзя. Поэтому любой текст картинки (данные и подписи) рисуется, только если каждая кодовая точка
  есть в cmap загруженных `.woff` его начертания (`glyphs.ts`: `woffCodepoints`, `covered`); иначе этого текста на
  картинке нет (ник остаётся в `og:title`). `unicode-range` подмножеств для этого не годится — он шире реальных
  глифов. Новая подпись превью — в тест «подписи превью из локалей покрыты» (`glyphs.test.ts`).

## Ссылки в приложение
`/.well-known/apple-app-site-association` (`WEB_IOS_APP_IDS`) и `/.well-known/assetlinks.json` (`WEB_ANDROID_APPS`,
`package|sha256`): конфиг читается на запросе, пусто — 404, битая запись Android — ошибка (500), а не урезанный файл.
Пути — `/p/*` и `/t/*` (Android — `handle_all_urls` покрывает оба).

## Приглашение в команду `/t/<slug>#invite=<код>`
Спека teams §3.4, §7.4, Р28, R11; решение пользователя 14.12 — код во **фрагменте** адреса: браузер не шлёт его на
сервер (журналы CDN и хостинга, Referer, кэш). Страница — `src/app/t/[slug]/`, разбор — `invite.ts` (чистые функции,
тест рядом), клиент — `invite-client.tsx`, обработчик превью — `src/app/api/team-invite-preview/route.ts`.
- Сервер (`page.tsx`) отдаёт оболочку без данных команды: общий заголовок «Приглашение в команду» и состояние
  загрузки. Кнопки магазинов (`loadStoreLinks` из `p/[nickname]/card.ts` — импортом, не копией) рисует сервер, но в
  HTML сервера их нет: клиент ставит их слотом `stores` только в превью и в «Откройте приложение», то есть после
  гидратации. Без JS видна только загрузка (m3 ревью «фрагмента»). Query адреса не читается вовсе: `?invite=` — «Откройте приложение», к API не ходит. Статус
  страницы — 200 и для недействительного кода (сервер кода не видит). Кнопки «Открыть в приложении» нет.
- Клиент читает `location.hash` (`useSyncExternalStore`, перечитывает на `hashchange`), разбор — как параметры
  (`inviteFromHash`). Код — 22 знака base64url; другая форма (пусто, длина, алфавит, повтор параметра) — «Ссылка
  недействительна» без запроса; нет `invite` — «Откройте приложение» (анонимной ручки по slug нет). Годный код —
  `POST /api/team-invite-preview` с телом `{code}` (не в адресе); ответ привязан к коду, прошлый запрос отменяется
  (`AbortController`). 404 — «недействительна», иное и обрыв — общий текст ошибки с «Повторить».
- Обработчик: только `POST`; форма кода — до API (иначе 404 без запроса); к API код уходит **только заголовком**
  `X-WF-Invite-Code` (`apiServer.previewTeamInvite`: IP гостя, язык — `getLocale()`). Ответ — только поля экрана
  (`inviteView`): 200 — превью, 404 — `teams.invite_invalid`, 502 — иной ответ API или обрыв; всегда
  `Cache-Control: no-store`. В лог — только статус (`unexpected`): ни кода, ни адреса страницы.
- `src/proxy.ts` на `/t/*` — `X-Robots-Tag: noindex, nofollow` и `Referrer-Policy: no-referrer` (защита в глубину);
  `Cache-Control` страницы ставит Next (`no-store`). `/api/*` proxy не покрывает — `no-store` обработчик ставит сам.
  CSP в вебе нет (запрос на свой origin ничем не ограничен). Шрифты и сброс body — `src/app/t/layout.tsx`.

## Тесты
- Vitest: `client-ip.test.ts`, `server.test.ts` (заглушки `server-only` и `next/headers`), `app/well-known.test.ts`
  (каталоги с точкой глоб Vitest не обходит), `app/api/team-invite-preview/route.test.ts` (плюс заглушка
  `next-intl/server`), `t/[slug]/invite-client.test.tsx` (адрес — `history.replaceState`, гонки — промис-ворота в MSW).
- e2e — `playwright.prod-card.config.ts` (второй шаг `./task web:e2e`; `player-card.spec.ts` и `team-invite.spec.ts`, в
  основном конфиге оба в `testIgnore`): мок API `e2e/mock-api.ts` (порт 3191; карточки, превью приглашения по заголовку
  кода и ручка версий), та же сборка без `WEB_PUBLIC_ORIGIN` (порт 3192) и
  `next build && next start` (`e2e/next-prod.ts`, порт 3190, сборка в `.next/e2e-card` без проверки типов). На
  `next dev` кэша данных нет — стражи отзыва там вакуумны. Вывод `next start` пишется в
  `.next/e2e-card/next-start.log`, последний сценарий ищет в нём ники, IP и секрет (строку-контроль ждать
  `expect.poll`: вывод идёт в файл через пайп и может прийти позже ответа). Серверы `next start` идут с
  `NODE_OPTIONS=--import=e2e/outbound-hook.ts`: исходящий http(s)-запрос не к моку записывается в
  `.next/e2e-card/outbound.log` и обрывается; при загрузке хук пишет туда метку `# outbound-hook: next start`
  (положительный контроль, ревью Task 9 m5); сценарий «превью ника вне шрифтов» требует метку и ни одной другой строки.
