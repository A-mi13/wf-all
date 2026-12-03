// Данные публичной карточки для страницы и превью (спека players §8.1–§8.2).
import 'server-only';
import { getLocale, getTranslations } from 'next-intl/server';
import { cache } from 'react';
import { apiServer, type PublicPlayerCard, type PublicPlayerCardResult } from '../../../api/server';
import type { Locale } from '../../../i18n/messages';
import { type StoreLink, storeLink } from './meta';

// Сегмент страницы Next 16.4 отдаёт как в адресе, percent-encoded (`%D0%BA…`), а сегмент opengraph-image —
// уже раскодированным (проверено шагом 1 на `next start`). Страница раскодирует один раз; битая
// последовательность — тот же 404.
export function decodeSegment(raw: string): string | null {
  try {
    return decodeURIComponent(raw);
  } catch {
    return null;
  }
}

// Один запрос к API на ответ страницы: generateMetadata и страница делят результат (React cache — на запрос).
export const loadCard = cache(async (nickname: string): Promise<PublicPlayerCardResult> => {
  const locale = (await getLocale()) as Locale;
  return apiServer(locale).getPublicPlayerCard(nickname);
});

// Кнопки магазинов: store_url из ручки версий обеих платформ. Ошибка, не-200 или пусто — кнопки нет, страница
// не падает (Promise.allSettled). Зовётся только для найденной карточки — на 404 лишних запросов нет.
export async function loadStoreLinks(): Promise<StoreLink[]> {
  const api = apiServer((await getLocale()) as Locale);
  const platforms = ['ios', 'android'] as const;
  const results = await Promise.allSettled(platforms.map((p) => api.getAppMinVersion(p)));
  return platforms.flatMap((p, i) => storeLink(p, results[i]!) ?? []);
}

// Ядро карточки строкой: позиция, уровень, город — для og:description и подписи превью; необязательных полей
// здесь нет (решение спеки §8.2: в превью только ядро).
export async function coreParts(card: PublicPlayerCard): Promise<string[]> {
  const t = await getTranslations('player');
  const parts = [t(`position.${card.primary_position}`)];
  if (card.effective_skill) parts.push(t(`skill.${card.effective_skill}`));
  if (card.city) parts.push(card.city.name);
  return parts;
}

// Ответ API, кроме 404, — сбой: страница падает в 500, текст ошибки без ника (логи веба без ПД).
export function unexpected(status: number): Error {
  return new Error(`players: публичная карточка — ответ API ${status}`);
}
