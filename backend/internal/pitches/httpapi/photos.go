package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
)

// StartPitchPhotoUpload — POST /v1/pitches/{pitchId}/photos/uploads: билет загрузки фото (§3.5). Коды media (503
// media.unavailable в режиме none, тип, размер, квоты) — как отдал сервис.
func (h Handler) StartPitchPhotoUpload(ctx context.Context, req oapi.StartPitchPhotoUploadRequestObject) (oapi.StartPitchPhotoUploadResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	t, err := h.svc.StartPhotoUpload(ctx, p, req.PitchId,
		media.Declared{ContentType: req.Body.ContentType, Bytes: req.Body.Bytes})
	if err != nil {
		return nil, err
	}
	return oapi.StartPitchPhotoUpload201JSONResponse{Body: oapi.UploadTicket{UploadId: t.UploadID,
		Method: oapi.UploadTicketMethod(t.Method), Url: t.URL, Headers: orEmpty(t.Headers), Fields: orEmpty(t.Fields),
		ExpiresAt: t.ExpiresAt.UTC(), CompleteBefore: t.CompleteBefore.UTC(), MaxBytes: t.MaxBytes,
		AcceptedTypes: t.AcceptedTypes},
		Headers: oapi.StartPitchPhotoUpload201ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// AttachPitchPhoto — POST /v1/pitches/{pitchId}/photos: «завершить» загрузку; ответ — карточка поля.
func (h Handler) AttachPitchPhoto(ctx context.Context, req oapi.AttachPitchPhotoRequestObject) (oapi.AttachPitchPhotoResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.AttachPhoto(ctx, p, req.PitchId, req.Body.UploadId, cityLocale)
	if err != nil {
		return nil, err
	}
	return oapi.AttachPitchPhoto200JSONResponse{Body: pitchOf(out),
		Headers: oapi.AttachPitchPhoto200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// DeletePitchPhoto — DELETE /v1/pitches/{pitchId}/photos/{photoId}: удалить своё фото; ответ — карточка поля.
func (h Handler) DeletePitchPhoto(ctx context.Context, req oapi.DeletePitchPhotoRequestObject) (oapi.DeletePitchPhotoResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.DeletePhoto(ctx, p, req.PitchId, req.PhotoId, cityLocale)
	if err != nil {
		return nil, err
	}
	return oapi.DeletePitchPhoto200JSONResponse{Body: pitchOf(out),
		Headers: oapi.DeletePitchPhoto200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// photoReportReceived — тело ответа жалобы: одно и то же при первой жалобе и повторе (§3.5.2).
var photoReportReceived = oapi.PitchPhotoReportReceived{Status: "received"}

// ReportPitchPhoto — POST /v1/pitches/{pitchId}/photos/{photoId}/reports: жалоба на фото, 202. reason_code вне
// перечисления PitchPhotoReportReason отвергает валидатор контракта (400 по body.reason_code) до сервиса.
func (h Handler) ReportPitchPhoto(ctx context.Context, req oapi.ReportPitchPhotoRequestObject) (oapi.ReportPitchPhotoResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	in := pitches.ReportInput{ReasonCode: string(req.Body.ReasonCode), Comment: or(req.Body.Comment, "")}
	if err := h.svc.ReportPhoto(ctx, p.UserID, req.PitchId, req.PhotoId, in); err != nil {
		return nil, err
	}
	return oapi.ReportPitchPhoto202JSONResponse{Body: photoReportReceived,
		Headers: oapi.ReportPitchPhoto202ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// mediaVariant — элемент MediaImage.variants (анонимная структура сгенерированного типа: псевдоним держит тот же тип,
// расхождение с генерацией — ошибка компиляции).
type mediaVariant = struct {
	ContentType string  `json:"content_type"`
	Height      int     `json:"height"`
	Url         *string `json:"url,omitempty"` //nolint:revive // var-naming: имя поля задаёт сгенерированный тип
	Width       int     `json:"width"`
}

// imageOf — схема MediaImage: адрес варианта — как отдал media (у публичной цели pitch_photo он есть всегда).
func imageOf(img media.Image) oapi.MediaImage {
	out := oapi.MediaImage{Id: img.ID, State: oapi.MediaImageState(img.State),
		Variants: make(map[string]mediaVariant, len(img.Variants))}
	if img.RejectCode != "" {
		rc := oapi.MediaImageRejectCode(img.RejectCode)
		out.RejectCode = &rc
	}
	for name, v := range img.Variants {
		mv := mediaVariant{ContentType: v.ContentType, Height: v.Height, Width: v.Width}
		if v.URL != "" {
			u := v.URL
			mv.Url = &u
		}
		out.Variants[name] = mv
	}
	return out
}

// orEmpty — карта билета не nil (в JSON объект, а не null).
func orEmpty(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}
