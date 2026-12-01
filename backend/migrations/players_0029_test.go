package migrations_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"wf/backend/internal/platform/grants"
	"wf/backend/internal/platform/testkit/dbtest"
)

// playersVersion — 0029_players.sql (спека players §5): player_profiles, player_public_consents, тип play_time, перенос
// игровых полей из users, identity_read_users с adult и age_years, players_read_profiles, флаг players_public_profiles.
const playersVersion = 29

// movedColumns — игровые колонки users, которые 0029 переносит в player_profiles (спека players §5.1 п. 3).
var movedColumns = []string{"display_name", "primary_position", "secondary_position", "claimed_skill", "confirmed_skill",
	"preferred_foot", "height_cm", "shirt_number", "favourite_club", "motto", "avatar_item_id"}

// validProfile — профиль, проходящий все CHECK на границах диапазонов: публичный, все поля заданы.
const validProfile = `INSERT INTO player_profiles (user_id, primary_position, secondary_position, claimed_skill,
	confirmed_skill, confirmed_skill_matches, display_name, show_age, preferred_foot, height_cm, shirt_number,
	favourite_club, motto, preferred_times, public_since, public_fields, public_consent_version, version, created_at,
	updated_at)
VALUES ($1, 'FWD', 'MID', 'amateur', 'experienced', 0, repeat('и', 40), true, 'both', 230, 99, repeat('к', 40),
	repeat('д', 80), '{weekday_morning,weekday_day,weekday_evening,weekend_morning,weekend_day,weekend_evening}', now(),
	'{display_name,preferred_foot,height_cm,shirt_number,favourite_club,motto,preferred_times,age}', repeat('v', 32), 1,
	now(), now())`

// Каждый CHECK player_profiles и player_public_consents (спека §5.2; публичный — заполнен, ревью Task 1): нарушение —
// 23514 с именем ограничения; границы и NULL необязательных полей — проходят.
func TestPlayersSchemaChecks(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	u := identityUser(t, db, "checks@example.com", "checks")
	execArgs(t, db, validProfile, u)
	for _, c := range []struct{ constraint, set string }{
		{"player_profiles_secondary_differs", `primary_position = 'MID', secondary_position = 'MID'`},
		{"player_profiles_secondary_not_any", `secondary_position = 'ANY'`},
		{"player_profiles_height", `height_cm = 119`},
		{"player_profiles_height", `height_cm = 231`},
		{"player_profiles_shirt", `shirt_number = 0`},
		{"player_profiles_shirt", `shirt_number = 100`},
		{"player_profiles_display_name", `display_name = ''`},
		{"player_profiles_display_name", `display_name = repeat('и', 41)`},
		{"player_profiles_favourite_club", `favourite_club = ''`},
		{"player_profiles_favourite_club", `favourite_club = repeat('к', 41)`},
		{"player_profiles_motto", `motto = ''`},
		{"player_profiles_motto", `motto = repeat('д', 81)`},
		{"player_profiles_foot", `preferred_foot = 'center'`},
		{"player_profiles_times_distinct", `preferred_times = '{weekend_day,weekday_morning,weekend_day}'`},
		{"player_profiles_times_distinct", `preferred_times = '{weekday_morning,NULL}'`},
		{"player_profiles_public_fields", `public_fields = '{display_name,avatar}'`},
		{"player_profiles_public_fields", `public_fields = '{NULL}'`},
		{"player_profiles_consent_pair", `public_consent_version = NULL`},
		{"player_profiles_consent_pair", `public_since = NULL`},
		{"player_profiles_consent_version", `public_consent_version = ''`},
		{"player_profiles_consent_version", `public_consent_version = repeat('v', 33)`},
		{"player_profiles_public_complete", `primary_position = NULL, secondary_position = NULL`},
		{"player_profiles_confirmed_matches", `confirmed_skill_matches = -1`},
		{"player_profiles_version_check", `version = 0`},
	} {
		t.Run(c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE player_profiles SET `+c.set+` WHERE user_id = $1`, u)
		})
	}
	// допустимое: нижние границы, скрытый профиль без позиции, NULL необязательных, пустые массивы
	execArgs(t, db, `UPDATE player_profiles SET height_cm = 120, shirt_number = 1, display_name = 'И', favourite_club = 'К',
		motto = 'Д', public_fields = '{}', preferred_times = '{}' WHERE user_id = $1`, u)
	execArgs(t, db, `UPDATE player_profiles SET public_since = NULL, public_consent_version = NULL, primary_position = NULL,
		secondary_position = 'GK', claimed_skill = NULL, confirmed_skill = NULL, display_name = NULL, preferred_foot = NULL,
		height_cm = NULL, shirt_number = NULL, favourite_club = NULL, motto = NULL WHERE user_id = $1`, u)

	const consent = `INSERT INTO player_public_consents (id, user_id, action, consent_version, public_fields, client_kind,
		created_at) VALUES (gen_random_uuid(), $1, $2, $3, $4, 'mobile', now())`
	for _, c := range []struct {
		constraint     string
		action         string
		version        any
		fields         string
		allowedNoError bool
	}{
		{"player_public_consents_action", "enabled", "v1", "{}", false},
		{"player_public_consents_version", "revoked", "v1", "{}", false},
		{"player_public_consents_version", "granted", nil, "{}", false},
		{"player_public_consents_version", "fields_changed", nil, "{age}", false},
		{"player_public_consents_version_length", "granted", "", "{}", false},
		{"player_public_consents_version_length", "granted", strings.Repeat("v", 33), "{}", false},
		{"player_public_consents_fields", "granted", "v1", "{avatar}", false},
		{"", "granted", strings.Repeat("v", 32), "{display_name,preferred_foot,height_cm,shirt_number,favourite_club,motto,preferred_times,age}", true},
		{"", "fields_changed", "v", "{}", true},
		{"", "revoked", nil, "{motto}", true},
	} {
		t.Run("consents "+c.constraint+" "+c.action, func(t *testing.T) {
			if c.allowedNoError {
				execArgs(t, db, consent, u, c.action, c.version, c.fields)
				return
			}
			wantArgsError(t, db, "23514", c.constraint, consent, u, c.action, c.version, c.fields)
		})
	}
}

// Перенос (спека §5.1 п. 2–5): строки — только у живых с полем не по умолчанию; ANY и amateur — NULL; колонок и CHECK
// в users нет; флаг заведён с version 1. Откат возвращает данные (coalesce к умолчаниям), схему 0028 в точности и
// чтение identity_read_users ролям; повторный накат — та же схема и те же строки.
func TestPlayersMigrationCopy(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if err := migrateTo(t, db, mediaVersion); err != nil {
		t.Fatalf("down до 0028: %v", err)
	}
	before := snapshotOf(t, db, identitySnapshotSQL)
	plain := identityUser(t, db, "plain@example.com", "plain")
	defaults := identityUser(t, db, "defaults@example.com", "defaults")
	execArgs(t, db, `UPDATE users SET primary_position = 'ANY', claimed_skill = 'amateur', motto = 'вперёд' WHERE id = $1`, defaults)
	full := identityUser(t, db, "full@example.com", "full")
	execArgs(t, db, `UPDATE users SET primary_position = 'FWD', secondary_position = 'MID', claimed_skill = 'semi_pro',
		confirmed_skill = 'experienced', display_name = 'Иван', preferred_foot = 'left', height_cm = 182, shirt_number = 10,
		favourite_club = 'Динамо', motto = 'до конца', avatar_item_id = '01930000-0000-7000-8000-0000000000b1' WHERE id = $1`, full)
	onlyAvatar := identityUser(t, db, "avatar@example.com", "avatar")
	execArgs(t, db, `UPDATE users SET avatar_item_id = '01930000-0000-7000-8000-0000000000b2' WHERE id = $1`, onlyAvatar)
	leaving := identityUser(t, db, "leaving@example.com", "leaving")
	execArgs(t, db, `UPDATE users SET height_cm = 175, status = 'pending_deletion', status_before_deletion = 'active',
		deletion_requested_at = now(), purge_at = now() + interval '30 days' WHERE id = $1`, leaving)
	gone := identityUser(t, db, "gone@example.com", "gone")
	execArgs(t, db, `UPDATE users SET status = 'deleted', deleted_at = now(), primary_position = 'GK', motto = 'прощай'
		WHERE id = $1`, gone)

	if err := migrateTo(t, db, playersVersion); err != nil {
		t.Fatalf("up 0029: %v", err)
	}
	const profileSQL = `SELECT concat_ws('|', primary_position, secondary_position, claimed_skill, confirmed_skill,
		confirmed_skill_matches, display_name, show_age::text, preferred_foot, height_cm, shirt_number, favourite_club, motto,
		preferred_times, avatar_item_id, public_since, public_fields, public_consent_version, version)
		FROM player_profiles WHERE user_id = $1`
	for _, c := range []struct{ name, user, want string }{
		{"ANY и amateur — NULL", defaults, "0|false|вперёд|{}|{}|1"},
		{"всё заполнено", full, "FWD|MID|semi_pro|experienced|0|Иван|false|left|182|10|Динамо|до конца|{}|" +
			"01930000-0000-7000-8000-0000000000b1|{}|1"},
		{"только аватар", onlyAvatar, "0|false|{}|01930000-0000-7000-8000-0000000000b2|{}|1"},
		{"период удаления", leaving, "0|false|175|{}|{}|1"},
	} {
		if got := queryString(t, db, profileSQL, c.user); got != c.want {
			t.Errorf("%s: %q, ждали %q", c.name, got, c.want)
		}
	}
	if got := queryString(t, db, `SELECT count(*)::text FROM player_profiles WHERE user_id IN ($1, $2)`, plain, gone); got != "0" {
		t.Errorf("строки у игрока с умолчаниями или удалённого: %s", got)
	}
	if got := queryString(t, db, `SELECT count(*)::text FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'users' AND column_name = ANY($1)`, "{"+strings.Join(movedColumns, ",")+"}"); got != "0" {
		t.Errorf("перенесённых колонок в users: %s", got)
	}
	if got := queryString(t, db, `SELECT count(*)::text FROM pg_constraint
		WHERE conrelid = 'users'::regclass AND conname IN ('users_foot', 'users_shirt')`); got != "0" {
		t.Errorf("CHECK users_foot/users_shirt остались: %s", got)
	}
	if got := queryString(t, db, `SELECT concat_ws(' ', enabled_globally::text, enabled_city_ids, version) FROM feature_flags
		WHERE key = 'players_public_profiles'`); got != "true {} 1" {
		t.Errorf("флаг players_public_profiles: %q", got)
	}
	up := snapshotOf(t, db, identitySnapshotSQL)
	for _, want := range []string{
		"rel r player_profiles", "rel r player_public_consents", "rel v players_read_profiles",
		"type play_time weekday_morning,weekday_day,weekday_evening,weekend_morning,weekend_day,weekend_evening",
		"idx CREATE INDEX player_profiles_primary_position_idx ON public.player_profiles USING btree (primary_position)",
		"idx CREATE INDEX player_profiles_public_idx ON public.player_profiles USING btree (user_id) WHERE (public_since IS NOT NULL)",
		"col identity_read_users.adult boolean", "col identity_read_users.age_years integer",
	} {
		if !slices.Contains(up, want) {
			t.Errorf("после 0029 нет %q", want)
		}
	}

	// права ролей — как после migrate up; откат пересоздаёт identity_read_users и обязан выдать чтение заново
	if err := grants.Apply(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if err := migrateTo(t, db, mediaVersion); err != nil {
		t.Fatalf("down 0029: %v", err)
	}
	const usersSQL = `SELECT concat_ws('|', primary_position, secondary_position, claimed_skill, confirmed_skill,
		display_name, preferred_foot, height_cm, shirt_number, favourite_club, motto, avatar_item_id) FROM users WHERE id = $1`
	for _, c := range []struct{ name, user, want string }{
		{"умолчания", plain, "ANY|amateur"},
		{"ANY и amateur — обратно", defaults, "ANY|amateur|вперёд"},
		{"всё заполнено", full, "FWD|MID|semi_pro|experienced|Иван|left|182|10|Динамо|до конца|01930000-0000-7000-8000-0000000000b1"},
		{"только аватар", onlyAvatar, "ANY|amateur|01930000-0000-7000-8000-0000000000b2"},
		{"период удаления", leaving, "ANY|amateur|175"},
		{"удалённый — поля потеряны", gone, "ANY|amateur"},
	} {
		if got := queryString(t, db, usersSQL, c.user); got != c.want {
			t.Errorf("откат, %s: %q, ждали %q", c.name, got, c.want)
		}
	}
	after := snapshotOf(t, db, identitySnapshotSQL)
	if extra, lost := missingFrom(after, before), missingFrom(before, after); len(extra) != 0 || len(lost) != 0 {
		t.Fatalf("откат 0029 не вернул схему 0028:\nлишнее: %q\nпропало: %q", extra, lost)
	}
	for _, role := range []string{"api", "admin", "worker"} {
		if got := queryString(t, db, `SELECT has_table_privilege($1, 'public.identity_read_users', 'SELECT')::text`, role); got != "true" {
			t.Errorf("после отката у %s нет чтения identity_read_users", role)
		}
	}

	if err := migrateTo(t, db, playersVersion); err != nil {
		t.Fatalf("повторный up 0029: %v", err)
	}
	if again := snapshotOf(t, db, identitySnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("повторный накат дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}
	if got := queryString(t, db, `SELECT count(*)::text FROM player_profiles`); got != "4" {
		t.Errorf("строк после повторного наката: %s", got)
	}
}

// Живые данные, не проходящие CHECK player_profiles (в users их держали только users_foot и users_shirt), валят 0029
// целиком: 23514 с именем ограничения, версия 28, колонки users на месте (прецедент 0021).
func TestPlayersMigrationRejectsBadData(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if err := migrateTo(t, db, mediaVersion); err != nil {
		t.Fatalf("down до 0028: %v", err)
	}
	bad := identityUser(t, db, "tall@example.com", "tall")
	execArgs(t, db, `UPDATE users SET height_cm = 300 WHERE id = $1`, bad)
	err := migrateTo(t, db, playersVersion)
	wantPg(t, err, "23514", "player_profiles_height", "up 0029 с ростом 300")
	if v := dbVersion(t, db); v != mediaVersion {
		t.Fatalf("версия после отказа = %d", v)
	}
	if got := queryString(t, db, `SELECT height_cm::text FROM users WHERE id = $1`, bad); got != "300" {
		t.Fatalf("users тронута: %s", got)
	}
	execArgs(t, db, `UPDATE users SET height_cm = 200 WHERE id = $1`, bad)
	if err := migrateTo(t, db, playersVersion); err != nil {
		t.Fatalf("up 0029 после исправления: %v", err)
	}
}

// adult и age_years (спека players §10.4, m17): дата — в поясе города из базы, порог — страны. Два пояса +14 и −11:
// в любой момент хотя бы у одного дата отличается от даты UTC и сервера. Всё в одной транзакции — now() один.
func TestIdentityReadUsersAdult(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	east := identityUser(t, db, "east@example.com", "east_one")
	eastMinor := identityUser(t, db, "east.minor@example.com", "east_minor")
	west := identityUser(t, db, "west@example.com", "west_one")
	westMinor := identityUser(t, db, "west.minor@example.com", "west_minor")
	noCity := identityUser(t, db, "nocity@example.com", "no_city")
	gone := identityUser(t, db, "gone@example.com", "gone_one")
	// порог страны не 18: константа в представлении дала бы другой ответ
	execArgs(t, db, `UPDATE countries SET age_of_majority = 19 WHERE code = 'RU'`)
	execArgs(t, db, `UPDATE cities SET timezone = 'Pacific/Kiritimati' WHERE slug = 'stavropol'`)
	execArgs(t, db, `UPDATE cities SET timezone = 'Pacific/Pago_Pago' WHERE slug = 'mihaylovsk'`)

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := tx.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	// ровно 19 лет сегодня по поясу города; на день меньше — 18
	const born = `UPDATE users SET city_id = (SELECT id FROM cities WHERE slug = $2),
		birth_date = ((now() AT TIME ZONE $3::text)::date - interval '19 years')::date + $4::int WHERE id = $1`
	exec(born, east, "stavropol", "Pacific/Kiritimati", 0)
	exec(born, eastMinor, "stavropol", "Pacific/Kiritimati", 1)
	exec(born, west, "mihaylovsk", "Pacific/Pago_Pago", 0)
	exec(born, westMinor, "mihaylovsk", "Pacific/Pago_Pago", 1)
	exec(`UPDATE users SET city_id = NULL, birth_date = '1990-01-01' WHERE id = $1`, noCity)
	// удалённый до анонимизации: дата рождения и город ещё на месте
	exec(born, gone, "stavropol", "Pacific/Kiritimati", 0)
	exec(`UPDATE users SET status = 'deleted' WHERE id = $1`, gone)
	for _, c := range []struct{ name, user, want string }{
		{"ровно 19 (+14)", east, "true 19"},
		{"на день меньше (+14)", eastMinor, "false 18"},
		{"ровно 19 (−11)", west, "true 19"},
		{"на день меньше (−11)", westMinor, "false 18"},
		{"без города", noCity, "false NULL"},
		{"удалённый", gone, "false NULL"},
	} {
		var got string
		if err := tx.QueryRowContext(ctx, `SELECT adult::text || ' ' || coalesce(age_years::text, 'NULL')
			FROM identity_read_users WHERE id = $1`, c.user).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("%s: %q, ждали %q", c.name, got, c.want)
		}
	}
}

// is_public (спека §3.4, §5.4) — одно правило: согласие × совершеннолетие × статус (скрыт: pending_deletion, deleted;
// забанен) × глобальный флаг; строки флага нет — false.
func TestPlayersReadProfilesIsPublic(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	type player struct {
		id                     string
		consent, adult, public bool
	}
	var players []player
	n := 0
	for _, status := range []string{"active", "suspended", "banned", "pending_deletion", "deleted"} {
		for _, consent := range []bool{false, true} {
			for _, adult := range []bool{false, true} {
				n++
				u := identityUser(t, db, fmt.Sprintf("pub%02d@example.com", n), fmt.Sprintf("pub_%02d", n))
				birth := "'2000-01-01'::date"
				if !adult {
					birth = "(now() - interval '10 years')::date"
				}
				execArgs(t, db, `UPDATE users SET city_id = `+stavropol+`, birth_date = `+birth+` WHERE id = $1`, u)
				switch status {
				case "pending_deletion":
					execArgs(t, db, `UPDATE users SET status = 'pending_deletion', status_before_deletion = 'active',
						deletion_requested_at = now(), purge_at = now() + interval '30 days' WHERE id = $1`, u)
				case "active":
				default:
					execArgs(t, db, `UPDATE users SET status = $2::user_status WHERE id = $1`, u, status)
				}
				execArgs(t, db, `INSERT INTO player_profiles (user_id, primary_position, public_since, public_consent_version,
					created_at, updated_at) VALUES ($1, 'MID', CASE WHEN $2 THEN now() END, CASE WHEN $2 THEN 'v1' END, now(), now())`,
					u, consent)
				players = append(players, player{u, consent, adult,
					consent && adult && (status == "active" || status == "suspended")})
			}
		}
	}
	check := func(flag string, flagOn bool) {
		t.Helper()
		for _, p := range players {
			got := queryString(t, db, `SELECT is_public::text FROM players_read_profiles WHERE user_id = $1`, p.id)
			want := "false"
			if p.public && flagOn {
				want = "true"
			}
			if got != want {
				status := queryString(t, db, `SELECT status::text FROM users WHERE id = $1`, p.id)
				t.Errorf("флаг %s, %s, согласие %v, взрослый %v: is_public %s, ждали %s", flag, status, p.consent, p.adult, got, want)
			}
		}
	}
	check("включён", true)
	execArgs(t, db, `UPDATE feature_flags SET enabled_globally = false WHERE key = 'players_public_profiles'`)
	check("выключен", false)
	execArgs(t, db, `DELETE FROM feature_flags WHERE key = 'players_public_profiles'`)
	check("нет строки", false)
}

// effective_skill — подтверждённый с 10 матчей, иначе заявленный; profile_complete — задана основная позиция.
func TestPlayersReadProfilesSkill(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	for _, c := range []struct {
		nick, primary string
		matches       int
		want          string
	}{
		{"nine_matches", "GK", 9, "amateur true"},
		{"ten_matches", "GK", 10, "semi_pro true"},
		{"no_position", "", 10, "semi_pro false"},
	} {
		u := identityUser(t, db, c.nick+"@example.com", c.nick)
		execArgs(t, db, `INSERT INTO player_profiles (user_id, primary_position, claimed_skill, confirmed_skill,
			confirmed_skill_matches, created_at, updated_at) VALUES ($1, nullif($2, '')::player_position, 'amateur', 'semi_pro',
			$3, now(), now())`, u, c.primary, c.matches)
		if got := queryString(t, db, `SELECT effective_skill::text || ' ' || profile_complete::text FROM players_read_profiles
			WHERE user_id = $1`, u); got != c.want {
			t.Errorf("%s: %q, ждали %q", c.nick, got, c.want)
		}
	}
}
