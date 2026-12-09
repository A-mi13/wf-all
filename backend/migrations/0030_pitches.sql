-- 0030_pitches.sql
-- pitches: поля, фото, предложения правки, жалобы на фото (спека docs/superpowers/specs/2026-12-03-pitches-design.md §5;
-- план pitches, Task 3). Заготовка 0005 приводится к модели модуля одной транзакцией:
--   * предохранитель первым оператором: строки 0005 не выразить в новой схеме без выдуманных значений (сотрудник
--     решения, код причины, форматы) — понятный отказ вместо 23502/23514 (§5.1 п. 0);
--   * покрытия + rubber, sport_floor (enum пересоздаётся через text); статус — новый тип pitch_status;
--   * reviewed_by (FK на users — модераторы не игроки), reject_reason, photo_urls, deleted_at, admin_phone (П7)
--     удаляются; переименования по контракту; решение модератора — staff_id и снимок имени без FK;
--   * id и время — из Go (умолчаний gen_random_uuid() и now() нет), поэтому и триггера set_updated_at нет: он
--     перезаписал бы время из clock.Clock;
--   * CHECK пар «статус — поля»: правило каждого статуса задаёт все поля решения, поэтому правила взаимоисключающие;
--   * pitch_photos, pitch_edit_proposals, pitch_photo_reports (§5.2); nearby_pitches заново (тип возврата другой —
--     DROP + CREATE); pitches_read_pitches (§5.4). Права ролей — ветка pitches в grants.sql (§5.3).

-- +goose Up

-- +goose StatementBegin
DO $$ BEGIN IF EXISTS (SELECT 1 FROM pitches) THEN RAISE EXCEPTION '0030: в pitches есть строки — схема 0005 не переносится автоматически; исправьте или удалите их вручную и повторите migrate up'; END IF; END $$;
-- +goose StatementEnd

-- предикаты индексов ссылаются на status и deleted_at; функция возвращает старый набор колонок
DROP INDEX pitches_city_idx;
DROP INDEX pitches_moderation_queue_idx;
DROP FUNCTION nearby_pitches(uuid, double precision, double precision, double precision);
DROP TRIGGER pitches_updated_at ON pitches;

-- покрытия (спека §3.7): ALTER TYPE … DROP VALUE нет, а добавленное значение нельзя использовать в той же
-- транзакции — пересоздание через text
ALTER TABLE pitches ALTER COLUMN surface TYPE text;
DROP TYPE pitch_surface;
CREATE TYPE pitch_surface AS ENUM (
    'artificial', 'natural', 'ground', 'parquet', 'asphalt', 'sand', 'rubber', 'sport_floor'
);
ALTER TABLE pitches ALTER COLUMN surface TYPE pitch_surface USING surface::pitch_surface;

-- статус (спека §4); moderation_status больше нигде не используется. NOT NULL без умолчания — таблица пуста
ALTER TABLE pitches DROP COLUMN status;
DROP TYPE moderation_status;
CREATE TYPE pitch_status AS ENUM ('pending', 'published', 'rejected', 'closed', 'merged');
ALTER TABLE pitches ADD COLUMN status pitch_status NOT NULL;

ALTER TABLE pitches RENAME COLUMN is_bookable TO bookable;
ALTER TABLE pitches RENAME COLUMN is_free TO free;
ALTER TABLE pitches RENAME COLUMN typical_price_minor TO price_per_hour_minor;
ALTER TABLE pitches RENAME COLUMN admin_note TO note;

ALTER TABLE pitches
    DROP COLUMN reviewed_by,
    DROP COLUMN reject_reason,
    DROP COLUMN photo_urls,
    DROP COLUMN deleted_at,
    DROP COLUMN admin_phone,
    ALTER COLUMN id DROP DEFAULT,
    ALTER COLUMN created_at DROP DEFAULT,
    ALTER COLUMN updated_at DROP DEFAULT,
    -- '{}' из 0005 всегда нарушает pitches_formats_len: без умолчания пропуск formats — 23502, а не 23514
    ALTER COLUMN formats DROP DEFAULT,
    -- строка users не удаляется никогда (анонимизация); поле — «надгробие», его не удаляют
    ALTER COLUMN submitted_by SET NOT NULL,
    DROP CONSTRAINT pitches_submitted_by_fkey,
    ADD CONSTRAINT pitches_submitted_by_fkey FOREIGN KEY (submitted_by) REFERENCES users (id) ON DELETE RESTRICT,
    DROP CONSTRAINT pitches_merged_into_id_fkey,
    ADD CONSTRAINT pitches_merged_into_id_fkey FOREIGN KEY (merged_into_id) REFERENCES pitches (id) ON DELETE RESTRICT,
    -- цена 0 — это free: правило заменяет pitches_price_range
    DROP CONSTRAINT pitches_price_non_negative,
    -- решение модератора: сотрудник без FK (как captain_applications), имя — снимком
    ADD COLUMN reviewed_by_staff_id uuid,
    ADD COLUMN reviewed_by_label    text,
    ADD COLUMN reject_code          text,
    ADD COLUMN reject_comment       text,
    ADD COLUMN closed_at            timestamptz,
    ADD COLUMN close_code           text,
    ADD COLUMN version              bigint NOT NULL DEFAULT 1,
    -- список, поиск и подтверждение слияния (backend-schema.md: индекс — по генерируемой колонке)
    ADD COLUMN name_normalized      text GENERATED ALWAYS AS (normalize_text(name)) STORED;

-- длины — символами после обрезки, как домен (спека §3.3); коды причин — открытый enum, список в коде и контракте
ALTER TABLE pitches
    ADD CONSTRAINT pitches_name_len CHECK (char_length(btrim(name)) BETWEEN 1 AND 80),
    ADD CONSTRAINT pitches_address_len CHECK (char_length(btrim(address)) BETWEEN 1 AND 200),
    ADD CONSTRAINT pitches_note_len CHECK (note IS NULL OR char_length(btrim(note)) BETWEEN 1 AND 300),
    -- 1–6 без повторов; подзапрос в CHECK нельзя — значения match_format поимённо (новое значение — строка здесь)
    ADD CONSTRAINT pitches_formats_len CHECK (
        cardinality(formats) BETWEEN 1 AND 6
        AND array_position(formats, NULL) IS NULL
        AND cardinality(array_positions(formats, '5x5')) <= 1
        AND cardinality(array_positions(formats, '6x6')) <= 1
        AND cardinality(array_positions(formats, '7x7')) <= 1
        AND cardinality(array_positions(formats, '8x8')) <= 1
        AND cardinality(array_positions(formats, '9x9')) <= 1
        AND cardinality(array_positions(formats, '11x11')) <= 1),
    ADD CONSTRAINT pitches_price_range CHECK (
        price_per_hour_minor IS NULL OR price_per_hour_minor BETWEEN 1 AND 10000000000),
    ADD CONSTRAINT pitches_reject_comment_len CHECK (
        reject_comment IS NULL OR char_length(btrim(reject_comment)) BETWEEN 1 AND 1000),
    ADD CONSTRAINT pitches_codes_format CHECK (
        (reject_code IS NULL OR reject_code ~ '^[a-z][a-z_]*$')
        AND (close_code IS NULL OR close_code ~ '^[a-z][a-z_]*$')),
    -- пары «статус — поля» (спека §4, §5.1 п. 5): правило статуса задаёт все поля решения
    ADD CONSTRAINT pitches_status_pending CHECK (status <> 'pending' OR (
        reviewed_at IS NULL AND reviewed_by_staff_id IS NULL AND reviewed_by_label IS NULL
        AND reject_code IS NULL AND reject_comment IS NULL
        AND closed_at IS NULL AND close_code IS NULL AND merged_into_id IS NULL)),
    ADD CONSTRAINT pitches_status_published CHECK (status <> 'published' OR (
        reviewed_at IS NOT NULL AND reviewed_by_staff_id IS NOT NULL AND reviewed_by_label IS NOT NULL
        AND reject_code IS NULL AND reject_comment IS NULL
        AND closed_at IS NULL AND close_code IS NULL AND merged_into_id IS NULL)),
    ADD CONSTRAINT pitches_status_rejected CHECK (status <> 'rejected' OR (
        reject_code IS NOT NULL
        AND (reviewed_at IS NULL) = (reviewed_by_staff_id IS NULL)
        AND (reviewed_at IS NULL) = (reviewed_by_label IS NULL)
        AND closed_at IS NULL AND close_code IS NULL AND merged_into_id IS NULL)),
    -- закрыть можно только опубликованное — решение публикации остаётся в строке
    ADD CONSTRAINT pitches_status_closed CHECK (status <> 'closed' OR (
        closed_at IS NOT NULL AND close_code IS NOT NULL
        AND reviewed_at IS NOT NULL AND reviewed_by_staff_id IS NOT NULL AND reviewed_by_label IS NOT NULL
        AND reject_code IS NULL AND reject_comment IS NULL AND merged_into_id IS NULL)),
    -- слито опубликованное — решение есть, слит pending — решения нет (видимость merged, R6 плана)
    ADD CONSTRAINT pitches_status_merged CHECK (status <> 'merged' OR (
        merged_into_id IS NOT NULL AND merged_into_id <> id
        AND (reviewed_at IS NULL) = (reviewed_by_staff_id IS NULL)
        AND (reviewed_at IS NULL) = (reviewed_by_label IS NULL)
        AND reject_code IS NULL AND reject_comment IS NULL AND closed_at IS NULL AND close_code IS NULL));

-- Фото поля (спека §3.5, §5.2): объект media без FK (спека media §2.4); reviewed_* — модератор видел (§3.5.1)
CREATE TABLE pitch_photos (
    object_id            uuid        PRIMARY KEY,
    pitch_id             uuid        NOT NULL REFERENCES pitches (id) ON DELETE RESTRICT,
    added_by_user        uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    created_at           timestamptz NOT NULL,
    reviewed_at          timestamptz,
    reviewed_by_staff_id uuid,
    reviewed_by_label    text,
    CONSTRAINT pitch_photos_reviewed_all_or_none CHECK (
        (reviewed_at IS NULL) = (reviewed_by_staff_id IS NULL)
        AND (reviewed_at IS NULL) = (reviewed_by_label IS NULL))
);

-- Жалобы на фото (спека §3.5.2): строка на каждую жалобу; комментарий стирается при решении. Каскад от фото исполняет
-- ссылочный триггер от имени владельца — DELETE на жалобы ролям не нужен (grants.sql)
CREATE TABLE pitch_photo_reports (
    id                   uuid        PRIMARY KEY,
    object_id            uuid        NOT NULL REFERENCES pitch_photos (object_id) ON DELETE CASCADE,
    reporter_id          uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    reason_code          text        NOT NULL,
    comment              text,
    created_at           timestamptz NOT NULL,
    resolved_at          timestamptz,
    resolved_by_staff_id uuid,
    resolved_by_label    text,
    CONSTRAINT pitch_photo_reports_reason_format CHECK (reason_code ~ '^[a-z][a-z_]*$'),
    CONSTRAINT pitch_photo_reports_comment CHECK (comment IS NULL OR (
        char_length(btrim(comment)) BETWEEN 1 AND 200 AND resolved_at IS NULL)),
    CONSTRAINT pitch_photo_reports_resolved_all_or_none CHECK (
        (resolved_at IS NULL) = (resolved_by_staff_id IS NULL)
        AND (resolved_at IS NULL) = (resolved_by_label IS NULL))
);

-- Предложения правки (спека §3.4, П2): changes — ключи PitchUpdate (поля §3.3 без city_id и currency), значения
-- проверяет домен (ParsePatch)
CREATE TYPE pitch_edit_status AS ENUM ('pending', 'accepted', 'rejected', 'withdrawn', 'closed');

CREATE TABLE pitch_edit_proposals (
    id                   uuid              PRIMARY KEY,
    pitch_id             uuid              NOT NULL REFERENCES pitches (id) ON DELETE RESTRICT,
    proposed_by          uuid              NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    changes              jsonb             NOT NULL,
    status               pitch_edit_status NOT NULL,
    reviewed_by_staff_id uuid,
    reviewed_by_label    text,
    reject_code          text,
    comment              text,
    decided_at           timestamptz,
    version              bigint            NOT NULL DEFAULT 1,
    created_at           timestamptz       NOT NULL,
    updated_at           timestamptz       NOT NULL,
    -- CASE — порядок вычисления: вычитание ключей у скаляра — ошибка, а не false
    CONSTRAINT pitch_edit_proposals_changes_keys CHECK (CASE WHEN jsonb_typeof(changes) = 'object' THEN
        changes <> '{}'::jsonb
        AND changes - ARRAY['name', 'address', 'location', 'district_id', 'surface', 'kind', 'formats', 'has_lighting',
                            'has_changing_rooms', 'has_parking', 'bookable', 'free', 'price_per_hour_minor',
                            'note']::text[] = '{}'::jsonb
        ELSE false END),
    -- решение сотрудника — у accepted и rejected; отзыв автором и закрытие поля — без сотрудника
    CONSTRAINT pitch_edit_proposals_status_fields CHECK (
        (reviewed_by_staff_id IS NOT NULL) = (status IN ('accepted', 'rejected'))
        AND (reviewed_by_label IS NOT NULL) = (status IN ('accepted', 'rejected'))
        AND (reject_code IS NOT NULL) = (status = 'rejected')
        AND (decided_at IS NOT NULL) = (status <> 'pending')),
    CONSTRAINT pitch_edit_proposals_reject_code_format CHECK (reject_code IS NULL OR reject_code ~ '^[a-z][a-z_]*$'),
    CONSTRAINT pitch_edit_proposals_comment_len CHECK (comment IS NULL OR char_length(btrim(comment)) BETWEEN 1 AND 1000)
);

-- Индексы (спека §5.1 п. 7); gist (location) — с 0005
CREATE INDEX pitches_city_published_idx ON pitches (city_id, name_normalized) WHERE status = 'published';
CREATE INDEX pitches_moderation_queue_idx ON pitches (city_id, created_at) WHERE status = 'pending';
CREATE INDEX pitches_submitted_by_idx ON pitches (submitted_by, created_at DESC);
CREATE INDEX pitch_photos_pitch_idx ON pitch_photos (pitch_id, created_at);
CREATE INDEX pitch_photos_unreviewed_idx ON pitch_photos (pitch_id) WHERE reviewed_at IS NULL;
CREATE UNIQUE INDEX pitch_edit_proposals_open_key ON pitch_edit_proposals (pitch_id, proposed_by) WHERE status = 'pending';
CREATE INDEX pitch_edit_proposals_queue_idx ON pitch_edit_proposals (created_at) WHERE status = 'pending';
-- «Мои предложения» (ListMyProposals): все статусы автора в порядке выдачи; таблица только растёт
CREATE INDEX pitch_edit_proposals_proposed_by_idx ON pitch_edit_proposals (proposed_by, created_at DESC, id DESC);
-- одна открытая жалоба пары; ведущая object_id — и элемент очереди «жалоба на фото»
CREATE UNIQUE INDEX pitch_photo_reports_open_key ON pitch_photo_reports (object_id, reporter_id) WHERE resolved_at IS NULL;

-- Кандидаты в дубли (спека §5.1 п. 8): pending и published; «опубликованные и свои на проверке» — фильтр запроса
-- модуля поверх функции
-- +goose StatementBegin
CREATE FUNCTION nearby_pitches(
    p_city_id uuid,
    p_lat double precision,
    p_lon double precision,
    p_radius_m double precision DEFAULT 150
)
RETURNS TABLE (id uuid, name text, status pitch_status, submitted_by uuid, distance_m double precision)
LANGUAGE sql STABLE AS $$
  SELECT p.id,
         p.name,
         p.status,
         p.submitted_by,
         ST_Distance(p.location, ST_MakePoint(p_lon, p_lat)::geography) AS distance_m
    FROM pitches p
   WHERE p.city_id = p_city_id
     AND p.status IN ('pending', 'published')
     AND ST_DWithin(p.location, ST_MakePoint(p_lon, p_lat)::geography, p_radius_m)
   ORDER BY distance_m, p.id
$$;
-- +goose StatementEnd

-- Экспортированное представление (спека §5.4): колонки — контракт модуля; без note и решений модератора
CREATE VIEW pitches_read_pitches AS
SELECT p.id AS pitch_id,
       p.city_id,
       p.district_id,
       p.name,
       p.address,
       p.location,
       p.surface,
       p.kind,
       p.formats,
       p.bookable,
       p.free,
       p.price_per_hour_minor,
       p.currency,
       p.status,
       p.merged_into_id,
       p.submitted_by,
       p.version
  FROM pitches p;

-- +goose Down

-- Возвращает схему 0029 с точностью до порядка колонок (удалённые колонки 0005 возвращаются в конец таблицы).
-- published → approved, closed → approved + deleted_at = closed_at. Теряются фото, предложения, жалобы, коды и
-- комментарии решений, сотрудник решения, версия. rubber и sport_floor в тип 0005 не влезают — отказ до изменений.
-- +goose StatementBegin
DO $$
DECLARE
  n bigint;
BEGIN
  SELECT count(*) INTO n FROM pitches WHERE surface::text IN ('rubber', 'sport_floor');
  IF n > 0 THEN
    RAISE EXCEPTION '0030 down: полей с покрытием rubber или sport_floor — % (в pitch_surface 0005 таких нет): смените покрытие или удалите строки и повторите migrate down', n;
  END IF;
END $$;
-- +goose StatementEnd

DROP VIEW pitches_read_pitches;
DROP FUNCTION nearby_pitches(uuid, double precision, double precision, double precision);
DROP TABLE pitch_photo_reports;
DROP TABLE pitch_edit_proposals;
DROP TABLE pitch_photos;
DROP TYPE pitch_edit_status;

DROP INDEX pitches_city_published_idx;
DROP INDEX pitches_moderation_queue_idx;
DROP INDEX pitches_submitted_by_idx;

ALTER TABLE pitches
    DROP CONSTRAINT pitches_name_len,
    DROP CONSTRAINT pitches_address_len,
    DROP CONSTRAINT pitches_note_len,
    DROP CONSTRAINT pitches_formats_len,
    DROP CONSTRAINT pitches_price_range,
    DROP CONSTRAINT pitches_reject_comment_len,
    DROP CONSTRAINT pitches_codes_format,
    DROP CONSTRAINT pitches_status_pending,
    DROP CONSTRAINT pitches_status_published,
    DROP CONSTRAINT pitches_status_rejected,
    DROP CONSTRAINT pitches_status_closed,
    DROP CONSTRAINT pitches_status_merged,
    ADD CONSTRAINT pitches_price_non_negative CHECK (price_per_hour_minor IS NULL OR price_per_hour_minor >= 0),
    ADD COLUMN reviewed_by uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN reject_reason text,
    ADD COLUMN photo_urls text[] NOT NULL DEFAULT '{}',
    ADD COLUMN deleted_at timestamptz,
    ADD COLUMN admin_phone text;

UPDATE pitches SET deleted_at = closed_at WHERE status = 'closed';

CREATE TYPE moderation_status AS ENUM ('pending', 'approved', 'rejected', 'merged');
ALTER TABLE pitches
    ALTER COLUMN status TYPE moderation_status USING (CASE status::text
        WHEN 'published' THEN 'approved'
        WHEN 'closed' THEN 'approved'
        ELSE status::text END)::moderation_status,
    ALTER COLUMN status SET DEFAULT 'pending';
DROP TYPE pitch_status;

ALTER TABLE pitches ALTER COLUMN surface TYPE text;
DROP TYPE pitch_surface;
CREATE TYPE pitch_surface AS ENUM ('artificial', 'natural', 'ground', 'parquet', 'asphalt', 'sand');
ALTER TABLE pitches ALTER COLUMN surface TYPE pitch_surface USING surface::pitch_surface;

ALTER TABLE pitches
    DROP COLUMN name_normalized,
    DROP COLUMN version,
    DROP COLUMN close_code,
    DROP COLUMN closed_at,
    DROP COLUMN reject_comment,
    DROP COLUMN reject_code,
    DROP COLUMN reviewed_by_label,
    DROP COLUMN reviewed_by_staff_id,
    ALTER COLUMN id SET DEFAULT gen_random_uuid(),
    ALTER COLUMN created_at SET DEFAULT now(),
    ALTER COLUMN updated_at SET DEFAULT now(),
    ALTER COLUMN formats SET DEFAULT '{}',
    ALTER COLUMN submitted_by DROP NOT NULL,
    DROP CONSTRAINT pitches_submitted_by_fkey,
    ADD CONSTRAINT pitches_submitted_by_fkey FOREIGN KEY (submitted_by) REFERENCES users (id) ON DELETE SET NULL,
    DROP CONSTRAINT pitches_merged_into_id_fkey,
    ADD CONSTRAINT pitches_merged_into_id_fkey FOREIGN KEY (merged_into_id) REFERENCES pitches (id) ON DELETE SET NULL;

ALTER TABLE pitches RENAME COLUMN bookable TO is_bookable;
ALTER TABLE pitches RENAME COLUMN free TO is_free;
ALTER TABLE pitches RENAME COLUMN price_per_hour_minor TO typical_price_minor;
ALTER TABLE pitches RENAME COLUMN note TO admin_note;

CREATE INDEX pitches_city_idx ON pitches (city_id) WHERE deleted_at IS NULL AND status = 'approved';
CREATE INDEX pitches_moderation_queue_idx ON pitches (city_id, created_at) WHERE status = 'pending';

CREATE TRIGGER pitches_updated_at
    BEFORE UPDATE ON pitches
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION nearby_pitches(
    p_city_id uuid,
    p_lat double precision,
    p_lon double precision,
    p_radius_m double precision DEFAULT 150
)
RETURNS TABLE (id uuid, name text, address text, distance_m double precision)
LANGUAGE sql STABLE AS $$
  SELECT p.id,
         p.name,
         p.address,
         ST_Distance(p.location, ST_MakePoint(p_lon, p_lat)::geography) AS distance_m
    FROM pitches p
   WHERE p.city_id = p_city_id
     AND p.deleted_at IS NULL
     AND p.status IN ('pending', 'approved')
     AND ST_DWithin(p.location, ST_MakePoint(p_lon, p_lat)::geography, p_radius_m)
   ORDER BY distance_m
$$;
-- +goose StatementEnd
