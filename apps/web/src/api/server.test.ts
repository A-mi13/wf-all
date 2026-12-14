import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';
import { http, server, TEST_API } from '../test/server';

// server.ts — только для серверного кода: в тесте заглушки server-only и headers() из next/headers.
vi.mock('server-only', () => ({}));
const incoming = { current: new Headers() };
vi.mock('next/headers', () => ({ headers: async () => incoming.current }));

const { apiServer } = await import('./server');

const card = {
  nickname: 'kosta_10',
  via_old_nickname: false,
  avatar: null,
  primary_position: 'FWD',
  secondary_position: null,
  claimed_skill: 'amateur_plus',
  effective_skill: 'amateur_plus',
  city: { id: '3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47', slug: 'stavropol', name: 'Ставрополь' },
} as const;

const SECRET = 's'.repeat(40);
const env = {
  WF_API_ORIGIN: TEST_API,
  WEB_BFF_SECRET: SECRET,
  WEB_CLIENT_IP_HEADER: 'CF-Connecting-IP',
};

type Seen = { url: string; headers: Headers };

function capture(status: 200 | 404 = 200) {
  const seen: Seen[] = [];
  server.use(
    http.get('/v1/public/players/{nickname}', ({ request, response }) => {
      seen.push({ url: request.url, headers: request.headers });
      if (status === 200) return response(200).json(card);
      return response('default').json(
        { type: 'about:blank', title: 'Not Found', status, code: 'players.not_found' },
        { status },
      );
    }),
  );
  return seen;
}

beforeEach(() => {
  for (const [k, v] of Object.entries(env)) vi.stubEnv(k, v);
  incoming.current = new Headers();
});
afterEach(() => {
  vi.unstubAllEnvs();
  vi.restoreAllMocks();
});

describe('apiServer.getPublicPlayerCard', () => {
  test('шлёт секрет BFF, IP гостя из заголовка CDN и язык страницы', async () => {
    const seen = capture();
    incoming.current = new Headers({ 'CF-Connecting-IP': '203.0.113.7' });
    const got = await apiServer('en').getPublicPlayerCard('kosta_10');
    expect(got).toEqual({ ok: true, card });
    expect(seen).toHaveLength(1);
    const h = seen[0]!.headers;
    expect(h.get('X-WF-BFF-Secret')).toBe(SECRET);
    expect(h.get('X-WF-Client-IP')).toBe('203.0.113.7');
    expect(h.get('Accept-Language')).toBe('en');
  });

  test('секрет пуст, адреса CDN нет — заголовков BFF нет; X-Forwarded-For гостя не уходит', async () => {
    const seen = capture();
    vi.stubEnv('WEB_BFF_SECRET', '');
    incoming.current = new Headers({ 'X-Forwarded-For': '203.0.113.7' });
    await apiServer('ru').getPublicPlayerCard('kosta_10');
    const h = seen[0]!.headers;
    expect(h.has('X-WF-BFF-Secret')).toBe(false);
    expect(h.has('X-WF-Client-IP')).toBe(false);
    expect(h.has('X-Forwarded-For')).toBe(false);
    expect(h.get('Accept-Language')).toBe('ru');
  });

  test('частный адрес в заголовке CDN — X-WF-Client-IP не ставится', async () => {
    const seen = capture();
    incoming.current = new Headers({ 'CF-Connecting-IP': '10.0.0.5' });
    await apiServer('ru').getPublicPlayerCard('kosta_10');
    expect(seen[0]!.headers.has('X-WF-Client-IP')).toBe(false);
  });

  test("запрос без кэша — cache: 'no-store'", async () => {
    capture();
    const spy = vi.spyOn(globalThis, 'fetch');
    await apiServer('ru').getPublicPlayerCard('kosta_10');
    expect(spy).toHaveBeenCalledTimes(1);
    const init = spy.mock.calls[0]![1];
    expect(init?.cache).toBe('no-store');
    expect(init && 'next' in init).toBe(false);
  });

  test('ник с кириллицей и спецсимволами кодируется в сегменте пути', async () => {
    const seen = capture();
    await apiServer('ru').getPublicPlayerCard('Костя/10?x#y');
    expect(new URL(seen[0]!.url).pathname).toBe(
      '/v1/public/players/' + encodeURIComponent('Костя/10?x#y'),
    );
  });

  test('404 API — {ok: false, status: 404}', async () => {
    capture(404);
    expect(await apiServer('ru').getPublicPlayerCard('ghost')).toEqual({ ok: false, status: 404 });
  });

  test('ник длиннее 64 символов — 404 без запроса к API; ровно 64 кириллицей — запрос идёт', async () => {
    const seen = capture();
    expect(await apiServer('ru').getPublicPlayerCard('я'.repeat(65))).toEqual({
      ok: false,
      status: 404,
    });
    expect(seen).toHaveLength(0);
    // символ вне BMP — одна позиция, а не две UTF-16
    await apiServer('ru').getPublicPlayerCard('⚽'.repeat(32) + '𝔸'.repeat(32));
    await apiServer('ru').getPublicPlayerCard('я'.repeat(64));
    expect(seen).toHaveLength(2);
  });
});

describe('apiServer.getAppMinVersion', () => {
  const version = {
    platform: 'ios',
    min_version: '1.4.0',
    recommended_version: '1.6.2',
    store_url: 'https://apps.apple.com/app/id6740000000',
  } as const;

  test('запрос версий — с платформой, заголовками BFF и без кэша', async () => {
    const seen: Seen[] = [];
    server.use(
      http.get('/v1/app/min-version', ({ request, response }) => {
        seen.push({ url: request.url, headers: request.headers });
        return response(200).json(version);
      }),
    );
    const spy = vi.spyOn(globalThis, 'fetch');
    incoming.current = new Headers({ 'CF-Connecting-IP': '203.0.113.7' });
    expect(await apiServer('ru').getAppMinVersion('ios')).toEqual({ ok: true, version });
    expect(new URL(seen[0]!.url).searchParams.get('platform')).toBe('ios');
    const h = seen[0]!.headers;
    expect(h.get('X-WF-BFF-Secret')).toBe(SECRET);
    expect(h.get('X-WF-Client-IP')).toBe('203.0.113.7');
    expect(h.get('Accept-Language')).toBe('ru');
    expect(spy.mock.calls[0]![1]?.cache).toBe('no-store');
  });

  test('ошибка ручки версий — {ok: false, status}', async () => {
    server.use(
      http.get('/v1/app/min-version', ({ response }) =>
        response('default').json(
          { type: 'about:blank', title: 'Internal Server Error', status: 500, code: 'internal' },
          { status: 500 },
        ),
      ),
    );
    expect(await apiServer('ru').getAppMinVersion('android')).toEqual({ ok: false, status: 500 });
  });
});

describe('apiServer.previewTeamInvite', () => {
  const CODE = 'Qm9vdHN0cmFwLWNvZGUtMQ';
  const preview = {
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
  } as const;

  function capturePreview(status: 200 | 404 = 200) {
    const seen: Seen[] = [];
    server.use(
      http.get('/v1/team-invites/preview', ({ request, response }) => {
        seen.push({ url: request.url, headers: request.headers });
        if (status === 200) return response(200).json(preview);
        return response('default').json(
          { type: 'about:blank', title: 'Not Found', status, code: 'teams.invite_invalid' },
          { status },
        );
      }),
    );
    return seen;
  }

  test('код — только в заголовке X-WF-Invite-Code, не в адресе; заголовки BFF и без кэша', async () => {
    const seen = capturePreview();
    const spy = vi.spyOn(globalThis, 'fetch');
    incoming.current = new Headers({ 'CF-Connecting-IP': '203.0.113.7' });
    expect(await apiServer('ru').previewTeamInvite(CODE)).toEqual({ ok: true, preview });
    expect(seen).toHaveLength(1);
    const url = new URL(seen[0]!.url);
    expect(url.pathname).toBe('/v1/team-invites/preview');
    expect(url.search).toBe('');
    expect(seen[0]!.url).not.toContain(CODE);
    const h = seen[0]!.headers;
    expect(h.get('X-WF-Invite-Code')).toBe(CODE);
    expect(h.get('X-WF-BFF-Secret')).toBe(SECRET);
    expect(h.get('X-WF-Client-IP')).toBe('203.0.113.7');
    expect(h.get('Accept-Language')).toBe('ru');
    const init = spy.mock.calls[0]![1];
    expect(init?.cache).toBe('no-store');
    expect(init && 'next' in init).toBe(false);
  });

  test('404 — {ok: false, status, code} из тела problem', async () => {
    capturePreview(404);
    expect(await apiServer('en').previewTeamInvite(CODE)).toEqual({
      ok: false,
      status: 404,
      code: 'teams.invite_invalid',
    });
  });

  test('тело ошибки не JSON — {ok: false, status} без кода', async () => {
    server.use(
      http.get('/v1/team-invites/preview', () => new Response('bad gateway', { status: 502 })),
    );
    expect(await apiServer('ru').previewTeamInvite(CODE)).toEqual({ ok: false, status: 502 });
  });
});
