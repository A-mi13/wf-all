import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { pick } from '../../test/pick';
import { problem } from '../../test/problem';
import { staffServer } from '../../test/staff';
import { adminTeam, meTeams, TEAM_ID, teamsServer } from '../../test/teams';
import { claimsServer } from '../../test/teamsClaims';

// Действия модератора в карточке команды (спека teams §7.2–§7.3, П9, R16, R17; план teams 1, Task 11): «Очистить
// описание», «Переименовать», «В архив» — с причиной TeamModerationReason; «В архив» — подтверждение названием (без
// совпадения кнопка неактивна). Уходит version карточки, показанной при открытии окна, и Idempotency-Key; 409
// version_conflict — «Данные устарели», окно закрыто, карточка перечитана; 409 self_action — текст локали в окне.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

function setup(opts: Parameters<typeof teamsServer>[0] = {}) {
  staffServer();
  const teams = teamsServer(opts);
  const app = renderApp(`/teams/${TEAM_ID}`, { me: meTeams });
  return { ...teams, app, user: userEvent.setup() };
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'Быки' });
const bar = () => screen.getByRole('region', { name: 'Действия модератора' });

async function openArchive(user: ReturnType<typeof userEvent.setup>) {
  await user.click(within(bar()).getByRole('button', { name: 'В архив' }));
  return screen.findByRole('dialog', { name: 'Отправить «Быки» в архив?' });
}

describe('«В архив»', () => {
  test('archiveTeam уходит с version показанной карточки и Idempotency-Key; тост; карточка перечитана', async () => {
    const { seen, user } = setup();
    await heading();
    const dialog = await openArchive(user);
    await pick(
      user,
      within(dialog).getByRole('combobox', { name: 'Причина' }),
      'Команда заброшена',
    );
    await user.type(
      within(dialog).getByRole('textbox', { name: 'Введите «Быки», чтобы подтвердить' }),
      'Быки',
    );
    const before = seen.cards.length;
    await user.click(within(dialog).getByRole('button', { name: 'В архив' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    const [d] = seen.decisions;
    expect(d).toMatchObject({ op: 'archive', id: TEAM_ID });
    expect(d?.body).toEqual({ reason_code: 'inactive', version: 3 });
    expect(d?.key).toBeTruthy();
    expect(await screen.findByText('Команда отправлена в архив')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(seen.cards.length).toBeGreaterThan(before));
  });

  test('после архива кнопки «В архив» нет — фокус на панели действий, а не на body', async () => {
    const { user } = setup();
    await heading();
    const dialog = await openArchive(user);
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Другое');
    await user.type(within(dialog).getByRole('textbox', { name: /Введите «Быки»/ }), 'Быки');
    await user.click(within(dialog).getByRole('button', { name: 'В архив' }));
    await waitFor(() => expect(screen.queryByRole('button', { name: 'В архив' })).toBeNull());
    await waitFor(() => expect(bar()).toHaveFocus());
  });

  test('version — показанной при открытии окна, а не перечитанной карточки', async () => {
    const { state, seen, app, user } = setup();
    await heading();
    const dialog = await openArchive(user);
    // карточку изменили и перечитали, пока окно открыто (вкладка устарела)
    state.teams = state.teams.map((t) => ({ ...t, version: 4 }));
    const before = seen.cards.length;
    await act(() => app.queryClient.invalidateQueries({ queryKey: ['teams', 'card'] }));
    await waitFor(() => expect(seen.cards.length).toBeGreaterThan(before));
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Другое');
    await user.type(within(dialog).getByRole('textbox', { name: /Введите «Быки»/ }), 'Быки');
    await user.click(within(dialog).getByRole('button', { name: 'В архив' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]?.body).toEqual({ reason_code: 'other', version: 3 });
  });

  test('без совпадения названия кнопка неактивна; регистр важен', async () => {
    const { seen, user } = setup();
    await heading();
    const dialog = await openArchive(user);
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Реклама');
    const submit = within(dialog).getByRole('button', { name: 'В архив' });
    expect(submit).toBeDisabled();
    const word = within(dialog).getByRole('textbox', { name: /Введите «Быки»/ });
    await user.type(word, 'быки');
    expect(submit).toBeDisabled();
    await user.click(submit);
    expect(seen.decisions).toEqual([]);
    await user.clear(word);
    await user.type(word, 'Быки');
    expect(submit).toBeEnabled();
  });

  test('причина обязательна: без неё запроса нет', async () => {
    const { seen, user } = setup();
    await heading();
    const dialog = await openArchive(user);
    await user.type(within(dialog).getByRole('textbox', { name: /Введите «Быки»/ }), 'Быки');
    await user.click(within(dialog).getByRole('button', { name: 'В архив' }));
    expect(await within(dialog).findByText('Заполните поле')).toBeInTheDocument();
    expect(seen.decisions).toEqual([]);
  });

  test('409 version_conflict — «Данные устарели», окно закрыто, карточка перечитана', async () => {
    const { seen, user } = setup({
      answer: { archive: () => problem(409, 'teams.version_conflict') },
    });
    await heading();
    const dialog = await openArchive(user);
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Другое');
    await user.type(within(dialog).getByRole('textbox', { name: /Введите «Быки»/ }), 'Быки');
    const before = seen.cards.length;
    await user.click(within(dialog).getByRole('button', { name: 'В архив' }));
    expect(await screen.findByText('Данные устарели — обновите карточку')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(seen.cards.length).toBeGreaterThan(before));
  });

  test('409 self_action — текст локали в окне, окно открыто', async () => {
    const { user } = setup({ answer: { archive: () => problem(409, 'teams.self_action') } });
    await heading();
    const dialog = await openArchive(user);
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Другое');
    await user.type(within(dialog).getByRole('textbox', { name: /Введите «Быки»/ }), 'Быки');
    await user.click(within(dialog).getByRole('button', { name: 'В архив' }));
    expect(
      await within(dialog).findByText(
        'Ваша учётка игрока — в этой команде: решение примет другой сотрудник',
      ),
    ).toBeInTheDocument();
    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });
});

// Решение перечитывает и карточку, и открытый запрос капитанства, а окно ждёт обоих. Запрос держат ворота: карточка с
// новой версией приходит под ещё открытым окном, закрывается оно позже.
describe('карточка перечиталась раньше запроса капитанства — после закрытия окна фокус не на body', () => {
  type Dialog = ReturnType<typeof within>;
  type User = ReturnType<typeof userEvent.setup>;
  const cases: {
    action: string;
    title: string;
    fill?: (user: User, dialog: Dialog) => Promise<void>;
    fresh: () => void;
    focused: () => HTMLElement;
  }[] = [
    {
      action: 'В архив',
      title: 'Отправить «Быки» в архив?',
      fill: (user, dialog) =>
        user.type(dialog.getByRole('textbox', { name: /Введите «Быки»/ }), 'Быки'),
      fresh: () => expect(barButton('В архив')).toBeNull(),
      focused: bar,
    },
    {
      action: 'Очистить описание',
      title: 'Очистить описание команды',
      fresh: () => expect(barButton('Очистить описание')).toBeNull(),
      focused: bar,
    },
    {
      action: 'Переименовать',
      title: 'Переименовать команду',
      fill: (user, dialog) =>
        user.type(dialog.getByRole('textbox', { name: /Новое название/ }), 'Команда 1'),
      fresh: () =>
        expect(
          screen.getByRole('heading', { level: 1, name: 'Команда 1', hidden: true }),
        ).toBeInTheDocument(),
      // кнопка жива — фокус возвращает ей само окно
      focused: () => within(bar()).getByRole('button', { name: 'Переименовать' }),
    },
  ];
  const barButton = (name: string) =>
    within(screen.getByRole('region', { name: 'Действия модератора', hidden: true })).queryByRole(
      'button',
      { name, hidden: true },
    );

  test.each(cases)('«$action»', async ({ action, title, fill, fresh, focused }) => {
    let gate = Promise.resolve();
    let release = () => {};
    const claims = claimsServer({ claims: [], holdList: () => gate });
    const { user } = setup();
    await heading();
    await waitFor(() => expect(claims.seen.lists).toHaveLength(1));
    await user.click(within(bar()).getByRole('button', { name: action }));
    const dialog = within(await screen.findByRole('dialog', { name: title }));
    await pick(user, dialog.getByRole('combobox', { name: 'Причина' }), 'Другое');
    await fill?.(user, dialog);
    gate = new Promise((resolve) => (release = resolve));
    await user.click(dialog.getByRole('button', { name: action }));
    await waitFor(fresh);
    expect(claims.seen.lists).toHaveLength(2);
    expect(screen.getByRole('dialog', { name: title })).toBeInTheDocument();
    release();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    await waitFor(() => expect(focused()).toHaveFocus());
  });
});

describe('«Очистить описание»', () => {
  test('причина и version — запрос, тост, окно закрыто', async () => {
    const { seen, user } = setup();
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Очистить описание' }));
    const dialog = await screen.findByRole('dialog', { name: 'Очистить описание команды' });
    expect(dialog).toHaveTextContent('Играем по средам на «Динамо», ищем вратаря');
    await pick(
      user,
      within(dialog).getByRole('combobox', { name: 'Причина' }),
      'Персональные данные',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Очистить описание' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({
      op: 'clear_description',
      body: { reason_code: 'personal_data', version: 3 },
    });
    expect(seen.decisions[0]?.key).toBeTruthy();
    expect(await screen.findByText('Описание очищено')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  test('повтор после потерянного ответа (replay_unavailable) — «Данные устарели, обновите»', async () => {
    const { user } = setup({
      answer: { clear_description: () => problem(409, 'idempotency.replay_unavailable') },
    });
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Очистить описание' }));
    const dialog = await screen.findByRole('dialog', { name: 'Очистить описание команды' });
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Реклама');
    await user.click(within(dialog).getByRole('button', { name: 'Очистить описание' }));
    expect(await screen.findByText('Данные устарели, обновите')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });
});

describe('«Переименовать»', () => {
  test('название без пробелов по краям, причина, version; тост', async () => {
    const { seen, user } = setup();
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Переименовать' }));
    const dialog = await screen.findByRole('dialog', { name: 'Переименовать команду' });
    await user.type(
      within(dialog).getByRole('textbox', { name: /Новое название/ }),
      '  Команда 1  ',
    );
    await pick(
      user,
      within(dialog).getByRole('combobox', { name: 'Причина' }),
      'Оскорбительный текст',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Переименовать' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({
      op: 'force_rename',
      body: { name: 'Команда 1', reason_code: 'offensive', version: 3 },
    });
    expect(await screen.findByText('Команда переименована')).toBeInTheDocument();
    expect(await screen.findByRole('heading', { level: 1, name: 'Команда 1' })).toBeInTheDocument();
  });

  test('название короче 2 и длиннее 40 символов — ошибка поля, запроса нет', async () => {
    const { seen, user } = setup();
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Переименовать' }));
    const dialog = await screen.findByRole('dialog', { name: 'Переименовать команду' });
    const name = within(dialog).getByRole('textbox', { name: /Новое название/ });
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Другое');
    await user.type(name, ' Я ');
    await user.click(within(dialog).getByRole('button', { name: 'Переименовать' }));
    expect(await within(dialog).findByText('Слишком короткое значение')).toBeInTheDocument();
    await user.clear(name);
    await user.type(name, 'Б'.repeat(41));
    await user.click(within(dialog).getByRole('button', { name: 'Переименовать' }));
    expect(await within(dialog).findByText('Слишком длинное значение')).toBeInTheDocument();
    expect(seen.decisions).toEqual([]);
  });

  test('409 name_taken — текст в окне', async () => {
    const { user } = setup({ answer: { force_rename: () => problem(409, 'teams.name_taken') } });
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Переименовать' }));
    const dialog = await screen.findByRole('dialog', { name: 'Переименовать команду' });
    await user.type(within(dialog).getByRole('textbox', { name: /Новое название/ }), 'Машук');
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Другое');
    await user.click(within(dialog).getByRole('button', { name: 'Переименовать' }));
    expect(
      await within(dialog).findByText('Команда с таким названием уже есть в городе'),
    ).toBeInTheDocument();
  });

  test('без can_moderate панели нет', async () => {
    setup({ teams: [adminTeam({ can_moderate: false })] });
    await heading();
    expect(screen.queryByRole('region', { name: 'Действия модератора' })).toBeNull();
  });
});
