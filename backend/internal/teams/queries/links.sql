-- Ссылка-приглашение (спека teams §3.4, П8, Р29; план teams 1, Task 7, R18): одна строка на команду, перевыпуск её
-- перезаписывает. Открытого кода в базе нет: поиск — code_hash (sha256 кода), сам код — шифротекст кольца
-- (code_enc, key_id; aad — «teams.invite:<team_id>»). Пишет только api: выпуск и отзыв — под замком команды (LockTeam,
-- teams.sql), перешифровка при чтении и командой rekey — условным UPDATE со сравнением hash и ключа (ревью плана I7).

-- name: TeamSlug :one
-- текущий slug команды (адрес ссылки /t/<slug>?invite=<код>)
SELECT slug FROM teams WHERE id = @id;

-- name: UpsertLink :exec
-- выпуск: новая строка или перезапись прежней (новый hash гасит прежний код; отзыв снимается)
INSERT INTO team_invite_links (team_id, code_hash, code_enc, key_id, mode, created_by, created_at, expires_at)
VALUES (@team_id, @code_hash, @code_enc, @key_id, @mode, @created_by, sqlc.arg(now)::timestamptz,
        sqlc.arg(expires_at)::timestamptz)
ON CONFLICT (team_id) DO UPDATE
   SET code_hash  = excluded.code_hash,
       code_enc   = excluded.code_enc,
       key_id     = excluded.key_id,
       mode       = excluded.mode,
       created_by = excluded.created_by,
       created_at = excluded.created_at,
       expires_at = excluded.expires_at,
       revoked_at = NULL;

-- name: LinkByTeam :one
-- ссылка команды с шифротекстом (getTeamInviteLink): живость проверяет сервис
SELECT code_hash, code_enc, key_id, mode, created_at, expires_at, revoked_at
  FROM team_invite_links
 WHERE team_id = @team_id;

-- name: LinkByHash :one
-- ссылка по hash кода (превью, вступление): команда, режим, сроки
SELECT team_id, mode, expires_at, revoked_at
  FROM team_invite_links
 WHERE code_hash = @code_hash;

-- name: ResealLink :execrows
-- перешифровка текущим ключом (при чтении и rekey): только если строку не перевыпустили с момента чтения — hash и ключ
-- те же; 0 строк — перевыпустили параллельно, новый код не затирается (R18, ревью плана I7)
UPDATE team_invite_links
   SET code_enc = @code_enc,
       key_id   = @key_id
 WHERE team_id = @team_id AND code_hash = @old_hash AND key_id = @old_key;

-- name: StaleLinks :many
-- пачка строк под ключом не текущим, по team_id (rekey): отозванные и истёкшие тоже — иначе старый ключ не убрать
SELECT team_id, code_hash, code_enc, key_id
  FROM team_invite_links
 WHERE key_id <> @current_key AND team_id > @after_team
 ORDER BY team_id
 LIMIT sqlc.arg(row_limit)::bigint;
