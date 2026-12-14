// Приглашение в команду /t/[slug]?invite=<код> (спека teams §3.4, §7.4, Р28, R11) на собранном Next с моком API.
// Запуск — конфиг playwright.prod-card.config.ts (второй шаг ./task web:e2e), после карточки игрока; сценарии меняют
// общий мок и идут по порядку, последний читает лог сервера Next.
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
const IOS_STORE = 'https://apps.apple.com/app/id6740000000';
const ANDROID_STORE = 'https://play.google.com/store/apps/details?id=app.wf';

const PREVIEW_PATH = '/v1/team-invites/preview';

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
const versionRequests = async () =>
  (await mock.requests()).filter((r) => r.path.startsWith('/v1/app/'));

function preview(): MockReply {
  const body: TeamInvitePreview = {
    team: {
      name: 'Быки',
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

test.beforeEach(async () => {
  await mock.reset();
  await mock.versions('ios', IOS_STORE);
  await mock.versions('android', ANDROID_STORE);
});

test('годный код — превью без людей и кнопки магазинов; код к API — только заголовком', async ({
  page,
}) => {
  await mock.invite(VALID, preview());
  await page.setExtraHTTPHeaders({ [CDN_HEADER]: GUEST_IP });
  const res = await page.goto(`/t/${SLUG}?invite=${VALID}`);
  expect(res?.status()).toBe(200);
  expectPrivateHeaders(res);

  await expect(page).toHaveTitle(ru.team.title);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Быки');
  await expect(page.getByText('Ставрополь', { exact: true })).toBeVisible();
  await expect(page.getByText('7×7', { exact: true })).toBeVisible();
  await expect(page.getByText('9 игроков', { exact: true })).toBeVisible();
  await expect(page.getByText('18+', { exact: true })).toBeVisible();
  await expect(page.getByText(ru.team.mode.request)).toBeVisible();
  await expectStores(page);
  await expectNoindexMeta(page);
  // кнопки «Открыть в приложении» нет (R11): ссылки — только магазины
  expect(await page.locator('main a').count()).toBe(2);

  const html = (await res?.text()) ?? '';
  expect(html).not.toContain(HIDDEN_NICK);
  expect(await page.content()).not.toContain(HIDDEN_NICK);

  const seen = await previewRequests();
  expect(seen).toHaveLength(1);
  expect(seen[0]!.path).toBe(PREVIEW_PATH);
  expect(seen[0]!.headers['x-wf-invite-code']).toBe(VALID);
  expect(seen[0]!.headers['x-wf-bff-secret']).toBe(BFF_SECRET);
  expect(seen[0]!.headers['x-wf-client-ip']).toBe(GUEST_IP);
  expect(seen[0]!.headers['accept-language']).toBe('ru');
  for (const r of await mock.requests()) expect(r.path).not.toContain(VALID);
});

test('недействительный код (404 teams.invite_invalid) — 404 и текст, ручку версий не зовут', async ({
  page,
}) => {
  const res = await page.goto(`/t/${SLUG}?invite=${REVOKED}`);
  expect(res?.status()).toBe(404);
  expectPrivateHeaders(res);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(ru.team.invalid.title);
  await expect(page.getByText(ru.team.invalid.text)).toBeVisible();
  await expectNoindexMeta(page);
  expect(await previewRequests()).toHaveLength(1);
  expect(await versionRequests()).toHaveLength(0);
});

test('код другой формы — 404 без запроса к API', async ({ request }) => {
  for (const bad of ['', VALID.slice(1), `${VALID}A`, `${VALID.slice(1)}%2B`]) {
    const res = await request.get(`/t/${SLUG}?invite=${bad}`);
    expect(res.status(), bad).toBe(404);
    expect(await res.text()).toContain(ru.team.invalid.title);
  }
  expect(await mock.requests()).toHaveLength(0);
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

test('сбой API превью — 500, страница не выдаёт превью', async ({ request }) => {
  await mock.invite(FAILING, { status: 500 });
  const res = await request.get(`/t/${SLUG}?invite=${FAILING}`);
  expect(res.status()).toBe(500);
  expect(res.headers()['x-robots-tag']).toBe('noindex, nofollow');
  expect(await previewRequests()).toHaveLength(1);
});

test('в выводе сервера Next нет кодов ссылок и IP гостя', async () => {
  const log = readFileSync(CARD_LOG, 'utf8');
  expect(log).toContain('Next.js');
  // сбой предыдущего сценария записан — значит, лог читается тот, что нужно
  expect(log).toContain('teams: превью приглашения — ответ API 500');
  for (const s of [VALID, REVOKED, FAILING, SLUG, GUEST_IP, HIDDEN_NICK]) {
    expect(log, s).not.toContain(s);
  }
});
