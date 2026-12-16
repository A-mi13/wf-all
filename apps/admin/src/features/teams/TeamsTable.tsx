import { useNavigate } from '@tanstack/react-router';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { can, type Me } from '../../app/permissions';
import { paths } from '../../app/paths';
import { useNumber } from '../../i18n/format';
import {
  Button,
  type Column,
  DataTable,
  EmptyState,
  Form,
  infiniteTableProps,
  type Option,
  SelectField,
  StatusChip,
} from '../../ui';
import { useAllCities } from '../flags/useAllCities';
import { cityLabel, useCityNames } from '../staff/cities';
import { useTeamLabels } from './labels';
import { READ_PERMISSION, useTeams } from './queries';
import type { TeamsSearch } from './search';
import styles from './teams.module.css';

type Row = components['schemas']['AdminTeamSummary'];

// Таблица команд (спека teams §7.3; план teams 1, Task 11): DataTable «Команда · Город · Капитан · Формат · Состав ·
// Статус» по listTeams, по названию. Поиск и город — search-параметры маршрута (экран меняет их навигацией). Город:
// модератору — только свои города (сервер всё равно сужает), остальным — все города справочника; без geo.cities.read
// фильтра нет. «Открыть» — карточка команды.
export function TeamsTable({
  me,
  search,
  onChange,
  onReset,
}: {
  me: Me;
  search: TeamsSearch;
  onChange: (patch: Partial<TeamsSearch>) => void;
  onReset: () => void;
}) {
  const t = useTranslations('teams');
  const navigate = useNavigate();
  const labels = useTeamLabels();
  const number = useNumber();
  const { city, q } = search;
  const list = useTeams({ status: search.status, city, q });

  const columns: Column<Row>[] = [
    {
      id: 'team',
      header: t('table.team'),
      cell: (row) => <span className={styles.name}>{row.name}</span>,
    },
    { id: 'city', header: t('table.city'), width: 'md', cell: (row) => row.city_name },
    {
      id: 'captain',
      header: t('table.captain'),
      width: 'md',
      cell: (row) => labels.player(row.captain),
    },
    {
      id: 'format',
      header: t('table.format'),
      width: 'sm',
      cell: (row) => labels.format(row.primary_format),
    },
    {
      id: 'roster',
      header: t('table.roster'),
      width: 'sm',
      align: 'end',
      cell: (row) => number(row.active_count),
    },
    {
      id: 'status',
      header: t('table.status'),
      width: 'sm',
      cell: (row) => {
        const s = labels.status(row.status);
        return <StatusChip tone={s.tone}>{s.text}</StatusChip>;
      },
    },
    {
      id: 'open',
      header: t('table.actions'),
      width: 'sm',
      align: 'end',
      cell: (row) => (
        <Button
          variant="secondary"
          aria-label={t('table.open_label', { name: row.name })}
          onClick={() => void navigate({ to: paths.team, params: { teamId: row.id } })}
        >
          {t('table.open')}
        </Button>
      ),
    },
  ];

  const dirty = Boolean(city || q);
  return (
    <DataTable
      label={t('table.label')}
      tableId="teams"
      columns={columns}
      rowKey={(row) => row.id}
      {...infiniteTableProps(list)}
      search={{
        value: q ?? '',
        onChange: (v) => onChange({ q: v.trim() ? v : undefined }),
        placeholder: t('table.search'),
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
          <EmptyState illustration="team" title={t('empty')} text={t('empty_text')} />
        )
      }
      dirty={dirty}
      onReset={onReset}
    />
  );
}

// Город таблицы (и таблицы запросов капитанства): модератору (право чтения scoped) — только его города, остальным —
// все города справочника.
export function CityFilter(props: {
  me: Me;
  value: string | undefined;
  onChange: (city: string | undefined) => void;
}) {
  return props.me.permissions[READ_PERMISSION] === 'scoped' ? (
    <ScopedCities {...props} />
  ) : (
    <AllCities value={props.value} onChange={props.onChange} />
  );
}

function ScopedCities(props: {
  me: Me;
  value: string | undefined;
  onChange: (city: string | undefined) => void;
}) {
  const names = useCityNames(props.me.city_ids);
  const options = props.me.city_ids.map((id) => {
    const c = names.data?.items.find((x) => x.id === id);
    return { value: id, label: c ? cityLabel(c) : id };
  });
  return <CitySelect options={options} value={props.value} onChange={props.onChange} />;
}

function AllCities(props: {
  value: string | undefined;
  onChange: (city: string | undefined) => void;
}) {
  const all = useAllCities({}, props.value ? [props.value] : []);
  const options = all.cities.map((c) => ({ value: c.id, label: cityLabel(c) }));
  return <CitySelect options={options} value={props.value} onChange={props.onChange} />;
}

function CitySelect({
  options,
  value,
  onChange,
}: {
  options: Option[];
  value: string | undefined;
  onChange: (city: string | undefined) => void;
}) {
  const t = useTranslations('teams.table');
  // значение формы — из адреса; изменение сразу уходит в адрес
  const form = useForm<{ city: string }>({ values: { city: value ?? '' } });
  return (
    <Form form={form} onSubmit={() => {}}>
      <SelectField
        name="city"
        label={t('city_filter')}
        placeholder={t('city_all')}
        options={options}
        rules={{
          onChange: (e: { target: { value: string } }) => onChange(e.target.value || undefined),
        }}
      />
    </Form>
  );
}
