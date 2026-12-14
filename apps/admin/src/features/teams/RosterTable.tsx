import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { useDateTime } from '../../i18n/format';
import { type Column, DataTable, StatusChip } from '../../ui';
import { useProfileLabels } from '../players/profileLabels';
import { useTeamLabels } from './labels';
import styles from './teams.module.css';

type Member = components['schemas']['AdminTeamMember'];

// Состав команды для сотрудника (спека teams §7.2, R21): весь активный состав с никами — роль, позиция, номер, дата
// вступления; возраста нет. Игрок в периоде удаления аккаунта (hidden, Р48) игрокам не виден и место не держит —
// сотрудник видит его с пометкой «Удаляет аккаунт». Статичная таблица (summary={false}): страниц нет.
export function RosterTable({ members }: { members: Member[] }) {
  const t = useTranslations('teams.roster');
  const labels = useTeamLabels();
  const profile = useProfileLabels();
  const dateTime = useDateTime();
  const none = <span className={styles.muted}>—</span>;
  const columns: Column<Member>[] = [
    {
      id: 'nickname',
      header: t('nickname'),
      cell: (m) => (
        <span className={styles.stack}>
          <span className={styles.name}>{m.nickname}</span>
          {m.hidden && <StatusChip tone="neutral">{t('hidden')}</StatusChip>}
        </span>
      ),
    },
    { id: 'role', header: t('role'), width: 'md', cell: (m) => labels.role(m.role) },
    {
      id: 'position',
      header: t('position'),
      width: 'md',
      cell: (m) => (m.position === null ? none : profile.position(m.position)),
    },
    {
      id: 'number',
      header: t('number'),
      width: 'sm',
      align: 'end',
      cell: (m) => (m.shirt_number === null ? none : m.shirt_number),
    },
    {
      id: 'joined',
      header: t('joined'),
      width: 'md',
      align: 'end',
      cell: (m) => dateTime(m.joined_at),
    },
  ];
  return (
    <DataTable
      label={t('label')}
      columns={columns}
      rowKey={(m) => m.user_id}
      rows={members}
      onRetry={() => {}}
      summary={false}
      empty={<p className={styles.text}>{t('empty')}</p>}
    />
  );
}
