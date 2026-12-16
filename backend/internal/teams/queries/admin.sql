-- Админка teams (спека teams §7.1–§7.2; план teams 1, Task 10, R16, R17, R22): таблица команд, карточка сотрудника,
-- решения модератора. Читает и пишет admin-api под ролью admin: у team_invite_links ей видны только team_id, mode,
-- created_at, expires_at, revoked_at (R22) — код ссылки (code_hash, code_enc, key_id) здесь не выбирается никогда.
-- Город — из geo_read_city_settings (каноническое название и slug: команда видна сотруднику и в выключенной стране).
-- Решения — под замком команды (LockTeam, TeamState — teams.sql), затем следующими операторами.

-- name: AdminNormalizeQuery :one
-- форма поиска q: то же выражение, что у name_normalized (normalize_text NFKC-копии); пустая — 400 query.q
SELECT normalize_text(normalize(@q::text, NFKC))::text AS q;

-- name: AdminTeamPage :many
-- команды доступных сотруднику городов (all_cities — все; иначе city_ids) по (name_normalized, id): город, статус
-- (текстом — неизвестное значение фильтра даёт пустую страницу), подстрока q в name_normalized; капитан — ник и
-- «надгробие»; active_count — активные не скрытые (R9)
SELECT t.id,
       coalesce(t.name_normalized, '')::text AS name_normalized,
       t.name, t.display_name, t.city_id,
       g.city_name::text AS city_name, g.slug::text AS city_slug,
       t.status::text AS status, t.primary_format::text AS primary_format,
       (SELECT count(*)
          FROM team_members m
          JOIN identity_read_users u ON u.id = m.user_id
         WHERE m.team_id = t.id AND m.status = 'active' AND NOT u.hidden)::int AS active_count,
       cu.nickname::text AS captain_nickname,
       cu.deleted AS captain_deleted
  FROM teams t
  JOIN geo_read_city_settings g ON g.city_id = t.city_id
  JOIN identity_read_users cu ON cu.id = t.captain_id
 WHERE (@all_cities::boolean OR t.city_id = ANY (@city_ids::uuid[]))
   AND (sqlc.narg(city_id)::uuid IS NULL OR t.city_id = sqlc.narg(city_id)::uuid)
   AND (sqlc.narg(status)::text IS NULL OR t.status::text = sqlc.narg(status)::text)
   AND (sqlc.narg(q)::text IS NULL OR strpos(t.name_normalized, sqlc.narg(q)::text) > 0)
   AND (NOT @after::boolean OR (t.name_normalized, t.id) > (@after_name::text, @after_id::uuid))
 ORDER BY t.name_normalized, t.id
 LIMIT sqlc.arg(row_limit)::bigint;

-- name: AdminTeamCard :one
-- карточка сотрудника: поля команды, город, капитан (ник, «надгробие»), активные не скрытые (R9), открытые
-- непросроченные заявки и приглашения (R3) и живая ссылка — числом и признаком, без кода (R22)
SELECT t.id, t.city_id, t.name, t.display_name, t.slug, t.captain_id, t.vice_captain_id,
       t.primary_format::text AS primary_format, t.roster_limit, t.min_age, t.max_age, t.description, t.colors,
       t.status::text AS status, t.pause_reason, t.archived_at, t.archive_reason, t.created_at, t.version,
       g.city_name::text AS city_name, g.slug::text AS city_slug,
       cu.nickname::text AS captain_nickname,
       cu.deleted AS captain_deleted,
       (SELECT count(*)
          FROM team_members m
          JOIN identity_read_users u ON u.id = m.user_id
         WHERE m.team_id = t.id AND m.status = 'active' AND NOT u.hidden)::int AS active_count,
       (SELECT count(*)
          FROM team_join_requests r
         WHERE r.team_id = t.id AND r.kind = 'request' AND r.status = 'pending'
           AND r.expires_at > sqlc.arg(now)::timestamptz)::int AS open_requests,
       (SELECT count(*)
          FROM team_join_requests r
         WHERE r.team_id = t.id AND r.kind = 'invite' AND r.status = 'pending'
           AND r.expires_at > sqlc.arg(now)::timestamptz)::int AS open_invitations,
       EXISTS (SELECT 1
                 FROM team_invite_links l
                WHERE l.team_id = t.id AND l.revoked_at IS NULL
                  AND l.expires_at > sqlc.arg(now)::timestamptz)::boolean AS link_active
  FROM teams t
  JOIN geo_read_city_settings g ON g.city_id = t.city_id
  JOIN identity_read_users cu ON cu.id = t.captain_id
 WHERE t.id = @id;

-- name: AdminTeamMembers :many
-- весь активный состав, включая капитана и скрытых (Р48: сотруднику виден с пометкой hidden), по нику; без возраста
SELECT m.user_id,
       u.nickname::text AS nickname,
       u.hidden,
       coalesce(m.position::text, '')::text AS position,
       m.shirt_number,
       m.joined_at
  FROM team_members m
  JOIN identity_read_users u ON u.id = m.user_id
 WHERE m.team_id = @team_id AND m.status = 'active'
 ORDER BY u.nickname, m.user_id;

-- name: AdminSlugHistory :many
-- все адреса команды, включая текущий, новые первыми (R16)
SELECT slug, created_at
  FROM team_slug_history
 WHERE team_id = @team_id
 ORDER BY created_at DESC, slug DESC;

-- name: AdminTeamCity :one
-- город команды до транзакции решения (slug и название для переименования, если geo город не отдаёт): нет команды —
-- нет строки
SELECT t.city_id, g.city_name::text AS city_name, g.slug::text AS city_slug
  FROM teams t
  JOIN geo_read_city_settings g ON g.city_id = t.city_id
 WHERE t.id = @id;

-- name: ClearDescription :one
-- очистка описания модератором (Р8): пустое описание — только NULL
UPDATE teams
   SET description = NULL,
       version     = version + 1,
       updated_at  = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;
