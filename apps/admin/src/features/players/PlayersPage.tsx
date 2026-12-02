import { useQueryClient } from '@tanstack/react-query';
import { useId } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { can } from '../../app/permissions';
import { useSession } from '../../app/session';
import { PageHeader, Skeleton } from '../../ui';
import { LookupForm } from './LookupForm';
import { NicknameLookupForm } from './NicknameLookupForm';
import { PlayerCard } from './PlayerCard';
import { PROFILE_READ } from './profileQueries';
import { usePlayerLookup } from './queries';
import styles from './players.module.css';

type Player = components['schemas']['IdentityPlayerLookup'];

// «Игроки» (спека identity §7.4 «Поддержка: сброс 2FA»; план I-4, Task 9, R19, R20; группа меню «Игроки», право
// identity.pii.read — проверяет каркас; на телефоне открыт целиком, R27): поиск игрока по почте с причиной и
// карточка со сбросом 2FA. Почта, причина и результат — только в памяти экрана: ни адреса, ни storage, ни
// черновиков, ни «Недавнего»; уход со страницы стирает (кэш поиска — gcTime 0). Модератору сервер отдаёт только
// игроков его городов (чужой — 404, как несуществующий). Решает всегда сервер.
// Поиск по нику (спека players §7.3, план players Task 8) — своя форма с причиной при players.profiles.read: найден —
// переход на профиль /players/:userId, причина передаётся ему в памяти вкладки.
export function PlayersPage() {
  const t = useTranslations('players');
  const formsId = useId();
  const lookup = usePlayerLookup('players');
  const queryClient = useQueryClient();
  const { query, asked, busy } = lookup;
  const session = useSession();
  const me = session.status === 'active' ? session.me : null;
  const byNickname = me !== null && can(me, PROFILE_READ);
  const found = asked && !busy ? query.data : undefined;
  // отмена сброса (200): карточка — по ответу, повторного поиска нет (он потребовал бы снова причину, m7)
  const onCancelled = () =>
    queryClient.setQueryData<Player>(lookup.key, (p) => p && { ...p, mfa_reset: null });

  return (
    <div className={styles.page}>
      <PageHeader title={t('title')} subtitle={t('subtitle')} />
      <div className={styles.layout}>
        <div className={styles.forms}>
          <section className={styles.panel} aria-labelledby={`${formsId}-email`}>
            <h2 id={`${formsId}-email`} className={styles.panelTitle}>
              {t('lookup.title')}
            </h2>
            <p className={styles.text}>{t('lookup.text')}</p>
            <LookupForm lookup={lookup} />
          </section>
          {byNickname && (
            <section className={styles.panel} aria-labelledby={`${formsId}-nick`}>
              <h2 id={`${formsId}-nick`} className={styles.panelTitle}>
                {t('nickname.title')}
              </h2>
              <p className={styles.text}>{t('nickname.text')}</p>
              <NicknameLookupForm />
            </section>
          )}
        </div>
        {/* карточка появляется после ответа, фокус остаётся на «Найти» — находку объявляет живая строка */}
        <p role="status" className={styles.srOnly}>
          {found ? t('lookup.found', { nickname: found.nickname }) : ''}
        </p>
        {busy && <Skeleton.Card />}
        {found && <PlayerCard key={found.id} player={found} onCancelled={onCancelled} />}
      </div>
    </div>
  );
}
