import { useId } from 'react';
import { useForm } from 'react-hook-form';
import { useTranslations } from 'use-intl';
import { Button, Form, Modal, SelectField, useToast } from '../../ui';
import { CLAIM_REJECT_REASONS, useTeamLabels } from './labels';
import { useRejectClaim, useStaleDecision } from './mutations';

type Values = { reason: string };

// «Отклонить» запрос капитанства (спека teams §3.12; план teams 2, Task 10, R17): причина из
// TeamCaptaincyClaimRejectReason, обязательна. 200 — тост, окно закрыто, блок и карточка перечитаны; запрос уже
// закрыт, команды нет, неизвестный исход — тост и закрытое окно (useStaleDecision); self_action и прочее — текст в
// окне, выбранное цело. Закрытое окно не рендерится — при новом открытии форма чистая.
export function ClaimRejectDialog(props: { claimId: string; open: boolean; onClose: () => void }) {
  if (!props.open) return null;
  return <RejectModal {...props} />;
}

function RejectModal({ claimId, onClose }: { claimId: string; onClose: () => void }) {
  const t = useTranslations('teams');
  const labels = useTeamLabels();
  const toast = useToast();
  const stale = useStaleDecision();
  const formId = useId();
  const reject = useRejectClaim(claimId);
  const form = useForm<Values>({ defaultValues: { reason: '' } });
  const submit = async (v: Values) => {
    const reason = CLAIM_REJECT_REASONS.find((r) => r === v.reason);
    if (!reason) return;
    await reject.mutateAsync({ reason_code: reason });
    toast.success(t('claims.toasts.rejected'));
    onClose();
  };
  return (
    <Modal
      open
      onClose={onClose}
      title={t('claims.reject.title')}
      description={t('claims.reject.text')}
      tone="danger"
      dismissible={!reject.isPending}
      dirty={form.formState.isDirty && !reject.isPending}
      footer={
        <Button type="submit" form={formId} variant="danger" loading={reject.isPending}>
          {t('claims.reject.submit')}
        </Button>
      }
    >
      <Form id={formId} form={form} onSubmit={submit} onError={(e) => stale(e, onClose)}>
        <SelectField
          name="reason"
          label={t('reason.label')}
          placeholder={t('reason.choose')}
          options={CLAIM_REJECT_REASONS.map((r) => ({
            value: r,
            label: labels.claimRejectReason(r),
          }))}
          rules={{ required: true }}
        />
      </Form>
    </Modal>
  );
}
