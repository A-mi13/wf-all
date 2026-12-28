import { useIsMutating } from '@tanstack/react-query';
import { type RefObject, useEffect, useId, useRef, useState } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { can, type Me } from '../../app/permissions';
import { Button, ErrorState, Form, Modal, RelativeTime, useToast } from '../../ui';
import { ClaimRejectDialog } from './ClaimRejectDialog';
import { useTeamLabels } from './labels';
import { DECIDE_KEY, useApproveClaim, useStaleDecision } from './mutations';
import { DECIDE_PERMISSION, useTeamClaim } from './queries';
import styles from './teams.module.css';

type Team = components['schemas']['AdminTeam'];
type Claim = components['schemas']['AdminCaptaincyClaim'];
// Окно и запрос в момент открытия: блок может перечитаться (запрос решил другой), окно — нет.
type Dialog = { kind: 'approve' | 'reject'; claim: Claim } | null;

// Блок «Запрос капитанства» в карточке команды (спека teams §3.12, §7.3; план teams 2, Task 10, R17): открытый запрос
// команды (listCaptaincyClaims?team_id&status=pending; открытый один) — заявитель с ролью, основание, причина, когда
// подан. «Одобрить» (окно с последствием: передача заявителю, капитан — после его подтверждения) и «Отклонить» (окно с
// причиной) — только при teams.captaincy.decide в городе команды (решает сервер); пока идёт любое решение «Команд»,
// кнопки недоступны. Запроса нет — блока нет; ошибка чтения — «Повторить». Блок исчез после решения, а фокус упал на
// body (кнопки ушли вместе с ним) — фокус на заголовок карточки (focusTarget), если поверх нет окна.
export function ClaimBlock({
  team,
  me,
  focusTarget,
}: {
  team: Team;
  me: Me;
  focusTarget: RefObject<HTMLElement | null>;
}) {
  const t = useTranslations('teams.claims');
  const labels = useTeamLabels();
  const id = useId();
  const query = useTeamClaim(team.id);
  const busy = useIsMutating({ mutationKey: DECIDE_KEY }) > 0;
  const [dialog, setDialog] = useState<Dialog>(null);
  const claim = query.data ?? null;

  // Блок обычно пропадает при ещё открытом окне: мутация ждёт перечитывания до onClose (ревью Task 10, I1). Поэтому
  // «блок пропал» помнится до закрытия окна (dialog — в зависимостях), а перенос фокуса — после него: уборка окна
  // своему уже снятому открывателю фокус не вернёт, он на body. Блок вернулся (новый запрос) — пометка снимается.
  const had = useRef(false);
  const gone = useRef(false);
  useEffect(() => {
    if (claim) {
      had.current = true;
      gone.current = false;
      return;
    }
    if (had.current) {
      had.current = false;
      gone.current = true;
    }
    if (!gone.current || dialog) return;
    gone.current = false;
    const active = document.activeElement;
    if (active && active !== document.body) return;
    if (document.querySelector('[role="dialog"]')) return;
    focusTarget.current?.focus();
  }, [claim, dialog, focusTarget]);

  const canDecide = can(me, DECIDE_PERMISSION, team.city.id);
  const close = () => setDialog(null);

  let body = null;
  if (claim) {
    body = (
      <>
        <dl className={styles.facts}>
          <dt>{t('block.claimant')}</dt>
          <dd>
            <span className={styles.claimant}>
              <span className={styles.name}>{claim.claimant.nickname}</span>
              <span className={styles.muted}>{labels.role(claim.claimant.role)}</span>
            </span>
          </dd>
          <dt>{t('block.basis')}</dt>
          <dd>{labels.claimBasis(claim.basis)}</dd>
          <dt>{t('block.reason')}</dt>
          <dd>{labels.claimReason(claim.reason_code)}</dd>
          <dt>{t('block.created')}</dt>
          <dd>
            <RelativeTime value={claim.created_at} />
          </dd>
        </dl>
        {canDecide && (
          <div className={styles.claimActions}>
            <Button
              variant="danger-outline"
              disabled={busy}
              onClick={() => setDialog({ kind: 'reject', claim })}
            >
              {t('block.reject')}
            </Button>
            <Button disabled={busy} onClick={() => setDialog({ kind: 'approve', claim })}>
              {t('block.approve')}
            </Button>
          </div>
        )}
      </>
    );
  } else if (query.isError) {
    body = (
      <ErrorState
        error={query.error}
        onRetry={() => void query.refetch()}
        retrying={query.isFetching}
      />
    );
  }

  return (
    <>
      {body && (
        <section className={styles.card} aria-labelledby={`${id}-title`}>
          <h2 id={`${id}-title`} className={styles.blockTitle}>
            {t('block.title')}
          </h2>
          {body}
        </section>
      )}
      {dialog && (
        <ApproveDialog claimId={dialog.claim.id} open={dialog.kind === 'approve'} onClose={close} />
      )}
      {dialog && (
        <ClaimRejectDialog
          claimId={dialog.claim.id}
          open={dialog.kind === 'reject'}
          onClose={close}
        />
      )}
    </>
  );
}

// «Одобрить» запрос: подтверждение с последствием. 200 — тост, окно закрыто, блок и карточка перечитаны; запрос уже
// закрыт, команды нет, неизвестный исход — тост и закрытое окно (useStaleDecision); 409 transfer_exists и self_action
// — текст в окне.
function ApproveDialog(props: { claimId: string; open: boolean; onClose: () => void }) {
  if (!props.open) return null;
  return <ApproveModal {...props} />;
}

function ApproveModal({ claimId, onClose }: { claimId: string; onClose: () => void }) {
  const t = useTranslations('teams.claims');
  const toast = useToast();
  const stale = useStaleDecision();
  const formId = useId();
  const approve = useApproveClaim(claimId);
  const form = useForm();
  const submit = async () => {
    await approve.mutateAsync();
    toast.success(t('toasts.approved'));
    onClose();
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t('approve.title')}
      description={t('approve.text')}
      dismissible={!approve.isPending}
      footer={
        <Button type="submit" form={formId} loading={approve.isPending}>
          {t('approve.submit')}
        </Button>
      }
    >
      <Form id={formId} form={form} onSubmit={submit} onError={(e) => stale(e, onClose)}>
        <p className={styles.text}>{t('approve.note')}</p>
      </Form>
    </Modal>
  );
}
