package teams_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Возраст не утекает (Р46, спека §12): приглашение 15-летнему при min_age 18 — 201 без причин, ответ 15- и 30-летнему
// побайтно одинаков с точностью до id и ника; принятие им же — join_ineligible {too_young} только ему.
func TestInviteNoAgeOracle(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "na_cap", teamstest.Team{MinAge: ptr(18)})
	young := e.user(t, teamstest.User{Nick: "na_young", CityID: e.city, Birth: teamstest.Born(15)})
	e.user(t, teamstest.User{Nick: "na_adult", CityID: e.city, Birth: teamstest.Born(30)})
	norm := func(out teams.JoinOutcome) []byte {
		t.Helper()
		if out.Invitation == nil || out.Invitation.User == nil {
			t.Fatalf("исход %+v", out)
		}
		inv := *out.Invitation
		inv.ID, inv.User = uuid.Nil, nil
		out.Invitation = &inv
		b, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	o1, err := s.Invite(ctx, capID, teamID, "na_young")
	if err != nil || o1.Outcome != "invitation" || !o1.Created || o1.Invitation.Status != "pending" ||
		o1.Invitation.User.UserID != young || o1.Invitation.User.Nickname != "na_young" ||
		!o1.Invitation.ExpiresAt.Equal(testNow.Add(14*24*time.Hour)) || o1.Invitation.Team.ID != teamID {
		t.Fatalf("приглашение 15-летнему: %v %+v", err, o1)
	}
	o2, err := s.Invite(ctx, capID, teamID, "na_adult")
	if err != nil {
		t.Fatal(err)
	}
	if a, b := norm(o1), norm(o2); string(a) != string(b) {
		t.Fatalf("ответы различаются:\n%s\n%s", a, b)
	}
	_, err = s.AcceptInvitation(ctx, young, o1.Invitation.ID)
	wantReasons(t, err, "too_young")
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.invited'`,
		teamID); n != 2 {
		t.Fatalf("invited %d", n)
	}
}

// Ник (§3.5, Р3, Р24, Р58): нет ника, прежний ник в карантине, бан, период удаления — один 404 player_not_found; уже
// член — 409 already_member; повтор — 200 с тем же приглашением; отклонённое 6 дней назад — invite_cooldown с
// available_at, 7 дней — ок; открытая заявка игрока — принята (200 member, Р55).
func TestInviteNickname(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "in_cap", teamstest.Team{})
	vice := e.player(t, "in_vice")
	e.member(t, teamID, vice, "vice")
	prev := e.player(t, "in_prev")
	e.exec(t, `INSERT INTO nickname_reservations (nickname_normalized, previous_user_id, expires_at)
		VALUES (normalize_text('in_old'), $1, now() + interval '30 days')`, prev)
	e.user(t, teamstest.User{Nick: "in_banned", CityID: e.city, Status: "banned"})
	e.user(t, teamstest.User{Nick: "in_hidden", CityID: e.city, Hidden: true})
	e.user(t, teamstest.User{Nick: "in_deleted", CityID: e.city, Status: "deleted"})
	for _, nick := range []string{"in_nobody", "in_old", "in_banned", "in_hidden", "in_deleted", ""} {
		_, err := s.Invite(ctx, capID, teamID, nick)
		if err != teams.ErrPlayerNotFound { //nolint:errorlint // одна и та же ошибка-значение на каждой ветке
			t.Fatalf("%q: %v — ждали ErrPlayerNotFound", nick, err)
		}
	}
	_, err := s.Invite(ctx, capID, teamID, "in_vice")
	wantCode(t, err, http.StatusConflict, teams.CodeAlreadyMember)
	member, stranger := e.player(t, "in_m"), e.player(t, "in_s")
	e.member(t, teamID, member, "member")
	_, err = s.Invite(ctx, member, teamID, "in_s")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)

	first, err := s.Invite(ctx, vice, teamID, "IN_S")
	if err != nil || !first.Created || first.Invitation.User.UserID != stranger {
		t.Fatalf("приглашение вице: %v %+v", err, first)
	}
	again, err := s.Invite(ctx, capID, teamID, "in_s")
	if err != nil || again.Created || again.Outcome != "invitation" || again.Invitation.ID != first.Invitation.ID {
		t.Fatalf("повтор: %v %+v", err, again)
	}
	if n := e.count(t, `SELECT count(*) FROM team_join_requests WHERE invited_by = $1`, vice); n != 1 {
		t.Fatal("invited_by — пригласивший вице")
	}

	sixDays, sevenDays := e.player(t, "in_six"), e.player(t, "in_seven")
	e.declined(t, teamID, sixDays, capID, "invite", testNow.Add(-6*24*time.Hour))
	e.declined(t, teamID, sevenDays, capID, "invite", testNow.Add(-7*24*time.Hour))
	_, err = s.Invite(ctx, capID, teamID, "in_six")
	p := wantCode(t, err, http.StatusConflict, teams.CodeInviteCooldown)
	if p.AvailableAt == nil || !p.AvailableAt.Equal(testNow.Add(24*time.Hour)) {
		t.Fatalf("available_at %v", p.AvailableAt)
	}
	if out, err := s.Invite(ctx, capID, teamID, "in_seven"); err != nil || !out.Created {
		t.Fatalf("через 7 дней: %v %+v", err, out)
	}

	applicant := e.player(t, "in_app")
	req := e.request(t, teamID, applicant, time.Time{})
	out, err := s.Invite(ctx, capID, teamID, "in_app")
	wantMember(t, out, err, teamID, applicant)
	if st := e.reqStatus(t, req); st != "accepted" {
		t.Fatalf("заявка %s", st)
	}
}

// Решения по приглашению (§3.5): отказ приглашённого — declined, повтор — request_closed; чужое — 404; отмена капитаном
// или вице — cancelled, членом — 403; списки — капитану с ником, игроку без; принятие повтором — текущее членство (Р4).
func TestInvitationDecisions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "id_cap", teamstest.Team{})
	member := e.player(t, "id_m")
	e.member(t, teamID, member, "member")
	a, b, c := e.player(t, "id_a"), e.player(t, "id_b"), e.player(t, "id_c")
	invA := e.invitation(t, teamID, a, member, time.Time{}) // пригласил не капитан: invited_by — не капитан и не решивший
	invB := e.invitation(t, teamID, b, member, time.Time{})
	invC := e.invitation(t, teamID, c, capID, time.Time{})

	_, err := s.DeclineInvitation(ctx, b, invA)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	d, err := s.DeclineInvitation(ctx, a, invA)
	if err != nil || d.Status != "declined" || d.DecidedAt == nil || d.User != nil || d.Team.ID != teamID {
		t.Fatalf("отказ: %v %+v", err, d)
	}
	_, err = s.DeclineInvitation(ctx, a, invA)
	wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)
	_, err = s.AcceptInvitation(ctx, a, invA)
	wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)

	_, err = s.CancelInvitation(ctx, member, invB)
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	_, err = s.CancelInvitation(ctx, capID, uuid.Must(uuid.NewV7()))
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	cn, err := s.CancelInvitation(ctx, capID, invB)
	if err != nil || cn.Status != "cancelled" || cn.User == nil || cn.User.Nickname != "id_b" {
		t.Fatalf("отмена: %v %+v", err, cn)
	}
	_, err = s.CancelInvitation(ctx, capID, invB)
	wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)

	m1, err := s.AcceptInvitation(ctx, c, invC)
	if err != nil || m1.Status != "active" || m1.Role != "member" || m1.TeamID != teamID {
		t.Fatalf("принятие: %v %+v", err, m1)
	}
	m2, err := s.AcceptInvitation(ctx, c, invC)
	if err != nil || m2 != m1 {
		t.Fatalf("повтор принятия: %v %+v", err, m2)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.invitation_decided'`,
		teamID); n != 3 {
		t.Fatalf("invitation_decided %d", n)
	}

	page, err := s.TeamInvitations(ctx, capID, teamID, "", "", 2)
	if err != nil || len(page.Items) != 2 || page.NextCursor == nil || page.Items[0].User == nil {
		t.Fatalf("приглашения команды: %v %+v", err, page)
	}
	rest, err := s.TeamInvitations(ctx, capID, teamID, "", *page.NextCursor, 2)
	if err != nil || len(rest.Items) != 1 || rest.NextCursor != nil {
		t.Fatalf("вторая страница: %v %+v", err, rest)
	}
	only, err := s.TeamInvitations(ctx, capID, teamID, "cancelled", "", 0)
	if err != nil || len(only.Items) != 1 || only.Items[0].ID != invB {
		t.Fatalf("фильтр статуса: %v %+v", err, only)
	}
	_, err = s.TeamInvitations(ctx, member, teamID, "", "", 0)
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	mine, err := s.MyInvitations(ctx, a, "", "", 0)
	if err != nil || len(mine.Items) != 1 || mine.Items[0].ID != invA || mine.Items[0].User != nil ||
		mine.Items[0].Status != "declined" {
		t.Fatalf("мои приглашения: %v %+v", err, mine)
	}
	teamstest.WantRecipients(t, e.owner, "teams.invitation_decided declined", "teams.invitation_decided cancelled", "teams.invitation_decided accepted")
}
