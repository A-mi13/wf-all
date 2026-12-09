import { useIsMutating } from '@tanstack/react-query';
import { useState } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { useCan } from '../../app/session';
import { Button, useErrorText, useToast } from '../../ui';
import { CloseDialog } from './CloseDialog';
import { mergeCandidate, shownPhotoUrl } from './decisions';
import { EditDialog } from './EditDialog';
import { DECIDE_KEY, usePublishPitch, useStaleDecision } from './mutations';
import { MODERATE_PERMISSION } from './queries';
import { RejectDialog } from './RejectDialog';
import styles from './pitches.module.css';

type Pitch = components['schemas']['AdminPitch'];
// Окно и карточка в момент открытия: версия и «было» — то, что модератор видел, даже если карточка перечиталась.
type Dialog = { kind: 'reject' | 'close' | 'edit'; pitch: Pitch } | null;

// Подвал карточки — «Решение по площадке» (спека pitches §7.3, §3.8, §3.10; макет 07). При pitches.pitches.moderate в
// городе поля: у поля на проверке — «Принять и опубликовать» (version и photo_ids — ровно фото, картинку которых
// показала эта карточка, shownPhotoUrl: фото в обработке и прикреплённое после отрисовки останутся непросмотренными
// и придут элементом «Новые фото») и
// «Отклонить» (окно причины) с подписью о решении для автора; у опубликованного — «Изменить» и «Закрыть поле». Слияние
// — по can_merge сервера: «Объединить с существующей» (поле на проверке или опубликованное); без can_merge у
// опубликованного с флагом «дубль рядом» — подсказка «Объединяет админ» (П5: модератор сообщает вне продукта).
// Ответы решений: устаревшее (version_conflict и др.) — тост и перечитанная карточка; прочее (self_action, сеть) — тост
// по коду, повтор с теми же значениями после неизвестного исхода — тем же ключом.
export function DecisionBar({ pitch, onMerge }: { pitch: Pitch; onMerge: () => void }) {
  const t = useTranslations('pitches');
  const toast = useToast();
  const stale = useStaleDecision();
  const errorText = useErrorText();
  const busy = useIsMutating({ mutationKey: DECIDE_KEY }) > 0;
  const publish = usePublishPitch(pitch.id);
  const [dialog, setDialog] = useState<Dialog>(null);
  const canModerate = useCan(MODERATE_PERMISSION, pitch.city_id);
  const pending = pitch.status === 'pending';
  const published = pitch.status === 'published';
  const canMerge = pitch.can_merge && (pending || published);
  const candidate = mergeCandidate(pitch);
  const mergeHint =
    !pitch.can_merge && published && pitch.flags.some((f) => f === 'duplicate_nearby');
  const decides = canModerate && (pending || published);
  if (!decides && !canMerge && !mergeHint) return null;

  const onPublish = () =>
    publish.mutate(
      {
        version: pitch.version,
        // фото, картинку которых карточка показала (в обработке — нет; без хранилища блока фото нет — ничего)
        photo_ids: pitch.photos_available
          ? pitch.photos.filter((p) => shownPhotoUrl(p) !== undefined).map((p) => p.id)
          : [],
      },
      {
        onSuccess: () => toast.success(t('toasts.published')),
        onError: (e) => {
          if (!stale(e)) toast.error(errorText(e));
        },
      },
    );
  const close = () => setDialog(null);

  return (
    <section className={styles.bar} aria-label={t('decision.label')}>
      {decides && pending && (
        <>
          <Button
            block
            loading={publish.isPending}
            disabled={busy && !publish.isPending}
            onClick={onPublish}
          >
            {t('decision.publish')}
          </Button>
          <Button
            block
            variant="danger-outline"
            disabled={busy}
            onClick={() => setDialog({ kind: 'reject', pitch })}
          >
            {t('decision.reject')}
          </Button>
        </>
      )}
      {decides && published && (
        <>
          <Button
            block
            variant="secondary"
            disabled={busy}
            onClick={() => setDialog({ kind: 'edit', pitch })}
          >
            {t('decision.edit')}
          </Button>
          <Button
            block
            variant="danger-outline"
            disabled={busy}
            onClick={() => setDialog({ kind: 'close', pitch })}
          >
            {t('decision.close')}
          </Button>
        </>
      )}
      {canMerge && (
        <Button block variant="secondary" disabled={busy} onClick={onMerge}>
          {t('decision.merge')}
        </Button>
      )}
      {mergeHint && (
        <p className={styles.barHint}>
          {candidate
            ? t('decision.merge_hint', { name: candidate.name })
            : t('decision.merge_hint_plain')}
        </p>
      )}
      {decides && pending && <p className={styles.barNote}>{t('decision.note')}</p>}
      <RejectDialog
        pitch={dialog?.pitch ?? pitch}
        open={dialog?.kind === 'reject'}
        onClose={close}
      />
      <CloseDialog pitch={dialog?.pitch ?? pitch} open={dialog?.kind === 'close'} onClose={close} />
      <EditDialog pitch={dialog?.pitch ?? pitch} open={dialog?.kind === 'edit'} onClose={close} />
    </section>
  );
}
