package teams_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Коды контракта «капитан пропал» и resumeTeam (план 2, Task 7, R16–R18): игроку — 409 claim_not_allowed с available_at
// (начало суток), 409 claim_exists, 403 forbidden_role, 409 request_closed, 409 team_not_active; сотруднику — 403
// auth.forbidden, 404 not_found (чужой город), 400 validation.failed body.reason_code, 409 transfer_exists,
// request_closed.
func TestClaimClientErrors(t *testing.T) {
	t.Parallel()
	e, other := newAdminEnv(t)
	ctx := context.Background()
	s := e.apiSvc(t)
	adm := e.adm()
	capID, vice, m := e.captain(t, "cl_cap"), e.player(t, "cl_vice"), e.player(t, "cl_m")
	tid := e.team(t, teamstest.Team{CaptainID: capID})
	e.member(t, tid, vice, "vice")
	e.member(t, tid, m, "member")
	e.exec(t, `UPDATE users SET last_seen_on = $2::date WHERE id = $1`, capID,
		testNow.AddDate(0, 0, -59).Format(time.DateOnly))
	in := teams.ClaimInput{ReasonCode: "captain_unreachable"}

	_, err := s.Claim(ctx, m, tid, in, "")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	_, err = s.Claim(ctx, vice, tid, teams.ClaimInput{ReasonCode: "nope"}, "")
	wantField(t, err, "body.reason_code", "enum")
	_, err = s.Claim(ctx, vice, tid, in, "")
	p := wantCode(t, err, http.StatusConflict, teams.CodeClaimNotAllowed)
	if p.AvailableAt == nil || !p.AvailableAt.Equal(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("available_at %v", p.AvailableAt)
	}
	e.clock.Set(*p.AvailableAt)
	c, err := s.Claim(ctx, vice, tid, in, "")
	if err != nil || c.Basis != "captain_inactive" {
		t.Fatalf("на границе: %+v %v", c, err)
	}
	_, err = s.Claim(ctx, vice, tid, in, "")
	wantCode(t, err, http.StatusConflict, teams.CodeClaimExists)
	_, err = s.WithdrawClaim(ctx, m, c.ID)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)

	mod := e.staffOf(t, perm.Moderator, other)
	sup := e.staffOf(t, perm.Support)
	own := e.staffOf(t, perm.Owner)
	_, err = adm.ApproveClaim(ctx, sup, c.ID)
	wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	_, err = adm.ApproveClaim(ctx, mod, c.ID)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = adm.RejectClaim(ctx, own, c.ID, "nope")
	fp := wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)
	if len(fp.Errors) != 1 || fp.Errors[0].Field != "body.reason_code" {
		t.Fatalf("поля %+v", fp.Errors)
	}
	if _, err := teamstest.SeedTransfer(ctx, e.owner, tid, capID, m, "pending", e.clock.Now().Add(24*time.Hour),
		uuid.Nil); err != nil {
		t.Fatal(err)
	}
	_, err = adm.ApproveClaim(ctx, own, c.ID)
	wantCode(t, err, http.StatusConflict, teams.CodeTransferExists)
	if _, err := adm.RejectClaim(ctx, own, c.ID, "captain_active"); err != nil {
		t.Fatal(err)
	}
	_, err = adm.ApproveClaim(ctx, own, c.ID)
	wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)
	_, err = s.WithdrawClaim(ctx, vice, c.ID)
	wantCode(t, err, http.StatusConflict, teams.CodeRequestClosed)

	_, err = s.Resume(ctx, vice, tid, "")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	gone := e.team(t, teamstest.Team{CaptainID: e.captain(t, "cl_cap2"), Status: "archived"})
	var capGone uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT captain_id FROM teams WHERE id = $1`, gone).Scan(&capGone); err != nil {
		t.Fatal(err)
	}
	_, err = s.Resume(ctx, capGone, gone, "")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
}
