// Package httpapi — публичные ручки модуля matches (тег matches контракта public, спека matches §6.2). Handler встраивается в
// internal/httpapi/public.Server: тег операции = модуль-реализатор (apitest.TagViolations).
//
// План matches 1, Task 1а (контракт до кода): нулевое значение Handler — каждая операция отвечает 501
// http.not_implemented. Ручки этапа 1 на сервисе matches — Task 11а; операции планов matches-2 и matches-3 остаются 501
// до своих планов (в контракте они помечены «Ещё не построено»).
package httpapi

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/httpx"
)

// Handler — ручки matches. Нулевое значение — заглушка: каждая операция отвечает 501.
type Handler struct{}

// errNotImplemented — ответ нулевого Handler.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// --- этап 1 (до Task 11а — 501) ---

func (Handler) ListCityMatches(context.Context, oapi.ListCityMatchesRequestObject) (oapi.ListCityMatchesResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ListMyMatches(context.Context, oapi.ListMyMatchesRequestObject) (oapi.ListMyMatchesResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) CreateMatch(context.Context, oapi.CreateMatchRequestObject) (oapi.CreateMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) GetMatchBySlug(context.Context, oapi.GetMatchBySlugRequestObject) (oapi.GetMatchBySlugResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) GetMatch(context.Context, oapi.GetMatchRequestObject) (oapi.GetMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) UpdateMatch(context.Context, oapi.UpdateMatchRequestObject) (oapi.UpdateMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) DeleteMatchDraft(context.Context, oapi.DeleteMatchDraftRequestObject) (oapi.DeleteMatchDraftResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) GetPitchBusy(context.Context, oapi.GetPitchBusyRequestObject) (oapi.GetPitchBusyResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) PublishMatch(context.Context, oapi.PublishMatchRequestObject) (oapi.PublishMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ConfirmMatch(context.Context, oapi.ConfirmMatchRequestObject) (oapi.ConfirmMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) CancelMatch(context.Context, oapi.CancelMatchRequestObject) (oapi.CancelMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) JoinMatch(context.Context, oapi.JoinMatchRequestObject) (oapi.JoinMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) LeaveMatch(context.Context, oapi.LeaveMatchRequestObject) (oapi.LeaveMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) AcceptMatchOffer(context.Context, oapi.AcceptMatchOfferRequestObject) (oapi.AcceptMatchOfferResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) DeclineMatchOffer(context.Context, oapi.DeclineMatchOfferRequestObject) (oapi.DeclineMatchOfferResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ChangeMyMatchSlot(context.Context, oapi.ChangeMyMatchSlotRequestObject) (oapi.ChangeMyMatchSlotResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) UpdateMyMatchMarks(context.Context, oapi.UpdateMyMatchMarksRequestObject) (oapi.UpdateMyMatchMarksResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ListMatchQueue(context.Context, oapi.ListMatchQueueRequestObject) (oapi.ListMatchQueueResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ListMatchRequests(context.Context, oapi.ListMatchRequestsRequestObject) (oapi.ListMatchRequestsResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ApproveMatchRequest(context.Context, oapi.ApproveMatchRequestRequestObject) (oapi.ApproveMatchRequestResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) RejectMatchRequest(context.Context, oapi.RejectMatchRequestRequestObject) (oapi.RejectMatchRequestResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) AddMatchParticipant(context.Context, oapi.AddMatchParticipantRequestObject) (oapi.AddMatchParticipantResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) MoveMatchParticipant(context.Context, oapi.MoveMatchParticipantRequestObject) (oapi.MoveMatchParticipantResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) RemoveMatchParticipant(context.Context, oapi.RemoveMatchParticipantRequestObject) (oapi.RemoveMatchParticipantResponseObject, error) {
	return nil, errNotImplemented
}

// --- план matches-2: перенос, приглашения, вратарь по очереди ---

func (Handler) RescheduleMatch(context.Context, oapi.RescheduleMatchRequestObject) (oapi.RescheduleMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) AnswerMatchReschedule(context.Context, oapi.AnswerMatchRescheduleRequestObject) (oapi.AnswerMatchRescheduleResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) InviteToMatch(context.Context, oapi.InviteToMatchRequestObject) (oapi.InviteToMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ListMatchInvites(context.Context, oapi.ListMatchInvitesRequestObject) (oapi.ListMatchInvitesResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) InviteTeamToMatch(context.Context, oapi.InviteTeamToMatchRequestObject) (oapi.InviteTeamToMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) RevokeMatchInvite(context.Context, oapi.RevokeMatchInviteRequestObject) (oapi.RevokeMatchInviteResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) AcceptMatchInvite(context.Context, oapi.AcceptMatchInviteRequestObject) (oapi.AcceptMatchInviteResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) DeclineMatchInvite(context.Context, oapi.DeclineMatchInviteRequestObject) (oapi.DeclineMatchInviteResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) GetMatchGoalkeepers(context.Context, oapi.GetMatchGoalkeepersRequestObject) (oapi.GetMatchGoalkeepersResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) SetMatchGoalkeepers(context.Context, oapi.SetMatchGoalkeepersRequestObject) (oapi.SetMatchGoalkeepersResponseObject, error) {
	return nil, errNotImplemented
}

// --- план matches-3: соперники ---

func (Handler) ListCityChallenges(context.Context, oapi.ListCityChallengesRequestObject) (oapi.ListCityChallengesResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ListMyTeamChallenges(context.Context, oapi.ListMyTeamChallengesRequestObject) (oapi.ListMyTeamChallengesResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) CreateMatchChallenge(context.Context, oapi.CreateMatchChallengeRequestObject) (oapi.CreateMatchChallengeResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) CancelMatchChallenge(context.Context, oapi.CancelMatchChallengeRequestObject) (oapi.CancelMatchChallengeResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) AcceptMatchChallenge(context.Context, oapi.AcceptMatchChallengeRequestObject) (oapi.AcceptMatchChallengeResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) DeclineMatchChallenge(context.Context, oapi.DeclineMatchChallengeRequestObject) (oapi.DeclineMatchChallengeResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) RespondToChallenge(context.Context, oapi.RespondToChallengeRequestObject) (oapi.RespondToChallengeResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ListChallengeResponses(context.Context, oapi.ListChallengeResponsesRequestObject) (oapi.ListChallengeResponsesResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) WithdrawChallengeResponse(context.Context, oapi.WithdrawChallengeResponseRequestObject) (oapi.WithdrawChallengeResponseResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) ChooseChallengeResponse(context.Context, oapi.ChooseChallengeResponseRequestObject) (oapi.ChooseChallengeResponseResponseObject, error) {
	return nil, errNotImplemented
}

func (Handler) LeaveAsAwayTeam(context.Context, oapi.LeaveAsAwayTeamRequestObject) (oapi.LeaveAsAwayTeamResponseObject, error) {
	return nil, errNotImplemented
}
