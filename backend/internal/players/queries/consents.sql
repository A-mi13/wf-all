-- Журнал согласий на распространение (спека players §3.4, ст. 10.1 152-ФЗ): только добавление, в транзакции
-- изменения видимости. Без IP и UA.

-- name: InsertConsent :exec
INSERT INTO player_public_consents (id, user_id, action, consent_version, public_fields, client_kind, created_at)
VALUES (@id, @user_id, @action, @consent_version, @public_fields::text[], @client_kind, @created_at);
