// Пути админки — только отсюда: маршруты, ссылки меню, редиректы (Поправки плана A, «Фронт»).
export const paths = {
  root: '/',
  login: '/login',
  accept: '/accept',
  setup2fa: '/setup-2fa',
  me: '/me',
  staff: '/staff',
  approvals: '/approvals',
  audit: '/audit',
  // «Капитаны» (I-4): очередь заявок в капитаны; карточка — панель ?application=<id>
  captains: '/captains',
  // «Игроки» (I-4, R20): поиск игрока по почте и сброс 2FA; почта и причина — только в памяти экрана, не в адресе
  players: '/players',
  // профиль игрока (план players Task 8): открывается только после причины — она в памяти экрана, не в адресе
  player: '/players/$userId',
  // «Площадки» (план pitches Task 11): очередь, карточка поля и предложение правки (маршрут предложения — Task 12)
  pitches: '/pitches',
  pitch: '/pitches/$pitchId',
  pitchEdit: '/pitches/edits/$proposalId',
  // «Команды» (план teams 1, Task 11): таблица и карточка команды с действиями модератора
  teams: '/teams',
  team: '/teams/$teamId',
  // «Запросы капитанства» (план teams 2, Task 10): вкладка-раздел «Команд»; решение — в карточке команды
  teamClaims: '/teams/claims',
  // «Справочники» (план B): города и страница города, страны, импорт GeoNames, версии, флаги
  cities: '/geo/cities',
  city: '/geo/cities/$cityId',
  countries: '/geo/countries',
  imports: '/geo/imports',
  versions: '/app/versions',
  flags: '/flags',
} as const;

export type AppPath = (typeof paths)[keyof typeof paths];

// Экраны входа: без активной сессии; активному сотруднику — на стартовую или ?return=.
export const AUTH_PATHS: readonly string[] = [paths.login, paths.accept, paths.setup2fa];

// Ключи search открытых панелей (спека UI-фундамента §4.6, план UF2b.8): карточка сотрудника, приглашение,
// активация города, запись журнала, страна (G9 — ?edit=<код> и ?edit=new, не ?country=: country — фильтр списков, I1),
// запуск импорта и раскрытый отчёт импорта (G9 — ?start=1, ?import=<id>; задача — ?job= в фильтрах экрана), карточка
// заявки в капитаны (I-4, R21 — ?application=<id>). Ключ
// панели не совпадает ни с одним ключом фильтра ни на одном пути и ни с одним query-параметром контракта (страж
// searchKeys.test.ts; ключи фильтров путей — filterKeys.ts): память «Назад» (BackMemory) и ключ позиции таблицы
// (restore.ts) их вырезают.
export const PANEL_SEARCH_KEYS = [
  'account',
  'invite',
  'activate',
  'entry',
  'edit',
  'start',
  'import',
  'application',
] as const;
export type PanelKey = (typeof PANEL_SEARCH_KEYS)[number];

export function isPanelKey(key: string): key is PanelKey {
  return (PANEL_SEARCH_KEYS as readonly string[]).includes(key);
}
