-- 0035_identity_age_on.sql
-- identity для матчей (спека docs/superpowers/specs/2026-12-28-matches-design.md §2; план matches-1, Task 2, R19).
-- Возраст игрока на дату: identity_read_users отдаёт его только «на сегодня», а порог матча сверяется с датой матча в
-- его поясе. Права вызывающего: api и worker и так читают users. EXECUTE у PUBLIC отзывает и выдаёт двум ролям
-- grants.sql. Удалённый и неизвестный — NULL, и это «не подходит».

-- +goose Up

-- +goose StatementBegin
CREATE FUNCTION identity_age_on(user_id uuid, on_date date)
RETURNS smallint
LANGUAGE sql STABLE AS $$
  SELECT age_years(u.birth_date, identity_age_on.on_date)::smallint
    FROM users u
   WHERE u.id = identity_age_on.user_id AND u.status <> 'deleted'
$$;
-- +goose StatementEnd

-- +goose Down

DROP FUNCTION identity_age_on(uuid, date);
