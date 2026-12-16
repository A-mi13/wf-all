package httpapi

import (
	"context"
	"time"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/teams"
)

// CreateTeam — POST /v1/teams: команда в текущем городе игрока; 201 и Location карточки (Location сохраняет и повтор по
// Idempotency-Key). Язык текста согласия — по Accept-Language (журнал согласий, R6).
func (h Handler) CreateTeam(ctx context.Context, req oapi.CreateTeamRequestObject) (oapi.CreateTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := teams.CreateInput{Name: b.Name, Settings: teams.Settings{Format: teams.Format(b.PrimaryFormat),
		RosterLimit: b.RosterLimit, MinAge: b.MinAge, MaxAge: b.MaxAge, Description: b.Description,
		Colors: colorsIn(b.Colors)}}
	if v := b.CaptainVisibility; v != nil {
		in.Visibility = &teams.VisibilityInput{Visible: v.Visible, TextVersion: v.TextVersion}
	}
	out, err := h.svc.Create(ctx, p.UserID, in, locale(req.Params.AcceptLanguage))
	if err != nil {
		return nil, err
	}
	return oapi.CreateTeam201JSONResponse{Body: teamOf(out), Headers: oapi.CreateTeam201ResponseHeaders{
		CacheControl: cachePrivate, Location: "/v1/teams/" + out.ID.String()}}, nil
}

// GetTeam — GET /v1/teams/{teamId}: карточка по роли смотрящего; нет или город не виден — 404 teams.not_found.
func (h Handler) GetTeam(ctx context.Context, req oapi.GetTeamRequestObject) (oapi.GetTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Get(ctx, p.UserID, req.TeamId, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.GetTeam200JSONResponse{Body: teamOf(out), Headers: oapi.GetTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// GetTeamBySlug — GET /v1/teams/by-slug/{slug}: любой slug команды (старый — та же команда с текущим slug).
func (h Handler) GetTeamBySlug(ctx context.Context, req oapi.GetTeamBySlugRequestObject) (oapi.GetTeamBySlugResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.GetBySlug(ctx, p.UserID, req.Slug, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.GetTeamBySlug200JSONResponse{Body: teamOf(out),
		Headers: oapi.GetTeamBySlug200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// GetTeamCaptainConsent — GET /v1/teams/captain-consent: версия и ссылка текста согласия (R6); текста нет — "" и null.
func (h Handler) GetTeamCaptainConsent(ctx context.Context, _ oapi.GetTeamCaptainConsentRequestObject) (oapi.GetTeamCaptainConsentResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	if _, err := principal(ctx); err != nil {
		return nil, err
	}
	c := h.svc.CaptainConsent()
	return oapi.GetTeamCaptainConsent200JSONResponse{Body: consentOf(c),
		Headers: oapi.GetTeamCaptainConsent200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// UpdateTeam — PUT /v1/teams/{teamId}: все настройки (R4: null — очистить); ответ — карточка и no_longer_eligible.
func (h Handler) UpdateTeam(ctx context.Context, req oapi.UpdateTeamRequestObject) (oapi.UpdateTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := teams.UpdateInput{Version: b.Version, Settings: teams.Settings{Format: teams.Format(b.PrimaryFormat),
		RosterLimit: b.RosterLimit, MinAge: b.MinAge, MaxAge: b.MaxAge, Description: b.Description,
		Colors: colorsIn(b.Colors)}}
	out, err := h.svc.Update(ctx, p.UserID, req.TeamId, in, countryLocale)
	if err != nil {
		return nil, err
	}
	ids := make([]oapi.TeamUserId, 0, len(out.NoLongerEligible))
	ids = append(ids, out.NoLongerEligible...)
	return oapi.UpdateTeam200JSONResponse{Body: oapi.TeamUpdateResult{Team: teamOf(out.Team), NoLongerEligible: ids},
		Headers: oapi.UpdateTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// RenameTeam — POST /v1/teams/{teamId}/rename: раз в 90 дней (rename_too_soon — available_at).
func (h Handler) RenameTeam(ctx context.Context, req oapi.RenameTeamRequestObject) (oapi.RenameTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Rename(ctx, p.UserID, req.TeamId, req.Body.Name, req.Body.Version, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.RenameTeam200JSONResponse{Body: teamOf(out), Headers: oapi.RenameTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// DisbandTeam — POST /v1/teams/{teamId}/disband: роспуск капитаном с подтверждением названием.
func (h Handler) DisbandTeam(ctx context.Context, req oapi.DisbandTeamRequestObject) (oapi.DisbandTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Disband(ctx, p.UserID, req.TeamId, req.Body.Version, req.Body.ConfirmName, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.DisbandTeam200JSONResponse{Body: teamOf(out), Headers: oapi.DisbandTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// SetTeamCaptainVisibility — PUT /v1/teams/{teamId}/captain-visibility: согласие на показ ника или отзыв (R6);
// text_version нет — "" (сервис решает, обязательна ли); язык текста — по Accept-Language.
func (h Handler) SetTeamCaptainVisibility(ctx context.Context, req oapi.SetTeamCaptainVisibilityRequestObject) (oapi.SetTeamCaptainVisibilityResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	in := teams.VisibilityInput{Visible: req.Body.Visible}
	if req.Body.TextVersion != nil {
		in.TextVersion = *req.Body.TextVersion
	}
	out, err := h.svc.SetCaptainVisibility(ctx, p.UserID, req.TeamId, in, locale(req.Params.AcceptLanguage))
	if err != nil {
		return nil, err
	}
	return oapi.SetTeamCaptainVisibility200JSONResponse{Body: teamOf(out),
		Headers: oapi.SetTeamCaptainVisibility200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// SetTeamViceCaptain — PUT /v1/teams/{teamId}/vice-captain: назначить, сменить (user_id) или снять (null) вице.
func (h Handler) SetTeamViceCaptain(ctx context.Context, req oapi.SetTeamViceCaptainRequestObject) (oapi.SetTeamViceCaptainResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.SetVice(ctx, p.UserID, req.TeamId, req.Body.UserId, req.Body.Version, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.SetTeamViceCaptain200JSONResponse{Body: teamOf(out),
		Headers: oapi.SetTeamViceCaptain200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ListCityTeams — GET /v1/cities/{cityId}/teams: команды города active и paused; невидимый город — пустая страница.
func (h Handler) ListCityTeams(ctx context.Context, req oapi.ListCityTeamsRequestObject) (oapi.ListCityTeamsResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	f := teams.ListFilter{FitsMyAge: deref(q.FitsMyAge), Recruiting: deref(q.Recruiting), Cursor: deref(q.Cursor),
		Limit: deref(q.Limit)}
	if q.Format != nil {
		format := teams.Format(*q.Format)
		f.Format = &format
	}
	out, err := h.svc.ListCity(ctx, p.UserID, req.CityId, f, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.ListCityTeams200JSONResponse{Body: oapi.TeamSummaryPage{Items: summariesOf(out.Items),
		NextCursor: out.NextCursor}, Headers: oapi.ListCityTeams200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ListMyTeams — GET /v1/me/teams: мои текущие команды.
func (h Handler) ListMyTeams(ctx context.Context, _ oapi.ListMyTeamsRequestObject) (oapi.ListMyTeamsResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.ListMine(ctx, p.UserID, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.ListMyTeams200JSONResponse{Body: oapi.TeamSummaryList{Items: summariesOf(out)},
		Headers: oapi.ListMyTeams200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ListMyTeamHistory — GET /v1/me/team-history: все мои членства, новые первыми.
func (h Handler) ListMyTeamHistory(ctx context.Context, req oapi.ListMyTeamHistoryRequestObject) (oapi.ListMyTeamHistoryResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.History(ctx, p.UserID, deref(req.Params.Cursor), deref(req.Params.Limit), countryLocale)
	if err != nil {
		return nil, err
	}
	items := make([]oapi.TeamHistoryItem, 0, len(out.Items))
	for _, x := range out.Items {
		items = append(items, oapi.TeamHistoryItem{Team: summaryOf(x.Team), Role: oapi.TeamRole(x.Role),
			Status: oapi.TeamMemberStatus(x.Status), JoinedAt: x.JoinedAt.UTC(), LeftAt: utc(x.LeftAt),
			LeaveReason: enumPtr[oapi.TeamLeaveReason](x.LeaveReason)})
	}
	return oapi.ListMyTeamHistory200JSONResponse{Body: oapi.TeamHistoryPage{Items: items, NextCursor: out.NextCursor},
		Headers: oapi.ListMyTeamHistory200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// teamOf — схема Team: Summary, описание, капитан по правилу видимости и роль смотрящего.
func teamOf(x teams.Team) oapi.Team {
	s := summaryOf(x.Summary)
	var role *oapi.TeamRole
	if x.MyRole != nil {
		r := oapi.TeamRole(*x.MyRole)
		role = &r
	}
	return oapi.Team{Id: s.Id, Slug: s.Slug, Name: s.Name, DisplayName: s.DisplayName, City: s.City,
		PrimaryFormat: s.PrimaryFormat, RosterLimit: s.RosterLimit, MinAge: s.MinAge, MaxAge: s.MaxAge, Colors: s.Colors,
		Status: s.Status, PauseReason: s.PauseReason, ArchivedAt: s.ArchivedAt, ArchiveReason: s.ArchiveReason,
		ActiveCount: s.ActiveCount, Recruiting: s.Recruiting, OverLimit: s.OverLimit,
		CaptainVisibilityNeeded: s.CaptainVisibilityNeeded, CaptainConsent: s.CaptainConsent,
		RenameAvailableAt: s.RenameAvailableAt, ThresholdsAvailableAt: s.ThresholdsAvailableAt, CreatedAt: s.CreatedAt,
		Version: s.Version, Description: x.Description, Captain: memberOf(x.Captain), MyRole: role}
}

// summaryOf — схема TeamSummary; поля капитана и вице приходят от сервиса уже обнулёнными для остальных.
func summaryOf(x teams.Summary) oapi.TeamSummary {
	var consent *oapi.TeamCaptainConsent
	if x.CaptainConsent != nil {
		c := consentOf(*x.CaptainConsent)
		consent = &c
	}
	return oapi.TeamSummary{Id: x.ID, Slug: x.Slug, Name: x.Name, DisplayName: x.DisplayName,
		City:          oapi.TeamCity{Id: x.City.ID, Slug: x.City.Slug, Name: x.City.Name},
		PrimaryFormat: oapi.MatchFormat(x.PrimaryFormat), RosterLimit: x.RosterLimit, MinAge: x.MinAge, MaxAge: x.MaxAge,
		Colors: colorsOf(x.Colors), Status: oapi.TeamStatus(x.Status), PauseReason: enumPtr[oapi.TeamPauseReason](x.PauseReason),
		ArchivedAt: utc(x.ArchivedAt), ArchiveReason: enumPtr[oapi.TeamArchiveReason](x.ArchiveReason),
		ActiveCount: x.ActiveCount, Recruiting: x.Recruiting, OverLimit: x.OverLimit,
		CaptainVisibilityNeeded: x.CaptainVisibilityNeeded, CaptainConsent: consent,
		RenameAvailableAt: utc(x.RenameAvailableAt), ThresholdsAvailableAt: utc(x.ThresholdsAvailableAt),
		CreatedAt: x.CreatedAt.UTC(), Version: x.Version}
}

func summariesOf(xs []teams.Summary) []oapi.TeamSummary {
	out := make([]oapi.TeamSummary, 0, len(xs))
	for _, x := range xs {
		out = append(out, summaryOf(x))
	}
	return out
}

// consentOf — схема TeamCaptainConsent: текста нет — current_version "" и url null.
func consentOf(c teams.ConsentText) oapi.TeamCaptainConsent {
	out := oapi.TeamCaptainConsent{CurrentVersion: c.Version}
	if c.URL != "" {
		u := c.URL
		out.Url = &u
	}
	return out
}

// colorsIn — цвета тела в пару домена (nil — не заданы).
func colorsIn(c *oapi.TeamColors) *[2]teams.Color {
	if c == nil {
		return nil
	}
	return &[2]teams.Color{teams.Color(c.Primary), teams.Color(c.Secondary)}
}

func colorsOf(c *[2]teams.Color) *oapi.TeamColors {
	if c == nil {
		return nil
	}
	return &oapi.TeamColors{Primary: oapi.TeamColor(c[0]), Secondary: oapi.TeamColor(c[1])}
}

// enumPtr — необязательная строка домена в значение перечисления контракта (nil — null).
func enumPtr[T ~string](s *string) *T {
	if s == nil {
		return nil
	}
	v := T(*s)
	return &v
}

// utc — необязательное время в UTC (nil — null).
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	v := t.UTC()
	return &v
}

// deref — значение необязательного параметра или нулевое (умолчание решает сервис).
func deref[T any](v *T) T {
	var zero T
	if v == nil {
		return zero
	}
	return *v
}
