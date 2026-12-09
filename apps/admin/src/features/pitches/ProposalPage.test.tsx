import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { pick, selectedText } from '../../test/pick';
import {
  editProposal,
  mePitches,
  meSupportPitches,
  PROPOSAL_ID,
  pitchesServer,
  SIMILAR_ID,
} from '../../test/pitches';
import { problem } from '../../test/problem';
import { staffServer } from '../../test/staff';

// Предложение правки (спека pitches §3.4 п. 3, §7.3; план pitches Task 12): «Поле · Сейчас · Предлагают», строки,
// уже совпавшие с карточкой, скрыты; совпало всё — «Принять» неактивна, отклонить с причиной «Без изменений»;
// «Принять» — pitch_version предложения; «Отклонить» — причина и комментарий; без права решений кнопок нет.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const PATH = `/pitches/edits/${PROPOSAL_ID}`;

function setup(me = mePitches, opts: Parameters<typeof pitchesServer>[0] = {}) {
  staffServer();
  const pitches = pitchesServer(opts);
  const app = renderApp(PATH, { me });
  return { ...pitches, app, user: userEvent.setup() };
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'Предложение правки' });
const table = () => screen.getByRole('table', { name: 'Изменения' });

describe('строки', () => {
  test('цена — в валюте страны города из предложения (city_currency), не в минорных единицах', async () => {
    setup(mePitches, {
      proposals: [
        editProposal({
          city_currency: 'KZT',
          rows: [{ field: 'price_per_hour_minor', current: 200000, proposed: 250000 }],
        }),
      ],
    });
    await heading();
    const cells = within(within(table()).getAllByRole('row')[1]!).getAllByRole('cell');
    // символ или код валюты — как отдаст ICU среды; минорных единиц («200000») нет
    expect(cells[1]).toHaveTextContent(/^2\s?000,00\s(₸|KZT)$/);
    expect(cells[2]).toHaveTextContent(/^2\s?500,00\s(₸|KZT)$/);
  });

  test('«Поле · Сейчас · Предлагают»; совпавшая с карточкой строка скрыта', async () => {
    setup(mePitches, {
      proposals: [
        editProposal({
          rows: [
            ...editProposal().rows,
            { field: 'surface', current: 'artificial', proposed: 'artificial' },
          ],
        }),
      ],
    });
    await heading();
    const rows = within(table()).getAllByRole('row').slice(1);
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent('Как пройти');
    expect(rows[0]).toHaveTextContent('Вход со стороны стадиона');
    expect(rows[0]).toHaveTextContent('Вход со стороны парка, калитка открыта до 23:00');
    expect(rows[1]).toHaveTextContent('Освещение');
    expect(
      within(rows[1]!)
        .getAllByRole('cell')
        .map((c) => c.textContent),
    ).toEqual(['Освещение', 'Нет', 'Да']);
    expect(table()).not.toHaveTextContent('Покрытие');
    expect(screen.getByRole('button', { name: 'Принять' })).toBeEnabled();
  });

  test('всё совпало — «Принять» неактивна, отказ с причиной «Без изменений» выбран заранее', async () => {
    const { seen, user } = setup(mePitches, {
      proposals: [
        editProposal({ rows: [{ field: 'has_lighting', current: true, proposed: true }] }),
      ],
    });
    await heading();
    expect(
      screen.getByText(
        'Всё предложенное уже совпадает с карточкой — отклоните с причиной «Без изменений»',
      ),
    ).toBeInTheDocument();
    const accept = screen.getByRole('button', { name: 'Принять' });
    expect(accept).toBeDisabled();
    await user.click(accept);
    expect(seen.decisions).toEqual([]);
    await user.click(screen.getByRole('button', { name: 'Отклонить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Отклонить предложение' });
    expect(selectedText(within(dialog).getByRole('combobox', { name: 'Причина' }))).toBe(
      'Без изменений',
    );
  });
});

describe('решения', () => {
  test('принять — pitch_version предложения; итог «Принято»', async () => {
    const { seen, user } = setup();
    await heading();
    await user.click(screen.getByRole('button', { name: 'Принять' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({
      op: 'accept',
      id: PROPOSAL_ID,
      body: { pitch_version: 5 },
    });
    expect(seen.decisions[0]?.key).toBeTruthy();
    expect(await screen.findByText('Правка принята')).toBeInTheDocument();
    expect(await screen.findByText('Принято')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Принять' })).toBeNull();
  });

  test('отклонить — причина и комментарий; other без комментария — кнопка неактивна', async () => {
    const { seen, user } = setup();
    await heading();
    await user.click(screen.getByRole('button', { name: 'Отклонить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Отклонить предложение' });
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Другое');
    const submit = within(dialog).getByRole('button', { name: 'Отклонить' });
    expect(submit).toBeDisabled();
    await user.type(
      within(dialog).getByRole('textbox', { name: /Комментарий автору/ }),
      'Калитка открыта круглосуточно',
    );
    await user.click(submit);
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({
      op: 'reject_proposal',
      body: { reason_code: 'other', comment: 'Калитка открыта круглосуточно' },
    });
    expect(await screen.findByText('Предложение отклонено')).toBeInTheDocument();
  });

  test('409 proposal_closed — текст ошибки, предложение перечитано', async () => {
    const { seen, user } = setup(mePitches, {
      answer: { accept: () => problem(409, 'pitches.proposal_closed') },
    });
    await heading();
    const before = seen.proposals.length;
    await user.click(screen.getByRole('button', { name: 'Принять' }));
    expect(
      await screen.findByText('Предложение уже рассмотрено, отозвано или закрыто'),
    ).toBeInTheDocument();
    await waitFor(() => expect(seen.proposals.length).toBeGreaterThan(before));
  });

  test('ссылка на поле — карточка площадки', async () => {
    const { app, user } = setup();
    await heading();
    await user.click(screen.getByRole('button', { name: 'Коробка у школы 25' }));
    await waitFor(() => expect(app.at()).toBe(`/pitches/${SIMILAR_ID}`));
  });

  test('поддержка — без кнопок решения', async () => {
    setup(meSupportPitches);
    await heading();
    expect(table()).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Принять' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Отклонить' })).toBeNull();
  });

  test('404 — «не найдено или вне ваших городов»', async () => {
    setup(mePitches, { proposals: [] });
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Предложение не найдено или вне ваших городов',
      }),
    ).toBeInTheDocument();
  });
});
