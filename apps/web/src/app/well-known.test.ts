// Ссылки в приложение (спека players §8.4): /.well-known/* из конфига; тест рядом с app/, а не в .well-known —
// каталоги с точкой глоб Vitest не обходит.
import { afterEach, describe, expect, test, vi } from 'vitest';
import { GET as aasa } from './.well-known/apple-app-site-association/route';
import { GET as assetlinks } from './.well-known/assetlinks.json/route';

afterEach(() => vi.unstubAllEnvs());

describe('/.well-known/apple-app-site-association', () => {
  test.each([
    ['не задан', undefined],
    ['пусто', ''],
    ['пробелы и запятые', ' , '],
  ])('%s → 404', async (_n, v) => {
    vi.stubEnv('WEB_IOS_APP_IDS', v);
    const res = await aasa();
    expect(res.status).toBe(404);
  });

  test('заданы — ровно ожидаемый JSON, пути /p/* и /t/*', async () => {
    vi.stubEnv('WEB_IOS_APP_IDS', ' ABCDE12345.app.wf.ios , FGHIJ67890.app.wf.beta ');
    const res = await aasa();
    expect(res.status).toBe(200);
    expect(res.headers.get('Content-Type')).toBe('application/json');
    expect(await res.json()).toStrictEqual({
      applinks: {
        details: [
          {
            appIDs: ['ABCDE12345.app.wf.ios', 'FGHIJ67890.app.wf.beta'],
            components: [{ '/': '/p/*' }, { '/': '/t/*' }],
          },
        ],
      },
    });
  });
});

describe('/.well-known/assetlinks.json', () => {
  test.each([
    ['не задан', undefined],
    ['пусто', ''],
    ['пробелы и запятые', ' ,, '],
  ])('%s → 404', async (_n, v) => {
    vi.stubEnv('WEB_ANDROID_APPS', v);
    const res = await assetlinks();
    expect(res.status).toBe(404);
  });

  test('заданы — ровно ожидаемый JSON', async () => {
    const sha1 =
      'AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99:AA:BB:CC:DD:EE:FF:00:11:22:33:44:55:66:77:88:99';
    const sha2 =
      '11:22:33:44:55:66:77:88:99:00:AA:BB:CC:DD:EE:FF:11:22:33:44:55:66:77:88:99:00:AA:BB:CC:DD:EE:FF';
    vi.stubEnv('WEB_ANDROID_APPS', ` app.wf.android|${sha1} , app.wf.beta|${sha2}`);
    const res = await assetlinks();
    expect(res.status).toBe(200);
    expect(res.headers.get('Content-Type')).toBe('application/json');
    const target = (pkg: string, sha: string) => ({
      relation: ['delegate_permission/common.handle_all_urls'],
      target: { namespace: 'android_app', package_name: pkg, sha256_cert_fingerprints: [sha] },
    });
    expect(await res.json()).toStrictEqual([
      target('app.wf.android', sha1),
      target('app.wf.beta', sha2),
    ]);
  });

  test('запись без «|», пакета или отпечатка — ошибка конфига, а не молча урезанный файл', async () => {
    vi.stubEnv('WEB_ANDROID_APPS', 'app.wf.android');
    await expect(assetlinks()).rejects.toThrow(/WEB_ANDROID_APPS/);
    vi.stubEnv('WEB_ANDROID_APPS', '|AA:BB');
    await expect(assetlinks()).rejects.toThrow(/WEB_ANDROID_APPS/);
    vi.stubEnv('WEB_ANDROID_APPS', 'app.wf.android|');
    await expect(assetlinks()).rejects.toThrow(/WEB_ANDROID_APPS/);
  });
});
