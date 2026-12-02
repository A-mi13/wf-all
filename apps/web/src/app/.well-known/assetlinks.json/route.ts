// App Links Android (спека players §3.6, §8.4): ссылки сайта открывают приложение, если оно установлено.
// WEB_ANDROID_APPS — «package|sha256» через запятую (отпечаток сертификата подписи); пусто — 404.

// конфиг читается на каждом запросе, а не при сборке
export const dynamic = 'force-dynamic';

export async function GET(): Promise<Response> {
  const entries = (process.env.WEB_ANDROID_APPS ?? '')
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
  if (entries.length === 0) return new Response(null, { status: 404 });
  const body = entries.map((entry, i) => {
    const [pkg = '', sha = '', ...rest] = entry.split('|').map((s) => s.trim());
    // ошибка конфига видна сразу (500), а не урезанным файлом, с которым ссылки молча открывают веб
    if (!pkg || !sha || rest.length > 0) {
      throw new Error(`WEB_ANDROID_APPS: запись №${i + 1} — ожидается «package|sha256»`);
    }
    return {
      relation: ['delegate_permission/common.handle_all_urls'],
      target: { namespace: 'android_app', package_name: pkg, sha256_cert_fingerprints: [sha] },
    };
  });
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } });
}
