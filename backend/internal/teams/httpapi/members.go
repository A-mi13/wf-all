package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/teams"
)

// GetTeamMembers — GET /v1/teams/{teamId}/members: состав по роли смотрящего (R21); период удаления — нигде.
func (h Handler) GetTeamMembers(ctx context.Context, req oapi.GetTeamMembersRequestObject) (oapi.GetTeamMembersResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Members(ctx, p.UserID, req.TeamId)
	if err != nil {
		return nil, err
	}
	members := make([]oapi.TeamMemberView, 0, len(out.Members))
	for _, m := range out.Members {
		members = append(members, memberOf(m))
	}
	return oapi.GetTeamMembers200JSONResponse{Body: oapi.TeamMembers{Captain: memberOf(out.Captain), Members: members,
		HiddenCount: out.HiddenCount}, Headers: oapi.GetTeamMembers200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// UpdateTeamMember — PUT /v1/teams/{teamId}/members/{userId}: позиция и номер (R4: null — снять).
func (h Handler) UpdateTeamMember(ctx context.Context, req oapi.UpdateTeamMemberRequestObject) (oapi.UpdateTeamMemberResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	in := teams.MemberUpdate{ShirtNumber: req.Body.ShirtNumber}
	if req.Body.Position != nil {
		pos := string(*req.Body.Position)
		in.Position = &pos
	}
	out, err := h.svc.UpdateMember(ctx, p.UserID, req.TeamId, req.UserId, in)
	if err != nil {
		return nil, err
	}
	return oapi.UpdateTeamMember200JSONResponse{Body: memberOf(out),
		Headers: oapi.UpdateTeamMember200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// RemoveTeamMember — POST /v1/teams/{teamId}/members/{userId}/remove: удаление с кодом причины; 204.
func (h Handler) RemoveTeamMember(ctx context.Context, req oapi.RemoveTeamMemberRequestObject) (oapi.RemoveTeamMemberResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.RemoveMember(ctx, p.UserID, req.TeamId, req.UserId, string(req.Body.ReasonCode)); err != nil {
		return nil, err
	}
	return oapi.RemoveTeamMember204Response{}, nil
}

// LeaveTeam — POST /v1/teams/{teamId}/leave: выход сам; 204.
func (h Handler) LeaveTeam(ctx context.Context, req oapi.LeaveTeamRequestObject) (oapi.LeaveTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	if err := h.svc.Leave(ctx, p.UserID, req.TeamId); err != nil {
		return nil, err
	}
	return oapi.LeaveTeam204Response{}, nil
}

// memberOf — схема TeamMemberView: скрытый — без id и ника (их нет и в домене), позиция, номер и дата — только при
// Details (капитану и вице), organizer — только у строки капитана.
func memberOf(m teams.MemberView) oapi.TeamMemberView {
	out := oapi.TeamMemberView{Hidden: m.Hidden, UserId: m.UserID, Nickname: m.Nickname, Role: oapi.TeamRole(m.Role),
		Organizer: m.Organizer}
	if m.Details {
		out.Position = enumPtr[oapi.PlayerPosition](m.Position)
		out.ShirtNumber = m.ShirtNumber
		out.JoinedAt = utc(m.JoinedAt)
	}
	return out
}
