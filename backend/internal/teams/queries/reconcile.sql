-- Подписчик teams.captaincy и суточная сверка teams.reconcile (план teams 2, Task 6, R14, R23, F3). Роль worker: только
-- колонки R5. Замки — §3.16: строки teams (LockTeam, по возрастанию id) раньше обращений; поиск команд — чтением без
-- замка, обращения — FOR UPDATE уже под замком их команды.

-- name: CaptainTeams :many
-- неархивные команды, где игрок капитан (пересчёт по событиям аккаунта, R14), по id
SELECT id FROM teams WHERE captain_id = @user_id AND status <> 'archived' ORDER BY id;

-- name: CaptainTeamsInCity :many
-- неархивные команды города, где игрок капитан (допуск выдан или отозван, R14), по id
SELECT id FROM teams WHERE captain_id = @user_id AND city_id = @city_id AND status <> 'archived' ORDER BY id;

-- name: AwaitingTransferTeams :many
-- команды передач, ждущих допуска по заявке, — чтение без замка (замок команды берётся следующим, §3.16)
SELECT DISTINCT team_id FROM captaincy_transfers
 WHERE application_id = @application_id AND status = 'awaiting_permit'
 ORDER BY team_id;

-- name: LockAwaitingTransfers :many
-- передачи заявки, ждущие допуска, под уже взятыми замками их команд; порядок обработки — created_at (ревью плана m2)
SELECT * FROM captaincy_transfers
 WHERE application_id = @application_id AND status = 'awaiting_permit' AND team_id = ANY(@team_ids::uuid[])
 ORDER BY created_at, id
   FOR UPDATE;

-- name: FailTransfer :exec
-- передача, ждавшая допуска, не завершилась (R15): failed с кодом, decided_at = now
UPDATE captaincy_transfers
   SET status = 'failed', failure_code = @failure_code::text, decided_at = sqlc.arg(now)::timestamptz, expires_at = NULL
 WHERE id = @id;

-- name: DeleteUserConsents :execrows
-- журнал согласий удалённого — по всем командам, включая архивные и те, где он уже не капитан (F3, решение 17.12:
-- фильтр «где он капитан» при гонке двух подписок user_deleted оставил бы строки навсегда)
DELETE FROM team_captain_consents WHERE user_id = @user_id;

-- name: ReconcileTeamPage :many
-- пачка неархивных команд сверки по id после курсора (R23)
SELECT id FROM teams WHERE status <> 'archived' AND id > @after ORDER BY id LIMIT @lim;

-- name: ExpireTeamRequests :many
-- просроченные открытые заявки и приглашения команды — expired, decided_at = срок (R3, R23)
UPDATE team_join_requests
   SET status = 'expired', decided_at = expires_at
 WHERE team_id = @team_id AND status = 'pending' AND expires_at <= sqlc.arg(now)::timestamptz
RETURNING id, user_id, kind::text AS kind, invited_by;

-- name: ExpireTeamTransfers :many
-- просроченная открытая передача команды — expired, decided_at = срок (R23)
UPDATE captaincy_transfers
   SET status = 'expired', decided_at = expires_at, expires_at = NULL
 WHERE team_id = @team_id AND status = 'pending' AND expires_at <= sqlc.arg(now)::timestamptz
RETURNING id, from_user_id, to_user_id;

-- name: AwaitingDecidedOfTeam :many
-- передачи команды, ждущие допуска, чья заявка identity уже не pending (событие потеряно — ревью плана I8), под замком
-- команды. Замок + JOIN одним оператором допустим (backend-schema): передачи команды меняются только под её замком,
-- который у нас, — ожидания замка строки и перечитывания со старым снимком заявки нет
SELECT sqlc.embed(tr), a.status::text AS application_status
  FROM captaincy_transfers tr
  JOIN identity_read_captain_applications a ON a.id = tr.application_id
 WHERE tr.team_id = @team_id AND tr.status = 'awaiting_permit' AND a.status <> 'pending'
 ORDER BY tr.created_at, tr.id
   FOR UPDATE OF tr;

-- name: DeleteDeletedConsents :execrows
-- журнал согласий удалённых аккаунтов (R23 п. 3: событие user_deleted потеряно или строки до плана 2)
DELETE FROM team_captain_consents c
 USING identity_read_users u
 WHERE u.id = c.user_id AND u.deleted;
