import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import type { Me } from '../../app/permissions';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { CITY_OWN } from '../../test/me';
import { pick } from '../../test/pick';
import { problem } from '../../test/problem';
import { staffServer } from '../../test/staff';
import {
  adminTeam,
  meModNoDecide,
  meReadAllDecideOwn,
  meSupportTeams,
  meTeams,
  OTHER_CITY_TEAM,
  OTHER_TEAM_ID,
  TEAM_ID,
  teamsServer,
} from '../../test/teams';
import { adminClaim, CLAIM_ID, claimsServer, OTHER_CITY_CLAIM } from '../../test/teamsClaims';

// Блок «Запрос капитанства» в карточке команды (спека teams §3.12, §7.3; план teams 2, Task 10, R17): открытый запрос
// (listCaptaincyClaims?team_id&status=pending) — заявитель с ролью, основание и причина подписями; «Одобрить» (окно с
// последствием) и «Отклонить» (причина TeamCaptaincyClaimRejectReason) — только при teams.captaincy.decide в городе
// команды; уходит Idempotency-Key; после ответа блок и карточка перечитаны; 409 transfer_exists, self_action — текст
// в окне; request_closed — тост, окно закрыто.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

function setup(
  me: Me = meTeams,
  claims: Parameters<typeof claimsServer>[0] = {},
  teams: Parameters<typeof teamsServer>[0] = {},
  id = TEAM_ID,
) {
  staffServer();
  const t = teamsServer(teams);
  const c = claimsServer(claims);
  const app = renderApp(`/teams/${id}`, { me });
  return { cards: t.seen.cards, claims: c, app, user: userEvent.setup() };
}

const block = () => screen.findByRole('region', { name: 'Запрос капитанства' });
const queryBlock = () => screen.queryByRole('region', { name: 'Запрос капитанства' });

describe('блок', () => {
  test('открытый запрос: заявитель и роль, основание, причина; спрашивается по команде и pending', async () => {
    const { claims } = setup();
    const b = await block();
    expect(b).toHaveTextContent('lesha.def');
    expect(b).toHaveTextContent('Вице-капитан');
    expect(b).toHaveTextContent('Капитан не заходил больше 60 дней');
    expect(b).toHaveTextContent('Капитан не отвечает');
    const q = claims.seen.lists.at(-1);
    expect(q?.get('team_id')).toBe(TEAM_ID);
    expect(q?.get('status')).toBe('pending');
    expect(within(b).getByRole('button', { name: 'Одобрить' })).toBeInTheDocument();
    expect(within(b).getByRole('button', { name: 'Отклонить' })).toBeInTheDocument();
  });

  test('открытого запроса нет — блока нет', async () => {
    setup(meTeams, { claims: [] });
    await screen.findByRole('heading', { level: 1, name: 'Быки' });
    await waitFor(() =>
      expect(screen.getByRole('region', { name: 'Команда' })).toBeInTheDocument(),
    );
    expect(queryBlock()).toBeNull();
  });

  test('поддержка (без decide) — блок без кнопок', async () => {
    setup(meSupportTeams, {}, { teams: [adminTeam({ can_moderate: false })] });
    const b = await block();
    expect(b).toHaveTextContent('lesha.def');
    expect(within(b).queryByRole('button')).toBeNull();
  });

  test('модератор без decide — блок без кнопок', async () => {
    setup(meModNoDecide, {}, { scope: [CITY_OWN] });
    const b = await block();
    expect(within(b).queryByRole('button')).toBeNull();
  });

  test('decide только в своём городе — у команды чужого города кнопок нет', async () => {
    setup(
      meReadAllDecideOwn,
      { claims: [OTHER_CITY_CLAIM] },
      { teams: [OTHER_CITY_TEAM] },
      OTHER_TEAM_ID,
    );
    const b = await block();
    expect(b).toHaveTextContent('sasha_m');
    expect(within(b).queryByRole('button', { name: 'Одобрить' })).toBeNull();
    expect(within(b).queryByRole('button', { name: 'Отклонить' })).toBeNull();
  });
});

describe('«Одобрить»', () => {
  test('approveCaptaincyClaim с Idempotency-Key; тост; блок исчез, карточка перечитана', async () => {
    const { claims, cards, user } = setup();
    const b = await block();
    await user.click(within(b).getByRole('button', { name: 'Одобрить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Одобрить запрос капитанства?' });
    expect(dialog).toHaveTextContent(
      'Будет создана передача капитанства заявителю; капитаном он станет, когда подтвердит',
    );
    const before = cards.length;
    await user.click(within(dialog).getByRole('button', { name: 'Одобрить' }));
    await waitFor(() => expect(claims.seen.decisions).toHaveLength(1));
    const [d] = claims.seen.decisions;
    expect(d).toMatchObject({ op: 'approve', id: CLAIM_ID });
    expect(d?.key).toBeTruthy();
    expect(
      await screen.findByText('Запрос одобрен: заявителю создана передача'),
    ).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(queryBlock()).toBeNull());
    await waitFor(() => expect(cards.length).toBeGreaterThan(before));
  });

  test('409 transfer_exists — текст в окне, окно открыто', async () => {
    const { user } = setup(meTeams, {
      answer: { approve: () => problem(409, 'teams.transfer_exists') },
    });
    const b = await block();
    await user.click(within(b).getByRole('button', { name: 'Одобрить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Одобрить запрос капитанства?' });
    await user.click(within(dialog).getByRole('button', { name: 'Одобрить' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      /У команды уже есть открытая передача/,
    );
  });

  test('409 self_action — текст errors.teams.self_action в окне', async () => {
    const { user } = setup(meTeams, {
      answer: { approve: () => problem(409, 'teams.self_action') },
    });
    const b = await block();
    await user.click(within(b).getByRole('button', { name: 'Одобрить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Одобрить запрос капитанства?' });
    await user.click(within(dialog).getByRole('button', { name: 'Одобрить' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'Ваша учётка игрока — в этой команде: решение примет другой сотрудник',
    );
  });

  test('409 request_closed (решил другой) — тост, окно закрыто, блок перечитан', async () => {
    const { claims, user } = setup();
    const b = await block();
    await user.click(within(b).getByRole('button', { name: 'Одобрить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Одобрить запрос капитанства?' });
    // другой сотрудник решил запрос, пока окно открыто
    claims.state.claims = claims.state.claims.map((c) => ({ ...c, status: 'rejected' as const }));
    await user.click(within(dialog).getByRole('button', { name: 'Одобрить' }));
    expect(await screen.findByText('Запрос уже рассмотрен или отозван')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(queryBlock()).toBeNull());
  });
});

describe('«Отклонить»', () => {
  test('причина обязательна; rejectCaptaincyClaim с reason_code и ключом; блок исчез', async () => {
    const { claims, user } = setup();
    const b = await block();
    await user.click(within(b).getByRole('button', { name: 'Отклонить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Отклонить запрос капитанства' });
    await user.click(within(dialog).getByRole('button', { name: 'Отклонить' }));
    expect(claims.seen.decisions).toHaveLength(0);
    await pick(
      user,
      within(dialog).getByRole('combobox', { name: 'Причина' }),
      'Капитан на связи и ведёт команду',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Отклонить' }));
    await waitFor(() => expect(claims.seen.decisions).toHaveLength(1));
    const [d] = claims.seen.decisions;
    expect(d).toMatchObject({
      op: 'reject',
      id: CLAIM_ID,
      body: { reason_code: 'captain_active' },
    });
    expect(d?.key).toBeTruthy();
    expect(await screen.findByText('Запрос отклонён')).toBeInTheDocument();
    await waitFor(() => expect(queryBlock()).toBeNull());
  });

  test('незнакомые основание и причина — «Другое значение»', async () => {
    setup(meTeams, {
      claims: [
        adminClaim({
          basis: 'future_basis' as never,
          reason_code: 'future_reason' as never,
          claimant: { user_id: CLAIM_ID, nickname: 'x_new', role: 'member' },
        }),
      ],
    });
    const b = await block();
    expect(within(b).getAllByText('Другое значение')).toHaveLength(2);
  });
});

// Блок исчез вместе с кнопками решения — фокус на h1 карточки, а не на body (WCAG 2.4.3; ревью Task 10, I1): блок
// пропадает при ещё открытом окне (перечитывание раньше закрытия), перенос — после закрытия окна.
describe('фокус после решения', () => {
  const h1 = () => screen.getByRole('heading', { level: 1, name: 'Быки' });

  test('«Одобрить» — фокус на заголовке карточки', async () => {
    const { user } = setup();
    const b = await block();
    within(b).getByRole('button', { name: 'Одобрить' }).focus();
    await user.keyboard('{Enter}');
    const dialog = await screen.findByRole('dialog', { name: 'Одобрить запрос капитанства?' });
    await user.click(within(dialog).getByRole('button', { name: 'Одобрить' }));
    await waitFor(() => expect(queryBlock()).toBeNull());
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(h1()).toHaveFocus());
  });

  test('«Отклонить» — фокус на заголовке карточки', async () => {
    const { user } = setup();
    const b = await block();
    await user.click(within(b).getByRole('button', { name: 'Отклонить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Отклонить запрос капитанства' });
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Мало сведений');
    await user.click(within(dialog).getByRole('button', { name: 'Отклонить' }));
    await waitFor(() => expect(queryBlock()).toBeNull());
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(h1()).toHaveFocus());
  });

  test('409 request_closed — фокус на заголовке карточки', async () => {
    const { claims, user } = setup();
    const b = await block();
    await user.click(within(b).getByRole('button', { name: 'Одобрить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Одобрить запрос капитанства?' });
    claims.state.claims = claims.state.claims.map((c) => ({ ...c, status: 'rejected' as const }));
    await user.click(within(dialog).getByRole('button', { name: 'Одобрить' }));
    await waitFor(() => expect(queryBlock()).toBeNull());
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(h1()).toHaveFocus());
  });

  // Детерминированный порядок «блок пропал при открытом окне, потом окно закрыли» (в решениях он зависит от
  // планировщика: перечитывание мутация ждёт до onClose): запрос решил другой, блок перечитан под окном, окно
  // закрыли — кнопка-открыватель уже снята, фокус всё равно на h1.
  test('блок исчез под открытым окном, окно закрыто — фокус на заголовке карточки', async () => {
    const { claims, app, user } = setup();
    const b = await block();
    await user.click(within(b).getByRole('button', { name: 'Одобрить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Одобрить запрос капитанства?' });
    claims.state.claims = [];
    await act(() => app.queryClient.invalidateQueries({ queryKey: ['teams', 'claims'] }));
    await waitFor(() => expect(queryBlock()).toBeNull());
    await user.click(within(dialog).getByRole('button', { name: 'Закрыть' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(h1()).toHaveFocus());
  });

  test('блока не было (запроса нет) — фокус не трогаем', async () => {
    setup(meTeams, { claims: [] });
    await screen.findByRole('heading', { level: 1, name: 'Быки' });
    await waitFor(() =>
      expect(screen.getByRole('region', { name: 'Команда' })).toBeInTheDocument(),
    );
    expect(h1()).not.toHaveFocus();
  });
});
