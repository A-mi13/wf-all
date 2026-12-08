package httpapi

import (
	"context"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/rawbody"
)

// GetPitch — GET /v1/pitches/{pitchId}: карточка; не видно (§3.6) — тот же 404, что у несуществующего.
func (h Handler) GetPitch(ctx context.Context, req oapi.GetPitchRequestObject) (oapi.GetPitchResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.Get(ctx, p, req.PitchId, cityLocale)
	if err != nil {
		return nil, err
	}
	return oapi.GetPitch200JSONResponse{Body: pitchOf(out),
		Headers: oapi.GetPitch200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// CreatePitch — POST /v1/pitches: новое поле на проверке; 201 и Location карточки (Location сохраняет и повтор по
// Idempotency-Key). Умолчания тела — по схеме PitchCreate: флаги false, bookable true.
func (h Handler) CreatePitch(ctx context.Context, req oapi.CreatePitchRequestObject) (oapi.CreatePitchResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	b := req.Body
	formats := make([]domain.Format, 0, len(b.Formats))
	for _, f := range b.Formats {
		formats = append(formats, domain.Format(f))
	}
	in := pitches.CreateInput{CityID: b.CityId, Fields: domain.Fields{
		Name: b.Name, Address: b.Address, Location: domain.Point{Lat: b.Location.Lat, Lon: b.Location.Lon},
		DistrictID: b.DistrictId, Surface: domain.Surface(b.Surface), Kind: domain.Kind(b.Kind), Formats: formats,
		HasLighting: or(b.HasLighting, false), HasChangingRooms: or(b.HasChangingRooms, false),
		HasParking: or(b.HasParking, false), Bookable: or(b.Bookable, true), Free: or(b.Free, false),
		PricePerHourMinor: b.PricePerHourMinor, Note: b.Note,
	}}
	out, err := h.svc.Create(ctx, p, in, cityLocale)
	if err != nil {
		return nil, err
	}
	return oapi.CreatePitch201JSONResponse{Body: pitchOf(out), Headers: oapi.CreatePitch201ResponseHeaders{
		CacheControl: cachePrivate, Location: "/v1/pitches/" + out.ID.String()}}, nil
}

// UpdateMyPendingPitch — PATCH /v1/pitches/{pitchId}: правка своего поля на проверке; тело — из ctx (RawBody, R3):
// null очищает необязательное, отсутствующее поле не трогается.
func (h Handler) UpdateMyPendingPitch(ctx context.Context, req oapi.UpdateMyPendingPitchRequestObject) (oapi.UpdateMyPendingPitchResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := rawbody.From(ctx)
	if err != nil {
		return nil, err
	}
	patch, err := patchOf(raw, "body")
	if err != nil {
		return nil, err
	}
	out, err := h.svc.UpdatePending(ctx, p, req.PitchId, patch, cityLocale)
	if err != nil {
		return nil, err
	}
	return oapi.UpdateMyPendingPitch200JSONResponse{Body: pitchOf(out),
		Headers: oapi.UpdateMyPendingPitch200ResponseHeaders{CacheControl: cachePrivate}}, nil
}

// pitchOf — схема Pitch; срезы — не nil (в JSON массив, а не null).
func pitchOf(x pitches.Pitch) oapi.Pitch {
	shoes := make([]oapi.ShoeClass, 0, len(x.Shoes))
	for _, s := range x.Shoes {
		shoes = append(shoes, oapi.ShoeClass(s))
	}
	photos := make([]oapi.PitchPhoto, 0, len(x.Photos))
	for _, ph := range x.Photos {
		photos = append(photos, oapi.PitchPhoto{Id: ph.ID, Image: imageOf(ph.Image), AddedByMe: ph.AddedByMe})
	}
	return oapi.Pitch{
		Id: x.ID, CityId: x.CityID, District: districtOf(x.District), Name: x.Name, Address: x.Address,
		Location: locationOf(x.Location), Surface: oapi.PitchSurface(x.Surface), Kind: oapi.PitchKind(x.Kind),
		Formats: formatsOf(x.Formats), HasLighting: x.HasLighting, HasChangingRooms: x.HasChangingRooms,
		HasParking: x.HasParking, Bookable: x.Bookable, Free: x.Free, PricePerHourMinor: x.PricePerHourMinor,
		Currency: x.Currency, Note: x.Note, Shoes: shoes, Photos: photos, Status: oapi.PitchStatus(x.Status),
		MergedIntoId: x.MergedIntoID, Rejection: rejectionOf(x.Rejection), AddedByMe: x.AddedByMe,
		CanProposeEdit: x.CanProposeEdit, CanAddPhoto: x.CanAddPhoto, Version: x.Version, CreatedAt: x.CreatedAt.UTC(),
	}
}

func districtOf(d *pitches.District) *oapi.PitchDistrict {
	if d == nil {
		return nil
	}
	return &oapi.PitchDistrict{Id: d.ID, Name: d.Name}
}

func rejectionOf(r *pitches.Rejection) *oapi.PitchRejection {
	if r == nil {
		return nil
	}
	return &oapi.PitchRejection{Code: oapi.PitchRejectionCode(r.Code), Comment: r.Comment}
}

func locationOf(p domain.Point) oapi.PitchLocation { return oapi.PitchLocation{Lat: p.Lat, Lon: p.Lon} }

func formatsOf(fs []domain.Format) []oapi.MatchFormat {
	out := make([]oapi.MatchFormat, 0, len(fs))
	for _, f := range fs {
		out = append(out, oapi.MatchFormat(f))
	}
	return out
}

// or — значение необязательного поля тела или умолчание схемы.
func or[T any](v *T, def T) T {
	if v == nil {
		return def
	}
	return *v
}
