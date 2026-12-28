package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/teams"
	teamshttp "wf/backend/internal/teams/httpapi"
)

// partTwo — вход и ответы методов капитанства и смены города у fakeService.
type partTwo struct {
	transfer  teams.Transfer
	claim     teams.Claim
	captaincy teams.Captaincy
	cityView  teams.CityChangePreview
	accepted  *teams.VisibilityInput
	claimed   teams.ClaimInput
	actor     uuid.UUID
	target    uuid.UUID
	toUser    uuid.UUID
	choices   []teams.CityChoice
	calls     []string
}

func (f *fakeService) took(op string, actor, target uuid.UUID) {
	f.calls, f.actor, f.target = append(f.calls, op), actor, target
}

func (f *fakeService) StartTransfer(_ context.Context, actor, team, to uuid.UUID) (teams.Transfer, error) {
	f.took("start", actor, team)
	f.toUser = to
	return f.transfer, f.err
}

func (f *fakeService) CancelTransfer(_ context.Context, actor, id uuid.UUID) (teams.Transfer, error) {
	f.took("cancel", actor, id)
	return f.transfer, f.err
}

func (f *fakeService) AcceptTransfer(_ context.Context, user, id uuid.UUID, vis *teams.VisibilityInput, locale string) (teams.Transfer, error) {
	f.took("accept", user, id)
	f.accepted, f.locale = vis, locale
	return f.transfer, f.err
}

func (f *fakeService) DeclineTransfer(_ context.Context, user, id uuid.UUID) (teams.Transfer, error) {
	f.took("decline", user, id)
	return f.transfer, f.err
}

func (f *fakeService) Captaincy(_ context.Context, viewer, team uuid.UUID) (teams.Captaincy, error) {
	f.took("captaincy", viewer, team)
	return f.captaincy, f.err
}

func (f *fakeService) Claim(_ context.Context, user, team uuid.UUID, in teams.ClaimInput, locale string) (teams.Claim, error) {
	f.took("claim", user, team)
	f.claimed, f.locale = in, locale
	return f.claim, f.err
}

func (f *fakeService) WithdrawClaim(_ context.Context, user, id uuid.UUID) (teams.Claim, error) {
	f.took("withdraw", user, id)
	return f.claim, f.err
}

func (f *fakeService) Resume(_ context.Context, actor, team uuid.UUID, locale string) (teams.Team, error) {
	f.took("resume", actor, team)
	f.locale = locale
	return f.team, f.err
}

// Каждая ручка передачи и запроса зовёт свой метод сервиса от имени вошедшего с id из пути; начало передачи и запрос —
// 201, прочее — 200; ошибка сервиса — как есть, без ответа.
func TestCaptaincyOperations(t *testing.T) {
	t.Parallel()
	expires := at.AddDate(0, 0, 7)
	code := "not_member"
	tr := teams.Transfer{ID: reqID, TeamID: teamID, FromUserID: userID, ToUserID: otherID, Status: "failed",
		FailureCode: &code, ExpiresAt: &expires, CreatedAt: at, DecidedAt: &at}
	cl := teams.Claim{ID: reqID, TeamID: teamID, Basis: "team_paused", ReasonCode: "other", Status: "withdrawn",
		CreatedAt: at, DecidedAt: &at}
	wantTr := oapi.CaptaincyTransfer{Id: reqID, TeamId: teamID, FromUserId: userID, ToUserId: otherID, Status: "failed",
		FailureCode: &code, ExpiresAt: &expires, CreatedAt: at, DecidedAt: &at}
	wantCl := oapi.TeamCaptaincyClaim{Id: reqID, TeamId: teamID, Basis: "team_paused", ReasonCode: "other",
		Status: "withdrawn", CreatedAt: at, DecidedAt: &at}
	ctx := signedIn()
	for _, c := range []struct {
		op     string
		target uuid.UUID
		do     func(h teamshttp.Handler) (any, error)
		want   any
	}{
		{"start", teamID, func(h teamshttp.Handler) (any, error) {
			return h.StartCaptaincyTransfer(ctx, oapi.StartCaptaincyTransferRequestObject{TeamId: teamID,
				Body: &oapi.StartCaptaincyTransferJSONRequestBody{ToUserId: otherID}})
		}, oapi.StartCaptaincyTransfer201JSONResponse{Body: wantTr, Headers: oapi.StartCaptaincyTransfer201ResponseHeaders{CacheControl: "private, no-store"}}},
		{"cancel", reqID, func(h teamshttp.Handler) (any, error) {
			return h.CancelCaptaincyTransfer(ctx, oapi.CancelCaptaincyTransferRequestObject{TransferId: reqID})
		}, oapi.CancelCaptaincyTransfer200JSONResponse{Body: wantTr, Headers: oapi.CancelCaptaincyTransfer200ResponseHeaders{CacheControl: "private, no-store"}}},
		{"accept", reqID, func(h teamshttp.Handler) (any, error) {
			return h.AcceptCaptaincyTransfer(ctx, oapi.AcceptCaptaincyTransferRequestObject{TransferId: reqID,
				Body: &oapi.AcceptCaptaincyTransferJSONRequestBody{}})
		}, oapi.AcceptCaptaincyTransfer200JSONResponse{Body: wantTr, Headers: oapi.AcceptCaptaincyTransfer200ResponseHeaders{CacheControl: "private, no-store"}}},
		{"decline", reqID, func(h teamshttp.Handler) (any, error) {
			return h.DeclineCaptaincyTransfer(ctx, oapi.DeclineCaptaincyTransferRequestObject{TransferId: reqID})
		}, oapi.DeclineCaptaincyTransfer200JSONResponse{Body: wantTr, Headers: oapi.DeclineCaptaincyTransfer200ResponseHeaders{CacheControl: "private, no-store"}}},
		{"captaincy", teamID, func(h teamshttp.Handler) (any, error) {
			return h.GetTeamCaptaincy(ctx, oapi.GetTeamCaptaincyRequestObject{TeamId: teamID})
		}, oapi.GetTeamCaptaincy200JSONResponse{Body: oapi.TeamCaptaincy{Transfer: &wantTr, Claim: &wantCl}, Headers: oapi.GetTeamCaptaincy200ResponseHeaders{CacheControl: "private, no-store"}}},
		{"claim", teamID, func(h teamshttp.Handler) (any, error) {
			return h.ClaimTeamCaptaincy(ctx, oapi.ClaimTeamCaptaincyRequestObject{TeamId: teamID,
				Body: &oapi.ClaimTeamCaptaincyJSONRequestBody{ReasonCode: "other"}})
		}, oapi.ClaimTeamCaptaincy201JSONResponse{Body: wantCl, Headers: oapi.ClaimTeamCaptaincy201ResponseHeaders{CacheControl: "private, no-store"}}},
		{"withdraw", reqID, func(h teamshttp.Handler) (any, error) {
			return h.WithdrawTeamCaptaincyClaim(ctx, oapi.WithdrawTeamCaptaincyClaimRequestObject{ClaimId: reqID})
		}, oapi.WithdrawTeamCaptaincyClaim200JSONResponse{Body: wantCl, Headers: oapi.WithdrawTeamCaptaincyClaim200ResponseHeaders{CacheControl: "private, no-store"}}},
	} {
		f := &fakeService{partTwo: partTwo{transfer: tr, claim: cl, captaincy: teams.Captaincy{Transfer: &tr, Claim: &cl}}}
		got, err := c.do(teamshttp.New(f, fakeMe{}))
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v %v\nждали %+v", c.op, got, err, c.want)
		}
		if !reflect.DeepEqual(f.calls, []string{c.op}) || f.actor != userID || f.target != c.target {
			t.Errorf("%s: вызовы %v, от %v, цель %v", c.op, f.calls, f.actor, f.target)
		}
		if c.op == "start" && f.toUser != otherID {
			t.Errorf("start: принимающий %v", f.toUser)
		}
		f = &fakeService{err: teams.ErrNotFound}
		if _, err := c.do(teamshttp.New(f, fakeMe{})); !errors.Is(err, teams.ErrNotFound) {
			t.Errorf("%s: ошибка сервиса %v", c.op, err)
		}
	}
}

// Выбор о показе ника: не прислан — nil (решает сервис), прислан — как есть, в том числе visible: false; язык — страны
// города (Accept-Language у операций нет). Открытых передачи и запроса нет — оба поля null.
func TestCaptaincyInputs(t *testing.T) {
	t.Parallel()
	f := &fakeService{locale: "en", team: teams.Team{Summary: summary()}}
	h := teamshttp.New(f, fakeMe{})
	for _, v := range []*oapi.TeamCaptainVisibility{nil, {Visible: false, TextVersion: "2026-12-09"}} {
		if _, err := h.AcceptCaptaincyTransfer(signedIn(), oapi.AcceptCaptaincyTransferRequestObject{TransferId: reqID,
			Body: &oapi.AcceptCaptaincyTransferJSONRequestBody{CaptainVisibility: v}}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.ClaimTeamCaptaincy(signedIn(), oapi.ClaimTeamCaptaincyRequestObject{TeamId: teamID,
			Body: &oapi.ClaimTeamCaptaincyJSONRequestBody{ReasonCode: "team_stalled", CaptainVisibility: v}}); err != nil {
			t.Fatal(err)
		}
		var want *teams.VisibilityInput
		if v != nil {
			want = &teams.VisibilityInput{TextVersion: "2026-12-09"}
		}
		if !reflect.DeepEqual(f.accepted, want) || !reflect.DeepEqual(f.claimed, teams.ClaimInput{ReasonCode: "team_stalled",
			Visibility: want}) || f.locale != "" {
			t.Fatalf("вход %+v / %+v, язык %q, ждали %+v", f.accepted, f.claimed, f.locale, want)
		}
	}
	resp, err := h.GetTeamCaptaincy(signedIn(), oapi.GetTeamCaptaincyRequestObject{TeamId: teamID})
	if b := resp.(oapi.GetTeamCaptaincy200JSONResponse).Body; err != nil || b.Transfer != nil || b.Claim != nil {
		t.Fatalf("нет открытых: %+v %v", b, err)
	}
	card, err := h.ResumeTeam(signedIn(), oapi.ResumeTeamRequestObject{TeamId: teamID})
	if r := card.(oapi.ResumeTeam200JSONResponse); err != nil || r.Body.Id != teamID || r.Headers.CacheControl != "private, no-store" ||
		f.target != teamID || f.actor != userID {
		t.Fatalf("resume: %+v %v", r, err)
	}
}

// Ручки без сервиса или без MeSource — отказ сборки, а не паника в changeMyCity после смены города.
func TestNewRequiresDeps(t *testing.T) {
	t.Parallel()
	for name, build := range map[string]func(){
		"без сервиса":  func() { teamshttp.New(nil, fakeMe{}) },
		"без MeSource": func() { teamshttp.New(&fakeService{}, nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: сборка прошла", name)
				}
			}()
			build()
		}()
	}
}

// Без principal ручки части 2 — 401 до сервиса.
func TestCaptaincyNoPrincipal(t *testing.T) {
	t.Parallel()
	f, meCalls := &fakeService{}, 0
	h, ctx := teamshttp.New(f, fakeMe{called: &meCalls}), context.Background()
	_, e1 := h.StartCaptaincyTransfer(ctx, oapi.StartCaptaincyTransferRequestObject{})
	_, e2 := h.CancelCaptaincyTransfer(ctx, oapi.CancelCaptaincyTransferRequestObject{})
	_, e3 := h.AcceptCaptaincyTransfer(ctx, oapi.AcceptCaptaincyTransferRequestObject{})
	_, e4 := h.DeclineCaptaincyTransfer(ctx, oapi.DeclineCaptaincyTransferRequestObject{})
	_, e5 := h.GetTeamCaptaincy(ctx, oapi.GetTeamCaptaincyRequestObject{})
	_, e6 := h.ClaimTeamCaptaincy(ctx, oapi.ClaimTeamCaptaincyRequestObject{})
	_, e7 := h.WithdrawTeamCaptaincyClaim(ctx, oapi.WithdrawTeamCaptaincyClaimRequestObject{})
	_, e8 := h.ResumeTeam(ctx, oapi.ResumeTeamRequestObject{})
	_, e9 := h.PreviewCityChange(ctx, oapi.PreviewCityChangeRequestObject{})
	_, e10 := h.ChangeMyCity(ctx, oapi.ChangeMyCityRequestObject{})
	for i, err := range []error{e1, e2, e3, e4, e5, e6, e7, e8, e9, e10} {
		if pe, ok := errors.AsType[httpx.ProblemError](err); !ok || pe.Problem().Status != http.StatusUnauthorized {
			t.Errorf("операция %d: %v", i+1, err)
		}
	}
	if len(f.calls) != 0 || meCalls != 0 {
		t.Fatalf("сервис вызван без principal: %v, me %d", f.calls, meCalls)
	}
}
