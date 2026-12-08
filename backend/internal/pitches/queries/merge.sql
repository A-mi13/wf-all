-- Слияние дублей вдвоём (спека pitches §3.10, §4; план Task 10, R8, R9): запрос (admin в транзакции ручки с
-- Idempotency-Key — чтение без замка) и исполнитель pitches.merge (под savepoint approvals — после LockPitch обоих
-- полей по возрастанию id, §3.13). Фото и предложения исходного — DeletePitchPhotos и CloseOpenProposals
-- (admin_decide.sql).

-- name: MergeSide :one
-- поле пары: статус, город, версия; confirmed — confirm совпал с ключом названия (R8: тот же NFKC, что у
-- name_normalized, 0031; пустой ключ не совпадает ни с чем — такое поле сперва переименовать)
SELECT status::text AS status, city_id, version,
       (normalize_text(normalize(sqlc.arg(confirm)::text, NFKC)) = name_normalized
        AND name_normalized <> '')::boolean AS confirmed
  FROM pitches
 WHERE id = @id;

-- name: MarkMerged :one
-- исходное → merged: reviewed_* не трогаются (слит pending — решения нет, R6: «был опубликован» — reviewed_at)
UPDATE pitches
   SET status = 'merged', merged_into_id = sqlc.arg(into_id)::uuid, version = version + 1,
       updated_at = sqlc.arg(now)::timestamptz
 WHERE id = @id
RETURNING version;
