// Приглашение в команду /t/<slug>#invite=<код> (спека teams §3.4, §7.4, Р28, R11): запасной путь ссылки из чата, если
// приложение её не перехватило. Код — во фрагменте адреса: браузер не шлёт его на сервер (журналы CDN и хостинга,
// Referer, кэш). Сервер отдаёт оболочку без данных команды: общий заголовок и состояние загрузки; кнопки магазинов
// готовит сервер (слот stores), показывает клиент после гидратации — в превью и «Откройте приложение» (без JS — только
// загрузка). Фрагмент читает и превью запрашивает клиентский компонент (invite-client.tsx → /api/team-invite-preview).
// Query адреса не читается вовсе. Статус страницы — 200 и для недействительного кода (сервер кода не видит). Кнопки
// «Открыть в приложении» нет: универсальную ссылку на тот же домен из открытой страницы iOS не перехватывает.
// Заголовки: X-Robots-Tag и Referrer-Policy — src/proxy.ts; Cache-Control (no-store) ставит Next динамической странице.
import type { Metadata } from 'next';
import { getTranslations } from 'next-intl/server';
import { loadStoreLinks } from '../../p/[nickname]/card';
import { TeamInvite } from './invite-client';
import s from './team.module.css';

export const dynamic = 'force-dynamic';

// Заголовок — общий для всех состояний: название команды — только в теле
export async function generateMetadata(): Promise<Metadata> {
  const t = await getTranslations('team');
  return { title: t('title'), robots: { index: false, follow: false } };
}

export default function TeamInvitePage() {
  return <TeamInvite stores={<Stores />} />;
}

// Кнопки магазинов — store_url ручки версий (общий loadStoreLinks карточки игрока): ошибка или пусто — кнопки нет.
// Рисует сервер, клиентский компонент ставит их в превью и «Откройте приложение».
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
