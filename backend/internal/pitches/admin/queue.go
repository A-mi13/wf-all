package admin

import (
	"context"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/platform/i18n"
)

// Очередь модератора и поиск полей города (спека pitches §7.2, §7.4, §3.5.1–§3.5.2).

// ListPitchQueue — GET /v1/pitches/queue.
func (h *Handler) ListPitchQueue(ctx context.Context, req oapi.ListPitchQueueRequestObject) (oapi.ListPitchQueueResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := pitches.QueueFilter{CityID: p.CityId, Kind: enumStr(p.Kind), Flag: enumStr(p.Flag), Q: deref(p.Q),
		Cursor: deref(p.Cursor), Limit: deref(p.Limit), Locale: locale(p.AcceptLanguage)}
	pg, err := h.svc.Queue(ctx, st, f)
	if err != nil {
		return nil, err
	}
	body := oapi.PitchQueuePage{Items: make([]oapi.PitchQueueItem, 0, len(pg.Items)), NextCursor: pg.NextCursor,
		PhotosAvailable: pg.PhotosAvailable}
	for _, it := range pg.Items {
		body.Items = append(body.Items, queueItem(it))
	}
	return oapi.ListPitchQueue200JSONResponse{Body: body,
		Headers: oapi.ListPitchQueue200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// queueItem — PitchQueueItem контракта: поля другого вида — null; комментариев жалоб в схеме нет (Р36).
func queueItem(it pitches.QueueItem) oapi.PitchQueueItem {
	out := oapi.PitchQueueItem{Kind: oapi.PitchQueueKind(it.Kind), Since: it.Since,
		Pitch: oapi.PitchQueuePitch{Id: it.Pitch.ID, Name: it.Pitch.Name, CityId: it.Pitch.CityID,
			CityName: it.Pitch.CityName},
		Flags: enums[oapi.PitchQueueFlag](it.Flags), ProposalId: it.ProposalID, ReportCount: it.ReportCount}
	if it.Author != nil {
		a := author(*it.Author)
		out.Author = &a
	}
	if it.Photos != nil {
		ps := make([]oapi.PitchQueuePhoto, 0, len(it.Photos))
		for _, ph := range it.Photos {
			ps = append(ps, oapi.PitchQueuePhoto{Id: ph.ID, Image: mediaImage(ph.Image), AddedBy: author(ph.AddedBy),
				CreatedAt: ph.CreatedAt})
		}
		out.Photos = &ps
	}
	if it.Photo != nil {
		out.Photo = &oapi.PitchQueueReportedPhoto{Id: it.Photo.ID, Image: mediaImage(it.Photo.Image)}
	}
	if it.Reasons != nil {
		rs := make([]oapi.PitchQueueReason, 0, len(it.Reasons))
		for _, r := range it.Reasons {
			rs = append(rs, oapi.PitchQueueReason{Code: oapi.PitchPhotoReportReason(r.Code), Count: r.Count})
		}
		out.Reasons = &rs
	}
	return out
}

// SearchPitchesAdmin — GET /v1/pitches.
func (h *Handler) SearchPitchesAdmin(ctx context.Context, req oapi.SearchPitchesAdminRequestObject) (oapi.SearchPitchesAdminResponseObject, error) {
	st, err := h.staff(ctx)
	if err != nil {
		return nil, err
	}
	p := req.Params
	f := pitches.AdminSearch{CityID: p.CityId, Q: deref(p.Q), Cursor: deref(p.Cursor), Limit: deref(p.Limit)}
	if p.Status != nil {
		f.Statuses = enums[domain.Status](*p.Status)
	}
	pg, err := h.svc.Search(ctx, st, f)
	if err != nil {
		return nil, err
	}
	body := oapi.AdminPitchPage{Items: make([]oapi.AdminPitchSummary, 0, len(pg.Items)), NextCursor: pg.NextCursor}
	for _, s := range pg.Items {
		body.Items = append(body.Items, oapi.AdminPitchSummary{Id: s.ID, Name: s.Name, Address: s.Address,
			CityId: s.CityID, Status: oapi.PitchStatus(s.Status),
			Location: oapi.PitchLocation{Lat: s.Location.Lat, Lon: s.Location.Lon}, Version: s.Version})
	}
	return oapi.SearchPitchesAdmin200JSONResponse{Body: body,
		Headers: oapi.SearchPitchesAdmin200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// author — PitchAuthor контракта: у удалённого ник null.
func author(a pitches.Author) oapi.PitchAuthor {
	return oapi.PitchAuthor{UserId: a.UserID, Nickname: a.Nickname, Deleted: a.Deleted}
}

// mediaImage — MediaImage контракта (у публичного варианта — адрес; причина отказа — только у rejected).
func mediaImage(img media.Image) oapi.MediaImage {
	out := oapi.MediaImage{Id: img.ID, State: oapi.MediaImageState(img.State)}
	if img.RejectCode != "" {
		rc := oapi.MediaImageRejectCode(img.RejectCode)
		out.RejectCode = &rc
	}
	out.Variants = make(map[string]mediaVariant, len(img.Variants))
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

// mediaVariant — элемент MediaImage.variants (анонимная структура сгенерированного типа: псевдоним держит тот же тип,
// расхождение с генерацией — ошибка компиляции).
type mediaVariant = struct {
	ContentType string  `json:"content_type"`
	Height      int     `json:"height"`
	Url         *string `json:"url,omitempty"` //nolint:revive // var-naming: имя поля задаёт сгенерированный тип
	Width       int     `json:"width"`
}

// locale — язык названий по Accept-Language (i18n.Negotiate); нет поддерживаемого — "" (язык страны).
func locale(header *string) string {
	if header == nil {
		return ""
	}
	l, _ := i18n.Negotiate(*header, i18n.Supported)
	return l
}

// enums — срез значений одного строкового типа в другой (пустой — [], не null).
func enums[T ~string, S ~string](vs []S) []T {
	out := make([]T, 0, len(vs))
	for _, v := range vs {
		out = append(out, T(v))
	}
	return out
}

// enumStr — значение перечисления контракта строкой (nil — без фильтра).
func enumStr[S ~string](v *S) *string {
	if v == nil {
		return nil
	}
	s := string(*v)
	return &s
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
