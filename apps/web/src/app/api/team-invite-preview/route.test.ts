import { HttpResponse, http as mswHttp } from 'msw';
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { server, TEST_API } from '../../../test/server';

// Обработчик превью приглашения — серверный код: заглушки server-only, headers() и локали next-intl.
vi.mock('server-only', () => ({}));
const incoming = { current: new Headers() };
vi.mock('next/headers', () => ({ headers: async () => incoming.current }));
const locale = { current: 'ru' };
vi.mock('next-intl/server', () => ({ getLocale: async () => locale.current }));

const route = await import('./route');

const CODE = 'Qm9vdHN0cmFwLWNvZGUtMQ';
const HIDDEN_NICK = 'captain_nick_77';
const PREVIEW = `${TEST_API}/v1/team-invites/preview`;

const preview = {
  team: {
    name: 'Быки',
    display_name: 'Быки Ставрополь',
    city_name: 'Ставрополь',
    primary_format: '7x7',
    active_count: 9,
    min_age: 18,
    max_age: null,
    // поле вне контракта с ником: в ответ обработчика не попадает
    captain: { nickname: HIDDEN_NICK },
  },
  mode: 'request',
  valid: true,
};

type Seen = { url: string; headers: Headers };

function api(reply: () => Response) {
  const seen: Seen[] = [];
  server.use(
    mswHttp.get(PREVIEW, ({ request }) => {
      seen.push({ url: request.url, headers: request.headers });
      return reply();
    }),
  );
  return seen;
}

const problem = (status: number, code: string) =>
  HttpResponse.json(
    { type: 'about:blank', title: 'Error', status, code },
    { status, headers: { 'Content-Type': 'application/problem+json' } },
  );

const post = (body: BodyInit | null) =>
  route.POST(
    new Request('http://web.test/api/team-invite-preview', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body,
    }),
  );

beforeEach(() => {
  vi.stubEnv('WF_API_ORIGIN', TEST_API);
  vi.stubEnv('WEB_BFF_SECRET', 's'.repeat(40));
  vi.stubEnv('WEB_CLIENT_IP_HEADER', 'CF-Connecting-IP');
  incoming.current = new Headers();
  locale.current = 'ru';
});
afterEach(() => {
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
});

describe('POST /api/team-invite-preview', () => {
  test('годный код — 200, только поля экрана; код к API — заголовком, не в адресе; no-store', async () => {
    const seen = api(() => HttpResponse.json(preview));
    incoming.current = new Headers({ 'CF-Connecting-IP': '203.0.113.7' });
    locale.current = 'en';
    const res = await post(JSON.stringify({ code: CODE }));

    expect(res.status).toBe(200);
    expect(res.headers.get('Cache-Control')).toBe('no-store');
    const text = await res.text();
    expect(JSON.parse(text)).toStrictEqual({
      team: {
        name: 'Быки',
        city_name: 'Ставрополь',
        primary_format: '7x7',
        active_count: 9,
        min_age: 18,
        max_age: null,
      },
      mode: 'request',
    });
    expect(text).not.toContain(CODE);
    expect(text).not.toContain(HIDDEN_NICK);

    expect(seen).toHaveLength(1);
    const url = new URL(seen[0]!.url);
    expect(url.pathname).toBe('/v1/team-invites/preview');
    expect(url.search).toBe('');
    expect(seen[0]!.url).not.toContain(CODE);
    expect(seen[0]!.headers.get('X-WF-Invite-Code')).toBe(CODE);
    expect(seen[0]!.headers.get('X-WF-Client-IP')).toBe('203.0.113.7');
    expect(seen[0]!.headers.get('Accept-Language')).toBe('en');
  });

  test.each([
    ['код другой формы', JSON.stringify({ code: CODE.slice(1) })],
    ['код не строка', JSON.stringify({ code: [CODE] })],
    ['кода нет', JSON.stringify({})],
    ['тело — не объект', JSON.stringify(CODE)],
    ['тело — не JSON', `code=${CODE}`],
    ['пустое тело', null],
  ])('%s — 404 без запроса к API, no-store', async (_n, body) => {
    const seen = api(() => HttpResponse.json(preview));
    const res = await post(body);
    expect(res.status).toBe(404);
    expect(res.headers.get('Cache-Control')).toBe('no-store');
    expect(await res.text()).not.toContain(CODE);
    expect(seen).toHaveLength(0);
  });

  test('API: 404 teams.invite_invalid — 404, no-store', async () => {
    api(() => problem(404, 'teams.invite_invalid'));
    const res = await post(JSON.stringify({ code: CODE }));
    expect(res.status).toBe(404);
    expect(res.headers.get('Cache-Control')).toBe('no-store');
  });

  test.each([
    ['500', () => problem(500, 'internal')],
    ['429', () => problem(429, 'ratelimit.exceeded')],
    ['404 с другим кодом', () => problem(404, 'http.not_found')],
    ['сеть до API оборвана', () => HttpResponse.error()],
    ['200 не JSON', () => new HttpResponse('oops', { status: 200 })],
  ])('API: %s — 502 сбой; код не в ответе и не в логе', async (_n, reply) => {
    api(reply);
    const log = vi.spyOn(console, 'error').mockImplementation(() => {});
    const res = await post(JSON.stringify({ code: CODE }));
    expect(res.status).toBe(502);
    expect(res.headers.get('Cache-Control')).toBe('no-store');
    expect(await res.text()).not.toContain(CODE);
    expect(log).toHaveBeenCalled();
    expect(JSON.stringify(log.mock.calls)).not.toContain(CODE);
  });

  test('только POST: GET не объявлен (Next ответит 405)', () => {
    expect(Object.keys(route)).not.toContain('GET');
  });
});
