package admin

import (
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/identity/internal/app"
)

// План teams 2, R2: IdentityCaptainApplication.team_handover (очередь, карточка, история) — {transfer_id, team_id} у
// заявки «принимает команду», null у обычной.
func TestCaptainApplicationTeamHandover(t *testing.T) {
	t.Parallel()
	transfer, team := uuid.New(), uuid.New()
	got := captainApplication(app.AdminApplication{CaptainApplication: app.CaptainApplication{ID: uuid.New(),
		Status: "pending", TeamHandover: &app.TeamHandover{TransferID: transfer, TeamID: team}}})
	if got.TeamHandover == nil || got.TeamHandover.TransferId != transfer || got.TeamHandover.TeamId != team {
		t.Fatalf("пометка: %+v", got.TeamHandover)
	}
	if plain := captainApplication(app.AdminApplication{}); plain.TeamHandover != nil {
		t.Fatalf("обычная заявка: %+v", plain.TeamHandover)
	}
}
