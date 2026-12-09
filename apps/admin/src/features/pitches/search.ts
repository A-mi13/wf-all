import type { components } from '../../api/gen/admin';
import { parseKeys } from '../../app/search';

type Kind = components['schemas']['PitchQueueKind'];
type Flag = components['schemas']['PitchQueueFlag'];

// Фильтры «Площадок» — search-параметры маршрута /pitches (спека pitches §7.3; план pitches Task 11): вкладка (вид
// элементов очереди), город, флаг, поиск по названию — переживают перезагрузку и «Назад». Без вкладки — все виды
// (all — по умолчанию, в адрес не пишется: счётчик меню считает всю очередь, и экран по умолчанию показывает её же);
// незнакомое значение из адреса отбрасывается — в запрос уходят только значения контракта.
// Ключи фильтров пути (FILTER_SEARCH_KEYS, страж searchKeys.test.ts): парсер разбирает только их.
export const KEYS = ['tab', 'city', 'flag', 'q'] as const;

export const KINDS: readonly Kind[] = ['new', 'edit', 'photos', 'photo_report'];
export const FLAGS: readonly Flag[] = ['duplicate_nearby', 'no_photo', 'far_from_center'];
// Виды и флаги, которых нет без хранилища файлов (photos_available: false, спека §7.4)
export const PHOTO_KINDS: readonly Kind[] = ['photos', 'photo_report'];
export const PHOTO_FLAGS: readonly Flag[] = ['no_photo'];

export type PitchesSearch = { tab?: Kind; city?: string; flag?: Flag; q?: string };

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const oneOf =
  <T extends string>(list: readonly T[]) =>
  (v: unknown): T | undefined =>
    list.find((x) => x === v);

export function parsePitchesSearch(s: Record<string, unknown>): PitchesSearch {
  return parseKeys<(typeof KEYS)[number], PitchesSearch>(
    KEYS,
    {
      tab: oneOf(KINDS),
      city: (v) => (typeof v === 'string' && UUID.test(v) ? v : undefined),
      flag: oneOf(FLAGS),
      // Роутер разбирает значения как JSON: «25» в поиске приходит числом.
      q: (v) =>
        typeof v === 'string' || typeof v === 'number' ? String(v) || undefined : undefined,
    },
    s,
  );
}

// Фильтры запроса с учётом хранилища: без него вкладки фото и флага «Без фото» нет — значение из адреса не действует.
export function effectiveSearch(search: PitchesSearch, photosAvailable: boolean): PitchesSearch {
  if (photosAvailable) return search;
  const out = { ...search };
  if (out.tab && PHOTO_KINDS.includes(out.tab)) delete out.tab;
  if (out.flag && PHOTO_FLAGS.includes(out.flag)) delete out.flag;
  return out;
}
