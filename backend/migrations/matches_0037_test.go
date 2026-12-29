package migrations_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/testkit/dbtest"
)

// matchesVersion — 0037_matches.sql (спека matches §5, §10.3; план matches-1, Task 2): приведение matches, места и
// участие заново, вратари, вызовы, представления matches_read_*, флаг matches.
const matchesVersion = 37

// guard0037 и guardDown0037 — тексты предохранителей 0037 (план matches-1, R2).
const (
	guard0037     = "0037: в таблицах matches есть строки — приведение рассчитано на пустые (план matches-1, R2)"
	guardDown0037 = "0037 down: в таблицах matches есть строки — откат рассчитан на пустые (план matches-1, R2)"
)

// insertMatch — допустимый опубликованный открытый сбор 5x5 с запасом 2 схемы 0037; старт — $5.
const insertMatch = `INSERT INTO matches (id, slug, city_id, pitch_id, type, visibility, status, format, home_team_id,
	starts_at, ends_at, blocks_pitch, is_minor, is_free, gk_rotation, bench_per_side, bench_pays, min_players, created_by,
	reschedule_count, quorum_check, quorum_warned_stage, version, edit_version, schedule_version, published_at, created_at,
	updated_at)
SELECT gen_random_uuid(), $1, p.city_id, p.id, 'pickup', 'public', 'scheduled', '5x5', $3, $5::timestamptz,
	$5::timestamptz + interval '1 hour', true, false, true, false, 2, true, 8, $4, 0, true, 0, 1, 1, 1, now(), now(), now()
  FROM pitches p WHERE p.id = $2
RETURNING id::text`

// matchWorld — игроки, две команды, опубликованное поле и один матч.
type matchWorld struct {
	captain, player, rival string
	home, away, pitch      string
	match                  string
}

const matchStart = "2027-01-15 17:00:00+00"

func newMatchWorld(t *testing.T, db *sql.DB) matchWorld {
	t.Helper()
	w := matchWorld{
		captain: identityUser(t, db, "match.captain@example.com", "match_captain"),
		player:  identityUser(t, db, "match.player@example.com", "match_player"),
		rival:   identityUser(t, db, "match.rival@example.com", "match_rival"),
	}
	w.home = addTeam(t, db, w.captain, "Быки", "stavropol-byki")
	w.away = addTeam(t, db, w.rival, "Орлы", "stavropol-orly")
	w.pitch = addPitch(t, db, w.captain, validPitch("published", "", true))
	w.match = queryString(t, db, insertMatch, "abcde12345", w.pitch, w.home, w.captain, matchStart)
	return w
}

// insertParticipant — строка участия: $3 — состояние, $4 — сторона; прочие поля — по состоянию.
const insertParticipant = `INSERT INTO match_participants (match_id, user_id, state, side, source, queued_at, offer_no,
	offer_expires_at, confirmed_at, ended_at, end_code, closed_from, refilled_before_start, brings_ball, brings_bibs)
VALUES ($1, $2, $3::text::match_participant_state, $4::text::match_side, 'join',
	CASE WHEN $3 IN ('requested', 'waitlist', 'offered') THEN now() END, 0,
	CASE WHEN $3 = 'offered' THEN now() + interval '30 minutes' END, CASE WHEN $3 = 'confirmed' THEN now() END,
	CASE WHEN $3 IN ('left', 'declined', 'rejected', 'removed', 'closed') THEN now() END,
	CASE $3 WHEN 'left' THEN 'self' WHEN 'declined' THEN 'self' WHEN 'removed' THEN 'rules' WHEN 'closed' THEN 'match_started' END,
	CASE WHEN $3 = 'closed' THEN 'waitlist'::match_participant_state END, false, false, false)`

const insertSlot = `INSERT INTO match_slots (match_id, side, slot_no, is_bench, position, user_id, held_until)
VALUES ($1, $2::text::match_side, $3, $4, 'ANY', $5, $6::timestamptz)`

func wantGuard(t *testing.T, err error, want string) {
	t.Helper()
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "P0001" || pg.Message != want {
		t.Fatalf("ждали отказ предохранителя %q (P0001), получили: %v", want, err)
	}
}

// Предохранитель (R2): строка по схеме 0006 — понятный отказ, версия остаётся 36, строка цела. challenges проверяется
// отдельно: на matches она не опирается, и без предохранителя миграция удалила бы её молча.
func TestMatchesMigrationGuard(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, insert, left string }{
		{"matches", `INSERT INTO matches (city_id, pitch_id, type, format, home_team_id, starts_at, ends_at, is_free, slots_total,
			created_by) SELECT p.city_id, p.id, 'pickup', '5x5', $1, now(), now() + interval '1 hour', true, 10, $2
			FROM pitches p`, `SELECT count(*)::text || ' ' || min(slots_total)::text FROM matches`},
		{"challenges", `INSERT INTO challenges (city_id, team_id, format, window_from, window_to, expires_at)
			SELECT city_id, id, '5x5', now(), now() + interval '10 hours', now() FROM teams WHERE id = $1 AND captain_id = $2`,
			`SELECT count(*)::text || ' 10' FROM challenges`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			db := dbtest.New(t)
			if err := migrateTo(t, db, teamsReadMatchesVersion); err != nil {
				t.Fatalf("down до 0036: %v", err)
			}
			u := identityUser(t, db, "guard.matches@example.com", "guard_matches")
			team := addTeam(t, db, u, "Быки", "stavropol-byki")
			addPitch(t, db, u, validPitch("published", "", true))
			execArgs(t, db, c.insert, team, u)
			wantGuard(t, migrateTo(t, db, matchesVersion), guard0037)
			if v := dbVersion(t, db); v != teamsReadMatchesVersion {
				t.Fatalf("версия после отказа = %d", v)
			}
			if got := queryString(t, db, c.left); got != "1 10" {
				t.Fatalf("строка 0006 тронута: %s", got)
			}
		})
	}
}

// matchesFKSQL — таблицы, которые ссылаются на matches (кроме таблиц самого приведения), и действие при удалении.
const matchesFKSQL = `SELECT conrelid::regclass::text || ' ' || conname || ' ' || pg_get_constraintdef(oid)
  FROM pg_constraint WHERE contype = 'f' AND confrelid = 'matches'::regclass
   AND conrelid::regclass::text IN ('competitions', 'match_comments', 'match_events', 'match_ratings', 'match_reports',
       'match_votes', 'payment_notes', 'position_reservations', 'predictions')
 ORDER BY 1`

// Откат 0037, 0036 и 0035 на пустых таблицах возвращает схемы 0036, 0035 и 0034 в точности (эталон — база, собранная
// накатом снизу и 0037 не видевшая); повторный накат даёт ту же схему; FK чужих таблиц на matches целы на каждой версии.
// Со строкой матча — отказ предохранителя отката.
func TestMatchesMigrationDown(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if err := migrateTo(t, db, 0); err != nil {
		t.Fatalf("down до 0: %v", err)
	}
	snaps := map[int64][]string{}
	var fks []string
	for v := int64(teamsCaptaincyVersion); v <= matchesVersion; v++ {
		if err := migrateTo(t, db, v); err != nil {
			t.Fatalf("up до %d: %v", v, err)
		}
		snaps[v] = snapshotOf(t, db, identitySnapshotSQL)
		got := queryStrings(t, db, matchesFKSQL)
		if fks == nil {
			fks = got
		}
		if len(got) != 8 || !slices.Equal(got, fks) {
			t.Fatalf("FK на matches на версии %d:\n%q\nбыло:\n%q", v, got, fks)
		}
	}
	for _, want := range []string{
		"col matches.slots_total smallint not null", "col matches.id uuid not null default gen_random_uuid()",
		"trg matches matches_updated_at", "type rsvp_status invited,requested,confirmed,declined,waitlist,kicked",
		"rel r challenges",
	} {
		if !slices.Contains(snaps[teamsReadMatchesVersion], want) {
			t.Errorf("в эталоне 0036 нет %q", want)
		}
	}
	for _, s := range snaps[matchesVersion] {
		for _, table := range []string{"matches.", "match_slots.", "match_participants.", "match_goalkeepers.", "match_challenges.",
			"match_challenge_responses."} {
			if strings.HasPrefix(s, "col "+table) && strings.Contains(s, " default ") &&
				s != "col match_participants.self_confirmed boolean not null default false" &&
				s != "col match_participants.was_late boolean not null default false" {
				t.Errorf("умолчание в таблице модуля: %q", s)
			}
		}
	}
	wantSnap := func(v int64) {
		t.Helper()
		if err := migrateTo(t, db, v); err != nil {
			t.Fatalf("до %d: %v", v, err)
		}
		if got := snapshotOf(t, db, identitySnapshotSQL); !slices.Equal(got, snaps[v]) {
			t.Fatalf("схема %d другая:\nлишнее: %q\nпропало: %q", v, missingFrom(got, snaps[v]), missingFrom(snaps[v], got))
		}
	}
	for _, v := range []int64{teamsReadMatchesVersion, identityAgeOnVersion, teamsCaptaincyVersion, matchesVersion} {
		wantSnap(v)
	}

	t.Run("со строкой", func(t *testing.T) {
		newMatchWorld(t, db)
		wantGuard(t, migrateTo(t, db, teamsReadMatchesVersion), guardDown0037)
		if v := dbVersion(t, db); v != matchesVersion {
			t.Fatalf("версия после отказа отката = %d", v)
		}
	})
}

// Флаги (R20, И4): matches заведён выключенным, match_comments выключен с ростом версии; откат возвращает прежнее.
func TestMatchesFlags(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	const flags = `SELECT string_agg(key || ' ' || enabled_globally::text || ' ' || enabled_city_ids::text || ' '
		|| version::text, ', ' ORDER BY key) FROM feature_flags WHERE key IN ('matches', 'match_comments')`
	if got := queryString(t, db, flags); got != "match_comments false {} 2, matches false {} 1" {
		t.Fatalf("после up: %s", got)
	}
	if err := migrateTo(t, db, teamsReadMatchesVersion); err != nil {
		t.Fatal(err)
	}
	if got := queryString(t, db, flags); got != "match_comments true {} 3" {
		t.Fatalf("после down: %s", got)
	}
}

// CHECK 0037: по строке на правило — 23514 с именем ограничения, нарушение задевает ровно одно правило. Затем
// допустимые сочетания, в том числе на границах.
func TestMatchesChecks(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	w := newMatchWorld(t, db)

	const (
		cancelled   = `status = 'cancelled', cancelled_at = now(), cancel_code = 'not_enough_players', cancel_source = 'system'`
		byModerator = `status = 'cancelled', cancelled_at = now(), cancel_code = 'fake', cancel_source = 'moderator'`
		byCaptain   = `status = 'cancelled', cancelled_at = now(), cancel_source = 'captain', cancelled_by_user_id = created_by, cancel_code = `
		moderated   = `status = 'cancelled', cancelled_at = now(), cancel_source = 'moderator', cancelled_by_staff_id = gen_random_uuid(),
			cancelled_by_staff_label = 'Мария К.', cancel_code = `
		bySystem = `status = 'cancelled', cancelled_at = now(), cancel_source = 'system', cancel_code = `
		friendly = `type = 'friendly', away_team_id = (SELECT id FROM teams WHERE slug = 'stavropol-orly')`
		known    = `is_free = false, currency = 'RUB', rent_total_minor = `
	)
	type check struct{ constraint, set string }
	refuse := func(table, where string, args []any, cases []check) {
		for _, c := range cases {
			t.Run(c.constraint+" "+c.set, func(t *testing.T) {
				query := `UPDATE ` + table + ` SET ` + c.set + ` WHERE ` + where
				wantPg(t, rolledBack(t, db, func(_ context.Context, tx *sql.Tx) error { return ex(query, args...)(tx) }), "23514",
					c.constraint, query)
			})
		}
	}
	accept := func(table, where string, args []any, sets []string) {
		for _, set := range sets {
			t.Run("можно "+set, func(t *testing.T) {
				if err := rolledBack(t, db, func(_ context.Context, tx *sql.Tx) error {
					return ex(`UPDATE `+table+` SET `+set+` WHERE `+where, args...)(tx)
				}); err != nil {
					t.Fatal(err)
				}
			})
		}
	}

	match := []any{w.match}
	refuse("matches", "id = $1", match, []check{
		{"matches_slug_format", `slug = 'abcde1234'`},
		{"matches_slug_format", `slug = 'abcde123456'`},
		{"matches_slug_format", `slug = 'ABCDE12345'`},
		{"matches_slug_format", `slug = E'abcde12345\n'`},
		{"matches_bench_per_side", `bench_per_side = -1`},
		{"matches_bench_per_side", `bench_per_side = 6`},
		{"matches_min_players", `min_players = 1`},
		{"matches_min_players", `min_players = 15`},
		{"matches_min_players", `bench_per_side = 0, min_players = 11`},
		{"matches_min_players", `format = '11x11', bench_per_side = 5, min_players = 33`},
		{"matches_skill_order", `min_skill = 'amateur', max_skill = 'novice_plus'`},
		{"matches_rent_max", known + `1000000000001`},
		{"matches_rent_non_negative", known + `-1`},
		{"matches_price_currency", `is_free = false, rent_total_minor = 100`},
		{"matches_price_currency", `currency = 'RUB'`},
		{"matches_free_no_price", `currency = 'RUB', rent_total_minor = 100`},
		{"matches_away_rent", known + `101, away_rent_minor = 0`},
		{"matches_away_rent", friendly + `, ` + known + `101, away_rent_minor = 51`},
		{"matches_away_rent", friendly + `, ` + known + `101, away_rent_minor = -1`},
		{"matches_away_rent", friendly + `, is_free = false, away_rent_minor = 0`},
		{"matches_friendly_has_away", `type = 'friendly'`},
		{"matches_friendly_has_away", `away_team_id = (SELECT id FROM teams WHERE slug = 'stavropol-orly')`},
		{"matches_teams_differ", `type = 'friendly', away_team_id = home_team_id`},
		{"matches_description_len", `description = ''`},
		{"matches_description_len", `description = repeat('о', 501)`},
		{"matches_quorum_warned_stage", `quorum_warned_stage = 3`},
		{"matches_quorum_warned_stage", `quorum_warned_stage = -1`},
		{"matches_versions", `version = 0`},
		{"matches_versions", `edit_version = 0`},
		{"matches_versions", `schedule_version = -1`},
		{"matches_published", `published_at = NULL`},
		{"matches_published", `status = 'draft'`},
		{"matches_cancelled_code", `status = 'cancelled', cancelled_at = now(), cancel_source = 'system'`},
		{"matches_cancelled_code", `cancel_code = 'weather'`},
		{"matches_cancelled_source", `status = 'cancelled', cancelled_at = now(), cancel_code = 'weather'`},
		{"matches_cancelled_source", `cancel_source = 'system'`},
		{"matches_cancelled_at", `status = 'cancelled', cancel_code = 'pitch_gone', cancel_source = 'system'`},
		{"matches_cancelled_at", `cancelled_at = now()`},
		{"matches_cancel_code", `status = 'cancelled', cancelled_at = now(), cancel_code = 'bored', cancel_source = 'system'`},
		{"matches_cancel_source", `status = 'cancelled', cancelled_at = now(), cancel_code = 'weather', cancel_source = 'robot'`},
		{"matches_cancel_source_code", byCaptain + `'fake'`},
		{"matches_cancel_source_code", byCaptain + `'pitch_gone'`},
		{"matches_cancel_source_code", moderated + `'weather'`},
		{"matches_cancel_source_code", moderated + `'not_enough_players'`},
		{"matches_cancel_source_code", moderated + `'organizer_gone'`},
		{"matches_cancel_source_code", bySystem + `'weather'`},
		{"matches_cancel_source_code", bySystem + `'other'`},
		{"matches_cancel_source_code", bySystem + `'rules'`},
		{"matches_minor_max_age", `is_minor = true`},
		{"matches_away_payee", `away_payee_user_id = created_by`},
		{"matches_gk_minutes", `gk_rotation = true, gk_rotation_minutes = 4`},
		{"matches_gk_minutes", `gk_rotation_minutes = 31`},
		{"matches_gk_goals", `gk_rotation = true, gk_rotation_goals = 0`},
		{"matches_gk_goals", `gk_rotation_goals = 6`},
		{"matches_cancelled_by_captain", `status = 'cancelled', cancelled_at = now(), cancel_code = 'weather',
			cancel_source = 'captain'`},
		{"matches_cancelled_by_captain", cancelled + `, cancelled_by_user_id = created_by`},
		{"matches_cancelled_by_captain", `cancelled_by_user_id = created_by`},
		{"matches_cancelled_by_staff", byModerator},
		{"matches_cancelled_by_staff", byModerator + `, cancelled_by_staff_id = gen_random_uuid()`},
		{"matches_cancelled_by_staff", byModerator + `, cancelled_by_staff_label = 'Мария К.'`},
		{"matches_cancelled_by_staff", cancelled + `, cancelled_by_staff_id = gen_random_uuid(), cancelled_by_staff_label = 'М'`},
		{"matches_cancelled_by_staff_label", byModerator + `, cancelled_by_staff_id = gen_random_uuid(),
			cancelled_by_staff_label = ' '`},
		{"matches_cancelled_by_staff_label", byModerator + `, cancelled_by_staff_id = gen_random_uuid(),
			cancelled_by_staff_label = repeat('м', 121)`},
		{"matches_cancel_note_len", cancelled + `, cancel_note = ''`},
		{"matches_cancel_note_len", cancelled + `, cancel_note = repeat('к', 201)`},
		{"matches_cancelled_note", `cancel_note = 'дождь'`},
	})
	var cancels []string
	for _, c := range []struct {
		by    string
		codes []string
	}{
		{byCaptain, []string{"weather", "pitch_problem", "not_enough_players", "changed_plans", "other"}},
		{moderated, []string{"fake", "no_booking", "unsafe", "rules"}},
		{bySystem, []string{"not_enough_players", "pitch_gone", "organizer_gone"}},
	} {
		for _, code := range c.codes {
			cancels = append(cancels, c.by+`'`+code+`'`)
		}
	}
	accept("matches", "id = $1", match, append(cancels,
		`is_minor = true, max_age = 17`, friendly+`, away_payee_user_id = created_by`, `confirmed_announced_at = now()`,
		`gk_rotation = true, gk_rotation_minutes = 5`, `gk_rotation = true, gk_rotation_minutes = 30`,
		`gk_rotation = true, gk_rotation_goals = 1`, `gk_rotation = true, gk_rotation_goals = 5`,
		`min_players = 2`, `min_players = 14`, `format = '11x11', bench_per_side = 5, min_players = 32`,
		`bench_per_side = 0, min_players = 10`, `min_skill = 'novice', max_skill = 'novice'`, `max_skill = 'semi_pro'`,
		`is_free = false`, // цена неизвестна: «уточнит капитан» (Р20)
		known+`1000000000000`, known+`0`, `description = repeat('о', 500)`, `quorum_warned_stage = 2`,
		friendly+`, `+known+`101, away_rent_minor = 50`, friendly+`, `+known+`101, away_rent_minor = 0`,
		friendly, `status = 'draft', published_at = NULL, schedule_version = 0`, cancelled,
		cancelled+`, cancel_note = repeat('к', 200)`,
		`status = 'cancelled', cancelled_at = now(), cancel_code = 'other', cancel_source = 'captain',
			cancelled_by_user_id = created_by`,
		byModerator+`, cancelled_by_staff_id = gen_random_uuid(), cancelled_by_staff_label = repeat('м', 120)`,
	))
	wantArgsError(t, db, "23505", "matches_slug_key", insertMatch, "abcde12345", w.pitch, w.home, w.captain,
		"2027-01-16 17:00:00+00")
	wantArgsError(t, db, "23503", "matches_pitch_conflict_id_fkey",
		`UPDATE matches SET pitch_conflict_id = gen_random_uuid() WHERE id = $1`, w.match)

	execArgs(t, db, insertParticipant, w.match, w.player, "confirmed", "home")
	player := []any{w.match, w.player}
	refuse("match_participants", "match_id = $1 AND user_id = $2", player, []check{
		{"match_participants_offered", `state = 'offered', queued_at = now()`},
		{"match_participants_offered", `offer_expires_at = now()`},
		{"match_participants_queued", `state = 'requested'`},
		{"match_participants_queued", `state = 'waitlist'`},
		{"match_participants_queued", `state = 'offered', offer_expires_at = now()`},
		{"match_participants_live", `ended_at = now()`},
		{"match_participants_live", `state = 'left', end_code = 'self'`},
		{"match_participants_live", `state = 'rejected'`},
		{"match_participants_confirmed", `side = NULL`},
		{"match_participants_confirmed", `confirmed_at = NULL`},
		{"match_participants_closed_from", `closed_from = 'invited'`},
		{"match_participants_closed_from", `state = 'closed', ended_at = now(), end_code = 'match_started'`},
		{"match_participants_closed_from", `state = 'left', ended_at = now(), end_code = 'opponent_left'`},
		{"match_participants_closed_from", `state = 'left', ended_at = now(), end_code = 'self', closed_from = 'confirmed'`},
		{"match_participants_closed_from_live", `state = 'closed', ended_at = now(), end_code = 'match_started',
			closed_from = 'left'`},
		{"match_participants_end_code", `state = 'left', ended_at = now(), end_code = 'bored'`},
		{"match_participants_state_end_code", `end_code = 'self'`},
		{"match_participants_state_end_code", `state = 'left', ended_at = now()`},
		{"match_participants_state_end_code", `state = 'left', ended_at = now(), end_code = 'rules'`},
		{"match_participants_state_end_code", `state = 'left', ended_at = now(), end_code = 'match_started'`},
		{"match_participants_state_end_code", `state = 'declined', ended_at = now()`},
		{"match_participants_state_end_code", `state = 'declined', ended_at = now(), end_code = 'invite_revoked'`},
		{"match_participants_state_end_code", `state = 'removed', ended_at = now(), end_code = 'invite_revoked'`},
		{"match_participants_state_end_code", `state = 'closed', ended_at = now(), closed_from = 'invited',
			end_code = 'invite_revoked'`},
		{"match_participants_state_end_code", `state = 'declined', ended_at = now(), end_code = 'other'`},
		{"match_participants_state_end_code", `state = 'removed', ended_at = now()`},
		{"match_participants_state_end_code", `state = 'removed', ended_at = now(), end_code = 'self'`},
		{"match_participants_state_end_code", `state = 'closed', ended_at = now(), closed_from = 'waitlist'`},
		{"match_participants_state_end_code", `state = 'closed', ended_at = now(), closed_from = 'waitlist', end_code = 'other'`},
		{"match_participants_state_end_code", `state = 'rejected', ended_at = now(), end_code = 'other'`},
		{"match_participants_offer_no", `offer_no = -1`},
		{"match_participants_source", `source = ''`},
		{"match_participants_source", `source = 'self'`},
		{"match_participants_invite_pair", `invited_by = user_id`},
		{"match_participants_invite_pair", `invited_at = now()`},
		{"match_participants_invite_pair", `invited_side = 'home'`},
		{"match_participants_invite_pair", `invited_by = user_id, invited_at = now()`},
		{"match_participants_invite_pair", `invited_by = user_id, invited_side = 'home'`},
		{"match_participants_invite_pair", `invited_at = now(), invited_side = 'home'`},
		{"match_participants_ended_by", `ended_by = user_id`},
		{"match_participants_invited", `state = 'invited'`},
		{"match_participants_reschedule_answer", `reschedule_answer = 'maybe'`},
	})
	var ends []string
	for state, codes := range map[string][]string{
		"left":    {"self", "reschedule", "team_left", "account_gone", "invite_revoked", "other"},
		"removed": {"no_place", "rules", "duplicate", "other"},
	} {
		for _, code := range codes {
			ends = append(ends, `state = '`+state+`', ended_at = now(), end_code = '`+code+`'`)
		}
	}
	for _, from := range []string{"invited", "requested", "waitlist", "offered", "confirmed"} {
		ends = append(ends, `state = 'left', ended_at = now(), end_code = 'opponent_left', closed_from = '`+from+`'`,
			`state = 'closed', ended_at = now(), end_code = 'match_cancelled', closed_from = '`+from+`'`,
			`state = 'closed', ended_at = now(), end_code = 'match_started', closed_from = '`+from+`'`)
	}
	accept("match_participants", "match_id = $1 AND user_id = $2", player, append(ends,
		`state = 'declined', ended_at = now(), end_code = 'self'`, `state = 'rejected', ended_at = now()`,
		`state = 'invited', confirmed_at = NULL, side = NULL, invited_by = user_id, invited_at = now(), invited_side = 'away', source = 'invite'`, `state = 'requested', queued_at = now(), side = NULL`,
		`state = 'waitlist', queued_at = now()`, `state = 'offered', queued_at = now(), offer_expires_at = now(), offer_no = 1`,
		// приглашение остаётся в строке после ответа: его читает событие invite_declined
		`state = 'declined', ended_at = now(), end_code = 'self', invited_by = user_id, invited_at = now(),
			invited_side = 'home'`,
		// стоящего на одной стороне может позвать ведущий другой
		`invited_by = user_id, invited_at = now(), invited_side = 'away'`,
		// выход из состава помнится и после повторного входа: иначе exit_limit обходится просьбой и её отзывом
		`state = 'requested', queued_at = now(), confirmed_at = NULL, confirmed_exit_at = now()`,
		`confirmed_exit_at = now()`, `state = 'left', ended_at = now(), end_code = 'self', ended_by = user_id,
			confirmed_exit_at = now()`,
		`source = 'request'`, `source = 'queue'`, `source = 'leader'`,
		`reschedule_answer = 'pending'`, `reschedule_answer = 'yes'`,
		`state = 'left', ended_at = now(), end_code = 'reschedule', reschedule_answer = 'no'`))

	execArgs(t, db, insertSlot, w.match, "home", 1, false, nil, nil)
	refuse("match_slots", "match_id = $1", match, []check{
		{"match_slots_held", `held_until = now()`},
		{"match_slots_slot_no", `slot_no = 0`},
		{"match_slots_slot_no", `slot_no = 17`},
	})
	accept("match_slots", "match_id = $1", match, []string{`slot_no = 16, is_bench = true`})

	execArgs(t, db, `INSERT INTO match_goalkeepers (match_id, side, turn_no, user_id) VALUES ($1, 'home', 1, $2)`,
		w.match, w.player)
	refuse("match_goalkeepers", "match_id = $1", match, []check{{"match_goalkeepers_turn_no", `turn_no = 0`}})
	wantArgsError(t, db, "23505", "match_goalkeepers_one_per_user",
		`INSERT INTO match_goalkeepers (match_id, side, turn_no, user_id) VALUES ($1, 'home', 2, $2)`, w.match, w.player)
	wantArgsError(t, db, "23503", "match_goalkeepers_participant_fkey",
		`INSERT INTO match_goalkeepers (match_id, side, turn_no, user_id) VALUES ($1, 'home', 2, $2)`, w.match, w.rival)
}

// Вызовы (§3.10, §5.2): один живой открытый на матч и один живой на пару «матч — адресат»; закрытый не мешает; пары
// «статус — поля».
func TestMatchChallenges(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	w := newMatchWorld(t, db)
	const insert = `INSERT INTO match_challenges (id, match_id, schedule_version, to_team_id, status, expires_at, created_at)
		VALUES (gen_random_uuid(), $1, 1, $2, 'pending', now() + interval '48 hours', now()) RETURNING id::text`
	first := queryString(t, db, insert, w.match, nil)
	wantArgsError(t, db, "23505", "match_challenges_any_key", insert, w.match, nil)
	direct := queryString(t, db, insert, w.match, w.away)
	wantArgsError(t, db, "23505", "match_challenges_team_key", insert, w.match, w.away)

	for _, c := range []struct{ constraint, set string }{
		{"match_challenges_status", `status = 'matched'`},
		{"match_challenges_close_code", `status = 'closed', close_code = 'bored', decided_at = now()`},
		{"match_challenges_closed_code", `status = 'closed', decided_at = now()`},
		{"match_challenges_closed_code", `close_code = 'expired'`},
		{"match_challenges_closed_at", `status = 'closed', close_code = 'expired'`},
		{"match_challenges_closed_at", `decided_at = now()`},
	} {
		t.Run(c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE match_challenges SET `+c.set+` WHERE id = $1`, direct)
		})
	}

	const respond = `INSERT INTO match_challenge_responses (challenge_id, team_id, status, created_at)
		VALUES ($1, $2, 'pending', now())`
	execArgs(t, db, respond, first, w.away)
	wantArgsError(t, db, "23505", "match_challenge_responses_pkey", respond, first, w.away)
	for _, c := range []struct{ constraint, set string }{
		{"match_challenge_responses_status", `status = 'maybe', decided_at = now()`},
		{"match_challenge_responses_decided", `decided_at = now()`},
		{"match_challenge_responses_decided", `status = 'withdrawn'`},
	} {
		t.Run(c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE match_challenge_responses SET `+c.set+` WHERE challenge_id = $1`, first)
		})
	}
	for _, code := range []string{"matched", "declined", "expired", "withdrawn", "match_cancelled", "match_changed"} {
		execArgs(t, db, `UPDATE match_challenges SET status = 'closed', close_code = $2, decided_at = now() WHERE id = $1`, first, code)
	}
	queryString(t, db, insert, w.match, nil)
	for _, status := range []string{"chosen", "not_chosen", "withdrawn"} {
		execArgs(t, db, `UPDATE match_challenge_responses SET status = $2, decided_at = now() WHERE challenge_id = $1`, first, status)
	}
}

// Место без участника невозможно (§5.2): составной ключ (match_id, user_id) — нет строки участия или она в другом
// матче → 23503; человек — на одном месте матча. Черновик удаляется целиком: каскад не спотыкается о ссылку места на
// участника.
func TestMatchSlotsNeedParticipant(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	w := newMatchWorld(t, db)
	other := queryString(t, db, insertMatch, "other12345", w.pitch, w.home, w.captain, "2027-01-16 17:00:00+00")
	wantArgsError(t, db, "23503", "match_slots_participant_fkey", insertSlot, w.match, "home", 1, false, w.player, nil)
	execArgs(t, db, insertParticipant, other, w.player, "confirmed", "home")
	wantArgsError(t, db, "23503", "match_slots_participant_fkey", insertSlot, w.match, "home", 1, false, w.player, nil)

	execArgs(t, db, insertParticipant, w.match, w.player, "offered", "home")
	execArgs(t, db, insertSlot, w.match, "home", 1, false, w.player, "2027-01-15 10:00:00+00") // удержано
	execArgs(t, db, insertSlot, w.match, "home", 2, false, nil, nil)                           // свободно
	execArgs(t, db, insertSlot, w.match, "away", 2, false, nil, nil)
	wantArgsError(t, db, "23505", "match_slots_one_per_user", insertSlot, w.match, "away", 1, false, w.player, nil)
	wantArgsError(t, db, "23505", "match_slots_pkey", insertSlot, w.match, "home", 1, false, nil, nil)
	wantArgsError(t, db, "23503", "match_slots_participant_fkey",
		`DELETE FROM match_participants WHERE match_id = $1 AND user_id = $2`, w.match, w.player)

	execArgs(t, db, `INSERT INTO match_goalkeepers (match_id, side, turn_no, user_id) VALUES ($1, 'home', 1, $2)`,
		w.match, w.player)
	execArgs(t, db, `UPDATE matches SET status = 'draft', published_at = NULL WHERE id = $1`, w.match)
	execArgs(t, db, `DELETE FROM matches WHERE id = $1`, w.match)
	if got := queryString(t, db, `SELECT (SELECT count(*) FROM match_slots WHERE match_id = $1)::text || ' '
		|| (SELECT count(*) FROM match_participants WHERE match_id = $1)::text || ' '
		|| (SELECT count(*) FROM match_goalkeepers WHERE match_id = $1)::text`, w.match); got != "0 0 0" {
		t.Fatalf("после удаления матча остались места, участники, вратари: %s", got)
	}
}

// Представления соседям (§10.3): ровно перечисленные столбцы — ни описания, ни комментария отмены, ни суммы; filled —
// подтверждённые, capacity — все места с запасом, стороны в сумме дают целое; удержанное место занятым не считается.
func TestReadMatchesView(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if got, want := queryStrings(t, db, viewColumnsSQL, "matches_read_matches"), []string{"match_id", "slug", "starts_at",
		"ends_at", "timezone", "status", "type", "visibility", "format", "city_id", "pitch_id", "home_team_id", "away_team_id",
		"is_minor", "place_hidden", "min_age", "max_age", "min_skill", "max_skill", "min_players", "filled", "capacity",
		"home_filled", "home_capacity", "away_filled", "away_capacity", "schedule_version", "published_at"}; !slices.Equal(got, want) {
		t.Errorf("столбцы matches_read_matches:\n%q\nждали\n%q", got, want)
	}
	if got, want := queryStrings(t, db, viewColumnsSQL, "matches_read_participants"), []string{"match_id", "user_id", "state",
		"side", "team_id", "is_bench", "confirmed_at", "offer_no", "offer_expires_at", "reschedule_answer", "answer_until",
		"closed_from", "end_code", "ended_at"}; !slices.Equal(got, want) {
		t.Errorf("столбцы matches_read_participants:\n%q\nждали\n%q", got, want)
	}

	w := newMatchWorld(t, db)
	counts := func() string {
		t.Helper()
		return queryString(t, db, `SELECT filled || '/' || capacity || ' ' || home_filled || '/' || home_capacity || ' '
			|| away_filled || '/' || away_capacity || ' ' || (filled = home_filled + away_filled
			AND capacity = home_capacity + away_capacity)::text FROM matches_read_matches WHERE match_id = $1`, w.match)
	}
	if got := counts(); got != "0/0 0/0 0/0 true" {
		t.Fatalf("без мест: %s", got)
	}
	execArgs(t, db, insertParticipant, w.match, w.captain, "confirmed", "home")
	execArgs(t, db, insertParticipant, w.match, w.player, "confirmed", "away")
	execArgs(t, db, insertParticipant, w.match, w.rival, "offered", "home")
	gone := identityUser(t, db, "match.gone@example.com", "match_gone")
	execArgs(t, db, insertParticipant, w.match, gone, "left", "home")
	execArgs(t, db, insertSlot, w.match, "home", 1, false, w.captain, nil)
	execArgs(t, db, insertSlot, w.match, "home", 2, false, w.rival, "2027-01-15 10:00:00+00")
	execArgs(t, db, insertSlot, w.match, "home", 6, true, nil, nil)
	execArgs(t, db, insertSlot, w.match, "away", 1, false, nil, nil)
	execArgs(t, db, insertSlot, w.match, "away", 6, true, w.player, nil)
	if got := counts(); got != "2/5 1/3 1/2 true" {
		t.Fatalf("filled/capacity: %s", got)
	}
	if got := queryString(t, db, `SELECT timezone || ' ' || slug || ' ' || (starts_at = $2::timestamptz)::text
		FROM matches_read_matches WHERE match_id = $1`, w.match, matchStart); got != "Europe/Moscow abcde12345 true" {
		t.Fatalf("пояс города, slug, старт: %s", got)
	}

	// участники: is_bench — только по занятому месту, answer_until — только у ответа pending
	const deadline = "2027-01-15 14:00:00+00"
	execArgs(t, db, `UPDATE matches SET reschedule_deadline = $2::timestamptz WHERE id = $1`, w.match, deadline)
	execArgs(t, db, `UPDATE match_participants SET reschedule_answer = 'pending' WHERE match_id = $1 AND user_id = $2`,
		w.match, w.player)
	people := queryStrings(t, db, `SELECT CASE user_id WHEN $2 THEN 'captain' WHEN $3 THEN 'player' WHEN $4 THEN 'rival'
			ELSE 'gone' END || ' ' || state || ' ' || coalesce(is_bench::text, '-') || ' '
			|| coalesce((answer_until = $5::timestamptz)::text, '-') || ' ' || (offer_expires_at IS NOT NULL)::text || ' '
			|| coalesce(end_code, '-') || ' ' || (ended_at IS NOT NULL)::text
		FROM matches_read_participants WHERE match_id = $1 ORDER BY 1`, w.match, w.captain, w.player, w.rival, deadline)
	if want := []string{"captain confirmed false - false - false", "gone left - - false self true",
		"player confirmed true true false - false", "rival offered - - true - false"}; !slices.Equal(people, want) {
		t.Fatalf("участники:\n%q\nждали\n%q", people, want)
	}

	// place_hidden: черновик × детский × видимость × статус поля
	pitches := map[string]string{"published": w.pitch}
	for _, status := range []string{"pending", "rejected", "closed", "merged"} {
		pitches[status] = addPitch(t, db, w.captain, validPitch(status, w.pitch, status == "merged"))
	}
	execArgs(t, db, `UPDATE matches SET max_age = 17 WHERE id = $1`, w.match) // у детского порог задан всегда
	for _, draft := range []bool{false, true} {
		execArgs(t, db, `UPDATE matches SET status = CASE WHEN $2 THEN 'draft' ELSE 'scheduled' END::match_status,
			published_at = CASE WHEN NOT $2 THEN now() END WHERE id = $1`, w.match, draft)
		for _, minor := range []bool{false, true} {
			for _, visibility := range []string{"public", "invite_only", "team_only"} {
				for status, pitch := range pitches {
					want := draft || minor || visibility == "team_only" || status == "pending" || status == "rejected"
					execArgs(t, db, `UPDATE matches SET is_minor = $2, visibility = $3::text::match_visibility, pitch_id = $4
						WHERE id = $1`, w.match, minor, visibility, pitch)
					if got := queryString(t, db, `SELECT place_hidden::text FROM matches_read_matches WHERE match_id = $1`,
						w.match); (got == "true") != want {
						t.Errorf("черновик %v, детский %v, %s, поле %s: place_hidden = %s, ждали %v", draft, minor, visibility, status,
							got, want)
					}
				}
			}
		}
	}
}

// Лента (R7) читает и awaiting_report ради скрытых матчей: предикат индекса обязан покрывать все четыре статуса, иначе
// планировщик его не возьмёт.
func TestFeedIndexPredicate(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	def := queryString(t, db, `SELECT indexdef FROM pg_indexes WHERE schemaname = 'public' AND indexname = 'matches_city_time_idx'`)
	const want = "CREATE INDEX matches_city_time_idx ON public.matches USING btree (city_id, starts_at) WHERE (status = ANY (ARRAY[" +
		"'scheduled'::match_status, 'confirmed'::match_status, 'live'::match_status, 'awaiting_report'::match_status]))"
	if def != want {
		t.Fatalf("индекс ленты:\n%s\nждали\n%s", def, want)
	}
	if err := rolledBack(t, db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
			return err
		}
		plan := explain(t, tx, `SELECT id FROM matches WHERE city_id = '01930000-0000-7000-8000-000000000001'
			AND starts_at BETWEEN '2027-01-01' AND '2027-02-01'
			AND status IN ('scheduled', 'confirmed', 'live', 'awaiting_report') ORDER BY starts_at`)
		if !strings.Contains(plan, "matches_city_time_idx") {
			t.Errorf("запрос ленты мимо индекса:\n%s", plan)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// Индексы под запросы этапа 1 (решение контроллера, раунд 1): обход по всем городам — все незаконченные статусы, включая
// черновики и ждущие протокола; лимит создателя (Р25, R12); выходы из матчей за сутки (R16). Определение — ровно
// заданное, и запрос с тем же условием индекс берёт.
func TestSweepIndexPredicate(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	for _, c := range []struct{ name, def, query string }{
		{"matches_sweep_idx", "CREATE INDEX matches_sweep_idx ON public.matches USING btree (starts_at) WHERE (status = ANY (ARRAY[" +
			"'draft'::match_status, 'scheduled'::match_status, 'confirmed'::match_status, 'live'::match_status, " +
			"'awaiting_report'::match_status]))",
			`SELECT id FROM matches WHERE status IN ('draft', 'scheduled', 'confirmed', 'live', 'awaiting_report')
				AND starts_at <= '2027-01-01' ORDER BY starts_at`},
		{"matches_created_by_open_idx", "CREATE INDEX matches_created_by_open_idx ON public.matches USING btree (created_by, starts_at) " +
			"WHERE (status = ANY (ARRAY['scheduled'::match_status, 'confirmed'::match_status, 'live'::match_status]))",
			`SELECT count(*) FROM matches WHERE created_by = '01930000-0000-7000-8000-000000000001'
				AND status IN ('scheduled', 'confirmed', 'live')`},
		{"match_participants_exit_idx", "CREATE INDEX match_participants_exit_idx ON public.match_participants USING btree " +
			"(user_id, confirmed_exit_at) WHERE (confirmed_exit_at IS NOT NULL)",
			`SELECT count(*) FROM match_participants WHERE user_id = '01930000-0000-7000-8000-000000000001'
				AND confirmed_exit_at >= '2027-01-01'`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := queryString(t, db, `SELECT coalesce((SELECT indexdef FROM pg_indexes WHERE schemaname = 'public'
				AND indexname = $1), 'нет')`, c.name); got != c.def {
				t.Fatalf("индекс:\n%s\nждали\n%s", got, c.def)
			}
			if err := rolledBack(t, db, func(ctx context.Context, tx *sql.Tx) error {
				if _, err := tx.ExecContext(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
					return err
				}
				if plan := explain(t, tx, c.query); !strings.Contains(plan, c.name) {
					t.Errorf("запрос мимо индекса:\n%s", plan)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
