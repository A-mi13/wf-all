package teams_test

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/keys"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// svcRing — сервис с кольцом кодов ссылок ring (ротация ключей).
func (e *env) svcRing(ring *keys.Ring) teams.Service {
	return teams.New(teams.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), Consent: consentV1, InviteKeys: ring,
		WebOrigin: "https://wf.example", Identity: e.idtx})
}

// squad — команда посевом с капитаном (взрослый игрок города env); tm — поверх умолчаний (лимит 10, 7x7).
func (e *env) squad(t *testing.T, nick string, tm teamstest.Team) (teamID, capID uuid.UUID) {
	t.Helper()
	capID = e.player(t, nick)
	tm.CaptainID = capID
	return e.team(t, tm), capID
}

// linkCode — живая ссылка команды с настоящим кодом (кольцо env).
func (e *env) linkCode(t *testing.T, teamID, by uuid.UUID, mode string, expires time.Time) string {
	t.Helper()
	code, err := teamstest.SeedLinkCode(context.Background(), e.owner, e.ring, teamID, by, mode, expires)
	if err != nil {
		t.Fatal(err)
	}
	return code
}

// request — открытая заявка (source request) игрока; expires нулевой — через 30 дней.
func (e *env) request(t *testing.T, teamID, uid uuid.UUID, expires time.Time) uuid.UUID {
	t.Helper()
	id, err := teamstest.SeedRequest(context.Background(), e.owner, teamID, uid, "request", expires)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// invitation — открытое приглашение игроку от by; expires нулевой — через 14 дней.
func (e *env) invitation(t *testing.T, teamID, uid, by uuid.UUID, expires time.Time) uuid.UUID {
	t.Helper()
	id, err := teamstest.SeedInvitation(context.Background(), e.owner, teamID, uid, by, expires)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// declined — закрытое отказом обращение пары (заявка — отказ капитана by, приглашение — отказ игрока) в момент at.
func (e *env) declined(t *testing.T, teamID, uid, by uuid.UUID, kind string, at time.Time) {
	t.Helper()
	if kind == "request" {
		e.exec(t, `INSERT INTO team_join_requests (id, team_id, user_id, kind, status, source, decided_by, decided_at,
			decline_reason, created_at, expires_at) VALUES ($1, $2, $3, 'request', 'declined', 'request', $4, $5, 'other',
			$5::timestamptz - interval '1 day', $5::timestamptz + interval '29 days')`, uuid.Must(uuid.NewV7()), teamID, uid,
			by, at)
		return
	}
	e.exec(t, `INSERT INTO team_join_requests (id, team_id, user_id, kind, status, invited_by, decided_by, decided_at,
		created_at, expires_at) VALUES ($1, $2, $3, 'invite', 'declined', $4, $3, $5, $5::timestamptz - interval '1 day',
		$5::timestamptz + interval '13 days')`, uuid.Must(uuid.NewV7()), teamID, uid, by, at)
}

// activeCount — активные членства команды (с людьми в периоде удаления).
func (e *env) activeCount(t *testing.T, teamID uuid.UUID) int {
	t.Helper()
	return e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND status = 'active'`, teamID)
}

// reqStatus — статус обращения в базе.
func (e *env) reqStatus(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var s string
	if err := e.owner.QueryRow(context.Background(), `SELECT status::text FROM team_join_requests WHERE id = $1`,
		id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// wantReasons — 409 join_ineligible ровно с причинами want.
func wantReasons(t *testing.T, err error, want ...string) {
	t.Helper()
	p := wantCode(t, err, http.StatusConflict, teams.CodeJoinIneligible)
	if !slices.Equal(p.Reasons, want) {
		t.Fatalf("причины %v, ждали %v", p.Reasons, want)
	}
}

// wantMember — исход «в составе» (200) с активным членством игрока uid в команде teamID.
func wantMember(t *testing.T, out teams.JoinOutcome, err error, teamID, uid uuid.UUID) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	m := out.Membership
	if out.Outcome != "member" || out.Created || m == nil || out.Request != nil || out.Invitation != nil ||
		m.TeamID != teamID || m.UserID != uid || m.Status != "active" || m.Role != "member" || m.LeftAt != nil {
		t.Fatalf("исход %+v (членство %+v), ждали member 200", out, m)
	}
}

// Ссылка (§3.4, Р55): direct — сразу в составе (200, member_joined {link}); request — заявка 201 (источник link,
// заявителю без user и fits_age), повтор — 200 с той же; уже член — 200 с членством; открытое приглашение — принято;
// профиль не заполнен — join_ineligible; пауза — team_not_active.
func TestJoinByInvite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	direct, capD := e.squad(t, "ji_capd", teamstest.Team{})
	byReq, capR := e.squad(t, "ji_capr", teamstest.Team{})
	paused, capP := e.squad(t, "ji_capp", teamstest.Team{Status: "paused"})
	dCode := e.linkCode(t, direct, capD, "direct", time.Time{})
	rCode := e.linkCode(t, byReq, capR, "request", time.Time{})
	pCode := e.linkCode(t, paused, capP, "direct", time.Time{})

	a := e.player(t, "ji_a")
	out, err := s.JoinByInvite(ctx, a, dCode, ptr("игнорируется"))
	wantMember(t, out, err, direct, a)
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.member_joined'
		AND payload->>'user_id' = $2 AND payload->>'path' = 'link'`, direct, a.String()); n != 1 {
		t.Fatal("member_joined {link}")
	}
	// уже член — 200 с текущим членством
	out, err = s.JoinByInvite(ctx, a, dCode, nil)
	wantMember(t, out, err, direct, a)
	if n := e.activeCount(t, direct); n != 2 {
		t.Fatalf("активных %d", n)
	}

	b := e.player(t, "ji_b")
	out, err = s.JoinByInvite(ctx, b, rCode, ptr("  Играл в защите  "))
	if err != nil || out.Outcome != "request" || !out.Created || out.Request == nil || out.Membership != nil {
		t.Fatalf("заявка по ссылке: %v %+v", err, out)
	}
	r := out.Request
	if r.Source != "link" || r.Status != "pending" || r.User != nil || r.FitsAge != nil || r.Message == nil ||
		*r.Message != "Играл в защите" || !r.ExpiresAt.Equal(testNow.Add(30*24*time.Hour)) || r.Team.ID != byReq {
		t.Fatalf("заявка %+v", r)
	}
	again, err := s.JoinByInvite(ctx, b, rCode, ptr("другое"))
	if err != nil || again.Outcome != "request" || again.Created || again.Request == nil || again.Request.ID != r.ID ||
		*again.Request.Message != "Играл в защите" {
		t.Fatalf("повтор заявки: %v %+v", err, again)
	}

	// открытое приглашение той же команды принимается ссылкой в любом режиме (Р55)
	c := e.player(t, "ji_c")
	inv := e.invitation(t, byReq, c, capR, time.Time{})
	out, err = s.JoinByInvite(ctx, c, rCode, nil)
	wantMember(t, out, err, byReq, c)
	if st := e.reqStatus(t, inv); st != "accepted" {
		t.Fatalf("приглашение %s", st)
	}
	teamstest.WantRecipients(t, e.owner, "teams.invitation_decided accepted")

	incomplete := e.player(t, "ji_inc")
	e.exec(t, `UPDATE player_profiles SET primary_position = NULL WHERE user_id = $1`, incomplete)
	_, err = s.JoinByInvite(ctx, incomplete, dCode, nil)
	wantReasons(t, err, "profile_incomplete")

	_, err = s.JoinByInvite(ctx, e.player(t, "ji_p"), pCode, nil)
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
}

// Одна функция условий (спека §12): каждая причина отказывает на каждом пути одинаково — ссылка direct, ссылка request,
// заявка, принятие приглашения, принятие заявки. Капитану и вице account_restricted не уходит никогда: заявка игрока в
// бане или периоде удаления им не видна — 404 not_found (поправка 2).
func TestOneJoinFunction(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	reasons := []struct {
		reason string
		user   func(nick string) uuid.UUID
	}{
		{"profile_incomplete", func(nick string) uuid.UUID {
			uid := e.player(t, nick)
			e.exec(t, `UPDATE player_profiles SET primary_position = NULL WHERE user_id = $1`, uid)
			return uid
		}},
		{"too_young", func(nick string) uuid.UUID {
			return e.user(t, teamstest.User{Nick: nick, CityID: e.city, Birth: teamstest.Born(15)})
		}},
		{"too_old", func(nick string) uuid.UUID {
			return e.user(t, teamstest.User{Nick: nick, CityID: e.city, Birth: teamstest.Born(45)})
		}},
		{"age_unknown", func(nick string) uuid.UUID { return e.user(t, teamstest.User{Nick: nick}) }},
		{"account_restricted", func(nick string) uuid.UUID {
			return e.user(t, teamstest.User{Nick: nick, CityID: e.city, Status: "banned"})
		}},
		{"account_restricted", func(nick string) uuid.UUID {
			return e.user(t, teamstest.User{Nick: nick, CityID: e.city, Hidden: true})
		}},
	}
	paths := []string{"link_direct", "link_request", "request", "accept_invitation", "accept_request"}
	for i, r := range reasons {
		for _, path := range paths {
			nick := "oj_" + path + "_" + strconv.Itoa(i)
			teamID, capID := e.squad(t, nick+"_c", teamstest.Team{MinAge: ptr(16), MaxAge: ptr(40)})
			uid := r.user(nick)
			var err error
			switch path {
			case "link_direct":
				_, err = s.JoinByInvite(ctx, uid, e.linkCode(t, teamID, capID, "direct", time.Time{}), nil)
			case "link_request":
				_, err = s.JoinByInvite(ctx, uid, e.linkCode(t, teamID, capID, "request", time.Time{}), nil)
			case "request":
				_, err = s.RequestToJoin(ctx, uid, teamID, nil)
			case "accept_invitation":
				_, err = s.AcceptInvitation(ctx, uid, e.invitation(t, teamID, uid, capID, time.Time{}))
			case "accept_request":
				_, err = s.AcceptRequest(ctx, capID, e.request(t, teamID, uid, time.Time{}))
			}
			if path == "accept_request" && r.reason == "account_restricted" {
				wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
			} else {
				wantReasons(t, err, r.reason)
			}
			if n := e.activeCount(t, teamID); n != 1 {
				t.Fatalf("%s/%s: активных %d", r.reason, path, n)
			}
		}
	}
}

// Последнее место разными путями (Review Focus 5): лимит 5, активных 4; принятие заявки ∥ вступление по ссылке direct
// ∥ принятие приглашения ждут замок команды — ровно одно членство, двое roster_full, без 500. Скрытый места не держит
// (R9): лимит 5, активных 5, один в периоде удаления — принятие проходит; отмена удаления — 6 при лимите 5, следующее
// принятие — roster_full.
func TestLastSlotAcrossPaths(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "ls_cap", teamstest.Team{Format: "5x5", Limit: 5})
	for _, n := range []string{"ls_m1", "ls_m2", "ls_m3"} {
		e.member(t, teamID, e.player(t, n), "member")
	}
	u1, u2, u3 := e.player(t, "ls_u1"), e.player(t, "ls_u2"), e.player(t, "ls_u3")
	req := e.request(t, teamID, u1, time.Time{})
	code := e.linkCode(t, teamID, capID, "direct", time.Time{})
	inv := e.invitation(t, teamID, u3, capID, time.Time{})

	release := teamstest.HoldTeam(t, e.owner, teamID)
	errs := make(chan error, 3)
	go func() { _, err := s.AcceptRequest(ctx, capID, req); errs <- err }()
	teamstest.WaitLockWaiters(t, e.owner, 1)
	go func() { _, err := s.JoinByInvite(ctx, u2, code, nil); errs <- err }()
	teamstest.WaitLockWaiters(t, e.owner, 2)
	go func() { _, err := s.AcceptInvitation(ctx, u3, inv); errs <- err }()
	teamstest.WaitLockWaiters(t, e.owner, 3)
	release()
	ok := 0
	for range 3 {
		err := <-errs
		if err == nil {
			ok++
			continue
		}
		wantCode(t, err, http.StatusConflict, teams.CodeRosterFull)
	}
	if ok != 1 || e.activeCount(t, teamID) != 5 {
		t.Fatalf("успешных %d, активных %d", ok, e.activeCount(t, teamID))
	}

	// скрытый не держит место
	t2, cap2 := e.squad(t, "ls_cap2", teamstest.Team{Format: "5x5", Limit: 5})
	hidden := e.player(t, "ls_hidden")
	e.member(t, t2, hidden, "member")
	for _, n := range []string{"ls_h1", "ls_h2", "ls_h3"} {
		e.member(t, t2, e.player(t, n), "member")
	}
	if err := teamstest.SetStatus(ctx, e.owner, hidden, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcceptRequest(ctx, cap2, e.request(t, t2, e.player(t, "ls_h4"), time.Time{})); err != nil {
		t.Fatalf("место скрытого: %v", err)
	}
	if err := teamstest.SetStatus(ctx, e.owner, hidden, "active"); err != nil {
		t.Fatal(err)
	}
	_, err := s.AcceptRequest(ctx, cap2, e.request(t, t2, e.player(t, "ls_h5"), time.Time{}))
	wantCode(t, err, http.StatusConflict, teams.CodeRosterFull)
	if n := e.activeCount(t, t2); n != 6 {
		t.Fatalf("активных %d — никого не выкидываем", n)
	}
}

// Пауза (R10, Р44, Р60): создать обращение нельзя (заявка, приглашение, ссылка — team_not_active); решить уже открытое
// можно (принять заявку и приглашение).
func TestPausedDecideOpen(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "pd_cap", teamstest.Team{Status: "paused"})
	a, b, c := e.player(t, "pd_a"), e.player(t, "pd_b"), e.player(t, "pd_c")
	_, err := s.RequestToJoin(ctx, a, teamID, nil)
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	_, err = s.Invite(ctx, capID, teamID, "pd_a")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	_, err = s.IssueLink(ctx, capID, teamID, "direct")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	if _, err := s.AcceptRequest(ctx, capID, e.request(t, teamID, b, time.Time{})); err != nil {
		t.Fatalf("принять заявку на паузе: %v", err)
	}
	if _, err := s.AcceptInvitation(ctx, c, e.invitation(t, teamID, c, capID, time.Time{})); err != nil {
		t.Fatalf("принять приглашение на паузе: %v", err)
	}
}

// Флаг teams выключен (R7): создание обращений и любое вступление — 409 feature_disabled; чтения работают.
func TestJoinFeatureDisabled(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "fd_cap", teamstest.Team{})
	a, b, c, d := e.player(t, "fd_a"), e.player(t, "fd_b"), e.player(t, "fd_c"), e.player(t, "fd_d")
	req := e.request(t, teamID, b, time.Time{})
	inv := e.invitation(t, teamID, c, capID, time.Time{})
	code := e.linkCode(t, teamID, capID, "direct", time.Time{})
	e.exec(t, `UPDATE feature_flags SET enabled_globally = false WHERE key = 'teams'`)
	_, err := s.RequestToJoin(ctx, a, teamID, nil)
	wantCode(t, err, http.StatusConflict, teams.CodeFeatureDisabled)
	_, err = s.Invite(ctx, capID, teamID, "fd_a")
	wantCode(t, err, http.StatusConflict, teams.CodeFeatureDisabled)
	_, err = s.AcceptRequest(ctx, capID, req)
	wantCode(t, err, http.StatusConflict, teams.CodeFeatureDisabled)
	_, err = s.AcceptInvitation(ctx, c, inv)
	wantCode(t, err, http.StatusConflict, teams.CodeFeatureDisabled)
	_, err = s.JoinByInvite(ctx, d, code, nil)
	wantCode(t, err, http.StatusConflict, teams.CodeFeatureDisabled)
	if _, err := s.TeamRequests(ctx, capID, teamID, "", "", 0); err != nil {
		t.Fatalf("чтение при выключенном флаге: %v", err)
	}
}

// Ветки без своего сценария выше (таблица «ветка → тест» отчёта): чтение ссылки — нет и истекла; отзыв и заявка в
// несуществующую команду — 404; заявка с открытым приглашением — принимает его, повтор заявки — 200 с той же; чужое
// приглашение и обращение другого вида — 404; принять заявку членом — 403; негодный курсор — 400; повтор после отказа по
// ссылке request — request_cooldown.
func TestJoinBranches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "jb_cap", teamstest.Team{})
	member := e.player(t, "jb_m")
	e.member(t, teamID, member, "member")
	nobody := uuid.Must(uuid.NewV7())

	_, err := s.Link(ctx, capID, teamID)
	wantCode(t, err, http.StatusNotFound, teams.CodeInviteInvalid)
	e.linkCode(t, teamID, capID, "request", testNow)
	_, err = s.Link(ctx, capID, teamID)
	wantCode(t, err, http.StatusNotFound, teams.CodeInviteInvalid)
	wantCode(t, s.RevokeLink(ctx, capID, nobody), http.StatusNotFound, teams.CodeNotFound)
	_, err = s.RequestToJoin(ctx, member, nobody, nil)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)

	invited := e.player(t, "jb_inv")
	inv := e.invitation(t, teamID, invited, member, time.Time{})
	_, err = s.AcceptInvitation(ctx, member, inv)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.AcceptRequest(ctx, capID, inv)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.AcceptRequest(ctx, capID, nobody)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	out, err := s.RequestToJoin(ctx, invited, teamID, nil)
	wantMember(t, out, err, teamID, invited)
	if st := e.reqStatus(t, inv); st != "accepted" {
		t.Fatalf("приглашение %s", st)
	}

	app := e.player(t, "jb_app")
	first, err := s.RequestToJoin(ctx, app, teamID, ptr("первая"))
	if err != nil || !first.Created {
		t.Fatal(err)
	}
	again, err := s.RequestToJoin(ctx, app, teamID, nil)
	if err != nil || again.Created || again.Request.ID != first.Request.ID || *again.Request.Message != "первая" {
		t.Fatalf("повтор заявки: %v %+v", err, again)
	}
	_, err = s.AcceptRequest(ctx, member, first.Request.ID)
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	_, err = s.TeamRequests(ctx, capID, teamID, "", "не-курсор", 0)
	wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)

	t2, cap2 := e.squad(t, "jb_cap2", teamstest.Team{})
	late := e.player(t, "jb_late")
	e.declined(t, t2, late, cap2, "request", testNow.Add(-time.Hour))
	_, err = s.JoinByInvite(ctx, late, e.linkCode(t, t2, cap2, "request", time.Time{}), nil)
	wantCode(t, err, http.StatusConflict, teams.CodeRequestCooldown)
	teamstest.WantRecipients(t, e.owner, "teams.invitation_decided accepted")
}

// Вступление по ссылке direct при своей открытой заявке (ревью I1): заявка закрывается accepted (join_decided), иначе
// капитан позже «принял» бы её и вернул игрока, который сам ушёл: после выхода «принять» — повтор принятой (Б-04: 200
// с текущим членством left), игрок не в составе. То же у ветки «уже член».
func TestJoinDirectClosesOwnRequest(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "dc_cap", teamstest.Team{})
	u := e.player(t, "dc_u")
	first, err := s.RequestToJoin(ctx, u, teamID, nil)
	if err != nil || !first.Created {
		t.Fatal(err)
	}
	req := first.Request.ID
	code := e.linkCode(t, teamID, capID, "direct", time.Time{})
	out, err := s.JoinByInvite(ctx, u, code, nil)
	wantMember(t, out, err, teamID, u)
	if st := e.reqStatus(t, req); st != "accepted" {
		t.Fatalf("своя заявка после direct — %s, ждали accepted", st)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE event_type = 'teams.join_decided' AND payload->>'request_id' = $1
		AND payload->>'decision' = 'accepted'`, req.String()); n != 1 {
		t.Fatal("join_decided {accepted}")
	}
	if err := s.Leave(ctx, u, teamID); err != nil {
		t.Fatal(err)
	}
	// заявка уже принята: «принять» — повтор (Б-04, 200 с текущим членством — left), в состав не возвращает
	m0, err := s.AcceptRequest(ctx, capID, req)
	if err != nil || m0.Status != "left" || m0.LeaveReason == nil || *m0.LeaveReason != "self" {
		t.Fatalf("принять после выхода: %v %+v", err, m0)
	}
	if n := e.activeCount(t, teamID); n != 1 {
		t.Fatalf("ушедший вернулся в состав: активных %d", n)
	}

	// уже член с висящей заявкой (данные до правки) — вход по ссылке закрывает её
	m := e.player(t, "dc_m")
	e.member(t, teamID, m, "member")
	stale := e.request(t, teamID, m, time.Time{})
	out, err = s.JoinByInvite(ctx, m, code, nil)
	wantMember(t, out, err, teamID, m)
	if st := e.reqStatus(t, stale); st != "accepted" {
		t.Fatalf("заявка члена после входа по ссылке — %s", st)
	}
}
