'use client';

// Приглашение в команду на клиенте (спека teams §3.4, §7.4, Р28): код ссылки — во фрагменте адреса (#invite=<код>),
// сервер его не видит. Компонент читает location.hash (и перечитывает на hashchange), годный код шлёт в теле POST
// своему обработчику /api/team-invite-preview и показывает превью без людей. Состояния: до чтения фрагмента и пока
// идёт запрос — загрузка (её же отдаёт сервер в HTML); кода нет — «Откройте приложение»; код другой формы или 404 —
// «Ссылка недействительна»; сбой или обрыв сети — общий текст ошибки и «Повторить». Query адреса не читается.
import { useTranslations } from 'next-intl';
import Link from 'next/link';
import { type ReactNode, useEffect, useState, useSyncExternalStore } from 'react';
import { ageLabel, type InviteTeam, type InviteView, inviteFromHash } from './invite';
import s from './team.module.css';

const ENDPOINT = '/api/team-invite-preview';

type PreviewView = Extract<InviteView, { kind: 'preview' }>;
type Loaded = PreviewView | { kind: 'invalid' } | { kind: 'error' };

function subscribe(onChange: () => void) {
  window.addEventListener('hashchange', onChange);
  return () => window.removeEventListener('hashchange', onChange);
}
const readHash = () => window.location.hash;
// на сервере фрагмента нет: HTML сервера — состояние загрузки
const serverHash = () => null;

// Превью от своего обработчика: 200 — поля экрана, 404 — недействительна, прочее и обрыв — сбой.
async function loadPreview(code: string, signal: AbortSignal): Promise<Loaded> {
  try {
    const res = await fetch(new URL(ENDPOINT, window.location.origin), {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ code }),
      cache: 'no-store',
      signal,
    });
    if (res.status === 404) return { kind: 'invalid' };
    if (!res.ok) return { kind: 'error' };
    const body = (await res.json()) as Omit<PreviewView, 'kind'>;
    return { kind: 'preview', team: body.team, mode: body.mode };
  } catch {
    return { kind: 'error' };
  }
}

export function TeamInvite({ stores }: { stores: ReactNode }) {
  const hash = useSyncExternalStore(subscribe, readHash, serverHash);
  const param = hash === null ? null : inviteFromHash(hash);
  const code = param?.kind === 'code' ? param.code : null;
  // ответ привязан к коду: после смены фрагмента прошлый ответ не показывается
  const [result, setResult] = useState<{ code: string; view: Loaded } | null>(null);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (code === null) return;
    const ctl = new AbortController();
    void loadPreview(code, ctl.signal).then((view) => {
      if (!ctl.signal.aborted) setResult({ code, view });
    });
    return () => ctl.abort();
  }, [code, attempt]);

  if (param === null) return <Loading />;
  if (param.kind === 'none') return <NoCode stores={stores} />;
  if (param.kind === 'invalid') return <Invalid />;
  const view = result?.code === param.code ? result.view : null;
  if (view === null) return <Loading />;
  if (view.kind === 'invalid') return <Invalid />;
  if (view.kind === 'error') {
    return (
      <Failed
        onRetry={() => {
          setResult(null);
          setAttempt((n) => n + 1);
        }}
      />
    );
  }
  return <Preview team={view.team} mode={view.mode} stores={stores} />;
}

function Loading() {
  const t = useTranslations('team');
  return (
    <main className={s.page}>
      <section className={s.card} aria-busy="true">
        <p role="status" className={s.status}>
          {t('loading')}
        </p>
      </section>
    </main>
  );
}

function Preview({
  team,
  mode,
  stores,
}: {
  team: InviteTeam;
  mode: string | null;
  stores: ReactNode;
}) {
  const t = useTranslations('team');
  const { key: ageKey, ...ageValues } = ageLabel(team.min_age, team.max_age);
  const rows: [string, string][] = [
    [t('field.city'), team.city_name],
    // «5x5» контракта — «5×5» на экране (как в админке)
    [t('field.format'), team.primary_format.replace('x', '×')],
    [t('field.players'), t('value.players', { count: team.active_count })],
    [t('field.age'), t(`value.${ageKey}`, ageValues)],
  ];
  return (
    <main className={s.page}>
      <article className={s.card} aria-labelledby="team-name">
        <p className={s.kicker}>{t('kicker')}</p>
        <h1 id="team-name" className={s.name}>
          {team.name}
        </h1>
        <dl className={s.details}>
          {rows.map(([term, value]) => (
            <div key={term} className={s.row}>
              <dt className={s.term}>{term}</dt>
              <dd className={s.value}>{value}</dd>
            </div>
          ))}
        </dl>
        {mode && <p className={s.note}>{t(`mode.${mode}`)}</p>}
        <p className={s.note}>{t('join')}</p>
        {stores}
      </article>
    </main>
  );
}

function NoCode({ stores }: { stores: ReactNode }) {
  const t = useTranslations('team');
  return (
    <main className={s.page}>
      <article className={s.card} aria-labelledby="team-open-app">
        <h1 id="team-open-app" className={s.title}>
          {t('noCode.title')}
        </h1>
        <p className={s.note}>{t('noCode.text')}</p>
        {stores}
      </article>
    </main>
  );
}

// Один ответ на код другой формы и на teams.invite_invalid (нет, отозван, истёк, команда не активна) — без причины.
function Invalid() {
  const t = useTranslations('team');
  return (
    <main className={s.page}>
      <section className={s.card} aria-labelledby="team-invalid">
        <h1 id="team-invalid" className={s.title}>
          {t('invalid.title')}
        </h1>
        <p className={s.note}>{t('invalid.text')}</p>
        <Link className={s.home} href="/">
          {t('invalid.home')}
        </Link>
      </section>
    </main>
  );
}

function Failed({ onRetry }: { onRetry: () => void }) {
  const t = useTranslations('team');
  return (
    <main className={s.page}>
      <section className={s.card} aria-labelledby="team-error">
        <h1 id="team-error" className={s.title}>
          {t('error.title')}
        </h1>
        <p className={s.note}>{t('error.text')}</p>
        <button type="button" className={s.retry} onClick={onRetry}>
          {t('error.retry')}
        </button>
      </section>
    </main>
  );
}
