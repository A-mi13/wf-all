---
paths:
  - "backend/internal/matches/**"
---

# Модуль matches (матчи: создание, места и запас, очередь, минимум, отмена, видимость, вызовы)

Спека — `docs/superpowers/specs/2026-12-28-matches-design.md`; решения (R1–R33) и общие ограничения — план
`docs/superpowers/plans/2026-12-28-matches-1-core.md`. Задачи плана дополняют этот файл своими разделами.

- **Владение (спека §5, §10.3, `archtest.Schema`).** Таблицы `matches`, `match_slots`, `match_participants`,
  `match_goalkeepers`, `match_challenges`, `match_challenge_responses`, `match_comments`, `position_reservations` пишет
  только `matches`; протокол (`match_reports`, `match_events`, `match_votes`, `match_ratings`) — `results`. Соседи читают
  матч и людей только через `matches_read_matches` и `matches_read_participants` (столбцы — контракт модуля: удалить или
  переименовать — то же, что сломать API; описания, комментария отмены и сумм там нет). Чужое `matches` читает из
  представлений владельцев (`teams_read_teams`, `teams_read_members`, `pitches_read_pitches`, `identity_read_users`,
  `identity_read_restrictions`, `players_read_profiles`, `geo_read_city_settings`).
- **Возраст** — только `identity_age_on(игрок, дата матча в поясе матча)`: `identity_read_users.age_years` — «на сегодня».
  `NULL` (удалённый, неизвестный) — «не подходит». У роли `admin` права на функцию нет: админские запросы возраст не
  считают.
- **Схема** — `migrations/0037_matches.sql` (README миграций, раздел matches). После слияния PR-шва не меняется: не хватает
  столбца или индекса — новая миграция. Умолчаний нет: `id`, время, счётчики и признаки — из Go, `INSERT` называет все
  столбцы, кроме `slot` (его ставит триггер) и полей явки (их пишет `results`); `updated_at` пишет каждый `UPDATE`.
  Пустой текст — только `NULL`.
- **Порядок записи.** Строка участия — раньше места (`match_slots_participant_fkey`); при выходе место освобождается, строка
  участия остаётся с `ended_at` и `end_code`. Повторный вход очищает `ended_at`, `ended_by`, `end_code`, `closed_from`: у
  живого состояния их нет (`23514`). `requested`, `waitlist`, `offered` — всегда с `queued_at`: это порядок просьб и очереди.
- **`source`** (`rule.EntrySource`) ставит действие, которым человек вошёл в живое состояние: `join`, `request`, `queue`,
  `invite`, `leader`; одобрение просьбы и принятие предложения его не меняют. `invited_by`, `invited_at` и
  `invited_side` (сторона пригласившего, может не совпасть с `side`) пишутся вместе и
  после ответа на приглашение не стираются: их читает событие `invite_declined`.
- **Что повторный вход не стирает:** `confirmed_exit_at` — последний собственный выход из `confirmed`; ставит его выход
  игрока, а `exit_limit` считает детские матчи по нему при любом нынешнем состоянии (не по `ended_at`: просьба и её отзыв
  обнулили бы счёт).
- **Отметки «уже сделано»** (R29): `quorum_warned_stage`, `queue_opened_at`, `confirmed_announced_at`. Событие «собрались» —
  только пока `confirmed_announced_at` пуст: состав колеблется у порога, а пуш один. Публикация и перенос ставят отметки
  заново.
- **Представления соседям:** у черновика `place_hidden` тоже истинно; новое условие скрытия — в представлении и в таблице
  `TestReadMatchesView`.
- **Коды выхода** — пары «состояние — `end_code`» держит CHECK (R32); у `rejected` кода нет никогда: отказ неподходящему по
  возрасту и обычный обязаны выглядеть одинаково. Отозванное приглашение — `left` с `invite_revoked`, а не `removed`:
  `removed` закрыл бы человеку вход и в открытый матч.
- **Перечисления и числа** — `internal/rule/rule.go`, литералов в других местах нет. То, что повторяет база (типы, списки
  CHECK, границы, зазор поля), сверяет `rule_test.go`; сменилось число из CHECK — новая миграция в том же коммите.
- **Права ролей БД** — ветки matches в `platform/grants/grants.sql`, матрица — `TestMatchesGrants`. `DELETE FROM matches` есть у
  `api` и `worker` ради черновиков: база статус не проверяет, условие `status = 'draft'` — в запросе. `admin` меняет только
  столбцы отмены (и закрывает участие, места, вызовы); новый столбец в админском сценарии — строкой там же, иначе `42501`.
