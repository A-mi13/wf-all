// 404 приглашения: один ответ на код другой формы и на teams.invite_invalid (нет, отозван, истёк, команда не активна) —
// без признаков причины. Статус 404 и no-store ставит Next, noindex и no-referrer — src/proxy.ts.
import { getTranslations } from 'next-intl/server';
import Link from 'next/link';
import s from './team.module.css';

export default async function TeamInviteNotFound() {
  const t = await getTranslations('team');
  return (
    <main className={s.page}>
      <section className={s.card} aria-labelledby="team-invalid">
        <h1 id="team-invalid" className={s.title}>
          {t('invalid.title')}
        </h1>
        <p className={s.note}>{t('invalid.text')}</p>
        <Link className={s.home} href="/">
          {t('invalid.home')}
        </Link>
      </section>
    </main>
  );
}
