import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { CITY_OWN } from '../../test/me';
import { pick, selectedText } from '../../test/pick';
import {
  adminPitch,
  meModPitches,
  mePitches,
  OTHER_PITCH_ID,
  PITCH_ID,
  pitchesServer,
  SIMILAR_ID,
} from '../../test/pitches';
import { problem } from '../../test/problem';
import { staffServer } from '../../test/staff';

// Слияние дубля (спека pitches §3.10, §7.3; план pitches Task 12, R8): при can_merge — «Объединить с существующей»
// (основное — из похожих или поиском по городу, ввод названия дубля — без совпадения на клиенте не отправляется,
// причина, комментарий) и «Объединить с этой» у похожих; ответ 202 — «Запрос отправлен второму сотруднику». Без
// can_merge (модератор) у опубликованного с флагом «дубль рядом» — подсказка «Объединяет админ», кнопок нет.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const TARGET = adminPitch({
  id: SIMILAR_ID,
  name: 'Коробка у школы 25',
  status: 'published',
  version: 7,
  flags: [],
  similar: [],
});

function setup(me = mePitches, opts: Parameters<typeof pitchesServer>[0] = {}) {
  staffServer();
  const pitches = pitchesServer({
    pitches: [adminPitch({ can_merge: true }), TARGET],
    ...opts,
  });
  const app = renderApp(`/pitches/${PITCH_ID}`, { me });
  return { ...pitches, app, user: userEvent.setup() };
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'Коробка на Ленина 14' });

describe('без can_merge', () => {
  test('опубликованное с флагом дубля — подсказка «Объединяет админ», кнопок слияния нет', async () => {
    setup(meModPitches, {
      scope: [CITY_OWN],
      pitches: [
        adminPitch({ status: 'published', can_merge: false, flags: ['duplicate_nearby'] }),
        TARGET,
      ],
    });
    await heading();
    expect(
      screen.getByText(
        'Похоже на дубль «Коробка у школы 25». Объединяет админ: сообщите ему оба поля',
      ),
    ).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /Объединить/ })).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
  });

  test('поле на проверке без can_merge — ни кнопки, ни подсказки (дубль отклоняют)', async () => {
    setup(meModPitches, { scope: [CITY_OWN], pitches: [adminPitch(), TARGET] });
    await heading();
    expect(screen.queryByText(/Объединяет админ/)).toBeNull();
    expect(screen.queryByRole('button', { name: /Объединить/ })).toBeNull();
  });
});

describe('с can_merge', () => {
  test('«Объединить с этой» — основное выбрано; без совпадения названия не отправляется; 202 — второй сотрудник', async () => {
    const { seen, user } = setup();
    await heading();
    // на проверке похожее «Двор на Ленина» основным быть не может — кнопки у него нет
    expect(
      screen.queryByRole('button', { name: 'Объединить с этой: «Двор на Ленина»' }),
    ).toBeNull();
    await user.click(
      screen.getByRole('button', { name: 'Объединить с этой: «Коробка у школы 25»' }),
    );
    const dialog = await screen.findByRole('dialog', { name: 'Объединить с существующей' });
    expect(selectedText(within(dialog).getByRole('combobox', { name: 'Основное поле' }))).toBe(
      'Коробка у школы 25 · 80 м',
    );
    const submit = within(dialog).getByRole('button', { name: 'Отправить на подтверждение' });
    const confirm = within(dialog).getByRole('textbox', { name: /Название дубля/ });
    await user.type(confirm, 'Коробка на Ленина');
    expect(submit).toBeDisabled();
    await user.click(submit);
    expect(seen.decisions).toEqual([]);
    await user.clear(confirm);
    await user.type(confirm, ' коробка на ленина, 14 ');
    await waitFor(() => expect(submit).toBeEnabled());
    await user.click(submit);
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({ op: 'merge', id: PITCH_ID });
    expect(seen.decisions[0]?.body).toEqual({
      into_pitch_id: SIMILAR_ID,
      source_version: 3,
      target_version: 7,
      confirm: ' коробка на ленина, 14 ',
      reason_code: 'duplicate',
    });
    expect(seen.decisions[0]?.key).toBeTruthy();
    expect(await within(dialog).findByText('Запрос отправлен второму сотруднику')).toBeVisible();
  });

  test('основное — поиском по городу (только опубликованные); other без комментария — неактивна', async () => {
    const third = adminPitch({
      id: OTHER_PITCH_ID,
      name: 'Школа №3, стадион',
      status: 'published',
      version: 2,
      similar: [],
      flags: [],
    });
    const { seen, user } = setup(mePitches, {
      pitches: [adminPitch({ can_merge: true }), TARGET, third],
    });
    await heading();
    await user.click(screen.getByRole('button', { name: 'Объединить с существующей' }));
    const dialog = await screen.findByRole('dialog', { name: 'Объединить с существующей' });
    await user.type(within(dialog).getByRole('searchbox'), 'школ');
    await waitFor(() => expect(seen.searches.length).toBeGreaterThan(0));
    const q = seen.searches.at(-1);
    expect(q?.get('city_id')).toBe(CITY_OWN);
    expect(q?.get('q')).toBe('школ');
    expect(q?.getAll('status')).toEqual(['published']);
    const target = within(dialog).getByRole('combobox', { name: 'Основное поле' });
    await waitFor(async () => {
      await pick(user, target, /^Школа №3, стадион/);
    });
    await user.type(
      within(dialog).getByRole('textbox', { name: /Название дубля/ }),
      'Коробка на Ленина 14',
    );
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Другое');
    const submit = within(dialog).getByRole('button', { name: 'Отправить на подтверждение' });
    await waitFor(() => expect(submit).toBeDisabled());
    await user.type(within(dialog).getByRole('textbox', { name: /Комментарий/ }), 'Одно поле');
    await waitFor(() => expect(submit).toBeEnabled());
    await user.click(submit);
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]?.body).toMatchObject({
      into_pitch_id: OTHER_PITCH_ID,
      target_version: 2,
      reason_code: 'other',
      comment: 'Одно поле',
    });
  });

  test('422 confirm_mismatch с сервера — текст ошибки в окне, введённое цело', async () => {
    const { user } = setup(mePitches, {
      answer: { merge: () => problem(422, 'pitches.confirm_mismatch') },
    });
    await heading();
    await user.click(
      screen.getByRole('button', { name: 'Объединить с этой: «Коробка у школы 25»' }),
    );
    const dialog = await screen.findByRole('dialog', { name: 'Объединить с существующей' });
    const confirm = within(dialog).getByRole('textbox', { name: /Название дубля/ });
    await user.type(confirm, 'Коробка на Ленина 14');
    const submit = within(dialog).getByRole('button', { name: 'Отправить на подтверждение' });
    await waitFor(() => expect(submit).toBeEnabled());
    await user.click(submit);
    expect(
      await within(dialog).findByText('Название не совпадает с названием площадки'),
    ).toBeInTheDocument();
    expect(confirm).toHaveValue('Коробка на Ленина 14');
  });
});
