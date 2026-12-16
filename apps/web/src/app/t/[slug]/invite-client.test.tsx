import { act, fireEvent, screen } from '@testing-library/react';
import { HttpResponse, http as mswHttp } from 'msw';
import { StrictMode } from 'react';
import { afterEach, expect, test } from 'vitest';
import ru from '../../../../messages/ru.json';
import { renderWithProviders } from '../../../test/render';
import { server } from '../../../test/server';
import { TeamInvite } from './invite-client';

const CODE = 'Qm9vdHN0cmFwLWNvZGUtMQ';
const OTHER = 'T3RoZXItY29kZS0wMDAwMQ';
const ENDPOINT = `${window.location.origin}/api/team-invite-preview`;

const view = {
  team: {
    name: 'Быки',
    city_name: 'Ставрополь',
    primary_format: '7x7',
    active_count: 9,
    min_age: 18,
    max_age: null,
  },
  mode: 'request',
};

type Seen = { url: string; method: string; body: unknown; signal: AbortSignal };

// Обработчик BFF; reply по коду из тела (gate — промис, который тест отпускает сам)
function bff(reply: (code: string) => Response | Promise<Response>) {
  const seen: Seen[] = [];
  server.use(
    mswHttp.post(ENDPOINT, async ({ request }) => {
      const body = (await request.clone().json()) as { code: string };
      seen.push({ url: request.url, method: request.method, body, signal: request.signal });
      return reply(body.code);
    }),
  );
  return seen;
}

function at(path: string) {
  window.history.replaceState(null, '', path);
}

const stores = <nav aria-label="stores-slot">stores</nav>;

afterEach(() => at('/'));

test('годный код во фрагменте — загрузка, затем превью; код — в теле POST, не в адресе', async () => {
  const seen = bff(() => HttpResponse.json(view));
  at(`/t/byki#invite=${CODE}`);
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(screen.getByRole('status')).toHaveTextContent(ru.team.loading);

  expect(await screen.findByRole('heading', { level: 1, name: 'Быки' })).toBeInTheDocument();
  expect(screen.getByText('Ставрополь')).toBeInTheDocument();
  expect(screen.getByText('7×7')).toBeInTheDocument();
  expect(screen.getByText('9 игроков')).toBeInTheDocument();
  expect(screen.getByText('18+')).toBeInTheDocument();
  expect(screen.getByText(ru.team.mode.request)).toBeInTheDocument();
  expect(screen.getByRole('navigation', { name: 'stores-slot' })).toBeInTheDocument();

  expect(seen).toHaveLength(1);
  expect(seen[0]!.method).toBe('POST');
  expect(seen[0]!.url).toBe(ENDPOINT);
  expect(seen[0]!.body).toStrictEqual({ code: CODE });
});

test('без фрагмента — «Откройте приложение» и кнопки магазинов, запроса нет', () => {
  const seen = bff(() => HttpResponse.json(view));
  at('/t/byki');
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(ru.team.noCode.title);
  expect(screen.getByRole('navigation', { name: 'stores-slot' })).toBeInTheDocument();
  expect(seen).toHaveLength(0);
});

test('код в query (?invite=) не читается — «Откройте приложение», запроса нет', () => {
  const seen = bff(() => HttpResponse.json(view));
  at(`/t/byki?invite=${CODE}`);
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(ru.team.noCode.title);
  expect(seen).toHaveLength(0);
});

test('код другой формы — «Ссылка недействительна» без запроса и без кнопок магазинов', () => {
  const seen = bff(() => HttpResponse.json(view));
  at(`/t/byki#invite=${CODE.slice(1)}`);
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(ru.team.invalid.title);
  expect(screen.getByText(ru.team.invalid.text)).toBeInTheDocument();
  expect(screen.queryByRole('navigation', { name: 'stores-slot' })).toBeNull();
  expect(seen).toHaveLength(0);
});

test('обработчик ответил 404 — «Ссылка недействительна»', async () => {
  bff(() => HttpResponse.json({ kind: 'invalid' }, { status: 404 }));
  at(`/t/byki#invite=${CODE}`);
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(
    await screen.findByRole('heading', { level: 1, name: ru.team.invalid.title }),
  ).toBeInTheDocument();
});

test('сбой (502) — общий текст ошибки; «Повторить» — новый запрос и превью', async () => {
  let fail = true;
  const seen = bff(() =>
    fail ? HttpResponse.json({ kind: 'error' }, { status: 502 }) : HttpResponse.json(view),
  );
  at(`/t/byki#invite=${CODE}`);
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(
    await screen.findByRole('heading', { level: 1, name: ru.team.error.title }),
  ).toBeInTheDocument();
  expect(screen.getByText(ru.team.error.text)).toBeInTheDocument();

  fail = false;
  fireEvent.click(screen.getByRole('button', { name: ru.team.error.retry }));
  expect(screen.getByRole('status')).toHaveTextContent(ru.team.loading);
  expect(await screen.findByRole('heading', { level: 1, name: 'Быки' })).toBeInTheDocument();
  expect(seen).toHaveLength(2);
});

test.each([
  ['сеть оборвана', () => HttpResponse.error()],
  ['200 не JSON', () => new HttpResponse('<html>', { status: 200 })],
])('%s — общий текст ошибки', async (_n, reply) => {
  bff(reply);
  at(`/t/byki#invite=${CODE}`);
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(
    await screen.findByRole('heading', { level: 1, name: ru.team.error.title }),
  ).toBeInTheDocument();
});

test('смена фрагмента на открытой странице (hashchange) — перечитывается', async () => {
  bff(() => HttpResponse.json(view));
  at('/t/byki');
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(ru.team.noCode.title);

  await act(async () => {
    window.location.hash = `#invite=${CODE}`;
  });
  expect(await screen.findByRole('heading', { level: 1, name: 'Быки' })).toBeInTheDocument();
});

test('фрагмент сменился, пока шёл запрос, — прошлый отменён, показан ответ по новому коду', async () => {
  let release!: () => void;
  const gate = new Promise<void>((r) => (release = r));
  const seen = bff(async (code) => {
    if (code === CODE) {
      await gate;
      return HttpResponse.json({ ...view, team: { ...view.team, name: 'Старые' } });
    }
    return HttpResponse.json(view);
  });
  at(`/t/byki#invite=${CODE}`);
  renderWithProviders(<TeamInvite stores={stores} />);
  await screen.findByRole('status');
  await act(async () => {
    window.location.hash = `#invite=${OTHER}`;
  });
  expect(await screen.findByRole('heading', { level: 1, name: 'Быки' })).toBeInTheDocument();
  expect(seen[0]!.signal.aborted).toBe(true);
  await act(async () => release());
  expect(screen.queryByText('Старые')).toBeNull();
});

test('превью прошлого кода не показывается, пока грузится новый', async () => {
  let release!: () => void;
  const gate = new Promise<void>((r) => (release = r));
  bff(async (code) => {
    if (code === OTHER) await gate;
    return HttpResponse.json(
      code === CODE ? { ...view, team: { ...view.team, name: 'Старые' } } : view,
    );
  });
  at(`/t/byki#invite=${CODE}`);
  renderWithProviders(<TeamInvite stores={stores} />);
  expect(await screen.findByRole('heading', { level: 1, name: 'Старые' })).toBeInTheDocument();
  await act(async () => {
    window.location.hash = `#invite=${OTHER}`;
  });
  expect(await screen.findByRole('status')).toHaveTextContent(ru.team.loading);
  expect(screen.queryByText('Старые')).toBeNull();
  await act(async () => release());
  expect(await screen.findByRole('heading', { level: 1, name: 'Быки' })).toBeInTheDocument();
});

test('уход со страницы до ответа — запрос отменён', async () => {
  let release!: () => void;
  const gate = new Promise<void>((r) => (release = r));
  const seen = bff(async () => {
    await gate;
    return HttpResponse.json(view);
  });
  at(`/t/byki#invite=${CODE}`);
  const { unmount } = renderWithProviders(<TeamInvite stores={stores} />);
  await act(async () => {});
  expect(seen).toHaveLength(1);
  unmount();
  expect(seen[0]!.signal.aborted).toBe(true);
  release();
});

test('StrictMode (двойной mount) — одно превью, первый запрос отменён', async () => {
  const seen = bff(() => HttpResponse.json(view));
  at(`/t/byki#invite=${CODE}`);
  renderWithProviders(
    <StrictMode>
      <TeamInvite stores={stores} />
    </StrictMode>,
  );
  expect(await screen.findByRole('heading', { level: 1, name: 'Быки' })).toBeInTheDocument();
  expect(seen.filter((s) => !s.signal.aborted)).toHaveLength(1);
});
