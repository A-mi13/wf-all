-- Решения модератора (спека pitches §3.4 п. 5, §3.5–§3.5.2, §3.8, §7.2; план Task 9): публикация, отклонение, правка
-- (UpdatePitchFields в pitches.sql), закрытие, решения по предложениям, снятие и просмотр фото, «оставить» по жалобам.
-- Пишет только admin в транзакции ручки с Idempotency-Key. Порядок замков §3.13: поле — первым отдельным оператором
-- (LockPitch в proposals.sql), затем строки предложений, фото и жалоб этого поля, объект media — последним
-- (media/intx). Решения пишут все поля решения разом (CHECK пар «статус — поля» 0030).

-- name: MarkPublished :one
-- pending → published: кто и когда решил
UPDATE pitches
   SET status = 'published', reviewed_at = sqlc.arg(now)::timestamptz, reviewed_by_staff_id = sqlc.arg(staff_id)::uuid, reviewed_by_label = sqlc.arg(staff_label)::text,
       version = version + 1, updated_at = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: MarkRejected :one
-- pending → rejected: reviewed_* — кто отклонил (контракт AdminPitchDecision: «когда опубликовано или отклонено»),
-- код и комментарий автору
UPDATE pitches
   SET status = 'rejected', reviewed_at = sqlc.arg(now)::timestamptz, reviewed_by_staff_id = sqlc.arg(staff_id)::uuid, reviewed_by_label = sqlc.arg(staff_label)::text,
       reject_code = sqlc.arg(reject_code)::text, reject_comment = sqlc.narg(reject_comment)::text, version = version + 1,
       updated_at = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: MarkClosed :one
-- published → closed: код причины (комментарий закрытия — только reason аудита, колонки нет); reviewed_* — от публикации
UPDATE pitches
   SET status = 'closed', closed_at = sqlc.arg(now)::timestamptz, close_code = sqlc.arg(close_code)::text, version = version + 1, updated_at = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;

-- name: MarkPhotosReviewed :many
-- «модератор видел» (§3.5.1): только перечисленные фото этого поля, ещё не просмотренные; чужие, удалённые и уже
-- просмотренные пропускаются без ошибки
UPDATE pitch_photos
   SET reviewed_at = sqlc.arg(now)::timestamptz, reviewed_by_staff_id = sqlc.arg(staff_id)::uuid, reviewed_by_label = sqlc.arg(staff_label)::text
 WHERE pitch_id = @pitch_id AND object_id = ANY (@object_ids::uuid[]) AND reviewed_at IS NULL
RETURNING object_id;

-- name: DeletePitchPhotos :many
-- отклонение (Р20): все строки фото поля (жалобы — каскадом); объекты открепляет media/intx по каждому
DELETE FROM pitch_photos WHERE pitch_id = @pitch_id RETURNING object_id;

-- name: CloseOpenProposals :many
-- поле закрыто (§3.4 п. 5): открытые предложения → closed без сотрудника и комментария (CHECK
-- pitch_edit_proposals_status_fields); оператор идёт под замком поля и видит закоммиченные предложения
UPDATE pitch_edit_proposals
   SET status = 'closed', decided_at = sqlc.arg(now)::timestamptz, version = version + 1,
       updated_at = sqlc.arg(now)::timestamptz
 WHERE pitch_id = @pitch_id AND status = 'pending'
RETURNING id, proposed_by, version;

-- name: ProposalPitch :one
-- поле предложения отдельным чтением без замка (pitch_id не меняется): замок поля берётся до строки предложения
-- (§3.13 — порядок «предложение раньше поля» запрещён)
SELECT pitch_id FROM pitch_edit_proposals WHERE id = @id;

-- name: LockProposal :one
-- строка предложения — после замка поля
SELECT status::text AS status, proposed_by, changes FROM pitch_edit_proposals WHERE id = @id FOR UPDATE;

-- name: MarkProposalAccepted :one
-- принятие: сотрудник, время решения; комментария нет (контракт: comment — только у rejected)
UPDATE pitch_edit_proposals
   SET status = 'accepted', reviewed_by_staff_id = sqlc.arg(staff_id)::uuid, reviewed_by_label = sqlc.arg(staff_label)::text,
       decided_at = sqlc.arg(now)::timestamptz, version = version + 1, updated_at = sqlc.arg(now)::timestamptz
 WHERE id = @id AND status = 'pending'
RETURNING version;

-- name: MarkProposalRejected :one
-- отклонение: сотрудник, код и комментарий автору
UPDATE pitch_edit_proposals
   SET status = 'rejected', reviewed_by_staff_id = sqlc.arg(staff_id)::uuid, reviewed_by_label = sqlc.arg(staff_label)::text,
       reject_code = sqlc.arg(reject_code)::text, comment = sqlc.narg(comment)::text, decided_at = sqlc.arg(now)::timestamptz,
       version = version + 1, updated_at = sqlc.arg(now)::timestamptz
 WHERE id = @id AND status = 'pending'
RETURNING version;

-- name: LockPitchPhoto :one
-- строка фото этого поля — после замка поля (§3.13 п. 2); нет — ErrNoRows
SELECT object_id FROM pitch_photos WHERE object_id = @object_id AND pitch_id = @pitch_id FOR UPDATE;

-- name: CountOpenReports :one
-- открытые жалобы фото (их число — в аудите снятия)
SELECT count(*) FROM pitch_photo_reports WHERE object_id = @object_id AND resolved_at IS NULL;

-- name: DeletePitchPhoto :exec
-- снятие модератором: строка фото поля (жалобы — каскадом, ON DELETE CASCADE от имени владельца)
DELETE FROM pitch_photos WHERE object_id = @object_id AND pitch_id = @pitch_id;

-- name: DismissReports :many
-- «оставить» (§3.5.2, R1-I2): только открытые жалобы фото, поданные не позже показанной границы; комментарий
-- стирается (CHECK pitch_photo_reports_comment); коды причин — в аудит
UPDATE pitch_photo_reports
   SET resolved_at = sqlc.arg(now)::timestamptz, resolved_by_staff_id = sqlc.arg(staff_id)::uuid, resolved_by_label = sqlc.arg(staff_label)::text, comment = NULL
 WHERE object_id = @object_id AND resolved_at IS NULL AND created_at <= @until
RETURNING reason_code;
