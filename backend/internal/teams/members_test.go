package teams_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Удаление (§3.7, Р5, Р30): вице не удаляет капитана и себя, капитан — себя; удалённый вице снят; код вне enum —
// 422; повтор — 404.
func TestRemoveMember(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "r_cap")
	tm := e.create(t, s, capID, createIn("Удаление"))
	vice, m1, m2, stranger := e.player(t, "r_vice"), e.player(t, "r_m1"), e.player(t, "r_m2"), e.player(t, "r_str")
	e.member(t, tm.ID, vice, "vice")
	e.member(t, tm.ID, m1, "member")
	e.member(t, tm.ID, m2, "member")

	for _, c := range []struct{ actor, target uuid.UUID }{{vice, capID}, {vice, vice}, {capID, capID}, {m1, m2},
		{stranger, m1}} {
		err := s.RemoveMember(ctx, c.actor, tm.ID, c.target, "conduct")
		wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	}
	wantField(t, s.RemoveMember(ctx, capID, tm.ID, m1, "rude"), "body.reason_code", "enum")
	wantCode(t, s.RemoveMember(ctx, capID, tm.ID, stranger, "conduct"), http.StatusNotFound, teams.CodeNotFound)

	// вице удаляет члена
	if err := s.RemoveMember(ctx, vice, tm.ID, m2, "inactive"); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'removed'
		AND removed_by = $3 AND leave_reason = 'removed' AND left_at IS NOT NULL`, tm.ID, m2, vice); n != 1 {
		t.Fatal("строка удалённого")
	}
	wantCode(t, s.RemoveMember(ctx, vice, tm.ID, m2, "inactive"), http.StatusNotFound, teams.CodeNotFound)

	// капитан удаляет вице — вице снят, версия + 1, vice_changed и member_left {removed, conduct}
	before, err := s.Get(ctx, capID, tm.ID, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, capID, tm.ID, vice, "conduct"); err != nil {
		t.Fatal(err)
	}
	after, err := s.Get(ctx, vice, tm.ID, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if after.MyRole != nil || after.Version != before.Version+1 {
		t.Fatalf("после удаления вице: роль %v, версия %d (было %d)", after.MyRole, after.Version, before.Version)
	}
	if n := e.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND vice_captain_id IS NULL`, tm.ID); n != 1 {
		t.Fatal("вице не снят")
	}
	got := e.events(t, tm.ID)
	if want := []string{teams.EventVice, teams.EventMemberLeft}; !slices.Equal(got[len(got)-2:], want) {
		t.Fatalf("события: %v", got)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.member_left'
		AND payload->>'status' = 'removed' AND payload->>'reason' = 'conduct' AND payload->>'user_id' = $2
		AND aggregate_version = $3`, tm.ID, vice.String(), after.Version); n != 1 {
		t.Fatal("member_left удалённого вице")
	}
}

// Выход (§3.7, Р30): капитан — 409, вице уходит — вице снят, строка остаётся; не член — 404; из паузы — можно.
func TestLeave(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "l_cap")
	tm := e.create(t, s, capID, createIn("Выход"))
	vice, stranger := e.player(t, "l_vice"), e.player(t, "l_str")
	e.member(t, tm.ID, vice, "vice")

	wantCode(t, s.Leave(ctx, capID, tm.ID), http.StatusConflict, teams.CodeCaptainCannotLeave)
	wantCode(t, s.Leave(ctx, stranger, tm.ID), http.StatusNotFound, teams.CodeNotFound)
	wantCode(t, s.Leave(ctx, stranger, uuid.New()), http.StatusNotFound, teams.CodeNotFound)
	if err := s.Leave(ctx, vice, tm.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'left'
		AND leave_reason = 'self' AND left_at = $3`, tm.ID, vice, testNow); n != 1 {
		t.Fatal("строка ушедшего")
	}
	if n := e.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND vice_captain_id IS NULL AND version = 2`,
		tm.ID); n != 1 {
		t.Fatal("вице не снят")
	}
	got := e.events(t, tm.ID)
	if want := []string{teams.EventVice, teams.EventMemberLeft}; !slices.Equal(got[len(got)-2:], want) {
		t.Fatalf("события: %v", got)
	}
	wantCode(t, s.Leave(ctx, vice, tm.ID), http.StatusNotFound, teams.CodeNotFound)

	// из команды на паузе выйти можно
	pausedCap, member := e.captain(t, "l_pcap"), e.player(t, "l_pm")
	paused := e.team(t, teamstest.Team{CaptainID: pausedCap, Status: "paused"})
	e.member(t, paused, member, "member")
	if err := s.Leave(ctx, member, paused); err != nil {
		t.Fatal(err)
	}
}

// Номер и позиция (§3.7, Р12): 1–99, занятый — 409, номер ушедшего свободен; позиция из PlayerPosition; член — 403.
func TestShirtNumber(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "sh_cap")
	in := createIn("Номера")
	in.Settings.MaxAge = ptr(17)
	tm := e.create(t, s, capID, in)
	a, b := e.player(t, "sh_a"), e.player(t, "sh_b")
	e.member(t, tm.ID, a, "member")
	e.member(t, tm.ID, b, "member")

	for _, n := range []int{0, 100} {
		_, err := s.UpdateMember(ctx, capID, tm.ID, a, teams.MemberUpdate{ShirtNumber: ptr(n)})
		wantField(t, err, "body.shirt_number", "range")
	}
	_, err := s.UpdateMember(ctx, capID, tm.ID, a, teams.MemberUpdate{Position: ptr("LIBERO")})
	wantField(t, err, "body.position", "enum")
	_, err = s.UpdateMember(ctx, b, tm.ID, a, teams.MemberUpdate{ShirtNumber: ptr(10)})
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	_, err = s.UpdateMember(ctx, capID, tm.ID, uuid.New(), teams.MemberUpdate{ShirtNumber: ptr(10)})
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)

	v, err := s.UpdateMember(ctx, capID, tm.ID, a, teams.MemberUpdate{Position: ptr("GK"), ShirtNumber: ptr(10)})
	if err != nil || !v.Details || v.Position == nil || *v.Position != "GK" || v.ShirtNumber == nil ||
		*v.ShirtNumber != 10 || v.Nickname == nil || *v.Nickname != "sh_a" || v.Organizer != nil {
		t.Fatalf("номер 10: %v %+v", err, v)
	}
	_, err = s.UpdateMember(ctx, capID, tm.ID, b, teams.MemberUpdate{ShirtNumber: ptr(10)})
	wantCode(t, err, http.StatusConflict, teams.CodeShirtNumberTaken)
	if err := s.Leave(ctx, a, tm.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateMember(ctx, capID, tm.ID, b, teams.MemberUpdate{ShirtNumber: ptr(10)}); err != nil {
		t.Fatalf("номер ушедшего: %v", err)
	}
	// снять — nil; свой номер капитану — строка капитана с organizer (30 лет при max_age 17)
	cv, err := s.UpdateMember(ctx, capID, tm.ID, capID, teams.MemberUpdate{ShirtNumber: ptr(1)})
	if err != nil || cv.Role != "captain" || cv.Organizer == nil || !*cv.Organizer || *cv.ShirtNumber != 1 {
		t.Fatalf("номер капитана: %v %+v", err, cv)
	}
	bv, err := s.UpdateMember(ctx, capID, tm.ID, b, teams.MemberUpdate{})
	if err != nil || bv.ShirtNumber != nil || bv.Position != nil {
		t.Fatalf("снять: %v %+v", err, bv)
	}
}

// Выход вице ∥ его удаление капитаном (спека §3.16): оба ждут замок команды (точка встречи HoldTeam и
// WaitLockWaiters), после отпускания — ровно одно закрытие членства, второе — 404, по одному vice_changed и
// member_left, без 500 и 40P01.
func TestLeaveRemoveRace(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "race_cap")
	tm := e.create(t, s, capID, createIn("Гонка"))
	vice := e.player(t, "race_vice")
	e.member(t, tm.ID, vice, "vice")

	release := teamstest.HoldTeam(t, e.owner, tm.ID)
	errs := make(chan error, 2)
	go func() { errs <- s.Leave(ctx, vice, tm.ID) }()
	teamstest.WaitLockWaiters(t, e.owner, 1)
	go func() { errs <- s.RemoveMember(ctx, capID, tm.ID, vice, "other") }()
	teamstest.WaitLockWaiters(t, e.owner, 2)
	release()
	ok := 0
	for range 2 {
		err := <-errs
		if err == nil {
			ok++
			continue
		}
		wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	}
	if ok != 1 {
		t.Fatalf("успешных %d", ok)
	}
	got := e.events(t, tm.ID)
	if c := len(slices.DeleteFunc(slices.Clone(got), func(s string) bool { return s != teams.EventMemberLeft })); c != 1 {
		t.Fatalf("member_left %d: %v", c, got)
	}
	if c := len(slices.DeleteFunc(slices.Clone(got), func(s string) bool { return s != teams.EventVice })); c != 1 {
		t.Fatalf("vice_changed %d: %v", c, got)
	}
}
