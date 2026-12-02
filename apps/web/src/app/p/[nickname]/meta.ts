// Чистые решения страницы карточки (без Next и сети) — их проверяет Vitest (meta.test.ts).
import type { AppMinVersionResult, AppPlatform } from '../../../api/server';

// Превью для мессенджеров (спека players §8.2): адрес og:image должен быть абсолютным, от origin веба
// (WEB_PUBLIC_ORIGIN). Пусто или не http(s) — og:image не ставится вовсе (`openGraph.images: []` отменяет картинку
// из opengraph-image): без metadataBase Next в проде подставил бы http://localhost:<порт>, и мессенджер получил бы
// неверную ссылку — лучше превью без картинки (шаг 1 плана, решение контроллера).
export function previewBase(origin: string | undefined): { metadataBase: URL } | { noImage: true } {
  try {
    const url = new URL(origin ?? '');
    if (url.protocol === 'https:' || url.protocol === 'http:') return { metadataBase: url };
  } catch {
    // пусто или не URL — ниже
  }
  return { noImage: true };
}

// Ширина колонки текста превью: 1200 − поля 2×64 − отступы карточки 2×56 − аватар 240 − зазор 56.
export const NICK_BOX = 664;
const NICK_MAX = 96;

// Кегль ника в превью: ник одной строкой целиком в колонке при любом допустимом нике (identity — до 20 символов).
// Расчёт на худший случай — каждый символ шириной 1 em (самые широкие буквы Oswald 600 в Satori — до 0,97 em),
// поэтому ширина ≤ NICK_BOX без измерения текста; короткий ник — 96 px, как в макете.
export function nickFontSize(nickname: string): number {
  const n = Math.max(1, [...nickname].length);
  return Math.min(NICK_MAX, Math.floor(NICK_BOX / n));
}

export type StoreLink = { platform: AppPlatform; url: string };

// Кнопка магазина — только по непустому https store_url из успешного ответа ручки версий; ошибка, не-200 или
// пустое значение — кнопки нет, карточка отдаётся как обычно (спека players §8.1).
export function storeLink(
  platform: AppPlatform,
  result: PromiseSettledResult<AppMinVersionResult>,
): StoreLink | null {
  if (result.status !== 'fulfilled' || !result.value.ok) return null;
  const raw = result.value.version.store_url;
  if (!raw) return null;
  try {
    return new URL(raw).protocol === 'https:' ? { platform, url: raw } : null;
  } catch {
    return null;
  }
}
