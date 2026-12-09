-- Чтения админки (спека pitches §7.1–§7.2, §7.4, §3.5.1–§3.5.2, план Task 8): очередь модератора, поиск полей города,
-- карточка поля, предложение правки, открытые жалобы на фото. Только чтения под ролью admin; сценарий читает в одной
-- транзакции REPEATABLE READ только для чтения — страница очереди и её подробности из одного снимка. «Живое» фото —
-- объект media_read_objects в uploaded, processing или ready (R5). Скоуп модератора — параметры all_cities/city_ids
-- (глобальная роль — all_cities; модератор — его города). Перечисления читаются как text.

-- name: QueuePage :many
-- страница очереди: четыре вида одним UNION ALL с общим порядком «старые сверху» (since, item_id) и курсором по этой
-- паре (ключ элемента: new и photos — id поля, edit — id предложения, photo_report — id фото). new — поле pending
-- (since — добавление), флаги §7.4 считаются здесь же: duplicate_nearby — nearby_pitches (pending и published в
-- radius_m, кроме самого поля), no_photo — живых фото нет (только при photos_available), far_from_center — дальше far_m
-- от центра города по сфере (ST_Distance(…, false), как гаверсинус домена); edit — предложение pending; photos — поле
-- published или closed с живыми непросмотренными фото (since — самое старое); photo_report — живое фото с открытыми
-- жалобами (since — самая старая). Без хранилища (photos_available = false) элементов фото нет. q — подстрока
-- name_normalized поля; kind и flag — фильтры (у flag — только элементы new)
WITH items AS (
     SELECT 'new'::text AS kind, p.id AS item_id, p.id AS pitch_id, p.created_at AS since,
            array_remove(ARRAY[
                CASE WHEN EXISTS (
                     SELECT 1
                       FROM nearby_pitches(p.city_id, ST_Y(p.location::geometry), ST_X(p.location::geometry),
                                           sqlc.arg(radius_m)::float8) n
                      WHERE n.id <> p.id) THEN 'duplicate_nearby' END,
                CASE WHEN sqlc.arg(photos_available)::boolean AND NOT EXISTS (
                     SELECT 1
                       FROM pitch_photos pp
                       JOIN media_read_objects o ON o.id = pp.object_id
                      WHERE pp.pitch_id = p.id AND o.state IN ('uploaded', 'processing', 'ready')) THEN 'no_photo' END,
                CASE WHEN ST_Distance(p.location, s.centroid, false) > sqlc.arg(far_m)::float8
                     THEN 'far_from_center' END
            ], NULL)::text[] AS flags
       FROM pitches p
       JOIN geo_read_city_settings s ON s.city_id = p.city_id
      WHERE p.status = 'pending'
        AND (sqlc.arg(all_cities)::boolean OR p.city_id = ANY (sqlc.arg(city_ids)::uuid[]))
        AND (sqlc.narg(city_id)::uuid IS NULL OR p.city_id = sqlc.narg(city_id)::uuid)
        AND (sqlc.narg(q)::text IS NULL OR strpos(p.name_normalized, sqlc.narg(q)::text) > 0)
     UNION ALL
     SELECT 'edit'::text, e.id, p.id, e.created_at, '{}'::text[]
       FROM pitch_edit_proposals e
       JOIN pitches p ON p.id = e.pitch_id
      WHERE e.status = 'pending'
        AND (sqlc.arg(all_cities)::boolean OR p.city_id = ANY (sqlc.arg(city_ids)::uuid[]))
        AND (sqlc.narg(city_id)::uuid IS NULL OR p.city_id = sqlc.narg(city_id)::uuid)
        AND (sqlc.narg(q)::text IS NULL OR strpos(p.name_normalized, sqlc.narg(q)::text) > 0)
     UNION ALL
     SELECT 'photos'::text, p.id, p.id, min(pp.created_at), '{}'::text[]
       FROM pitches p
       JOIN pitch_photos pp ON pp.pitch_id = p.id
       JOIN media_read_objects o ON o.id = pp.object_id
      WHERE sqlc.arg(photos_available)::boolean
        AND p.status IN ('published', 'closed')
        AND pp.reviewed_at IS NULL
        AND o.state IN ('uploaded', 'processing', 'ready')
        AND (sqlc.arg(all_cities)::boolean OR p.city_id = ANY (sqlc.arg(city_ids)::uuid[]))
        AND (sqlc.narg(city_id)::uuid IS NULL OR p.city_id = sqlc.narg(city_id)::uuid)
        AND (sqlc.narg(q)::text IS NULL OR strpos(p.name_normalized, sqlc.narg(q)::text) > 0)
      GROUP BY p.id
     UNION ALL
     SELECT 'photo_report'::text, pp.object_id, p.id, min(r.created_at), '{}'::text[]
       FROM pitch_photo_reports r
       JOIN pitch_photos pp ON pp.object_id = r.object_id
       JOIN pitches p ON p.id = pp.pitch_id
       JOIN media_read_objects o ON o.id = pp.object_id
      WHERE sqlc.arg(photos_available)::boolean
        AND r.resolved_at IS NULL
        AND o.state IN ('uploaded', 'processing', 'ready')
        AND (sqlc.arg(all_cities)::boolean OR p.city_id = ANY (sqlc.arg(city_ids)::uuid[]))
        AND (sqlc.narg(city_id)::uuid IS NULL OR p.city_id = sqlc.narg(city_id)::uuid)
        AND (sqlc.narg(q)::text IS NULL OR strpos(p.name_normalized, sqlc.narg(q)::text) > 0)
      GROUP BY pp.object_id, p.id
)
SELECT i.kind, i.item_id, i.pitch_id, i.since, i.flags
  FROM items i
 WHERE (sqlc.narg(kind)::text IS NULL OR i.kind = sqlc.narg(kind)::text)
   AND (sqlc.narg(flag)::text IS NULL OR sqlc.narg(flag)::text = ANY (i.flags))
   AND (NOT sqlc.arg(after)::boolean
        OR (i.since, i.item_id) > (sqlc.arg(after_since)::timestamptz, sqlc.arg(after_id)::uuid))
 ORDER BY i.since, i.item_id
 LIMIT sqlc.arg(row_limit)::bigint;

-- name: QueuePitches :many
-- поля страницы очереди: название, город (каноническое название — на случай выключенной страны), автор поля
SELECT p.id, p.name, p.city_id, s.city_name, p.submitted_by, u.nickname::text AS nickname, u.deleted
  FROM pitches p
  JOIN geo_read_city_settings s ON s.city_id = p.city_id
  JOIN identity_read_users u ON u.id = p.submitted_by
 WHERE p.id = ANY (@ids::uuid[]);

-- name: QueueProposalAuthors :many
-- авторы предложений элементов edit
SELECT e.id, e.proposed_by, u.nickname::text AS nickname, u.deleted
  FROM pitch_edit_proposals e
  JOIN identity_read_users u ON u.id = e.proposed_by
 WHERE e.id = ANY (@ids::uuid[]);

-- name: QueueUnreviewedPhotos :many
-- живые непросмотренные фото полей элементов photos, старые первыми, с автором
SELECT pp.object_id, pp.pitch_id, pp.added_by_user, u.nickname::text AS nickname, u.deleted, pp.created_at
  FROM pitch_photos pp
  JOIN media_read_objects o ON o.id = pp.object_id
  JOIN identity_read_users u ON u.id = pp.added_by_user
 WHERE pp.pitch_id = ANY (@pitch_ids::uuid[])
   AND pp.reviewed_at IS NULL
   AND o.state IN ('uploaded', 'processing', 'ready')
 ORDER BY pp.created_at, pp.object_id;

-- name: QueueReportReasons :many
-- причины открытых жалоб фото элементов photo_report с количеством — без комментариев (Р36: их читает только право
-- pitches.photo_reports.read ручкой listPitchPhotoReports)
SELECT r.object_id, r.reason_code, count(*)::int AS reports
  FROM pitch_photo_reports r
 WHERE r.object_id = ANY (@object_ids::uuid[])
   AND r.resolved_at IS NULL
 GROUP BY r.object_id, r.reason_code
 ORDER BY r.object_id, r.reason_code;

-- name: SearchPitches :many
-- поиск полей города (searchPitchesAdmin): статусы — пустой массив = все; q — подстрока name_normalized; порядок и
-- курсор — (name_normalized, id), как у списка города (R2)
SELECT p.id, p.name, p.name_normalized, p.address, p.city_id, p.status::text AS status,
       ST_Y(p.location::geometry)::float8 AS lat,
       ST_X(p.location::geometry)::float8 AS lon,
       p.version
  FROM pitches p
 WHERE p.city_id = @city_id
   AND (cardinality(@statuses::text[]) = 0 OR p.status::text = ANY (@statuses::text[]))
   AND (sqlc.narg(q)::text IS NULL OR strpos(p.name_normalized, sqlc.narg(q)::text) > 0)
   AND (NOT @after::boolean OR (p.name_normalized, p.id) > (@after_name::text, @after_id::uuid))
 ORDER BY p.name_normalized, p.id
 LIMIT sqlc.arg(row_limit)::bigint;

-- name: AdminReadPitch :one
-- карточка поля для сотрудника: все поля, решение, автор, каноническое название города, валюта его страны (новая цена
-- сохранится в ней; есть и при выключенной стране) и расстояние до его центра по сфере (флаг far_from_center, §7.4)
SELECT p.id, p.city_id, s.city_name, s.currency AS city_currency, p.district_id, p.name, p.address,
       ST_Y(p.location::geometry)::float8 AS lat,
       ST_X(p.location::geometry)::float8 AS lon,
       p.surface::text AS surface, p.kind::text AS kind, p.formats::text[] AS formats,
       p.has_lighting, p.has_changing_rooms, p.has_parking, p.bookable, p.free,
       p.price_per_hour_minor, p.currency, p.note, p.status::text AS status, p.merged_into_id,
       p.submitted_by, u.nickname::text AS nickname, u.deleted,
       p.reviewed_at, p.reviewed_by_label, p.reject_code, p.reject_comment, p.closed_at, p.close_code,
       p.version, p.created_at, p.updated_at,
       ST_Distance(p.location, s.centroid, false)::float8 AS center_distance_m
  FROM pitches p
  JOIN geo_read_city_settings s ON s.city_id = p.city_id
  JOIN identity_read_users u ON u.id = p.submitted_by
 WHERE p.id = @id;

-- name: AdminPitchPhotos :many
-- живые фото поля по времени добавления (первое — обложка) с отметкой просмотра и автором
SELECT pp.object_id, pp.added_by_user, u.nickname::text AS nickname, u.deleted, pp.created_at, pp.reviewed_at
  FROM pitch_photos pp
  JOIN media_read_objects o ON o.id = pp.object_id
  JOIN identity_read_users u ON u.id = pp.added_by_user
 WHERE pp.pitch_id = @pitch_id AND o.state IN ('uploaded', 'processing', 'ready')
 ORDER BY pp.created_at, pp.object_id;

-- name: SimilarPitches :many
-- похожие (§3.10 п. 1): кандидаты nearby_pitches (pending и published в radius_m), кроме самого поля, ближние первыми;
-- табличная функция — подзапросом (sqlc не разбирает её во FROM), расстояние — тем же ST_Distance по geography
SELECT p.id, p.name, p.status::text AS status,
       ST_Distance(p.location, ST_MakePoint(@lon::float8, @lat::float8)::geography)::float8 AS distance_m
  FROM pitches p
 WHERE p.id IN (SELECT n.id FROM nearby_pitches(@city_id::uuid, @lat::float8, @lon::float8, @radius_m::float8) n)
   AND p.id <> @id
 ORDER BY distance_m, p.id;

-- name: OpenProposals :many
-- открытые предложения поля, старые первыми, с автором
SELECT e.id, e.proposed_by, u.nickname::text AS nickname, u.deleted, e.created_at
  FROM pitch_edit_proposals e
  JOIN identity_read_users u ON u.id = e.proposed_by
 WHERE e.pitch_id = @pitch_id AND e.status = 'pending'
 ORDER BY e.created_at, e.id;

-- name: AdminReadProposal :one
-- предложение для сотрудника: хранимые changes, решение, автор, город и валюта его страны, текущее название и версия
-- поля
SELECT e.id, e.pitch_id, e.proposed_by, u.nickname::text AS nickname, u.deleted, e.changes, e.status::text AS status, e.reject_code,
       e.comment, e.created_at, e.decided_at, p.city_id, s.currency AS city_currency, p.name AS pitch_name,
       p.version AS pitch_version
  FROM pitch_edit_proposals e
  JOIN pitches p ON p.id = e.pitch_id
  JOIN geo_read_city_settings s ON s.city_id = p.city_id
  JOIN identity_read_users u ON u.id = e.proposed_by
 WHERE e.id = @id;

-- name: OpenPhotoReports :many
-- открытые жалобы на фото, старые первыми: причина, комментарий, время (микросекунды — граница reported_until);
-- без жалобщика
SELECT r.reason_code, r.comment, r.created_at
  FROM pitch_photo_reports r
 WHERE r.object_id = @object_id AND r.resolved_at IS NULL
 ORDER BY r.created_at, r.id;
