package admin

import (
	"context"
	"time"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/players"
	"wf/backend/internal/players/internal/domain"
)

// Очистка свободного текста профиля (спека players §7.2, clearPlayerProfileFields): одна db.InTx сценария под
// Idempotency-Key; актор — снимок сессии (id учётки и версия) для сверки связи «сотрудник → игрок» и версии под замком.

// ClearPlayerProfileFields — POST /v1/players/profiles/{userId}/clear-fields.
func (h *Handler) ClearPlayerProfileFields(ctx context.Context, req oapi.ClearPlayerProfileFieldsRequestObject) (oapi.ClearPlayerProfileFieldsResponseObject, error) {
	if !h.ready() {
		return nil, errNotImplemented
	}
	st, err := staffOf(ctx)
	if err != nil {
		return nil, err
	}
	if req.Body == nil {
		return nil, errNoBody
	}
	in := players.ClearInput{Fields: make([]domain.PublicField, 0, len(req.Body.Fields)),
		ReasonCode: string(req.Body.ReasonCode)}
	for _, f := range req.Body.Fields {
		in.Fields = append(in.Fields, domain.PublicField(f))
	}
	if req.Body.Comment != nil {
		in.Comment = *req.Body.Comment
	}
	p, err := h.svc.ClearFields(ctx, players.Actor{StaffID: st.StaffID, Version: st.Version}, req.UserId, in)
	if err != nil {
		return nil, err
	}
	return oapi.ClearPlayerProfileFields200JSONResponse(adminProfile(p)), nil
}

// utc — момент в UTC (nil — null).
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
