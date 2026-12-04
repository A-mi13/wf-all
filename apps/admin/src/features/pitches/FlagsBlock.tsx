import { useId } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { usePitchLabels } from './labels';
import styles from './pitches.module.css';

type Pitch = components['schemas']['AdminPitch'];

// «Что нашёл алгоритм» / «Замечаний нет» (спека pitches §7.3, §7.4; макет 07): флаги считает сервер при чтении. У
// дубля — имя и расстояние ближайшего поля на проверке или опубликованного (similar — ближние первыми); «Адрес не
// найден» макета без геокодера не вычислить — модератор сверяет адрес и точку по карте.
export function FlagsBlock({ pitch }: { pitch: Pitch }) {
  const t = useTranslations('pitches.card');
  const labels = usePitchLabels();
  const id = useId();
  const clean = pitch.flags.length === 0;
  const nearest = pitch.similar.find((s) => s.status === 'pending' || s.status === 'published');

  const text = (flag: string) => {
    switch (flag) {
      case 'duplicate_nearby':
        return nearest
          ? t('flag_duplicate', { name: nearest.name, distance: nearest.distance_m })
          : labels.flag(flag);
      case 'no_photo':
        return t('flag_no_photo');
      case 'far_from_center':
        return t('flag_far');
      default:
        return labels.flag(flag);
    }
  };

  return (
    <section
      className={clean ? styles.flagsClean : styles.flagsFound}
      aria-labelledby={`${id}-title`}
    >
      <h2 id={`${id}-title`} className={styles.blockTitle}>
        {clean ? t('flags_clean') : t('flags_found')}
      </h2>
      {clean ? (
        <p className={styles.text}>{t('flags_clean_text')}</p>
      ) : (
        <ul className={styles.list}>
          {pitch.flags.map((f) => (
            <li key={f}>{text(f)}</li>
          ))}
        </ul>
      )}
    </section>
  );
}
