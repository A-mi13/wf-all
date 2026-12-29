package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	"wf/backend/internal/platform/grants"
	"wf/backend/internal/platform/testkit/dbtest"
)

// identityAgeOnVersion — 0035_identity_age_on.sql (план matches-1, Task 2, R19): возраст игрока на дату.
const identityAgeOnVersion = 35

// execAs — запрос под ролью приложения role в откатываемой транзакции.
func execAs(t *testing.T, db *sql.DB, role, query string, args ...any) error {
	t.Helper()
	return rolledBack(t, db, func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE "+role); err != nil {
			t.Fatalf("SET ROLE %s: %v", role, err)
		}
		_, err := tx.ExecContext(ctx, query, args...)
		return err
	})
}

// Возраст на дату матча (R19): в сам день рождения — уже новый; родившийся 29 февраля в невисокосный год взрослеет
// 1 марта; удалённый и неизвестный — NULL («не подходит»), даже если дата рождения ещё не затёрта. Права: api и worker
// вызывают, admin и PUBLIC — нет.
func TestIdentityAgeOn(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	born := func(email, nick, date string) string {
		t.Helper()
		id := identityUser(t, db, email, nick)
		execArgs(t, db, `UPDATE users SET birth_date = $2::date WHERE id = $1`, id, date)
		return id
	}
	june := born("age.june@example.com", "age_june", "2010-06-15")
	leap := born("age.leap@example.com", "age_leap", "2008-02-29")
	leaving := born("age.leaving@example.com", "age_leaving", "2010-06-15")
	execArgs(t, db, `UPDATE users SET status = 'pending_deletion', status_before_deletion = 'active',
		deletion_requested_at = now(), purge_at = now() + interval '30 days' WHERE id = $1`, leaving)
	deleted := born("age.deleted@example.com", "age_deleted", "2010-06-15")
	execArgs(t, db, `UPDATE users SET status = 'deleted' WHERE id = $1`, deleted)

	for _, c := range []struct{ name, user, on, want string }{
		{"накануне дня рождения", june, "2028-06-14", "17"},
		{"день рождения сегодня", june, "2028-06-15", "18"},
		{"29 февраля: 28-е невисокосного", leap, "2026-02-28", "17"},
		{"29 февраля: 1 марта невисокосного", leap, "2026-03-01", "18"},
		{"29 февраля: високосный", leap, "2028-02-29", "20"},
		{"период удаления — возраст есть, скрытость решает identity_read_users", leaving, "2028-06-15", "18"},
		{"удалённый", deleted, "2028-06-15", "NULL"},
		{"неизвестный", "01930000-0000-7000-8000-00000000dead", "2028-06-15", "NULL"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := queryString(t, db, `SELECT coalesce(identity_age_on($1, $2::date)::text, 'NULL')`, c.user, c.on); got != c.want {
				t.Fatalf("возраст на %s = %s, ждали %s", c.on, got, c.want)
			}
		})
	}
	if got := queryString(t, db, `SELECT coalesce(identity_age_on($1, NULL)::text, 'NULL')`, june); got != "NULL" {
		t.Fatalf("возраст на неизвестную дату = %s", got)
	}
	if got := queryString(t, db, `SELECT pg_typeof(identity_age_on($1, '2028-06-15'))::text`, june); got != "smallint" {
		t.Fatalf("тип результата = %s", got)
	}

	for range 2 { // повторное применение прав безопасно
		if err := grants.Apply(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
	const call = `SELECT identity_age_on($1, '2028-06-15')`
	for _, role := range []string{"api", "worker"} {
		if err := execAs(t, db, role, call, june); err != nil {
			t.Errorf("%s: %v", role, err)
		}
	}
	wantPg(t, execAs(t, db, "admin", call, june), "42501", "", "admin вызывает identity_age_on")
}
