import { useNavigate } from '@tanstack/react-router';
import { useId } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { paths } from '../../app/paths';
import { Button, StatusChip } from '../../ui';
import { useStatusView } from './labels';
import styles from './pitches.module.css';

type Similar = components['schemas']['AdminPitchSimilar'];

// «Похожие рядом» (спека pitches §3.10 п. 1, §7.3): другие поля на проверке и опубликованные в 150 м — название
// (переход в их карточку), статус, расстояние; ближние первыми, как отдал сервер. onMerge (can_merge, Task 12) — у
// опубликованных «Объединить с этой» (основным может быть только опубликованное, §3.10 п. 2).
export function SimilarList({
  items,
  onMerge,
}: {
  items: Similar[];
  onMerge?: (id: string) => void;
}) {
  const t = useTranslations('pitches.card');
  const tm = useTranslations('pitches.merge');
  const status = useStatusView();
  const navigate = useNavigate();
  const id = useId();
  return (
    <section className={styles.card} aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`} className={styles.blockTitle}>
        {t('similar')}
      </h2>
      {items.length === 0 ? (
        <p className={styles.text}>{t('similar_empty')}</p>
      ) : (
        <ul className={styles.rows}>
          {items.map((s) => {
            const v = status(s.status);
            return (
              <li key={s.id} className={styles.row}>
                <Button
                  variant="link"
                  onClick={() => void navigate({ to: paths.pitch, params: { pitchId: s.id } })}
                >
                  {s.name}
                </Button>
                <StatusChip tone={v.tone}>{v.text}</StatusChip>
                <span className={styles.muted}>{t('distance', { distance: s.distance_m })}</span>
                {onMerge && s.status === 'published' && (
                  <Button
                    variant="secondary"
                    aria-label={tm('with_this_label', { name: s.name })}
                    onClick={() => onMerge(s.id)}
                  >
                    {tm('with_this')}
                  </Button>
                )}
              </li>
            );
          })}
        </ul>
      )}
    </section>
  );
}
