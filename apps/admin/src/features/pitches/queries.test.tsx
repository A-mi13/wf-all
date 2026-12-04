import { screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, test } from 'vitest';
import { reauthBus } from '../../app/reauth';
import { renderApp } from '../../test/app';
import { meOwner } from '../../test/me';
import { mePitches, newItem, pitchesServer } from '../../test/pitches';
import { http, server } from '../../test/server';

// Счётчик «Площадки» в меню (спека pitches §7.3, R14): вся очередь (без kind) фоном (X-WF-Background: 1, limit=100),
// «99+» — 100 строк или next_cursor; без права — ни пункта, ни запроса.

afterEach(() => {
  reauthBus.reject();
  sessionStorage.clear();
});

// «Мой доступ» — экран без очереди: запросы очереди идут только от счётчика.
function meServer() {
  server.use(
    http.get('/v1/staff/me/mfa', ({ response }) =>
      response(200).json({ confirmed_at: '2026-10-01T09:12:00Z', recovery_codes_left: 8 }),
    ),
    http.get('/v1/staff/me/sessions', ({ response }) => response(200).json({ items: [] })),
    http.get('/v1/geo/cities', ({ response }) =>
      response(200).json({ items: [], next_cursor: null }),
    ),
  );
}

const many = (n: number) =>
  Array.from({ length: n }, (_, i) =>
    newItem({
      pitch: {
        id: `0193b2d4-6a1e-7c3f-9b2d-${String(i + 100).padStart(12, '0')}`,
        name: `Поле ${i}`,
        city_id: newItem().pitch.city_id,
        city_name: 'Ставрополь',
      },
    }),
  );
const counter = () => screen.getByRole('link', { name: /^Площадки/ });

describe('счётчик «Площадки»', () => {
  test('число у пункта; запрос — вся очередь, limit=100, фоном', async () => {
    meServer();
    const { seen } = pitchesServer({ items: many(3) });
    renderApp('/me', { me: mePitches });
    await waitFor(() =>
      expect(counter()).toHaveAccessibleName('Площадки 3 элемента ждут проверки'),
    );
    expect(seen.queue[0]?.get('limit')).toBe('100');
    expect(seen.queue[0]?.has('kind')).toBe(false);
    expect(seen.background).toEqual(['1']);
  });

  test('100 строк — «99+»', async () => {
    meServer();
    pitchesServer({ items: many(120), pageSize: 100 });
    renderApp('/me', { me: mePitches });
    await waitFor(() => expect(within(counter()).getByText('99+')).toBeInTheDocument());
  });

  test('меньше 100 строк, но есть next_cursor — «99+»', async () => {
    meServer();
    pitchesServer({ items: many(30), pageSize: 20 });
    renderApp('/me', { me: mePitches });
    await waitFor(() => expect(within(counter()).getByText('99+')).toBeInTheDocument());
  });

  test('без права — ни пункта, ни запроса', async () => {
    meServer();
    const { seen } = pitchesServer({ items: many(3) });
    renderApp('/me', { me: meOwner });
    await screen.findByRole('heading', { level: 1, name: 'Мой доступ' });
    expect(screen.queryByRole('link', { name: /^Площадки/ })).toBeNull();
    expect(seen.queue).toEqual([]);
  });
});
