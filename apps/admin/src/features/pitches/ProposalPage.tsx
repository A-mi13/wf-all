import { useIsMutating } from '@tanstack/react-query';
import { useNavigate, useParams } from '@tanstack/react-router';
import { type ReactNode, useState } from 'react';
import { useTranslations } from 'use-intl';
import { isApiError } from '../../api/client';
import type { components } from '../../api/gen/admin';
import { paths } from '../../app/paths';
import { useCan } from '../../app/session';
import { useMoney } from '../../i18n/format';
import {
  Button,
  type Column,
  DataState,
  DataTable,
  PageHeader,
  RelativeTime,
  Skeleton,
  StatusChip,
  useErrorText,
  useToast,
} from '../../ui';
import { CURRENCIES } from '../geo/currencies';
import { useGeoDistricts } from '../geo/queries';
import { changedRows } from './decisions';
import { EDIT_REJECT_CODES, useDecisionLabels, usePitchLabels } from './labels';
import { DECIDE_KEY, useAcceptProposal, useRejectProposal, useStaleDecision } from './mutations';
import { MODERATE_PERMISSION, usePitch, useProposal } from './queries';
import { ReasonDialog, type ReasonValues } from './RejectDialog';
import styles from './pitches.module.css';

type Proposal = components['schemas']['AdminPitchEditProposal'];
type Row = components['schemas']['PitchEditRow'];

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// Предложение правки (спека pitches §3.4, §7.3; план pitches Task 12; маршрут /pitches/edits/$proposalId — вложенный
// адрес «Площадок»): таблица «Поле · Сейчас · Предлагают» («Сейчас» — текущее значение поля в момент просмотра,
// совпавшие строки скрыты), автор и время, переход в карточку поля. Решения — при pitches.pitches.moderate в городе
// поля, у pending: «Принять» (pitch_version предложения; строк нет — неактивна, подсказка отклонить «Без изменений»)
// и «Отклонить» (окно причины; при пустых строках выбрана no_change). У решённого — статус, причина и комментарий.
// 404 и id не uuid — «не найдено или вне ваших городов».
export function ProposalPage() {
  const params = useParams({ strict: false });
  const id = typeof params.proposalId === 'string' ? params.proposalId : '';
  if (!UUID.test(id)) return <NotFound />;
  return <ProposalData key={id} id={id} />;
}

function NotFound() {
  const t = useTranslations('pitches.proposal');
  return (
    <div className={styles.page}>
      <PageHeader title={t('not_found_title')} subtitle={t('not_found_text')} />
    </div>
  );
}

function ProposalData({ id }: { id: string }) {
  const proposal = useProposal(id);
  if (isApiError(proposal.error, 'pitches.proposal_not_found') && proposal.data === undefined)
    return <NotFound />;
  return (
    <DataState
      query={proposal}
      skeleton={
        <div className={styles.page}>
          <Skeleton.Text lines={2} />
          <Skeleton.Table />
        </div>
      }
    >
      {(p) => <ProposalView proposal={p} />}
    </DataState>
  );
}

function ProposalView({ proposal: p }: { proposal: Proposal }) {
  const t = useTranslations('pitches');
  const labels = usePitchLabels();
  const decisions = useDecisionLabels();
  const navigate = useNavigate();
  const toast = useToast();
  const stale = useStaleDecision();
  const errorText = useErrorText();
  const busy = useIsMutating({ mutationKey: DECIDE_KEY }) > 0;
  const accept = useAcceptProposal(p.id);
  const reject = useRejectProposal(p.id);
  const [rejecting, setRejecting] = useState(false);
  const canDecide = useCan(MODERATE_PERMISSION, p.city_id) && p.status === 'pending';
  const rows = changedRows(p.rows);
  const status = decisions.editStatus(p.status);

  const columns: Column<Row>[] = [
    {
      id: 'field',
      header: t('proposal.field'),
      width: 'md',
      cell: (r) => decisions.field(r.field),
    },
    {
      id: 'current',
      header: t('proposal.current'),
      cell: (r) => <Value row={r} value={r.current} proposal={p} />,
    },
    {
      id: 'proposed',
      header: t('proposal.proposed'),
      cell: (r) => (
        <span className={styles.proposed}>
          <Value row={r} value={r.proposed} proposal={p} />
        </span>
      ),
    },
  ];

  const onAccept = () =>
    accept.mutate(
      { pitch_version: p.pitch_version },
      {
        onSuccess: () => toast.success(t('toasts.proposal_accepted')),
        onError: (e) => {
          if (!stale(e)) toast.error(errorText(e));
        },
      },
    );
  const onReject = async (v: ReasonValues) => {
    const code = EDIT_REJECT_CODES.find((c) => c === v.code);
    if (!code) return;
    await reject.mutateAsync({ reason_code: code, comment: v.comment });
    toast.success(t('toasts.proposal_rejected'));
    setRejecting(false);
  };

  return (
    <div className={styles.page}>
      <PageHeader
        title={t('proposal.title')}
        subtitle={t('proposal.subtitle', { author: labels.author(p.author) })}
      />
      <div className={styles.proposalHead}>
        <Button
          variant="link"
          onClick={() => void navigate({ to: paths.pitch, params: { pitchId: p.pitch_id } })}
        >
          {p.pitch_name}
        </Button>
        <StatusChip tone={status.tone}>{status.text}</StatusChip>
        <span className={styles.muted}>
          <RelativeTime value={p.decided_at ?? p.created_at} />
        </span>
      </div>
      {p.status === 'rejected' && (p.reject_code || p.comment) && (
        <p className={styles.text}>
          {[p.reject_code && decisions.editReject(p.reject_code), p.comment]
            .filter(Boolean)
            .join(' · ')}
        </p>
      )}
      <div className={styles.card}>
        {rows.length === 0 ? (
          <p className={styles.text}>{t('proposal.none')}</p>
        ) : (
          <DataTable
            label={t('proposal.table')}
            columns={columns}
            rowKey={(r) => r.field}
            rows={rows}
            onRetry={() => {}}
          />
        )}
      </div>
      {canDecide && (
        <div className={styles.actionsRow}>
          <Button
            loading={accept.isPending}
            disabled={rows.length === 0 || (busy && !accept.isPending)}
            onClick={onAccept}
          >
            {t('proposal.accept')}
          </Button>
          <Button variant="danger-outline" disabled={busy} onClick={() => setRejecting(true)}>
            {t('proposal.reject')}
          </Button>
        </div>
      )}
      <ReasonDialog
        open={rejecting}
        onClose={() => setRejecting(false)}
        title={t('proposal.reject_title')}
        description={t('proposal.reject_text')}
        submitLabel={t('proposal.reject')}
        codes={EDIT_REJECT_CODES.map((c) => ({ value: c, label: decisions.editReject(c) }))}
        initialCode={rows.length === 0 ? 'no_change' : undefined}
        comment={t('reject.comment')}
        pending={reject.isPending}
        onSubmit={onReject}
        onError={(e) => stale(e, () => setRejecting(false))}
      />
    </div>
  );
}

// Значение строки в форме PitchUpdate (строка, число, булево, location, formats, id района, null).
function Value({ row, value, proposal }: { row: Row; value: unknown; proposal: Proposal }) {
  const t = useTranslations('pitches.card');
  const labels = usePitchLabels();
  const canDistricts = useCan('geo.cities.read', proposal.city_id);
  const none: ReactNode = <span className={styles.muted}>{t('not_set')}</span>;
  if (value === null || value === undefined || value === '') return none;
  switch (row.field) {
    case 'surface':
      return <>{labels.surface(String(value))}</>;
    case 'kind':
      return <>{labels.kind(String(value))}</>;
    case 'formats':
      return (
        <>{Array.isArray(value) ? value.map((f) => labels.format(String(f))).join(', ') : none}</>
      );
    case 'location': {
      const loc = value && typeof value === 'object' ? Object.entries(value) : [];
      const lat = loc.find(([k]) => k === 'lat')?.[1];
      const lon = loc.find(([k]) => k === 'lon')?.[1];
      return <span className={styles.mono}>{`${String(lat)}, ${String(lon)}`}</span>;
    }
    case 'district_id':
      return canDistricts ? (
        <DistrictName cityId={proposal.city_id} id={String(value)} />
      ) : (
        <span className={styles.mono}>{String(value)}</span>
      );
    case 'price_per_hour_minor':
      return typeof value === 'number' ? <Price pitchId={proposal.pitch_id} minor={value} /> : none;
    default:
      return typeof value === 'boolean' ? (
        <>{value ? t('yes') : t('no')}</>
      ) : (
        <span className={styles.pre}>{String(value)}</span>
      );
  }
}

function DistrictName({ cityId, id }: { cityId: string; id: string }) {
  const districts = useGeoDistricts(cityId);
  const d = districts.data?.items.find((x) => x.id === id);
  return d ? <>{d.name}</> : <span className={styles.mono}>{id}</span>;
}

// Цена — в валюте поля (её нет в предложении: из карточки поля); валюты нет в списке сборки — минорные единицы.
function Price({ pitchId, minor }: { pitchId: string; minor: number }) {
  const t = useTranslations('pitches.card');
  const money = useMoney();
  const card = usePitch(pitchId);
  const currency = card.data?.currency ?? null;
  const exponent = CURRENCIES.find((c) => c.code === currency)?.exponent;
  if (currency === null || exponent === undefined)
    return <>{t('price_minor', { minor, currency: currency ?? '—' })}</>;
  return <>{money(minor, currency, exponent)}</>;
}
