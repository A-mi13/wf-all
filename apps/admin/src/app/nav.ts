import { filterNav, type NavGroup, type NavItem } from '../ui/shell/types';
import { paths } from './paths';
import { can, type Me } from './permissions';

// Меню админки (спека §9.4, макет 07): разделы и права, по которым они видны (D23). Раздела без
// права в меню нет, прямой адрес — ForbiddenState (AppShell). permission: null — своё (`self`):
// доступно любому активному сотруднику. Все разделы открыты на любой ширине и устройстве (спека
// UI-фундамента §3.1): «только с компьютера» — действия (ActionGate, src/app/desktopOnly.ts), а не
// разделы; desktopOnly ни у одного пункта нет (страж nav.test.ts). Разделы будущих модулей появятся
// вместе с модулями. «Справочники» — план B, спека §9.4 п. 8–12; страница города — вложенный адрес
// «Городов» (их право).
// Новый раздел: путь — paths.ts, маршрут — routes.tsx, пункт с правом — здесь.
export type { NavGroup, NavItem };

export const NAV: NavGroup[] = [
  // Главная «Что требует внимания» (спека UI-фундамента §4.13): первый пункт, своё — видна любой роли.
  {
    labelKey: 'nav.groups.overview',
    items: [{ path: paths.root, labelKey: 'nav.home', permission: null, icon: 'home' }],
  },
  // «Игроки» (план I-4, R20): очереди и поддержка игроков — сразу после обзора, как «Очереди» макета 07.
  {
    labelKey: 'nav.groups.players',
    items: [
      {
        path: paths.captains,
        labelKey: 'nav.captains',
        permission: 'identity.captain_applications.read',
        icon: 'captain',
        countLabelKey: 'nav.counts.captains',
      },
      // очередь площадок (план pitches R14): новые поля, правки, новые фото и жалобы на фото; счётчик — вся очередь
      {
        path: paths.pitches,
        labelKey: 'nav.pitches',
        permission: 'pitches.pitches.read',
        icon: 'pitch',
        countLabelKey: 'nav.counts.pitches',
      },
      // команды (план teams 1, Task 11): таблица, карточка и действия модератора; значок формы — «команда» уже у
      // «Игроков»
      {
        path: paths.teams,
        labelKey: 'nav.teams',
        permission: 'teams.teams.read',
        icon: 'kit',
      },
      // поддержка: поиск игрока по почте и сброс 2FA (R20); moderation расширит раздел карточкой игрока
      {
        path: paths.players,
        labelKey: 'nav.players',
        permission: 'identity.pii.read',
        icon: 'team',
      },
    ],
  },
  {
    labelKey: 'nav.groups.security',
    items: [
      { path: paths.audit, labelKey: 'nav.audit', permission: 'audit.log.read', icon: 'log' },
      {
        path: paths.staff,
        labelKey: 'nav.staff',
        permission: 'staff.roles.read',
        icon: 'key',
      },
      {
        path: paths.approvals,
        labelKey: 'nav.approvals',
        permission: null,
        icon: 'shield',
        countLabelKey: 'nav.counts.approvals',
      },
      { path: paths.me, labelKey: 'nav.me', permission: null, icon: 'user' },
    ],
  },
  {
    labelKey: 'nav.groups.directories',
    items: [
      {
        path: paths.cities,
        labelKey: 'nav.cities',
        permission: 'geo.cities.read',
        icon: 'city',
      },
      {
        path: paths.countries,
        labelKey: 'nav.countries',
        permission: 'geo.countries.read',
        icon: 'globe',
      },
      {
        path: paths.imports,
        labelKey: 'nav.imports',
        permission: 'geo.imports.read',
        icon: 'download',
      },
      {
        path: paths.versions,
        labelKey: 'nav.versions',
        permission: 'platform.versions.read',
        icon: 'phone',
      },
      {
        path: paths.flags,
        labelKey: 'nav.flags',
        permission: 'platform.flags.read',
        icon: 'flag',
      },
    ],
  },
];

// Меню сотрудника: только разрешённые разделы, пустые группы убраны.
export function navFor(me: Me): NavGroup[] {
  return filterNav(NAV, (p) => can(me, p));
}

// Стартовая страница после входа — главная для всех ролей (спека UI-фундамента §4.13, решение пользователя
// 28.10); адрес из ?return= важнее (guard.ts).
export function startPath(): string {
  return paths.root;
}
