// Приглашение в команду /t/<slug>?invite=<код> (спека teams §3.4, §7.4, Р28, R11): запасной путь ссылки из чата, если
// приложение её не перехватило. С годным кодом — превью команды без людей (previewTeamInvite) и кнопки магазинов; без
// кода — «Откройте приложение» без данных команды (анонимной ручки по slug нет, slug сам команду не раскрывает);
// код другой формы или недействительный — 404 «Ссылка недействительна». Кнопки «Открыть в приложении» нет:
// универсальную ссылку на тот же домен из открытой страницы iOS не перехватывает (правило web-players).
// Заголовки: X-Robots-Tag и Referrer-Policy — src/proxy.ts; Cache-Control (no-store) ставит Next динамической странице.
import type { Metadata } from 'next';
import { getLocale, getTranslations } from 'next-intl/server';
import { notFound } from 'next/navigation';
import { apiServer } from '../../../api/server';
import type { Locale } from '../../../i18n/messages';
import { loadStoreLinks } from '../../p/[nickname]/card';
import { ageLabel, type InviteTeam, inviteParam, inviteView, unexpected } from './invite';
import s from './team.module.css';

export const dynamic = 'force-dynamic';

type Props = { searchParams: Promise<Record<string, string | string[] | undefined>> };

// Заголовок — общий для всех состояний: название команды — только в теле, без кода в метаданных
export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations('team');
  return { title: t('title'), robots: { index: false, follow: false } };
}

export default async function TeamInvitePage({ searchParams }: Props) {
  const param = inviteParam((await searchParams).invite);
  if (param.kind === 'invalid') notFound();
  if (param.kind === 'none') return <NoCode />;

  const locale = (await getLocale()) as Locale;
  const view = inviteView(await apiServer(locale).previewTeamInvite(param.code));
  if (view.kind === 'invalid') notFound();
  if (view.kind === 'error') throw unexpected(view.status);
  return <Preview team={view.team} mode={view.mode} />;
}

async function Preview({ team, mode }: { team: InviteTeam; mode: string | null }) {
  const t = await getTranslations('team');
  const { key: ageKey, ...ageValues } = ageLabel(team.min_age, team.max_age);
  const rows: [string, string][] = [
    [t('field.city'), team.city_name],
    // «5x5» контракта — «5×5» на экране (как в админке)
    [t('field.format'), team.primary_format.replace('x', '×')],
    [t('field.players'), t('value.players', { count: team.active_count })],
    [t('field.age'), t(`value.${ageKey}`, ageValues)],
  ];
  return (
    <main className={s.page}>
      <article className={s.card} aria-labelledby="team-name">
        <p className={s.kicker}>{t('kicker')}</p>
        <h1 id="team-name" className={s.name}>
          {team.name}
        </h1>
        <dl className={s.details}>
          {rows.map(([term, value]) => (
            <div key={term} className={s.row}>
              <dt className={s.term}>{term}</dt>
              <dd className={s.value}>{value}</dd>
            </div>
          ))}
        </dl>
        {mode && <p className={s.note}>{t(`mode.${mode}`)}</p>}
        <p className={s.note}>{t('join')}</p>
        <Stores />
      </article>
    </main>
  );
}

async function NoCode() {
  const t = await getTranslations('team');
  return (
    <main className={s.page}>
      <article className={s.card} aria-labelledby="team-open-app">
        <h1 id="team-open-app" className={s.title}>
          {t('noCode.title')}
        </h1>
        <p className={s.note}>{t('noCode.text')}</p>
        <Stores />
      </article>
    </main>
  );
}

// Кнопки магазинов — store_url ручки версий (общий loadStoreLinks карточки игрока): ошибка или пусто — кнопки нет
async function Stores() {
  const [t, stores] = await Promise.all([getTranslations('player'), loadStoreLinks()]);
  if (stores.length === 0) return null;
  return (
    <nav className={s.stores} aria-label={t('store.label')}>
      {stores.map(({ platform, url }) => (
        <a key={platform} className={s.store} href={url} rel="noopener">
          {t(`store.${platform}`)}
        </a>
      ))}
    </nav>
  );
}
