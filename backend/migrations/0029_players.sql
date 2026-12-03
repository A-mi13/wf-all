-- 0029_players.sql
-- players: профиль игрока (спека docs/superpowers/specs/2026-12-01-players-design.md §5; план players, Task 2). Одна
-- транзакция «создать → скопировать → удалить» (спека бэкенда §11):
--   * тип play_time, таблицы player_profiles и player_public_consents (§5.2); id и время — из Go, умолчаний now() нет;
--   * копия игровых полей из users у живых аккаунтов, у которых хоть одно поле не по умолчанию 0003; ANY и amateur —
--     умолчание, а не выбор (ручки, выставлявшей их, не было) — NULL; значение, не проходящее новый CHECK, валит
--     миграцию целиком (23514 с именем ограничения, версия остаётся 28 — исправить данные и повторить);
--   * игровые колонки и CHECK users_foot, users_shirt удаляются из users;
--   * identity_read_users получает в конце adult и age_years (§10.4: возраст в поясе города, порог — страны города);
--     CREATE OR REPLACE сохраняет права ролей;
--   * players_read_profiles — единственное место правила is_public (§3.4, §5.4);
--   * флаг players_public_profiles — аварийный выключатель публичности, только «везде», включён (§11.1).

-- +goose Up

-- порядок значений — сетка «будни/выходные × утро/день/вечер»: в этом порядке хранится preferred_times (сервис
-- нормализует при записи; домен сравнивает массивы с учётом порядка)
CREATE TYPE play_time AS ENUM (
    'weekday_morning', 'weekday_day', 'weekday_evening',
    'weekend_morning', 'weekend_day', 'weekend_evening'
);

CREATE TABLE player_profiles (
    -- строка users не удаляется никогда (анонимизация) — RESTRICT
    user_id                 uuid        PRIMARY KEY REFERENCES users (id) ON DELETE RESTRICT,
    primary_position        player_position,
    secondary_position      player_position,
    claimed_skill           skill_level,
    -- пишет results (intx, спека §10.3)
    confirmed_skill         skill_level,
    confirmed_skill_matches int         NOT NULL DEFAULT 0,
    display_name            text,
    show_age                boolean     NOT NULL DEFAULT false,
    preferred_foot          text,
    height_cm               smallint,
    shirt_number            smallint,
    favourite_club          text,
    motto                   text,
    -- «не указано» — пустой массив, не NULL (§3.1)
    preferred_times         play_time[] NOT NULL DEFAULT '{}',
    -- предмет косметики economy; до economy — NULL (стандартный аватар, §3.5)
    avatar_item_id          uuid,
    -- момент последнего включения режима «всем»; NULL — скрыт
    public_since            timestamptz,
    public_fields           text[]      NOT NULL DEFAULT '{}',
    public_consent_version  text,
    version                 bigint      NOT NULL DEFAULT 1,
    created_at              timestamptz NOT NULL,
    updated_at              timestamptz NOT NULL,

    CONSTRAINT player_profiles_secondary_differs CHECK (secondary_position <> primary_position),
    CONSTRAINT player_profiles_secondary_not_any CHECK (secondary_position <> 'ANY'),
    CONSTRAINT player_profiles_height CHECK (height_cm BETWEEN 120 AND 230),
    CONSTRAINT player_profiles_shirt CHECK (shirt_number BETWEEN 1 AND 99),
    CONSTRAINT player_profiles_display_name CHECK (char_length(display_name) BETWEEN 1 AND 40),
    CONSTRAINT player_profiles_favourite_club CHECK (char_length(favourite_club) BETWEEN 1 AND 40),
    CONSTRAINT player_profiles_motto CHECK (char_length(motto) BETWEEN 1 AND 80),
    CONSTRAINT player_profiles_foot CHECK (preferred_foot IN ('left', 'right', 'both')),
    -- без повторов и без NULL; по значению на каждый элемент play_time (подзапрос в CHECK нельзя) — новое значение
    -- типа требует строки здесь
    CONSTRAINT player_profiles_times_distinct CHECK (
        array_position(preferred_times, NULL) IS NULL
        AND cardinality(array_positions(preferred_times, 'weekday_morning')) <= 1
        AND cardinality(array_positions(preferred_times, 'weekday_day')) <= 1
        AND cardinality(array_positions(preferred_times, 'weekday_evening')) <= 1
        AND cardinality(array_positions(preferred_times, 'weekend_morning')) <= 1
        AND cardinality(array_positions(preferred_times, 'weekend_day')) <= 1
        AND cardinality(array_positions(preferred_times, 'weekend_evening')) <= 1),
    -- подмножество необязательных полей публичной карточки (§3.4); NULL-элемент не входит ни во что
    CONSTRAINT player_profiles_public_fields CHECK (public_fields <@ ARRAY['display_name', 'preferred_foot', 'height_cm',
        'shirt_number', 'favourite_club', 'motto', 'preferred_times', 'age']::text[]),
    CONSTRAINT player_profiles_consent_pair CHECK ((public_consent_version IS NULL) = (public_since IS NULL)),
    CONSTRAINT player_profiles_consent_version CHECK (char_length(public_consent_version) BETWEEN 1 AND 32),
    -- публичный профиль всегда заполнен (ревью Task 1: иначе это держал бы только код сценариев)
    CONSTRAINT player_profiles_public_complete CHECK (public_since IS NULL OR primary_position IS NOT NULL),
    CONSTRAINT player_profiles_confirmed_matches CHECK (confirmed_skill_matches >= 0),
    CONSTRAINT player_profiles_version_check CHECK (version > 0)
);

-- лента и составы по позиции; публичные — для топов stats (§5.2)
CREATE INDEX player_profiles_primary_position_idx ON player_profiles (primary_position);
CREATE INDEX player_profiles_public_idx ON player_profiles (user_id) WHERE public_since IS NOT NULL;

-- журнал согласий на распространение (ст. 10.1 152-ФЗ): только добавление; удаляется целиком с аккаунтом (§3.8). Без
-- IP и UA (минимум ПД, как consents identity)
CREATE TABLE player_public_consents (
    id              uuid        PRIMARY KEY,
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    action          text        NOT NULL,
    consent_version text,
    -- набор полей после действия
    public_fields   text[]      NOT NULL,
    client_kind     client_kind NOT NULL,
    created_at      timestamptz NOT NULL,

    CONSTRAINT player_public_consents_action CHECK (action IN ('granted', 'fields_changed', 'revoked')),
    CONSTRAINT player_public_consents_version CHECK ((consent_version IS NOT NULL) = (action <> 'revoked')),
    CONSTRAINT player_public_consents_version_length CHECK (char_length(consent_version) BETWEEN 1 AND 32),
    CONSTRAINT player_public_consents_fields CHECK (public_fields <@ ARRAY['display_name', 'preferred_foot', 'height_cm',
        'shirt_number', 'favourite_club', 'motto', 'preferred_times', 'age']::text[])
);

CREATE INDEX player_public_consents_user_idx ON player_public_consents (user_id, created_at);

-- перенос: удалённые не копируются (их ПД затёрты или будут затёрты анонимизацией); строка — только у игрока, у
-- которого хоть одно поле отличается от умолчаний 0003
INSERT INTO player_profiles (user_id, primary_position, secondary_position, claimed_skill, confirmed_skill,
                             display_name, preferred_foot, height_cm, shirt_number, favourite_club, motto, avatar_item_id,
                             created_at, updated_at)
SELECT id, nullif(primary_position, 'ANY'), secondary_position, nullif(claimed_skill, 'amateur'), confirmed_skill,
       display_name, preferred_foot, height_cm, shirt_number, favourite_club, motto, avatar_item_id, now(), now()
  FROM users
 WHERE status <> 'deleted'
   AND (primary_position <> 'ANY' OR secondary_position IS NOT NULL OR claimed_skill <> 'amateur'
        OR confirmed_skill IS NOT NULL OR display_name IS NOT NULL OR preferred_foot IS NOT NULL
        OR height_cm IS NOT NULL OR shirt_number IS NOT NULL OR favourite_club IS NOT NULL OR motto IS NOT NULL
        OR avatar_item_id IS NOT NULL);

ALTER TABLE users
    DROP CONSTRAINT users_foot,
    DROP CONSTRAINT users_shirt,
    DROP COLUMN display_name,
    DROP COLUMN primary_position,
    DROP COLUMN secondary_position,
    DROP COLUMN claimed_skill,
    DROP COLUMN confirmed_skill,
    DROP COLUMN preferred_foot,
    DROP COLUMN height_cm,
    DROP COLUMN shirt_number,
    DROP COLUMN favourite_club,
    DROP COLUMN motto,
    DROP COLUMN avatar_item_id;

-- прежние колонки 0025 без изменений, новые — в конце (CREATE OR REPLACE не умеет вставлять в середину; права ролей
-- сохраняются). Возраст — на дату в поясе города (как evaluateCaptaincy), порог — страны города (geo_read_city_settings,
-- не countries: спека бэкенда §4.2); без города или без даты рождения — NULL, adult = false; у удалённого — тоже (дата
-- рождения до анонимизации ещё в строке). now() — время транзакции базы: clock.Clock представление не видит
CREATE OR REPLACE VIEW identity_read_users AS
SELECT u.id,
       CASE WHEN u.status = 'deleted' THEN 'deleted-' || right(replace(u.id::text, '-', ''), 12) ELSE u.nickname END AS nickname,
       u.status,
       u.city_id,
       u.locale,
       u.created_at,
       u.status = 'deleted' AS deleted,
       u.status IN ('pending_deletion', 'deleted') AS hidden,
       coalesce(a.age_years >= s.age_of_majority, false) AS adult,
       a.age_years
  FROM users u
  LEFT JOIN geo_read_city_settings s ON s.city_id = u.city_id
 CROSS JOIN LATERAL (
       SELECT CASE WHEN u.status <> 'deleted' THEN age_years(u.birth_date, (now() AT TIME ZONE s.timezone)::date) END
              AS age_years) a;

-- экспортированное представление players (§5.4): позиции и уровень для соседей, без свободного текста и роста.
-- is_public — правило §3.4 целиком: согласие, совершеннолетие, не скрыт (pending_deletion, deleted), не забанен
-- (status identity_read_users), глобальный флаг; строки флага нет — false
CREATE VIEW players_read_profiles AS
SELECT p.user_id,
       p.primary_position,
       p.secondary_position,
       p.claimed_skill,
       CASE WHEN p.confirmed_skill_matches >= 10 THEN p.confirmed_skill ELSE p.claimed_skill END AS effective_skill,
       p.confirmed_skill_matches,
       (p.public_since IS NOT NULL AND u.adult AND NOT u.hidden AND u.status <> 'banned'
        AND coalesce(f.enabled_globally, false)) AS is_public,
       p.primary_position IS NOT NULL AS profile_complete
  FROM player_profiles p
  JOIN identity_read_users u ON u.id = p.user_id
  LEFT JOIN feature_flags f ON f.key = 'players_public_profiles';

-- только «везде» (flags.Rules: GlobalOnly); выключение гасит карточки по ссылке и топы, данные и согласия не трогает
INSERT INTO feature_flags (key, description, enabled_globally, enabled_city_ids, version) VALUES
    ('players_public_profiles', 'Публичные карточки игроков по ссылке; выключение — авария', true, '{}', 1)
ON CONFLICT (key) DO NOTHING;

-- +goose Down

-- Возвращает схему 0028 с точностью до порядка колонок: игровые поля возвращаются в users с прежними типами,
-- умолчаниями и CHECK, но в конец таблицы (ADD COLUMN иначе не умеет). Теряются show_age, preferred_times,
-- confirmed_skill_matches, видимость и журнал согласий (в users их не было); игровые поля удалённых, не скопированные
-- накатом, возвращаются умолчаниями.
DROP VIEW players_read_profiles;

DELETE FROM feature_flags WHERE key = 'players_public_profiles';

ALTER TABLE users
    ADD COLUMN display_name       text,
    ADD COLUMN primary_position   player_position NOT NULL DEFAULT 'ANY',
    ADD COLUMN secondary_position player_position,
    ADD COLUMN claimed_skill      skill_level NOT NULL DEFAULT 'amateur',
    ADD COLUMN confirmed_skill    skill_level,
    ADD COLUMN preferred_foot     text,
    ADD COLUMN height_cm          smallint,
    ADD COLUMN shirt_number       smallint,
    ADD COLUMN favourite_club     text,
    ADD COLUMN motto              text,
    ADD COLUMN avatar_item_id     uuid,
    ADD CONSTRAINT users_foot CHECK (preferred_foot IS NULL OR preferred_foot IN ('left','right','both')),
    ADD CONSTRAINT users_shirt CHECK (shirt_number IS NULL OR shirt_number BETWEEN 1 AND 99);

UPDATE users u
   SET display_name = p.display_name, primary_position = coalesce(p.primary_position, 'ANY'),
       secondary_position = p.secondary_position, claimed_skill = coalesce(p.claimed_skill, 'amateur'),
       confirmed_skill = p.confirmed_skill, preferred_foot = p.preferred_foot, height_cm = p.height_cm,
       shirt_number = p.shirt_number, favourite_club = p.favourite_club, motto = p.motto,
       avatar_item_id = p.avatar_item_id
  FROM player_profiles p
 WHERE p.user_id = u.id;

-- колонки убираются только пересозданием (DROP + CREATE снимает права — выдаются заново ниже, а целиком — grants.sql
-- после migrate down)
DROP VIEW identity_read_users;
CREATE VIEW identity_read_users AS
SELECT id,
       CASE WHEN status = 'deleted' THEN 'deleted-' || right(replace(id::text, '-', ''), 12) ELSE nickname END AS nickname,
       status,
       city_id,
       locale,
       created_at,
       status = 'deleted' AS deleted,
       status IN ('pending_deletion', 'deleted') AS hidden
  FROM users;

-- +goose StatementBegin
DO $$
DECLARE
  who text;
BEGIN
  FOREACH who IN ARRAY ARRAY['api', 'admin', 'worker'] LOOP
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = who) THEN
      EXECUTE format('GRANT SELECT ON identity_read_users TO %I', who);
    END IF;
  END LOOP;
END
$$;
-- +goose StatementEnd

DROP TABLE player_public_consents;
DROP TABLE player_profiles;
DROP TYPE play_time;
