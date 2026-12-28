package subscribers_test

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/subscribers"
	"wf/backend/internal/teams/teamstest"
)

// captaincyTypes — события identity, на которые подписан teams.captaincy (R14).
var captaincyTypes = []string{identity.EventRestrictionsChanged, identity.EventUserDeletionScheduled,
	identity.EventUserDeletionCancelled, identity.EventUserDeleted, identity.EventCaptainPermitGranted,
	identity.EventCaptainPermitRevoked, identity.EventCaptainApplicationDecided, identity.EventCaptainApplicationWithdrawn}

// captaincyDeliverer — доставка события подписчику teams.captaincy в транзакции на pool (роль worker). Без t.Fatal
// внутри: вызывается и из горутин стражей замков.
func captaincyDeliverer(t *testing.T, pool *pgxpool.Pool) func(ev events.Event) error {
	t.Helper()
	reg, err := events.NewRegistry(subscribers.Subscriptions(subscribers.Deps{Log: slog.New(slog.DiscardHandler)})...)
	if err != nil {
		t.Fatal(err)
	}
	if subscribers.SubscriberCaptaincy != "teams.captaincy" {
		t.Fatalf("ключ подписчика %q", subscribers.SubscriberCaptaincy)
	}
	for _, typ := range captaincyTypes {
		if sub, ok := reg.Get(subscribers.SubscriberCaptaincy, typ); !ok || sub.Delivery != events.EveryEvent {
			t.Fatalf("подписка teams.captaincy на %s: %+v, %v", typ, sub, ok)
		}
	}
	return func(ev events.Event) error {
		sub, ok := reg.Get(subscribers.SubscriberCaptaincy, ev.Type)
		if !ok {
			return fmt.Errorf("нет подписки на %s", ev.Type)
		}
		e := envelope(t, ev)
		return db.InTx(context.Background(), pool, func(ctx context.Context, tx pgx.Tx) error {
			return sub.Handle(ctx, tx, e)
		})
	}
}

// apiService — сервис teams под ролью api на базе пула владельца (сценарии игрока рядом с подписчиком).
func apiService(t *testing.T, owner *pgxpool.Pool) teams.Service {
	t.Helper()
	cfg := owner.Config().Copy()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE api")
		return err
	}
	api, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(api.Close)
	clk := clocktest.New(time.Now().UTC())
	return teams.New(teams.Deps{DB: api, Clock: clk, Geo: geo.New(api), InviteKeys: teamstest.TestRing(t),
		Identity: teamstest.Identity(t, api, clk)})
}

// captain — игрок города с живым допуском капитана в нём.
func (s *seed) captain(nick string) uuid.UUID {
	s.t.Helper()
	uid := s.user(nick)
	if err := teamstest.SeedPermit(context.Background(), s.owner, uid, s.city); err != nil {
		s.t.Fatal(err)
	}
	return uid
}

// state — «статус/причина паузы» команды.
func (s *seed) state(teamID uuid.UUID) string {
	s.t.Helper()
	var st, reason string
	if err := s.owner.QueryRow(context.Background(), `SELECT status::text, coalesce(pause_reason, '') FROM teams
		WHERE id = $1`, teamID).Scan(&st, &reason); err != nil {
		s.t.Fatal(err)
	}
	return st + "/" + reason
}

// awaiting — передача from → to, ждущая допуска по новой заявке; id передачи и заявки.
func (s *seed) awaiting(teamID, from, to uuid.UUID) (trID, appID uuid.UUID) {
	s.t.Helper()
	appID = id.New()
	trID, err := teamstest.SeedTransfer(context.Background(), s.owner, teamID, from, to, "awaiting_permit", time.Time{},
		appID)
	if err != nil {
		s.t.Fatal(err)
	}
	return trID, appID
}

// transfer — «статус/код неудачи» передачи.
func (s *seed) transfer(trID uuid.UUID) string {
	s.t.Helper()
	var st, code string
	if err := s.owner.QueryRow(context.Background(), `SELECT status::text, coalesce(failure_code, '') FROM
		captaincy_transfers WHERE id = $1`, trID).Scan(&st, &code); err != nil {
		s.t.Fatal(err)
	}
	return st + "/" + code
}

func (s *seed) captainOf(teamID uuid.UUID) uuid.UUID {
	s.t.Helper()
	var c uuid.UUID
	if err := s.owner.QueryRow(context.Background(), `SELECT captain_id FROM teams WHERE id = $1`, teamID).Scan(&c); err != nil {
		s.t.Fatal(err)
	}
	return c
}

func (s *seed) outbox() int { s.t.Helper(); return s.count(`SELECT count(*) FROM outbox`) }

// again — повтор события: без ошибки и без новых событий.
func again(t *testing.T, s *seed, deliver func(events.Event) error, ev events.Event) {
	t.Helper()
	n := s.outbox()
	if err := deliver(ev); err != nil {
		t.Fatalf("повтор %s: %v", ev.Type, err)
	}
	if got := s.outbox(); got != n {
		t.Fatalf("повтор %s опубликовал события: %d → %d", ev.Type, n, got)
	}
}

func user(uid uuid.UUID) identity.UserRef { return identity.UserRef{ID: uid, Version: 7} }

func application(appID uuid.UUID) identity.ApplicationRef {
	return identity.ApplicationRef{ID: appID, Version: 3}
}

// TestRecomputeOnIdentityEvents — R13, R14, Review Focus 3, спека §12 под ролью worker через реестр подписок: бан →
// captain_banned, снятие → active; период удаления → captain_deleted, отмена при флаге «пропал» — captain_away; бан →
// отзыв допуска (бан важнее) → истечение бана (restrictions_changed от чистки identity) → captain_permit_revoked; новый
// допуск без передачи → active. Каждый шаг — teams.paused/resumed с причиной; повтор каждого события — без событий.
func TestRecomputeOnIdentityEvents(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	s := newSeed(t, p.Owner)
	deliver := captaincyDeliverer(t, p.As)
	capID := s.captain("re_cap")
	tid := s.team(capID)
	s.member(tid, s.user("re_m"), "member")
	// посторонняя команда другого капитана — не трогается
	other := s.team(s.captain("re_other"))
	otherV := s.count(`SELECT version FROM teams WHERE id = $1`, other)

	step := func(ev events.Event, want, wantEvent string) {
		t.Helper()
		before := s.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1`, tid)
		if err := deliver(ev); err != nil {
			t.Fatalf("%s: %v", ev.Type, err)
		}
		if got := s.state(tid); got != want {
			t.Fatalf("%s: команда %s, ждали %s", ev.Type, got, want)
		}
		var evs []string
		rows, err := p.Owner.Query(context.Background(), `SELECT event_type || ' ' || coalesce(payload->>'pause_reason', '')
			FROM outbox WHERE aggregate_id = $1 ORDER BY id OFFSET $2`, tid, before)
		if err != nil {
			t.Fatal(err)
		}
		if evs, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			t.Fatal(err)
		}
		if wantEvent == "" && len(evs) != 0 || wantEvent != "" && !slices.Equal(evs, []string{wantEvent}) {
			t.Fatalf("%s: события %v, ждали %q", ev.Type, evs, wantEvent)
		}
		again(t, s, deliver, ev)
	}

	// бан со сроком и снятие
	ban := id.New()
	s.exec(`INSERT INTO user_restrictions (id, user_id, capability, until, source_id, created_at)
		VALUES ($1, $2, 'login', now() + interval '1 day', $3, now())`, ban, capID, id.New())
	s.exec(`UPDATE users SET status = 'banned' WHERE id = $1`, capID)
	step(identity.RestrictionsChanged(user(capID), "banned", []string{"login"}), "paused/captain_banned",
		"teams.paused captain_banned")
	s.exec(`UPDATE user_restrictions SET lifted_at = now() WHERE id = $1`, ban)
	s.exec(`UPDATE users SET status = 'active' WHERE id = $1`, capID)
	step(identity.RestrictionsChanged(user(capID), "active", nil), "active/", "teams.resumed ")

	// период удаления; «пропал» поставлен во время него — отмена возвращает captain_away
	if err := teamstest.SetStatus(context.Background(), p.Owner, capID, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	step(identity.UserDeletionScheduled(user(capID), time.Now().Add(30*24*time.Hour)), "paused/captain_deleted",
		"teams.paused captain_deleted")
	s.exec(`UPDATE teams SET away_since = now() WHERE id = $1`, tid)
	if err := teamstest.SetStatus(context.Background(), p.Owner, capID, "active"); err != nil {
		t.Fatal(err)
	}
	step(identity.UserDeletionCancelled(user(capID)), "paused/captain_away", "teams.paused captain_away")
	s.exec(`UPDATE teams SET away_since = NULL, status = 'active', pause_reason = NULL WHERE id = $1`, tid)

	// отзыв допуска у капитана без бана → captain_permit_revoked (version + 1, одно teams.paused); новый допуск → active
	v0 := s.count(`SELECT version FROM teams WHERE id = $1`, tid)
	s.exec(`UPDATE role_assignments SET revoked_at = now() WHERE user_id = $1 AND role = 'captain'`, capID)
	step(identity.CaptainPermitRevoked(application(id.New()), capID, s.city), "paused/captain_permit_revoked",
		"teams.paused captain_permit_revoked")
	if v := s.count(`SELECT version FROM teams WHERE id = $1`, tid); v != v0+1 {
		t.Fatalf("отзыв допуска: версия %d → %d, ждали +1", v0, v)
	}
	if err := teamstest.SeedPermit(context.Background(), p.Owner, capID, s.city); err != nil {
		t.Fatal(err)
	}
	step(identity.CaptainPermitGranted(application(id.New()), capID, s.city), "active/", "teams.resumed ")

	// бан → отзыв допуска (бан важнее, без события) → истечение бана → captain_permit_revoked (спека §12)
	ban = id.New()
	s.exec(`INSERT INTO user_restrictions (id, user_id, capability, until, source_id, created_at)
		VALUES ($1, $2, 'login', now() + interval '1 day', $3, now())`, ban, capID, id.New())
	step(identity.RestrictionsChanged(user(capID), "banned", []string{"login"}), "paused/captain_banned",
		"teams.paused captain_banned")
	s.exec(`UPDATE role_assignments SET revoked_at = now() WHERE user_id = $1 AND role = 'captain'`, capID)
	step(identity.CaptainPermitRevoked(application(id.New()), capID, s.city), "paused/captain_banned", "")
	s.exec(`UPDATE user_restrictions SET until = now() - interval '1 second' WHERE id = $1`, ban)
	step(identity.RestrictionsChanged(user(capID), "active", nil), "paused/captain_permit_revoked",
		"teams.paused captain_permit_revoked")

	// новый допуск (заявка без передачи) → active
	if err := teamstest.SeedPermit(context.Background(), p.Owner, capID, s.city); err != nil {
		t.Fatal(err)
	}
	step(identity.CaptainPermitGranted(application(id.New()), capID, s.city), "active/", "teams.resumed ")

	if s.state(other) != "active/" || s.count(`SELECT version FROM teams WHERE id = $1`, other) != otherV {
		t.Fatal("команда другого капитана изменилась")
	}
}

// TestUserDeletedCaptain — F3, П9, m1 волны 3, решение 17.12: user_deleted под ролью worker. Подписчик teams.members
// строку капитана не трогает (членство, версия, журнал). teams.captaincy: капитан один в команде — archived/abandoned,
// member_left {team_abandoned}; капитан с членами — paused/captain_deleted; журнал согласий удалённого стёрт по
// активной и ранее распущенной команде. Удалён последний член команды на паузе captain_deleted — авто-архив сразу
// (teams.members, m1). Повтор — без событий.
func TestUserDeletedCaptain(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	s := newSeed(t, p.Owner)
	ctx := context.Background()
	deliver := captaincyDeliverer(t, p.As)
	members := deliverer(t, p.As)
	solo, withM := s.captain("dc_solo"), s.captain("dc_with")
	soloTeam, withTeam := s.team(solo), s.team(withM)
	s.member(withTeam, s.user("dc_m"), "member")
	old, err := teamstest.SeedTeam(ctx, p.Owner, teamstest.Team{CityID: s.city, CaptainID: withM, Status: "archived"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ team, user uuid.UUID }{{soloTeam, solo}, {withTeam, withM}, {old, withM}} {
		if err := teamstest.SeedConsent(ctx, p.Owner, c.team, c.user, true, "v1", time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range []uuid.UUID{solo, withM} {
		s.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, u)
	}

	// teams.members первым: строка капитана не тронута
	vWith := s.count(`SELECT version FROM teams WHERE id = $1`, withTeam)
	if err := members(withM); err != nil {
		t.Fatal(err)
	}
	if s.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'active'`, withTeam,
		withM) != 1 || s.count(`SELECT version FROM teams WHERE id = $1`, withTeam) != vWith ||
		s.count(`SELECT count(*) FROM team_captain_consents WHERE user_id = $1`, withM) != 2 {
		t.Fatal("teams.members тронул строку капитана")
	}

	for _, u := range []uuid.UUID{solo, withM} {
		if err := deliver(identity.UserDeleted(user(u))); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.state(soloTeam); got != "archived/" ||
		s.count(`SELECT count(*) FROM teams WHERE id = $1 AND archive_reason = 'abandoned'`, soloTeam) != 1 {
		t.Fatalf("одиночная команда %s", got)
	}
	if n := s.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.member_left'
		AND payload->>'user_id' = $2 AND payload->>'reason' = 'team_abandoned'`, soloTeam, solo.String()); n != 1 {
		t.Fatalf("member_left {team_abandoned}: %d", n)
	}
	if got := s.state(withTeam); got != "paused/captain_deleted" {
		t.Fatalf("команда с членами %s", got)
	}
	if n := s.count(`SELECT count(*) FROM team_captain_consents WHERE user_id = ANY($1)`,
		[]uuid.UUID{solo, withM}); n != 0 {
		t.Fatalf("строк журнала удалённых капитанов %d (включая распущенную)", n)
	}
	for _, u := range []uuid.UUID{solo, withM} {
		again(t, s, deliver, identity.UserDeleted(user(u)))
	}

	// m1: удалён последний член команды на паузе captain_deleted — авто-архив сразу, не ждать сверки
	last := s.user("dc_last")
	s.member(withTeam, last, "member")
	s.exec(`UPDATE team_members SET status = 'left', left_at = now(), leave_reason = 'self'
		WHERE team_id = $1 AND user_id NOT IN ($2, $3)`, withTeam, withM, last)
	s.exec(`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, last)
	if err := members(last); err != nil {
		t.Fatal(err)
	}
	if got := s.state(withTeam); got != "archived/" ||
		s.count(`SELECT count(*) FROM teams WHERE id = $1 AND archive_reason = 'abandoned'`, withTeam) != 1 {
		t.Fatalf("команда без членов на паузе captain_deleted: %s, ждали archived/abandoned", got)
	}
}

// TestPermitGrantedCompletesTransfer — R10, R14: captain_permit_granted по заявке передачи — awaiting_permit →
// accepted, капитан сменился, журнал согласий с выбором из передачи (source transfer; у передачи по запросу — claim),
// teams.captain_changed {via: transfer}.
func TestPermitGrantedCompletesTransfer(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	s := newSeed(t, p.Owner)
	deliver := captaincyDeliverer(t, p.As)
	cases := []struct {
		name, source string
	}{{"transfer", "transfer"}, {"claim", "claim"}}
	for _, c := range cases {
		capID, r := s.captain("pg_cap_"+c.name), s.user("pg_r_"+c.name)
		tid := s.team(capID)
		s.member(tid, r, "member")
		trID, appID := s.awaiting(tid, capID, r)
		s.exec(`UPDATE captaincy_transfers SET consent_visible = true, consent_version = 'v1', consent_locale = 'ru'
			WHERE id = $1`, trID)
		if c.source == "claim" {
			claim := id.New()
			s.exec(`INSERT INTO team_captaincy_claims (id, team_id, claimant_id, basis, reason_code, status,
				decided_by_staff_id, decided_by_label, decided_at, created_at) VALUES ($1, $2, $3, 'team_paused', 'other',
				'approved', $4, 'Модератор', now(), now())`, claim, tid, r, id.New())
			s.exec(`UPDATE captaincy_transfers SET source = 'claim', claim_id = $2 WHERE id = $1`, trID, claim)
		}
		if err := teamstest.SeedPermit(context.Background(), p.Owner, r, s.city); err != nil {
			t.Fatal(err)
		}
		ev := identity.CaptainPermitGranted(application(appID), r, s.city)
		if err := deliver(ev); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := s.transfer(trID); got != "accepted/" || s.captainOf(tid) != r {
			t.Fatalf("%s: передача %s, капитан %v", c.name, got, s.captainOf(tid))
		}
		if n := s.count(`SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND user_id = $2
			AND source = $3 AND visible AND text_version = 'v1' AND locale = 'ru'`, tid, r, c.source); n != 1 {
			t.Fatalf("%s: строк журнала source %s: %d", c.name, c.source, n)
		}
		if n := s.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.captain_changed'
			AND payload->>'via' = 'transfer' AND payload->>'from' = $2 AND payload->>'to' = $3`, tid, capID.String(),
			r.String()); n != 1 {
			t.Fatalf("%s: captain_changed %d", c.name, n)
		}
		again(t, s, deliver, ev)
	}
	teamstest.WantRecipients(t, p.Owner, "teams.transfer_decided accepted")
}

// TestPermitGrantedStaleTransfer — Review Focus 1, R12, R15, Р41: событие о допуске, когда передача уже не та.
// Отменена до события — без изменений; принимающий вышел — передача уже cancelled, без изменений; принимающий стал
// капитаном другой команды города — failed/captain_elsewhere_in_city; принимающего забанили — failed/banned; команда
// распущена — без изменений. Капитан прежний, допуск остался; повтор события — без изменений.
func TestPermitGrantedStaleTransfer(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	s := newSeed(t, p.Owner)
	ctx := context.Background()
	deliver := captaincyDeliverer(t, p.As)
	svc := apiService(t, p.Owner)
	cases := []struct {
		name    string
		prepare func(tid, capID, r, trID uuid.UUID)
		want    string
	}{
		{"cancelled", func(_, _, _, trID uuid.UUID) {
			s.exec(`UPDATE captaincy_transfers SET status = 'cancelled', decided_at = now() WHERE id = $1`, trID)
		}, "cancelled/"},
		{"left", func(tid, _, r, _ uuid.UUID) {
			if err := svc.Leave(ctx, r, tid); err != nil {
				t.Fatal(err)
			}
		}, "cancelled/"},
		{"elsewhere", func(_, _, r, _ uuid.UUID) { s.team(r) }, "failed/captain_elsewhere_in_city"},
		{"banned", func(_, _, r, _ uuid.UUID) {
			if err := teamstest.SeedRestriction(ctx, p.Owner, r, "login"); err != nil {
				t.Fatal(err)
			}
		}, "failed/banned"},
		{"disbanded", func(tid, _, _, trID uuid.UUID) {
			s.exec(`UPDATE teams SET status = 'archived', archived_at = now(), archive_reason = 'disbanded',
				version = version + 1 WHERE id = $1`, tid)
			s.exec(`UPDATE team_members SET status = 'left', left_at = now(), leave_reason = 'team_disbanded'
				WHERE team_id = $1 AND status = 'active'`, tid)
			s.exec(`UPDATE captaincy_transfers SET status = 'cancelled', decided_at = now() WHERE id = $1`, trID)
		}, "cancelled/"},
	}
	for _, c := range cases {
		capID, r := s.captain("ps_cap_"+c.name), s.user("ps_r_"+c.name)
		tid := s.team(capID)
		s.member(tid, r, "member")
		trID, appID := s.awaiting(tid, capID, r)
		if err := teamstest.SeedPermit(ctx, p.Owner, r, s.city); err != nil {
			t.Fatal(err)
		}
		c.prepare(tid, capID, r, trID)
		version := s.count(`SELECT version FROM teams WHERE id = $1`, tid)
		ev := identity.CaptainPermitGranted(application(appID), r, s.city)
		if err := deliver(ev); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := s.transfer(trID); got != c.want {
			t.Fatalf("%s: передача %s, ждали %s", c.name, got, c.want)
		}
		if s.captainOf(tid) != capID || s.count(`SELECT version FROM teams WHERE id = $1`, tid) != version {
			t.Fatalf("%s: команда изменилась (капитан %v)", c.name, s.captainOf(tid))
		}
		if n := s.count(`SELECT count(*) FROM role_assignments WHERE user_id = $1 AND role = 'captain'
			AND revoked_at IS NULL`, r); n != 1 {
			t.Fatalf("%s: допуск принимающего тронут", c.name)
		}
		failed := s.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.transfer_decided'
			AND payload->>'status' = 'failed' AND payload->>'failure_code' = $2`, tid, c.want[len("failed/"):])
		if c.want[:6] == "failed" && failed != 1 {
			t.Fatalf("%s: transfer_decided {failed} %d", c.name, failed)
		}
		again(t, s, deliver, ev)
	}
	teamstest.WantRecipients(t, p.Owner, "teams.transfer_decided failed", "teams.transfer_decided cancelled")
}

// TestApplicationClosedFailsTransfer — R14, R15: captain_application_decided {rejected} → передача rejected;
// captain_application_withdrawn → failed/application_withdrawn; decided {approved} — ничего (доводит permit_granted);
// событие по чужой заявке без передачи — ничего. По событию transfer_decided на каждую; повтор — без изменений.
func TestApplicationClosedFailsTransfer(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	s := newSeed(t, p.Owner)
	deliver := captaincyDeliverer(t, p.As)
	mk := func(name string) (uuid.UUID, uuid.UUID, uuid.UUID, uuid.UUID) {
		capID, r := s.captain("ac_cap_"+name), s.user("ac_r_"+name)
		tid := s.team(capID)
		s.member(tid, r, "member")
		trID, appID := s.awaiting(tid, capID, r)
		return tid, r, trID, appID
	}
	tidR, rR, trR, appR := mk("rej")
	tidW, rW, trW, appW := mk("wd")
	tidA, rA, trA, appA := mk("appr")
	cases := []struct {
		ev        events.Event
		tid, trID uuid.UUID
		want      string
		event     int
	}{
		{identity.CaptainApplicationDecided(application(appR), rR, s.city, "rejected", "insufficient_info"), tidR, trR,
			"rejected/", 1},
		{identity.CaptainApplicationWithdrawn(application(appW), rW, s.city), tidW, trW, "failed/application_withdrawn", 1},
		{identity.CaptainApplicationDecided(application(appA), rA, s.city, "approved", ""), tidA, trA,
			"awaiting_permit/", 0},
	}
	for _, c := range cases {
		if err := deliver(c.ev); err != nil {
			t.Fatalf("%s: %v", c.ev.Type, err)
		}
		if got := s.transfer(c.trID); got != c.want {
			t.Fatalf("%s: передача %s, ждали %s", c.ev.Type, got, c.want)
		}
		if n := s.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.transfer_decided'
			AND payload->>'transfer_id' = $2`, c.tid, c.trID.String()); n != c.event {
			t.Fatalf("%s: transfer_decided %d, ждали %d", c.ev.Type, n, c.event)
		}
		if n := s.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND (decided_at IS NOT NULL)
			= (status <> 'awaiting_permit')`, c.trID); n != 1 {
			t.Fatalf("%s: decided_at не согласован со статусом", c.ev.Type)
		}
		again(t, s, deliver, c.ev)
	}
	n := s.outbox()
	for _, ev := range []events.Event{identity.CaptainApplicationWithdrawn(application(id.New()), rR, s.city),
		identity.CaptainApplicationDecided(application(id.New()), rR, s.city, "rejected", "other")} {
		if err := deliver(ev); err != nil {
			t.Fatalf("чужая заявка %s: %v", ev.Type, err)
		}
	}
	if s.outbox() != n {
		t.Fatal("событие по заявке без передачи опубликовало события")
	}
	teamstest.WantRecipients(t, p.Owner, "teams.transfer_decided rejected", "teams.transfer_decided failed")
}

// TestCaptaincyBadPayload — пустой user_id или application_id — ошибка доставки (повтор, затем «мёртвая» задача), без
// записи.
func TestCaptaincyBadPayload(t *testing.T) {
	t.Parallel()
	p := dbtest.NewPoolsAs(t, "worker")
	s := newSeed(t, p.Owner)
	deliver := captaincyDeliverer(t, p.As)
	for _, ev := range []events.Event{
		identity.RestrictionsChanged(user(uuid.Nil), "banned", nil),
		identity.UserDeletionScheduled(user(uuid.Nil), time.Now()),
		identity.UserDeletionCancelled(user(uuid.Nil)),
		identity.UserDeleted(user(uuid.Nil)),
		identity.CaptainPermitGranted(application(uuid.Nil), s.user("bp_u"), s.city),
		identity.CaptainPermitRevoked(application(id.New()), uuid.Nil, s.city),
		identity.CaptainApplicationDecided(application(uuid.Nil), uuid.Nil, s.city, "rejected", ""),
		identity.CaptainApplicationWithdrawn(application(uuid.Nil), uuid.Nil, s.city),
	} {
		if err := deliver(ev); err == nil {
			t.Fatalf("%s с пустым id принят", ev.Type)
		}
	}
}
