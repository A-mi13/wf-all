package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/pitches"
	"wf/backend/internal/platform/approvals"
)

// Слияние дублей вдвоём (спека pitches §3.10, план Task 10): запрос — mergePitch (202 с запросом подтверждения),
// исполнение — действие pitches.merge, которое подтверждает второй сотрудник через approveApproval.

// RegisterApprovals — действие pitches.merge в реестре подтверждений и сервис для запросов слияния. Сборка admin-api
// зовёт в wirePitches до a.validate() (R17); действие с LockActors — без хука замка акторов staff Validate откажет.
// Нулевой Handler ничего не регистрирует — его операции отвечают 501.
func (h *Handler) RegisterApprovals(r *approvals.Registry, svc *approvals.Service) {
	if !h.ready() {
		return
	}
	h.approvals = svc
	r.Register(h.svc.MergeAction())
}

// MergePitch — POST /v1/pitches/{pitchId}/merge: всегда 202 с запросом подтверждения pitches.merge (право dual
// проверил конвейер, сценарий — ещё раз). Без RegisterApprovals — 501.
func (h *Handler) MergePitch(ctx context.Context, req oapi.MergePitchRequestObject) (oapi.MergePitchResponseObject, error) {
	if h.ready() && h.approvals == nil {
		return nil, errNotImplemented
	}
	a, err := h.actor(ctx, nil)
	if err != nil {
		return nil, err
	}
	b := req.Body
	in := pitches.MergeInput{IntoID: b.IntoPitchId, SourceVersion: b.SourceVersion, TargetVersion: b.TargetVersion,
		Confirm: b.Confirm, Comment: deref(b.Comment)}
	if b.ReasonCode != nil {
		in.ReasonCode = string(*b.ReasonCode)
	}
	ap, err := h.svc.RequestMerge(ctx, a, req.PitchId, in, h.approvals, approvals.MetaFrom(ctx))
	if err != nil {
		return nil, err
	}
	out, err := oapi.ApprovalOf(ap)
	if err != nil {
		return nil, err
	}
	return oapi.MergePitch202JSONResponse{Body: oapi.ApprovalAccepted{Approval: out},
		Headers: oapi.MergePitch202ResponseHeaders{CacheControl: cachePrivate}}, nil
}
