import { useParams } from '@tanstack/react-router';
import { type ReactNode, useId, useRef } from 'react';
import { useTranslations } from 'use-intl';
import { isApiError } from '../../api/client';
import type { components } from '../../api/gen/admin';
import { useSession } from '../../app/session';
import { useDateTime } from '../../i18n/format';
import { CopyButton, DataState, PageHeader, Skeleton, StatusChip } from '../../ui';
import { ClaimBlock } from './ClaimBlock';
import { DecisionBar } from './DecisionBar';
import { useTeamLabels } from './labels';
import { useTeam } from './queries';
import { RosterTable } from './RosterTable';
import styles from './teams.module.css';

type Team = components['schemas']['AdminTeam'];

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

// Карточка команды (спека teams §7.2–§7.3, R16, R21; план teams 1, Task 11; вложенный адрес «Команд» — право раздела
// проверяет каркас, решает сервер): поля, состав целиком (скрытый — с пометкой), история адресов (slug, R16: прежние
// названия не хранятся), открытые обращения числом и есть ли живая ссылка (код сотруднику не показывается). Сбоку —
// действия модератора (DecisionBar, по can_moderate сервера) и открытый запрос капитанства с решениями (ClaimBlock, план
// teams 2). Возраста игроков нет (ПД). 404 (нет команды, чужой
// город модератора) и id не uuid — «не найдена или вне ваших городов».
export function TeamPage() {
  const params = useParams({ strict: false });
  const id = typeof params.teamId === 'string' ? params.teamId : '';
  if (!UUID.test(id)) return <NotFound />;
  return <TeamData key={id} id={id} />;
}

function NotFound() {
  const t = useTranslations('teams.card');
  return (
    <div className={styles.page}>
      <PageHeader title={t('not_found_title')} subtitle={t('not_found_text')} />
    </div>
  );
}

function TeamData({ id }: { id: string }) {
  const team = useTeam(id);
  if (isApiError(team.error, 'teams.not_found') && team.data === undefined) return <NotFound />;
  return (
    <DataState query={team} skeleton={<TeamSkeleton />}>
      {(t) => <TeamView team={t} />}
    </DataState>
  );
}

function TeamSkeleton() {
  return (
    <div className={styles.page}>
      <Skeleton.Text lines={2} />
      <Skeleton.Card />
      <Skeleton.Table columns={5} rows={4} />
    </div>
  );
}

function TeamView({ team: tm }: { team: Team }) {
  const t = useTranslations('teams.card');
  const labels = useTeamLabels();
  const dateTime = useDateTime();
  const id = useId();
  const session = useSession();
  const title = useRef<HTMLHeadingElement>(null);
  const status = labels.status(tm.status);
  const or = (value: ReactNode | null | undefined) =>
    value === null || value === undefined || value === '' ? (
      <span className={styles.muted}>{t('not_set')}</span>
    ) : (
      value
    );
  const ages = () => {
    if (tm.min_age !== null && tm.max_age !== null)
      return t('age_range', { min: tm.min_age, max: tm.max_age });
    if (tm.min_age !== null) return t('age_from', { min: tm.min_age });
    if (tm.max_age !== null) return t('age_to', { max: tm.max_age });
    return t('age_any');
  };

  return (
    <div className={styles.page}>
      <PageHeader
        titleRef={title}
        title={tm.name}
        subtitle={t('subtitle', { city: tm.city.name, captain: labels.player(tm.captain) })}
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
              {tm.pause_reason !== null && (
                <span className={styles.muted}>{labels.pause(tm.pause_reason)}</span>
              )}
              {tm.archive_reason !== null && (
                <span className={styles.muted}>
                  {labels.archive(tm.archive_reason)}
                  {tm.archived_at !== null && ` · ${dateTime(tm.archived_at)}`}
                </span>
              )}
            </dd>
            <dt>{t('slug')}</dt>
            <dd>
              <span className={styles.row}>
                <span className={styles.mono}>{tm.slug}</span>
                <CopyButton value={tm.slug} label={t('copy_slug')} />
              </span>
            </dd>
            <dt>{t('city')}</dt>
            <dd>{tm.city.name}</dd>
            <dt>{t('captain')}</dt>
            <dd>{labels.player(tm.captain)}</dd>
            <dt>{t('format')}</dt>
            <dd>{labels.format(tm.primary_format)}</dd>
            <dt>{t('roster')}</dt>
            <dd>{t('roster_count', { count: tm.active_count, limit: tm.roster_limit })}</dd>
            <dt>{t('ages')}</dt>
            <dd>{ages()}</dd>
            <dt>{t('colors')}</dt>
            <dd>
              {or(
                tm.colors &&
                  t('colors_pair', {
                    primary: labels.color(tm.colors.primary),
                    secondary: labels.color(tm.colors.secondary).toLowerCase(),
                  }),
              )}
            </dd>
            <dt>{t('description')}</dt>
            <dd className={styles.pre}>{or(tm.description)}</dd>
            <dt>{t('created')}</dt>
            <dd>{dateTime(tm.created_at)}</dd>
          </dl>
        </section>
        <div className={styles.side}>
          {session.status === 'active' && (
            <ClaimBlock team={tm} me={session.me} focusTarget={title} />
          )}
          <DecisionBar team={tm} />
          <OpenRequests team={tm} />
          <SlugHistory team={tm} />
        </div>
        <section className={`${styles.card} ${styles.wide}`} aria-labelledby={`${id}-roster`}>
          <h2 id={`${id}-roster`} className={styles.blockTitle}>
            {t('roster_title')}
          </h2>
          <RosterTable members={tm.members} />
        </section>
      </div>
    </div>
  );
}

// Открытые обращения — числом (§7.3): заявки, приглашения по нику и есть ли живая ссылка-приглашение.
function OpenRequests({ team: tm }: { team: Team }) {
  const t = useTranslations('teams.card');
  const id = useId();
  return (
    <section className={styles.card} aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`} className={styles.blockTitle}>
        {t('open_title')}
      </h2>
      <dl className={styles.facts}>
        <dt>{t('open_requests')}</dt>
        <dd className={styles.mono}>{tm.open_requests}</dd>
        <dt>{t('open_invitations')}</dt>
        <dd className={styles.mono}>{tm.open_invitations}</dd>
        <dt>{t('link')}</dt>
        <dd>{tm.link_active ? t('link_active') : t('link_none')}</dd>
      </dl>
    </section>
  );
}

// История адресов (R16): все slug команды с датой появления, новые первыми; прежние открывают команду по-прежнему.
function SlugHistory({ team: tm }: { team: Team }) {
  const t = useTranslations('teams.card');
  const dateTime = useDateTime();
  const id = useId();
  return (
    <section className={styles.card} aria-labelledby={`${id}-title`}>
      <h2 id={`${id}-title`} className={styles.blockTitle}>
        {t('history_title')}
      </h2>
      <ul className={styles.rows}>
        {tm.slug_history.map((s) => (
          <li key={s.slug} className={styles.row}>
            <span className={styles.mono}>{s.slug}</span>
            {s.slug === tm.slug && <StatusChip tone="success">{t('history_current')}</StatusChip>}
            <span className={styles.muted}>{dateTime(s.created_at)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}
