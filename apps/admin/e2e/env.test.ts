// @vitest-environment node
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { NAV } from '../src/app/nav';
import { MATRIX_VIRTUALIZE_FROM } from '../src/ui/virtual/matrix';
import {
  adminApiEnv,
  apiEnv,
  apiOrigin,
  blobMode,
  browserOf,
  cleanEnv,
  cookieName,
  DEFAULT_PROJECTS,
  E2E_FLAG_CITIES,
  enabledProjects,
  fixtureArgs,
  fixtureEnv,
  GEOFIXTURE,
  GEOFIXTURE_CA,
  GEOFIXTURE_URL,
  geoProject,
  identityProject,
  mailpitEnv,
  origin,
  PAIRS,
  pairOf,
  photoScenario,
  pitchesProject,
  PUBLIC_API,
  PUBLIC_API_URL,
  ROOT,
  viteEnv,
  workerEnv,
} from './env';
import { PROD_SECTIONS, TITLE_NOT_NAV_LABEL } from './sections';

// Ключ прогона — как его выдаёт scripts/e2e-admin.sh: 32 байта в base64url.
const KEY = Buffer.alloc(32, 7).toString('base64url');
// Текст ошибки вызова; без ошибки — пустая строка.
function errorOf(fn: () => unknown): string {
  try {
    fn();
  } catch (e) {
    return e instanceof Error ? e.message : String(e);
  }
  return '';
}

const DB_URL = 'postgres://admin:admin@127.0.0.1:15432/wf_e2e?sslmode=disable';
// Кольцо identity прогона (план I-2, Task 4) — свой ключ, не равный ключу сотрудников.
const IDENTITY_KEY = Buffer.alloc(32, 9).toString('base64url');

describe('окружение e2e', () => {
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it('cleanEnv убирает dev-настройки админки и api (ADMIN_*, API_*, адрес прокси Vite), прочее оставляет', () => {
    const env = cleanEnv({
      ADMIN_ORIGIN: 'http://127.0.0.1:5173',
      ADMIN_MAIL_SMTP_USERNAME: 'dev',
      WF_ADMIN_API_ORIGIN: 'http://127.0.0.1:8081',
      PATH: '/bin',
      API_HTTP_ADDR: '127.0.0.1:8080',
    });
    expect(env).toEqual({ PATH: '/bin' });
  });

  it('admin-api получает только значения e2e: свой порт, origin Vite пары, Mailpit e2e, база и ключ прогона', () => {
    vi.stubEnv('ADMIN_MAIL_SMTP_USERNAME', 'dev-user');
    vi.stubEnv('ADMIN_ORIGIN', 'http://127.0.0.1:5173');
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    const env = adminApiEnv(PAIRS.webkit);
    expect(env).not.toHaveProperty('ADMIN_MAIL_SMTP_USERNAME');
    expect(env).toMatchObject({
      ADMIN_HTTP_ADDR: '127.0.0.1:18182',
      ADMIN_ORIGIN: 'http://127.0.0.1:5175',
      ADMIN_COOKIE_SECURE: 'false',
      ADMIN_MAIL_SMTP_ADDR: '127.0.0.1:11026',
      ADMIN_DATABASE_URL: DB_URL,
      ADMIN_STAFF_SECRET_KEYS: KEY,
      ADMIN_STATIC_DIR: '',
    });
    expect(adminApiEnv(PAIRS.chromium)).toMatchObject({
      ADMIN_HTTP_ADDR: '127.0.0.1:18181',
      ADMIN_ORIGIN: 'http://127.0.0.1:5174',
      ADMIN_COOKIE_SECURE: 'true',
    });
  });

  // Итоговое ревью I-4 (I1): лимиты admin-api в прогоне — умолчания (ratelimit.AdminRules: фоновые GET — свой класс,
  // всплеск default.user 120). Обход разделов prod.spec — живой страж этих умолчаний: расширенный лимит прогона
  // спрятал бы их поломку.
  it('лимиты admin-api — по умолчанию у всех пар', () => {
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    for (const p of Object.values(PAIRS)) expect(adminApiEnv(p).ADMIN_RATE_LIMITS).toBe('');
  });

  it('без подготовки скриптом (нет базы и ключа e2e) — понятная ошибка', () => {
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', '');
    expect(() => adminApiEnv(PAIRS.chromium)).toThrow(/admin:e2e/);
  });

  // Повторное ревью 27.10, Minor 1 (флак e2e): Git Bash (MSYS) переписывает значение окружения с ведущим
  // «/» в путь Windows, когда запускает не-MSYS программу (pnpm → node): base64-ключ начинался с «/» в 1 из
  // 64 прогонов, и admin-api не стартовал с непонятной ошибкой кольца ключей. Скрипт выдаёт base64url и
  // исключает WF_E2E_* из конверсии; здесь — страж: ключ не base64url или короче 32 байт, адрес базы не
  // postgres:// — понятная ошибка до старта, без самого значения в тексте.
  it.each([
    ['переписанный MSYS (ведущий «/» → путь)', 'C:/Program Files/Git/' + KEY.slice(1)],
    ['стандартный base64 с «/» и «+»', '/' + KEY.slice(1, -1) + '+'],
    ['короче 32 байт', Buffer.alloc(16, 7).toString('base64url')],
    ['не base64', 'ключ прогона'],
  ])('ключ прогона: %s — ошибка без значения', (_, bad) => {
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', bad);
    const message = errorOf(() => adminApiEnv(PAIRS.chromium));
    expect(message).toMatch(/WF_E2E_STAFF_SECRET_KEYS.*base64url/);
    expect(message).not.toContain(bad);
  });

  it('ключ прогона base64url (в том числе с «-» и «_» в начале) — принят', () => {
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    for (const key of [KEY, '-' + KEY.slice(1), '_' + KEY.slice(1), KEY + '=']) {
      vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', key);
      expect(adminApiEnv(PAIRS.chromium).ADMIN_STAFF_SECRET_KEYS).toBe(key);
    }
  });

  it('адрес базы прогона не postgres:// (переписан) — ошибка без значения', () => {
    const bad = 'C:/Program Files/Git/admin:admin@127.0.0.1:15432/wf_e2e';
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', bad);
    expect(errorOf(() => adminApiEnv(PAIRS.chromium))).toMatch(
      /WF_E2E_ADMIN_DATABASE_URL.*postgres:/,
    );
    expect(errorOf(() => adminApiEnv(PAIRS.chromium))).not.toContain('Program Files');
  });

  it('Vite пары проксирует в admin-api пары, кэш зависимостей — свой', () => {
    vi.stubEnv('WF_ADMIN_API_ORIGIN', 'http://127.0.0.1:8081');
    expect(viteEnv(PAIRS.chromium)).toMatchObject({
      WF_ADMIN_API_ORIGIN: 'http://127.0.0.1:18181',
      WF_E2E_VITE_CACHE_DIR: 'node_modules/.vite-e2e-5174',
    });
    expect(viteEnv(PAIRS.webkit).WF_E2E_VITE_CACHE_DIR).not.toBe(
      viteEnv(PAIRS.chromium).WF_E2E_VITE_CACHE_DIR,
    );
  });

  // Ревью Task 16, M7: ключ сотрудников и строка подключения прогона нужны только admin-api (уже как
  // ADMIN_*). Playwright складывает окружение сервера поверх process.env, поэтому сырые WF_E2E_* у Vite,
  // Mailpit и самого admin-api затираются пустыми значениями, а не просто не передаются.
  it('Vite, Mailpit и admin-api не наследуют ключ и базу прогона (WF_E2E_*)', () => {
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    const scrubbed = { WF_E2E_STAFF_SECRET_KEYS: '', WF_E2E_ADMIN_DATABASE_URL: '' };
    // сколько раз значение встречается среди значений окружения (повторное ревью 27.10, m7: прежняя
    // проверка искала строку, которой в окружении не было, и проходила всегда)
    const count = (env: NodeJS.ProcessEnv, v: string) =>
      Object.values(env).filter((x) => x === v).length;
    for (const env of [viteEnv(PAIRS.chromium), mailpitEnv()]) {
      expect(env).toMatchObject(scrubbed);
      expect(count(env, DB_URL)).toBe(0);
      expect(count(env, KEY)).toBe(0);
    }
    // admin-api — ровно один раз и только под своим именем
    const api = adminApiEnv(PAIRS.webkit);
    expect(api).toMatchObject(scrubbed);
    expect(count(api, DB_URL)).toBe(1);
    expect(count(api, KEY)).toBe(1);
    expect(api.ADMIN_DATABASE_URL).toBe(DB_URL);
    expect(api.ADMIN_STAFF_SECRET_KEYS).toBe(KEY);
  });

  it('проекты: по умолчанию chromium, webkit и prod, список из WF_E2E_PROJECTS, незнакомый — ошибка', () => {
    expect(enabledProjects({})).toEqual(['chromium', 'webkit', 'prod']);
    expect(enabledProjects({ WF_E2E_PROJECTS: ' ' })).toEqual(['chromium', 'webkit', 'prod']);
    expect(enabledProjects({ WF_E2E_PROJECTS: 'chromium,prod' })).toEqual(['chromium', 'prod']);
    expect(enabledProjects({ WF_E2E_PROJECTS: 'chromium' })).toEqual(['chromium']);
    expect(() => enabledProjects({ WF_E2E_PROJECTS: 'firefox' })).toThrow(/firefox/);
    expect(() => pairOf('edge')).toThrow(/edge/);
  });

  // Прод-проект (план UF1b.7, U9): собранная админка, отданная admin-api со staticCSP, без Vite — проверка
  // того, что dev не видит (theme-init.js до первого кадра, CSP, прод-CSS).
  it('проект prod: admin-api на 18183 отдаёт сборку (ADMIN_STATIC_DIR — только ему), origin — сам admin-api, Chromium', () => {
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    expect(PAIRS.prod.api).toBe(18183);
    expect(origin(PAIRS.prod)).toBe('http://127.0.0.1:18183');
    expect(origin(PAIRS.prod)).toBe(apiOrigin(PAIRS.prod));
    expect(adminApiEnv(PAIRS.prod)).toMatchObject({
      ADMIN_HTTP_ADDR: '127.0.0.1:18183',
      ADMIN_ORIGIN: 'http://127.0.0.1:18183',
      ADMIN_COOKIE_SECURE: 'true',
      ADMIN_STATIC_DIR: path.join(ROOT, 'apps', 'admin', 'dist'),
    });
    expect(adminApiEnv(PAIRS.chromium).ADMIN_STATIC_DIR).toBe('');
    expect(adminApiEnv(PAIRS.webkit).ADMIN_STATIC_DIR).toBe('');
    expect(cookieName(PAIRS.prod)).toBe('__Host-wf_admin_session');
    expect(browserOf('prod')).toBe('chromium');
    expect(browserOf('webkit')).toBe('webkit');
    // порты пар не пересекаются
    const ports = Object.values(PAIRS).flatMap((p) => ('vite' in p ? [p.vite, p.api] : [p.api]));
    expect(new Set(ports).size).toBe(ports.length);
  });

  // m20 (раунд 2 ревью плана): ./task admin:e2e идёт через scripts/e2e-admin.sh, который сам задаёт и
  // экспортирует умолчание проектов — оно обязано совпасть с умолчанием env.ts, иначе prod локально не идёт.
  it('умолчание проектов scripts/e2e-admin.sh = умолчание env.ts; порт 18183 — в проверке занятых портов', () => {
    const sh = readFileSync(path.join(ROOT, 'scripts', 'e2e-admin.sh'), 'utf8');
    const m = sh.match(/^PROJECTS="\$\{WF_E2E_PROJECTS:-([^}]*)\}"$/m);
    expect(m?.[1]).toBe(DEFAULT_PROJECTS.join(','));
    expect(sh).toMatch(/\*,prod,\*\) ports="\$ports 18183"/);
    // сборка — до Playwright, затем проверка dist (UF1b.4), только если prod в наборе
    const build = sh.indexOf('node_modules/.bin/vite build');
    const check = sh.indexOf('node scripts/check-admin-dist.mjs');
    const run = sh.indexOf('pnpm exec playwright test');
    expect(build).toBeGreaterThan(-1);
    expect(check).toBeGreaterThan(build);
    expect(run).toBeGreaterThan(check);
  });

  // Ревью UF1b/II: перед Playwright скрипт уходит в apps/admin — trap EXIT с относительным путём замка снимал
  // бы apps/admin/.tools/e2e/run.lock, а настоящий замок оставался после каждого прогона.
  it('замок прогона — абсолютный путь, заданный после перехода в корень репо', () => {
    const sh = readFileSync(path.join(ROOT, 'scripts', 'e2e-admin.sh'), 'utf8');
    const root = sh.indexOf('cd "$(dirname "$0")/.."');
    const lock = sh.search(/^LOCK="\$PWD\/\.tools\/e2e\/run\.lock"$/m);
    expect(root).toBeGreaterThan(-1);
    expect(lock).toBeGreaterThan(root);
    expect(sh).not.toMatch(/^LOCK=\.tools/m);
    // переход в apps/admin — после замка (иначе $PWD был бы не корень)
    expect(sh.indexOf('\ncd apps/admin')).toBeGreaterThan(lock);
  });

  // G9-F (I-9): прод-сценарий доказывает виртуализацию столбцов матрицы флагов под CSP — городов на стенде должно быть
  // заведомо больше порога (× 3), засев — после миграций и до сборки/Playwright, число — одно на скрипт и сценарий.
  it('засев городов для матрицы флагов: число = E2E_FLAG_CITIES ≥ порог × 3, после миграций', () => {
    const sh = readFileSync(path.join(ROOT, 'scripts', 'e2e-admin.sh'), 'utf8');
    expect(sh.match(/^FLAG_CITIES=(\d+)$/m)?.[1]).toBe(String(E2E_FLAG_CITIES));
    expect(E2E_FLAG_CITIES).toBeGreaterThanOrEqual(MATRIX_VIRTUALIZE_FROM * 3);
    const migrate = sh.indexOf('go run ./cmd/migrate up');
    const seed = sh.indexOf('generate_series(1, $FLAG_CITIES)');
    expect(migrate).toBeGreaterThan(-1);
    expect(seed).toBeGreaterThan(migrate);
    expect(sh.indexOf('pnpm exec playwright test')).toBeGreaterThan(seed);
  });

  it('обход прод-проекта — все разделы меню', () => {
    expect(PROD_SECTIONS.map((s) => s.path).sort()).toEqual(
      NAV.flatMap((g) => g.items.map((i) => i.path)).sort(),
    );
  });

  // Обход сверяет h1 по имени (I1: у RateLimitedState и ForbiddenState тоже есть h1): заголовок раздела — подпись
  // пункта меню, кроме страниц со своим заголовком (TITLE_NOT_NAV_LABEL).
  it('обход прод-проекта — заголовок каждого раздела', () => {
    const labels = new Map(NAV.flatMap((g) => g.items).map((i) => [i.path, i.labelKey]));
    for (const s of PROD_SECTIONS) {
      expect(s.titleKey, s.path).toBe(TITLE_NOT_NAV_LABEL[s.path] ?? labels.get(s.path));
    }
  });

  // План B, Task 23: импорт и активация поверх настоящего воркера и HTTPS-фикстуры GeoNames. Корневой Taskfile грузит
  // backend/.env — dev-значения WORKER_* (база wf, настоящий download.geonames.org) не должны дойти ни до воркера, ни
  // до других процессов прогона: e2e не ходит во внешнюю сеть и не пишет в dev-базу.
  it('cleanEnv убирает и dev-настройки воркера (WORKER_*)', () => {
    expect(
      cleanEnv({
        WORKER_DATABASE_URL: 'postgres://worker:worker@localhost:15432/wf',
        WORKER_GEONAMES_BASE_URL: 'https://download.geonames.org',
        PATH: '/bin',
      }),
    ).toEqual({ PATH: '/bin' });
  });

  // ./task ci грузит backend/.env целиком: dev-строка мигратора (и любая будущая *_DATABASE_URL) не должна дойти ни до
  // одного процесса прогона — ./task ci 17.11 поймал MIGRATOR_DATABASE_URL у api e2e.
  it('cleanEnv убирает строку мигратора (MIGRATOR_*) и любую чужую *_DATABASE_URL, строки прогона WF_E2E_* оставляет', () => {
    expect(
      cleanEnv({
        MIGRATOR_DATABASE_URL: 'postgres://migrator:migrator@localhost:15432/wf',
        MIGRATOR_LOG_LEVEL: 'debug',
        BILLING_DATABASE_URL: 'postgres://billing@localhost:15432/wf',
        WF_E2E_API_DATABASE_URL: 'postgres://api:api@127.0.0.1:15432/wf_e2e',
        PATH: '/bin',
      }),
    ).toEqual({
      WF_E2E_API_DATABASE_URL: 'postgres://api:api@127.0.0.1:15432/wf_e2e',
      PATH: '/bin',
    });
  });

  const WORKER_DB = 'postgres://worker:worker@127.0.0.1:15432/wf_e2e?sslmode=disable';

  it('воркер получает только значения e2e: база прогона, фикстура GeoNames с её корнем, Mailpit e2e; внешней сети нет', () => {
    vi.stubEnv(
      'WORKER_DATABASE_URL',
      'postgres://worker:worker@localhost:15432/wf?sslmode=disable',
    );
    vi.stubEnv('WORKER_GEONAMES_BASE_URL', 'https://download.geonames.org');
    vi.stubEnv('WORKER_MAIL_SMTP_USERNAME', 'dev-user');
    vi.stubEnv('WF_E2E_WORKER_DATABASE_URL', WORKER_DB);
    vi.stubEnv('WF_E2E_IDENTITY_SECRET_KEYS', IDENTITY_KEY);
    vi.stubEnv('WORKER_IDENTITY_SECRET_KEYS', 'dev-ring');
    const env = workerEnv();
    expect(env).not.toHaveProperty('WORKER_MAIL_SMTP_USERNAME');
    expect(env).toMatchObject({
      WORKER_DATABASE_URL: WORKER_DB,
      WORKER_IDENTITY_SECRET_KEYS: IDENTITY_KEY,
      WORKER_GEONAMES_BASE_URL: 'https://127.0.0.1:18190',
      WORKER_GEONAMES_CA_FILE: path.join(ROOT, '.tools', 'e2e', 'geofixture-ca.pem'),
      WORKER_MAIL_SMTP_ADDR: '127.0.0.1:11026',
      WORKER_MAIL_SMTP_TLS: 'none',
    });
    expect(GEOFIXTURE_URL).toBe(`https://127.0.0.1:${GEOFIXTURE.port}`);
    expect(env.WORKER_GEONAMES_CA_FILE).toBe(GEOFIXTURE_CA);
    // ни одно значение окружения воркера не ведёт к настоящему GeoNames
    expect(Object.values(env).filter((v) => v?.includes('geonames.org'))).toEqual([]);
    // путь PEM собран node, а не Git Bash: абсолютный путь этой ОС, MSYS его не переписывает
    expect(path.isAbsolute(GEOFIXTURE_CA)).toBe(true);
    expect(fixtureArgs()).toEqual([
      '--addr',
      `127.0.0.1:${GEOFIXTURE.port}`,
      '--data',
      path.join(ROOT, 'backend', 'internal', 'geo', 'internal', 'source', 'testdata'),
      '--ca-out',
      GEOFIXTURE_CA,
    ]);
  });

  it('кольцо identity воркера переписано или короче 32 байт — ошибка без значения', () => {
    vi.stubEnv('WF_E2E_WORKER_DATABASE_URL', WORKER_DB);
    for (const bad of ['C:/Program Files/Git/abc', Buffer.alloc(16, 1).toString('base64url')]) {
      vi.stubEnv('WF_E2E_IDENTITY_SECRET_KEYS', bad);
      const message = errorOf(() => workerEnv());
      expect(message).toMatch(/WF_E2E_IDENTITY_SECRET_KEYS.*base64url/);
      expect(message).not.toContain(bad);
    }
  });

  it('адрес базы воркера не postgres:// (переписан) — ошибка без значения', () => {
    const bad = 'C:/Program Files/Git/worker:worker@127.0.0.1:15432/wf_e2e';
    vi.stubEnv('WF_E2E_WORKER_DATABASE_URL', bad);
    vi.stubEnv('WF_E2E_IDENTITY_SECRET_KEYS', IDENTITY_KEY);
    const message = errorOf(() => workerEnv());
    expect(message).toMatch(/WF_E2E_WORKER_DATABASE_URL.*postgres:/);
    expect(message).not.toContain('Program Files');
  });

  it('база воркера прогона — только у воркера: Vite, Mailpit, фикстура и admin-api её не наследуют', () => {
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    vi.stubEnv('WF_E2E_WORKER_DATABASE_URL', WORKER_DB);
    vi.stubEnv('WF_E2E_IDENTITY_SECRET_KEYS', IDENTITY_KEY);
    for (const env of [
      viteEnv(PAIRS.chromium),
      mailpitEnv(),
      fixtureEnv(),
      adminApiEnv(PAIRS.prod),
    ]) {
      expect(env.WF_E2E_WORKER_DATABASE_URL).toBe('');
      expect(Object.values(env)).not.toContain(WORKER_DB);
      // кольцо identity — только воркеру: admin-api его не получает (сброс 2FA не шифрует, спека §5.5)
      expect(env.WF_E2E_IDENTITY_SECRET_KEYS).toBe('');
      expect(Object.values(env)).not.toContain(IDENTITY_KEY);
    }
    const w = workerEnv();
    expect(Object.values(w).filter((v) => v === IDENTITY_KEY)).toHaveLength(1);
    expect(w.WF_E2E_IDENTITY_SECRET_KEYS).toBe('');
    expect(Object.values(w).filter((v) => v === WORKER_DB)).toHaveLength(1);
    expect(Object.values(w)).not.toContain(KEY);
    expect(Object.values(w)).not.toContain(DB_URL);
    expect(fixtureEnv()).toMatchObject({
      WF_E2E_STAFF_SECRET_KEYS: '',
      WF_E2E_ADMIN_DATABASE_URL: '',
    });
  });

  // Импорт и активация идут в общей базе один раз за прогон (место 526815 активируется однажды): сценарий — в одном
  // проекте. prod — Chromium с настоящей CSP (ловит securitypolicyviolation), без него — chromium.
  it('сценарий geo — один проект: prod, без него chromium, без обоих — нет', () => {
    expect(geoProject(['chromium', 'webkit', 'prod'])).toBe('prod');
    expect(geoProject(['chromium', 'prod'])).toBe('prod');
    expect(geoProject(['chromium', 'webkit'])).toBe('chromium');
    expect(geoProject(['webkit'])).toBeUndefined();
  });

  it('скрипт: порт фикстуры — в проверке занятых, воркер и фикстура собраны до Playwright, база воркера — вне MSYS', () => {
    const sh = readFileSync(path.join(ROOT, 'scripts', 'e2e-admin.sh'), 'utf8');
    expect(sh).toMatch(
      new RegExp(`^ports="18026 11026 ${GEOFIXTURE.port} ${PUBLIC_API.port}"$`, 'm'),
    );
    const run = sh.indexOf('pnpm exec playwright test');
    // воркер — с тегом wf_e2e (тестовые цели media, план media Task 11), фикстура — без
    for (const [build, tags] of [
      ['./cmd/worker', '-tags wf_e2e '],
      ['./cmd/geofixture', ''],
    ] as const) {
      const at = sh.indexOf(`go build ${tags}-o "../.tools/e2e/${build.slice(6)}$exe" ${build}`);
      expect(at, build).toBeGreaterThan(-1);
      expect(run).toBeGreaterThan(at);
    }
    expect(sh).toMatch(/^export WF_E2E_WORKER_DATABASE_URL="postgres:\/\/worker:worker@/m);
    expect(sh).toMatch(/MSYS2_ENV_CONV_EXCL="[^"]*WF_E2E_WORKER_DATABASE_URL/);
    // кольцо identity воркера: одноразовый ключ base64url (без «/» — MSYS не перепишет), исключён из конверсии
    expect(sh).toMatch(/^run_key\(\) \{ node -e .*base64url/m);
    expect(sh).toMatch(/^WF_E2E_IDENTITY_SECRET_KEYS=\$\(run_key\)$/m);
    expect(sh).toMatch(/^export WF_E2E_IDENTITY_SECRET_KEYS$/m);
    expect(sh).toMatch(/MSYS2_ENV_CONV_EXCL="[^"]*WF_E2E_IDENTITY_SECRET_KEYS/);
    // dev WORKER_* убираются из окружения прогона, как ADMIN_*
    expect(sh).toMatch(/ADMIN_\* \| WORKER_\* \| API_\* \| WF_ADMIN_API_ORIGIN\) unset/);
  });

  // План I-4, Task 11: публичный api прогона. Ключи прогона — одноразовые WF_E2E_* скрипта, только api под именами
  // API_*; кольцо identity — одно с воркером (письма с кодами, которые ставит api, собирает воркер); dev API_* из
  // backend/.env (база wf, dev-ключи) до api не доходят.
  const API_DB = 'postgres://api:api@127.0.0.1:15432/wf_e2e?sslmode=disable';
  const API_KEYS = {
    WF_E2E_JWT_SEEDS: Buffer.alloc(32, 1).toString('base64url'),
    WF_E2E_HUMANCHECK_KEYS: Buffer.alloc(32, 2).toString('base64url'),
    WF_E2E_DEVICE_KEYS: Buffer.alloc(32, 3).toString('base64url'),
    WF_E2E_TEAMS_INVITE_KEYS: Buffer.alloc(32, 4).toString('base64url'),
  };
  const stubApi = () => {
    vi.stubEnv('WF_E2E_API_DATABASE_URL', API_DB);
    vi.stubEnv('WF_E2E_IDENTITY_SECRET_KEYS', IDENTITY_KEY);
    for (const [k, v] of Object.entries(API_KEYS)) vi.stubEnv(k, v);
  };

  it('api получает только значения e2e: свой порт, база под ролью api, ключи прогона, кольцо воркера, без dev API_*', () => {
    stubApi();
    vi.stubEnv('WF_E2E_WORKER_DATABASE_URL', WORKER_DB);
    vi.stubEnv('API_DATABASE_URL', 'postgres://api:api@localhost:15432/wf?sslmode=disable');
    vi.stubEnv('API_DOCS_ENABLED', 'true');
    vi.stubEnv('API_IDENTITY_SECRET_KEYS', 'dev-ring');
    vi.stubEnv('API_EMBED_WORKER', 'true');
    vi.stubEnv('API_BFF_SECRETS', 'dev-bff-secret');
    vi.stubEnv(
      'MIGRATOR_DATABASE_URL',
      'postgres://migrator:migrator@localhost:15432/wf?sslmode=disable',
    );
    const env = apiEnv();
    expect(PUBLIC_API_URL).toBe(`http://127.0.0.1:${PUBLIC_API.port}`);
    expect(env).toMatchObject({
      API_HTTP_ADDR: `127.0.0.1:${PUBLIC_API.port}`,
      API_DATABASE_URL: API_DB,
      API_DOCS_ENABLED: 'false',
      API_EMBED_WORKER: 'false',
      API_BFF_SECRETS: '',
      API_JWT_SEEDS: API_KEYS.WF_E2E_JWT_SEEDS,
      API_HUMANCHECK_KEYS: API_KEYS.WF_E2E_HUMANCHECK_KEYS,
      API_IDENTITY_DEVICE_KEYS: API_KEYS.WF_E2E_DEVICE_KEYS,
      API_IDENTITY_SECRET_KEYS: IDENTITY_KEY,
      // кольцо кодов ссылок teams (план teams 1, Task 9): обязательно, без него api не стартует
      API_TEAMS_INVITE_KEYS: API_KEYS.WF_E2E_TEAMS_INVITE_KEYS,
      API_RATE_LIMITS: '',
    });
    // кольцо identity — то же, что у воркера (иначе письма с кодами не собираются)
    expect(env.API_IDENTITY_SECRET_KEYS).toBe(workerEnv().WORKER_IDENTITY_SECRET_KEYS);
    // документы — https с версиями (API_LEGAL_DOCUMENTS: пусто или не https — отказ старта)
    expect(env.API_LEGAL_DOCUMENTS).toMatch(
      /^terms=[\d.]+\|https:\/\/[^,]+,privacy=[\d.]+\|https:\/\//,
    );
    // сырые WF_E2E_* затёрты; каждое значение прогона — ровно один раз, под своим именем API_*
    for (const k of ['WF_E2E_API_DATABASE_URL', ...Object.keys(API_KEYS)]) expect(env[k]).toBe('');
    for (const v of [API_DB, IDENTITY_KEY, ...Object.values(API_KEYS)]) {
      expect(Object.values(env).filter((x) => x === v)).toHaveLength(1);
    }
    // чужого api не получает: ни ключа сотрудников, ни баз admin-api и воркера
    expect(Object.values(env)).not.toContain(WORKER_DB);
    expect(Object.values(env).filter((v) => v?.includes('wf?sslmode'))).toEqual([]);
  });

  it('база и ключи api прогона — только у api: Vite, Mailpit, фикстура, воркер и admin-api их не наследуют', () => {
    stubApi();
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    vi.stubEnv('WF_E2E_WORKER_DATABASE_URL', WORKER_DB);
    for (const env of [
      viteEnv(PAIRS.chromium),
      mailpitEnv(),
      fixtureEnv(),
      workerEnv(),
      adminApiEnv(PAIRS.prod),
    ]) {
      for (const k of ['WF_E2E_API_DATABASE_URL', ...Object.keys(API_KEYS)])
        expect(env[k]).toBe('');
      for (const v of [API_DB, ...Object.values(API_KEYS)])
        expect(Object.values(env)).not.toContain(v);
    }
    // api не получает ключа сотрудников и баз других ролей
    const env = apiEnv();
    expect(Object.values(env)).not.toContain(KEY);
    expect(Object.values(env)).not.toContain(DB_URL);
  });

  it('ключ api прогона переписан или короче 32 байт, адрес базы не postgres:// — ошибка без значения', () => {
    stubApi();
    for (const name of Object.keys(API_KEYS)) {
      for (const bad of ['C:/Program Files/Git/abc', Buffer.alloc(16, 1).toString('base64url')]) {
        vi.stubEnv(name, bad);
        const message = errorOf(() => apiEnv());
        expect(message).toMatch(new RegExp(`${name}.*base64url`));
        expect(message).not.toContain(bad);
      }
      vi.stubEnv(name, API_KEYS[name as keyof typeof API_KEYS]);
    }
    const bad = 'C:/Program Files/Git/api:api@127.0.0.1:15432/wf_e2e';
    vi.stubEnv('WF_E2E_API_DATABASE_URL', bad);
    const message = errorOf(() => apiEnv());
    expect(message).toMatch(/WF_E2E_API_DATABASE_URL.*postgres:/);
    expect(message).not.toContain('Program Files');
  });

  it('сценарии api — один проект: prod, без него chromium, без обоих — нет', () => {
    expect(identityProject(['chromium', 'webkit', 'prod'])).toBe('prod');
    expect(identityProject(['chromium', 'webkit'])).toBe('chromium');
    expect(identityProject(['webkit'])).toBeUndefined();
  });

  it('скрипт: api собран с тегом wf_e2e до Playwright, ключи api — одноразовые base64url вне MSYS, база — роль api', () => {
    const sh = readFileSync(path.join(ROOT, 'scripts', 'e2e-admin.sh'), 'utf8');
    const run = sh.indexOf('pnpm exec playwright test');
    for (const cmd of ['api', 'admin-api']) {
      const at = sh.indexOf(`go build -tags wf_e2e -o "../.tools/e2e/${cmd}$exe" ./cmd/${cmd})`);
      expect(at, cmd).toBeGreaterThan(-1);
      expect(run).toBeGreaterThan(at);
    }
    expect(sh).toMatch(/^run_key\(\) \{ node -e .*base64url/m);
    for (const name of Object.keys(API_KEYS)) {
      expect(sh).toMatch(new RegExp(`^${name}=\\$\\(run_key\\)$`, 'm'));
      expect(sh).toMatch(new RegExp(`MSYS2_ENV_CONV_EXCL="[^"]*${name}`));
    }
    expect(sh).toMatch(/^export WF_E2E_JWT_SEEDS WF_E2E_HUMANCHECK_KEYS WF_E2E_DEVICE_KEYS$/m);
    expect(sh).toMatch(/^export WF_E2E_API_DATABASE_URL="postgres:\/\/api:api@/m);
    expect(sh).toMatch(/MSYS2_ENV_CONV_EXCL="[^"]*WF_E2E_API_DATABASE_URL/);
  });

  // Хранилище прогона (спека media §6.3, §6.4): fs у api, воркера и каждого admin-api — один каталог .tools/e2e/blob,
  // адрес публичного api (там /_blob и /_media), один ключ подписи (admin-api подписывает ссылки, api проверяет);
  // dev-значения *_BLOB_* из backend/.env не доходят.
  it('хранилище e2e: fs с общим каталогом, адресом публичного api и одним ключом подписи у трёх процессов', () => {
    stubApi();
    // без dev-Garage (WF_TEST_S3_ENDPOINT пуст) — запасной режим fs
    vi.stubEnv('WF_TEST_S3_ENDPOINT', '');
    vi.stubEnv('WF_E2E_WORKER_DATABASE_URL', WORKER_DB);
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    vi.stubEnv('API_BLOB_FS_ROOT', '../.tools/blob');
    vi.stubEnv('WORKER_BLOB_DEV_SIGN_KEY', 'dev-key');
    const envs = {
      API_: apiEnv(),
      WORKER_: workerEnv(),
      ...Object.fromEntries(
        Object.values(PAIRS).map((p) => [`ADMIN_${p.api}`, adminApiEnv(p)] as const),
      ),
    };
    const keys = new Set<string>();
    for (const [name, env] of Object.entries(envs)) {
      const prefix = name.startsWith('ADMIN_') ? 'ADMIN_' : name;
      expect(env, name).toMatchObject({
        [`${prefix}BLOB_BACKEND`]: 'fs',
        [`${prefix}BLOB_FS_ROOT`]: path.join(ROOT, '.tools', 'e2e', 'blob'),
        [`${prefix}BLOB_FS_BASE_URL`]: PUBLIC_API_URL,
      });
      const key = env[`${prefix}BLOB_DEV_SIGN_KEY`] ?? '';
      // как blob.MinDevSignKeyLen: base64url не короче 32 байт
      expect(Buffer.from(key, 'base64url').length, name).toBeGreaterThanOrEqual(32);
      keys.add(key);
    }
    expect(keys.size).toBe(1);
  });

  // Хранилище прогона — dev-Garage (S3), когда заданы WF_TEST_S3_* (`eval "$(bash scripts/s3.sh env)"`, в CI — шаг
  // «Garage для тестов»): ключи *_BLOB_S3_* — как у deploy/server, у каждого процесса свой ключ доступа (права плана
  // media R2), публичные варианты — сайт бакета wf-pub. Сырые WF_TEST_S3_* с ключами до дочерних процессов не доходят.
  const S3 = {
    WF_TEST_S3_ENDPOINT: 'http://127.0.0.1:13900',
    WF_TEST_S3_PUBLIC_ENDPOINT: 'http://localhost:13900',
    WF_TEST_S3_REGION: 'garage',
    WF_TEST_S3_API_ACCESS_KEY: 'GKapi000000000000000000000',
    WF_TEST_S3_API_SECRET_KEY: 'a'.repeat(64),
    WF_TEST_S3_ADMIN_ACCESS_KEY: 'GKadmin0000000000000000000',
    WF_TEST_S3_ADMIN_SECRET_KEY: 'b'.repeat(64),
    WF_TEST_S3_WORKER_ACCESS_KEY: 'GKworker000000000000000000',
    WF_TEST_S3_WORKER_SECRET_KEY: 'c'.repeat(64),
  };
  const stubAll = () => {
    stubApi();
    vi.stubEnv('WF_E2E_WORKER_DATABASE_URL', WORKER_DB);
    vi.stubEnv('WF_E2E_ADMIN_DATABASE_URL', DB_URL);
    vi.stubEnv('WF_E2E_STAFF_SECRET_KEYS', KEY);
    vi.stubEnv('WF_S3_WEB_PORT', '');
    for (const [k, v] of Object.entries(S3)) vi.stubEnv(k, v);
  };

  it('режим хранилища: s3 при WF_TEST_S3_ENDPOINT, иначе fs', () => {
    expect(blobMode({})).toBe('fs');
    expect(blobMode({ WF_TEST_S3_ENDPOINT: ' ' })).toBe('fs');
    expect(blobMode(S3)).toBe('s3');
  });

  it('хранилище e2e: s3 dev-Garage у трёх процессов, у каждого свой ключ, варианты — сайт бакета wf-pub', () => {
    stubAll();
    vi.stubEnv('API_BLOB_FS_ROOT', '../.tools/blob');
    const envs = {
      API_: apiEnv(),
      WORKER_: workerEnv(),
      ...Object.fromEntries(
        Object.values(PAIRS).map((p) => [`ADMIN_${p.api}`, adminApiEnv(p)] as const),
      ),
    };
    for (const [name, env] of Object.entries(envs)) {
      const prefix = name.startsWith('ADMIN_') ? 'ADMIN_' : name;
      const role = prefix.slice(0, -1);
      expect(env, name).toMatchObject({
        [`${prefix}BLOB_BACKEND`]: 's3',
        [`${prefix}BLOB_S3_ENDPOINT`]: S3.WF_TEST_S3_ENDPOINT,
        [`${prefix}BLOB_S3_PUBLIC_ENDPOINT`]: S3.WF_TEST_S3_PUBLIC_ENDPOINT,
        [`${prefix}BLOB_S3_REGION`]: 'garage',
        [`${prefix}BLOB_S3_BUCKET_IN`]: 'wf-in',
        [`${prefix}BLOB_S3_BUCKET_PUB`]: 'wf-pub',
        [`${prefix}BLOB_S3_BUCKET_PRIV`]: 'wf-priv',
        [`${prefix}BLOB_S3_ACCESS_KEY`]: S3[`WF_TEST_S3_${role}_ACCESS_KEY` as keyof typeof S3],
        [`${prefix}BLOB_S3_SECRET_KEY`]: S3[`WF_TEST_S3_${role}_SECRET_KEY` as keyof typeof S3],
        [`${prefix}MEDIA_PUBLIC_BASE_URL`]: 'http://wf-pub.web.localhost:13902/',
      });
      // ключи fs и dev-значения не доходят
      for (const k of ['BLOB_FS_ROOT', 'BLOB_FS_BASE_URL', 'BLOB_DEV_SIGN_KEY']) {
        expect(env, `${name} ${k}`).not.toHaveProperty(`${prefix}${k}`);
      }
      // секрет каждой роли — ровно один раз и только у своей роли
      for (const r of ['API', 'ADMIN', 'WORKER']) {
        const secret = S3[`WF_TEST_S3_${r}_SECRET_KEY` as keyof typeof S3];
        expect(
          Object.values(env).filter((v) => v === secret),
          `${name}: ${r}`,
        ).toHaveLength(r === role ? 1 : 0);
      }
    }
    // порт сайта бакета — как у scripts/s3.sh (WF_S3_WEB_PORT)
    vi.stubEnv('WF_S3_WEB_PORT', '14902');
    expect(apiEnv().API_MEDIA_PUBLIC_BASE_URL).toBe('http://wf-pub.web.localhost:14902/');
  });

  it('ключи dev-Garage (WF_TEST_S3_*) затёрты у Vite, Mailpit и фикстуры', () => {
    stubAll();
    for (const env of [viteEnv(PAIRS.chromium), mailpitEnv(), fixtureEnv()]) {
      for (const k of Object.keys(S3).filter((k) => k.endsWith('_KEY'))) expect(env[k]).toBe('');
      for (const r of ['API', 'ADMIN', 'WORKER']) {
        expect(Object.values(env)).not.toContain(
          S3[`WF_TEST_S3_${r}_SECRET_KEY` as keyof typeof S3],
        );
      }
    }
  });

  it('WF_TEST_S3_ENDPOINT задан, а другого ключа нет — ошибка с его именем, без значений', () => {
    stubAll();
    vi.stubEnv('WF_TEST_S3_WORKER_SECRET_KEY', '');
    const message = errorOf(() => workerEnv());
    expect(message).toMatch(/WF_TEST_S3_WORKER_SECRET_KEY.*s3\.sh env/);
    expect(message).not.toContain(S3.WF_TEST_S3_API_SECRET_KEY);
  });

  // Сценарий фото (pitches.spec.ts) живёт только на S3: без Garage локально — пропуск, при CI=true — падение с
  // причиной (как blobtest.S3Env у тестов S3 в backend:test).
  it('сценарий фото: s3 — идёт, без Garage локально — пропуск, при CI=true — ошибка с причиной', () => {
    expect(photoScenario(S3)).toBe('run');
    expect(photoScenario({ ...S3, CI: 'true' })).toBe('run');
    expect(photoScenario({})).toBe('skip');
    expect(photoScenario({ CI: 'false' })).toBe('skip');
    expect(() => photoScenario({ CI: 'true' })).toThrow(/CI=true.*Garage для тестов/);
  });

  it('сценарий фото — в проекте сценариев api (prod, без него chromium)', () => {
    expect(pitchesProject(['chromium', 'webkit', 'prod'])).toBe('prod');
    expect(pitchesProject(['chromium', 'webkit'])).toBe('chromium');
    expect(pitchesProject(['webkit'])).toBeUndefined();
  });

  // CI: job живого e2e поднимает dev-Garage до ./task admin:e2e (тот же scripts/s3.sh, что backend.yml), секреты — в
  // маске и GITHUB_ENV, shell: bash (pipefail).
  it('admin.yml: в job e2e шаг «Garage для тестов» до ./task admin:e2e', () => {
    const yml = readFileSync(path.join(ROOT, '.github', 'workflows', 'admin.yml'), 'utf8');
    const job = yml.slice(yml.indexOf('\n  e2e:'));
    const step = job.indexOf('- name: Garage для тестов');
    expect(step).toBeGreaterThan(-1);
    expect(job.indexOf('./task admin:e2e')).toBeGreaterThan(step);
    const body = job.slice(step, job.indexOf('./task admin:e2e'));
    expect(body).toMatch(/shell: bash/);
    expect(body).toMatch(/bash scripts\/s3\.sh up/);
    expect(body).toMatch(/bash scripts\/s3\.sh env/);
    expect(body).toMatch(/::add-mask::/);
    expect(body).toMatch(/GITHUB_ENV/);
  });

  it('имя cookie — как httpapi/admin.CookieName: __Host- только с Secure', () => {
    expect(cookieName(PAIRS.chromium)).toBe('__Host-wf_admin_session');
    expect(cookieName(PAIRS.webkit)).toBe('wf_admin_session');
  });
});
