// 404 карточки: один ответ на «нет игрока», «скрыт», «не публичен» и прочее (единый 404 спеки players) — без
// признаков причины. Статус 404 и no-store ставит Next (шаг 1), noindex — он же и src/proxy.ts.
import { getTranslations } from 'next-intl/server';
import Link from 'next/link';
import s from './card.module.css';

export default async function PlayerNotFound() {
  const t = await getTranslations('player');
  return (
    <main className={s.page}>
      <section className={s.card}>
        <h1 className={s.title}>{t('notFound.title')}</h1>
        <Link className={s.home} href="/">
          {t('notFound.home')}
        </Link>
      </section>
    </main>
  );
}
