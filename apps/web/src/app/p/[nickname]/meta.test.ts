import { describe, expect, test } from 'vitest';
import type { AppMinVersionResult } from '../../../api/server';
import { NICK_BOX, nickFontSize, previewBase, storeLink } from './meta';

describe('previewBase', () => {
  test('origin задан — metadataBase от него', () => {
    expect(previewBase('https://wf.example')).toEqual({
      metadataBase: new URL('https://wf.example'),
    });
  });

  test.each([
    ['не задан', undefined],
    ['пусто', ''],
    ['не URL', 'wf.example'],
    ['не http(s)', 'ftp://wf.example'],
  ])('%s — og:image не ставится (а не localhost)', (_n, origin) => {
    expect(previewBase(origin)).toEqual({ noImage: true });
  });
});

describe('storeLink', () => {
  const ok = (store_url: string | null): PromiseSettledResult<AppMinVersionResult> => ({
    status: 'fulfilled',
    value: {
      ok: true,
      version: { platform: 'ios', min_version: null, recommended_version: null, store_url },
    },
  });

  test('https store_url — ссылка', () => {
    expect(storeLink('ios', ok('https://apps.apple.com/app/id1'))).toEqual({
      platform: 'ios',
      url: 'https://apps.apple.com/app/id1',
    });
  });

  test.each([
    ['store_url null', ok(null)],
    ['store_url пустой', ok('')],
    ['не https', ok('http://apps.apple.com/app/id1')],
    ['javascript:', ok('javascript:alert(1)')],
    ['ответ не 200', { status: 'fulfilled', value: { ok: false, status: 500 } } as const],
    ['сеть упала', { status: 'rejected', reason: new TypeError('fetch failed') } as const],
  ])('%s — кнопки нет', (_n, result) => {
    expect(storeLink('android', result)).toBeNull();
  });
});

describe('nickFontSize', () => {
  // худший случай — каждый символ шириной 1 em (самые широкие буквы Oswald 600 в Satori — до 0,97 em:
  // Ꙗ 0,97, Љ 0,87, Щ 0,86, Ш 0,80, W 0,70); колонка текста превью — NICK_BOX px
  test.each([1, 6, 7, 12, 15, 20])(
    '%i символов — ник шириной ≤ колонки при 1 em на символ',
    (n) => {
      const size = nickFontSize('Ш'.repeat(n));
      expect(size * n).toBeLessThanOrEqual(NICK_BOX);
      expect(size).toBeLessThanOrEqual(96);
    },
  );

  test('короткий ник — 96 px, как в макете превью', () => {
    expect(nickFontSize('kosta')).toBe(96);
  });

  test('длина — в символах, а не в UTF-16', () => {
    expect(nickFontSize('𝔸'.repeat(10))).toBe(nickFontSize('a'.repeat(10)));
  });
});
