// Страница карточки игрока /p/[nickname] и превью (спека players §8, §12 «Веб») на собранном Next с моком API.
// Запуск — конфиг playwright.prod-card.config.ts (второй шаг ./task web:e2e). Сценарии меняют общий мок и идут по
// порядку; последний читает лог сервера Next, накопленный всеми предыдущими.
import { readFileSync } from 'node:fs';
import { expect, type Page, test } from '@playwright/test';
import type { components } from '../src/api/gen/public';
import { existsSync } from 'node:fs';
import {
  BARE_ORIGIN,
  BFF_SECRET,
  CARD_LOG,
  CARD_ORIGIN,
  CDN_HEADER,
  IOS_APP_ID,
  OUTBOUND_HOOK_MARK,
  OUTBOUND_LOG,
} from './card-env';
import { MOCK_API, type MockReply, type MockRequest } from './mock-api';

type PublicPlayerCard = components['schemas']['PublicPlayerCard'];

const ru = JSON.parse(readFileSync(new URL('../messages/ru.json', import.meta.url), 'utf8'));

const GUEST_IP = '203.0.113.77';
const FORGED_IP = '198.51.100.99';

const mock = {
  reset: () => fetch(`${MOCK_API}/__mock`, { method: 'DELETE' }),
  set: (nick: string, reply: MockReply) =>
    fetch(`${MOCK_API}/__mock/players/${encodeURIComponent(nick)}`, {
      method: 'PUT',
      body: JSON.stringify(reply),
    }),
  versions: (platform: 'ios' | 'android', reply: MockReply) =>
    fetch(`${MOCK_API}/__mock/versions/${platform}`, {
      method: 'PUT',
      body: JSON.stringify(reply),
    }),
  requests: async (nick?: string): Promise<MockRequest[]> => {
    const all = (await (await fetch(`${MOCK_API}/__mock/requests`)).json()) as MockRequest[];
    return nick === undefined ? all : all.filter((r) => r.path === apiPath(nick));
  },
};

function apiPath(nick: string) {
  return `/v1/public/players/${encodeURIComponent(nick)}`;
}

function card(nickname: string, extra: Partial<PublicPlayerCard> = {}): MockReply {
  const body: PublicPlayerCard = {
    nickname,
    via_old_nickname: false,
    avatar: null,
    primary_position: 'FWD',
    secondary_position: 'MID',
    claimed_skill: 'amateur_plus',
    effective_skill: 'amateur_plus',
    city: { id: '3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47', slug: 'stavropol', name: 'Ставрополь' },
    ...extra,
  };
  return { status: 200, body };
}

const page404 = (path: string) => `/p/${encodeURIComponent(path)}`;

// Ширина и высота PNG — из заголовка IHDR (байты 16–23).
function pngSize(buf: Buffer) {
  expect(buf.subarray(1, 4).toString('latin1')).toBe('PNG');
  return { width: buf.readUInt32BE(16), height: buf.readUInt32BE(20) };
}

// Все <meta name="robots"> страницы — с noindex (на 404 их два: из generateMetadata и от Next).
async function expectNoindexMeta(page: Page) {
  const contents = await page
    .locator('meta[name="robots"]')
    .evaluateAll((els) => els.map((e) => e.getAttribute('content')));
  expect(contents.length).toBeGreaterThan(0);
  for (const c of contents) expect(c).toMatch(/noindex/);
}

test.beforeEach(async () => {
  await mock.reset();
});

test('200 — карточка, noindex в мета и заголовке; к API — секрет BFF, IP из заголовка CDN, язык', async ({
  page,
}) => {
  await mock.set(
    'kosta_10',
    card('kosta_10', {
      display_name: 'Костя',
      motto: 'Играю до последнего свистка',
      height_cm: 181,
    }),
  );
  await page.setExtraHTTPHeaders({ [CDN_HEADER]: GUEST_IP, 'X-Forwarded-For': FORGED_IP });
  const res = await page.goto('/p/kosta_10');
  expect(res?.status()).toBe(200);
  expect(res?.headers()['x-robots-tag']).toBe('noindex, nofollow');

  await expect(page.getByRole('heading', { level: 1 })).toHaveText('kosta_10');
  await expect(page.getByText(`${ru.player.position.FWD} · Ставрополь`)).toBeVisible();
  await expect(page.getByText(ru.player.skill.amateur_plus, { exact: true })).toBeVisible();
  await expect(page.getByText('Костя', { exact: true })).toBeVisible();
  await expect(page.getByText('Играю до последнего свистка')).toBeVisible();

  await expectNoindexMeta(page);
  // превью — только ядро карточки: без имени, девиза и роста
  const ogTitle = await page.locator('meta[property="og:title"]').getAttribute('content');
  const ogDescription = await page
    .locator('meta[property="og:description"]')
    .getAttribute('content');
  expect(ogTitle).toContain('kosta_10');
  expect(ogDescription).toContain(ru.player.position.FWD);
  expect(ogDescription).toContain(ru.player.skill.amateur_plus);
  expect(ogDescription).toContain('Ставрополь');
  for (const s of [ogTitle, ogDescription]) {
    expect(s).not.toMatch(/Костя|свистка|181/);
  }
  await expect(page.locator('meta[property="og:image"]')).toHaveAttribute(
    'content',
    new RegExp(`^${CARD_ORIGIN}/p/kosta_10/opengraph-image`),
  );

  const seen = await mock.requests('kosta_10');
  expect(seen.length).toBeGreaterThan(0);
  for (const r of seen) {
    expect(r.headers['x-wf-bff-secret']).toBe(BFF_SECRET);
    expect(r.headers['x-wf-client-ip']).toBe(GUEST_IP);
    expect(r.headers['accept-language']).toBe('ru');
    expect(JSON.stringify(r.headers)).not.toContain(FORGED_IP);
  }
});

test('язык страницы en — API получает Accept-Language: en; без заголовка CDN — X-WF-Client-IP нет', async ({
  page,
  context,
}) => {
  await mock.set('kosta_10', card('kosta_10'));
  await context.addCookies([{ name: 'locale', value: 'en', url: CARD_ORIGIN }]);
  await page.setExtraHTTPHeaders({ 'X-Forwarded-For': FORGED_IP });
  expect((await page.goto('/p/kosta_10'))?.status()).toBe(200);
  const seen = await mock.requests('kosta_10');
  expect(seen.length).toBeGreaterThan(0);
  for (const r of seen) {
    expect(r.headers['accept-language']).toBe('en');
    expect(r.headers['x-wf-client-ip']).toBeUndefined();
  }
});

test('превью — PNG 1200×630, public max-age=60, noindex', async ({ request }) => {
  await mock.set('kosta_10', card('kosta_10'));
  const res = await request.get('/p/kosta_10/opengraph-image');
  expect(res.status()).toBe(200);
  expect(res.headers()['content-type']).toBe('image/png');
  expect(res.headers()['cache-control']).toBe('public, max-age=60');
  expect(res.headers()['x-robots-tag']).toBe('noindex, nofollow');
  expect(pngSize(await res.body())).toEqual({ width: 1200, height: 630 });
});

test('мок переключается на 404 — следующий запрос страницы и превью сразу 404, мок видит каждый запрос', async ({
  request,
}) => {
  const nick = 'revoked_7';
  await mock.set(nick, card(nick));
  let calls = 0;
  const expectNewCall = async () => {
    const now = (await mock.requests(nick)).length;
    expect(now).toBeGreaterThan(calls);
    calls = now;
  };

  expect((await request.get(`/p/${nick}`)).status()).toBe(200);
  await expectNewCall();
  expect((await request.get(`/p/${nick}/opengraph-image`)).status()).toBe(200);
  await expectNewCall();

  await mock.set(nick, { status: 404 });
  const pageRes = await request.get(`/p/${nick}`);
  expect(pageRes.status()).toBe(404);
  expect(pageRes.headers()['cache-control']).toContain('no-store');
  await expectNewCall();
  const imageRes = await request.get(`/p/${nick}/opengraph-image`);
  expect(imageRes.status()).toBe(404);
  expect(imageRes.headers()['cache-control']).toBe('no-store');
  await expectNewCall();
});

test('старый ник (via_old_nickname) — 307 с no-store на текущий ник', async ({ request }) => {
  await mock.set('old_nick', card('Новый_ник', { via_old_nickname: true }));
  const res = await request.get('/p/old_nick', { maxRedirects: 0 });
  expect(res.status()).toBe(307);
  expect(res.headers()['location']).toBe(`/p/${encodeURIComponent('Новый_ник')}`);
  expect(res.headers()['cache-control']).toContain('no-store');
  expect(res.headers()['cache-control']).not.toMatch(/public|max-age=[1-9]/);
  expect(res.headers()['x-robots-tag']).toBe('noindex, nofollow');
});

test('кириллический ник в иной форме записи — 200 без редиректа, в API уходит ровно этот ник', async ({
  page,
  request,
}) => {
  const asTyped = 'Костя_10';
  await mock.set(asTyped, card('костя_10'));
  const direct = await request.get(`/p/${encodeURIComponent(asTyped)}`, { maxRedirects: 0 });
  expect(direct.status()).toBe(200);

  const res = await page.goto(`/p/${encodeURIComponent(asTyped)}`);
  expect(res?.status()).toBe(200);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('костя_10');

  const image = await request.get(`/p/${encodeURIComponent(asTyped)}/opengraph-image`);
  expect(image.status()).toBe(200);
  // страница получает сегмент закодированным, картинка — раскодированным (шаг 1): к API — один раз закодированный
  const paths = new Set(
    (await mock.requests()).map((r) => r.path).filter((p) => p.startsWith('/v1/public/players/')),
  );
  expect([...paths]).toEqual([apiPath(asTyped)]);
});

test('404 — статус 404, noindex, no-store, текст из локали', async ({ page }) => {
  const res = await page.goto(page404('ghost_404'));
  expect(res?.status()).toBe(404);
  expect(res?.headers()['x-robots-tag']).toBe('noindex, nofollow');
  expect(res?.headers()['cache-control']).toContain('no-store');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(ru.player.notFound.title);
  await expectNoindexMeta(page);
  // шрифт дизайна загружен и на 404 (CSS @fontsource — в layout маршрута /p), у body нет отступа браузера
  // fonts.check без объявленного @font-face тоже true — проверяется загруженное начертание
  const oswald = await page.evaluate(async () => {
    await document.fonts.ready;
    return [...document.fonts].some(
      (f) => f.family.replace(/["']/g, '') === 'Oswald' && f.status === 'loaded',
    );
  });
  expect(oswald).toBe(true);
  expect(await page.evaluate(() => getComputedStyle(document.body).margin)).toBe('0px');
  expect(await mock.requests('ghost_404')).toHaveLength(1);
  // на 404 карточки ручку версий не зовут
  expect((await mock.requests()).filter((r) => r.path.startsWith('/v1/app/'))).toHaveLength(0);
});

test('ник длиннее 64 символов — 404 без запроса к API (API ответил бы 400)', async ({
  request,
}) => {
  const long = 'я'.repeat(65);
  expect((await request.get(page404(long))).status()).toBe(404);
  expect((await request.get(`${page404(long)}/opengraph-image`)).status()).toBe(404);
  expect(await mock.requests()).toHaveLength(0);
});

test('/.well-known/apple-app-site-association — из WEB_IOS_APP_IDS, пути /p/* и /t/*', async ({
  request,
}) => {
  const res = await request.get('/.well-known/apple-app-site-association');
  expect(res.status()).toBe(200);
  expect(res.headers()['content-type']).toBe('application/json');
  expect(await res.json()).toStrictEqual({
    applinks: {
      details: [{ appIDs: [IOS_APP_ID], components: [{ '/': '/p/*' }, { '/': '/t/*' }] }],
    },
  });
});

const IOS_STORE = 'https://apps.apple.com/app/id6740000000';
const ANDROID_STORE = 'https://play.google.com/store/apps/details?id=app.wf';

function version(platform: 'ios' | 'android', store_url: string | null): MockReply {
  return {
    status: 200,
    body: { platform, min_version: '1.0.0', recommended_version: '1.0.0', store_url },
  };
}

test('ссылки магазинов — по store_url ручки версий; запрос версий — с заголовками BFF', async ({
  page,
}) => {
  await mock.set('kosta_10', card('kosta_10'));
  await mock.versions('ios', version('ios', IOS_STORE));
  await mock.versions('android', version('android', ANDROID_STORE));
  await page.setExtraHTTPHeaders({ [CDN_HEADER]: GUEST_IP });
  expect((await page.goto('/p/kosta_10'))?.status()).toBe(200);
  const stores = page.getByRole('navigation', { name: ru.player.store.label });
  await expect(stores.getByRole('link', { name: ru.player.store.ios })).toHaveAttribute(
    'href',
    IOS_STORE,
  );
  await expect(stores.getByRole('link', { name: ru.player.store.android })).toHaveAttribute(
    'href',
    ANDROID_STORE,
  );
  const seen = (await mock.requests()).filter((r) => r.path.startsWith('/v1/app/min-version'));
  expect(seen.map((r) => r.path).sort()).toEqual([
    '/v1/app/min-version?platform=android',
    '/v1/app/min-version?platform=ios',
  ]);
  for (const r of seen) {
    expect(r.headers['x-wf-bff-secret']).toBe(BFF_SECRET);
    expect(r.headers['x-wf-client-ip']).toBe(GUEST_IP);
  }
});

test('store_url пуст у одной платформы — только кнопка другой', async ({ page }) => {
  await mock.set('kosta_10', card('kosta_10'));
  await mock.versions('ios', version('ios', null));
  await mock.versions('android', version('android', ANDROID_STORE));
  expect((await page.goto('/p/kosta_10'))?.status()).toBe(200);
  await expect(page.getByRole('link', { name: ru.player.store.android })).toBeVisible();
  await expect(page.getByRole('link', { name: ru.player.store.ios })).toHaveCount(0);
});

test('ручка версий отвечает ошибкой — карточка 200 без кнопок магазинов', async ({ page }) => {
  await mock.set('kosta_10', card('kosta_10'));
  await mock.versions('ios', { status: 500 });
  await mock.versions('android', { status: 500 });
  expect((await page.goto('/p/kosta_10'))?.status()).toBe(200);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('kosta_10');
  await expect(page.getByRole('navigation', { name: ru.player.store.label })).toHaveCount(0);
});

test('без WEB_PUBLIC_ORIGIN — og:image нет (а не ссылка на localhost), остальное превью на месте', async ({
  request,
}) => {
  await mock.set('kosta_10', card('kosta_10'));
  const res = await request.get(`${BARE_ORIGIN}/p/kosta_10`);
  expect(res.status()).toBe(200);
  const html = await res.text();
  expect(html).toContain('property="og:title"');
  expect(html).not.toContain('og:image');
  expect(html).not.toContain('localhost');
});

// Светлые пиксели правее x: ник набран цветом text (#EAF2EC), фон, рамка и подписи — темнее.
async function brightPixelsRightOf(page: Page, png: Buffer, fromX: number): Promise<number> {
  await page.setContent('<canvas></canvas>');
  return page.evaluate(
    async ([src, x0]) => {
      const img = new Image();
      img.src = src;
      await img.decode();
      const cv = document.querySelector('canvas')!;
      cv.width = img.width;
      cv.height = img.height;
      const ctx = cv.getContext('2d')!;
      ctx.drawImage(img, 0, 0);
      const d = ctx.getImageData(x0, 0, img.width - x0, img.height).data;
      let n = 0;
      for (let i = 0; i < d.length; i += 4) if (d[i]! + d[i + 1]! + d[i + 2]! > 600) n++;
      return n;
    },
    ['data:image/png;base64,' + png.toString('base64'), fromX] as const,
  );
}

test('превью: допустимый ник из 20 символов (самые широкие буквы) целиком внутри карточки', async ({
  page,
  request,
}) => {
  // внутренний край карточки: 1200 − поле страницы 64 − отступ карточки 56 = 1080
  for (const nick of ['Ш'.repeat(20), 'W'.repeat(20), 'Константин_Иванов_10']) {
    await mock.set(nick, card(nick));
    const res = await request.get(`/p/${encodeURIComponent(nick)}/opengraph-image`);
    expect(res.status()).toBe(200);
    expect(await brightPixelsRightOf(page, await res.body(), 1080), nick).toBe(0);
  }
});

// Ники письменностей вне шрифтов превью (identity разрешает любые буквы) и эмодзи: next/og догрузил бы для них шрифт
// из Google Fonts или картинку с CDN, отправив ник третьему лицу (ревью Task 9, раунд 2).
const FOREIGN_NICKS = ['Αλέξανδρος', '李小龙', 'kosta⚽'];

test('превью ника вне шрифтов — 200 без исходящих запросов сервера (Google Fonts, CDN эмодзи)', async ({
  request,
}) => {
  for (const nick of FOREIGN_NICKS) {
    await mock.set(nick, card(nick, { city: { id: 'x', slug: 'athina', name: 'Αθήνα' } }));
    const res = await request.get(`/p/${encodeURIComponent(nick)}/opengraph-image`);
    expect(res.status(), nick).toBe(200);
    expect(pngSize(await res.body())).toEqual({ width: 1200, height: 630 });
    // ник остаётся в og:title страницы — это мета-текст, без сетевых запросов
    const html = await (await request.get(`/p/${encodeURIComponent(nick)}`)).text();
    expect(html).toContain(`content="${ru.player.title.replace('{nickname}', nick)}"`);
  }
  const lines = (existsSync(OUTBOUND_LOG) ? readFileSync(OUTBOUND_LOG, 'utf8') : '')
    .split('\n')
    .filter(Boolean);
  // хук загружен в `next start` (иначе пустой журнал вакуумен) и ничего не перехватил
  expect(lines).toContain(`${OUTBOUND_HOOK_MARK}next start`);
  expect(lines.filter((l) => !l.startsWith(OUTBOUND_HOOK_MARK))).toEqual([]);
});

// Последним: лог накоплен всеми сценариями выше.
test('в выводе сервера Next нет ников, IP гостя и секрета BFF', async () => {
  const log = readFileSync(CARD_LOG, 'utf8');
  expect(log).toContain('Next.js');
  for (const s of [
    'kosta_10',
    'revoked_7',
    'old_nick',
    'Новый_ник',
    'Костя_10',
    'костя_10',
    encodeURIComponent('Костя_10'),
    'ghost_404',
    ...FOREIGN_NICKS,
    ...FOREIGN_NICKS.map(encodeURIComponent),
    GUEST_IP,
    FORGED_IP,
    BFF_SECRET,
  ]) {
    expect(log, s).not.toContain(s);
  }
});
