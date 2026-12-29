# WhereFootball

Дворовой футбол: капитан собирает команду и матч, игрок находит игру своего уровня в своём городе.

## Stack
Go 1.27 (chi, pgx + sqlc, goose, River) · PostgreSQL 18 + PostGIS · Next.js 16 (`apps/web`) · React 19 + Vite 8 (`apps/admin`) · pnpm 12 workspace · go-task; Flutter — отдельный репо wf-native. Точные версии — `docs/versions.md`.

## Hard rules
1. Деньги за аренду платформа не принимает никогда: `rent_total_minor` — справочный расчёт, `payment_notes` — заметки капитана. Эквайринг, эскроу, кошельки, «оплата матча» не добавлять; выручка — подписки и валюта через штатные IAP (`docs/01-домен-и-правила.md`).
2. Суммы — `int64` в минорных единицах + ISO 4217, без float; валюта — из страны города, не выбирается руками (`backend/migrations/README.md`).
3. Время — `timestamptz` в UTC; матч «в 20:00» — время поля, таймзона у города/поля (`docs/02-архитектура.md`).
4. Роли игроков — `role_assignments` со скоупом (после `0020` — только допуск капитана в городе), не колонка в `users`; сотрудники — отдельные учётки `staff_*` с одной ролью (`staff_roles`), права — матрица `platform/perm`, ручки проверяют право, а не роль (`docs/05-ролевая-модель.md`, `backend/migrations/0020_staff.sql`).
5. Ручка создана или изменена → в том же коммите контракт с полным описанием и примерами всего (`.claude/rules/contracts.md`, страж `contracts/src/docs.mjs`; Swagger — `/docs`). Операция admin объявляет `x-permission` (право из `platform/perm` или служебное значение). Мутирующие запросы принимают `Idempotency-Key` (кроме анонимных: регистрация, вход, коды; в админке — ровно операции с `security: []` из `x-anonymous-mutations`: вход, принятие приглашения, повторная отправка кода); события пишутся в `outbox` в той же транзакции, что и данные (спека бэкенда §6.4–6.5).
6. Строки UI, включая админку, — только в `apps/*/messages/{ru,en}.json`; тексты писем и пушей — в `backend/locales/{ru,en}.json`; `en` с теми же ключами (`@wf/i18n`, тесты локалей).
7. TDD: сначала падающий тест, потом код — бэк и фронт; страж проверяется подсадкой бага (`docs/04-принципы-архитектуры.md`).
8. Версии — последние стабильные; отклонение только с записью в исключения `docs/versions.md`.

## File structure
- `backend/` — Go-монолит: `cmd/{api,admin-api,worker,migrate,permdoc,geofixture}` (`permdoc` — кодогенерация таблицы прав, в образ не входит; `geofixture` — HTTPS-фикстура GeoNames для живого e2e, тоже вне образа), `cmd/internal/workerhost` (код воркера: отдельный `worker` и встроенный режим `api` — только dev-стенд), `cmd/internal/mediapurposes` (реестр целей файлов, одинаковый у трёх бинарников), `internal/media` (файлы: билеты загрузки, обработка в WebP, отдача, чистка; хранилище — `internal/platform/blob`: fs, S3, `none`), `internal/pitches` (поля: справочник, предложения правки, фото и жалобы на них, слияние вдвоём), `internal/teams` (команды: составы, ссылка-приглашение с кодом под кольцом ключей, приглашения по нику, заявки, вице, согласие капитана на показ ника, порты `teams.city_captaincy` и `teams.related`, админка; капитанство: передача, пауза, «капитан пропал», смена города; `subscribers` — `teams.members` и `teams.captaincy` на события identity, `teams/jobs` — суточная сверка `teams.reconcile`), `internal/platform/*` (общее; свободный текст игроков и полей — `platform/freetext`), `internal/httpapi/{public,admin}`, `migrations/`
- `contracts/` — OpenAPI: исходники `openapi/{public,admin}/` по модулям, бандлы `openapi/{public,admin}.yaml` (сгенерированы) — источник истины; `tokens/tokens.json`
- `apps/web`, `apps/admin` — фронты; `packages/` — `@wf/config`, `@wf/tokens`, `@wf/i18n`, `@wf/icons`
- `deploy/dev/` — роли и расширения БД; dev-стенд (Neon + Render, фон — встроенный в `wf-api`): `backend/Dockerfile`, `render.yaml`, `docs/deploy-dev.md`; `deploy/server/` — свой сервер (`docker compose`: migrate, api, admin-api, worker, хранилище Garage, Caddy; `README.md`); `scripts/` — `bootstrap.sh`, `pg.sh`, `s3.sh` (dev-хранилище Garage в Docker), `doctor.sh`, `check-format.sh` (pre-commit)
- `design/` — бриф, `screens/*.dc.html`, `tools/extract-export.mjs`; `product/` — «почему так»
- Доки: `docs/01-домен-и-правила.md`, `docs/02-архитектура.md`, `docs/04-принципы-архитектуры.md`,
  `docs/05-ролевая-модель.md` (роли игроков и сотрудников, матрица прав — генерируется `./task gen`)
- Архитектура бэкенда (модули, владение таблицами, платформа, стражи, порядок): `docs/superpowers/specs/2026-10-01-backend-architecture-design.md`
- Правила по частям репо — `.claude/rules/` (грузятся при чтении файлов под их `paths`; бэкенд разбит на `backend`, `backend-schema`, `backend-platform`, `backend-http`, модуль сотрудников — `backend-staff`, аккаунт игрока — `backend-identity`, файлы — `backend-media`, профиль и карточка игрока — `backend-players`, поля (замки, аудит без свободного текста, HTTP модуля) — `backend-pitches`, команды (замки, единый 404, ленивое истечение, код ссылки, порты, HTTP и админка модуля; капитанство: пересчёт статуса, передача, подписчики и сверка, «пропал», смена города) — `backend-teams`; админка — ядро `admin` и области `admin-ui` (компоненты, тема, витрина, снимки), `admin-e2e`, `admin-geo`, `admin-staff` (сессия, вход, разделы сотрудников), `admin-identity` (капитаны, игроки и их профиль, связь сотрудника, флаги способов входа), `admin-pitches` (раздел «Площадки»: очередь, карточка, решения, слияние), `admin-teams` (раздел «Команды»: таблица, карточка, очистка описания, переименование, архив, запросы капитанства); веб — `frontend` (принципы обоих фронтов) и `web-players` (карточка `/p/*`, приглашение в команду `/t/*` с кодом во фрагменте, превью, серверный клиент API, ссылки в приложение))

## Skills и агенты
Проектных скиллов нет: справочники восстанавливаются из `backend/migrations/README.md` и `design/README.md`.
Субагенты плана — `wf-implementer` (задача или группа связанных задач по брифу), `wf-reviewer` (ревью группы или ветки, `effort: high` — фактический уровень всех ревью до 10.11, `max` не работал из-за переменной окружения; повторное ревью раунда — продолжением того же ревьюера: кэш тёплый, контекст есть; `wf-reviewer-recheck` — только после паузы > 1 ч или когда контекст ревьюера > ~400 тыс. токенов — замер и решение пользователя 03.11.2026); model всех — только opus, sonnet и haiku не использовать (пользователь, 28.10.2026). Скорость агентов (пачки чтений, короткие отчёты, долгие тесты на переднем плане) — в их определениях; разборы — `.superpowers/sdd/2026-10-28-staff-b-geo2/{agent-timing-analysis,speedup-research}.md`.
Вне плана — `wf-lawyer` (opus): правовые вопросы — лицензии ПО и данных, ПД, пользовательский контент; ищет
первоисточники и практику, отвечает в файл из поручения; аналитическая записка, не заключение юриста (пользователь, 27.11.2026).
Контроллер (решения пользователя 10.11.2026): поручение — 2–3 задачи, ориентир ≤ 150 ходов / ≤ 350 тыс. контекста;
заход плана из 4–7 задач — двумя-тремя исполнителями параллельно по непересекающимся путям (общие файлы — заранее
контроллер или один владелец, в брифе «Не трогай»). Бриф: «Читать» (файлы и диапазоны — исполнитель берёт первым
ходом), «Не трогай», «Done when». **Ворота перед ревью:** контроллер сам гоняет «Done when», admin typecheck,
`gofmt -l`/`prettier --check` по путям, сверяет `git status` со списком путей; красное — назад исполнителю. Команды
контроллера — с `cd /f/ideas/wherefootball &&` или абсолютными путями (cwd сдвигается: бриф ревью однажды записался
мимо каталога); списки путей — в файле по одному на строку, перед eslint/prettier сверить их число (пустой список —
ложный зелёный). Пакет ревью
— без сгенерированного кода (`':(exclude)*.gen.go' ':(exclude)*.sql.go' ':(exclude)**/querier.go'
':(exclude)apps/admin/src/api/gen/**' ':(exclude)contracts/openapi/admin.yaml' ':(exclude)contracts/openapi/public.yaml'
':(exclude)pnpm-lock.yaml'`), раунд — только приращение. Два раунда по одной находке — пересмотреть бриф или своё
решение; три раунда по задаче — к пользователю.

## Reflect
Журнал сессии: `.superpowers/sdd/<сессия>/progress.md` (строки текущей даты). Правки предлагать в:
`.claude/agents/*.md`, `.claude/rules/*.md`, раздел «Skills и агенты» CLAUDE.md, память `agent-speed.md`, `work-cadence.md`.
Пороги: контекст исполнителя > 400 тыс., одиночных чтений > 25% ходов, любое ожидание человека, вызов ≥ 300 с вне go test/e2e/plant.
Все трое работают по уровню риска A/B/C: исполнитель до первого теста составляет таблицу режимов отказа, ревьюер
обязательно проходит 10 категорий нестандартных условий (A) и опровергает каждую находку до отчёта (`.claude/agents/`).

## What NOT to do
- Не урезать объём и не обходить доменные правила временно (автоодобрение и т. п.): строим весь продукт, включая турниры, рейтинги, подписки, кредиты, косметику, прогнозы, чат, второй язык; выключенное — за фича-флагами по городам (пользователь, 01.10.2026).
- Системный PostgreSQL (служба `postgresql-x64-18`, :5432) не трогать. Docker Desktop работает (16.11): `deploy/server` проверяется локально compose; WSL не работает; Docker не входит в `./task ci`.
- Два pnpm-процесса одновременно не запускать, `pnpm install` — тем более. Скрипты не доустанавливают воркспейс (`verifyDepsBeforeRun: error`): `ERR_PNPM_VERIFY_DEPS_BEFORE_RUN` — сделать один `pnpm install`.
- Временные worktree/копии проекта с установкой зависимостей и `rm -rf` вне проекта — запрещены (глобальный CLAUDE.md).
- `apps/web/AGENTS.md` и `apps/web/CLAUDE.md` пишет `next dev` — не удалять и не править.

## Git policy
- В этом проекте коммитить по ходу работы разрешено (пользователь, 24.09.2026); формат коммита, пуш и запреты — по глобальному CLAUDE.md.
- В папке параллельно работают другие агенты: коммитить только свои пути — `git add <пути> && git commit -m "…" -- <пути>`.
- Субагенты-исполнители не коммитят (пользователь, 03.11.2026: `git commit` ждёт его подтверждения): пути и сообщение
  — в раздел «Коммит» отчёта, коммит делает контроллер, один на задачу или группу; коммиты контроллера — по очереди.
- Никогда: `git add -A` / `git add .` / `git commit -a`, `git stash`, `git reset`, `git clean`, `git checkout -- .`.
- pre-commit (lefthook) только проверяет: неотформатированное (prettier, gofmt) и секреты (gitleaks) отклоняют коммит, команда исправления — в сообщении хука.

## Naming
- Технический слаг — `wf` (Go-модуль `wf/backend`, npm `@wf/*`, префикс CSS `--wf-*`). Бренд не финален («ГДЕФУТБОЛ» в дизайне, WhereFootball в доках) — только в локалях и конфиге, не в идентификаторах.
- Комментарии в коде — по-русски, идентификаторы — по-английски. Переводы строк LF.

## Проверки
- Тесты гонять самому после правок: `./task backend:test` (нужен Postgres; второй командой — тесты сборки живого e2e с тегом: `go test -tags wf_e2e -run 'TestCaptainChecksE2EBuild|TestMediaE2E|TestNoPublicURLForPrivate|TestE2EPurposes' ./cmd/api ./cmd/admin-api ./cmd/worker ./cmd/internal/mediapurposes`, файлы с тегом проверяет `go vet -tags wf_e2e` в `backend:lint`), `./task web:test`, `./task admin:test`, `./task packages:ci`, `./task design:test`; e2e веба — `./task web:e2e`; живой e2e админки — `./task admin:e2e` (Playwright + admin-api + Mailpit, нужен Postgres; свои порты и база `wf_e2e` — README; проекты по умолчанию `chromium,webkit,prod` — для `prod` скрипт сам собирает админку и проверяет `dist`; без WebKit локально — `WF_E2E_PROJECTS=chromium,prod`; хранилище — dev-Garage: `bash scripts/s3.sh up` и `eval "$(bash scripts/s3.sh env)"` в той же оболочке, без них — запасной fs и сценарий фото `pitches.spec.ts` пропускается, при `CI=true` падает; в CI Garage поднимает шаг job `e2e` в `admin.yml`).
- `./task ci` включает lint/typecheck/build — как и они, только по просьбе (глобальный CLAUDE.md). Постоянная просьба
  пользователя (05.10.2026): после финального ревью ветки и волны исправлений, до пуша и PR — полный `./task ci`
  самому; красное — чинить до PR (на PR #11 CI дважды падал на lint, которого не было локально).
- Снимки экранов админки для ревьюера — `./task admin:shots -- <пути> --out <каталог>` (Vite `--mode shots` с моками
  MSW в браузере на фикстурах тестов + Playwright; 1440/768/390 × тёмная/светлая, `--role`, `--locale en`,
  `--touch` — устройство с пальцем (`pointer: coarse`): «только с компьютера» решает устройство, без него 390 — узкое
  окно с мышью; история компонента — путь `'?shots-story=ui/icon/Icon:AllIcons'` (в кавычках; скрипт сам добавит `/`); работает на Windows, в Git Bash пути без ведущего `/`
  или `MSYS_NO_PATHCONV=1`). Каталог — `.superpowers/sdd/<сессия>/shots/<группа>/`; PNG не коммитятся и удаляются
  после ревью. Тесты скриптов репозитория — `./task scripts:test`.
- Витрина компонентов админки — `./task admin:stories` (Ladle 5.1.1, http://localhost:61000; истории
  `src/ui/**/*.stories.tsx` рядом с компонентом на типах `src/showcase/csf.ts`, обёртка — `.ladle/components.tsx`;
  `storyName`/`title` — только латиница, страж `src/ui/stories.test.ts`). Визуальное сравнение — только в Linux-CI
  (`.github/workflows/admin-visual.yml`, образ Playwright): эталон — артефакт последнего подходящего зелёного прогона
  `main`, в репозитории эталонов нет; намеренное изменение вида — метка PR `visual-change` (отчёт без падения).
  Проверка `admin-visual` не обязательна в защите `main`; перевод в обязательную — по критерию спеки UI-фундамента
  §5.3 (≥ 4 недели и ≥ 20 прогонов без ложных срабатываний, «эталона нет» < 10 %, job ≤ 12 минут).
- Потолок памяти тестов Go — 2 ГБ на тестовый процесс: `tools/memcap` (job-объект Windows) подключён через `GOFLAGS=-exec=…` в
  `.claude/settings.local.json` (действует на команды Claude в этом проекте; CI и ручной терминал — без него). Нет
  `.tools/bin/memcap.exe` — `cd tools/memcap && go build -o ../../.tools/bin/memcap.exe .`; больше памяти одному прогону — `WF_TEST_MEM_MB`.
- Подсадка бага — `node scripts/plant.mjs --file F --find S --replace S --expect "<имя теста>" -- <команда>`
  (пачка — `--spec`): база без подсадки обязана быть зелёной, возврат байт в байт со сверкой SHA при любом
  исходе, SURVIVED — тест вакуумен; один вызов укладывается в `--budget` 540 с (вызов Bash — с `timeout: 600000`),
  оборванный → `--recover`.
- Кодогенерация — `./task gen`; сгенерированное коммитится (`gen:check` в CI сверяет).
- Свой сервер локально (`deploy/server/README.md`, «Проверка локально»; только по просьбе или в воротах плана): образ
  `docker build -f backend/Dockerfile -t wf-backend .`, затем из `deploy/server` `docker compose -p wf-srv -f compose.yaml
  -f compose.ci.yaml config` / `up -d --wait` / `down -v` (встроенный режим — плюс `-f compose.ci-embed.yaml`); проект —
  только свой `-p wf-srv`; рабочие `*.env` и `root.crt` после проверки удалить. Быстрый страж файлов без Docker —
  `TestServerComposeNoEmbeddedWorker`, `TestServerEnvExamplesKnownKeys` (`config`).
- Интеграционные тесты S3 (`blob/s3`, `internal/media`: `TestMediaE2ES3`, `TestMediaS3KeyRights`) — на dev-Garage в Docker: `bash scripts/s3.sh up` (127.0.0.1:13900, бакеты и ключи процессов с правами плана media R2; повтор безопасен), затем `eval "$(bash scripts/s3.sh env)"` в той же оболочке, что `go test`; без `WF_TEST_S3_*` тесты пропускаются (`./task backend:test` локально — тоже), при `CI=true` — падают; `bash scripts/s3.sh down` — удалить контейнер и том.
- Локальный Postgres 18 + PostGIS без Docker: `bash scripts/pg.sh install|init|start|stop|status|prune|psql|port` → 127.0.0.1:`WF_PG_PORT` из `deploy/dev/.env` (по умолчанию 15432, `.tools/pg`); `start` выключенного кластера и `prune` удаляют тестовые базы `testdb_tpl_*` (шаблон pgtestdb на каждую версию миграций и брошенные клоны) без подключений.
- `node --test` — только с глобом в кавычках: `node --test "dir/*.test.mjs"` (каталог на этой Node не сканируется).
