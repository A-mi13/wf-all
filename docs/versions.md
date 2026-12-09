# Версии

Правило: последние стабильные. Если экосистема не поддерживает последнюю — последняя
совместимая, с причиной и условием апгрейда в таблице исключений. Проверять по официальным
источникам: go.dev/dl, nodejs.org/dist/index.json, `npm view`, GitHub Releases, postgresql.org.

| Что | Версия | Где закреплено |
| --- | --- | --- |
| Go | 1.27.1 | `toolchain` в `backend/go.mod`, `backend/tools/go.mod`, `tools/go.mod`, `tools/lint/go.mod`, `tools/oasdiff/go.mod` |
| Node.js | 26.10.0 | `devEngines.runtime` в корневом `package.json` |
| pnpm | 12.6.0 | `packageManager` в корневом `package.json` |
| PostgreSQL / PostGIS | 18.6 / 3.6.2 | `scripts/pg.sh` (локально, zip); `postgis/postgis:18-3.6` — CI и вариант базы на сервере (`deploy/server`: `compose.ci.yaml`, закомментированный `db` в `compose.yaml`) |
| Caddy | 2.11.9 | образ `caddy:2.11.9-alpine` в `deploy/server/compose.yaml` (TLS и маршрут своего сервера); проверено 16.11.2026 по `caddy:2-alpine` |
| Next.js / React | 16.4.6 / 19.3.1 | `apps/web/package.json`, catalog (`pnpm-workspace.yaml`) |
| Vite / Vitest | 8.3.5 / 5.0.5 | catalog (`pnpm-workspace.yaml`) |
| Playwright | 1.64.1 (Chromium 156.0.8078.4, WebKit 27.2) | `apps/web/package.json`, `apps/admin/package.json` (одна версия на репо: CI-кеш браузеров — по ней) |
| TypeScript | 6.0.3 (приложения, пакеты) / 5.9.3 (генератор) | catalog и `catalogs.contracts` (`pnpm-workspace.yaml`); почему не 7 — в исключениях |
| ESLint / typescript-eslint / eslint-plugin-boundaries | 9.39.5 / 8.72.0 / 7.3.0 | catalog; boundaries — `packages/config/package.json` |
| Prettier | 3.9.10 | catalog (`pnpm-workspace.yaml`) |
| openapi-typescript / openapi-fetch | 7.13.0 / 0.17.0 | `contracts/package.json` / `apps/{web,admin}/package.json` |
| next-intl / use-intl | 4.14.9 / 4.14.9 | `apps/web/package.json` / `apps/admin/package.json` |
| MSW / openapi-msw | 3.0.3 / 2.1.0 | `apps/{web,admin}/package.json` (в msw 3 опция `onUnhandledFrame`, не `onUnhandledRequest`: старое имя молча игнорируется — необработанный запрос уходит в сеть) |
| TanStack Query / TanStack Router | 5.104.5 / 1.170.46 | `apps/admin/package.json`, Query ещё и `apps/web/package.json` (одна версия); Router — маршруты кодом |
| react-hook-form | 7.91.0 | `apps/admin/package.json` |
| uqr | 0.1.3 | `apps/admin/package.json` (QR секрета 2FA — SVG на клиенте, без сети и зависимостей; R11) |
| @fontsource/oswald / @fontsource/manrope | 5.3.0 / 5.3.0 | `apps/admin/package.json` (шрифты админки без внешних запросов, `src/app/fonts.ts`); `apps/web/package.json` (devDependencies: CSS карточки игрока; `.woff` для превью `next/og` скопированы в `apps/web/src/app/p/[nickname]/fonts/` — при обновлении пакета скопировать заново) |
| server-only | 0.0.1 | `apps/web/package.json` (серверный клиент API `src/api/server.ts` — сборка падает при импорте из клиентского кода) |
| @tanstack/react-virtual | 3.14.26 | `apps/admin/package.json`; обёртка — `src/ui/virtual` (`useVirtualRows`, `VirtualList`) |
| Ladle (витрина компонентов) | 5.1.1 (внутри — свой Vite 6.4.5, @vitejs/plugin-react-swc) | `apps/admin/package.json` (devDependencies), конфиг — `apps/admin/.ladle/`; в сборку админки не входит; исключение ниже |
| GitHub Actions: checkout / setup-go / pnpm action-setup | 7.0.1 / 7.0.0 / 6.1.0 | полный SHA в `.github/workflows/*.yml`; плавающий тег `pnpm/action-setup@v6` указывал на 6.0.10 без поддержки pnpm 12 |
| GitHub Actions: upload-artifact / download-artifact | 7.0.2 / 8.0.2 | полный SHA в `.github/workflows/admin-visual.yml` (эталон и отчёт визуального сравнения); у upload-artifact v8 не выпущен (проверено 10.11.2026) |
| Образ Playwright в CI | `mcr.microsoft.com/playwright:v1.64.1-noble` | тег — из версии `@playwright/test` админки (`scripts/visual-baseline.mjs`, job `snapshots` в `admin-visual.yml`); меняется вместе с Playwright |
| Flutter / Dart | фиксируется в wf-native | в репо wf-native проекта Flutter пока нет — версии появятся с мобильной спекой |
| chi / pgx | 5.5.0 / 5.11.0 | `backend/go.mod` |
| oapi-codegen / sqlc | 2.8.1 / 1.31.1 | `backend/tools/go.mod` |
| oapi-codegen runtime | 1.8.0 | `backend/go.mod` (биндинг параметров запроса в сгенерированном коде `internal/httpapi/*/oapi`) |
| River | 0.50.0 | `backend/go.mod` (рантайм-библиотека воркера и admin-api; `river`, `riverpgxv5`, `rivertype`, `rivershared`, `riverdriver` — одной версией), CLI — `backend/tools/go.mod`; схема — линия v1–v8, v8 (`job_id_autoincrement`) для Postgres пустая (`SELECT 1`) и не накатывается: goose-миграции `0011–0016` = v2–v7 |
| goose / pgtestdb / kin-openapi | 3.29.0 / 0.1.1 / 0.152.0 | `backend/go.mod` |
| google/uuid | 1.6.0 | `backend/go.mod` (UUIDv7 — `internal/platform/id`) |
| golang-jwt/jwt | 5.3.1 | `backend/go.mod` (access-токены, EdDSA — `internal/platform/token`) |
| golang.org/x/crypto / x/net / x/sync / x/text | 0.58.0 / 0.61.0 / 0.25.0 / 0.44.0 | `backend/go.mod` (argon2id и NFKC пароля — `internal/platform/password`; singleflight — `internal/platform/auth`, `internal/platform/health`; IDNA домена почты (UTS #46) и NFKC кодов — `internal/platform/emailaddr`, `internal/platform/otp`); x/sync и x/text подняты требованием x/image 0.48.0 |
| golang.org/x/image | 0.48.0 | `backend/go.mod` (декодер WebP и ресайз `draw.CatmullRom` — `internal/media/internal/imaging`) |
| deepteams/webp (кодировщик WebP, чистый Go; MIT + BSD-3 libwebp) | 1.2.9 | `backend/go.mod` (варианты WebP с альфой и профилем ICC — `internal/media/internal/imaging`; выбор и замеры — спайк media, R6; запасной — `gen2brain/vpx` 0.2.3). Регистрирует свой декодер в `image.RegisterFormat` — в коде декодеры вызываются по типу, не через `image.Decode` |
| aws-sdk-go-v2 / service/s3 / credentials / smithy-go | 1.48.1 / 1.116.1 / 1.21.4 / 1.28.10 | `backend/go.mod` (S3-хранилище — `internal/platform/blob/s3`: клиент без `config.LoadDefaultConfig`, `UsePathStyle`, контрольные суммы `WhenRequired`, подпись POST и GET — R9 плана media); проверено `go get …@latest` 26.11.2026 |
| Garage (S3-совместимое хранилище, AGPLv3 — флаг юристу, R1) | 2.6.0 | образ `dxflrs/garage:v2.6.0` в `scripts/s3.sh` (dev-хранилище и шаг CI «Garage для тестов» в `.github/workflows/backend.yml`) и сервис `storage` в `deploy/server/compose.yaml` (тот же тег — страж `TestServerComposeStorageInit`); движок метаданных — `lmdb` (по умолчанию, как на своём сервере; там с `metadata_fsync`, `data_fsync` и снимками — `deploy/server/storage/garage.toml`): ключ записи LMDB ≤ 511 байт с id бакета, поэтому `blob.ValidKey` — до 400 символов |
| curl (образ curlimages/curl) | 8.23.0 | `storage-init` в `deploy/server/compose.yaml` (busybox sh + curl: настройка Garage через admin API — `deploy/server/storage/init.sh`); проверено по Docker Hub 27.11.2026 |
| messageformat-go/mf1 | 0.8.6 | `backend/go.mod` (ICU MessageFormat v1 серверных локалей — `internal/platform/i18n`) |
| go-mail | 0.8.1 | `backend/go.mod` (SMTP — `internal/platform/mail`) |
| altcha-lib-go | 1.0.0 | `backend/go.mod` (только тесты совместимости ALTCHA — `internal/platform/humancheck`) |
| go-task / gitleaks / actionlint / Mailpit | 3.54.0 / 8.30.1 / 1.7.12 / 1.32.0 | `tools/go.mod` |
| golangci-lint | 2.15.0 | `tools/lint/go.mod` |
| shellcheck | 0.11.0 | `scripts/install-shellcheck.sh` (релиз GitHub, sha256; actionlint проверяет им скрипты `run:`; ставят `scripts/bootstrap.sh` и job `repo` в CI) |
| lefthook | 2.2.2 | корневой `package.json` |
| Образы Docker: golang / alpine / node | 1.27.1-alpine3.24 / 3.24.2 / 26.10.0-alpine3.24 | `backend/Dockerfile` (node — стадия сборки админки) |
| Swagger UI (swagger-ui-dist, jsDelivr + SRI) | 5.33.1 | `SwaggerUIVersion` и хэши в `backend/internal/platform/apidocs/apidocs.go` |
| Redocly CLI | 2.71.0 | `contracts/package.json` (сборка бандлов контракта) |
| oasdiff | 1.34.1 | `tools/oasdiff/go.mod` (отдельный модуль, см. ловушки) |
| go-pgquery (pg_query в wasm) | v0.0.0-20250409022910-10ac41983c07 | `backend/go.mod` — та же версия, что у sqlc в `backend/tools/go.mod` |
| maxminddb-golang/v2 | 2.9.0 | `backend/go.mod` (чтение MMDB DB-IP «IP to City Lite» — `internal/platform/ipgeo`, спека identity §5.9); та же версия — косвенно в `backend/tools/go.mod` |
| disposable-email-domains (список одноразовых доменов, CC0 1.0) | коммит `206a1b0` от 2026-11-08 | вшитый `backend/internal/identity/internal/domain/disposable.txt` (источник, коммит и дата — в шапке файла; обновление — заменить строки и шапку) |
| mmdbwriter | 1.2.0 | `backend/tools/go.mod` (только генератор фикстуры `backend/tools/ipgeofixture`; в `backend/go.mod` не входит) |

## Исключения

| Что | Стоит | Последняя | Почему | Когда апгрейдить |
| --- | --- | --- | --- | --- |
| TypeScript (приложения) | 6.0.3 | 7.0.2 | typescript-eslint 8.72 поддерживает TS < 6.1 (проверено 27.10.2026); у 7.x нет классического JS API | когда typescript-eslint и eslint-config-next объявят поддержку TS 7 |
| TypeScript (генератор) | 5.9.3 | 7.0.2 | openapi-typescript 7.13 требует `typescript ^5.x` | когда openapi-typescript поднимет peer |
| ESLint | 9.39.5 | 10.13.0 | eslint-config-next 16.4.6 тянет eslint-plugin-react 7.37.5 (peer ESLint ≤ 9.7; проверено 27.10.2026) | когда eslint-config-next перейдёт на ESLint 10 |
| PostgreSQL | 18.6 (линия 18) | 19.0 (вышел 19.11.2026, postgresql.org) | поддержка PG 19 в PostGIS и у провайдеров managed Postgres (кандидаты размещения — `docs/superpowers/research/2026-12-08-infra-launch-roadmap.md` §4, §6.6) не подтверждена; sqlc и так разбирает грамматику PG 17. Решение пользователя 08.12.2026 — пока 18 | когда выйдет PostGIS с поддержкой 19 и её объявит выбранный провайдер базы |
| Vite внутри Ladle | 6.4.5 | 8.3.5 | Ladle 5.1.1 — последний выпуск (`latest`, проверено 10.11.2026); поддержка Vite 8 влита в main (tajo/ladle#635, #636, #639), но не выпущена. Только витрина: свой `.ladle/vite.config.ts`, свой кэш `node_modules/.vite-ladle` | с выходом Ladle 5.2/6.0 на Vite 8 |

## Ловушки

- pnpm по умолчанию не ставит версии младше суток (`minimumReleaseAge`) — это защита, не баг.
- sqlc разбирает грамматику PostgreSQL 17: синтаксис PG18 в SQL не используем.
- Глобальный pnpm должен быть ≥ 10.34.5, иначе он не переключается на 12 по `packageManager`.
- pnpm 12 по умолчанию сам доустанавливает воркспейс при `pnpm run`/`pnpm exec`. У нас
  `verifyDepsBeforeRun: error` (`pnpm-workspace.yaml`): устаревший `node_modules` — ошибка
  `ERR_PNPM_VERIFY_DEPS_BEFORE_RUN`, чинится одним `pnpm install`. Сам `pnpm install`
  параллельно ни с чем не запускать. Хук pre-commit зовёт `node_modules/.bin/prettier` без pnpm.
- oasdiff — отдельный модуль `tools/oasdiff`: общий `tools/go.mod` с ним не собирается (yaml/v4 rc); `replace` не использовать.
