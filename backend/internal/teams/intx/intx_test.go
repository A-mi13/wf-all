package intx_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams/internal/app"
	"wf/backend/internal/teams/intx"
	"wf/backend/internal/teams/teamstest"
)

var testNow = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

// env — клон базы: owner — посев и держатели замков, as — роль прода, под которой зовётся операция.
type env struct {
	t     *testing.T
	owner *pgxpool.Pool
	as    *pgxpool.Pool
	city  uuid.UUID
	users int
}

func newEnv(t *testing.T, role string) *env {
	t.Helper()
	p := dbtest.NewPoolsAs(t, role)
	city, err := teamstest.SeedCity(context.Background(), p.Owner, teamstest.City{Code: "XA", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, owner: p.Owner, as: p.As, city: city}
}

// user — игрок города env: state live, hidden (период удаления) или banned (живая строка login).
func (e *env) user(state string) uuid.UUID {
	e.t.Helper()
	ctx := context.Background()
	e.users++
	uid, err := teamstest.SeedUser(ctx, e.owner, teamstest.User{Nick: fmt.Sprintf("hold_%d", e.users), CityID: e.city,
		Hidden: state == "hidden"})
	if err != nil {
		e.t.Fatal(err)
	}
	if state == "banned" {
		if err := teamstest.SeedRestriction(ctx, e.owner, uid, "login"); err != nil {
			e.t.Fatal(err)
		}
	}
	return uid
}

func (e *env) team(tm teamstest.Team) uuid.UUID {
	e.t.Helper()
	tm.CityID = e.city
	tid, err := teamstest.SeedTeam(context.Background(), e.owner, tm)
	if err != nil {
		e.t.Fatal(err)
	}
	return tid
}

func (e *env) vice(teamID, uid uuid.UUID) {
	e.t.Helper()
	if _, err := teamstest.SeedMember(context.Background(), e.owner, teamID, uid, "vice"); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) exec(sql string, args ...any) {
	e.t.Helper()
	if _, err := e.owner.Exec(context.Background(), sql, args...); err != nil {
		e.t.Fatal(err)
	}
}

// hold — HoldTeamInTx в своей закоммиченной db.InTx под ролью env.
func (e *env) hold(teamID uuid.UUID) (h intx.TeamHold, err error) {
	err = db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		h, err = intx.HoldTeamInTx(ctx, tx, teamID)
		return err
	})
	return h, err
}

func (e *env) mustHold(teamID uuid.UUID) intx.TeamHold {
	e.t.Helper()
	h, err := e.hold(teamID)
	if err != nil {
		e.t.Fatal(err)
	}
	return h
}

// holdAfter — держатель работает со строкой команды в своей транзакции владельца базы; HoldTeamInTx запускается, встаёт
// на замок, и только тогда держатель коммитит. Итог — то, что операция увидела после ожидания.
func (e *env) holdAfter(teamID uuid.UUID, holder func(ctx context.Context, tx pgx.Tx) error) intx.TeamHold {
	e.t.Helper()
	held, release, holderDone := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		holderDone <- db.InTx(context.Background(), e.owner, func(ctx context.Context, tx pgx.Tx) error {
			if err := holder(ctx, tx); err != nil {
				return err
			}
			close(held)
			<-release
			return nil
		})
	}()
	select {
	case <-held:
	case err := <-holderDone:
		e.t.Fatalf("держатель: %v", err)
	}
	type result struct {
		h   intx.TeamHold
		err error
	}
	got := make(chan result, 1)
	go func() {
		h, err := e.hold(teamID)
		got <- result{h, err}
	}()
	func() { // держатель отпускается и при t.Fatal ожидания: иначе закрытие пула ждало бы его
		defer close(release)
		teamstest.WaitLockWaiters(e.t, e.owner, 1)
	}()
	if err := <-holderDone; err != nil {
		e.t.Fatalf("держатель: %v", err)
	}
	r := <-got
	if r.err != nil {
		e.t.Fatal(r.err)
	}
	return r.h
}

// TestHoldTeamFacts — кто ведёт матч команды (спека matches §3.1, §3.9): статус × причина паузы × живость капитана и
// вице.
func TestHoldTeamFacts(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	outsider := e.user("live")
	for _, st := range []struct {
		status, pause         string
		captain, vice, create bool // живой капитан ведёт; живой вице ведёт; можно создавать
		alone                 bool // HasLeader без живого вице
	}{
		{status: "active", captain: true, vice: true, create: true, alone: true},
		{status: "paused", pause: "captain_away", captain: true, alone: true},
		{status: "paused", pause: "captain_banned", vice: true},
		{status: "paused", pause: "captain_deleted", vice: true},
		{status: "paused", pause: "captain_permit_revoked", vice: true},
		{status: "archived"},
	} {
		for _, capState := range []string{"live", "hidden", "banned"} {
			for _, viceState := range []string{"", "live", "hidden", "banned"} {
				name := fmt.Sprintf("%s %s, капитан %s, вице %q", st.status, st.pause, capState, viceState)
				capID := e.user(capState)
				tid := e.team(teamstest.Team{CaptainID: capID, Status: st.status, PauseReason: st.pause})
				viceID := uuid.Nil
				if viceState != "" {
					viceID = e.user(viceState)
					e.vice(tid, viceID)
				}
				h := e.mustHold(tid)
				capLive, viceLive := capState == "live", viceState == "live"
				if h.CaptainID != capID || h.CaptainLive != capLive || (h.LiveViceID != nil) != viceLive ||
					viceLive && *h.LiveViceID != viceID {
					t.Errorf("%s: факты %+v", name, h)
				}
				if got, want := h.Leader(capID), st.captain && capLive; got != want {
					t.Errorf("%s: капитан ведёт — %v, ждали %v", name, got, want)
				}
				if got, want := h.Leader(viceID), st.vice && viceLive; got != want {
					t.Errorf("%s: вице ведёт — %v, ждали %v", name, got, want)
				}
				if h.Leader(outsider) {
					t.Errorf("%s: ведёт посторонний", name)
				}
				if got, want := h.HasLeader(), st.alone || st.vice && viceLive; got != want {
					t.Errorf("%s: есть ведущий — %v, ждали %v", name, got, want)
				}
				if h.CanCreate() != st.create {
					t.Errorf("%s: можно создавать — %v", name, h.CanCreate())
				}
			}
		}
	}

	minAge, maxAge := 16, 40
	tid := e.team(teamstest.Team{CaptainID: e.user("live"), Format: "8x8", MinAge: &minAge, MaxAge: &maxAge, Version: 7,
		Status: "paused", PauseReason: "captain_away"})
	h := e.mustHold(tid)
	if h.TeamID != tid || h.CityID != e.city || h.Status != "paused" || h.PauseReason == nil ||
		*h.PauseReason != "captain_away" || h.PrimaryFormat != "8x8" || h.MinAge == nil || *h.MinAge != 16 ||
		h.MaxAge == nil || *h.MaxAge != 40 || h.Version != 7 {
		t.Fatalf("поля команды: %+v", h)
	}
	if h = e.mustHold(e.team(teamstest.Team{CaptainID: e.user("live")})); h.MinAge != nil || h.MaxAge != nil ||
		h.PauseReason != nil {
		t.Fatalf("без порогов и паузы: %+v", h)
	}
}

// TestHoldTeamViceRestrictions — живость решает действующая строка login: истёкший бан и ограничение другой возможности
// вице не снимают (users.status при этом ещё banned).
func TestHoldTeamViceRestrictions(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	for name, tc := range map[string]struct {
		capability, until string
		live              bool
	}{
		"бан истёк":         {"login", "now() - interval '1 second'", true},
		"бан срочный":       {"login", "now() + interval '1 hour'", false},
		"санкция captain":   {"captain", "NULL", true},
		"санкция на матчи":  {"create_match", "NULL", true},
		"бан без срока ещё": {"login", "NULL", false},
	} {
		tid, viceID := e.team(teamstest.Team{CaptainID: e.user("live")}), e.user("live")
		e.vice(tid, viceID)
		e.exec(`UPDATE users SET status = 'banned' WHERE id = $1`, viceID)
		e.exec(`INSERT INTO user_restrictions (id, user_id, capability, until, source_id, created_at)
			VALUES ($1, $2, $3, `+tc.until+`, $4, now() - interval '1 day')`, id.New(), viceID, tc.capability, id.New())
		if h := e.mustHold(tid); h.Leader(viceID) != tc.live {
			t.Errorf("%s: вице ведёт — %v, ждали %v", name, h.Leader(viceID), tc.live)
		}
	}
}

// TestHoldTeamVsPause — настоящий пересчёт статуса держит команду: операция ждёт и видит паузу и новую версию, а не
// снимок до ожидания. Под каждой ролью прода — FOR SHARE без 42501.
func TestHoldTeamVsPause(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"api", "worker", "admin"} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t, role)
			capID := e.user("live")
			if err := teamstest.SeedPermit(context.Background(), e.owner, capID, e.city); err != nil {
				t.Fatal(err)
			}
			tid := e.team(teamstest.Team{CaptainID: capID})
			before := e.mustHold(tid)
			if !before.CanCreate() || !before.Leader(capID) {
				t.Fatalf("до паузы: %+v", before)
			}
			e.exec(`UPDATE role_assignments SET revoked_at = now() WHERE user_id = $1`, capID)
			h := e.holdAfter(tid, func(ctx context.Context, tx pgx.Tx) error {
				return app.OnPermitChanged(ctx, tx, capID, e.city, testNow)
			})
			if h.Status != "paused" || h.PauseReason == nil || *h.PauseReason != "captain_permit_revoked" ||
				h.Version != before.Version+1 || h.CanCreate() || h.Leader(capID) || h.HasLeader() {
				t.Fatalf("после ожидания: %+v", h)
			}
		})
	}
}

// TestHoldTeamSeesViceBanned — бан вице закоммичен держателем замка, пока операция ждала: он лежит в таблице identity, и
// «замок и факты одним оператором» отдал бы вице живым.
func TestHoldTeamSeesViceBanned(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	viceID := e.user("live")
	tid := e.team(teamstest.Team{CaptainID: e.user("live"), Status: "paused", PauseReason: "captain_permit_revoked"})
	e.vice(tid, viceID)
	if h := e.mustHold(tid); !h.Leader(viceID) || !h.HasLeader() {
		t.Fatalf("до бана: %+v", h)
	}
	h := e.holdAfter(tid, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT id FROM teams WHERE id = $1 FOR UPDATE`, tid); err != nil {
			return err
		}
		return teamstest.SeedRestriction(ctx, tx, viceID, "login")
	})
	if h.LiveViceID != nil || h.Leader(viceID) || h.HasLeader() {
		t.Fatalf("после ожидания: %+v", h)
	}
}

// TestHoldTeamShared — два матча одной команды держат её одновременно (FOR SHARE), а решение по команде (FOR UPDATE)
// ждёт их обоих.
func TestHoldTeamShared(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	tid := e.team(teamstest.Team{CaptainID: e.user("live")})
	err := db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		if _, err := intx.HoldTeamInTx(ctx, tx, tid); err != nil {
			return err
		}
		if err := db.InTx(context.Background(), e.as, func(ctx context.Context, other pgx.Tx) error {
			if _, err := other.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
				return err
			}
			_, err := intx.HoldTeamInTx(ctx, other, tid)
			return err
		}); err != nil {
			return fmt.Errorf("второй FOR SHARE: %w", err)
		}
		_, err := e.owner.Exec(ctx, `SELECT id FROM teams WHERE id = $1 FOR UPDATE NOWAIT`, tid)
		if pe, ok := errors.AsType[*pgconn.PgError](err); !ok || pe.Code != "55P03" {
			return fmt.Errorf("строка команды не заперта (ждали 55P03): %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestHoldTeamErrors — нет команды — ErrTeamNotFound; обрыв запроса за «команды нет» не выдаётся.
func TestHoldTeamErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	if _, err := e.hold(uuid.New()); !errors.Is(err, intx.ErrTeamNotFound) {
		t.Fatalf("нет команды: %v", err)
	}
	tid := e.team(teamstest.Team{CaptainID: e.user("live")})
	err := db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		_, err := intx.HoldTeamInTx(canceled, tx, tid)
		return err
	})
	if !errors.Is(err, context.Canceled) || errors.Is(err, intx.ErrTeamNotFound) {
		t.Fatalf("отмена: %v", err)
	}
}

// TestIntxTxMismatch — tx другого db.InTx и ctx без транзакции — отказ; SAVEPOINT той же транзакции — можно.
func TestIntxTxMismatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	tid := e.team(teamstest.Team{CaptainID: e.user("live")})
	if err := db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		if err := db.InTx(context.Background(), e.as, func(_ context.Context, other pgx.Tx) error {
			if _, err := intx.HoldTeamInTx(ctx, other, tid); !errors.Is(err, intx.ErrTxMismatch) {
				t.Errorf("tx другого db.InTx: %v", err)
			}
			return nil
		}); err != nil {
			return err
		}
		if _, err := intx.HoldTeamInTx(context.Background(), tx, tid); !errors.Is(err, intx.ErrTxMismatch) {
			t.Errorf("ctx без транзакции: %v", err)
		}
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := intx.HoldTeamInTx(ctx, sp, tid); err != nil {
			t.Errorf("под SAVEPOINT: %v", err)
		}
		return sp.Rollback(ctx)
	}); err != nil {
		t.Fatal(err)
	}
}
