import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { unwrap } from '../../api/client';
import { useApi } from '../../api/context';
import type { components } from '../../api/gen/admin';
import { isMeaningfulQuery } from '../../app/search';

type Status = components['schemas']['TeamStatus'];

// Ключи «Команд» (план teams 1, Task 11). Всё — под TEAMS_KEY: решение модератора одной инвалидацией перечитывает
// таблицу и карточку.
export const TEAMS_KEY = ['teams'] as const;
export type TeamsFilter = { status?: Status; city?: string; q?: string };
export const listKey = (f: TeamsFilter) => [...TEAMS_KEY, 'list', f] as const;
export const teamKey = (id: string) => [...TEAMS_KEY, 'card', id] as const;

export const READ_PERMISSION = 'teams.teams.read';
export const MODERATE_PERMISSION = 'teams.teams.moderate';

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

// Карточка команды (getTeam): 404 — нет или чужой город модератора.
export function useTeam(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: teamKey(id),
    queryFn: () => unwrap(api.GET('/v1/teams/{teamId}', { params: { path: { teamId: id } } })),
  });
}

// Перечитать всё «Команд» (после решения модератора): таблицу и карточку.
export function useInvalidateTeams(): () => Promise<void> {
  const queryClient = useQueryClient();
  return useCallback(() => queryClient.invalidateQueries({ queryKey: TEAMS_KEY }), [queryClient]);
}
