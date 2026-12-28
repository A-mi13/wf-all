package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/platform/perm"
	"wf/backend/internal/teams/teamstest"
)

// Запросы «капитан пропал» на поднятом admin-api под ролью admin (план teams 2, Task 9): список, отказ и одобрение
// отвечают сценарием, не 501; одобрение создаёт передачу заявителю.
func TestAdminClaimsWired(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	stop, _ := e.startServer()
	defer stop()
	_, tok := e.staffSession("claims.owner@wf.example", string(perm.Owner))
	team, _, who := e.seedSquad("CW")
	for _, c := range []struct{ verb, body, status string }{{"reject", `{"reason_code":"captain_active"}`, "rejected"},
		{"approve", "", "approved"}} {
		claim, err := teamstest.SeedClaim(context.Background(), e.owner, team, who)
		if err != nil {
			t.Fatal(err)
		}
		if code, body := e.request(http.MethodGet, "/v1/captaincy-claims?team_id="+team.String(), tok, ""); code != http.StatusOK ||
			!strings.Contains(body, `"id":"`+claim.String()+`"`) {
			t.Fatalf("список: %d %s", code, body)
		}
		if code, body := e.request(http.MethodPost, "/v1/captaincy-claims/"+claim.String()+"/"+c.verb, tok, c.body); code != http.StatusOK ||
			!strings.Contains(body, `"status":"`+c.status+`"`) {
			t.Fatalf("%s: %d %s", c.verb, code, body)
		}
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE team_id = $1 AND to_user_id = $2 AND status = 'pending'`,
		team, who); n != 1 {
		t.Fatalf("передач заявителю %d", n)
	}
}

// Архив команды модератором при живой передаче awaiting_permit: под ролью admin передача закрывается, а заявка,
// созданная передачей, отзывается (intx.ClearHandoverInTx, гранты R5) — модератор не выдаст допуск без команды.
func TestAdminArchiveClosesHandover(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	stop, _ := e.startServer()
	defer stop()
	_, tok := e.staffSession("archive.owner@wf.example", string(perm.Owner))
	team, capID, to := e.seedSquad("AW")
	app := uuid.New()
	tr, err := teamstest.SeedTransfer(context.Background(), e.owner, team, capID, to, "awaiting_permit", time.Time{}, app)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO captain_applications (id, user_id, city_id, status, team_handover, team_handover_team_id,
		handover_created, created_at, updated_at)
		SELECT $1, $2, city_id, 'pending', $3, id, true, now(), now() FROM teams WHERE id = $4`, app, to, tr, team)

	if code, body := e.request(http.MethodPost, "/v1/teams/"+team.String()+"/archive", tok,
		`{"reason_code":"inactive","version":1}`); code != http.StatusOK || !strings.Contains(body, `"status":"archived"`) {
		t.Fatalf("архив: %d %s", code, body)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'cancelled' AND decided_at IS NOT NULL`, tr); n != 1 {
		t.Fatal("передача awaiting_permit не закрыта архивом")
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'withdrawn'`, app); n != 1 {
		t.Fatal("заявка, созданная передачей, не отозвана")
	}
}

// seedSquad — команда города новой страны code: капитан и ещё один член.
func (e *testEnv) seedSquad(code string) (team, captain, mate uuid.UUID) {
	e.t.Helper()
	ctx := context.Background()
	must := func(id uuid.UUID, err error) uuid.UUID {
		e.t.Helper()
		if err != nil {
			e.t.Fatal(err)
		}
		return id
	}
	city := must(teamstest.SeedCity(ctx, e.owner, teamstest.City{Code: code, Enabled: true}))
	captain = must(teamstest.SeedUser(ctx, e.owner, teamstest.User{Nick: "sq_cap_" + code, CityID: city}))
	mate = must(teamstest.SeedUser(ctx, e.owner, teamstest.User{Nick: "sq_mate_" + code, CityID: city}))
	team = must(teamstest.SeedTeam(ctx, e.owner, teamstest.Team{CityID: city, CaptainID: captain}))
	must(teamstest.SeedMember(ctx, e.owner, team, mate, "member"))
	return team, captain, mate
}
