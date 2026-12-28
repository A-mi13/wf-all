import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { unwrap } from '../../api/client';
import { useApi } from '../../api/context';
import type { components } from '../../api/gen/admin';
import { isMeaningfulQuery } from '../../app/search';

type Status = components['schemas']['TeamStatus'];
type ClaimStatus = components['schemas']['TeamCaptaincyClaimStatus'];

// Ключи «Команд» (план teams 1, Task 11; план teams 2, Task 10). Всё — под TEAMS_KEY: решение модератора одной
// инвалидацией перечитывает таблицу, карточку и запросы капитанства (список и открытый запрос карточки).
export const TEAMS_KEY = ['teams'] as const;
export type TeamsFilter = { status?: Status; city?: string; q?: string };
export const listKey = (f: TeamsFilter) => [...TEAMS_KEY, 'list', f] as const;
export const teamKey = (id: string) => [...TEAMS_KEY, 'card', id] as const;
export type ClaimsFilter = { status: ClaimStatus; city?: string };
export const claimsKey = (f: ClaimsFilter) => [...TEAMS_KEY, 'claims', 'list', f] as const;
export const teamClaimKey = (teamId: string) => [...TEAMS_KEY, 'claims', 'team', teamId] as const;

export const READ_PERMISSION = 'teams.teams.read';
export const MODERATE_PERMISSION = 'teams.teams.moderate';
export const DECIDE_PERMISSION = 'teams.captaincy.decide';

// Таблица команд (listTeams) — страницами по курсору. Поиск без букв и цифр не уходит (сервер ответил бы 400).
export function useTeams(filter: TeamsFilter) {
  const api = useApi();
  const f: TeamsFilter = {
    ...filter,
    q: filter.q !== undefined && isMeaningfulQuery(filter.q) ? filter.q : undefined,
  };
  return useInfiniteQuery({
    queryKey: listKey(f),
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET('/v1/teams', {
          params: { query: { status: f.status, city_id: f.city, q: f.q, cursor: pageParam } },
        }),
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (p) => p.next_cursor ?? undefined,
  });
}

// Карточка команды (getTeam): 404 — нет или чужой город модератора. enabled — у чужих разделов (название команды в
// карточке заявки «Капитанов»): без права teams.teams.read не спрашивать.
export function useTeam(id: string, enabled = true) {
  const api = useApi();
  return useQuery({
    queryKey: teamKey(id),
    enabled,
    queryFn: () => unwrap(api.GET('/v1/teams/{teamId}', { params: { path: { teamId: id } } })),
  });
}

// Перечитать всё «Команд» (после решения модератора): таблицу и карточку.
export function useInvalidateTeams(): () => Promise<void> {
  const queryClient = useQueryClient();
  return useCallback(() => queryClient.invalidateQueries({ queryKey: TEAMS_KEY }), [queryClient]);
}

// Запросы капитанства (listCaptaincyClaims) — страницами по курсору; порядок задаёт сервер (ожидающие старые первыми,
// решённые — новые решения первыми). Модератору сервер отдаёт только его города.
export function useClaims(filter: ClaimsFilter) {
  const api = useApi();
  return useInfiniteQuery({
    queryKey: claimsKey(filter),
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET('/v1/captaincy-claims', {
          params: { query: { status: filter.status, city_id: filter.city, cursor: pageParam } },
        }),
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (p) => p.next_cursor ?? undefined,
  });
}

// Открытый запрос команды для карточки (team_id + pending; открытый у команды один, §3.12) — или null.
export function useTeamClaim(teamId: string) {
  const api = useApi();
  return useQuery({
    queryKey: teamClaimKey(teamId),
    queryFn: async () => {
      const page = await unwrap(
        api.GET('/v1/captaincy-claims', {
          params: { query: { team_id: teamId, status: 'pending', limit: 1 } },
        }),
      );
      return page.items[0] ?? null;
    },
  });
}
