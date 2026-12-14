// Ссылка-приглашение в команду /t/<slug>?invite=<код> (спека teams §3.4, §7.4, Р28): форма кода из адреса и разбор
// ответа превью. Без server-only и next-intl — чистые функции; типы ответа — только импортом типов.
import type { TeamInviteMode, TeamInvitePreviewResult, TeamPreview } from '../../../api/server';

// Код ссылки — 128 бит в base64url без паддинга: ровно 22 знака (контракт TeamJoinByInvite.code)
const INVITE_CODE = /^[A-Za-z0-9_-]{22}$/;

export type InviteParam = { kind: 'none' } | { kind: 'invalid' } | { kind: 'code'; code: string };

// Параметр invite: нет — страница «Откройте приложение»; другая форма (пусто, длина, алфавит, повтор параметра) —
// «Ссылка недействительна» без запроса к API.
export function inviteParam(raw: string | string[] | undefined): InviteParam {
  if (raw === undefined) return { kind: 'none' };
  if (typeof raw !== 'string' || !INVITE_CODE.test(raw)) return { kind: 'invalid' };
  return { kind: 'code', code: raw };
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

// Ответ API, кроме 404 teams.invite_invalid, — сбой: страница падает в 500; в тексте только статус — ни кода
// ссылки, ни адреса страницы (логи веба).
export function unexpected(status: number): Error {
  return new Error(`teams: превью приглашения — ответ API ${status}`);
}
