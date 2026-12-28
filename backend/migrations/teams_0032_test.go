package migrations_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/testkit/dbtest"
)

// teamsVersion — 0032_teams.sql (спека teams §5.1–§5.3, план teams-1 R2): приведение заготовки 0004 (teams,
// team_slug_history, team_members, team_join_requests), team_invite_links, team_captain_consents, представления
// teams_read_*, флаг teams.
const teamsVersion = 32

// guard0032 и guardDown0032 — тексты предохранителей 0032 (план teams-1, R2).
const (
	guard0032     = "0032: в таблицах teams есть строки — приведение заготовки рассчитано на пустые (план teams-1, R2)"
	guardDown0032 = "0032 down: в таблицах teams есть строки — откат рассчитан на пустые (план teams-1, R2)"
)

// addTeam — допустимая активная команда схемы 0032 в Ставрополе (5x5, лимит 12); id — строкой.
func addTeam(t *testing.T, db *sql.DB, captain, name, slug string) string {
	t.Helper()
	return queryString(t, db, `INSERT INTO teams (id, city_id, name, display_name, slug, captain_id, primary_format,
		roster_limit, status, version, created_at, updated_at)
		SELECT gen_random_uuid(), c.id, $2, $2 || ' Ставрополь', $3, $1, '5x5', 12, 'active', 1, now(), now()
		  FROM cities c WHERE c.slug = 'stavropol' RETURNING id::text`, captain, name, slug)
}

// addMember — активное членство; id — строкой.
func addMember(t *testing.T, db *sql.DB, team, user string) string {
	t.Helper()
	return queryString(t, db, `INSERT INTO team_members (id, team_id, user_id, status, joined_at, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, 'active', now(), now(), now()) RETURNING id::text`, team, user)
}

// insertRequest — открытое обращение: заявка (source request, сообщение) или приглашение (invited_by, без source).
const insertRequest = `INSERT INTO team_join_requests (id, team_id, user_id, kind, message, status, source, invited_by,
	created_at, expires_at)
VALUES (gen_random_uuid(), $1, $2, $3::text::join_request_kind, CASE WHEN $3 = 'request' THEN 'Возьмите в команду' END,
	'pending', CASE WHEN $3 = 'request' THEN 'request' END, CASE WHEN $3 = 'invite' THEN nullif($4, '')::uuid END, now(),
	now() + interval '30 days')
RETURNING id::text`

func addRequest(t *testing.T, db *sql.DB, team, user, kind, captain string) string {
	t.Helper()
	return queryString(t, db, insertRequest, team, user, kind, captain)
}

// Предохранитель (R2): строка teams по схеме 0004 — понятный отказ текстом предохранителя (P0001), а не 23502 на
// ADD COLUMN version … NOT NULL и не 23514; версия остаётся 31, строка цела.
func TestTeamsMigrationGuard(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if err := migrateTo(t, db, pitchesNFKCVersion); err != nil {
		t.Fatalf("down до 0031: %v", err)
	}
	u := identityUser(t, db, "guard.teams@example.com", "guard_teams")
	execArgs(t, db, `INSERT INTO teams (city_id, name, display_name, slug, captain_id, primary_format, roster_limit)
		SELECT id, 'Быки', 'Быки Ставрополь', 'byki', $1, '5x5', 10 FROM cities WHERE slug = 'stavropol'`, u)
	err := migrateTo(t, db, teamsVersion)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "P0001" || pg.Message != guard0032 {
		t.Fatalf("ждали отказ предохранителя %q (P0001), получили: %v", guard0032, err)
	}
	if v := dbVersion(t, db); v != pitchesNFKCVersion {
		t.Fatalf("версия после отказа = %d", v)
	}
	if got := queryString(t, db, `SELECT name || ' ' || is_probationary::text FROM teams`); got != "Быки true" {
		t.Fatalf("строка 0004 тронута: %s", got)
	}
}

// CHECK 0032 (план teams-1, §5.1–§5.2, R12, R13): по строке на каждое правило — нарушение даёт 23514 с именем
// ограничения; каждое нарушение задевает ровно одно правило (пары «статус — поля» — по равенству на каждое поле).
func TestTeamsSchemaChecks(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	captain := identityUser(t, db, "checks.captain@example.com", "checks_captain")
	player := identityUser(t, db, "checks.player@example.com", "checks_player")
	team := addTeam(t, db, captain, "Быки", "stavropol-byki")
	member := addMember(t, db, team, player)
	request := addRequest(t, db, team, player, "request", "")
	other := identityUser(t, db, "checks.other@example.com", "checks_other")
	invite := addRequest(t, db, team, other, "invite", captain)

	for _, c := range []struct{ constraint, set string }{
		{"teams_name_len", `name = 'Б'`},
		{"teams_name_len", `name = repeat('б', 41)`},
		{"teams_description_len", `description = repeat('о', 301)`},
		{"teams_description_len", `description = ''`},
		{"teams_roster_by_format", `roster_limit = 13`},
		{"teams_roster_by_format", `roster_limit = 4`},
		{"teams_roster_by_format", `primary_format = '11x11', roster_limit = 10`},
		{"teams_roster_by_format", `primary_format = '11x11', roster_limit = 26`},
		{"teams_roster_by_format", `primary_format = '6x6', roster_limit = 15`},
		{"teams_roster_by_format", `primary_format = '7x7', roster_limit = 6`},
		{"teams_roster_by_format", `primary_format = '8x8', roster_limit = 19`},
		{"teams_roster_by_format", `primary_format = '9x9', roster_limit = 8`},
		{"teams_min_age_floor", `min_age = 0`},
		{"teams_min_age_floor", `min_age = 100`},
		{"teams_max_age", `max_age = 100`},
		{"teams_max_age", `max_age = 0`},
		{"teams_age_order", `min_age = 20, max_age = 18`},
		{"teams_colors", `colors = '{red,red}'`},
		{"teams_colors", `colors = '{red}'`},
		{"teams_colors", `colors = '{pink,red}'`},
		{"teams_colors", `colors = '{red,blue,green}'`},
		{"teams_colors", `colors = '{red,NULL}'`},
		{"teams_colors", `colors = '{{red},{blue}}'`},
		{"teams_colors", `colors = '[0:1]={red,blue}'`},
		{"teams_colors", `colors = '{}'`},
		{"teams_slug_format", `slug = 'Byki'`},
		{"teams_slug_format", `slug = 'byki--two'`},
		{"teams_slug_format", `slug = '-byki'`},
		{"teams_slug_format", `slug = repeat('b', 101)`},
		{"teams_version", `version = 0`},
		{"teams_status_paused", `status = 'paused'`},
		{"teams_status_paused", `pause_reason = 'captain_banned'`},
		{"teams_pause_reason", `status = 'paused', pause_reason = 'other'`},
		{"teams_away", `status = 'paused', pause_reason = 'captain_away'`},
		{"teams_status_archived", `status = 'archived', archived_at = now()`},
		{"teams_status_archived", `status = 'archived', archive_reason = 'disbanded'`},
		{"teams_status_archived", `archived_at = now()`},
		{"teams_status_archived", `archive_reason = 'disbanded'`},
		{"teams_archive_reason", `status = 'archived', archived_at = now(), archive_reason = 'other'`},
		{"teams_vice_not_captain", `vice_captain_id = captain_id`},
	} {
		t.Run(c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE teams SET `+c.set+` WHERE id = $1`, team)
		})
	}
	// допустимое: границы формата, цвета, slug 100, приостановка и архив с полями своего статуса
	for _, set := range []string{
		`roster_limit = 5`, `roster_limit = 12`, `primary_format = '11x11', roster_limit = 25`,
		`primary_format = '11x11', roster_limit = 11`, `colors = '{red,blue}'`, `colors = NULL`,
		`name = 'Бы', description = 'Двор у школы'`, `name = repeat('б', 40), description = repeat('о', 300)`,
		`min_age = 1, max_age = 99`, `min_age = NULL, max_age = NULL`, `slug = repeat('b', 100)`, `slug = 'stavropol-byki-2'`,
		`status = 'paused', pause_reason = 'captain_permit_revoked'`,
		`status = 'paused', pause_reason = 'captain_away', away_since = now()`,
		`status = 'active', pause_reason = NULL, away_since = NULL, slug = 'stavropol-byki'`,
	} {
		execArgs(t, db, `UPDATE teams SET `+set+` WHERE id = $1`, team)
	}

	for _, c := range []struct{ constraint, set string }{
		{"team_members_status", `status = 'pending', left_at = now(), leave_reason = 'self'`},
		{"team_members_left", `status = 'left', left_at = now()`},
		{"team_members_left", `status = 'left', leave_reason = 'self'`},
		{"team_members_left", `leave_reason = 'self'`},
		{"team_members_left", `left_at = now()`},
		{"team_members_removed", `status = 'removed', left_at = now(), leave_reason = 'removed'`},
		{"team_members_removed", `status = 'left', left_at = now(), leave_reason = 'removed', removed_by = user_id`},
		{"team_members_removed", `status = 'left', left_at = now(), leave_reason = 'removed'`},
		{"team_members_removed", `removed_by = user_id`},
		{"team_members_leave_reason", `status = 'left', left_at = now(), leave_reason = 'bored'`},
		{"team_members_shirt", `shirt_number = 0`},
		{"team_members_shirt", `shirt_number = 100`},
	} {
		t.Run(c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE team_members SET `+c.set+` WHERE id = $1`, member)
		})
	}
	wantArgsError(t, db, "23502", "", `UPDATE team_members SET joined_at = NULL WHERE id = $1`, member)
	for _, set := range []string{
		`shirt_number = 1`, `shirt_number = 99`, `status = 'left', left_at = now(), leave_reason = 'team_abandoned'`,
		`status = 'removed', left_at = now(), leave_reason = 'removed', removed_by = '` + captain + `'`,
	} {
		execArgs(t, db, `UPDATE team_members SET `+set+` WHERE id = $1`, member)
	}

	for _, c := range []struct{ row, constraint, set string }{
		{"request", "team_join_requests_source", `source = NULL`},
		{"request", "team_join_requests_source", `source = 'invite'`},
		{"invite", "team_join_requests_source", `source = 'link'`},
		{"request", "team_join_requests_invited_by", `invited_by = user_id`},
		{"invite", "team_join_requests_invited_by", `invited_by = NULL`},
		{"invite", "team_join_requests_message", `message = 'Приходи'`},
		{"request", "team_join_requests_message", `message = repeat('с', 201)`},
		{"request", "team_join_requests_message", `message = ''`},
		{"request", "team_join_requests_decided", `status = 'declined'`},
		{"request", "team_join_requests_decided", `decided_at = now()`},
		{"invite", "team_join_requests_decline_reason", `status = 'declined', decided_at = now(), decline_reason = 'other'`},
		{"request", "team_join_requests_decline_reason", `decline_reason = 'other'`},
		{"request", "team_join_requests_decline_reason", `status = 'withdrawn', decided_at = now(), decline_reason = 'other'`},
		{"request", "team_join_requests_decline_reason", `status = 'declined', decided_at = now(), decline_reason = 'rude'`},
		{"request", "team_join_requests_close_reason", `status = 'declined', decided_at = now(), close_reason = 'team_disbanded'`},
		{"request", "team_join_requests_close_reason", `status = 'cancelled', decided_at = now(), close_reason = 'moderator'`},
	} {
		id := map[string]string{"request": request, "invite": invite}[c.row]
		t.Run(c.row+" "+c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE team_join_requests SET `+c.set+` WHERE id = $1`, id)
		})
	}
	execArgs(t, db, `UPDATE team_join_requests SET source = 'link', message = NULL WHERE id = $1`, request)
	execArgs(t, db, `UPDATE team_join_requests SET message = repeat('с', 200) WHERE id = $1`, request)
	execArgs(t, db, `UPDATE team_join_requests SET status = 'declined', decided_at = now(), decided_by = $2,
		decline_reason = 'roster_full' WHERE id = $1`, request, captain)
	execArgs(t, db, `UPDATE team_join_requests SET status = 'cancelled', decided_at = now(),
		close_reason = 'account_deleted' WHERE id = $1`, invite)

	const link = `INSERT INTO team_invite_links (team_id, code_hash, code_enc, key_id, mode, created_by, created_at,
		expires_at) VALUES ($1, $2, '\x01', 'k1', $3, $4, now(), now() + interval '30 days')`
	wantArgsError(t, db, "23514", "team_invite_links_code_hash_len", link, team, make([]byte, 31), "request", captain)
	wantArgsError(t, db, "23514", "team_invite_links_mode", link, team, make([]byte, 32), "open", captain)
	execArgs(t, db, link, team, make([]byte, 32), "direct", captain)

	const consent = `INSERT INTO team_captain_consents (id, team_id, user_id, visible, text_version, source, locale,
		created_at) VALUES (gen_random_uuid(), $1, $2, true, $3, $4, $5, now())`
	for _, c := range []struct {
		constraint, version, source, locale string
	}{
		{"team_captain_consents_text_version", "", "create", "ru"},
		{"team_captain_consents_text_version", strings.Repeat("v", 65), "create", "ru"},
		{"team_captain_consents_source", "v1", "import", "ru"},
		{"team_captain_consents_locale", "v1", "create", "RU"},
		{"team_captain_consents_locale", "v1", "create", "rus"},
	} {
		wantArgsError(t, db, "23514", c.constraint, consent, team, captain, c.version, c.source, c.locale)
	}
	for _, source := range []string{"create", "settings", "transfer", "claim", "city_change"} {
		execArgs(t, db, consent, team, captain, strings.Repeat("v", 64), source, "en")
	}

	wantArgsError(t, db, "23514", "team_slug_history_slug_format",
		`INSERT INTO team_slug_history (slug, team_id, created_at) VALUES ('Byki', $1, now())`, team)
	execArgs(t, db, `INSERT INTO team_slug_history (slug, team_id, created_at) VALUES ('stavropol-byki', $1, now())`, team)
}

// Уникальность (спека §3.3, Р53, Р55): имя в городе — по NFKC-ключу среди неархивных; одна неархивная команда капитана
// в городе (приостановленная тоже); одно активное членство пары; одно открытое обращение пары (заявка и приглашение
// вместе); номер у активных.
func TestTeamsUniqueness(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	users := make([]string, 6)
	for i := range users {
		users[i] = identityUser(t, db, fmt.Sprintf("uniq%d@example.com", i), fmt.Sprintf("uniq_%d", i))
	}
	insertTeam := `INSERT INTO teams (id, city_id, name, display_name, slug, captain_id, primary_format, roster_limit,
		status, version, created_at, updated_at)
		SELECT gen_random_uuid(), c.id, $2, $2, $3, $1, '5x5', 12, 'active', 1, now(), now()
		  FROM cities c WHERE c.slug = 'stavropol'`
	byki := addTeam(t, db, users[0], "Быки", "stavropol-byki")
	addTeam(t, db, users[1], "Byki", "stavropol-byki-latin")
	addTeam(t, db, users[3], "Бык1", "stavropol-byk1")
	// «Ｂｙｋｉ» ловит и unaccent внутри normalize_text; NFKC-копию ключа отличает «①»: без NFKC знак выпадает («бык»), с ней — «бык1»
	for i, name := range []string{"БЫКИ", "Быkи", "Ｂｙｋｉ", "быки", "Бык①"} {
		t.Run("name "+name, func(t *testing.T) {
			wantArgsError(t, db, "23505", "teams_city_name_key", insertTeam, users[2], name, fmt.Sprintf("dup-%d", i))
		})
	}
	// архивная не держит имя
	execArgs(t, db, `UPDATE teams SET status = 'archived', archived_at = now(), archive_reason = 'disbanded' WHERE id = $1`, byki)
	second := addTeam(t, db, users[2], "Быки", "stavropol-byki-2")

	// капитан: вторая неархивная команда в городе — нет; при приостановленной captain_permit_revoked — тоже нет
	wantArgsError(t, db, "23505", "teams_one_per_captain_per_city", insertTeam, users[2], "Орлы", "stavropol-orly")
	execArgs(t, db, `UPDATE teams SET status = 'paused', pause_reason = 'captain_permit_revoked' WHERE id = $1`, second)
	wantArgsError(t, db, "23505", "teams_one_per_captain_per_city", insertTeam, users[2], "Орлы", "stavropol-orly")
	// архивная место капитана не держит
	addTeam(t, db, users[0], "Орлы", "stavropol-orly")

	// членство пары
	m := addMember(t, db, second, users[3])
	wantArgsError(t, db, "23505", "team_members_active_key", `INSERT INTO team_members (id, team_id, user_id, status,
		joined_at, created_at, updated_at) VALUES (gen_random_uuid(), $1, $2, 'active', now(), now(), now())`, second, users[3])
	execArgs(t, db, `UPDATE team_members SET status = 'left', left_at = now(), leave_reason = 'self' WHERE id = $1`, m)
	addMember(t, db, second, users[3])

	// номер у двух активных
	m4 := addMember(t, db, second, users[4])
	execArgs(t, db, `UPDATE team_members SET shirt_number = 7 WHERE team_id = $1 AND user_id = $2 AND status = 'active'`,
		second, users[3])
	wantArgsError(t, db, "23505", "team_members_shirt_key", `UPDATE team_members SET shirt_number = 7 WHERE id = $1`, m4)

	// открытые заявка и приглашение пары — одно; после declined — новое проходит
	r := addRequest(t, db, second, users[5], "request", "")
	wantArgsError(t, db, "23505", "team_join_requests_open_key", insertRequest, second, users[5], "invite", users[2])
	execArgs(t, db, `UPDATE team_join_requests SET status = 'declined', decided_at = now() WHERE id = $1`, r)
	addRequest(t, db, second, users[5], "invite", users[2])
}

// teamsSnapshotSQL — форма таблиц teams и всего, что на них ссылается: колонки (тип, NULL, умолчание, выражение),
// ограничения (и FK на них из 0006–0008), индексы, триггеры, перечисления, объекты team*, строка флага teams.
const teamsSnapshotSQL = `
SELECT 'col ' || table_name || '.' || column_name || ' ' || udt_name || ' ' || is_nullable || ' '
       || coalesce(column_default, '-') || ' ' || coalesce(generation_expression, '-')
  FROM information_schema.columns
 WHERE table_schema = 'public' AND table_name IN ('teams', 'team_slug_history', 'team_members', 'team_join_requests',
       'team_invite_links', 'team_captain_consents', 'teams_read_teams', 'teams_read_members')
UNION ALL
SELECT 'con ' || conrelid::regclass::text || ' ' || conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint
 WHERE conrelid::regclass::text IN ('teams', 'team_slug_history', 'team_members', 'team_join_requests')
    OR confrelid::regclass::text IN ('teams', 'team_slug_history', 'team_members', 'team_join_requests')
UNION ALL
SELECT 'idx ' || indexdef FROM pg_indexes
 WHERE schemaname = 'public' AND tablename IN ('teams', 'team_slug_history', 'team_members', 'team_join_requests')
UNION ALL
SELECT 'trg ' || tgrelid::regclass::text || ' ' || tgname FROM pg_trigger
 WHERE tgrelid::regclass::text IN ('teams', 'team_slug_history', 'team_members', 'team_join_requests')
   AND NOT tgisinternal
UNION ALL
SELECT 'type ' || t.typname || ' ' || string_agg(e.enumlabel, ',' ORDER BY e.enumsortorder)
  FROM pg_type t JOIN pg_enum e ON e.enumtypid = t.oid
 WHERE t.typname IN ('match_format', 'team_status', 'membership_status', 'join_request_kind', 'application_status',
       'team_request_status')
 GROUP BY t.typname
UNION ALL
SELECT 'rel ' || c.relkind::text || ' ' || c.relname FROM pg_class c
 WHERE c.relnamespace = 'public'::regnamespace AND c.relname LIKE 'team%' AND c.relkind IN ('r', 'v')
UNION ALL
SELECT 'flag ' || key || ' ' || enabled_globally::text || ' ' || enabled_city_ids::text || ' ' || version::text
  FROM feature_flags WHERE key = 'teams'
ORDER BY 1`

// Откат (R2): на пустых таблицах — схема 0031 в точности (снимок базы, собранной накатом только до 0031, —
// с точностью до порядка колонок): колонки, типы, умолчания, триггеры, индексы с deleted_at, каскадные FK 0004; флаг
// teams есть после наката и нет после отката; повторный накат — та же схема. Со строкой — отказ предохранителя.
func TestTeamsMigrationDown(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	// снимок 0032: последующие миграции (0034 — captaincy_transfers, team_captaincy_claims) меняют объекты team*
	if err := migrateTo(t, db, teamsVersion); err != nil {
		t.Fatalf("down до 0032: %v", err)
	}
	up := snapshotOf(t, db, teamsSnapshotSQL)
	if !slices.Contains(up, "flag teams true {} 1") {
		t.Fatalf("после наката нет флага teams: %q", up)
	}
	// эталон 0031: база, которой 0032 не касалась никогда
	if err := migrateTo(t, db, 0); err != nil {
		t.Fatalf("down до 0: %v", err)
	}
	if err := migrateTo(t, db, pitchesNFKCVersion); err != nil {
		t.Fatalf("up до 0031: %v", err)
	}
	before := snapshotOf(t, db, teamsSnapshotSQL)
	for _, want := range []string{
		"col teams.is_probationary bool NO true -", "col teams.deleted_at timestamptz YES - -",
		"col teams.colors jsonb YES - -", "col teams.id uuid NO gen_random_uuid() -",
		"col teams.status team_status NO 'active'::team_status -", "col team_members.remove_reason text YES - -",
		"col team_join_requests.status application_status NO 'pending'::application_status -",
		"trg teams teams_updated_at", "trg team_members team_members_updated_at",
		"idx CREATE INDEX teams_city_idx ON public.teams USING btree (city_id) WHERE (deleted_at IS NULL)",
	} {
		if !slices.Contains(before, want) {
			t.Errorf("в эталоне 0031 нет %q", want)
		}
	}
	if err := migrateTo(t, db, teamsVersion); err != nil {
		t.Fatalf("up 0032: %v", err)
	}
	if again := snapshotOf(t, db, teamsSnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("накат на эталоне дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}
	if err := migrateTo(t, db, pitchesNFKCVersion); err != nil {
		t.Fatalf("down 0032 на пустой: %v", err)
	}
	if after := snapshotOf(t, db, teamsSnapshotSQL); !slices.Equal(after, before) {
		t.Fatalf("откат 0032 дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(after, before), missingFrom(before, after))
	}
	if err := migrateTo(t, db, teamsVersion); err != nil {
		t.Fatalf("up 0032 снова: %v", err)
	}
	if again := snapshotOf(t, db, teamsSnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("повторный накат дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}

	// со строкой — отказ до изменений
	u := identityUser(t, db, "down.teams@example.com", "down_teams")
	addTeam(t, db, u, "Быки", "stavropol-byki")
	err := migrateTo(t, db, pitchesNFKCVersion)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "P0001" || pg.Message != guardDown0032 {
		t.Fatalf("ждали отказ отката %q (P0001), получили: %v", guardDown0032, err)
	}
	if v := dbVersion(t, db); v != teamsVersion {
		t.Fatalf("версия после отказа отката = %d", v)
	}
}

// Триггеров set_updated_at на teams и team_members нет (§5.1): updated_at — из clock.Clock параметром.
func TestTeamsNoTriggers(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if got := queryString(t, db, `SELECT count(*)::text FROM pg_trigger
		WHERE tgrelid IN ('teams'::regclass, 'team_members'::regclass) AND NOT tgisinternal`); got != "0" {
		t.Fatalf("триггеров на teams и team_members: %s", got)
	}
}

// explain — план запроса q текстом (строки EXPLAIN через перевод строки) в транзакции tx.
func explain(t *testing.T, tx *sql.Tx, q string) string {
	t.Helper()
	rows, err := tx.QueryContext(context.Background(), `EXPLAIN `+q)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer func() { _ = rows.Close() }()
	var plan []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, line)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(plan, "\n")
}

// Обращения не удаляются (надгробия), поэтому запросы по закрытым обращениям идут по индексу, а не сканом всей
// таблицы: LastDeclinedAt (под замком команды), страницы обращений команды и игрока с закрытым статусом,
// ClearAccountMessages. Предикаты и порядок — как в teams/queries; при enable_seqscan = off планировщик берёт индекс,
// если тот годится, — Seq Scan значит, что годного нет. Дубля team_members_user_idx (0004) нет.
func TestTeamsRequestIndexes(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatal(err)
	}
	const team, user = `'00000000-0000-0000-0000-000000000001'`, `'00000000-0000-0000-0000-000000000002'`
	// cond — с какой колонки должен начинаться поиск по индексу (полный проход индекса без условия — тоже скан)
	// (одно условие — в одних скобках, несколько — каждое в своих)
	byTeam := []string{"Index Cond: (team_id = ", "Index Cond: ((team_id = "}
	byUser := []string{"Index Cond: (user_id = ", "Index Cond: ((user_id = "}
	for name, c := range map[string]struct {
		q    string
		cond []string
	}{
		"LastDeclinedAt": {`SELECT decided_at FROM team_join_requests WHERE team_id = ` + team + ` AND user_id = ` + user +
			` AND kind = 'invite' AND status = 'declined' ORDER BY decided_at DESC LIMIT 1`, slices.Concat(byUser, byTeam)},
		"TeamRequestPage": {`SELECT id, created_at FROM team_join_requests WHERE team_id = ` + team +
			` AND kind = 'request' AND status = 'declined' ORDER BY created_at DESC, id DESC LIMIT 21`, byTeam},
		"MyRequestPage": {`SELECT id, created_at FROM team_join_requests WHERE user_id = ` + user +
			` AND kind = 'invite' ORDER BY created_at DESC, id DESC LIMIT 21`, byUser},
		"ClearAccountMessages": {`UPDATE team_join_requests SET message = NULL WHERE user_id = ` + user +
			` AND message IS NOT NULL`, byUser},
	} {
		p := explain(t, tx, c.q)
		if strings.Contains(p, "Seq Scan on team_join_requests") ||
			!slices.ContainsFunc(c.cond, func(s string) bool { return strings.Contains(p, s) }) {
			t.Errorf("%s — нет поиска по индексу (%q):\n%s", name, c.cond, p)
		}
	}
	if got := queryString(t, db, `SELECT count(*)::text FROM pg_indexes
		WHERE tablename = 'team_members' AND indexname = 'team_members_user_active_idx'`); got != "0" {
		t.Errorf("дубль team_members_user_idx (0004) остался: %s", got)
	}
}

// Представления (§10.3, R9): active_count — активные не скрытые (период удаления места не держит; отмена — снова
// считается); teams_read_members отдаёт и историю (left).
func TestTeamsReadViews(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	captain := identityUser(t, db, "views.captain@example.com", "views_captain")
	a := identityUser(t, db, "views.a@example.com", "views_a")
	b := identityUser(t, db, "views.b@example.com", "views_b")
	c := identityUser(t, db, "views.c@example.com", "views_c")
	team := addTeam(t, db, captain, "Быки", "stavropol-byki")
	addMember(t, db, team, captain)
	addMember(t, db, team, a)
	addMember(t, db, team, b)
	left := addMember(t, db, team, c)
	execArgs(t, db, `UPDATE team_members SET status = 'left', left_at = now(), leave_reason = 'self' WHERE id = $1`, left)
	count := func() string {
		t.Helper()
		return queryString(t, db, `SELECT active_count::text FROM teams_read_teams WHERE team_id = $1`, team)
	}
	if got := count(); got != "3" {
		t.Fatalf("active_count = %s, ждали 3", got)
	}
	execArgs(t, db, `UPDATE users SET status = 'pending_deletion', status_before_deletion = 'active',
		deletion_requested_at = now(), purge_at = now() + interval '30 days' WHERE id = $1`, b)
	if got := count(); got != "2" {
		t.Fatalf("active_count со скрытым = %s, ждали 2", got)
	}
	execArgs(t, db, `UPDATE users SET status = 'active', status_before_deletion = NULL, deletion_requested_at = NULL,
		purge_at = NULL WHERE id = $1`, b)
	if got := count(); got != "3" {
		t.Fatalf("active_count после отмены удаления = %s, ждали 3", got)
	}
	if got := queryString(t, db, `SELECT string_agg(status::text || ' ' || coalesce(leave_reason, '-'), ',' ORDER BY status)
		FROM teams_read_members WHERE team_id = $1`, team); got != "active -,active -,active -,left self" {
		t.Fatalf("teams_read_members: %s", got)
	}
	if got := queryString(t, db, `SELECT status::text || ' ' || captain_id::text || ' ' || roster_limit::text || ' '
		|| primary_format::text FROM teams_read_teams WHERE team_id = $1`, team); got != "active "+captain+" 12 5x5" {
		t.Fatalf("teams_read_teams: %s", got)
	}
}

// Отложенный FK истории slug (Р57, ревью плана m1): сценарий сперва занимает slug строкой истории, затем вставляет
// команду с ним — в одной транзакции коммит проходит; строка истории без команды к коммиту — 23503.
func TestTeamsSlugDeferredFK(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	captain := identityUser(t, db, "slug.captain@example.com", "slug_captain")
	id := queryString(t, db, `SELECT gen_random_uuid()::text`)
	if err := inTx(t, db,
		ex(`INSERT INTO team_slug_history (slug, team_id, created_at) VALUES ('stavropol-byki', $1, now())
			ON CONFLICT DO NOTHING`, id),
		ex(`INSERT INTO teams (id, city_id, name, display_name, slug, captain_id, primary_format, roster_limit, status,
			version, created_at, updated_at)
			SELECT $1, c.id, 'Быки', 'Быки Ставрополь', 'stavropol-byki', $2, '5x5', 12, 'active', 1, now(), now()
			  FROM cities c WHERE c.slug = 'stavropol'`, id, captain),
	); err != nil {
		t.Fatalf("история, затем команда: %v", err)
	}
	err := inTx(t, db, ex(`INSERT INTO team_slug_history (slug, team_id, created_at) VALUES ('stavropol-orly',
		gen_random_uuid(), now())`))
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23503" || pg.ConstraintName != "team_slug_history_team_id_fkey" {
		t.Fatalf("история без команды: ждали 23503 на COMMIT, получили: %v", err)
	}
	if got := queryString(t, db, `SELECT count(*)::text FROM team_slug_history`); got != "1" {
		t.Fatalf("строк истории: %s", got)
	}
}
