-- Обращения и вступление (спека teams §3.5–§3.7, §3.15; план teams 1, Task 7, R3, R9, R10): заявки (kind request) и
-- приглашения (kind invite) в team_join_requests, вступление в team_members. Пишет только api под замком команды
-- (LockTeam, teams.sql): сценарий по id обращения находит команду чтением без замка (RequestRef), берёт замок команды,
-- затем строку обращения (LockRequest) — порядок §3.16. Ленивое истечение (R3): pending с expires_at <= now читается как
-- expired; создающий новое обращение пары сперва переводит просроченное (ExpireStaleOfPair). Факты об игроке — только
-- представления identity_read_users и players_read_profiles.

-- name: JoinCandidate :one
-- то, что знают условия вступления об игроке (domain.Candidate): бан, период удаления, профиль, возраст на сегодня
SELECT (u.status = 'banned')::boolean AS banned,
       u.hidden,
       coalesce(p.profile_complete, false)::boolean AS profile_complete,
       (u.age_years IS NOT NULL)::boolean AS has_age,
       coalesce(u.age_years, 0)::int AS age_years
  FROM identity_read_users u
  LEFT JOIN players_read_profiles p ON p.user_id = u.id
 WHERE u.id = @id;

-- name: PairMembership :one
-- членство пары: активное, иначе последнее (повтор «принять» уже принятого — текущее членство, Б-04)
SELECT status::text AS status, joined_at, left_at, leave_reason
  FROM team_members
 WHERE team_id = @team_id AND user_id = @user_id
 ORDER BY (status = 'active') DESC, joined_at DESC, id DESC
 LIMIT 1;

-- name: ExpireStaleOfPair :exec
-- просроченное открытое обращение пары — expired (R3): иначе team_join_requests_open_key не пустит новое; decided_at
-- истёкшего — его срок (одно правило с ленивым чтением ReadRequests)
UPDATE team_join_requests
   SET status = 'expired', decided_at = expires_at
 WHERE team_id = @team_id AND user_id = @user_id AND status = 'pending' AND expires_at <= sqlc.arg(now)::timestamptz;

-- name: OpenOfPair :one
-- живое открытое обращение пары (одно на пару — индекс team_join_requests_open_key)
SELECT id, kind::text AS kind
  FROM team_join_requests
 WHERE team_id = @team_id AND user_id = @user_id AND status = 'pending' AND expires_at > sqlc.arg(now)::timestamptz;

-- name: LastDeclinedAt :one
-- когда пару последний раз отклонили (заявку — капитан, приглашение — игрок): повтор через 7 дней (Р4, Р24)
SELECT decided_at
  FROM team_join_requests
 WHERE team_id = @team_id AND user_id = @user_id AND kind = sqlc.arg(kind)::text::join_request_kind
   AND status = 'declined'
 ORDER BY decided_at DESC
 LIMIT 1;

-- name: InsertRequest :exec
-- новое открытое обращение: заявка (source request|link, сообщение или NULL) или приглашение (invited_by)
INSERT INTO team_join_requests (id, team_id, user_id, kind, message, status, source, invited_by, created_at, expires_at)
VALUES (@id, @team_id, @user_id, sqlc.arg(kind)::text::join_request_kind, sqlc.narg(message)::text, 'pending',
        sqlc.narg(source)::text, sqlc.narg(invited_by)::uuid, sqlc.arg(now)::timestamptz,
        sqlc.arg(expires_at)::timestamptz);

-- name: RequestRef :one
-- обращение без замка: его команда (замок команды — первым, §3.16), адресат и вид
SELECT team_id, user_id, kind::text AS kind
  FROM team_join_requests
 WHERE id = @id;

-- name: LockRequest :one
-- замок обращения под замком команды и его состояние (одна таблица — перечитывается вместе с замком)
SELECT team_id, user_id, kind::text AS kind, status::text AS status, expires_at
  FROM team_join_requests
 WHERE id = @id
   FOR UPDATE;

-- name: DecideRequest :one
-- закрыть открытое обращение: accepted, declined (код причины — только у заявки), withdrawn, cancelled; пригласивший
-- (у заявки NULL) — получатель события решения
UPDATE team_join_requests
   SET status         = sqlc.arg(status)::text::team_request_status,
       decided_by     = sqlc.narg(decided_by)::uuid,
       decided_at     = sqlc.arg(now)::timestamptz,
       decline_reason = sqlc.narg(decline_reason)::text
 WHERE id = @id AND status = 'pending'
RETURNING invited_by;

-- name: ReadRequests :many
-- обращения ids для ответа: адресат (ник, возраст для fits_age — наружу только признак), статус с ленивым истечением
-- (истёкшее — expired; decided_at ему ставит сервис — срок, как ExpireStaleOfPair)
SELECT r.id, r.team_id, r.user_id,
       u.nickname::text AS nickname,
       (u.age_years IS NOT NULL)::boolean AS has_age,
       coalesce(u.age_years, 0)::int AS age_years,
       r.kind::text AS kind, r.source, r.message,
       (CASE WHEN r.status = 'pending' AND r.expires_at <= sqlc.arg(now)::timestamptz THEN 'expired'
             ELSE r.status::text END)::text AS status,
       r.decline_reason, r.created_at, r.expires_at, r.decided_at
  FROM team_join_requests r
  JOIN identity_read_users u ON u.id = r.user_id
 WHERE r.id = ANY (@ids::uuid[]);

-- name: TeamRequestPage :many
-- обращения команды вида kind, новые первыми (курсор page v1 — created_at, id); адресат в бане или периоде удаления
-- капитану и вице не виден (спека §3.15); status — с ленивым истечением
SELECT r.id, r.created_at
  FROM team_join_requests r
  JOIN identity_read_users u ON u.id = r.user_id
 WHERE r.team_id = @team_id AND r.kind = sqlc.arg(kind)::text::join_request_kind
   AND NOT u.hidden AND u.status <> 'banned'
   AND (sqlc.narg(status)::text IS NULL
        OR (CASE WHEN r.status = 'pending' AND r.expires_at <= sqlc.arg(now)::timestamptz THEN 'expired'
                 ELSE r.status::text END) = sqlc.narg(status)::text)
   AND (NOT @after::boolean OR (r.created_at, r.id) < (@after_at::timestamptz, @after_id::uuid))
 ORDER BY r.created_at DESC, r.id DESC
 LIMIT sqlc.arg(row_limit)::bigint;

-- name: MyRequestPage :many
-- обращения игрока вида kind, новые первыми; команда в городе выключенной страны не входит (как MyHistory)
SELECT r.id, r.created_at
  FROM team_join_requests r
  JOIN teams t ON t.id = r.team_id
  JOIN geo_read_city_settings g ON g.city_id = t.city_id AND g.country_enabled
 WHERE r.user_id = @user_id AND r.kind = sqlc.arg(kind)::text::join_request_kind
   AND (sqlc.narg(status)::text IS NULL
        OR (CASE WHEN r.status = 'pending' AND r.expires_at <= sqlc.arg(now)::timestamptz THEN 'expired'
                 ELSE r.status::text END) = sqlc.narg(status)::text)
   AND (NOT @after::boolean OR (r.created_at, r.id) < (@after_at::timestamptz, @after_id::uuid))
 ORDER BY r.created_at DESC, r.id DESC
 LIMIT sqlc.arg(row_limit)::bigint;
