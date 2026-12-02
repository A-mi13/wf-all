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
