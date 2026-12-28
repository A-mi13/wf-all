import { useNavigate, useSearch } from '@tanstack/react-router';
import { useTranslations } from 'use-intl';
import { paths } from '../../app/paths';
import { useSession } from '../../app/session';
import { PageHeader } from '../../ui';
import { ClaimsTable } from './ClaimsTable';
import { type ClaimsSearch, parseClaimsSearch } from './search';
import { TeamsSections } from './TeamsPage';
import styles from './teams.module.css';

// «Запросы капитанства» (спека teams §7.3, часть 2; план teams 2, Task 10): раздел «Команд» /teams/claims — ссылки-
// вкладки разделов, под ними таблица запросов «капитан пропал». Решения — в карточке команды. Модератору сервер
// отдаёт только его города.
export function ClaimsPage() {
  const t = useTranslations('teams.claims');
  const session = useSession();
  const navigate = useNavigate();
  const search = parseClaimsSearch(useSearch({ strict: false }));
  if (session.status !== 'active') return null;

  // Фильтры — в адрес: replace, чтобы «Назад» не листал каждый щелчок; пустые значения не пишутся.
  const update = (patch: Partial<ClaimsSearch>) => {
    const next: ClaimsSearch = { ...search, ...patch };
    for (const k of Object.keys(next) as (keyof ClaimsSearch)[]) if (!next[k]) delete next[k];
    void navigate({ to: paths.teamClaims, search: next, replace: true });
  };

  return (
    <div className={styles.page}>
      <PageHeader title={t('title')} subtitle={t('subtitle')} />
      <TeamsSections me={session.me} current="claims" />
      <ClaimsTable
        me={session.me}
        search={search}
        onChange={update}
        onReset={() => void navigate({ to: paths.teamClaims, search: {}, replace: true })}
      />
    </div>
  );
}
