// Превью приглашения в команду для страницы /t/<slug> (спека teams §3.4, §7.4, Р28): код ссылки лежит во фрагменте
// адреса, сервер страницы его не видит — клиентский компонент шлёт код сюда в теле POST (не в адресе: адрес попадает
// в журналы). Обработчик ходит в API как BFF (apiServer: код — заголовком X-WF-Invite-Code, IP гостя, язык страницы)
// и отдаёт только поля экрана (inviteView). Ответы: 200 — превью; 404 — «недействительна» (код другой формы — без
// запроса к API, или 404 teams.invite_invalid); 502 — сбой API (любой другой ответ, обрыв сети). Всегда no-store;
// кода нет ни в ответе, ни в логе. Только POST — иное Next отклоняет 405.
import { getLocale } from 'next-intl/server';
import { apiServer } from '../../../api/server';
import type { Locale } from '../../../i18n/messages';
import { inviteCode, inviteView, unexpected } from '../../t/[slug]/invite';

const NO_STORE = { 'Cache-Control': 'no-store' };

export async function POST(request: Request): Promise<Response> {
  const code = inviteCode(await bodyCode(request));
  if (code === null) return reply(404, { kind: 'invalid' });

  const locale = (await getLocale()) as Locale;
  let view;
  try {
    view = inviteView(await apiServer(locale).previewTeamInvite(code));
  } catch {
    // обрыв сети до API или 200 не JSON; текст исключения не пишем — в нём мог бы быть адрес
    console.error('teams: превью приглашения — API не ответил');
    return reply(502, { kind: 'error' });
  }
  if (view.kind === 'invalid') return reply(404, { kind: 'invalid' });
  if (view.kind === 'error') {
    console.error(unexpected(view.status).message);
    return reply(502, { kind: 'error' });
  }
  return reply(200, { team: view.team, mode: view.mode });
}

// Поле code из тела JSON; не JSON или не объект — undefined (дальше — та же «недействительна»).
async function bodyCode(request: Request): Promise<unknown> {
  try {
    const body: unknown = await request.json();
    return typeof body === 'object' && body !== null
      ? (body as { code?: unknown }).code
      : undefined;
  } catch {
    return undefined;
  }
}

function reply(status: number, body: unknown): Response {
  return Response.json(body, { status, headers: NO_STORE });
}
