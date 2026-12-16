import { screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { CITY_OWN } from '../../test/me';
import { staffServer } from '../../test/staff';
import {
  adminTeam,
  ARCHIVED_TEAM,
  ARCHIVED_TEAM_ID,
  meModTeams,
  meSupportTeams,
  meTeams,
  OTHER_CITY_TEAM,
  OTHER_TEAM_ID,
  PAUSED_TEAM,
  PAUSED_TEAM_ID,
  TEAM_ID,
  teamsServer,
} from '../../test/teams';

// Карточка команды (спека teams §7.3, R16, R21; план teams 1, Task 11): поля, состав целиком (скрытый — пометкой
// «Удаляет аккаунт»), история адресов (slug, R16), открытые обращения числом; действия — только при can_moderate
// сервера; 404, чужой город модератора и id не uuid — «Команда не найдена или вне ваших городов».

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

function setup(me = meTeams, opts: Parameters<typeof teamsServer>[0] = {}, id = TEAM_ID) {
  staffServer();
  const teams = teamsServer(opts);
  const app = renderApp(`/teams/${id}`, { me });
  return { ...teams, app };
}

const heading = (name = 'Быки') => screen.findByRole('heading', { level: 1, name });
const region = (name: string) => screen.getByRole('region', { name });
const actions = () => screen.queryByRole('region', { name: 'Действия модератора' });

describe('карточка', () => {
  test('поля: статус, адрес, формат, лимит, возраст, цвета, описание, капитан', async () => {
    setup();
    await heading();
    const fields = region('Команда');
    expect(within(fields).getByText('Работает')).toBeInTheDocument();
    expect(fields).toHaveTextContent('stavropol-byki');
    expect(fields).toHaveTextContent('6×6');
    expect(fields).toHaveTextContent('3 из 14');
    expect(fields).toHaveTextContent('от 18');
    expect(fields).toHaveTextContent('Красный и белый');
    expect(fields).toHaveTextContent('Играем по средам на «Динамо», ищем вратаря');
    expect(fields).toHaveTextContent('kosta_10');
  });

  test('состав: ник, роль, позиция, номер; скрытый — с пометкой «Удаляет аккаунт»', async () => {
    setup();
    await heading();
    const roster = within(region('Состав')).getByRole('table', { name: 'Состав' });
    const lines = within(roster).getAllByRole('row').slice(1);
    expect(lines).toHaveLength(4);
    const [captain, gk, vice, hidden] = lines as HTMLElement[];
    expect(captain).toHaveTextContent('kosta_10');
    expect(captain).toHaveTextContent('Капитан');
    expect(captain).toHaveTextContent('Полузащитник');
    expect(captain).toHaveTextContent('10');
    expect(gk).toHaveTextContent('Вратарь');
    expect(vice).toHaveTextContent('Вице-капитан');
    expect(hidden).toHaveTextContent('roma_fwd');
    expect(hidden).toHaveTextContent('Удаляет аккаунт');
    expect(captain).not.toHaveTextContent('Удаляет аккаунт');
  });

  test('история адресов — все slug с датами, текущий первым', async () => {
    setup();
    await heading();
    const items = within(region('История адресов')).getAllByRole('listitem');
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent('stavropol-byki');
    expect(items[0]).toHaveTextContent('Текущий');
    expect(items[1]).toHaveTextContent('stavropol-telcy');
    expect(items[1]).not.toHaveTextContent('Текущий');
  });

  test('открытые обращения — числом; ссылка-приглашение — есть или нет', async () => {
    setup();
    await heading();
    const open = region('Открытые обращения');
    expect(open).toHaveTextContent('Заявки2');
    expect(open).toHaveTextContent('Приглашения1');
    expect(open).toHaveTextContent('Ссылка-приглашениеДействует');
  });

  test('на паузе — причина паузы', async () => {
    setup(meTeams, { teams: [PAUSED_TEAM] }, PAUSED_TEAM_ID);
    await heading('Сокол');
    expect(region('Команда')).toHaveTextContent('Капитан заблокирован');
  });

  test('в архиве — причина, состав пуст, «В архив» нет', async () => {
    setup(meTeams, { teams: [ARCHIVED_TEAM] }, ARCHIVED_TEAM_ID);
    await heading('Старт');
    expect(region('Команда')).toHaveTextContent('Капитан распустил');
    expect(region('Состав')).toHaveTextContent('В составе никого нет');
    expect(region('Команда')).toHaveTextContent('Удалённый игрок');
    expect(screen.queryByRole('button', { name: 'В архив' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Переименовать' })).toBeInTheDocument();
  });

  test('без описания — «Очистить описание» нет', async () => {
    setup(meTeams, { teams: [adminTeam({ description: null })] });
    await heading();
    expect(region('Команда')).toHaveTextContent('не указано');
    expect(screen.queryByRole('button', { name: 'Очистить описание' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Переименовать' })).toBeInTheDocument();
  });
});

describe('действия', () => {
  test('can_moderate — три действия', async () => {
    setup();
    await heading();
    const bar = actions();
    expect(bar).not.toBeNull();
    for (const name of ['Очистить описание', 'Переименовать', 'В архив'])
      expect(within(bar as HTMLElement).getByRole('button', { name })).toBeInTheDocument();
  });

  test('без can_moderate — действий нет (даже у владельца с правом)', async () => {
    setup(meTeams, { teams: [adminTeam({ can_moderate: false })] });
    await heading();
    expect(actions()).toBeNull();
    expect(screen.queryByRole('button', { name: 'Очистить описание' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Переименовать' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'В архив' })).toBeNull();
  });

  test('поддержка: сервер не дал can_moderate — карточка без действий', async () => {
    setup(meSupportTeams, { teams: [adminTeam({ can_moderate: false })] });
    await heading();
    expect(region('Состав')).toBeInTheDocument();
    expect(actions()).toBeNull();
  });
});

describe('ответы', () => {
  test('404 — «Команда не найдена или вне ваших городов»', async () => {
    setup(meTeams, { teams: [] });
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Команда не найдена или вне ваших городов',
      }),
    ).toBeInTheDocument();
  });

  test('модератору чужой город — тот же 404', async () => {
    setup(meModTeams, { teams: [OTHER_CITY_TEAM], scope: [CITY_OWN] }, OTHER_TEAM_ID);
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Команда не найдена или вне ваших городов',
      }),
    ).toBeInTheDocument();
  });

  test('id не uuid — «не найдена» без запроса', async () => {
    const { seen } = setup(meTeams, {}, 'not-a-uuid');
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Команда не найдена или вне ваших городов',
      }),
    ).toBeInTheDocument();
    await waitFor(() => expect(seen.cards).toEqual([]));
  });
});
