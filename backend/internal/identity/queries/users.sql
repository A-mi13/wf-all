-- Аккаунт: замок и версия (план I-2, Task 8). Порядок замков R30: users первым (FOR NO KEY UPDATE).

-- name: LockUser :one
SELECT * FROM users WHERE id = $1 FOR NO KEY UPDATE;

-- name: BumpUserVersion :one
UPDATE users SET version = version + 1 WHERE id = $1 RETURNING version;

-- name: TouchUserLogin :exec
-- вход: время входа и день последней активности (план teams 2, R1) — сутки UTC по часам приложения
UPDATE users SET last_login_at = sqlc.arg(now), last_seen_on = (sqlc.arg(now)::timestamptz AT TIME ZONE 'UTC')::date WHERE id = sqlc.arg(id);
