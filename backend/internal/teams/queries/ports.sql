-- Порты teams для соседей и подписчик удаления аккаунта (спека teams §10.1, §10.2, §3.15 часть 1; план teams 1,
-- Task 8, R5, Р47, Р50, Р61). Порты читают в транзакции вызывающего без замков; подписчик пишет в транзакции доставки
-- под ролью worker: строки teams по возрастанию id (LockTeam, teams.sql), затем членства и обращения (§3.16).

-- name: CaptainBlocksCity :one
-- игрок — капитан неархивной команды города, кроме паузы captain_permit_revoked (Р50: новый допуск вернёт команду)
SELECT EXISTS (
       SELECT 1
         FROM teams
        WHERE captain_id = @user_id AND city_id = @city_id AND status <> 'archived'
          AND pause_reason IS DISTINCT FROM 'captain_permit_revoked')::boolean;

-- name: RelatedFacts :one
-- связь «по делу» (Р47): оба — активные члены одной неархивной команды, или смотрящий — капитан или вице неархивной
-- команды, куда у игрока открытая непросроченная заявка (kind request — приглашение карточку не открывает; срок — now()
-- транзакции, порту часы не передаются). Для П10 (fail-closed, ревью плана I5): игрок взрослый (adult — coalesce в
-- false: возраст неизвестен — не взрослый) и смотрящий может быть взрослым (возраст неизвестен или adult)
SELECT (EXISTS (
            SELECT 1
              FROM team_members v
              JOIN team_members p ON p.team_id = v.team_id
              JOIN teams t ON t.id = v.team_id
             WHERE v.user_id = @viewer_id AND p.user_id = @player_id AND v.status = 'active' AND p.status = 'active'
               AND t.status <> 'archived')
        OR EXISTS (
            SELECT 1
              FROM team_join_requests r
              JOIN teams t ON t.id = r.team_id
             WHERE r.user_id = @player_id AND r.kind = 'request' AND r.status = 'pending' AND r.expires_at > now()
               AND t.status <> 'archived' AND (t.captain_id = @viewer_id OR t.vice_captain_id = @viewer_id)))::boolean
           AS related,
       coalesce((SELECT adult FROM identity_read_users WHERE id = @player_id), false)::boolean AS player_adult,
       coalesce((SELECT age_years IS NULL OR adult FROM identity_read_users WHERE id = @viewer_id), true)::boolean
           AS viewer_maybe_adult;

-- name: AccountTeams :many
-- команды, которые трогает удаление аккаунта: активные членства и открытые обращения игрока, по id; команду, где он
-- капитан, пропускает сценарий под замком (Р61: роль перечитывается после FOR UPDATE)
SELECT team_id FROM (
       SELECT m.team_id
         FROM team_members m
        WHERE m.user_id = @user_id AND m.status = 'active'
       UNION
       SELECT r.team_id
         FROM team_join_requests r
        WHERE r.user_id = @user_id AND r.status = 'pending') x
 ORDER BY team_id;

-- name: LeaveAccountDeleted :execrows
-- членство удалённого — left (account_deleted); 0 строк — уже закрыто (удалён из состава раньше, повтор события)
UPDATE team_members
   SET status = 'left', left_at = sqlc.arg(now)::timestamptz, leave_reason = 'account_deleted',
       updated_at = sqlc.arg(now)::timestamptz
 WHERE team_id = @team_id AND user_id = @user_id AND status = 'active';

-- name: CancelAccountRequests :exec
-- открытые обращения удалённого закрываются: просроченное (R3) — expired (decided_at — срок), прочее — cancelled
-- (account_deleted)
UPDATE team_join_requests
   SET status       = CASE WHEN expires_at <= sqlc.arg(now)::timestamptz THEN 'expired' ELSE 'cancelled' END::team_request_status,
       close_reason = CASE WHEN expires_at <= sqlc.arg(now)::timestamptz THEN NULL ELSE 'account_deleted' END,
       decided_at   = CASE WHEN expires_at <= sqlc.arg(now)::timestamptz THEN expires_at ELSE sqlc.arg(now)::timestamptz END
 WHERE user_id = @user_id AND status = 'pending';

-- name: ClearAccountMessages :exec
-- сообщения всех заявок удалённого стираются (спека §3.15)
UPDATE team_join_requests SET message = NULL WHERE user_id = @user_id AND message IS NOT NULL;

-- name: DeleteAccountConsents :exec
-- журнал согласий удалённого по командам, где он не капитан (свои команды — план 2), — как журнал players
DELETE FROM team_captain_consents c
 WHERE c.user_id = @user_id
   AND NOT EXISTS (SELECT 1 FROM teams t WHERE t.id = c.team_id AND t.captain_id = @user_id);
