-- Свой профиль (спека players §3.1, §3.4): заготовка, замок строки, запись полей и видимости. Пишет только api в
-- транзакции ручки с Idempotency-Key (Global Constraints плана: заготовка → FOR UPDATE → слияние → запись).

-- name: SeedProfile :exec
-- строка-заготовка: есть — ничего; у новой поля по умолчанию (version = 1), время — из clock.Clock
INSERT INTO player_profiles (user_id, created_at, updated_at)
VALUES (@user_id, @now, @now)
ON CONFLICT (user_id) DO NOTHING;

-- name: LockProfile :one
-- строка профиля под замком: конкурирующие правки одного игрока идут по очереди (§3.1). preferred_times — text[]: массив
-- своего enum pgx без регистрации типа не читает
SELECT user_id, primary_position, secondary_position, claimed_skill, confirmed_skill, confirmed_skill_matches,
       display_name, show_age, preferred_foot, height_cm, shirt_number, favourite_club, motto,
       preferred_times::text[] AS preferred_times, public_since, public_fields, public_consent_version, version
  FROM player_profiles
 WHERE user_id = @user_id
   FOR UPDATE;

-- name: UpdateProfileFields :one
-- поля, которые игрок меняет сам (слитое и проверенное состояние domain.Merge); preferred_times — в порядке сетки
UPDATE player_profiles
   SET primary_position   = @primary_position,
       secondary_position = @secondary_position,
       claimed_skill      = @claimed_skill,
       display_name       = @display_name,
       show_age           = @show_age,
       preferred_foot     = @preferred_foot,
       height_cm          = @height_cm,
       shirt_number       = @shirt_number,
       favourite_club     = @favourite_club,
       motto              = @motto,
       preferred_times    = (@preferred_times::text[])::play_time[],
       version            = version + 1,
       updated_at         = @now
 WHERE user_id = @user_id
RETURNING version;

-- name: UpdateVisibility :one
-- показ всем: public_since и версия согласия — парой (CHECK player_profiles_consent_pair; отзыв — обе NULL), набор полей
-- сохраняется и после отзыва
UPDATE player_profiles
   SET public_since           = @public_since,
       public_consent_version = @consent_version,
       public_fields          = @public_fields::text[],
       version                = version + 1,
       updated_at             = @now
 WHERE user_id = @user_id
RETURNING version;
