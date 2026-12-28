import { randomBytes } from 'node:crypto';
import {
  type APIRequestContext,
  type BrowserContext,
  expect,
  type Page,
  request,
  test,
} from '@playwright/test';
import { newPlayer, type Player, type Problem, PublicApi, type Res } from './api';
import { pairOf, PUBLIC_API_URL } from './env';
import { t } from './keys';
import { acceptAndSetup, api as adminApi, bootstrap, newStaff, receiveInvite } from './ui';

// Живой сценарий капитанства команд (спека teams §3.10, §3.11, §3.14; план teams 2, Task 11 — вместо ручной проверки)
// поверх настоящих api, воркера, admin-api, Postgres и Mailpit:
//   капитан с допуском создаёт команду, игрок вступает по ссылке → передача игроку без допуска: awaiting_permit, команду
//   ведёт прежний капитан → «Капитаны»: заявка с пометкой «Принимает команду» и названием команды → «Одобрить» → воркер
//   доставляет решение, капитан — новый → передача обратно игроку с допуском: принятие сразу меняет капитана →
//   смена города: без ответа 409, с ответом pause — 200 и пауза captain_away → resumeTeam возвращает команду →
//   «капитан пропал» (вторая команда, свои игроки): капитан удаляет аккаунт → воркер ставит паузу captain_deleted → член
//   команды просит капитанство → «Команды», «Запросы капитанства» → карточка команды → «Одобрить» → передача заявителю →
//   принятие: новый капитан, паузы нет.
// Основание captain_inactive (60 дней без визита) не проверяется: users.last_seen_on по API не сдвинуть.
// Проект — как у pitches.spec.ts; данные свои (уникальные имена). team_write — всплеск 5 на игрока: первый капитан
// тратит ровно пять (создание, передача, две смены города, снятие паузы) — шестой запрос получит 429.

test.describe.configure({ mode: 'serial' });

const CITY = 'stavropol';
const NEW_CITY = 'mihaylovsk';
const TAG = randomBytes(3).toString('hex');
const TEAM_NAME = `E2E команда ${TAG}`;
const LOST_TEAM_NAME = `E2E без капитана ${TAG}`;
// решение по заявке доходит до teams событием через воркер (outbox → River, очередь events)
const WORKER_MS = 60_000;

// без «xxxxx-xxxxx» в имени: почта в тексте письма сошла бы за код приглашения (INVITE_CODE)
const owner = newStaff('teammod');
const first = newPlayer('tcap');
const second = newPlayer('tnext');
// вторая команда: капитан, который удалит аккаунт, и заявитель (с допуском)
const lost = newPlayer('tlost');
const claimant = newPlayer('tclaim');

type Team = {
  id: string;
  name: string;
  status: string;
  pause_reason: string | null;
  my_role: string | null;
  active_count: number;
};
type Transfer = { id: string; status: string; from_user_id: string; to_user_id: string };
type Claim = { id: string; status: string; basis: string };
type Captaincy = { transfer: Transfer | null; claim: Claim | null };
type Preview = { captain_of: { team_id: string; name: string }[]; choices_required: boolean };
type AdminTeam = { captain: { nickname: string } };

let ctx: BrowserContext;
let page: Page;
let apiCtx: APIRequestContext;
let pub: PublicApi;
let cityId = '';
let newCityId = '';
let teamId = '';
const violations: string[] = [];

// Запрос игрока с ожидаемым статусом: в ошибке — тело ответа (code, reasons).
async function call<T>(
  p: Player,
  status: number,
  method: 'GET' | 'POST' | 'PATCH',
  path: string,
  body?: unknown,
): Promise<T> {
  const r: Res<T> = await pub.call<T>(method, path, { token: pub.token(p), body });
  expect(r.status, `${method} ${path}: ${JSON.stringify(r.body)}`).toBe(status);
  return r.body;
}

const getTeam = (p: Player, id = teamId) => call<Team>(p, 200, 'GET', `/v1/teams/${id}`);

// Роли обоих в команде — каждый видит свою (my_role); капитан чужому взгляду может быть скрыт (согласие о нике).
const roles = async () => [(await getTeam(first)).my_role, (await getTeam(second)).my_role];

const myCity = async (p: Player) =>
  (await call<{ city_id: string }>(p, 200, 'GET', '/v1/me')).city_id;

// Допуск капитана в городе: заявка игрока → одобрение ручкой админки (экран — тест 2) → новый вход: принципал api
// кэшируется по сессии до 5 с, как в pitches.spec.ts.
async function permit(p: Player): Promise<void> {
  const app = await pub.submitApplication(p, { note: 'Соберу команду' });
  expect(app.status, JSON.stringify(app.body)).toBe(201);
  const ok = await adminApi(
    page,
    'POST',
    `/v1/identity/captain-applications/${app.body.id}/approve`,
  );
  expect(ok.status, JSON.stringify(ok.body)).toBe(200);
  const login = await pub.login(p);
  expect(login.status, JSON.stringify(login.body)).toBe(200);
}

// Команда капитана и вступление игрока по ссылке direct (без основной позиции вступить нельзя — profile_incomplete).
async function teamWith(captain: Player, member: Player, name: string): Promise<string> {
  const team = await call<Team>(captain, 201, 'POST', '/v1/teams', {
    name,
    primary_format: '5x5',
    roster_limit: 10,
  });
  expect(team).toMatchObject({ name, status: 'active', my_role: 'captain' });
  await call(member, 200, 'PATCH', '/v1/me/player-profile', { primary_position: 'ANY' });
  const link = await call<{ code: string }>(
    captain,
    201,
    'POST',
    `/v1/teams/${team.id}/invite-link`,
    { mode: 'direct' },
  );
  const joined = await call<{ outcome: string }>(member, 200, 'POST', '/v1/team-invites/join', {
    code: link.code,
  });
  expect(joined.outcome).toBe('member');
  return team.id;
}

// Передача капитанства и ответ принимающего; возвращает передачу после accept.
async function transfer(from: Player, to: Player): Promise<Transfer> {
  const started = await call<Transfer>(
    from,
    201,
    'POST',
    `/v1/teams/${teamId}/captaincy-transfers`,
    { to_user_id: to.id },
  );
  expect(started).toMatchObject({
    status: 'pending',
    from_user_id: from.id,
    to_user_id: to.id,
  });
  return call<Transfer>(to, 200, 'POST', `/v1/captaincy-transfers/${started.id}/accept`, {});
}

// Капитан глазами модератора (getTeam админки) — ник, без правил показа.
async function adminCaptain(id = teamId): Promise<string> {
  const r = await adminApi<AdminTeam>(page, 'GET', `/v1/teams/${id}`);
  expect(r.status, JSON.stringify(r.body)).toBe(200);
  return r.body.captain.nickname;
}

async function collect(): Promise<void> {
  violations.push(
    ...(await page.evaluate(() => (window as unknown as { __wfCsp: string[] }).__wfCsp.splice(0))),
  );
}

test.beforeAll(async ({ browser }, info) => {
  apiCtx = await request.newContext({ baseURL: PUBLIC_API_URL });
  pub = new PublicApi(apiCtx);
  ctx = await browser.newContext({
    baseURL: info.project.use.baseURL,
    locale: 'ru-RU',
    viewport: { width: 1280, height: 800 },
  });
  ctx.setDefaultTimeout(20_000);
  ctx.setDefaultNavigationTimeout(30_000);
  await ctx.addInitScript(() => {
    const w = window as unknown as { __wfCsp: string[] };
    w.__wfCsp = [];
    document.addEventListener('securitypolicyviolation', (e) => {
      w.__wfCsp.push(`${location.pathname}: ${e.violatedDirective} ${e.blockedURI || ''}`.trim());
    });
  });
  page = await ctx.newPage();
  page.on('console', (m) => {
    if (/Content Security Policy/i.test(m.text())) violations.push(`console: ${m.text()}`);
  });
});

test.afterAll(async () => {
  await ctx?.close();
  await apiCtx?.dispose();
});

test('1. капитан с допуском создаёт команду; второй игрок вступает по ссылке', async () => {
  cityId = await pub.cityId(CITY);
  newCityId = await pub.cityId(NEW_CITY);
  await pub.signup(first, cityId);
  await pub.signup(second, cityId);
  const run = await bootstrap(pairOf(test.info().project.name), owner);
  expect(run.code, run.stderr).toBe(0);
  await receiveInvite(owner);
  await acceptAndSetup(page, owner);
  await permit(first);

  // документа согласия о нике в прогоне нет (E2E_LEGAL_DOCUMENTS): captain_visibility не нужен. Появится — выбор
  // станет обязательным в createTeam и accept
  const consent = await call<{ current_version: string }>(
    first,
    200,
    'GET',
    '/v1/teams/captain-consent',
  );
  expect(consent.current_version, 'есть текст согласия — передайте captain_visibility').toBe('');

  teamId = await teamWith(first, second, TEAM_NAME);
  expect(await roles()).toEqual(['captain', 'member']);
  await collect();
});

test('2. передача игроку без допуска → awaiting_permit → «Капитаны»: пометка, «Одобрить» → воркер меняет капитана', async () => {
  const waiting = await transfer(first, second);
  expect(waiting.status).toBe('awaiting_permit');
  // до решения команду ведёт прежний капитан; заявку завела сама передача
  expect(await roles()).toEqual(['captain', 'member']);
  const open = await pub.captaincy(second);
  expect(open.body.permits).toEqual([]);
  const appId = open.body.open_application?.id;
  expect(appId, 'заявка в капитаны от принятия передачи').toBeTruthy();

  await page.goto('/captains');
  const openLabel = t('captains.table.open_label').replace('{name}', second.nickname);
  const row = page
    .getByRole('table', { name: t('captains.table.label') })
    .getByRole('row')
    .filter({ has: page.getByRole('button', { name: openLabel }) });
  await expect(row.getByText(t('captains.table.handover'), { exact: true })).toBeVisible();
  await row.getByRole('button', { name: openLabel }).click();
  const drawer = page.getByRole('dialog', { name: second.nickname });
  await expect(drawer.getByText(t('captains.card.handover'), { exact: true })).toBeVisible();
  // название команды — ссылка на её карточку
  await expect(drawer.getByRole('button', { name: TEAM_NAME, exact: true })).toBeVisible();

  await drawer.getByRole('button', { name: t('captains.approve.submit'), exact: true }).click();
  const approve = page.getByRole('dialog', { name: t('captains.approve.title') });
  const decided = page.waitForResponse(
    (r) =>
      r.request().method() === 'POST' &&
      new URL(r.url()).pathname === `/v1/identity/captain-applications/${appId}/approve`,
  );
  await approve.getByRole('button', { name: t('captains.approve.submit'), exact: true }).click();
  expect((await decided).status()).toBe(200);
  await expect(page.getByText(t('captains.toasts.approved'), { exact: true })).toBeVisible();

  await expect
    .poll(roles, {
      timeout: WORKER_MS,
      message: `воркер не завершил передачу за ${WORKER_MS / 1000} с после одобрения заявки`,
    })
    .toEqual(['member', 'captain']);
  expect((await pub.captaincy(second)).body.permits.map((p) => p.city_id)).toEqual([cityId]);
  const after = await call<Captaincy>(second, 200, 'GET', `/v1/teams/${teamId}/captaincy`);
  expect(after).toEqual({ transfer: null, claim: null });
  expect(await adminCaptain()).toBe(second.nickname);
  await collect();
});

test('3. передача игроку с допуском: принятие сразу меняет капитана, прежний остаётся в составе', async () => {
  const done = await transfer(second, first);
  expect(done.status).toBe('accepted');
  // без ожидания: роль переходит в той же транзакции, что и ответ accept
  expect(await roles()).toEqual(['captain', 'member']);
  expect((await getTeam(first)).active_count).toBe(2);
  expect(await adminCaptain()).toBe(first.nickname);
});

test('4. смена города капитаном: превью → 409 без ответа → pause → resumeTeam', async () => {
  const preview = await call<Preview>(
    first,
    200,
    'GET',
    `/v1/me/city-change-preview?city_id=${newCityId}`,
  );
  expect(preview.choices_required).toBe(true);
  expect(preview.captain_of).toHaveLength(1);
  expect(preview.captain_of[0]).toMatchObject({ team_id: teamId, name: TEAM_NAME });

  const refused = await call<Problem>(first, 409, 'PATCH', '/v1/me/city', {
    city_id: newCityId,
    captaincy_choices: [],
  });
  expect(refused.code).toBe('teams.city_change_needs_choices');
  expect(await myCity(first)).toBe(cityId);
  expect((await getTeam(first)).status).toBe('active');

  const me = await call<{ city_id: string }>(first, 200, 'PATCH', '/v1/me/city', {
    city_id: newCityId,
    captaincy_choices: [{ team_id: teamId, choice: 'pause' }],
  });
  expect(me.city_id).toBe(newCityId);
  expect(await myCity(first)).toBe(newCityId);
  expect(await getTeam(first)).toMatchObject({
    status: 'paused',
    pause_reason: 'captain_away',
    my_role: 'captain',
  });

  const resumed = await call<Team>(first, 200, 'POST', `/v1/teams/${teamId}/resume`);
  expect(resumed).toMatchObject({ status: 'active', pause_reason: null, my_role: 'captain' });
  expect(await getTeam(second)).toMatchObject({ status: 'active', my_role: 'member' });
});

test('5. «капитан пропал»: удаление аккаунта → пауза → запрос → «Одобрить» в карточке команды → передача → новый капитан', async () => {
  await pub.signup(lost, cityId);
  await pub.signup(claimant, cityId);
  await permit(lost);
  await permit(claimant);
  const lostId = await teamWith(lost, claimant, LOST_TEAM_NAME);

  const del = await pub.deleteAccount(lost);
  expect(del.status, JSON.stringify(del.body)).toBe(200);
  await expect
    .poll(async () => (await getTeam(claimant, lostId)).pause_reason, {
      timeout: WORKER_MS,
      message: `воркер не поставил паузу за ${WORKER_MS / 1000} с после удаления аккаунта капитана`,
    })
    .toBe('captain_deleted');
  expect(await getTeam(claimant, lostId)).toMatchObject({ status: 'paused', my_role: 'member' });

  const claim = await call<Claim>(claimant, 201, 'POST', `/v1/teams/${lostId}/captaincy-claims`, {
    reason_code: 'captain_unreachable',
  });
  expect(claim).toMatchObject({ status: 'pending', basis: 'team_paused' });

  await page.goto('/teams');
  await page.getByRole('link', { name: t('teams.sections.claims'), exact: true }).click();
  // в таблице — название с городом (display_name): имя команды — часть подписи
  const teamButton = { name: LOST_TEAM_NAME };
  const row = page
    .getByRole('table', { name: t('teams.claims.table.label') })
    .getByRole('row')
    .filter({ has: page.getByRole('button', teamButton) });
  await expect(row.getByText(claimant.nickname, { exact: true })).toBeVisible();
  await expect(row.getByText(t('teams.claims.basis.team_paused'), { exact: true })).toBeVisible();
  await row.getByRole('button', teamButton).click();
  await page.waitForURL(`**/teams/${lostId}`);

  const block = page.getByRole('region', { name: t('teams.claims.block.title'), exact: true });
  await expect(block.getByText(claimant.nickname, { exact: true })).toBeVisible();
  await block.getByRole('button', { name: t('teams.claims.block.approve'), exact: true }).click();
  const dialog = page.getByRole('dialog', { name: t('teams.claims.approve.title') });
  const decided = page.waitForResponse(
    (r) =>
      r.request().method() === 'POST' &&
      new URL(r.url()).pathname === `/v1/captaincy-claims/${claim.id}/approve`,
  );
  await dialog.getByRole('button', { name: t('teams.claims.approve.submit'), exact: true }).click();
  expect((await decided).status()).toBe(200);
  await expect(page.getByText(t('teams.claims.toasts.approved'), { exact: true })).toBeVisible();
  await expect(block).toHaveCount(0);

  // одобрение — не капитанство: команда ждёт подтверждения заявителя
  const open = await call<Captaincy>(claimant, 200, 'GET', `/v1/teams/${lostId}/captaincy`);
  expect(open.claim).toBeNull();
  expect(open.transfer).toMatchObject({ status: 'pending', to_user_id: claimant.id });
  expect(await getTeam(claimant, lostId)).toMatchObject({ status: 'paused', my_role: 'member' });

  const done = await call<Transfer>(
    claimant,
    200,
    'POST',
    `/v1/captaincy-transfers/${open.transfer!.id}/accept`,
    {},
  );
  expect(done.status).toBe('accepted');
  expect(await getTeam(claimant, lostId)).toMatchObject({
    status: 'active',
    pause_reason: null,
    my_role: 'captain',
  });
  expect(await adminCaptain(lostId)).toBe(claimant.nickname);

  // на всём пути — ни одного нарушения CSP (prod: настоящий staticCSP admin-api)
  await collect();
  expect(violations).toEqual([]);
});
