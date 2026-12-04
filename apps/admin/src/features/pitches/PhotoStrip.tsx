import { useId } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { RelativeTime, Skeleton, StatusChip } from '../../ui';
import { usePitchLabels } from './labels';
import { usePhotoReports } from './queries';
import styles from './pitches.module.css';

type Pitch = components['schemas']['AdminPitch'];
type Photo = components['schemas']['AdminPitchPhoto'];

// Фото поля в карточке (спека pitches §3.5, §7.3): миниатюра, кто добавил и когда, «Не просмотрено» (reviewed_at —
// null, §3.5.1). Открытые жалобы с комментариями — только при pitches.photo_reports.read в городе поля (Р36): без
// права запроса нет, фото — без жалоб. Без хранилища блока нет вовсе (решает экран по photos_available). Снять фото —
// Task 12.
export function PhotoStrip({ pitch }: { pitch: Pitch }) {
  const t = useTranslations('pitches.card');
  const id = useId();
  return (
    <section className={styles.card} aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`} className={styles.blockTitle}>
        {t('photos')}
      </h2>
      {pitch.photos.length === 0 ? (
        <p className={styles.text}>{t('photos_empty')}</p>
      ) : (
        <ul className={styles.photos}>
          {pitch.photos.map((p) => (
            <PhotoItem key={p.id} pitch={pitch} photo={p} />
          ))}
        </ul>
      )}
    </section>
  );
}

function PhotoItem({ pitch, photo }: { pitch: Pitch; photo: Photo }) {
  const t = useTranslations('pitches.card');
  const labels = usePitchLabels();
  const by = labels.author(photo.added_by);
  const variants = photo.image.variants;
  const url = variants.thumb?.url ?? variants.full?.url;
  return (
    <li className={styles.photo}>
      {url ? (
        <img className={styles.thumb} src={url} alt={t('photo_alt', { author: by })} />
      ) : (
        <span className={styles.thumbEmpty}>{t('photo_processing')}</span>
      )}
      <span className={styles.photoMeta}>
        <span>{by}</span>
        <span className={styles.muted}>
          <RelativeTime value={photo.created_at} />
        </span>
        {photo.reviewed_at === null && <StatusChip tone="warning">{t('not_reviewed')}</StatusChip>}
      </span>
      <PhotoReports pitch={pitch} photoId={photo.id} />
    </li>
  );
}

function PhotoReports({ pitch, photoId }: { pitch: Pitch; photoId: string }) {
  const t = useTranslations('pitches');
  const labels = usePitchLabels();
  const reports = usePhotoReports(pitch.id, photoId, pitch.city_id);
  // без права запрос выключен — блока нет; ошибка чтения жалоб не прячет фото: строка вместо списка
  if (reports.fetchStatus === 'idle' && reports.data === undefined && !reports.isError) return null;
  if (reports.isError) return <span className={styles.muted}>{t('card.reports_error')}</span>;
  if (reports.data === undefined) return <Skeleton.Text lines={1} />;
  const items = reports.data.items;
  if (items.length === 0) return null;
  return (
    <div className={styles.reports}>
      <span className={styles.reportsTitle}>{t('table.reports', { count: items.length })}</span>
      <ul className={styles.list}>
        {items.map((r, i) => (
          <li key={`${i}-${r.created_at}`} className={styles.report}>
            <span className={styles.reportHead}>
              <span>{labels.reason(r.reason_code)}</span>
              <span className={styles.muted}>
                <RelativeTime value={r.created_at} />
              </span>
            </span>
            {r.comment && <span className={styles.pre}>{r.comment}</span>}
          </li>
        ))}
      </ul>
      {items.some((r) => r.reason_code === 'people') && (
        <span className={styles.hint}>{t('people_hint')}</span>
      )}
    </div>
  );
}
