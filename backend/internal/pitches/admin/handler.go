// Package admin — ручки модуля pitches в админке (тег pitches контракта admin, спека pitches §7.2): очередь, поиск,
// карточка поля и предложения, решения модератора, слияние вдвоём, решения по фото и жалобам. Handler встраивается в
// internal/httpapi/admin.Server указателем: тег операции = модуль-реализатор (apitest.TagViolations).
//
// План pitches, Task 1 (контракт до кода): нулевое значение Handler — каждая операция отвечает 501
// http.not_implemented; такие операции — в pendingPitches стража TestNoStubOperations (internal/httpapi/admin, R11).
// Настоящие ручки на pitches.AdminService (New) — Task 8–10: чтения (очередь, поиск, карточка, предложение, жалобы на
// фото) — queue.go и read.go; решения — пока заглушки ниже.
package admin

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/rawbody"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
)

// RawBody — звено chi-обёртки admin-api (ChiServerOptions.Middlewares, ставит admin.NewHandler): сырое тело правки поля
// модератором — в ctx до разбора strict-сервером (R3: null ≠ нет поля).
var RawBody = rawbody.Middleware("updatePitchAdmin")

// Handler — админские ручки pitches. Нулевое значение — заглушка: каждая операция отвечает 501 (тесты конвейера);
// собранный New — на pitches.AdminService.
type Handler struct{ svc pitches.AdminService }

// New — ручки на админском сервисе pitches (cmd/admin-api: pitches.NewAdmin на пуле admin); nil — заглушка (501).
func New(svc pitches.AdminService) *Handler { return &Handler{svc: svc} }

// cachePrivate — ответы зависят от сотрудника и его прав (контракт: CachePrivate).
const cachePrivate = "private, no-store"

var (
	// errNotImplemented — ответ операции, которую этап плана ещё не реализовал.
	errNotImplemented  = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)
	errUnauthenticated = httpx.NewError(http.StatusUnauthorized, httpx.CodeUnauthenticated)
)

// ready — собран ли хендлер (нулевой — 501).
func (h *Handler) ready() bool { return h != nil && h.svc != nil }

// staff — сотрудник запроса собранного хендлера: нулевой хендлер — 501, сотрудника нет (конвейер ставит его до
// хендлера) — 401.
func (h *Handler) staff(ctx context.Context) (*auth.Staff, error) {
	if !h.ready() {
		return nil, errNotImplemented
	}
	st, ok := auth.StaffFrom(ctx)
	if !ok || st == nil {
		return nil, errUnauthenticated
	}
	return st, nil
}

// AcceptPitchEditProposal — POST /v1/pitch-edit-proposals/{proposalId}/accept.
func (*Handler) AcceptPitchEditProposal(context.Context, oapi.AcceptPitchEditProposalRequestObject) (oapi.AcceptPitchEditProposalResponseObject, error) {
	return nil, errNotImplemented
}

// RejectPitchEditProposal — POST /v1/pitch-edit-proposals/{proposalId}/reject.
func (*Handler) RejectPitchEditProposal(context.Context, oapi.RejectPitchEditProposalRequestObject) (oapi.RejectPitchEditProposalResponseObject, error) {
	return nil, errNotImplemented
}

// UpdatePitchAdmin — PATCH /v1/pitches/{pitchId}.
func (*Handler) UpdatePitchAdmin(context.Context, oapi.UpdatePitchAdminRequestObject) (oapi.UpdatePitchAdminResponseObject, error) {
	return nil, errNotImplemented
}

// ClosePitch — POST /v1/pitches/{pitchId}/close.
func (*Handler) ClosePitch(context.Context, oapi.ClosePitchRequestObject) (oapi.ClosePitchResponseObject, error) {
	return nil, errNotImplemented
}

// MergePitch — POST /v1/pitches/{pitchId}/merge.
func (*Handler) MergePitch(context.Context, oapi.MergePitchRequestObject) (oapi.MergePitchResponseObject, error) {
	return nil, errNotImplemented
}

// ReviewPitchPhotos — POST /v1/pitches/{pitchId}/photos/review.
func (*Handler) ReviewPitchPhotos(context.Context, oapi.ReviewPitchPhotosRequestObject) (oapi.ReviewPitchPhotosResponseObject, error) {
	return nil, errNotImplemented
}

// DismissPitchPhotoReports — POST /v1/pitches/{pitchId}/photos/{photoId}/reports/dismiss.
func (*Handler) DismissPitchPhotoReports(context.Context, oapi.DismissPitchPhotoReportsRequestObject) (oapi.DismissPitchPhotoReportsResponseObject, error) {
	return nil, errNotImplemented
}

// TakeDownPitchPhoto — POST /v1/pitches/{pitchId}/photos/{photoId}/take-down.
func (*Handler) TakeDownPitchPhoto(context.Context, oapi.TakeDownPitchPhotoRequestObject) (oapi.TakeDownPitchPhotoResponseObject, error) {
	return nil, errNotImplemented
}

// PublishPitch — POST /v1/pitches/{pitchId}/publish.
func (*Handler) PublishPitch(context.Context, oapi.PublishPitchRequestObject) (oapi.PublishPitchResponseObject, error) {
	return nil, errNotImplemented
}

// RejectPitch — POST /v1/pitches/{pitchId}/reject.
func (*Handler) RejectPitch(context.Context, oapi.RejectPitchRequestObject) (oapi.RejectPitchResponseObject, error) {
	return nil, errNotImplemented
}
