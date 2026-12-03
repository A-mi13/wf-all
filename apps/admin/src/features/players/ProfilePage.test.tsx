import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import type { Me } from '../../app/permissions';
import { reauthBus } from '../../app/reauth';
import { renderApp, storageDump } from '../../test/app';
import { pick } from '../../test/pick';
import {
  meProfiles,
  meProfilesReadOnly,
  PROFILE_ID,
  playerProfile,
  playersServer,
} from '../../test/players';
import { problem } from '../../test/problem';
import { sectionsServer } from '../../test/sections';

// Профиль игрока (спека players §7.3; план players Task 8): страница /players/:userId открывается только после
// причины — без неё запроса нет, страница показывает диалог; причина — заголовком X-WF-Access-Reason в
// percent-encoding, каждое открытие — запись в журнале; 404 — «не найден или вне ваших городов»; «Очистить поле…» —
// только с players.profiles.moderate в городе игрока; журнал согласий — таблица.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const PATH = `/players/${PROFILE_ID}`;
const REASON = 'обращение 4812';

function setup(me: Me = meProfiles, opts: Parameters<typeof playersServer>[0] = {}) {
  sectionsServer();
  const players = playersServer(opts);
  const app = renderApp(PATH, { me });
  return { ...players, app, user: userEvent.setup() };
}

const gate = () => screen.findByRole('dialog', { name: 'Причина просмотра профиля' });

async function giveReason(reason = REASON) {
  const d = await gate();
  fireEvent.change(within(d).getByLabelText('Причина просмотра'), { target: { value: reason } });
  fireEvent.click(within(d).getByRole('button', { name: 'Открыть профиль' }));
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'kosta_10' });

describe('причина', () => {
  test('без причины — только диалог, запроса профиля нет', async () => {
    const { seen } = setup();
    await gate();
    // запрос мог бы уйти по эффекту — ждём лишний тик
    await act(() => new Promise((r) => setTimeout(r, 50)));
    expect(seen.profiles).toHaveLength(0);
    expect(screen.queryByRole('heading', { level: 1, name: 'kosta_10' })).toBeNull();
  });

  test('с причиной — заголовок X-WF-Access-Reason в percent-encoding, профиль на странице', async () => {
    const { seen } = setup();
    // безопасный невидимый срезается, как у причины поиска
    await giveReason('обраще\u200Bние 4812');
    await heading();
    expect(seen.profiles).toEqual([{ userId: PROFILE_ID, reason: encodeURIComponent(REASON) }]);
    expect(screen.queryByRole('dialog', { name: 'Причина просмотра профиля' })).toBeNull();
    expect(screen.getByText('Костя')).toBeInTheDocument();
    expect(screen.getByText('Полузащитник')).toBeInTheDocument();
    expect(screen.getByText('Играю до последнего свистка')).toBeInTheDocument();
    expect(screen.getByText(/^Публичен с /)).toBeInTheDocument();
  });

  test('короткая причина — ошибка поля, запроса нет', async () => {
    const { seen } = setup();
    await giveReason('аб');
    expect(await within(await gate()).findByText('Слишком короткое значение')).toBeInTheDocument();
    expect(seen.profiles).toHaveLength(0);
  });

  test('закрыли диалог без причины — не тупик: «Указать причину» открывает его снова', async () => {
    const { seen, user } = setup();
    const d = await gate();
    await user.click(within(d).getByRole('button', { name: 'Закрыть' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    // фокус не на body (WCAG 2.4.3; ревью T8 m2) — на кнопку, которая открывает диалог снова
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Указать причину' })),
    );
    await user.click(screen.getByRole('button', { name: 'Указать причину' }));
    await gate();
    expect(seen.profiles).toHaveLength(0);
  });

  test('после причины фокус — на заголовке профиля, не на body', async () => {
    setup();
    await giveReason();
    const h1 = await heading();
    await waitFor(() => expect(document.activeElement).toBe(h1));
  });

  test('закрыли, открыли снова и указали причину — фокус на заголовке профиля', async () => {
    const { user } = setup();
    await gate();
    await user.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await user.click(screen.getByRole('button', { name: 'Указать причину' }));
    await giveReason();
    const h1 = await heading();
    await waitFor(() => expect(document.activeElement).toBe(h1));
  });

  test('фокус окна и сеть — второго чтения нет; причина не в адресе и storage', async () => {
    const { seen, app } = setup();
    await giveReason();
    await heading();
    act(() => {
      fireEvent.focus(window);
      window.dispatchEvent(new Event('offline'));
      window.dispatchEvent(new Event('online'));
    });
    await act(() => new Promise((r) => setTimeout(r, 50)));
    expect(seen.profiles).toHaveLength(1);
    expect(app.at()).toBe(PATH);
    expect(storageDump()).not.toContain('4812');
    expect(storageDump()).not.toContain('Костя');
  });
});

describe('ответы', () => {
  test('404 — «Игрок не найден или вне ваших городов»', async () => {
    setup(meProfiles, { profiles: [] });
    await giveReason();
    expect(
      await screen.findByRole('heading', { name: 'Игрок не найден или вне ваших городов' }),
    ).toBeInTheDocument();
  });

  test('id не uuid — «не найден» без диалога и запроса', async () => {
    sectionsServer();
    const { seen } = playersServer();
    renderApp('/players/not-a-uuid', { me: meProfiles });
    expect(
      await screen.findByRole('heading', { name: 'Игрок не найден или вне ваших городов' }),
    ).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(seen.profiles).toHaveLength(0);
  });

  test('журнал согласий — дата, действие, версия, поля подписями', async () => {
    setup(meProfiles, {
      profiles: [
        playerProfile({
          consents: [
            {
              action: 'revoked',
              consent_version: null,
              public_fields: [],
              client_kind: 'web',
              created_at: '2026-12-02T09:00:00Z',
            },
            {
              action: 'granted',
              consent_version: '2026-12-01',
              public_fields: ['display_name', 'shirt_number'],
              client_kind: 'mobile',
              created_at: '2026-12-01T18:40:00Z',
            },
          ],
        }),
      ],
    });
    await giveReason();
    const table = await screen.findByRole('table', { name: 'Журнал согласий' });
    const rows = within(table).getAllByRole('row');
    // шапка + две записи
    expect(rows).toHaveLength(3);
    expect(within(rows[0]!).getByText('Действие')).toBeInTheDocument();
    expect(within(rows[1]!).getByText('Отозвал согласие')).toBeInTheDocument();
    expect(within(rows[2]!).getByText('Дал согласие')).toBeInTheDocument();
    expect(within(rows[2]!).getByText('2026-12-01')).toBeInTheDocument();
    expect(within(rows[2]!).getByText('Имя, Игровой номер')).toBeInTheDocument();
  });
});

describe('очистка полей', () => {
  test('с players.profiles.moderate — «Очистить поле…» есть', async () => {
    setup();
    await giveReason();
    await heading();
    expect(screen.getByRole('button', { name: 'Очистить поле…' })).toBeInTheDocument();
  });

  test('без players.profiles.moderate — кнопки нет', async () => {
    setup(meProfilesReadOnly);
    await giveReason();
    await heading();
    expect(screen.queryByRole('button', { name: 'Очистить поле…' })).toBeNull();
  });

  test('409 players.self_action — текст из локали в окне', async () => {
    const { user } = setup(meProfiles, {
      clearAnswer: () => problem(409, 'players.self_action'),
    });
    await giveReason();
    await heading();
    await user.click(screen.getByRole('button', { name: 'Очистить поле…' }));
    const d = await screen.findByRole('dialog', { name: 'Очистить поля профиля kosta_10' });
    await user.click(within(d).getByRole('checkbox', { name: 'Девиз' }));
    await pick(user, 'Причина', 'Реклама и ссылки');
    await user.click(within(d).getByRole('button', { name: 'Очистить' }));
    expect(
      await within(d).findByText('Это ваша учётка игрока — решение примет другой сотрудник'),
    ).toBeInTheDocument();
  });
});
