import { describe, expect, test } from 'vitest';
import type { AppMinVersionResult } from '../../../api/server';
import { previewBase, storeLink } from './meta';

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
