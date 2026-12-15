# Dev-стенд

Публичный API для нативного приложения и ручных проверок. Бесплатно: база — Neon, API — Render.
Тот же образ потом запускается на своём сервере без изменений кода.

## Как устроено

| Часть | Где | Что |
| --- | --- | --- |
| Образ | `backend/Dockerfile` | один образ, внутри `api`, `admin-api`, `worker`, `migrate` и сценарий `migrate-then-api`; команда по умолчанию — `api`; миграции вшиты в бинарники |
| База | Neon, проект `wf-dev`, Postgres 18, регион Frankfurt | база `wf`; роль-владелец Neon = наш `migrator`; роль `api` — права из `grants.sql` (справочник `geo` — только чтение); роль `worker` — встроенный воркер `wf-api` (второй пул) и разовые команды оператора (раздел «Импорт городов GeoNames») |
| Фон | внутри `wf-api` — встроенный воркер (`API_EMBED_WORKER=true`, спека `docs/superpowers/specs/2026-11-16-embedded-worker-design.md`) | тот же код, что отдельный `worker` (`backend/cmd/internal/workerhost`): River (исполнители, периодика), relay outbox; второй пул под ролью `worker` (`WORKER_DATABASE_URL`), журнал — журнал api с `component=worker`. Только стенд: фонового воркера на бесплатном тарифе Render нет; на своём сервере фон — отдельный сервис (`deploy/server/README.md`) |
| API | Render, веб-сервис `wf-api` (`render.yaml`), бесплатный тариф, Frankfurt — https://wf-api-o3rn.onrender.com | команда `migrate-then-api`: `migrate up`, затем `api` (shell в `dockerCommand` Render не разбирает — сценарий лежит в образе); проверка живости `/healthz` (процесс жив, без базы; готовность с базой — `/readyz`); деплой из `main` после зелёного CI |
| Swagger | https://wf-api-o3rn.onrender.com/docs | Swagger UI по контракту, вшитому в образ (`/docs/openapi.json` — сам контракт для генераторов клиентов); «Try it out» шлёт запросы на этот же стенд |
| Веб | Render, веб-сервис `wf-web` (`render.yaml`), нативный Node, бесплатный тариф, Frankfurt — адрес после первого деплоя | Next.js: карточка игрока `/p/<ник>`, превью, `/.well-known/*`; `next start` из `apps/web`; к API — как BFF по публичному адресу `wf-api` (раздел «Веб (wf-web)») |
| Проверка образа | CI, workflow `.github/workflows/image.yml` (пути — buildFilter `wf-api`) | сборка из корня репозитория (образ с собранной админкой), миграции на чистую базу, старт API, `/healthz`, `/readyz`, `/docs`, smoke публичных ручек `/v1/cities` и `/v1/app/min-version`; admin-api в контейнере со статикой `/app/admin` — как на Render; локально Docker не нужен |

Ограничения бесплатного стенда: Render усыпляет сервис после 15 минут без запросов, первый запрос
будит его около минуты; фон (встроенный воркер) работает, только пока `wf-api` не спит, — раздел «Встроенный
воркер»; база Neon засыпает через 5 минут простоя и просыпается на первом подключении, но пока `wf-api` не спит,
River держит её бодрой (опросы и `LISTEN`) — вычислительные часы Neon идут. Данные — только тестовые.

Деплой ждёт все проверки коммита в `main` (`autoDeployTrigger: checksPass` в `render.yaml`), а не только
`backend.yml`: любая правка `backend/**` запускает и `admin.yml` с живым e2e админки (job `e2e`, до 25 минут), и
`image.yml` с job `server` (свой сервер: тянет `caddy` и `postgis` с Docker Hub, поднимает compose дважды, до 20
минут). Пока они идут, новый образ API не выкатывается; красный e2e или `server` (в том числе флейк Docker Hub)
деплой API не выпускает — чинить или перезапускать прогон в GitHub Actions.

## Переменные окружения сервиса `wf-api`

| Переменная | Значение |
| --- | --- |
| `API_HTTP_ADDR` | `0.0.0.0:10000` (в `render.yaml`) |
| `API_LOG_FORMAT`, `MIGRATOR_LOG_FORMAT` | `json` (в `render.yaml`) |
| `API_DOCS_ENABLED` | `true` (в `render.yaml`) — Swagger на `/docs`; на проде не включать |
| `API_DATABASE_URL` | строка подключения Neon под ролью `api`, **прямая** (не pooler), `sslmode=require` |
| `MIGRATOR_DATABASE_URL` | строка подключения Neon под ролью-владельцем, прямая, `sslmode=require` |
| `API_JWT_SEEDS` | сиды Ed25519 access-токенов (base64, 32 байта) через запятую: первый подписывает, все проверяют. `generateValue: true` в `render.yaml` — Render генерирует сам при синхронизации Blueprint; без ключа API не стартует |
| `API_HUMANCHECK_KEYS` | ключи HMAC задач антибота (PoW, ALTCHA), base64 ≥ 32 байт, через запятую; `generateValue: true` — как у `API_JWT_SEEDS` |
| `API_TRUSTED_PROXIES` | `127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16` (в `render.yaml`) — петля и частные сети Render: только им API верит заголовку CDN и `X-Forwarded-For`. На бесплатном тарифе (на платном не проверялось) к приложению подключается локальный прокси Render внутри контейнера по петле (`::1`), а не балансировщик 10.x; без петли в списке заголовок CDN не читается, и все клиенты получают IP `::1` (общий лимит). Через запятую без висячей запятой: пустой элемент — отказ старта |
| `API_CLIENT_IP_HEADER` | `CF-Connecting-IP` (в `render.yaml`) — заголовок, в котором Cloudflare передаёт адрес посетителя, затирая присланный клиентом. API читает его только от адресов `API_TRUSTED_PROXIES` и ставит выше `X-Forwarded-For`; нет заголовка или в нём не один голый IP (не частный, не петля, не нулевой, не multicast/link-local) — прежний разбор `X-Forwarded-For`. Задан без `API_TRUSTED_PROXIES` — отказ старта |
| `API_RATE_LIMITS` | не задана — умолчания `ratelimit.DefaultRules`; переопределение — `<класс>.<ip\|user\|device>=<лимит>/<период>[:<всплеск>]` или `=off`, через запятую; класс не из умолчаний и не из контракта (опечатка) — отказ старта |
| `API_BFF_NETS`, `API_BFF_SECRETS` | `sync: false` — BFF-доверие веба `wf-web` (раздел «Веб (wf-web)»): `API_BFF_NETS` — исходящие диапазоны Render (панель `wf-web` → Connect → Outbound) через запятую без висячей; `API_BFF_SECRETS` — тот же секрет, что `WEB_BFF_SECRET` (≥ 32 символов), через запятую для ротации. Пусты — заголовкам `X-WF-*` API не верит, гости веба делят лимит на его адресе; сеть без секрета — отказ старта |
| `API_IDENTITY_SECRET_KEYS` | кольцо секретов identity (коды из писем, TOTP, данные регистрации), base64 ≥ 32 байт через запятую, первый шифрует. `sync: false` — **задаёт контроллер в панели до выкатки**, копия — файлом вне репозитория (не `generateValue`: перегенерация стёрла бы секреты TOTP, а встроенному воркеру нужно то же значение — `WORKER_IDENTITY_SECRET_KEYS`). Без ключа API не стартует |
| `API_IDENTITY_DEVICE_KEYS` | кольцо HMAC устройств (`install_id`), base64 ≥ 32 байт; `sync: false` — как `API_IDENTITY_SECRET_KEYS`. Потеря — устройства не опознаются (лимит регистраций с устройства начинается заново) |
| `API_IDENTITY_TOTP_ISSUER` | `WF dev` (в `render.yaml`) — имя в приложении-аутентификаторе; на проде — имя бренда (не финален) |
| `API_LEGAL_DOCUMENTS` | заглушки `terms=0.1.0\|https://example.com/legal/terms,privacy=0.1.0\|https://example.com/legal/privacy` (в `render.yaml`; версия — semver, спека identity §3.16); настоящие тексты — сменой версии (игроки примут заново, спека identity §3.16). Пусто — отказ старта |
| `API_IPGEO_DB` | не задана — файла DB-IP «IP to City Lite» на стенде нет, город по IP не определяется (спека identity §11.2 п. 8) |
| `API_PUBLIC_PROFILE_CONSENT` | `draft-1\|https://example.com/legal/public-profile-consent` (в `render.yaml`) — версия и ссылка текста согласия на показ карточки игрока всем (спека players §11.2, план R7); настоящий текст юриста — новой версией. Пусто — включить показ всем нельзя (`422 players.consent_outdated`), уже публичные остаются; версия не 1–32 символа или ссылка не https — отказ старта |
| `API_WEB_PUBLIC_ORIGIN` | `sync: false` — адрес `wf-web` (`https://<имя>.onrender.com`); пока пуст — `share_url` в профиле `null` (раздел «Веб (wf-web)»). Origin веба: схема и хост без пути, запроса и «/» в конце, иначе отказ старта |
| `API_TEAMS_INVITE_KEYS` | кольцо шифрования кодов ссылок-приглашений teams (спека teams §11.1a), base64 ≥ 32 байт через запятую, первый шифрует; только api (воркеру и admin-api не нужно). `sync: false` — **задаёт пользователь в панели до мержа** (автодеплой `checksPass`: без ключа новый образ не стартует, Render оставит прежний), копия — файлом вне репозитория; не `generateValue`: перегенерация погасила бы все живые ссылки. Ротация: новый ключ первым → `api teams rekey --dry-run`, затем без флага в shell `wf-api` → старый убрать, когда повтор показывает 0 ссылок под старыми ключами (коды под ушедшим ключом — `404 teams.invite_invalid`, их ссылки перевыпускают капитаны) |
| `API_TEAMS_CAPTAIN_CONSENT` | не задана — текста согласия на показ ника капитана нет: все капитаны скрыты («Капитан скрыл профиль»), выбор не спрашивается (R6). Текст юриста — значением `<версия>\|<https-ссылка>`; негодная форма — отказ старта |
| `API_WELLKNOWN_APPLE_APP_IDS`, `API_WELLKNOWN_ANDROID` | не заданы — приложений в сторах нет, `/.well-known/*` отвечает 404 (спека identity §9.4, К4) |
| `API_EMBED_WORKER` | `true` (в `render.yaml`) — встроенный воркер (раздел «Встроенный воркер»); **только стенд**, на своём сервере — `false` |
| `API_SHUTDOWN_TIMEOUT` | `8s` (в `render.yaml`): остановка 8 + relay 2 + River мягко 8 + жёстко 5 = 23 с ≤ бюджета 25 с (`config.APIEmbeddedStopTime`, окно Render 30 с) |
| `WORKER_DATABASE_URL` | строка Neon под ролью `worker`, **прямая** (не pooler: relay и River держат `LISTEN`), `sslmode=require`; `sync: false` — в панели |
| `WORKER_IDENTITY_SECRET_KEYS` | **то же значение**, что `API_IDENTITY_SECRET_KEYS` (одно кольцо: письма с кодами собирает воркер); api сверяет кольца на старте — другие ключи или другой порядок — отказ старта; `sync: false` |
| `WORKER_MAIL_SMTP_ADDR`, `WORKER_MAIL_FROM`, `WORKER_MAIL_SMTP_USERNAME`, `WORKER_MAIL_SMTP_PASSWORD` | SMTP писем игрокам (Resend: `smtp.resend.com:2587` — на Render free открыт только STARTTLS-порт 2587); `sync: false` — в панели |
| `WORKER_MAIL_SMTP_TLS` | `mandatory` (в `render.yaml`) |
| `WORKER_DB_MAX_CONNS`, `WORKER_QUEUE_*` | `10` и по `1` на очередь (в `render.yaml`): 7 слотов ≤ 10 − 3; сумма пулов стенда — страж `TestRenderYAMLPools`: `LISTEN` relay и River держат соединения вне пула (River уводит своё из пула — `Hijack`), поэтому у `wf-api` +2 сверх двух пулов, у `wf-admin-api` +1 |
| `WORKER_GEO_IMPORT_ENABLED` | `false` (в `render.yaml`) — очереди `import` нет, импорт из админки не исполнится (раздел «Импорт городов GeoNames»); `WORKER_QUEUE_IMPORT` не задаётся |
| `API_BLOB_BACKEND`, `WORKER_BLOB_BACKEND` | `none` (в `render.yaml`) — хранилища файлов на стенде нет (раздел «Файлы на стенде»); прочие `*_BLOB_*` и `*_MEDIA_PUBLIC_BASE_URL` не задаются (страж `TestRenderYAMLBlobNone`) |
| `WORKER_LOG_LEVEL`, `WORKER_LOG_FORMAT` | не задаются: во встроенном режиме **не действуют** (читаются и проверяются, но журнал — общий с api: `API_LOG_*`, строки фона — с `component=worker`) |

**До выкатки identity (план I-2) — в панели `wf-api`:** `API_IDENTITY_SECRET_KEYS` и `API_IDENTITY_DEVICE_KEYS` —
по одному ключу `openssl rand -base64 32` (разные), копия обоих — файлом вне репозитория. Без них новый образ не
стартует (обязательные переменные), Render оставит прежний. Значения в git, чаты и вывод команд не попадают.

**Ротация `API_IDENTITY_SECRET_KEYS`** (спека identity §5.4) — двухфазная, у api и воркера одно значение (на
стенде — обе переменные `wf-api`, `WORKER_IDENTITY_SECRET_KEYS` меняется вместе с `API_IDENTITY_SECRET_KEYS`, иначе
api не стартует):

1. Новый ключ — **вторым** через запятую у api и воркера; перезапустить все экземпляры. Теперь каждый умеет читать
   новый ключ, но шифрует ещё старым — экземпляр, до которого выкатка не дошла, не встретит непонятного шифротекста.
2. Когда перезапущены все — новый ключ **первым** (старый — вторым), снова перезапуск.
3. `api identity rekey` в shell сервиса `wf-api` с его окружением: сначала `--dry-run` (только чтение и пробное
   открытие), затем без флага — перешифровывает долгоживущие секреты (TOTP, токены Apple); отчёт — число
   `user_recovery_codes` по `key_id`. Нечитаемые строки (ключ убран раньше `rekey`) — код выхода 1: вернуть ключ в
   кольцо (не первым) и повторить. Обрыв посреди прогона печатает частичный итог; повтор безопасен (условная запись,
   уже перешифрованное пропускается).
4. Старый ключ убрать, только когда под ним не осталось резервных кодов (игроки перевыпустили коды) и не раньше 7
   дней после шага 2 (короткоживущие коды, задачи и события безопасности на старом ключе успевают истечь).

**Ротация `API_IDENTITY_DEVICE_KEYS`** — так же: новый ключ вторым, после перезапуска всех — первым. HMAC устройств
`rekey` не пересчитывает: MAC устройства переписывается текущим ключом лениво — при обновлении сессии (refresh) и
входе с этого устройства. Старый ключ убирать, когда сессии обновились, и не раньше срока жизни refresh-сессий
(365 дней у телефона): после удаления устройства на старом MAC считаются новыми (лимит регистраций с устройства
начинается заново, повтор refresh в окне гонки — чужим).

**Файл `API_IPGEO_DB`** (MMDB, читается через mmap): заменять только атомарно — новый файл рядом и `rename` поверх
старого, затем перезапуск api. Перезапись файла на месте под работающим процессом даёт SIGBUS.

Фон стенда — встроенный воркер в процессе `wf-api`: раздел «Встроенный воркер» ниже.

Публичные справочники отдают `Cache-Control: public, max-age=300` и `Vary: Accept-Language`; правило Cloudflare «Cache Everything» для `/v1/*` не включать — Cloudflare игнорирует `Vary: Accept-Language` и отдаст всем один язык.

**Ротация ключей** (`API_JWT_SEEDS`, `API_HUMANCHECK_KEYS`): в настройках сервиса Render новый ключ
ставится первым, старый — следом через запятую (сгенерировать: `openssl rand -base64 32`); после
деплоя подписывает новый, проверяют оба. Старый убрать: у JWT — через 10 минут (срок access-токена),
у PoW — через срок задачи (`API_HUMANCHECK_TTL`, по умолчанию 5 минут). Значения ключей в git, чаты и
вывод команд не попадают.

**IP клиента за Cloudflare** (проверено на стенде 02.10.2026). Цепочка на стенде: Cloudflare →
балансировщик Render (10.x) → локальный прокси Render на петле (бесплатный тариф; на платном не
проверялось; имя экземпляра в логах Render — «…-hibernate-…») → приложение. Установлено по debug-логу
`peer` 02.10.2026 14:16 UTC: `remote_addr` `[::1]:41198`, `remote_trusted` `false`, `forwarded`
`<клиент>, 172.70.242.31, 10.29.109.133`, `cdn_header` `CF-Connecting-IP`, `cdn_value` `<клиент>`,
`client_ip` `::1`, `source` `peer`. То есть TCP-пир приложения — петля, а не 10.x; петли не было в
`API_TRUSTED_PROXIES`, поэтому ни заголовок CDN, ни `X-Forwarded-For` не читались, и все клиенты
получали IP `::1` — одну общую корзину лимита. Заголовок CDN при этом доходил и был верен. Общая
корзина (в том числе шаг A пробы ниже) объяснялась петлёй — пир `::1` вне списка, — а не узлом
Cloudflare. Но с доверенной петлёй разбор `X-Forwarded-For` справа налево останавливается на узле
Cloudflare (`172.70.242.31`) — общем для всех клиентов за ним, поэтому `CF-Connecting-IP` по-прежнему
нужен. Решение — петля (`127.0.0.0/8`, `::1/128`) в `API_TRUSTED_PROXIES` и
`API_CLIENT_IP_HEADER=CF-Connecting-IP` (спека бэкенда §8.4). Диапазоны Cloudflare в
`API_TRUSTED_PROXIES` не вносить: список меняется, и с первым новым диапазоном лимит по IP молча
снова станет общим. Для Cloudflare — только `CF-Connecting-IP`; другое имя заголовка — только после
пробы подделки (шаг C ниже). `X-Forwarded-For`, `Forwarded`, `X-Real-IP` и заголовки BFF API не
примет на старте. Конфигурацию стерегут тесты: `backend/internal/platform/config` читает `render.yaml` и
прогоняет запрос с петли.

**Граница доверия** (спека бэкенда §8.4):

- Доверие ровно такое: `CF-Connecting-IP` верим от любого пира из `API_TRUSTED_PROXIES`; был ли перед
  ним Cloudflare — API не проверяет.
- Допущение «к балансировщику Render нельзя прийти в обход Cloudflare» не проверено. Пересмотреть при
  своём домене, переезде с Render, на проде и если admin-api встанет за CDN; для прода — свой
  Cloudflare с Authenticated Origin Pulls (mTLS) или секретным заголовком Cloudflare → origin.
- IP клиента — сигнал для лимитов и риска, не фактор входа и прав: аллоулист админки по IP без
  закрытого origin не строить.
- Сервисы в частной сети Render (адреса из `API_TRUSTED_PROXIES`) и раньше могли подставить любой IP
  через `X-Forwarded-For`; теперь — и через `CF-Connecting-IP`. Доверие то же, не новое.
- Петле (`127.0.0.0/8`, `::1/128`) верим: это прокси внутри контейнера Render, к петле подключаются
  только процессы самого контейнера. Если на другом хостинге или в другом образе рядом с приложением
  появится недоверенный процесс, петлю из списка убрать.
- Доверие транзитивно: локальный прокси пропускает заголовки того, кто дошёл до балансировщика, — то же
  допущение про Cloudflare. Новый путь подделки — SSRF самого API на `127.0.0.1`/`[::1]` с
  `CF-Connecting-IP`: будущие исходящие запросы по URL от пользователя (медиа, вебхуки) обязаны
  запрещать петлю и частные сети.
- admin-api на Render free (`ADMIN_TRUSTED_PROXIES`) потребует ту же петлю в списке.

**Диагностика.** Лимит делится на всех клиентов, а причина не ясна (пир вне `API_TRUSTED_PROXIES`,
например петля, 100.64/10 или IPv6 ULA; заголовок CDN не доходит или в другом виде) — временно
`API_LOG_LEVEL=debug`: в логах приложения Render появятся строки `peer` (`remote_addr`,
`remote_trusted`, `forwarded`, `cdn_header`, `cdn_value`, `client_ip`, `source`; `source` — `peer`,
`cdn`, `forwarded` или `bff`). Секрет BFF и `X-WF-Device` в них не пишутся. После диагностики —
вернуть `info`: IP клиента — персональные данные, на `info` запись не создаётся.

У admin-api тот же лог включается через `ADMIN_LOG_LEVEL=debug`.

Вне диагностики IP клиента в логи не пишется — проверять лимитом, пробой A/B. В `render.yaml` заголовок
задан, поэтому шаг A на стенде — до деплоя PR #8 (заголовок CDN) или временно с пустым
`API_CLIENT_IP_HEADER` в панели Render.
Запрос — `curl -s -o /dev/null -w '%{http_code}\n' 'https://<адрес wf-api>/v1/cities?limit=1'`
(`listCities`, класс лимита `default`).

1. В настройках сервиса `wf-api` временно задать `API_RATE_LIMITS=default.ip=3/10m:3` (3 запроса на
   IP подряд, восполнение — 1 запрос в 200 секунд: между сетями хватает времени) и дождаться
   передеплоя.
2. **Шаг A — заголовок выключен** (пустой `API_CLIENT_IP_HEADER` или код до этой правки). Из первой
   сети (домашний интернет) — 4 запроса: 200, 200, 200, 429 (нет 429 — `API_RATE_LIMITS` не
   применилась или запросы одной сети ушли через разные узлы Cloudflare: повторить серию; снова
   нет — проба не идёт). Сразу из второй сети (мобильный интернет, раздача с телефона) —
   один запрос: 429 — общая корзина воспроизведена; 200 — проба не доказательна (сети попали на
   разные узлы Cloudflare), так и записать.
3. **Шаг B — заголовок включён** (`API_CLIENT_IP_HEADER=CF-Connecting-IP`, передеплой; после него
   выждать 10 минут, чтобы корзины шага A наполнились). Первая сеть — 4 запроса: 200, 200, 200, 429.
   Сразу вторая сеть — 4 запроса: 200, 200, 200, 429 (своя корзина). Снова первая — 429. Всю серию
   B уложить примерно в 3 минуты: 200 при возврате в первую сеть после паузы больше 200 секунд —
   это восполнение корзины, а не ошибка; повторить серию быстрее. Работу
   заголовка доказывает только пара: A воспроизвёл общую корзину, B её развёл. 429 на первом
   запросе второй сети в B — заголовок не доходит: разбираться, а не ослаблять лимит.
4. **Шаг C — подделка** (заголовок включён; через 10 минут после B). Из одной сети — 4 и больше
   запросов, каждый с новыми поддельными адресами:
   `curl -s -o /dev/null -w '%{http_code}\n' -H 'X-Forwarded-For: 1.2.3.N' -H 'CF-Connecting-IP: 1.2.3.N' 'https://<адрес wf-api>/v1/cities?limit=1'`
   (N — 1, 2, 3, 4, …). 429 обязан прийти не позже четвёртого: Cloudflare затирает
   `CF-Connecting-IP`, поддельный `X-Forwarded-For` остаётся левее настоящего адреса. Нет 429 —
   адрес подделывается: убрать `API_CLIENT_IP_HEADER` (общий лимит лучше подделываемого) и
   разбираться. Шаг C проверяет только отсутствие подделки, а не работу заголовка.
5. Удалить `API_RATE_LIMITS` (вернуть «не задана» — умолчания `ratelimit.DefaultRules`).

Пробы `/healthz`, `/readyz` (health check Render) стоят до конвейера — проверка их не задевает.

Строки подключения — только в настройках сервиса Render (`sync: false`), никогда в git.
Прямое подключение обязательно: relay событий и River используют `LISTEN`, с PgBouncer в
transaction mode он несовместим (спека бэкенда §6.5).

## Встроенный воркер

Фон стенда — в процессе `wf-api` (`API_EMBED_WORKER=true`; решение пользователя 16.11, спека
`2026-11-16-embedded-worker-design.md`; заменяет Task 21 плана I-2 — сервис воркера на Render). Тот же код, что
отдельный `worker`: исполнители River, периодика, relay outbox, заглушки видов admin-api для рескьюера. Проверки до
базы — на переменных `WORKER_*` (нет строки, почты или кольца — api не стартует, Render оставляет прежний инстанс);
фон работает на втором пуле под ролью `worker`, пул api в фон не попадает. Разовые команды `api` (`identity rekey`)
флаг не читают. Режим — **только стенд**: процесс публичного API держит строку роли `worker` и пароль SMTP (риск
принят для стенда); на своём сервере `API_EMBED_WORKER=false`, фон — сервис `worker` (`deploy/server/README.md`).

Сон бесплатного сервиса:

- письма из запросов к api уходят сразу — запрос будит процесс;
- письма и события, которые ставит admin-api, уходят сразу: admin-api будит `wf-api` после успешной мутации
  (`ADMIN_WAKE_API_URL`, раздел «admin-api»);
- периодика (`identity.mfa_reset_execute`, `identity.anonymize`, чистки) идёт, пока api не спит: River ставит задачи
  `RunOnStart`, когда клиент становится лидером; пока лидер admin-api, задачи копятся и исполняются при пробуждении
  api — исполнение сброса 2FA может опоздать, но не прийти раньше срока;
- пока api не спит, River держит Neon бодрым — вычислительные часы Neon идут.

Журнал фона — журнал api (`API_LOG_*`) с `component=worker`; `WORKER_LOG_*` во встроенном режиме не действуют.
Старт фона — строка `воркер запущен`.

Деплой Render без простоя: новый инстанс стартует, пока старый ещё жив, — несколько секунд на одной схеме работают
два встроенных воркера разных релизов. Это штатно: задачу, взятую воркером, который её не знает, ждёт повтор, а не
потеря (River и relay делят работу, `FOR UPDATE SKIP LOCKED`).

**Выкатка и откат I-4 (миграция `0027`).** Старый бинарник на схеме `0027` не выдаёт кодов из письма: его вставка кода
ждёт прежний индекс живых кодов — `42P10`, регистрация, сброс пароля и смена почты отвечают 500. При выкатке это
секунды, пока старый инстанс ещё обслуживает трафик, — принято. **Rollback на Render без `migrate down` не делать:**
старый образ с «базой новее» стартует, но коды падают постоянно. Откат I-4 — сначала `migrate down` до `0026` (откат
`0027` откажет с понятным текстом при `banned` в `status_before_deletion` и дублях живых кодов `email_change` — снять их),
затем старый образ (`backend/migrations/README.md`, абзац `0027`). С I-4 вставка кода — без цели арбитра, следующая
правка индексов кодов этой ловушки не повторит.

**Порядок выкатки** встроенного режима (пользователь в панели, контроллер проверяет; спека §4):

1. до мержа — очередь на Neon: `SELECT kind, state, count(*) FROM river_job GROUP BY 1, 2`; ждущие `geo.import` —
   отменить **обязательно** (спека §8.2); устаревшие `mail.send` (коды регистраций, пришедшие бы тестерам с
   опозданием) — с согласия пользователя; повторить запрос непосредственно перед мержем и не запускать импорт из
   админки, пока идёт выкатка (иначе новая `geo.import` в `maintenance` исполнится сразу после старта);
2. задать `WORKER_*` у `wf-api` в панели (до мержа: с флагом `true` api без них не стартует) и
   `ADMIN_WAKE_API_URL=https://<имя wf-api>.onrender.com` у `wf-admin-api` (без него побудка молча выключена — письма
   из админки ждут пробуждения api); сверить права роли `worker` для фона — запрос `relay_ok` в разделе «Роль `worker`»;
3. мерж → деплой → журнал: «воркер запущен», лидер, периодика; затем проверить, что **оба** сервиса (`wf-api` и
   `wf-admin-api`) live на новом коммите, и повторить запрос шага 1 по `geo.import`: упавший деплой одного admin-api
   оставляет старый инстанс, а он ставит `geo.import` в `maintenance`, которую встроенный воркер исполнит сразу
   (ждущие — отменить, деплой admin-api — починить);
4. регистрация на стенде → письмо с кодом пришло → `confirmSignup` → 201.

Разовые команды воркера (импорт городов) оператор по-прежнему запускает со своей машины против Neon — раздел
«Импорт городов GeoNames».

## Роли базы на Neon

Роли создаются **только SQL** (SQL Editor Neon или `psql` под ролью-владельцем базы `wf`), не через
консоль, CLI или API Neon: роль, созданная там, получает членство в `neon_superuser`
(`pg_read_all_data`, `pg_write_all_data`, `BYPASSRLS`) и обходит матрицу прав `grants.sql`. Пароль,
заданный через SQL, Neon требует не слабее 60 бит энтропии: генерировать `openssl rand -hex 24`
(hex не нужно экранировать в строке подключения), хранить в менеджере паролей; в git, чаты и вывод
команд не попадает. Источник обоих правил — документация Neon «Manage roles»
(https://neon.com/docs/manage/roles, разделы «The neon_superuser role» и «Manage roles with SQL»;
сверено 05.10.2026).

Роль `api` (один раз, при создании стенда):

```sql
CREATE ROLE api LOGIN PASSWORD '<генерируется>';
```

Права на таблицы роль получает от `migrate up` — он применяет `backend/internal/platform/grants/grants.sql`
после каждого наката, в том числе когда новых миграций нет (матрица — в его комментариях, спеке
бэкенда §10.1 и спеке `geo` §3.8). Роли нет — `grants.sql` её пропускает. Роль `admin` создаётся так
же, когда на стенд выйдет admin-api (шаги — раздел «admin-api»).

Умолчания `ALTER DEFAULT PRIVILEGES`, выданные на Neon при создании стенда, надо снять: если
`migrate up` упадёт посреди наката, таблицы этого прогона останутся открыты по умолчаниям до
следующего успешного `up`. Разово, владельцем базы:

```sql
ALTER DEFAULT PRIVILEGES FOR ROLE <владелец> IN SCHEMA public REVOKE ALL ON TABLES FROM api;
ALTER DEFAULT PRIVILEGES FOR ROLE <владелец> IN SCHEMA public REVOKE ALL ON SEQUENCES FROM api;
```

### Роль `worker`

Нужна встроенному воркеру `wf-api` (второй пул, `WORKER_DATABASE_URL`) и для импорта городов (ниже). Один раз, владельцем базы `wf`:

```sql
CREATE ROLE worker LOGIN PASSWORD '<генерируется>';
```

Умолчаний `ALTER DEFAULT PRIVILEGES` у `worker` быть не должно (их выдавали только `api` при создании
стенда). Проверить владельцем базы — в `defaclacl` не должно быть записей `worker=`:

```sql
SELECT defaclrole::regrole, defaclnamespace::regnamespace, defaclobjtype, defaclacl FROM pg_default_acl;
```

Есть — снять так же, как у `api` выше (`REVOKE ALL ON TABLES/SEQUENCES FROM worker`).
Права роль получит при следующем `migrate up`: в панели Render у сервиса `wf-api` — Manual Deploy →
Deploy latest commit (старт идёт через `migrate-then-api`); в логе деплоя — строка
`grants: права ролей применены`. Проверка владельцем базы:

```sql
SELECT has_table_privilege('worker', 'geonames_places', 'INSERT') AS import_ok,
       has_table_privilege('worker', 'countries', 'UPDATE')       AS countries_write,
       has_table_privilege('worker', 'outbox', 'UPDATE')          AS relay_ok;
```

Ожидаемо: `import_ok = t`, `countries_write = f`, `relay_ok = t` (relay встроенного воркера отмечает события).
`import_ok = f` или `relay_ok = f` — `migrate up` ещё не прошёл после создания роли.

### До мержа миграции в `main`

Стенд накатывает миграции сам при первом деплое после мержа (`migrate-then-api`), поэтому миграцию, которая может
отказать на живых данных, проверяют на базе стенда **до мержа** — владельцем базы, только чтение. Ветка
сотрудников (`0020_staff.sql`):

```sql
-- строки, которые не лягут в новые типы ролей игроков: 0020 откажет (RAISE) и деплой упадёт
SELECT count(*) AS role_rows FROM role_assignments
WHERE role::text <> 'captain' OR scope_type::text <> 'city';
-- строки журнала, на которые не встанут новые CHECK audit_log
SELECT count(*) AS audit_rows FROM audit_log
WHERE actor_role IS NULL
   OR actor_role NOT IN ('player', 'captain', 'owner', 'admin', 'moderator', 'support', 'system', 'operator', 'anonymous')
   OR (actor_user_id IS NULL) <> (actor_role IN ('system', 'operator', 'anonymous'));
```

Ожидаемо `0` и `0` (на Neon 20.10.2026: `role_assignments` пуст, нарушителей в `audit_log` нет). `role_rows > 0` —
перенести или удалить эти строки (подсказка — в тексте отказа 0020). `audit_rows > 0` — тупик: `audit_log` только
дописывается (триггер запрещает UPDATE и DELETE), исправить строки нельзя — не мержить, пока CHECK в 0020 не
пересмотрены.

Ветка geo 2/2 (план B; `0021_geo_admin.sql`, `0022_staff_rate_limits.sql`, `0023` — ниже) — только числа, без
данных строк:

```sql
-- с какой версии начнётся накат (0020 должна быть уже накатана)
SELECT max(version_id) AS goose_max FROM goose_db_version;
-- 0021: строки, которые не пройдут новые CHECK форматов страны и store_url (23514 — откат 0021 целиком)
SELECT count(*) AS bad_countries FROM countries
WHERE NOT (code ~ '^[A-Z]{2}$' AND currency ~ '^[A-Z]{3}$' AND default_locale ~ '^[a-z]{2}$'
       AND phone_prefix ~ '^\+[1-9][0-9]{0,3}$' AND min_signup_age BETWEEN 1 AND 120
       AND age_of_majority BETWEEN 1 AND 120);
SELECT count(*) AS bad_store_urls FROM app_versions WHERE store_url !~ '^https://[^[:space:][:cntrl:]]+$';
-- 0022: имя таблицы свободно (ожидаемо NULL)
SELECT to_regclass('public.staff_rate_limits') AS staff_rate_limits;
-- регионы с admin1 «00» («неизвестно» в GeoNames): активация такой регион не заводит (регион города — NULL)
SELECT count(*) AS regions_00 FROM regions WHERE geoname_admin1_code = '00';
-- ждущие приглашения под ужесточённые правила имени и почты (admin-api на стенде не работал)
SELECT count(*) AS pending_invites FROM approvals WHERE action = 'staff.invite' AND status = 'pending';
-- живой импорт: 0023 во время импорта не деплоить (ниже)
SELECT count(*) AS running_imports FROM geonames_imports WHERE status = 'running';
```

Ожидаемо `goose_max = 20` и `0` во всех остальных (`staff_rate_limits` — `NULL`). `bad_countries`/`bad_store_urls`
> 0 — исправить строки до мержа; `pending_invites` > 0 — решить по списку у себя (отклонить или переподать), не в
логе агента; `running_imports` > 0 — дождаться итога импорта; `regions_00` > 0 миграцию не роняет — информационно: код плана B регион с кодом
`00` не создаёт и не выбирает (`admin1Known`, R13), такие строки — от прежних активаций. На Neon 13.11.2026 (MCP, только `SELECT`): `goose_max`
20, все проверки `0` (включая столкновения `0023` ниже — `0`/`0`/`0`), `staff_rate_limits` свободно,
`geonames_places` 5171, `geonames_place_names` 10342; локаль базы — провайдер `builtin`, `C.UTF-8`
(`pg_database.datlocprovider`/`datcollate`); миграции схемы River в плане B нет.

`0023_normalize_text_case.sql` (поиск и уникальность без учёта регистра) пересчитывает все `*_normalized`: значения,
раньше различавшиеся регистром строчных `b h m t` или диакритикой («Tom» и «tom», «Café» и «CAFE»), совпадут, и
перестройка уникального индекса уронит миграцию (`23505 could not create unique index "<имя>"`, откат целиком,
версия остаётся `22`). Новое значение — `translate` старого, поэтому столкновения считаются заранее, на версии `22`
(только числа — групп строк, которые совпадут; данных строк запрос не выводит):

```sql
SELECT 'users_nickname_key' AS idx, count(*) AS groups FROM (
  SELECT 1 FROM users WHERE deleted_at IS NULL
   GROUP BY translate(nickname_normalized, 'abcehkmoptxy', 'авсенкмортху') HAVING count(*) > 1) AS g
UNION ALL
SELECT 'teams_city_name_key', count(*) FROM (
  SELECT 1 FROM teams WHERE deleted_at IS NULL
   GROUP BY city_id, translate(name_normalized, 'abcehkmoptxy', 'авсенкмортху') HAVING count(*) > 1) AS g
UNION ALL
SELECT 'districts_city_name_active_key', count(*) FROM (
  SELECT 1 FROM districts WHERE archived_at IS NULL
   GROUP BY city_id, translate(name_normalized, 'abcehkmoptxy', 'авсенкмортху') HAVING count(*) > 1) AS g
```

Ожидаемо `0` по всем трём. Ненулевое — не мержить: решение по данным за пользователем (переименовать команду или
район, сменить ник одному из игроков; кому — смотреть у себя, не в логе агента). Совпадения хранимых ников
(`reserved_nicknames`, карантин `nickname_reservations`) конфликтов не дают: миграция добавляет новую форму рядом с
прежней строкой. Тот же запрос — страж `Test0023ConflictCheckSQL` (`backend/migrations/platform_0023_test.go`): текст здесь и там совпадает дословно.
Миграция переписывает таблицы с генерируемыми колонками (`ACCESS EXCLUSIVE` до конца наката), в том числе
`geonames_places` и `geonames_place_names` — время наката растёт с их размером; объём — `SELECT count(*)` по ним.
**Не деплоить `0023` во время импорта GeoNames** (раздел ниже; живая строка `running` в `geonames_imports`): накат
(и откат) первым ждёт `geonames_*`, через `lock_timeout` 5 с падает `55P03 lock_not_available` и откатывается целиком
(версия прежняя, остальные таблицы за время ожидания не заперты) — повторить после импорта. Может упасть и `40P01`
(взаимная блокировка): ручная привязка города (`linkGeoCity`) берёт `cities`, затем `geonames_places` — встречно
замкам миграции; откат тоже целиком, повторить; у привязки в этом случае 500, повтор сотрудника проходит.

## Импорт городов GeoNames

Без импорта на стенде работают список городов, город и `nearest_open` (сид миграции `0019` — с
точками), а `here` в `GET /v1/cities/nearest` всегда `null`: ему нужна таблица-источник
`geonames_places`. Админская ручка импорта ставит задачу River в очередь `import`, а на стенде её никто не
обслуживает: у встроенного воркера импорт выключен (`WORKER_GEO_IMPORT_ENABLED=false` — архив до 50 МБ и до 30 минут
работы на бесплатном инстансе конкурируют с HTTP и обрываются сном). Задача ждёт (и занимает страну — повторная
постановка получит `409`), отменить её — кнопкой «Отменить» на экране «Импорт GeoNames». Поэтому импорт запускает
оператор командой воркера: она выполняет импорт
синхронно в своём процессе (задачу не ставит) под ролью `worker` (спека `geo` §5.4); ждущая задача
админки импорту оператора не мешает.

Нужно: Go из `docs/versions.md`, checkout коммита, который задеплоен на стенд (схема базы и код
импорта должны совпадать), роль `worker` (выше) с правами.

Строка подключения — прямая (в хосте нет `-pooler`), `sslmode=require`: в панели Neon (проект
`wf-dev`, кнопка Connect) скопировать прямую строку владельца и заменить в ней пользователя и пароль
на `worker` и его пароль. Строку не сохранять в файлы репозитория (`backend/.env` — для локальной
базы) и не передавать аргументом команды (останется в истории shell) — только переменной окружения
текущего терминала:

```bash
cd backend
read -rs WORKER_DATABASE_URL && export WORKER_DATABASE_URL   # вставить строку, Enter; ввод не отображается
WORKER_LOG_FORMAT=text go run ./cmd/worker geo import --country RU
unset WORKER_DATABASE_URL
```

Разовой команде нужны только `WORKER_DATABASE_URL` и ключи источника; почта (`WORKER_MAIL_*`) и кольцо identity
(`WORKER_IDENTITY_SECRET_KEYS`) — нет: их читает только режим воркера.

| Переменная | По умолчанию | Что |
| --- | --- | --- |
| `WORKER_GEONAMES_BASE_URL` | `https://download.geonames.org` | откуда качать `export/dump/<CC>.zip`, `export/dump/alternatenames/<CC>.zip`, `export/dump/admin1CodesASCII.txt`; только HTTPS, редиректы — только на тот же хост |
| `WORKER_GEONAMES_MAX_COMPRESSED` | 50 МБ | лимит сжатого файла; формат значения — `backend/.env.example` |
| `WORKER_GEONAMES_MAX_UNCOMPRESSED` | 200 МБ | лимит распакованной записи zip; формат — там же |
| `WORKER_GEONAMES_CA_FILE` | пусто (только системные корни) | путь к PEM дополнительного корня доверия для источника (системные корни остаются) — только для живого e2e (HTTPS-фикстура `geofixture`) и зеркал GeoNames со своим CA; на стенде не задаётся. Нужен потому, что на Windows Go берёт корни из системного хранилища и `SSL_CERT_FILE` не читает |

Значения неверны (не https, лимит не больше нуля, файла CA нет, в нём нет сертификата PEM или сертификат испорчен) — команда и
воркер отказывают на старте, до подключения к базе.

Для RU умолчаний хватает (`RU.zip` — 15,2 МБ, распакованный `RU.txt` — 61,8 МБ; спека `geo` §13).

Итог — в выводе команды и в журнале импорта (владельцем базы):

```sql
SELECT status, places_upserted, places_removed, places_missing, names_upserted, error
FROM geonames_imports WHERE country_code = 'RU' ORDER BY started_at DESC LIMIT 1;
```

Ожидаемо `status = succeeded`, мест порядка 5 тыс. (после отбора спеки `geo` §5.4 в RU — 5171 на
02.10.2026). Повторный запуск той же страны идемпотентен — так данные и обновляются. Импорт падает и
ничего не удаляет, если новых мест меньше 90 % от прошлого успешного импорта (обрезанный файл), файл
больше лимита или в общем `admin1CodesASCII.txt` нет кодов регионов, на которые ссылаются места, либо
его строк меньше 90 % текущих. Ошибка «импорт страны уже идёт» — в журнале живая строка `running`:
дождаться её итога; строку старше 40 минут (процесс убит) следующий запуск закроет сам как `failed` и
продолжит.

Проверка `here` (координаты — с точностью 0,01°, как требует спека клиентов):

```bash
curl -s 'https://<адрес wf-api>/v1/cities/nearest?lat=45.04&lon=41.97'
```

До импорта — `"here": null`, после — место Ставрополь (`geoname_id` 487846), `nearest_open` — город
Ставрополь.

## admin-api

На стенде admin-api работает (`wf-admin-api` в `render.yaml`); раздел — что нужно для его запуска и для работы оператора (спека
сотрудников §4.2, §4.10, §4.11). Один процесс — и HTTP админки, и фон сотрудников: River-клиент на очереди
`staff` (письма `staff.mail`: приглашения, сброс доступа, блокировка, `staff.bootstrapped`,
`staff.admin_disabled`) и тикер чистки раз в час (сессии и приглашения старше 30 суток — последнее
приглашение сотрудника остаётся; просроченные подтверждения → `expired`; решённые старше 180 суток
удаляются). У воркера нет ни ключей, ни прав на `staff_*` (D3). Если admin-api станет лидером River, он
ставит и периодические чистки платформы (`platform/periodic.Jobs`) — их исполняет воркер. На стенде воркер —
встроенный в `wf-api` (раздел «Встроенный воркер»): пока api спит, задачи чисток, которые поставил лидер admin-api,
копятся в `maintenance` и исполняются при пробуждении api (чистки идемпотентны).

**Побудка `wf-api`** (`ADMIN_WAKE_API_URL`, спека встроенного воркера §8.1): после ответа 2xx мутирующей операции
контракта admin-api в фоне шлёт `GET <ADMIN_WAKE_API_URL>/healthz` (срок 60 с — спящий инстанс просыпается до минуты;
не чаще раза в 5 с, один запрос в полёте; ошибки — в журнал, ответ сотруднику не задерживается) — письма и события,
поставленные из админки, исполняет проснувшийся встроенный воркер. Звено стоит снаружи `idempotency.Middleware`:
повтор по `Idempotency-Key` тоже будит (лишняя побудка безвредна). Вне покрытия (подписчиков сейчас нет — задержка
ни на что не влияет): тикер `staff/jobs.Cleaner` (событие `platform.approval_decided` у `ExpireDue`), команды оператора
`admin-api …` и `409` approve с закоммиченным `failed`/`expired` (не 2xx — побудки нет). На своём сервере api не спит —
переменная не задаётся.

Роль БД `admin` — один раз, владельцем базы `wf`, как `api` (раздел «Роли базы на Neon»):

```sql
CREATE ROLE admin LOGIN PASSWORD '<генерируется>';
```

Умолчаний `ALTER DEFAULT PRIVILEGES` у `admin` быть не должно — проверка запросом из раздела «Роль `worker`»
(нет записей `admin=`). Права роль получит при следующем `migrate up` (`grants.sql`: `staff_*`, `approvals`,
River): в панели Render у сервиса `wf-api` — Manual Deploy → Deploy latest commit; в логе деплоя — строка
`grants: права ролей применены`. Проверка владельцем базы:

```sql
SELECT has_table_privilege('admin', 'staff_accounts', 'INSERT') AS admin_staff,
       has_table_privilege('admin', 'approvals', 'DELETE')     AS admin_approvals,
       has_table_privilege('api', 'staff_accounts', 'SELECT')    AS api_staff;
```

Ожидаемо: `admin_staff = t`, `admin_approvals = t`, `api_staff = f`. `admin_staff = f` — `migrate up` ещё не
прошёл после создания роли. Подключение admin-api — прямое (River использует `LISTEN` — соединение вне пула, +1 к
`ADMIN_DB_MAX_CONNS` в сумме соединений Neon).

| Переменная | Значение |
| --- | --- |
| `ADMIN_HTTP_ADDR` | адрес и порт (`0.0.0.0:<порт>` на хостинге) |
| `ADMIN_DATABASE_URL` | строка под ролью `admin`, прямая (не pooler), `sslmode=require` |
| `ADMIN_DB_MAX_CONNS` | по умолчанию 10 |
| `ADMIN_LOG_LEVEL`, `ADMIN_LOG_FORMAT` | `info`, `json` |
| `ADMIN_SHUTDOWN_TIMEOUT`, `ADMIN_REQUEST_TIMEOUT` | 10 с и 15 с: дренаж HTTP при остановке и срок запроса |
| `ADMIN_DOCS_ENABLED` | Swagger на `/docs`; на проде не включать |
| `ADMIN_ORIGIN` | единственный origin админки (`https://<хост>` без пути): CSRF и ссылки в письмах |
| `ADMIN_STAFF_SECRET_KEYS` | кольцо ключей сотрудников (base64 ≥ 32 байт через запятую, первый — текущий): секреты TOTP, коды приглашений, резервные коды. Пустое или битое — отказ старта. Генерировать `openssl rand -base64 32`; значения в git, чаты и вывод не попадают |
| `ADMIN_MAIL_SMTP_ADDR`, `ADMIN_MAIL_FROM` | SMTP писем сотрудникам (`host:port`, «Имя <адрес>»); без них или с битым адресом — отказ старта |
| `ADMIN_MAIL_SMTP_TLS`, `ADMIN_MAIL_SMTP_USERNAME`, `ADMIN_MAIL_SMTP_PASSWORD` | `mandatory` по умолчанию (`none` — только Mailpit); логин и пароль SMTP — секрет хостинга |
| `ADMIN_TRUSTED_PROXIES`, `ADMIN_CLIENT_IP_HEADER` | как у `API_*` выше (петля и частные сети Render, `CF-Connecting-IP`) |
| `ADMIN_IP_ALLOWLIST` | сети, из которых пускают в админку (CIDR через запятую); пусто — выключен, `/0` — отказ старта |
| `ADMIN_COOKIE_SECURE` | `true` (по умолчанию); `false` — только локально по http |
| `ADMIN_STATIC_DIR` | каталог собранной `apps/admin`, если admin-api отдаёт её сам |
| `ADMIN_RATE_LIMITS` | как `API_RATE_LIMITS` |
| `ADMIN_BLOB_BACKEND` | обязателен: `fs` (dev), `s3` (свой сервер), `none` (стенд, в `render.yaml`) — раздел «Файлы на стенде»; ключи `s3` — `deploy/server/README.md`, «Хранилище файлов» |
| `ADMIN_WAKE_API_URL` | только стенд: адрес `wf-api` (`https://<имя>.onrender.com`, без пути) для побудки; `sync: false` — в панели; пусто — выключено; путь, запрос или не `https` — отказ старта до базы |

Остановка (SIGTERM): сначала дренаж HTTP (`ADMIN_SHUTDOWN_TIMEOUT`, 10 с; на стенде 8 с), затем чистка и River — мягко до 10 с
(письмо в полёте доигрывается), не уложилось — ctx письма отменяется: SMTP-соединение закрывается сразу
(`mail.SMTP`), задача вернётся в повтор (River ждёт до 5 с); итого до 25 с (на стенде 23 с) — бюджет `config.StopBudget` из окна 30 с до SIGKILL Render.
Письмо, которое SMTP принял, а задача не успела завершиться, может прийти дважды.

Зависшие задачи (процесс убит посреди задачи) возвращает рескьюер лидера River — через час задача `running`
становится `retryable` и её берёт свой бинарник. Лидером бывает и воркер, и admin-api, а рескьюер ищет исполнителя
вида в своём клиенте (без него выбросил бы задачу как `discarded`), поэтому оба регистрируют виды друг друга
заглушками (`platform/queue.AddForeign`, списки `WorkerKinds` и `AdminKinds`). Выкатывать worker и admin-api
вместе: пока один бинарник на старом релизе (без заглушек нового вида) и он лидер, зависшие задачи чужого вида им ещё
выбрасываются.

### Команды оператора

Подкоманды того же бинарника с теми же `ADMIN_*` (в оболочке сервиса хостинга или со своей машины против
базы стенда — строку подключения вводить как в разделе «Импорт городов GeoNames», через `read -rs`):

| Команда | Что делает |
| --- | --- |
| `admin-api staff bootstrap --email <почта> --name <имя> [--print-code] [--keys-lost]` | новый владелец (`invited`) и приглашение на 24 ч; доступен всегда; каждому активному владельцу — письмо `staff.bootstrapped`. Почта занята — ошибка с подсказкой |
| `admin-api staff invite-resend --email <почта> [--print-code] [--keys-lost]` | новый код учётке `invited` (истекло приглашение), прежний недействителен |
| `admin-api staff reset-access --email <почта> [--print-code] [--keys-lost]` | сброс доступа без подтверждения и без стража последнего владельца (единственный владелец потерял 2FA) |
| `admin-api staff disable --email <почта>` | выключение без подтверждения (снять одного из двух владельцев, когда подтвердить некому); последнего активного владельца — нельзя (подсказка, код выхода 1) |
| `admin-api staff rekey` | перешифровка текущим ключом (ниже) |

- Команды, выпускающие код (`bootstrap`, `invite-resend`, `reset-access`), сначала сверяют ключи базы (секреты TOTP,
  неиспользованные резервные коды, живые коды приглашений — то же, что считает `rekey`) со своим
  `ADMIN_STAFF_SECRET_KEYS`. Ни один ключ базы не входит в кольцо команды — отказ до записи (код 1): кольцо не то
  (другая машина, старый `.env`); если ключ потерян безвозвратно — флаг `--keys-lost` (раздел ротации ниже). Часть
  ключей не входит — предупреждение в stderr (число ключей), команда
  выполняется: так и выглядит потерянный ключ, а `reset-access`/`invite-resend` — выход из него. Ключи и их id не
  печатаются. Сверка видит только «ключи базы вне кольца»: на пустой базе и при лишнем (новом) ключе в кольце
  оператора она молчит — кольцо команды должно совпадать с кольцом сервера, включая порядок.
- HTTP команды не поднимают и SMTP не трогают: письмо ставится в очередь `staff` — отправит работающий
  admin-api (не запущен — письмо ждёт его старта). Код приглашения печатается в stdout **только** с
  `--print-code` (иначе логи хостинга сохранили бы его); в журнал и stderr он не попадает никогда. Почта в
  выводе и ошибках — маской.
- Действия пишутся в журнал с `actor_role = operator`. Неизвестная подкоманда или флаг — usage и код
  выхода 2; ошибка сценария — подсказка и код 1.
- Локально: `./task backend:admin:staff -- bootstrap --email owner@wf.local --name "Владелец" --print-code`
  (переменные — из `backend/.env`; письмо отправит `./task dev` в Mailpit, http://127.0.0.1:18025).

### Ротация `ADMIN_STAFF_SECRET_KEYS`

Двухфазная — чтобы при скользящем деплое ни один экземпляр не встретил шифротекст на незнакомом ключе:

1. Выкатить новый ключ **вторым** во все экземпляры admin-api: все читают его, шифруют ещё старым.
2. Выкатить новый ключ **первым** (старый — вторым), затем `admin-api staff rekey`: секреты TOTP и коды живых
   приглашений перешифровываются текущим ключом, вывод — все счётчики и id нечитаемых строк. Ключ лимита по почте
   (вход, потолок аудита приглашений) — HMAC почты текущим ключом: пока экземпляры на разных текущих ключах, у
   одной почты два счётчика (лимит до двух раз выше), а после смены текущего ключа счётчики почты начинаются с нуля.
   Лимит по IP (`staff_auth`) от ключей не зависит — шаг лучше не растягивать.
3. Перед удалением старого ключа — повторный `rekey`. Убирать старый ключ можно, только когда во всех
   счётчиках «ещё на старых ключах» нули и списки нечитаемых пусты (вывод: «старые ключи можно убрать»).
   Резервные коды перехэшировать нельзя (исходника нет) — их счётчик обнуляется, когда сотрудники
   перевыпустят коды.

Нечитаемые строки (ключ убрали раньше `rekey`) — `rekey` завершается с кодом 1: вернуть ключ в кольцо (не
первым) и повторить. Письма приглашений, поставленные, пока ключа нет в кольце, отменяются без повторов
(`mail.ErrSkip`, WARN «код приглашения не расшифровался»); восстановление — сотрудник жмёт «Прислать код ещё
раз» (новый код в той же строке) или админ/оператор `invite-resend`. Секрет TOTP без ключа — `reset-access`.
Потерян один из ключей (часть секретов на нём, часть — на ключах кольца) — команды выполняются с предупреждением в
stderr. Потерян единственный ключ, на котором лежат все секреты базы (например, переменную перегенерировали): по базе
это неотличимо от «не того кольца», и команды отказывают (код 1) — если ключ действительно потерян безвозвратно,
повторить с `--keys-lost` (`reset-access --email … --keys-lost`, `invite-resend`, `bootstrap`): то же предупреждение,
команда выполняется, новый код шифруется текущим ключом; кольцо и ключи флаг не меняет; запись аудита команды
получает `keys_lost = true` (разбор инцидента). Перед флагом сверьте
кольцо команды с переменной `ADMIN_STAFF_SECRET_KEYS` сервиса (те же ключи, тот же порядок): с не тем кольцом
(ключ на самом деле цел — другая машина, старый `.env`) флаг выпустит код на ключе, которого у сервера нет, —
сервер его не прочтёт (письмо приглашения отменится, ввод кода не пройдёт). Лечится самоотправкой — «Прислать код
ещё раз» перевыпускает нечитаемый код текущим ключом сервера — или `invite-resend` с кольцом сервера. После такой
ошибки ключ не того кольца уже есть в базе, и следующая команда с тем же кольцом не откажет, а только предупредит.

## Капитанство на стенде

Механизм заявок в капитаны (план I-4) на стенде есть; условия проверяют модули `players` и `teams`. **До выкатки ветки
teams (план teams 1)** прод-образ стенда подключает для `teams.city_captaincy` порт-заглушку «недоступно»
(`identity.UnavailableCheck`), поэтому на стенде:

- `getMyCaptaincy` игрока — `eligibility.eligible = false`, `reasons = [checks_unavailable]`;
- подача заявки — `409 identity.captain_ineligible`; очередь «Капитаны» в админке пуста;
- «Игроки» (поиск по почте с причиной, сброс 2FA, связь сотрудника с учёткой) и флаги способов входа работают
  полностью.

Тестовые порты «выполнено» — только в сборке с тегом `wf_e2e` (`captaincy_e2e.go`) для живого e2e
(`./task admin:e2e`). В `backend/Dockerfile` и на стенд тег не попадает — даже «на время» для нативщика (спека
identity, Q3 и §10.3; страж `TestProdBuildWithoutE2ETag`). Проверить капитанство целиком на стенде можно будет
после выкатки плана teams 1: прод-сборка (`backend/cmd/{api,admin-api}/captaincy_prod.go`) подключает
`players.ProfileCompleteCheck()` и `teams.CityCaptaincyCheck()`, «недоступно» в ней больше нет.

## Файлы на стенде

Хранилища файлов на стенде нет (спека media §6.4, Ц9; план media R14): у всех трёх процессов `*_BLOB_BACKEND=none` —
`API_BLOB_BACKEND` и `WORKER_BLOB_BACKEND` у `wf-api` (встроенный воркер), `ADMIN_BLOB_BACKEND` у `wf-admin-api`.
Ключи хранилища и адрес домена медиа не задаются. Что видно:

- загрузки отвечают `503 media.unavailable`, остальное приложение живо. Фото полей (спека pitches §3.5, П6):
  `startPitchPhotoUpload` и `attachPitchPhoto` — `503 media.unavailable`, у поля `can_add_photo = false` (клиент
  прячет кнопку); удаление и снятие фото проходят штатно (строк нет); в очереди админки флаг «нет фото» не
  вычисляется и фильтра «Без фото» нет (`photos_available: false`), вкладки и блоки фото скрыты. Поля, очередь,
  решения и слияние работают без фото; живая проверка фото — локально на dev-Garage (`scripts/s3.sh`) и в compose
  своего сервера (`deploy/server/README.md`), не на стенде;
- задачи `media.process` и `media.purge` отменяются без повтора, очередь `media` пуста; чистка `media.cleanup` идёт по
  строкам (объектов нет); CSP админки — без домена медиа;
- старт — без ключей хранилища: в строке журнала «воркер запущен» (`component=worker`) — `media_storage=false`;
  `/readyz` от хранилища не зависит.

Проверка после выкатки (контроллер, с разрешения пользователя на деплой): `/readyz` `wf-api` и `wf-admin-api` — 200,
в журнале `wf-api` — «воркер запущен» с `media_storage=false`. `fs` в образ не попадает: прод-образ
(`WF_BUILD_KIND=prod`) отвергает его при старте с именем ключа.

## Веб (wf-web)

Next.js из `apps/web` (спека players §8): карточка игрока `/p/<ник>`, её превью для мессенджеров и
`/.well-known/*`. Сервис `wf-web` в `render.yaml` (страж `TestRenderYAMLWebService`, `internal/platform/config`):
нативный Node, а не образ, бесплатный тариф, Frankfurt, деплой из `main` после зелёных проверок.

- **Сборка** — из корня воркспейса: pnpm ровно версии `packageManager` (через `npx`; corepack в Node 26 не входит),
  установка только веба и его пакетов воркспейса (`--filter "@wf/web..."`, `CI=true` — строго по lockfile), затем
  `node --run build` в `apps/web` (`next build` с проверкой типов). Node — `NODE_VERSION` = `devEngines` корневого
  `package.json` (без неё Render взял бы своё умолчание 24.x; при смене версии в `devEngines` страж требует ту же в
  `render.yaml`).
- **Запуск** — `next start` из `apps/web` на `PORT` Render (10000): превью читает шрифты от `process.cwd()`;
  `outputFileTracingIncludes` нужен только standalone-сборке. Проверка здоровья — `/` (динамическая главная без
  запроса к API с сервера).
- **Переменные:** `WF_API_ORIGIN` — публичный адрес `wf-api` (`https://wf-api-o3rn.onrender.com`), `WEB_PUBLIC_ORIGIN`
  — адрес самого веба (metadataBase, абсолютный `og:image`), `WEB_BFF_SECRET` — секрет BFF; все три `sync: false`.
  `WEB_CLIENT_IP_HEADER=CF-Connecting-IP`, `NEXT_TELEMETRY_DISABLED=1` — в файле. `WEB_IOS_APP_IDS` и
  `WEB_ANDROID_APPS` не задаются: приложений в сторах нет, `/.well-known/*` отвечает 404.

**BFF по публичному адресу** (решение пользователя 03.12.2026). Бесплатный веб-сервис Render частную сеть только
отправляет, не принимает (render.com/docs/private-network), а `wf-api` — `free`, поэтому веб ходит к API по публичному
адресу. Цепочка: `wf-web` → (исходящий IP Render Frankfurt) → Cloudflare → балансировщик Render → петля → API. `peer`
сверяет `API_BFF_NETS` с адресом после `CF-Connecting-IP`, то есть с исходящим IP веба (страж
`TestRenderYAMLBFFPublic`). Поэтому `API_BFF_NETS` — исходящие диапазоны Render (панель `wf-web` → Connect →
Outbound), а они общие для всех сервисов региона (render.com/docs/outbound-ip-addresses): сеть почти не фильтрует,
доверие держит секрет. Для dev-стенда без реальных игроков принято; на своём сервере веб и API будут в одной
docker-сети — там сеть снова значима. Диапазоны в `render.yaml` не вписываются: Render может их менять — сверять в
панели при сбое опознания BFF.

**Первый деплой** (только с разрешения пользователя):

1. Синхронизировать Blueprint — появится `wf-web`. Переменные `sync: false` Render спрашивает только при создании
   Blueprint; при обновлении существующего он их пропускает — недостающие задать вручную в Environment сервиса.
2. Секрет BFF — `openssl rand -base64 32`, одно значение в `WEB_BFF_SECRET` (`wf-web`) и `API_BFF_SECRETS` (`wf-api`);
   копия — файлом вне репозитория, в git, чаты и вывод команд не попадает.
3. `wf-web`: `WF_API_ORIGIN` = адрес `wf-api`, `WEB_PUBLIC_ORIGIN` = адрес `wf-web` (без «/» в конце).
4. `wf-api`: `API_BFF_NETS` — диапазоны из Connect → Outbound `wf-web` через запятую (сеть без секрета — отказ старта:
   секрет задать раньше или вместе), `API_WEB_PUBLIC_ORIGIN` = адрес `wf-web` (появится `share_url`).
5. **Ручной redeploy `wf-web`** после задания или смены `WF_API_ORIGIN`: `rewrites` `/v1/*` в `next.config.ts`
   фиксируются при сборке, перезапуска мало. Серверные запросы карточки читают переменную на ходу.

**Ротация секрета BFF:** новый секрет — **вторым** в `API_BFF_SECRETS` (API принимает оба), деплой `wf-api` → новый
в `WEB_BFF_SECRET`, перезапуск `wf-web` → старый убрать из `API_BFF_SECRETS`. Между шагами веб не теряет доверия.

**Сон.** `wf-web` засыпает через 15 минут без запросов, как и API; первый запрос будит его около минуты, а страница
карточки будит ещё и `wf-api` — до двух минут. Краулер превью (Telegram и другие) столько не ждёт: первое превью
после сна может не появиться — открыть страницу самому и поделиться снова. Часы бесплатного тарифа (750 в месяц на
рабочее пространство) делят все три сервиса.

**Проверка после деплоя** (план players, Task 10, шаг 4):

1. Тестовый игрок с публичным профилем; `https://<адрес wf-web>/p/<ник>` — 200, карточка видна.
2. Превью ссылки в Telegram видно (`og:image` — абсолютный адрес от `WEB_PUBLIC_ORIGIN`).
3. Отзыв публичности → в пределах минуты `/p/<ник>` — 404 (страница не кэширует ответ API; превью отдаёт
   `max-age=60`).
4. Путь `bff`: временно `API_LOG_LEVEL=debug` у `wf-api`, открыть карточку — в строке `peer` `source=bff`, `client_ip`
   — свой адрес, а не адрес Render; затем **вернуть `info`** (IP — персональные данные). `source=cdn` с адресом
   Render — сеть или секрет не совпали: сверить `API_BFF_NETS` с Outbound и секреты.
5. Главная `https://<адрес wf-web>/` показывает «связь есть» (браузерный `/v1/cities` через `rewrites`). Не проверено:
   `rewrites` пересылает CF-заголовки входящего запроса, а Cloudflare отбивает чужой `CF-Connecting-IP` (403, error
   1000; проба 02.10) — при «нет связи» ограничение ниже переформулировать, починка — отдельной задачей.

**Известное ограничение — браузерные `/v1/*`.** Запросы браузера к `/v1/*` веб проксирует `rewrites` без
BFF-заголовков: API видит адрес веба (диапазон Render), и такие гости делят один лимит на нём. Сейчас так ходит только
главная `/` — проверка связи `ConnectionStatus` (`GET /v1/cities?limit=1` из браузера); карточка `/p/*` и превью ходят
серверным клиентом с BFF-заголовками.

## Потом — свой сервер

Тот же образ, `docker compose` — `deploy/server/README.md` (подготовка, переменные, выкатка, переход со стенда,
базы, хранилище файлов, проверка локально). Коротко:

- перед обновлением — разовый `migrate up` (отдельный контейнер), а не в старте API;
- `api`, `admin-api`, `worker` — отдельные сервисы из одного образа (`CMD` переопределяется:
  `api` | `admin-api` | `worker`), у каждого своя роль БД и свой префикс переменных
  (`API_`, `ADMIN_`, `WORKER_`, `MIGRATOR_` — `internal/platform/config`);
- фон — отдельный сервис `worker`, `API_EMBED_WORKER=false` (встроенный режим — только стенд);
- база — Neon или свой Postgres 18 + PostGIS; переезд — смена строк подключения.
- файлы — сервисы `storage` (Garage) и `storage-init` в compose, `*_BLOB_BACKEND=s3` у `api`, `admin-api`, `worker`
  со своими ключами хранилища (права R2 плана media), домен медиа и адрес хранилища — за Caddy
  (`deploy/server/README.md`, «Хранилище файлов»).
