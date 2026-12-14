// Package httpapi — публичные ручки модуля teams (тег teams контракта public, спека teams §6.2): команды, состав,
// ссылка-приглашение, приглашения по нику, заявки, вице-капитан (часть 1) и капитанство (часть 2, план teams-2).
// Handler встраивается в internal/httpapi/public.Server: тег операции = модуль-реализатор (apitest.TagViolations).
//
// План teams 1, Task 2 (контракт до кода, П5): нулевое значение Handler — каждая операция отвечает 501
// http.not_implemented (временные списки pendingTeams1 и pendingTeams2, R1). Настоящие ручки части 1 на сервисе teams —
// Task 9 (pendingTeams1 опустошается); части 2 — план teams-2 (pendingTeams2).
package httpapi

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/httpx"
)

// Handler — ручки teams. Нулевое значение — заглушка: каждая операция отвечает 501. Сервис добавляет Task 9.
type Handler struct{}

// errNotImplemented — ответ нулевого Handler.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// --- часть 1 (до Task 9 — 501) ---

func (h Handler) CreateTeam(context.Context, oapi.CreateTeamRequestObject) (oapi.CreateTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) GetTeam(context.Context, oapi.GetTeamRequestObject) (oapi.GetTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) GetTeamBySlug(context.Context, oapi.GetTeamBySlugRequestObject) (oapi.GetTeamBySlugResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) GetTeamCaptainConsent(context.Context, oapi.GetTeamCaptainConsentRequestObject) (oapi.GetTeamCaptainConsentResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) UpdateTeam(context.Context, oapi.UpdateTeamRequestObject) (oapi.UpdateTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) RenameTeam(context.Context, oapi.RenameTeamRequestObject) (oapi.RenameTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) DisbandTeam(context.Context, oapi.DisbandTeamRequestObject) (oapi.DisbandTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ListCityTeams(context.Context, oapi.ListCityTeamsRequestObject) (oapi.ListCityTeamsResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ListMyTeams(context.Context, oapi.ListMyTeamsRequestObject) (oapi.ListMyTeamsResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ListMyTeamHistory(context.Context, oapi.ListMyTeamHistoryRequestObject) (oapi.ListMyTeamHistoryResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) GetTeamMembers(context.Context, oapi.GetTeamMembersRequestObject) (oapi.GetTeamMembersResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) SetTeamCaptainVisibility(context.Context, oapi.SetTeamCaptainVisibilityRequestObject) (oapi.SetTeamCaptainVisibilityResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) UpdateTeamMember(context.Context, oapi.UpdateTeamMemberRequestObject) (oapi.UpdateTeamMemberResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) RemoveTeamMember(context.Context, oapi.RemoveTeamMemberRequestObject) (oapi.RemoveTeamMemberResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) LeaveTeam(context.Context, oapi.LeaveTeamRequestObject) (oapi.LeaveTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) SetTeamViceCaptain(context.Context, oapi.SetTeamViceCaptainRequestObject) (oapi.SetTeamViceCaptainResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) IssueTeamInviteLink(context.Context, oapi.IssueTeamInviteLinkRequestObject) (oapi.IssueTeamInviteLinkResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) GetTeamInviteLink(context.Context, oapi.GetTeamInviteLinkRequestObject) (oapi.GetTeamInviteLinkResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) RevokeTeamInviteLink(context.Context, oapi.RevokeTeamInviteLinkRequestObject) (oapi.RevokeTeamInviteLinkResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) PreviewTeamInvite(context.Context, oapi.PreviewTeamInviteRequestObject) (oapi.PreviewTeamInviteResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) JoinTeamByInvite(context.Context, oapi.JoinTeamByInviteRequestObject) (oapi.JoinTeamByInviteResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) InviteToTeam(context.Context, oapi.InviteToTeamRequestObject) (oapi.InviteToTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ListTeamInvitations(context.Context, oapi.ListTeamInvitationsRequestObject) (oapi.ListTeamInvitationsResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) CancelTeamInvitation(context.Context, oapi.CancelTeamInvitationRequestObject) (oapi.CancelTeamInvitationResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ListMyTeamInvitations(context.Context, oapi.ListMyTeamInvitationsRequestObject) (oapi.ListMyTeamInvitationsResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) AcceptTeamInvitation(context.Context, oapi.AcceptTeamInvitationRequestObject) (oapi.AcceptTeamInvitationResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) DeclineTeamInvitation(context.Context, oapi.DeclineTeamInvitationRequestObject) (oapi.DeclineTeamInvitationResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) RequestToJoinTeam(context.Context, oapi.RequestToJoinTeamRequestObject) (oapi.RequestToJoinTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ListTeamJoinRequests(context.Context, oapi.ListTeamJoinRequestsRequestObject) (oapi.ListTeamJoinRequestsResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) AcceptTeamJoinRequest(context.Context, oapi.AcceptTeamJoinRequestRequestObject) (oapi.AcceptTeamJoinRequestResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) DeclineTeamJoinRequest(context.Context, oapi.DeclineTeamJoinRequestRequestObject) (oapi.DeclineTeamJoinRequestResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ListMyTeamJoinRequests(context.Context, oapi.ListMyTeamJoinRequestsRequestObject) (oapi.ListMyTeamJoinRequestsResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) WithdrawTeamJoinRequest(context.Context, oapi.WithdrawTeamJoinRequestRequestObject) (oapi.WithdrawTeamJoinRequestResponseObject, error) {
	return nil, errNotImplemented
}

// --- часть 2 (план teams-2; до него — 501) ---

func (h Handler) StartCaptaincyTransfer(context.Context, oapi.StartCaptaincyTransferRequestObject) (oapi.StartCaptaincyTransferResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) CancelCaptaincyTransfer(context.Context, oapi.CancelCaptaincyTransferRequestObject) (oapi.CancelCaptaincyTransferResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) AcceptCaptaincyTransfer(context.Context, oapi.AcceptCaptaincyTransferRequestObject) (oapi.AcceptCaptaincyTransferResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) DeclineCaptaincyTransfer(context.Context, oapi.DeclineCaptaincyTransferRequestObject) (oapi.DeclineCaptaincyTransferResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) GetTeamCaptaincy(context.Context, oapi.GetTeamCaptaincyRequestObject) (oapi.GetTeamCaptaincyResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ClaimTeamCaptaincy(context.Context, oapi.ClaimTeamCaptaincyRequestObject) (oapi.ClaimTeamCaptaincyResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) WithdrawTeamCaptaincyClaim(context.Context, oapi.WithdrawTeamCaptaincyClaimRequestObject) (oapi.WithdrawTeamCaptaincyClaimResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ResumeTeam(context.Context, oapi.ResumeTeamRequestObject) (oapi.ResumeTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) PreviewCityChange(context.Context, oapi.PreviewCityChangeRequestObject) (oapi.PreviewCityChangeResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ChangeMyCity(context.Context, oapi.ChangeMyCityRequestObject) (oapi.ChangeMyCityResponseObject, error) {
	return nil, errNotImplemented
}
