package admin_test

import (
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/teams"
	teamsadmin "wf/backend/internal/teams/admin"
)

// Запросы «капитан пропал»: параметры списка доходят до сервиса (нет параметра — нулевое значение, открытые решает
// сервис), страница — массив и курсор; решения — id из пути и код причины; ответ — AdminCaptaincyClaim целиком;
// ошибка сервиса — как есть.
func TestTeamsAdminClaims(t *testing.T) {
	t.Parallel()
	next, label := "c2", "Ольга В."
	claim := teams.AdminClaim{ID: uuid.New(), TeamID: uuid.New(), TeamName: "Быки Ставрополь", CityID: uuid.New(),
		Claimant: teams.AdminClaimant{UserID: uuid.New(), Nickname: "dima_gk", Role: "vice"}, Basis: "captain_inactive",
		ReasonCode: "team_stalled", Status: "approved", CreatedAt: now, DecidedAt: &now, DecidedByLabel: &label}
	want := oapi.AdminCaptaincyClaim{Id: claim.ID, TeamId: claim.TeamID, TeamName: "Быки Ставрополь", CityId: claim.CityID,
		Claimant: oapi.AdminCaptaincyClaimant{UserId: claim.Claimant.UserID, Nickname: "dima_gk", Role: "vice"},
		Basis:    "captain_inactive", ReasonCode: "team_stalled", Status: "approved", CreatedAt: now, DecidedAt: &now,
		DecidedByLabel: &label}
	fake := &fakeAdmin{claims: teams.AdminClaimPage{Items: []teams.AdminClaim{claim}, NextCursor: &next}}
	h := teamsadmin.New(fake)
	ctx, st := asStaff()

	city, team, status, cursor, limit := uuid.New(), uuid.New(), oapi.TeamCaptaincyClaimStatus("approved"), "c1", 5
	resp, err := h.ListCaptaincyClaims(ctx, oapi.ListCaptaincyClaimsRequestObject{Params: oapi.ListCaptaincyClaimsParams{
		CityId: &city, TeamId: &team, Status: &status, Cursor: &cursor, Limit: &limit}})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.(oapi.ListCaptaincyClaims200JSONResponse); !reflect.DeepEqual(got, oapi.ListCaptaincyClaims200JSONResponse{
		Body:    oapi.AdminCaptaincyClaimPage{Items: []oapi.AdminCaptaincyClaim{want}, NextCursor: &next},
		Headers: oapi.ListCaptaincyClaims200ResponseHeaders{CacheControl: "private, no-store"}}) {
		t.Fatalf("страница: %+v", got)
	}
	approved, err := h.ApproveCaptaincyClaim(ctx, oapi.ApproveCaptaincyClaimRequestObject{ClaimId: claim.ID})
	if got := approved.(oapi.ApproveCaptaincyClaim200JSONResponse); err != nil || !reflect.DeepEqual(got.Body, want) ||
		got.Headers.CacheControl != "private, no-store" {
		t.Fatalf("одобрение: %+v %v", got, err)
	}
	rejected, err := h.RejectCaptaincyClaim(ctx, oapi.RejectCaptaincyClaimRequestObject{ClaimId: claim.ID,
		Body: &oapi.AdminCaptaincyClaimReject{ReasonCode: "captain_active"}})
	if got := rejected.(oapi.RejectCaptaincyClaim200JSONResponse); err != nil || !reflect.DeepEqual(got.Body, want) ||
		got.Headers.CacheControl != "private, no-store" {
		t.Fatalf("отказ: %+v %v", got, err)
	}
	fake.claims = teams.AdminClaimPage{}
	resp, err = h.ListCaptaincyClaims(ctx, oapi.ListCaptaincyClaimsRequestObject{})
	if got := resp.(oapi.ListCaptaincyClaims200JSONResponse); err != nil || got.Body.Items == nil || got.Body.NextCursor != nil {
		t.Fatalf("пустая страница: %+v %v", got, err)
	}
	if wantCalls := []call{
		{op: "claims", staff: st, claims: teams.AdminClaimFilter{CityID: &city, TeamID: &team, Status: "approved", Cursor: "c1", Limit: 5}},
		{op: "approve", staff: st, team: claim.ID},
		{op: "reject", staff: st, team: claim.ID, reason: "captain_active"},
		{op: "claims", staff: st},
	}; !reflect.DeepEqual(fake.calls, wantCalls) {
		t.Fatalf("вызовы:\n%+v\nждали:\n%+v", fake.calls, wantCalls)
	}

	fake.claims.Items, fake.err = []teams.AdminClaim{claim}, teams.ErrRequestClosed
	_, e1 := h.ListCaptaincyClaims(ctx, oapi.ListCaptaincyClaimsRequestObject{})
	_, e2 := h.ApproveCaptaincyClaim(ctx, oapi.ApproveCaptaincyClaimRequestObject{ClaimId: claim.ID})
	_, e3 := h.RejectCaptaincyClaim(ctx, oapi.RejectCaptaincyClaimRequestObject{ClaimId: claim.ID,
		Body: &oapi.AdminCaptaincyClaimReject{ReasonCode: "other"}})
	for i, err := range []error{e1, e2, e3} {
		if !errors.Is(err, teams.ErrRequestClosed) {
			t.Errorf("операция %d: %v", i+1, err)
		}
	}
}
