-- Замки notify.

-- name: LockPlayer :exec
-- уведомления одного игрока — по очереди до конца tx; от таблиц модуля не зависит
SELECT pg_advisory_xact_lock(hashtextextended('notify.player:' || sqlc.arg(user_id)::uuid::text, 0));
