import type { components } from '../api/gen/admin';
import type { Me } from '../app/permissions';
import { CITY_OTHER, CITY_OWN, meModerator, meOwner } from './me';
import { problem } from './problem';
import { http, server } from './server';
import { approval } from './staff';

// Сервер модуля pitches для моков — по схемам контракта admin.d.ts (спека pitches §7.2; план pitches Task 11):
// очередь (kind, flag, city_id, q — подстрока без регистра; курсор — позиция строки, как keyset сервера; scope —
// города модератора: чужие элементы сервер не отдаёт), карточка поля (нет или чужой город — 404 pitches.not_found,
// как на сервере), жалобы на фото (комментарии; запросы — в seen: страж «без права не запрашиваются») и поиск полей
// города (выбор основного при слиянии — Task 12). Без хранилища (photosAvailable: false) очередь не отдаёт элементов
// фото и флага no_photo, ответы несут photos_available: false. seen — что спрашивал экран (query — как пришёл,
// background — заголовок X-WF-Background). holdQueue — ворота очереди: запрос записан сразу, ответ — по промису.
// Решения (Task 12): публикация, отказ, правка, закрытие, слияние (202 Approval), фото (снять, оставить, жалобы —
// оставить по reported_until), предложение правки (карточка, принять, отклонить) — меняют state, как сервер, и
// пишутся в seen.decisions (операция, id пути, тело, Idempotency-Key); answer — свой ответ операции (Response —
// ошибка или иной ответ; undefined — как сервер).

type Item = components['schemas']['PitchQueueItem'];
type Proposal = components['schemas']['AdminPitchEditProposal'];
export type PitchOp =
  | 'publish'
  | 'reject'
  | 'update'
  | 'close'
  | 'merge'
  | 'review'
  | 'take_down'
  | 'dismiss'
  | 'accept'
  | 'reject_proposal';
export type PitchDecision = {
  op: PitchOp;
  id: string;
  photoId?: string;
  body: unknown;
  key: string | null;
};
type Pitch = components['schemas']['AdminPitch'];
type Photo = components['schemas']['AdminPitchPhoto'];
type Report = components['schemas']['PitchPhotoReport'];
type Image = components['schemas']['MediaImage'];
type Author = components['schemas']['PitchAuthor'];

export const PITCH_READ = 'pitches.pitches.read';
export const PITCH_MODERATE = 'pitches.pitches.moderate';
export const PHOTO_REPORTS_READ = 'pitches.photo_reports.read';

// Владелец (каталог: чтение, решения и комментарии жалоб — allow), модератор (scoped — свои города, docs/05) и
// поддержка (чтение — allow, комментариев жалоб нет: Р36).
export const mePitches: Me = {
  ...meOwner,
  permissions: {
    ...meOwner.permissions,
    [PITCH_READ]: 'allow',
    [PITCH_MODERATE]: 'allow',
    'pitches.pitches.merge': 'dual',
    [PHOTO_REPORTS_READ]: 'allow',
  },
};

export const meModPitches: Me = {
  ...meModerator,
  permissions: {
    ...meModerator.permissions,
    [PITCH_READ]: 'scoped',
    [PITCH_MODERATE]: 'scoped',
    [PHOTO_REPORTS_READ]: 'scoped',
  },
};

export const meSupportPitches: Me = {
  ...meModerator,
  role: 'support',
  city_ids: [],
  permissions: { [PITCH_READ]: 'allow', 'geo.cities.read': 'allow' },
};

export const PITCH_ID = '0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91';
export const SIMILAR_ID = '0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c92';
export const OTHER_PITCH_ID = '0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c93';
export const PROPOSAL_ID = '0193b2d5-7b2f-7d40-8c3e-5f6a7b8c9d02';
export const PHOTO_ID = '019a8f2e-4c1d-7b3a-9e21-5f0c8d7a6b42';
export const PHOTO_ID_2 = '019a8f2e-4c1d-7b3a-9e21-5f0c8d7a6b43';

export const AUTHOR: Author = {
  user_id: '0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90',
  nickname: 'kosta_10',
  deleted: false,
};
export const PHOTO_AUTHOR: Author = {
  user_id: '0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c99',
  nickname: 'misha_gk',
  deleted: false,
};

// Миниатюра — data: (CSP img-src 'self' data:): снимки и тесты не ходят в сеть за картинкой.
const THUMB =
  'data:image/svg+xml,%3Csvg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 4 3"%3E%3Crect width="4" height="3" fill="%232f6b3a"/%3E%3C/svg%3E';

export function image(id: string, over: Partial<Image> = {}): Image {
  return {
    id,
    state: 'ready',
    reject_code: null,
    variants: {
      thumb: { url: THUMB, width: 256, height: 192, content_type: 'image/webp' },
      full: { url: THUMB, width: 2048, height: 1536, content_type: 'image/webp' },
    },
    ...over,
  };
}

export function pitchPhoto(over: Partial<Photo> = {}): Photo {
  const id = over.id ?? PHOTO_ID;
  return {
    id,
    image: image(id),
    added_by: PHOTO_AUTHOR,
    created_at: '2026-12-03T17:25:00Z',
    reviewed_at: null,
    ...over,
  };
}

export function adminPitch(over: Partial<Pitch> = {}): Pitch {
  return {
    id: PITCH_ID,
    city_id: CITY_OWN,
    city_name: 'Ставрополь',
    district: { id: 'c1d9e3a7-5b2f-4a8c-8e6d-0f4b7a2c9e15', name: 'Юго-Западный' },
    name: 'Коробка на Ленина 14',
    address: 'ул. Ленина, 14, во дворе',
    location: { lat: 45.04484, lon: 41.96834 },
    surface: 'artificial',
    kind: 'outdoor',
    formats: ['5x5', '6x6'],
    has_lighting: true,
    has_changing_rooms: false,
    has_parking: true,
    bookable: false,
    free: false,
    price_per_hour_minor: 250000,
    currency: 'RUB',
    city_currency: 'RUB',
    note: 'Вход со стороны стадиона, калитка открыта до 22:00',
    status: 'pending',
    merged_into_id: null,
    author: AUTHOR,
    photos: [pitchPhoto()],
    photos_available: true,
    flags: ['duplicate_nearby'],
    similar: [
      { id: SIMILAR_ID, name: 'Коробка у школы 25', status: 'published', distance_m: 80 },
      { id: OTHER_PITCH_ID, name: 'Двор на Ленина', status: 'pending', distance_m: 140 },
    ],
    open_proposals: [],
    decision: {
      reviewed_at: null,
      reviewed_by_label: null,
      reject_code: null,
      reject_comment: null,
      closed_at: null,
      close_code: null,
    },
    can_merge: false,
    version: 3,
    created_at: '2026-12-03T17:20:00Z',
    updated_at: '2026-12-03T17:20:00Z',
    ...over,
  };
}

const pitchRef = (id: string, name: string, cityId = CITY_OWN) => ({
  id,
  name,
  city_id: cityId,
  city_name: cityId === CITY_OWN ? 'Ставрополь' : 'Пятигорск',
});

const EMPTY_ITEM = {
  flags: [],
  proposal_id: null,
  photos: null,
  photo: null,
  report_count: null,
  reasons: null,
} satisfies Partial<Item>;

// Элементы очереди по видам (поля другого вида — null, как в контракте).
export function newItem(over: Partial<Item> = {}): Item {
  return {
    ...EMPTY_ITEM,
    kind: 'new',
    pitch: pitchRef(PITCH_ID, 'Коробка на Ленина 14'),
    author: AUTHOR,
    since: '2026-12-03T17:20:00Z',
    flags: ['duplicate_nearby'],
    ...over,
  };
}

export function editItem(over: Partial<Item> = {}): Item {
  return {
    ...EMPTY_ITEM,
    kind: 'edit',
    pitch: pitchRef(SIMILAR_ID, 'Коробка у школы 25'),
    author: { ...AUTHOR, nickname: 'vova.sever' },
    since: '2026-12-04T09:15:00Z',
    proposal_id: PROPOSAL_ID,
    ...over,
  };
}

export function photosItem(over: Partial<Item> = {}): Item {
  return {
    ...EMPTY_ITEM,
    kind: 'photos',
    pitch: pitchRef(SIMILAR_ID, 'Коробка у школы 25'),
    author: null,
    since: '2026-12-04T07:30:00Z',
    photos: [
      {
        id: PHOTO_ID_2,
        image: image(PHOTO_ID_2),
        added_by: PHOTO_AUTHOR,
        created_at: '2026-12-04T07:30:00Z',
      },
    ],
    ...over,
  };
}

export function reportItem(over: Partial<Item> = {}): Item {
  return {
    ...EMPTY_ITEM,
    kind: 'photo_report',
    pitch: pitchRef(SIMILAR_ID, 'Коробка у школы 25'),
    author: null,
    since: '2026-12-04T08:00:00Z',
    photo: { id: PHOTO_ID, image: image(PHOTO_ID) },
    report_count: 3,
    reasons: [
      { code: 'people', count: 2 },
      { code: 'other', count: 1 },
    ],
    ...over,
  };
}

// Элемент чужого города модератора с CITY_OWN.
export const OTHER_CITY_ITEM = newItem({
  pitch: pitchRef(OTHER_PITCH_ID, 'Манеж «Спартак»', CITY_OTHER),
  author: { ...AUTHOR, nickname: 'artem_z' },
  since: '2026-12-02T10:00:00Z',
  flags: [],
});

export function photoReport(over: Partial<Report> = {}): Report {
  return {
    reason_code: 'people',
    comment: 'На фото мой ребёнок, уберите, пожалуйста',
    created_at: '2026-12-04T09:15:42.123456Z',
    ...over,
  };
}

// Предложение правки к опубликованному SIMILAR_ID: заметка и освещение отличаются от текущего.
export function editProposal(over: Partial<Proposal> = {}): Proposal {
  return {
    id: PROPOSAL_ID,
    pitch_id: SIMILAR_ID,
    pitch_name: 'Коробка у школы 25',
    city_id: CITY_OWN,
    city_currency: 'RUB',
    pitch_version: 5,
    status: 'pending',
    author: { ...AUTHOR, nickname: 'vova.sever' },
    rows: [
      {
        field: 'note',
        current: 'Вход со стороны стадиона',
        proposed: 'Вход со стороны парка, калитка открыта до 23:00',
      },
      { field: 'has_lighting', current: false, proposed: true },
    ],
    created_at: '2026-12-04T09:15:00Z',
    decided_at: null,
    reject_code: null,
    comment: null,
    ...over,
  };
}

// Сравнение времени жалоб без потери микросекунд (как timestamptz сервера): секунды — Date.parse, доля — цифрами.
function instant(s: string): [number, string] {
  const m = /^(.*T\d{2}:\d{2}:\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})$/.exec(s);
  return m ? [Date.parse(`${m[1]}${m[3]}`), (m[2] ?? '').padEnd(9, '0')] : [NaN, ''];
}
const notAfter = (a: string, b: string) => {
  const [x, y] = [instant(a), instant(b)];
  return x[0] < y[0] || (x[0] === y[0] && x[1] <= y[1]);
};

const EDIT_CODES = ['incorrect', 'no_change', 'inappropriate', 'other'] as const;

const isPhotoKind = (k: string) => k === 'photos' || k === 'photo_report';

export function pitchesServer(
  opts: {
    items?: Item[];
    pitches?: Pitch[];
    // жалобы по id фото; нет — пустой список
    reports?: Record<string, Report[]>;
    photosAvailable?: boolean;
    // города модератора: чужие элементы, карточки и поиск — как на сервере (нет / 404 / пусто)
    scope?: readonly string[];
    pageSize?: number;
    holdQueue?: () => Promise<void> | undefined;
    proposals?: Proposal[];
    answer?: Partial<Record<PitchOp, (d: PitchDecision) => Response | undefined>>;
  } = {},
) {
  const photosAvailable = opts.photosAvailable ?? true;
  const state = {
    items: opts.items ?? [newItem()],
    pitches: opts.pitches ?? [adminPitch()],
    reports: opts.reports ?? {},
    proposals: opts.proposals ?? [editProposal()],
  };
  const seen = {
    queue: [] as URLSearchParams[],
    background: [] as (string | null)[],
    cards: [] as string[],
    reports: [] as { pitchId: string; photoId: string }[],
    searches: [] as URLSearchParams[],
    proposals: [] as string[],
    decisions: [] as PitchDecision[],
  };
  const inScope = (cityId: string) => opts.scope === undefined || opts.scope.includes(cityId);
  const findPitch = (id: string) => state.pitches.find((p) => p.id === id && inScope(p.city_id));
  const notFound = () => problem(404, 'pitches.not_found');

  server.use(
    http.get('/v1/pitches/queue', async ({ request, response }) => {
      const url = new URL(request.url);
      const query = url.searchParams;
      seen.queue.push(query);
      seen.background.push(request.headers.get('X-WF-Background'));
      await opts.holdQueue?.();
      const kind = query.get('kind');
      const flag = query.get('flag');
      const city = query.get('city_id');
      const q = query.get('q')?.toLowerCase();
      const all = state.items.filter(
        (i) =>
          inScope(i.pitch.city_id) &&
          (photosAvailable || !isPhotoKind(i.kind)) &&
          (kind === null || i.kind === kind) &&
          (flag === null || i.flags.some((f) => f === flag)) &&
          (city === null || i.pitch.city_id === city) &&
          (q === undefined || i.pitch.name.toLowerCase().includes(q)),
      );
      const from = Number(query.get('cursor') ?? '0');
      const size = opts.pageSize ?? Number(query.get('limit') ?? '20');
      const items = all
        .slice(from, from + size)
        .map((i) =>
          photosAvailable ? i : { ...i, flags: i.flags.filter((f) => f !== 'no_photo') },
        );
      const next = from + size < all.length ? String(from + size) : null;
      return response(200).json({
        items,
        next_cursor: next,
        photos_available: photosAvailable,
      });
    }),
    http.get('/v1/pitches/{pitchId}', ({ params, response }) => {
      seen.cards.push(params.pitchId);
      const p = findPitch(params.pitchId);
      if (!p) return response.untyped(notFound());
      return response(200).json(
        photosAvailable ? p : { ...p, photos: [], photos_available: false },
      );
    }),
    http.get('/v1/pitches/{pitchId}/photos/{photoId}/reports', ({ params, response }) => {
      seen.reports.push({ pitchId: params.pitchId, photoId: params.photoId });
      const p = findPitch(params.pitchId);
      if (!p) return response.untyped(notFound());
      if (!p.photos.some((ph) => ph.id === params.photoId))
        return response.untyped(problem(404, 'pitches.photo_not_found'));
      return response(200).json({ items: state.reports[params.photoId] ?? [] });
    }),
    http.get('/v1/pitches', ({ request, response }) => {
      const query = new URL(request.url).searchParams;
      seen.searches.push(query);
      const city = query.get('city_id') ?? '';
      const q = query.get('q')?.toLowerCase();
      const statuses = query.getAll('status');
      const items = state.pitches
        .filter(
          (p) =>
            p.city_id === city &&
            inScope(p.city_id) &&
            (statuses.length === 0 || statuses.includes(p.status)) &&
            (q === undefined || p.name.toLowerCase().includes(q)),
        )
        .map((p) => ({
          id: p.id,
          name: p.name,
          address: p.address,
          city_id: p.city_id,
          status: p.status,
          location: p.location,
          version: p.version,
        }));
      return response(200).json({ items, next_cursor: null });
    }),
  );
  server.use(...decisionHandlers(state, seen, findPitch, inScope, opts.answer));
  return { state, seen };
}

type State = {
  pitches: Pitch[];
  reports: Record<string, Report[]>;
  proposals: Proposal[];
};

// Решения модератора и слияние: записать, дать answer ответить, иначе — как сервер (версия, статус, фото).
function decisionHandlers(
  state: State,
  seen: { decisions: PitchDecision[]; proposals: string[] },
  findPitch: (id: string) => Pitch | undefined,
  inScope: (cityId: string) => boolean,
  answer: Partial<Record<PitchOp, (d: PitchDecision) => Response | undefined>> = {},
) {
  const record = async (op: PitchOp, id: string, request: Request, photoId?: string) => {
    const body: unknown = await request.json().catch(() => null);
    const d: PitchDecision = { op, id, body, key: request.headers.get('Idempotency-Key') };
    if (photoId !== undefined) d.photoId = photoId;
    seen.decisions.push(d);
    return answer[op]?.(d);
  };
  const obj = (v: unknown): Record<string, unknown> =>
    v && typeof v === 'object' ? Object.fromEntries(Object.entries(v)) : {};
  const ids = (v: unknown) =>
    Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : [];
  // заменить поле в state: версия + 1, как сервер после записи
  const save = (p: Pitch, over: Partial<Pitch>): Pitch => {
    const next = { ...p, ...over, version: p.version + 1 };
    state.pitches = state.pitches.map((x) => (x.id === p.id ? next : x));
    return next;
  };
  const markReviewed = (p: Pitch, list: string[]) =>
    p.photos.map((ph) =>
      list.includes(ph.id) && ph.reviewed_at === null
        ? { ...ph, reviewed_at: '2026-12-05T10:00:00Z' }
        : ph,
    );
  const notFound = () => problem(404, 'pitches.not_found');
  const findProposal = (id: string) =>
    state.proposals.find((p) => p.id === id && inScope(p.city_id));

  return [
    http.post('/v1/pitches/{pitchId}/publish', async ({ params, request, response }) => {
      const r = await record('publish', params.pitchId, request);
      if (r) return response.untyped(r);
      const p = findPitch(params.pitchId);
      if (!p) return response.untyped(notFound());
      const photos = markReviewed(p, ids(obj(seen.decisions.at(-1)?.body).photo_ids));
      return response(200).json(save(p, { status: 'published', photos }));
    }),
    http.post('/v1/pitches/{pitchId}/reject', async ({ params, request, response }) => {
      const r = await record('reject', params.pitchId, request);
      if (r) return response.untyped(r);
      const p = findPitch(params.pitchId);
      if (!p) return response.untyped(notFound());
      return response(200).json(save(p, { status: 'rejected', photos: [] }));
    }),
    http.patch('/v1/pitches/{pitchId}', async ({ params, request, response }) => {
      const r = await record('update', params.pitchId, request);
      if (r) return response.untyped(r);
      const p = findPitch(params.pitchId);
      if (!p) return response.untyped(notFound());
      const patch = obj(seen.decisions.at(-1)?.body);
      delete patch.version;
      return response(200).json(save(p, patch));
    }),
    http.post('/v1/pitches/{pitchId}/close', async ({ params, request, response }) => {
      const r = await record('close', params.pitchId, request);
      if (r) return response.untyped(r);
      const p = findPitch(params.pitchId);
      if (!p) return response.untyped(notFound());
      return response(200).json(save(p, { status: 'closed' }));
    }),
    http.post('/v1/pitches/{pitchId}/merge', async ({ params, request, response }) => {
      const r = await record('merge', params.pitchId, request);
      if (r) return response.untyped(r);
      const p = findPitch(params.pitchId);
      if (!p) return response.untyped(notFound());
      const b = obj(seen.decisions.at(-1)?.body);
      return response(202).json({
        approval: approval({
          id: '0193b2d6-1a2b-7c3d-8e4f-5a6b7c8d9e01',
          action: 'pitches.merge',
          permission: 'pitches.pitches.merge',
          scope_city_id: p.city_id,
          payload: {
            v: 1,
            source_id: p.id,
            target_id: b.into_pitch_id,
            city_id: p.city_id,
            source_version: b.source_version,
            target_version: b.target_version,
            reason_code: b.reason_code,
            comment: b.comment,
          },
        }),
      });
    }),
    http.post('/v1/pitches/{pitchId}/photos/review', async ({ params, request, response }) => {
      const r = await record('review', params.pitchId, request);
      if (r) return response.untyped(r);
      const p = findPitch(params.pitchId);
      if (!p) return response.untyped(notFound());
      const photos = markReviewed(p, ids(obj(seen.decisions.at(-1)?.body).photo_ids));
      state.pitches = state.pitches.map((x) => (x.id === p.id ? { ...p, photos } : x));
      return response(200).json({ ...p, photos });
    }),
    http.post(
      '/v1/pitches/{pitchId}/photos/{photoId}/take-down',
      async ({ params, request, response }) => {
        const r = await record('take_down', params.pitchId, request, params.photoId);
        if (r) return response.untyped(r);
        const p = findPitch(params.pitchId);
        if (!p) return response.untyped(notFound());
        if (!p.photos.some((ph) => ph.id === params.photoId))
          return response.untyped(problem(404, 'pitches.photo_not_found'));
        const next = { ...p, photos: p.photos.filter((ph) => ph.id !== params.photoId) };
        state.pitches = state.pitches.map((x) => (x.id === p.id ? next : x));
        delete state.reports[params.photoId];
        return response(200).json(next);
      },
    ),
    http.post(
      '/v1/pitches/{pitchId}/photos/{photoId}/reports/dismiss',
      async ({ params, request, response }) => {
        const r = await record('dismiss', params.pitchId, request, params.photoId);
        if (r) return response.untyped(r);
        const p = findPitch(params.pitchId);
        if (!p) return response.untyped(notFound());
        const until = obj(seen.decisions.at(-1)?.body).reported_until;
        const open = state.reports[params.photoId] ?? [];
        state.reports[params.photoId] =
          typeof until === 'string' ? open.filter((x) => !notAfter(x.created_at, until)) : open;
        return response(200).json(p);
      },
    ),
    http.get('/v1/pitch-edit-proposals/{proposalId}', ({ params, response }) => {
      seen.proposals.push(params.proposalId);
      const p = findProposal(params.proposalId);
      if (!p) return response.untyped(problem(404, 'pitches.proposal_not_found'));
      return response(200).json(p);
    }),
    http.post(
      '/v1/pitch-edit-proposals/{proposalId}/accept',
      async ({ params, request, response }) => {
        const r = await record('accept', params.proposalId, request);
        if (r) return response.untyped(r);
        const p = findProposal(params.proposalId);
        if (!p) return response.untyped(problem(404, 'pitches.proposal_not_found'));
        const next: Proposal = { ...p, status: 'accepted', decided_at: '2026-12-05T10:00:00Z' };
        state.proposals = state.proposals.map((x) => (x.id === p.id ? next : x));
        return response(200).json(next);
      },
    ),
    http.post(
      '/v1/pitch-edit-proposals/{proposalId}/reject',
      async ({ params, request, response }) => {
        const r = await record('reject_proposal', params.proposalId, request);
        if (r) return response.untyped(r);
        const p = findProposal(params.proposalId);
        if (!p) return response.untyped(problem(404, 'pitches.proposal_not_found'));
        const b = obj(seen.decisions.at(-1)?.body);
        const next: Proposal = {
          ...p,
          status: 'rejected',
          decided_at: '2026-12-05T10:00:00Z',
          reject_code: EDIT_CODES.find((c) => c === b.reason_code) ?? null,
          comment: typeof b.comment === 'string' ? b.comment : null,
        };
        state.proposals = state.proposals.map((x) => (x.id === p.id ? next : x));
        return response(200).json(next);
      },
    ),
  ];
}
