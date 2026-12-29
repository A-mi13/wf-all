-- 0036_teams_read_matches.sql
-- teams для матчей (спека docs/superpowers/specs/2026-12-28-matches-design.md §2; план matches-1, Task 2): имя, slug и
-- цвета команды в teams_read_teams — карточка и лента матча показывают команду. Прежние столбцы 0032 — на прежних
-- местах, новые — в конец: CREATE OR REPLACE иначе не умеет, зато права ролей на представление остаются.

-- +goose Up

CREATE OR REPLACE VIEW teams_read_teams AS
SELECT t.id AS team_id,
       t.city_id,
       t.status,
       t.pause_reason,
       t.captain_id,
       t.vice_captain_id,
       t.primary_format,
       t.roster_limit,
       t.min_age,
       t.max_age,
       (SELECT count(*)
          FROM team_members m
          JOIN identity_read_users u ON u.id = m.user_id
         WHERE m.team_id = t.id AND m.status = 'active' AND NOT u.hidden) AS active_count,
       t.archived_at,
       t.display_name,
       t.slug,
       t.colors
  FROM teams t;

-- +goose Down

-- убрать столбцы можно только пересозданием; права на представление возвращает grants.sql (его применяет migrate down)
DROP VIEW teams_read_teams;

CREATE VIEW teams_read_teams AS
SELECT t.id AS team_id,
       t.city_id,
       t.status,
       t.pause_reason,
       t.captain_id,
       t.vice_captain_id,
       t.primary_format,
       t.roster_limit,
       t.min_age,
       t.max_age,
       (SELECT count(*)
          FROM team_members m
          JOIN identity_read_users u ON u.id = m.user_id
         WHERE m.team_id = t.id AND m.status = 'active' AND NOT u.hidden) AS active_count,
       t.archived_at
  FROM teams t;
