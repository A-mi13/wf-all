import { describe, expect, test } from 'vitest';
import { MAP_LINK_TEMPLATE, mapLink } from './mapLink';

// Ссылка «Открыть на карте» (спека pitches §7.3, Р32; российские сервисы не используем — решение пользователя 08.12):
// OpenStreetMap, метка mlat/mlon и центр карты #map=<масштаб>/<широта>/<долгота> (перепутанный порядок уводит точку
// Ставрополя в Сомали); шаблон — одна константа.

describe('mapLink', () => {
  test('метка mlat — широта, mlon — долгота; центр #map=17/широта/долгота', () => {
    expect(mapLink(45.04484, 41.96834)).toBe(
      'https://www.openstreetmap.org/?mlat=45.04484&mlon=41.96834#map=17/45.04484/41.96834',
    );
  });

  test('шаблон — одна константа', () => {
    expect(MAP_LINK_TEMPLATE).toBe(
      'https://www.openstreetmap.org/?mlat={lat}&mlon={lon}#map=17/{lat}/{lon}',
    );
  });

  test('крайние значения: южная и западная полушария, ноль, крошечные доли — без экспоненты', () => {
    expect(mapLink(-33.8688, -151.2093)).toBe(
      'https://www.openstreetmap.org/?mlat=-33.8688&mlon=-151.2093#map=17/-33.8688/-151.2093',
    );
    expect(mapLink(0, 0)).toBe('https://www.openstreetmap.org/?mlat=0&mlon=0#map=17/0/0');
    // 1e-7 в String() — «1e-7»; карта такое не разберёт: точность — 6 знаков (~0,1 м)
    expect(mapLink(0.0000001, 90)).toBe(
      'https://www.openstreetmap.org/?mlat=0&mlon=90#map=17/0/90',
    );
    expect(mapLink(90, -180)).toBe(
      'https://www.openstreetmap.org/?mlat=90&mlon=-180#map=17/90/-180',
    );
  });
});
