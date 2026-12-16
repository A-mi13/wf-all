package subscribers_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams/subscribers"
	"wf/backend/internal/teams/teamstest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

// seed — посев пулом владельца (в обход прав ролей).
type seed struct {
	t     *testing.T
	owner *pgxpool.Pool
	city  uuid.UUID
}

func newSeed(t *testing.T, owner *pgxpool.Pool) *seed {
	t.Helper()
	city, err := teamstest.SeedCity(context.Background(), owner, teamstest.City{Code: "SU", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return &seed{t: t, owner: owner, city: city}
}

func (s *seed) user(nick string) uuid.UUID {
	s.t.Helper()
	uid, err := teamstest.SeedUser(context.Background(), s.owner, teamstest.User{Nick: nick, CityID: s.city})
	if err != nil {
		s.t.Fatal(err)
	}
	return uid
}

func (s *seed) team(capID uuid.UUID) uuid.UUID {
	s.t.Helper()
	id, err := teamstest.SeedTeam(context.Background(), s.owner, teamstest.Team{CityID: s.city, CaptainID: capID})
	if err != nil {
		s.t.Fatal(err)
	}
	return id
}

func (s *seed) member(teamID, uid uuid.UUID, role string) {
	s.t.Helper()
	if _, err := teamstest.SeedMember(context.Background(), s.owner, teamID, uid, role); err != nil {
		s.t.Fatal(err)
	}
}

func (s *seed) exec(sql string, args ...any) {
	s.t.Helper()
	if _, err := s.owner.Exec(context.Background(), sql, args...); err != nil {
		s.t.Fatal(err)
	}
}

func (s *seed) count(sql string, args ...any) int {
	s.t.Helper()
	var n int
	if err := s.owner.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		s.t.Fatal(err)
	}
	return n
}

// envelope — identity.user_deleted, как его получает подписчик.
func envelope(t *testing.T, ev events.Event) events.Envelope {
	t.Helper()
	raw, err := json.Marshal(ev.Payload)
	if err != nil {
		t.Fatal(err)
	}
	return events.Envelope{ID: uuid.Must(uuid.NewV7()), Type: ev.Type, SchemaVersion: ev.SchemaVersion,
		AggregateType: ev.AggregateType, AggregateID: ev.AggregateID, AggregateVersion: ev.AggregateVersion, Payload: raw}
}

// deliverer — доставка identity.user_deleted подписчику teams.members в транзакции на pool (роль worker).
func deliverer(t *testing.T, pool *pgxpool.Pool) func(uid uuid.UUID) error {
	t.Helper()
	reg, err := events.NewRegistry(subscribers.Subscriptions(subscribers.Deps{Log: slog.New(slog.DiscardHandler)})...)
	if err != nil {
		t.Fatal(err)
	}
	sub, ok := reg.Get(subscribers.SubscriberMembers, identity.EventUserDeleted)
	if !ok || sub.Delivery != events.EveryEvent || subscribers.SubscriberMembers != "teams.members" {
		t.Fatalf("подписка teams.members на identity.user_deleted: %+v, %v", sub, ok)
	}
	return func(uid uuid.UUID) error {
		e := envelope(t, identity.UserDeleted(identity.UserRef{ID: uid, Version: 3}))
		return db.InTx(context.Background(), pool, func(ctx context.Context, tx pgx.Tx) error {
			return sub.Handle(ctx, tx, e)
		})
	}
}

// Удаление аккаунта (спека §3.15 часть 1, Р39, Р61) под ролью worker: член двух команд — left/account_deleted в обеих;
// был вице — снят (version + 1, vice_changed), member_left {account_deleted}; его открытые заявки и приглашения —
// cancelled/account_deleted, сообщения всех его заявок — NULL; журнал согласий по командам, где он не капитан, —
// удалён; команда, где он капитан, — без изменений (план 2); повтор события — без ошибки и без новых событий;
// payload без user_id — ошибка.
func TestUserDeletedSubscriber(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	s := newSeed(t, p.Owner)
	deliver := deliverer(t, p.As)
	gone := s.user("ud_gone")
	teamA, teamB := s.team(s.user("ud_capa")), s.team(s.user("ud_capb"))
	s.member(teamA, gone, "member")
	s.member(teamB, gone, "vice")
	own := s.team(gone) // он капитан
	ownMember := s.user("ud_own_m")
	s.member(own, ownMember, "member")
	teamD, teamE := s.team(s.user("ud_capd")), s.team(s.user("ud_cape"))
	ctx := context.Background()
	req, err := teamstest.SeedRequest(ctx, p.Owner, teamD, gone, "request", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	s.exec(`UPDATE team_join_requests SET message = 'Возьмите меня' WHERE id = $1`, req)
	s.exec(`INSERT INTO team_join_requests (id, team_id, user_id, kind, status, source, message, decided_at, created_at,
		expires_at) VALUES ($1, $2, $3, 'request', 'withdrawn', 'request', 'Старая заявка', now(), now() - interval '1 day',
		now() + interval '29 days')`, uuid.Must(uuid.NewV7()), teamA, gone)
	// просроченная открытая заявка: закрывается expired (decided_at — срок, без close_reason), а не cancelled
	stale, err := teamstest.SeedRequest(ctx, p.Owner, teamE, gone, "request", time.Now().UTC().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	s.exec(`UPDATE team_join_requests SET team_id = $2 WHERE id = $1`, stale, s.team(s.user("ud_capf")))
	var capE uuid.UUID
	if err := p.Owner.QueryRow(ctx, `SELECT captain_id FROM teams WHERE id = $1`, teamE).Scan(&capE); err != nil {
		t.Fatal(err)
	}
	inv, err := teamstest.SeedInvitation(ctx, p.Owner, teamE, gone, capE, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, tid := range []uuid.UUID{own, teamB} {
		if err := teamstest.SeedConsent(ctx, p.Owner, tid, gone, true, "v1", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	versionB := s.count(`SELECT version FROM teams WHERE id = $1`, teamB)
	versionOwn := s.count(`SELECT version FROM teams WHERE id = $1`, own)

	if err := deliver(uuid.Nil); err == nil {
		t.Fatal("payload без user_id принят")
	}
	if err := deliver(gone); err != nil {
		t.Fatal(err)
	}
	if n := s.count(`SELECT count(*) FROM team_members WHERE user_id = $1 AND team_id IN ($2, $3) AND status = 'left'
		AND leave_reason = 'account_deleted' AND left_at IS NOT NULL`, gone, teamA, teamB); n != 2 {
		t.Fatalf("членства left/account_deleted: %d", n)
	}
	if n := s.count(`SELECT count(*) FROM teams WHERE id = $1 AND vice_captain_id IS NULL AND version = $2`, teamB,
		versionB+1); n != 1 {
		t.Fatal("вице не снят или версия не + 1")
	}
	if n := s.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.vice_changed'
		AND aggregate_version = $2`, teamB, versionB+1); n != 1 {
		t.Fatal("vice_changed")
	}
	if n := s.count(`SELECT count(*) FROM outbox WHERE event_type = 'teams.member_left' AND payload->>'user_id' = $1
		AND payload->>'status' = 'left' AND payload->>'reason' = 'account_deleted'`, gone.String()); n != 2 {
		t.Fatalf("member_left: %d", n)
	}
	for _, id := range []uuid.UUID{req, inv} {
		if n := s.count(`SELECT count(*) FROM team_join_requests WHERE id = $1 AND status = 'cancelled'
			AND close_reason = 'account_deleted' AND decided_at IS NOT NULL`, id); n != 1 {
			t.Fatalf("обращение %s не закрыто", id)
		}
	}
	if n := s.count(`SELECT count(*) FROM team_join_requests WHERE id = $1 AND status = 'expired' AND close_reason IS NULL
		AND decided_at = expires_at`, stale); n != 1 {
		t.Fatal("просроченная заявка удалённого — не expired с decided_at = expires_at")
	}
	if n := s.count(`SELECT count(*) FROM team_join_requests WHERE user_id = $1 AND message IS NOT NULL`, gone); n != 0 {
		t.Fatalf("сообщений осталось %d", n)
	}
	if n := s.count(`SELECT count(*) FROM team_captain_consents WHERE user_id = $1 AND team_id = $2`, gone, teamB); n != 0 {
		t.Fatal("согласие по команде, где он не капитан, осталось")
	}
	if n := s.count(`SELECT count(*) FROM team_captain_consents WHERE user_id = $1 AND team_id = $2`, gone, own); n != 1 {
		t.Fatal("согласие по своей команде удалено (план 2)")
	}
	if n := s.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND status = 'active'`, own); n != 2 ||
		s.count(`SELECT version FROM teams WHERE id = $1`, own) != versionOwn {
		t.Fatal("команда, где он капитан, изменилась")
	}

	events := s.count(`SELECT count(*) FROM outbox`)
	if err := deliver(gone); err != nil {
		t.Fatalf("повтор: %v", err)
	}
	if n := s.count(`SELECT count(*) FROM outbox`); n != events {
		t.Fatalf("повтор опубликовал события: %d → %d", events, n)
	}
}
