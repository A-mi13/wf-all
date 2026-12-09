package admin

import (
	"context"
	"encoding/json"
	"fmt"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/rawbody"
	"wf/backend/internal/platform/httpx"
)

// Решения модератора по полю и предложениям (спека pitches §7.2, §3.8; план Task 9). Сотрудник — из ctx
// (auth.StaffFrom), язык названия города ответа AdminPitch — Accept-Language.

// actor — сотрудник решения и язык ответа.
func (h *Handler) actor(ctx context.Context, acceptLanguage *string) (pitches.Actor, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return pitches.Actor{}, err
	}
	return pitches.Actor{Staff: st, Locale: locale(acceptLanguage)}, nil
}

// PublishPitch — POST /v1/pitches/{pitchId}/publish.
func (h *Handler) PublishPitch(ctx context.Context, req oapi.PublishPitchRequestObject) (oapi.PublishPitchResponseObject, error) {
	a, err := h.actor(ctx, req.Params.AcceptLanguage)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.Publish(ctx, a, req.PitchId, req.Body.Version, req.Body.PhotoIds)
	if err != nil {
		return nil, err
	}
	return oapi.PublishPitch200JSONResponse{Body: adminPitch(p),
		Headers: oapi.PublishPitch200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// RejectPitch — POST /v1/pitches/{pitchId}/reject.
func (h *Handler) RejectPitch(ctx context.Context, req oapi.RejectPitchRequestObject) (oapi.RejectPitchResponseObject, error) {
	a, err := h.actor(ctx, req.Params.AcceptLanguage)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.Reject(ctx, a, req.PitchId, pitches.Decision{Version: req.Body.Version,
		ReasonCode: string(req.Body.ReasonCode), Comment: deref(req.Body.Comment)})
	if err != nil {
		return nil, err
	}
	return oapi.RejectPitch200JSONResponse{Body: adminPitch(p),
		Headers: oapi.RejectPitch200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// UpdatePitchAdmin — PATCH /v1/pitches/{pitchId}: версия — из разобранного тела, поля правки — из сырого (звено
// RawBody, R3: null очищает необязательное, отсутствующее не трогается); без звена — сбой (500).
func (h *Handler) UpdatePitchAdmin(ctx context.Context, req oapi.UpdatePitchAdminRequestObject) (oapi.UpdatePitchAdminResponseObject, error) {
	a, err := h.actor(ctx, req.Params.AcceptLanguage)
	if err != nil {
		return nil, err
	}
	raw, err := rawbody.From(ctx)
	if err != nil {
		return nil, err
	}
	patch, err := adminPatch(raw)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.Update(ctx, a, req.PitchId, req.Body.Version, patch)
	if err != nil {
		return nil, err
	}
	return oapi.UpdatePitchAdmin200JSONResponse{Body: adminPitch(p),
		Headers: oapi.UpdatePitchAdmin200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// adminPatch — тело PitchAdminUpdate без version в domain.Patch (ParsePatch не знает version и отверг бы его как
// неизвестный ключ); ошибка формы — 400 по body.<поле> (валидатор контракта обычно раньше).
func adminPatch(raw []byte) (domain.Patch, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return domain.Patch{}, httpx.NewFieldError("body", domain.RuleFormat)
	}
	delete(m, "version")
	fields, err := json.Marshal(m)
	if err != nil {
		return domain.Patch{}, fmt.Errorf("pitches: тело правки: %w", err)
	}
	p, fe := domain.ParsePatch(fields)
	if fe != nil {
		field := "body"
		if fe.Field != "" {
			field += "." + fe.Field
		}
		return domain.Patch{}, httpx.NewFieldError(field, fe.Rule)
	}
	return p, nil
}

// ClosePitch — POST /v1/pitches/{pitchId}/close.
func (h *Handler) ClosePitch(ctx context.Context, req oapi.ClosePitchRequestObject) (oapi.ClosePitchResponseObject, error) {
	a, err := h.actor(ctx, req.Params.AcceptLanguage)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.Close(ctx, a, req.PitchId, pitches.Decision{Version: req.Body.Version,
		ReasonCode: string(req.Body.ReasonCode), Comment: deref(req.Body.Comment)})
	if err != nil {
		return nil, err
	}
	return oapi.ClosePitch200JSONResponse{Body: adminPitch(p),
		Headers: oapi.ClosePitch200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// AcceptPitchEditProposal — POST /v1/pitch-edit-proposals/{proposalId}/accept.
func (h *Handler) AcceptPitchEditProposal(ctx context.Context, req oapi.AcceptPitchEditProposalRequestObject) (oapi.AcceptPitchEditProposalResponseObject, error) {
	a, err := h.actor(ctx, nil)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.AcceptProposal(ctx, a, req.ProposalId, req.Body.PitchVersion)
	if err != nil {
		return nil, err
	}
	return oapi.AcceptPitchEditProposal200JSONResponse{Body: adminProposal(p),
		Headers: oapi.AcceptPitchEditProposal200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// RejectPitchEditProposal — POST /v1/pitch-edit-proposals/{proposalId}/reject.
func (h *Handler) RejectPitchEditProposal(ctx context.Context, req oapi.RejectPitchEditProposalRequestObject) (oapi.RejectPitchEditProposalResponseObject, error) {
	a, err := h.actor(ctx, nil)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.RejectProposal(ctx, a, req.ProposalId, pitches.Reason{ReasonCode: string(req.Body.ReasonCode),
		Comment: deref(req.Body.Comment)})
	if err != nil {
		return nil, err
	}
	return oapi.RejectPitchEditProposal200JSONResponse{Body: adminProposal(p),
		Headers: oapi.RejectPitchEditProposal200ResponseHeaders{CacheControl: cachePrivate}}, nil
}
