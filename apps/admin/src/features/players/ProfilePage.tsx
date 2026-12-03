import { useParams } from '@tanstack/react-router';
import { type ReactNode, useEffect, useId, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import { isApiError } from '../../api/client';
import type { components } from '../../api/gen/admin';
import { can, type Me } from '../../app/permissions';
import { useSession } from '../../app/session';
import { useDateTime, useNumber } from '../../i18n/format';
import {
  Button,
  type Column,
  CopyButton,
  DataState,
  DataTable,
  PageHeader,
  Skeleton,
  StatusChip,
} from '../../ui';
import { cityLabel, useCityNames } from '../staff/cities';
import { ClearFieldsDialog } from './ClearFieldsDialog';
import { useProfileLabels, useStatusView } from './profileLabels';
import {
  dropProfileReason,
  peekProfileReason,
  PROFILE_MODERATE,
  usePlayerProfile,
} from './profileQueries';
import { ReasonGate } from './ReasonGate';
import styles from './players.module.css';

type Profile = components['schemas']['AdminPlayerProfile'];
type Consent = components['schemas']['AdminPlayerConsent'];

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// Профиль игрока (спека players §7.3; план players Task 8; вложенный адрес «Игроков» — право раздела проверяет
// каркас, чтение — players.profiles.read, решает сервер): без причины — только диалог причины, запроса нет
// (ReasonGate); причина из поиска по нику приходит в памяти вкладки и второй раз не спрашивается, из карточки заявки
// и по прямому адресу — спрашивается. Каждое открытие — запись в журнале, поэтому чтение одно: без перезапросов,
// после очистки полей профиль — по ответу. 404 (нет игрока, без города, чужой город модератора) и id не uuid —
// «не найден или вне ваших городов». «Очистить поле…» — в подвале страницы, только с players.profiles.moderate в
// городе игрока. Профиль, причина и ответ — только в памяти экрана.
export function ProfilePage() {
  const t = useTranslations('players.profile');
  const params = useParams({ strict: false });
  const userId = typeof params.userId === 'string' ? params.userId : '';
  const session = useSession();
  const me = session.status === 'active' ? session.me : null;
  const staffId = me?.id ?? '';
  // причина — одного игрока: смена адреса без перемонтирования начинает с вопроса
  const [state, setState] = useState(() => ({
    userId,
    reason: peekProfileReason(userId, staffId),
  }));
  const reason = state.userId === userId ? state.reason : null;
  // переданная поиском причина — одноразовая: повторный заход (запись истории, F5) спрашивает снова
  useEffect(() => dropProfileReason(userId), [userId]);

  if (!UUID.test(userId) || me === null) return <NotFound />;
  return (
    <ReasonGate
      key={userId}
      title={t('title')}
      reason={reason}
      onReason={(r) => setState({ userId, reason: r })}
    >
      {(r) => <ProfileData me={me} userId={userId} reason={r} />}
    </ReasonGate>
  );
}

function NotFound() {
  const t = useTranslations('players.profile');
  return (
    <div className={styles.page}>
      <PageHeader title={t('not_found_title')} subtitle={t('not_found_text')} />
    </div>
  );
}

function ProfileData({ me, userId, reason }: { me: Me; userId: string; reason: string }) {
  const profile = usePlayerProfile(userId, reason);
  if (isApiError(profile.error, 'players.not_found') && profile.data === undefined)
    return <NotFound />;
  return (
    <DataState query={profile} skeleton={<ProfileSkeleton />}>
      {(p) => <ProfileView me={me} profile={p} />}
    </DataState>
  );
}

function ProfileSkeleton() {
  return (
    <div className={styles.page}>
      <Skeleton.Text lines={2} />
      <Skeleton.Card />
      <Skeleton.Card />
    </div>
  );
}

function ProfileView({ me, profile: p }: { me: Me; profile: Profile }) {
  const t = useTranslations('players.profile');
  const labels = useProfileLabels();
  const status = useStatusView()(p.status);
  const number = useNumber();
  const dateTime = useDateTime();
  const names = useCityNames([p.city_id], can(me, 'geo.cities.read'));
  const city = names.data?.items.find((c) => c.id === p.city_id);
  const canClear = can(me, PROFILE_MODERATE, p.city_id);
  const [clearing, setClearing] = useState(false);
  const id = useId();
  // фокус ушёл вместе с диалогом причины (или страницей поиска) — на заголовок профиля, не на body (WCAG 2.4.3,
  // ревью T8 m2); сотрудник уже сам поставил фокус куда-то — не трогаем
  const title = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    const active = document.activeElement;
    if (active === null || active === document.body) title.current?.focus();
  }, []);
  const v = p.visibility;
  const yesNo = (b: boolean) => (b ? t('yes') : t('no'));
  const or = (value: ReactNode | null | undefined) =>
    value === null || value === undefined || value === '' ? (
      <span className={styles.muted}>{t('not_set')}</span>
    ) : (
      value
    );

  const columns: Column<Consent>[] = [
    { id: 'date', header: t('consents_date'), cell: (c) => dateTime(c.created_at) },
    { id: 'action', header: t('consents_action'), cell: (c) => labels.action(c.action) },
    { id: 'version', header: t('consents_version'), cell: (c) => c.consent_version ?? '—' },
    {
      id: 'fields',
      header: t('consents_fields'),
      cell: (c) =>
        c.public_fields.length > 0 ? c.public_fields.map(labels.field).join(', ') : t('core_only'),
    },
    {
      id: 'client',
      header: t('consents_client'),
      cell: (c) => labels.client(c.client_kind),
      priority: 'low',
    },
  ];

  return (
    <div className={styles.page}>
      <PageHeader title={p.nickname} subtitle={t('subtitle')} titleRef={title} />
      <div className={styles.sections}>
        <section className={styles.card} aria-labelledby={`${id}-core`}>
          <h2 id={`${id}-core`} className={styles.cardTitle}>
            {t('core')}
          </h2>
          <dl className={styles.facts}>
            <dt>{t('id')}</dt>
            <dd className={styles.copyable}>
              <span className={styles.mono}>{p.user_id}</span>
              <CopyButton value={p.user_id} label={t('copy_id')} />
            </dd>
            <dt>{t('city')}</dt>
            <dd>{city ? cityLabel(city) : '—'}</dd>
            <dt>{t('status')}</dt>
            <dd>
              <StatusChip tone={status.tone}>{status.text}</StatusChip>
            </dd>
            <dt>{t('primary')}</dt>
            <dd>{or(p.primary_position && labels.position(p.primary_position))}</dd>
            <dt>{t('secondary')}</dt>
            <dd>{or(p.secondary_position && labels.position(p.secondary_position))}</dd>
            <dt>{t('skill')}</dt>
            <dd>{or(p.effective_skill && labels.skill(p.effective_skill))}</dd>
            <dt>{t('skill_claimed')}</dt>
            <dd>{or(p.claimed_skill && labels.skill(p.claimed_skill))}</dd>
            <dt>{t('skill_confirmed')}</dt>
            <dd>
              {p.confirmed_skill
                ? t('skill_confirmed_value', {
                    level: labels.skill(p.confirmed_skill),
                    count: p.confirmed_skill_matches,
                  })
                : or(null)}
            </dd>
            <dt>{t('complete')}</dt>
            <dd>{yesNo(p.profile_complete)}</dd>
          </dl>
        </section>

        <section className={styles.card} aria-labelledby={`${id}-opt`}>
          <h2 id={`${id}-opt`} className={styles.cardTitle}>
            {t('optional')}
          </h2>
          <dl className={styles.facts}>
            <dt>{labels.field('display_name')}</dt>
            <dd>{or(p.display_name)}</dd>
            <dt>{t('show_age')}</dt>
            <dd>{yesNo(p.show_age)}</dd>
            <dt>{labels.field('preferred_foot')}</dt>
            <dd>{or(p.preferred_foot && labels.foot(p.preferred_foot))}</dd>
            <dt>{labels.field('height_cm')}</dt>
            <dd>
              {or(p.height_cm === null ? null : t('height_value', { cm: number(p.height_cm) }))}
            </dd>
            <dt>{labels.field('shirt_number')}</dt>
            <dd>{or(p.shirt_number === null ? null : String(p.shirt_number))}</dd>
            <dt>{labels.field('favourite_club')}</dt>
            <dd className={styles.pre}>{or(p.favourite_club)}</dd>
            <dt>{labels.field('motto')}</dt>
            <dd className={styles.pre}>{or(p.motto)}</dd>
            <dt>{labels.field('preferred_times')}</dt>
            <dd>{or(p.preferred_times.map(labels.time).join(', '))}</dd>
          </dl>
        </section>

        <section className={styles.card} aria-labelledby={`${id}-vis`}>
          <h2 id={`${id}-vis`} className={styles.cardTitle}>
            {t('visibility')}
          </h2>
          <dl className={styles.facts}>
            <dt>{t('consent')}</dt>
            <dd>
              {v.public && v.public_since ? (
                <>
                  <span>{t('public_since', { date: dateTime(v.public_since) })}</span>
                  {v.consent_version && (
                    <span className={styles.muted}>
                      {t('consent_version', { version: v.consent_version })}
                    </span>
                  )}
                </>
              ) : (
                t('hidden')
              )}
            </dd>
            <dt>{t('effective')}</dt>
            <dd>
              <StatusChip tone={v.effective ? 'success' : 'neutral'}>
                {v.effective ? t('effective_on') : t('effective_off')}
              </StatusChip>
            </dd>
            <dt>{t('public_fields')}</dt>
            <dd>
              {v.public_fields.length > 0
                ? v.public_fields.map(labels.field).join(', ')
                : t('core_only')}
            </dd>
            <dt>{t('adult')}</dt>
            <dd>{yesNo(p.adult)}</dd>
          </dl>
        </section>

        <section className={styles.wide} aria-labelledby={`${id}-log`}>
          <h2 id={`${id}-log`} className={styles.cardTitle}>
            {t('consents')}
          </h2>
          <DataTable
            label={t('consents')}
            columns={columns}
            rowKey={(c) => `${c.created_at}-${c.action}`}
            rows={p.consents}
            onRetry={() => undefined}
            summary={false}
            empty={<p className={styles.text}>{t('consents_empty')}</p>}
          />
        </section>
      </div>
      {canClear && (
        <footer className={styles.footer}>
          <Button variant="danger-outline" onClick={() => setClearing(true)}>
            {t('clear')}
          </Button>
        </footer>
      )}
      {canClear && (
        <ClearFieldsDialog profile={p} open={clearing} onClose={() => setClearing(false)} />
      )}
    </div>
  );
}
