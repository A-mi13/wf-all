// Мок публичного API для e2e карточки игрока (план players, R9) и приглашения в команду (план teams 1, Task 12): страница серверная, её запросы к API
// браузерный MSW не видит — Next собранной сборки ходит сюда по WF_API_ORIGIN. Запуск — webServer
// конфига playwright.prod-card.config.ts (`node e2e/mock-api.ts`); тест управляет ответами и читает
// журнал запросов через /__mock/*.
import { createServer, type IncomingMessage, type ServerResponse } from 'node:http';

// Свои порты прогона prod-card: не :3000 (бывает чужой next) и не WF_WEB_PORT основного e2e.
export const MOCK_API_PORT = 3191;
export const MOCK_API = `http://127.0.0.1:${MOCK_API_PORT}`;

export type MockReply =
  { status: 200; body: unknown } | { status: 404 } | { status: 400 } | { status: 500 };

export type MockRequest = { path: string; headers: Record<string, string> };

const CARD_PREFIX = '/v1/public/players/';
const INVITE_PREVIEW = '/v1/team-invites/preview';

const TITLES: Record<number, string> = {
  400: 'Bad Request',
  404: 'Not Found',
  500: 'Internal Server Error',
};

function problem(status: number, code: string) {
  return { type: 'about:blank', title: TITLES[status] ?? 'Error', status, code };
}

function plain(req: IncomingMessage): Record<string, string> {
  const headers: Record<string, string> = {};
  for (const [k, v] of Object.entries(req.headers)) {
    if (typeof v === 'string') headers[k] = v;
  }
  return headers;
}

function send(res: ServerResponse, status: number, body?: unknown, type = 'application/json') {
  res.writeHead(status, { 'Content-Type': type, 'Cache-Control': 'no-store' });
  res.end(body === undefined ? undefined : JSON.stringify(body));
}

async function readJSON(req: IncomingMessage): Promise<unknown> {
  const chunks: Buffer[] = [];
  for await (const c of req) chunks.push(c as Buffer);
  return JSON.parse(Buffer.concat(chunks).toString('utf8') || 'null');
}

function startMock(port: number) {
  // ник (после декодирования, как есть) → ответ; нет записи — 404 players.not_found
  const replies = new Map<string, MockReply>();
  const requests: MockRequest[] = [];
  // ручка версий: платформа → ответ; нет записи — 200 «версии не заведены» (все поля null, как у API)
  const versions = new Map<string, MockReply>();
  // превью приглашения: код из заголовка X-WF-Invite-Code → ответ; нет записи — 404 teams.invite_invalid
  const invites = new Map<string, MockReply>();

  const server = createServer(async (req, res) => {
    const url = new URL(req.url ?? '/', 'http://mock');
    const path = url.pathname;
    try {
      if (path === '/readyz') return send(res, 200, { ok: true });
      if (path === '/__mock/requests' && req.method === 'GET') return send(res, 200, requests);
      if (path === '/__mock' && req.method === 'DELETE') {
        replies.clear();
        versions.clear();
        invites.clear();
        requests.length = 0;
        return send(res, 204);
      }
      if (path.startsWith('/__mock/players/') && req.method === 'PUT') {
        const nick = decodeURIComponent(path.slice('/__mock/players/'.length));
        replies.set(nick, (await readJSON(req)) as MockReply);
        return send(res, 204);
      }
      if (path.startsWith('/__mock/versions/') && req.method === 'PUT') {
        versions.set(path.slice('/__mock/versions/'.length), (await readJSON(req)) as MockReply);
        return send(res, 204);
      }
      if (path.startsWith('/__mock/invites/') && req.method === 'PUT') {
        invites.set(path.slice('/__mock/invites/'.length), (await readJSON(req)) as MockReply);
        return send(res, 204);
      }
      if (path === INVITE_PREVIEW && req.method === 'GET') {
        // путь с query целиком: тест проверяет, что код не ушёл в адрес
        requests.push({ path: `${path}${url.search}`, headers: plain(req) });
        const code = req.headers['x-wf-invite-code'];
        const reply = (typeof code === 'string' && invites.get(code)) || { status: 404 };
        if (reply.status === 200) return send(res, 200, reply.body);
        const problemCode = {
          404: 'teams.invite_invalid',
          400: 'validation.failed',
          500: 'internal',
        }[reply.status];
        return send(
          res,
          reply.status,
          problem(reply.status, problemCode),
          'application/problem+json',
        );
      }
      if (path === '/v1/app/min-version' && req.method === 'GET') {
        requests.push({ path: `${path}${url.search}`, headers: plain(req) });
        const platform = url.searchParams.get('platform') ?? '';
        const reply = versions.get(platform) ?? {
          status: 200,
          body: { platform, min_version: null, recommended_version: null, store_url: null },
        };
        if (reply.status === 200) return send(res, 200, reply.body);
        return send(
          res,
          reply.status,
          problem(reply.status, 'internal'),
          'application/problem+json',
        );
      }
      if (path.startsWith(CARD_PREFIX) && req.method === 'GET') {
        requests.push({ path, headers: plain(req) });
        const nick = decodeURIComponent(path.slice(CARD_PREFIX.length));
        const reply = replies.get(nick) ?? { status: 404 };
        if (reply.status === 200) return send(res, 200, reply.body);
        const code = { 404: 'players.not_found', 400: 'validation.failed', 500: 'internal' }[
          reply.status
        ];
        return send(res, reply.status, problem(reply.status, code), 'application/problem+json');
      }
      return send(res, 404, problem(404, 'http.not_found'), 'application/problem+json');
    } catch {
      return send(res, 500, problem(500, 'internal'), 'application/problem+json');
    }
  });
  server.listen(port, '127.0.0.1');
}

if (import.meta.main) startMock(MOCK_API_PORT);
