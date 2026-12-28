// Контракт модуля teams (спека teams §6, §7.1–§7.2, §8; план teams 1, Task 2, R1, R4–R6, R13, R15, R19, R20; план
// teams 2, Task 2, R15, R17, R19): операции public (43) и admin (8), все построены — пути, тег, ответы, классы лимитов,
// коды, Idempotency-Key, кэш;
// ключевые схемы (без людей в превью, без возраста нигде, перечисления и их копии в admin). Проверяется собранный бандл.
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
const okSchema = (doc, op, status) =>
  refName(deref(doc, 'responses', op.responses[status])?.content?.['application/json']?.schema);
const header = (doc, op, status, name) =>
  deref(doc, 'headers', op.responses[status]?.headers?.[name]);

const PRIVATE = 'private, no-store';
const NO_STORE = 'no-store';
const PART2 = 'Ещё не построено (план teams-2): 501 http.not_implemented';
const V = 'validation.failed';
const t = (...names) => names.map((n) => (n.includes('.') ? n : `teams.${n}`)).sort();

// operationId → [метод, путь, статусы 2xx, схема ответа (null — без тела), класс лимита, коды]
const PUBLIC = {
  createTeam: [
    'post',
    '/v1/teams',
    ['201'],
    'Team',
    'team_write',
    t(
      'forbidden_role',
      'identity.restricted',
      'captain_elsewhere_in_city',
      'name_taken',
      'roster_limit_invalid',
      'feature_disabled',
      'consent_outdated',
      V,
    ),
  ],
  getTeam: ['get', '/v1/teams/{teamId}', ['200'], 'Team', undefined, t('not_found')],
  getTeamBySlug: ['get', '/v1/teams/by-slug/{slug}', ['200'], 'Team', undefined, t('not_found')],
  getTeamCaptainConsent: [
    'get',
    '/v1/teams/captain-consent',
    ['200'],
    'TeamCaptainConsent',
    undefined,
    [],
  ],
  updateTeam: [
    'put',
    '/v1/teams/{teamId}',
    ['200'],
    'TeamUpdateResult',
    'team_write',
    t(
      'not_found',
      'forbidden_role',
      'version_conflict',
      'roster_limit_invalid',
      'thresholds_too_soon',
      'team_not_active',
      V,
    ),
  ],
  renameTeam: [
    'post',
    '/v1/teams/{teamId}/rename',
    ['200'],
    'Team',
    'team_write',
    t(
      'not_found',
      'forbidden_role',
      'version_conflict',
      'name_taken',
      'rename_too_soon',
      'team_not_active',
      V,
    ),
  ],
  disbandTeam: [
    'post',
    '/v1/teams/{teamId}/disband',
    ['200'],
    'Team',
    'team_write',
    t('not_found', 'forbidden_role', 'version_conflict', 'team_not_active', V),
  ],
  listCityTeams: ['get', '/v1/cities/{cityId}/teams', ['200'], 'TeamSummaryPage', undefined, [V]],
  listMyTeams: ['get', '/v1/me/teams', ['200'], 'TeamSummaryList', undefined, []],
  listMyTeamHistory: ['get', '/v1/me/team-history', ['200'], 'TeamHistoryPage', undefined, [V]],
  getTeamMembers: [
    'get',
    '/v1/teams/{teamId}/members',
    ['200'],
    'TeamMembers',
    undefined,
    t('not_found'),
  ],
  setTeamCaptainVisibility: [
    'put',
    '/v1/teams/{teamId}/captain-visibility',
    ['200'],
    'Team',
    'team_write',
    t('not_found', 'forbidden_role', 'consent_outdated', 'team_not_active', V),
  ],
  updateTeamMember: [
    'put',
    '/v1/teams/{teamId}/members/{userId}',
    ['200'],
    'TeamMemberView',
    'team_manage',
    t('not_found', 'forbidden_role', 'shirt_number_taken', 'team_not_active', V),
  ],
  removeTeamMember: [
    'post',
    '/v1/teams/{teamId}/members/{userId}/remove',
    ['204'],
    null,
    'team_manage',
    t('not_found', 'forbidden_role', 'team_not_active', V),
  ],
  leaveTeam: [
    'post',
    '/v1/teams/{teamId}/leave',
    ['204'],
    null,
    'team_join',
    t('not_found', 'captain_cannot_leave'),
  ],
  setTeamViceCaptain: [
    'put',
    '/v1/teams/{teamId}/vice-captain',
    ['200'],
    'Team',
    'team_manage',
    t('not_found', 'forbidden_role', 'version_conflict', 'team_not_active', V),
  ],
  issueTeamInviteLink: [
    'post',
    '/v1/teams/{teamId}/invite-link',
    ['201'],
    'TeamInviteLink',
    'team_invite',
    t('not_found', 'forbidden_role', 'team_not_active', V),
  ],
  getTeamInviteLink: [
    'get',
    '/v1/teams/{teamId}/invite-link',
    ['200'],
    'TeamInviteLink',
    undefined,
    t('not_found', 'forbidden_role', 'invite_invalid'),
  ],
  revokeTeamInviteLink: [
    'delete',
    '/v1/teams/{teamId}/invite-link',
    ['204'],
    null,
    'team_invite',
    t('not_found', 'forbidden_role'),
  ],
  previewTeamInvite: [
    'get',
    '/v1/team-invites/preview',
    ['200'],
    'TeamInvitePreview',
    'team_invite_preview',
    t('invite_invalid', V),
  ],
  joinTeamByInvite: [
    'post',
    '/v1/team-invites/join',
    ['200', '201'],
    'TeamJoinOutcome',
    'team_join',
    t(
      'invite_invalid',
      'join_ineligible',
      'roster_full',
      'request_cooldown',
      'feature_disabled',
      'team_not_active',
      V,
    ),
  ],
  inviteToTeam: [
    'post',
    '/v1/teams/{teamId}/invitations',
    ['200', '201'],
    'TeamJoinOutcome',
    'team_invite',
    t(
      'not_found',
      'forbidden_role',
      'player_not_found',
      'already_member',
      'invite_cooldown',
      'team_not_active',
      'join_ineligible',
      'roster_full',
      'feature_disabled',
      V,
    ),
  ],
  listTeamInvitations: [
    'get',
    '/v1/teams/{teamId}/invitations',
    ['200'],
    'TeamInvitationPage',
    undefined,
    t('not_found', 'forbidden_role', V),
  ],
  cancelTeamInvitation: [
    'post',
    '/v1/team-invitations/{invitationId}/cancel',
    ['200'],
    'TeamInvitation',
    'team_invite',
    t('not_found', 'forbidden_role', 'request_closed'),
  ],
  listMyTeamInvitations: [
    'get',
    '/v1/me/team-invitations',
    ['200'],
    'TeamInvitationPage',
    undefined,
    [V],
  ],
  acceptTeamInvitation: [
    'post',
    '/v1/team-invitations/{invitationId}/accept',
    ['200'],
    'TeamMembership',
    'team_join',
    t('not_found', 'request_closed', 'join_ineligible', 'roster_full', 'feature_disabled'),
  ],
  declineTeamInvitation: [
    'post',
    '/v1/team-invitations/{invitationId}/decline',
    ['200'],
    'TeamInvitation',
    'team_join',
    t('not_found', 'request_closed'),
  ],
  requestToJoinTeam: [
    'post',
    '/v1/teams/{teamId}/join-requests',
    ['200', '201'],
    'TeamJoinOutcome',
    'team_join',
    t(
      'not_found',
      'join_ineligible',
      'already_member',
      'request_cooldown',
      'team_not_active',
      'roster_full',
      'feature_disabled',
      V,
    ),
  ],
  listTeamJoinRequests: [
    'get',
    '/v1/teams/{teamId}/join-requests',
    ['200'],
    'TeamJoinRequestPage',
    undefined,
    t('not_found', 'forbidden_role', V),
  ],
  acceptTeamJoinRequest: [
    'post',
    '/v1/team-join-requests/{requestId}/accept',
    ['200'],
    'TeamMembership',
    'team_manage',
    t(
      'not_found',
      'forbidden_role',
      'request_closed',
      'join_ineligible',
      'roster_full',
      'feature_disabled',
    ),
  ],
  declineTeamJoinRequest: [
    'post',
    '/v1/team-join-requests/{requestId}/decline',
    ['200'],
    'TeamJoinRequest',
    'team_manage',
    t('not_found', 'forbidden_role', 'request_closed', V),
  ],
  listMyTeamJoinRequests: [
    'get',
    '/v1/me/team-join-requests',
    ['200'],
    'TeamJoinRequestPage',
    undefined,
    [V],
  ],
  withdrawTeamJoinRequest: [
    'post',
    '/v1/team-join-requests/{requestId}/withdraw',
    ['200'],
    'TeamJoinRequest',
    'team_join',
    t('not_found', 'request_closed'),
  ],
  // часть 2 (план teams-2): капитанство, «капитан пропал», смена города
  startCaptaincyTransfer: [
    'post',
    '/v1/teams/{teamId}/captaincy-transfers',
    ['201'],
    'CaptaincyTransfer',
    'team_write',
    t('not_found', 'forbidden_role', 'transfer_exists', 'team_not_active', V),
  ],
  cancelCaptaincyTransfer: [
    'post',
    '/v1/captaincy-transfers/{transferId}/cancel',
    ['200'],
    'CaptaincyTransfer',
    'team_write',
    t('not_found', 'forbidden_role', 'transfer_closed'),
  ],
  acceptCaptaincyTransfer: [
    'post',
    '/v1/captaincy-transfers/{transferId}/accept',
    ['200'],
    'CaptaincyTransfer',
    'team_join',
    t('not_found', 'transfer_closed', 'handover_ineligible', 'consent_outdated', V),
  ],
  declineCaptaincyTransfer: [
    'post',
    '/v1/captaincy-transfers/{transferId}/decline',
    ['200'],
    'CaptaincyTransfer',
    'team_join',
    t('not_found', 'transfer_closed'),
  ],
  getTeamCaptaincy: [
    'get',
    '/v1/teams/{teamId}/captaincy',
    ['200'],
    'TeamCaptaincy',
    undefined,
    t('not_found', 'forbidden_role'),
  ],
  claimTeamCaptaincy: [
    'post',
    '/v1/teams/{teamId}/captaincy-claims',
    ['201'],
    'TeamCaptaincyClaim',
    'team_write',
    t('not_found', 'forbidden_role', 'claim_not_allowed', 'claim_exists', 'consent_outdated', V),
  ],
  withdrawTeamCaptaincyClaim: [
    'post',
    '/v1/team-captaincy-claims/{claimId}/withdraw',
    ['200'],
    'TeamCaptaincyClaim',
    'team_write',
    t('not_found', 'request_closed'),
  ],
  resumeTeam: [
    'post',
    '/v1/teams/{teamId}/resume',
    ['200'],
    'Team',
    'team_write',
    t('not_found', 'forbidden_role', 'team_not_active'),
  ],
  previewCityChange: [
    'get',
    '/v1/me/city-change-preview',
    ['200'],
    'CityChangePreview',
    undefined,
    [V],
  ],
  changeMyCity: [
    'patch',
    '/v1/me/city',
    ['200'],
    'Me',
    'team_write',
    t('city_change_needs_choices', 'choice_unavailable', V),
  ],
};

const pubOps = opsOf(pub);

test('public: операции тега teams — ровно 43, все построены (спека §6.2; план teams 2)', () => {
  const tagged = operations(pub).filter((o) => o.op.tags?.includes('teams'));
  assert.equal(Object.keys(PUBLIC).length, 43);
  assert.deepEqual(tagged.map((o) => o.op.operationId).sort(), Object.keys(PUBLIC).sort());
  assert.ok(pub.tags.find((x) => x.name === 'teams')?.description, 'тег teams в корне public');
});

for (const [id, [verb, path, statuses, ok, rate, codes]] of Object.entries(PUBLIC)) {
  test(`public ${id}: ${verb.toUpperCase()} ${path}`, () => {
    const o = pubOps.get(id);
    assert.ok(o, `нет операции ${id}`);
    assert.equal(o.verb, verb);
    assert.equal(o.path, path);
    assert.deepEqual(o.op.tags, ['teams']);
    assert.deepEqual([...o.op['x-error-codes']].sort(), codes, `${id}: x-error-codes`);
    assert.deepEqual(okStatus(o.op).sort(), statuses, `${id}: статусы`);
    const cache = ['issueTeamInviteLink', 'getTeamInviteLink'].includes(id) ? NO_STORE : PRIVATE;
    for (const s of statuses) {
      assert.equal(okSchema(pub, o.op, s) ?? null, ok, `${id} ${s}: схема`);
      const cc = header(pub, o.op, s, 'Cache-Control');
      if (ok === null) assert.equal(cc, undefined, `${id} ${s}: без тела — без Cache-Control`);
      else {
        assert.equal(cc?.example, cache, `${id} ${s}: Cache-Control`);
        assert.equal(cc.required, true, `${id} ${s}: Cache-Control обязателен`);
      }
    }
    assert.equal(o.op['x-rate-limit'], rate, `${id}: класс лимита`);
    const key = paramsOf(pub, o).some((p) => p.name === 'Idempotency-Key' && p.required);
    assert.equal(key, verb !== 'get', `${id}: Idempotency-Key у мутаций`);
    if (id === 'previewTeamInvite') assert.deepEqual(o.op.security, [], `${id}: анонимно`);
    else assert.equal(o.op.security, undefined, `${id}: с сессией игрока`);
    assert.ok(!o.op.description.startsWith(PART2), `${id}: пометки «Ещё не построено» нет`);
  });
}

test('public createTeam: 201 с Location /v1/teams/{id}', () => {
  const loc = header(pub, pubOps.get('createTeam').op, '201', 'Location');
  assert.equal(loc?.required, true);
  assert.match(loc.example, /^\/v1\/teams\/[0-9a-f-]{36}$/);
});

test('public previewTeamInvite (Р56): код только заголовком X-WF-Invite-Code, без code в пути и query', () => {
  const o = pubOps.get('previewTeamInvite');
  const params = paramsOf(pub, o);
  const h = params.find((p) => p.name === 'X-WF-Invite-Code');
  assert.equal(h?.in, 'header');
  assert.equal(h.required, true);
  for (const p of params) {
    assert.ok(!['path', 'query'].includes(p.in), `параметр ${p.name} в ${p.in}`);
    assert.notEqual(p.name.toLowerCase(), 'code', 'параметр code');
  }
  assert.ok(!o.path.includes('{'), 'параметр в пути');
});

test('public joinTeamByInvite: код в теле — 22 знака base64url', () => {
  const o = pubOps.get('joinTeamByInvite');
  assert.equal(refName(o.op.requestBody.content['application/json'].schema), 'TeamJoinByInvite');
  const s = pub.components.schemas.TeamJoinByInvite;
  assert.deepEqual(s.required, ['code']);
  const re = new RegExp(s.properties.code.pattern);
  assert.ok(re.test('Qm9vdHN0cmFwLWNvZGUtMQ'), 'годный код');
  for (const bad of [
    'Qm9vdHN0cmFwLWNvZGUtM',
    'Qm9vdHN0cmFwLWNvZGUtMQx',
    'Qm9vdHN0cmFwLWNvZGUt==',
    'Qm9v+HN0cmFwLWNvZGUtMQ',
  ])
    assert.ok(!re.test(bad), `негодный код ${bad}`);
  assert.equal(s.properties.message.maxLength, 200);
  for (const id of ['joinTeamByInvite', 'inviteToTeam', 'requestToJoinTeam']) {
    assert.match(pubOps.get(id).op.description, /Р55/, `${id}: Р55`);
  }
});

test('public issueTeamInviteLink (Р56, R20): x-idempotency no-store, 409 replay_unavailable в описании', () => {
  const op = pubOps.get('issueTeamInviteLink').op;
  assert.equal(op['x-idempotency'], 'no-store');
  assert.match(op.description, /409 idempotency\.replay_unavailable/);
  assert.equal(pubOps.get('getTeamInviteLink').op['x-idempotency'], undefined);
});

test('public адрес ссылки (решение пользователя 14.12): код во фрагменте #invite=, не в query', () => {
  const url = pub.components.schemas.TeamInviteLink.properties.url;
  assert.match(url.example, /\/t\/[a-z0-9-]+#invite=[A-Za-z0-9_-]{22}$/);
  assert.match(url.description, /#invite=/);
  assert.match(url.description, /фрагмент/);
  const preview = pubOps.get('previewTeamInvite');
  const h = paramsOf(pub, preview).find((p) => p.name === 'X-WF-Invite-Code');
  for (const text of [preview.op.description, h.description, url.description]) {
    assert.doesNotMatch(text, /\?invite=/);
  }
  assert.match(preview.op.description, /#invite=/);
});

test('public joinTeamByInvite: пауза команды — 409 teams.team_not_active в описании', () => {
  assert.match(pubOps.get('joinTeamByInvite').op.description, /409 `teams\.team_not_active`/);
});

test('public decided_at (R3, решение контроллера m1): у истёкшего — expires_at, null — только у открытого', () => {
  for (const name of ['TeamInvitation', 'TeamJoinRequest']) {
    const d = pub.components.schemas[name].properties.decided_at.description;
    assert.match(d, /expires_at/, name);
    assert.doesNotMatch(d, /истекл/, `${name}: null у истёкшего`);
  }
});

test('public Accept-Language (R6): язык текста согласия — у создания и выбора о показе ника', () => {
  for (const id of ['createTeam', 'setTeamCaptainVisibility']) {
    const p = paramsOf(pub, pubOps.get(id)).find((x) => x.name === 'Accept-Language');
    assert.equal(p?.in, 'header', id);
    assert.equal(p.required, false, id);
    assert.match(p.description, /согласи/, id);
  }
});

test('public: коды с полями Problem названы в описании операции', () => {
  const want = {
    'teams.join_ineligible': ['joinTeamByInvite', 'acceptTeamInvitation', 'requestToJoinTeam'],
    'teams.rename_too_soon': ['renameTeam'],
    'teams.invite_cooldown': ['inviteToTeam'],
    'teams.request_cooldown': ['requestToJoinTeam'],
    'teams.thresholds_too_soon': ['updateTeam'],
  };
  for (const [code, ids] of Object.entries(want)) {
    const field = code === 'teams.join_ineligible' ? 'reasons' : 'available_at';
    for (const id of ids) {
      const d = pubOps.get(id).op.description;
      assert.ok(
        d.includes(code.slice('teams.'.length)) && d.includes(field),
        `${id}: ${code} и ${field}`,
      );
    }
  }
});

test('public teams.feature_disabled (R7) — ровно у создания и вступления', () => {
  const marked = Object.entries(PUBLIC)
    .filter(([, r]) => r[5].includes('teams.feature_disabled'))
    .map(([id]) => id)
    .sort();
  assert.deepEqual(marked, [
    'acceptTeamInvitation',
    'acceptTeamJoinRequest',
    'createTeam',
    'inviteToTeam',
    'joinTeamByInvite',
    'requestToJoinTeam',
  ]);
});

test('public getTeamCaptainConsent (R6): bearer, private, поля current_version и url; Team.captain_consent', () => {
  const s = pub.components.schemas.TeamCaptainConsent;
  assert.deepEqual(Object.keys(s.properties).sort(), ['current_version', 'url']);
  assert.deepEqual([...s.required].sort(), ['current_version', 'url']);
  assert.equal(s.properties.url.nullable, true);
  const team = pub.components.schemas.Team;
  const cc = team.properties.captain_consent;
  assert.ok(cc.description, 'Team.captain_consent описан');
  assert.equal(cc.nullable, true);
  assert.equal(refName(cc.allOf?.[0]), 'TeamCaptainConsent');
});

const TEAM_FIELDS = [
  'active_count',
  'archive_reason',
  'archived_at',
  'captain',
  'captain_consent',
  'captain_visibility_needed',
  'city',
  'colors',
  'created_at',
  'description',
  'display_name',
  'id',
  'max_age',
  'min_age',
  'my_role',
  'name',
  'over_limit',
  'pause_reason',
  'primary_format',
  'recruiting',
  'rename_available_at',
  'roster_limit',
  'slug',
  'status',
  'thresholds_available_at',
  'version',
];

test('public Team, TeamSummary, TeamPreview — поля §3.2–§3.14', () => {
  const team = pub.components.schemas.Team;
  assert.deepEqual(Object.keys(team.properties).sort(), TEAM_FIELDS);
  assert.deepEqual([...team.required].sort(), TEAM_FIELDS);
  assert.equal(refName(team.properties.primary_format), 'MatchFormat');
  assert.equal(refName(team.properties.captain), 'TeamMemberView');
  const summary = pub.components.schemas.TeamSummary;
  const noSummary = ['captain', 'description', 'my_role'];
  assert.deepEqual(
    Object.keys(summary.properties).sort(),
    TEAM_FIELDS.filter((f) => !noSummary.includes(f)),
  );
  assert.deepEqual(Object.keys(pub.components.schemas.TeamPreview.properties).sort(), [
    'active_count',
    'city_name',
    'display_name',
    'max_age',
    'min_age',
    'name',
    'primary_format',
  ]);
  const view = pub.components.schemas.TeamMemberView;
  assert.deepEqual([...view.required].sort(), ['hidden', 'role']);
  assert.deepEqual(Object.keys(view.properties).sort(), [
    'hidden',
    'joined_at',
    'nickname',
    'organizer',
    'position',
    'role',
    'shirt_number',
    'user_id',
  ]);
  assert.deepEqual([...pub.components.schemas.TeamMembers.required].sort(), [
    'captain',
    'hidden_count',
    'members',
  ]);
  for (const page of [
    'TeamSummaryPage',
    'TeamHistoryPage',
    'TeamInvitationPage',
    'TeamJoinRequestPage',
  ]) {
    assert.deepEqual(pub.components.schemas[page].required, ['items', 'next_cursor'], page);
  }
});

test('public тела (R4): правка без трёх состояний — все поля обязательны, null — очистить', () => {
  const s = (n) => pub.components.schemas[n];
  const upd = s('TeamUpdate');
  assert.equal(upd.additionalProperties, false);
  assert.deepEqual([...upd.required].sort(), [
    'colors',
    'description',
    'max_age',
    'min_age',
    'primary_format',
    'roster_limit',
    'version',
  ]);
  for (const f of ['colors', 'description', 'max_age', 'min_age']) {
    assert.equal(upd.properties[f].nullable, true, `TeamUpdate.${f}: nullable`);
  }
  const member = s('TeamMemberUpdate');
  assert.deepEqual([...member.required].sort(), ['position', 'shirt_number']);
  assert.equal(member.properties.shirt_number.minimum, 1);
  assert.equal(member.properties.shirt_number.maximum, 99);
  assert.deepEqual([...s('TeamUpdateResult').required].sort(), ['no_longer_eligible', 'team']);
  assert.deepEqual([...s('TeamViceInput').required].sort(), ['user_id', 'version']);
  assert.equal(s('TeamViceInput').properties.user_id.nullable, true);
  assert.deepEqual([...s('TeamDisband').required].sort(), ['confirm_name', 'version']);
  assert.deepEqual([...s('TeamRename').required].sort(), ['name', 'version']);
  const create = s('TeamCreate');
  assert.deepEqual([...create.required].sort(), ['name', 'primary_format', 'roster_limit']);
  assert.equal(create.properties.name.minLength, 2);
  assert.equal(create.properties.name.maxLength, 40);
  assert.equal(create.properties.description.maxLength, 300);
  assert.equal(refName(create.properties.captain_visibility), 'TeamCaptainVisibility');
  assert.deepEqual([...s('TeamCaptainVisibility').required].sort(), ['text_version', 'visible']);
  assert.deepEqual(s('TeamCaptainVisibilityInput').required, ['visible']);
  const outcome = s('TeamJoinOutcome');
  assert.deepEqual(outcome.required, ['outcome']);
  assert.equal(outcome.oneOf, undefined, 'R11: «ровно одно из» — без oneOf');
});

// Обход схемы с разыменованием $ref: имена свойств на любой глубине.
function propertyNames(doc, schema, seen = new Set()) {
  if (!schema || typeof schema !== 'object') return [];
  if (schema.$ref) {
    const name = refName(schema);
    if (seen.has(name)) return [];
    seen.add(name);
    return propertyNames(doc, doc.components.schemas[name], seen);
  }
  const out = [];
  for (const part of [...(schema.allOf ?? []), ...(schema.oneOf ?? []), ...(schema.anyOf ?? [])]) {
    out.push(...propertyNames(doc, part, seen));
  }
  for (const [k, v] of Object.entries(schema.properties ?? {})) {
    out.push(k, ...propertyNames(doc, v, seen));
  }
  if (schema.items) out.push(...propertyNames(doc, schema.items, seen));
  return out;
}
const names = (doc, n) => propertyNames(doc, { $ref: `#/components/schemas/${n}` });

test('public превью гостю (§3.4, П2): TeamPreview и TeamInvitePreview без людей ни на какой глубине', () => {
  for (const n of ['TeamPreview', 'TeamInvitePreview']) {
    const got = names(pub, n);
    assert.ok(got.includes('active_count'), `${n}: обход дошёл до полей`);
    for (const f of ['user_id', 'nickname', 'captain']) assert.ok(!got.includes(f), `${n}: ${f}`);
  }
  // проба обхода: человек глубже — ловится
  assert.ok(names(pub, 'TeamJoinOutcome').includes('nickname'));
});

// Раунд 1 ревью Task 2 (I1, m3, m4, решения контроллера по Р45 и §3.15).
test('public fits_age (Р27, §3.6, §10.2, ревью I1): у любой заявки, поданной самим игроком, — и по ссылке', () => {
  const d = pub.components.schemas.TeamJoinRequest.properties.fits_age.description;
  assert.doesNotMatch(d, /source request/);
  assert.match(d, /link/);
  assert.doesNotMatch(pubOps.get('listTeamJoinRequests').op.description, /source request/);
});

test('public text_version (R6, ревью m3): обязательна, когда пишется строка журнала, при любом visible', () => {
  assert.deepEqual(pub.components.schemas.TeamCaptainVisibilityInput.required, ['visible']);
  for (const d of [
    pubOps.get('setTeamCaptainVisibility').op.description,
    pub.components.schemas.TeamCaptainVisibilityInput.properties.text_version.description,
    pub.components.schemas.TeamCreate.description,
  ]) {
    assert.match(d, /при любом visible/, d);
    assert.match(d, /игнорир/, d);
  }
  assert.match(
    pubOps.get('setTeamCaptainVisibility').op.description,
    /`body\.text_version`[^.]*`required`/,
  );
});

test('public joinTeamByInvite (Р55, ревью m4): своя открытая заявка — 200 с ней, как у requestToJoinTeam', () => {
  for (const id of ['joinTeamByInvite', 'requestToJoinTeam']) {
    assert.match(
      pubOps.get(id).op.description,
      /ваша открытая заявка[^.]*`200`, `outcome: request`/,
      id,
    );
  }
});

test('public organizer (Р45, П6, решение контроллера): подпись видна и у скрытого капитана', () => {
  const view = pub.components.schemas.TeamMemberView;
  assert.match(view.properties.organizer.description, /hidden: true/);
  assert.match(view.properties.hidden.description, /organizer/);
  assert.doesNotMatch(view.description, /только с ролью/);
});

test('public account_restricted (§3.15, решение контроллера): капитану и вице — никогда', () => {
  assert.match(
    pub.components.schemas.TeamJoinIneligibility.description,
    /account_restricted[^;]*только самому игроку/,
  );
  for (const id of ['acceptTeamJoinRequest', 'declineTeamJoinRequest', 'cancelTeamInvitation']) {
    assert.match(
      pubOps.get(id).op.description,
      /заблокирован или в периоде удаления[^.]*404 `teams\.not_found`/,
      id,
    );
  }
  for (const id of ['acceptTeamJoinRequest', 'inviteToTeam']) {
    assert.match(pubOps.get(id).op.description, /без `account_restricted`/, id);
  }
  for (const id of ['listTeamJoinRequests', 'listTeamInvitations']) {
    assert.match(
      pubOps.get(id).op.description,
      /заблокирован или в периоде удаления[^.]*не видны/,
      id,
    );
  }
  for (const id of ['joinTeamByInvite', 'requestToJoinTeam', 'acceptTeamInvitation']) {
    assert.match(pubOps.get(id).op.description, /account_restricted/, id);
  }
});

const MODULE_SCHEMA = /^(Admin)?(Team|Captaincy|CityChange)/;
test('ни одна схема модуля не несёт birth_date и age_years (§1.4, §3.15)', () => {
  for (const doc of [pub, adm]) {
    const module = Object.keys(doc.components.schemas).filter((n) => MODULE_SCHEMA.test(n));
    assert.ok(module.length > 20, 'схем модуля мало — страж вхолостую');
    for (const n of module) {
      const got = names(doc, n);
      for (const f of ['birth_date', 'age_years', 'age']) assert.ok(!got.includes(f), `${n}: ${f}`);
    }
  }
  // проба: схема с датой рождения ловится
  assert.ok(
    names(pub, 'Me').includes('birth_date') || names(pub, 'SignupRequest').includes('birth_date'),
  );
});

test('public changeMyCity отдаёт Me identity ссылкой, а не копией', () => {
  const op = pubOps.get('changeMyCity').op;
  assert.equal(okSchema(pub, op, '200'), 'Me');
  assert.equal(refName(op.requestBody.content['application/json'].schema), 'CityChangeInput');
  const preview = pubOps.get('previewCityChange');
  const p = paramsOf(pub, preview).find((x) => x.name === 'city_id');
  assert.equal(p?.in, 'query');
  assert.equal(p.required, true);
});

test('public listCityTeams: фильтры формата, возраста, набора, курсор и limit', () => {
  const o = pubOps.get('listCityTeams');
  const p = Object.fromEntries(paramsOf(pub, o).map((x) => [x.name, x]));
  assert.deepEqual(Object.keys(p).sort(), [
    'cityId',
    'cursor',
    'fits_my_age',
    'format',
    'limit',
    'recruiting',
  ]);
  assert.equal(refName(p.format.schema), 'MatchFormat');
  assert.match(o.op.description, /R19/);
});

const ENUMS = {
  TeamColor: [
    'black',
    'blue',
    'green',
    'grey',
    'maroon',
    'navy',
    'orange',
    'purple',
    'red',
    'sky',
    'white',
    'yellow',
  ],
  TeamStatus: ['active', 'archived', 'paused'],
  TeamPauseReason: ['captain_away', 'captain_banned', 'captain_deleted', 'captain_permit_revoked'],
  TeamArchiveReason: ['abandoned', 'disbanded', 'moderator'],
  TeamRole: ['captain', 'member', 'vice'],
  TeamInviteMode: ['direct', 'request'],
  TeamJoinPath: ['create', 'invite', 'link', 'request'],
  TeamJoinIneligibility: [
    'account_restricted',
    'age_unknown',
    'profile_incomplete',
    'too_old',
    'too_young',
  ],
  TeamLeaveReason: [
    'account_deleted',
    'removed',
    'self',
    'team_abandoned',
    'team_archived',
    'team_disbanded',
  ],
  TeamRemoveReason: ['conduct', 'inactive', 'other', 'roster_change'],
  TeamDeclineReason: ['not_a_fit', 'other', 'roster_full'],
  TeamModerationReason: [
    'advertising',
    'impersonation',
    'inactive',
    'offensive',
    'other',
    'personal_data',
  ],
  TeamRequestStatus: ['accepted', 'cancelled', 'declined', 'expired', 'pending', 'withdrawn'],
  TeamRequestSource: ['link', 'request'],
  TeamMemberStatus: ['active', 'left', 'removed'],
  TeamJoinOutcomeKind: ['invitation', 'member', 'request'],
  CaptaincyTransferStatus: [
    'accepted',
    'awaiting_permit',
    'cancelled',
    'declined',
    'expired',
    'failed',
    'pending',
    'rejected',
  ],
  TeamCaptaincyClaimBasis: ['captain_inactive', 'team_paused'],
  TeamCaptaincyClaimStatus: ['approved', 'pending', 'rejected', 'withdrawn'],
  // captain_inactive — только основание (TeamCaptaincyClaimBasis, вычисляет сервер), не причина заявителя (ревью m5)
  TeamCaptaincyClaimReason: ['captain_unreachable', 'other', 'team_stalled'],
  TeamCaptaincyChoice: ['pause', 'stay_remote', 'transfer_to_vice'],
};
// копии public в admin под теми же именами — те, что нужны схемам admin
const ADMIN_COPIES = [
  'TeamColor',
  'TeamStatus',
  'TeamPauseReason',
  'TeamArchiveReason',
  'TeamRole',
  'TeamModerationReason',
  'TeamCaptaincyClaimBasis',
  'TeamCaptaincyClaimStatus',
  'TeamCaptaincyClaimReason',
];
const ADMIN_ONLY = {
  TeamCaptaincyClaimRejectReason: ['captain_active', 'insufficient_info', 'not_eligible', 'other'],
};

test('перечисления модуля — открытые, значения по спеке и R13; копии admin равны public', () => {
  for (const [name, values] of Object.entries(ENUMS)) {
    const s = pub.components.schemas[name];
    assert.ok(s, `public: нет ${name}`);
    assert.deepEqual([...s.enum].sort(), values, name);
    assert.equal(s['x-extensible-enum'], true, name);
  }
  for (const name of ADMIN_COPIES) {
    assert.deepEqual(adm.components.schemas[name], pub.components.schemas[name], `${name}: копия`);
  }
  for (const [name, values] of Object.entries(ADMIN_ONLY)) {
    assert.deepEqual([...adm.components.schemas[name].enum].sort(), values, name);
    assert.equal(adm.components.schemas[name]['x-extensible-enum'], true, name);
  }
});

test('MatchFormat в модуле не продублирован — поля ссылаются на корневой', () => {
  const formats = JSON.stringify(['5x5', '6x6', '7x7', '8x8', '9x9', '11x11']);
  for (const doc of [pub, adm]) {
    for (const [n, s] of Object.entries(doc.components.schemas)) {
      if (n === 'MatchFormat') continue;
      assert.notEqual(JSON.stringify(s.enum), formats, `${n}: копия MatchFormat`);
    }
  }
  for (const n of ['Team', 'TeamSummary', 'TeamPreview', 'TeamCreate', 'TeamUpdate']) {
    assert.equal(refName(pub.components.schemas[n].properties.primary_format), 'MatchFormat', n);
  }
  for (const n of ['AdminTeam', 'AdminTeamSummary']) {
    assert.equal(refName(adm.components.schemas[n].properties.primary_format), 'MatchFormat', n);
  }
});

const READ = 'teams.teams.read';
const MOD = 'teams.teams.moderate';
const DECIDE = 'teams.captaincy.decide';
// operationId → [метод, путь, x-permission, схема ответа, коды]
const ADMIN = {
  listTeams: ['get', '/v1/teams', READ, 'AdminTeamPage', [V]],
  getTeam: ['get', '/v1/teams/{teamId}', READ, 'AdminTeam', t('not_found')],
  clearTeamDescription: [
    'post',
    '/v1/teams/{teamId}/clear-description',
    MOD,
    'AdminTeam',
    t('not_found', 'self_action', 'version_conflict', V),
  ],
  forceRenameTeam: [
    'post',
    '/v1/teams/{teamId}/force-rename',
    MOD,
    'AdminTeam',
    t('not_found', 'self_action', 'version_conflict', 'name_taken', V),
  ],
  archiveTeam: [
    'post',
    '/v1/teams/{teamId}/archive',
    MOD,
    'AdminTeam',
    t('not_found', 'self_action', 'version_conflict', V),
  ],
  listCaptaincyClaims: ['get', '/v1/captaincy-claims', READ, 'AdminCaptaincyClaimPage', [V]],
  approveCaptaincyClaim: [
    'post',
    '/v1/captaincy-claims/{claimId}/approve',
    DECIDE,
    'AdminCaptaincyClaim',
    t('not_found', 'request_closed', 'self_action', 'transfer_exists'),
  ],
  rejectCaptaincyClaim: [
    'post',
    '/v1/captaincy-claims/{claimId}/reject',
    DECIDE,
    'AdminCaptaincyClaim',
    t('not_found', 'request_closed', 'self_action', V),
  ],
};

const admOps = opsOf(adm);

test('admin: операции тега teams — ровно спека §7.2 (8), все построены', () => {
  const tagged = operations(adm).filter((o) => o.op.tags?.includes('teams'));
  assert.equal(Object.keys(ADMIN).length, 8);
  assert.deepEqual(tagged.map((o) => o.op.operationId).sort(), Object.keys(ADMIN).sort());
  assert.ok(adm.tags.find((x) => x.name === 'teams')?.description, 'тег teams в корне admin');
});

for (const [id, [verb, path, perm, ok, codes]] of Object.entries(ADMIN)) {
  test(`admin ${id}: ${verb.toUpperCase()} ${path}, ${perm}`, () => {
    const o = admOps.get(id);
    assert.ok(o, `нет операции ${id}`);
    assert.equal(o.verb, verb);
    assert.equal(o.path, path);
    assert.deepEqual(o.op.tags, ['teams']);
    assert.equal(o.op['x-permission'], perm);
    assert.deepEqual([...o.op['x-error-codes']].sort(), codes, `${id}: x-error-codes`);
    assert.deepEqual(okStatus(o.op), ['200']);
    assert.equal(okSchema(adm, o.op, '200'), ok);
    assert.equal(
      header(adm, o.op, '200', 'Cache-Control')?.example,
      PRIVATE,
      `${id}: Cache-Control`,
    );
    assert.equal(o.op['x-rate-limit'], undefined, `${id}: класс default admin-api`);
    const hdr = paramsOf(adm, o)
      .filter((p) => p.in === 'header' && p.required)
      .map((p) => p.name)
      .sort();
    assert.deepEqual(hdr, verb === 'get' ? [] : ['Idempotency-Key', 'X-WF-Admin'], id);
    assert.ok(!o.op.description.startsWith(PART2), `${id}: пометки «Ещё не построено» нет`);
  });
}

test('admin: на GET — только право чтения', () => {
  for (const [id, [verb, , perm]] of Object.entries(ADMIN)) {
    if (verb === 'get') assert.match(perm, /\.read$/, id);
  }
});

test('admin listTeams: city_id, q, status, курсор, limit ≤ 100', () => {
  const p = Object.fromEntries(paramsOf(adm, admOps.get('listTeams')).map((x) => [x.name, x]));
  assert.deepEqual(Object.keys(p).sort(), ['city_id', 'cursor', 'limit', 'q', 'status']);
  assert.equal(p.limit.schema.maximum, 100);
  assert.equal(refName(p.status.schema), 'TeamStatus');
});

test('admin listCaptaincyClaims (R17): city_id, status, team_id (uuid, не обязателен), курсор, limit', () => {
  const p = Object.fromEntries(
    paramsOf(adm, admOps.get('listCaptaincyClaims')).map((x) => [x.name, x]),
  );
  assert.deepEqual(Object.keys(p).sort(), ['city_id', 'cursor', 'limit', 'status', 'team_id']);
  assert.equal(p.team_id.in, 'query');
  assert.equal(p.team_id.required, false);
  assert.equal(p.team_id.schema.format, 'uuid');
  assert.match(p.team_id.example, /^[0-9a-f-]{36}$/);
  assert.match(p.team_id.description, /карточка команды/);
  const d = admOps.get('listCaptaincyClaims').op.description;
  const flat = d.replace(/\s+/g, ' ');
  assert.match(
    flat,
    /ожидающие \(`pending`\) — старые первыми; решённые — по `decided_at`, новые первыми/,
  );
  assert.match(flat, /`city_id` или `team_id` вне ваших городов — пустая страница/);
});

test('public CaptaincyTransfer.failure_code (R15): описание называет все 6 кодов', () => {
  const d = pub.components.schemas.CaptaincyTransfer.properties.failure_code.description;
  for (const c of [
    'application_withdrawn',
    'not_member',
    'captain_elsewhere_in_city',
    'banned',
    'restricted',
    'no_permit',
  ]) {
    assert.ok(d.includes(c), c);
  }
});

test('public changeMyCity (R19): 422 по body.captaincy_choices и 409 без списка — перечитать preview', () => {
  const d = pubOps.get('changeMyCity').op.description;
  assert.match(d, /422 `validation\.failed` по `body\.captaincy_choices`/);
  assert.match(
    d,
    /city_change_needs_choices` — [^\n]*\n[^\n]*без списка команд — перечитайте `previewCityChange`/,
  );
  assert.match(d, /Тот же город — `200` без изменений, ответы не нужны/);
});

test('admin AdminTeam (R16): состав без возраста, история slug, счётчики; тела решений с причиной', () => {
  const s = (n) => adm.components.schemas[n];
  const team = s('AdminTeam');
  for (const f of [
    'captain',
    'members',
    'slug_history',
    'open_requests',
    'open_invitations',
    'link_active',
    'can_moderate',
    'version',
  ]) {
    assert.ok(team.required.includes(f), `AdminTeam.${f}`);
  }
  for (const f of ['my_role', 'over_limit', 'captain_visibility_needed', 'captain_consent']) {
    assert.equal(team.properties[f], undefined, `AdminTeam.${f}`);
  }
  assert.deepEqual(Object.keys(s('AdminTeamCaptain').properties).sort(), [
    'deleted',
    'nickname',
    'user_id',
  ]);
  assert.deepEqual(Object.keys(s('AdminTeamMember').properties).sort(), [
    'hidden',
    'joined_at',
    'nickname',
    'position',
    'role',
    'shirt_number',
    'user_id',
  ]);
  assert.deepEqual(Object.keys(s('AdminTeamSlug').properties).sort(), ['created_at', 'slug']);
  assert.deepEqual(Object.keys(s('AdminTeamSummary').properties).sort(), [
    'active_count',
    'captain',
    'city_id',
    'city_name',
    'display_name',
    'id',
    'name',
    'primary_format',
    'status',
  ]);
  assert.deepEqual([...s('AdminTeamClearDescription').required].sort(), ['reason_code', 'version']);
  assert.deepEqual([...s('AdminTeamForceRename').required].sort(), [
    'name',
    'reason_code',
    'version',
  ]);
  assert.deepEqual([...s('AdminTeamArchive').required].sort(), ['reason_code', 'version']);
  for (const n of ['AdminTeamClearDescription', 'AdminTeamForceRename', 'AdminTeamArchive']) {
    assert.equal(refName(s(n).properties.reason_code), 'TeamModerationReason', n);
    assert.equal(s(n).additionalProperties, false, n);
  }
  assert.equal(
    refName(s('AdminCaptaincyClaimReject').properties.reason_code),
    'TeamCaptaincyClaimRejectReason',
  );
});
