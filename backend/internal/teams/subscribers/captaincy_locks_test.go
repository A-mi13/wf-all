package subscribers_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// TestPermitGrantedVsRemove — §3.16, R14 (ревью плана m2): внешняя транзакция держит команду; удаление принимающего
// капитаном (api) и доставка captain_permit_granted (worker) встают в очередь в обоих порядках. Итог — передача
// cancelled (удаление первым) или капитан сменился и удаление отклонено (бывший капитан удалять не вправе), без 40P01.
// Подписчик, взявший передачу раньше команды, дал бы взаимную блокировку в порядке «удаление первым».
func TestPermitGrantedVsRemove(t *testing.T) {
	t.Parallel()
	for _, order := range []string{"remove_first", "deliver_first"} {
		t.Run(order, func(t *testing.T) {
			t.Parallel()
			p := dbtest.NewPoolsAs(t, "worker")
			ctx := context.Background()
			s := newSeed(t, p.Owner)
			svc := apiService(t, p.Owner)
			deliver := captaincyDeliverer(t, p.As)
			capID, r := s.captain("pr_cap"), s.captain("pr_r")
			tid := s.team(capID)
			s.member(tid, r, "member")
			trID, appID := s.awaiting(tid, capID, r)
			ev := identity.CaptainPermitGranted(application(appID), r, s.city)

			release := teamstest.HoldTeam(t, p.Owner, tid)
			removed, delivered := make(chan error, 1), make(chan error, 1)
			remove := func() { removed <- svc.RemoveMember(ctx, capID, tid, r, "other") }
			deliverIt := func() { delivered <- deliver(ev) }
			first, second := remove, deliverIt
			if order == "deliver_first" {
				first, second = deliverIt, remove
			}
			go first()
			teamstest.WaitLockWaiters(t, p.Owner, 1)
			go second()
			teamstest.WaitLockWaiters(t, p.Owner, 2)
			release()
			errRemove, errDeliver := <-removed, <-delivered
			for _, err := range []error{errRemove, errDeliver} {
				if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == "40P01" {
					t.Fatalf("взаимная блокировка: %v", err)
				}
			}
			if errDeliver != nil {
				t.Fatalf("доставка: %v", errDeliver)
			}
			switch got := s.transfer(trID); {
			case errRemove == nil:
				if got != "cancelled/" || s.captainOf(tid) != capID {
					t.Fatalf("удаление первым: передача %s, капитан %v", got, s.captainOf(tid))
				}
			case errors.Is(errRemove, teams.ErrForbiddenRole):
				if got != "accepted/" || s.captainOf(tid) != r {
					t.Fatalf("доставка первой: передача %s, капитан %v", got, s.captainOf(tid))
				}
			default:
				t.Fatalf("удаление: %v", errRemove)
			}
		})
	}
}

// TestPermitGrantedOwnTeamRace — передача контроллера (бриф Task 5): принимающий создаёт свою команду в городе между
// candidacy и записью капитана при доставке captain_permit_granted — 23505 teams_one_per_captain_per_city под точкой
// сохранения → передача failed/captain_elsewhere_in_city, капитан прежний, доставка без ошибки (не бесконечный повтор).
func TestPermitGrantedOwnTeamRace(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	ctx := context.Background()
	s := newSeed(t, p.Owner)
	deliver := captaincyDeliverer(t, p.As)
	capID, r := s.captain("or_cap"), s.captain("or_r")
	tid := s.team(capID)
	s.member(tid, r, "member")
	trID, appID := s.awaiting(tid, capID, r)

	// своя команда принимающего — в незакоммиченной транзакции: candidacy её не видит, SetCaptain ждёт индекс
	own, err := p.Owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = own.Rollback(context.Background()) })
	if _, err := teamstest.SeedTeam(ctx, own, teamstest.Team{CityID: s.city, CaptainID: r}); err != nil {
		t.Fatal(err)
	}
	delivered := make(chan error, 1)
	go func() { delivered <- deliver(identity.CaptainPermitGranted(application(appID), r, s.city)) }()
	teamstest.WaitLockWaiters(t, p.Owner, 1)
	if err := own.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-delivered; err != nil {
		t.Fatalf("доставка: %v", err)
	}
	if got := s.transfer(trID); got != "failed/captain_elsewhere_in_city" || s.captainOf(tid) != capID {
		t.Fatalf("передача %s, капитан %v", got, s.captainOf(tid))
	}
	if n := s.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.captain_changed'`,
		tid); n != 0 {
		t.Fatal("captain_changed из отката к точке сохранения попало в outbox")
	}
}
