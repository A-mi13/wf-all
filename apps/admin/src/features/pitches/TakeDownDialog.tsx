import { useTranslations } from 'use-intl';
import { useToast } from '../../ui';
import { TAKE_DOWN_CODES, useDecisionLabels } from './labels';
import { useStaleDecision, useTakeDownPhoto } from './mutations';
import { ReasonDialog, type ReasonValues } from './RejectDialog';
import styles from './pitches.module.css';

// «Снять фото» (спека pitches §3.5, §7.3): код причины без комментария; у «людей» — подсказка срока реакции
// (регламент: по обращению — в течение суток). Фото исчезает у всех, открытые жалобы на него закрываются вместе с ним.
// photoId — открытое окно; null — закрыто.
export function TakeDownDialog({
  pitchId,
  photoId,
  onClose,
}: {
  pitchId: string;
  photoId: string | null;
  onClose: () => void;
}) {
  const t = useTranslations('pitches');
  const labels = useDecisionLabels();
  const toast = useToast();
  const stale = useStaleDecision();
  const takeDown = useTakeDownPhoto(pitchId);
  const submit = async (v: ReasonValues) => {
    const code = TAKE_DOWN_CODES.find((c) => c === v.code);
    if (!code || photoId === null) return;
    await takeDown.mutateAsync({ photoId, reason_code: code });
    toast.success(t('toasts.photo_taken_down'));
    onClose();
  };
  return (
    <ReasonDialog
      open={photoId !== null}
      onClose={onClose}
      title={t('take_down.title')}
      description={t('take_down.text')}
      submitLabel={t('take_down.submit')}
      codes={TAKE_DOWN_CODES.map((c) => ({ value: c, label: labels.takeDown(c) }))}
      comment={false}
      hint={(code) =>
        code === 'people' ? <p className={styles.hint}>{t('people_hint')}</p> : null
      }
      pending={takeDown.isPending}
      onSubmit={submit}
      onError={(e) => stale(e, onClose)}
    />
  );
}
