import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { CITY_OTHER, CITY_OWN } from '../../test/me';
import {
  adminPitch,
  meModPitches,
  mePitches,
  meSupportPitches,
  PHOTO_ID,
  photoReport,
  PITCH_ID,
  pitchesServer,
  SIMILAR_ID,
} from '../../test/pitches';
import { staffServer } from '../../test/staff';
import { mapLink } from './mapLink';

// Карточка поля (спека pitches §7.3, §7.4; план pitches Task 11) — только чтение: поля, фото (без хранилища блока
// нет), «Что нашёл алгоритм» / «Замечаний нет», «Похожие рядом» со статусом и расстоянием, координаты и «Открыть на
// карте» (новая вкладка, без доступа к окну админки); комментарии жалоб — только при pitches.photo_reports.read
// (Р36: без права запроса нет); 404 и id не uuid — «не найдена или вне ваших городов».

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

const PATH = `/pitches/${PITCH_ID}`;

function setup(me = mePitches, opts: Parameters<typeof pitchesServer>[0] = {}, path = PATH) {
  staffServer();
  const pitches = pitchesServer(opts);
  const app = renderApp(path, { me });
  return { ...pitches, app, user: userEvent.setup() };
}

const heading = () => screen.findByRole('heading', { level: 1, name: 'Коробка на Ленина 14' });
const section = (name: string) => screen.getByRole('region', { name });
const tick = () => act(() => new Promise((r) => setTimeout(r, 50)));

describe('карточка', () => {
  test('поля: адрес, район, покрытие, форматы, цена, заметка, статус', async () => {
    setup();
    await heading();
    const fields = section('Площадка');
    expect(fields).toHaveTextContent('ул. Ленина, 14, во дворе');
    expect(fields).toHaveTextContent('Юго-Западный');
    expect(fields).toHaveTextContent('Искусственный газон');
    expect(fields).toHaveTextContent('5×5, 6×6');
    expect(fields).toHaveTextContent(/2\s?500,00\s₽/);
    expect(fields).toHaveTextContent('Вход со стороны стадиона, калитка открыта до 22:00');
    expect(fields).toHaveTextContent('kosta_10');
    expect(within(fields).getByText('На проверке')).toBeInTheDocument();
  });

  test('флагов нет — «Замечаний нет»', async () => {
    setup(mePitches, { pitches: [adminPitch({ flags: [] })] });
    await heading();
    expect(screen.getByRole('region', { name: 'Замечаний нет' })).toBeInTheDocument();
    expect(screen.queryByRole('region', { name: 'Что нашёл алгоритм' })).toBeNull();
  });

  test('флаги — «Что нашёл алгоритм», у дубля — имя и расстояние ближайшего', async () => {
    setup(mePitches, {
      pitches: [adminPitch({ flags: ['duplicate_nearby', 'no_photo', 'far_from_center'] })],
    });
    await heading();
    const block = section('Что нашёл алгоритм');
    expect(block).toHaveTextContent('Дубль рядом: «Коробка у школы 25» в 80 м');
    expect(block).toHaveTextContent('Фото нет');
    expect(block).toHaveTextContent('Точка дальше 30 км от центра города');
    expect(screen.queryByRole('region', { name: 'Замечаний нет' })).toBeNull();
  });

  test('«Похожие рядом» — название, статус, расстояние; переход в карточку похожего', async () => {
    const { app, user } = setup(mePitches, {
      pitches: [
        adminPitch(),
        adminPitch({ id: SIMILAR_ID, name: 'Коробка у школы 25', similar: [], flags: [] }),
      ],
    });
    await heading();
    const list = within(section('Похожие рядом')).getAllByRole('listitem');
    expect(list).toHaveLength(2);
    expect(list[0]).toHaveTextContent('Коробка у школы 25');
    expect(list[0]).toHaveTextContent('Опубликована');
    expect(list[0]).toHaveTextContent('80 м');
    expect(list[1]).toHaveTextContent('Двор на Ленина');
    expect(list[1]).toHaveTextContent('На проверке');
    expect(list[1]).toHaveTextContent('140 м');
    await user.click(
      within(list[0] as HTMLElement).getByRole('button', { name: 'Коробка у школы 25' }),
    );
    await waitFor(() => expect(app.at()).toBe(`/pitches/${SIMILAR_ID}`));
    await screen.findByRole('heading', { level: 1, name: 'Коробка у школы 25' });
    expect(
      within(section('Похожие рядом')).getByText('Других площадок в 150 м нет'),
    ).toBeInTheDocument();
  });

  test('координаты и «Открыть на карте» — OpenStreetMap в новой вкладке, без доступа к окну', async () => {
    setup();
    await heading();
    expect(section('Площадка')).toHaveTextContent('45.04484, 41.96834');
    const link = screen.getByRole('link', { name: /Открыть на карте/ });
    expect(link).toHaveAttribute('href', mapLink(45.04484, 41.96834));
    expect(link.getAttribute('href')).toMatch(/^https:\/\/www\.openstreetmap\.org\//);
    expect(link).toHaveAttribute('target', '_blank');
    expect(link.getAttribute('rel')?.split(' ')).toEqual(
      expect.arrayContaining(['noopener', 'noreferrer']),
    );
  });

  test('фото: миниатюра, кто добавил, «не просмотрено»', async () => {
    setup();
    await heading();
    const photos = section('Фото');
    expect(within(photos).getByRole('img', { name: 'Фото от misha_gk' })).toBeInTheDocument();
    expect(photos).toHaveTextContent('Не просмотрено');
  });

  test('без хранилища — блока фото нет', async () => {
    setup(mePitches, { photosAvailable: false });
    await heading();
    expect(screen.queryByRole('region', { name: 'Фото' })).toBeNull();
  });
});

describe('жалобы на фото', () => {
  test('с правом — комментарии жалоб и подсказка у «людей»', async () => {
    const { seen } = setup(mePitches, { reports: { [PHOTO_ID]: [photoReport()] } });
    await heading();
    const photos = section('Фото');
    expect(
      await within(photos).findByText('На фото мой ребёнок, уберите, пожалуйста'),
    ).toBeInTheDocument();
    expect(photos).toHaveTextContent('Люди или номера машин');
    expect(photos).toHaveTextContent('Фото с человеком по обращению снимаем в течение суток');
    expect(seen.reports).toEqual([{ pitchId: PITCH_ID, photoId: PHOTO_ID }]);
  });

  test('модератор своего города — запрос идёт', async () => {
    const { seen } = setup(meModPitches, { scope: [CITY_OWN] });
    await heading();
    await waitFor(() => expect(seen.reports).toHaveLength(1));
  });

  test('без права — комментарии не запрашиваются', async () => {
    const { seen } = setup(meSupportPitches, { reports: { [PHOTO_ID]: [photoReport()] } });
    await heading();
    await tick();
    expect(seen.reports).toHaveLength(0);
    expect(screen.queryByText('На фото мой ребёнок, уберите, пожалуйста')).toBeNull();
  });
});

describe('ответы', () => {
  test('404 — «Площадка не найдена или вне ваших городов»', async () => {
    setup(mePitches, { pitches: [] });
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Площадка не найдена или вне ваших городов',
      }),
    ).toBeInTheDocument();
  });

  test('модератору чужой город — тот же 404', async () => {
    setup(meModPitches, { pitches: [adminPitch({ city_id: CITY_OTHER })], scope: [CITY_OWN] });
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Площадка не найдена или вне ваших городов',
      }),
    ).toBeInTheDocument();
  });

  test('id не uuid — «не найдена» без запроса', async () => {
    const { seen } = setup(mePitches, {}, '/pitches/not-a-uuid');
    expect(
      await screen.findByRole('heading', {
        level: 1,
        name: 'Площадка не найдена или вне ваших городов',
      }),
    ).toBeInTheDocument();
    expect(seen.cards).toHaveLength(0);
  });
});
