import type { components } from '../api/gen/admin';
import type { Me } from '../app/permissions';
import { CITY_OTHER, CITY_OWN, meModerator, meOwner } from './me';
import { problem } from './problem';
import { http, server } from './server';

// Сервер модуля teams для моков — по схемам контракта admin.d.ts (спека teams §7.2; план teams 1, Task 11): таблица
// (city_id, status, q — подстрока без регистра; курсор — позиция строки, как keyset сервера; scope — города
// модератора: чужие команды сервер не отдаёт), карточка (нет или чужой город — 404 teams.not_found, как на сервере),
// решения модератора — очистка описания, принудительное переименование, архив: меняют state, как сервер (версия + 1),
// и пишутся в seen.decisions (операция, id, тело, Idempotency-Key); answer[op] — свой ответ (Response — ошибка;
// undefined — как сервер). seen — что спрашивал экран (query списка — как пришёл; карточки — id). holdList — ворота
// списка: запрос записан сразу, ответ — по промису; list — свой ответ списка (ошибка).

type Team = components['schemas']['AdminTeam'];
type Summary = components['schemas']['AdminTeamSummary'];
type Member = components['schemas']['AdminTeamMember'];

export type TeamOp = 'clear_description' | 'force_rename' | 'archive';
export type TeamDecision = { op: TeamOp; id: string; body: unknown; key: string | null };

export const TEAM_READ = 'teams.teams.read';
export const TEAM_MODERATE = 'teams.teams.moderate';
// решения по запросам «капитан пропал» (план teams 2, R17) — те же роли, что moderate
export const TEAM_DECIDE = 'teams.captaincy.decide';

// Владелец (чтение и действия — allow), модератор (scoped — свои города, docs/05) и поддержка (только чтение).
export const meTeams: Me = {
  ...meOwner,
  permissions: {
    ...meOwner.permissions,
    [TEAM_READ]: 'allow',
    [TEAM_MODERATE]: 'allow',
    [TEAM_DECIDE]: 'allow',
  },
};

export const meModTeams: Me = {
  ...meModerator,
  permissions: {
    ...meModerator.permissions,
    [TEAM_READ]: 'scoped',
    [TEAM_MODERATE]: 'scoped',
    [TEAM_DECIDE]: 'scoped',
  },
};

// Модератор без права решений по запросам: видит запрос, кнопок нет.
export const meModNoDecide: Me = {
  ...meModerator,
  permissions: { ...meModerator.permissions, [TEAM_READ]: 'scoped', [TEAM_MODERATE]: 'scoped' },
};

// Читает все города, решает — только в своих (CITY_OWN): страж «право — в городе команды», а не вообще.
export const meReadAllDecideOwn: Me = {
  ...meModerator,
  permissions: { ...meModerator.permissions, [TEAM_READ]: 'allow', [TEAM_DECIDE]: 'scoped' },
};

export const meSupportTeams: Me = {
  ...meModerator,
  role: 'support',
  city_ids: [],
  permissions: { [TEAM_READ]: 'allow', 'geo.cities.read': 'allow' },
};

export const TEAM_ID = '0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10';
export const OTHER_TEAM_ID = '0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d11';
export const PAUSED_TEAM_ID = '0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d12';
export const ARCHIVED_TEAM_ID = '0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d13';
export const CAPTAIN_ID = '0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90';
export const HIDDEN_ID = '0193a1c2-6e3f-7b21-9c4d-5f6a7b8c9d03';

export function member(over: Partial<Member> = {}): Member {
  return {
    user_id: '0193a1c2-6e3f-7b21-9c4d-5f6a7b8c9d01',
    nickname: 'dima_gk',
    role: 'member',
    position: 'GK',
    shirt_number: 1,
    joined_at: '2026-12-10T18:30:00Z',
    hidden: false,
    ...over,
  };
}

const CITIES = {
  [CITY_OWN]: { id: CITY_OWN, slug: 'stavropol', name: 'Ставрополь' },
  [CITY_OTHER]: { id: CITY_OTHER, slug: 'pyatigorsk', name: 'Пятигорск' },
} as const;

// Команда Ставрополя: капитан, вице, вратарь и игрок в периоде удаления (hidden), два адреса в истории, обращения.
export function adminTeam(over: Partial<Team> = {}): Team {
  return {
    id: TEAM_ID,
    slug: 'stavropol-byki',
    name: 'Быки',
    display_name: 'Быки Ставрополь',
    city: CITIES[CITY_OWN],
    primary_format: '6x6',
    roster_limit: 14,
    min_age: 18,
    max_age: null,
    description: 'Играем по средам на «Динамо», ищем вратаря',
    colors: { primary: 'red', secondary: 'white' },
    status: 'active',
    pause_reason: null,
    archived_at: null,
    archive_reason: null,
    active_count: 3,
    recruiting: true,
    captain: { user_id: CAPTAIN_ID, nickname: 'kosta_10', deleted: false },
    members: [
      member({
        user_id: CAPTAIN_ID,
        nickname: 'kosta_10',
        role: 'captain',
        position: 'MID',
        shirt_number: 10,
        joined_at: '2026-12-01T12:00:00Z',
      }),
      member(),
      member({
        user_id: '0193a1c2-6e3f-7b21-9c4d-5f6a7b8c9d02',
        nickname: 'lesha.def',
        role: 'vice',
        position: null,
        shirt_number: null,
        joined_at: '2026-12-05T09:00:00Z',
      }),
      member({
        user_id: HIDDEN_ID,
        nickname: 'roma_fwd',
        position: 'FWD',
        shirt_number: 9,
        joined_at: '2026-12-06T09:00:00Z',
        hidden: true,
      }),
    ],
    slug_history: [
      { slug: 'stavropol-byki', created_at: '2026-12-08T10:00:00Z' },
      { slug: 'stavropol-telcy', created_at: '2026-12-01T12:00:00Z' },
    ],
    open_requests: 2,
    open_invitations: 1,
    link_active: true,
    can_moderate: true,
    created_at: '2026-12-01T12:00:00Z',
    version: 3,
    ...over,
  };
}

// Команда Пятигорска — модератору с CITY_OWN её нет (сервер сужает до своих городов).
export const OTHER_CITY_TEAM = adminTeam({
  id: OTHER_TEAM_ID,
  slug: 'pyatigorsk-mashuk',
  name: 'Машук',
  display_name: 'Машук Пятигорск',
  city: CITIES[CITY_OTHER],
  primary_format: '5x5',
  captain: { user_id: CAPTAIN_ID, nickname: 'artem_z', deleted: false },
  slug_history: [{ slug: 'pyatigorsk-mashuk', created_at: '2026-12-02T10:00:00Z' }],
});

export const PAUSED_TEAM = adminTeam({
  id: PAUSED_TEAM_ID,
  slug: 'stavropol-sokol',
  name: 'Сокол',
  display_name: 'Сокол Ставрополь',
  status: 'paused',
  pause_reason: 'captain_banned',
  captain: { user_id: CAPTAIN_ID, nickname: 'oleg_s', deleted: false },
  slug_history: [{ slug: 'stavropol-sokol', created_at: '2026-12-02T10:00:00Z' }],
});

export const ARCHIVED_TEAM = adminTeam({
  id: ARCHIVED_TEAM_ID,
  slug: 'stavropol-start',
  name: 'Старт',
  display_name: 'Старт Ставрополь',
  status: 'archived',
  archived_at: '2026-12-09T10:00:00Z',
  archive_reason: 'disbanded',
  active_count: 0,
  recruiting: false,
  captain: { user_id: CAPTAIN_ID, nickname: 'ivan_old', deleted: true },
  members: [],
  open_requests: 0,
  open_invitations: 0,
  link_active: false,
  slug_history: [{ slug: 'stavropol-start', created_at: '2026-11-20T10:00:00Z' }],
});

// Строка таблицы из карточки — те же поля, что отдаёт сервер.
export function teamSummary(t: Team): Summary {
  return {
    id: t.id,
    name: t.name,
    display_name: t.display_name,
    city_id: t.city.id,
    city_name: t.city.name,
    status: t.status,
    captain: { nickname: t.captain.nickname, deleted: t.captain.deleted },
    primary_format: t.primary_format,
    active_count: t.active_count,
  };
}

export function teamsServer(
  opts: {
    teams?: Team[];
    // города модератора: чужие команды и карточки — как на сервере (нет / 404)
    scope?: readonly string[];
    pageSize?: number;
    holdList?: () => Promise<void> | undefined;
    list?: () => Response | undefined;
    answer?: Partial<Record<TeamOp, (d: TeamDecision) => Response | undefined>>;
  } = {},
) {
  const state = { teams: opts.teams ?? [adminTeam()] };
  const seen = {
    lists: [] as URLSearchParams[],
    cards: [] as string[],
    decisions: [] as TeamDecision[],
  };
  const inScope = (cityId: string) => opts.scope === undefined || opts.scope.includes(cityId);
  const findTeam = (id: string) => state.teams.find((t) => t.id === id && inScope(t.city.id));
  const notFound = () => problem(404, 'teams.not_found');
  const obj = (v: unknown): Record<string, unknown> =>
    v && typeof v === 'object' ? Object.fromEntries(Object.entries(v)) : {};
  // заменить команду в state: версия + 1, как сервер после записи
  const save = (t: Team, over: Partial<Team>): Team => {
    const next = { ...t, ...over, version: t.version + 1 };
    state.teams = state.teams.map((x) => (x.id === t.id ? next : x));
    return next;
  };
  const record = async (op: TeamOp, id: string, request: Request) => {
    const body: unknown = await request.json().catch(() => null);
    const d: TeamDecision = { op, id, body, key: request.headers.get('Idempotency-Key') };
    seen.decisions.push(d);
    return opts.answer?.[op]?.(d);
  };

  server.use(
    http.get('/v1/teams', async ({ request, response }) => {
      const query = new URL(request.url).searchParams;
      seen.lists.push(query);
      await opts.holdList?.();
      const own = opts.list?.();
      if (own) return response.untyped(own);
      const city = query.get('city_id');
      const status = query.get('status');
      const q = query.get('q')?.toLowerCase();
      const all = state.teams.filter(
        (t) =>
          inScope(t.city.id) &&
          (city === null || t.city.id === city) &&
          (status === null || t.status === status) &&
          (q === undefined || t.name.toLowerCase().includes(q)),
      );
      const from = Number(query.get('cursor') ?? '0');
      const size = opts.pageSize ?? Number(query.get('limit') ?? '20');
      const next = from + size < all.length ? String(from + size) : null;
      return response(200).json({
        items: all.slice(from, from + size).map(teamSummary),
        next_cursor: next,
      });
    }),
    http.get('/v1/teams/{teamId}', ({ params, response }) => {
      seen.cards.push(params.teamId);
      const t = findTeam(params.teamId);
      if (!t) return response.untyped(notFound());
      return response(200).json(t);
    }),
    http.post('/v1/teams/{teamId}/clear-description', async ({ params, request, response }) => {
      const r = await record('clear_description', params.teamId, request);
      if (r) return response.untyped(r);
      const t = findTeam(params.teamId);
      if (!t) return response.untyped(notFound());
      return response(200).json(save(t, { description: null }));
    }),
    http.post('/v1/teams/{teamId}/force-rename', async ({ params, request, response }) => {
      const r = await record('force_rename', params.teamId, request);
      if (r) return response.untyped(r);
      const t = findTeam(params.teamId);
      if (!t) return response.untyped(notFound());
      const name = obj(seen.decisions.at(-1)?.body).name;
      if (typeof name !== 'string') return response.untyped(problem(400, 'validation.failed'));
      const slug = `${t.city.slug}-renamed-${t.version + 1}`;
      return response(200).json(
        save(t, {
          name,
          display_name: `${name} ${t.city.name}`,
          slug,
          slug_history: [{ slug, created_at: '2026-12-12T10:00:00Z' }, ...t.slug_history],
        }),
      );
    }),
    http.post('/v1/teams/{teamId}/archive', async ({ params, request, response }) => {
      const r = await record('archive', params.teamId, request);
      if (r) return response.untyped(r);
      const t = findTeam(params.teamId);
      if (!t) return response.untyped(notFound());
      if (t.status === 'archived') return response(200).json(t);
      return response(200).json(
        save(t, {
          status: 'archived',
          archive_reason: 'moderator',
          archived_at: '2026-12-12T10:00:00Z',
          pause_reason: null,
          members: [],
          active_count: 0,
          recruiting: false,
          open_requests: 0,
          open_invitations: 0,
          link_active: false,
        }),
      );
    }),
  );
  return { state, seen };
}
