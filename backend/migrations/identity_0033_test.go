package migrations_test

import (
	"context"
	"slices"
	"testing"

	"wf/backend/internal/platform/testkit/dbtest"
)

// identityHandoverVersion — 0033_identity_handover.sql (план teams-2, Task 1, R1, R22): пометка «принимает команду»
// у заявки на капитанство и очередь с пометкой первыми, users.last_seen_on, представления identity_read_last_active и
// identity_read_captain_applications.
const identityHandoverVersion = 33

// insertApplication — открытая заявка в Ставрополе без полей формы (заявка «принимает команду» формы не имеет);
// $2, $3 — пометка передачи и команда (NULL — без пометки).
const insertApplication = `INSERT INTO captain_applications (user_id, city_id, status, team_handover, team_handover_team_id,
	created_at, updated_at)
VALUES ($1, ` + stavropol + `, 'pending', $2::uuid, $3::uuid, now(), now()) RETURNING id::text`

// R1: пометка и команда — только вместе (23514 с именем ограничения); без пометки и с обеими — проходит, заявка без
// полей формы допустима; handover_created по умолчанию false. Индекс очереди — пометка первой (R22).
func TestIdentityHandoverColumns(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	a := identityUser(t, db, "handover.a@example.com", "handover_a")
	b := identityUser(t, db, "handover.b@example.com", "handover_b")
	c := identityUser(t, db, "handover.c@example.com", "handover_c")
	transfer, team := queryString(t, db, `SELECT gen_random_uuid()::text`), queryString(t, db, `SELECT gen_random_uuid()::text`)

	wantArgsError(t, db, "23514", "captain_applications_handover_pair", insertApplication, a, transfer, nil)
	wantArgsError(t, db, "23514", "captain_applications_handover_pair", insertApplication, a, nil, team)
	plain := queryString(t, db, insertApplication, a, nil, nil)
	marked := queryString(t, db, insertApplication, b, transfer, team)
	if got := queryString(t, db, `SELECT string_agg(handover_created::text, ',' ORDER BY id = $1) FROM captain_applications
		WHERE id IN ($1, $2)`, plain, marked); got != "false,false" {
		t.Fatalf("handover_created по умолчанию: %s", got)
	}
	execArgs(t, db, `INSERT INTO captain_applications (user_id, city_id, status, team_handover, team_handover_team_id,
		handover_created, created_at, updated_at) VALUES ($1, `+stavropol+`, 'pending', $2, $3, true, now(), now())`,
		c, transfer, team)
	wantArgsError(t, db, "23514", "captain_applications_handover_pair",
		`UPDATE captain_applications SET team_handover = NULL WHERE id = $1`, marked)
	execArgs(t, db, `UPDATE captain_applications SET team_handover = NULL, team_handover_team_id = NULL WHERE id = $1`, marked)

	const want = "CREATE INDEX captain_applications_queue_idx ON public.captain_applications USING btree (city_id, " +
		"((team_handover IS NULL)), created_at, id) WHERE (status = 'pending'::application_status)"
	if got := queryString(t, db, `SELECT indexdef FROM pg_indexes
		WHERE schemaname = 'public' AND indexname = 'captain_applications_queue_idx'`); got != want {
		t.Fatalf("индекс очереди:\n%s\nждали:\n%s", got, want)
	}
}

// R1: день последней активности — last_seen_on, иначе день входа, иначе день регистрации (NULL не бывает); сутки — по
// UTC при любой таймзоне сеанса; удалённых нет. Заполнение при миграции — наибольшее из входа и отметок сессий.
func TestIdentityLastActiveView(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	// lastActive — день из представления в сеансе с таймзоной Токио (UTC+9): 23:30 UTC там уже следующие сутки
	lastActive := func(t *testing.T, user string) string {
		t.Helper()
		ctx := context.Background()
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := tx.ExecContext(ctx, `SET LOCAL TimeZone = 'Asia/Tokyo'`); err != nil {
			t.Fatal(err)
		}
		var s string
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(max(last_active_on)::text, 'нет')
			FROM identity_read_last_active WHERE user_id = $1`, user).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	const setUser = `UPDATE users SET last_seen_on = $2::date, last_login_at = $3::timestamptz, created_at = $4::timestamptz
		WHERE id = $1`
	for _, c := range []struct {
		name, seen, login, want string
	}{
		{"seen", "2026-12-01", "2026-12-10T10:00:00Z", "2026-12-01"},
		{"login", "", "2026-12-10T23:30:00Z", "2026-12-10"},
		{"nothing", "", "", "2026-11-05"},
	} {
		t.Run(c.name, func(t *testing.T) {
			u := identityUser(t, db, "active."+c.name+"@example.com", "active_"+c.name)
			execArgs(t, db, setUser, u, nullable(c.seen), nullable(c.login), "2026-11-05T23:30:00Z")
			if got := lastActive(t, u); got != c.want {
				t.Fatalf("last_active_on = %s, ждали %s", got, c.want)
			}
		})
	}
	t.Run("deleted", func(t *testing.T) {
		u := identityUser(t, db, "active.deleted@example.com", "active_deleted")
		execArgs(t, db, setUser, u, "2026-12-01", nil, "2026-11-05T12:00:00Z")
		execArgs(t, db, `UPDATE users SET status = 'deleted', deleted_at = now(), birth_date = NULL WHERE id = $1`, u)
		if got := lastActive(t, u); got != "нет" {
			t.Fatalf("удалённая учётка в представлении: %s", got)
		}
	})
	t.Run("fill", func(t *testing.T) {
		t.Parallel()
		db := dbtest.New(t)
		if err := migrateTo(t, db, teamsVersion); err != nil {
			t.Fatalf("down до 0032: %v", err)
		}
		const session = `WITH d AS (
			INSERT INTO devices (id, platform, install_mac, key_id, first_seen_at, last_seen_at)
			VALUES (gen_random_uuid(), 'ios', decode(md5(random()::text) || md5(random()::text), 'hex'), '` + keyID + `',
			        now(), now()) RETURNING id)
			INSERT INTO sessions (id, user_id, device_id, client_kind, auth_method, ip, created_at, last_seen_at,
			       idle_expires_at, absolute_expires_at)
			SELECT gen_random_uuid(), $1, d.id, 'mobile', 'password', '203.0.113.7', $2::timestamptz, $2::timestamptz,
			       $2::timestamptz + interval '90 days', $2::timestamptz + interval '365 days'
			  FROM d`
		want := map[string]string{}
		for _, c := range []struct {
			nick, login string
			sessions    []string
			want        string
		}{
			{"fill_session", "2026-12-01T10:00:00Z", []string{"2026-12-05T23:30:00Z", "2026-12-03T10:00:00Z"}, "2026-12-05"},
			{"fill_login", "2026-12-07T10:00:00Z", []string{"2026-12-02T10:00:00Z"}, "2026-12-07"},
			{"fill_only_session", "", []string{"2026-12-04T10:00:00Z"}, "2026-12-04"},
			{"fill_none", "", nil, "нет"},
		} {
			u := identityUser(t, db, c.nick+"@example.com", c.nick)
			execArgs(t, db, `UPDATE users SET last_login_at = $2::timestamptz WHERE id = $1`, u, nullable(c.login))
			for _, at := range c.sessions {
				execArgs(t, db, session, u, at)
			}
			want[u] = c.want
		}
		if err := migrateTo(t, db, identityHandoverVersion); err != nil {
			t.Fatalf("up 0033: %v", err)
		}
		for u, w := range want {
			if got := queryString(t, db, `SELECT coalesce(last_seen_on::text, 'нет') FROM users WHERE id = $1`, u); got != w {
				t.Errorf("%s: last_seen_on = %s, ждали %s", u, got, w)
			}
		}
	})
}

// nullable — пустая строка как NULL.
func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// R1, R23: teams сверяет передачи с заявкой только по id, игроку, городу и статусу — ни формы, ни телефона, ни решения.
func TestIdentityCaptainApplicationsView(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if got := queryString(t, db, `SELECT string_agg(column_name, ',' ORDER BY ordinal_position)
		FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'identity_read_captain_applications'`); got != "id,user_id,city_id,status" {
		t.Fatalf("колонки представления: %s", got)
	}
	u := identityUser(t, db, "view.app@example.com", "view_app")
	app := queryString(t, db, insertApplication, u, nil, nil)
	if got := queryString(t, db, `SELECT user_id::text || ' ' || status::text FROM identity_read_captain_applications
		WHERE id = $1`, app); got != u+" pending" {
		t.Fatalf("строка представления: %s", got)
	}
}

// Откат 0033 на любой схеме возвращает схему 0032 в точности (эталон — база, собранная накатом только до 0032);
// повторный накат — та же схема.
func TestIdentityHandoverDown(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if err := migrateTo(t, db, 0); err != nil {
		t.Fatalf("down до 0: %v", err)
	}
	if err := migrateTo(t, db, teamsVersion); err != nil {
		t.Fatalf("up до 0032: %v", err)
	}
	before := snapshotOf(t, db, identitySnapshotSQL)
	if err := migrateTo(t, db, identityHandoverVersion); err != nil {
		t.Fatalf("up 0033: %v", err)
	}
	up := snapshotOf(t, db, identitySnapshotSQL)
	for _, want := range []string{
		"col captain_applications.handover_created boolean not null default false",
		"col users.last_seen_on date",
		"rel v identity_read_last_active",
		"rel v identity_read_captain_applications",
	} {
		if !slices.Contains(up, want) {
			t.Errorf("после 0033 нет %q", want)
		}
	}
	u := identityUser(t, db, "down.handover@example.com", "down_handover")
	execArgs(t, db, insertApplication, u, queryString(t, db, `SELECT gen_random_uuid()::text`),
		queryString(t, db, `SELECT gen_random_uuid()::text`))
	if err := migrateTo(t, db, teamsVersion); err != nil {
		t.Fatalf("down 0033: %v", err)
	}
	if after := snapshotOf(t, db, identitySnapshotSQL); !slices.Equal(after, before) {
		t.Fatalf("откат 0033 не вернул схему 0032:\nлишнее: %q\nпропало: %q", missingFrom(after, before), missingFrom(before, after))
	}
	if err := migrateTo(t, db, identityHandoverVersion); err != nil {
		t.Fatalf("повторный up 0033: %v", err)
	}
	if again := snapshotOf(t, db, identitySnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("повторный накат дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}
}
