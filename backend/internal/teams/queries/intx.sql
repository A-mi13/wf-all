-- Операции teams в чужой транзакции (teams/intx; спека matches §2, §3.13, Р24): команда матча под FOR SHARE. Замок и
-- факты — двумя операторами: бан и период удаления лежат в таблицах identity, и оператор «замок + JOIN» после ожидания
-- отдал бы их из снимка до него.

-- name: ShareTeam :one
-- замок команды для матча: статус, капитан и вице не меняются до коммита (сценарии teams берут FOR UPDATE и ждут);
-- два матча одной команды друг друга не ждут
SELECT id FROM teams WHERE id = @id FOR SHARE;

-- name: HoldTeamFacts :one
-- факты команды под уже взятым замком. Живой — не в периоде удаления и без живой строки login (правило CaptainFacts, не
-- users.status: срочный бан истекает раньше чистки)
SELECT t.id, t.city_id, t.status::text AS status, t.pause_reason, t.captain_id, t.vice_captain_id,
       t.primary_format::text AS primary_format, t.min_age, t.max_age, t.version,
       (NOT cu.hidden AND NOT EXISTS (SELECT 1 FROM identity_read_restrictions r
                                       WHERE r.user_id = t.captain_id AND r.capability = 'login'))::boolean
           AS captain_live,
       (vu.id IS NOT NULL AND NOT coalesce(vu.hidden, true)
        AND NOT EXISTS (SELECT 1 FROM identity_read_restrictions r
                         WHERE r.user_id = t.vice_captain_id AND r.capability = 'login'))::boolean AS vice_live
  FROM teams t
  JOIN identity_read_users cu ON cu.id = t.captain_id
  LEFT JOIN identity_read_users vu ON vu.id = t.vice_captain_id
 WHERE t.id = @id;
