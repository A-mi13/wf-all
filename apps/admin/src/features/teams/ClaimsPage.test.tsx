import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import type { Me } from '../../app/permissions';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { CITY_OWN } from '../../test/me';
import { pick } from '../../test/pick';
import { staffServer } from '../../test/staff';
import {
  adminTeam,
  meModNoDecide,
  meModTeams,
  meTeams,
  OTHER_CITY_TEAM,
  PAUSED_TEAM,
  PAUSED_TEAM_ID,
  TEAM_ID,
  teamsServer,
} from '../../test/teams';
import {
  adminClaim,
  claimsServer,
  OTHER_CITY_CLAIM,
  PAUSED_CLAIM,
  REJECTED_CLAIM,
} from '../../test/teamsClaims';

// «Запросы капитанства» (спека teams §7.3; план teams 2, Task 10): раздел «Команд» /teams/claims — ссылки-вкладки
// «Команды» / «Запросы капитанства»; таблица «Команда · Заявитель · Основание · Причина · Создан» по
// listCaptaincyClaims, статус — чипы (по умолчанию pending, в адрес не пишется), город — как в таблице команд;
// строка и название команды открывают карточку, где решают.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const ALL_CLAIMS = [adminClaim(), OTHER_CITY_CLAIM, PAUSED_CLAIM, REJECTED_CLAIM];

function setup(
  me: Me = meTeams,
  opts: Parameters<typeof claimsServer>[0] = {},
  path = '/teams/claims',
) {
  staffServer();
  const scoped = me.permissions['teams.teams.read'] === 'scoped' ? [CITY_OWN] : undefined;
  const teams = teamsServer({ teams: [adminTeam(), OTHER_CITY_TEAM, PAUSED_TEAM], scope: scoped });
  const claims = claimsServer({ claims: ALL_CLAIMS, scope: scoped, ...opts });
  const app = renderApp(path, { me });
  return { teams, claims, app, user: userEvent.setup() };
}

const page = () => screen.findByRole('heading', { level: 1, name: 'Запросы капитанства' });
const table = () => screen.findByRole('table', { name: 'Запросы капитанства' });
const rows = (t: HTMLElement) => within(t).getAllByRole('row').slice(1);
const sections = () => screen.getByRole('navigation', { name: 'Разделы «Команд»' });

describe('таблица', () => {
  test('ожидающие по умолчанию: команда, заявитель и роль, основание, причина; старые первыми', async () => {
    const { claims } = setup();
    await page();
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(3));
    const [first, second, third] = rows(t) as HTMLElement[];
    expect(first).toHaveTextContent('Машук Пятигорск');
    expect(second).toHaveTextContent('Быки Ставрополь');
    expect(second).toHaveTextContent('lesha.def');
    expect(second).toHaveTextContent('Вице-капитан');
    expect(second).toHaveTextContent('Капитан не заходил больше 60 дней');
    expect(second).toHaveTextContent('Капитан не отвечает');
    expect(third).toHaveTextContent('Команда на паузе из-за капитана');
    for (const h of ['Команда', 'Заявитель', 'Основание', 'Причина', 'Создан'])
      expect(within(t).getByRole('columnheader', { name: h })).toBeInTheDocument();
    expect(claims.seen.lists[0]?.get('status')).toBe('pending');
    expect(claims.seen.lists[0]?.has('team_id')).toBe(false);
  });

  test('чип статуса — в адресе и в запросе', async () => {
    const { claims, app, user } = setup();
    await page();
    await user.click(await screen.findByRole('button', { name: 'Отклонённые' }));
    await waitFor(() => expect(app.at()).toBe('/teams/claims?status=rejected'));
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(1));
    expect(rows(t)[0]).toHaveTextContent('dima_gk');
    expect(claims.seen.lists.at(-1)?.get('status')).toBe('rejected');
  });

  test('город — в адресе и в запросе', async () => {
    const { claims, app, user } = setup();
    await page();
    await table();
    await user.click(screen.getByRole('button', { name: 'Ещё фильтры' }));
    await pick(user, 'Город', /^Ставрополь/);
    await waitFor(() => expect(app.at()).toBe(`/teams/claims?city=${CITY_OWN}`));
    await waitFor(() => expect(claims.seen.lists.at(-1)?.get('city_id')).toBe(CITY_OWN));
  });

  test('строка открывает карточку команды; название — тоже', async () => {
    const { app, user } = setup();
    await page();
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(3));
    await user.click(rows(t)[2] as HTMLElement);
    await waitFor(() => expect(app.at()).toBe(`/teams/${PAUSED_TEAM_ID}`));
    expect(await screen.findByRole('heading', { level: 1, name: 'Сокол' })).toBeInTheDocument();
  });

  test('название команды — ссылка на карточку', async () => {
    const { app, user } = setup();
    await page();
    const t = await table();
    await user.click(await within(t).findByRole('button', { name: 'Быки Ставрополь' }));
    await waitFor(() => expect(app.at()).toBe(`/teams/${TEAM_ID}`));
  });

  test('пусто — «Открытых запросов нет»', async () => {
    setup(meTeams, { claims: [] });
    await page();
    expect(await screen.findByText('Открытых запросов нет')).toBeInTheDocument();
  });
});

describe('разделы', () => {
  test('ссылки-вкладки: «Запросы капитанства» текущая; «Команды» ведёт в таблицу команд', async () => {
    const { app, user } = setup();
    await page();
    const nav = sections();
    expect(within(nav).getByRole('link', { name: 'Запросы капитанства' })).toHaveAttribute(
      'aria-current',
      'page',
    );
    // /teams — префикс /teams/claims: роутер не должен счесть «Команды» текущей
    expect(within(nav).getByRole('link', { name: 'Команды' })).not.toHaveAttribute('aria-current');
    await user.click(within(nav).getByRole('link', { name: 'Команды' }));
    await waitFor(() => expect(app.at()).toBe('/teams'));
    expect(await screen.findByRole('heading', { level: 1, name: 'Команды' })).toBeInTheDocument();
    expect(within(sections()).getByRole('link', { name: 'Команды' })).toHaveAttribute(
      'aria-current',
      'page',
    );
  });

  test('с таблицы команд — на запросы', async () => {
    const { app, user } = setup(meTeams, {}, '/teams');
    await screen.findByRole('heading', { level: 1, name: 'Команды' });
    await user.click(within(sections()).getByRole('link', { name: 'Запросы капитанства' }));
    await waitFor(() => expect(app.at()).toBe('/teams/claims'));
    await page();
  });
});

describe('права', () => {
  test('модератор: только свои города; из строки в карточку — решения есть', async () => {
    const { user } = setup(meModTeams);
    await page();
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(2));
    expect(t).not.toHaveTextContent('Машук');
    await user.click(rows(t)[0] as HTMLElement);
    const b = await screen.findByRole('region', { name: 'Запрос капитанства' });
    expect(within(b).getByRole('button', { name: 'Одобрить' })).toBeInTheDocument();
  });

  test('модератор без decide: в карточке запрос виден, кнопок нет', async () => {
    const { user } = setup(meModNoDecide);
    await page();
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(2));
    await user.click(rows(t)[0] as HTMLElement);
    const b = await screen.findByRole('region', { name: 'Запрос капитанства' });
    expect(b).toHaveTextContent('lesha.def');
    expect(within(b).queryByRole('button')).toBeNull();
  });
});
