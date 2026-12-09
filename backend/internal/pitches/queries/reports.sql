-- Жалобы игрока на фото поля (спека pitches §3.5.2, R12, Р34): под FOR SHARE поля (SharePitch в proposals.sql).
-- Пишет только api; строки удаляются каскадом от фото.

-- name: LivePhotoOfPitch :one
-- фото есть у поля и живо (R5: объект media uploaded, processing или ready)
SELECT EXISTS (
       SELECT 1
         FROM pitch_photos pp
         JOIN media_read_objects o ON o.id = pp.object_id
        WHERE pp.object_id = @object_id AND pp.pitch_id = @pitch_id
          AND o.state IN ('uploaded', 'processing', 'ready')) AS live;

-- name: InsertPhotoReport :exec
-- жалоба; открытая той же пары уже есть (и параллельная вставка той же пары) — без строки и без ошибки (П9)
INSERT INTO pitch_photo_reports (id, object_id, reporter_id, reason_code, comment, created_at)
VALUES (@id, @object_id, @reporter_id, @reason_code, sqlc.narg(comment), @now)
ON CONFLICT (object_id, reporter_id) WHERE resolved_at IS NULL DO NOTHING;
