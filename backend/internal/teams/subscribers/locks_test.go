package subscribers_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Удаление аккаунта ∥ удаление из состава (спека §3.16): внешняя транзакция держит команду; удаление капитаном встаёт
// в очередь первым, доставка identity.user_deleted (роль worker) — второй; итог — одна закрывающая запись членства
// (removed или left/account_deleted), один member_left, без 40P01. Строки team_members раньше teams в подписчике дали бы
// взаимную блокировку на каждом прогоне.
func TestUserDeletedVsRemove(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	ctx := context.Background()
	s := newSeed(t, p.Owner)
	capID, gone := s.user("ur_cap"), s.user("ur_gone")
	teamID := s.team(capID)
	s.member(teamID, gone, "member")

	cfg := p.Owner.Config().Copy()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE api")
		return err
	}
	api, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	clk := clocktest.New(time.Now().UTC())
	svc := teams.New(teams.Deps{DB: api, Clock: clk, Geo: geo.New(api), InviteKeys: teamstest.TestRing(t),
		Identity: teamstest.Identity(t, api, clk)})
	deliver := deliverer(t, p.As)

	release := teamstest.HoldTeam(t, p.Owner, teamID)
	removed, delivered := make(chan error, 1), make(chan error, 1)
	go func() { removed <- svc.RemoveMember(ctx, capID, teamID, gone, "other") }()
	teamstest.WaitLockWaiters(t, p.Owner, 1)
	go func() { delivered <- deliver(gone) }()
	teamstest.WaitLockWaiters(t, p.Owner, 2)
	release()
	for _, err := range []error{<-removed, <-delivered} {
		if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == "40P01" {
			t.Fatalf("взаимная блокировка: %v", err)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if n := s.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status <> 'active'`,
		teamID, gone); n != 1 {
		t.Fatalf("закрывающих записей %d", n)
	}
	if n := s.count(`SELECT count(*) FROM outbox WHERE event_type = 'teams.member_left' AND aggregate_id = $1`,
		teamID); n != 1 {
		t.Fatalf("member_left %d", n)
	}
}
