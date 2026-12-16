-- 0033_identity_handover.sql
-- identity для капитанства команд (спека docs/superpowers/specs/2026-12-09-teams-design.md §10.5; план teams-2, Task 1,
-- R1, R22, R23). Владелец — identity; таблицы teams — 0034.
--   * captain_applications: пометка «принимает команду» — team_handover (id передачи) и team_handover_team_id (команда),
--     без FK между модулями (проверка в teams), только вместе; handover_created — заявку создала сама передача
--     (отзыв передачи отзывает и её). Заявка с пометкой полей формы не имеет: они и так допускают NULL (0025);
--   * очередь модератора — заявки с пометкой первыми (R22): (team_handover IS NULL) после города;
--   * users.last_seen_on — день последней активности (вход и обновление токена, не чаще раза в сутки): переживает
--     выход и чистку сессий; существующие заполняются наибольшим из входа и отметок сессий;
--   * identity_read_last_active — день активности без NULL и без удалённых (R1); identity_read_captain_applications —
--     id, игрок, город, статус заявки для сверки передач teams (R23), без формы и телефона.
-- Сутки — по UTC (AT TIME ZONE 'UTC'): ::date от timestamptz зависит от таймзоны сеанса.

-- +goose Up

ALTER TABLE captain_applications
    ADD COLUMN team_handover uuid,
    ADD COLUMN team_handover_team_id uuid,
    ADD COLUMN handover_created boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT captain_applications_handover_pair CHECK ((team_handover IS NULL) = (team_handover_team_id IS NULL));

DROP INDEX captain_applications_queue_idx;
CREATE INDEX captain_applications_queue_idx
    ON captain_applications (city_id, (team_handover IS NULL), created_at, id) WHERE status = 'pending';

ALTER TABLE users ADD COLUMN last_seen_on date;

-- стенд: учётки есть, сессии ещё не вычищены; greatest пропускает NULL — без входа и сессий остаётся NULL
UPDATE users u
   SET last_seen_on = (greatest(u.last_login_at, (SELECT max(s.last_seen_at) FROM sessions s WHERE s.user_id = u.id))
                       AT TIME ZONE 'UTC')::date
 WHERE u.last_login_at IS NOT NULL OR EXISTS (SELECT 1 FROM sessions s WHERE s.user_id = u.id);

CREATE VIEW identity_read_last_active AS
SELECT id AS user_id,
       coalesce(last_seen_on, (last_login_at AT TIME ZONE 'UTC')::date, (created_at AT TIME ZONE 'UTC')::date)
           AS last_active_on
  FROM users
 WHERE status <> 'deleted';

CREATE VIEW identity_read_captain_applications AS
SELECT id, user_id, city_id, status
  FROM captain_applications;

-- +goose Down

-- без предохранителя: колонки новые, пометки и дни активности теряются — откат только до выпуска
DROP VIEW identity_read_captain_applications;
DROP VIEW identity_read_last_active;

ALTER TABLE users DROP COLUMN last_seen_on;

DROP INDEX captain_applications_queue_idx;
CREATE INDEX captain_applications_queue_idx
    ON captain_applications (city_id, created_at) WHERE status = 'pending';

ALTER TABLE captain_applications
    DROP CONSTRAINT captain_applications_handover_pair,
    DROP COLUMN handover_created,
    DROP COLUMN team_handover_team_id,
    DROP COLUMN team_handover;
