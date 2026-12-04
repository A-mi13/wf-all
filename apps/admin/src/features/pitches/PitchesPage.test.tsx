import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { CITY_OTHER, CITY_OWN, meOwner } from '../../test/me';
import { openOptions, pick } from '../../test/pick';
import {
  editItem,
  meModPitches,
  mePitches,
  newItem,
  OTHER_CITY_ITEM,
  PITCH_ID,
  photosItem,
  pitchesServer,
  PROPOSAL_ID,
  reportItem,
} from '../../test/pitches';
import { staffServer } from '../../test/staff';

// «Площадки» (спека pitches §7.3, §7.4; план pitches Task 11): очередь — DataTable «Площадка · Добавил · Город · Флаг
// · Ждёт»; вкладки «Новые / Правки / Новые фото / Жалобы на фото / Все» — kind запроса (search-параметр tab), чипы
// флага, город — фильтр; без хранилища (photos_available: false) вкладок фото и чипа «Без фото» нет; модератору —
// только его города; без права — ForbiddenState каркаса.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const ALL = [newItem(), editItem(), photosItem(), reportItem()];

const page = () => screen.findByRole('heading', { level: 1, name: 'Площадки' });
const table = () => screen.findByRole('table', { name: 'Очередь площадок' });
const rows = (t: HTMLElement) => within(t).getAllByRole('row').slice(1);
// запросы экрана (счётчик меню — фоном, его не считаем)
const lists = (seen: { queue: URLSearchParams[]; background: (string | null)[] }) =>
  seen.queue.filter((_, i) => seen.background[i] === null);

function setup(me = mePitches, opts: Parameters<typeof pitchesServer>[0] = {}, path = '/pitches') {
  staffServer();
  const pitches = pitchesServer({ items: ALL, ...opts });
  const app = renderApp(path, { me });
  return { ...pitches, app, user: userEvent.setup() };
}

describe('очередь', () => {
  test('строки из мока: площадка, добавил, город, флаг; по умолчанию — все виды', async () => {
    const { seen } = setup();
    await page();
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(4));
    for (const h of ['Площадка', 'Добавил', 'Город', 'Флаг', 'Ждёт'])
      expect(within(t).getByRole('columnheader', { name: h })).toBeInTheDocument();
    const [fresh, edit, photos] = rows(t) as HTMLElement[];
    expect(fresh).toHaveTextContent('Коробка на Ленина 14');
    expect(fresh).toHaveTextContent('kosta_10');
    expect(fresh).toHaveTextContent('Ставрополь');
    expect(fresh).toHaveTextContent('Дубль рядом');
    expect(edit).toHaveTextContent('vova.sever');
    expect(edit).toHaveTextContent('Предложение правки');
    expect(photos).toHaveTextContent('misha_gk');
    expect(photos).toHaveTextContent('1 новое фото');
    expect(lists(seen)[0]?.has('kind')).toBe(false);
  });

  test('флага нет — «Чисто»', async () => {
    setup(mePitches, { items: [newItem({ flags: [] })] });
    const t = await table();
    await waitFor(() => expect(rows(t)[0]).toHaveTextContent('Чисто'));
  });

  test('вкладки фильтруют kind: адрес, запрос и строки', async () => {
    const { seen, app, user } = setup();
    await table();
    const cases = [
      ['Новые', 'new', 'Коробка на Ленина 14'],
      ['Правки', 'edit', 'Предложение правки'],
      ['Новые фото', 'photos', 'новое фото'],
      ['Жалобы на фото', 'photo_report', 'жалобы'],
    ] as const;
    for (const [tab, kind, text] of cases) {
      await user.click(screen.getByRole('tab', { name: tab }));
      await waitFor(() => expect(app.at()).toBe(`/pitches?tab=${kind}`));
      await waitFor(() => expect(lists(seen).at(-1)?.get('kind')).toBe(kind));
      const t = await table();
      await waitFor(() => expect(rows(t)).toHaveLength(1));
      expect(rows(t)[0]).toHaveTextContent(text);
    }
    await user.click(screen.getByRole('tab', { name: 'Все' }));
    await waitFor(() => expect(app.at()).toBe('/pitches'));
    await waitFor(() => expect(lists(seen).at(-1)?.has('kind')).toBe(false));
  });

  test('незнакомая вкладка из адреса — все виды', async () => {
    const { seen } = setup(mePitches, {}, '/pitches?tab=archive');
    await table();
    await waitFor(() => expect(lists(seen)[0]?.has('kind')).toBe(false));
    expect(screen.getByRole('tab', { name: 'Все' })).toHaveAttribute('aria-selected', 'true');
  });

  test('без хранилища — ни вкладок фото, ни чипа «Без фото»', async () => {
    setup(mePitches, { photosAvailable: false });
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(2));
    expect(screen.queryByRole('tab', { name: 'Новые фото' })).toBeNull();
    expect(screen.queryByRole('tab', { name: 'Жалобы на фото' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Без фото' })).toBeNull();
    expect(screen.getByRole('tab', { name: 'Новые' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Дубль рядом' })).toBeInTheDocument();
  });

  test('с хранилищем — вкладки фото и чип «Без фото» есть', async () => {
    setup();
    await table();
    expect(await screen.findByRole('tab', { name: 'Новые фото' })).toBeInTheDocument();
    expect(screen.getByRole('tab', { name: 'Жалобы на фото' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Без фото' })).toBeInTheDocument();
  });

  test('вкладка фото из адреса без хранилища — все виды', async () => {
    const { seen } = setup(mePitches, { photosAvailable: false }, '/pitches?tab=photos');
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(2));
    expect(lists(seen).at(-1)?.has('kind')).toBe(false);
    expect(screen.getByRole('tab', { name: 'Все' })).toHaveAttribute('aria-selected', 'true');
  });

  test('жалоба на фото: число жалоб, причины с количеством, подсказка у «людей»', async () => {
    setup(mePitches, { items: [reportItem()] });
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(1));
    const row = rows(t)[0] as HTMLElement;
    expect(row).toHaveTextContent('3 жалобы');
    expect(row).toHaveTextContent('Люди или номера машин · 2');
    expect(row).toHaveTextContent('Другое · 1');
    expect(row).toHaveTextContent('Фото с человеком по обращению снимаем в течение суток');
  });

  test('без причины «люди» — подсказки нет', async () => {
    setup(mePitches, { items: [reportItem({ reasons: [{ code: 'offensive', count: 1 }] })] });
    const t = await table();
    await waitFor(() => expect(rows(t)[0]).toHaveTextContent('Оскорбительное · 1'));
    expect(screen.queryByText(/снимаем в течение суток/)).toBeNull();
  });

  test('чип флага — в адресе и в запросе', async () => {
    const { seen, app, user } = setup();
    await table();
    await user.click(screen.getByRole('button', { name: 'Дубль рядом' }));
    await waitFor(() => expect(app.at()).toBe('/pitches?flag=duplicate_nearby'));
    await waitFor(() => expect(lists(seen).at(-1)?.get('flag')).toBe('duplicate_nearby'));
  });

  test('поиск — q в запросе; «--» без букв и цифр не уходит', async () => {
    const { seen, user } = setup();
    await table();
    const box = screen.getByRole('searchbox', { name: 'Поиск' });
    await user.type(box, 'ленина');
    await waitFor(() => expect(lists(seen).at(-1)?.get('q')).toBe('ленина'));
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(1));
    await user.clear(box);
    await user.type(box, '--');
    await waitFor(() => expect(lists(seen).at(-1)?.has('q')).toBe(false));
  });

  test('город — фильтр в адресе и в запросе', async () => {
    const { seen, app, user } = setup(mePitches, { items: [newItem(), OTHER_CITY_ITEM] });
    await table();
    await user.click(screen.getByRole('button', { name: 'Ещё фильтры' }));
    await pick(user, 'Город', /^Пятигорск/);
    await waitFor(() => expect(app.at()).toBe(`/pitches?city=${CITY_OTHER}`));
    await waitFor(() => expect(lists(seen).at(-1)?.get('city_id')).toBe(CITY_OTHER));
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(1));
    expect(rows(t)[0]).toHaveTextContent('Манеж «Спартак»');
  });

  test('модератор — только его города: в очереди и в фильтре', async () => {
    const { user } = setup(meModPitches, {
      items: [newItem(), OTHER_CITY_ITEM],
      scope: [CITY_OWN],
    });
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(1));
    expect(rows(t)[0]).toHaveTextContent('Коробка на Ленина 14');
    expect(screen.queryByText('Манеж «Спартак»')).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Ещё фильтры' }));
    await waitFor(async () =>
      expect((await openOptions(user, 'Город')).map((o) => o.value)).toEqual(['', CITY_OWN]),
    );
  });

  test('«Открыть» — карточка поля; у правки — экран предложения', async () => {
    const { app, user } = setup(mePitches, { items: [newItem(), editItem()] });
    const t = await table();
    await waitFor(() => expect(rows(t)).toHaveLength(2));
    await user.click(
      within(rows(t)[1] as HTMLElement).getByRole('button', {
        name: 'Открыть: Коробка у школы 25',
      }),
    );
    await waitFor(() => expect(app.at()).toBe(`/pitches/edits/${PROPOSAL_ID}`));
    await app.back();
    const back = await table();
    await waitFor(() => expect(rows(back)).toHaveLength(2));
    await user.click(
      within(rows(back)[0] as HTMLElement).getByRole('button', {
        name: 'Открыть: Коробка на Ленина 14',
      }),
    );
    await waitFor(() => expect(app.at()).toBe(`/pitches/${PITCH_ID}`));
  });

  test('пусто — «Очередь пуста»', async () => {
    setup(mePitches, { items: [] });
    expect(await screen.findByText('Очередь пуста')).toBeInTheDocument();
  });

  test('без права — «Нет доступа к разделу», запросов очереди нет', async () => {
    const { seen } = setup(meOwner);
    expect(await screen.findByText('Нет доступа к разделу')).toBeInTheDocument();
    expect(seen.queue).toEqual([]);
  });
});
