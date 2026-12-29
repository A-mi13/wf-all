-- 0037_matches.sql
-- matches (спека docs/superpowers/specs/2026-12-28-matches-design.md §4, §5, §9, §10.3; план matches-1, Task 2, R2, R13,
-- R20, R29, R32). Приведение заготовки 0006:
--   * предохранитель первым оператором: строки 0006 не выразить в новой схеме (slug, минимум, кто отменил, состояние
--     участия) — понятный отказ вместо их потери;
--   * matches — ALTER: на неё ссылаются таблицы results, reputation, economy, predictions (0006–0008), их FK остаются;
--     match_slots, match_participants — заново; challenges, challenge_responses — удаляются, вместо них
--     match_challenges, match_challenge_responses; новая match_goalkeepers;
--   * id и время — из Go: умолчаний и триггера updated_at нет, пропущенный столбец — 23502, а не молчаливое значение;
--   * FK на users и teams — RESTRICT («надгробия»); дочерние строки матча уходят каскадом: удаляется только черновик;
--   * пары «статус — поля» — на каждое поле своё равенство; CHECK с NULL внутри даёт NULL и пропускает строку, поэтому
--     сравнения — через IS NOT DISTINCT FROM и coalesce;
--   * представления соседям, флаг matches (выключен), match_comments выключен (до модуля moderation).
-- Права — ветки matches в grants.sql.

-- +goose Up

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM matches) OR EXISTS (SELECT 1 FROM match_slots) OR EXISTS (SELECT 1 FROM match_participants)
     OR EXISTS (SELECT 1 FROM challenges) OR EXISTS (SELECT 1 FROM challenge_responses) THEN
    RAISE EXCEPTION '0037: в таблицах matches есть строки — приведение рассчитано на пустые (план matches-1, R2)';
  END IF;
END $$;
-- +goose StatementEnd

DROP TABLE challenge_responses;
DROP TABLE challenges;
DROP TYPE challenge_status;
DROP TABLE match_slots;
DROP TABLE match_participants;
DROP TYPE rsvp_status;

-- ---------------------------------------------------------------------------
-- matches
-- ---------------------------------------------------------------------------

DROP TRIGGER matches_updated_at ON matches;
DROP INDEX matches_city_time_idx;

-- NOT NULL без умолчания — таблица пуста (предохранитель)
ALTER TABLE matches
    ALTER COLUMN id DROP DEFAULT,
    ALTER COLUMN visibility DROP DEFAULT,
    ALTER COLUMN status DROP DEFAULT,
    ALTER COLUMN blocks_pitch DROP DEFAULT,
    ALTER COLUMN is_free DROP DEFAULT,
    ALTER COLUMN gk_rotation DROP DEFAULT,
    ALTER COLUMN reschedule_count DROP DEFAULT,
    ALTER COLUMN created_at DROP DEFAULT,
    ALTER COLUMN updated_at DROP DEFAULT,
    -- мест столько, сколько строк match_slots; причина отмены — код
    DROP COLUMN slots_total,
    DROP COLUMN cancel_reason,
    -- цена может быть неизвестна: «уточнит капитан» (Р20)
    DROP CONSTRAINT matches_paid_has_price,
    DROP CONSTRAINT matches_friendly_has_away,
    DROP CONSTRAINT matches_away_team_id_fkey,
    DROP CONSTRAINT matches_payee_user_id_fkey,
    -- адрес страницы /m/<slug>: случайный, прав не даёт
    ADD COLUMN slug text NOT NULL,
    -- детский матч: фиксируется публикацией (Р2)
    ADD COLUMN is_minor boolean NOT NULL,
    ADD COLUMN bench_per_side smallint NOT NULL,
    ADD COLUMN min_players smallint NOT NULL,
    ADD COLUMN min_skill skill_level,
    ADD COLUMN max_skill skill_level,
    -- сниженная часть гостей в аренде; NULL — половина (§3.11)
    ADD COLUMN away_rent_minor bigint,
    ADD COLUMN away_payee_user_id uuid REFERENCES users (id) ON DELETE RESTRICT,
    ADD COLUMN bench_pays boolean NOT NULL,
    ADD COLUMN description text,
    -- version — агрегат, идёт в события; edit_version — форма ведущего; schedule_version — задачи River (Р22)
    ADD COLUMN version bigint NOT NULL,
    ADD COLUMN edit_version bigint NOT NULL,
    ADD COLUMN schedule_version bigint NOT NULL,
    -- подлежит ли матч решению по минимуму в T−2 ч (Р4)
    ADD COLUMN quorum_check boolean NOT NULL,
    -- «уже сделано» для событий без смены статуса (R29): последняя обработанная ступень предупреждения и начало «кто
    -- первый»; публикация и перенос ставят заново
    ADD COLUMN quorum_warned_stage smallint NOT NULL,
    ADD COLUMN queue_opened_at timestamptz,
    -- «собрались» уже объявлено: состав колеблется у порога, а событие — одно на расписание (§3.6); публикация и перенос
    -- сбрасывают
    ADD COLUMN confirmed_announced_at timestamptz,
    -- «Играем всё равно»
    ADD COLUMN force_confirmed_at timestamptz,
    ADD COLUMN published_at timestamptz,
    -- пороги матчей с записанными — не чаще раза в сутки на команду (Р30)
    ADD COLUMN thresholds_changed_at timestamptz,
    ADD COLUMN reschedule_deadline timestamptz,
    -- ставит results: матч с поданным протоколом не истекает (Р23)
    ADD COLUMN report_submitted_at timestamptz,
    ADD COLUMN cancel_code text,
    ADD COLUMN cancel_source text,
    ADD COLUMN cancel_note text,
    ADD COLUMN cancelled_by_user_id uuid REFERENCES users (id) ON DELETE RESTRICT,
    -- сотрудник: staff_* у api недоступны — без FK, имя снимком (как в pitches)
    ADD COLUMN cancelled_by_staff_id uuid,
    ADD COLUMN cancelled_by_staff_label text,
    -- поле слили, а матч на основном не помещается: здесь основное поле, матч остался на прежнем (R25)
    ADD COLUMN pitch_conflict_id uuid REFERENCES pitches (id) ON DELETE RESTRICT,
    ADD CONSTRAINT matches_away_team_id_fkey FOREIGN KEY (away_team_id) REFERENCES teams (id) ON DELETE RESTRICT,
    ADD CONSTRAINT matches_payee_user_id_fkey FOREIGN KEY (payee_user_id) REFERENCES users (id) ON DELETE RESTRICT,
    ADD CONSTRAINT matches_slug_key UNIQUE (slug),
    ADD CONSTRAINT matches_slug_format CHECK (slug ~ '^[a-z0-9]{10}$'),
    ADD CONSTRAINT matches_bench_per_side CHECK (bench_per_side BETWEEN 0 AND 5),
    -- от 2 до полного состава обеих сторон вместе с запасом; новое значение match_format — строка здесь, иначе любой
    -- минимум нового формата отвергнут
    ADD CONSTRAINT matches_min_players CHECK (min_players >= 2 AND (
        (format = '5x5' AND min_players <= 2 * (5 + bench_per_side))
        OR (format = '6x6' AND min_players <= 2 * (6 + bench_per_side))
        OR (format = '7x7' AND min_players <= 2 * (7 + bench_per_side))
        OR (format = '8x8' AND min_players <= 2 * (8 + bench_per_side))
        OR (format = '9x9' AND min_players <= 2 * (9 + bench_per_side))
        OR (format = '11x11' AND min_players <= 2 * (11 + bench_per_side))
    )),
    ADD CONSTRAINT matches_skill_order CHECK (min_skill IS NULL OR max_skill IS NULL OR min_skill <= max_skill),
    ADD CONSTRAINT matches_rent_max CHECK (rent_total_minor <= 1000000000000),
    ADD CONSTRAINT matches_away_rent CHECK (away_rent_minor IS NULL OR (
        type = 'friendly' AND rent_total_minor IS NOT NULL AND away_rent_minor BETWEEN 0 AND rent_total_minor / 2)),
    -- матч без соперника — сбор или тренировка (Р13)
    ADD CONSTRAINT matches_friendly_has_away CHECK ((type = 'friendly') = (away_team_id IS NOT NULL)),
    ADD CONSTRAINT matches_away_payee CHECK (away_payee_user_id IS NULL OR type = 'friendly'),
    -- у детского порог задан всегда (Р2)
    ADD CONSTRAINT matches_minor_max_age CHECK (NOT is_minor OR max_age IS NOT NULL),
    -- отрезок вратаря по очереди (§3.12)
    ADD CONSTRAINT matches_gk_minutes CHECK (gk_rotation_minutes BETWEEN 5 AND 30),
    ADD CONSTRAINT matches_gk_goals CHECK (gk_rotation_goals BETWEEN 1 AND 5),
    ADD CONSTRAINT matches_description_len CHECK (char_length(description) BETWEEN 1 AND 500),
    ADD CONSTRAINT matches_quorum_warned_stage CHECK (quorum_warned_stage BETWEEN 0 AND 2),
    -- schedule_version до публикации — 0
    ADD CONSTRAINT matches_versions CHECK (version >= 1 AND edit_version >= 1 AND schedule_version >= 0),
    ADD CONSTRAINT matches_published CHECK ((status = 'draft') = (published_at IS NULL)),
    ADD CONSTRAINT matches_cancelled_code CHECK ((status = 'cancelled') = (cancel_code IS NOT NULL)),
    ADD CONSTRAINT matches_cancelled_source CHECK ((status = 'cancelled') = (cancel_source IS NOT NULL)),
    ADD CONSTRAINT matches_cancelled_at CHECK ((status = 'cancelled') = (cancelled_at IS NOT NULL)),
    ADD CONSTRAINT matches_cancelled_note CHECK (cancel_note IS NULL OR status = 'cancelled'),
    ADD CONSTRAINT matches_cancel_code CHECK (cancel_code IN (
        'weather', 'pitch_problem', 'not_enough_players', 'changed_plans', 'other',
        'fake', 'no_booking', 'unsafe', 'rules',
        'pitch_gone', 'organizer_gone')),
    ADD CONSTRAINT matches_cancel_source CHECK (cancel_source IN ('captain', 'moderator', 'system')),
    -- у каждого источника свои причины (§3.9); незнакомый источник и пустые поля ловят соседние CHECK
    ADD CONSTRAINT matches_cancel_source_code CHECK (
        CASE cancel_source
            WHEN 'captain' THEN cancel_code IN (
                'weather', 'pitch_problem', 'not_enough_players', 'changed_plans', 'other')
            WHEN 'moderator' THEN cancel_code IN ('fake', 'no_booking', 'unsafe', 'rules')
            WHEN 'system' THEN cancel_code IN ('not_enough_players', 'pitch_gone', 'organizer_gone')
            ELSE true
        END),
    ADD CONSTRAINT matches_cancel_note_len CHECK (char_length(cancel_note) BETWEEN 1 AND 200),
    -- у капитана — игрок, у модератора — сотрудник и подпись, у системы — никого
    ADD CONSTRAINT matches_cancelled_by_captain CHECK (
        (cancel_source IS NOT DISTINCT FROM 'captain') = (cancelled_by_user_id IS NOT NULL)),
    ADD CONSTRAINT matches_cancelled_by_staff CHECK (
        (cancel_source IS NOT DISTINCT FROM 'moderator') = (cancelled_by_staff_id IS NOT NULL)
        AND (cancel_source IS NOT DISTINCT FROM 'moderator') = (cancelled_by_staff_label IS NOT NULL)),
    ADD CONSTRAINT matches_cancelled_by_staff_label CHECK (
        char_length(btrim(cancelled_by_staff_label)) BETWEEN 1 AND 120);

-- Лента города. awaiting_report — ради скрытых матчей: их статус меняется в ленте только в конце части дня (R7).
CREATE INDEX matches_city_time_idx ON matches (city_id, starts_at)
    WHERE status IN ('scheduled', 'confirmed', 'live', 'awaiting_report');
-- Обход и подписчики: матчи команды и поля до конца игры.
CREATE INDEX matches_home_team_open_idx ON matches (home_team_id, starts_at)
    WHERE status IN ('scheduled', 'confirmed', 'live');
CREATE INDEX matches_away_team_open_idx ON matches (away_team_id, starts_at)
    WHERE away_team_id IS NOT NULL AND status IN ('scheduled', 'confirmed', 'live');
CREATE INDEX matches_pitch_open_idx ON matches (pitch_id, starts_at)
    WHERE status IN ('scheduled', 'confirmed', 'live');
-- Обход раз в 5 минут идёт по всем городам: старт, конец, истечение, забытые черновики.
CREATE INDEX matches_sweep_idx ON matches (starts_at)
    WHERE status IN ('draft', 'scheduled', 'confirmed', 'live', 'awaiting_report');
-- Лимит будущих матчей создателя (Р25, R12).
CREATE INDEX matches_created_by_open_idx ON matches (created_by, starts_at)
    WHERE status IN ('scheduled', 'confirmed', 'live');
-- «Не переехал»: фильтр и счётчик модератора.
CREATE INDEX matches_pitch_conflict_idx ON matches (city_id, starts_at) WHERE pitch_conflict_id IS NOT NULL;

-- ---------------------------------------------------------------------------
-- match_participants: человек в матче — одна строка на пару, история — в событиях (§4.2)
-- ---------------------------------------------------------------------------

CREATE TYPE match_participant_state AS ENUM (
    'invited', 'requested', 'waitlist', 'offered', 'confirmed',  -- живые
    'left', 'declined',                                          -- можно войти снова
    'rejected', 'removed',                                       -- только по новому приглашению
    'closed'                                                     -- матч начался или отменён
);

CREATE TABLE match_participants (
    match_id              uuid        NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    user_id               uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    state                 match_participant_state NOT NULL,
    -- NULL — сторона не выбрана: просьба, приглашение, общая очередь
    side                  match_side,
    -- вошёл по праву члена этой команды: уход из неё снимает с матча; со стороны — NULL (R13)
    team_id               uuid        REFERENCES teams (id) ON DELETE RESTRICT,
    -- каким действием последний раз вошёл в живое состояние; одобрение и принятие предложения его не меняют
    source                text        NOT NULL,
    -- кто, когда и от какой стороны позвал; остаётся после ответа — его читает событие invite_declined. Сторона своя: она
    -- может не совпасть с side (стоящего в очереди хозяев зовёт ведущий гостей)
    invited_by            uuid        REFERENCES users (id) ON DELETE RESTRICT,
    invited_at            timestamptz,
    invited_side          match_side,
    -- когда попросился или встал в очередь — порядок просьб и очереди; предложение его не сбрасывает (R30)
    queued_at             timestamptz,
    -- номер предложения: задача offer_expire с прежним номером ничего не делает
    offer_no              integer     NOT NULL,
    offer_expires_at      timestamptz,
    confirmed_at          timestamptz,
    -- последний собственный выход из confirmed. Повторный вход его не стирает: строка на пару одна, и без этого три
    -- выхода из детских за сутки (R16) обходились бы просьбой и её отзывом
    confirmed_exit_at     timestamptz,
    ended_at              timestamptz,
    -- игрок или ведущий; система и модератор — NULL
    ended_by              uuid        REFERENCES users (id) ON DELETE RESTRICT,
    end_code              text,
    -- состояние до закрытия: иначе очередь не отличить от молчащих приглашённых (§9)
    closed_from           match_participant_state,
    -- поздний отказ: место заняли до старта (Р27)
    refilled_before_start boolean     NOT NULL,
    -- ответ на перенос (§3.7); pending — ещё не ответил
    reschedule_answer     text,
    brings_ball           boolean     NOT NULL,
    brings_bibs           boolean     NOT NULL,
    -- явка: пишет только results, поэтому умолчания — matches этих столбцов не называет
    attended              boolean,
    self_confirmed        boolean     NOT NULL DEFAULT false,
    was_late              boolean     NOT NULL DEFAULT false,
    PRIMARY KEY (match_id, user_id),
    CONSTRAINT match_participants_source CHECK (source IN ('join', 'request', 'queue', 'invite', 'leader')),
    CONSTRAINT match_participants_invite_pair CHECK (
        (invited_by IS NULL) = (invited_at IS NULL) AND (invited_by IS NULL) = (invited_side IS NULL)),
    CONSTRAINT match_participants_invited CHECK (state <> 'invited' OR invited_by IS NOT NULL),
    CONSTRAINT match_participants_offer_no CHECK (offer_no >= 0),
    CONSTRAINT match_participants_offered CHECK ((state = 'offered') = (offer_expires_at IS NOT NULL)),
    CONSTRAINT match_participants_queued CHECK (
        state NOT IN ('requested', 'waitlist', 'offered') OR queued_at IS NOT NULL),
    CONSTRAINT match_participants_confirmed CHECK (
        state <> 'confirmed' OR (side IS NOT NULL AND confirmed_at IS NOT NULL)),
    CONSTRAINT match_participants_live CHECK (
        (state IN ('invited', 'requested', 'waitlist', 'offered', 'confirmed')) = (ended_at IS NULL)),
    CONSTRAINT match_participants_ended_by CHECK (ended_by IS NULL OR ended_at IS NOT NULL),
    CONSTRAINT match_participants_closed_from CHECK (
        (state = 'closed' OR end_code IS NOT DISTINCT FROM 'opponent_left') = (closed_from IS NOT NULL)),
    CONSTRAINT match_participants_closed_from_live CHECK (
        closed_from IN ('invited', 'requested', 'waitlist', 'offered', 'confirmed')),
    CONSTRAINT match_participants_end_code CHECK (end_code IN (
        'self', 'reschedule', 'team_left', 'account_gone', 'opponent_left', 'invite_revoked',
        'no_place', 'rules', 'duplicate', 'other',
        'match_cancelled', 'match_started')),
    -- пары «состояние — код» (R32); у rejected кода нет: отказ по возрасту и обычный обязаны выглядеть одинаково
    CONSTRAINT match_participants_state_end_code CHECK (
        CASE state
            WHEN 'left' THEN coalesce(end_code IN (
                'self', 'reschedule', 'team_left', 'account_gone', 'opponent_left', 'invite_revoked', 'other'), false)
            WHEN 'declined' THEN coalesce(end_code = 'self', false)
            WHEN 'removed' THEN coalesce(end_code IN ('no_place', 'rules', 'duplicate', 'other'), false)
            WHEN 'closed' THEN coalesce(end_code IN ('match_cancelled', 'match_started'), false)
            ELSE end_code IS NULL
        END),
    CONSTRAINT match_participants_reschedule_answer CHECK (reschedule_answer IN ('pending', 'yes', 'no'))
);

-- будущие матчи человека (удаление аккаунта, бан, «мои матчи»); просроченные предложения (обход)
CREATE INDEX match_participants_user_live_idx ON match_participants (user_id)
    WHERE state IN ('invited', 'requested', 'waitlist', 'offered', 'confirmed');
CREATE INDEX match_participants_offers_idx ON match_participants (offer_expires_at) WHERE state = 'offered';
-- выходы человека за сутки (exit_limit, R16) — при любом нынешнем состоянии
CREATE INDEX match_participants_exit_idx ON match_participants (user_id, confirmed_exit_at)
    WHERE confirmed_exit_at IS NOT NULL;

-- ---------------------------------------------------------------------------
-- match_slots: места матча. Свободно — игрока нет; удержано — игрок и срок; занято — только игрок
-- ---------------------------------------------------------------------------

CREATE TABLE match_slots (
    match_id   uuid            NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    side       match_side      NOT NULL,
    slot_no    smallint        NOT NULL,
    is_bench   boolean         NOT NULL,
    position   player_position NOT NULL,
    user_id    uuid,
    held_until timestamptz,
    PRIMARY KEY (match_id, side, slot_no),
    -- место без участника этого же матча невозможно; игрок — на одном месте
    CONSTRAINT match_slots_participant_fkey FOREIGN KEY (match_id, user_id)
        REFERENCES match_participants (match_id, user_id),
    CONSTRAINT match_slots_one_per_user UNIQUE (match_id, user_id),
    -- 11 в поле и 5 запасных
    CONSTRAINT match_slots_slot_no CHECK (slot_no BETWEEN 1 AND 16),
    CONSTRAINT match_slots_held CHECK (held_until IS NULL OR user_id IS NOT NULL)
);

-- ---------------------------------------------------------------------------
-- match_goalkeepers: порядок вратарей — только если ведущий его менял или матч начался (§3.12, план 2)
-- ---------------------------------------------------------------------------

CREATE TABLE match_goalkeepers (
    match_id uuid       NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    side     match_side NOT NULL,
    turn_no  smallint   NOT NULL,
    user_id  uuid       NOT NULL,
    PRIMARY KEY (match_id, side, turn_no),
    CONSTRAINT match_goalkeepers_participant_fkey FOREIGN KEY (match_id, user_id)
        REFERENCES match_participants (match_id, user_id),
    CONSTRAINT match_goalkeepers_one_per_user UNIQUE (match_id, user_id),
    CONSTRAINT match_goalkeepers_turn_no CHECK (turn_no >= 1)
);

-- ---------------------------------------------------------------------------
-- match_challenges, match_challenge_responses: вызов от созданного матча (§3.10, план 3)
-- ---------------------------------------------------------------------------

CREATE TABLE match_challenges (
    id                 uuid        PRIMARY KEY,
    match_id           uuid        NOT NULL REFERENCES matches (id) ON DELETE RESTRICT,
    -- принятие с другой версией расписания — challenge_closed
    schedule_version   bigint      NOT NULL,
    -- адресат; NULL — любая команда города
    to_team_id         uuid        REFERENCES teams (id) ON DELETE RESTRICT,
    status             text        NOT NULL,
    close_code         text,
    expires_at         timestamptz NOT NULL,
    created_at         timestamptz NOT NULL,
    decided_at         timestamptz,
    -- кто решил; срок, отмена и перенос матча — NULL
    decided_by_user_id uuid        REFERENCES users (id) ON DELETE RESTRICT,
    CONSTRAINT match_challenges_status CHECK (status IN ('pending', 'closed')),
    CONSTRAINT match_challenges_close_code CHECK (close_code IN (
        'matched', 'declined', 'expired', 'withdrawn', 'match_cancelled', 'match_changed')),
    CONSTRAINT match_challenges_closed_code CHECK ((status = 'closed') = (close_code IS NOT NULL)),
    CONSTRAINT match_challenges_closed_at CHECK ((status = 'closed') = (decided_at IS NOT NULL))
);

-- один живой «любой команде» на матч; один живой на пару «матч — адресат»
CREATE UNIQUE INDEX match_challenges_any_key ON match_challenges (match_id) WHERE status = 'pending' AND to_team_id IS NULL;
CREATE UNIQUE INDEX match_challenges_team_key ON match_challenges (match_id, to_team_id) WHERE status = 'pending';

CREATE TABLE match_challenge_responses (
    challenge_id uuid        NOT NULL REFERENCES match_challenges (id) ON DELETE RESTRICT,
    team_id      uuid        NOT NULL REFERENCES teams (id) ON DELETE RESTRICT,
    status       text        NOT NULL,
    created_at   timestamptz NOT NULL,
    decided_at   timestamptz,
    PRIMARY KEY (challenge_id, team_id),
    CONSTRAINT match_challenge_responses_status CHECK (status IN ('pending', 'chosen', 'not_chosen', 'withdrawn')),
    CONSTRAINT match_challenge_responses_decided CHECK ((status = 'pending') = (decided_at IS NULL))
);

-- ---------------------------------------------------------------------------
-- Представления (§10.3): столбцы — контракт модуля для results, reputation, stats, notify
-- ---------------------------------------------------------------------------

-- Без текстов и сумм. place_hidden — посторонним не показывать ни поле, ни время: обязанность читателя. filled —
-- подтверждённые, capacity — все места вместе с запасом.
CREATE VIEW matches_read_matches AS
SELECT m.id AS match_id,
       m.slug,
       m.starts_at,
       m.ends_at,
       c.timezone,
       m.status,
       m.type,
       m.visibility,
       m.format,
       m.city_id,
       m.pitch_id,
       m.home_team_id,
       m.away_team_id,
       m.is_minor,
       (m.status = 'draft' OR m.is_minor OR m.visibility = 'team_only' OR p.status IN ('pending', 'rejected'))
           AS place_hidden,
       m.min_age,
       m.max_age,
       m.min_skill,
       m.max_skill,
       m.min_players,
       f.home + f.away AS filled,
       s.home + s.away AS capacity,
       f.home AS home_filled,
       s.home AS home_capacity,
       f.away AS away_filled,
       s.away AS away_capacity,
       m.schedule_version,
       m.published_at
  FROM matches m
  JOIN geo_read_city_settings c ON c.city_id = m.city_id
  JOIN pitches_read_pitches p ON p.pitch_id = m.pitch_id
 CROSS JOIN LATERAL (
       SELECT count(*) FILTER (WHERE mp.side = 'home') AS home,
              count(*) FILTER (WHERE mp.side = 'away') AS away
         FROM match_participants mp
        WHERE mp.match_id = m.id AND mp.state = 'confirmed') f
 CROSS JOIN LATERAL (
       SELECT count(*) FILTER (WHERE ms.side = 'home') AS home,
              count(*) FILTER (WHERE ms.side = 'away') AS away
         FROM match_slots ms
        WHERE ms.match_id = m.id) s;

-- Люди матча. is_bench — по занятому месту: у удержанного и без места — NULL. answer_until — пока ответа на перенос
-- нет. closed_from, end_code и ended_at различают отмену, старт и уход гостей.
CREATE VIEW matches_read_participants AS
SELECT mp.match_id,
       mp.user_id,
       mp.state,
       mp.side,
       mp.team_id,
       ms.is_bench,
       mp.confirmed_at,
       mp.offer_no,
       mp.offer_expires_at,
       mp.reschedule_answer,
       CASE WHEN mp.reschedule_answer = 'pending' THEN m.reschedule_deadline END AS answer_until,
       mp.closed_from,
       mp.end_code,
       mp.ended_at
  FROM match_participants mp
  JOIN matches m ON m.id = mp.match_id
  LEFT JOIN match_slots ms ON ms.match_id = mp.match_id AND ms.user_id = mp.user_id AND ms.held_until IS NULL;

-- ---------------------------------------------------------------------------
-- Флаги
-- ---------------------------------------------------------------------------

-- выключен везде до готовности notify (Р26); города включает владелец в админке (R20)
INSERT INTO feature_flags (key, description, enabled_globally, enabled_city_ids, version) VALUES
    ('matches', 'Матчи: создание и запись в городе', false, '{}', 1)
ON CONFLICT (key) DO NOTHING;
-- комментарии — вместе с модулем moderation: жалоба и блокировка обязательны (И4)
UPDATE feature_flags SET enabled_globally = false, version = version + 1 WHERE key = 'match_comments';

-- +goose Down

-- Возвращает схему 0036 с точностью до порядка столбцов. Тот же предохранитель — и по новым таблицам.
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM matches) OR EXISTS (SELECT 1 FROM match_slots) OR EXISTS (SELECT 1 FROM match_participants)
     OR EXISTS (SELECT 1 FROM match_goalkeepers) OR EXISTS (SELECT 1 FROM match_challenges)
     OR EXISTS (SELECT 1 FROM match_challenge_responses) THEN
    RAISE EXCEPTION '0037 down: в таблицах matches есть строки — откат рассчитан на пустые (план matches-1, R2)';
  END IF;
END $$;
-- +goose StatementEnd

DELETE FROM feature_flags WHERE key = 'matches';
UPDATE feature_flags SET enabled_globally = true, version = version + 1 WHERE key = 'match_comments';

DROP VIEW matches_read_participants;
DROP VIEW matches_read_matches;
DROP TABLE match_challenge_responses;
DROP TABLE match_challenges;
DROP TABLE match_goalkeepers;
DROP TABLE match_slots;
DROP TABLE match_participants;
DROP TYPE match_participant_state;

DROP INDEX matches_city_time_idx;
DROP INDEX matches_home_team_open_idx;
DROP INDEX matches_away_team_open_idx;
DROP INDEX matches_pitch_open_idx;
DROP INDEX matches_sweep_idx;
DROP INDEX matches_created_by_open_idx;
DROP INDEX matches_pitch_conflict_idx;

ALTER TABLE matches
    DROP CONSTRAINT matches_away_team_id_fkey,
    DROP CONSTRAINT matches_payee_user_id_fkey,
    DROP CONSTRAINT matches_slug_key,
    DROP CONSTRAINT matches_slug_format,
    DROP CONSTRAINT matches_bench_per_side,
    DROP CONSTRAINT matches_min_players,
    DROP CONSTRAINT matches_skill_order,
    DROP CONSTRAINT matches_rent_max,
    DROP CONSTRAINT matches_away_rent,
    DROP CONSTRAINT matches_friendly_has_away,
    DROP CONSTRAINT matches_away_payee,
    DROP CONSTRAINT matches_minor_max_age,
    DROP CONSTRAINT matches_gk_minutes,
    DROP CONSTRAINT matches_gk_goals,
    DROP CONSTRAINT matches_description_len,
    DROP CONSTRAINT matches_quorum_warned_stage,
    DROP CONSTRAINT matches_versions,
    DROP CONSTRAINT matches_published,
    DROP CONSTRAINT matches_cancelled_code,
    DROP CONSTRAINT matches_cancelled_source,
    DROP CONSTRAINT matches_cancelled_at,
    DROP CONSTRAINT matches_cancelled_note,
    DROP CONSTRAINT matches_cancel_code,
    DROP CONSTRAINT matches_cancel_source,
    DROP CONSTRAINT matches_cancel_source_code,
    DROP CONSTRAINT matches_cancel_note_len,
    DROP CONSTRAINT matches_cancelled_by_captain,
    DROP CONSTRAINT matches_cancelled_by_staff,
    DROP CONSTRAINT matches_cancelled_by_staff_label,
    DROP COLUMN slug,
    DROP COLUMN is_minor,
    DROP COLUMN bench_per_side,
    DROP COLUMN min_players,
    DROP COLUMN min_skill,
    DROP COLUMN max_skill,
    DROP COLUMN away_rent_minor,
    DROP COLUMN away_payee_user_id,
    DROP COLUMN bench_pays,
    DROP COLUMN description,
    DROP COLUMN version,
    DROP COLUMN edit_version,
    DROP COLUMN schedule_version,
    DROP COLUMN quorum_check,
    DROP COLUMN quorum_warned_stage,
    DROP COLUMN queue_opened_at,
    DROP COLUMN confirmed_announced_at,
    DROP COLUMN force_confirmed_at,
    DROP COLUMN published_at,
    DROP COLUMN thresholds_changed_at,
    DROP COLUMN reschedule_deadline,
    DROP COLUMN report_submitted_at,
    DROP COLUMN cancel_code,
    DROP COLUMN cancel_source,
    DROP COLUMN cancel_note,
    DROP COLUMN cancelled_by_user_id,
    DROP COLUMN cancelled_by_staff_id,
    DROP COLUMN cancelled_by_staff_label,
    DROP COLUMN pitch_conflict_id,
    ADD COLUMN slots_total smallint NOT NULL,
    ADD COLUMN cancel_reason text,
    ALTER COLUMN id SET DEFAULT gen_random_uuid(),
    ALTER COLUMN visibility SET DEFAULT 'team_only',
    ALTER COLUMN status SET DEFAULT 'draft',
    ALTER COLUMN blocks_pitch SET DEFAULT true,
    ALTER COLUMN is_free SET DEFAULT false,
    ALTER COLUMN gk_rotation SET DEFAULT false,
    ALTER COLUMN reschedule_count SET DEFAULT 0,
    ALTER COLUMN created_at SET DEFAULT now(),
    ALTER COLUMN updated_at SET DEFAULT now(),
    ADD CONSTRAINT matches_paid_has_price CHECK (is_free OR rent_total_minor IS NOT NULL),
    ADD CONSTRAINT matches_friendly_has_away CHECK (type <> 'friendly' OR away_team_id IS NOT NULL),
    ADD CONSTRAINT matches_away_team_id_fkey FOREIGN KEY (away_team_id) REFERENCES teams (id) ON DELETE SET NULL,
    ADD CONSTRAINT matches_payee_user_id_fkey FOREIGN KEY (payee_user_id) REFERENCES users (id) ON DELETE SET NULL;

CREATE TRIGGER matches_updated_at
    BEFORE UPDATE ON matches
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE INDEX matches_city_time_idx
    ON matches (city_id, starts_at)
    WHERE status IN ('scheduled', 'confirmed', 'live');

-- дальше — как в 0006
CREATE TABLE match_slots (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    match_id    uuid        NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    side        match_side  NOT NULL,
    slot_no     smallint    NOT NULL,
    position    player_position NOT NULL DEFAULT 'ANY',
    user_id     uuid        REFERENCES users (id) ON DELETE SET NULL,
    is_reserved boolean     NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX match_slots_key ON match_slots (match_id, side, slot_no);
CREATE UNIQUE INDEX match_slots_one_per_user
    ON match_slots (match_id, user_id) WHERE user_id IS NOT NULL;

CREATE TYPE rsvp_status AS ENUM ('invited', 'requested', 'confirmed', 'declined', 'waitlist', 'kicked');

CREATE TABLE match_participants (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    match_id        uuid        NOT NULL REFERENCES matches (id) ON DELETE CASCADE,
    user_id         uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    team_id         uuid        REFERENCES teams (id) ON DELETE SET NULL,
    side            match_side,
    rsvp            rsvp_status NOT NULL DEFAULT 'invited',
    rsvp_at         timestamptz,
    attended        boolean,
    self_confirmed  boolean     NOT NULL DEFAULT false,
    was_late        boolean     NOT NULL DEFAULT false,
    cancelled_at    timestamptz,
    is_late_cancel  boolean     NOT NULL DEFAULT false,
    share_minor     bigint,
    paid            boolean     NOT NULL DEFAULT false,
    paid_marked_at  timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX match_participants_key ON match_participants (match_id, user_id);
CREATE INDEX match_participants_user_idx ON match_participants (user_id, created_at DESC);
CREATE INDEX match_participants_match_idx ON match_participants (match_id, rsvp);

CREATE TRIGGER match_participants_updated_at
    BEFORE UPDATE ON match_participants
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TYPE challenge_status AS ENUM ('open', 'matched', 'cancelled', 'expired');

CREATE TABLE challenges (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    city_id      uuid        NOT NULL REFERENCES cities (id) ON DELETE CASCADE,
    team_id      uuid        NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    pitch_id     uuid        REFERENCES pitches (id) ON DELETE SET NULL,
    district_id  uuid        REFERENCES districts (id) ON DELETE SET NULL,
    format       match_format NOT NULL,
    window_from  timestamptz NOT NULL,
    window_to    timestamptz NOT NULL,
    min_age      smallint,
    max_age      smallint,
    share_cost   boolean     NOT NULL DEFAULT true,
    note         text,
    status       challenge_status NOT NULL DEFAULT 'open',
    matched_match_id uuid    REFERENCES matches (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    CONSTRAINT challenges_window CHECK (window_to > window_from)
);

CREATE INDEX challenges_feed_idx ON challenges (city_id, window_from) WHERE status = 'open';

CREATE TABLE challenge_responses (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    challenge_id uuid        NOT NULL REFERENCES challenges (id) ON DELETE CASCADE,
    team_id      uuid        NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    message      text,
    status       application_status NOT NULL DEFAULT 'pending',
    created_at   timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX challenge_responses_key ON challenge_responses (challenge_id, team_id);
