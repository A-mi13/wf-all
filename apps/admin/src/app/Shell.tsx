import { Outlet } from '@tanstack/react-router';
import { useEffect } from 'react';
import { useIncomingApprovalsCount } from '../features/approvals/queries';
import { useCaptainQueueCount } from '../features/captains/queries';
import { LocaleSwitcher } from '../features/me/LocaleSwitcher';
import { usePitchQueueCount } from '../features/pitches/queries';
import { AppShell } from '../ui';
import { forgetTablePositions } from '../ui/table/restore';
import { useAccountCard } from './account';
import { useLogout } from './logout';
import { PaletteProvider } from './PaletteProvider';
import { NAV } from './nav';
import type { Me } from './permissions';
import { paths } from './paths';
import { useSession } from './session';

// Каркас активной стадии: AppShell с меню из NAV, карточкой сотрудника, языком и выходом. key по
// me.id: сменился сотрудник без выхода (другая вкладка, ревью ветки I1) — экраны прежнего
// размонтируются вместе с состоянием (открытые окна, коды, введённое), кэш стирает SessionProvider.
export function Shell() {
  const s = useSession();
  if (s.status !== 'active') return null;
  return <ActiveShell key={s.me.id} me={s.me} />;
}

function ActiveShell({ me }: { me: Me }) {
  const account = useAccountCard(me);
  // Выход — вход без return (logout.ts)
  const logout = useLogout();
  // число у «Подтверждений» — фоновый опрос (features/approvals/queries.ts)
  const incoming = useIncomingApprovalsCount();
  // число у «Капитанов» — ожидающие заявки, тот же фоновый опрос (features/captains/queries.ts); без права — нет
  const captains = useCaptainQueueCount();
  // число у «Площадок» — вся очередь модератора, тот же фоновый опрос (features/pitches/queries.ts); без права — нет
  const pitches = usePitchQueueCount();
  // строки, с которых уходили в карточки (возврат «Назад» — фокус), — только этого сотрудника
  useEffect(() => forgetTablePositions, []);
  // палитра (Ctrl/⌘+K, «Искать везде») — под key={me.id}: другой сотрудник получает её закрытой и чистой
  return (
    <PaletteProvider>
      <AppShell
        groups={NAV}
        account={account}
        counts={{
          [paths.approvals]: incoming,
          [paths.captains]: captains,
          [paths.pitches]: pitches,
        }}
        onLogout={() => logout.mutate()}
        loggingOut={logout.isPending}
        profileMenu={<LocaleSwitcher />}
      >
        <Outlet />
      </AppShell>
    </PaletteProvider>
  );
}
