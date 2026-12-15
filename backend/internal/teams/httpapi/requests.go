package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/teams"
)

// InviteToTeam — POST /v1/teams/{teamId}/invitations: приглашение по точному нику; создано — 201, уже открытое или
// встречная заявка принята — 200 (Р55).
func (h Handler) InviteToTeam(ctx context.Context, req oapi.InviteToTeamRequestObject) (oapi.InviteToTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Invite(ctx, p.UserID, req.TeamId, req.Body.Nickname)
	if err != nil {
		return nil, err
	}
	body := outcomeOf(out)
	if out.Created {
		return oapi.InviteToTeam201JSONResponse{Body: body,
			Headers: oapi.InviteToTeam201ResponseHeaders{CacheControl: cachePrivate}}, nil
	}
	return oapi.InviteToTeam200JSONResponse{Body: body, Headers: oapi.InviteToTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ListTeamInvitations — GET /v1/teams/{teamId}/invitations: приглашения команды капитану и вице.
func (h Handler) ListTeamInvitations(ctx context.Context, req oapi.ListTeamInvitationsRequestObject) (oapi.ListTeamInvitationsResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	out, err := h.svc.TeamInvitations(ctx, p.UserID, req.TeamId, statusOf(q.Status), deref(q.Cursor), deref(q.Limit))
	if err != nil {
		return nil, err
	}
	return oapi.ListTeamInvitations200JSONResponse{Body: invitationPageOf(out),
		Headers: oapi.ListTeamInvitations200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// CancelTeamInvitation — POST /v1/team-invitations/{invitationId}/cancel: отмена открытого приглашения.
func (h Handler) CancelTeamInvitation(ctx context.Context, req oapi.CancelTeamInvitationRequestObject) (oapi.CancelTeamInvitationResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.CancelInvitation(ctx, p.UserID, req.InvitationId)
	if err != nil {
		return nil, err
	}
	return oapi.CancelTeamInvitation200JSONResponse{Body: invitationOf(out),
		Headers: oapi.CancelTeamInvitation200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ListMyTeamInvitations — GET /v1/me/team-invitations: приглашения мне.
func (h Handler) ListMyTeamInvitations(ctx context.Context, req oapi.ListMyTeamInvitationsRequestObject) (oapi.ListMyTeamInvitationsResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	out, err := h.svc.MyInvitations(ctx, p.UserID, statusOf(q.Status), deref(q.Cursor), deref(q.Limit))
	if err != nil {
		return nil, err
	}
	return oapi.ListMyTeamInvitations200JSONResponse{Body: invitationPageOf(out),
		Headers: oapi.ListMyTeamInvitations200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// AcceptTeamInvitation — POST /v1/team-invitations/{invitationId}/accept: членство; повтор принятого — оно же.
func (h Handler) AcceptTeamInvitation(ctx context.Context, req oapi.AcceptTeamInvitationRequestObject) (oapi.AcceptTeamInvitationResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.AcceptInvitation(ctx, p.UserID, req.InvitationId)
	if err != nil {
		return nil, err
	}
	return oapi.AcceptTeamInvitation200JSONResponse{Body: membershipOf(out),
		Headers: oapi.AcceptTeamInvitation200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// DeclineTeamInvitation — POST /v1/team-invitations/{invitationId}/decline: отказ приглашённого.
func (h Handler) DeclineTeamInvitation(ctx context.Context, req oapi.DeclineTeamInvitationRequestObject) (oapi.DeclineTeamInvitationResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.DeclineInvitation(ctx, p.UserID, req.InvitationId)
	if err != nil {
		return nil, err
	}
	return oapi.DeclineTeamInvitation200JSONResponse{Body: invitationOf(out),
		Headers: oapi.DeclineTeamInvitation200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// RequestToJoinTeam — POST /v1/teams/{teamId}/join-requests: заявка с карточки; создана — 201, уже открытая или
// встречное приглашение принято — 200 (Р55).
func (h Handler) RequestToJoinTeam(ctx context.Context, req oapi.RequestToJoinTeamRequestObject) (oapi.RequestToJoinTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.RequestToJoin(ctx, p.UserID, req.TeamId, req.Body.Message)
	if err != nil {
		return nil, err
	}
	body := outcomeOf(out)
	if out.Created {
		return oapi.RequestToJoinTeam201JSONResponse{Body: body,
			Headers: oapi.RequestToJoinTeam201ResponseHeaders{CacheControl: cachePrivate}}, nil
	}
	return oapi.RequestToJoinTeam200JSONResponse{Body: body,
		Headers: oapi.RequestToJoinTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ListTeamJoinRequests — GET /v1/teams/{teamId}/join-requests: заявки команды капитану и вице (fits_age).
func (h Handler) ListTeamJoinRequests(ctx context.Context, req oapi.ListTeamJoinRequestsRequestObject) (oapi.ListTeamJoinRequestsResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	out, err := h.svc.TeamRequests(ctx, p.UserID, req.TeamId, statusOf(q.Status), deref(q.Cursor), deref(q.Limit))
	if err != nil {
		return nil, err
	}
	return oapi.ListTeamJoinRequests200JSONResponse{Body: requestPageOf(out),
		Headers: oapi.ListTeamJoinRequests200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// AcceptTeamJoinRequest — POST /v1/team-join-requests/{requestId}/accept: членство; повтор принятой — оно же (Б-04).
func (h Handler) AcceptTeamJoinRequest(ctx context.Context, req oapi.AcceptTeamJoinRequestRequestObject) (oapi.AcceptTeamJoinRequestResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.AcceptRequest(ctx, p.UserID, req.RequestId)
	if err != nil {
		return nil, err
	}
	return oapi.AcceptTeamJoinRequest200JSONResponse{Body: membershipOf(out),
		Headers: oapi.AcceptTeamJoinRequest200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// DeclineTeamJoinRequest — POST /v1/team-join-requests/{requestId}/decline: отказ с кодом причины.
func (h Handler) DeclineTeamJoinRequest(ctx context.Context, req oapi.DeclineTeamJoinRequestRequestObject) (oapi.DeclineTeamJoinRequestResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.DeclineRequest(ctx, p.UserID, req.RequestId, string(req.Body.ReasonCode))
	if err != nil {
		return nil, err
	}
	return oapi.DeclineTeamJoinRequest200JSONResponse{Body: requestOf(out),
		Headers: oapi.DeclineTeamJoinRequest200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ListMyTeamJoinRequests — GET /v1/me/team-join-requests: мои заявки.
func (h Handler) ListMyTeamJoinRequests(ctx context.Context, req oapi.ListMyTeamJoinRequestsRequestObject) (oapi.ListMyTeamJoinRequestsResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	out, err := h.svc.MyRequests(ctx, p.UserID, statusOf(q.Status), deref(q.Cursor), deref(q.Limit))
	if err != nil {
		return nil, err
	}
	return oapi.ListMyTeamJoinRequests200JSONResponse{Body: requestPageOf(out),
		Headers: oapi.ListMyTeamJoinRequests200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// WithdrawTeamJoinRequest — POST /v1/team-join-requests/{requestId}/withdraw: отзыв своей открытой заявки.
func (h Handler) WithdrawTeamJoinRequest(ctx context.Context, req oapi.WithdrawTeamJoinRequestRequestObject) (oapi.WithdrawTeamJoinRequestResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.WithdrawRequest(ctx, p.UserID, req.RequestId)
	if err != nil {
		return nil, err
	}
	return oapi.WithdrawTeamJoinRequest200JSONResponse{Body: requestOf(out),
		Headers: oapi.WithdrawTeamJoinRequest200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// statusOf — фильтр статуса списка обращений: нет — "" (все).
func statusOf(s *oapi.TeamRequestStatus) string {
	if s == nil {
		return ""
	}
	return string(*s)
}

// outcomeOf — схема TeamJoinOutcome: ровно одно из полей по outcome (его задаёт сервис).
func outcomeOf(o teams.JoinOutcome) oapi.TeamJoinOutcome {
	out := oapi.TeamJoinOutcome{Outcome: oapi.TeamJoinOutcomeKind(o.Outcome)}
	if o.Invitation != nil {
		inv := invitationOf(*o.Invitation)
		out.Invitation = &inv
	}
	if o.Request != nil {
		r := requestOf(*o.Request)
		out.Request = &r
	}
	if o.Membership != nil {
		m := membershipOf(*o.Membership)
		out.Membership = &m
	}
	return out
}

func userRefOf(u *teams.UserRef) *oapi.TeamUserRef {
	if u == nil {
		return nil
	}
	return &oapi.TeamUserRef{UserId: u.UserID, Nickname: u.Nickname}
}

func invitationOf(x teams.Invitation) oapi.TeamInvitation {
	return oapi.TeamInvitation{Id: x.ID, Team: summaryOf(x.Team), User: userRefOf(x.User),
		Status: oapi.TeamRequestStatus(x.Status), CreatedAt: x.CreatedAt.UTC(), ExpiresAt: x.ExpiresAt.UTC(),
		DecidedAt: utc(x.DecidedAt)}
}

func requestOf(x teams.JoinRequest) oapi.TeamJoinRequest {
	return oapi.TeamJoinRequest{Id: x.ID, Team: summaryOf(x.Team), User: userRefOf(x.User),
		Source: oapi.TeamRequestSource(x.Source), Message: x.Message, FitsAge: x.FitsAge,
		Status: oapi.TeamRequestStatus(x.Status), DeclineReason: enumPtr[oapi.TeamDeclineReason](x.DeclineReason),
		CreatedAt: x.CreatedAt.UTC(), ExpiresAt: x.ExpiresAt.UTC(), DecidedAt: utc(x.DecidedAt)}
}

func membershipOf(x teams.Membership) oapi.TeamMembership {
	return oapi.TeamMembership{TeamId: x.TeamID, UserId: x.UserID, Role: oapi.TeamRole(x.Role),
		Status: oapi.TeamMemberStatus(x.Status), JoinedAt: x.JoinedAt.UTC(), LeftAt: utc(x.LeftAt),
		LeaveReason: enumPtr[oapi.TeamLeaveReason](x.LeaveReason)}
}

func invitationPageOf(p teams.InvitationPage) oapi.TeamInvitationPage {
	items := make([]oapi.TeamInvitation, 0, len(p.Items))
	for _, x := range p.Items {
		items = append(items, invitationOf(x))
	}
	return oapi.TeamInvitationPage{Items: items, NextCursor: p.NextCursor}
}

func requestPageOf(p teams.RequestPage) oapi.TeamJoinRequestPage {
	items := make([]oapi.TeamJoinRequest, 0, len(p.Items))
	for _, x := range p.Items {
		items = append(items, requestOf(x))
	}
	return oapi.TeamJoinRequestPage{Items: items, NextCursor: p.NextCursor}
}
