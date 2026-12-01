-- Чтение игрока для своего профиля и карточек (спека players §3.3, §3.4, §4): аккаунт из identity_read_users (ник,
-- статус, скрытие, совершеннолетие, возраст, город), профиль (строки может не быть — has_profile) и is_public — только
-- из players_read_profiles (правило публичности одно, в представлении). Одним запросом: каждая ветка единого 404
-- делает ту же работу с базой.

-- name: ReadPlayer :one
SELECT u.id,
       u.nickname::text AS nickname,
       u.status,
       u.hidden,
       coalesce(u.adult, false)::boolean AS adult,
       -- возраст неизвестен (нет города или даты рождения) — has_age = false; тип колонки представления sqlc не выводит
       (u.age_years IS NOT NULL)::boolean AS has_age,
       coalesce(u.age_years, 0)::int AS age_years,
       u.city_id,
       (p.user_id IS NOT NULL)::boolean AS has_profile,
       p.primary_position,
       p.secondary_position,
       p.claimed_skill,
       p.confirmed_skill,
       p.confirmed_skill_matches,
       p.display_name,
       p.show_age,
       p.preferred_foot,
       p.height_cm,
       p.shirt_number,
       p.favourite_club,
       p.motto,
       p.preferred_times::text[] AS preferred_times,
       p.public_since,
       p.public_fields,
       p.public_consent_version,
       p.version,
       coalesce(r.is_public, false)::boolean AS is_public
  FROM identity_read_users u
  LEFT JOIN player_profiles p ON p.user_id = u.id
  LEFT JOIN players_read_profiles r ON r.user_id = u.id
 WHERE u.id = @user_id;

-- name: ProfileComplete :one
-- порт капитанства players.profile_complete (§10.2): задана ли основная позиция; строки нет — false
SELECT coalesce((SELECT profile_complete FROM players_read_profiles WHERE user_id = @user_id), false)::boolean
       AS complete;
