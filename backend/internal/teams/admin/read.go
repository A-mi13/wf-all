package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/teams"
)

// Таблица и карточка команды (спека teams §7.2, §7.3).

// ListTeams — GET /v1/teams.
func (h *Handler) ListTeams(ctx context.Context, req oapi.ListTeamsRequestObject) (oapi.ListTeamsResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := teams.AdminListFilter{CityID: p.CityId}
	if p.Q != nil {
		f.Q = *p.Q
	}
	if p.Status != nil {
		s := string(*p.Status)
		f.Status = &s
	}
	if p.Cursor != nil {
		f.Cursor = *p.Cursor
	}
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	page, err := h.svc.List(ctx, st, f)
	if err != nil {
		return nil, err
	}
	body := oapi.AdminTeamPage{Items: make([]oapi.AdminTeamSummary, 0, len(page.Items)), NextCursor: page.NextCursor}
	for _, it := range page.Items {
		body.Items = append(body.Items, oapi.AdminTeamSummary{Id: it.ID, Name: it.Name, DisplayName: it.DisplayName,
			CityId: it.CityID, CityName: it.CityName, Status: oapi.TeamStatus(it.Status),
			Captain:       oapi.AdminTeamSummaryCaptain{Nickname: it.Captain.Nickname, Deleted: it.Captain.Deleted},
			PrimaryFormat: oapi.MatchFormat(it.PrimaryFormat), ActiveCount: it.ActiveCount})
	}
	return oapi.ListTeams200JSONResponse{Body: body, Headers: oapi.ListTeams200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// GetTeam — GET /v1/teams/{teamId}.
func (h *Handler) GetTeam(ctx context.Context, req oapi.GetTeamRequestObject) (oapi.GetTeamResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.svc.Team(ctx, st, req.TeamId)
	if err != nil {
		return nil, err
	}
	return oapi.GetTeam200JSONResponse{Body: adminTeam(t), Headers: oapi.GetTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// adminTeam — AdminTeam контракта (и ответ решений модератора): без возраста и даты рождения.
func adminTeam(t teams.AdminTeam) oapi.AdminTeam {
	out := oapi.AdminTeam{
		Id: t.ID, Slug: t.Slug, Name: t.Name, DisplayName: t.DisplayName,
		City:          oapi.TeamCity{Id: t.City.ID, Slug: t.City.Slug, Name: t.City.Name},
		PrimaryFormat: oapi.MatchFormat(t.PrimaryFormat), RosterLimit: t.RosterLimit, MinAge: t.MinAge, MaxAge: t.MaxAge,
		Description: t.Description, Status: oapi.TeamStatus(t.Status),
		PauseReason: enumPtr[oapi.TeamPauseReason](t.PauseReason), ArchivedAt: t.ArchivedAt,
		ArchiveReason: enumPtr[oapi.TeamArchiveReason](t.ArchiveReason), ActiveCount: t.ActiveCount,
		Recruiting: t.Recruiting,
		Captain: oapi.AdminTeamCaptain{UserId: t.Captain.UserID, Nickname: t.Captain.Nickname,
			Deleted: t.Captain.Deleted},
		Members:     make([]oapi.AdminTeamMember, 0, len(t.Members)),
		SlugHistory: make([]oapi.AdminTeamSlug, 0, len(t.SlugHistory)), OpenRequests: t.OpenRequests,
		OpenInvitations: t.OpenInvitations, LinkActive: t.LinkActive, CanModerate: t.CanModerate,
		CreatedAt: t.CreatedAt, Version: t.Version,
	}
	if t.Colors != nil {
		out.Colors = &oapi.TeamColors{Primary: oapi.TeamColor(t.Colors[0]), Secondary: oapi.TeamColor(t.Colors[1])}
	}
	for _, m := range t.Members {
		out.Members = append(out.Members, oapi.AdminTeamMember{UserId: m.UserID, Nickname: m.Nickname,
			Role: oapi.TeamRole(m.Role), Position: enumPtr[oapi.PlayerPosition](m.Position), ShirtNumber: m.ShirtNumber,
			JoinedAt: m.JoinedAt, Hidden: m.Hidden})
	}
	for _, s := range t.SlugHistory {
		out.SlugHistory = append(out.SlugHistory, oapi.AdminTeamSlug{Slug: s.Slug, CreatedAt: s.CreatedAt})
	}
	return out
}

// enumPtr — строка домена в тип перечисления контракта (nil — null).
func enumPtr[T ~string](v *string) *T {
	if v == nil {
		return nil
	}
	out := T(*v)
	return &out
}
