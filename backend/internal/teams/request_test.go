package teams_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Повтор «принять» (Б-04, §8): капитан и вице принимают одну заявку разом (оба ждут замок команды) — одно членство, оба
// 200 с ним; повтор при полном составе — тоже 200 (уже член раньше лимита); отозванная и отклонённая — request_closed.
func TestAcceptRequestRepeat(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "ar_cap", teamstest.Team{Format: "5x5", Limit: 5})
	vice := e.player(t, "ar_vice")
	e.member(t, teamID, vice, "vice")
	e.member(t, teamID, e.player(t, "ar_m1"), "member")
	e.member(t, teamID, e.player(t, "ar_m2"), "member")
	applicant := e.player(t, "ar_app")
	req := e.request(t, teamID, applicant, time.Time{})

	release := teamstest.HoldTeam(t, e.owner, teamID)
	type res struct {
		m   teams.Membership
		err error
	}
	out := make(chan res, 2)
	go func() { m, err := s.AcceptRequest(ctx, capID, req); out <- res{m, err} }()
	teamstest.WaitLockWaiters(t, e.owner, 1)
	go func() { m, err := s.AcceptRequest(ctx, vice, req); out <- res{m, err} }()
	teamstest.WaitLockWaiters(t, e.owner, 2)
	release()
	r1, r2 := <-out, <-out
	if r1.err != nil || r2.err != nil || r1.m.UserID != applicant || r2.m.UserID != applicant ||
		r1.m.Status != "active" || !r1.m.JoinedAt.Equal(r2.m.JoinedAt) {
		t.Fatalf("два принятия: %+v %+v", r1, r2)
	}
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2`, teamID,
		applicant); n != 1 {
		t.Fatalf("членств %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.member_joined'
		AND payload->>'path' = 'request'`, teamID); n != 1 {
		t.Fatalf("member_joined %d", n)
	}
	// состав полон (5 из 5) — повтор всё равно 200
	if m, err := s.AcceptRequest(ctx, capID, req); err != nil || m.UserID != applicant {
		t.Fatalf("повтор при полном составе: %v", err)
	}

	t2, cap2 := e.squad(t, "ar_cap2", teamstest.Team{})
	w, dcl := e.player(t, "ar_w"), e.player(t, "ar_d")
	wReq, dReq := e.request(t, t2, w, time.Time{}), e.request(t, t2, dcl, time.Time{})
	if _, err := s.WithdrawRequest(ctx, w, wReq); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeclineRequest(ctx, cap2, dReq, "not_a_fit"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{wReq, dReq} {
		_, err := s.AcceptRequest(ctx, cap2, id)
		wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)
	}
}

// Возраст на сегодня (Review Focus 4): заявка подана в 17 при порогах 14–17, к принятию игроку 18 — too_old.
func TestAcceptAgeRecheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "ag_cap", teamstest.Team{MinAge: ptr(14), MaxAge: ptr(17)})
	kid := e.user(t, teamstest.User{Nick: "ag_kid", CityID: e.city, Birth: teamstest.Born(17)})
	out, err := s.RequestToJoin(ctx, kid, teamID, nil)
	if err != nil || !out.Created {
		t.Fatalf("заявка в 17: %v %+v", err, out)
	}
	e.exec(t, `UPDATE users SET birth_date = $2 WHERE id = $1`, kid, teamstest.Born(18))
	_, err = s.AcceptRequest(ctx, capID, out.Request.ID)
	wantReasons(t, err, "too_old")
}

// Ленивое истечение (R3, Review Focus 2): заявка с истёкшим сроком (и ровно в момент) — принятие request_closed, в
// списке expired; новая заявка пары — 201, а не 500 на индексе; приглашение — то же; ссылка истекла — invite_invalid.
func TestExpiredLazily(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "ex_cap", teamstest.Team{})
	a, edge, b := e.player(t, "ex_a"), e.player(t, "ex_edge"), e.player(t, "ex_b")
	old := e.request(t, teamID, a, testNow.Add(-24*time.Hour))
	atEdge := e.request(t, teamID, edge, testNow)
	for _, id := range []uuid.UUID{old, atEdge} {
		_, err := s.AcceptRequest(ctx, capID, id)
		wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)
	}
	page, err := s.TeamRequests(ctx, capID, teamID, "expired", "", 0)
	if err != nil || len(page.Items) != 2 {
		t.Fatalf("список expired: %v %+v", err, page)
	}
	// m1: у истёкшего decided_at = expires_at — и при ленивом чтении, и после перевода в expired
	for _, r := range page.Items {
		if r.Status != "expired" || r.DecidedAt == nil || !r.DecidedAt.Equal(r.ExpiresAt) {
			t.Fatalf("истёкшая в списке: %+v", r)
		}
	}
	if p, err := s.TeamRequests(ctx, capID, teamID, "pending", "", 0); err != nil || len(p.Items) != 0 {
		t.Fatalf("pending без просроченных: %v %+v", err, p)
	}
	mine, err := s.MyRequests(ctx, a, "", "", 0)
	if err != nil || len(mine.Items) != 1 || mine.Items[0].Status != "expired" {
		t.Fatalf("мои: %v %+v", err, mine)
	}
	out, err := s.RequestToJoin(ctx, a, teamID, nil)
	if err != nil || !out.Created {
		t.Fatalf("новая заявка после истечения: %v %+v", err, out)
	}
	if st := e.reqStatus(t, old); st != "expired" {
		t.Fatalf("прежняя заявка %s", st)
	}
	if n := e.count(t, `SELECT count(*) FROM team_join_requests WHERE id = $1 AND decided_at = expires_at`, old); n != 1 {
		t.Fatal("перевод в expired: decided_at ≠ expires_at")
	}

	inv := e.invitation(t, teamID, b, capID, testNow.Add(-time.Minute))
	_, err = s.AcceptInvitation(ctx, b, inv)
	wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)
	if o, err := s.Invite(ctx, capID, teamID, "ex_b"); err != nil || !o.Created {
		t.Fatalf("новое приглашение после истечения: %v %+v", err, o)
	}

	code := e.linkCode(t, teamID, capID, "direct", testNow.Add(-time.Second))
	_, err = s.JoinByInvite(ctx, e.player(t, "ex_l"), code, nil)
	wantCode(t, err, http.StatusNotFound, teams.CodeInviteInvalid)

	// роспуск: просроченное открытое — expired с decided_at = expires_at, живое — cancelled
	t3, cap3 := e.squad(t, "ex_cap3", teamstest.Team{})
	late, live := e.request(t, t3, e.player(t, "ex_late"), testNow.Add(-time.Hour)), e.request(t, t3, b, time.Time{})
	var name string
	if err := e.owner.QueryRow(ctx, `SELECT name FROM teams WHERE id = $1`, t3).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Disband(ctx, cap3, t3, 1, name, "ru"); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM team_join_requests WHERE id = $1 AND status = 'expired'
		AND decided_at = expires_at`, late); n != 1 {
		t.Fatal("роспуск: истёкшая — не expired с decided_at = expires_at")
	}
	if n := e.count(t, `SELECT count(*) FROM team_join_requests WHERE id = $1 AND status = 'cancelled'
		AND decided_at = $2`, live, testNow); n != 1 {
		t.Fatal("роспуск: живая — не cancelled в момент роспуска")
	}
}

// Повтор после отказа и сообщение (Р4, Р23, поправка 4): отклонённая 6 дней назад — request_cooldown с available_at,
// 7 дней — ок; сообщение длиннее 200 — 422 length, с переводом строки — 422 format; пустое — NULL в базе; текста
// сообщения нет в событии join_requested.
func TestRequestCooldownAndMessage(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "rc_cap", teamstest.Team{})
	six, seven := e.player(t, "rc_six"), e.player(t, "rc_seven")
	e.declined(t, teamID, six, capID, "request", testNow.Add(-6*24*time.Hour))
	e.declined(t, teamID, seven, capID, "request", testNow.Add(-7*24*time.Hour))
	_, err := s.RequestToJoin(ctx, six, teamID, nil)
	p := wantCode(t, err, http.StatusConflict, teams.CodeRequestCooldown)
	if p.AvailableAt == nil || !p.AvailableAt.Equal(testNow.Add(24*time.Hour)) {
		t.Fatalf("available_at %v", p.AvailableAt)
	}
	if out, err := s.RequestToJoin(ctx, seven, teamID, ptr("Через неделю")); err != nil || !out.Created {
		t.Fatalf("через 7 дней: %v %+v", err, out)
	}

	m := e.player(t, "rc_msg")
	_, err = s.RequestToJoin(ctx, m, teamID, ptr(strings.Repeat("я", 201)))
	wantField(t, err, "body.message", "length")
	_, err = s.RequestToJoin(ctx, m, teamID, ptr("две\nстроки"))
	wantField(t, err, "body.message", "format")
	out, err := s.RequestToJoin(ctx, m, teamID, ptr("   "))
	if err != nil || out.Request.Message != nil {
		t.Fatalf("пустое сообщение: %v %+v", err, out)
	}
	if n := e.count(t, `SELECT count(*) FROM team_join_requests WHERE id = $1 AND message IS NULL`, out.Request.ID); n != 1 {
		t.Fatal("пустое сообщение — не NULL")
	}
	text := "Текст заявки капитану"
	sOut, err := s.RequestToJoin(ctx, e.player(t, "rc_text"), teamID, ptr(text))
	if err != nil || sOut.Request.Message == nil || *sOut.Request.Message != text {
		t.Fatalf("сообщение: %v %+v", err, sOut)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE event_type = 'teams.join_requested' AND aggregate_id = $1
		AND payload->>'request_id' = $2 AND payload->>'source' = 'request'`, teamID, sOut.Request.ID.String()); n != 1 {
		t.Fatal("join_requested")
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE payload::text LIKE '%' || $1 || '%'`, text); n != 0 {
		t.Fatal("текст сообщения в outbox")
	}
}

// Заявитель в бане или периоде удаления (спека §3.15, поправка 2): капитан не видит его заявок и приглашений, принять,
// отклонить и отменить — единый 404 not_found.
func TestRestrictedApplicantHidden(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "rh_cap", teamstest.Team{})
	banned, hidden, ok := e.player(t, "rh_banned"), e.player(t, "rh_hidden"), e.player(t, "rh_ok")
	reqB, reqH := e.request(t, teamID, banned, time.Time{}), e.request(t, teamID, hidden, time.Time{})
	e.request(t, teamID, ok, time.Time{})
	t2, cap2 := e.squad(t, "rh_cap2", teamstest.Team{})
	invB := e.invitation(t, t2, banned, cap2, time.Time{})
	if err := teamstest.SetStatus(ctx, e.owner, banned, "banned"); err != nil {
		t.Fatal(err)
	}
	if err := teamstest.SetStatus(ctx, e.owner, hidden, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{reqB, reqH} {
		_, err := s.AcceptRequest(ctx, capID, id)
		wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
		_, err = s.DeclineRequest(ctx, capID, id, "other")
		wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	}
	invOK := e.invitation(t, t2, ok, cap2, time.Time{})
	_, err := s.CancelInvitation(ctx, cap2, invB)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	invs, err := s.TeamInvitations(ctx, cap2, t2, "", "", 0)
	if err != nil || len(invs.Items) != 1 || invs.Items[0].ID != invOK {
		t.Fatalf("приглашения: скрытый адресат виден капитану: %v %+v", err, invs)
	}
	page, err := s.TeamRequests(ctx, capID, teamID, "", "", 0)
	if err != nil || len(page.Items) != 1 || page.Items[0].User.UserID != ok {
		t.Fatalf("список: %v %+v", err, page)
	}
	if st := e.reqStatus(t, reqB); st != "pending" {
		t.Fatalf("заявка в бане %s", st)
	}
}

// Решения по заявке и списки (§3.6, Р27, поправка 3): fits_age — у заявок source request и link, без возраста;
// отказ — declined с кодом (вне перечисления — 422), повтор — request_closed; отзыв — только своей (чужая — 404);
// член — 403; заявителю — без user и fits_age.
func TestRequestDecisionsAndLists(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "rd_cap", teamstest.Team{MinAge: ptr(18)})
	member := e.player(t, "rd_m")
	e.member(t, teamID, member, "member")
	adult := e.player(t, "rd_adult")
	young := e.user(t, teamstest.User{Nick: "rd_young", CityID: e.city, Birth: teamstest.Born(16)})
	viaLink := e.player(t, "rd_link")
	reqAdult := e.request(t, teamID, adult, time.Time{})
	reqYoung := e.request(t, teamID, young, time.Time{})
	code := e.linkCode(t, teamID, capID, "request", time.Time{})
	lo, err := s.JoinByInvite(ctx, viaLink, code, nil)
	if err != nil || !lo.Created {
		t.Fatal(err)
	}

	page, err := s.TeamRequests(ctx, capID, teamID, "", "", 0)
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("заявки: %v %+v", err, page)
	}
	fits := map[uuid.UUID]bool{}
	for _, r := range page.Items {
		if r.FitsAge == nil || r.User == nil {
			t.Fatalf("заявка капитану без fits_age или user: %+v", r)
		}
		fits[r.User.UserID] = *r.FitsAge
	}
	if !fits[adult] || fits[young] || !fits[viaLink] {
		t.Fatalf("fits_age %v", fits)
	}
	_, err = s.TeamRequests(ctx, member, teamID, "", "", 0)
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)

	_, err = s.DeclineRequest(ctx, capID, reqYoung, "rude")
	wantField(t, err, "body.reason_code", "enum")
	_, err = s.DeclineRequest(ctx, member, reqYoung, "other")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	d, err := s.DeclineRequest(ctx, capID, reqYoung, "roster_full")
	if err != nil || d.Status != "declined" || d.DeclineReason == nil || *d.DeclineReason != "roster_full" ||
		d.User == nil || d.FitsAge == nil {
		t.Fatalf("отказ: %v %+v", err, d)
	}
	_, err = s.DeclineRequest(ctx, capID, reqYoung, "other")
	wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)

	_, err = s.WithdrawRequest(ctx, young, reqAdult)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	w, err := s.WithdrawRequest(ctx, adult, reqAdult)
	if err != nil || w.Status != "withdrawn" || w.User != nil || w.FitsAge != nil {
		t.Fatalf("отзыв: %v %+v", err, w)
	}
	_, err = s.WithdrawRequest(ctx, adult, reqAdult)
	wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)
	mine, err := s.MyRequests(ctx, young, "declined", "", 0)
	if err != nil || len(mine.Items) != 1 || mine.Items[0].User != nil || mine.Items[0].FitsAge != nil ||
		*mine.Items[0].DeclineReason != "roster_full" {
		t.Fatalf("мои заявки: %v %+v", err, mine)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.join_decided'`,
		teamID); n != 2 {
		t.Fatalf("join_decided %d", n)
	}
	// уже член — заявка 409 already_member (а не 200, как у ссылки)
	_, err = s.RequestToJoin(ctx, member, teamID, nil)
	wantCode(t, err, http.StatusConflict, teams.CodeAlreadyMember)
}

// Мои заявки (m3): команда в городе выключенной страны не попадает; курсор при limit=1 обходит все без потерь и дублей.
func TestMyRequestsPaging(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	me := e.player(t, "mp_me")
	var want []uuid.UUID
	for i, nick := range []string{"mp_c1", "mp_c2", "mp_c3"} {
		teamID, _ := e.squad(t, nick, teamstest.Team{})
		id := e.request(t, teamID, me, time.Time{})
		e.exec(t, `UPDATE team_join_requests SET created_at = now() - make_interval(mins => $2) WHERE id = $1`, id, i)
		want = append(want, id) // новые первыми: c1 (0 мин), c2, c3
	}
	off := e.seedCity(t, teamstest.City{Code: "XC", Enabled: false})
	hiddenTeam, _ := e.squad(t, "mp_off", teamstest.Team{CityID: off})
	e.request(t, hiddenTeam, me, time.Time{})

	var got []uuid.UUID
	cursor := ""
	for range 5 {
		page, err := s.MyRequests(ctx, me, "", cursor, 1)
		if err != nil || len(page.Items) != 1 { // пустая страница при живом курсоре — фильтр страны не в запросе
			t.Fatalf("страница: %v %+v", err, page)
		}
		for _, r := range page.Items {
			got = append(got, r.ID)
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if !slices.Equal(got, want) {
		t.Fatalf("обход курсором %v, ждали %v (без заявки в выключенную страну)", got, want)
	}
	_, err := s.MyRequests(ctx, me, "", "не-курсор", 0)
	wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)
}
