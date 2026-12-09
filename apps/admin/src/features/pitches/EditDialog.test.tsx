import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { geoServer } from '../../test/geo';
import { adminPitch, mePitches, PITCH_ID, pitchesServer } from '../../test/pitches';
import { problem } from '../../test/problem';
import { staffServer } from '../../test/staff';

// «Изменить» опубликованное поле (спека pitches §3.3, §3.8; доработка по ревью Task 12, отклонение 5, и Task 9, m3):
// цена — в валюте страны города (city_currency: в ней сервер сохранит новую цену), поэтому бесплатному полю без цены
// её можно задать; ввод в основных единицах уходит минорными без float; цена в прежней валюте страны без правки не
// уходит. Сбой после отправки (500) — текст в окне и перечитанная карточка; повтор тем же ключом —
// 409 idempotency.replay_unavailable — «Данные устарели, обновите», окно закрыто.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

function setup(
  pitch: ReturnType<typeof adminPitch>,
  opts: Parameters<typeof pitchesServer>[0] = {},
) {
  staffServer();
  geoServer();
  const pitches = pitchesServer({ pitches: [pitch], ...opts });
  renderApp(`/pitches/${PITCH_ID}`, { me: mePitches });
  return { ...pitches, user: userEvent.setup() };
}

const published = (over: Parameters<typeof adminPitch>[0] = {}) =>
  adminPitch({ status: 'published', flags: [], ...over });

const freeNoPrice = () =>
  published({ free: true, price_per_hour_minor: null, currency: null, city_currency: 'KZT' });

async function openEdit(user: ReturnType<typeof userEvent.setup>) {
  await screen.findByRole('heading', { level: 1, name: 'Коробка на Ленина 14' });
  const bar = screen.getByRole('region', { name: 'Решение по площадке' });
  await user.click(within(bar).getByRole('button', { name: 'Изменить' }));
  return screen.findByRole('dialog', { name: 'Изменить площадку' });
}

describe('цена', () => {
  test('бесплатное поле без цены: сняли «Бесплатно» — цена в валюте города, уходят минорные единицы', async () => {
    const { seen, user } = setup(freeNoPrice());
    const dialog = await openEdit(user);
    expect(within(dialog).queryByRole('textbox', { name: /Цена за час/ })).toBeNull();
    await user.click(within(dialog).getByRole('checkbox', { name: 'Бесплатно' }));
    const price = within(dialog).getByRole('textbox', { name: 'Цена за час, KZT' });
    await user.type(price, '1500,5');
    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]?.body).toEqual({
      version: 3,
      free: false,
      price_per_hour_minor: 150050,
    });
  });

  test('цена в прежней валюте страны: поле цены пустое, правка названия цену не трогает', async () => {
    const { seen, user } = setup(published({ currency: 'RUB', city_currency: 'KZT' }));
    const dialog = await openEdit(user);
    expect(within(dialog).getByRole('textbox', { name: 'Цена за час, KZT' })).toHaveValue('');
    const name = within(dialog).getByRole('textbox', { name: 'Название' });
    await user.type(name, 'А');
    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]?.body).toEqual({ version: 3, name: 'Коробка на Ленина 14А' });
  });

  test('цена в прежней валюте страны: новая вводится по экспоненте валюты города (JPY — без дробной части)', async () => {
    const { seen, user } = setup(published({ currency: 'RUB', city_currency: 'JPY' }));
    const dialog = await openEdit(user);
    await user.type(within(dialog).getByRole('textbox', { name: 'Цена за час, JPY' }), '3000');
    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]?.body).toEqual({ version: 3, price_per_hour_minor: 3000 });
  });

  test('та же валюта: цена показана в основных единицах, новая уходит минорными', async () => {
    const { seen, user } = setup(published());
    const dialog = await openEdit(user);
    const price = within(dialog).getByRole('textbox', { name: 'Цена за час, RUB' });
    expect(price).toHaveValue('2500.00');
    await user.clear(price);
    await user.type(price, '3000');
    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]?.body).toEqual({ version: 3, price_per_hour_minor: 300000 });
  });
});

describe('без изменений', () => {
  test('правка из одних пробелов — окно закрыто без запроса и без тоста «Изменения сохранены»', async () => {
    const { seen, user } = setup(published());
    const dialog = await openEdit(user);
    await user.type(within(dialog).getByRole('textbox', { name: 'Название' }), '   ');
    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Изменить площадку' })).toBeNull(),
    );
    expect(seen.decisions).toEqual([]);
    expect(screen.queryByText('Изменения сохранены')).toBeNull();
  });
});

describe('неизвестный исход', () => {
  test('500 — текст в окне и перечитанная карточка; повтор тем же ключом — replay_unavailable: «Данные устарели, обновите»', async () => {
    let calls = 0;
    const { seen, user } = setup(published(), {
      answer: {
        update: () =>
          ++calls === 1 ? problem(500, 'internal') : problem(409, 'idempotency.replay_unavailable'),
      },
    });
    const dialog = await openEdit(user);
    const cardsBefore = seen.cards.length;
    await user.type(within(dialog).getByRole('textbox', { name: 'Название' }), 'А');
    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }));
    expect(
      await within(dialog).findByText('Что-то пошло не так. Попробуйте ещё раз'),
    ).toBeInTheDocument();
    await waitFor(() => expect(seen.cards.length).toBeGreaterThan(cardsBefore));

    await user.click(within(dialog).getByRole('button', { name: 'Сохранить' }));
    expect(await screen.findByText('Данные устарели, обновите')).toBeInTheDocument();
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Изменить площадку' })).toBeNull(),
    );
    expect(seen.decisions).toHaveLength(2);
    expect(seen.decisions[1]?.key).toBe(seen.decisions[0]?.key);
  });
});
