package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/teams"
)

// Запросы «капитан пропал» (спека teams §3.12, §7.3; план teams 2, Task 9): вкладка запросов и решения модератора — одна
// db.InTx в сервисе под Idempotency-Key конвейера; капитана меняет только принятие передачи заявителем (Р52).

// ListCaptaincyClaims — GET /v1/captaincy-claims; status не прислан — открытые.
func (h *Handler) ListCaptaincyClaims(ctx context.Context, req oapi.ListCaptaincyClaimsRequestObject) (oapi.ListCaptaincyClaimsResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := teams.AdminClaimFilter{CityID: p.CityId, TeamID: p.TeamId}
	if p.Status != nil {
		f.Status = string(*p.Status)
	}
	if p.Cursor != nil {
		f.Cursor = *p.Cursor
	}
	if p.Limit != nil {
		f.Limit = *p.Limit
	}
	page, err := h.svc.ListClaims(ctx, st, f)
	if err != nil {
		return nil, err
	}
	body := oapi.AdminCaptaincyClaimPage{Items: make([]oapi.AdminCaptaincyClaim, 0, len(page.Items)),
		NextCursor: page.NextCursor}
	for _, c := range page.Items {
		body.Items = append(body.Items, adminClaim(c))
	}
	return oapi.ListCaptaincyClaims200JSONResponse{Body: body,
		Headers: oapi.ListCaptaincyClaims200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ApproveCaptaincyClaim — POST /v1/captaincy-claims/{claimId}/approve: заявителю — передача pending.
func (h *Handler) ApproveCaptaincyClaim(ctx context.Context, req oapi.ApproveCaptaincyClaimRequestObject) (oapi.ApproveCaptaincyClaimResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.svc.ApproveClaim(ctx, st, req.ClaimId)
	if err != nil {
		return nil, err
	}
	return oapi.ApproveCaptaincyClaim200JSONResponse{Body: adminClaim(c),
		Headers: oapi.ApproveCaptaincyClaim200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// RejectCaptaincyClaim — POST /v1/captaincy-claims/{claimId}/reject: отказ с кодом причины.
func (h *Handler) RejectCaptaincyClaim(ctx context.Context, req oapi.RejectCaptaincyClaimRequestObject) (oapi.RejectCaptaincyClaimResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	c, err := h.svc.RejectClaim(ctx, st, req.ClaimId, string(req.Body.ReasonCode))
	if err != nil {
		return nil, err
	}
	return oapi.RejectCaptaincyClaim200JSONResponse{Body: adminClaim(c),
		Headers: oapi.RejectCaptaincyClaim200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// adminClaim — AdminCaptaincyClaim контракта; день активности капитана сюда не приходит (Р59).
func adminClaim(c teams.AdminClaim) oapi.AdminCaptaincyClaim {
	return oapi.AdminCaptaincyClaim{Id: c.ID, TeamId: c.TeamID, TeamName: c.TeamName, CityId: c.CityID,
		Claimant: oapi.AdminCaptaincyClaimant{UserId: c.Claimant.UserID, Nickname: c.Claimant.Nickname,
			Role: oapi.TeamRole(c.Claimant.Role)},
		Basis: oapi.TeamCaptaincyClaimBasis(c.Basis), ReasonCode: oapi.TeamCaptaincyClaimReason(c.ReasonCode),
		Status: oapi.TeamCaptaincyClaimStatus(c.Status), CreatedAt: c.CreatedAt, DecidedAt: c.DecidedAt,
		DecidedByLabel: c.DecidedByLabel}
}
