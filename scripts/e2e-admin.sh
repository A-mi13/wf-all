#!/usr/bin/env bash
# scripts/e2e-admin.sh — живой e2e админки (Task 16): Playwright поверх настоящих admin-api, Postgres и
# Mailpit. Запуск — ./task admin:e2e (аргументы после -- уходят в playwright test).
#
# Готовит то, что нужно ДО webServer Playwright (он стартует раньше globalSetup):
#   0. замок прогона .tools/e2e/run.lock (ревью Task 16, M4): второй прогон, стартовавший одновременно,
#      прошёл бы проверку портов и пересоздал бы базу и exe под первым; замок держится до конца прогона,
#      брошенный (процесс с его PID умер) — забирается;
#   1. порты e2e свободны (свои, чтобы не задеть ./task dev: Vite 5174/5175, admin-api 18181/18182/18183,
#      Mailpit 18026/11026, фикстура GeoNames 18190, публичный api 18184);
#   2. база wf_e2e на том же кластере пересоздана (DROP … WITH (FORCE)): чистка и истечение подтверждений
#      идут по реальным часам — общие данные dev не трогаем; каждый прогон — с чистой базы, поэтому повторный прогон
#      сценария geo (импорт RU, активация места 526815) не встречает «уже импортировано» и «город уже активен»;
#   3. миграции и права ролей (cmd/migrate up → grants.sql);
#   4. admin-api, воркер и HTTPS-фикстура GeoNames (план B, Task 23) собраны в .tools/e2e/: импорт и активация идут
#      через настоящий воркер (webServer Playwright, база wf_e2e под ролью worker, Mailpit e2e), источник — фикстура
#      cmd/geofixture на 127.0.0.1:18190 (выдержки testdata, корень TLS — PEM для WORKER_GEONAMES_CA_FILE): внешней сети
#      прогон не трогает. Порты, адрес и путь PEM — apps/admin/e2e/env.ts. Публичный api (план I-4, Task 11) — база
#      wf_e2e под ролью api, кольцо identity общее с воркером (письма с кодами), свои одноразовые ключи;
#      admin-api и api — с тегом wf_e2e (тестовые порты условий капитанства);
#   5. одноразовый ключ сотрудников ADMIN_STAFF_SECRET_KEYS (base64url, только в окружении прогона, не выводится);
#   6. проект prod (план UI-фундамента UF1b.7) — собранная админка: vite build (без tsc; шаг стенда, не «сборка
#      по просьбе») и проверка dist (scripts/check-admin-dist.mjs: light-dark( есть, полифила и MSW нет) —
#      каждый прогон, чтобы прод-проект не проверял сборку старого дерева.
# Dev-значения ADMIN_*, WORKER_* и API_* (корневой Taskfile грузит backend/.env: база dev, настоящий GeoNames) из
# окружения убираются: admin-api, воркер и api получают только окружение e2e (apps/admin/e2e/env.ts).
#
# Кластер: локально — scripts/pg.sh (127.0.0.1:WF_PG_PORT, суперпользователь postgres без пароля); в CI —
# сервис postgis/postgis:18-3.6 с ролями и расширениями из deploy/dev/initdb/20_wf.sql
# (WF_E2E_PG_SUPERUSER_URL=postgres://postgres:postgres@localhost:15432/postgres).
# Адреса ролей migrator и admin — с того же хоста и порта, что WF_E2E_PG_SUPERUSER_URL (ревью Task 16, M6).
# Проекты — WF_E2E_PROJECTS (по умолчанию chromium,webkit,prod — то же умолчание у apps/admin/e2e/env.ts,
# страж env.test.ts; CI — chromium,prod). prod — admin-api отдаёт собранную админку с настоящим staticCSP.
# Пары admin-api (Chromium, WebKit, prod) работают на одной базе и все исполняют очередь staff (River):
# письмо приглашения может уйти из пары другого браузера, и ссылка в нём — на чужой origin. Сценарии
# берут из письма только код, не ссылку (ревью Task 16, M5); сценарий по ссылке — только с одной парой
# (WF_E2E_PROJECTS=chromium) или своей базой на пару.
set -euo pipefail
cd "$(dirname "$0")/.."

# Нагрузка на машину разработчика (пользователь, 27.11.2026): Go-сборки шага 4 (`go build -p` по умолчанию = GOMAXPROCS)
# и потоки admin-api, api и воркера прогона — не больше 4 ядер; больше — явным GOMAXPROCS=N в окружении.
export GOMAXPROCS="${GOMAXPROCS:-4}"

die() { echo "e2e-admin: $*" >&2; exit 1; }

LOCAL_PORT="${WF_PG_PORT:-15432}"
case "$LOCAL_PORT" in '' | *[!0-9]*) die "WF_PG_PORT — не число" ;; esac
SUPER_URL="${WF_E2E_PG_SUPERUSER_URL:-postgres://postgres@127.0.0.1:${LOCAL_PORT}/postgres}"
# хост и порт ролей migrator и admin — из того же адреса, что у суперпользователя
read -r PG_HOST PG_PORT < <(node -e '
  const u = new URL(process.argv[1]);
  process.stdout.write(`${u.hostname || "127.0.0.1"} ${u.port || "5432"}
`);
' "$SUPER_URL") || die "WF_E2E_PG_SUPERUSER_URL — не адрес postgres://"
DB=wf_e2e
PROJECTS="${WF_E2E_PROJECTS:-chromium,webkit,prod}"

exe=
case "$(uname -s)" in MINGW* | MSYS* | CYGWIN*) exe=.exe ;; esac

# psql: локальный кластер (.tools/pg) или из PATH (CI)
PSQL=psql
[ -f ".tools/pg/pgsql/bin/psql$exe" ] && PSQL=".tools/pg/pgsql/bin/psql$exe"
command -v "$PSQL" >/dev/null || die "нет psql (локально — bash scripts/pg.sh install)"
[ -f ".tools/bin/mailpit$exe" ] || die "нет .tools/bin/mailpit — сначала bash scripts/bootstrap.sh"

# 0. Замок прогона — каталог с PID держателя. Появляется сразу с PID (ревью 27.10, Minor 4): каталог
# собирается рядом и переименовывается в замок (rename атомарен и не заменяет непустой каталог) — иначе
# второй прогон между mkdir и записью PID видел пустой замок, считал его брошенным и забирал. Держатель жив —
# отказ; умер (брошенный замок после kill) — замок уводится в сторону переименованием (из двух забирающих
# успевает один) и берётся заново. Снимается при любом выходе (trap), поэтому без exec ниже.
# Путь — абсолютный (ревью UF1b/II): перед Playwright скрипт переходит в apps/admin, и trap EXIT с относительным
# путём искал бы apps/admin/.tools/e2e/run.lock — замок оставался после каждого прогона («брошен … забираю»).
LOCK="$PWD/.tools/e2e/run.lock"
mkdir -p .tools/e2e
take_lock() {
  local fresh="$LOCK.new.$$"
  mkdir "$fresh" && echo $$ >"$fresh/pid" || return 1
  if mv -T "$fresh" "$LOCK" 2>/dev/null; then return 0; fi
  rm -f "$fresh/pid"
  rmdir "$fresh" 2>/dev/null || true
  return 1
}
if ! take_lock; then
  holder=$(cat "$LOCK/pid" 2>/dev/null || true)
  if [ -n "$holder" ] && kill -0 "$holder" 2>/dev/null; then
    die "уже идёт прогон e2e (PID $holder, замок $LOCK) — дождитесь его конца"
  fi
  echo "e2e-admin: замок $LOCK брошен (PID ${holder:-?} не жив) — забираю" >&2
  stale="$LOCK.stale.$$"
  mv -T "$LOCK" "$stale" 2>/dev/null || die "замок $LOCK занят другим прогоном"
  # увели не тот замок (его успел взять другой прогон) — вернуть и отказаться
  if [ "$(cat "$stale/pid" 2>/dev/null || true)" != "$holder" ]; then
    mv -T "$stale" "$LOCK" 2>/dev/null || true
    die "замок $LOCK занят другим прогоном"
  fi
  rm -f "$stale/pid"
  rmdir "$stale" 2>/dev/null || true
  take_lock || die "замок $LOCK занят другим прогоном"
fi
unlock() { [ "$(cat "$LOCK/pid" 2>/dev/null || true)" = "$$" ] && rm -f "$LOCK/pid" && rmdir "$LOCK" 2>/dev/null || true; }
trap unlock EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

# 1. Порты: занятый — понятная ошибка до сборки (чужие процессы не трогаем)
# публичный api (план I-4, Task 11) — 18184 при любом наборе проектов (его сценарии идут в identityProject)
ports="18026 11026 18190 18184"
case ",$PROJECTS," in *,chromium,*) ports="$ports 5174 18181" ;; esac
case ",$PROJECTS," in *,webkit,*) ports="$ports 5175 18182" ;; esac
case ",$PROJECTS," in *,prod,*) ports="$ports 18183" ;; esac
# shellcheck disable=SC2086
node -e '
  const net = require("node:net");
  const busy = [];
  Promise.all(process.argv.slice(1).map((p) => new Promise((done) => {
    const s = net.createServer();
    s.once("error", () => { busy.push(p); done(); });
    s.listen(Number(p), "127.0.0.1", () => s.close(done));
  }))).then(() => {
    if (busy.length) {
      console.error("e2e-admin: заняты порты " + busy.sort().join(", ") + " — остановите прежний прогон e2e (чужие процессы не трогаем)");
      process.exit(1);
    }
  });
' $ports

# 2. База e2e
"$PSQL" "$SUPER_URL" -v ON_ERROR_STOP=1 -q \
  -c "DROP DATABASE IF EXISTS $DB WITH (FORCE)" \
  -c "CREATE DATABASE $DB OWNER migrator"

# 3. Миграции и права (вывод — только при ошибке)
if ! out=$(cd backend && MIGRATOR_DATABASE_URL="postgres://migrator:migrator@${PG_HOST}:${PG_PORT}/${DB}?sslmode=disable" \
  MIGRATOR_LOG_FORMAT=text go run ./cmd/migrate up 2>&1); then
  printf '%s\n' "$out" | tail -n 30 >&2
  die "миграции wf_e2e не прошли"
fi

# 3a. Города для матрицы флагов (G9-F): прод-сценарий проверяет виртуализацию столбцов под настоящей CSP — городов
# больше порога (MATRIX_VIRTUALIZE_FROM × 3; число — E2E_FLAG_CITIES в apps/admin/e2e/env.ts, страж env.test.ts).
# Страна — из сида (RU), статус — ожидание; названия «Флагтест NNN» не совпадают с поиском других сценариев.
FLAG_CITIES=150
E2E_URL=$(node -e '
  const u = new URL(process.argv[1]);
  u.pathname = "/" + process.argv[2];
  process.stdout.write(u.href);
' "$SUPER_URL" "$DB")
"$PSQL" "$E2E_URL" -v ON_ERROR_STOP=1 -q <<SQL || die "засев городов wf_e2e не прошёл"
INSERT INTO cities (country_id, name, slug, timezone, centroid, status)
SELECT co.id, format('Флагтест %s', lpad(n::text, 3, '0')), format('flagtest-%s', n), 'Europe/Moscow',
       ST_SetSRID(ST_MakePoint(42 + n / 1000.0, 45), 4326)::geography, 'waitlist'
  FROM countries co, generate_series(1, $FLAG_CITIES) AS n
 WHERE co.code = 'RU';
INSERT INTO city_names (city_id, locale, name)
SELECT c.id, 'ru', c.name FROM cities c WHERE c.slug LIKE 'flagtest-%';
SQL

# 4. admin-api, api, воркер и фикстура GeoNames. admin-api, api и воркер — с тегом wf_e2e (план I-4, Task 11; спека
# identity §10.3, К1; план media Task 11): тестовые порты условий капитанства «выполнено»
# (cmd/{api,admin-api}/captaincy_e2e.go), тестовые цели media (cmd/internal/mediapurposes/e2e.go — одинаковы у трёх) и
# ручки /_e2e/media/* — только в бинарниках живого e2e; прод-образ собирается без тега (страж TestProdBuildWithoutE2ETag,
# config)
(cd backend && go build -tags wf_e2e -o "../.tools/e2e/admin-api$exe" ./cmd/admin-api)
(cd backend && go build -tags wf_e2e -o "../.tools/e2e/api$exe" ./cmd/api)
(cd backend && go build -tags wf_e2e -o "../.tools/e2e/worker$exe" ./cmd/worker)
(cd backend && go build -o "../.tools/e2e/geofixture$exe" ./cmd/geofixture)
# PEM прошлого прогона не должен сойти за свежий: фикстура пишет новый корень при старте
rm -f .tools/e2e/geofixture-ca.pem

# 5. Окружение прогона: без dev-настроек админки, с базой и одноразовым ключом e2e
for k in $(compgen -e); do
  case "$k" in ADMIN_* | WORKER_* | API_* | WF_ADMIN_API_ORIGIN) unset "$k" ;; esac
done
# одноразовый ключ прогона: 32 случайных байта в base64url (без «/» — MSYS не перепишет)
run_key() { node -e 'process.stdout.write(require("node:crypto").randomBytes(32).toString("base64url"))'; }
# Ключ — base64url (ревью 27.10, Minor 1): Git Bash (MSYS), запуская не-MSYS программу (pnpm → node →
# admin-api), переписывает значение окружения с ведущим «/» в путь Windows («C:/Program Files/Git/…») —
# base64-ключ начинался с «/» в 1 из 64 прогонов, и admin-api не стартовал. В base64url нет «/» (keys.Decode
# его принимает), а WF_E2E_* ещё и исключены из конверсии (MSYS2_ENV_CONV_EXCL — имена через «;», вне MSYS
# ни на что не влияет). Адрес базы начинается с postgres:// — MSYS такие не трогает. Страж — e2e/env.ts.
WF_E2E_STAFF_SECRET_KEYS=$(node -e 'process.stdout.write(require("node:crypto").randomBytes(32).toString("base64url"))')
export WF_E2E_STAFF_SECRET_KEYS
# Кольцо identity (план I-2, Task 4) — одно у воркера и api (план I-4, Task 11): письма с кодами, которые ставит api,
# собирает воркер; свой одноразовый ключ, тоже base64url
WF_E2E_IDENTITY_SECRET_KEYS=$(run_key)
export WF_E2E_IDENTITY_SECRET_KEYS
# Ключи публичного api (план I-4, Task 11): сид access-токенов (Ed25519 — ровно 32 байта), HMAC задач антибота, HMAC
# устройств — одноразовые, только api (под именами API_*, apps/admin/e2e/env.ts)
WF_E2E_JWT_SEEDS=$(run_key)
WF_E2E_HUMANCHECK_KEYS=$(run_key)
WF_E2E_DEVICE_KEYS=$(run_key)
export WF_E2E_JWT_SEEDS WF_E2E_HUMANCHECK_KEYS WF_E2E_DEVICE_KEYS
# Кольцо кодов ссылок teams (план teams 1, Task 9) — одноразовое, только api (API_TEAMS_INVITE_KEYS)
WF_E2E_TEAMS_INVITE_KEYS=$(run_key)
export WF_E2E_TEAMS_INVITE_KEYS
export WF_E2E_ADMIN_DATABASE_URL="postgres://admin:admin@${PG_HOST}:${PG_PORT}/${DB}?sslmode=disable"
export WF_E2E_WORKER_DATABASE_URL="postgres://worker:worker@${PG_HOST}:${PG_PORT}/${DB}?sslmode=disable"
export WF_E2E_API_DATABASE_URL="postgres://api:api@${PG_HOST}:${PG_PORT}/${DB}?sslmode=disable"
export WF_E2E_PROJECTS="$PROJECTS"
export MSYS2_ENV_CONV_EXCL="WF_E2E_STAFF_SECRET_KEYS;WF_E2E_ADMIN_DATABASE_URL;WF_E2E_WORKER_DATABASE_URL;WF_E2E_API_DATABASE_URL;WF_E2E_IDENTITY_SECRET_KEYS;WF_E2E_JWT_SEEDS;WF_E2E_HUMANCHECK_KEYS;WF_E2E_DEVICE_KEYS;WF_E2E_TEAMS_INVITE_KEYS;WF_E2E_PROJECTS${MSYS2_ENV_CONV_EXCL:+;$MSYS2_ENV_CONV_EXCL}"

# 6. Прод-проект: свежая сборка админки и её проверка (dist — apps/admin/dist, ADMIN_STATIC_DIR пары prod)
case ",$PROJECTS," in
  *,prod,*)
    (cd apps/admin && node_modules/.bin/vite build --logLevel warn) || die "сборка админки для проекта prod не прошла"
    node scripts/check-admin-dist.mjs || die "сборка админки не прошла проверку dist"
    ;;
esac

cd apps/admin
# не exec: замок снимает trap EXIT этого процесса после конца прогона
pnpm exec playwright test "$@"
