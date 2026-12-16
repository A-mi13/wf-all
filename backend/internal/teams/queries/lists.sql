-- Списки команд (спека teams §3.7, §3.8; план teams 1, Task 6, Р7, R9): город с фильтрами, мои текущие, моя история.
-- Запросы отдают id и ключи курсора; карточки — ReadTeams (read.sql) одним запросом на страницу.

-- name: ViewerAge :one
-- возраст смотрящего на сегодня для fits_my_age (из identity_read_users, не из запроса клиента)
SELECT (age_years IS NOT NULL)::boolean AS has_age, coalesce(age_years, 0)::int AS age_years
  FROM identity_read_users
 WHERE id = @id;

-- name: CityTeamPage :many
-- команды города active и paused (Р7) по (name_normalized, id); format; recruiting — active и активных не скрытых меньше
-- лимита (R9); fits_my_age — правило domain.FitsAge: порогов нет — проходит, возраст неизвестен при порогах — нет
SELECT t.id, coalesce(t.name_normalized, '')::text AS name_normalized
  FROM teams t
 WHERE t.city_id = @city_id
   AND t.status IN ('active', 'paused')
   AND (sqlc.narg(format)::text IS NULL OR t.primary_format::text = sqlc.narg(format)::text)
   AND (NOT @recruiting::boolean OR (t.status = 'active' AND t.roster_limit > (
        SELECT count(*)
          FROM team_members m
          JOIN identity_read_users u ON u.id = m.user_id
         WHERE m.team_id = t.id AND m.status = 'active' AND NOT u.hidden)))
   AND (NOT @fits_my_age::boolean
        OR (t.min_age IS NULL AND t.max_age IS NULL)
        OR (@has_age::boolean
            AND (t.min_age IS NULL OR t.min_age <= sqlc.arg(age)::int)
            AND (t.max_age IS NULL OR t.max_age >= sqlc.arg(age)::int)))
   AND (NOT @after::boolean OR (t.name_normalized, t.id) > (@after_name::text, @after_id::uuid))
 ORDER BY t.name_normalized, t.id
 LIMIT sqlc.arg(row_limit)::bigint;

-- name: MyTeamIDs :many
-- команды, где игрок активный член (любой статус, кроме archived), по названию
SELECT t.id
  FROM team_members m
  JOIN teams t ON t.id = m.team_id
 WHERE m.user_id = @user_id AND m.status = 'active' AND t.status <> 'archived'
 ORDER BY t.name_normalized, t.id;

-- name: MyHistory :many
-- все членства игрока, новые сверху; курсор page v1 (joined_at, id строки членства); команда в городе выключенной
-- страны не входит — фильтр здесь, а не после страницы: иначе страница пустела бы при живом курсоре
SELECT m.id, m.team_id, m.status::text AS status, m.joined_at, m.left_at, m.leave_reason
  FROM team_members m
  JOIN teams t ON t.id = m.team_id
  JOIN geo_read_city_settings g ON g.city_id = t.city_id AND g.country_enabled
 WHERE m.user_id = @user_id
   AND (NOT @after::boolean OR (m.joined_at, m.id) < (@after_at::timestamptz, @after_id::uuid))
 ORDER BY m.joined_at DESC, m.id DESC
 LIMIT sqlc.arg(row_limit)::bigint;
