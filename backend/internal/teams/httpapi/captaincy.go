package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/teams"
)

// StartCaptaincyTransfer — POST /v1/teams/{teamId}/captaincy-transfers: капитан предлагает капитанство члену состава;
// 201 — передача pending.
func (h Handler) StartCaptaincyTransfer(ctx context.Context, req oapi.StartCaptaincyTransferRequestObject) (oapi.StartCaptaincyTransferResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.StartTransfer(ctx, p.UserID, req.TeamId, req.Body.ToUserId)
	if err != nil {
		return nil, err
	}
	return oapi.StartCaptaincyTransfer201JSONResponse{Body: transferOf(out),
		Headers: oapi.StartCaptaincyTransfer201ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// CancelCaptaincyTransfer — POST /v1/captaincy-transfers/{transferId}/cancel: капитан отменяет открытую передачу.
func (h Handler) CancelCaptaincyTransfer(ctx context.Context, req oapi.CancelCaptaincyTransferRequestObject) (oapi.CancelCaptaincyTransferResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.CancelTransfer(ctx, p.UserID, req.TransferId)
	if err != nil {
		return nil, err
	}
	return oapi.CancelCaptaincyTransfer200JSONResponse{Body: transferOf(out),
		Headers: oapi.CancelCaptaincyTransfer200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// AcceptCaptaincyTransfer — POST /v1/captaincy-transfers/{transferId}/accept: допуск есть — accepted, нет —
// awaiting_permit и заявка «принимает команду»; captain_visibility не прислан — nil (решает сервис).
func (h Handler) AcceptCaptaincyTransfer(ctx context.Context, req oapi.AcceptCaptaincyTransferRequestObject) (oapi.AcceptCaptaincyTransferResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.AcceptTransfer(ctx, p.UserID, req.TransferId, visibilityIn(req.Body.CaptainVisibility), countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.AcceptCaptaincyTransfer200JSONResponse{Body: transferOf(out),
		Headers: oapi.AcceptCaptaincyTransfer200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// DeclineCaptaincyTransfer — POST /v1/captaincy-transfers/{transferId}/decline: принимающий отказывается.
func (h Handler) DeclineCaptaincyTransfer(ctx context.Context, req oapi.DeclineCaptaincyTransferRequestObject) (oapi.DeclineCaptaincyTransferResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.DeclineTransfer(ctx, p.UserID, req.TransferId)
	if err != nil {
		return nil, err
	}
	return oapi.DeclineCaptaincyTransfer200JSONResponse{Body: transferOf(out),
		Headers: oapi.DeclineCaptaincyTransfer200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// GetTeamCaptaincy — GET /v1/teams/{teamId}/captaincy: открытые передача и запрос команды членам состава; нет — null.
func (h Handler) GetTeamCaptaincy(ctx context.Context, req oapi.GetTeamCaptaincyRequestObject) (oapi.GetTeamCaptaincyResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Captaincy(ctx, p.UserID, req.TeamId)
	if err != nil {
		return nil, err
	}
	var body oapi.TeamCaptaincy
	if out.Transfer != nil {
		t := transferOf(*out.Transfer)
		body.Transfer = &t
	}
	if out.Claim != nil {
		c := claimOf(*out.Claim)
		body.Claim = &c
	}
	return oapi.GetTeamCaptaincy200JSONResponse{Body: body,
		Headers: oapi.GetTeamCaptaincy200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ClaimTeamCaptaincy — POST /v1/teams/{teamId}/captaincy-claims: запрос «капитан пропал» модератору; 201. Код причины
// вне перечисления отвергает валидатор контракта (400 body.reason_code).
func (h Handler) ClaimTeamCaptaincy(ctx context.Context, req oapi.ClaimTeamCaptaincyRequestObject) (oapi.ClaimTeamCaptaincyResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Claim(ctx, p.UserID, req.TeamId, teams.ClaimInput{ReasonCode: string(req.Body.ReasonCode),
		Visibility: visibilityIn(req.Body.CaptainVisibility)}, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.ClaimTeamCaptaincy201JSONResponse{Body: claimOf(out),
		Headers: oapi.ClaimTeamCaptaincy201ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// WithdrawTeamCaptaincyClaim — POST /v1/team-captaincy-claims/{claimId}/withdraw: заявитель отзывает свой запрос.
func (h Handler) WithdrawTeamCaptaincyClaim(ctx context.Context, req oapi.WithdrawTeamCaptaincyClaimRequestObject) (oapi.WithdrawTeamCaptaincyClaimResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.WithdrawClaim(ctx, p.UserID, req.ClaimId)
	if err != nil {
		return nil, err
	}
	return oapi.WithdrawTeamCaptaincyClaim200JSONResponse{Body: claimOf(out),
		Headers: oapi.WithdrawTeamCaptaincyClaim200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ResumeTeam — POST /v1/teams/{teamId}/resume: капитан снимает свою паузу captain_away; ответ — карточка.
func (h Handler) ResumeTeam(ctx context.Context, req oapi.ResumeTeamRequestObject) (oapi.ResumeTeamResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Resume(ctx, p.UserID, req.TeamId, countryLocale)
	if err != nil {
		return nil, err
	}
	return oapi.ResumeTeam200JSONResponse{Body: teamOf(out),
		Headers: oapi.ResumeTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// visibilityIn — выбор о показе ника: не прислан — nil.
func visibilityIn(v *oapi.TeamCaptainVisibility) *teams.VisibilityInput {
	if v == nil {
		return nil
	}
	return &teams.VisibilityInput{Visible: v.Visible, TextVersion: v.TextVersion}
}

func transferOf(x teams.Transfer) oapi.CaptaincyTransfer {
	return oapi.CaptaincyTransfer{Id: x.ID, TeamId: x.TeamID, FromUserId: x.FromUserID, ToUserId: x.ToUserID,
		Status: oapi.CaptaincyTransferStatus(x.Status), FailureCode: x.FailureCode, ExpiresAt: utc(x.ExpiresAt),
		CreatedAt: x.CreatedAt.UTC(), DecidedAt: utc(x.DecidedAt)}
}

func claimOf(x teams.Claim) oapi.TeamCaptaincyClaim {
	return oapi.TeamCaptaincyClaim{Id: x.ID, TeamId: x.TeamID, Basis: oapi.TeamCaptaincyClaimBasis(x.Basis),
		ReasonCode: oapi.TeamCaptaincyClaimReason(x.ReasonCode), Status: oapi.TeamCaptaincyClaimStatus(x.Status),
		CreatedAt: x.CreatedAt.UTC(), DecidedAt: utc(x.DecidedAt)}
}
