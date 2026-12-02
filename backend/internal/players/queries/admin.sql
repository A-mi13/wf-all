-- Админка players (спека players §7.2, план Task 6): журнал согласий для профиля сотрудника и очистка свободного текста.
-- Роль admin: SELECT на обе таблицы, колоночный UPDATE (display_name, favourite_club, motto, version, updated_at) —
-- заготовки профиля нет (INSERT у admin нет), строку под замком берёт LockProfile (FOR UPDATE — право UPDATE колонок).

-- name: AdminConsents :many
-- последние 20 записей журнала согласий игрока, новые сверху (без IP и устройства — их в журнале нет)
SELECT action, consent_version, public_fields, client_kind, created_at
  FROM player_public_consents
 WHERE user_id = @user_id
 ORDER BY created_at DESC, id DESC
 LIMIT 20;

-- name: ClearProfileFields :one
-- очистка выбранных полей сотрудником: только три колонки свободного текста, версия и время (колоночные права admin)
UPDATE player_profiles
   SET display_name   = CASE WHEN @clear_display_name::boolean THEN NULL ELSE display_name END,
       favourite_club = CASE WHEN @clear_favourite_club::boolean THEN NULL ELSE favourite_club END,
       motto          = CASE WHEN @clear_motto::boolean THEN NULL ELSE motto END,
       version        = version + 1,
       updated_at     = @now
 WHERE user_id = @user_id
RETURNING version;
