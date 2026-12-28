import { useIsMutating } from '@tanstack/react-query';
import { useEffect, useRef, useState } from 'react';
import { useTranslations } from 'use-intl';
import type { components } from '../../api/gen/admin';
import { Button } from '../../ui';
import { ArchiveDialog } from './ArchiveDialog';
import { ClearDescriptionDialog } from './ClearDescriptionDialog';
import { DECIDE_KEY } from './mutations';
import { RenameDialog } from './RenameDialog';
import styles from './teams.module.css';

type Team = components['schemas']['AdminTeam'];
// Окно и карточка в момент открытия: version и «было» — то, что модератор видел, даже если карточка перечиталась.
type Dialog = { kind: 'clear' | 'rename' | 'archive'; team: Team } | null;

// Действия модератора в карточке команды (спека teams §7.2–§7.3, П9, R16): только при can_moderate сервера
// (teams.teams.moderate в городе команды; решает всё равно сервер) — «Очистить описание» (если описание есть),
// «Переименовать» (и у архивной: название видно бывшим членам и по ссылке) и «В архив» (кроме уже архивной). Каждое —
// окно с причиной; «В архив» — с подтверждением названием. Пока одно решение идёт, кнопки недоступны.
export function DecisionBar({ team }: { team: Team }) {
  const t = useTranslations('teams.decision');
  const ta = useTranslations('actions');
  const busy = useIsMutating({ mutationKey: DECIDE_KEY }) > 0;
  const [dialog, setDialog] = useState<Dialog>(null);
  // Решение исполнено — его кнопка может исчезнуть («В архив», «Очистить описание»), а с ней и открыватель, которому
  // окно вернуло фокус: когда перечитанная карточка сменила версию, а фокус упал на body, он уходит на панель (поверх
  // окна — нет). Версия — на момент открытия окна; при отказе кнопка жива и фокус на ней — ничего не делаем. Версия
  // сменилась под открытым окном (мутация ждёт и запрос капитанства, карточка пришла раньше) — перенос после его
  // закрытия: dialog — в зависимостях, как у ClaimBlock.
  const self = useRef<HTMLElement>(null);
  const openedAt = useRef<number | null>(null);
  useEffect(() => {
    if (dialog || openedAt.current === null || openedAt.current === team.version) return;
    openedAt.current = null;
    const active = document.activeElement;
    if (active && active !== document.body) return;
    if (document.querySelector('[role="dialog"]')) return;
    self.current?.focus();
  }, [team.version, dialog]);
  if (!team.can_moderate) return null;
  const open = (kind: NonNullable<Dialog>['kind']) => {
    openedAt.current = team.version;
    setDialog({ kind, team });
  };
  const close = () => setDialog(null);
  const shown = dialog?.team ?? team;

  return (
    <section ref={self} tabIndex={-1} className={styles.bar} aria-label={t('label')}>
      {team.description !== null && (
        <Button block variant="secondary" disabled={busy} onClick={() => open('clear')}>
          {t('clear')}
        </Button>
      )}
      <Button block variant="secondary" disabled={busy} onClick={() => open('rename')}>
        {t('rename')}
      </Button>
      {team.status !== 'archived' && (
        <Button block variant="danger-outline" disabled={busy} onClick={() => open('archive')}>
          {ta('archive')}
        </Button>
      )}
      <p className={styles.barNote}>{t('note')}</p>
      <ClearDescriptionDialog team={shown} open={dialog?.kind === 'clear'} onClose={close} />
      <RenameDialog team={shown} open={dialog?.kind === 'rename'} onClose={close} />
      <ArchiveDialog team={shown} open={dialog?.kind === 'archive'} onClose={close} />
    </section>
  );
}
