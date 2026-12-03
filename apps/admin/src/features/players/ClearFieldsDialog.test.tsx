import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { pick } from '../../test/pick';
import { meProfiles, PROFILE_ID, playersServer } from '../../test/players';
import { sectionsServer } from '../../test/sections';

// «Очистить поле…» (спека players §7.2–7.3; план players Task 8): поля галочками (хотя бы одно), код причины из
// списка, комментарий — обязателен при «Другое» (иначе сервер ответил бы 422 body.comment): без него запрос не
// уходит. Ответ 200 — профиль по ответу (без повторного чтения: оно потребовало бы снова причину), тост.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

async function openDialog() {
  sectionsServer();
  const players = playersServer();
  renderApp(`/players/${PROFILE_ID}`, { me: meProfiles });
  const user = userEvent.setup();
  const gate = await screen.findByRole('dialog', { name: 'Причина просмотра профиля' });
  fireEvent.change(within(gate).getByLabelText('Причина просмотра'), {
    target: { value: 'жалоба 77' },
  });
  fireEvent.click(within(gate).getByRole('button', { name: 'Открыть профиль' }));
  await screen.findByRole('heading', { level: 1, name: 'kosta_10' });
  await user.click(screen.getByRole('button', { name: 'Очистить поле…' }));
  const d = await screen.findByRole('dialog', { name: 'Очистить поля профиля kosta_10' });
  return { ...players, user, d };
}

describe('очистка полей', () => {
  test('ни одного поля — ошибка, запроса нет', async () => {
    const { seen, user, d } = await openDialog();
    await pick(user, 'Причина', 'Реклама и ссылки');
    await user.click(within(d).getByRole('button', { name: 'Очистить' }));
    expect(await within(d).findByText('Выберите хотя бы одно поле')).toBeInTheDocument();
    expect(seen.clears).toEqual([]);
    // ошибка висит у первой галочки, но снимается отметкой любой (не только «Имя»)
    await user.click(within(d).getByRole('checkbox', { name: 'Девиз' }));
    await waitFor(() => expect(within(d).queryByText('Выберите хотя бы одно поле')).toBeNull());
  });

  test('other без комментария не отправляется; с комментарием — уходит, профиль по ответу', async () => {
    const { seen, user, d } = await openDialog();
    await user.click(within(d).getByRole('checkbox', { name: 'Девиз' }));
    await pick(user, 'Причина', 'Другое');
    const comment = within(d).getByRole('textbox', { name: 'Комментарий' });
    await user.type(comment, '   ');
    await user.click(within(d).getByRole('button', { name: 'Очистить' }));
    expect(await within(d).findByText('Заполните поле')).toBeInTheDocument();
    expect(seen.clears).toEqual([]);

    await user.type(comment, 'ссылка на канал');
    await user.click(within(d).getByRole('button', { name: 'Очистить' }));
    expect(await screen.findByText('Поля очищены')).toBeInTheDocument();
    expect(seen.clears).toHaveLength(1);
    expect(seen.clears[0]?.key).toBeTruthy();
    expect(seen.clears[0]?.body).toEqual({
      fields: ['motto'],
      reason_code: 'other',
      comment: 'ссылка на канал',
    });
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Очистить поля профиля kosta_10' })).toBeNull(),
    );
    expect(screen.queryByText('Играю до последнего свистка')).toBeNull();
    // профиль обновлён по ответу — второго чтения (и второй записи в журнале) нет
    expect(seen.profiles).toHaveLength(1);
  });

  test('причина не other — комментарий не обязателен, пустой не уходит в теле', async () => {
    const { seen, user, d } = await openDialog();
    await user.click(within(d).getByRole('checkbox', { name: 'Имя' }));
    await user.click(within(d).getByRole('checkbox', { name: 'Любимый клуб' }));
    await pick(user, 'Причина', 'Нецензурное');
    await user.click(within(d).getByRole('button', { name: 'Очистить' }));
    await screen.findByText('Поля очищены');
    expect(seen.clears[0]?.body).toEqual({
      fields: ['display_name', 'favourite_club'],
      reason_code: 'profanity',
    });
  });
});
