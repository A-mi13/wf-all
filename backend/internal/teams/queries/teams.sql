-- Запись команды (спека teams §3.2, §3.3, §3.9, §3.13, §3.16; план teams 1, Task 5): создание, правка, переименование,
-- роспуск, согласие капитана, вице. Пишет только api в транзакции ручки с Idempotency-Key. Замок команды — отдельным
-- оператором (LockTeam), чтение под ним — следующим (TeamState): backend-schema.md, «замок и чтение другой — двумя
-- операторами». Перечисления — параметрами text с приведением к enum в SQL: в Go они строки домена.

-- name: LockTeam :one
-- замок строки команды (спека §3.16 п. 1) — первым в любом сценарии над командой
SELECT id FROM teams WHERE id = @id FOR UPDATE;

-- name: TeamState :one
-- состояние команды под замком: роли, статус и причина паузы, флаг «пропал», версия, настройки и сроки (переименование,
-- пороги)
SELECT id, captain_id, vice_captain_id, city_id, name, status::text AS status, pause_reason, away_since, version,
       primary_format::text AS primary_format, roster_limit, min_age, max_age, description, colors, renamed_at,
       thresholds_changed_at
  FROM teams
 WHERE id = @id;

-- name: ActiveVisibleCount :one
-- активные не скрытые члены (R9: период удаления места не держит)
SELECT count(*)::int
  FROM team_members m
  JOIN identity_read_users u ON u.id = m.user_id
 WHERE m.team_id = @team_id AND m.status = 'active' AND NOT u.hidden;

-- name: ActiveVisibleAges :many
-- активные не скрытые члены с возрастом на сегодня (no_longer_eligible, R21; поправка 6 — скрытый не уходит капитану)
SELECT m.user_id,
       (u.age_years IS NOT NULL)::boolean AS has_age,
       coalesce(u.age_years, 0)::int AS age_years
  FROM team_members m
  JOIN identity_read_users u ON u.id = m.user_id
 WHERE m.team_id = @team_id AND m.status = 'active' AND NOT u.hidden
 ORDER BY m.joined_at, m.user_id;

-- name: IsActiveVisibleMember :one
-- игрок — активный не скрытый член команды (кандидат в вице)
SELECT EXISTS (
       SELECT 1
         FROM team_members m
         JOIN identity_read_users u ON u.id = m.user_id
        WHERE m.team_id = @team_id AND m.user_id = @user_id AND m.status = 'active' AND NOT u.hidden)::boolean;

-- name: CaptainHasTeamInCity :one
-- игрок — капитан неархивной команды города (спека §3.1, Р16; приостановленная тоже держит место, Р53)
SELECT EXISTS (
       SELECT 1 FROM teams WHERE captain_id = @captain_id AND city_id = @city_id AND status <> 'archived')::boolean;

-- name: ClaimSlug :one
-- занять slug строкой истории (Р57, R8): занят — нет строки (следующий кандидат); FK на teams отложен до COMMIT
INSERT INTO team_slug_history (slug, team_id, created_at)
VALUES (@slug, @team_id, sqlc.arg(now)::timestamptz)
ON CONFLICT DO NOTHING
RETURNING slug;

-- name: SlugOwner :one
-- чей slug (переименование назад: свой прежний slug занимается снова, а не получает суффикс)
SELECT team_id FROM team_slug_history WHERE slug = @slug;

-- name: InsertTeam :exec
-- новая команда (version 1; thresholds_changed_at NULL — первую правку порогов можно сразу)
INSERT INTO teams (id, city_id, name, display_name, slug, captain_id, primary_format, roster_limit, min_age, max_age,
                   description, colors, status, version, created_at, updated_at)
VALUES (@id, @city_id, @name, @display_name, @slug, @captain_id, sqlc.arg(primary_format)::text::match_format,
        @roster_limit, sqlc.narg(min_age)::smallint, sqlc.narg(max_age)::smallint, sqlc.narg(description)::text,
        sqlc.narg(colors)::text[], 'active', 1, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz);

-- name: InsertActiveMember :exec
-- активное членство (капитан при создании; вступление — Task 7)
INSERT INTO team_members (id, team_id, user_id, status, joined_at, created_at, updated_at)
VALUES (@id, @team_id, @user_id, 'active', sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz);

-- name: InsertConsent :exec
-- строка журнала выбора капитана (Р43): только вставка, текущее — последняя строка пары
INSERT INTO team_captain_consents (id, team_id, user_id, visible, text_version, source, locale, created_at)
VALUES (@id, @team_id, @user_id, @visible, @text_version, @source, @locale, sqlc.arg(now)::timestamptz);

-- name: UpdateSettings :one
-- правка настроек (R4); thresholds_changed_at — только если пороги изменились (Р46)
UPDATE teams
   SET primary_format        = sqlc.arg(primary_format)::text::match_format,
       roster_limit          = @roster_limit,
       min_age               = sqlc.narg(min_age)::smallint,
       max_age               = sqlc.narg(max_age)::smallint,
       description           = sqlc.narg(description)::text,
       colors                = sqlc.narg(colors)::text[],
       thresholds_changed_at = CASE WHEN @thresholds_changed::boolean THEN sqlc.arg(now)::timestamptz ELSE thresholds_changed_at END,
       version               = version + 1,
       updated_at            = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: SameName :one
-- новое название совпадает с текущим по ключу уникальности (name_normalized: NFKC + normalize_text)
SELECT (normalize_text(normalize(@name::text, NFKC)) = name_normalized)::boolean FROM teams WHERE id = @id;

-- name: RenameTeam :one
UPDATE teams
   SET name         = @name,
       display_name = @display_name,
       slug         = @slug,
       renamed_at   = sqlc.arg(now)::timestamptz,
       version      = version + 1,
       updated_at   = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: RespellTeam :one
-- исправление написания (тот же ключ уникальности, другое написание): slug и renamed_at не трогаются — квоту 90 дней
-- не тратит (решение пользователя 15.12)
UPDATE teams
   SET name         = @name,
       display_name = @display_name,
       version      = version + 1,
       updated_at   = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: ArchiveTeam :one
-- роспуск, архив модератором, авто-архив: archived с причиной (CHECK teams_status_archived); пауза и флаг «пропал»
-- сбрасываются (CHECK teams_status_paused, F1 плана 2); название и место капитана освобождают индексы
UPDATE teams
   SET status         = 'archived',
       archived_at    = sqlc.arg(now)::timestamptz,
       archive_reason = @reason::text,
       pause_reason   = NULL,
       away_since     = NULL,
       version        = version + 1,
       updated_at     = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: LeaveAllActive :many
-- активные члены уходят с причиной (team_disbanded); строки остаются (история)
UPDATE team_members
   SET status = 'left', left_at = sqlc.arg(now)::timestamptz, leave_reason = @reason::text, updated_at = sqlc.arg(now)::timestamptz
 WHERE team_id = @team_id AND status = 'active'
RETURNING user_id;

-- name: CloseOpenRequests :exec
-- открытые обращения команды закрываются: просроченное (R3) — expired (decided_at — срок), прочее — cancelled с причиной
UPDATE team_join_requests
   SET status       = CASE WHEN expires_at <= sqlc.arg(now)::timestamptz THEN 'expired' ELSE 'cancelled' END::team_request_status,
       close_reason = CASE WHEN expires_at <= sqlc.arg(now)::timestamptz THEN NULL ELSE @reason::text END,
       decided_at   = CASE WHEN expires_at <= sqlc.arg(now)::timestamptz THEN expires_at ELSE sqlc.arg(now)::timestamptz END
 WHERE team_id = @team_id AND status = 'pending';

-- name: RevokeLink :exec
-- живая ссылка команды гаснет
UPDATE team_invite_links SET revoked_at = sqlc.arg(now)::timestamptz WHERE team_id = @team_id AND revoked_at IS NULL;

-- name: SetVice :one
UPDATE teams
   SET vice_captain_id = sqlc.narg(vice_id)::uuid,
       version         = version + 1,
       updated_at      = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;
