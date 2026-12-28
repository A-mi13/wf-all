import { useNavigate } from '@tanstack/react-router';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { can, type Me } from '../../app/permissions';
import { paths } from '../../app/paths';
import {
  Button,
  type Column,
  DataTable,
  EmptyState,
  infiniteTableProps,
  RelativeTime,
} from '../../ui';
import { useTeamLabels } from './labels';
import { useClaims } from './queries';
import { CLAIM_STATUSES, type ClaimsSearch } from './search';
import { CityFilter } from './TeamsTable';
import styles from './teams.module.css';

type Row = components['schemas']['AdminCaptaincyClaim'];

// Таблица запросов «капитан пропал» (спека teams §3.12, §7.3; план teams 2, Task 10): DataTable «Команда · Заявитель ·
// Основание · Причина · Создан» по listCaptaincyClaims; статус — чипы (по умолчанию pending), город — как в таблице
// команд (CityFilter). Фильтры — search-параметры маршрута (экран меняет их навигацией). Строка и название команды
// открывают карточку команды — решение там (ClaimBlock).
export function ClaimsTable({
  me,
  search,
  onChange,
  onReset,
}: {
  me: Me;
  search: ClaimsSearch;
  onChange: (patch: Partial<ClaimsSearch>) => void;
  onReset: () => void;
}) {
  const t = useTranslations('teams.claims');
  const navigate = useNavigate();
  const labels = useTeamLabels();
  const status = search.status ?? 'pending';
  const { city } = search;
  const list = useClaims({ status, city });
  const open = (row: Row) => void navigate({ to: paths.team, params: { teamId: row.team_id } });

  const columns: Column<Row>[] = [
    {
      id: 'team',
      header: t('table.team'),
      cell: (row) => (
        <Button
          variant="link"
          onClick={(e) => {
            // строка открыла бы карточку второй раз
            e.stopPropagation();
            open(row);
          }}
        >
          {row.team_name}
        </Button>
      ),
    },
    {
      id: 'claimant',
      header: t('table.claimant'),
      width: 'md',
      cell: (row) => (
        <span className={styles.claimant}>
          <span className={styles.name}>{row.claimant.nickname}</span>
          <span className={styles.muted}>{labels.role(row.claimant.role)}</span>
        </span>
      ),
    },
    { id: 'basis', header: t('table.basis'), cell: (row) => labels.claimBasis(row.basis) },
    {
      id: 'reason',
      header: t('table.reason'),
      width: 'md',
      cell: (row) => labels.claimReason(row.reason_code),
    },
    {
      id: 'created',
      header: t('table.created'),
      width: 'sm',
      cell: (row) => <RelativeTime value={row.created_at} />,
    },
  ];

  const dirty = Boolean(city || search.status);
  return (
    <DataTable
      label={t('table.label')}
      tableId="team-claims"
      columns={columns}
      rowKey={(row) => row.id}
      onRowClick={open}
      {...infiniteTableProps(list)}
      chips={{
        label: t('tabs.label'),
        value: status,
        options: CLAIM_STATUSES.map((s) => ({ value: s, label: t(`tabs.${s}`) })),
        // pending — по умолчанию, в адрес не пишется
        onChange: (v) =>
          onChange({ status: CLAIM_STATUSES.find((s) => s === v && s !== 'pending') }),
      }}
      filters={
        can(me, 'geo.cities.read')
          ? {
              active: city ? 1 : 0,
              content: <CityFilter me={me} value={city} onChange={(c) => onChange({ city: c })} />,
            }
          : undefined
      }
      empty={
        dirty ? undefined : (
          <EmptyState illustration="captain" title={t('empty')} text={t('empty_text')} />
        )
      }
      dirty={dirty}
      onReset={onReset}
    />
  );
}
