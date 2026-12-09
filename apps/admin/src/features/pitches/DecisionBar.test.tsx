import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { geoServer } from '../../test/geo';
import { CITY_OWN } from '../../test/me';
import { pick, selectedText } from '../../test/pick';
import {
  adminPitch,
  image,
  meModPitches,
  mePitches,
  meSupportPitches,
  PHOTO_ID,
  PHOTO_ID_2,
  PITCH_ID,
  pitchesServer,
  pitchPhoto,
  PROPOSAL_ID,
  SIMILAR_ID,
} from '../../test/pitches';
import { problem } from '../../test/problem';
import { staffServer } from '../../test/staff';

// Решения в карточке поля (спека pitches §7.2–§7.3, §3.5.1, §3.8; план pitches Task 12): «Принять и опубликовать» —
// ровно id фото, отрисованных в карточке (фото, прикреплённое после отрисовки, остаётся непросмотренным и придёт
// элементом очереди); «Отклонить» — причина и комментарий (other без комментария — кнопка неактивна, запроса нет; при
// флаге «дубль рядом» причина duplicate выбрана заранее); у опубликованного — «Изменить» (уходят только изменённые
// поля) и «Закрыть поле»; фото — «Снять» (диалог причины) и «Оставить все»; 409 version_conflict — «Данные устарели» и
// перечитанная карточка; без pitches.pitches.moderate кнопок нет.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const PATH = `/pitches/${PITCH_ID}`;

function setup(me = mePitches, opts: Parameters<typeof pitchesServer>[0] = {}) {
  staffServer();
  const pitches = pitchesServer(opts);
  const app = renderApp(PATH, { me });
  return { ...pitches, app, user: userEvent.setup() };
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'Коробка на Ленина 14' });
const bar = () => screen.getByRole('region', { name: 'Решение по площадке' });
const published = (over: Parameters<typeof adminPitch>[0] = {}) =>
  adminPitch({ status: 'published', flags: [], ...over });
// Фото, которое воркер ещё обрабатывает: вариантов нет, карточка рисует заглушку «Фото обрабатывается»
const processingPhoto = () =>
  pitchPhoto({
    id: PHOTO_ID_2,
    image: image(PHOTO_ID_2, { state: 'processing', variants: {} }),
  });

describe('публикация', () => {
  test('photo_ids — фото карточки; фото, добавленное в моке после отрисовки, в тело не попадает', async () => {
    const { state, seen, user } = setup(mePitches, {
      pitches: [adminPitch({ photos: [pitchPhoto()] })],
    });
    await heading();
    await screen.findByRole('img', { name: 'Фото от misha_gk' });
    state.pitches[0]?.photos.push(pitchPhoto({ id: PHOTO_ID_2 }));
    await user.click(within(bar()).getByRole('button', { name: 'Принять и опубликовать' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    const [d] = seen.decisions;
    expect(d).toMatchObject({ op: 'publish', id: PITCH_ID });
    expect(d?.body).toEqual({ version: 3, photo_ids: [PHOTO_ID] });
    expect(d?.key).toBeTruthy();
    expect(await screen.findByText('Площадка опубликована')).toBeInTheDocument();
  });

  test('фото в обработке (картинка не показана) в photo_ids не уходит', async () => {
    const { seen, user } = setup(mePitches, {
      pitches: [adminPitch({ photos: [pitchPhoto(), processingPhoto()] })],
    });
    await heading();
    await screen.findByRole('img', { name: 'Фото от misha_gk' });
    expect(screen.getByText('Фото обрабатывается')).toBeInTheDocument();
    await user.click(within(bar()).getByRole('button', { name: 'Принять и опубликовать' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]?.body).toEqual({ version: 3, photo_ids: [PHOTO_ID] });
  });

  test('409 version_conflict — «Данные устарели», карточка перечитана', async () => {
    const { seen, user } = setup(mePitches, {
      answer: { publish: () => problem(409, 'pitches.version_conflict') },
    });
    await heading();
    const before = seen.cards.length;
    await user.click(within(bar()).getByRole('button', { name: 'Принять и опубликовать' }));
    expect(await screen.findByText('Данные устарели — обновите карточку')).toBeInTheDocument();
    await waitFor(() => expect(seen.cards.length).toBeGreaterThan(before));
  });

  test('409 self_action — текст про учётку игрока, добавившую площадку', async () => {
    const { user } = setup(mePitches, {
      answer: { publish: () => problem(409, 'pitches.self_action') },
    });
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Принять и опубликовать' }));
    expect(
      await screen.findByText(
        'Площадку добавила ваша учётка игрока — решение примет другой сотрудник',
      ),
    ).toBeInTheDocument();
  });

  test('без pitches.pitches.moderate (поддержка) — кнопок решения нет', async () => {
    setup(meSupportPitches);
    await heading();
    expect(screen.queryByRole('region', { name: 'Решение по площадке' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Принять и опубликовать' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Отклонить' })).toBeNull();
  });

  test('модератор своего города — кнопки есть; подпись о решении для автора', async () => {
    setup(meModPitches, { scope: [CITY_OWN] });
    await heading();
    expect(
      within(bar()).getByRole('button', { name: 'Принять и опубликовать' }),
    ).toBeInTheDocument();
    expect(bar()).toHaveTextContent(
      'Тому, кто добавил, придёт решение с причиной. Отклонённая площадка остаётся видна только ему',
    );
  });
});

describe('отклонение', () => {
  test('флаг «дубль рядом» — причина «Дубль» выбрана заранее; other без комментария — кнопка неактивна, запроса нет', async () => {
    const { seen, user } = setup();
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Отклонить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Отклонить площадку' });
    const reason = within(dialog).getByRole('combobox', { name: 'Причина' });
    expect(selectedText(reason)).toBe('Дубль');
    await pick(user, reason, 'Другое');
    const submit = within(dialog).getByRole('button', { name: 'Отклонить' });
    expect(submit).toBeDisabled();
    const comment = within(dialog).getByRole('textbox', { name: /Комментарий автору/ });
    await user.type(comment, '   ');
    expect(submit).toBeDisabled();
    await user.click(submit);
    expect(seen.decisions).toEqual([]);
    await user.clear(comment);
    await user.type(comment, 'Это парковка у магазина');
    expect(submit).toBeEnabled();
    await user.click(submit);
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({
      op: 'reject',
      body: { version: 3, reason_code: 'other', comment: 'Это парковка у магазина' },
    });
    expect(await screen.findByText('Площадка отклонена')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  test('без флага дубля — причина не выбрана, отправить нельзя', async () => {
    const { user } = setup(mePitches, { pitches: [adminPitch({ flags: [] })] });
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Отклонить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Отклонить площадку' });
    expect(selectedText(within(dialog).getByRole('combobox', { name: 'Причина' }))).not.toBe(
      'Дубль',
    );
    expect(within(dialog).getByRole('button', { name: 'Отклонить' })).toBeDisabled();
  });
});

describe('опубликованное', () => {
  test('«Изменить» и «Закрыть поле», публикации и отказа нет', async () => {
    setup(mePitches, { pitches: [published()] });
    await heading();
    const b = bar();
    expect(within(b).getByRole('button', { name: 'Изменить' })).toBeInTheDocument();
    expect(within(b).getByRole('button', { name: 'Закрыть поле' })).toBeInTheDocument();
    expect(within(b).queryByRole('button', { name: 'Принять и опубликовать' })).toBeNull();
    expect(within(b).queryByRole('button', { name: 'Отклонить' })).toBeNull();
  });

  test('закрыть — причина, версия; тост', async () => {
    const { seen, user } = setup(mePitches, { pitches: [published()] });
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Закрыть поле' }));
    const dialog = await screen.findByRole('dialog', { name: 'Закрыть поле' });
    await pick(user, within(dialog).getByRole('combobox', { name: 'Причина' }), 'Поля больше нет');
    await user.click(within(dialog).getByRole('button', { name: 'Закрыть поле' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({
      op: 'close',
      body: { version: 3, reason_code: 'no_longer_exists' },
    });
    expect(await screen.findByText('Поле закрыто')).toBeInTheDocument();
  });

  test('изменить — уходят версия и только изменённые поля', async () => {
    geoServer();
    const { seen, user } = setup(mePitches, { pitches: [published()] });
    await heading();
    await user.click(within(bar()).getByRole('button', { name: 'Изменить' }));
    const dialog = await screen.findByRole('dialog', { name: 'Изменить площадку' });
    const save = within(dialog).getByRole('button', { name: 'Сохранить' });
    expect(save).toBeDisabled();
    const name = within(dialog).getByRole('textbox', { name: 'Название' });
    await user.clear(name);
    await user.type(name, 'Коробка на Ленина 14А');
    await user.click(within(dialog).getByRole('checkbox', { name: 'Раздевалки' }));
    await user.click(save);
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({
      op: 'update',
      body: { version: 3, name: 'Коробка на Ленина 14А', has_changing_rooms: true },
    });
    expect(Object.keys(seen.decisions[0]?.body ?? {}).sort()).toEqual([
      'has_changing_rooms',
      'name',
      'version',
    ]);
    expect(await screen.findByText('Изменения сохранены')).toBeInTheDocument();
  });
});

describe('фото', () => {
  test('«Оставить все» — id показанных непросмотренных фото', async () => {
    const { seen, user } = setup(mePitches, {
      pitches: [
        published({
          photos: [
            pitchPhoto(),
            pitchPhoto({ id: PHOTO_ID_2, reviewed_at: '2026-12-04T10:00:00Z' }),
          ],
        }),
      ],
    });
    await heading();
    await user.click(await screen.findByRole('button', { name: 'Оставить все' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({ op: 'review', body: { photo_ids: [PHOTO_ID] } });
    expect(await screen.findByText('Фото оставлены')).toBeInTheDocument();
  });

  test('«Оставить все» — без фото в обработке: его картинку модератор не видел', async () => {
    const { seen, user } = setup(mePitches, {
      pitches: [published({ photos: [pitchPhoto(), processingPhoto()] })],
    });
    await heading();
    await user.click(await screen.findByRole('button', { name: 'Оставить все' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({ op: 'review', body: { photo_ids: [PHOTO_ID] } });
  });

  test('непросмотренное только в обработке — «Оставить все» нет', async () => {
    setup(mePitches, {
      pitches: [
        published({
          photos: [pitchPhoto({ reviewed_at: '2026-12-04T10:00:00Z' }), processingPhoto()],
        }),
      ],
    });
    await heading();
    await screen.findByRole('img', { name: 'Фото от misha_gk' });
    expect(screen.getByText('Фото обрабатывается')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Оставить все' })).toBeNull();
  });

  test('у поля на проверке «Оставить все» нет — фото отметит публикация', async () => {
    setup();
    await heading();
    await screen.findByRole('img', { name: 'Фото от misha_gk' });
    expect(screen.queryByRole('button', { name: 'Оставить все' })).toBeNull();
  });

  test('«Снять» — диалог причины; у «людей» — подсказка срока', async () => {
    const { seen, user } = setup(mePitches, { pitches: [published()] });
    await heading();
    await user.click(await screen.findByRole('button', { name: 'Снять фото от misha_gk' }));
    const dialog = await screen.findByRole('dialog', { name: 'Снять фото' });
    await pick(
      user,
      within(dialog).getByRole('combobox', { name: 'Причина' }),
      'Люди или номера машин',
    );
    expect(dialog).toHaveTextContent('Фото с человеком по обращению снимаем в течение суток');
    await user.click(within(dialog).getByRole('button', { name: 'Снять фото' }));
    await waitFor(() => expect(seen.decisions).toHaveLength(1));
    expect(seen.decisions[0]).toMatchObject({
      op: 'take_down',
      photoId: PHOTO_ID,
      body: { reason_code: 'people' },
    });
    expect(await screen.findByText('Фото снято')).toBeInTheDocument();
  });

  test('поддержка — ни «Снять», ни «Оставить все»', async () => {
    setup(meSupportPitches, { pitches: [published()] });
    await heading();
    await screen.findByRole('img', { name: 'Фото от misha_gk' });
    expect(screen.queryByRole('button', { name: /Снять фото/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Оставить все' })).toBeNull();
  });
});

describe('решение и связи в карточке', () => {
  test('отклонённое — причина, комментарий, кто решил', async () => {
    setup(mePitches, {
      pitches: [
        adminPitch({
          status: 'rejected',
          decision: {
            reviewed_at: '2026-12-04T10:00:00Z',
            reviewed_by_label: 'Ольга В.',
            reject_code: 'duplicate',
            reject_comment: 'Основное — «Коробка у школы 25»',
            closed_at: null,
            close_code: null,
          },
        }),
      ],
    });
    await heading();
    const block = screen.getByRole('region', { name: 'Решение' });
    expect(block).toHaveTextContent('Ольга В.');
    expect(block).toHaveTextContent('Дубль');
    expect(block).toHaveTextContent('Основное — «Коробка у школы 25»');
    expect(screen.queryByRole('region', { name: 'Решение по площадке' })).toBeNull();
  });

  test('объединённое — ссылка на основное поле', async () => {
    const { app, user } = setup(mePitches, {
      pitches: [
        adminPitch({ status: 'merged', merged_into_id: SIMILAR_ID }),
        published({ id: SIMILAR_ID, name: 'Коробка у школы 25' }),
      ],
    });
    await heading();
    await user.click(screen.getByRole('button', { name: 'Открыть основное поле' }));
    await waitFor(() => expect(app.at()).toBe(`/pitches/${SIMILAR_ID}`));
  });

  test('открытые предложения — переход на страницу предложения', async () => {
    const { app, user } = setup(mePitches, {
      pitches: [
        published({
          open_proposals: [
            {
              id: PROPOSAL_ID,
              author: { user_id: 'u1', nickname: 'vova.sever', deleted: false },
              created_at: '2026-12-04T09:15:00Z',
            },
          ],
        }),
      ],
    });
    await heading();
    const block = screen.getByRole('region', { name: 'Открытые предложения' });
    await user.click(within(block).getByRole('button', { name: /vova\.sever/ }));
    await waitFor(() => expect(app.at()).toBe(`/pitches/edits/${PROPOSAL_ID}`));
  });
});
