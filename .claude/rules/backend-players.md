---
paths:
  - "backend/internal/players/**"
---

# Модуль players (профиль игрока, карточка, публичность)

Спека — `docs/superpowers/specs/2026-12-01-players-design.md`; решения плана (R1–R10) и общие ограничения —
`docs/superpowers/plans/2026-12-01-players.md`. Задачи плана дополняют этот файл своими разделами.

- **Владение (спека §5, `archtest.Schema`).** Таблицы `player_profiles` и `player_public_consents` пишет только
  `players`; соседи читают позиции, уровень и `is_public` только через `players_read_profiles` (без свободного текста и
  роста). Чужое `players` читает только из представлений владельцев: `identity_read_users` (`status`, `hidden`,
  `adult`, `age_years`, ник), `geo_read_city_settings`; ник ссылки — `identity.ResolveNickname` (транзакция вызывающего,
  удалённый — `ok=false`). Права ролей БД — ветка players в `platform/grants/grants.sql` (§5.3): `api` — профиль без
  `DELETE`, журнал согласий только дописывается; `worker` — `SELECT, DELETE` (анонимизация, сверка); `admin` — чтение и
  колоночный `UPDATE (display_name, favourite_club, motto, version, updated_at)`. Новое право записи — веткой там же и
  случаем в `grants_test.go` (`TestPlayersGrants`).
- **Публичность — одно правило в представлении.** `is_public` = согласие (`public_since`) ∧ `adult` ∧ не скрыт ∧ не
  `banned` ∧ глобальный флаг `players_public_profiles` (нет строки — `false`) — только `players_read_profiles`
  (`0029`); сервис читает `is_public` оттуда, своей копии условий в Go и SQL модуля нет. «Публичен по согласию, но не
  действует» (`visibility.public = true`, `effective = false`) — `public_since IS NOT NULL` при `is_public = false`.
  Публичный профиль всегда заполнен — CHECK `player_profiles_public_complete`.
- **Единый 404.** Нет игрока, скрыт, не публичен, несовершеннолетний, удалён, забанен (в админке — и без города, и чужой
  город модератора) — один ответ `404 players.not_found` без различимых признаков: то же тело и заголовки, та же работа
  с базой на каждой ветке (без дополнительных запросов в одной из них — время ответа не выдаёт причину).
- **ПД (спека §1.4, §9).** Дата рождения — никогда наружу; возраст — числом лет из `identity_read_users.age_years`, в
  чужой и публичной карточке только при `show_age` (публичной — ещё и `age` в `public_fields`), у себя — всегда.
  Значения полей профиля — не в событиях, не в аудите, не в логах: в событиях и аудите — имена полей и причина. Журнал
  согласий — без IP и UA, наружу — только дата последнего согласия.
- **Порядок `preferred_times`** — порядок сетки (значений типа `play_time`: `weekday_morning … weekend_evening`); сервис
  нормализует при записи (домен сравнивает массивы с учётом порядка, `changedFields`). «Не указано» — пустой массив, не
  `NULL`. Новое значение `play_time` — строка и в CHECK `player_profiles_times_distinct` (`0029`).
- **Профиль пишется в одной транзакции** ручки с `Idempotency-Key`: заготовка `INSERT … ON CONFLICT DO NOTHING`, затем
  `SELECT … FOR UPDATE`, слияние и проверка слитого, запись с `version + 1`; журнал согласий, событие и аудит — в той же
  транзакции. Нарушение CHECK (`23514`) переводится в `422 validation.failed`, не `500`.
