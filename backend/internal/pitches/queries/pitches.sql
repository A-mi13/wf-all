-- Запись поля игроком (спека pitches §3.2, §3.13): создание с пределом полей на проверке и правка своего поля на
-- проверке. Пишет только api в транзакции ручки с Idempotency-Key. Перечисления — параметрами text с приведением к enum в SQL:
-- в Go они строки домена.

-- name: LockPendingQuota :exec
-- предел полей на проверке у автора (Р17): создания одного автора идут по очереди, счёт — уже под замком
SELECT pg_advisory_xact_lock(hashtextextended('pitches.pending:' || sqlc.arg(user_id)::uuid::text, 0));

-- name: CountPending :one
SELECT count(*) FROM pitches WHERE submitted_by = @user_id AND status = 'pending';

-- name: InsertPitch :exec
-- новое поле на проверке (version 1); id и время — из Go, точка — ST_MakePoint(lon, lat)
INSERT INTO pitches (id, city_id, district_id, name, address, location, surface, kind, formats, has_lighting,
                     has_changing_rooms, has_parking, bookable, free, price_per_hour_minor, currency, note,
                     submitted_by, status, version, created_at, updated_at)
VALUES (@id, @city_id, sqlc.narg(district_id)::uuid, @name, @address,
        ST_SetSRID(ST_MakePoint(@lon::float8, @lat::float8), 4326)::geography,
        sqlc.arg(surface)::text::pitch_surface, sqlc.arg(kind)::text::pitch_kind, (@formats::text[])::match_format[],
        @has_lighting, @has_changing_rooms, @has_parking, @bookable, @free,
        sqlc.narg(price_per_hour_minor)::bigint, sqlc.narg(currency)::text, sqlc.narg(note)::text,
        @submitted_by, 'pending', 1, @now, @now);

-- name: AuthorPitchCity :one
-- город своего поля до транзакции правки (geo.City — вне транзакции; город поля не меняется): чужое и
-- несуществующее — нет строки
SELECT city_id FROM pitches WHERE id = @id AND submitted_by = @user_id;

-- name: LockAuthorPitch :one
-- замок своего поля (спека §3.13 п. 1) — отдельным оператором; чужое поле не блокируется
SELECT id FROM pitches WHERE id = @id AND submitted_by = @user_id FOR UPDATE;

-- name: UpdatePitchFields :one
-- поля, которые правит автор (слитое и проверенное состояние domain.Merge)
UPDATE pitches
   SET district_id          = sqlc.narg(district_id)::uuid,
       name                 = @name,
       address              = @address,
       location             = ST_SetSRID(ST_MakePoint(@lon::float8, @lat::float8), 4326)::geography,
       surface              = sqlc.arg(surface)::text::pitch_surface,
       kind                 = sqlc.arg(kind)::text::pitch_kind,
       formats              = (@formats::text[])::match_format[],
       has_lighting         = @has_lighting,
       has_changing_rooms   = @has_changing_rooms,
       has_parking          = @has_parking,
       bookable             = @bookable,
       free                 = @free,
       price_per_hour_minor = sqlc.narg(price_per_hour_minor)::bigint,
       currency             = sqlc.narg(currency)::text,
       note                 = sqlc.narg(note)::text,
       version              = version + 1,
       updated_at           = @now
 WHERE id = @id
RETURNING version;
