package teams_test

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"testing"
	"time"

	"wf/backend/internal/platform/perm"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Правка на паузе (R13, ревью плана I9): captain_away — капитан правит и переименовывает (200); прочие паузы —
// 409 team_not_active, в том числе вице.
func TestUpdatePausedAway(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	awayCap := e.captain(t, "pa_cap")
	away := e.team(t, teamstest.Team{CaptainID: awayCap, Status: "paused", PauseReason: "captain_away"})
	tm, err := s.Get(ctx, awayCap, away, "ru")
	if err != nil {
		t.Fatal(err)
	}
	up, err := s.Update(ctx, awayCap, away, updateIn(tm, func(s *teams.Settings) { s.RosterLimit = 12 }), "ru")
	if err != nil {
		t.Fatalf("правка на паузе captain_away: %v", err)
	}
	if _, err := s.Rename(ctx, awayCap, away, "Вернулись", up.Team.Version, "ru"); err != nil {
		t.Fatalf("переименование на паузе captain_away: %v", err)
	}

	bannedCap, vice := e.captain(t, "pb_cap"), e.player(t, "pb_vice")
	banned := e.team(t, teamstest.Team{CaptainID: bannedCap, Status: "paused", PauseReason: "captain_banned"})
	e.member(t, banned, vice, "vice")
	bt, err := s.Get(ctx, vice, banned, "ru")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Update(ctx, vice, banned, updateIn(bt, nil), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	_, err = s.Rename(ctx, bannedCap, banned, "Без капитана", bt.Version, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
}

// Последний член уходит с паузы без капитана (R13, отказ 3 ревью плана): авто-архив в той же транзакции; пока
// остаётся другой активный член — пауза.
func TestLastMemberLeavesPaused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	status := func(teamID any) string {
		t.Helper()
		var st string
		if err := e.owner.QueryRow(ctx, `SELECT status::text || '/' || coalesce(pause_reason, archive_reason, '')
			FROM teams WHERE id = $1`, teamID).Scan(&st); err != nil {
			t.Fatal(err)
		}
		return st
	}
	gone, vice, member := e.captain(t, "lm_cap"), e.player(t, "lm_vice"), e.player(t, "lm_m")
	tid := e.team(t, teamstest.Team{CaptainID: gone, Status: "paused", PauseReason: "captain_deleted"})
	e.member(t, tid, vice, "vice")
	e.member(t, tid, member, "member")
	e.exec(t, `UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone)

	if err := s.RemoveMember(ctx, vice, tid, member, "other"); err != nil {
		t.Fatal(err)
	}
	if got := status(tid); got != "paused/captain_deleted" {
		t.Fatalf("после удаления члена при оставшемся вице: %s", got)
	}
	if err := s.Leave(ctx, vice, tid); err != nil {
		t.Fatal(err)
	}
	if got := status(tid); got != "archived/abandoned" {
		t.Fatalf("последний член ушёл: %s, ждали archived/abandoned", got)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = $2
		AND payload->>'archive_reason' = 'abandoned'`, tid, teams.EventDisbanded); n != 1 {
		t.Fatal("нет teams.disbanded {abandoned}")
	}

	// пауза captain_banned при бессрочном бане: последний член удалён вице — нет, сам вышел — архив
	bannedCap, last := e.captain(t, "lb_cap"), e.player(t, "lb_m")
	tb := e.team(t, teamstest.Team{CaptainID: bannedCap, Status: "paused", PauseReason: "captain_banned"})
	e.member(t, tb, last, "member")
	if err := teamstest.SeedRestriction(ctx, e.owner, bannedCap, "login"); err != nil {
		t.Fatal(err)
	}
	if err := s.Leave(ctx, last, tb); err != nil {
		t.Fatal(err)
	}
	if got := status(tb); got != "archived/abandoned" {
		t.Fatalf("бессрочный бан, последний ушёл: %s", got)
	}

	// пауза captain_away — уход последнего члена статус не пересчитывает
	awayCap, m2 := e.captain(t, "la_cap"), e.player(t, "la_m")
	ta := e.team(t, teamstest.Team{CaptainID: awayCap, Status: "paused", PauseReason: "captain_away"})
	e.member(t, ta, m2, "member")
	if err := s.Leave(ctx, m2, ta); err != nil {
		t.Fatal(err)
	}
	if got := status(ta); got != "paused/captain_away" {
		t.Fatalf("captain_away после ухода: %s", got)
	}
}

// F1: роспуск команды на паузе captain_away и архив модератором команды на паузе — archived, pause_reason и away_since
// сброшены (CHECK teams_status_paused — не 23514).
func TestArchivePausedTeam(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	ctx := context.Background()
	api := e.apiSvc(t)
	awayCap := e.captain(t, "ap_cap")
	away := e.team(t, teamstest.Team{CaptainID: awayCap, Status: "paused", PauseReason: "captain_away"})
	tm, err := api.Get(ctx, awayCap, away, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.Disband(ctx, awayCap, away, tm.Version, tm.Name, "ru"); err != nil {
		t.Fatalf("роспуск на паузе: %v", err)
	}
	revoked := e.team(t, teamstest.Team{CaptainID: e.captain(t, "ap_cap2"), Status: "paused",
		PauseReason: "captain_permit_revoked"})
	e.exec(t, `UPDATE teams SET away_since = now() WHERE id = $1`, revoked)
	if _, err := e.adm().Archive(ctx, e.staffOf(t, perm.Moderator, e.city), revoked, "inactive", 1); err != nil {
		t.Fatalf("архив модератором на паузе: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM teams WHERE id IN ($1, $2) AND status = 'archived'
		AND pause_reason IS NULL AND away_since IS NULL`, away, revoked); n != 2 {
		t.Fatalf("в архиве без паузы %d из 2", n)
	}
}

// F2: заявка с карточки на паузе при открытом приглашении принимает приглашение (как acceptOpen, CanDecideOpen — 200
// member); без приглашения — 409 team_not_active.
func TestRequestToJoinPausedWithInvitation(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "rp_cap", teamstest.Team{Status: "paused", PauseReason: "captain_banned"})
	invited, other := e.player(t, "rp_inv"), e.player(t, "rp_other")
	e.invitation(t, teamID, invited, capID, time.Time{})
	out, err := s.RequestToJoin(ctx, invited, teamID, nil)
	wantMember(t, out, err, teamID, invited)
	_, err = s.RequestToJoin(ctx, other, teamID, nil)
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
}

// F4: все 50 кандидатов slug заняты — запасной суффикс <база>-<6 знаков base36>, команда создана (не 500).
func TestSlugFallback(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	first := e.create(t, s, e.captain(t, "sf_cap1"), createIn("Орлы"))
	// прежняя команда в архиве (название свободно, slug остаётся за ней) и занимает base-2 … base-50
	e.exec(t, `UPDATE teams SET status = 'archived', archived_at = now(), archive_reason = 'disbanded' WHERE id = $1`,
		first.ID)
	for i := 2; i <= 50; i++ {
		e.exec(t, `INSERT INTO team_slug_history (slug, team_id, created_at) VALUES ($1, $2, now())`,
			fmt.Sprintf("%s-%d", first.Slug, i), first.ID)
	}
	second := e.create(t, s, e.captain(t, "sf_cap2"), createIn("Орлы"))
	if !regexp.MustCompile(`^` + regexp.QuoteMeta(first.Slug) + `-[0-9a-z]{6}$`).MatchString(second.Slug) {
		t.Fatalf("slug %q, ждали %s-<6 знаков base36>", second.Slug, first.Slug)
	}
}
