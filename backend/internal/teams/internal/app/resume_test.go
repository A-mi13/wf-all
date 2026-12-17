package app

import (
	"context"
	"testing"
	"time"

	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/teamstest"
)

// TestResume — R18, §3.11: captain_away → active (флаг снят, teams.resumed, версия + 1 — только пересчётом); без флага —
// 200 без записи и события; флаг при бане — флаг снят, статус captain_banned без события; вице — ErrForbiddenRole;
// архивная — ErrTeamNotActive.
func TestResume(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	vice := e.user("rs_vice", false)
	tid, capID := e.claimTeam("rs", "paused", domain.PauseCaptainAway, true, vice)

	_, err := e.a.Resume(ctx, vice, tid, "ru")
	wantErr(t, err, ErrForbiddenRole)
	tm, err := e.a.Resume(ctx, capID, tid, "ru")
	if err != nil || tm.Status != domain.StatusActive || tm.PauseReason != nil || tm.Version != 2 {
		t.Fatalf("снятие captain_away: %+v %v", tm.Summary, err)
	}
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND away_since IS NULL AND status = 'active'
		AND version = 2`, tid); n != 1 {
		t.Fatal("флаг не снят")
	}
	evs := e.events(tid)
	if len(evs) != 1 || !startsWith(evs[0], EventResumed) {
		t.Fatalf("события %v", evs)
	}
	// повтор: флага нет — 200 без записи
	tm, err = e.a.Resume(ctx, capID, tid, "ru")
	if err != nil || tm.Version != 2 || len(e.events(tid)) != 1 {
		t.Fatalf("повтор: %+v %v", tm.Summary, err)
	}

	// флаг при бане: снят, пауза captain_banned остаётся, события нет
	cap2 := e.user("rs_cap2", true)
	t2 := e.team(teamstest.Team{CaptainID: cap2, Status: "paused", PauseReason: domain.PauseCaptainBanned})
	until := time.Now().Add(72 * time.Hour) // срочный: бессрочный без других членов — авто-архив
	e.ban(cap2, &until)
	e.exec(`UPDATE teams SET away_since = now() - interval '3 days' WHERE id = $1`, t2)
	tm, err = e.a.Resume(ctx, cap2, t2, "ru")
	if err != nil || tm.Status != domain.StatusPaused || tm.PauseReason == nil ||
		*tm.PauseReason != domain.PauseCaptainBanned {
		t.Fatalf("флаг при бане: %+v %v", tm.Summary, err)
	}
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND away_since IS NULL`, t2); n != 1 ||
		len(e.events(t2)) != 0 {
		t.Fatalf("флаг при бане: снят %d, события %v", n, e.events(t2))
	}

	t3, cap3 := e.claimTeam("rs3", "archived", "", false)
	_, err = e.a.Resume(ctx, cap3, t3, "ru")
	wantErr(t, err, ErrTeamNotActive)
}
