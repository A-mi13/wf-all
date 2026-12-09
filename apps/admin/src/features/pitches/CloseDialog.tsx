import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { useToast } from '../../ui';
import { CLOSE_CODES, useDecisionLabels } from './labels';
import { useClosePitch, useStaleDecision } from './mutations';
import { ReasonDialog, type ReasonValues } from './RejectDialog';

type Pitch = components['schemas']['AdminPitch'];

// «Закрыть поле» опубликованного (спека pitches §3.8): причина (no_longer_exists, not_accessible, other + комментарий)
// и комментарий в журнал; закрытие конечное — текст окна говорит, что вернуть нельзя (Р28).
export function CloseDialog({
  pitch,
  open,
  onClose,
}: {
  pitch: Pitch;
  open: boolean;
  onClose: () => void;
}) {
  const t = useTranslations('pitches');
  const labels = useDecisionLabels();
  const toast = useToast();
  const stale = useStaleDecision();
  const close = useClosePitch(pitch.id);
  const submit = async (v: ReasonValues) => {
    const code = CLOSE_CODES.find((c) => c === v.code);
    if (!code) return;
    await close.mutateAsync({ version: pitch.version, reason_code: code, comment: v.comment });
    toast.success(t('toasts.closed'));
    onClose();
  };
  return (
    <ReasonDialog
      open={open}
      onClose={onClose}
      title={t('close.title')}
      description={t('close.text')}
      submitLabel={t('close.submit')}
      codes={CLOSE_CODES.map((c) => ({ value: c, label: labels.close(c) }))}
      comment={t('close.comment')}
      pending={close.isPending}
      onSubmit={submit}
      onError={(e) => stale(e, onClose)}
    />
  );
}
