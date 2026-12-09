-- Чтения поля игроком (спека pitches §3.6, R2, R5, R7): карточка, живые фото, список города, «рядом», «Мои площадки».
-- «Живое» фото — строка pitch_photos, чей объект media в состоянии uploaded, processing или ready (R5); обложка списка —
-- первое по времени живое фото в состоянии ready (cover_id = нулевой uuid — обложки нет: sqlc не выводит NULL у LEFT JOIN
-- LATERAL). Перечисления читаются как text.

-- name: ReadPitch :one
-- карточка поля; own_open_proposal — у смотрящего есть открытое предложение правки к полю (can_propose_edit, R13)
SELECT p.id, p.city_id, p.district_id, p.name, p.address,
       ST_Y(p.location::geometry)::float8 AS lat,
       ST_X(p.location::geometry)::float8 AS lon,
       p.surface::text AS surface, p.kind::text AS kind, p.formats::text[] AS formats,
       p.has_lighting, p.has_changing_rooms, p.has_parking, p.bookable, p.free,
       p.price_per_hour_minor, p.currency, p.note,
       p.submitted_by, p.status::text AS status, p.reviewed_at, p.reject_code, p.reject_comment, p.merged_into_id,
       p.version, p.created_at,
       EXISTS (SELECT 1 FROM pitch_edit_proposals e
                WHERE e.pitch_id = p.id AND e.proposed_by = @viewer_id AND e.status = 'pending') AS own_open_proposal
  FROM pitches p
 WHERE p.id = @id;

-- name: LivePhotos :many
-- живые фото поля по времени добавления (первое — обложка карточки)
SELECT pp.object_id, pp.added_by_user
  FROM pitch_photos pp
  JOIN media_read_objects o ON o.id = pp.object_id
 WHERE pp.pitch_id = @pitch_id AND o.state IN ('uploaded', 'processing', 'ready')
 ORDER BY pp.created_at, pp.object_id;

-- name: NormalizeQuery :one
-- форма поиска q (R7): то же выражение, что у name_normalized (0031) — normalize_text NFKC-копии; пустая — 400.
-- Любой ввод, сравниваемый с name_normalized, — через NFKC (правило модуля)
SELECT normalize_text(normalize(@q::text, NFKC))::text AS q;

-- name: ListCityPitches :many
-- опубликованные поля города (спека §3.6): фильтры — пустой массив или NULL = без фильтра; format — поле принимает
-- хотя бы один из форматов; q — подстрока name_normalized; порядок и курсор — (name_normalized, id) (R2)
SELECT p.id, p.name, p.name_normalized, p.district_id,
       ST_Y(p.location::geometry)::float8 AS lat,
       ST_X(p.location::geometry)::float8 AS lon,
       p.surface::text AS surface, p.kind::text AS kind, p.formats::text[] AS formats,
       p.free, p.price_per_hour_minor, p.currency, p.status::text AS status,
       coalesce(c.object_id, '00000000-0000-0000-0000-000000000000'::uuid) AS cover_id
  FROM pitches p
  LEFT JOIN LATERAL (
       SELECT pp.object_id
         FROM pitch_photos pp
         JOIN media_read_objects o ON o.id = pp.object_id
        WHERE pp.pitch_id = p.id AND o.state = 'ready'
        ORDER BY pp.created_at, pp.object_id
        LIMIT 1) c ON true
 WHERE p.city_id = @city_id
   AND p.status = 'published'
   AND (cardinality(@kinds::text[]) = 0 OR p.kind::text = ANY (@kinds::text[]))
   AND (cardinality(@surfaces::text[]) = 0 OR p.surface::text = ANY (@surfaces::text[]))
   AND (cardinality(@formats::text[]) = 0 OR p.formats::text[] && @formats::text[])
   AND (sqlc.narg(free)::boolean IS NULL OR p.free = sqlc.narg(free)::boolean)
   AND (sqlc.narg(q)::text IS NULL OR strpos(p.name_normalized, sqlc.narg(q)::text) > 0)
   AND (NOT @after::boolean OR (p.name_normalized, p.id) > (@after_name::text, @after_id::uuid))
 ORDER BY p.name_normalized, p.id
 LIMIT sqlc.arg(row_limit)::bigint;

-- name: NearbyPitches :many
-- поля в радиусе пина (спека §3.2 п. 1): кандидаты nearby_pitches (pending и published), из них — опубликованные и
-- свои на проверке; по расстоянию (то же ST_Distance по geography, что у функции). sqlc не разбирает табличную функцию
-- во FROM — она здесь подзапросом кандидатов
SELECT p.id, p.name, p.district_id,
       ST_Y(p.location::geometry)::float8 AS lat,
       ST_X(p.location::geometry)::float8 AS lon,
       p.surface::text AS surface, p.kind::text AS kind, p.formats::text[] AS formats,
       p.free, p.price_per_hour_minor, p.currency, p.status::text AS status,
       ST_Distance(p.location, ST_MakePoint(@lon::float8, @lat::float8)::geography)::float8 AS distance_m,
       coalesce(c.object_id, '00000000-0000-0000-0000-000000000000'::uuid) AS cover_id
  FROM pitches p
  LEFT JOIN LATERAL (
       SELECT pp.object_id
         FROM pitch_photos pp
         JOIN media_read_objects o ON o.id = pp.object_id
        WHERE pp.pitch_id = p.id AND o.state = 'ready'
        ORDER BY pp.created_at, pp.object_id
        LIMIT 1) c ON true
 WHERE p.id IN (SELECT n.id FROM nearby_pitches(@city_id::uuid, @lat::float8, @lon::float8, @radius_m::float8) n)
   AND (p.status = 'published' OR p.submitted_by = @viewer_id)
 ORDER BY distance_m, p.id;

-- name: ListMyPitches :many
-- свои поля всех статусов, новые сверху; курсор — (created_at, id) (page v1)
SELECT p.id, p.city_id, p.name, p.district_id,
       ST_Y(p.location::geometry)::float8 AS lat,
       ST_X(p.location::geometry)::float8 AS lon,
       p.surface::text AS surface, p.kind::text AS kind, p.formats::text[] AS formats,
       p.free, p.price_per_hour_minor, p.currency, p.status::text AS status,
       p.reject_code, p.reject_comment, p.created_at,
       coalesce(c.object_id, '00000000-0000-0000-0000-000000000000'::uuid) AS cover_id
  FROM pitches p
  LEFT JOIN LATERAL (
       SELECT pp.object_id
         FROM pitch_photos pp
         JOIN media_read_objects o ON o.id = pp.object_id
        WHERE pp.pitch_id = p.id AND o.state = 'ready'
        ORDER BY pp.created_at, pp.object_id
        LIMIT 1) c ON true
 WHERE p.submitted_by = @user_id
   AND (NOT @after::boolean OR (p.created_at, p.id) < (@after_at::timestamptz, @after_id::uuid))
 ORDER BY p.created_at DESC, p.id DESC
 LIMIT sqlc.arg(row_limit)::bigint;
