import { useNavigate, useSearch } from '@tanstack/react-router';
import { useTranslations } from 'use-intl';
import { paths } from '../../app/paths';
import { useSession } from '../../app/session';
import { PageHeader, type TabItem, Tabs } from '../../ui';
import { parseTeamsSearch, STATUSES, type TeamsSearch } from './search';
import { TeamsTable } from './TeamsTable';
import styles from './teams.module.css';

const ALL = 'all';

// «Команды» (спека teams §7.3; план teams 1, Task 11; группа меню «Игроки», право teams.teams.read — проверяет
// каркас; на телефоне открыт целиком — не staff.*): вкладки статуса (search-параметр status; без него — все), под ними
// — таблица с поиском по названию и фильтром города. Модератору сервер отдаёт только его города.
export function TeamsPage() {
  const t = useTranslations('teams');
  const session = useSession();
  const navigate = useNavigate();
  const search = parseTeamsSearch(useSearch({ strict: false }));
  if (session.status !== 'active') return null;

  // «Все» — первой (как по умолчанию): на телефоне вкладки не прокручиваются
  const tabs: TabItem[] = [
    { value: ALL, label: t('tabs.all') },
    ...STATUSES.map((s) => ({ value: s, label: t(`tabs.${s}`) })),
  ];

  // Фильтры — в адрес: replace, чтобы «Назад» не листал каждый щелчок; пустые значения не пишутся.
  const update = (patch: Partial<TeamsSearch>) => {
    const next: TeamsSearch = { ...search, ...patch };
    for (const k of Object.keys(next) as (keyof TeamsSearch)[]) if (!next[k]) delete next[k];
    void navigate({ to: paths.teams, search: next, replace: true });
  };

  return (
    <div className={styles.page}>
      <PageHeader title={t('title')} subtitle={t('subtitle')} />
      <Tabs
        label={t('tabs.label')}
        items={tabs}
        value={search.status ?? ALL}
        onChange={(v) => update({ status: STATUSES.find((s) => s === v) })}
      >
        <TeamsTable
          me={session.me}
          search={search}
          onChange={update}
          onReset={() =>
            void navigate({ to: paths.teams, search: { status: search.status }, replace: true })
          }
        />
      </Tabs>
    </div>
  );
}
