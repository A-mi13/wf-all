-- 0034_teams_captaincy.sql
-- teams, часть 2 — капитанство (спека docs/superpowers/specs/2026-12-09-teams-design.md §4, §5.1–§5.3; план teams-2,
-- Task 1, R5–R7). Владелец — teams, в том числе тип team_transfer_status; identity-часть — 0033.
--   * предохранитель первым оператором: captaincy_transfers 0004 пересоздаётся (DROP + CREATE) — строки заготовки
--     не выразить в новой схеме (срок, источник, статус), понятный отказ вместо их потери;
--   * team_captaincy_claims — запрос «капитан пропал» (R7): статусы text с CHECK, одна открытая на команду; решение —
--     сотрудник (staff_* у api недоступны — без FK, как captain_applications.reviewed_by_staff_id) и снимок имени;
--     выбор заявителя о показе ника (consent_*) — три поля вместе;
--   * captaincy_transfers заново (R6): свой тип статусов (application_status остаётся identity), срок только у
--     pending, заявка на допуск — у awaiting_permit (сохраняется после; без FK между модулями), одна открытая на
--     команду (pending и awaiting_permit вместе), выбор принимающего о показе ника — три поля вместе;
--   * как в 0032: id и время — из Go (без умолчаний и триггеров), FK — RESTRICT («надгробия», Р39), пары «статус —
--     поля» — на каждое поле своё равенство со статусом;
--   * team_join_requests_close_reason + team_abandoned: авто-архив закрывает обращения общим archiveLocked (ревью
--     плана I4).
-- Права — ветки teams в grants.sql (R5).

-- +goose Up

-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM captaincy_transfers) THEN
    RAISE EXCEPTION '0034: в captaincy_transfers есть строки — пересоздание рассчитано на пустую (план teams-2, R6)';
  END IF;
END $$;
-- +goose StatementEnd

-- pending → accepted | declined | cancelled | expired | awaiting_permit; awaiting_permit → accepted | failed | rejected
CREATE TYPE team_transfer_status AS ENUM ('pending', 'accepted', 'declined', 'cancelled', 'expired', 'awaiting_permit',
    'failed', 'rejected');

-- ---------------------------------------------------------------------------
-- team_captaincy_claims: запрос капитанства, когда капитан пропал или команда на паузе (R7)
-- ---------------------------------------------------------------------------

CREATE TABLE team_captaincy_claims (
    id                  uuid        PRIMARY KEY,
    team_id             uuid        NOT NULL REFERENCES teams (id) ON DELETE RESTRICT,
    claimant_id         uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    basis               text        NOT NULL,
    reason_code         text        NOT NULL,
    status              text        NOT NULL,
    -- TeamCaptaincyClaimRejectReason: только у отклонённого
    reject_reason       text,
    -- система закрыла запрос как withdrawn (смена капитана, уход, архив, удаление аккаунта)
    close_reason        text,
    -- выбор заявителя «показывать меня посторонним» (captain_visibility запроса); переносится в журнал согласий
    consent_visible     boolean,
    consent_version     text,
    consent_locale      text,
    decided_by_staff_id uuid,
    decided_by_label    text,
    decided_at          timestamptz,
    created_at          timestamptz NOT NULL,
    CONSTRAINT team_captaincy_claims_basis CHECK (basis IN ('captain_inactive', 'team_paused')),
    CONSTRAINT team_captaincy_claims_reason_code CHECK (reason_code IN ('captain_unreachable', 'team_stalled', 'other')),
    CONSTRAINT team_captaincy_claims_status CHECK (status IN ('pending', 'approved', 'rejected', 'withdrawn')),
    CONSTRAINT team_captaincy_claims_reject_reason CHECK (
        reject_reason IN ('captain_active', 'not_eligible', 'insufficient_info', 'other')),
    CONSTRAINT team_captaincy_claims_rejected CHECK ((status = 'rejected') = (reject_reason IS NOT NULL)),
    CONSTRAINT team_captaincy_claims_close_reason CHECK (
        close_reason IS NULL
        OR (status = 'withdrawn'
            AND close_reason IN ('captain_changed', 'left_team', 'team_archived', 'team_abandoned', 'account_deleted'))),
    CONSTRAINT team_captaincy_claims_consent CHECK (
        (consent_visible IS NULL) = (consent_version IS NULL) AND (consent_visible IS NULL) = (consent_locale IS NULL)),
    CONSTRAINT team_captaincy_claims_consent_version CHECK (char_length(consent_version) BETWEEN 1 AND 64),
    CONSTRAINT team_captaincy_claims_consent_locale CHECK (consent_locale ~ '^[a-z]{2}$'),
    CONSTRAINT team_captaincy_claims_decided CHECK ((status = 'pending') = (decided_at IS NULL)),
    -- решает сотрудник: одобрение и отказ — с ним и снимком имени, отзыв (заявителем или системой) — без
    CONSTRAINT team_captaincy_claims_decided_by CHECK (
        (status IN ('approved', 'rejected')) = (decided_by_staff_id IS NOT NULL)
        AND (status IN ('approved', 'rejected')) = (decided_by_label IS NOT NULL)),
    CONSTRAINT team_captaincy_claims_decided_by_label CHECK (char_length(btrim(decided_by_label)) BETWEEN 1 AND 120)
);

-- одна открытая на команду; очередь модератора — старые сверху; открытые заявителя (уход, удаление аккаунта)
CREATE UNIQUE INDEX team_captaincy_claims_open_key ON team_captaincy_claims (team_id) WHERE status = 'pending';
CREATE INDEX team_captaincy_claims_queue_idx ON team_captaincy_claims (created_at, id) WHERE status = 'pending';
CREATE INDEX team_captaincy_claims_claimant_open_idx ON team_captaincy_claims (claimant_id) WHERE status = 'pending';

-- ---------------------------------------------------------------------------
-- captaincy_transfers: передача капитанства заново (R6)
-- ---------------------------------------------------------------------------

DROP TABLE captaincy_transfers;

CREATE TABLE captaincy_transfers (
    id              uuid        PRIMARY KEY,
    team_id         uuid        NOT NULL REFERENCES teams (id) ON DELETE RESTRICT,
    from_user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    to_user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    -- captain — передал капитан; claim — по одобренному запросу капитанства
    source          text        NOT NULL,
    claim_id        uuid        REFERENCES team_captaincy_claims (id) ON DELETE RESTRICT,
    status          team_transfer_status NOT NULL,
    -- срок подтверждения: только у pending (у awaiting_permit срока нет — до решения по заявке)
    expires_at      timestamptz,
    -- заявка на допуск капитана в городе команды (identity): ставится при awaiting_permit и сохраняется после
    application_id  uuid,
    failure_code    text,
    -- выбор принимающего «показывать меня посторонним»; переносится в журнал согласий при завершении
    consent_visible boolean,
    consent_version text,
    consent_locale  text,
    created_at      timestamptz NOT NULL,
    decided_at      timestamptz,
    CONSTRAINT captaincy_transfers_source CHECK (source IN ('captain', 'claim')),
    CONSTRAINT captaincy_transfers_claim CHECK ((source = 'claim') = (claim_id IS NOT NULL)),
    CONSTRAINT captaincy_transfers_not_self CHECK (from_user_id <> to_user_id),
    CONSTRAINT captaincy_transfers_expires CHECK ((status = 'pending') = (expires_at IS NOT NULL)),
    CONSTRAINT captaincy_transfers_awaiting_permit CHECK (status <> 'awaiting_permit' OR application_id IS NOT NULL),
    CONSTRAINT captaincy_transfers_failed CHECK ((status = 'failed') = (failure_code IS NOT NULL)),
    CONSTRAINT captaincy_transfers_decided CHECK ((status IN ('pending', 'awaiting_permit')) = (decided_at IS NULL)),
    CONSTRAINT captaincy_transfers_consent CHECK (
        (consent_visible IS NULL) = (consent_version IS NULL) AND (consent_visible IS NULL) = (consent_locale IS NULL)),
    CONSTRAINT captaincy_transfers_consent_version CHECK (char_length(consent_version) BETWEEN 1 AND 64),
    CONSTRAINT captaincy_transfers_consent_locale CHECK (consent_locale ~ '^[a-z]{2}$')
);

-- одна открытая на команду (pending и awaiting_permit вместе)
CREATE UNIQUE INDEX captaincy_transfers_open_key
    ON captaincy_transfers (team_id) WHERE status IN ('pending', 'awaiting_permit');
-- передачи, ждущие решения по заявке (подписчик identity, сверка); уникальный: одна живая передача на заявку (R4,
-- ревью Task 3 r1) — вторая вкладка с той же заявкой получает 23505, teams переводит его в handover_ineligible
CREATE UNIQUE INDEX captaincy_transfers_application_idx
    ON captaincy_transfers (application_id) WHERE status = 'awaiting_permit';
-- открытые передачи принимающему (входящие, уход, удаление аккаунта, смена города)
CREATE INDEX captaincy_transfers_to_user_open_idx
    ON captaincy_transfers (to_user_id) WHERE status IN ('pending', 'awaiting_permit');

-- ---------------------------------------------------------------------------
-- team_join_requests: team_abandoned в причинах закрытия
-- ---------------------------------------------------------------------------

ALTER TABLE team_join_requests
    DROP CONSTRAINT team_join_requests_close_reason,
    ADD CONSTRAINT team_join_requests_close_reason CHECK (
        close_reason IS NULL
        OR (status = 'cancelled'
            AND close_reason IN ('team_disbanded', 'team_archived', 'account_deleted', 'team_abandoned')));

-- +goose Down

-- Возвращает схему 0033: строки передач и запросов и закрытия team_abandoned в ней не выразить — откат только без них.
-- +goose StatementBegin
DO $$
BEGIN
  IF EXISTS (SELECT 1 FROM captaincy_transfers) OR EXISTS (SELECT 1 FROM team_captaincy_claims)
     OR EXISTS (SELECT 1 FROM team_join_requests WHERE close_reason = 'team_abandoned') THEN
    RAISE EXCEPTION '0034 down: есть передачи, запросы капитанства или обращения, закрытые с team_abandoned — откат рассчитан на их отсутствие (план teams-2, R6)';
  END IF;
END $$;
-- +goose StatementEnd

ALTER TABLE team_join_requests
    DROP CONSTRAINT team_join_requests_close_reason,
    ADD CONSTRAINT team_join_requests_close_reason CHECK (
        close_reason IS NULL
        OR (status = 'cancelled' AND close_reason IN ('team_disbanded', 'team_archived', 'account_deleted')));

DROP TABLE captaincy_transfers;
DROP TABLE team_captaincy_claims;
DROP TYPE team_transfer_status;

-- как в 0004
CREATE TABLE captaincy_transfers (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    team_id     uuid        NOT NULL REFERENCES teams (id) ON DELETE CASCADE,
    from_user_id uuid       NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    to_user_id  uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    -- 'captain' — обычная передача, 'moderator' — капитан пропал на 60 дней
    initiated_by text       NOT NULL DEFAULT 'captain',
    status      application_status NOT NULL DEFAULT 'pending',
    created_at  timestamptz NOT NULL DEFAULT now(),
    decided_at  timestamptz,
    CONSTRAINT captaincy_transfers_initiator CHECK (initiated_by IN ('captain', 'moderator'))
);

CREATE UNIQUE INDEX captaincy_transfers_open_key
    ON captaincy_transfers (team_id) WHERE status = 'pending';
