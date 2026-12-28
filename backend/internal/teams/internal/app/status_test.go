package app

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
	"wf/backend/internal/teams/teamstest"
)

// Пакет с базой: умолчание -parallel и уборка общих клонов — dbtest.Main.
func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

// statusNow — часы пересчёта (UTC, без дробей секунды).
var statusNow = time.Date(2026, 12, 14, 18, 30, 0, 0, time.UTC)

// wenv — клон базы под ролью прода (worker — пересчёт статуса подписчиком и сверкой, api — сценарии игрока): owner —
// посев и проверки.
type wenv struct {
	t     *testing.T
	owner *pgxpool.Pool
	as    *pgxpool.Pool
	city  uuid.UUID
}

func newWorkerEnv(t *testing.T) *wenv { t.Helper(); return newEnvAs(t, "worker") }

// newEnvAs — клон базы под ролью role (api — сценарии игрока, worker — подписчик и сверка) с городом XA.
func newEnvAs(t *testing.T, role string) *wenv {
	t.Helper()
	p := dbtest.NewPoolsAs(t, role)
	e := &wenv{t: t, owner: p.Owner, as: p.As}
	city, err := teamstest.SeedCity(context.Background(), p.Owner, teamstest.City{Code: "XA", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	e.city = city
	return e
}

func (e *wenv) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.owner.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *wenv) count(sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.owner.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

// user — игрок города env; permit — с живым допуском капитана в нём.
func (e *wenv) user(nick string, permit bool) uuid.UUID {
	e.t.Helper()
	ctx := context.Background()
	uid, err := teamstest.SeedUser(ctx, e.owner, teamstest.User{Nick: nick, CityID: e.city})
	if err != nil {
		e.t.Fatal(err)
	}
	if permit {
		if err := teamstest.SeedPermit(ctx, e.owner, uid, e.city); err != nil {
			e.t.Fatal(err)
		}
	}
	return uid
}

func (e *wenv) team(tm teamstest.Team) uuid.UUID {
	e.t.Helper()
	tm.CityID = e.city
	tid, err := teamstest.SeedTeam(context.Background(), e.owner, tm)
	if err != nil {
		e.t.Fatal(err)
	}
	return tid
}

func (e *wenv) member(teamID, uid uuid.UUID) {
	e.t.Helper()
	if _, err := teamstest.SeedMember(context.Background(), e.owner, teamID, uid, "member"); err != nil {
		e.t.Fatal(err)
	}
}

// ban — строка login (until nil — бессрочно).
func (e *wenv) ban(uid uuid.UUID, until *time.Time) {
	e.t.Helper()
	e.exec(`INSERT INTO user_restrictions (id, user_id, capability, until, source_id, created_at)
		VALUES ($1, $2, 'login', $3, $4, now())`, id.New(), uid, until, id.New())
	e.exec(`UPDATE users SET status = 'banned' WHERE id = $1`, uid)
}

// recompute — пересчёт статуса под замком команды в одной db.InTx под ролью worker.
func (e *wenv) recompute(teamID uuid.UUID) string {
	e.t.Helper()
	var out string
	if err := db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		out, err = recomputeLocked(ctx, tx, q, st, statusNow)
		return err
	}); err != nil {
		e.t.Fatalf("recomputeLocked: %v", err)
	}
	return out
}

// state — статус, причина паузы (пусто — NULL), версия команды.
func (e *wenv) state(teamID uuid.UUID) (status, reason string, version int64) {
	e.t.Helper()
	if err := e.owner.QueryRow(context.Background(), `SELECT status::text, coalesce(pause_reason, ''), version
		FROM teams WHERE id = $1`, teamID).Scan(&status, &reason, &version); err != nil {
		e.t.Fatal(err)
	}
	return status, reason, version
}

// events — события агрегата команды: тип и payload по порядку записи.
func (e *wenv) events(teamID uuid.UUID) []string {
	e.t.Helper()
	rows, err := e.owner.Query(context.Background(), `SELECT event_type || ' ' || payload::text FROM outbox
		WHERE aggregate_type = 'team' AND aggregate_id = $1 ORDER BY id`, teamID)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

// step — пересчёт и проверка: статус, причина, версия (+1 при смене), новые события.
func (e *wenv) step(teamID uuid.UUID, wantStatus, wantReason string, wantEvents ...string) {
	e.t.Helper()
	_, _, v0 := e.state(teamID)
	before := len(e.events(teamID))
	got := e.recompute(teamID)
	status, reason, v := e.state(teamID)
	if got != wantStatus || status != wantStatus || reason != wantReason {
		e.t.Fatalf("итог %q, в базе %q/%q; ждали %q/%q", got, status, reason, wantStatus, wantReason)
	}
	evs := e.events(teamID)[before:]
	if len(evs) != len(wantEvents) {
		e.t.Fatalf("события %v, ждали %v", evs, wantEvents)
	}
	for i, w := range wantEvents {
		if !startsWith(evs[i], w) {
			e.t.Fatalf("событие %d: %q, ждали %q", i, evs[i], w)
		}
	}
	// смена статуса или причины, архив — version + 1 ровно один раз; без изменений — версия та же
	wantV := v0
	if len(wantEvents) > 0 {
		wantV++
	}
	if v != wantV {
		e.t.Fatalf("версия %d → %d, ждали %d", v0, v, wantV)
	}
}

func startsWith(s, prefix string) bool { return len(s) >= len(prefix) && s[:len(prefix)] == prefix }

// TestRecomputeLocked — R13, Review Focus 3, ревью плана I4, I5: переходы статуса по фактам капитана, повтор без
// события, «пропал» переживает бан, истёкший срочный бан — не бан, авто-архив брошенной команды.
func TestRecomputeLocked(t *testing.T) {
	t.Parallel()
	e := newWorkerEnv(t)
	cap1 := e.user("st_cap1", true)
	t1 := e.team(teamstest.Team{CaptainID: cap1})
	e.member(t1, e.user("st_m1", false))

	e.step(t1, domain.StatusActive, "") // ничего не изменилось — ни записи, ни события
	future := time.Now().Add(24 * time.Hour)
	e.ban(cap1, &future)
	e.step(t1, domain.StatusPaused, domain.PauseCaptainBanned, `teams.paused {"city_id"`)
	e.step(t1, domain.StatusPaused, domain.PauseCaptainBanned) // повтор — без события
	e.exec(`UPDATE user_restrictions SET lifted_at = now() WHERE user_id = $1`, cap1)
	e.exec(`UPDATE users SET status = 'active' WHERE id = $1`, cap1)
	e.step(t1, domain.StatusActive, "", `teams.resumed {"city_id"`)
	e.exec(`UPDATE role_assignments SET revoked_at = now() WHERE user_id = $1`, cap1)
	e.step(t1, domain.StatusPaused, domain.PauseCaptainPermitRevoked, "teams.paused")
	// смена только причины паузы — тоже teams.paused
	if err := teamstest.SetStatus(context.Background(), e.owner, cap1, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	e.step(t1, domain.StatusPaused, domain.PauseCaptainDeleted, "teams.paused")
	// скрытый капитан при другом активном члене — пауза, не архив; одиночный скрытый — тоже не архив (отмена вернёт)
	if got := e.events(t1); !startsWith(got[len(got)-1], `teams.paused {"city_id": "`+e.city.String()+
		`", "team_id": "`+t1.String()+`", "pause_reason": "captain_deleted"}`) {
		t.Fatalf("payload паузы: %q", got[len(got)-1])
	}

	// ограничение captain при допуске
	cap2 := e.user("st_cap2", true)
	t2 := e.team(teamstest.Team{CaptainID: cap2})
	e.exec(`INSERT INTO user_restrictions (id, user_id, capability, source_id, created_at)
		VALUES ($1, $2, 'captain', $3, now())`, id.New(), cap2, id.New())
	e.step(t2, domain.StatusPaused, domain.PauseCaptainPermitRevoked, "teams.paused")

	// Review Focus 3: away_since переживает бан и возвращается после его снятия
	cap3 := e.user("st_cap3", true)
	t3 := e.team(teamstest.Team{CaptainID: cap3})
	e.exec(`UPDATE teams SET away_since = now() - interval '1 day' WHERE id = $1`, t3)
	e.step(t3, domain.StatusPaused, domain.PauseCaptainAway, "teams.paused")
	e.ban(cap3, &future)
	e.step(t3, domain.StatusPaused, domain.PauseCaptainBanned, "teams.paused")
	e.exec(`UPDATE user_restrictions SET lifted_at = now() WHERE user_id = $1`, cap3)
	e.step(t3, domain.StatusPaused, domain.PauseCaptainAway, "teams.paused")
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND away_since IS NOT NULL`, t3); n != 1 {
		t.Fatal("away_since потерян")
	}

	// ревью плана I5: срочный бан истёк (строка login с until в прошлом), users.status ещё banned — не captain_banned
	cap4 := e.user("st_cap4", true)
	t4 := e.team(teamstest.Team{CaptainID: cap4})
	past := time.Now().Add(-time.Hour)
	e.ban(cap4, &past)
	e.step(t4, domain.StatusActive, "")
	// одиночный скрытый капитан — пауза, не архив
	cap5 := e.user("st_cap5", true)
	t5 := e.team(teamstest.Team{CaptainID: cap5})
	if err := teamstest.SetStatus(context.Background(), e.owner, cap5, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	e.step(t5, domain.StatusPaused, domain.PauseCaptainDeleted, "teams.paused")
	// срочный бан одиночного капитана — пауза, не архив
	cap6 := e.user("st_cap6", true)
	t6 := e.team(teamstest.Team{CaptainID: cap6})
	e.ban(cap6, &future)
	e.step(t6, domain.StatusPaused, domain.PauseCaptainBanned, "teams.paused")
}

// TestRecomputeAbandoned — авто-архив (П9, ревью плана I4): удалённый капитан один (команда уже на паузе
// captain_deleted — F1) или бессрочный бан одиночного — archived/abandoned, ссылка отозвана, открытые приглашение и
// заявка — cancelled/team_abandoned без 23514, member_left {team_abandoned}; при другом активном члене — пауза.
func TestRecomputeAbandoned(t *testing.T) {
	t.Parallel()
	e := newWorkerEnv(t)
	ctx := context.Background()
	gone := e.user("ab_cap", true)
	tm := e.team(teamstest.Team{CaptainID: gone, Status: domain.StatusPaused, PauseReason: domain.PauseCaptainDeleted})
	e.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone)
	invited, applicant := e.user("ab_inv", false), e.user("ab_req", false)
	if _, err := teamstest.SeedInvitation(ctx, e.owner, tm, invited, gone, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := teamstest.SeedRequest(ctx, e.owner, tm, applicant, "request", time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := teamstest.SeedLink(ctx, e.owner, tm, gone); err != nil {
		t.Fatal(err)
	}
	e.step(tm, domain.StatusArchived, "", `teams.disbanded {"city_id"`, `teams.member_left {"reason": "team_abandoned"`)
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND archive_reason = 'abandoned' AND away_since IS NULL`,
		tm); n != 1 {
		t.Fatal("archive_reason не abandoned")
	}
	if got := e.events(tm); !startsWith(got[0], `teams.disbanded {"city_id": "`+e.city.String()+`", "team_id": "`+
		tm.String()+`", "archive_reason": "abandoned"}`) {
		t.Fatalf("payload архива: %q", got[0])
	}
	if n := e.count(`SELECT count(*) FROM team_join_requests WHERE team_id = $1 AND status = 'cancelled'
		AND close_reason = 'team_abandoned'`, tm); n != 2 {
		t.Fatalf("закрыто обращений %d, ждали 2", n)
	}
	if n := e.count(`SELECT count(*) FROM team_invite_links WHERE team_id = $1 AND revoked_at IS NULL`, tm); n != 0 {
		t.Fatal("ссылка не отозвана")
	}
	if n := e.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND status = 'left'
		AND leave_reason = 'team_abandoned'`, tm); n != 1 {
		t.Fatal("капитан не ушёл с team_abandoned")
	}
	e.step(tm, domain.StatusArchived, "") // архивная — без изменений

	// бессрочный бан одиночного активного капитана — архив сразу
	banned := e.user("ab_ban", true)
	tb := e.team(teamstest.Team{CaptainID: banned})
	e.ban(banned, nil)
	e.step(tb, domain.StatusArchived, "", "teams.disbanded", "teams.member_left")

	// удалённый капитан при другом активном не скрытом члене — пауза
	gone2 := e.user("ab_cap2", true)
	t2 := e.team(teamstest.Team{CaptainID: gone2})
	e.member(t2, e.user("ab_m2", false))
	e.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone2)
	e.step(t2, domain.StatusPaused, domain.PauseCaptainDeleted, "teams.paused")
	// единственный другой член в периоде удаления — места не держит: архив
	gone3 := e.user("ab_cap3", true)
	t3 := e.team(teamstest.Team{CaptainID: gone3})
	hidden := e.user("ab_hid", false)
	e.member(t3, hidden)
	if err := teamstest.SetStatus(ctx, e.owner, hidden, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone3)
	e.step(t3, domain.StatusArchived, "", "teams.disbanded", "teams.member_left", "teams.member_left")

	// открытые передача и запрос брошенной команды закрывает система: в событиях — их участники
	gone4, hidden4 := e.user("ab_cap4", true), e.user("ab_hid4", false)
	t4 := e.team(teamstest.Team{CaptainID: gone4})
	e.member(t4, hidden4)
	if err := teamstest.SetStatus(ctx, e.owner, hidden4, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	if _, err := teamstest.SeedTransfer(ctx, e.owner, t4, gone4, hidden4, "pending", statusNow.Add(time.Hour), uuid.Nil); err != nil {
		t.Fatal(err)
	}
	if _, err := teamstest.SeedClaim(ctx, e.owner, t4, hidden4); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone4)
	e.recompute(t4)
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided cancelled", "teams.claim_decided withdrawn")
}

// TestCandidacy — факты кандидата из базы (Р53): капитан приостановленной captain_permit_revoked команды того же
// города — captain_elsewhere_in_city; архивной — нет; бан — живая строка login.
func TestCandidacy(t *testing.T) {
	t.Parallel()
	e := newWorkerEnv(t)
	capA := e.user("cd_cap", true)
	ta := e.team(teamstest.Team{CaptainID: capA})
	cand := e.user("cd_cand", false)
	check := func(uid uuid.UUID, want ...string) {
		t.Helper()
		var got []string
		if err := db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
			q := teamsdb.New(tx)
			st, err := lockState(ctx, q, ta)
			if err != nil {
				return err
			}
			got, err = candidacy(ctx, q, st, uid)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("candidacy %v, ждали %v", got, want)
		}
	}
	check(cand, domain.CandidacyNotMember, domain.CandidacyNoPermit)
	e.member(ta, cand)
	check(cand, domain.CandidacyNoPermit)
	if err := teamstest.SeedPermit(context.Background(), e.owner, cand, e.city); err != nil {
		t.Fatal(err)
	}
	check(cand)
	e.team(teamstest.Team{CaptainID: cand, Status: domain.StatusPaused, PauseReason: domain.PauseCaptainPermitRevoked})
	check(cand, domain.CandidacyCaptainElsewhere)
	future := time.Now().Add(time.Hour)
	e.ban(cand, &future)
	e.exec(`INSERT INTO user_restrictions (id, user_id, capability, source_id, created_at)
		VALUES ($1, $2, 'captain', $3, now())`, id.New(), cand, id.New())
	check(cand, domain.CandidacyBanned, domain.CandidacyRestricted, domain.CandidacyCaptainElsewhere)
}
