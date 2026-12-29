package migrations_test

import (
	"slices"
	"testing"

	"wf/backend/internal/platform/testkit/dbtest"
)

// teamsReadMatchesVersion — 0036_teams_read_matches.sql (план matches-1, Task 2): имя, slug и цвета команды соседям.
const teamsReadMatchesVersion = 36

const viewColumnsSQL = `SELECT column_name FROM information_schema.columns
	WHERE table_schema = 'public' AND table_name = $1 ORDER BY ordinal_position`

// teams_read_teams: прежние столбцы 0032 на прежних местах, новые три — в конце, со значениями строки команды.
func TestTeamsReadColumns(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	want := []string{"team_id", "city_id", "status", "pause_reason", "captain_id", "vice_captain_id", "primary_format",
		"roster_limit", "min_age", "max_age", "active_count", "archived_at", // 0032
		"display_name", "slug", "colors"} // 0036
	// столбцы следующих миграций дописываются в конец — сверяется начало
	if got := queryStrings(t, db, viewColumnsSQL, "teams_read_teams"); !slices.Equal(got[:min(len(got), len(want))], want) {
		t.Fatalf("столбцы teams_read_teams:\n%q\nждали\n%q", got, want)
	}
	captain := identityUser(t, db, "read.columns@example.com", "read_columns")
	team := addTeam(t, db, captain, "Быки", "stavropol-byki")
	const row = `SELECT display_name || '|' || slug || '|' || coalesce(array_to_string(colors, ','), 'NULL')
		FROM teams_read_teams WHERE team_id = $1`
	if got := queryString(t, db, row, team); got != "Быки Ставрополь|stavropol-byki|NULL" {
		t.Fatalf("имя, slug, цвета = %s", got)
	}
	execArgs(t, db, `UPDATE teams SET colors = '{red,white}' WHERE id = $1`, team)
	if got := queryString(t, db, row, team); got != "Быки Ставрополь|stavropol-byki|red,white" {
		t.Fatalf("имя, slug, цвета = %s", got)
	}
}
