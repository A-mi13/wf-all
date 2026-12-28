package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/testkit/apitest"
	"wf/backend/internal/teams"
	teamshttp "wf/backend/internal/teams/httpapi"
)

// Ветки ручек teams без конвейера (сквозные — cmd/api/teams_test.go): вход сервиса из тела и параметров, 201/200 по
// Created, заголовки, перевод ответа в схему (скрытые поля, null), ошибки сервиса как есть, нулевой Handler — 501.

var (
	at      = time.Date(2026, 12, 10, 18, 30, 0, 0, time.UTC)
	userID  = uuid.MustParse("0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c90")
	teamID  = uuid.MustParse("0193c3e5-7b2f-7d41-9c3e-5f6a7b8c9d10")
	otherID = uuid.MustParse("0193a1c1-5d2e-7a10-8b3c-4f5e6a7b8c91")
	reqID   = uuid.MustParse("0193c3e7-9d40-7f63-be50-7b8c9d0e1f32")
)

// fakeService — teams.Service: запоминает вход, отдаёт заданный ответ или err. Невызываемые тестом методы — из
// встроенного nil-интерфейса (паника — тест вызвал не то).
type fakeService struct {
	teams.Service
	err      error
	outcome  teams.JoinOutcome
	team     teams.Team
	consent  teams.ConsentText
	members  teams.Members
	link     teams.InviteLink
	preview  teams.InvitePreview
	reqPage  teams.RequestPage
	update   teams.UpdateResult
	member   teams.MemberView
	created  teams.CreateInput
	updated  teams.UpdateInput
	vis      teams.VisibilityInput
	memberIn teams.MemberUpdate
	filter   teams.ListFilter
	locale   string
	code     string
	message  *string
	nickname string
	status   string
	cursor   string
	limit    int
	reason   string
	partTwo  // captaincy_test.go
}

func (f *fakeService) Create(_ context.Context, _ uuid.UUID, in teams.CreateInput, locale string) (teams.Team, error) {
	f.created, f.locale = in, locale
	return f.team, f.err
}

func (f *fakeService) Get(_ context.Context, _, _ uuid.UUID, locale string) (teams.Team, error) {
	f.locale = locale
	return f.team, f.err
}

func (f *fakeService) Update(_ context.Context, _, _ uuid.UUID, in teams.UpdateInput, locale string) (teams.UpdateResult, error) {
	f.updated, f.locale = in, locale
	return f.update, f.err
}

func (f *fakeService) SetCaptainVisibility(_ context.Context, _, _ uuid.UUID, in teams.VisibilityInput, locale string) (teams.Team, error) {
	f.vis, f.locale = in, locale
	return f.team, f.err
}

func (f *fakeService) CaptainConsent() teams.ConsentText { return f.consent }

func (f *fakeService) Members(context.Context, uuid.UUID, uuid.UUID) (teams.Members, error) {
	return f.members, f.err
}

func (f *fakeService) UpdateMember(_ context.Context, _, _, _ uuid.UUID, in teams.MemberUpdate) (teams.MemberView, error) {
	f.memberIn = in
	return f.member, f.err
}

func (f *fakeService) RemoveMember(_ context.Context, _, _, _ uuid.UUID, reason string) error {
	f.reason = reason
	return f.err
}

func (f *fakeService) ListCity(_ context.Context, _, _ uuid.UUID, fl teams.ListFilter, locale string) (teams.SummaryPage, error) {
	f.filter, f.locale = fl, locale
	return teams.SummaryPage{}, f.err
}

func (f *fakeService) IssueLink(context.Context, uuid.UUID, uuid.UUID, string) (teams.InviteLink, error) {
	return f.link, f.err
}

func (f *fakeService) Link(context.Context, uuid.UUID, uuid.UUID) (teams.InviteLink, error) {
	return f.link, f.err
}

func (f *fakeService) PreviewInvite(_ context.Context, code, locale string) (teams.InvitePreview, error) {
	f.code, f.locale = code, locale
	return f.preview, f.err
}

func (f *fakeService) JoinByInvite(_ context.Context, _ uuid.UUID, code string, message *string) (teams.JoinOutcome, error) {
	f.code, f.message = code, message
	return f.outcome, f.err
}

func (f *fakeService) Invite(_ context.Context, _, _ uuid.UUID, nickname string) (teams.JoinOutcome, error) {
	f.nickname = nickname
	return f.outcome, f.err
}

func (f *fakeService) RequestToJoin(_ context.Context, _, _ uuid.UUID, message *string) (teams.JoinOutcome, error) {
	f.message = message
	return f.outcome, f.err
}

func (f *fakeService) MyRequests(_ context.Context, _ uuid.UUID, status, cursor string, limit int) (teams.RequestPage, error) {
	f.status, f.cursor, f.limit = status, cursor, limit
	return f.reqPage, f.err
}

func (f *fakeService) DeclineRequest(_ context.Context, _, _ uuid.UUID, reason string) (teams.JoinRequest, error) {
	f.reason = reason
	return teams.JoinRequest{}, f.err
}

// fakeMe — MeSource: город cityID и err.
type fakeMe struct {
	cityID uuid.UUID
	err    error
	called *int
}

func (f fakeMe) GetMe(context.Context, oapi.GetMeRequestObject) (oapi.GetMeResponseObject, error) {
	if f.called != nil {
		*f.called++
	}
	if f.err != nil {
		return nil, f.err
	}
	return oapi.GetMe200JSONResponse{Body: oapi.Me{Id: userID, CityId: f.cityID}}, nil
}

// signedIn — ctx вошедшего игрока.
func signedIn() context.Context {
	return auth.With(context.Background(), &auth.Principal{UserID: userID, SessionID: uuid.New(), Status: "active"})
}

func summary() teams.Summary {
	return teams.Summary{ID: teamID, Slug: "stavropol-byki", Name: "Быки", DisplayName: "Быки Ставрополь",
		City: teams.TeamCity{ID: uuid.New(), Slug: "stavropol", Name: "Ставрополь"}, PrimaryFormat: "6x6",
		RosterLimit: 14, Status: "active", CreatedAt: at, Version: 3}
}

// Нулевой Handler — 501 на каждую операцию (обе части): тесты конвейера и сервер без сервиса не паникуют.
func TestZeroHandler501(t *testing.T) {
	t.Parallel()
	checked, bad := apitest.NotImplemented(teamshttp.Handler{})
	if checked != 43 || len(bad) != 0 {
		t.Fatalf("проверено %d операций (ждали 43), не 501: %v", checked, bad)
	}
}

// Р55: обращение создано — 201, иначе (уже открытое, членство) — 200; outcome и ровно одно поле исхода.
func TestJoinOutcomeStatus(t *testing.T) {
	t.Parallel()
	inv := teams.Invitation{ID: reqID, Team: summary(), Status: "pending", CreatedAt: at, ExpiresAt: at.AddDate(0, 0, 14)}
	jr := teams.JoinRequest{ID: reqID, Team: summary(), Source: "link", Status: "pending", CreatedAt: at,
		ExpiresAt: at.AddDate(0, 0, 30)}
	mem := teams.Membership{TeamID: teamID, UserID: userID, Role: "member", Status: "active", JoinedAt: at}
	type call func(h teamshttp.Handler) (any, error)
	invite := func(h teamshttp.Handler) (any, error) {
		return h.InviteToTeam(signedIn(), oapi.InviteToTeamRequestObject{TeamId: teamID,
			Body: &oapi.InviteToTeamJSONRequestBody{Nickname: "kosta_10"}})
	}
	join := func(h teamshttp.Handler) (any, error) {
		return h.JoinTeamByInvite(signedIn(), oapi.JoinTeamByInviteRequestObject{
			Body: &oapi.JoinTeamByInviteJSONRequestBody{Code: "Qm9vdHN0cmFwLWNvZGUtMQ"}})
	}
	request := func(h teamshttp.Handler) (any, error) {
		return h.RequestToJoinTeam(signedIn(), oapi.RequestToJoinTeamRequestObject{TeamId: teamID,
			Body: &oapi.RequestToJoinTeamJSONRequestBody{}})
	}
	for _, c := range []struct {
		name string
		do   call
		out  teams.JoinOutcome
		want any
	}{
		{"invite создано", invite, teams.JoinOutcome{Outcome: "invitation", Created: true, Invitation: &inv},
			oapi.InviteToTeam201JSONResponse{}},
		{"invite повтор", invite, teams.JoinOutcome{Outcome: "invitation", Invitation: &inv},
			oapi.InviteToTeam200JSONResponse{}},
		{"invite встречная заявка", invite, teams.JoinOutcome{Outcome: "member", Membership: &mem},
			oapi.InviteToTeam200JSONResponse{}},
		{"join заявка", join, teams.JoinOutcome{Outcome: "request", Created: true, Request: &jr},
			oapi.JoinTeamByInvite201JSONResponse{}},
		{"join direct", join, teams.JoinOutcome{Outcome: "member", Membership: &mem},
			oapi.JoinTeamByInvite200JSONResponse{}},
		{"request создано", request, teams.JoinOutcome{Outcome: "request", Created: true, Request: &jr},
			oapi.RequestToJoinTeam201JSONResponse{}},
		{"request уже открыта", request, teams.JoinOutcome{Outcome: "request", Request: &jr},
			oapi.RequestToJoinTeam200JSONResponse{}},
	} {
		resp, err := c.do(teamshttp.New(&fakeService{outcome: c.out}, fakeMe{}))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if reflect.TypeOf(resp) != reflect.TypeOf(c.want) {
			t.Fatalf("%s: ответ %T, ждали %T", c.name, resp, c.want)
		}
		body := reflect.ValueOf(resp).FieldByName("Body").Interface().(oapi.TeamJoinOutcome)
		cc := reflect.ValueOf(resp).FieldByName("Headers").FieldByName("CacheControl").String()
		set := 0
		for _, p := range []bool{body.Invitation != nil, body.Request != nil, body.Membership != nil} {
			if p {
				set++
			}
		}
		if string(body.Outcome) != c.out.Outcome || set != 1 || cc != "private, no-store" {
			t.Fatalf("%s: outcome %q, полей исхода %d, Cache-Control %q", c.name, body.Outcome, set, cc)
		}
	}
}

// createTeam — 201, Location карточки, private no-store; тело во вход сервиса: captain_visibility нет — nil, цвета —
// пара, язык согласия — по Accept-Language.
func TestCreateTeam(t *testing.T) {
	t.Parallel()
	f := &fakeService{team: teams.Team{Summary: summary()}}
	al := "en-US,en;q=0.9,ru;q=0.5"
	desc := "Играем по средам"
	resp, err := teamshttp.New(f, fakeMe{}).CreateTeam(signedIn(), oapi.CreateTeamRequestObject{
		Params: oapi.CreateTeamParams{AcceptLanguage: &al},
		Body: &oapi.CreateTeamJSONRequestBody{Name: "Быки", PrimaryFormat: "6x6", RosterLimit: 14, Description: &desc,
			Colors: &oapi.TeamColors{Primary: "red", Secondary: "white"}}})
	if err != nil {
		t.Fatal(err)
	}
	r, ok := resp.(oapi.CreateTeam201JSONResponse)
	if !ok || r.Headers.Location != "/v1/teams/"+teamID.String() || r.Headers.CacheControl != "private, no-store" ||
		r.Body.Id != teamID {
		t.Fatalf("ответ %#v", resp)
	}
	in := f.created
	if in.Name != "Быки" || in.Settings.Format != "6x6" || in.Settings.RosterLimit != 14 || in.Visibility != nil ||
		in.Settings.Description != &desc || in.Settings.Colors == nil || *in.Settings.Colors != [2]teams.Color{"red", "white"} ||
		f.locale != "en" {
		t.Fatalf("вход %+v, язык %q", in, f.locale)
	}
	tv := "2026-12-09"
	if _, err := teamshttp.New(f, fakeMe{}).CreateTeam(signedIn(), oapi.CreateTeamRequestObject{Body: &oapi.CreateTeamJSONRequestBody{
		Name: "Быки", PrimaryFormat: "6x6", RosterLimit: 14,
		CaptainVisibility: &oapi.TeamCaptainVisibility{Visible: true, TextVersion: tv}}}); err != nil {
		t.Fatal(err)
	}
	if v := f.created.Visibility; v == nil || !v.Visible || v.TextVersion != tv || f.created.Settings.Colors != nil ||
		f.locale != "" {
		t.Fatalf("выбор о показе %+v, цвета %v, язык %q", v, f.created.Settings.Colors, f.locale)
	}
}

// R4: null в теле правки — nil во входе (очистить), не нулевое значение; text_version нет — "".
func TestUpdateInputsMapping(t *testing.T) {
	t.Parallel()
	f := &fakeService{update: teams.UpdateResult{Team: teams.Team{Summary: summary()}}}
	resp, err := teamshttp.New(f, fakeMe{}).UpdateTeam(signedIn(), oapi.UpdateTeamRequestObject{TeamId: teamID,
		Body: &oapi.UpdateTeamJSONRequestBody{Version: 3, PrimaryFormat: "7x7", RosterLimit: 16}})
	if err != nil {
		t.Fatal(err)
	}
	r := resp.(oapi.UpdateTeam200JSONResponse)
	s := f.updated.Settings
	if f.updated.Version != 3 || s.Format != "7x7" || s.RosterLimit != 16 || s.MinAge != nil || s.MaxAge != nil ||
		s.Description != nil || s.Colors != nil || f.locale != "" {
		t.Fatalf("вход %+v", f.updated)
	}
	if r.Body.NoLongerEligible == nil || r.Headers.CacheControl != "private, no-store" {
		t.Fatalf("no_longer_eligible — массив, не null: %#v", r)
	}
	if _, err := teamshttp.New(f, fakeMe{}).SetTeamCaptainVisibility(signedIn(), oapi.SetTeamCaptainVisibilityRequestObject{
		TeamId: teamID, Body: &oapi.SetTeamCaptainVisibilityJSONRequestBody{Visible: false}}); err != nil {
		t.Fatal(err)
	}
	if f.vis.Visible || f.vis.TextVersion != "" {
		t.Fatalf("выбор %+v", f.vis)
	}
	pos := oapi.PlayerPosition("GK")
	if _, err := teamshttp.New(f, fakeMe{}).UpdateTeamMember(signedIn(), oapi.UpdateTeamMemberRequestObject{TeamId: teamID,
		UserId: otherID, Body: &oapi.UpdateTeamMemberJSONRequestBody{Position: &pos}}); err != nil {
		t.Fatal(err)
	}
	if f.memberIn.Position == nil || *f.memberIn.Position != "GK" || f.memberIn.ShirtNumber != nil {
		t.Fatalf("правка члена %+v", f.memberIn)
	}
}

// R21: строка состава без Details — без позиции, номера и даты; скрытая — без id и ника; organizer — только у
// капитана. Пустой состав — массив.
func TestMembersView(t *testing.T) {
	t.Parallel()
	nick, pos, num, yes := "kosta_10", "MID", 10, true
	f := &fakeService{members: teams.Members{
		Captain: teams.MemberView{Hidden: true, Role: "captain", Organizer: &yes},
		Members: []teams.MemberView{{UserID: &otherID, Nickname: &nick, Role: "member", Position: &pos,
			ShirtNumber: &num, JoinedAt: &at}},
		HiddenCount: 2,
	}}
	resp, err := teamshttp.New(f, fakeMe{}).GetTeamMembers(signedIn(), oapi.GetTeamMembersRequestObject{TeamId: teamID})
	if err != nil {
		t.Fatal(err)
	}
	b := resp.(oapi.GetTeamMembers200JSONResponse).Body
	c, m := b.Captain, b.Members[0]
	if !c.Hidden || c.UserId != nil || c.Nickname != nil || c.Organizer == nil || !*c.Organizer || c.Role != "captain" {
		t.Fatalf("капитан %+v", c)
	}
	if m.UserId == nil || *m.Nickname != nick || m.Position != nil || m.ShirtNumber != nil || m.JoinedAt != nil ||
		m.Organizer != nil || b.HiddenCount != 2 {
		t.Fatalf("член без Details %+v", m)
	}
	f.members.Members[0].Details = true
	resp, _ = teamshttp.New(f, fakeMe{}).GetTeamMembers(signedIn(), oapi.GetTeamMembersRequestObject{TeamId: teamID})
	m = resp.(oapi.GetTeamMembers200JSONResponse).Body.Members[0]
	if m.Position == nil || *m.Position != "MID" || m.ShirtNumber == nil || m.JoinedAt == nil {
		t.Fatalf("член с Details %+v", m)
	}
	f.members = teams.Members{Captain: teams.MemberView{Role: "captain"}}
	resp, _ = teamshttp.New(f, fakeMe{}).GetTeamMembers(signedIn(), oapi.GetTeamMembersRequestObject{TeamId: teamID})
	if resp.(oapi.GetTeamMembers200JSONResponse).Body.Members == nil {
		t.Fatal("пустой состав — null, ждали []")
	}
}

// Р56, П8: ответы с кодом ссылки — no-store; превью берёт код из заголовка; согласие — версия и ссылка, пустая — null.
func TestLinkAndConsentHeaders(t *testing.T) {
	t.Parallel()
	url := "https://wf.example/t/stavropol-byki#invite=Qm9vdHN0cmFwLWNvZGUtMQ"
	f := &fakeService{link: teams.InviteLink{Code: "Qm9vdHN0cmFwLWNvZGUtMQ", URL: &url, Mode: "direct", CreatedAt: at,
		ExpiresAt: at.AddDate(0, 0, 30)},
		preview: teams.InvitePreview{Team: teams.TeamPreview{Name: "Быки", DisplayName: "Быки Ставрополь",
			CityName: "Ставрополь", PrimaryFormat: "6x6", ActiveCount: 9}, Mode: "request", Valid: true}}
	h := teamshttp.New(f, fakeMe{})
	issued, err := h.IssueTeamInviteLink(signedIn(), oapi.IssueTeamInviteLinkRequestObject{TeamId: teamID,
		Body: &oapi.IssueTeamInviteLinkJSONRequestBody{Mode: "direct"}})
	if err != nil {
		t.Fatal(err)
	}
	if r := issued.(oapi.IssueTeamInviteLink201JSONResponse); r.Headers.CacheControl != "no-store" ||
		r.Body.Code != f.link.Code || r.Body.Url == nil || *r.Body.Url != url || r.Body.Mode != "direct" {
		t.Fatalf("выпуск %#v", r)
	}
	got, err := h.GetTeamInviteLink(signedIn(), oapi.GetTeamInviteLinkRequestObject{TeamId: teamID})
	if err != nil {
		t.Fatal(err)
	}
	if r := got.(oapi.GetTeamInviteLink200JSONResponse); r.Headers.CacheControl != "no-store" || r.Body.Code != f.link.Code {
		t.Fatalf("чтение %#v", r)
	}
	pv, err := h.PreviewTeamInvite(context.Background(), oapi.PreviewTeamInviteRequestObject{
		Params: oapi.PreviewTeamInviteParams{XWFInviteCode: "Qm9vdHN0cmFwLWNvZGUtMQ"}})
	if err != nil {
		t.Fatal(err)
	}
	p := pv.(oapi.PreviewTeamInvite200JSONResponse)
	if f.code != "Qm9vdHN0cmFwLWNvZGUtMQ" || !p.Body.Valid || p.Body.Team.CityName != "Ставрополь" ||
		p.Body.Team.ActiveCount != 9 || p.Headers.CacheControl != "private, no-store" {
		t.Fatalf("превью %#v, код %q", p, f.code)
	}
	for _, c := range []struct {
		consent teams.ConsentText
		version string
		url     *string
	}{
		{teams.ConsentText{Version: "2026-12-09", URL: "https://wf.example/legal/captain"}, "2026-12-09", new("https://wf.example/legal/captain")},
		{teams.ConsentText{}, "", nil},
	} {
		f.consent = c.consent
		resp, err := h.GetTeamCaptainConsent(signedIn(), oapi.GetTeamCaptainConsentRequestObject{})
		if err != nil {
			t.Fatal(err)
		}
		r := resp.(oapi.GetTeamCaptainConsent200JSONResponse)
		if r.Body.CurrentVersion != c.version || !reflect.DeepEqual(r.Body.Url, c.url) ||
			r.Headers.CacheControl != "private, no-store" {
			t.Fatalf("согласие %+v: %#v", c.consent, r)
		}
	}
}

// Ошибка сервиса уходит как есть (коды модуля и 422 по полю переводит сервис); ответа нет.
func TestServiceErrorsPassThrough(t *testing.T) {
	t.Parallel()
	for _, want := range []error{teams.ErrFeatureDisabled, teams.ErrNotFound, httpx.NewFieldError("body.name", "length"),
		errors.New("сбой базы")} {
		h := teamshttp.New(&fakeService{err: want}, fakeMe{})
		resp, err := h.JoinTeamByInvite(signedIn(), oapi.JoinTeamByInviteRequestObject{
			Body: &oapi.JoinTeamByInviteJSONRequestBody{Code: "Qm9vdHN0cmFwLWNvZGUtMQ"}})
		if !errors.Is(err, want) || resp != nil {
			t.Fatalf("join: %v / %#v, ждали %v", err, resp, want)
		}
		resp2, err := h.GetTeam(signedIn(), oapi.GetTeamRequestObject{TeamId: teamID})
		if !errors.Is(err, want) || resp2 != nil {
			t.Fatalf("get: %v, ждали %v", err, want)
		}
	}
	if pe, ok := errors.AsType[httpx.ProblemError](teams.ErrFeatureDisabled); !ok || pe.Problem().Status != http.StatusConflict {
		t.Fatal("teams.feature_disabled — не 409")
	}
}

// Без principal (валидатор отвечает 401 раньше) — 401, сервис не зовётся.
func TestNoPrincipal401(t *testing.T) {
	t.Parallel()
	_, err := teamshttp.New(&fakeService{}, fakeMe{}).GetTeam(context.Background(), oapi.GetTeamRequestObject{TeamId: teamID})
	if pe, ok := errors.AsType[httpx.ProblemError](err); !ok || pe.Problem().Status != http.StatusUnauthorized {
		t.Fatalf("err = %v", err)
	}
}

// Списки: параметры нет — "" и 0 (умолчания сервиса); есть — как есть; страница — массив и курсор; удаление и отказ —
// код причины.
func TestListAndReasonParams(t *testing.T) {
	t.Parallel()
	next := "eyJ2IjoxfQ"
	f := &fakeService{reqPage: teams.RequestPage{NextCursor: &next}}
	h := teamshttp.New(f, fakeMe{})
	resp, err := h.ListMyTeamJoinRequests(signedIn(), oapi.ListMyTeamJoinRequestsRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	r := resp.(oapi.ListMyTeamJoinRequests200JSONResponse)
	if f.status != "" || f.cursor != "" || f.limit != 0 || r.Body.Items == nil || r.Body.NextCursor != &next {
		t.Fatalf("без параметров: %q %q %d, %#v", f.status, f.cursor, f.limit, r.Body)
	}
	st, cur, lim := oapi.TeamRequestStatus("expired"), "abc", 5
	if _, err := h.ListMyTeamJoinRequests(signedIn(), oapi.ListMyTeamJoinRequestsRequestObject{
		Params: oapi.ListMyTeamJoinRequestsParams{Status: &st, Cursor: &cur, Limit: &lim}}); err != nil {
		t.Fatal(err)
	}
	if f.status != "expired" || f.cursor != "abc" || f.limit != 5 {
		t.Fatalf("с параметрами: %q %q %d", f.status, f.cursor, f.limit)
	}
	format, yes := oapi.MatchFormat("6x6"), true
	if _, err := h.ListCityTeams(signedIn(), oapi.ListCityTeamsRequestObject{CityId: uuid.New(),
		Params: oapi.ListCityTeamsParams{Format: &format, FitsMyAge: &yes, Limit: &lim}}); err != nil {
		t.Fatal(err)
	}
	if fl := f.filter; fl.Format == nil || *fl.Format != "6x6" || !fl.FitsMyAge || fl.Recruiting || fl.Limit != 5 ||
		fl.Cursor != "" {
		t.Fatalf("фильтр %+v", fl)
	}
	if _, err := h.RemoveTeamMember(signedIn(), oapi.RemoveTeamMemberRequestObject{TeamId: teamID, UserId: otherID,
		Body: &oapi.RemoveTeamMemberJSONRequestBody{ReasonCode: "conduct"}}); err != nil || f.reason != "conduct" {
		t.Fatalf("удаление: %v, причина %q", err, f.reason)
	}
	if _, err := h.DeclineTeamJoinRequest(signedIn(), oapi.DeclineTeamJoinRequestRequestObject{RequestId: reqID,
		Body: &oapi.DeclineTeamJoinRequestJSONRequestBody{ReasonCode: "not_a_fit"}}); err != nil || f.reason != "not_a_fit" {
		t.Fatalf("отказ: %v, причина %q", err, f.reason)
	}
}
