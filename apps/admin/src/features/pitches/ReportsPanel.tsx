import { useIsMutating } from '@tanstack/react-query';
import { useId } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { Button, RelativeTime, Skeleton, useErrorText, useToast } from '../../ui';
import { newestReport } from './decisions';
import { usePitchLabels } from './labels';
import { DECIDE_KEY, useDismissReports, useStaleDecision } from './mutations';
import { usePhotoReports } from './queries';
import styles from './pitches.module.css';

type Pitch = components['schemas']['AdminPitch'];
type Photo = components['schemas']['AdminPitchPhoto'];

// Открытые жалобы на фото (спека pitches §3.5.2, §7.3): причина, комментарий, когда — только при
// pitches.photo_reports.read в городе поля (Р36: без права запроса нет, блока нет). «Оставить» (moderate) — закрыть
// показанные жалобы: reported_until — самая новая из них; поданные позже остаются открытыми. «Снять» — у фото
// (PhotoStrip). Ошибка чтения жалоб — строка под фото, фото остаются.
export function ReportsPanel({
  pitch,
  photo,
  author,
  canModerate,
}: {
  pitch: Pitch;
  photo: Photo;
  author: string;
  canModerate: boolean;
}) {
  const t = useTranslations('pitches');
  const labels = usePitchLabels();
  const id = useId();
  const toast = useToast();
  const stale = useStaleDecision();
  const errorText = useErrorText();
  const busy = useIsMutating({ mutationKey: DECIDE_KEY }) > 0;
  const dismiss = useDismissReports(pitch.id);
  const reports = usePhotoReports(pitch.id, photo.id, pitch.city_id);
  // без права запрос выключен — блока нет
  if (reports.fetchStatus === 'idle' && reports.data === undefined && !reports.isError) return null;
  if (reports.isError) return <span className={styles.muted}>{t('card.reports_error')}</span>;
  if (reports.data === undefined) return <Skeleton.Text lines={1} />;
  const items = reports.data.items;
  if (items.length === 0) return null;
  const until = newestReport(items);
  const keep = () => {
    if (until === undefined) return;
    dismiss.mutate(
      { photoId: photo.id, reported_until: until },
      {
        onSuccess: () => toast.success(t('toasts.reports_dismissed')),
        onError: (e) => {
          if (!stale(e)) toast.error(errorText(e));
        },
      },
    );
  };
  return (
    <section
      className={styles.reports}
      aria-label={t('reports.label', { author })}
      aria-describedby={`${id}-count`}
    >
      <span id={`${id}-count`} className={styles.reportsTitle}>
        {t('table.reports', { count: items.length })}
      </span>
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
      {canModerate && until !== undefined && (
        <span>
          <Button
            variant="secondary"
            aria-label={t('reports.keep_label')}
            loading={dismiss.isPending}
            disabled={busy && !dismiss.isPending}
            onClick={keep}
          >
            {t('reports.keep')}
          </Button>
        </span>
      )}
    </section>
  );
}
