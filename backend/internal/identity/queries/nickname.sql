-- Разрешение ника ссылки карточки игрока (спека players §3.6, §10.4; план players, Task 2): identity.ResolveNickname.
-- Роли api (публичная карточка) и admin — только чтение users и nickname_reservations.

-- name: ResolveNickname :one
-- текущий ник живого аккаунта (deleted_at IS NULL — частичный уникальный индекс users_nickname_key) побеждает карантин:
-- ник, занятый другим, ведёт к нему; иначе живой карантин (expires_at > now() транзакции; ровно срок — истёк) с живым
-- прежним владельцем. Удалённый — ни текущим, ни прежним (m13)
SELECT id, is_current FROM (
    SELECT u.id, true AS is_current
      FROM users u
     WHERE u.nickname_normalized = normalize_text(@nickname::text) AND u.deleted_at IS NULL AND u.status <> 'deleted'
    UNION ALL
    SELECT u.id, false AS is_current
      FROM nickname_reservations n
      JOIN users u ON u.id = n.previous_user_id
     WHERE n.nickname_normalized = normalize_text(@nickname::text) AND n.expires_at > now() AND u.status <> 'deleted'
) r
ORDER BY is_current DESC
LIMIT 1;
