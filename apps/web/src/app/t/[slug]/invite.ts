// Ссылка-приглашение в команду /t/<slug>#invite=<код> (спека teams §3.4, §7.4, Р28): форма кода из фрагмента адреса
// и разбор ответа превью. Код — во фрагменте: браузер не шлёт его на сервер (журналы CDN и хостинга, Referer, кэш).
// Без server-only и next-intl — чистые функции (их зовут и клиентский компонент, и обработчик превью); типы ответа —
// только импортом типов.
import type { TeamInviteMode, TeamInvitePreviewResult, TeamPreview } from '../../../api/server';

// Код ссылки — 128 бит в base64url без паддинга: ровно 22 знака (контракт TeamJoinByInvite.code)
const INVITE_CODE = /^[A-Za-z0-9_-]{22}$/;

export type InviteParam = { kind: 'none' } | { kind: 'invalid' } | { kind: 'code'; code: string };

// Фрагмент location.hash («#invite=<код>&…», разбор — как параметры): invite нет — «Откройте приложение»; другая
// форма (пусто, длина, алфавит, повтор параметра) — «Ссылка недействительна» без запроса. Query адреса не читается.
export function inviteFromHash(hash: string): InviteParam {
  const values = new URLSearchParams(hash.replace(/^#/, '')).getAll('invite');
  if (values.length === 0) return { kind: 'none' };
  const code = values.length === 1 ? inviteCode(values[0]) : null;
  return code === null ? { kind: 'invalid' } : { kind: 'code', code };
}

// Код из недоверенного значения (тело запроса обработчика превью): строка ровно формы кода — код, иначе null.
export function inviteCode(raw: unknown): string | null {
  return typeof raw === 'string' && INVITE_CODE.test(raw) ? raw : null;
}

// Поля, которые страница показывает: без людей (спека §3.4); прочее из ответа до разметки не доходит.
export type InviteTeam = Pick<
  TeamPreview,
  'name' | 'city_name' | 'primary_format' | 'active_count' | 'min_age' | 'max_age'
>;

export type InviteView =
  | { kind: 'preview'; team: InviteTeam; mode: TeamInviteMode | null }
  | { kind: 'invalid' }
  | { kind: 'error'; status: number };

const MODES: readonly string[] = ['request', 'direct'] satisfies TeamInviteMode[];

// 404 teams.invite_invalid — недействительна (один ответ на «нет, отозван, истёк, команда не активна»); любой другой
// ответ — сбой страницы. valid: false в 200 контракт не допускает — тоже недействительна, а не превью.
export function inviteView(res: TeamInvitePreviewResult): InviteView {
  if (!res.ok) {
    if (res.status === 404 && res.code === 'teams.invite_invalid') return { kind: 'invalid' };
    return { kind: 'error', status: res.status };
  }
  const { team, mode, valid } = res.preview;
  if (valid !== true) return { kind: 'invalid' };
  return {
    kind: 'preview',
    team: {
      name: team.name,
      city_name: team.city_name,
      primary_format: team.primary_format,
      active_count: team.active_count,
      min_age: team.min_age,
      max_age: team.max_age,
    },
    // перечисление открытое: незнакомый режим — без строки о режиме
    mode: MODES.includes(mode) ? mode : null,
  };
}

export type AgeLabel =
  | { key: 'ageAny' }
  | { key: 'ageFrom'; min: number }
  | { key: 'ageTo'; max: number }
  | { key: 'ageRange'; min: number; max: number };

// Возрастные пороги команды — ключ строки team.value.* и её параметры.
export function ageLabel(min: number | null, max: number | null): AgeLabel {
  if (min !== null && max !== null) return { key: 'ageRange', min, max };
  if (min !== null) return { key: 'ageFrom', min };
  if (max !== null) return { key: 'ageTo', max };
  return { key: 'ageAny' };
}

// Ответ API, кроме 404 teams.invite_invalid, — сбой: обработчик превью отвечает 502 и пишет в лог только статус —
// ни кода ссылки, ни адреса страницы (логи веба).
export function unexpected(status: number): Error {
  return new Error(`teams: превью приглашения — ответ API ${status}`);
}
