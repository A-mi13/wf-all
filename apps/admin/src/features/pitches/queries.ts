import { queryOptions, useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { background, unwrap } from '../../api/client';
import { useApi } from '../../api/context';
import type { components } from '../../api/gen/admin';
import { isMeaningfulQuery } from '../../app/search';
import { useCan } from '../../app/session';

type Page = components['schemas']['PitchQueuePage'];
type Kind = components['schemas']['PitchQueueKind'];
type Flag = components['schemas']['PitchQueueFlag'];

// Ключи «Площадок» (план pitches Task 11). Всё — под PITCHES_KEY: решение модератора (Task 12) одной инвалидацией
// перечитывает счётчик меню, очередь, карточку и жалобы.
export const PITCHES_KEY = ['pitches'] as const;
export const COUNT_KEY = [...PITCHES_KEY, 'count'] as const;
export type QueueFilter = { kind?: Kind; city?: string; flag?: Flag; q?: string };
export const queueKey = (f: QueueFilter) => [...PITCHES_KEY, 'queue', f] as const;
export const pitchKey = (id: string) => [...PITCHES_KEY, 'card', id] as const;
export const proposalKey = (id: string) => [...PITCHES_KEY, 'proposal', id] as const;
export const searchKey = (cityId: string, q: string) =>
  [...PITCHES_KEY, 'search', cityId, q] as const;
export const reportsKey = (pitchId: string, photoId: string) =>
  [...PITCHES_KEY, 'reports', pitchId, photoId] as const;

export const READ_PERMISSION = 'pitches.pitches.read';
export const PHOTO_REPORTS_PERMISSION = 'pitches.photo_reports.read';
export const MODERATE_PERMISSION = 'pitches.pitches.moderate';

// Опрос счётчика — раз в минуту (как «Капитаны» и «Подтверждения»).
export const COUNT_POLL_MS = 60_000;
// Страница счётчика — максимум контракта: больше 99 CountBadge всё равно рисует «99+».
const COUNT_LIMIT = 100;

// Число элементов по странице: «99+» — 100 строк или next_cursor (числа больше 99 бейдж не пишет).
export function pendingCount(page: Page): number {
  return page.next_cursor !== null ? Math.max(page.items.length, COUNT_LIMIT) : page.items.length;
}

function useCountOptions() {
  const api = useApi();
  const enabled = useCan(READ_PERMISSION);
  return queryOptions({
    queryKey: COUNT_KEY,
    queryFn: () =>
      unwrap(
        api.GET('/v1/pitches/queue', {
          params: { query: { limit: COUNT_LIMIT } },
          ...background(),
        }),
      ),
    // без права нет ни пункта, ни запроса
    enabled,
    refetchOnWindowFocus: true,
  });
}

// Счётчик «Площадки» в меню (R14): вся очередь фоном (X-WF-Background: 1 — опрос не продлевает бездействие), раз в
// минуту, пока вкладка видна, и при возврате во вкладку.
export function usePitchQueueCount(): number | undefined {
  const q = useQuery({
    ...useCountOptions(),
    refetchInterval: COUNT_POLL_MS,
    refetchIntervalInBackground: false,
    select: pendingCount,
  });
  return q.data;
}

// Хранилище файлов подключено (photos_available страницы счётчика; та же подписка, своего интервала нет): экран
// знает, показывать ли вкладки фото, ещё до ответа своей очереди. Неизвестно — undefined.
export function useQueuePhotosAvailable(): boolean | undefined {
  return useQuery({ ...useCountOptions(), select: (p: Page) => p.photos_available }).data;
}

// Очередь экрана — страницами по курсору. Поиск без букв и цифр не уходит (R7: сервер ответил бы 400).
export function usePitchQueue(filter: QueueFilter) {
  const api = useApi();
  const f: QueueFilter = {
    ...filter,
    q: filter.q !== undefined && isMeaningfulQuery(filter.q) ? filter.q : undefined,
  };
  return useInfiniteQuery({
    queryKey: queueKey(f),
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET('/v1/pitches/queue', {
          params: {
            query: { kind: f.kind, city_id: f.city, flag: f.flag, q: f.q, cursor: pageParam },
          },
        }),
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (p) => p.next_cursor ?? undefined,
  });
}

// Карточка поля (getPitchAdmin): 404 — нет или чужой город модератора. enabled — основное поле слияния (Task 12):
// без выбора запроса нет.
export function usePitch(id: string, enabled = true) {
  const api = useApi();
  return useQuery({
    queryKey: pitchKey(id),
    queryFn: () => unwrap(api.GET('/v1/pitches/{pitchId}', { params: { path: { pitchId: id } } })),
    enabled,
  });
}

// Открытые жалобы на фото с комментариями — только при pitches.photo_reports.read в городе поля (Р36: у поддержки
// права нет — запроса нет вовсе, экран показывает фото без жалоб). Комментарии могут нести ПД изображённого — в кэше
// не дольше экрана (gcTime: 0).
export function usePhotoReports(pitchId: string, photoId: string, cityId?: string) {
  const api = useApi();
  const enabled = useCan(PHOTO_REPORTS_PERMISSION, cityId);
  return useQuery({
    queryKey: reportsKey(pitchId, photoId),
    queryFn: () =>
      unwrap(
        api.GET('/v1/pitches/{pitchId}/photos/{photoId}/reports', {
          params: { path: { pitchId, photoId } },
        }),
      ),
    enabled,
    gcTime: 0,
  });
}

// Перечитать всё «Площадок» (после решения — Task 12): счётчик, очередь, карточку, жалобы.
export function useInvalidatePitches(): () => Promise<void> {
  const queryClient = useQueryClient();
  return useCallback(() => queryClient.invalidateQueries({ queryKey: PITCHES_KEY }), [queryClient]);
}

// Предложение правки (getPitchEditProposalAdmin, Task 12): 404 — нет или к полю чужого города модератора.
export function useProposal(id: string) {
  const api = useApi();
  return useQuery({
    queryKey: proposalKey(id),
    queryFn: () =>
      unwrap(
        api.GET('/v1/pitch-edit-proposals/{proposalId}', {
          params: { path: { proposalId: id } },
        }),
      ),
  });
}

// Поиск основного поля слияния (searchPitchesAdmin, Task 12): опубликованные поля города по названию; запрос без букв
// и цифр не уходит (R7: сервер ответил бы 400).
export function usePitchSearch(cityId: string, q: string) {
  const api = useApi();
  return useQuery({
    queryKey: searchKey(cityId, q),
    queryFn: () =>
      unwrap(
        api.GET('/v1/pitches', {
          params: { query: { city_id: cityId, q, status: ['published'] } },
        }),
      ),
    enabled: isMeaningfulQuery(q),
  });
}
