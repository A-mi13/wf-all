// Серверный клиент публичного API (спека players §8.1): страницы и картинки веба ходят в API из серверного
// кода как BFF — с секретом BFF, IP гостя и языком страницы (спека бэкенда §8.4). Только сервер: секрет и
// типы API в браузер не попадают.
import 'server-only';
import { headers } from 'next/headers';
import type { Locale } from '../i18n/messages';
import { clientIp } from './client-ip';
import type { components } from './gen/public';

export type PublicPlayerCard = components['schemas']['PublicPlayerCard'];
export type AppPlatform = components['schemas']['AppPlatform'];
export type AppMinVersion = components['schemas']['AppMinVersion'];

export type PublicPlayerCardResult =
  { ok: true; card: PublicPlayerCard } | { ok: false; status: number };

export type AppMinVersionResult =
  { ok: true; version: AppMinVersion } | { ok: false; status: number };

export type TeamInvitePreview = components['schemas']['TeamInvitePreview'];
export type TeamPreview = components['schemas']['TeamPreview'];
export type TeamInviteMode = components['schemas']['TeamInviteMode'];

// code — поле code из тела problem, если оно разобралось (странице нужен 404 именно teams.invite_invalid)
export type TeamInvitePreviewResult =
  { ok: true; preview: TeamInvitePreview } | { ok: false; status: number; code?: string };

// Длина ника в пути у API — 1–64 символа после раскодирования (длиннее — 400 validation.failed, контракт
// getPublicPlayerCard). Странице нужен единый 404, поэтому длиннее — 404 без запроса к API.
const MAX_NICKNAME = 64;

const apiOrigin = () => process.env.WF_API_ORIGIN || 'http://127.0.0.1:8080';

export function apiServer(locale: Locale) {
  return {
    async getPublicPlayerCard(nickname: string): Promise<PublicPlayerCardResult> {
      const length = [...nickname].length;
      if (length === 0 || length > MAX_NICKNAME) return { ok: false, status: 404 };
      const res = await fetch(`${apiOrigin()}/v1/public/players/${encodeURIComponent(nickname)}`, {
        // без кэша Next: отзыв согласия действует со следующего запроса (спека §8.1, ревью C1)
        cache: 'no-store',
        headers: await bffHeaders(locale),
      });
      if (!res.ok) {
        // тело ошибки дочитывается, а не отменяется: body.cancel() у fetch Next 16.4 в собранной сборке не
        // завершается — ответ 404 страницы висел (найдено e2e prod-card)
        await res.arrayBuffer();
        return { ok: false, status: res.status };
      }
      return { ok: true, card: (await res.json()) as PublicPlayerCard };
    },

    // Версии приложения (спека platform, getAppMinVersion): store_url — ссылка на магазин для кнопок карточки.
    async getAppMinVersion(platform: AppPlatform): Promise<AppMinVersionResult> {
      const res = await fetch(
        `${apiOrigin()}/v1/app/min-version?platform=${encodeURIComponent(platform)}`,
        {
          cache: 'no-store',
          headers: await bffHeaders(locale),
        },
      );
      if (!res.ok) {
        await res.arrayBuffer();
        return { ok: false, status: res.status };
      }
      return { ok: true, version: (await res.json()) as AppMinVersion };
    },

    // Превью команды по коду ссылки (спека teams §3.4, previewTeamInvite): код — только в заголовке
    // X-WF-Invite-Code, не в пути и не в query — адрес запроса попадает в журналы доступа (Р56).
    async previewTeamInvite(code: string): Promise<TeamInvitePreviewResult> {
      const h = await bffHeaders(locale);
      h.set('X-WF-Invite-Code', code);
      const res = await fetch(`${apiOrigin()}/v1/team-invites/preview`, {
        cache: 'no-store',
        headers: h,
      });
      if (!res.ok) return { ok: false, status: res.status, ...problemCode(await res.text()) };
      return { ok: true, preview: (await res.json()) as TeamInvitePreview };
    },
  };
}

// Код ошибки из тела problem; тело дочитывается целиком (как arrayBuffer() выше), не JSON — без кода.
function problemCode(body: string): { code?: string } {
  try {
    const code: unknown = (JSON.parse(body) as { code?: unknown } | null)?.code;
    return typeof code === 'string' ? { code } : {};
  } catch {
    return {};
  }
}

async function bffHeaders(locale: Locale): Promise<Headers> {
  const h = new Headers({ 'Accept-Language': locale });
  const secret = process.env.WEB_BFF_SECRET;
  if (secret) h.set('X-WF-BFF-Secret', secret);
  const ip = clientIp(await headers());
  if (ip) h.set('X-WF-Client-IP', ip);
  return h;
}
