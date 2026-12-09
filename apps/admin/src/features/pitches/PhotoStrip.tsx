import { useIsMutating } from '@tanstack/react-query';
import { useId, useState } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { useCan } from '../../app/session';
import { Button, RelativeTime, StatusChip, useErrorText, useToast } from '../../ui';
import { shownPhotoUrl } from './decisions';
import { usePitchLabels } from './labels';
import { DECIDE_KEY, useReviewPhotos, useStaleDecision } from './mutations';
import { MODERATE_PERMISSION } from './queries';
import { ReportsPanel } from './ReportsPanel';
import { TakeDownDialog } from './TakeDownDialog';
import styles from './pitches.module.css';

type Pitch = components['schemas']['AdminPitch'];
type Photo = components['schemas']['AdminPitchPhoto'];

// Фото поля в карточке (спека pitches §3.5, §3.5.1–§3.5.2, §7.3): миниатюра, кто добавил и когда, «Не просмотрено»
// (reviewed_at — null). Решения — при pitches.pitches.moderate в городе поля: «Снять» у каждого фото (окно причины) и,
// у опубликованного и закрытого, «Оставить все» — reviewPitchPhotos с id показанных (картинка на экране,
// shownPhotoUrl; в обработке — нет, и без таких кнопки нет) непросмотренных фото (у поля на
// проверке их отметит публикация: она несёт id фото карточки). Открытые жалобы — ReportsPanel. Без хранилища блока
// нет вовсе (решает экран по photos_available).
export function PhotoStrip({ pitch }: { pitch: Pitch }) {
  const t = useTranslations('pitches');
  const id = useId();
  const toast = useToast();
  const stale = useStaleDecision();
  const errorText = useErrorText();
  const busy = useIsMutating({ mutationKey: DECIDE_KEY }) > 0;
  const review = useReviewPhotos(pitch.id);
  const [takingDown, setTakingDown] = useState<string | null>(null);
  const live =
    pitch.status === 'pending' || pitch.status === 'published' || pitch.status === 'closed';
  const canModerate = useCan(MODERATE_PERMISSION, pitch.city_id) && live;
  // непросмотренные, чью картинку модератор видит; в обработке — не отмечаем (shownPhotoUrl)
  const unreviewed = pitch.photos
    .filter((p) => p.reviewed_at === null && shownPhotoUrl(p) !== undefined)
    .map((p) => p.id);
  const keepAll = () =>
    review.mutate(
      { photo_ids: unreviewed },
      {
        onSuccess: () => toast.success(t('toasts.photos_reviewed')),
        onError: (e) => {
          if (!stale(e)) toast.error(errorText(e));
        },
      },
    );
  return (
    <section className={styles.card} aria-labelledby={`${id}-title`}>
      <div className={styles.blockHead}>
        <h2 id={`${id}-title`} className={styles.blockTitle}>
          {t('card.photos')}
        </h2>
        {canModerate && pitch.status !== 'pending' && unreviewed.length > 0 && (
          <Button
            variant="secondary"
            loading={review.isPending}
            disabled={busy && !review.isPending}
            onClick={keepAll}
          >
            {t('photos.keep_all')}
          </Button>
        )}
      </div>
      {pitch.photos.length === 0 ? (
        <p className={styles.text}>{t('card.photos_empty')}</p>
      ) : (
        <ul className={styles.photos}>
          {pitch.photos.map((p) => (
            <PhotoItem
              key={p.id}
              pitch={pitch}
              photo={p}
              canModerate={canModerate}
              busy={busy}
              onTakeDown={() => setTakingDown(p.id)}
            />
          ))}
        </ul>
      )}
      <TakeDownDialog pitchId={pitch.id} photoId={takingDown} onClose={() => setTakingDown(null)} />
    </section>
  );
}

function PhotoItem({
  pitch,
  photo,
  canModerate,
  busy,
  onTakeDown,
}: {
  pitch: Pitch;
  photo: Photo;
  canModerate: boolean;
  busy: boolean;
  onTakeDown: () => void;
}) {
  const t = useTranslations('pitches');
  const labels = usePitchLabels();
  const by = labels.author(photo.added_by);
  const url = shownPhotoUrl(photo);
  return (
    <li className={styles.photo}>
      {url ? (
        <img className={styles.thumb} src={url} alt={t('card.photo_alt', { author: by })} />
      ) : (
        <span className={styles.thumbEmpty}>{t('card.photo_processing')}</span>
      )}
      <span className={styles.photoMeta}>
        <span>{by}</span>
        <span className={styles.muted}>
          <RelativeTime value={photo.created_at} />
        </span>
        {photo.reviewed_at === null && (
          <StatusChip tone="warning">{t('card.not_reviewed')}</StatusChip>
        )}
      </span>
      {canModerate && (
        <span>
          <Button
            variant="danger-outline"
            aria-label={t('photos.take_down_label', { author: by })}
            disabled={busy}
            onClick={onTakeDown}
          >
            {t('photos.take_down')}
          </Button>
        </span>
      )}
      <ReportsPanel pitch={pitch} photo={photo} author={by} canModerate={canModerate} />
    </li>
  );
}
