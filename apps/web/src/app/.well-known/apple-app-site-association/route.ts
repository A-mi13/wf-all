// Universal Links iOS (спека players §3.6, §8.4; teams §7.4, R11): ссылки /p/* и /t/* открывают приложение, если
// оно установлено. WEB_IOS_APP_IDS — «TEAMID.bundle» через запятую; пусто — 404, и ссылка всегда открывает веб.

// конфиг читается на каждом запросе, а не при сборке
export const dynamic = 'force-dynamic';

export async function GET(): Promise<Response> {
  const appIDs = (process.env.WEB_IOS_APP_IDS ?? '')
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
  if (appIDs.length === 0) return new Response(null, { status: 404 });
  const body = {
    applinks: { details: [{ appIDs, components: [{ '/': '/p/*' }, { '/': '/t/*' }] }] },
  };
  return new Response(JSON.stringify(body), { headers: { 'Content-Type': 'application/json' } });
}
