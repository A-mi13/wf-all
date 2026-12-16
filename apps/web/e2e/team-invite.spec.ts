// Приглашение в команду /t/[slug]#invite=<код> (спека teams §3.4, §7.4, Р28, R11) на собранном Next с моком API.
// Код — во фрагменте: сервер страницы его не видит, превью запрашивает клиентский компонент через обработчик
// POST /api/team-invite-preview. Запуск — конфиг playwright.prod-card.config.ts (второй шаг ./task web:e2e), после
// карточки игрока; сценарии меняют общий мок и идут по порядку, последний читает лог сервера Next.
import { readFileSync } from 'node:fs';
import { expect, type Page, type Response, test } from '@playwright/test';
import type { components } from '../src/api/gen/public';
import { BFF_SECRET, CARD_LOG, CDN_HEADER } from './card-env';
import { MOCK_API, type MockReply, type MockRequest } from './mock-api';

type TeamInvitePreview = components['schemas']['TeamInvitePreview'];

const ru = JSON.parse(readFileSync(new URL('../messages/ru.json', import.meta.url), 'utf8'));

const GUEST_IP = '203.0.113.78';
const SLUG = 'byki-stavropol';
// коды — 22 знака base64url; в логах Next не должно быть ни одного
const VALID = 'Qm9vdHN0cmFwLWNvZGUtMQ';
const REVOKED = 'UmV2b2tlZC1jb2RlLTAwMQ';
const FAILING = 'RmFpbGluZy1jb2RlLTAwMQ';
// ник капитана в «лишнем» поле ответа: страница показывает только поля превью
const HIDDEN_NICK = 'captain_nick_77';
const TEAM_NAME = 'Быки';
const IOS_STORE = 'https://apps.apple.com/app/id6740000000';
const ANDROID_STORE = 'https://play.google.com/store/apps/details?id=app.wf';

const PREVIEW_PATH = '/v1/team-invites/preview';
const HANDLER = '/api/team-invite-preview';

const mock = {
  reset: () => fetch(`${MOCK_API}/__mock`, { method: 'DELETE' }),
  invite: (code: string, reply: MockReply) =>
    fetch(`${MOCK_API}/__mock/invites/${code}`, { method: 'PUT', body: JSON.stringify(reply) }),
  versions: (platform: 'ios' | 'android', store_url: string) =>
    fetch(`${MOCK_API}/__mock/versions/${platform}`, {
      method: 'PUT',
      body: JSON.stringify({
        status: 200,
        body: { platform, min_version: '1.0.0', recommended_version: '1.0.0', store_url },
      }),
    }),
  requests: async (): Promise<MockRequest[]> =>
    (await (await fetch(`${MOCK_API}/__mock/requests`)).json()) as MockRequest[],
};

const previewRequests = async () =>
  (await mock.requests()).filter((r) => r.path.startsWith(PREVIEW_PATH));

function preview(): MockReply {
  const body: TeamInvitePreview = {
    team: {
      name: TEAM_NAME,
      display_name: 'Быки Ставрополь',
      city_name: 'Ставрополь',
      primary_format: '7x7',
      active_count: 9,
      min_age: 18,
      max_age: null,
    },
    mode: 'request',
    valid: true,
  };
  // поле вне контракта с ником: проверка, что страница берёт только поля превью
  return { status: 200, body: { ...body, captain: { nickname: HIDDEN_NICK } } };
}

// Заголовки ответа любой страницы /t/*: не индексируется, без Referer, не кэшируется публично.
function expectPrivateHeaders(res: Response | null) {
  const h = res?.headers() ?? {};
  expect(h['x-robots-tag']).toBe('noindex, nofollow');
  expect(h['referrer-policy']).toBe('no-referrer');
  expect(h['cache-control']).toContain('no-store');
  expect(h['cache-control']).not.toContain('public');
}

async function expectNoindexMeta(page: Page) {
  const contents = await page
    .locator('meta[name="robots"]')
    .evaluateAll((els) => els.map((e) => e.getAttribute('content')));
  expect(contents.length).toBeGreaterThan(0);
  for (const c of contents) expect(c).toMatch(/noindex/);
}

async function expectStores(page: Page) {
  const stores = page.getByRole('navigation', { name: ru.player.store.label });
  await expect(stores.getByRole('link', { name: ru.player.store.ios })).toHaveAttribute(
    'href',
    IOS_STORE,
  );
  await expect(stores.getByRole('link', { name: ru.player.store.android })).toHaveAttribute(
    'href',
    ANDROID_STORE,
  );
}

const handlerResponse = (page: Page) =>
  page.waitForResponse((r) => new URL(r.url()).pathname === HANDLER);

test.beforeEach(async () => {
  await mock.reset();
  await mock.versions('ios', IOS_STORE);
  await mock.versions('android', ANDROID_STORE);
});

test('HTML сервера — оболочка без данных команды: заголовок, загрузка, магазины; заголовки /t/*', async ({
  request,
}) => {
  await mock.invite(VALID, preview());
  const res = await request.get(`/t/${SLUG}`);
  expect(res.status()).toBe(200);
  const h = res.headers();
  expect(h['x-robots-tag']).toBe('noindex, nofollow');
  expect(h['referrer-policy']).toBe('no-referrer');
  expect(h['cache-control']).toContain('no-store');
  expect(h['cache-control']).not.toContain('public');
  const html = await res.text();
  expect(html).toContain(ru.team.title);
  expect(html).toContain(ru.team.loading);
  expect(html).toContain(IOS_STORE);
  for (const s of [VALID, TEAM_NAME, HIDDEN_NICK, 'Ставрополь']) expect(html, s).not.toContain(s);
  expect(await previewRequests()).toHaveLength(0);
});

test('годный код во фрагменте — превью без людей и магазины; код — в теле POST и заголовком к API', async ({
  page,
}) => {
  await mock.invite(VALID, preview());
  await page.setExtraHTTPHeaders({ [CDN_HEADER]: GUEST_IP });
  const handler = handlerResponse(page);
  const res = await page.goto(`/t/${SLUG}#invite=${VALID}`);
  expect(res?.status()).toBe(200);
  expectPrivateHeaders(res);
  // сервер страницы кода не получил: в его HTML нет ни кода, ни команды
  const html = (await res?.text()) ?? '';
  for (const s of [VALID, TEAM_NAME, HIDDEN_NICK]) expect(html, s).not.toContain(s);

  await expect(page.getByRole('heading', { level: 1 })).toHaveText(TEAM_NAME);
  await expect(page).toHaveTitle(ru.team.title);
  await expect(page.getByText('Ставрополь', { exact: true })).toBeVisible();
  await expect(page.getByText('7×7', { exact: true })).toBeVisible();
  await expect(page.getByText('9 игроков', { exact: true })).toBeVisible();
  await expect(page.getByText('18+', { exact: true })).toBeVisible();
  await expect(page.getByText(ru.team.mode.request)).toBeVisible();
  await expectStores(page);
  await expectNoindexMeta(page);
  // кнопки «Открыть в приложении» нет (R11): ссылки — только магазины
  expect(await page.locator('main a').count()).toBe(2);
  expect(await page.content()).not.toContain(HIDDEN_NICK);

  // запрос браузера к обработчику: POST, код — в теле, не в адресе; ответ — no-store, без кода и людей
  const hr = await handler;
  expect(hr.request().method()).toBe('POST');
  expect(hr.url()).not.toContain(VALID);
  expect(hr.request().postDataJSON()).toStrictEqual({ code: VALID });
  expect(hr.status()).toBe(200);
  expect(hr.headers()['cache-control']).toBe('no-store');
  const body = await hr.text();
  expect(body).not.toContain(VALID);
  expect(body).not.toContain(HIDDEN_NICK);

  // запрос обработчика к API: код — только заголовком, BFF-заголовки на месте
  const seen = await previewRequests();
  expect(seen).toHaveLength(1);
  expect(seen[0]!.path).toBe(PREVIEW_PATH);
  expect(seen[0]!.headers['x-wf-invite-code']).toBe(VALID);
  expect(seen[0]!.headers['x-wf-bff-secret']).toBe(BFF_SECRET);
  expect(seen[0]!.headers['x-wf-client-ip']).toBe(GUEST_IP);
  expect(seen[0]!.headers['accept-language']).toBe('ru');
  for (const r of await mock.requests()) expect(r.path).not.toContain(VALID);
});

test('недействительный код (404 teams.invite_invalid) — «Ссылка недействительна», страница 200', async ({
  page,
}) => {
  const handler = handlerResponse(page);
  const res = await page.goto(`/t/${SLUG}#invite=${REVOKED}`);
  // сервер кода не видит — статус страницы 200 (осознанная цена кода во фрагменте)
  expect(res?.status()).toBe(200);
  expectPrivateHeaders(res);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(ru.team.invalid.title);
  await expect(page.getByText(ru.team.invalid.text)).toBeVisible();
  expect((await handler).status()).toBe(404);
  expect(await previewRequests()).toHaveLength(1);
});

test('код другой формы во фрагменте — «Ссылка недействительна» без запроса к API', async ({
  page,
}) => {
  for (const bad of ['', VALID.slice(1), `${VALID}A`, `${VALID.slice(1)}%2B`]) {
    await page.goto(`/t/${SLUG}#invite=${bad}`);
    await expect(page.getByRole('heading', { level: 1 }), bad).toHaveText(ru.team.invalid.title);
  }
  expect(await previewRequests()).toHaveLength(0);
});

test('без кода — «Откройте приложение» без данных команды и кнопки магазинов', async ({ page }) => {
  const res = await page.goto(`/t/${SLUG}`);
  expect(res?.status()).toBe(200);
  expectPrivateHeaders(res);
  await expect(page).toHaveTitle(ru.team.title);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(ru.team.noCode.title);
  await expectStores(page);
  await expectNoindexMeta(page);
  expect(await previewRequests()).toHaveLength(0);
});

test('код в query (?invite=<годный>) не читается — «Откройте приложение», API не вызван', async ({
  page,
}) => {
  await mock.invite(VALID, preview());
  const res = await page.goto(`/t/${SLUG}?invite=${VALID}`);
  expect(res?.status()).toBe(200);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(ru.team.noCode.title);
  expect(await page.content()).not.toContain(TEAM_NAME);
  expect(await previewRequests()).toHaveLength(0);
});

test('сбой API превью — 502 обработчика, общий текст ошибки; «Повторить» показывает превью', async ({
  page,
}) => {
  await mock.invite(FAILING, { status: 500 });
  const handler = handlerResponse(page);
  await page.goto(`/t/${SLUG}#invite=${FAILING}`);
  expect((await handler).status()).toBe(502);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(ru.team.error.title);
  await expect(page.getByText(ru.team.error.text)).toBeVisible();

  await mock.invite(FAILING, preview());
  await page.getByRole('button', { name: ru.team.error.retry }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(TEAM_NAME);
  expect(await previewRequests()).toHaveLength(2);
});

test('обработчик превью — только POST, тело без годного кода — 404 без запроса к API', async ({
  request,
}) => {
  expect((await request.get(HANDLER)).status()).toBe(405);
  const res = await request.post(HANDLER, { data: { code: VALID.slice(1) } });
  expect(res.status()).toBe(404);
  expect(res.headers()['cache-control']).toBe('no-store');
  expect(await previewRequests()).toHaveLength(0);
});

test('в выводе сервера Next нет кодов ссылок и IP гостя', async () => {
  // сбой сценария выше записан — значит, лог читается тот, что нужно; строка идёт в файл через пайп
  // e2e/next-prod.ts и может прийти после ответа обработчика — ждём её, а не читаем файл один раз
  await expect
    .poll(() => readFileSync(CARD_LOG, 'utf8'))
    .toContain('teams: превью приглашения — ответ API 500');
  const log = readFileSync(CARD_LOG, 'utf8');
  expect(log).toContain('Next.js');
  for (const s of [VALID, REVOKED, FAILING, SLUG, GUEST_IP, HIDDEN_NICK]) {
    expect(log, s).not.toContain(s);
  }
});
