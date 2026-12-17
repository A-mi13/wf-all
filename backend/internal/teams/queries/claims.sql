-- Запрос «капитан пропал», возврат из паузы и решения модератора (спека teams §3.11, §3.12, §7.2; план teams 2, Task 7,
-- R16–R18). Замки — §3.16: строка команды (LockTeam) раньше, запрос — после (LockClaim); сценарий по id запроса сперва
-- находит его команду чтением без замка (ClaimRef). День активности капитана — только identity_read_last_active и
-- только внутрь domain.ClaimBasis: наружу — начало суток (Р59).

-- name: CaptainLastActive :one
-- день последней активности капитана команды; удалённого в представлении нет — ErrNoRows
SELECT a.last_active_on::date AS last_active_on
  FROM teams t
  JOIN identity_read_last_active a ON a.user_id = t.captain_id
 WHERE t.id = @team_id;

-- name: InsertClaim :exec
-- запрос игрока: pending; выбор о показе ника — три поля вместе или ни одного (CHECK team_captaincy_claims_consent);
-- 23505 team_captaincy_claims_open_key — открытый уже есть
INSERT INTO team_captaincy_claims (id, team_id, claimant_id, basis, reason_code, status, consent_visible,
                                   consent_version, consent_locale, created_at)
VALUES (@id, @team_id, @claimant_id, @basis::text, @reason_code::text, 'pending', sqlc.narg(consent_visible)::boolean,
        sqlc.narg(consent_version)::text, sqlc.narg(consent_locale)::text, sqlc.arg(now)::timestamptz);

-- name: ClaimRef :one
-- команда и заявитель запроса без замка (сценарий по id запроса сперва находит команду, затем берёт её замок)
SELECT team_id, claimant_id FROM team_captaincy_claims WHERE id = @id;

-- name: LockClaim :one
-- запрос под замком команды: та же команда, иначе нет строки (единый 404)
SELECT * FROM team_captaincy_claims WHERE id = @id AND team_id = @team_id FOR UPDATE;

-- name: ReadClaim :one
SELECT id, team_id, basis, reason_code, status, created_at, decided_at FROM team_captaincy_claims WHERE id = @id;

-- name: WithdrawOwnClaim :exec
-- заявитель отзывает свой запрос: withdrawn без причины системы (close_reason — только у закрытия системой)
UPDATE team_captaincy_claims
   SET status = 'withdrawn', decided_at = sqlc.arg(now)::timestamptz
 WHERE id = @id;

-- name: DecideClaim :exec
-- решение модератора: approved или rejected (с reject_reason — CHECK team_captaincy_claims_rejected), сотрудник и
-- снимок его подписи
UPDATE team_captaincy_claims
   SET status              = @status::text,
       reject_reason       = sqlc.narg(reject_reason)::text,
       decided_by_staff_id = @staff_id,
       decided_by_label    = @staff_label::text,
       decided_at          = sqlc.arg(now)::timestamptz
 WHERE id = @id;

-- name: InsertClaimTransfer :exec
-- передача по одобренному запросу (Р52, R17): source claim, от текущего капитана к заявителю, pending со сроком,
-- выбор о нике из запроса (R8); 23505 captaincy_transfers_open_key — открытая передача уже есть
INSERT INTO captaincy_transfers (id, team_id, from_user_id, to_user_id, source, claim_id, status, expires_at,
                                 consent_visible, consent_version, consent_locale, created_at)
VALUES (@id, @team_id, @from_user_id, @to_user_id, 'claim', @claim_id, 'pending', sqlc.arg(expires_at)::timestamptz,
        sqlc.narg(consent_visible)::boolean, sqlc.narg(consent_version)::text, sqlc.narg(consent_locale)::text,
        sqlc.arg(now)::timestamptz);

-- name: ClearAway :exec
-- resumeTeam (R18): флаг «пропал» снят; пауза captain_away снимается в том же операторе (CHECK teams_away), итоговый
-- статус по фактам капитана и событие — пересчёт (recomputeLocked) против причины до снятия; версию поднимает он
UPDATE teams
   SET away_since   = NULL,
       status       = CASE WHEN pause_reason = 'captain_away' THEN 'active' ELSE status END,
       pause_reason = CASE WHEN pause_reason = 'captain_away' THEN NULL ELSE pause_reason END,
       updated_at   = sqlc.arg(now)::timestamptz
 WHERE id = @id;

-- name: AdminPendingClaims :many
-- открытые запросы доступных сотруднику городов (all_cities — все; иначе city_ids) по (created_at, id), старые первыми;
-- фильтры города и команды; заявитель — ник и роль в команде сейчас (captain_id, vice_captain_id)
SELECT c.id, c.team_id, t.display_name AS team_name, t.city_id, c.claimant_id,
       u.nickname::text AS claimant_nickname,
       (CASE WHEN t.captain_id = c.claimant_id THEN 'captain'
             WHEN t.vice_captain_id = c.claimant_id THEN 'vice'
             ELSE 'member' END)::text AS claimant_role,
       c.basis, c.reason_code, c.status, c.created_at, c.decided_at, c.decided_by_label
  FROM team_captaincy_claims c
  JOIN teams t ON t.id = c.team_id
  JOIN identity_read_users u ON u.id = c.claimant_id
 WHERE c.status = 'pending'
   AND (@all_cities::boolean OR t.city_id = ANY (@city_ids::uuid[]))
   AND (sqlc.narg(city_id)::uuid IS NULL OR t.city_id = sqlc.narg(city_id)::uuid)
   AND (sqlc.narg(team_id)::uuid IS NULL OR c.team_id = sqlc.narg(team_id)::uuid)
   AND (NOT @after::boolean OR (c.created_at, c.id) > (sqlc.arg(after_at)::timestamptz, @after_id::uuid))
 ORDER BY c.created_at, c.id
 LIMIT sqlc.arg(row_limit)::bigint;

-- name: AdminDecidedClaims :many
-- решённые и отозванные запросы со статусом status по (decided_at, id), новые первыми; скоуп и фильтры — как у
-- открытых
SELECT c.id, c.team_id, t.display_name AS team_name, t.city_id, c.claimant_id,
       u.nickname::text AS claimant_nickname,
       (CASE WHEN t.captain_id = c.claimant_id THEN 'captain'
             WHEN t.vice_captain_id = c.claimant_id THEN 'vice'
             ELSE 'member' END)::text AS claimant_role,
       c.basis, c.reason_code, c.status, c.created_at, c.decided_at, c.decided_by_label
  FROM team_captaincy_claims c
  JOIN teams t ON t.id = c.team_id
  JOIN identity_read_users u ON u.id = c.claimant_id
 WHERE c.status = @status::text
   AND (@all_cities::boolean OR t.city_id = ANY (@city_ids::uuid[]))
   AND (sqlc.narg(city_id)::uuid IS NULL OR t.city_id = sqlc.narg(city_id)::uuid)
   AND (sqlc.narg(team_id)::uuid IS NULL OR c.team_id = sqlc.narg(team_id)::uuid)
   AND (NOT @after::boolean OR (c.decided_at, c.id) < (sqlc.arg(after_at)::timestamptz, @after_id::uuid))
 ORDER BY c.decided_at DESC, c.id DESC
 LIMIT sqlc.arg(row_limit)::bigint;

-- name: AdminClaim :one
-- запрос для ответа сотруднику после решения (скоуп проверен в транзакции решения)
SELECT c.id, c.team_id, t.display_name AS team_name, t.city_id, c.claimant_id,
       u.nickname::text AS claimant_nickname,
       (CASE WHEN t.captain_id = c.claimant_id THEN 'captain'
             WHEN t.vice_captain_id = c.claimant_id THEN 'vice'
             ELSE 'member' END)::text AS claimant_role,
       c.basis, c.reason_code, c.status, c.created_at, c.decided_at, c.decided_by_label
  FROM team_captaincy_claims c
  JOIN teams t ON t.id = c.team_id
  JOIN identity_read_users u ON u.id = c.claimant_id
 WHERE c.id = @id;
