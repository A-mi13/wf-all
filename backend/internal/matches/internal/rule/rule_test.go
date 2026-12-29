package rule_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/matches/internal/rule"
	"wf/backend/internal/platform/testkit/dbtest"
)

func labels[T ~string](vals []T) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = string(v)
	}
	return out
}

// Перечисления, которые хранит база типом: значения и порядок — как в pg_enum. Порядок важен: уровни база сравнивает
// (min_skill <= max_skill).
func TestEnumsMatchDatabaseTypes(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	for typ, got := range map[string][]string{
		"match_type":              labels(rule.Types),
		"match_visibility":        labels(rule.Visibilities),
		"match_status":            labels(rule.Statuses),
		"match_side":              labels(rule.Sides),
		"match_format":            labels(rule.Formats),
		"player_position":         labels(rule.Positions),
		"skill_level":             labels(rule.Skills),
		"match_participant_state": labels(rule.ParticipantStates),
	} {
		var want []string
		if err := pool.QueryRow(context.Background(), `SELECT array_agg(e.enumlabel::text ORDER BY e.enumsortorder)
			FROM pg_type t JOIN pg_enum e ON e.enumtypid = t.oid WHERE t.typname = $1`, typ).Scan(&want); err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: в коде %q, в базе %q", typ, got, want)
		}
	}
}

var quoted = regexp.MustCompile(`'([^']*)'`)

// checkDef — выражение CHECK-ограничения имени name.
func checkDef(t *testing.T, pool *pgxpool.Pool, name string) string {
	t.Helper()
	var def string
	if err := pool.QueryRow(context.Background(), `SELECT pg_get_constraintdef(oid) FROM pg_constraint
		WHERE conname = $1 AND contype = 'c'`, name).Scan(&def); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return def
}

// Коды, которые база хранит текстом: значения кода — ровно список CHECK.
func TestCodesMatchDatabaseChecks(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	for name, vals := range map[string][]string{
		"matches_cancel_code":         labels(rule.CancelCodes),
		"matches_cancel_source":       labels(rule.CancelSources),
		"match_participants_end_code": labels(rule.EndCodes),
		"match_participants_source":   labels(rule.EntrySources),
		"match_challenges_close_code": labels(rule.ChallengeCloseCodes),
	} {
		var want []string
		for _, m := range quoted.FindAllStringSubmatch(checkDef(t, pool, name), -1) {
			want = append(want, m[1])
		}
		got := slices.Sorted(slices.Values(vals))
		slices.Sort(want)
		if len(want) == 0 || !slices.Equal(got, want) {
			t.Errorf("%s: в коде %q, в базе %q", name, got, want)
		}
	}
}

// Перечисления, которых в базе нет: списки спеки, выписанные руками (§3.3, §3.8, §5.2, §6.1, §9).
func TestCodeOnlyEnums(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name      string
		got, want []string
	}{
		{"SeatState", labels(rule.SeatStates), []string{"free", "held", "taken"}},
		{"Daypart", labels(rule.Dayparts), []string{"early", "morning", "day", "evening", "night"}},
		{"RosterChange", labels(rule.RosterChanges), []string{"joined", "left", "promoted", "added", "offer_expired",
			"reschedule_dropped", "team_left", "account_gone"}},
		{"JoinBlock", labels(rule.JoinBlocks), []string{"not_open", "restricted", "age_not_allowed", "removed", "rejected",
			"exit_limit"}},
		{"живые состояния", labels(rule.LiveStates), []string{"invited", "requested", "waitlist", "offered", "confirmed"}},
	} {
		if !slices.Equal(c.got, c.want) {
			t.Errorf("%s: %q, ждали %q", c.name, c.got, c.want)
		}
	}
	for _, s := range rule.ParticipantStates {
		if s.Live() != slices.Contains(rule.LiveStates, s) {
			t.Errorf("%s: Live() = %v", s, s.Live())
		}
	}
}

// Числа плана (Global Constraints, спека §11).
func TestNumbers(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		format                rule.Format
		field, minimum, seats int // seats — при запасе 2
	}{
		{rule.Format5x5, 5, 8, 14}, {rule.Format6x6, 6, 10, 16}, {rule.Format7x7, 7, 10, 18},
		{rule.Format8x8, 8, 12, 20}, {rule.Format9x9, 9, 14, 22}, {rule.Format11x11, 11, 20, 26},
		{"4x4", 0, 0, 0}, {"", 0, 0, 0},
	} {
		if f, m, s := rule.FieldPlayers(c.format), rule.DefaultMinimum(c.format), rule.FormatFits(c.format, 2); f != c.field ||
			m != c.minimum || s != c.seats {
			t.Errorf("%q: поле %d, минимум %d, мест %d — ждали %+v", c.format, f, m, s, c)
		}
	}
	for _, c := range []struct {
		name      string
		got, want time.Duration
	}{
		{"длительность, не меньше", rule.MinDuration, 30 * time.Minute},
		{"длительность, не больше", rule.MaxDuration, 8 * time.Hour},
		{"горизонт", rule.Horizon, 60 * 24 * time.Hour},
		{"публикация", rule.PublishLead, time.Hour},
		{"первое предупреждение", rule.WarnFirstLead, 8 * time.Hour},
		{"второе предупреждение", rule.WarnSecondLead, 3 * time.Hour},
		{"кто первый", rule.QueueOpenLead, 3 * time.Hour},
		{"решение по минимуму", rule.DecisionLead, 2 * time.Hour},
		{"системная отмена", rule.SystemCancelLead, time.Hour},
		{"без проверки: публикация", rule.QuorumPublishLead, 3 * time.Hour},
		{"без проверки: перенос", rule.QuorumMoveLead, 4 * time.Hour},
		{"предложение", rule.OfferLong, 2 * time.Hour},
		{"предложение незадолго", rule.OfferShort, 30 * time.Minute},
		{"граница двух предложений", rule.OfferLongLead, 24 * time.Hour},
		{"expired", rule.ExpireAfter, 72 * time.Hour},
		{"черновик", rule.DraftTTL, 7 * 24 * time.Hour},
		{"связь карточек", rule.CardsTTL, 7 * 24 * time.Hour},
		{"пороги", rule.ThresholdsEvery, 24 * time.Hour},
		{"зазор поля", rule.PitchGap, 10 * time.Minute},
		{"кэш ленты", rule.FeedCacheTTL, time.Minute},
		{"вызов", rule.ChallengeTTL, 48 * time.Hour},
		{"срочный перенос", rule.RescheduleUrgentLead, 24 * time.Hour},
		{"ранний старт — до, от начала суток", rule.EarlyStartBefore, 10 * time.Hour},
		{"ночь — с, от начала суток", rule.NightFrom, 22 * time.Hour},
		{"ночь — до, от начала суток", rule.NightTo, 9 * time.Hour},
		{"ночное предупреждение", rule.NightWarnAt, 21 * time.Hour},
		{"утро", rule.MorningFrom, 6 * time.Hour},
		{"день", rule.DayFrom, 12 * time.Hour},
		{"вечер", rule.EveningFrom, 17 * time.Hour},
		{"поздно", rule.LateFrom, 22 * time.Hour},
	} {
		if c.got != c.want {
			t.Errorf("%s: %v, ждали %v", c.name, c.got, c.want)
		}
	}
	for name, c := range map[string][2]int{
		"запас": {rule.MaxBench, 5}, "минимум": {rule.MinPlayers, 2}, "матчей команды": {rule.TeamUpcomingLimit, 10},
		"матчей создателя": {rule.CreatorUpcomingLimit, 10}, "на день игры": {rule.TeamDayLimit, 2},
		"черновиков": {rule.TeamDraftLimit, 10}, "выходов из детских": {rule.MinorExitLimit, 3}, "дней ленты": {rule.FeedMaxDays, 31},
		"минут у вратаря, от": {rule.GKMinutesMin, 5}, "минут у вратаря, до": {rule.GKMinutesMax, 30},
		"голов у вратаря, от": {rule.GKGoalsMin, 1}, "голов у вратаря, до": {rule.GKGoalsMax, 5},
		"описание": {rule.DescriptionMax, 500}, "комментарий отмены": {rule.CancelNoteMax, 200},
	} {
		if c[0] != c[1] {
			t.Errorf("%s: %d, ждали %d", name, c[0], c[1])
		}
	}
	if rule.RentMaxMinor != 1_000_000_000_000 {
		t.Errorf("предел аренды: %d", int64(rule.RentMaxMinor))
	}
}

// insertMatch — допустимый матч 5x5 без запаса: $2 — старт, $3 — конец, $4 — статус, $5 — занимает ли поле.
const insertMatch = `INSERT INTO matches (id, slug, city_id, pitch_id, type, visibility, status, format, home_team_id, starts_at,
	ends_at, blocks_pitch, is_minor, is_free, gk_rotation, bench_per_side, bench_pays, min_players, created_by,
	reschedule_count, quorum_check, quorum_warned_stage, version, edit_version, schedule_version, published_at, cancelled_at,
	cancel_code, cancel_source, created_at, updated_at)
SELECT gen_random_uuid(), $1, t.city_id, p.id, 'pickup', 'public', $4::text::match_status, '5x5', t.id, $2::timestamptz,
	$3::timestamptz, $5, false, true, false, 0, true, 8, t.captain_id, 0, true, 0, 1, 1, 1,
	CASE WHEN $4 <> 'draft' THEN now() END, CASE WHEN $4 = 'cancelled' THEN now() END,
	CASE WHEN $4 = 'cancelled' THEN 'pitch_gone' END, CASE WHEN $4 = 'cancelled' THEN 'system' END, now(), now()
  FROM teams t CROSS JOIN pitches p
RETURNING id::text`

// world — чистая база с одной командой и одним полем.
func world(t *testing.T) *pgxpool.Pool {
	t.Helper()
	pool := dbtest.NewPool(t)
	for _, q := range []string{
		`INSERT INTO users (email, email_verified_at, nickname, birth_date) VALUES ('c@example.com', now(), 'rule_captain', '2000-01-01')`,
		`INSERT INTO teams (id, city_id, name, display_name, slug, captain_id, primary_format, roster_limit, status, version,
			created_at, updated_at) SELECT gen_random_uuid(), c.id, 'Быки', 'Быки', 'byki', u.id, '5x5', 12, 'active', 1, now(), now()
			FROM cities c, users u WHERE c.slug = 'stavropol'`,
		`INSERT INTO pitches (id, city_id, name, address, location, surface, kind, formats, submitted_by, status,
			reviewed_by_staff_id, reviewed_by_label, reviewed_at, created_at, updated_at)
			SELECT gen_random_uuid(), t.city_id, 'Поле', 'ул. Мира, 1', ST_GeogFromText('SRID=4326;POINT(41.97 45.04)'),
			'artificial', 'outdoor', '{5x5}', t.captain_id, 'published', gen_random_uuid(), 'Мария К.', now(), now(), now()
			FROM teams t`,
	} {
		if _, err := pool.Exec(context.Background(), q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	return pool
}

func pgCode(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code + " " + pg.ConstraintName
	}
	return fmt.Sprint(err)
}

var start = time.Date(2027, 1, 15, 17, 0, 0, 0, time.UTC)

// Зазор поля (§5.2): rule.PitchGap — ровно то, на что триггер matches_set_slot продлевает интервал. Следующий матч
// раньше зазора — 23P01, ровно через зазор — можно; черновик, отменённый, закончившийся и матч на поле без брони поля
// не занимают, а новый матч без брони встаёт поверх занятого.
func TestMatchesOverlap(t *testing.T) {
	t.Parallel()
	pool := world(t)
	ctx := context.Background()
	end := start.Add(time.Hour)
	n := 0
	add := func(from, to time.Time, status string, blocks bool) (id string, err error) {
		n++
		err = pool.QueryRow(ctx, insertMatch, fmt.Sprintf("m%09d", n), from, to, status, blocks).Scan(&id)
		return id, err
	}
	first, err := add(start, end, "scheduled", true)
	if err != nil {
		t.Fatal(err)
	}
	var gap time.Duration
	if err := pool.QueryRow(ctx, `SELECT upper(slot) - ends_at FROM matches WHERE id = $1`, first).Scan(&gap); err != nil {
		t.Fatal(err)
	}
	if gap != rule.PitchGap {
		t.Fatalf("rule.PitchGap = %v, триггер продлевает на %v", rule.PitchGap, gap)
	}

	const busy = "23P01 matches_no_pitch_overlap"
	for _, c := range []struct {
		name     string
		from, to time.Time
		status   string
		blocks   bool
		busy     bool
	}{
		{"раньше зазора на секунду", end.Add(rule.PitchGap - time.Second), end.Add(2 * time.Hour), "scheduled", true, true},
		{"до матча без зазора", start.Add(-time.Hour), start.Add(-rule.PitchGap + time.Second), "confirmed", true, true},
		{"ровно через зазор", end.Add(rule.PitchGap), end.Add(2 * time.Hour), "scheduled", true, false},
		{"до матча ровно за зазор", start.Add(-time.Hour), start.Add(-rule.PitchGap), "live", true, false},
		{"черновик", start, end, "draft", true, false},
		{"отменённый", start, end, "cancelled", true, false},
		{"ждёт протокола", start, end, "awaiting_report", true, false},
		{"поле без брони", start, end, "scheduled", false, false},
	} {
		_, err := add(c.from, c.to, c.status, c.blocks)
		if c.busy && pgCode(err) != busy || !c.busy && err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// и наоборот: занявшие место черновик, отменённый и матч без брони не мешают опубликованному
	day := start.AddDate(0, 0, 1)
	for _, s := range []struct {
		status string
		blocks bool
	}{{"draft", true}, {"cancelled", true}, {"scheduled", false}} {
		if _, err := add(day, day.Add(time.Hour), s.status, s.blocks); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := add(day, day.Add(time.Hour), "scheduled", true); err != nil {
		t.Errorf("поверх не блокирующих: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE matches SET status = 'scheduled', published_at = now()
		WHERE status = 'draft' AND starts_at = $1`, day); pgCode(err) != busy {
		t.Errorf("публикация черновика на занятое время: %v", err)
	}
}

// Две вставки на одно время разом: вторая ждёт исхода первой и получает 23P01, а не проходит.
func TestMatchesOverlapConcurrent(t *testing.T) {
	t.Parallel()
	pool := world(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	first, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = first.Rollback(context.Background()) }()
	if _, err := first.Exec(ctx, insertMatch, "first00000", start, start.Add(time.Hour), "scheduled", true); err != nil {
		t.Fatal(err)
	}
	second, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pid := second.Conn().PgConn().PID()
	done := make(chan error, 1)
	go func() {
		defer second.Release()
		_, err := second.Exec(ctx, insertMatch, "second0000", start, start.Add(time.Hour), "scheduled", true)
		done <- err
	}()
	for waiting := false; !waiting; {
		select {
		case err := <-done:
			t.Fatalf("вторая вставка не ждала первую: %v", err)
		default:
		}
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE pid = $1 AND NOT granted)`, pid).
			Scan(&waiting); err != nil {
			t.Fatal(err) // срок ctx ограничивает и этот цикл
		}
	}
	if err := first.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; pgCode(err) != "23P01 matches_no_pitch_overlap" {
		t.Fatalf("вторая вставка: %v", err)
	}
}

// Границы чисел в коде и в CHECK — одни и те же: на границе база пускает, за ней — отказ.
func TestNumbersMatchChecks(t *testing.T) {
	t.Parallel()
	pool := world(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, insertMatch, "bounds0000", start, start.Add(time.Hour), "scheduled", true); err != nil {
		t.Fatal(err)
	}
	try := func(set string, args ...any) string {
		t.Helper()
		var res string
		if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE matches SET `+set, args...)
			res = pgCode(err)
			return errRollback
		}); !errors.Is(err, errRollback) {
			t.Fatal(err)
		}
		return res
	}
	want := func(name, got, code string) {
		t.Helper()
		if got != code {
			t.Errorf("%s: %s, ждали %s", name, got, code)
		}
	}
	const ok = "<nil>"
	for _, f := range rule.Formats {
		for bench := 0; bench <= rule.MaxBench; bench++ {
			const set = `format = $1::text::match_format, bench_per_side = $2, min_players = $3`
			name := string(f) + " + " + strconv.Itoa(bench)
			want(name, try(set, string(f), bench, rule.FormatFits(f, bench)), ok)
			want(name+", минимум больше состава", try(set, string(f), bench, rule.FormatFits(f, bench)+1), "23514 matches_min_players")
			want(name+", минимум", try(set, string(f), bench, rule.MinPlayers), ok)
			want(name+", минимум меньше двух", try(set, string(f), bench, rule.MinPlayers-1), "23514 matches_min_players")
		}
		if m := rule.DefaultMinimum(f); m < rule.MinPlayers || m > rule.FormatFits(f, 0) {
			t.Errorf("%s: минимум по умолчанию %d не помещается без запаса", f, m)
		}
	}
	for _, c := range []struct {
		column, constraint string
		min, max           int
	}{
		{"gk_rotation_minutes", "matches_gk_minutes", rule.GKMinutesMin, rule.GKMinutesMax},
		{"gk_rotation_goals", "matches_gk_goals", rule.GKGoalsMin, rule.GKGoalsMax},
	} {
		set := `gk_rotation = true, ` + c.column + ` = $1`
		want(c.column+", меньше", try(set, c.min-1), "23514 "+c.constraint)
		want(c.column+", от", try(set, c.min), ok)
		want(c.column+", до", try(set, c.max), ok)
		want(c.column+", больше", try(set, c.max+1), "23514 "+c.constraint)
	}
	want("запас сверх", try(`bench_per_side = $1`, rule.MaxBench+1), "23514 matches_bench_per_side")
	const duration = `ends_at = starts_at + $1::interval`
	want("короткий", try(duration, rule.MinDuration), ok)
	want("короче", try(duration, rule.MinDuration-time.Second), "23514 matches_duration_sane")
	want("длинный", try(duration, rule.MaxDuration), ok)
	want("длиннее", try(duration, rule.MaxDuration+time.Second), "23514 matches_duration_sane")
	want("описание", try(`description = $1`, strings.Repeat("ё", rule.DescriptionMax)), ok)
	want("описание сверх", try(`description = $1`, strings.Repeat("ё", rule.DescriptionMax+1)), "23514 matches_description_len")
	const note = `status = 'cancelled', cancelled_at = now(), cancel_code = 'pitch_gone', cancel_source = 'system', cancel_note = $1`
	want("комментарий", try(note, strings.Repeat("ё", rule.CancelNoteMax)), ok)
	want("комментарий сверх", try(note, strings.Repeat("ё", rule.CancelNoteMax+1)), "23514 matches_cancel_note_len")
	const rent = `is_free = false, currency = 'RUB', rent_total_minor = $1`
	want("аренда", try(rent, int64(rule.RentMaxMinor)), ok)
	want("аренда сверх", try(rent, int64(rule.RentMaxMinor)+1), "23514 matches_rent_max")
}

var errRollback = errors.New("откат")
