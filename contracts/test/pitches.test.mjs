// Контракт модуля pitches (спека pitches §6, §7.1–§7.2; план pitches, Task 1, R1–R18): операции public и admin —
// пути, тег, права, коды, лимиты, кэш, Idempotency-Key; ключевые схемы (частичная правка — R3, очередь без
// комментариев жалоб — Р36, перечисления). Проверяется собранный бандл.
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
// 14 полей частичной правки — ровно ключи CHECK pitch_edit_proposals_changes_keys миграции 0030
const PATCH_FIELDS = [
  'address',
  'bookable',
  'district_id',
  'formats',
  'free',
  'has_changing_rooms',
  'has_lighting',
  'has_parking',
  'kind',
  'location',
  'name',
  'note',
  'price_per_hour_minor',
  'surface',
];
const REQUIRED_FIELDS = ['address', 'formats', 'kind', 'location', 'name', 'surface'];
// null («очистить») — только у этих полей; флаги — true или false (решение контроллера, спека §3.3)
const NULLABLE_FIELDS = ['district_id', 'note', 'price_per_hour_minor'];
const MEDIA_START = [
  'media.quota_exceeded',
  'media.too_large',
  'media.too_many_pending',
  'media.unavailable',
  'media.unsupported_type',
];
const MEDIA_ATTACH = [
  'media.object_unavailable',
  'media.unavailable',
  'media.upload_expired',
  'media.upload_incomplete',
];

// operationId → [метод, путь, статус ответа, схема ответа, класс лимита, коды]
const PUBLIC = {
  listCityPitches: [
    'get',
    '/v1/cities/{cityId}/pitches',
    '200',
    'PitchPage',
    undefined,
    ['pitches.city_not_found', 'validation.failed'],
  ],
  findNearbyPitches: [
    'get',
    '/v1/pitches/nearby',
    '200',
    'NearbyPitchList',
    undefined,
    ['pitches.city_not_found'],
  ],
  getPitch: ['get', '/v1/pitches/{pitchId}', '200', 'Pitch', undefined, ['pitches.not_found']],
  createPitch: [
    'post',
    '/v1/pitches',
    '201',
    'Pitch',
    'pitch_write',
    [
      'identity.restricted',
      'pitches.city_not_found',
      'pitches.district_not_found',
      'pitches.not_captain',
      'pitches.too_far_from_city',
      'pitches.too_many_pending',
      'validation.failed',
    ],
  ],
  updateMyPendingPitch: [
    'patch',
    '/v1/pitches/{pitchId}',
    '200',
    'Pitch',
    'pitch_write',
    [
      'identity.restricted',
      'pitches.district_not_found',
      'pitches.not_found',
      'pitches.not_pending',
      'pitches.too_far_from_city',
      'validation.failed',
    ],
  ],
  listMyPitches: ['get', '/v1/me/pitches', '200', 'PitchPage', undefined, []],
  proposePitchEdit: [
    'post',
    '/v1/pitches/{pitchId}/edit-proposals',
    '201',
    'PitchEditProposal',
    'pitch_write',
    [
      'identity.restricted',
      'pitches.district_not_found',
      'pitches.edit_pending_exists',
      'pitches.not_captain',
      'pitches.not_found',
      'pitches.not_published',
      'pitches.nothing_to_change',
      'pitches.too_far_from_city',
      'validation.failed',
    ],
  ],
  listMyPitchEditProposals: [
    'get',
    '/v1/me/pitch-edit-proposals',
    '200',
    'PitchEditProposalPage',
    undefined,
    [],
  ],
  withdrawPitchEditProposal: [
    'post',
    '/v1/pitch-edit-proposals/{proposalId}/withdraw',
    '200',
    'PitchEditProposal',
    'pitch_write',
    ['pitches.proposal_closed', 'pitches.proposal_not_found'],
  ],
  startPitchPhotoUpload: [
    'post',
    '/v1/pitches/{pitchId}/photos/uploads',
    '201',
    'UploadTicket',
    'media_upload',
    [
      'identity.restricted',
      ...MEDIA_START,
      'pitches.not_captain',
      'pitches.not_found',
      'pitches.not_published',
      'pitches.photo_limit',
    ],
  ],
  attachPitchPhoto: [
    'post',
    '/v1/pitches/{pitchId}/photos',
    '200',
    'Pitch',
    'pitch_write',
    [
      'identity.restricted',
      ...MEDIA_ATTACH,
      'pitches.not_captain',
      'pitches.not_found',
      'pitches.not_published',
      'pitches.photo_limit',
    ],
  ],
  deletePitchPhoto: [
    'delete',
    '/v1/pitches/{pitchId}/photos/{photoId}',
    '200',
    'Pitch',
    'pitch_write',
    ['pitches.photo_not_found'],
  ],
  reportPitchPhoto: [
    'post',
    '/v1/pitches/{pitchId}/photos/{photoId}/reports',
    '202',
    'PitchPhotoReportReceived',
    'photo_report',
    ['pitches.not_found', 'pitches.photo_not_found', 'validation.failed'],
  ],
};

const READ = 'pitches.pitches.read';
const MOD = 'pitches.pitches.moderate';
// operationId → [метод, путь, x-permission, статус ответа, схема ответа, коды]
const ADMIN = {
  listPitchQueue: [
    'get',
    '/v1/pitches/queue',
    READ,
    '200',
    'PitchQueuePage',
    ['validation.failed'],
  ],
  searchPitchesAdmin: ['get', '/v1/pitches', READ, '200', 'AdminPitchPage', ['validation.failed']],
  getPitchAdmin: ['get', '/v1/pitches/{pitchId}', READ, '200', 'AdminPitch', ['pitches.not_found']],
  getPitchEditProposalAdmin: [
    'get',
    '/v1/pitch-edit-proposals/{proposalId}',
    READ,
    '200',
    'AdminPitchEditProposal',
    ['pitches.proposal_not_found'],
  ],
  publishPitch: [
    'post',
    '/v1/pitches/{pitchId}/publish',
    MOD,
    '200',
    'AdminPitch',
    [
      'pitches.invalid_transition',
      'pitches.not_found',
      'pitches.self_action',
      'pitches.version_conflict',
    ],
  ],
  rejectPitch: [
    'post',
    '/v1/pitches/{pitchId}/reject',
    MOD,
    '200',
    'AdminPitch',
    [
      'pitches.invalid_transition',
      'pitches.not_found',
      'pitches.self_action',
      'pitches.version_conflict',
      'validation.failed',
    ],
  ],
  updatePitchAdmin: [
    'patch',
    '/v1/pitches/{pitchId}',
    MOD,
    '200',
    'AdminPitch',
    [
      'pitches.district_not_found',
      'pitches.invalid_transition',
      'pitches.not_found',
      'pitches.too_far_from_city',
      'pitches.version_conflict',
      'validation.failed',
    ],
  ],
  closePitch: [
    'post',
    '/v1/pitches/{pitchId}/close',
    MOD,
    '200',
    'AdminPitch',
    [
      'pitches.invalid_transition',
      'pitches.not_found',
      'pitches.version_conflict',
      'validation.failed',
    ],
  ],
  mergePitch: [
    'post',
    '/v1/pitches/{pitchId}/merge',
    'pitches.pitches.merge',
    '202',
    'ApprovalAccepted',
    [
      'pitches.confirm_mismatch',
      'pitches.merge_invalid',
      'pitches.not_found',
      'pitches.version_conflict',
      'validation.failed',
    ],
  ],
  acceptPitchEditProposal: [
    'post',
    '/v1/pitch-edit-proposals/{proposalId}/accept',
    MOD,
    '200',
    'AdminPitchEditProposal',
    [
      'pitches.district_not_found',
      'pitches.invalid_transition',
      // город поля недоступен (страна выключена), а предложение меняет точку, район или цену (ревью Task 9, m2)
      'pitches.not_found',
      'pitches.nothing_to_change',
      'pitches.proposal_closed',
      'pitches.proposal_not_found',
      'pitches.self_action',
      'pitches.too_far_from_city',
      'pitches.version_conflict',
      'validation.failed',
    ],
  ],
  rejectPitchEditProposal: [
    'post',
    '/v1/pitch-edit-proposals/{proposalId}/reject',
    MOD,
    '200',
    'AdminPitchEditProposal',
    [
      'pitches.proposal_closed',
      'pitches.proposal_not_found',
      'pitches.self_action',
      'validation.failed',
    ],
  ],
  takeDownPitchPhoto: [
    'post',
    '/v1/pitches/{pitchId}/photos/{photoId}/take-down',
    MOD,
    '200',
    'AdminPitch',
    ['pitches.not_found', 'pitches.photo_not_found'],
  ],
  reviewPitchPhotos: [
    'post',
    '/v1/pitches/{pitchId}/photos/review',
    MOD,
    '200',
    'AdminPitch',
    ['pitches.not_found'],
  ],
  listPitchPhotoReports: [
    'get',
    '/v1/pitches/{pitchId}/photos/{photoId}/reports',
    'pitches.photo_reports.read',
    '200',
    'PitchPhotoReportList',
    ['pitches.not_found', 'pitches.photo_not_found'],
  ],
  dismissPitchPhotoReports: [
    'post',
    '/v1/pitches/{pitchId}/photos/{photoId}/reports/dismiss',
    MOD,
    '200',
    'AdminPitch',
    ['pitches.not_found', 'pitches.photo_not_found'],
  ],
};

test('public: операции тега pitches — ровно спека §6.2 (13)', () => {
  const tagged = operations(pub).filter((o) => o.op.tags?.includes('pitches'));
  assert.equal(Object.keys(PUBLIC).length, 13);
  assert.deepEqual(tagged.map((o) => o.op.operationId).sort(), Object.keys(PUBLIC).sort());
  assert.ok(pub.tags.find((t) => t.name === 'pitches')?.description, 'тег pitches в корне public');
});

const pubOps = opsOf(pub);
for (const [id, [verb, path, status, ok, rate, codes]] of Object.entries(PUBLIC)) {
  test(`public ${id}: ${verb.toUpperCase()} ${path} → ${status} ${ok}`, () => {
    const o = pubOps.get(id);
    assert.ok(o, `нет операции ${id}`);
    assert.equal(o.verb, verb);
    assert.equal(o.path, path);
    assert.deepEqual(o.op.tags, ['pitches']);
    assert.deepEqual([...o.op['x-error-codes']].sort(), codes);
    assert.deepEqual(okStatus(o.op), [status]);
    assert.equal(okSchema(pub, o.op, status), ok);
    assert.equal(
      header(pub, o.op, status, 'Cache-Control')?.example,
      PRIVATE,
      `${id}: Cache-Control`,
    );
    assert.equal(o.op.security, undefined, `${id}: только с сессией игрока`);
    assert.equal(o.op['x-rate-limit'], rate, `${id}: класс лимита`);
    const key = paramsOf(pub, o).some((p) => p.name === 'Idempotency-Key' && p.required);
    assert.equal(key, verb !== 'get', `${id}: Idempotency-Key у мутаций`);
  });
}

test('public createPitch: 201 с Location', () => {
  const loc = header(pub, pubOps.get('createPitch').op, '201', 'Location');
  assert.equal(loc?.required, true);
  assert.match(loc.example, /^\/v1\/pitches\/[0-9a-f-]{36}$/);
});

test('public listCityPitches (R2, R7): limit 1–500 по умолчанию 100, фильтры, q, курсор', () => {
  const o = pubOps.get('listCityPitches');
  const p = Object.fromEntries(paramsOf(pub, o).map((x) => [x.name, x]));
  assert.deepEqual(Object.keys(p).sort(), [
    'cityId',
    'cursor',
    'format',
    'free',
    'kind',
    'limit',
    'q',
    'surface',
  ]);
  assert.equal(p.limit.schema.minimum, 1);
  assert.equal(p.limit.schema.maximum, 500);
  assert.equal(p.limit.schema.default, 100);
  assert.equal(refName(p.format.schema.items), 'MatchFormat');
  assert.match(o.op.description, /R7/);
  assert.match(o.op.description, /R2/);
});

test('public getPitch: описание называет правило видимости (§3.6, R6)', () => {
  const d = pubOps.get('getPitch').op.description;
  for (const s of ['pending', 'published', 'rejected', 'closed', 'merged', 'R6'])
    assert.match(d, new RegExp(s));
});

test('public PitchUpdate (R3): 14 полей CHECK 0030, без city_id и currency, minProperties 1, null — только район, цена, заметка', () => {
  const s = pub.components.schemas.PitchUpdate;
  assert.equal(s.additionalProperties, false);
  assert.equal(s.minProperties, 1);
  assert.equal(s.required, undefined);
  assert.deepEqual(Object.keys(s.properties).sort(), PATCH_FIELDS);
  for (const [name, p] of Object.entries(s.properties)) {
    const nullable = deref(pub, 'schemas', p).nullable === true || p.nullable === true;
    assert.equal(nullable, NULLABLE_FIELDS.includes(name), `${name}: nullable`);
  }
  const op = pubOps.get('updateMyPendingPitch').op;
  assert.equal(refName(op.requestBody.content['application/json'].schema), 'PitchUpdate');
  const propose = pub.components.schemas.PitchEditProposalCreate;
  assert.equal(refName(propose.properties.changes), 'PitchUpdate');
  assert.deepEqual(propose.required, ['changes']);
});

test('public PitchCreate: поля §3.3 без currency, обязательные — по брифу', () => {
  const s = pub.components.schemas.PitchCreate;
  assert.equal(s.additionalProperties, false);
  assert.deepEqual(Object.keys(s.properties).sort(), [...PATCH_FIELDS, 'city_id'].sort());
  assert.deepEqual([...s.required].sort(), [...REQUIRED_FIELDS, 'city_id'].sort());
});

test('public Pitch, PitchSummary, NearbyPitch, PitchPhoto — поля §6.1', () => {
  const pitch = pub.components.schemas.Pitch;
  for (const f of [
    'currency',
    'shoes',
    'photos',
    'merged_into_id',
    'rejection',
    'added_by_me',
    'can_propose_edit',
    'can_add_photo',
    'version',
  ]) {
    assert.ok(pitch.required.includes(f), `Pitch.${f}`);
  }
  assert.equal(refName(pitch.properties.shoes.items), 'ShoeClass');
  const summary = pub.components.schemas.PitchSummary;
  assert.equal(summary.properties.rejection.nullable, true);
  assert.equal(summary.properties.cover.nullable, true);
  const nearby = pub.components.schemas.NearbyPitch;
  assert.equal(refName(nearby.allOf[0]), 'PitchSummary');
  assert.ok(nearby.allOf[1].required.includes('distance_m'));
  assert.equal(refName(pub.components.schemas.PitchPhoto.properties.image), 'MediaImage');
  for (const page of ['PitchPage', 'PitchEditProposalPage']) {
    assert.deepEqual(pub.components.schemas[page].required, ['items', 'next_cursor'], page);
  }
});

test('public PitchPhotoReportCreate: причина обязательна, комментарий ≤ 200', () => {
  const s = pub.components.schemas.PitchPhotoReportCreate;
  assert.deepEqual(s.required, ['reason_code']);
  assert.equal(s.properties.comment.maxLength, 200);
  assert.deepEqual(pub.components.schemas.PitchPhotoReportReceived.properties.status.enum, [
    'received',
  ]);
});

const ENUMS = {
  PitchSurface: [
    'artificial',
    'asphalt',
    'ground',
    'natural',
    'parquet',
    'rubber',
    'sand',
    'sport_floor',
  ],
  PitchKind: ['covered', 'indoor', 'outdoor'],
  PitchStatus: ['closed', 'merged', 'pending', 'published', 'rejected'],
  ShoeClass: ['ag', 'barefoot_sand', 'fg_sg', 'ic', 'tf'],
  PitchEditStatus: ['accepted', 'closed', 'pending', 'rejected', 'withdrawn'],
  PitchRejectionCode: ['duplicate', 'inappropriate', 'not_a_pitch', 'other', 'wrong_location'],
  PitchEditRejectionCode: ['inappropriate', 'incorrect', 'no_change', 'other'],
  PitchPhotoReportReason: ['not_this_pitch', 'offensive', 'other', 'people'],
  MatchFormat: ['11x11', '5x5', '6x6', '7x7', '8x8', '9x9'],
};
const ADMIN_ENUMS = {
  ...ENUMS,
  PitchCloseCode: ['no_longer_exists', 'not_accessible', 'other'],
  PitchPhotoTakeDownCode: ['inappropriate', 'not_this_pitch', 'other', 'people'],
  PitchMergeReason: ['duplicate', 'other'],
  PitchQueueKind: ['edit', 'new', 'photo_report', 'photos'],
  PitchQueueFlag: ['duplicate_nearby', 'far_from_center', 'no_photo'],
  PitchField: PATCH_FIELDS,
};

test('перечисления — открытые, значения по спеке (public и копии в admin)', () => {
  for (const [doc, enums, where] of [
    [pub, ENUMS, 'public'],
    [adm, ADMIN_ENUMS, 'admin'],
  ]) {
    for (const [name, values] of Object.entries(enums)) {
      const s = doc.components.schemas[name];
      assert.ok(s, `${where}: нет ${name}`);
      assert.deepEqual([...s.enum].sort(), values, `${where} ${name}`);
      assert.equal(s['x-extensible-enum'], true, `${where} ${name}`);
    }
  }
  for (const name of Object.keys(ENUMS)) {
    assert.deepEqual(adm.components.schemas[name], pub.components.schemas[name], `${name}: копия`);
  }
});

test('admin: операции тега pitches — ровно спека §7.2 (15)', () => {
  const tagged = operations(adm).filter((o) => o.op.tags?.includes('pitches'));
  assert.equal(Object.keys(ADMIN).length, 15);
  assert.deepEqual(tagged.map((o) => o.op.operationId).sort(), Object.keys(ADMIN).sort());
  assert.ok(adm.tags.find((t) => t.name === 'pitches')?.description, 'тег pitches в корне admin');
});

const admOps = opsOf(adm);
for (const [id, [verb, path, perm, status, ok, codes]] of Object.entries(ADMIN)) {
  test(`admin ${id}: ${verb.toUpperCase()} ${path}, ${perm}`, () => {
    const o = admOps.get(id);
    assert.ok(o, `нет операции ${id}`);
    assert.equal(o.verb, verb);
    assert.equal(o.path, path);
    assert.deepEqual(o.op.tags, ['pitches']);
    assert.equal(o.op['x-permission'], perm);
    assert.deepEqual([...o.op['x-error-codes']].sort(), codes);
    assert.deepEqual(okStatus(o.op), [status]);
    assert.equal(okSchema(adm, o.op, status), ok);
    assert.equal(
      header(adm, o.op, status, 'Cache-Control')?.example,
      PRIVATE,
      `${id}: Cache-Control`,
    );
    assert.equal(o.op['x-rate-limit'], undefined, `${id}: класс default admin-api`);
    const names = paramsOf(adm, o)
      .filter((p) => p.in === 'header' && p.required)
      .map((p) => p.name)
      .sort();
    assert.deepEqual(names, verb === 'get' ? [] : ['Idempotency-Key', 'X-WF-Admin'], id);
  });
}

test('admin: чтения — только право чтения (moderate на GET запрещён), слияние — вдвоём', () => {
  for (const [id, [verb, , perm]] of Object.entries(ADMIN)) {
    if (verb === 'get') assert.match(perm, /\.read$/, id);
  }
  assert.equal(
    admOps.get('listPitchPhotoReports').op['x-permission'],
    'pitches.photo_reports.read',
  );
  for (const id of ['approveApproval', 'rejectApproval']) {
    assert.ok(admOps.get(id).op['x-permission-any'].includes('pitches.pitches.merge'), id);
  }
  assert.match(
    admOps.get('approveApproval').op.description,
    /`pitches\.merge`: поле изменилось после запроса — stale/,
  );
  assert.ok(adm.components.schemas.ApprovalAction.enum.includes('pitches.merge'));
  assert.match(adm.components.schemas.ApprovalAction.description, /pitches\.merge/);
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

test('admin очередь (Р36): PitchQueueItem и страница не несут comment ни на какой глубине', () => {
  for (const name of ['PitchQueueItem', 'PitchQueuePage']) {
    const names = propertyNames(adm, { $ref: `#/components/schemas/${name}` });
    assert.ok(names.includes('reasons'), `${name}: обход дошёл до причин`);
    assert.ok(!names.includes('comment'), `${name}: comment в очереди`);
  }
  // проба обхода: комментарий жалобы глубже — ловится
  assert.ok(
    propertyNames(adm, { $ref: '#/components/schemas/PitchPhotoReportList' }).includes('comment'),
  );
  assert.deepEqual(adm.components.schemas.PitchQueuePage.required, [
    'items',
    'next_cursor',
    'photos_available',
  ]);
});

test('admin тела решений: version обязательна, комментарии ≤ 1000 без NUL, confirm 1–80', () => {
  const s = (n) => adm.components.schemas[n];
  const comment = (n) => {
    const c = s(n).properties.comment;
    assert.equal(c.maxLength, 1000, n);
    assert.ok(!new RegExp(c.pattern).test('a\u0000b'), `${n}: NUL`);
    assert.ok(new RegExp(c.pattern).test('Дубль «Школа №25»'), `${n}: обычный текст`);
  };
  for (const n of [
    'PitchRejectRequest',
    'PitchCloseRequest',
    'PitchMergeRequest',
    'PitchEditRejectRequest',
  ]) {
    assert.equal(s(n).additionalProperties, false, n);
    comment(n);
    // класс символов (решение пользователя 09.12): описание поля называет правило format
    assert.match(s(n).properties.comment.description, /правило format/, `${n}: format`);
  }
  const ops = opsOf(adm);
  for (const id of ['rejectPitch', 'closePitch', 'mergePitch', 'rejectPitchEditProposal']) {
    assert.match(
      ops.get(id).op.description,
      /\(правило `format`\)/,
      `${id}: format в кодах ошибок`,
    );
  }
  assert.deepEqual(s('PitchPublishRequest').required, ['version', 'photo_ids']);
  assert.deepEqual(s('PitchRejectRequest').required, ['version', 'reason_code']);
  assert.deepEqual(s('PitchCloseRequest').required, ['version', 'reason_code']);
  assert.deepEqual(s('PitchEditAcceptRequest').required, ['pitch_version']);
  assert.deepEqual(s('PitchEditRejectRequest').required, ['reason_code']);
  assert.deepEqual(s('PitchPhotoTakeDownRequest').required, ['reason_code']);
  assert.deepEqual(s('PitchPhotoReviewRequest').required, ['photo_ids']);
  assert.deepEqual(s('PitchPhotoReportsDismissRequest').required, ['reported_until']);
  const merge = s('PitchMergeRequest');
  assert.deepEqual(merge.required, [
    'into_pitch_id',
    'source_version',
    'target_version',
    'confirm',
  ]);
  assert.equal(merge.properties.confirm.minLength, 1);
  assert.equal(merge.properties.confirm.maxLength, 80);
  assert.equal(refName(merge.properties.reason_code), 'PitchMergeReason');
  const upd = s('PitchAdminUpdate');
  assert.deepEqual(upd.required, ['version']);
  assert.equal(upd.additionalProperties, false);
  assert.deepEqual(Object.keys(upd.properties).sort(), [...PATCH_FIELDS, 'version'].sort());
  // форма полей — как у PitchUpdate public (описания и примеры свои)
  const shape = ({ description, example, ...rest }) => rest;
  for (const f of PATCH_FIELDS) {
    assert.deepEqual(
      shape(upd.properties[f]),
      shape(pub.components.schemas.PitchUpdate.properties[f]),
      f,
    );
  }
});

test('admin карточка и жалобы: AdminPitch, PitchPhotoReport с микросекундами', () => {
  const p = adm.components.schemas.AdminPitch;
  for (const f of [
    'author',
    'photos',
    'flags',
    'similar',
    'open_proposals',
    'decision',
    'can_merge',
    'version',
  ]) {
    assert.ok(p.required.includes(f), `AdminPitch.${f}`);
  }
  const author = adm.components.schemas.PitchAuthor;
  assert.deepEqual(Object.keys(author.properties).sort(), ['deleted', 'nickname', 'user_id']);
  const report = adm.components.schemas.PitchPhotoReport;
  assert.deepEqual(Object.keys(report.properties).sort(), ['comment', 'created_at', 'reason_code']);
  assert.equal(report.properties.created_at.format, 'date-time');
  assert.match(report.properties.created_at.description, /микросекунд/);
  assert.match(report.properties.created_at.example, /\.\d{6}Z$/);
  const proposal = adm.components.schemas.AdminPitchEditProposal;
  for (const f of ['rows', 'author', 'pitch_version', 'status'])
    assert.ok(proposal.required.includes(f), f);
  assert.equal(refName(adm.components.schemas.PitchEditRow.properties.field), 'PitchField');
});

test('MatchFormat — в components обоих корней', () => {
  for (const doc of [pub, adm]) {
    assert.deepEqual(doc.components.schemas.MatchFormat.enum, [
      '5x5',
      '6x6',
      '7x7',
      '8x8',
      '9x9',
      '11x11',
    ]);
  }
});
