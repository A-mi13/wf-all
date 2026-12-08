package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
)

// ListCityPitches — GET /v1/cities/{cityId}/pitches: опубликованные поля города (§3.6). limit 1–500 (R2) проверил
// валидатор; без параметра — 0, сервис ставит 100. Пустой после нормализации q — 400 по query.q (сервис, R7).
func (h Handler) ListCityPitches(ctx context.Context, req oapi.ListCityPitchesRequestObject) (oapi.ListCityPitchesResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	f := pitches.ListFilter{Kinds: convert[oapi.PitchKind, domain.Kind](q.Kind),
		Surfaces: convert[oapi.PitchSurface, domain.Surface](q.Surface),
		Formats:  convert[oapi.MatchFormat, domain.Format](q.Format), Free: q.Free, Q: or(q.Q, ""),
		Cursor: or(q.Cursor, ""), Limit: or(q.Limit, 0)}
	out, err := h.svc.ListCity(ctx, p, req.CityId, f, cityLocale)
	if err != nil {
		return nil, err
	}
	return oapi.ListCityPitches200JSONResponse{Body: pageOf(out),
		Headers: oapi.ListCityPitches200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// FindNearbyPitches — GET /v1/pitches/nearby: опубликованные и свои на проверке в 150 м от пина (§3.2 п. 1); точка
// проверяется до сценария (checkPoint).
func (h Handler) FindNearbyPitches(ctx context.Context, req oapi.FindNearbyPitchesRequestObject) (oapi.FindNearbyPitchesResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	q := req.Params
	if err := checkPoint(q.Lat, q.Lon); err != nil {
		return nil, err
	}
	out, err := h.svc.Nearby(ctx, p, q.CityId, domain.Point{Lat: q.Lat, Lon: q.Lon}, cityLocale)
	if err != nil {
		return nil, err
	}
	items := make([]oapi.NearbyPitch, 0, len(out))
	for _, n := range out {
		s := summaryOf(n.PitchSummary)
		items = append(items, oapi.NearbyPitch{Id: s.Id, Name: s.Name, District: s.District, Location: s.Location,
			Surface: s.Surface, Kind: s.Kind, Formats: s.Formats, Free: s.Free, PricePerHourMinor: s.PricePerHourMinor,
			Currency: s.Currency, Cover: s.Cover, Status: s.Status, Rejection: s.Rejection, DistanceM: n.DistanceM})
	}
	return oapi.FindNearbyPitches200JSONResponse{Body: oapi.NearbyPitchList{Items: items},
		Headers: oapi.FindNearbyPitches200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// ListMyPitches — GET /v1/me/pitches: свои поля всех статусов, новые сверху; у отклонённых — rejection.
func (h Handler) ListMyPitches(ctx context.Context, req oapi.ListMyPitchesRequestObject) (oapi.ListMyPitchesResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.ListMine(ctx, p.UserID, or(req.Params.Cursor, ""), or(req.Params.Limit, 0), cityLocale)
	if err != nil {
		return nil, err
	}
	return oapi.ListMyPitches200JSONResponse{Body: pageOf(out),
		Headers: oapi.ListMyPitches200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

func pageOf(pg pitches.SummaryPage) oapi.PitchPage {
	items := make([]oapi.PitchSummary, 0, len(pg.Items))
	for _, s := range pg.Items {
		items = append(items, summaryOf(s))
	}
	return oapi.PitchPage{Items: items, NextCursor: pg.NextCursor}
}

// summaryOf — схема PitchSummary.
func summaryOf(x pitches.PitchSummary) oapi.PitchSummary {
	var cover *oapi.MediaImage
	if x.Cover != nil {
		img := imageOf(*x.Cover)
		cover = &img
	}
	return oapi.PitchSummary{Id: x.ID, Name: x.Name, District: districtOf(x.District), Location: locationOf(x.Location),
		Surface: oapi.PitchSurface(x.Surface), Kind: oapi.PitchKind(x.Kind), Formats: formatsOf(x.Formats),
		Free: x.Free, PricePerHourMinor: x.PricePerHourMinor, Currency: x.Currency, Cover: cover,
		Status: oapi.PitchStatus(x.Status), Rejection: rejectionOf(x.Rejection)}
}

// convert — значения фильтра query (строковые перечисления контракта) в типы домена; нет параметра — nil.
func convert[From, To ~string](in *[]From) []To {
	if in == nil {
		return nil
	}
	out := make([]To, 0, len(*in))
	for _, v := range *in {
		out = append(out, To(v))
	}
	return out
}
