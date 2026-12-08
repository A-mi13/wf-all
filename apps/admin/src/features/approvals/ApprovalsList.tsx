import { useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { useNavigate } from '@tanstack/react-router';
import { useEffect, useId, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import { type ApiError, isUnknownOutcome, unwrap } from '../../api/client';
import { useApi } from '../../api/context';
import type { components } from '../../api/gen/admin';
import { useAdminMutation } from '../../api/mutation';
import { isDesktopOnlyDecision } from '../../app/desktopOnly';
import { paths } from '../../app/paths';
import { can, type Me } from '../../app/permissions';
import {
  Button,
  type Column,
  CopyButton,
  DataTable,
  DesktopOnlyNotice,
  EmptyState,
  infiniteTableProps,
  RelativeTime,
  useNow,
  StatusChip,
  useErrorText,
  useIsHandheld,
  useToast,
} from '../../ui';
import { cityLabel, useCityNames } from '../staff/cities';
import { GEO_KEY } from '../geo/queries';
import { PITCHES_KEY, READ_PERMISSION as PITCH_READ, usePitch } from '../pitches/queries';
import { ACCOUNTS_KEY, accountKey, useRoleLabel } from '../staff/queries';
import {
  useApprovalAction,
  useApprovalFailureText,
  useApprovalStatus,
  useCountrySummary,
} from './labels';
import { approvalsListKey, useFindApproval, useSettleDecision } from './queries';
import { RejectDialog } from './RejectDialog';
import type { ApprovalBox } from './search';
import { type MfaResetSummary, summarizePayload } from './summary';
import styles from './approvals.module.css';

type Approval = components['schemas']['Approval'];

// Решения подтверждений — под одним ключом: пока любое идёт, кнопки других строк недоступны.
const DECIDE_KEY = ['approvals', 'decide'] as const;

// Список вкладки (DataTable, курсор «Показать ещё»): «Входящие» — box=incoming&status=pending,
// «Мои» — box=mine, все состояния. Строка — запрос (действие, кто и когда), «кому и что» из payload,
// срок или итог (кто решил, комментарий, причина неудачи), решение.
// - «Подтвердить» — сразу, без окна (контракт e2e Task 16); итог — по status ответа: executed —
//   успех (и перечитывание учёток), failed — ошибка по error (так отвечал сервер до правки контракта
//   d347777, теперь неудача — ошибка ниже; ветка — защита), иное — справка по статусу.
// - «Отклонить» — окно с обязательным комментарием; «Отменить» — свои ожидающие.
// - Ошибки (platform.approval_*, прочие) — тост по коду; staff.* исполнителя и approval_stale —
//   «подтверждено, но не выполнено» (запрос уже failed). Решённый с ответом остаётся строкой с итогом
//   (useSettleDecision), счётчик и другая вкладка перечитываются; ошибка — перечитывается всё, кнопки
//   заняты до конца перечитывания.
// - Исход решения неизвестен (isUnknownOutcome: 5xx, обрыв, 408/499, 2xx без тела, 409
//   idempotency.replay_unavailable) — решение не повторяется: запрос перечитывается (useFindApproval:
//   подтвердить и отклонить — «Входящие», отменить — «Мои»), тост и строка — по его итогу.
// - На карманном устройстве (палец и экран уже compact, а не ширина окна — спека UI-фундамента §3.2)
//   решения по любому staff.*, включая незнакомое будущее, — пометка «только с компьютера» (ограничение
//   интерфейса — решает сервер); geo.* (правила и создание страны) решаются и с телефона (спека §9.4).
export function ApprovalsList({ box, me }: { box: ApprovalBox; me: Me }) {
  const t = useTranslations('approvals');
  const ta = useTranslations('actions');
  const api = useApi();
  const handheld = useIsHandheld();
  const list = useInfiniteQuery({
    queryKey: approvalsListKey(box),
    queryFn: ({ pageParam }) =>
      unwrap(
        api.GET('/v1/approvals', {
          params: {
            query:
              box === 'incoming'
                ? { box, status: 'pending', cursor: pageParam }
                : { box, cursor: pageParam },
          },
        }),
      ),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (p) => p.next_cursor ?? undefined,
  });
  // У решённого запроса уходит кнопка, на которой стоял фокус (или куда окно «Отклонить» вернуло бы
  // его): строка остаётся с итогом, а при ошибке перечитывание убирает и строку. После решения, когда
  // итог на месте или список перечитан, фокус с body — на список. Так же — при закрытии окна
  // «Отклонить» (ревью m5): открыватель могло убрать перечитывание, пока окно было открыто.
  const root = useRef<HTMLDivElement>(null);
  const refocus = useRef(false);
  const [decided, setDecided] = useState(0);
  const settle = useSettleDecision(box);
  const onDone = async (result?: Approval) => {
    // догрузка «Показать ещё», отменённая ради итога, — повторить (useSettleDecision)
    if (await settle(result)) void list.fetchNextPage();
    refocus.current = true;
    setDecided((n) => n + 1);
  };
  const [rejecting, setRejecting] = useState<Approval | null>(null);
  const closeReject = () => {
    refocus.current = true;
    setRejecting(null);
  };
  const { data, isFetching } = list;
  useEffect(() => {
    if (!refocus.current) return;
    const active = document.activeElement;
    if (!active || active === document.body) {
      root.current?.focus();
      refocus.current = false;
    } else if (!isFetching && !document.querySelector('[role="dialog"]')) refocus.current = false;
  }, [decided, data, isFetching, rejecting]);
  const decisions = useDecisions(onDone);

  const decision = (a: Approval) => {
    if (a.status !== 'pending') return null;
    if (box === 'mine')
      return (
        <Button
          variant="secondary"
          loading={decisions.pendingId === a.id}
          disabled={decisions.busy && decisions.pendingId !== a.id}
          onClick={() => decisions.cancel(a)}
        >
          {ta('cancel')}
        </Button>
      );
    if (handheld && isDesktopOnlyDecision(a.action)) return <DesktopOnlyNotice compact />;
    const other = decisions.busy && decisions.pendingId !== a.id;
    return (
      <div className={styles.actions}>
        <Button
          loading={decisions.pendingId === a.id}
          disabled={other}
          onClick={() => decisions.approve(a)}
        >
          {t('approve')}
        </Button>
        <Button variant="danger-outline" disabled={decisions.busy} onClick={() => setRejecting(a)}>
          {t('reject')}
        </Button>
      </div>
    );
  };

  const columns: Column<Approval>[] = [
    {
      id: 'request',
      header: t('table.columns.request'),
      cell: (a) => <RequestCell approval={a} />,
    },
    {
      id: 'subject',
      header: t('table.columns.subject'),
      cell: (a) => <Subject approval={a} me={me} />,
    },
    {
      id: 'state',
      header: t('table.columns.state'),
      width: 'lg',
      cell: (a) => <StateCell approval={a} />,
    },
    {
      id: 'decision',
      header: t('table.columns.decision'),
      width: 'md',
      align: 'end',
      cell: decision,
    },
  ];

  return (
    <div ref={root} tabIndex={-1} className={styles.list}>
      <DataTable
        label={t(`table.${box}`)}
        columns={columns}
        rowKey={(a) => a.id}
        {...infiniteTableProps(list)}
        empty={
          <EmptyState
            tone={box === 'incoming' ? 'accent' : 'neutral'}
            illustration="whistle"
            title={t(`empty.${box}_title`)}
            text={t(`empty.${box}_text`)}
          />
        }
      />
      <RejectDialog approval={rejecting} onClose={closeReject} onDone={onDone} />
    </div>
  );
}

// Подтвердить и отменить. Повторный клик, пока решение идёт, не уходит: нажатая кнопка — loading
// (клик гасится), остальные — disabled; pendingId ставится в обработчике клика, и React перерисует
// до следующего (дискретное событие), а снимается только после onDone — когда итог на месте или
// список перечитан (ревью I2). Второй запрос с новым ключом был бы вторым действием.
function useDecisions(onDone: (result?: Approval) => Promise<void>) {
  const t = useTranslations('approvals');
  const api = useApi();
  const toast = useToast();
  const errorText = useErrorText();
  const failureText = useApprovalFailureText();
  const statusOf = useApprovalStatus();
  const queryClient = useQueryClient();
  const [pendingId, setPendingId] = useState<string | null>(null);

  const onError = (e: ApiError) => toast.error(errorText(e));
  const onSettled = async (result: Approval | undefined) => {
    await onDone(result);
    setPendingId(null);
  };
  // Отказ исполнителя (staff.*) и устаревшая цель — запрос уже помечен failed (ревью M5).
  const onApproveError = (e: ApiError) =>
    e.code.startsWith('staff.') || e.code === 'platform.approval_stale'
      ? toast.error(t('failed_toast', { reason: failureText(e.code) }))
      : onError(e);
  // Итог подтверждения по запросу в итоговом состоянии (ответ 200 или перечитанный): executed — успех,
  // failed — ошибка по error, иное — справка.
  const announce = (r: Approval) => {
    if (r.status === 'executed') {
      toast.success(t('done.executed'));
      // учётки изменились: «Роли и доступ» (список, карточки) перечитаются
      void queryClient.invalidateQueries({ queryKey: ACCOUNTS_KEY });
      // правила или новая страна исполнены (geo.country_rules, geo.country_create): страны и «Справочники»
      // (страна выключена — карточки городов) перечитаются (G9, I-1)
      if (r.action.startsWith('geo.')) void queryClient.invalidateQueries({ queryKey: GEO_KEY });
      // слияние площадок исполнено (pitches.merge): очередь и карточки «Площадок» перечитаются
      if (r.action.startsWith('pitches.'))
        void queryClient.invalidateQueries({ queryKey: PITCHES_KEY });
    } else if (r.status === 'failed') {
      toast.error(t('failed_toast', { reason: failureText(r.error ?? '') }));
    } else toast.info(t('done.other', { status: statusOf(r.status).text }));
  };
  // Исход неизвестен (⚠️ ревью 10b п. 3, уборка №8 m4/m6 — isUnknownOutcome): повтор тем же ключом
  // снова дал бы replay_unavailable, новым — approval_closed: не повторять, а перечитать запрос.
  const findIncoming = useFindApproval('incoming');
  const findMine = useFindApproval('mine');
  const approveM = useAdminMutation(
    (a: Approval, key: string) =>
      unwrap(
        api.POST('/v1/approvals/{approvalId}/approve', {
          params: { path: { approvalId: a.id }, header: { 'Idempotency-Key': key } },
          body: {},
        }),
      ),
    {
      mutationKey: DECIDE_KEY,
      // 200 — запрос в итоговом состоянии: исполнение могло провалиться (failed) — итог по status
      onSuccess: announce,
      onError: (e) => {
        if (!isUnknownOutcome(e)) onApproveError(e);
      },
      // исход неизвестен — итог по перечитанному запросу; всё ещё ждёт (сбой до коммита) или не нашли —
      // ошибка (кнопки заняты, пока идёт перечитывание: pendingId снимается после onDone)
      onSettled: async (r, e, a) => {
        if (!e || !isUnknownOutcome(e)) return onSettled(r);
        const found = await findIncoming(a).catch(() => undefined);
        if (found && found.status !== 'pending') announce(found);
        else onError(e);
        return onSettled(found);
      },
    },
  );
  // Итог отмены по запросу в итоговом состоянии (ответ 200 или перечитанный).
  const announceCancel = (r: Approval) =>
    r.status === 'cancelled'
      ? toast.success(t('done.cancelled'))
      : toast.info(t('done.other', { status: statusOf(r.status).text }));
  const cancelM = useAdminMutation(
    (a: Approval, key: string) =>
      unwrap(
        api.POST('/v1/approvals/{approvalId}/cancel', {
          params: { path: { approvalId: a.id }, header: { 'Idempotency-Key': key } },
        }),
      ),
    {
      mutationKey: DECIDE_KEY,
      onSuccess: announceCancel,
      onError: (e) => {
        if (!isUnknownOutcome(e)) onError(e);
      },
      // исход неизвестен — как у «Подтвердить», но запрос ищется в «Моих»
      onSettled: async (r, e, a) => {
        if (!e || !isUnknownOutcome(e)) return onSettled(r);
        const found = await findMine(a).catch(() => undefined);
        if (found && found.status !== 'pending') announceCancel(found);
        else onError(e);
        return onSettled(found);
      },
    },
  );
  const start = (a: Approval, run: (a: Approval) => void) => {
    setPendingId(a.id);
    run(a);
  };
  return {
    pendingId,
    busy: pendingId !== null,
    approve: (a: Approval) => start(a, approveM.mutate),
    cancel: (a: Approval) => start(a, cancelM.mutate),
  };
}

// Запрос: действие, кто и когда (RelativeTime — точное по наведению и фокусу строки), id — CopyButton
// (поддержке и журналу; план UF2a.10).
function RequestCell({ approval: a }: { approval: Approval }) {
  const t = useTranslations('approvals');
  const actionLabel = useApprovalAction();
  return (
    <div className={styles.stack}>
      <span className={styles.idRow}>
        <span className={styles.action}>{actionLabel(a.action)}</span>
        <CopyButton value={a.id} label={t('copy_id')} />
      </span>
      <span className={styles.muted}>
        {t.rich('requested', {
          name: a.requested_by.label,
          time: () => <RelativeTime value={a.requested_at} />,
        })}
      </span>
    </div>
  );
}

// Срок (ожидающий) или итог: состояние, кто решил (система — у просрочки и гашения), комментарий,
// причина неудачи (failed, системная отмена).
function StateCell({ approval: a }: { approval: Approval }) {
  const t = useTranslations('approvals');
  const statusOf = useApprovalStatus();
  const failureText = useApprovalFailureText();
  const status = statusOf(a.status);
  const decidedAt = a.decided_at;
  const now = useNow('minute');
  return (
    <div className={styles.stack}>
      <span>
        <StatusChip tone={status.tone}>{status.text}</StatusChip>
      </span>
      {a.status === 'pending' ? (
        <span className={styles.muted}>
          {/* срок прошёл, а запрос ещё pending (сервер гасит просрочку не сразу) — «истёк …» (ревью m2) */}
          {t.rich(new Date(a.expires_at) <= now ? 'expired' : 'expires', {
            time: () => <RelativeTime value={a.expires_at} />,
          })}
        </span>
      ) : (
        decidedAt && (
          <span className={styles.muted}>
            {t.rich('decided', {
              name: a.decided_by?.label ?? t('system'),
              time: () => <RelativeTime value={decidedAt} />,
            })}
          </span>
        )
      )}
      {a.comment && <span>{t('comment', { text: a.comment })}</span>}
      {a.error && (
        <span className={styles.failure}>
          {t('failure_reason', { text: failureText(a.error) })}
        </span>
      )}
    </div>
  );
}

// «Кому и что» — из payload (summary.ts). Цель без имени в payload (смена роли, сброс, выключение
// владельца) — по target_id из карточки сотрудника (staff.accounts.read), иначе «сотрудник <id>».
function Subject({ approval: a, me }: { approval: Approval; me: Me }) {
  const t = useTranslations('approvals.summary');
  const tr = useTranslations('reasons');
  const tl = useTranslations('locale');
  const roleLabel = useRoleLabel();
  const countryText = useCountrySummary();
  const s = summarizePayload(a.payload, a.action);
  const reason = s.reason && (tr.has(s.reason) ? tr(s.reason) : s.reason);
  // Правила и создание страны (geo.*): цели-сотрудника нет — «Страна» вместо «Кому».
  // Сброс 2FA игрока (identity.mfa_reset, R28): цель — игрок, не сотрудник: «Игрок <id>», обращение, причина.
  if (s.mfaReset) return <MfaResetSubject summary={s.mfaReset} />;
  // Слияние площадок (pitches.merge, план pitches Task 12): дубль и основное — ссылками на карточки, причина, комментарий.
  if (a.action === 'pitches.merge') return <PitchMergeSubject approval={a} me={me} />;
  const country = countryText(s);
  if (country)
    return (
      <dl className={styles.facts} aria-label={t('label')}>
        <dt>{t('country')}</dt>
        <dd>{country}</dd>
      </dl>
    );
  return (
    <dl className={styles.facts} aria-label={t('label')}>
      <dt>{t('to')}</dt>
      <dd>
        {s.name || s.email ? (
          <span className={styles.stack}>
            {s.name && <span className={styles.name}>{s.name}</span>}
            {/* почта как хранится: IDN-домен — A-форма xn--…, не декодируется */}
            {s.email && <span className={styles.muted}>{s.email}</span>}
          </span>
        ) : a.target_id ? (
          <TargetName id={a.target_id} me={me} />
        ) : (
          t('none')
        )}
      </dd>
      {s.role && (
        <>
          <dt>{t('role')}</dt>
          <dd>
            {s.fromRole && s.fromRole !== s.role
              ? t('role_change', { from: roleLabel(s.fromRole), to: roleLabel(s.role) })
              : roleLabel(s.role)}
          </dd>
        </>
      )}
      <Cities from={s.fromCityIds} to={s.cityIds} me={me} />
      {s.locale && (
        <>
          <dt>{t('locale')}</dt>
          {/* язык новичка приглашения (IL2); незнакомое значение — как есть */}
          <dd>{s.locale === 'ru' || s.locale === 'en' ? tl(s.locale) : s.locale}</dd>
        </>
      )}
      {reason && (
        <>
          <dt>{t('reason')}</dt>
          <dd>{reason}</dd>
        </>
      )}
      {s.comment && (
        <>
          <dt>{t('comment')}</dt>
          <dd>{s.comment}</dd>
        </>
      )}
    </dl>
  );
}

function PitchMergeSubject({ approval: a, me }: { approval: Approval; me: Me }) {
  const t = useTranslations('approvals.summary');
  const tm = useTranslations('pitches.merge_reasons');
  const s = summarizePayload(a.payload, a.action);
  const reason = s.reason && (tm.has(s.reason) ? tm(s.reason) : s.reason);
  return (
    <dl className={styles.facts} aria-label={t('label')}>
      <dt>{t('pitches.source')}</dt>
      <dd>{s.pitchSourceId ? <PitchRef id={s.pitchSourceId} me={me} /> : t('none')}</dd>
      <dt>{t('pitches.target')}</dt>
      <dd>{s.pitchTargetId ? <PitchRef id={s.pitchTargetId} me={me} /> : t('none')}</dd>
      {reason && (
        <>
          <dt>{t('reason')}</dt>
          <dd>{reason}</dd>
        </>
      )}
      {s.comment && (
        <>
          <dt>{t('comment')}</dt>
          <dd>{s.comment}</dd>
        </>
      )}
    </dl>
  );
}

// Площадка запроса: при праве чтения «Площадок» — название из карточки ссылкой на неё (кнопка-ссылка, как во всей
// админке); без права, пока карточка грузится или её нет (404) — «Площадка <id>» текстом. Право — без города:
// модератора (scoped) с правом слияния нет, у владельца и админа — allow.
function PitchRef({ id, me }: { id: string; me: Me }) {
  const t = useTranslations('approvals.summary');
  const navigate = useNavigate();
  const readable = can(me, PITCH_READ);
  const card = usePitch(id, readable);
  if (!readable || !card.data) return <>{t('pitches.pitch', { id })}</>;
  return (
    <Button
      variant="link"
      onClick={() => void navigate({ to: paths.pitch, params: { pitchId: id } })}
    >
      {card.data.name}
    </Button>
  );
}

// «и ещё N полей» — отдельной строкой после списка: у неё нет своего термина (<dt>).
function MfaResetSubject({ summary: m }: { summary: MfaResetSummary }) {
  const t = useTranslations('approvals.summary');
  return (
    <>
      <dl className={styles.facts} aria-label={t('label')}>
        <dt>{t('identity.player')}</dt>
        <dd>{m.userId ?? t('none')}</dd>
        {m.ticket && (
          <>
            <dt>{t('identity.ticket')}</dt>
            <dd>{m.ticket}</dd>
          </>
        )}
        {m.reason && (
          <>
            <dt>{t('identity.reason')}</dt>
            <dd>{m.reason}</dd>
          </>
        )}
      </dl>
      {m.others.length > 0 && (
        <p className={styles.muted}>
          {t('identity.others', { count: m.others.length, keys: m.others.join(', ') })}
        </p>
      )}
    </>
  );
}

function TargetName({ id, me }: { id: string; me: Me }) {
  const t = useTranslations('approvals.summary');
  const api = useApi();
  const card = useQuery({
    queryKey: accountKey(id),
    queryFn: () =>
      unwrap(api.GET('/v1/staff/accounts/{staffId}', { params: { path: { staffId: id } } })),
    enabled: can(me, 'staff.accounts.read'),
  });
  if (!card.data) return <>{t('target', { id: id.slice(0, 8) })}</>;
  return (
    <span className={styles.stack}>
      <span className={styles.name}>{card.data.display_name}</span>
      <span className={styles.muted}>{card.data.email}</span>
    </span>
  );
}

// Города запроса (ревью I1): у смены роли — «было → стало», если наборы разные (снятие всех городов
// видно: «… → без городов»); иначе — сам набор. Пустой и без «было» — строки нет.
function Cities({ from, to, me }: { from?: string[]; to?: string[]; me: Me }) {
  const t = useTranslations('approvals.summary');
  const id = useId();
  const all = [...new Set([...(from ?? []), ...(to ?? [])])];
  const names = useCityNames(all, can(me, 'geo.cities.read'));
  if (all.length === 0) return null;
  const list = (ids: string[]) => {
    if (ids.length === 0) return t('no_cities');
    const labels = ids
      .map((c) => names.data?.items.find((x) => x.id === c))
      .filter((c) => c !== undefined)
      .map(cityLabel);
    return labels.length === ids.length
      ? labels.join('; ')
      : t('cities_count', { count: ids.length });
  };
  const same = (a: string[], b: string[]) => a.length === b.length && a.every((c) => b.includes(c));
  const text =
    from && to && !same(from, to)
      ? t('role_change', { from: list(from), to: list(to) })
      : list(to ?? from ?? []);
  return (
    <>
      <dt id={id}>{t('cities')}</dt>
      <dd aria-labelledby={id}>{text}</dd>
    </>
  );
}
