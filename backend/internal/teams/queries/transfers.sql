-- Передача капитанства и закрытие обращений капитанства (спека teams §3.10, §3.13; план teams 2, Task 5, R9–R12).
-- Замки — §3.16: строка команды (LockTeam) раньше, передача и запрос — после (LockTransfer, Open…ForUpdate); identity
-- (заявка «принимает команду») — после замков teams. Ленивое истечение pending (expires_at <= now) — как R3 плана 1:
-- читается expired; в базу expired пишет только тот, кто закрывает строку (decided_at = срок, expires_at = NULL —
-- CHECK captaincy_transfers_expires).

-- name: TransferRef :one
-- команда и участники передачи без замка (сценарий по id передачи сперва находит команду, затем берёт её замок)
SELECT team_id, from_user_id, to_user_id FROM captaincy_transfers WHERE id = @id;

-- name: LockTransfer :one
-- передача под замком команды: та же команда, иначе нет строки (единый 404)
SELECT * FROM captaincy_transfers WHERE id = @id AND team_id = @team_id FOR UPDATE;

-- name: ReadTransfer :one
SELECT * FROM captaincy_transfers WHERE id = @id;

-- name: ExpireStaleTransfer :exec
-- просроченная открытая передача команды становится expired (иначе captaincy_transfers_open_key не пустит новую)
UPDATE captaincy_transfers
   SET status = 'expired', decided_at = expires_at, expires_at = NULL
 WHERE team_id = @team_id AND status = 'pending' AND expires_at <= sqlc.arg(now)::timestamptz;

-- name: OpenTransferExists :one
SELECT EXISTS (
       SELECT 1 FROM captaincy_transfers
        WHERE team_id = @team_id
          AND (status = 'awaiting_permit' OR status = 'pending' AND expires_at > sqlc.arg(now)::timestamptz))::boolean;

-- name: InsertTransfer :exec
-- передача капитаном (source captain): pending со сроком
INSERT INTO captaincy_transfers (id, team_id, from_user_id, to_user_id, source, status, expires_at, created_at)
VALUES (@id, @team_id, @from_user_id, @to_user_id, 'captain', 'pending', sqlc.arg(expires_at)::timestamptz,
        sqlc.arg(now)::timestamptz);

-- name: SetTransferConsent :exec
-- выбор принимающего о показе ника (R8): переносится в журнал согласий при завершении
UPDATE captaincy_transfers
   SET consent_visible = @visible, consent_version = @version::text, consent_locale = @locale::text
 WHERE id = @id;

-- name: SetTransferAwaiting :exec
-- принятие без допуска: заявка identity в городе команды, срока нет (R10); 23505 captaincy_transfers_application_idx —
-- у заявки уже есть живая передача (R4)
UPDATE captaincy_transfers
   SET status = 'awaiting_permit', expires_at = NULL, application_id = @application_id
 WHERE id = @id;

-- name: CloseTransfer :one
-- решение по открытой передаче (accepted, declined, cancelled): срок снимается, decided_at = now; просроченная pending
-- при закрытии системой — expired со сроком решения
UPDATE captaincy_transfers
   SET status     = CASE WHEN status = 'pending' AND expires_at <= sqlc.arg(now)::timestamptz THEN 'expired'
                         ELSE sqlc.arg(status)::text END::team_transfer_status,
       decided_at = CASE WHEN status = 'pending' AND expires_at <= sqlc.arg(now)::timestamptz THEN expires_at
                         ELSE sqlc.arg(now)::timestamptz END,
       expires_at = NULL
 WHERE id = @id
RETURNING status::text;

-- name: OpenTransfersTo :many
-- открытые передачи команды к игроку под замком (R12: уход, удаление аккаунта)
SELECT id, status::text AS status, application_id
  FROM captaincy_transfers
 WHERE team_id = @team_id AND to_user_id = @user_id AND status IN ('pending', 'awaiting_permit')
 ORDER BY id
   FOR UPDATE;

-- name: OpenTransfersOfTeam :many
-- все открытые передачи команды под замком (R12: роспуск и архив)
SELECT id, status::text AS status, application_id
  FROM captaincy_transfers
 WHERE team_id = @team_id AND status IN ('pending', 'awaiting_permit')
 ORDER BY id
   FOR UPDATE;

-- name: AwaitingTransferInCity :one
-- у игрока уже есть передача awaiting_permit другой команды того же города (R4: одна живая передача на заявку)
SELECT EXISTS (
       SELECT 1
         FROM captaincy_transfers tr
         JOIN teams t ON t.id = tr.team_id
        WHERE tr.to_user_id = @user_id AND tr.status = 'awaiting_permit' AND t.city_id = @city_id
          AND tr.team_id <> @team_id)::boolean;

-- name: OpenTransferOfTeam :one
-- открытая непросроченная передача команды (getTeamCaptaincy); нет — ErrNoRows
SELECT *
  FROM captaincy_transfers
 WHERE team_id = @team_id
   AND (status = 'awaiting_permit' OR status = 'pending' AND expires_at > sqlc.arg(now)::timestamptz);

-- name: OpenClaimOfTeam :one
-- открытый запрос «капитан пропал» команды (getTeamCaptaincy); нет — ErrNoRows
SELECT id, team_id, basis, reason_code, status, created_at, decided_at
  FROM team_captaincy_claims
 WHERE team_id = @team_id AND status = 'pending';

-- name: OpenClaimsBy :many
-- открытый запрос игрока в команде под замком (R12: уход, удаление аккаунта)
SELECT id
  FROM team_captaincy_claims
 WHERE team_id = @team_id AND claimant_id = @user_id AND status = 'pending'
   FOR UPDATE;

-- name: OpenClaimsOfTeam :many
-- открытый запрос команды под замком (R11 — смена капитана, R12 — роспуск и архив)
SELECT id
  FROM team_captaincy_claims
 WHERE team_id = @team_id AND status = 'pending'
   FOR UPDATE;

-- name: WithdrawClaim :exec
-- система закрывает запрос: withdrawn с причиной (captain_changed, left_team, team_archived, team_abandoned,
-- account_deleted)
UPDATE team_captaincy_claims
   SET status = 'withdrawn', close_reason = @close_reason::text, decided_at = sqlc.arg(now)::timestamptz
 WHERE id = @id;

-- name: SetCaptain :one
-- новый капитан (R11): «пропал» снимается — и пауза captain_away вместе с ним (CHECK teams_away); итоговый статус по
-- фактам нового капитана пишет пересчёт (recomputeLocked) с событием; 23505 teams_one_per_captain_per_city — он уже
-- капитан в городе (R10)
UPDATE teams
   SET captain_id   = @captain_id,
       away_since   = NULL,
       status       = CASE WHEN pause_reason = 'captain_away' THEN 'active' ELSE status END,
       pause_reason = CASE WHEN pause_reason = 'captain_away' THEN NULL ELSE pause_reason END,
       version      = version + 1,
       updated_at   = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: DeleteTeamConsentsOf :exec
-- журнал согласий удалённого прежнего капитана по команде (R11; DELETE — только worker)
DELETE FROM team_captain_consents WHERE team_id = @team_id AND user_id = @user_id;
