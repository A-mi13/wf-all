-- Удаление аккаунта (спека players §3.8, план R8): профиль и журнал согласий удалённого игрока. Пишет только воркер
-- (роль worker: SELECT, DELETE — UPDATE нет, поэтому без FOR UPDATE / SKIP LOCKED): подписчик players.profiles на
-- identity.user_deleted — по одному игроку в транзакции доставки, сверка players.reconcile_deleted — пачками. Параллельные
-- подписчик и сверка над одной строкой безвредны: второй DELETE удаляет 0 строк.

-- name: DeleteUserProfile :execrows
DELETE FROM player_profiles WHERE user_id = @user_id;

-- name: DeleteUserConsents :execrows
DELETE FROM player_public_consents WHERE user_id = @user_id;

-- name: DeleteDeletedProfiles :execrows
-- пачка профилей пользователей со статусом deleted (identity_read_users); pending_deletion не трогаем — период отмены
DELETE FROM player_profiles
 WHERE user_id IN (SELECT p.user_id
                     FROM player_profiles p
                     JOIN identity_read_users u ON u.id = p.user_id
                    WHERE u.status = 'deleted'
                    LIMIT @lim);

-- name: DeleteDeletedConsents :execrows
-- журнал согласий пачки пользователей со статусом deleted (все строки каждого из них)
DELETE FROM player_public_consents
 WHERE user_id IN (SELECT DISTINCT c.user_id
                     FROM player_public_consents c
                     JOIN identity_read_users u ON u.id = c.user_id
                    WHERE u.status = 'deleted'
                    LIMIT @lim);
