package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/teams"
)

// Код ссылки (П8, Р56, R18) — только в ответах issue/get с Cache-Control: no-store (тело issue не сохраняется в ключах
// идемпотентности — x-idempotency: no-store контракта), на вход — заголовком X-WF-Invite-Code (превью) и телом (вступление);
// ручка его не пишет в журнал и не кладёт в ошибки.

// IssueTeamInviteLink — POST /v1/teams/{teamId}/invite-link: новая ссылка (прежний код гаснет); 201, no-store.
func (h Handler) IssueTeamInviteLink(ctx context.Context, req oapi.IssueTeamInviteLinkRequestObject) (oapi.IssueTeamInviteLinkResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.IssueLink(ctx, p.UserID, req.TeamId, string(req.Body.Mode))
	if err != nil {
		return nil, err
	}
	return oapi.IssueTeamInviteLink201JSONResponse{Body: linkOf(out),
		Headers: oapi.IssueTeamInviteLink201ResponseHeaders{CacheControl: cacheNoStore}}, nil
}

// GetTeamInviteLink — GET /v1/teams/{teamId}/invite-link: живая ссылка с кодом; no-store.
func (h Handler) GetTeamInviteLink(ctx context.Context, req oapi.GetTeamInviteLinkRequestObject) (oapi.GetTeamInviteLinkResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Link(ctx, p.UserID, req.TeamId)
	if err != nil {
		return nil, err
	}
	return oapi.GetTeamInviteLink200JSONResponse{Body: linkOf(out),
		Headers: oapi.GetTeamInviteLink200ResponseHeaders{CacheControl: cacheNoStore}}, nil
}

// RevokeTeamInviteLink — DELETE /v1/teams/{teamId}/invite-link: отзыв; живой нет — тоже 204.
func (h Handler) RevokeTeamInviteLink(ctx context.Context, req oapi.RevokeTeamInviteLinkRequestObject) (oapi.RevokeTeamInviteLinkResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.RevokeLink(ctx, p.UserID, req.TeamId); err != nil {
		return nil, err
	}
	return oapi.RevokeTeamInviteLink204Response{}, nil
}

// PreviewTeamInvite — GET /v1/team-invites/preview: анонимно, код — только из заголовка X-WF-Invite-Code; любой
// недействительный — один 404 teams.invite_invalid.
func (h Handler) PreviewTeamInvite(ctx context.Context, req oapi.PreviewTeamInviteRequestObject) (oapi.PreviewTeamInviteResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	out, err := h.svc.PreviewInvite(ctx, req.Params.XWFInviteCode, countryLocale)
	if err != nil {
		return nil, err
	}
	t := out.Team
	return oapi.PreviewTeamInvite200JSONResponse{Body: oapi.TeamInvitePreview{Mode: oapi.TeamInviteMode(out.Mode),
		Valid: out.Valid, Team: oapi.TeamPreview{Name: t.Name, DisplayName: t.DisplayName, CityName: t.CityName,
			PrimaryFormat: oapi.MatchFormat(t.PrimaryFormat), ActiveCount: t.ActiveCount, MinAge: t.MinAge,
			MaxAge: t.MaxAge}}, Headers: oapi.PreviewTeamInvite200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// JoinTeamByInvite — POST /v1/team-invites/join: вступление по коду из тела; создана заявка — 201, иначе 200 (Р55).
func (h Handler) JoinTeamByInvite(ctx context.Context, req oapi.JoinTeamByInviteRequestObject) (oapi.JoinTeamByInviteResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.JoinByInvite(ctx, p.UserID, req.Body.Code, req.Body.Message)
	if err != nil {
		return nil, err
	}
	body := outcomeOf(out)
	if out.Created {
		return oapi.JoinTeamByInvite201JSONResponse{Body: body,
			Headers: oapi.JoinTeamByInvite201ResponseHeaders{CacheControl: cachePrivate}}, nil
	}
	return oapi.JoinTeamByInvite200JSONResponse{Body: body,
		Headers: oapi.JoinTeamByInvite200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

func linkOf(l teams.InviteLink) oapi.TeamInviteLink {
	return oapi.TeamInviteLink{Code: l.Code, Url: l.URL, Mode: oapi.TeamInviteMode(l.Mode), CreatedAt: l.CreatedAt.UTC(),
		ExpiresAt: l.ExpiresAt.UTC()}
}
