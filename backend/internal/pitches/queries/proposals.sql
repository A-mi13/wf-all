-- Предложения правок игрока (спека pitches §3.4 п. 1–4, §3.6 «Мои предложения», §3.13): предложить, отозвать, свой
-- список. Пишет только api в транзакции ручки с Idempotency-Key. Замок поля — всегда первым и отдельным оператором,
-- строка предложения — после него (порядок «предложение раньше поля» запрещён).

-- name: PitchCity :one
-- город поля до транзакции предложения (geo.City — вне транзакции; город поля не меняется); видимость — под замком
SELECT city_id FROM pitches WHERE id = @id;

-- name: SharePitch :one
-- замок поля для предложения (§3.13 п. 1: FOR SHARE — нужен только неизменный статус); закрытие и слияние берут
-- FOR UPDATE и ждут коммита предложения, поэтому сирот нет (§3.4 п. 5)
SELECT id FROM pitches WHERE id = @id FOR SHARE;

-- name: LockPitch :one
-- замок поля (§3.13 п. 1) отдельным оператором — до строк его предложений
SELECT id FROM pitches WHERE id = @id FOR UPDATE;

-- name: InsertProposal :one
-- новое предложение (pending, version 1); второе открытое той же пары — 23505 pitch_edit_proposals_open_key
INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, version, created_at, updated_at)
VALUES (@id, @pitch_id, @proposed_by, @changes::jsonb, 'pending', 1, @now, @now)
RETURNING created_at;

-- name: MyProposalPitch :one
-- поле своего предложения до замков (pitch_id не меняется): чужое и несуществующее — нет строки
SELECT pitch_id FROM pitch_edit_proposals WHERE id = @id AND proposed_by = @user_id;

-- name: LockMyProposal :one
-- строка своего предложения — после замка поля
SELECT status::text AS status FROM pitch_edit_proposals WHERE id = @id AND proposed_by = @user_id FOR UPDATE;

-- name: WithdrawProposal :one
-- отзыв автором: без сотрудника и кода (CHECK pitch_edit_proposals_status_fields), decided_at — время отзыва
UPDATE pitch_edit_proposals
   SET status = 'withdrawn', decided_at = sqlc.arg(now)::timestamptz, version = version + 1,
       updated_at = sqlc.arg(now)::timestamptz
 WHERE id = @id AND status = 'pending'
RETURNING version;

-- name: ReadMyProposal :one
-- своё предложение с текущим названием поля (схема PitchEditProposal)
SELECT e.id, e.pitch_id, p.name AS pitch_name, e.changes, e.status::text AS status, e.reject_code, e.comment,
       e.created_at, e.decided_at
  FROM pitch_edit_proposals e
  JOIN pitches p ON p.id = e.pitch_id
 WHERE e.id = @id AND e.proposed_by = @user_id;

-- name: ListMyProposals :many
-- свои предложения всех статусов с текущим названием поля, новые сверху; курсор — (created_at, id) (page v1)
SELECT e.id, e.pitch_id, p.name AS pitch_name, e.changes, e.status::text AS status, e.reject_code, e.comment,
       e.created_at, e.decided_at
  FROM pitch_edit_proposals e
  JOIN pitches p ON p.id = e.pitch_id
 WHERE e.proposed_by = @user_id
   AND (NOT @after::boolean OR (e.created_at, e.id) < (@after_at::timestamptz, @after_id::uuid))
 ORDER BY e.created_at DESC, e.id DESC
 LIMIT sqlc.arg(row_limit)::bigint;
