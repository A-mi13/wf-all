// Контракт модуля players (спека players §6, §7.2; план players, Task 1): операции public и admin — пути, тег,
// права, коды, анонимность, лимиты, кэш, заголовки ПД; ключевые схемы (тело PATCH — R1, гостевая карточка без
// user_id, обнуляемый город). Проверяется собранный бандл.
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
const paramsOf = (doc, op) => (op.parameters ?? []).map((p) => deref(doc, 'parameters', p));
const okSchema = (doc, op, status) =>
  refName(deref(doc, 'responses', op.responses[status])?.content?.['application/json']?.schema);
const cacheControl = (doc, op) =>
  deref(doc, 'headers', op.responses['200']?.headers?.['Cache-Control'])?.example;

const KEY = 'Idempotency-Key';
const PRIVATE = 'private, no-store';

// operationId → [метод, путь, коды, схема 200, Cache-Control, анонимная, класс лимита]
const PUBLIC = {
  getMyPlayerProfile: [
    'get',
    '/v1/me/player-profile',
    [],
    'PlayerProfile',
    PRIVATE,
    false,
    undefined,
  ],
  updateMyPlayerProfile: [
    'patch',
    '/v1/me/player-profile',
    [],
    'PlayerProfile',
    PRIVATE,
    false,
    'profile_write',
  ],
  setMyPlayerVisibility: [
    'put',
    '/v1/me/player-profile/visibility',
    [
      'players.consent_outdated',
      'players.profile_incomplete',
      'players.public_disabled',
      'players.public_not_allowed',
    ],
    'PlayerProfile',
    PRIVATE,
    false,
    'profile_write',
  ],
  getPlayerCard: [
    'get',
    '/v1/players/{userId}',
    ['players.not_found'],
    'PlayerCard',
    PRIVATE,
    false,
    undefined,
  ],
  getPublicPlayerCard: [
    'get',
    '/v1/public/players/{nickname}',
    ['players.not_found'],
    'PublicPlayerCard',
    'no-store',
    true,
    'public_read',
  ],
};

// operationId → [метод, путь, x-permission, коды, схема 200, заголовки запроса]
const ADMIN = {
  findPlayerByNickname: [
    'get',
    '/v1/players/lookup',
    'players.profiles.read',
    ['players.not_found'],
    'PlayerLookup',
    ['X-WF-Access-Reason', 'X-WF-Lookup-Nickname'],
  ],
  getPlayerProfileAdmin: [
    'get',
    '/v1/players/profiles/{userId}',
    'players.profiles.read',
    ['players.not_found'],
    'AdminPlayerProfile',
    ['X-WF-Access-Reason'],
  ],
  clearPlayerProfileFields: [
    'post',
    '/v1/players/profiles/{userId}/clear-fields',
    'players.profiles.moderate',
    ['players.not_found', 'players.self_action'],
    'AdminPlayerProfile',
    ['Idempotency-Key', 'X-WF-Admin'],
  ],
};

test('public: операции тега players — ровно спека §6.2', () => {
  const tagged = operations(pub).filter((o) => o.op.tags?.includes('players'));
  assert.deepEqual(tagged.map((o) => o.op.operationId).sort(), Object.keys(PUBLIC).sort());
  assert.ok(pub.tags.find((t) => t.name === 'players')?.description, 'тег players в корне public');
});

const pubOps = opsOf(pub);
for (const [id, [verb, path, codes, ok, cache, anonymous, rate]] of Object.entries(PUBLIC)) {
  test(`public ${id}: ${verb.toUpperCase()} ${path}, коды ${codes.join(', ') || '—'}`, () => {
    const o = pubOps.get(id);
    assert.ok(o, `нет операции ${id}`);
    assert.equal(o.verb, verb);
    assert.equal(o.path, path);
    assert.deepEqual(o.op.tags, ['players']);
    assert.deepEqual([...o.op['x-error-codes']].sort(), codes);
    assert.equal(okSchema(pub, o.op, '200'), ok);
    assert.deepEqual(
      Object.keys(o.op.responses).filter((s) => s !== 'default'),
      ['200'],
    );
    assert.equal(cacheControl(pub, o.op), cache, `${id}: Cache-Control`);
    assert.equal(Array.isArray(o.op.security) && o.op.security.length === 0, anonymous);
    assert.equal(o.op['x-rate-limit'], rate, `${id}: класс лимита`);
    const key = paramsOf(pub, o.op).some((p) => p.name === KEY);
    assert.equal(key, verb !== 'get', `${id}: Idempotency-Key только у мутаций`);
  });
}

test('public getPublicPlayerCard: ник в пути — percent-encoding до 768 (64 символа × 12; неверная форма и длиннее 64 после декодирования — 404 сервиса, не 400)', () => {
  const nick = paramsOf(pub, pubOps.get('getPublicPlayerCard').op).find((p) => p.in === 'path');
  assert.equal(nick.name, 'nickname');
  assert.equal(nick.schema.type, 'string');
  assert.equal(nick.schema.minLength, 1);
  // валидатор видит значение в кодировке: кириллическая буква — 6 символов, 4-байтный символ — 12
  assert.equal(nick.schema.maxLength, 768);
  assert.match(nick.description, /64 символ/);
  assert.match(nick.description, /404 players\.not_found/);
  assert.equal(nick.schema.pattern, undefined);
});

test('public PlayerProfileUpdate (R1): частичный, без лишних полей, primary_position не обнуляется', () => {
  const s = pub.components.schemas.PlayerProfileUpdate;
  assert.equal(s.additionalProperties, false);
  assert.equal(s.minProperties, 1);
  assert.equal(s.required, undefined);
  const want = [
    'claimed_skill',
    'display_name',
    'favourite_club',
    'height_cm',
    'motto',
    'preferred_foot',
    'preferred_times',
    'primary_position',
    'secondary_position',
    'shirt_number',
    'show_age',
  ];
  assert.deepEqual(Object.keys(s.properties).sort(), want);
  for (const [name, p] of Object.entries(s.properties)) {
    if (name === 'primary_position') assert.equal(refName(p), 'PlayerPosition');
    else assert.equal(p.nullable, true, `${name}: nullable`);
  }
  const op = pubOps.get('updateMyPlayerProfile').op;
  assert.equal(refName(op.requestBody.content['application/json'].schema), 'PlayerProfileUpdate');
});

test('public PlayerVisibilityUpdate: public, consent_version 1–32, public_fields без повторов, до 8', () => {
  const s = pub.components.schemas.PlayerVisibilityUpdate;
  assert.equal(s.additionalProperties, false);
  assert.deepEqual([...s.required].sort(), ['public', 'public_fields']);
  assert.equal(s.properties.public.type, 'boolean');
  assert.equal(s.properties.consent_version.minLength, 1);
  assert.equal(s.properties.consent_version.maxLength, 32);
  assert.equal(s.properties.public_fields.uniqueItems, true);
  assert.equal(s.properties.public_fields.maxItems, 8);
  assert.equal(refName(s.properties.public_fields.items), 'PublicField');
  assert.deepEqual([...pub.components.schemas.PublicField.enum].sort(), [
    'age',
    'display_name',
    'favourite_club',
    'height_cm',
    'motto',
    'preferred_foot',
    'preferred_times',
    'shirt_number',
  ]);
});

test('public карточки: гостевая без user_id, город обнуляемый, access — own|related|public', () => {
  const card = pub.components.schemas.PlayerCard;
  const guest = pub.components.schemas.PublicPlayerCard;
  assert.ok(card.required.includes('user_id'));
  assert.equal(guest.properties.user_id, undefined);
  assert.ok(guest.required.includes('nickname'));
  assert.equal(guest.properties.via_old_nickname.type, 'boolean');
  assert.ok(guest.required.includes('via_old_nickname'));
  for (const s of [card, guest]) {
    assert.equal(s.properties.city.nullable, true);
    assert.ok(s.required.includes('city'));
    assert.equal(s.properties.birth_date, undefined);
  }
  assert.deepEqual([...pub.components.schemas.PlayerCardAccess.enum].sort(), [
    'own',
    'public',
    'related',
  ]);
  for (const name of ['PlayerPosition', 'SkillLevel', 'PreferredFoot', 'PlayTime', 'PublicField']) {
    assert.equal(pub.components.schemas[name]['x-extensible-enum'], true, name);
  }
});

test('admin: операции тега players — ровно спека §7.2', () => {
  const tagged = operations(adm).filter((o) => o.op.tags?.includes('players'));
  assert.deepEqual(tagged.map((o) => o.op.operationId).sort(), Object.keys(ADMIN).sort());
  assert.ok(adm.tags.find((t) => t.name === 'players')?.description, 'тег players в корне admin');
});

const admOps = opsOf(adm);
for (const [id, [verb, path, perm, codes, ok, headers]] of Object.entries(ADMIN)) {
  test(`admin ${id}: ${verb.toUpperCase()} ${path}, ${perm}`, () => {
    const o = admOps.get(id);
    assert.ok(o, `нет операции ${id}`);
    assert.equal(o.verb, verb);
    assert.equal(o.path, path);
    assert.deepEqual(o.op.tags, ['players']);
    assert.equal(o.op['x-permission'], perm);
    assert.deepEqual([...o.op['x-error-codes']].sort(), codes);
    assert.equal(okSchema(adm, o.op, '200'), ok);
    assert.equal(o.op['x-rate-limit'], undefined, `${id}: класс default admin-api`);
    const params = paramsOf(adm, o.op);
    const hdrs = params.filter((p) => p.in === 'header').map((p) => p.name);
    assert.deepEqual(hdrs.sort(), headers);
    for (const p of params.filter((x) => x.in === 'header')) assert.equal(p.required, true, p.name);
    // ПД и причина — только заголовки (CWE-598)
    assert.deepEqual(
      params.filter((p) => p.in === 'query'),
      [],
      `${id}: параметров query нет`,
    );
    if (verb === 'get') {
      assert.equal(cacheControl(adm, o.op), PRIVATE, `${id}: Cache-Control`);
      assert.match(o.op.description, /журнал/, `${id}: чтение пишется в журнал`);
    }
  });
}

test('admin причина — общий параметр AccessReason (как у identity)', () => {
  for (const id of ['findPlayerByNickname', 'getPlayerProfileAdmin']) {
    const raw = admOps.get(id).op.parameters.find((p) => p.$ref?.endsWith('/AccessReason'));
    assert.ok(raw, `${id}: $ref на AccessReason`);
  }
});

test('admin X-WF-Lookup-Nickname — percent-encoding UTF-8, pattern как у почты, ≤ 64 символов после декодирования', () => {
  const p = paramsOf(adm, admOps.get('findPlayerByNickname').op).find(
    (x) => x.name === 'X-WF-Lookup-Nickname',
  );
  const email = adm.components.parameters.LookupEmail;
  assert.equal(p.in, 'header');
  assert.equal(p.schema.pattern, email.schema.pattern);
  assert.equal(p.schema.maxLength, 64 * 12);
  assert.match(p.description, /percent-encoding UTF-8/);
  assert.match(p.description, /64 символ/);
  assert.match(p.description, /CWE-598/);
  assert.ok(new RegExp(p.schema.pattern).test(p.example), 'пример проходит pattern');
});

test('admin ClearPlayerFieldsRequest: поля — имя, клуб, девиз; причина — открытый enum', () => {
  const s = adm.components.schemas.ClearPlayerFieldsRequest;
  assert.equal(s.additionalProperties, false);
  assert.deepEqual([...s.required].sort(), ['fields', 'reason_code']);
  const f = s.properties.fields;
  assert.equal(f.minItems, 1);
  assert.equal(f.uniqueItems, true);
  const fieldEnum = deref(adm, 'schemas', f.items).enum;
  assert.deepEqual([...fieldEnum].sort(), ['display_name', 'favourite_club', 'motto']);
  const reason = deref(adm, 'schemas', s.properties.reason_code);
  assert.deepEqual([...reason.enum].sort(), [
    'impersonation',
    'other',
    'personal_data',
    'profanity',
    'spam',
  ]);
  assert.equal(reason['x-extensible-enum'], true);
});

test('admin AdminPlayerProfile: без почты, телефона, даты рождения и возраста; журнал согласий ≤ 20', () => {
  const s = adm.components.schemas.AdminPlayerProfile;
  for (const pii of ['email', 'phone', 'birth_date', 'age_years']) {
    assert.equal(s.properties[pii], undefined, pii);
  }
  assert.equal(s.properties.adult.type, 'boolean');
  assert.equal(s.properties.consents.maxItems, 20);
  const vis = deref(adm, 'schemas', s.properties.visibility);
  assert.deepEqual(Object.keys(vis.properties).sort(), [
    'consent_version',
    'effective',
    'public',
    'public_fields',
    'public_since',
  ]);
  const consent = deref(adm, 'schemas', s.properties.consents.items);
  assert.deepEqual(Object.keys(consent.properties).sort(), [
    'action',
    'client_kind',
    'consent_version',
    'created_at',
    'public_fields',
  ]);
});
