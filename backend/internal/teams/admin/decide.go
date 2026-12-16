package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
)

// Решения модератора о команде (спека teams §7.2, П9, Р8): одна db.InTx в сервисе под Idempotency-Key конвейера; ответ
// — карточка сотрудника.

// ClearTeamDescription — POST /v1/teams/{teamId}/clear-description.
func (h *Handler) ClearTeamDescription(ctx context.Context, req oapi.ClearTeamDescriptionRequestObject) (oapi.ClearTeamDescriptionResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.svc.ClearDescription(ctx, st, req.TeamId, string(req.Body.ReasonCode), req.Body.Version)
	if err != nil {
		return nil, err
	}
	return oapi.ClearTeamDescription200JSONResponse{Body: adminTeam(t),
		Headers: oapi.ClearTeamDescription200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ForceRenameTeam — POST /v1/teams/{teamId}/force-rename.
func (h *Handler) ForceRenameTeam(ctx context.Context, req oapi.ForceRenameTeamRequestObject) (oapi.ForceRenameTeamResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.svc.ForceRename(ctx, st, req.TeamId, req.Body.Name, string(req.Body.ReasonCode), req.Body.Version)
	if err != nil {
		return nil, err
	}
	return oapi.ForceRenameTeam200JSONResponse{Body: adminTeam(t),
		Headers: oapi.ForceRenameTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ArchiveTeam — POST /v1/teams/{teamId}/archive.
func (h *Handler) ArchiveTeam(ctx context.Context, req oapi.ArchiveTeamRequestObject) (oapi.ArchiveTeamResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.svc.Archive(ctx, st, req.TeamId, string(req.Body.ReasonCode), req.Body.Version)
	if err != nil {
		return nil, err
	}
	return oapi.ArchiveTeam200JSONResponse{Body: adminTeam(t),
		Headers: oapi.ArchiveTeam200ResponseHeaders{CacheControl: cachePrivate}}, nil
}
