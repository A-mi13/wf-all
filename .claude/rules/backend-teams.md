---
paths:
  - "backend/internal/teams/**"
---

# Модуль teams (команды, составы, обращения, ссылка-приглашение, согласие капитана)

Спека — `docs/superpowers/specs/2026-12-09-teams-design.md`; решения плана (R1–R23) и общие ограничения —
`docs/superpowers/plans/2026-12-09-teams-1-core.md`. Задачи плана дополняют этот файл своими разделами.

- **Владение (спека §5, §10.3, `archtest.Schema`).** Таблицы `teams`, `team_slug_history`, `team_members`,
  `team_join_requests`, `team_invite_links`, `team_captain_consents`, `captaincy_transfers` пишет только `teams`;
  соседи (`matches`, `stats`) читают команду и состав только через `teams_read_teams` и `teams_read_members` (колонки —
  контракт модуля: удалить или переименовать — то же, что сломать API). Чужое `teams` читает только из представлений
  владельцев (`identity_read_users`, `players_read_profiles`, `geo_read_city_settings`). Схема —
  `migrations/0032_teams.sql` (README миграций, раздел `0032`): `id` и время — из Go (умолчаний и триггера `updated_at`
  нет), FK — `RESTRICT` (команда не удаляется — `archived`), CHECK пар «статус — поля» и лимита по формату, ключ
  названия по NFKC-копии, пустой текст — только `NULL` (описание, сообщение заявки). slug — сперва строкой
  `team_slug_history` (`ON CONFLICT DO NOTHING RETURNING`, отложенный FK), затем `teams` с ним: история хранит все slug
  команды, включая текущий (Р57).
- **Порядок замков (спека §3.16) — один на модуль, без исключений.** Сценарий над командой: (1) строка `teams`
  **отдельным оператором** `SELECT id FROM teams WHERE id = $1 FOR UPDATE` (проверка ролей, статуса и лимита — уже под
  ним, следующими операторами: `backend-schema.md`, «замок и чтение другой — двумя операторами»); (2) `team_members`;
  (3) обращения — `team_join_requests`, `team_invite_links`, `captaincy_transfers`, `team_captaincy_claims`. Порядок
  «обращение раньше команды» запрещён (`accept` ∥ `disband` дали бы `40P01`): сценарий по id обращения сначала находит
  его команду чтением без замка, затем берёт замок команды, затем — обращение (и перепроверяет, что оно той же команды и
  ещё открыто). Сценарий игрока по нескольким командам (удаление аккаунта, смена города) — строки `teams` по
  возрастанию `id`. `identity/intx` — после замков `teams` (порядок «`teams` → `users`»). Порт `teams.city_captaincy`
  читает без замков (единственность держит индекс `teams_one_per_captain_per_city`).
- **Тексты — никогда в события, аудит и логи (спека §3.15, Р38).** Название, описание, сообщение заявки, прежние
  названия — ни в `outbox`, ни в `audit_log` (`before`/`after` — коды и нетекстовые значения: формат, лимит, пороги,
  цвета, статус, `fields` — имена полей), ни в журнал. Код ссылки — тоже: в базе только `code_hash` и `code_enc`.
  Дата рождения и возраст чужого человека — никогда наружу, только признаки (`too_young`, `too_old`, `age_unknown`,
  `fits_age`).
- **Единый 404.** Несуществующая команда, чужое или не найденное обращение — тот же `404 teams.not_found` (то же тело и
  заголовки, та же работа с базой на каждой ветке); недействительный код ссылки (нет, отозван, истёк, погашен, команда
  не `active`, неверная форма) — один `404 teams.invite_invalid`; модератор чужого города в админке —
  `404 teams.not_found`.
- **Ленивое истечение (R3).** `pending` с `expires_at <= now` читается как `expired` (списки; принятие —
  `409 teams.request_closed`; превью ссылки — `404 invite_invalid`). Сценарий, создающий новое обращение пары, под
  замком команды сперва переводит просроченное открытое в `expired` (`decided_at` = время перевода — CHECK
  `team_join_requests_decided`), иначе `team_join_requests_open_key` не пустит новое (`23505` → `500`). Фонового
  задания в плане 1 нет.
- **Скрытые места не держат (R9, Р48).** Человек в периоде удаления (`identity_read_users.hidden`) не виден в составах
  ни одной роли, не входит в `hidden_count`, `active_count`, `recruiting` и лимит; отмена удаления возвращает его даже
  сверх лимита (никого не выкидываем, у капитана `over_limit`), новое принятие при `активных не скрытых >= roster_limit` —
  `409 teams.roster_full`. Правило одно — счёт «активные не скрытые» (`teams_read_teams.active_count` считает так же).
- **Права ролей БД (R22, `platform/grants/grants.sql`, страж `TestTeamsGrants`).** `DELETE` — ни у кого, кроме `worker`
  на `team_captain_consents` (удаление аккаунта); `worker` на `teams` — `SELECT` и колоночный
  `UPDATE (vice_captain_id, version, updated_at)` (замок команды подписчика и снятие вице; статус и название воркер не
  меняет); `admin` на `team_invite_links` — колоночные `SELECT (team_id, mode, created_at, expires_at, revoked_at)` и
  `UPDATE (revoked_at)` (код сотруднику не виден), `worker` её не видит; `captaincy_transfers` до плана 2 — только
  `SELECT`. Новое право — веткой (или парой колоночного блока `colgrants`) там же и случаем в `TestTeamsGrants`.
