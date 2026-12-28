-- Капитанство (спека teams §3.10–§3.12; план teams 2, Task 4, R13, Р53): факты капитана для статуса команды, факты
-- кандидата в капитаны, запись статуса. Чужое — только представления identity (identity_read_users,
-- identity_read_restrictions, identity_read_captain_permits). Бан — живая строка login в identity_read_restrictions, не
-- users.status (срочный бан истекает раньше, чем чистка сменит статус; ревью плана I5). Чтения — под замком команды
-- вызывающего, сами строк не запирают.

-- name: CaptainFacts :one
-- факты капитана команды (R13): удалён, скрыт, бан (без срока — навсегда), допуск в городе команды, ограничение
-- captain, флаг «пропал» и число активных не скрытых членов, кроме капитана (авто-архив, П9)
SELECT u.deleted,
       u.hidden,
       EXISTS (SELECT 1 FROM identity_read_restrictions r
                WHERE r.user_id = t.captain_id AND r.capability = 'login')::boolean AS banned,
       EXISTS (SELECT 1 FROM identity_read_restrictions r
                WHERE r.user_id = t.captain_id AND r.capability = 'login' AND r.until IS NULL)::boolean AS banned_forever,
       EXISTS (SELECT 1 FROM identity_read_captain_permits p
                WHERE p.user_id = t.captain_id AND p.city_id = t.city_id)::boolean AS permit_live,
       EXISTS (SELECT 1 FROM identity_read_restrictions r
                WHERE r.user_id = t.captain_id AND r.capability = 'captain')::boolean AS captain_restricted,
       (t.away_since IS NOT NULL)::boolean AS away,
       (SELECT count(*)
          FROM team_members m
          JOIN identity_read_users mu ON mu.id = m.user_id
         WHERE m.team_id = t.id AND m.status = 'active' AND NOT mu.hidden AND m.user_id <> t.captain_id)::int
           AS others_active
  FROM teams t
  JOIN identity_read_users u ON u.id = t.captain_id
 WHERE t.id = @team_id;

-- name: CandidateFacts :one
-- факты кандидата в капитаны команды (Р53): активный член, скрыт, бан (то же правило, что у CaptainFacts), ограничение
-- captain, допуск в городе команды, капитан другой неархивной команды города (включая приостановленную — в отличие от
-- порта CaptainBlocksCity, Р50)
SELECT EXISTS (SELECT 1 FROM team_members m
                WHERE m.team_id = t.id AND m.user_id = u.id AND m.status = 'active')::boolean AS active_member,
       u.hidden,
       EXISTS (SELECT 1 FROM identity_read_restrictions r
                WHERE r.user_id = u.id AND r.capability = 'login')::boolean AS banned,
       EXISTS (SELECT 1 FROM identity_read_restrictions r
                WHERE r.user_id = u.id AND r.capability = 'captain')::boolean AS captain_restricted,
       EXISTS (SELECT 1 FROM identity_read_captain_permits p
                WHERE p.user_id = u.id AND p.city_id = t.city_id)::boolean AS permit_live,
       EXISTS (SELECT 1 FROM teams o
                WHERE o.captain_id = u.id AND o.city_id = t.city_id AND o.status <> 'archived'
                  AND o.id <> t.id)::boolean AS captain_elsewhere
  FROM teams t
  JOIN identity_read_users u ON u.id = @user_id
 WHERE t.id = @team_id;

-- name: SetTeamStatus :one
-- пересчёт статуса (R13): active (pause_reason NULL) или paused с причиной; away_since не трогается — флаг «пропал»
-- переживает другую паузу и возвращается после неё (Review Focus 3)
UPDATE teams
   SET status       = sqlc.arg(status)::text::team_status,
       pause_reason = sqlc.narg(pause_reason)::text,
       version      = version + 1,
       updated_at   = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: CityChangeTeams :many
-- команды, замки которых берёт смена города (R19, решение 28.12), по возрастанию id: неархивные, где игрок капитан в
-- своём текущем городе, и неархивные с передачей awaiting_permit к нему (в любом городе — гонка с ClearHandoverInTx)
SELECT t.id
  FROM identity_read_users u
  JOIN teams t ON t.captain_id = u.id AND t.city_id = u.city_id
 WHERE u.id = @user_id AND t.status <> 'archived'
 UNION
SELECT t.id
  FROM captaincy_transfers tr
  JOIN teams t ON t.id = tr.team_id
 WHERE tr.to_user_id = @user_id AND tr.status = 'awaiting_permit' AND t.status <> 'archived'
 ORDER BY id;

-- name: SetAway :exec
-- ответ pause при смене города (Р44): флаг «пропал»; статус, версию и событие пишет пересчёт (recomputeLocked)
UPDATE teams SET away_since = sqlc.arg(now)::timestamptz, updated_at = sqlc.arg(now)::timestamptz WHERE id = @id;
