import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { CITY_OTHER, CITY_OWN, meOwner } from '../../test/me';
import { openOptions, pick } from '../../test/pick';
import { problem } from '../../test/problem';
import { staffServer } from '../../test/staff';
import {
  adminTeam,
  ARCHIVED_TEAM,
  meModTeams,
  meTeams,
  OTHER_CITY_TEAM,
  PAUSED_TEAM,
  TEAM_ID,
  teamsServer,
} from '../../test/teams';

// «Команды» (спека teams §7.3; план teams 1, Task 11): таблица «Команда · Город · Капитан · Формат · Состав · Статус»;
// вкладки статуса — search-параметр status (без него — «Все»), поиск q и город — в адресе и в запросе; модератору —
// только его города; пусто, ошибка, скелетон; без права — ForbiddenState каркаса.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const ALL = [adminTeam(), OTHER_CITY_TEAM, PAUSED_TEAM, ARCHIVED_TEAM];

const page = () => screen.findByRole('heading', { level: 1, name: 'Команды' });
const table = () => screen.findByRole('table', { name: 'Команды' });
const rows = (t: HTMLElement) => within(t).getAllByRole('row').slice(1);

function setup(me = meTeams, opts: Parameters<typeof teamsServer>[0] = {}, path = '/teams') {
  staffServer();
  const teams = teamsServer({ teams: ALL, ...opts });
  const app = renderApp(path, { me });
  return { ...teams, app, user: userEvent.setup() };
}

describe('таблица', () => {
  test('строки: команда, город, капитан, формат, состав, статус; по умолчанию — все статусы', async () => {
    const { seen } = setup();
    await page();
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(4));
    for (const h of ['Команда', 'Город', 'Капитан', 'Формат', 'Состав', 'Статус'])
      expect(within(t).getByRole('columnheader', { name: h })).toBeInTheDocument();
    const [byki, , paused, archived] = rows(t) as HTMLElement[];
    expect(byki).toHaveTextContent('Быки');
    expect(byki).toHaveTextContent('Ставрополь');
    expect(byki).toHaveTextContent('kosta_10');
    expect(byki).toHaveTextContent('6×6');
    expect(byki).toHaveTextContent('Работает');
    expect(paused).toHaveTextContent('На паузе');
    expect(archived).toHaveTextContent('В архиве');
    // учётка капитана удалена — не псевдоним, а пометка
    expect(archived).toHaveTextContent('Удалённый игрок');
    expect(seen.lists[0]?.has('status')).toBe(false);
  });

  test('вкладки статуса: адрес, запрос и строки', async () => {
    const { seen, app, user } = setup();
    await table();
    const cases = [
      ['Работают', 'active', 2],
      ['На паузе', 'paused', 1],
      ['В архиве', 'archived', 1],
    ] as const;
    for (const [tab, status, n] of cases) {
      await user.click(screen.getByRole('tab', { name: tab }));
      await waitFor(() => expect(app.at()).toBe(`/teams?status=${status}`));
      await waitFor(() => expect(seen.lists.at(-1)?.get('status')).toBe(status));
      const t = await table();
      await waitFor(() => expect(rows(t)).toHaveLength(n));
    }
    await user.click(screen.getByRole('tab', { name: 'Все' }));
    await waitFor(() => expect(app.at()).toBe('/teams'));
    await waitFor(() => expect(seen.lists.at(-1)?.has('status')).toBe(false));
  });

  test('статус из адреса — вкладка и запрос', async () => {
    const { seen } = setup(meTeams, {}, '/teams?status=paused');
    await table();
    await waitFor(() => expect(seen.lists[0]?.get('status')).toBe('paused'));
    expect(screen.getByRole('tab', { name: 'На паузе' })).toHaveAttribute('aria-selected', 'true');
  });

  test('незнакомый статус из адреса — «Все», статус не уходит', async () => {
    const { seen } = setup(meTeams, {}, '/teams?status=deleted');
    await table();
    await waitFor(() => expect(seen.lists[0]?.has('status')).toBe(false));
    expect(screen.getByRole('tab', { name: 'Все' })).toHaveAttribute('aria-selected', 'true');
  });

  test('поиск — q в адресе и запросе; «--» без букв и цифр не уходит', async () => {
    const { seen, app, user } = setup();
    await table();
    const box = screen.getByRole('searchbox', { name: 'Поиск' });
    await user.type(box, 'быки');
    await waitFor(() => expect(app.at()).toBe(`/teams?q=${encodeURIComponent('быки')}`));
    await waitFor(() => expect(seen.lists.at(-1)?.get('q')).toBe('быки'));
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(1));
    await user.clear(box);
    await user.type(box, '--');
    await waitFor(() => expect(seen.lists.at(-1)?.has('q')).toBe(false));
  });

  test('город — фильтр в адресе и в запросе', async () => {
    const { seen, app, user } = setup();
    await table();
    await user.click(screen.getByRole('button', { name: 'Ещё фильтры' }));
    await pick(user, 'Город', /^Пятигорск/);
    await waitFor(() => expect(app.at()).toBe(`/teams?city=${CITY_OTHER}`));
    await waitFor(() => expect(seen.lists.at(-1)?.get('city_id')).toBe(CITY_OTHER));
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(1));
    expect(rows(t)[0]).toHaveTextContent('Машук');
  });

  test('модератор — только его города: в таблице и в фильтре', async () => {
    const { user } = setup(meModTeams, { scope: [CITY_OWN] });
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(3));
    expect(screen.queryByText('Машук')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Ещё фильтры' }));
    await waitFor(async () =>
      expect((await openOptions(user, 'Город')).map((o) => o.value)).toEqual(['', CITY_OWN]),
    );
  });

  test('«Открыть» — карточка команды', async () => {
    const { app, user } = setup(meTeams, { teams: [adminTeam()] });
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(1));
    await user.click(
      within(rows(t)[0] as HTMLElement).getByRole('button', { name: 'Открыть: Быки' }),
    );
    await waitFor(() => expect(app.at()).toBe(`/teams/${TEAM_ID}`));
  });
});

describe('состояния', () => {
  test('скелетон, пока список грузится', async () => {
    let release = () => {};
    const gate = new Promise<void>((r) => (release = r));
    setup(meTeams, { holdList: () => gate });
    await page();
    const status = await screen.findByRole('status');
    expect(status).toHaveTextContent('Загрузка…');
    release();
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(4));
  });

  test('пусто — «Команд нет»', async () => {
    setup(meTeams, { teams: [] });
    expect(await screen.findByText('Команд нет')).toBeInTheDocument();
  });

  test('ошибка — код и «Повторить»', async () => {
    let fail = true;
    const { seen, user } = setup(meTeams, {
      list: () => (fail ? problem(500, 'internal') : undefined),
    });
    expect(await screen.findByText('Не удалось загрузить')).toBeInTheDocument();
    expect(screen.getByText(/500 · internal/)).toBeInTheDocument();
    fail = false;
    const before = seen.lists.length;
    await user.click(screen.getByRole('button', { name: 'Повторить' }));
    await waitFor(() => expect(seen.lists.length).toBeGreaterThan(before));
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(4));
  });

  test('без права — «Нет доступа к разделу», запросов списка нет', async () => {
    const { seen } = setup(meOwner);
    expect(await screen.findByText('Нет доступа к разделу')).toBeInTheDocument();
    expect(seen.lists).toEqual([]);
  });
});
