package main

import (
	"net/http"
	"strings"
	"testing"

	"wf/backend/internal/platform/perm"
)

// Сборка teams в admin-api (план teams 1, Task 10): assemble собирает хендлер на сервисе (не нулевой), сервер отвечает
// на listTeams не 501 (таблица — 200), на getTeam несуществующей — 404 сценария; операции части 2 — 501 до плана
// teams-2 (pendingTeams2).
func TestAssembleTeamsHandler(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	if a := e.assemble(); a.teams == nil {
		t.Fatal("хендлер teams не собран")
	}
	stop, _ := e.startServer()
	defer stop()
	_, tok := e.staffSession("teams.owner@wf.example", string(perm.Owner))
	if code, body := e.request(http.MethodGet, "/v1/teams", tok, ""); code != http.StatusOK ||
		!strings.Contains(body, `"items"`) {
		t.Fatalf("listTeams: %d %s", code, body)
	}
	if code, body := e.request(http.MethodGet, "/v1/teams/0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10", tok, ""); code != http.StatusNotFound ||
		!strings.Contains(body, `"code":"teams.not_found"`) {
		t.Fatalf("getTeam: %d %s", code, body)
	}
	if code, body := e.request(http.MethodGet, "/v1/captaincy-claims", tok, ""); code != http.StatusNotImplemented {
		t.Fatalf("часть 2: %d %s", code, body)
	}
}
