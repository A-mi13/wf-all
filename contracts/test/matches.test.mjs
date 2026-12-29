// Контракт модуля matches (спека matches §6–§8; план matches 1, Task 1а, R4, R7, R20–R23, R27): операции public (45),
// admin (3) и общий запрос счётчиков меню — метод, путь, тег, ответ, класс лимита, коды, Idempotency-Key, кэш, гость;
// что скрыто правилом видимости — необязательно, чего наружу не бывает — нет ни в одной схеме. Проверяется собранный
// бандл.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { test } from 'node:test';
import { parse } from 'yaml';
import { operations } from '../src/conventions.mjs';

const load = async (name) =>
  parse(await readFile(new URL(`../openapi/${name}.yaml`, import.meta.url), 'utf8'));
const [pub, adm] = await Promise.all([load('public'), load('admin')]);

const opsOf = (doc) => new Map(operations(doc).map((o) => [o.op.operationId, o]));
const deref = (doc, kind, n) => (n?.$ref ? doc.components[kind][n.$ref.split('/').at(-1)] : n);
const refName = (s) => s?.$ref?.split('/').at(-1);
const paramsOf = (doc, o) =>
  [...(doc.paths[o.path].parameters ?? []), ...(o.op.parameters ?? [])].map((p) =>
    deref(doc, 'parameters', p),
  );
const okStatus = (op) => Object.keys(op.responses).filter((s) => s !== 'default');
const okSchema = (op, status) =>
  refName(op.responses[status]?.content?.['application/json']?.schema) ?? null;
const bodySchema = (op) => refName(op.requestBody?.content?.['application/json']?.schema) ?? null;
const header = (doc, op, status, name) =>
  deref(doc, 'headers', op.responses[status]?.headers?.[name]);

const PRIVATE = 'private, no-store';
const GUEST = [{}, { bearer: [] }];
const M = '/v1/matches/{matchId}';
const C = '/v1/match-challenges/{challengeId}';

// коды без точки — matches.<код>; R — санкция, V — поля тела и запроса
const R = 'identity.restricted';
const V = 'validation.failed';
const c = (s) =>
  s
    .split(' ')
    .filter(Boolean)
    .map((x) => ({ R, V })[x] ?? `matches.${x}`)
    .sort();

// operationId → [план, метод, путь, статус, схема ответа (null — без тела), тело (null — нет), класс лимита, коды]
const PUBLIC = {
  listCityMatches: [
    1,
    'get',
    '/v1/cities/{cityId}/matches',
    '200',
    'MatchPage',
    null,
    'public_read',
    c('V'),
  ],
  listMyMatches: [1, 'get', '/v1/me/matches', '200', 'MatchPage', null, undefined, c('V')],
  getMatch: [1, 'get', M, '200', 'Match', null, 'public_read', c('not_found')],
  getMatchBySlug: [
    1,
    'get',
    '/v1/matches/by-slug/{slug}',
    '200',
    'Match',
    null,
    'public_read',
    c('not_found'),
  ],
  getPitchBusy: [
    1,
    'get',
    '/v1/pitches/{pitchId}/busy',
    '200',
    'PitchBusy',
    null,
    'pitch_busy',
    c('forbidden_role pitch_unavailable V'),
  ],
  listMatchQueue: [
    1,
    'get',
    `${M}/queue`,
    '200',
    'MatchQueue',
    null,
    undefined,
    c('not_found forbidden_role'),
  ],
  listMatchRequests: [
    1,
    'get',
    `${M}/requests`,
    '200',
    'MatchRequestList',
    null,
    undefined,
    c('not_found forbidden_role'),
  ],
  createMatch: [
    1,
    'post',
    '/v1/matches',
    '201',
    'Match',
    'MatchCreate',
    'match_write',
    c('forbidden_role R team_unavailable pitch_unavailable limit_reached try_again V'),
  ],
  updateMatch: [
    1,
    'put',
    M,
    '200',
    'MatchUpdateResult',
    'MatchUpdate',
    'match_write',
    c(
      'not_found forbidden_role not_open version_conflict thresholds_too_soon minor_locked try_again V',
    ),
  ],
  deleteMatchDraft: [
    1,
    'delete',
    M,
    '204',
    null,
    null,
    'match_write',
    c('not_found forbidden_role not_open try_again'),
  ],
  publishMatch: [
    1,
    'post',
    `${M}/publish`,
    '200',
    'Match',
    'MatchPublish',
    'match_write',
    c(
      'not_found forbidden_role R not_open too_late version_conflict team_unavailable pitch_unavailable pitch_busy limit_reached try_again V',
    ),
  ],
  confirmMatch: [
    1,
    'post',
    `${M}/confirm`,
    '200',
    'Match',
    null,
    'match_write',
    c('not_found forbidden_role not_open too_late try_again'),
  ],
  cancelMatch: [
    1,
    'post',
    `${M}/cancel`,
    '200',
    'Match',
    'MatchCancelInput',
    'match_write',
    c('not_found forbidden_role not_open try_again V'),
  ],
  joinMatch: [
    1,
    'post',
    `${M}/join`,
    '200',
    'Match',
    'MatchSlotChoice',
    'match_join',
    c('not_found not_open R age_not_allowed removed rejected exit_limit slot_taken try_again V'),
  ],
  leaveMatch: [
    1,
    'post',
    `${M}/leave`,
    '200',
    'Match',
    null,
    'match_join',
    c('not_found not_open try_again'),
  ],
  acceptMatchOffer: [
    1,
    'post',
    `${M}/offer/accept`,
    '200',
    'Match',
    null,
    'match_join',
    c('not_found not_open R age_not_allowed offer_expired slot_taken try_again'),
  ],
  declineMatchOffer: [
    1,
    'post',
    `${M}/offer/decline`,
    '200',
    'Match',
    null,
    'match_join',
    c('not_found not_open offer_expired try_again'),
  ],
  changeMyMatchSlot: [
    1,
    'put',
    `${M}/me/slot`,
    '200',
    'Match',
    'MatchSlotRef',
    'match_join',
    c('not_found forbidden not_open slot_taken try_again V'),
  ],
  updateMyMatchMarks: [
    1,
    'put',
    `${M}/me/marks`,
    '200',
    'Match',
    'MatchMarks',
    'match_join',
    c('not_found forbidden not_open try_again V'),
  ],
  moveMatchParticipant: [
    1,
    'put',
    `${M}/participants/{userId}/slot`,
    '200',
    'Match',
    'MatchSlotRef',
    'match_write',
    c('not_found forbidden_role forbidden not_open slot_taken try_again V'),
  ],
  approveMatchRequest: [
    1,
    'post',
    `${M}/requests/{userId}/approve`,
    '200',
    'Match',
    'MatchSlotChoice',
    'match_write',
    c('not_found forbidden_role forbidden not_open slot_taken try_again V'),
  ],
  rejectMatchRequest: [
    1,
    'post',
    `${M}/requests/{userId}/reject`,
    '200',
    'Match',
    null,
    'match_write',
    c('not_found forbidden_role forbidden not_open try_again'),
  ],
  addMatchParticipant: [
    1,
    'post',
    `${M}/participants`,
    '200',
    'Match',
    'MatchParticipantAdd',
    'match_write',
    c('not_found forbidden_role forbidden not_open slot_taken try_again V'),
  ],
  removeMatchParticipant: [
    1,
    'post',
    `${M}/participants/{userId}/remove`,
    '200',
    'Match',
    'MatchParticipantRemove',
    'match_write',
    c('not_found forbidden_role forbidden not_open try_again V'),
  ],
  rescheduleMatch: [
    2,
    'post',
    `${M}/reschedule`,
    '200',
    'Match',
    'MatchReschedule',
    'match_write',
    c(
      'not_found forbidden_role R not_open too_late version_conflict team_unavailable pitch_unavailable pitch_busy limit_reached try_again V',
    ),
  ],
  answerMatchReschedule: [
    2,
    'post',
    `${M}/reschedule/answer`,
    '200',
    'Match',
    'MatchRescheduleAnswerInput',
    'match_join',
    c('not_found forbidden not_open too_late try_again V'),
  ],
  inviteToMatch: [
    2,
    'post',
    `${M}/invites`,
    '200',
    'MatchInvite',
    'MatchInviteCreate',
    'match_write',
    c('not_found forbidden_role player_not_found not_open try_again V'),
  ],
  inviteTeamToMatch: [
    2,
    'post',
    `${M}/invites/team`,
    '200',
    'MatchTeamInviteResult',
    null,
    'match_write',
    c('not_found forbidden_role not_open try_again'),
  ],
  listMatchInvites: [
    2,
    'get',
    `${M}/invites`,
    '200',
    'MatchInviteList',
    null,
    undefined,
    c('not_found forbidden_role'),
  ],
  revokeMatchInvite: [
    2,
    'post',
    `${M}/invites/{userId}/revoke`,
    '200',
    'Match',
    null,
    'match_write',
    c('not_found forbidden_role forbidden invite_closed try_again'),
  ],
  acceptMatchInvite: [
    2,
    'post',
    `${M}/invite/accept`,
    '200',
    'Match',
    null,
    'match_join',
    c('not_found not_open R age_not_allowed exit_limit invite_closed try_again'),
  ],
  declineMatchInvite: [
    2,
    'post',
    `${M}/invite/decline`,
    '200',
    'Match',
    null,
    'match_join',
    c('not_found invite_closed try_again'),
  ],
  getMatchGoalkeepers: [
    2,
    'get',
    `${M}/goalkeepers`,
    '200',
    'MatchGoalkeepers',
    null,
    undefined,
    c('not_found forbidden'),
  ],
  setMatchGoalkeepers: [
    2,
    'put',
    `${M}/goalkeepers`,
    '200',
    'MatchGoalkeepers',
    'MatchGoalkeepersPut',
    'match_write',
    c('not_found forbidden_role forbidden not_open try_again V'),
  ],
  listCityChallenges: [
    3,
    'get',
    '/v1/cities/{cityId}/match-challenges',
    '200',
    'MatchChallengePage',
    null,
    undefined,
    c('V'),
  ],
  listMyTeamChallenges: [
    3,
    'get',
    '/v1/me/match-challenges',
    '200',
    'MatchChallengePage',
    null,
    undefined,
    c('V'),
  ],
  createMatchChallenge: [
    3,
    'post',
    `${M}/challenges`,
    '201',
    'MatchChallenge',
    'MatchChallengeCreate',
    'match_write',
    c(
      'not_found forbidden_role R not_open too_late team_unavailable opponent_not_allowed limit_reached try_again V',
    ),
  ],
  cancelMatchChallenge: [
    3,
    'post',
    `${C}/cancel`,
    '200',
    'MatchChallenge',
    null,
    'match_write',
    c('not_found forbidden_role challenge_closed try_again'),
  ],
  acceptMatchChallenge: [
    3,
    'post',
    `${C}/accept`,
    '200',
    'MatchChallenge',
    'MatchChallengeAccept',
    'match_write',
    c(
      'not_found forbidden_role R challenge_closed team_unavailable opponent_not_allowed limit_reached try_again V',
    ),
  ],
  declineMatchChallenge: [
    3,
    'post',
    `${C}/decline`,
    '200',
    'MatchChallenge',
    null,
    'match_write',
    c('not_found forbidden_role challenge_closed try_again'),
  ],
  respondToChallenge: [
    3,
    'post',
    `${C}/responses`,
    '200',
    'MatchChallengeResponse',
    'MatchChallengeTeam',
    'match_write',
    c(
      'not_found forbidden_role R challenge_closed team_unavailable opponent_not_allowed try_again V',
    ),
  ],
  withdrawChallengeResponse: [
    3,
    'post',
    `${C}/responses/withdraw`,
    '200',
    'MatchChallengeResponse',
    'MatchChallengeTeam',
    'match_write',
    c('not_found forbidden_role challenge_closed try_again V'),
  ],
  listChallengeResponses: [
    3,
    'get',
    `${C}/responses`,
    '200',
    'MatchChallengeResponseList',
    null,
    undefined,
    c('not_found forbidden_role'),
  ],
  chooseChallengeResponse: [
    3,
    'post',
    `${C}/responses/choose`,
    '200',
    'MatchChallenge',
    'MatchChallengeChoose',
    'match_write',
    c(
      'not_found forbidden_role R challenge_closed team_unavailable opponent_not_allowed try_again V',
    ),
  ],
  leaveAsAwayTeam: [
    3,
    'post',
    `${M}/leave-as-away`,
    '200',
    'Match',
    null,
    'match_write',
    c('not_found forbidden_role not_open try_again'),
  ],
};
const GUEST_OPS = ['getMatch', 'getMatchBySlug', 'listCityMatches'];

const ADMIN = {
  listMatches: [
    'get',
    '/v1/matches',
    'matches',
    'AdminMatchPage',
    null,
    'matches.matches.read',
    c('V'),
  ],
  getMatch: ['get', M, 'matches', 'AdminMatch', null, 'matches.matches.read', c('not_found')],
  cancelMatch: [
    'post',
    `${M}/cancel`,
    'matches',
    'AdminMatch',
    'AdminMatchCancelInput',
    'matches.matches.moderate',
    c('not_found self_action not_open version_conflict try_again V'),
  ],
  getMenuCounts: ['get', '/v1/menu-counts', 'platform', 'MenuCounts', null, 'self', []],
};

const pubOps = opsOf(pub);
const admOps = opsOf(adm);
const tagged = (doc) =>
  operations(doc)
    .filter((o) => o.op.tags?.includes('matches'))
    .map((o) => o.op.operationId)
    .sort();

test('public: операции тега matches — ровно 45: 24 плана 1, 10 плана 2, 11 плана 3', () => {
  assert.equal(Object.keys(PUBLIC).length, 45);
  assert.deepEqual(tagged(pub), Object.keys(PUBLIC).sort());
  const byPlan = [1, 2, 3].map((n) => Object.values(PUBLIC).filter((r) => r[0] === n).length);
  assert.deepEqual(byPlan, [24, 10, 11]);
});

test('admin: операции тега matches — ровно 3, счётчики меню — тег platform', () => {
  assert.deepEqual(
    tagged(adm),
    Object.keys(ADMIN)
      .filter((id) => id !== 'getMenuCounts')
      .sort(),
  );
});

const NOT_BUILT = (n) => `Ещё не построено (план matches-${n}): 501 http.not_implemented`;

for (const [id, [plan, verb, path, status, schema, body, rate, codes]] of Object.entries(PUBLIC)) {
  test(`public ${id}: ${verb.toUpperCase()} ${path}`, () => {
    const o = pubOps.get(id);
    assert.ok(o, `нет операции ${id}`);
    assert.deepEqual([o.verb, o.path, o.op.tags], [verb, path, ['matches']]);
    assert.deepEqual(okStatus(o.op), [status], `${id}: статус`);
    assert.equal(okSchema(o.op, status), schema, `${id}: схема ответа`);
    assert.equal(bodySchema(o.op), body, `${id}: схема тела`);
    assert.equal(o.op['x-rate-limit'], rate, `${id}: класс лимита`);
    assert.deepEqual([...o.op['x-error-codes']].sort(), codes, `${id}: x-error-codes`);
    const cc = header(pub, o.op, status, 'Cache-Control');
    if (schema === null) assert.equal(cc, undefined, `${id}: без тела — без Cache-Control`);
    else assert.deepEqual([cc?.example, cc?.required], [PRIVATE, true], `${id}: Cache-Control`);
    const key = paramsOf(pub, o).some((p) => p.name === 'Idempotency-Key' && p.required);
    assert.equal(key, verb !== 'get', `${id}: Idempotency-Key у мутаций`);
    const mark = plan > 1;
    assert.equal(o.op.description.startsWith(NOT_BUILT(plan)), mark, `${id}: «Ещё не построено»`);
    assert.equal(o.op.description.includes('Ещё не построено'), mark, `${id}: пометка`);
  });
}

for (const [id, [verb, path, tag, schema, body, perm, codes]] of Object.entries(ADMIN)) {
  test(`admin ${id}: ${verb.toUpperCase()} ${path}, право ${perm}`, () => {
    const o = admOps.get(id);
    assert.ok(o, `нет операции ${id}`);
    assert.deepEqual([o.verb, o.path, o.op.tags], [verb, path, [tag]]);
    assert.deepEqual(okStatus(o.op), ['200']);
    assert.equal(okSchema(o.op, '200'), schema);
    assert.equal(bodySchema(o.op), body);
    assert.equal(o.op['x-permission'], perm);
    assert.deepEqual([...o.op['x-error-codes']].sort(), codes);
    const cc = header(adm, o.op, '200', 'Cache-Control');
    assert.deepEqual([cc?.example, cc?.required], [PRIVATE, true]);
    const required = paramsOf(adm, o)
      .filter((p) => p.in === 'header' && p.required)
      .map((p) => p.name)
      .sort();
    assert.deepEqual(required, verb === 'get' ? [] : ['Idempotency-Key', 'X-WF-Admin']);
    assert.ok(!o.op.description.includes('Ещё не построено'));
  });
}

test('гость (security: [{}, {bearer}]) — ровно у трёх чтений, прочее — с сессией игрока', () => {
  const guests = Object.keys(PUBLIC).filter((id) => pubOps.get(id).op.security !== undefined);
  assert.deepEqual(guests.sort(), GUEST_OPS);
  for (const id of guests) assert.deepEqual(pubOps.get(id).op.security, GUEST, id);
});

test('пометка «Ещё не построено» — ровно у 21 операции планов 2–3', () => {
  const marked = Object.keys(PUBLIC).filter((id) =>
    pubOps.get(id).op.description.includes('Ещё не построено'),
  );
  assert.equal(marked.length, 21);
});

// Код ошибки читается со статусом: клиент разбирает по code, но статус решает общий слой (403 — нет права, 404 — нет)
const statusOf = (code) => {
  if (code.endsWith('not_found')) return 404;
  if (code === R || code.startsWith('matches.forbidden')) return 403;
  return code === V ? 422 : 409;
};
test('каждый код x-error-codes назван в описании операции со своим статусом', () => {
  const all = [
    ...Object.entries(PUBLIC).map(([id, r]) => [pubOps.get(id), r.at(-1)]),
    ...Object.entries(ADMIN).map(([id, r]) => [admOps.get(id), r.at(-1)]),
  ];
  for (const [{ op }, codes] of all) {
    for (const code of codes) {
      const ok =
        op.description.includes(`${statusOf(code)} \`${code}\``) ||
        (code === V && op.description.includes(`400 \`${V}\``));
      assert.ok(ok, `${op.operationId}: ${code}`);
    }
    for (const [, code] of op.description.matchAll(/\d{3} `(matches\.[a-z_]+)`/g)) {
      assert.ok(codes.includes(code), `${op.operationId}: ${code} в описании, но не в списке`);
    }
  }
});

test('identity.restricted — у операций, которые закрывает санкция, и нигде больше', () => {
  const got = Object.keys(PUBLIC).filter((id) => pubOps.get(id).op['x-error-codes'].includes(R));
  assert.deepEqual(got.sort(), [
    'acceptMatchChallenge',
    'acceptMatchInvite',
    'acceptMatchOffer',
    'chooseChallengeResponse',
    'createMatch',
    'createMatchChallenge',
    'joinMatch',
    'publishMatch',
    'rescheduleMatch',
    'respondToChallenge',
  ]);
});

test('возраст чужого человека ведущему кодом не отдаётся: age_not_allowed — только самому игроку', () => {
  const got = Object.keys(PUBLIC).filter((id) =>
    pubOps.get(id).op['x-error-codes'].includes('matches.age_not_allowed'),
  );
  assert.deepEqual(got.sort(), ['acceptMatchInvite', 'acceptMatchOffer', 'joinMatch']);
  // ограничение аккаунта — тоже: иначе молчаливый отказ после него однозначно означал бы возраст
  for (const id of [
    'approveMatchRequest',
    'rejectMatchRequest',
    'addMatchParticipant',
    'moveMatchParticipant',
    'removeMatchParticipant',
    'inviteToMatch',
    'inviteTeamToMatch',
    'revokeMatchInvite',
  ]) {
    const { op } = pubOps.get(id);
    assert.ok(!op['x-error-codes'].includes(R), `${id}: ${R}`);
    assert.ok(!op.description.includes(R), `${id}: ${R} в описании`);
  }
  // что ведущий видит вместо кода: 200 с карточкой, причина не сообщается
  for (const [id, outcome] of [
    ['approveMatchRequest', /просьба\s+закрывается/],
    ['addMatchParticipant', /остаётся\s+в\s+очереди/],
  ]) {
    const d = pubOps.get(id).op.description;
    assert.match(d, /возраст[^.]*ограничени[^.]*`200`[^.]*причина не\s+сообщается/, id);
    assert.match(d, outcome, id);
  }
});

test('inviteToMatch: любой невидимый ник — один 404 player_not_found; пусто или длиннее 64 — 400', () => {
  const d = pubOps.get('inviteToMatch').op.description;
  assert.match(
    d,
    /404 `matches\.player_not_found`[^.]*прежний[^.]*заблокирован[^.]*удалён[^.]*один ответ/,
  );
  assert.match(d, /400 `validation\.failed`[^.]*`body\.nickname`[^.]*длиннее 64/);
  assert.ok(!d.includes('422'), 'неизвестный ник — не 422');
});

test('чтения модуля не тратят лимиты записи и записи игрока', () => {
  for (const { op } of operations(pub).filter((o) => o.verb === 'get')) {
    assert.ok(!['match_write', 'match_join'].includes(op['x-rate-limit']), op.operationId);
  }
});

test('Problem.available_at называет коды matches — в обоих контрактах', () => {
  for (const doc of [pub, adm]) {
    const d = doc.components.schemas.Problem.properties.available_at.description;
    for (const code of ['matches.thresholds_too_soon', 'matches.exit_limit'])
      assert.ok(d.includes(code), code);
  }
});

test('Р25: предел гостей видит их ведущий, хозяевам он не раскрывается', () => {
  const op = (id) => pubOps.get(id).op;
  assert.match(
    op('acceptMatchChallenge').description,
    /409 `matches\.limit_reached`[^-]*team_upcoming[^-]*team_day/,
  );
  const choose = op('chooseChallengeResponse');
  assert.ok(!choose['x-error-codes'].includes('matches.limit_reached'));
  assert.match(
    choose.description,
    /`matches\.opponent_not_allowed`[^-]*предел[^-]*не\s+сообщается/,
  );
});

test('mixed_ages_hint считается по порогам, а не по составу: иначе запись одного выдала бы его возраст', () => {
  const d = pub.components.schemas.MatchLead.properties.mixed_ages_hint.description;
  assert.match(d, /порог/);
  assert.match(d, /от состава не зависит/);
});

test('вызовы: свой отклик виден — my_responses и box: responded; порядок не называет скрытый старт', () => {
  const s = pub.components.schemas;
  const mine = s.MatchChallenge.properties.my_responses;
  assert.equal(refName(mine.items), 'MatchChallengeResponse');
  const box = paramsOf(pub, pubOps.get('listMyTeamChallenges')).find((p) => p.name === 'box');
  assert.deepEqual(box.schema.enum, ['incoming', 'outgoing', 'responded']);
  assert.match(s.MatchChallengePage.description, /скрыт[^.]*дате и части дня/);
});

test('черновик: время и поле не меняются ничем — удалить и создать заново', () => {
  for (const id of ['updateMatch', 'publishMatch', 'rescheduleMatch']) {
    assert.match(
      pubOps.get(id).op.description,
      /[Чч]ерновик[^.]*удалите[^.]*создайте\s+заново/,
      id,
    );
  }
});

test('createMatch: 201 с Location /v1/matches/{id}', () => {
  const loc = header(pub, pubOps.get('createMatch').op, '201', 'Location');
  assert.equal(loc?.required, true);
  assert.match(loc.example, /^\/v1\/matches\/[0-9a-f-]{36}$/);
});

const S = (doc, n) => {
  const s = doc.components.schemas[n];
  assert.ok(s, `нет схемы ${n}`);
  return s;
};
const props = (doc, n) => Object.keys(S(doc, n).properties).sort();

// Скрыто правилом (§3.8, R7): поле необязательно и не nullable — его просто нет; precision отличает «скрыто» от «нет»
const HIDDEN = {
  MatchWhen: ['starts_at', 'ends_at'],
  MatchPlace: ['pitch', 'district'],
  Match: ['description', 'queue_length', 'cancel', 'me', 'lead', 'edit_version', 'away'],
  MatchListItem: ['surface', 'me', 'away_team'],
  MatchMoney: ['total', 'my_share', 'payee'],
  MatchListMoney: ['total', 'my_share'],
  MatchCancel: ['at', 'note'],
  MatchMe: ['queue_position', 'offer_expires_at', 'join_block', 'side', 'slot_no', 'invite'],
  MatchMeInvite: ['by'],
  MatchSide: ['team', 'captain', 'slots', 'share_now', 'share_full'],
  MatchSlot: ['player', 'brings_ball', 'brings_bibs', 'reschedule_answer'],
  // срок = старт − 24 ч: у матча со скрытым временем назвал бы старт
  MatchChallenge: ['expires_at', 'to_team', 'close_code', 'my_responses'],
};
const ADMIN_HIDDEN = {
  MatchWhen: ['starts_at', 'ends_at'],
  AdminMatchPlace: ['pitch', 'district'],
  AdminMatch: ['description', 'queue_length', 'participants', 'challenges', 'events', 'cancel'],
  AdminMatchSide: ['team', 'captain'],
  AdminMatchMoney: ['total'],
  MatchCancel: ['at', 'note'],
};
// у этих схем скрытие объясняется через precision — в описании самой схемы
const PRECISION = [
  'Match',
  'MatchListItem',
  'MatchWhen',
  'MatchPlace',
  'MatchMoney',
  'MatchListMoney',
  'MatchCancel',
  'MatchMe',
  'MatchChallenge',
];

for (const [name, doc, hidden, described] of [
  ['public', pub, HIDDEN, PRECISION],
  [
    'admin',
    adm,
    ADMIN_HIDDEN,
    ['AdminMatch', 'AdminMatchListItem', 'MatchWhen', 'AdminMatchPlace'],
  ],
]) {
  test(`${name}: скрываемые поля не в required и не nullable, причина — в описании`, () => {
    for (const [schema, fields] of Object.entries(hidden)) {
      const s = S(doc, schema);
      for (const f of fields) {
        assert.ok(s.properties[f], `${schema}.${f}: нет поля`);
        assert.ok(!s.required.includes(f), `${schema}.${f}: в required`);
        assert.notEqual(s.properties[f].nullable, true, `${schema}.${f}: nullable`);
      }
    }
    for (const n of described) assert.match(S(doc, n).description, /precision/, n);
  });
}

test('описания R7: held при скрытом времени — taken, filled считает удержанные, overlaps_match молчит', () => {
  assert.match(S(pub, 'MatchSeatState').description, /held[^;]*врем/);
  assert.match(S(pub, 'Match').properties.filled.description, /удержанн/);
  assert.match(S(pub, 'MatchListItem').properties.filled.description, /удержанн/);
  assert.match(S(pub, 'MatchMeWarning').description, /overlaps_match[^;]*врем/);
  assert.match(S(pub, 'MatchPrecision').description, /скрыт/);
});

test('Match, MatchListItem — поля §6.1; MatchChallenge.schedule_version (R22); Match.cancel (R7)', () => {
  assert.deepEqual(props(pub, 'Match'), [
    'away',
    'bench_per_side',
    'cancel',
    'capacity',
    'description',
    'edit_version',
    'filled',
    'format',
    'gk_rotation',
    'home',
    'id',
    'is_minor',
    'lead',
    'max_age',
    'max_skill',
    'me',
    'min_age',
    'min_players',
    'min_skill',
    'money',
    'place',
    'queue_length',
    'slug',
    'status',
    'type',
    'visibility',
    'when',
  ]);
  assert.deepEqual(props(pub, 'MatchListItem'), [
    'away_team',
    'capacity',
    'filled',
    'format',
    'home_team',
    'id',
    'max_age',
    'max_skill',
    'me',
    'min_age',
    'min_skill',
    'money',
    'place',
    'slug',
    'status',
    'surface',
    'type',
    'visibility',
    'when',
  ]);
  assert.ok(S(pub, 'MatchChallenge').required.includes('schedule_version'));
  for (const n of ['MatchChallengeAccept', 'MatchChallengeChoose']) {
    assert.ok(S(pub, n).required.includes('schedule_version'), n);
  }
  assert.deepEqual([...S(pub, 'MatchCancel').required].sort(), ['code', 'date', 'source']);
  assert.deepEqual([...S(pub, 'MatchWhen').required].sort(), [
    'date',
    'daypart',
    'precision',
    'timezone',
  ]);
  for (const [doc, n] of [
    [pub, 'MatchPage'],
    [pub, 'MatchChallengePage'],
    [adm, 'AdminMatchPage'],
  ]) {
    assert.deepEqual(S(doc, n).required, ['items', 'next_cursor'], n);
  }
});

test('тела входа: поля и обязательность (§3.2, §3.7, решение плана)', () => {
  const body = (n, required, optional = []) => {
    const s = S(pub, n);
    assert.equal(s.additionalProperties, false, `${n}: additionalProperties`);
    assert.deepEqual([...(s.required ?? [])].sort(), [...required].sort(), `${n}: required`);
    assert.deepEqual(props(pub, n), [...required, ...optional].sort(), `${n}: поля`);
  };
  body(
    'MatchCreate',
    [
      'team_id',
      'pitch_id',
      'date',
      'time',
      'duration_minutes',
      'format',
      'type',
      'bench_per_side',
      'price',
      'bench_pays',
    ],
    [
      'visibility',
      'min_players',
      'min_age',
      'max_age',
      'min_skill',
      'max_skill',
      'positions',
      'payee_user_id',
      'gk_rotation',
      'description',
    ],
  );
  const update = [
    'edit_version',
    'visibility',
    'bench_per_side',
    'min_players',
    'min_age',
    'max_age',
    'min_skill',
    'max_skill',
    'price',
    'bench_pays',
    'gk_rotation',
    'description',
  ];
  body('MatchUpdate', update, ['positions', 'payee_user_id', 'away_rent']);
  for (const f of [
    'min_age',
    'max_age',
    'min_skill',
    'max_skill',
    'payee_user_id',
    'gk_rotation',
    'description',
  ]) {
    assert.equal(S(pub, 'MatchUpdate').properties[f].nullable, true, `MatchUpdate.${f}`);
  }
  body('MatchPriceInput', ['state'], ['total']);
  body('MatchPublish', ['edit_version']);
  body('MatchCancelInput', ['reason_code'], ['note']);
  body('MatchSlotChoice', [], ['side', 'slot_no']);
  body('MatchSlotRef', ['side', 'slot_no']);
  body('MatchMarks', ['brings_ball', 'brings_bibs']);
  body('MatchParticipantAdd', ['user_id'], ['side', 'slot_no']);
  body('MatchParticipantRemove', ['reason_code']);
  body('MatchReschedule', ['edit_version', 'pitch_id', 'date', 'time', 'duration_minutes']);
  assert.match(S(pub, 'MatchUpdate').properties.payee_user_id.description, /без поля — прежний/);
  assert.match(S(pub, 'MatchCreate').description, /visibility[^.]*public[^.]*invite_only/);
  const create = S(pub, 'MatchCreate').properties;
  // порог команды или «порога нет» — разные ответы ведущего
  for (const f of ['min_age', 'max_age']) {
    assert.equal(create[f].nullable, true, `MatchCreate.${f}`);
    assert.match(create[f].description, /без поля — порог команды[^.]*null — порога нет/, f);
  }
  assert.deepEqual([create.duration_minutes.minimum, create.duration_minutes.maximum], [30, 480]);
  assert.deepEqual([create.bench_per_side.minimum, create.bench_per_side.maximum], [0, 5]);
  assert.deepEqual([create.min_players.minimum, create.min_players.maximum], [2, 32]);
  assert.equal(create.description.maxLength, 500);
  assert.equal(create.date.format, 'date');
  const time = new RegExp(create.time.pattern);
  assert.ok(['00:00', '09:30', '23:59'].every((t) => time.test(t)));
  assert.ok(['24:00', '9:30', '19:60', '19:00:00'].every((t) => !time.test(t)));
  assert.equal(S(pub, 'MatchCancelInput').properties.note.maxLength, 200);
  assert.equal(S(pub, 'MatchPriceInput').properties.total.maximum, 1e12);
  // тело без выбора места можно не присылать совсем
  for (const id of ['joinMatch', 'approveMatchRequest']) {
    assert.equal(pubOps.get(id).op.requestBody.required, false, id);
  }
});

test('общие перечисления — ссылкой: MatchFormat, PlayerPosition, SkillLevel', () => {
  for (const [n, f, want] of [
    ['Match', 'format', 'MatchFormat'],
    ['MatchListItem', 'format', 'MatchFormat'],
    ['MatchCreate', 'format', 'MatchFormat'],
    ['MatchSlot', 'position', 'PlayerPosition'],
    ['MatchCreate', 'min_skill', 'SkillLevel'],
    ['MatchListItem', 'max_skill', 'SkillLevel'],
  ]) {
    assert.equal(refName(S(pub, n).properties[f]), want, `${n}.${f}`);
  }
  assert.equal(refName(S(pub, 'MatchCreate').properties.positions.items), 'PlayerPosition');
});

const ENUMS = {
  MatchType: 'friendly pickup training',
  MatchCreateType: 'pickup training',
  MatchVisibility: 'team_only invite_only public',
  MatchStatus: 'draft scheduled confirmed live awaiting_report completed cancelled expired',
  MatchTeamSide: 'home away',
  MatchPrecision: 'exact daypart',
  MatchPlacePrecision: 'exact district city',
  MatchDaypart: 'early morning day evening night',
  MatchSeatState: 'free held taken',
  MatchPriceState: 'free known unknown',
  MatchMyState:
    'none invited requested waitlist offered confirmed left declined rejected removed closed',
  MatchJoinBlock: 'not_open restricted age_not_allowed removed rejected exit_limit',
  MatchMeWarning: 'overlaps_match skill_out_of_range',
  MatchLeadAction: 'edit reschedule cancel confirm invite manage_roster challenge leave_as_away',
  MatchLeadWarning: 'pitch_shared pitch_pending below_minimum',
  MatchCancelCode:
    'weather pitch_problem not_enough_players changed_plans other fake no_booking unsafe rules pitch_gone organizer_gone',
  MatchCancelReason: 'weather pitch_problem not_enough_players changed_plans other',
  MatchCancelSource: 'captain moderator system',
  MatchRemoveReason: 'no_place rules duplicate other',
  MatchChallengeCloseCode: 'matched declined expired withdrawn match_cancelled match_changed',
  MatchGkRotationMode: 'minutes goals',
  MatchChallengeStatus: 'pending closed',
  MatchChallengeResponseStatus: 'pending chosen not_chosen withdrawn',
  MatchInviteState: 'pending accepted declined revoked closed',
  MatchRescheduleAnswer: 'pending yes no',
  MatchRescheduleReply: 'yes no',
};
const ADMIN_ENUMS = {
  AdminMatchCancelReason: 'fake no_booking unsafe rules',
  MatchParticipantState:
    'invited requested waitlist offered confirmed left declined rejected removed closed',
  MatchEndCode:
    'self no_place rules duplicate other reschedule team_left account_gone invite_revoked match_cancelled opponent_left match_started',
};
test('перечисления — открытые, значения по спеке; копии admin равны public', () => {
  const check = (doc, name, values) => {
    const s = S(doc, name);
    assert.deepEqual(s.enum, values.split(' '), name);
    assert.equal(s['x-extensible-enum'], true, name);
  };
  for (const [n, v] of Object.entries(ENUMS)) {
    check(pub, n, v);
    if (adm.components.schemas[n]) check(adm, n, v);
  }
  for (const [n, v] of Object.entries(ADMIN_ENUMS)) check(adm, n, v);
  for (const n of [
    'MatchType',
    'MatchStatus',
    'MatchVisibility',
    'MatchCancelCode',
    'MatchChallengeStatus',
    'MatchChallengeCloseCode',
  ]) {
    assert.ok(adm.components.schemas[n], `admin: нет копии ${n}`);
  }
  assert.match(S(pub, 'MatchLeadAction').description, /501/, 'R23: в этапе 1 — только построенное');
});

// Имена полей на любой глубине от схемы, с разыменованием $ref.
function propertyNames(doc, node, seen = new Set()) {
  if (!node || typeof node !== 'object') return [];
  if (node.$ref) {
    if (seen.has(node.$ref)) return [];
    seen.add(node.$ref);
    return propertyNames(doc, doc.components.schemas[refName(node)], seen);
  }
  const out = [];
  for (const part of [...(node.allOf ?? []), ...(node.oneOf ?? []), ...(node.anyOf ?? [])]) {
    out.push(...propertyNames(doc, part, seen));
  }
  for (const [k, v] of Object.entries(node.properties ?? {})) {
    out.push(k, ...propertyNames(doc, v, seen));
  }
  if (node.items) out.push(...propertyNames(doc, node.items, seen));
  return out;
}
const namesOf = (doc, n) => propertyNames(doc, { $ref: `#/components/schemas/${n}` });

test('чужой возраст, число несовершеннолетних и порядок записи — ни в одной схеме модуля (§3.8)', () => {
  const banned =
    /^(birth_?date|age|ages|.*minors.*|.*_minor_count|confirmed_at|joined_at|roster_order)$/;
  for (const [doc, table, admin] of [
    [pub, PUBLIC, false],
    [adm, ADMIN, true],
  ]) {
    for (const [id, row] of Object.entries(table)) {
      const schema = admin ? row[3] : row[4];
      if (!schema) continue;
      const got = namesOf(doc, schema);
      assert.ok(got.length > 0, `${id}: обход пуст`);
      assert.deepEqual(
        got.filter((n) => banned.test(n)),
        [],
        `${id}: ${schema}`,
      );
    }
  }
  // проба обхода: доходит до вложенного и ловит запрещённое
  assert.ok(namesOf(pub, 'MatchUpdateResult').includes('nickname'));
  assert.ok(banned.test('minors_count') && banned.test('confirmed_at') && !banned.test('is_minor'));
});

test('MatchListItem — без получателя денег и без людей; в me — только позвавший вас', () => {
  const seen = new Set(['#/components/schemas/MatchMe']);
  const got = propertyNames(pub, { $ref: '#/components/schemas/MatchListItem' }, seen);
  assert.ok(got.includes('me') && got.includes('home_team'), 'обход дошёл до полей');
  const { invite, ...own } = S(pub, 'MatchMe').properties;
  assert.equal(refName(invite), 'MatchMeInvite');
  const mine = propertyNames(pub, { type: 'object', properties: own });
  for (const f of ['nickname', 'user_id']) assert.ok(!mine.includes(f), `MatchMe.${f}`);
  for (const f of ['payee', 'nickname', 'user_id']) assert.ok(!got.includes(f), f);
  assert.ok(namesOf(pub, 'Match').includes('payee'), 'проба: у карточки получатель есть');
});

test('Problem (R4): free_windows и limit — необязательные, одинаковы в обоих корнях', () => {
  for (const doc of [pub, adm]) {
    const p = S(doc, 'Problem');
    const w = p.properties.free_windows;
    assert.deepEqual([w.type, w.items.required], ['array', ['from', 'to']]);
    assert.deepEqual(
      [w.items.properties.from.format, w.items.properties.to.format],
      ['date-time', 'date-time'],
    );
    assert.match(w.description, /matches\.pitch_busy/);
    assert.equal(p.properties.limit.type, 'string');
    assert.match(p.properties.limit.description, /matches\.limit_reached/);
    for (const v of ['team_upcoming', 'creator_upcoming', 'team_day', 'team_drafts']) {
      assert.ok(p.properties.limit.description.includes(v), v);
    }
    for (const f of ['free_windows', 'limit']) assert.ok(!p.required.includes(f), f);
  }
  assert.deepEqual(S(pub, 'Problem'), S(adm, 'Problem'));
});

test('admin: поддержке под маской — без состава, вызовов и журнала; фильтры таблицы', () => {
  assert.ok(S(adm, 'AdminMatch').required.includes('can_moderate'));
  assert.equal(refName(S(adm, 'AdminMatch').properties.events.items), 'AuditRecord');
  assert.deepEqual(
    paramsOf(adm, admOps.get('listMatches'))
      .map((p) => p.name)
      .sort(),
    [
      'cancel_source',
      'city_id',
      'cursor',
      'date_from',
      'date_to',
      'limit',
      'pitch_conflict',
      'pitch_id',
      'status',
      'team_id',
    ],
  );
  const cancel = S(adm, 'AdminMatchCancelInput');
  assert.deepEqual([...cancel.required].sort(), ['edit_version', 'reason_code']);
  assert.equal(cancel.properties.note.maxLength, 200);
});

test('getMenuCounts (R27): четыре счётчика, null — нет права, count и more', () => {
  const s = S(adm, 'MenuCounts');
  const four = ['approvals', 'captain_applications', 'matches', 'pitches'];
  assert.deepEqual([...s.required].sort(), four);
  for (const f of four) {
    assert.equal(s.properties[f].nullable, true, f);
    assert.equal(refName(s.properties[f].allOf?.[0]), 'MenuCount', f);
  }
  assert.deepEqual([...S(adm, 'MenuCount').required].sort(), ['count', 'more']);
});

test('лента: фильтры §6.2; мои матчи — scope', () => {
  const names = (id) =>
    paramsOf(pub, pubOps.get(id))
      .filter((p) => p.in === 'query')
      .map((p) => p.name)
      .sort();
  assert.deepEqual(names('listCityMatches'), [
    'cursor',
    'date_from',
    'date_to',
    'daypart',
    'district_id',
    'fits_me',
    'format',
    'free',
    'has_slots',
    'limit',
    'max_price',
    'pitch_id',
    'skill',
    'surface',
  ]);
  assert.deepEqual(names('listMyMatches'), ['cursor', 'limit', 'scope']);
  const scope = paramsOf(pub, pubOps.get('listMyMatches')).find((p) => p.name === 'scope');
  assert.deepEqual(scope.schema.enum, ['upcoming', 'past']);
  const busy = paramsOf(pub, pubOps.get('getPitchBusy')).filter((p) => p.in === 'query');
  assert.deepEqual(busy.map((p) => [p.name, p.required]).sort(), [
    ['date', true],
    ['team_id', true],
  ]);
});

test('адрес /m/<slug>: 10 знаков [a-z0-9] — GET by-slug не пересекается с чтениями матча', () => {
  const slug = paramsOf(pub, pubOps.get('getMatchBySlug')).find((p) => p.name === 'slug');
  const re = new RegExp(slug.schema.pattern);
  assert.ok(re.test('k7m2x9qf4d'));
  const tails = operations(pub)
    .filter((o) => o.verb === 'get')
    .map((o) => /^\/v1\/matches\/\{matchId\}\/([a-z-]+)$/.exec(o.path)?.[1])
    .filter(Boolean);
  assert.ok(tails.includes('queue'));
  for (const t of tails) assert.ok(!re.test(t), `${t} подошло бы как slug`);
});
