import { execFileSync } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { existsSync } from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import { crc32, deflateSync } from 'node:zlib';
import {
  type APIRequestContext,
  type BrowserContext,
  expect,
  type Page,
  request,
  test,
} from '@playwright/test';
import { newPlayer, type Player, PublicApi } from './api';
import { pairOf, photoScenario, PUBLIC_API_URL, ROOT, s3MediaBaseURL } from './env';
import { t } from './keys';
import { acceptAndSetup, api as adminApi, bootstrap, newStaff, receiveInvite } from './ui';

// Живой сценарий фото площадок на dev-Garage (спека pitches §3.5, §3.5.1–3.5.2, §7.3; решение пользователя 08.12 —
// вместо ручной проверки Task 13) поверх настоящих api, воркера, admin-api, Postgres, Mailpit и S3:
//   капитан с допуском в городе создаёт поле и загружает 3 фото (билет → форма POST прямо в Garage → «завершить») →
//   воркер обрабатывает: у фото варианты WebP, каждый отдаёт сайт бакета wf-pub; 4-е — 409 pitches.photo_limit →
//   модератор (владелец с TOTP): очередь «Новые» → карточка с миниатюрами → «Принять и опубликовать» → капитан удаляет
//   своё фото (объект detached, вариант исчезает с сайта бакета) и прикрепляет новое → «Новые фото» → «Оставить все» →
//   второй игрок жалуется (202) → «Жалобы на фото» → «Снять» с причиной → фото нет в карточке и в getPitch, объект
//   taken_down, вариант с сайта бакета не отдаётся.
// Хранилище — только S3: без WF_TEST_S3_* локально пропуск, при CI=true — ошибка с причиной (photoScenario).
// Проект — pitchesProject (prod: миниатюры с сайта бакета под настоящей CSP), данные свои (уникальные имена).

test.skip(
  photoScenario() === 'skip',
  'нет dev-Garage: bash scripts/s3.sh up && eval "$(bash scripts/s3.sh env)", затем ./task admin:e2e',
);
test.describe.configure({ mode: 'serial' });

const CITY = 'stavropol';
// центр Ставрополя из сида (0019_geo) — точка поля в 75 км от него
const CENTER = { lat: 45.03442, lon: 41.9642 };
const TAG = randomBytes(3).toString('hex');
const PITCH_NAME = `E2E фото ${TAG}`;
const REPORT_COMMENT = `На фото не это поле ${TAG}`;
// воркер обрабатывает фото и чистит варианты фоном (River, очередь media)
const WORKER_MS = 60_000;
const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;

// без «xxxxx-xxxxx» в имени: почта в тексте письма сошла бы за код приглашения (INVITE_CODE)
const owner = newStaff('pitchmod');
const captain = newPlayer('pcap');
const reporter = newPlayer('prep');

type Variant = { url?: string; width: number; height: number; content_type: string };
type Photo = {
  id: string;
  added_by_me: boolean;
  image: { id: string; state: string; variants: Record<string, Variant> };
};
type Pitch = { id: string; name: string; status: string; photos: Photo[]; version: number };
type Ticket = {
  upload_id: string;
  method: string;
  url: string;
  fields: Record<string, string>;
  max_bytes: number;
};
type Problem = { code: string };
type QueueItem = { kind: string; pitch: { id: string } };

let ctx: BrowserContext;
let page: Page;
let apiCtx: APIRequestContext;
let pub: PublicApi;
let cityId = '';
let pitchId = '';
// фото по порядку загрузки; удалённое и снятое — для проверки объекта и сайта бакета
let photos: Photo[] = [];
let deleted: Photo | undefined;
let added: Photo | undefined;
const violations: string[] = [];

// PNG w×h без зависимостей (сигнатура, IHDR, IDAT — deflate строк с фильтром 0, IEND); seed — свой цвет у каждого фото.
function png(w: number, h: number, seed: number): Buffer {
  const chunk = (type: string, data: Buffer) => {
    const len = Buffer.alloc(4);
    len.writeUInt32BE(data.length);
    const body = Buffer.concat([Buffer.from(type, 'ascii'), data]);
    const crc = Buffer.alloc(4);
    crc.writeUInt32BE(crc32(body));
    return Buffer.concat([len, body, crc]);
  };
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(w, 0);
  ihdr.writeUInt32BE(h, 4);
  ihdr[8] = 8; // глубина
  ihdr[9] = 2; // RGB
  const raw = Buffer.alloc(h * (1 + w * 3));
  for (let y = 0; y < h; y++) {
    const row = y * (1 + w * 3);
    for (let x = 0; x < w; x++) {
      raw[row + 1 + x * 3] = (x * 4) & 0xff;
      raw[row + 2 + x * 3] = (y * 4) & 0xff;
      raw[row + 3 + x * 3] = (seed * 50) & 0xff;
    }
  }
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', ihdr),
    chunk('IDAT', deflateSync(raw)),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}

// GET публичного адреса варианта: *.localhost — соединение с 127.0.0.1 с исходным Host (резолвер Windows и glibc
// *.localhost не знают; Garage выбирает бакет сайта по Host), как fetch в TestPitchPhotoE2ES3.
function getPublic(raw: string): Promise<{ status: number; type: string; body: Buffer }> {
  const u = new URL(raw);
  const host = u.hostname.endsWith('.localhost') ? '127.0.0.1' : u.hostname;
  return new Promise((resolve, reject) => {
    const req = http.get(
      { host, port: u.port, path: u.pathname + u.search, headers: { Host: u.host } },
      (res) => {
        const chunks: Buffer[] = [];
        res.on('data', (c: Buffer) => chunks.push(c));
        res.on('end', () =>
          resolve({
            status: res.statusCode ?? 0,
            type: String(res.headers['content-type'] ?? ''),
            body: Buffer.concat(chunks),
          }),
        );
      },
    );
    req.on('error', reject);
  });
}

const isWebP = (b: Buffer) =>
  b.length >= 12 &&
  b.subarray(0, 4).toString('ascii') === 'RIFF' &&
  b.subarray(8, 12).toString('ascii') === 'WEBP';

// Состояние объекта media в базе прогона (роль admin читает media_objects): detached и taken_down ручки владельцев не
// показывают — фото просто нет в ответе. psql — локального кластера (scripts/pg.sh) или из PATH (CI), как в скрипте.
function objectState(id: string): string {
  if (!UUID.test(id)) throw new Error(`e2e: id объекта «${id}» — не uuid`);
  const url = process.env.WF_E2E_ADMIN_DATABASE_URL;
  if (!url) throw new Error('e2e: нет WF_E2E_ADMIN_DATABASE_URL — запуск через ./task admin:e2e');
  const local = path.join(
    ROOT,
    '.tools',
    'pg',
    'pgsql',
    'bin',
    `psql${process.platform === 'win32' ? '.exe' : ''}`,
  );
  return execFileSync(
    existsSync(local) ? local : 'psql',
    [
      url,
      '-tAX',
      '-v',
      'ON_ERROR_STOP=1',
      '-c',
      `SELECT state FROM media_objects WHERE id = '${id}'`,
    ],
    { encoding: 'utf8', timeout: 30_000 },
  ).trim();
}

async function getPitch(p: Player = captain): Promise<Pitch> {
  const r = await pub.call<Pitch>('GET', `/v1/pitches/${pitchId}`, { token: pub.token(p) });
  expect(r.status, JSON.stringify(r.body)).toBe(200);
  return r.body;
}

// Фото капитана: билет → форма POST по билету прямо в хранилище (поля как есть, файл последним полем file) →
// «завершить». Ответ «завершить» — карточка поля; фото в ней — processing до обработки воркером.
async function uploadPhoto(seed: number): Promise<Photo> {
  const data = png(64, 48, seed);
  const start = await pub.call<Ticket>('POST', `/v1/pitches/${pitchId}/photos/uploads`, {
    token: pub.token(captain),
    body: { content_type: 'image/png', bytes: data.length },
  });
  expect(start.status, JSON.stringify(start.body)).toBe(201);
  const tk = start.body;
  // билет — на хранилище (dev-Garage), а не на api: файл не идёт через наши процессы
  expect(tk.url.startsWith(PUBLIC_API_URL)).toBe(false);
  expect(tk.method).toBe('POST');
  expect(tk.max_bytes).toBe(data.length);
  const form = new FormData();
  for (const [k, v] of Object.entries(tk.fields)) form.append(k, v);
  form.append('file', new Blob([new Uint8Array(data)], { type: 'image/png' }), 'upload.png');
  const put = await fetch(tk.url, { method: tk.method, body: form });
  expect(put.status, await put.text()).toBe(204);

  const attach = await pub.call<Pitch>('POST', `/v1/pitches/${pitchId}/photos`, {
    token: pub.token(captain),
    body: { upload_id: tk.upload_id },
  });
  expect(attach.status, JSON.stringify(attach.body)).toBe(200);
  const photo = attach.body.photos.find((p) => p.id === tk.upload_id);
  expect(photo, 'фото в карточке после «завершить»').toBeDefined();
  expect(photo!.added_by_me).toBe(true);
  return photo!;
}

// Воркер обработал фото: у каждого ready и варианты WebP по адресу сайта бакета.
async function waitReady(ids: string[]): Promise<Photo[]> {
  await expect
    .poll(
      async () =>
        (await getPitch()).photos.filter((p) => ids.includes(p.id)).map((p) => p.image.state),
      {
        timeout: WORKER_MS,
        message: `воркер не обработал фото за ${WORKER_MS / 1000} с (нет S3 у воркера или он не запущен)`,
      },
    )
    .toEqual(ids.map(() => 'ready'));
  const card = await getPitch();
  return ids.map((id) => card.photos.find((p) => p.id === id)!);
}

// Каждый вариант фото — WebP по публичному адресу сайта бакета wf-pub (HTTP 200, image/webp).
async function expectVariantsServed(p: Photo): Promise<void> {
  const variants = Object.entries(p.image.variants);
  expect(variants.length, `варианты фото ${p.id}`).toBeGreaterThan(0);
  for (const [name, v] of variants) {
    expect(v.url, name).toBe(`${s3MediaBaseURL()}${p.id}/${name}.webp`);
    expect(v.content_type).toBe('image/webp');
    const got = await getPublic(v.url!);
    expect(got.status, `${name}: ${v.url}`).toBe(200);
    expect(got.type).toBe('image/webp');
    expect(isWebP(got.body), name).toBe(true);
  }
}

// Варианты исчезли с сайта бакета (media.purge исполняет воркер фоном): каждый адрес — 404.
async function expectVariantsGone(p: Photo): Promise<void> {
  for (const [name, v] of Object.entries(p.image.variants)) {
    await expect
      .poll(async () => (await getPublic(v.url!)).status, {
        timeout: WORKER_MS,
        message: `вариант ${name} фото ${p.id} всё ещё на сайте бакета`,
      })
      .toBe(404);
  }
}

async function collect(): Promise<void> {
  violations.push(
    ...(await page.evaluate(() => (window as unknown as { __wfCsp: string[] }).__wfCsp.splice(0))),
  );
}

// Элемент очереди вида kind с нашим полем → «Открыть» → карточка поля (h1 — название).
async function openFromQueue(kind: 'new' | 'photos' | 'photo_report'): Promise<void> {
  await page.goto(`/pitches?tab=${kind}&q=${encodeURIComponent(PITCH_NAME)}`);
  const table = page.getByRole('table', { name: t('pitches.table.label') });
  await table
    .getByRole('button', { name: t('pitches.table.open_label').replace('{name}', PITCH_NAME) })
    .click();
  await page.waitForURL(`**/pitches/${pitchId}`);
  await expect(page.getByRole('heading', { level: 1, name: PITCH_NAME })).toBeVisible();
}

// Миниатюры карточки: n картинок «Фото от <капитан>», каждая загружена (с сайта бакета, под CSP проекта).
async function expectThumbs(n: number): Promise<void> {
  const thumbs = page.getByRole('img', {
    name: t('pitches.card.photo_alt').replace('{author}', captain.nickname),
    exact: true,
  });
  await expect(thumbs).toHaveCount(n);
  for (let i = 0; i < n; i++) {
    await expect
      .poll(() =>
        thumbs.nth(i).evaluate((img: HTMLImageElement) => img.complete && img.naturalWidth > 0),
      )
      .toBe(true);
  }
}

async function queueHas(kind: string): Promise<boolean> {
  const r = await adminApi<{ items: QueueItem[] }>(
    page,
    'GET',
    `/v1/pitches/queue?kind=${kind}&q=${encodeURIComponent(PITCH_NAME)}`,
  );
  expect(r.status).toBe(200);
  return r.body.items.some((i) => i.kind === kind && i.pitch.id === pitchId);
}

test.beforeAll(async ({ browser }, info) => {
  apiCtx = await request.newContext({ baseURL: PUBLIC_API_URL });
  pub = new PublicApi(apiCtx);
  ctx = await browser.newContext({
    baseURL: info.project.use.baseURL,
    locale: 'ru-RU',
    viewport: { width: 1280, height: 800 },
  });
  ctx.setDefaultTimeout(20_000);
  ctx.setDefaultNavigationTimeout(30_000);
  await ctx.addInitScript(() => {
    const w = window as unknown as { __wfCsp: string[] };
    w.__wfCsp = [];
    document.addEventListener('securitypolicyviolation', (e) => {
      w.__wfCsp.push(`${location.pathname}: ${e.violatedDirective} ${e.blockedURI || ''}`.trim());
    });
  });
  page = await ctx.newPage();
  page.on('console', (m) => {
    if (/Content Security Policy/i.test(m.text())) violations.push(`console: ${m.text()}`);
  });
});

test.afterAll(async () => {
  await ctx?.close();
  await apiCtx?.dispose();
});

test('1. капитан с допуском в городе: заявка через api, владелец (2FA) одобряет', async () => {
  cityId = await pub.cityId(CITY);
  await pub.signup(captain, cityId);
  await pub.signup(reporter, cityId);
  const app = await pub.submitApplication(captain, { note: 'Добавлю площадки с фото' });
  expect(app.status, JSON.stringify(app.body)).toBe(201);

  const run = await bootstrap(pairOf(test.info().project.name), owner);
  expect(run.code, run.stderr).toBe(0);
  await receiveInvite(owner);
  await acceptAndSetup(page, owner);
  // решение по заявке — экран «Капитаны» проверяет captaincy.spec; здесь — ручка админки
  const ok = await adminApi(
    page,
    'POST',
    `/v1/identity/captain-applications/${app.body.id}/approve`,
  );
  expect(ok.status, JSON.stringify(ok.body)).toBe(200);
  // допуск api берёт из принципала сессии, а его кэш по сессии живёт до 5 с (auth.NewCachedLoader, спека §6.2):
  // новый вход — новая сессия, её принципал уже с допуском (повтор create под старой сессией тратил бы лимит
  // pitch_write)
  const login = await pub.login(captain);
  expect(login.status, JSON.stringify(login.body)).toBe(200);
  const c = await pub.captaincy(captain);
  expect(c.body.permits.map((p) => p.city_id)).toEqual([cityId]);
  await collect();
});

test('2. капитан: поле и 3 фото прямо в Garage → воркер → варианты WebP на сайте бакета; 4-е — 409 photo_limit', async () => {
  const create = () =>
    pub.call<Pitch & Problem>('POST', '/v1/pitches', {
      token: pub.token(captain),
      body: {
        name: PITCH_NAME,
        address: 'ул. Ленина, 25, во дворе школы',
        location: { lat: CENTER.lat + 0.01, lon: CENTER.lon + 0.01 },
        city_id: cityId,
        surface: 'artificial',
        kind: 'outdoor',
        formats: ['5x5'],
      },
    });
  const created = await create();
  expect(created.status, JSON.stringify(created.body)).toBe(201);
  expect(created.body.status).toBe('pending');
  pitchId = created.body.id;

  const uploaded = [await uploadPhoto(1), await uploadPhoto(2), await uploadPhoto(3)];
  photos = await waitReady(uploaded.map((p) => p.id));
  for (const p of photos) await expectVariantsServed(p);

  const fourth = await pub.call<Problem>('POST', `/v1/pitches/${pitchId}/photos/uploads`, {
    token: pub.token(captain),
    body: { content_type: 'image/png', bytes: 1024 },
  });
  expect(fourth.status, JSON.stringify(fourth.body)).toBe(409);
  expect(fourth.body.code).toBe('pitches.photo_limit');
});

test('3. модератор: «Новые» → карточка с миниатюрами → «Принять и опубликовать» → поле published', async () => {
  await openFromQueue('new');
  await expectThumbs(3);
  const published = page.waitForResponse(
    (r) =>
      r.request().method() === 'POST' &&
      new URL(r.url()).pathname === `/v1/pitches/${pitchId}/publish`,
  );
  await page.getByRole('button', { name: t('pitches.decision.publish'), exact: true }).click();
  expect((await published).status()).toBe(200);
  await expect(page.getByText(t('pitches.toasts.published'), { exact: true })).toBeVisible();
  expect((await getPitch()).status).toBe('published');
  expect(await queueHas('new')).toBe(false);
  await collect();
});

test('4. капитан удаляет своё фото (detached) и добавляет новое → «Новые фото» → «Оставить все»', async () => {
  deleted = photos[0]!;
  const del = await pub.call<Pitch>('DELETE', `/v1/pitches/${pitchId}/photos/${deleted.id}`, {
    token: pub.token(captain),
  });
  expect(del.status, JSON.stringify(del.body)).toBe(200);
  expect(del.body.photos.map((p) => p.id)).not.toContain(deleted.id);
  expect(objectState(deleted.id)).toBe('detached');
  await expectVariantsGone(deleted);

  const fresh = await uploadPhoto(4);
  [added] = await waitReady([fresh.id]);
  await expectVariantsServed(added!);
  await expect.poll(() => queueHas('photos')).toBe(true);

  await openFromQueue('photos');
  await expectThumbs(3);
  const reviewed = page.waitForResponse(
    (r) =>
      r.request().method() === 'POST' &&
      new URL(r.url()).pathname === `/v1/pitches/${pitchId}/photos/review`,
  );
  await page.getByRole('button', { name: t('pitches.photos.keep_all'), exact: true }).click();
  expect((await reviewed).status()).toBe(200);
  await expect(page.getByText(t('pitches.toasts.photos_reviewed'), { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: t('pitches.photos.keep_all') })).toHaveCount(0);
  expect(await queueHas('photos')).toBe(false);
  await collect();
});

test('5. жалоба второго игрока (202) → «Жалобы на фото» → «Снять» с причиной → фото нет, объект taken_down', async () => {
  const target = added!;
  const rep = await pub.call<{ status: string }>(
    'POST',
    `/v1/pitches/${pitchId}/photos/${target.id}/reports`,
    {
      token: pub.token(reporter),
      body: { reason_code: 'not_this_pitch', comment: REPORT_COMMENT },
    },
  );
  expect(rep.status, JSON.stringify(rep.body)).toBe(202);
  expect(rep.body.status).toBe('received');
  expect(await queueHas('photo_report')).toBe(true);

  await openFromQueue('photo_report');
  await expectThumbs(3);
  // фото с жалобой — пункт ленты с панелью жалоб (комментарий виден модератору с правом чтения жалоб)
  const reports = page.getByRole('region', {
    name: t('pitches.reports.label').replace('{author}', captain.nickname),
  });
  await expect(reports).toHaveCount(1);
  await expect(reports.getByText(REPORT_COMMENT)).toBeVisible();
  const item = page.getByRole('listitem').filter({ has: reports });
  await item
    .getByRole('button', {
      name: t('pitches.photos.take_down_label').replace('{author}', captain.nickname),
    })
    .click();
  const dialog = page.getByRole('dialog', { name: t('pitches.take_down.title') });
  await dialog.getByRole('combobox', { name: t('pitches.reason.code'), exact: true }).click();
  await page
    .getByRole('option', { name: t('pitches.take_down_codes.not_this_pitch'), exact: true })
    .click();
  const takenDown = page.waitForResponse(
    (r) =>
      r.request().method() === 'POST' &&
      new URL(r.url()).pathname === `/v1/pitches/${pitchId}/photos/${target.id}/take-down`,
  );
  await dialog.getByRole('button', { name: t('pitches.take_down.submit'), exact: true }).click();
  expect((await takenDown).status()).toBe(200);
  await expect(page.getByText(t('pitches.toasts.photo_taken_down'), { exact: true })).toBeVisible();
  await expect(dialog).toHaveCount(0);

  // фото нет в карточке модератора и в публичной карточке; очередь жалоб пуста; объект снят, вариант не отдаётся
  await expectThumbs(2);
  await expect(reports).toHaveCount(0);
  const card = await getPitch(reporter);
  expect(card.photos.map((p) => p.id)).not.toContain(target.id);
  expect(card.photos).toHaveLength(2);
  expect(await queueHas('photo_report')).toBe(false);
  expect(objectState(target.id)).toBe('taken_down');
  await expectVariantsGone(target);
  await collect();

  // на всём пути — ни одного нарушения CSP (prod: настоящий staticCSP admin-api с сайтом бакета в img-src)
  expect(violations).toEqual([]);
});
