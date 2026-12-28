import type { components } from '../api/gen/admin';
import type { Me } from '../app/permissions';
import { SHOWCASE_NOW } from '../showcase/params';
import { approvalsServer } from '../test/approvals';
import { FLAGS, geoImport } from '../test/geo';
import { CITY_OTHER } from '../test/me';
import { AUTH_FLAGS, flagsServer } from '../test/flags';
import {
  captainApplication,
  HANDOVER_APPLICATION,
  identityServer,
  UNAVAILABLE,
  USAGE,
} from '../test/identity';
import { PROFILE_ID, PROFILE_MODERATE, PROFILE_READ, playersServer } from '../test/players';
import { passProfileReason } from '../features/players/profileQueries';
import {
  adminPitch,
  editItem,
  editProposal,
  newItem,
  OTHER_CITY_ITEM,
  OTHER_PITCH_ID,
  PHOTO_ID,
  photoReport,
  photosItem,
  pitchesServer,
  PITCH_ID,
  pitchPhoto,
  reportItem,
  SIMILAR_ID,
} from '../test/pitches';
import { problem } from '../test/problem';
import {
  adminTeam,
  ARCHIVED_TEAM,
  OTHER_CITY_TEAM,
  PAUSED_TEAM,
  TEAM_DECIDE,
  TEAM_MODERATE,
  TEAM_READ,
  teamsServer,
} from '../test/teams';
import {
  adminClaim,
  claimsServer,
  OTHER_CITY_CLAIM,
  PAUSED_CLAIM,
  REJECTED_CLAIM,
} from '../test/teamsClaims';
import { http, server } from '../test/server';
import { account, approval } from '../test/staff';

// Наборы данных режима shots (?shots-fixture=…, ревью UF4-H m3 и UF4-P m9): состояния, которых нет на моках
// sectionsServer по умолчанию. Вызывается до монтирования приложения; me — роль из адреса, набор может добавить ей
// право (главной с импортом нужно geo.imports.read). Неизвестное имя — ошибка (снимок не «молча без данных»).
// - home-busy — главная с делами: входящие и свои запросы, сбой и зависший импорт, резервных кодов 2; города в
//   ожидании — ошибка (плитка «Не загрузилось» и строка ошибки в списке дел);
// - palette-error — палитра: поиск городов отвечает 503 (ошибка одной группы, остальные живы);
// - imports-empty, imports-error — «Импорт GeoNames» (G9 Task 20): журнал пуст (иллюстрация и «Запустить импорт») или
//   отвечает 503 (ошибка с кодом и «Повторить»);
// - captains-busy — «Капитаны» (I-4 Task 8): очередь из нескольких заявок разных городов, решённые во вкладках, у
//   карточки — условия как в проде до модулей players/teams (профиль и капитанство «проверить нельзя»), прошлая
//   отклонённая заявка; роли — права раздела (модератору — scoped, docs/05).
// - identity-support — I-4 Task 9: флаги со способами входа (только «везде», «требует», аварийный включён везде),
//   статистика способов входа, у сотрудника карточки (account() по умолчанию) — связь с учёткой игрока; права —
//   ПД, сброс 2FA (вдвоём), связь (владелец), флаги. Карточку найденного игрока снимком не показать: поиск — по
//   вводу почты и причины (только в памяти экрана), его держат тесты.
// - players-profile — профиль игрока (план players Task 8): /players/<PROFILE_ID> открывается сразу, как после поиска
//   по нику (причина передана в памяти вкладки, passProfileReason); на /players — и форма поиска по нику. Права —
//   чтение и очистка профиля (владелец, админ); модератору — только чтение (кадр «без права очистки»).
// - pitches — «Площадки» (план pitches Task 11): очередь всех видов (новое поле с флагами и чистое, правка, новые
//   фото, жалобы с «людьми»), карточка /pitches/<PITCH_ID> с флагами, похожими, фото и жалобой; права — чтение (и
//   комментарии жалоб, кроме поддержки; модератору — scoped); Task 12 — решения (moderate, слияние у админа — dual),
//   предложение /pitches/edits/<PROPOSAL_ID>, слияние во «Входящих» /approvals; бесплатное опубликованное поле без
//   цены /pitches/<OTHER_PITCH_ID> (цена в «Изменить» — в валюте города city_currency).
// - teams — «Команды» (план teams 1, Task 11): таблица всех статусов (Пятигорск — модератору с CITY_OWN её нет),
//   карточка /teams/<TEAM_ID> с составом (скрытый — «Удаляет аккаунт»), историей адресов и обращениями; действия —
//   can_moderate; права — чтение и решения (модератору — scoped). План teams 2, Task 10: запросы капитанства
//   /teams/claims (открытый у «Быков», Пятигорск, пауза, отклонённый) и блок запроса с решениями в карточке.
//   captains-busy — и заявка «принимает команду» (первой, как отдаёт сервер; название — getTeam).
// «Ищем…» снимком не показать: скрипт снимков ждёт тишины сети (висящий запрос её не даёт) — состояние держат тесты.
export const SHOTS_FIXTURES = [
  'home-busy',
  'palette-error',
  'imports-empty',
  'imports-error',
  'captains-busy',
  'identity-support',
  'players-profile',
  'pitches',
  'teams',
] as const;
export type ShotsFixture = (typeof SHOTS_FIXTURES)[number];

const isFixture = (v: string): v is ShotsFixture =>
  (SHOTS_FIXTURES as readonly string[]).includes(v);

type Approval = components['schemas']['Approval'];
const MIN = 60_000;
const ago = (ms: number) => new Date(SHOWCASE_NOW.getTime() - ms).toISOString();
const rows = (n: number, prefix: string): Approval[] =>
  Array.from({ length: n }, (_, i) =>
    approval({ id: `0192f1e2-4c5d-7e6f-${prefix}-${String(i).padStart(12, '0')}` }),
  );

// Поиск палитры (q) — отдельно от остальных чтений городов (названия городов карточки — ids, список раздела).
const isPaletteSearch = (url: URL) =>
  url.searchParams.has('q') && url.searchParams.get('limit') === '5';

export function applyShotsFixture(name: string | null, me: Me | null): Me | null {
  if (name === null) return me;
  if (!isFixture(name)) throw new Error(`shots: неизвестный набор ${name}`);
  switch (name) {
    case 'home-busy':
      approvalsServer({ incoming: rows(3, 'a081'), mine: rows(2, 'b081'), pageSize: 100 });
      server.use(
        http.get('/v1/geo/imports', ({ response }) =>
          response(200).json({
            items: [
              geoImport({
                id: '0192f1f5-1a2b-7c3d-8e4f-000000000001',
                country_code: 'RU',
                status: 'failed',
                started_at: ago(130 * MIN),
                finished_at: ago(120 * MIN),
              }),
              geoImport({
                id: '0192f1f5-1a2b-7c3d-8e4f-000000000003',
                country_code: 'KZ',
                status: 'running',
                started_at: ago(40 * MIN),
                finished_at: null,
              }),
            ],
            next_cursor: null,
          }),
        ),
        http.get('/v1/staff/me/mfa', ({ response }) =>
          response(200).json({ confirmed_at: '2026-10-01T09:12:00Z', recovery_codes_left: 2 }),
        ),
        http.get('/v1/geo/cities', ({ request, response }) =>
          new URL(request.url).searchParams.getAll('status').includes('waitlist')
            ? response.untyped(problem(500, 'internal'))
            : undefined,
        ),
      );
      return me && { ...me, permissions: { ...me.permissions, 'geo.imports.read': 'allow' } };
    case 'palette-error':
      server.use(
        http.get('/v1/geo/cities', ({ request, response }) =>
          isPaletteSearch(new URL(request.url))
            ? response.untyped(problem(503, 'internal'))
            : undefined,
        ),
      );
      return me;
    case 'imports-empty':
      server.use(
        http.get('/v1/geo/imports', ({ response }) =>
          response(200).json({ items: [], next_cursor: null }),
        ),
      );
      return me;
    case 'captains-busy':
      // карточка заявки «принимает команду» спрашивает название команды (getTeam) — при teams.teams.read
      teamsServer();
      identityServer({
        applications: [
          { ...HANDOVER_APPLICATION, created_at: ago(3 * 60 * MIN) },
          captainApplication({ created_at: ago(26 * 60 * MIN) }),
          captainApplication({
            id: '0193a1c9-7f80-7d91-8a1b-000000000002',
            user_id: '0193a1c1-5d2e-7a10-8b3c-000000000002',
            nickname: 'misha_gk',
            city_id: CITY_OTHER,
            age_years: 19,
            account_age_days: 12,
            has_phone: false,
            note: null,
            contact_link: null,
            created_at: ago(5 * 60 * MIN),
          }),
          captainApplication({
            id: '0193a1c9-7f80-7d91-8a1b-000000000003',
            user_id: '0193a1c1-5d2e-7a10-8b3c-000000000003',
            nickname: 'vova.sever',
            age_years: 34,
            account_age_days: 1204,
            created_at: ago(40 * MIN),
          }),
          captainApplication({
            id: '0193a1c9-7f80-7d91-8a1b-000000000004',
            user_id: '0193a1c1-5d2e-7a10-8b3c-000000000004',
            nickname: 'old_rejected',
            status: 'rejected',
            created_at: ago(9 * 24 * 60 * MIN),
            decided_at: ago(8 * 24 * 60 * MIN),
            decided_by_label: 'Ольга В.',
            rejection_code: 'insufficient_info',
            comment: 'Расскажите, где и когда собираете игры',
          }),
        ],
        checks: UNAVAILABLE,
        linkedAccounts: 1,
        history: [
          captainApplication({
            id: '0193a1c9-7f80-7d91-8a1b-000000000005',
            status: 'rejected',
            created_at: ago(30 * 24 * 60 * MIN),
            decided_at: ago(29 * 24 * 60 * MIN),
            decided_by_label: 'Игорь Л.',
            rejection_code: 'contact_unreachable',
          }),
        ],
      });
      return (
        me && {
          ...me,
          permissions: {
            ...me.permissions,
            ...(me.role === 'moderator'
              ? {
                  'identity.captain_applications.read': 'scoped',
                  'identity.captain_applications.decide': 'scoped',
                  'identity.pii.read': 'scoped',
                  [TEAM_READ]: 'scoped',
                }
              : {
                  'identity.captain_applications.read': 'allow',
                  'identity.captain_applications.decide': 'allow',
                  'identity.pii.read': 'allow',
                  [TEAM_READ]: 'allow',
                }),
          },
        }
      );
    case 'identity-support': {
      identityServer({ applications: [], usage: USAGE });
      flagsServer([...FLAGS, ...AUTH_FLAGS]);
      const linked = account({
        player_link: {
          user_id: '0193a1c1-5d2e-7a10-8b3c-000000000001',
          nickname: 'kosta_10',
          linked_at: ago(3 * 24 * 60 * MIN),
          linked_by_label: 'Ольга В.',
        },
      });
      server.use(
        http.get('/v1/staff/accounts/{staffId}', ({ params, response }) =>
          params.staffId === linked.id ? response(200).json(linked) : undefined,
        ),
      );
      return (
        me && {
          ...me,
          permissions: {
            ...me.permissions,
            'identity.pii.read': me.role === 'moderator' ? 'scoped' : 'allow',
            ...(me.role === 'owner'
              ? { 'identity.mfa.reset': 'dual', 'staff.player_links.manage': 'allow' }
              : {}),
            'platform.flags.read': 'allow',
            ...(me.role === 'moderator' ? {} : { 'platform.flags.manage': 'allow' }),
          },
        }
      );
    }
    case 'players-profile':
      playersServer();
      if (me?.id) passProfileReason(PROFILE_ID, me.id, 'обращение 4812');
      return (
        me && {
          ...me,
          permissions: {
            ...me.permissions,
            'identity.pii.read': me.role === 'moderator' ? 'scoped' : 'allow',
            [PROFILE_READ]: me.role === 'moderator' ? 'scoped' : 'allow',
            ...(me.role === 'moderator' ? {} : { [PROFILE_MODERATE]: 'allow' }),
          },
        }
      );
    case 'pitches': {
      pitchesServer({
        items: [
          newItem({ since: ago(26 * 60 * MIN), flags: ['duplicate_nearby', 'no_photo'] }),
          // поле Пятигорска — модератору с CITY_OWN его нет (сервер сужает до своих городов)
          { ...OTHER_CITY_ITEM, since: ago(5 * 60 * MIN) },
          editItem({ since: ago(3 * 60 * MIN) }),
          photosItem({ since: ago(90 * MIN) }),
          reportItem({ since: ago(40 * MIN) }),
        ],
        pitches: [
          adminPitch({
            photos: [pitchPhoto({ created_at: ago(26 * 60 * MIN) })],
            can_merge: me?.role !== 'moderator',
          }),
          adminPitch({
            id: SIMILAR_ID,
            name: 'Коробка у школы 25',
            status: 'published',
            flags: [],
          }),
          // бесплатное поле без цены (валюта города — city_currency): карточка /pitches/<OTHER_PITCH_ID>
          adminPitch({
            id: OTHER_PITCH_ID,
            name: 'Двор на Ленина',
            status: 'published',
            free: true,
            price_per_hour_minor: null,
            currency: null,
            flags: ['duplicate_nearby'],
            similar: [
              { id: PITCH_ID, name: 'Коробка на Ленина 14', status: 'pending', distance_m: 140 },
            ],
          }),
        ],
        reports: { [PHOTO_ID]: [photoReport({ created_at: ago(30 * MIN) })] },
        // предложение со сменой цены — суммы в валюте города (city_currency), не в минорных единицах
        proposals: [
          editProposal({
            rows: [
              ...editProposal().rows,
              { field: 'price_per_hour_minor', current: 250000, proposed: 300000 },
            ],
          }),
        ],
      });
      // Task 12: слияние во «Входящих» — ссылки на оба поля (у дубля и основного — свои карточки)
      approvalsServer({
        incoming: [
          approval({
            id: '0193b2d6-1a2b-7c3d-8e4f-5a6b7c8d9e01',
            action: 'pitches.merge',
            permission: 'pitches.pitches.merge',
            requested_at: ago(20 * MIN),
            expires_at: ago(-(24 * 60 - 20) * MIN),
            payload: {
              v: 1,
              source_id: PITCH_ID,
              target_id: SIMILAR_ID,
              reason_code: 'duplicate',
              comment: 'Одна и та же коробка, добавлена дважды',
            },
          }),
        ],
      });
      const scoped = me?.role === 'moderator';
      return (
        me && {
          ...me,
          permissions: {
            ...me.permissions,
            'pitches.pitches.read': scoped ? 'scoped' : 'allow',
            'pitches.photo_reports.read': scoped ? 'scoped' : 'allow',
            'pitches.pitches.moderate': scoped ? 'scoped' : 'allow',
            ...(scoped ? {} : { 'pitches.pitches.merge': 'dual' as const }),
          },
        }
      );
    }
    case 'teams': {
      const scoped = me?.role === 'moderator';
      teamsServer({
        teams: [adminTeam(), OTHER_CITY_TEAM, PAUSED_TEAM, ARCHIVED_TEAM],
        scope: scoped ? (me?.city_ids ?? []) : undefined,
      });
      // план teams 2, Task 10: запросы капитанства — открытый у «Быков» (блок в карточке), Пятигорск, пауза, решённый
      claimsServer({
        claims: [
          adminClaim({ created_at: ago(2 * 24 * 60 * MIN) }),
          { ...OTHER_CITY_CLAIM, created_at: ago(3 * 24 * 60 * MIN) },
          { ...PAUSED_CLAIM, created_at: ago(5 * 60 * MIN) },
          {
            ...REJECTED_CLAIM,
            created_at: ago(20 * 24 * 60 * MIN),
            decided_at: ago(19 * 24 * 60 * MIN),
          },
        ],
        scope: scoped ? (me?.city_ids ?? []) : undefined,
      });
      return (
        me && {
          ...me,
          permissions: {
            ...me.permissions,
            [TEAM_READ]: scoped ? 'scoped' : 'allow',
            [TEAM_MODERATE]: scoped ? 'scoped' : 'allow',
            [TEAM_DECIDE]: scoped ? 'scoped' : 'allow',
          },
        }
      );
    }
    case 'imports-error':
      server.use(
        http.get('/v1/geo/imports', ({ response }) => response.untyped(problem(503, 'internal'))),
      );
      return me;
  }
}
