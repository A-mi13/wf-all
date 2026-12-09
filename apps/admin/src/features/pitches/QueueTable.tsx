import { useNavigate } from '@tanstack/react-router';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { can, type Me } from '../../app/permissions';
import { paths } from '../../app/paths';
import {
  Button,
  type Column,
  DataTable,
  EmptyState,
  Form,
  infiniteTableProps,
  type Option,
  RelativeTime,
  SelectField,
  StatusChip,
} from '../../ui';
import { useAllCities } from '../flags/useAllCities';
import { cityLabel, useCityNames } from '../staff/cities';
import { usePitchLabels } from './labels';
import { READ_PERMISSION, usePitchQueue } from './queries';
import { FLAGS, PHOTO_FLAGS, type PitchesSearch } from './search';
import styles from './pitches.module.css';

type Item = components['schemas']['PitchQueueItem'];

// Очередь площадок (спека pitches §7.3, макет 07 «pitches»; план pitches Task 11): DataTable «Площадка · Добавил ·
// Город · Флаг · Ждёт» по listPitchQueue, старые сверху. «Флаг» — у новых полей флаги алгоритма (§7.4: «Чисто» —
// зелёный, остальные — жёлтые), у правки — «Предложение правки», у новых фото — их число, у жалоб на фото — число
// жалоб и причины с количеством (без комментариев, Р36) и подсказка срока у «людей». Поиск, чип флага и город —
// search-параметры маршрута (экран меняет их навигацией). Город: модератору — только свои города (сервер всё равно
// сужает), остальным — все города справочника. «Открыть» — карточка поля, у правки — экран предложения (Task 12).
export function QueueTable({
  me,
  search,
  photosAvailable,
  onChange,
  onReset,
}: {
  me: Me;
  search: PitchesSearch;
  photosAvailable: boolean;
  onChange: (patch: Partial<PitchesSearch>) => void;
  onReset: () => void;
}) {
  const t = useTranslations('pitches');
  const navigate = useNavigate();
  const labels = usePitchLabels();
  const { city, flag, q } = search;
  const list = usePitchQueue({ kind: search.tab, city, flag, q });

  const open = (row: Item) =>
    row.kind === 'edit' && row.proposal_id
      ? void navigate({ to: paths.pitchEdit, params: { proposalId: row.proposal_id } })
      : void navigate({ to: paths.pitch, params: { pitchId: row.pitch.id } });

  const author = (row: Item) => {
    if (row.author) return labels.author(row.author);
    // у новых фото — кто добавил (без повторов); у жалоб на фото автора нет: жалобщики анонимны (§7.2)
    const added = [...new Set(row.photos?.map((p) => labels.author(p.added_by)) ?? [])];
    return added.length > 0 ? added.join(', ') : <span className={styles.muted}>—</span>;
  };

  const columns: Column<Item>[] = [
    {
      id: 'pitch',
      header: t('table.pitch'),
      cell: (row) => (
        <span className={styles.stack}>
          <span className={styles.name}>{row.pitch.name}</span>
          <Thumbs row={row} />
        </span>
      ),
    },
    { id: 'author', header: t('table.author'), width: 'md', cell: author },
    { id: 'city', header: t('table.city'), width: 'md', cell: (row) => row.pitch.city_name },
    { id: 'flag', header: t('table.flag'), cell: (row) => <ItemFlags row={row} /> },
    {
      id: 'since',
      header: t('table.since'),
      width: 'sm',
      align: 'end',
      cell: (row) => <RelativeTime value={row.since} />,
    },
    {
      id: 'open',
      header: t('table.actions'),
      width: 'sm',
      align: 'end',
      cell: (row) => (
        <Button
          variant="secondary"
          aria-label={t('table.open_label', { name: row.pitch.name })}
          onClick={() => open(row)}
        >
          {t('table.open')}
        </Button>
      ),
    },
  ];

  const flags = FLAGS.filter((f) => photosAvailable || !PHOTO_FLAGS.includes(f));
  const dirty = Boolean(city || flag || q);
  return (
    <DataTable
      label={t('table.label')}
      tableId="pitches"
      columns={columns}
      rowKey={(row) => `${row.kind}:${row.pitch.id}:${row.proposal_id ?? row.photo?.id ?? ''}`}
      {...infiniteTableProps(list)}
      search={{
        value: q ?? '',
        onChange: (v) => onChange({ q: v.trim() ? v : undefined }),
        placeholder: t('table.search'),
      }}
      chips={{
        label: t('table.flag_filter'),
        value: flag ?? '',
        options: [
          { value: '', label: t('table.flag_all') },
          ...flags.map((f) => ({ value: f, label: labels.flag(f) })),
        ],
        onChange: (v) => onChange({ flag: flags.find((f) => f === v) }),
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
          <EmptyState illustration="pitch" title={t('empty')} text={t('empty_text')} />
        )
      }
      dirty={dirty}
      onReset={onReset}
    />
  );
}

// Миниатюры элемента фото (спека pitches §7.3): у «Новых фото» — непросмотренные фото с ником добавившего в подписи,
// у жалобы — фото, на которое жалуются. Решения по ним — в карточке поля («Открыть»).
function Thumbs({ row }: { row: Item }) {
  const t = useTranslations('pitches');
  const labels = usePitchLabels();
  const photos =
    row.kind === 'photos'
      ? (row.photos ?? []).map((p) => ({
          id: p.id,
          url: p.image.variants.thumb?.url,
          alt: t('card.photo_alt', { author: labels.author(p.added_by) }),
        }))
      : row.kind === 'photo_report' && row.photo
        ? [
            {
              id: row.photo.id,
              url: row.photo.image.variants.thumb?.url,
              alt: t('table.reported_photo'),
            },
          ]
        : [];
  const shown = photos.filter((p) => p.url);
  if (shown.length === 0) return null;
  return (
    <span className={styles.queueThumbs}>
      {shown.map((p) => (
        <img key={p.id} className={styles.queueThumb} src={p.url} alt={p.alt} />
      ))}
    </span>
  );
}

// «Флаг» строки по виду элемента.
function ItemFlags({ row }: { row: Item }) {
  const t = useTranslations('pitches');
  const labels = usePitchLabels();
  switch (row.kind) {
    case 'new':
      return row.flags.length === 0 ? (
        <StatusChip tone="success">{t('flags.clean')}</StatusChip>
      ) : (
        <span className={styles.chips}>
          {row.flags.map((f) => (
            <StatusChip key={f} tone="warning">
              {labels.flag(f)}
            </StatusChip>
          ))}
        </span>
      );
    case 'edit':
      return <span className={styles.muted}>{t('table.edit')}</span>;
    case 'photos':
      return <span>{t('table.photos', { count: row.photos?.length ?? 0 })}</span>;
    case 'photo_report':
      return <ReportSummary row={row} />;
    default:
      return <span className={styles.muted}>{t('unknown')}</span>;
  }
}

// Жалобы на фото: число, причины с количеством; у «людей» — срок реакции (регламент, §3.5.2).
function ReportSummary({ row }: { row: Item }) {
  const t = useTranslations('pitches');
  const labels = usePitchLabels();
  const reasons = row.reasons ?? [];
  return (
    <span className={styles.stack}>
      <span>{t('table.reports', { count: row.report_count ?? 0 })}</span>
      {reasons.map((r) => (
        <span key={r.code} className={styles.muted}>
          {t('table.reason_count', { reason: labels.reason(r.code), count: r.count })}
        </span>
      ))}
      {reasons.some((r) => r.code === 'people') && (
        <span className={styles.hint}>{t('people_hint')}</span>
      )}
    </span>
  );
}

// Город очереди: модератору (право чтения scoped) — только его города, остальным — все города справочника.
function CityFilter({
  me,
  value,
  onChange,
}: {
  me: Me;
  value: string | undefined;
  onChange: (city: string | undefined) => void;
}) {
  return me.permissions[READ_PERMISSION] === 'scoped' ? (
    <ScopedCities me={me} value={value} onChange={onChange} />
  ) : (
    <AllCities value={value} onChange={onChange} />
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
  const t = useTranslations('pitches.table');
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
