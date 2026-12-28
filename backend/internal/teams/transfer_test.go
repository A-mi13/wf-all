package teams_test

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// svcIdentity — сервис с identity/intx (порт teams.city_captaincy — настоящий, профиль — разрешён).
func (e *env) svcIdentity(t *testing.T) teams.Service {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	ins, err := river.NewClient(riverpgxv5.New(e.as), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	x, err := intx.New(intx.Deps{Pool: e.as, Clock: e.clock, Geo: geo.New(e.as), River: ins, Log: log,
		CaptainChecks: []identity.CaptainCheck{allowProfile{},
			teams.CityCaptaincyCheck()}})
	if err != nil {
		t.Fatal(err)
	}
	return teams.New(teams.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), Consent: consentV1, InviteKeys: e.ring,
		WebOrigin: "https://wf.example", Identity: x})
}

// Коды контракта передачи (план 2, R9, R10): 403 forbidden_role, 422 body.to_user_id conflict, 404 not_found, 409
// transfer_exists, 409 handover_ineligible {reasons, available_at}, 409 transfer_closed; getTeamCaptaincy — 403.
func TestTransferClientErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svcIdentity(t)
	ctx := context.Background()
	capID, vice, m := e.captain(t, "tc_cap"), e.player(t, "tc_vice"), e.player(t, "tc_m")
	tid := e.team(t, teamstest.Team{CaptainID: capID})
	e.member(t, tid, vice, "vice")
	e.member(t, tid, m, "member")

	_, err := s.StartTransfer(ctx, vice, tid, m)
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	_, err = s.StartTransfer(ctx, capID, tid, capID)
	wantField(t, err, "body.to_user_id", "conflict")
	_, err = s.StartTransfer(ctx, capID, tid, e.player(t, "tc_x"))
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	tr, err := s.StartTransfer(ctx, capID, tid, m)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.StartTransfer(ctx, capID, tid, vice)
	wantCode(t, err, http.StatusConflict, teams.CodeTransferExists)

	// отказ модератора 3 дня назад — handover_ineligible с available_at (identity), причин нет
	e.exec(t, `INSERT INTO captain_applications (user_id, city_id, status, reviewed_at, reviewed_by_label,
		rejection_code, closed_at) VALUES ($1, $2, 'rejected', $3, 'Модератор', 'insufficient_info', $3)`, m, e.city,
		testNow.Add(-3*24*time.Hour))
	_, err = s.AcceptTransfer(ctx, m, tr.ID, &teams.VisibilityInput{Visible: true, TextVersion: consentV1.Version}, "")
	p := wantCode(t, err, http.StatusConflict, teams.CodeHandoverIneligible)
	if p.AvailableAt == nil || !p.AvailableAt.Equal(testNow.Add(4*24*time.Hour)) {
		t.Fatalf("available_at %v", p.AvailableAt)
	}

	// капитан приостановленной команды города — handover_ineligible {reasons: [captain_elsewhere_in_city]}
	other := e.player(t, "tc_other")
	e.team(t, teamstest.Team{CaptainID: other, Status: "paused", PauseReason: "captain_permit_revoked"})
	e.member(t, tid, other, "member")
	_, err = s.CancelTransfer(ctx, capID, tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	tr2, err := s.StartTransfer(ctx, capID, tid, other)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.AcceptTransfer(ctx, other, tr2.ID, &teams.VisibilityInput{Visible: true, TextVersion: consentV1.Version},
		"")
	p = wantCode(t, err, http.StatusConflict, teams.CodeHandoverIneligible)
	if !slices.Equal(p.Reasons, []string{teams.ReasonCaptainElsewhere}) {
		t.Fatalf("reasons %v", p.Reasons)
	}

	e.clock.Set(testNow.Add(7*24*time.Hour + time.Second))
	_, err = s.DeclineTransfer(ctx, other, tr2.ID)
	wantCode(t, err, http.StatusConflict, teams.CodeTransferClosed)
	_, err = s.Captaincy(ctx, e.player(t, "tc_y"), tid)
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	if c, err := s.Captaincy(ctx, vice, tid); err != nil || c.Transfer != nil || c.Claim != nil {
		t.Fatalf("капитанство: %+v %v", c, err)
	}
}

// allowProfile — порт players.profile_complete, который разрешает всё (identitytest тестам teams недоступен — archtest).
type allowProfile struct{}

func (allowProfile) Name() string { return identity.CheckProfileComplete }

func (allowProfile) Check(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (string, bool, error) {
	return "", true, nil
}
