import { readFileSync } from 'node:fs';

// Ключи локалей, по подписям которых живой e2e находит элементы (контракт интерфейса Task 12a–15,
// «Заметки для контроллера» плана A). Одно место: переименовали ключ в messages — правится здесь, а
// страж keys.test.ts (admin:test) ловит расхождение до живого прогона.
export const KEYS = [
  // вход: шаг 1 и второй фактор
  'auth.login.email',
  'auth.login.password',
  'auth.login.submit',
  'auth.mfa.code',
  // принятие приглашения
  'auth.accept.email',
  'auth.accept.password',
  'auth.accept.passwordRepeat',
  'auth.accept.code',
  'auth.accept.submit',
  // настройка 2FA
  'auth.setup.code',
  'auth.setup.codes_title',
  'auth.setup.saved',
  'auth.setup.finish',
  // каркас
  'nav.logout',
  'nav.home', // «Главная» — стартовая после входа (UF4.1)
  'nav.audit',
  'nav.approvals',
  // палитра: кнопка «Искать везде», окно и поле (UF4.5)
  'palette.open',
  'palette.title',
  'palette.input',
  // «Роли и доступ» → «Пригласить»
  'staff.invite.open',
  'staff.invite.email',
  'staff.invite.name',
  'staff.invite.role',
  'staff.invite.locale', // язык новичка (IL2)
  'actions.submitForApproval', // «Отправить на подтверждение» — общее действие (словарь actions.*)
  'roles.owner',
  'roles.admin',
  'roles.moderator',
  'roles.support',
  // «Подтверждения»
  'approvals.tabs.incoming',
  'approvals.approve',
  'approvals.reject',
  'approvals.reject_dialog.title',
  'approvals.reject_dialog.comment',
  'approvals.reject_dialog.submit',
  'approvals.done.executed',
  // «Журнал действий»
  'audit.actor.operator',
  'audit.actions.staff.bootstrapped',
  'audit.actions.staff.invite_accepted',
  'audit.actions.platform.approval_requested',
  'audit.actions.platform.approval_executed',
  // переключатель языка до входа (код языка — начало имени кнопки «EN — English»)
  'locale.short.en',
  'locale.en', // «English» — опция языка в приглашении
  'pages.accept.title', // заголовок /accept: ссылка письма ?lang=en открывает экран на EN (IL2)
  'flagsPage.label', // матрица флагов — первая виртуализация (столбцы) под настоящей CSP (G9-F)
  // импорт GeoNames и активация города поверх настоящего воркера (план B, Task 23, geo.spec.ts)
  'nav.imports',
  'nav.cities',
  'geo.imports.start',
  'geo.imports.label',
  'geo.imports.started', // «Импорт {country} поставлен в очередь» — тост постановки
  'geo.imports.dialog.title',
  'geo.imports.dialog.country',
  'geo.imports.dialog.submit',
  'geo.imports.job.label',
  'geo.imports.job.states.completed',
  'geo.imports.job.open_report',
  'geo.imports.statuses.succeeded',
  'geo.imports.report.label',
  'geo.imports.report.groups.conflict',
  'geo.imports.report.empty_group',
  'geo.activate.open',
  'geo.activate.title',
  'geo.activate.places_label',
  'geo.activate.choose',
  'geo.activate.status',
  'geo.activate.submit',
  'geo.status.pilot',
  'geo.city.facts.label',
  'audit.actor.system',
  'audit.actions.geo.import',
  'audit.actions.geo.import_requested',
  'audit.actions.geo.city_activated',
  // капитанская заявка поверх публичного api (план I-4, Task 11, captaincy.spec.ts)
  'nav.captains',
  'nav.players',
  'nav.counts.captains', // счётчик очереди в имени ссылки меню (ICU plural)
  'captains.table.label',
  'captains.table.open_label', // «Открыть заявку: {name}»
  'captains.check_state.ok',
  'captains.check_state.failed',
  'captains.check_state.unavailable',
  'captains.contact.show',
  'captains.contact.title',
  'captains.contact.reason',
  'captains.contact.submit',
  'captains.approve.submit',
  'captains.approve.title',
  'captains.toasts.approved',
  'captains.result.approved',
  'captains.reject.submit',
  'captains.reject.title',
  'captains.reject.code',
  'captains.reject.comment',
  'captains.rejection.other',
  'captains.toasts.rejected',
  'players.lookup.email',
  'players.lookup.reason',
  'players.lookup.submit',
  'players.card.mfa_off',
  'players.reset.request',
  'audit.actions.identity.captain_application_approved',
  'audit.actions.identity.pii_read',
  // заголовки разделов обхода prod.spec (e2e/sections.ts; итоговое ревью I-4, I1)
  'nav.staff',
  'nav.me',
  'nav.countries',
  'nav.versions',
  'nav.flags',
  'captains.title',
  'players.title',
  'nav.pitches',
  'nav.teams',
  // фото площадок на dev-Garage (pitches.spec.ts): очередь, карточка, решения по полю и фото
  'pitches.table.label',
  'pitches.table.open_label', // «Открыть: {name}»
  'pitches.card.photo_alt', // «Фото от {author}»
  'pitches.decision.publish',
  'pitches.toasts.published',
  'pitches.photos.keep_all',
  'pitches.toasts.photos_reviewed',
  'pitches.photos.take_down_label', // «Снять фото от {author}»
  'pitches.reports.label', // «Жалобы на фото от {author}»
  'pitches.take_down.title',
  'pitches.take_down.submit',
  'pitches.reason.code',
  'pitches.take_down_codes.not_this_pitch',
  'pitches.toasts.photo_taken_down',
  // капитанство команд (teams.spec.ts): пометка заявки, запрос «капитан пропал» — вкладка и карточка команды
  'captains.table.handover',
  'captains.card.handover',
  'teams.sections.claims',
  'teams.claims.table.label',
  'teams.claims.basis.team_paused',
  'teams.claims.block.title',
  'teams.claims.block.approve',
  'teams.claims.approve.title',
  'teams.claims.approve.submit',
  'teams.claims.toasts.approved',
] as const;

export type Key = (typeof KEYS)[number];
export type Lang = 'ru' | 'en';

const catalogs: Record<Lang, unknown> = {
  ru: JSON.parse(readFileSync(new URL('../messages/ru.json', import.meta.url), 'utf8')),
  en: JSON.parse(readFileSync(new URL('../messages/en.json', import.meta.url), 'utf8')),
};

// Текст по ключу (e2e идёт на ru: язык по умолчанию, у новых сотрудников — тоже; en — сценарий принятия
// приглашения на EN). Ключ не из KEYS — ошибка: поиск мимо стража сломался бы молча при переименовании.
export function t(key: Key, lang: Lang = 'ru'): string {
  if (!(KEYS as readonly string[]).includes(key)) {
    throw new Error(`e2e: ключа «${key}» нет в KEYS (e2e/keys.ts)`);
  }
  const v = key.split('.').reduce<unknown>((node, part) => {
    return node && typeof node === 'object' ? (node as Record<string, unknown>)[part] : undefined;
  }, catalogs[lang]);
  if (typeof v !== 'string' || v === '') throw new Error(`e2e: нет текста ${lang} для «${key}»`);
  return v;
}
