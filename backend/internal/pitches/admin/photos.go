package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
)

// Решения модератора по фото и жалобам (спека pitches §3.5, §3.5.1, §3.5.2; план Task 9): ответ — AdminPitch после
// решения.

// TakeDownPitchPhoto — POST /v1/pitches/{pitchId}/photos/{photoId}/take-down.
func (h *Handler) TakeDownPitchPhoto(ctx context.Context, req oapi.TakeDownPitchPhotoRequestObject) (oapi.TakeDownPitchPhotoResponseObject, error) {
	a, err := h.actor(ctx, req.Params.AcceptLanguage)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.TakeDownPhoto(ctx, a, req.PitchId, req.PhotoId, string(req.Body.ReasonCode))
	if err != nil {
		return nil, err
	}
	return oapi.TakeDownPitchPhoto200JSONResponse{Body: adminPitch(p),
		Headers: oapi.TakeDownPitchPhoto200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ReviewPitchPhotos — POST /v1/pitches/{pitchId}/photos/review.
func (h *Handler) ReviewPitchPhotos(ctx context.Context, req oapi.ReviewPitchPhotosRequestObject) (oapi.ReviewPitchPhotosResponseObject, error) {
	a, err := h.actor(ctx, req.Params.AcceptLanguage)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.ReviewPhotos(ctx, a, req.PitchId, req.Body.PhotoIds)
	if err != nil {
		return nil, err
	}
	return oapi.ReviewPitchPhotos200JSONResponse{Body: adminPitch(p),
		Headers: oapi.ReviewPitchPhotos200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// DismissPitchPhotoReports — POST /v1/pitches/{pitchId}/photos/{photoId}/reports/dismiss.
func (h *Handler) DismissPitchPhotoReports(ctx context.Context, req oapi.DismissPitchPhotoReportsRequestObject) (oapi.DismissPitchPhotoReportsResponseObject, error) {
	a, err := h.actor(ctx, req.Params.AcceptLanguage)
	if err != nil {
		return nil, err
	}
	p, err := h.svc.DismissReports(ctx, a, req.PitchId, req.PhotoId, req.Body.ReportedUntil)
	if err != nil {
		return nil, err
	}
	return oapi.DismissPitchPhotoReports200JSONResponse{Body: adminPitch(p),
		Headers: oapi.DismissPitchPhotoReports200ResponseHeaders{CacheControl: cachePrivate}}, nil
}
