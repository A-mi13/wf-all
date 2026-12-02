import type { components } from '../api/gen/admin';
import type { Me } from '../app/permissions';
import { CITY_OWN, meModerator, meOwner } from './me';
import { problem } from './problem';
import { http, server } from './server';

// Сервер модуля players для моков — по схемам контракта admin.d.ts (спека players §7.2, план players Task 8): поиск
// по нику (заголовки X-WF-Lookup-Nickname и X-WF-Access-Reason — в seen как пришли, в percent-encoding; ник ищется
// без учёта регистра, нет — 404 players.not_found), профиль (причина — в seen; нет — 404 players.not_found, как для
// чужого города и игрока без города) и очистка полей (поля обнуляются в состоянии, ответ — профиль после очистки;
// clearAnswer — свой ответ-ошибка). holdProfile — ворота профиля: запрос записан в seen сразу, ответ уходит, когда
// промис разрешится.

type Profile = components['schemas']['AdminPlayerProfile'];
type Lookup = components['schemas']['PlayerLookup'];
type Clearable = components['schemas']['PlayerClearableField'];

export const PROFILE_READ = 'players.profiles.read';
export const PROFILE_MODERATE = 'players.profiles.moderate';

// Владелец с правами профиля (каталог: read и moderate — allow) и модератор (оба — scoped, docs/05).
export const meProfiles: Me = {
  ...meOwner,
  permissions: {
    ...meOwner.permissions,
    'identity.pii.read': 'allow',
    [PROFILE_READ]: 'allow',
    [PROFILE_MODERATE]: 'allow',
  },
};

// Сотрудник без права очистки (как поддержка: read — allow, moderate — нет).
export const meProfilesReadOnly: Me = {
  ...meModerator,
  permissions: {
    ...meModerator.permissions,
    'identity.pii.read': 'scoped',
    [PROFILE_READ]: 'scoped',
  },
};

export const PROFILE_ID = '0193a1c1-5d2e-7a10-8b3c-000000000001';

export function playerProfile(over: Partial<Profile> = {}): Profile {
  return {
    user_id: PROFILE_ID,
    nickname: 'kosta_10',
    city_id: CITY_OWN,
    status: 'active',
    primary_position: 'MID',
    secondary_position: 'FWD',
    claimed_skill: 'amateur_plus',
    confirmed_skill: 'amateur',
    confirmed_skill_matches: 4,
    effective_skill: 'amateur_plus',
    display_name: 'Костя',
    show_age: false,
    preferred_foot: 'right',
    height_cm: 181,
    shirt_number: 10,
    favourite_club: 'Динамо Ставрополь',
    motto: 'Играю до последнего свистка',
    preferred_times: ['weekday_evening', 'weekend_morning'],
    avatar: null,
    profile_complete: true,
    visibility: {
      public: true,
      effective: true,
      public_fields: ['display_name', 'shirt_number', 'motto'],
      public_since: '2026-12-01T18:40:00Z',
      consent_version: '2026-12-01',
    },
    adult: true,
    consents: [
      {
        action: 'granted',
        consent_version: '2026-12-01',
        public_fields: ['display_name', 'shirt_number', 'motto'],
        client_kind: 'mobile',
        created_at: '2026-12-01T18:40:00Z',
      },
    ],
    ...over,
  };
}

export function playersServer(
  opts: {
    profiles?: Profile[];
    // свой ответ профиля (Response — ошибка)
    profileAnswer?: (userId: string) => Response | null;
    holdProfile?: () => Promise<void> | undefined;
    // свой ответ очистки (Response — ошибка); null — как сервер
    clearAnswer?: (userId: string, body: unknown) => Response | null;
  } = {},
) {
  const state = { profiles: opts.profiles ?? [playerProfile()] };
  const seen = {
    lookups: [] as { nickname: string | null; reason: string | null }[],
    profiles: [] as { userId: string; reason: string | null }[],
    clears: [] as { userId: string; body: unknown; key: string | null }[],
  };
  const find = (id: string) => state.profiles.find((p) => p.user_id === id);
  const notFound = () => problem(404, 'players.not_found');

  server.use(
    http.get('/v1/players/lookup', ({ request, response }) => {
      const nickname = request.headers.get('X-WF-Lookup-Nickname');
      seen.lookups.push({ nickname, reason: request.headers.get('X-WF-Access-Reason') });
      const wanted = nickname === null ? '' : decodeURIComponent(nickname).toLowerCase();
      const p = state.profiles.find((x) => x.nickname.toLowerCase() === wanted);
      if (!p) return response.untyped(notFound());
      const found: Lookup = {
        user_id: p.user_id,
        nickname: p.nickname,
        city_id: p.city_id,
        status: p.status,
      };
      return response(200).json(found);
    }),
    http.get('/v1/players/profiles/{userId}', async ({ params, request, response }) => {
      seen.profiles.push({
        userId: params.userId,
        reason: request.headers.get('X-WF-Access-Reason'),
      });
      await opts.holdProfile?.();
      const own = opts.profileAnswer?.(params.userId);
      if (own) return response.untyped(own);
      const p = find(params.userId);
      return p ? response(200).json(p) : response.untyped(notFound());
    }),
    http.post(
      '/v1/players/profiles/{userId}/clear-fields',
      async ({ params, request, response }) => {
        const body: unknown = await request.json().catch(() => null);
        seen.clears.push({
          userId: params.userId,
          body,
          key: request.headers.get('Idempotency-Key'),
        });
        const own = opts.clearAnswer?.(params.userId, body);
        if (own) return response.untyped(own);
        const p = find(params.userId);
        if (!p) return response.untyped(notFound());
        const fields = ((body ?? {}) as { fields?: Clearable[] }).fields ?? [];
        const out: Profile = { ...p };
        for (const f of fields) out[f] = null;
        state.profiles = state.profiles.map((x) => (x.user_id === out.user_id ? out : x));
        return response(200).json(out);
      },
    ),
  );
  return { state, seen };
}
