-- Операция pitches в чужой транзакции (pitches/intx; спека pitches §3.9, §10.2). Замок — SharePitch (proposals.sql)
-- отдельным оператором, затем эта строка.

-- name: UsePitch :one
-- поле матча под уже взятым замком: статус и автор — для видимости (§3.6), остальное — PitchRef
SELECT id, city_id, status::text AS status, bookable, version, submitted_by, reviewed_at FROM pitches WHERE id = @id;
