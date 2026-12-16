import type { components } from '../api/gen/admin';
import { CITY_OTHER, CITY_OWN } from './me';
import { problem } from './problem';
import { http, server } from './server';
import { OTHER_TEAM_ID, PAUSED_TEAM_ID, TEAM_ID } from './teams';

// Запросы «капитан пропал» для моков — по схемам контракта admin.d.ts (спека teams §3.12, §7.2–§7.3; план teams 2,
// Task 10, R17): список listCaptaincyClaims (status — по умолчанию pending, city_id, team_id; scope — города
// модератора: чужие запросы сервер не отдаёт, фильтр вне скоупа — пустая страница; порядок — ожидающие старые первыми,
// решённые по decided_at новые первыми; курсор — позиция строки), решения approve/reject: меняют state, как сервер
// (запрос не pending — 409 teams.request_closed; нет или чужой город — 404 teams.not_found), и пишутся в
// seen.decisions (операция, id, тело, Idempotency-Key); answer[op] — свой ответ (Response — ошибка; undefined — как
// сервер). seen.lists — query списка, как пришёл.

type Claim = components['schemas']['AdminCaptaincyClaim'];

export type ClaimOp = 'approve' | 'reject';
export type ClaimDecision = { op: ClaimOp; id: string; body: unknown; key: string | null };

export const CLAIM_ID = '0193c3e9-bf62-7185-9072-9d0e1f2a3b54';
export const OTHER_CLAIM_ID = '0193c3e9-bf62-7185-9072-9d0e1f2a3b55';
export const PAUSED_CLAIM_ID = '0193c3e9-bf62-7185-9072-9d0e1f2a3b56';
export const DECIDED_CLAIM_ID = '0193c3e9-bf62-7185-9072-9d0e1f2a3b57';
export const CLAIM_DECIDER = 'Ольга В. (модератор)';
export const CLAIM_DECIDED_AT = '2026-12-12T10:00:00Z';

// Запрос вице «Быков»: капитан не заходил больше 60 дней, не отвечает.
export function adminClaim(over: Partial<Claim> = {}): Claim {
  return {
    id: CLAIM_ID,
    team_id: TEAM_ID,
    team_name: 'Быки Ставрополь',
    city_id: CITY_OWN,
    claimant: {
      user_id: '0193a1c2-6e3f-7b21-9c4d-5f6a7b8c9d02',
      nickname: 'lesha.def',
      role: 'vice',
    },
    basis: 'captain_inactive',
    reason_code: 'captain_unreachable',
    status: 'pending',
    created_at: '2026-12-10T18:30:00Z',
    decided_at: null,
    decided_by_label: null,
    ...over,
  };
}

// Запрос в Пятигорске — модератору с CITY_OWN его нет.
export const OTHER_CITY_CLAIM = adminClaim({
  id: OTHER_CLAIM_ID,
  team_id: OTHER_TEAM_ID,
  team_name: 'Машук Пятигорск',
  city_id: CITY_OTHER,
  claimant: {
    user_id: '0193a1c2-6e3f-7b21-9c4d-5f6a7b8c9d11',
    nickname: 'sasha_m',
    role: 'member',
  },
  reason_code: 'team_stalled',
  created_at: '2026-12-09T08:00:00Z',
});

// «Сокол» на паузе (капитан заблокирован): запрос игрока, основание — пауза.
export const PAUSED_CLAIM = adminClaim({
  id: PAUSED_CLAIM_ID,
  team_id: PAUSED_TEAM_ID,
  team_name: 'Сокол Ставрополь',
  claimant: { user_id: '0193a1c2-6e3f-7b21-9c4d-5f6a7b8c9d21', nickname: 'gena_9', role: 'member' },
  basis: 'team_paused',
  reason_code: 'other',
  created_at: '2026-12-11T12:00:00Z',
});

// Отклонённый раньше запрос «Быков».
export const REJECTED_CLAIM = adminClaim({
  id: DECIDED_CLAIM_ID,
  status: 'rejected',
  claimant: {
    user_id: '0193a1c2-6e3f-7b21-9c4d-5f6a7b8c9d01',
    nickname: 'dima_gk',
    role: 'member',
  },
  created_at: '2026-11-20T08:00:00Z',
  decided_at: '2026-11-21T09:00:00Z',
  decided_by_label: CLAIM_DECIDER,
});

export function claimsServer(
  opts: {
    claims?: Claim[];
    // города модератора: чужие запросы — как на сервере (нет в списке / 404)
    scope?: readonly string[];
    pageSize?: number;
    // ворота списка: запрос записан сразу, ответ — по промису
    holdList?: () => Promise<void> | undefined;
    answer?: Partial<Record<ClaimOp, (d: ClaimDecision) => Response | undefined>>;
  } = {},
) {
  const state = { claims: opts.claims ?? [adminClaim()] };
  const seen = { lists: [] as URLSearchParams[], decisions: [] as ClaimDecision[] };
  const inScope = (cityId: string) => opts.scope === undefined || opts.scope.includes(cityId);
  const find = (id: string) => state.claims.find((c) => c.id === id && inScope(c.city_id));
  const notFound = () => problem(404, 'teams.not_found');
  const decide = async (op: ClaimOp, id: string, request: Request) => {
    const body: unknown = await request.json().catch(() => null);
    const d: ClaimDecision = { op, id, body, key: request.headers.get('Idempotency-Key') };
    seen.decisions.push(d);
    const own = opts.answer?.[op]?.(d);
    if (own) return own;
    const c = find(id);
    if (!c) return notFound();
    if (c.status !== 'pending') return problem(409, 'teams.request_closed');
    const next: Claim = {
      ...c,
      status: op === 'approve' ? 'approved' : 'rejected',
      decided_at: CLAIM_DECIDED_AT,
      decided_by_label: CLAIM_DECIDER,
    };
    state.claims = state.claims.map((x) => (x.id === id ? next : x));
    return next;
  };

  server.use(
    http.get('/v1/captaincy-claims', async ({ request, response }) => {
      const q = new URL(request.url).searchParams;
      seen.lists.push(q);
      await opts.holdList?.();
      const status = q.get('status') ?? 'pending';
      const city = q.get('city_id');
      const team = q.get('team_id');
      const all = state.claims
        .filter(
          (c) =>
            inScope(c.city_id) &&
            c.status === status &&
            (city === null || c.city_id === city) &&
            (team === null || c.team_id === team),
        )
        .sort((a, b) =>
          status === 'pending'
            ? a.created_at.localeCompare(b.created_at)
            : (b.decided_at ?? '').localeCompare(a.decided_at ?? ''),
        );
      const from = Number(q.get('cursor') ?? '0');
      const size = opts.pageSize ?? Number(q.get('limit') ?? '20');
      const next = from + size < all.length ? String(from + size) : null;
      return response(200).json({ items: all.slice(from, from + size), next_cursor: next });
    }),
    http.post('/v1/captaincy-claims/{claimId}/approve', async ({ params, request, response }) => {
      const r = await decide('approve', params.claimId, request);
      return r instanceof Response ? response.untyped(r) : response(200).json(r);
    }),
    http.post('/v1/captaincy-claims/{claimId}/reject', async ({ params, request, response }) => {
      const r = await decide('reject', params.claimId, request);
      return r instanceof Response ? response.untyped(r) : response(200).json(r);
    }),
  );
  return { state, seen };
}
