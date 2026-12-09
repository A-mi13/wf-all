-- Фото поля (спека pitches §3.5, §3.13, R5, R15): прикрепить, удалить своё, подписчик media. Замок поля — первым и
-- отдельным оператором (LockPitch в proposals.sql), строки pitch_photos — после него; объект media — последним
-- (media/intx). Пишут api (прикрепить, удалить) и worker (подписчик: только DELETE).

-- name: PhotoAttached :one
-- строка с этим объектом у поля уже есть (повтор «завершить» с другим ключом — тот же ответ до проверки предела, r1-m1)
SELECT EXISTS (SELECT 1 FROM pitch_photos WHERE object_id = @object_id AND pitch_id = @pitch_id) AS attached;

-- name: InsertPhoto :execrows
-- новое фото (reviewed_* — NULL: модератор его не видел, §3.5.1); объект уже у другого поля — 0 строк, отказ даст
-- AttachInTx (владелец объекта другой)
INSERT INTO pitch_photos (object_id, pitch_id, added_by_user, created_at)
VALUES (@object_id, @pitch_id, @added_by_user, @now)
ON CONFLICT (object_id) DO NOTHING;

-- name: DeleteMyPhoto :one
-- удаление своего фото автором (§3.5); чужое или нет строки — ErrNoRows. Открытые жалобы уходят каскадом
DELETE FROM pitch_photos
 WHERE object_id = @object_id AND pitch_id = @pitch_id AND added_by_user = @user_id
RETURNING object_id;

-- name: DeleteEndedPhoto :execrows
-- подписчик media.object_rejected / object_taken_down: строка фото поля-владельца объекта — после замка этого поля
-- (LockPitch; у worker FOR UPDATE держится на колоночном UPDATE (updated_at), grants.sql); нет строки — 0
DELETE FROM pitch_photos WHERE object_id = @object_id AND pitch_id = @pitch_id;
