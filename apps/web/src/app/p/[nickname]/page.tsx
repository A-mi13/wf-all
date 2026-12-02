// Публичная карточка игрока /p/<ник> (спека players §3.6, §8.1): только игроки с согласием на показ всем.
// Без ISR и кэша данных: страница динамическая, запрос к API — no-store; отзыв согласия действует со следующего
// запроса. Заголовки ответа: X-Robots-Tag — src/proxy.ts; Cache-Control ставит Next (`no-store` на 200, 404 и 307 —
// шаг 1 плана; `public, max-age=60` страницы, разрешённый спекой, Next перезаписывает, и для отзыва это безопаснее).
import '@fontsource/oswald/600.css';
import '@fontsource/manrope/500.css';
import '@fontsource/manrope/700.css';
import type { Metadata } from 'next';
import { getTranslations } from 'next-intl/server';
import { notFound, redirect } from 'next/navigation';
import type { PublicPlayerCard } from '../../../api/server';
import { coreParts, decodeSegment, loadCard, loadStoreLinks, unexpected } from './card';
import s from './card.module.css';
import { previewBase } from './meta';
import { PlayerAvatar } from './PlayerAvatar';

export const dynamic = 'force-dynamic';

type Props = { params: Promise<{ nickname: string }> };

const robots = { index: false, follow: false } as const;

async function resolve(params: Props['params']) {
  const nickname = decodeSegment((await params).nickname);
  if (nickname === null) return { ok: false, status: 404 } as const;
  return loadCard(nickname);
}

export async function generateMetadata({ params }: Props): Promise<Metadata> {
  const res = await resolve(params);
  const preview = previewBase(process.env.WEB_PUBLIC_ORIGIN);
  const base: Metadata = {
    robots,
    ...('metadataBase' in preview ? { metadataBase: preview.metadataBase } : {}),
  };
  const t = await getTranslations('player');
  if (!res.ok) return { ...base, title: t('notFound.title') };
  const title = t('title', { nickname: res.card.nickname });
  const description = (await coreParts(res.card)).join(t('separator'));
  // без origin веба — без og:image (images: [] отменяет картинку opengraph-image), а не ссылка на localhost
  const images = 'noImage' in preview ? { images: [] } : {};
  return {
    ...base,
    title,
    description,
    openGraph: { title, description, type: 'profile', ...images },
  };
}

export default async function PlayerPage({ params }: Props) {
  const res = await resolve(params);
  if (!res.ok) {
    if (res.status === 404) notFound();
    throw unexpected(res.status);
  }
  const { card } = res;
  // ник найден через карантин старого — временный редирект на текущий (307, не кэшируется: §3.6, ревью I1)
  if (card.via_old_nickname) redirect(`/p/${encodeURIComponent(card.nickname)}`);

  const t = await getTranslations('player');
  const sep = t('separator');
  const line = [t(`position.${card.primary_position}`), card.city?.name].filter(Boolean).join(sep);
  const [details, stores] = await Promise.all([detailRows(card), loadStoreLinks()]);

  return (
    <main className={s.page}>
      <article className={s.card} aria-labelledby="player-nickname">
        <div className={s.head}>
          <PlayerAvatar />
          <div className={s.identity}>
            <h1 id="player-nickname" className={s.nickname}>
              {card.nickname}
            </h1>
            <p className={s.line}>{line}</p>
            {card.effective_skill && (
              <span className={s.badge}>{t(`skill.${card.effective_skill}`)}</span>
            )}
          </div>
        </div>
        {details.length > 0 && (
          <dl className={s.details}>
            {details.map(([term, value]) => (
              <div key={term} className={s.row}>
                <dt className={s.term}>{term}</dt>
                <dd className={s.value}>{value}</dd>
              </div>
            ))}
          </dl>
        )}
        {stores.length > 0 && (
          <nav className={s.stores} aria-label={t('store.label')}>
            {stores.map(({ platform, url }) => (
              <a key={platform} className={s.store} href={url} rel="noopener">
                {t(`store.${platform}`)}
              </a>
            ))}
          </nav>
        )}
      </article>
    </main>
  );
}

// Необязательные поля — только пришедшие в ответе (API отдаёт поля из public_fields игрока).
async function detailRows(card: PublicPlayerCard): Promise<[string, string][]> {
  const t = await getTranslations('player');
  const rows: [string, string | undefined][] = [
    [t('field.display_name'), card.display_name],
    [
      t('field.secondary_position'),
      card.secondary_position ? t(`position.${card.secondary_position}`) : undefined,
    ],
    [t('field.preferred_foot'), card.preferred_foot ? t(`foot.${card.preferred_foot}`) : undefined],
    [
      t('field.height_cm'),
      card.height_cm === undefined ? undefined : t('value.height', { cm: card.height_cm }),
    ],
    [
      t('field.shirt_number'),
      card.shirt_number === undefined ? undefined : String(card.shirt_number),
    ],
    [
      t('field.age'),
      card.age_years === undefined ? undefined : t('value.age', { years: card.age_years }),
    ],
    [t('field.favourite_club'), card.favourite_club],
    [t('field.motto'), card.motto],
    [
      t('field.preferred_times'),
      card.preferred_times?.length
        ? card.preferred_times.map((x) => t(`time.${x}`)).join(t('separator'))
        : undefined,
    ],
  ];
  return rows.filter((r): r is [string, string] => Boolean(r[1]));
}
