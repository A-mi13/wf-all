package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/teams"
	teamsadmin "wf/backend/internal/teams/admin"
)

// Ручки teams в админке на подставном сервисе (без базы): нулевой хендлер — 501, без сотрудника — 401 до сервиса;
// параметры доходят до сервиса как есть; ответ — AdminTeam контракта без возраста, ошибки сервиса — как есть.
// Сценарии и скоуп — internal/teams (admin_test.go), конвейер и права — internal/httpapi/admin (teams_test.go).

var now = time.Date(2026, 12, 14, 18, 30, 0, 0, time.UTC)

type call struct {
	op           string
	staff        *auth.Staff
	team         uuid.UUID
	filter       teams.AdminListFilter
	claims       teams.AdminClaimFilter
	name, reason string
	version      int64
}

// fakeAdmin — подставной teams.AdminService: запоминает вызов, отвечает card или err.
type fakeAdmin struct {
	calls  []call
	card   teams.AdminTeam
	claims teams.AdminClaimPage
	err    error
}

func (f *fakeAdmin) List(_ context.Context, st *auth.Staff, fl teams.AdminListFilter) (teams.AdminTeamPage, error) {
	f.calls = append(f.calls, call{op: "list", staff: st, filter: fl})
	next := "c2"
	return teams.AdminTeamPage{Items: []teams.AdminTeamSummary{{ID: f.card.ID, Name: f.card.Name,
		DisplayName: f.card.DisplayName, CityID: f.card.City.ID, CityName: f.card.City.Name, Status: "active",
		Captain: teams.AdminCaptain{Nickname: "kosta_10"}, PrimaryFormat: "7x7", ActiveCount: 3}},
		NextCursor: &next}, f.err
}

func (f *fakeAdmin) Team(_ context.Context, st *auth.Staff, id uuid.UUID) (teams.AdminTeam, error) {
	f.calls = append(f.calls, call{op: "team", staff: st, team: id})
	return f.card, f.err
}

func (f *fakeAdmin) ClearDescription(_ context.Context, st *auth.Staff, id uuid.UUID, reason string, v int64) (teams.AdminTeam, error) {
	f.calls = append(f.calls, call{op: "clear", staff: st, team: id, reason: reason, version: v})
	return f.card, f.err
}

func (f *fakeAdmin) ForceRename(_ context.Context, st *auth.Staff, id uuid.UUID, name, reason string, v int64) (teams.AdminTeam, error) {
	f.calls = append(f.calls, call{op: "rename", staff: st, team: id, name: name, reason: reason, version: v})
	return f.card, f.err
}

func (f *fakeAdmin) Archive(_ context.Context, st *auth.Staff, id uuid.UUID, reason string, v int64) (teams.AdminTeam, error) {
	f.calls = append(f.calls, call{op: "archive", staff: st, team: id, reason: reason, version: v})
	return f.card, f.err
}

func (f *fakeAdmin) ListClaims(_ context.Context, st *auth.Staff, fl teams.AdminClaimFilter) (teams.AdminClaimPage, error) {
	f.calls = append(f.calls, call{op: "claims", staff: st, claims: fl})
	return f.claims, f.err
}

func (f *fakeAdmin) ApproveClaim(_ context.Context, st *auth.Staff, id uuid.UUID) (teams.AdminClaim, error) {
	f.calls = append(f.calls, call{op: "approve", staff: st, team: id})
	return f.claims.Items[0], f.err
}

func (f *fakeAdmin) RejectClaim(_ context.Context, st *auth.Staff, id uuid.UUID, reason string) (teams.AdminClaim, error) {
	f.calls = append(f.calls, call{op: "reject", staff: st, team: id, reason: reason})
	return f.claims.Items[0], f.err
}

func card() teams.AdminTeam {
	pos, shirt := "GK", 1
	return teams.AdminTeam{ID: uuid.New(), Slug: "xa-city-byki", Name: "Быки", DisplayName: "Быки Город XA",
		City: teams.TeamCity{ID: uuid.New(), Slug: "xa-city", Name: "Город XA"}, PrimaryFormat: "7x7", RosterLimit: 10,
		Colors: &[2]teams.Color{"red", "white"}, Status: "active", ActiveCount: 1,
		Captain: teams.AdminCaptain{UserID: uuid.New(), Nickname: "kosta_10"},
		Members: []teams.AdminMember{{UserID: uuid.New(), Nickname: "dima_gk", Role: "vice", Position: &pos,
			ShirtNumber: &shirt, JoinedAt: now, Hidden: true}},
		SlugHistory: []teams.AdminSlug{{Slug: "xa-city-byki", CreatedAt: now}}, OpenRequests: 2, OpenInvitations: 1,
		LinkActive: true, CanModerate: true, CreatedAt: now, Version: 3}
}

func asStaff() (context.Context, *auth.Staff) {
	st := &auth.Staff{StaffID: uuid.New(), Stage: auth.StageActive, Role: "owner"}
	return auth.WithStaff(context.Background(), st), st
}

// visit — JSON ответа strict-сервера.
func visit(t *testing.T, resp interface {
	VisitGetTeamResponse(http.ResponseWriter) error
}) map[string]any {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := resp.VisitGetTeamResponse(rec); err != nil {
		t.Fatal(err)
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("Cache-Control %q", rec.Header().Get("Cache-Control"))
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func wantStatus(t *testing.T, err error, status int) {
	t.Helper()
	pe, ok := errors.AsType[httpx.ProblemError](err)
	if !ok || pe.Problem().Status != status {
		t.Fatalf("ошибка %v, ждали %d", err, status)
	}
}

// TestTeamsAdminHandlerNotBuilt — нулевой хендлер — 501 на всех операциях; собранный без сотрудника — 401 без
// вызова сервиса.
func TestTeamsAdminHandlerNotBuilt(t *testing.T) {
	t.Parallel()
	id := uuid.New()
	body := &oapi.AdminTeamArchive{ReasonCode: "inactive", Version: 1}
	ops := func(h *teamsadmin.Handler, ctx context.Context) []error {
		_, e1 := h.ListTeams(ctx, oapi.ListTeamsRequestObject{})
		_, e2 := h.GetTeam(ctx, oapi.GetTeamRequestObject{TeamId: id})
		_, e3 := h.ClearTeamDescription(ctx, oapi.ClearTeamDescriptionRequestObject{TeamId: id,
			Body: &oapi.AdminTeamClearDescription{ReasonCode: "offensive", Version: 1}})
		_, e4 := h.ForceRenameTeam(ctx, oapi.ForceRenameTeamRequestObject{TeamId: id,
			Body: &oapi.AdminTeamForceRename{Name: "Имя", ReasonCode: "offensive", Version: 1}})
		_, e5 := h.ArchiveTeam(ctx, oapi.ArchiveTeamRequestObject{TeamId: id, Body: body})
		_, e6 := h.ListCaptaincyClaims(ctx, oapi.ListCaptaincyClaimsRequestObject{})
		_, e7 := h.ApproveCaptaincyClaim(ctx, oapi.ApproveCaptaincyClaimRequestObject{ClaimId: id})
		_, e8 := h.RejectCaptaincyClaim(ctx, oapi.RejectCaptaincyClaimRequestObject{ClaimId: id,
			Body: &oapi.AdminCaptaincyClaimReject{ReasonCode: "other"}})
		return []error{e1, e2, e3, e4, e5, e6, e7, e8}
	}
	ctx, _ := asStaff()
	for _, err := range ops(&teamsadmin.Handler{}, ctx) {
		wantStatus(t, err, http.StatusNotImplemented)
	}
	fake := &fakeAdmin{card: card()}
	for _, err := range ops(teamsadmin.New(fake), context.Background()) {
		wantStatus(t, err, http.StatusUnauthorized)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("сервис вызван без сотрудника: %v", fake.calls)
	}
}

// TestTeamsAdminHandlerCard — карточка: поля контракта ровно (без birth_date и age), скрытый член — hidden, цвета,
// история slug; Cache-Control private; ошибка сервиса — как есть.
func TestTeamsAdminHandlerCard(t *testing.T) {
	t.Parallel()
	c := card()
	fake := &fakeAdmin{card: c}
	h := teamsadmin.New(fake)
	ctx, st := asStaff()
	resp, err := h.GetTeam(ctx, oapi.GetTeamRequestObject{TeamId: c.ID})
	if err != nil {
		t.Fatal(err)
	}
	m := visit(t, resp)
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	want := []string{"active_count", "archive_reason", "archived_at", "can_moderate", "captain", "city", "colors",
		"created_at", "description", "display_name", "id", "link_active", "max_age", "members", "min_age", "name",
		"open_invitations", "open_requests", "pause_reason", "primary_format", "recruiting", "roster_limit", "slug",
		"slug_history", "status", "version"}
	if !slices.Equal(keys, want) {
		t.Fatalf("поля карточки:\n%v\nждали:\n%v", keys, want)
	}
	raw, _ := json.Marshal(m)
	for _, bad := range []string{"birth", "age_years", `"age"`} {
		if strings.Contains(string(raw), bad) {
			t.Fatalf("возраст в ответе (%s): %s", bad, raw)
		}
	}
	mem := m["members"].([]any)[0].(map[string]any)
	if mem["hidden"] != true || mem["role"] != "vice" || mem["position"] != "GK" || mem["shirt_number"] != float64(1) {
		t.Fatalf("член: %v", mem)
	}
	if col := m["colors"].(map[string]any); col["primary"] != "red" || col["secondary"] != "white" {
		t.Fatalf("цвета: %v", col)
	}
	if len(fake.calls) != 1 || fake.calls[0].staff != st || fake.calls[0].team != c.ID {
		t.Fatalf("вызов: %+v", fake.calls)
	}
	fake.err = teams.ErrNotFound
	_, err = h.GetTeam(ctx, oapi.GetTeamRequestObject{TeamId: c.ID})
	if !errors.Is(err, teams.ErrNotFound) {
		t.Fatalf("ошибка сервиса: %v", err)
	}
}

// TestTeamsAdminHandlerParams — параметры listTeams и тела решений доходят до сервиса; страница — items и next_cursor.
func TestTeamsAdminHandlerParams(t *testing.T) {
	t.Parallel()
	fake := &fakeAdmin{card: card()}
	h := teamsadmin.New(fake)
	ctx, _ := asStaff()
	city := uuid.New()
	q, status, cursor, limit := "быки", oapi.TeamStatus("archived"), "c1", 5
	resp, err := h.ListTeams(ctx, oapi.ListTeamsRequestObject{Params: oapi.ListTeamsParams{CityId: &city, Q: &q,
		Status: &status, Cursor: &cursor, Limit: &limit}})
	if err != nil {
		t.Fatal(err)
	}
	page := resp.(oapi.ListTeams200JSONResponse)
	if f := fake.calls[0].filter; f.CityID == nil || *f.CityID != city || f.Q != q || f.Status == nil ||
		*f.Status != "archived" || f.Cursor != cursor || f.Limit != limit {
		t.Fatalf("фильтр: %+v", f)
	}
	if len(page.Body.Items) != 1 || page.Body.NextCursor == nil || *page.Body.NextCursor != "c2" ||
		page.Body.Items[0].Captain.Nickname != "kosta_10" || page.Headers.CacheControl != "private, no-store" {
		t.Fatalf("страница: %+v", page)
	}
	id := uuid.New()
	if _, err := h.ClearTeamDescription(ctx, oapi.ClearTeamDescriptionRequestObject{TeamId: id,
		Body: &oapi.AdminTeamClearDescription{ReasonCode: "personal_data", Version: 4}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ForceRenameTeam(ctx, oapi.ForceRenameTeamRequestObject{TeamId: id,
		Body: &oapi.AdminTeamForceRename{Name: "Команда 1", ReasonCode: "offensive", Version: 5}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.ArchiveTeam(ctx, oapi.ArchiveTeamRequestObject{TeamId: id,
		Body: &oapi.AdminTeamArchive{ReasonCode: "inactive", Version: 6}}); err != nil {
		t.Fatal(err)
	}
	want := []call{{op: "clear", team: id, reason: "personal_data", version: 4},
		{op: "rename", team: id, name: "Команда 1", reason: "offensive", version: 5},
		{op: "archive", team: id, reason: "inactive", version: 6}}
	for i, w := range want {
		g := fake.calls[i+1]
		g.staff = nil
		if g != w {
			t.Fatalf("вызов %d: %+v, ждали %+v", i, g, w)
		}
	}
}
