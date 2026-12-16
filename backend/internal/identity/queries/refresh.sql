-- Ротация refresh (спека identity §3.7, бэкенда §6.2; план I-2, Task 11). Порядок замков R30 «аккаунт по строке»:
-- строка токена без замка → lockUser(user_id) → sessions FOR UPDATE → refresh_tokens FOR UPDATE → devices.

-- name: RefreshFind :one
SELECT rt.id, rt.session_id, s.user_id
FROM refresh_tokens rt
JOIN sessions s ON s.id = rt.session_id
WHERE rt.token_hash = @token_hash;

-- name: RefreshLockToken :one
SELECT * FROM refresh_tokens WHERE id = $1 FOR UPDATE;

-- name: RefreshRotate :exec
-- токен использован: преемник и окно гонки (successor_enc — token.SealSuccessor, открыть может только держатель)
UPDATE refresh_tokens
SET used_at = @now, successor_id = @successor_id, successor_enc = @successor_enc, successor_until = @successor_until
WHERE id = @id AND used_at IS NULL;

-- name: RefreshTouchSession :exec
-- продление только срока бездействия (не дальше absolute_expires_at — считает сценарий) и последний визит
UPDATE sessions SET idle_expires_at = @idle_expires_at, last_seen_at = @now WHERE id = @id;

-- name: RefreshTouchUserSeen :exec
-- день последней активности аккаунта (план teams 2, R1): переживает выход и чистку сессий; не чаще раза в сутки — тот
-- же день не пишется. Сутки UTC по часам приложения (не current_date базы). users уже под замком (lockByRow).
UPDATE users SET last_seen_on = (sqlc.arg(now)::timestamptz AT TIME ZONE 'UTC')::date
WHERE id = sqlc.arg(id) AND last_seen_on IS DISTINCT FROM (sqlc.arg(now)::timestamptz AT TIME ZONE 'UTC')::date;

-- name: RefreshDevice :one
SELECT platform, install_mac, key_id FROM devices WHERE id = $1;

-- name: RefreshTouchDevice :exec
UPDATE devices SET last_seen_at = @now WHERE id = @id;

-- name: RefreshRekeyDevice :execrows
-- m5 ревью 2: MAC устройства под старым ключом кольца, сверенный при ротации refresh, — переписать текущим ключом
-- (иначе после удаления ключа из кольца повтор в окне считается чужим). Условно: строка ещё под тем же ключом и MAC,
-- пары (platform, новый MAC) нет у другой строки — 23505 оборвал бы ротацию; не переписалось — ротация не страдает.
UPDATE devices AS dv SET install_mac = @install_mac, key_id = @key_id
WHERE dv.id = @id AND dv.key_id = @old_key_id AND dv.install_mac = @old_mac
  AND NOT EXISTS (SELECT 1 FROM devices d WHERE d.platform = dv.platform AND d.install_mac = @install_mac);
