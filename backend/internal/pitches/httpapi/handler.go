// Package httpapi — публичные ручки модуля pitches (тег pitches контракта public, спека pitches §6.2): поля города,
// «рядом с пином», карточка, своё поле на проверке, предложения правок, фото и жалобы на фото. Handler встраивается
// в internal/httpapi/public.Server: тег операции = модуль-реализатор (apitest.TagViolations).
//
// План pitches, Task 1 (контракт до кода): нулевое значение Handler — каждая операция отвечает 501
// http.not_implemented; такие операции — в pendingPitches стража TestNoStubOperations (internal/httpapi/public, R11).
// Настоящие ручки на сервисе pitches — Task 7.
package httpapi

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/pitches/internal/rawbody"
	"wf/backend/internal/platform/httpx"
)

// RawBody — звено chi-обёртки публичного API (ChiServerOptions.Middlewares, ставит public.NewHandler): сырое тело
// частичной правки поля и предложения правки — в ctx до разбора strict-сервером (R3: null ≠ нет поля).
var RawBody = rawbody.Middleware("updateMyPendingPitch", "proposePitchEdit")

// Handler — ручки pitches. Нулевое значение — заглушка: каждая операция отвечает 501.
type Handler struct{}

// errNotImplemented — ответ операции, которую этап плана ещё не реализовал.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// ListCityPitches — GET /v1/cities/{cityId}/pitches.
func (Handler) ListCityPitches(context.Context, oapi.ListCityPitchesRequestObject) (oapi.ListCityPitchesResponseObject, error) {
	return nil, errNotImplemented
}

// ListMyPitchEditProposals — GET /v1/me/pitch-edit-proposals.
func (Handler) ListMyPitchEditProposals(context.Context, oapi.ListMyPitchEditProposalsRequestObject) (oapi.ListMyPitchEditProposalsResponseObject, error) {
	return nil, errNotImplemented
}

// ListMyPitches — GET /v1/me/pitches.
func (Handler) ListMyPitches(context.Context, oapi.ListMyPitchesRequestObject) (oapi.ListMyPitchesResponseObject, error) {
	return nil, errNotImplemented
}

// WithdrawPitchEditProposal — POST /v1/pitch-edit-proposals/{proposalId}/withdraw.
func (Handler) WithdrawPitchEditProposal(context.Context, oapi.WithdrawPitchEditProposalRequestObject) (oapi.WithdrawPitchEditProposalResponseObject, error) {
	return nil, errNotImplemented
}

// CreatePitch — POST /v1/pitches.
func (Handler) CreatePitch(context.Context, oapi.CreatePitchRequestObject) (oapi.CreatePitchResponseObject, error) {
	return nil, errNotImplemented
}

// FindNearbyPitches — GET /v1/pitches/nearby.
func (Handler) FindNearbyPitches(context.Context, oapi.FindNearbyPitchesRequestObject) (oapi.FindNearbyPitchesResponseObject, error) {
	return nil, errNotImplemented
}

// GetPitch — GET /v1/pitches/{pitchId}.
func (Handler) GetPitch(context.Context, oapi.GetPitchRequestObject) (oapi.GetPitchResponseObject, error) {
	return nil, errNotImplemented
}

// UpdateMyPendingPitch — PATCH /v1/pitches/{pitchId}.
func (Handler) UpdateMyPendingPitch(context.Context, oapi.UpdateMyPendingPitchRequestObject) (oapi.UpdateMyPendingPitchResponseObject, error) {
	return nil, errNotImplemented
}

// ProposePitchEdit — POST /v1/pitches/{pitchId}/edit-proposals.
func (Handler) ProposePitchEdit(context.Context, oapi.ProposePitchEditRequestObject) (oapi.ProposePitchEditResponseObject, error) {
	return nil, errNotImplemented
}

// AttachPitchPhoto — POST /v1/pitches/{pitchId}/photos.
func (Handler) AttachPitchPhoto(context.Context, oapi.AttachPitchPhotoRequestObject) (oapi.AttachPitchPhotoResponseObject, error) {
	return nil, errNotImplemented
}

// StartPitchPhotoUpload — POST /v1/pitches/{pitchId}/photos/uploads.
func (Handler) StartPitchPhotoUpload(context.Context, oapi.StartPitchPhotoUploadRequestObject) (oapi.StartPitchPhotoUploadResponseObject, error) {
	return nil, errNotImplemented
}

// DeletePitchPhoto — DELETE /v1/pitches/{pitchId}/photos/{photoId}.
func (Handler) DeletePitchPhoto(context.Context, oapi.DeletePitchPhotoRequestObject) (oapi.DeletePitchPhotoResponseObject, error) {
	return nil, errNotImplemented
}

// ReportPitchPhoto — POST /v1/pitches/{pitchId}/photos/{photoId}/reports.
func (Handler) ReportPitchPhoto(context.Context, oapi.ReportPitchPhotoRequestObject) (oapi.ReportPitchPhotoResponseObject, error) {
	return nil, errNotImplemented
}
