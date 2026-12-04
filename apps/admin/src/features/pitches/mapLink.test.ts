import { describe, expect, test } from 'vitest';
import { MAP_LINK_TEMPLATE, mapLink } from './mapLink';

// Ссылка «Открыть на карте» (спека pitches §7.3, Р32): Яндекс.Карты, метка pt — «долгота, широта» (перепутанный
// порядок уводит точку Ставрополя в Сомали); шаблон — одна константа.

describe('mapLink', () => {
  test('порядок «долгота, широта», масштаб 17, слой «схема»', () => {
    expect(mapLink(45.04484, 41.96834)).toBe(
      'https://yandex.ru/maps/?pt=41.96834,45.04484&z=17&l=map',
    );
  });

  test('шаблон — одна константа', () => {
    expect(MAP_LINK_TEMPLATE).toBe('https://yandex.ru/maps/?pt={lon},{lat}&z=17&l=map');
  });

  test('крайние значения: южная и западная полушария, ноль, крошечные доли — без экспоненты', () => {
    expect(mapLink(-33.8688, -151.2093)).toBe(
      'https://yandex.ru/maps/?pt=-151.2093,-33.8688&z=17&l=map',
    );
    expect(mapLink(0, 0)).toBe('https://yandex.ru/maps/?pt=0,0&z=17&l=map');
    // 1e-7 в String() — «1e-7»; Яндекс такое не разберёт: точность — 6 знаков (~0,1 м)
    expect(mapLink(0.0000001, 90)).toBe('https://yandex.ru/maps/?pt=90,0&z=17&l=map');
    expect(mapLink(90, -180)).toBe('https://yandex.ru/maps/?pt=-180,90&z=17&l=map');
  });
});
