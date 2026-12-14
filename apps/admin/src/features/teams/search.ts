import type { components } from '../../api/gen/admin';
import { parseKeys } from '../../app/search';

type Status = components['schemas']['TeamStatus'];

// Фильтры «Команд» — search-параметры маршрута /teams (спека teams §7.3; план teams 1, Task 11): вкладка статуса,
// город, поиск по названию — переживают перезагрузку и «Назад». Без статуса — все команды (вкладка «Все», в адрес не
// пишется); незнакомое значение из адреса отбрасывается — в запрос уходят только значения контракта.
// Ключи фильтров пути (FILTER_SEARCH_KEYS, страж searchKeys.test.ts): парсер разбирает только их.
export const KEYS = ['status', 'city', 'q'] as const;

export const STATUSES: readonly Status[] = ['active', 'paused', 'archived'];

export type TeamsSearch = { status?: Status; city?: string; q?: string };

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export function parseTeamsSearch(s: Record<string, unknown>): TeamsSearch {
  return parseKeys<(typeof KEYS)[number], TeamsSearch>(
    KEYS,
    {
      status: (v) => STATUSES.find((x) => x === v),
      city: (v) => (typeof v === 'string' && UUID.test(v) ? v : undefined),
      // Роутер разбирает значения как JSON: «25» в поиске приходит числом.
      q: (v) =>
        typeof v === 'string' || typeof v === 'number' ? String(v) || undefined : undefined,
    },
    s,
  );
}
