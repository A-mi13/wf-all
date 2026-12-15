-- 0032_teams.sql
-- teams, часть 1 (спека docs/superpowers/specs/2026-12-09-teams-design.md §5.1–§5.3, §10.3, §11.2; план teams-1,
-- Task 1, R2, R7, R9, R12, R13, R22). Заготовка 0004 приводится к модели модуля одной транзакцией:
--   * предохранитель первым оператором: строки 0004 не выразить в новой схеме без выдуманных значений (версия,
--     поля статусов, источник обращения), а ADD COLUMN … NOT NULL без умолчания возможен только на пустой таблице —
--     понятный отказ вместо 23502/23514;
--   * id и время — из Go (умолчаний gen_random_uuid() и now() нет), поэтому и триггеров set_updated_at нет: они
--     перезаписали бы время из clock.Clock; срок обращения задаёт код;
--   * FK на users из 0004 (CASCADE / SET NULL) → RESTRICT: учётка остаётся «надгробием» (Р39), каскад стёр бы историю
--     составов и решений; FK между таблицами модуля — тоже RESTRICT (команда не удаляется — архив);
--   * CHECK пар «статус — поля»: на каждое поле — своё равенство со статусом (выражение «статус = (a AND b)» при NULL
--     в одном из полей даёт NULL, и CHECK его пропустил бы); лимиты — по формату поимённо (функцию-таблицу в CHECK
--     нельзя); пустой текст — только NULL;
--   * ключ названия — по NFKC-копии (как 0031), уникальность и место капитана — среди неархивных;
--   * team_invite_links, team_captain_consents (§5.2); представления teams_read_teams, teams_read_members (§10.3);
--     флаг teams (R7). captaincy_transfers и team_captaincy_claims — 0033 (план 2); права — ветка teams в
--     grants.sql (R22).
-- Типы membership_status и application_status не трогаются: pending в team_members исключает CHECK, application_status
-- нужен identity (captain_applications) и captaincy_transfers.

-- +goose Up

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM teams) OR EXISTS (SELECT 1 FROM team_members) OR EXISTS (SELECT 1 FROM team_join_requests)
     OR EXISTS (SELECT 1 FROM team_slug_history) THEN
    RAISE EXCEPTION '0032: в таблицах teams есть строки — приведение заготовки рассчитано на пустые (план teams-1, R2)';
  END IF;
END $$;
-- +goose StatementEnd

DROP TRIGGER teams_updated_at ON teams;
DROP TRIGGER team_members_updated_at ON team_members;
-- предикаты ссылаются на deleted_at и прежний тип статуса обращения
DROP INDEX teams_city_name_key;
DROP INDEX teams_one_per_captain_per_city;
DROP INDEX teams_city_idx;
DROP INDEX team_members_active_key;
DROP INDEX team_join_requests_open_key;
DROP INDEX team_join_requests_queue_idx;

-- ---------------------------------------------------------------------------
-- teams
-- ---------------------------------------------------------------------------

-- NOT NULL без умолчания — таблица пуста (предохранитель)
ALTER TABLE teams
    DROP CONSTRAINT teams_roster_limit,
    DROP CONSTRAINT teams_min_age_floor,
    -- испытательный срок — свойство допуска капитана (identity), роспуск — статус archived
    DROP COLUMN is_probationary,
    DROP COLUMN deleted_at,
    ALTER COLUMN id DROP DEFAULT,
    ALTER COLUMN created_at DROP DEFAULT,
    ALTER COLUMN updated_at DROP DEFAULT,
    ALTER COLUMN status DROP DEFAULT,
    -- {основной, второй} из закрытого списка TeamColor (R12); NULL — не заданы
    ALTER COLUMN colors TYPE text[] USING NULL,
    ADD COLUMN version bigint NOT NULL,
    ADD COLUMN pause_reason text,
    -- с какого времени капитан «пропал» (captain_away, план 2)
    ADD COLUMN away_since timestamptz,
    ADD COLUMN archived_at timestamptz,
    ADD COLUMN archive_reason text,
    -- последняя правка возрастных порогов: не чаще раза в сутки (Р46)
    ADD COLUMN thresholds_changed_at timestamptz,
    DROP CONSTRAINT teams_vice_captain_id_fkey,
    ADD CONSTRAINT teams_vice_captain_id_fkey FOREIGN KEY (vice_captain_id) REFERENCES users (id) ON DELETE RESTRICT,
    ADD CONSTRAINT teams_name_len CHECK (char_length(name) BETWEEN 2 AND 40),
    ADD CONSTRAINT teams_description_len CHECK (description IS NULL OR char_length(description) BETWEEN 1 AND 300),
    -- спека §3.3, docs/01 (Р11); новое значение match_format — строка здесь, иначе любой лимит нового формата отвергнут
    ADD CONSTRAINT teams_roster_by_format CHECK (
        (primary_format = '5x5' AND roster_limit BETWEEN 5 AND 12)
        OR (primary_format = '6x6' AND roster_limit BETWEEN 6 AND 14)
        OR (primary_format = '7x7' AND roster_limit BETWEEN 7 AND 16)
        OR (primary_format = '8x8' AND roster_limit BETWEEN 8 AND 18)
        OR (primary_format = '9x9' AND roster_limit BETWEEN 9 AND 20)
        OR (primary_format = '11x11' AND roster_limit BETWEEN 11 AND 25)
    ),
    -- порог страны (min_signup_age) проверяет код: в CHECK нельзя читать countries
    -- оба порога 1–99 (domain.MaxAge); min_age <= max_age — teams_age_order из 0004
    ADD CONSTRAINT teams_min_age_floor CHECK (min_age IS NULL OR min_age BETWEEN 1 AND 99),
    ADD CONSTRAINT teams_max_age CHECK (max_age IS NULL OR max_age BETWEEN 1 AND 99),
    -- одномерный массив с 1-й позиции, ровно два разных значения из списка; NULL-элемент даёт NULL — coalesce в false
    ADD CONSTRAINT teams_colors CHECK (colors IS NULL OR coalesce(
        array_ndims(colors) = 1 AND array_lower(colors, 1) = 1 AND cardinality(colors) = 2
        AND colors[1] <> colors[2]
        AND colors <@ ARRAY['white', 'black', 'red', 'blue', 'navy', 'sky', 'green', 'yellow', 'orange', 'purple',
                            'maroon', 'grey']::text[], false)),
    ADD CONSTRAINT teams_slug_format CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(slug) <= 100),
    ADD CONSTRAINT teams_version CHECK (version >= 1),
    ADD CONSTRAINT teams_status_paused CHECK ((status = 'paused') = (pause_reason IS NOT NULL)),
    ADD CONSTRAINT teams_pause_reason CHECK (
        pause_reason IN ('captain_banned', 'captain_deleted', 'captain_permit_revoked', 'captain_away')),
    ADD CONSTRAINT teams_away CHECK (pause_reason IS DISTINCT FROM 'captain_away' OR away_since IS NOT NULL),
    ADD CONSTRAINT teams_status_archived CHECK (
        (status = 'archived') = (archived_at IS NOT NULL) AND (status = 'archived') = (archive_reason IS NOT NULL)),
    ADD CONSTRAINT teams_archive_reason CHECK (archive_reason IN ('disbanded', 'moderator', 'abandoned'));

-- название хранится в NFC «как ввели», ключ — по NFKC-копии: «Ｂｙｋｉ» и «Byki» — одно имя (как pitches в 0031)
ALTER TABLE teams ALTER COLUMN name_normalized SET EXPRESSION AS (normalize_text(normalize(name, NFKC)));

-- Название уникально внутри города среди неархивных: имя распущенной команды свободно (slug — нет, Р57).
CREATE UNIQUE INDEX teams_city_name_key ON teams (city_id, name_normalized) WHERE status <> 'archived';
-- Один капитан — одна неархивная команда в городе; приостановленная тоже держит место (Р53).
CREATE UNIQUE INDEX teams_one_per_captain_per_city ON teams (captain_id, city_id) WHERE status <> 'archived';
-- список команд города по названию (курсор name_normalized, id)
CREATE INDEX teams_city_list_idx ON teams (city_id, name_normalized, id) WHERE status IN ('active', 'paused');

-- ---------------------------------------------------------------------------
-- team_slug_history: все slug команды, включая текущий (Р57)
-- ---------------------------------------------------------------------------

-- Отложенный FK: сценарий создания сперва занимает slug строкой истории (ON CONFLICT DO NOTHING RETURNING), затем
-- вставляет teams с ним — история держит все slug, teams_slug_key тогда не конфликтует никогда.
ALTER TABLE team_slug_history
    ALTER COLUMN created_at DROP DEFAULT,
    DROP CONSTRAINT team_slug_history_team_id_fkey,
    ADD CONSTRAINT team_slug_history_team_id_fkey FOREIGN KEY (team_id) REFERENCES teams (id)
        ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED,
    ADD CONSTRAINT team_slug_history_slug_format CHECK (slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND char_length(slug) <= 100);

-- ---------------------------------------------------------------------------
-- team_members
-- ---------------------------------------------------------------------------

ALTER TABLE team_members
    ALTER COLUMN id DROP DEFAULT,
    ALTER COLUMN status DROP DEFAULT,
    ALTER COLUMN created_at DROP DEFAULT,
    ALTER COLUMN updated_at DROP DEFAULT,
    -- причина ухода — код (TeamLeaveReason), текст капитана не храним
    DROP COLUMN remove_reason,
    ADD COLUMN leave_reason text,
    ALTER COLUMN joined_at SET NOT NULL,
    DROP CONSTRAINT team_members_team_id_fkey,
    DROP CONSTRAINT team_members_user_id_fkey,
    DROP CONSTRAINT team_members_removed_by_fkey,
    ADD CONSTRAINT team_members_team_id_fkey FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE RESTRICT,
    ADD CONSTRAINT team_members_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE RESTRICT,
    ADD CONSTRAINT team_members_removed_by_fkey FOREIGN KEY (removed_by) REFERENCES users (id) ON DELETE RESTRICT,
    -- pending не используется (заявка — team_join_requests); тип membership_status не трогаем (§5.1)
    ADD CONSTRAINT team_members_status CHECK (status IN ('active', 'left', 'removed')),
    ADD CONSTRAINT team_members_left CHECK (
        (status = 'active') = (left_at IS NULL) AND (status = 'active') = (leave_reason IS NULL)),
    ADD CONSTRAINT team_members_removed CHECK (
        (status = 'removed') = (removed_by IS NOT NULL)
        AND (status = 'removed') = (leave_reason IS NOT DISTINCT FROM 'removed')),
    -- TeamLeaveReason (R13); team_abandoned — план 2, в enum контракта уже есть
    ADD CONSTRAINT team_members_leave_reason CHECK (
        leave_reason IN ('self', 'removed', 'team_disbanded', 'team_archived', 'account_deleted', 'team_abandoned')),
    ADD CONSTRAINT team_members_shirt CHECK (shirt_number IS NULL OR shirt_number BETWEEN 1 AND 99);

-- Игрок входит в команду один раз одновременно; история прошлых членств сохраняется.
CREATE UNIQUE INDEX team_members_active_key ON team_members (team_id, user_id) WHERE status = 'active';
-- активные членства игрока (удаление аккаунта, смена города, карточка) — team_members_user_idx (user_id, status) из 0004

-- ---------------------------------------------------------------------------
-- team_join_requests: заявки (kind request) и приглашения (kind invite)
-- ---------------------------------------------------------------------------

CREATE TYPE team_request_status AS ENUM ('pending', 'accepted', 'declined', 'withdrawn', 'cancelled', 'expired');

ALTER TABLE team_join_requests ALTER COLUMN status DROP DEFAULT;
ALTER TABLE team_join_requests ALTER COLUMN status TYPE team_request_status USING status::text::team_request_status;

ALTER TABLE team_join_requests
    ALTER COLUMN id DROP DEFAULT,
    ALTER COLUMN created_at DROP DEFAULT,
    ALTER COLUMN expires_at DROP DEFAULT,
    -- путь заявки: request — с карточки команды, link — по ссылке в режиме request; у приглашения NULL
    ADD COLUMN source text,
    ADD COLUMN invited_by uuid REFERENCES users (id) ON DELETE RESTRICT,
    ADD COLUMN decline_reason text,
    ADD COLUMN close_reason text,
    DROP CONSTRAINT team_join_requests_team_id_fkey,
    DROP CONSTRAINT team_join_requests_user_id_fkey,
    DROP CONSTRAINT team_join_requests_decided_by_fkey,
    ADD CONSTRAINT team_join_requests_team_id_fkey FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE RESTRICT,
    ADD CONSTRAINT team_join_requests_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE RESTRICT,
    ADD CONSTRAINT team_join_requests_decided_by_fkey FOREIGN KEY (decided_by) REFERENCES users (id) ON DELETE RESTRICT,
    ADD CONSTRAINT team_join_requests_source CHECK (
        (kind = 'request' AND source IS NOT NULL AND source IN ('request', 'link'))
        OR (kind = 'invite' AND source IS NULL)),
    ADD CONSTRAINT team_join_requests_invited_by CHECK ((kind = 'invite') = (invited_by IS NOT NULL)),
    ADD CONSTRAINT team_join_requests_message CHECK (
        message IS NULL OR (kind = 'request' AND char_length(message) BETWEEN 1 AND 200)),
    ADD CONSTRAINT team_join_requests_decided CHECK ((status = 'pending') = (decided_at IS NULL)),
    -- TeamDeclineReason (R13): только у отклонённой заявки
    ADD CONSTRAINT team_join_requests_decline_reason CHECK (
        decline_reason IS NULL
        OR (status = 'declined' AND kind = 'request' AND decline_reason IN ('roster_full', 'not_a_fit', 'other'))),
    ADD CONSTRAINT team_join_requests_close_reason CHECK (
        close_reason IS NULL
        OR (status = 'cancelled' AND close_reason IN ('team_disbanded', 'team_archived', 'account_deleted')));

-- Одно открытое обращение пары — заявка и приглашение вместе: встречных открытых не бывает (Р55).
CREATE UNIQUE INDEX team_join_requests_open_key ON team_join_requests (team_id, user_id) WHERE status = 'pending';
CREATE INDEX team_join_requests_queue_idx ON team_join_requests (team_id, created_at) WHERE status = 'pending';
-- открытые обращения игрока («Мои заявки и приглашения», удаление аккаунта)
CREATE INDEX team_join_requests_user_open_idx ON team_join_requests (user_id) WHERE status = 'pending';
-- закрытые обращения не удаляются (надгробия), читаются без скана: страницы обращений команды с любым статусом
-- (TeamRequestPage, обратным проходом — created_at DESC, id DESC)
CREATE INDEX team_join_requests_team_idx ON team_join_requests (team_id, kind, created_at, id);
-- и игрока: MyRequestPage, ClearAccountMessages, LastDeclinedAt под замком команды (обращений пары вида kind у игрока
-- единицы — фильтр team_id и status по ним дёшев)
CREATE INDEX team_join_requests_user_idx ON team_join_requests (user_id, kind, created_at, id);

-- ---------------------------------------------------------------------------
-- Новые таблицы (§5.2)
-- ---------------------------------------------------------------------------

-- Ссылка-приглашение: одна на команду, перевыпуск перезаписывает строку. Открытого кода в базе нет: поиск — по
-- sha256 кода, сам код — шифротекст кольца keys (aad — id команды, П8, R18).
CREATE TABLE team_invite_links (
    team_id    uuid        PRIMARY KEY REFERENCES teams (id) ON DELETE RESTRICT,
    code_hash  bytea       NOT NULL UNIQUE,
    code_enc   bytea       NOT NULL,
    key_id     text        NOT NULL,
    mode       text        NOT NULL,
    created_by uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    CONSTRAINT team_invite_links_code_hash_len CHECK (octet_length(code_hash) = 32),
    CONSTRAINT team_invite_links_mode CHECK (mode IN ('request', 'direct'))
);

-- Журнал выбора капитана «показывать меня посторонним»: только вставка; текущее — последняя строка пары «команда —
-- капитан». transfer, claim, city_change — для плана 2.
CREATE TABLE team_captain_consents (
    id           uuid        PRIMARY KEY,
    team_id      uuid        NOT NULL REFERENCES teams (id) ON DELETE RESTRICT,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    visible      boolean     NOT NULL,
    text_version text        NOT NULL,
    source       text        NOT NULL,
    locale       text        NOT NULL,
    created_at   timestamptz NOT NULL,
    CONSTRAINT team_captain_consents_text_version CHECK (char_length(text_version) BETWEEN 1 AND 64),
    CONSTRAINT team_captain_consents_source CHECK (source IN ('create', 'settings', 'transfer', 'claim', 'city_change')),
    CONSTRAINT team_captain_consents_locale CHECK (locale ~ '^[a-z]{2}$')
);

CREATE INDEX team_captain_consents_pair_idx ON team_captain_consents (team_id, user_id, created_at DESC, id DESC);

-- ---------------------------------------------------------------------------
-- Представления (§10.3): колонки — контракт модуля для matches и stats
-- ---------------------------------------------------------------------------

-- active_count — активные не скрытые: человек в периоде удаления места в составе не держит (R9)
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

-- активные и история: команда, игрок, статус, даты
CREATE VIEW teams_read_members AS
SELECT team_id, user_id, status, joined_at, left_at, leave_reason
  FROM team_members;

-- Флаг по городам (R7): модуль готов — включён везде; выключение — снять «везде» и оставить нужные города.
INSERT INTO feature_flags (key, description, enabled_globally, enabled_city_ids, version) VALUES
    ('teams', 'Команды: создание и вступление в городе', true, '{}', 1)
ON CONFLICT (key) DO NOTHING;

-- +goose Down

-- Возвращает схему 0031 с точностью до порядка колонок (удалённые колонки 0004 — в конец таблиц). Тот же
-- предохранитель: откат рассчитан только на пустые таблицы (строки 0032 не выразить в 0004 без потерь).
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM teams) OR EXISTS (SELECT 1 FROM team_members) OR EXISTS (SELECT 1 FROM team_join_requests)
     OR EXISTS (SELECT 1 FROM team_slug_history) THEN
    RAISE EXCEPTION '0032 down: в таблицах teams есть строки — откат рассчитан на пустые (план teams-1, R2)';
  END IF;
END $$;
-- +goose StatementEnd

DELETE FROM feature_flags WHERE key = 'teams';

DROP VIEW teams_read_members;
DROP VIEW teams_read_teams;
DROP TABLE team_captain_consents;
DROP TABLE team_invite_links;

-- team_join_requests
DROP INDEX team_join_requests_user_idx;
DROP INDEX team_join_requests_team_idx;
DROP INDEX team_join_requests_user_open_idx;
DROP INDEX team_join_requests_queue_idx;
DROP INDEX team_join_requests_open_key;

ALTER TABLE team_join_requests
    DROP CONSTRAINT team_join_requests_source,
    DROP CONSTRAINT team_join_requests_invited_by,
    DROP CONSTRAINT team_join_requests_message,
    DROP CONSTRAINT team_join_requests_decided,
    DROP CONSTRAINT team_join_requests_decline_reason,
    DROP CONSTRAINT team_join_requests_close_reason,
    DROP COLUMN source,
    DROP COLUMN invited_by,
    DROP COLUMN decline_reason,
    DROP COLUMN close_reason,
    ALTER COLUMN id SET DEFAULT gen_random_uuid(),
    ALTER COLUMN created_at SET DEFAULT now(),
    ALTER COLUMN expires_at SET DEFAULT now() + interval '30 days',
    DROP CONSTRAINT team_join_requests_team_id_fkey,
    DROP CONSTRAINT team_join_requests_user_id_fkey,
    DROP CONSTRAINT team_join_requests_decided_by_fkey,
    ADD CONSTRAINT team_join_requests_team_id_fkey FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
    ADD CONSTRAINT team_join_requests_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    ADD CONSTRAINT team_join_requests_decided_by_fkey FOREIGN KEY (decided_by) REFERENCES users (id) ON DELETE SET NULL;

ALTER TABLE team_join_requests ALTER COLUMN status TYPE application_status USING status::text::application_status;
ALTER TABLE team_join_requests ALTER COLUMN status SET DEFAULT 'pending';
DROP TYPE team_request_status;

CREATE UNIQUE INDEX team_join_requests_open_key ON team_join_requests (team_id, user_id) WHERE status = 'pending';
CREATE INDEX team_join_requests_queue_idx ON team_join_requests (team_id, created_at) WHERE status = 'pending';

-- team_members
DROP INDEX team_members_active_key;

ALTER TABLE team_members
    DROP CONSTRAINT team_members_status,
    DROP CONSTRAINT team_members_left,
    DROP CONSTRAINT team_members_removed,
    DROP CONSTRAINT team_members_leave_reason,
    DROP CONSTRAINT team_members_shirt,
    DROP COLUMN leave_reason,
    ADD COLUMN remove_reason text,
    ALTER COLUMN joined_at DROP NOT NULL,
    ALTER COLUMN id SET DEFAULT gen_random_uuid(),
    ALTER COLUMN status SET DEFAULT 'pending',
    ALTER COLUMN created_at SET DEFAULT now(),
    ALTER COLUMN updated_at SET DEFAULT now(),
    DROP CONSTRAINT team_members_team_id_fkey,
    DROP CONSTRAINT team_members_user_id_fkey,
    DROP CONSTRAINT team_members_removed_by_fkey,
    ADD CONSTRAINT team_members_team_id_fkey FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
    ADD CONSTRAINT team_members_user_id_fkey FOREIGN KEY (user_id) REFERENCES users (id) ON DELETE CASCADE,
    ADD CONSTRAINT team_members_removed_by_fkey FOREIGN KEY (removed_by) REFERENCES users (id) ON DELETE SET NULL;

CREATE UNIQUE INDEX team_members_active_key
    ON team_members (team_id, user_id) WHERE status IN ('pending', 'active');

CREATE TRIGGER team_members_updated_at
    BEFORE UPDATE ON team_members
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- team_slug_history
ALTER TABLE team_slug_history
    DROP CONSTRAINT team_slug_history_slug_format,
    DROP CONSTRAINT team_slug_history_team_id_fkey,
    ADD CONSTRAINT team_slug_history_team_id_fkey FOREIGN KEY (team_id) REFERENCES teams (id) ON DELETE CASCADE,
    ALTER COLUMN created_at SET DEFAULT now();

-- teams
DROP INDEX teams_city_list_idx;
DROP INDEX teams_one_per_captain_per_city;
DROP INDEX teams_city_name_key;

ALTER TABLE teams
    DROP CONSTRAINT teams_name_len,
    DROP CONSTRAINT teams_description_len,
    DROP CONSTRAINT teams_roster_by_format,
    DROP CONSTRAINT teams_min_age_floor,
    DROP CONSTRAINT teams_max_age,
    DROP CONSTRAINT teams_colors,
    DROP CONSTRAINT teams_slug_format,
    DROP CONSTRAINT teams_version,
    DROP CONSTRAINT teams_status_paused,
    DROP CONSTRAINT teams_pause_reason,
    DROP CONSTRAINT teams_away,
    DROP CONSTRAINT teams_status_archived,
    DROP CONSTRAINT teams_archive_reason,
    DROP COLUMN version,
    DROP COLUMN pause_reason,
    DROP COLUMN away_since,
    DROP COLUMN archived_at,
    DROP COLUMN archive_reason,
    DROP COLUMN thresholds_changed_at,
    ALTER COLUMN colors TYPE jsonb USING NULL,
    ADD COLUMN is_probationary boolean NOT NULL DEFAULT true,
    ADD COLUMN deleted_at timestamptz,
    ALTER COLUMN id SET DEFAULT gen_random_uuid(),
    ALTER COLUMN created_at SET DEFAULT now(),
    ALTER COLUMN updated_at SET DEFAULT now(),
    ALTER COLUMN status SET DEFAULT 'active',
    DROP CONSTRAINT teams_vice_captain_id_fkey,
    ADD CONSTRAINT teams_vice_captain_id_fkey FOREIGN KEY (vice_captain_id) REFERENCES users (id) ON DELETE SET NULL,
    ADD CONSTRAINT teams_roster_limit CHECK (roster_limit BETWEEN 5 AND 40),
    ADD CONSTRAINT teams_min_age_floor CHECK (min_age IS NULL OR min_age >= 14);

ALTER TABLE teams ALTER COLUMN name_normalized SET EXPRESSION AS (normalize_text(name));

CREATE UNIQUE INDEX teams_city_name_key
    ON teams (city_id, name_normalized) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX teams_one_per_captain_per_city
    ON teams (captain_id, city_id) WHERE deleted_at IS NULL AND status <> 'archived';
CREATE INDEX teams_city_idx ON teams (city_id) WHERE deleted_at IS NULL;

CREATE TRIGGER teams_updated_at
    BEFORE UPDATE ON teams
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();
