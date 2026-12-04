import { useParams } from '@tanstack/react-router';
import { type ReactNode, useId } from 'react';
import { useTranslations } from 'use-intl';
import { isApiError } from '../../api/client';
import type { components } from '../../api/gen/admin';
import { useDateTime, useMoney } from '../../i18n/format';
import { CopyButton, DataState, Icon, PageHeader, Skeleton, StatusChip } from '../../ui';
import { CURRENCIES } from '../geo/currencies';
import { FlagsBlock } from './FlagsBlock';
import { usePitchLabels, useStatusView } from './labels';
import { mapLink } from './mapLink';
import { PhotoStrip } from './PhotoStrip';
import { usePitch } from './queries';
import { SimilarList } from './SimilarList';
import styles from './pitches.module.css';

type Pitch = components['schemas']['AdminPitch'];

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// Карточка поля (спека pitches §7.3, §7.4; план pitches Task 11; вложенный адрес «Площадок» — право раздела проверяет
// каркас, решает сервер) — только чтение: поля, «Что нашёл алгоритм» / «Замечаний нет», фото (без хранилища — нет
// блока), «Похожие рядом», координаты и «Открыть на карте» (Яндекс.Карты в новой вкладке, Р32). Персональных данных в
// карточке нет (ник — не контакт), причина чтения не нужна. 404 (нет поля, чужой город модератора) и id не uuid —
// «не найдена или вне ваших городов». Решения (публикация, отказ, правка, слияние, фото) — Task 12.
export function PitchPage() {
  const params = useParams({ strict: false });
  const id = typeof params.pitchId === 'string' ? params.pitchId : '';
  if (!UUID.test(id)) return <NotFound />;
  return <PitchData key={id} id={id} />;
}

function NotFound() {
  const t = useTranslations('pitches.card');
  return (
    <div className={styles.page}>
      <PageHeader title={t('not_found_title')} subtitle={t('not_found_text')} />
    </div>
  );
}

function PitchData({ id }: { id: string }) {
  const pitch = usePitch(id);
  if (isApiError(pitch.error, 'pitches.not_found') && pitch.data === undefined) return <NotFound />;
  return (
    <DataState query={pitch} skeleton={<PitchSkeleton />}>
      {(p) => <PitchView pitch={p} />}
    </DataState>
  );
}

function PitchSkeleton() {
  return (
    <div className={styles.page}>
      <Skeleton.Text lines={2} />
      <Skeleton.Card />
      <Skeleton.Card />
    </div>
  );
}

function PitchView({ pitch: p }: { pitch: Pitch }) {
  const t = useTranslations('pitches.card');
  const labels = usePitchLabels();
  const status = useStatusView()(p.status);
  const dateTime = useDateTime();
  const money = useMoney();
  const id = useId();
  const yesNo = (b: boolean) => (b ? t('yes') : t('no'));
  const or = (value: ReactNode | null | undefined) =>
    value === null || value === undefined || value === '' ? (
      <span className={styles.muted}>{t('not_set')}</span>
    ) : (
      value
    );
  const price = () => {
    if (p.free) return t('free');
    if (p.price_per_hour_minor === null || p.currency === null) return or(null);
    const exponent = CURRENCIES.find((c) => c.code === p.currency)?.exponent;
    // валюты нет в списке сборки (сервер новее) — минорные единицы как есть, с кодом, а не догадка об экспоненте
    return exponent === undefined
      ? t('price_minor', { minor: p.price_per_hour_minor, currency: p.currency })
      : money(p.price_per_hour_minor, p.currency, exponent);
  };
  const { lat, lon } = p.location;
  const coords = `${lat}, ${lon}`;

  return (
    <div className={styles.page}>
      <PageHeader
        title={p.name}
        subtitle={t('subtitle', { city: p.city_name, author: labels.author(p.author) })}
      />
      <div className={styles.sections}>
        <section className={styles.card} aria-labelledby={`${id}-fields`}>
          <h2 id={`${id}-fields`} className={styles.blockTitle}>
            {t('fields')}
          </h2>
          <dl className={styles.facts}>
            <dt>{t('status')}</dt>
            <dd>
              <StatusChip tone={status.tone}>{status.text}</StatusChip>
            </dd>
            <dt>{t('address')}</dt>
            <dd className={styles.pre}>{p.address}</dd>
            <dt>{t('district')}</dt>
            <dd>{or(p.district?.name)}</dd>
            <dt>{t('location')}</dt>
            <dd>
              <span className={styles.copyable}>
                <span className={styles.mono}>{coords}</span>
                <CopyButton value={coords} label={t('copy_location')} />
              </span>
              <a
                className={styles.external}
                href={mapLink(lat, lon)}
                target="_blank"
                rel="noopener noreferrer"
              >
                {t('open_map')}
                <span className={styles.srOnly}>{t('new_tab')}</span>
                <Icon name="map" size={16} />
              </a>
            </dd>
            <dt>{t('surface')}</dt>
            <dd>{labels.surface(p.surface)}</dd>
            <dt>{t('kind')}</dt>
            <dd>{labels.kind(p.kind)}</dd>
            <dt>{t('formats')}</dt>
            <dd>{or(p.formats.map(labels.format).join(', '))}</dd>
            <dt>{t('lighting')}</dt>
            <dd>{yesNo(p.has_lighting)}</dd>
            <dt>{t('changing_rooms')}</dt>
            <dd>{yesNo(p.has_changing_rooms)}</dd>
            <dt>{t('parking')}</dt>
            <dd>{yesNo(p.has_parking)}</dd>
            <dt>{t('bookable')}</dt>
            <dd>{yesNo(p.bookable)}</dd>
            <dt>{t('price')}</dt>
            <dd>{price()}</dd>
            <dt>{t('note')}</dt>
            <dd className={styles.pre}>{or(p.note)}</dd>
            <dt>{t('author')}</dt>
            <dd>{labels.author(p.author)}</dd>
            <dt>{t('created')}</dt>
            <dd>{dateTime(p.created_at)}</dd>
          </dl>
        </section>
        <div className={styles.side}>
          <FlagsBlock pitch={p} />
          <SimilarList items={p.similar} />
        </div>
        {p.photos_available && (
          <div className={styles.wide}>
            <PhotoStrip pitch={p} />
          </div>
        )}
      </div>
    </div>
  );
}
