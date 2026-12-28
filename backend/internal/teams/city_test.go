package teams_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Коды контракта смены города (план 2, R19): 422 query.city_id у превью и body.city_id у смены, 409
// city_change_needs_choices и choice_unavailable, 422 body.captaincy_choices, 401 — аккаунт удалён.
func TestCityChangeClientErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svcIdentity(t)
	ctx := context.Background()
	b := e.seedCity(t, teamstest.City{Code: "XB", Enabled: true})
	capID := e.captain(t, "ch_cap")
	tid := e.team(t, teamstest.Team{CaptainID: capID})

	_, err := s.PreviewCityChange(ctx, capID, uuid.New(), "")
	wantField(t, err, "query.city_id", "enum")
	p, err := s.PreviewCityChange(ctx, capID, b, "")
	if err != nil || !p.ChoicesRequired || len(p.CaptainOf) != 1 || p.CaptainOf[0].TeamID != tid || p.CaptainOf[0].Vice != nil {
		t.Fatalf("превью %+v %v", p, err)
	}
	wantField(t, s.ChangeCity(ctx, capID, uuid.New(), nil), "body.city_id", "enum")
	wantCode(t, s.ChangeCity(ctx, capID, b, nil), http.StatusConflict, teams.CodeCityChangeNeedsChoices)
	wantCode(t, s.ChangeCity(ctx, capID, b, []teams.CityChoice{{TeamID: tid, Choice: teams.ChoiceTransferToVice}}),
		http.StatusConflict, teams.CodeChoiceUnavailable)
	wantField(t, s.ChangeCity(ctx, capID, b, []teams.CityChoice{{TeamID: tid, Choice: teams.ChoicePause},
		{TeamID: uuid.New(), Choice: teams.ChoicePause}}), "body.captaincy_choices", "conflict")
	if err := s.ChangeCity(ctx, capID, b, []teams.CityChoice{{TeamID: tid, Choice: teams.ChoiceStayRemote}}); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, capID)
	wantCode(t, s.ChangeCity(ctx, capID, e.city, nil), http.StatusUnauthorized, httpx.CodeUnauthenticated)
}
