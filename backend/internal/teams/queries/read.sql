-- Чтения teams (спека teams §3.2, §3.8, §3.16; план teams 1, R6, R9, R21): карточки команд по id, slug из истории,
-- факты об игроке из представлений identity. Чужое — только через представления владельцев (identity_read_users,
-- identity_read_captain_permits, identity_read_restrictions). Возраст — признаки и число лет для правил домена; наружу
-- его отдаёт только признак (organizer, no_longer_eligible).

-- name: ReadTeams :many
-- карточки команд ids глазами viewer_id: поля команды, число активных не скрытых (R9), капитан (ник, скрыт ли,
-- совершеннолетие и возраст для R6 и Р45; позиция, номер и дата вступления — строка его активного членства),
-- последняя строка журнала согласий пары «команда — капитан» (Р43) и роль смотрящего (активный член или нет)
SELECT t.id, t.city_id, t.name, t.display_name, t.slug, t.captain_id, t.vice_captain_id,
       t.primary_format::text AS primary_format, t.roster_limit, t.min_age, t.max_age, t.description, t.colors,
       t.status::text AS status, t.pause_reason, t.archived_at, t.archive_reason, t.renamed_at,
       t.thresholds_changed_at, t.created_at, t.version,
       (SELECT count(*)
          FROM team_members m
          JOIN identity_read_users u ON u.id = m.user_id
         WHERE m.team_id = t.id AND m.status = 'active' AND NOT u.hidden)::int AS active_count,
       cu.nickname::text AS captain_nickname,
       cu.hidden AS captain_hidden,
       coalesce(cu.adult, false)::boolean AS captain_adult,
       (cu.age_years IS NOT NULL)::boolean AS captain_has_age,
       coalesce(cu.age_years, 0)::int AS captain_age,
       coalesce(cm.position::text, '')::text AS captain_position,
       cm.shirt_number AS captain_shirt,
       cm.joined_at AS captain_joined_at,
       (lc.text_version IS NOT NULL)::boolean AS has_consent,
       coalesce(lc.visible, false)::boolean AS consent_visible,
       coalesce(lc.text_version, '')::text AS consent_version,
       (vm.id IS NOT NULL)::boolean AS viewer_member
  FROM teams t
  JOIN identity_read_users cu ON cu.id = t.captain_id
  LEFT JOIN team_members cm ON cm.team_id = t.id AND cm.user_id = t.captain_id AND cm.status = 'active'
  LEFT JOIN LATERAL (
       SELECT c.visible, c.text_version
         FROM team_captain_consents c
        WHERE c.team_id = t.id AND c.user_id = t.captain_id
        ORDER BY c.created_at DESC, c.id DESC
        LIMIT 1) lc ON true
  LEFT JOIN team_members vm ON vm.team_id = t.id AND vm.user_id = @viewer_id AND vm.status = 'active'
 WHERE t.id = ANY (@ids::uuid[]);

-- name: TeamBySlug :one
-- команда по любому своему slug: история хранит все, включая текущий (Р57)
SELECT team_id FROM team_slug_history WHERE slug = @slug;

-- name: TeamCity :one
-- город команды до транзакции (geo.City — вне транзакции; город команды не меняется): нет команды — нет строки
SELECT city_id FROM teams WHERE id = @id;

-- name: UserFacts :one
-- игрок для условий создания и согласия: текущий город, совершеннолетие и возраст (без города или даты рождения —
-- adult = false, возраста нет)
SELECT city_id,
       coalesce(adult, false)::boolean AS adult,
       hidden
  FROM identity_read_users
 WHERE id = @id;

-- name: HasCaptainPermit :one
-- живой допуск капитана игрока в городе (identity_read_captain_permits — только неотозванные)
SELECT EXISTS (SELECT 1 FROM identity_read_captain_permits WHERE user_id = @user_id AND city_id = @city_id::uuid)::boolean;

-- name: HasRestriction :one
-- действующее ограничение возможности (identity_read_restrictions — не снятые и не истёкшие)
SELECT EXISTS (SELECT 1 FROM identity_read_restrictions WHERE user_id = @user_id AND capability = @capability)::boolean;
