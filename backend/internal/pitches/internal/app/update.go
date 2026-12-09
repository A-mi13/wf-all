package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
)

// UpdatePending — правка своего поля на проверке (спека §3.2 п. 4). До транзакции: город своего поля (не автор или
// нет поля — ErrNotFound) и geo.City. В одной db.InTx: замок своего поля отдельным оператором (§3.13) → чтение → не
// pending — ErrNotPending → санкция captain — ErrRestricted → domain.Merge → проверки, которым нужен город, только для
// присланного: 75 км — если точка изменилась, район — если прислан значением (архивный и чужой — ErrDistrictNotFound;
// клиент архивного id не видит: карточка отдаёт district = null), валюта — при изменении цены (новая цена — валюта
// страны города сейчас, без цены — null; иначе прежняя, R4) → запись с version + 1 → pitches.changed {fields, author}.
// Ничего не изменилось — без записи и события. Город поля не виден (страна выключена), а проверке он нужен —
// ErrNotFound.
func (a *App) UpdatePending(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, patch domain.Patch,
	locale string,
) (Pitch, error) {
	cityID, err := pitchesdb.New(a.d.DB).AuthorPitchCity(ctx,
		pitchesdb.AuthorPitchCityParams{ID: pitchID, UserID: p.UserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return Pitch{}, ErrNotFound
	}
	if err != nil {
		return Pitch{}, fmt.Errorf("pitches: своё поле: %w", err)
	}
	city, err := a.cityOf(ctx, cityID, locale)
	if err != nil {
		return Pitch{}, err
	}
	var s snapshot
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		_, err := q.LockAuthorPitch(ctx, pitchesdb.LockAuthorPitchParams{ID: pitchID, UserID: p.UserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("pitches: замок поля: %w", err)
		}
		row, err := readRow(ctx, tx, pitchID, p.UserID)
		if err != nil {
			return err
		}
		if domain.Status(row.Status) != domain.StatusPending {
			return ErrNotPending
		}
		if p.Restricted(RestrictionCaptain) {
			return ErrRestricted
		}
		next, changed, currency, err := mergeChecked(row, patch, city)
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			version, err := q.UpdatePitchFields(ctx, updateParams(pitchID, next, currency, a))
			if err != nil {
				return fmt.Errorf("pitches: запись поля: %w", err)
			}
			if _, err := events.Publish(ctx, Changed(PitchRef{ID: pitchID, CityID: cityID, Version: version},
				changed, SourceAuthor)); err != nil {
				return err
			}
			if row, err = readRow(ctx, tx, pitchID, p.UserID); err != nil {
				return err
			}
		}
		s, err = withPhotos(ctx, tx, row)
		return err
	})
	if err != nil {
		return Pitch{}, err
	}
	return a.assemble(ctx, p, s, city)
}

// mergeChecked — patch поверх сохранённых полей строки (domain.Merge, правила §3.3 на слитом) и проверки, которым
// нужен город, только для присланного: 75 км — если точка изменилась, район — если прислан значением, валюта — при
// изменении цены (новая цена — валюта страны города сейчас, без цены — nil; иначе прежняя, R4). Город не виден (nil),
// а проверке он нужен, — ErrNotFound. Общая для правки автора, правки модератора и принятия предложения.
func mergeChecked(row pitchesdb.ReadPitchRow, patch domain.Patch, city *geo.CityDetails) (domain.Fields, []string,
	*string, error,
) {
	next, changed, fe := domain.Merge(fieldsOf(row), patch)
	if fe != nil {
		return domain.Fields{}, nil, nil, fe
	}
	locChanged := slices.Contains(changed, domain.NameLocation)
	districtSent := patch.DistrictID.Set && !patch.DistrictID.Null
	priceChanged := slices.Contains(changed, domain.NamePricePerHour)
	if city == nil && (locChanged || districtSent || priceChanged && next.PricePerHourMinor != nil) {
		return domain.Fields{}, nil, nil, ErrNotFound
	}
	if city != nil {
		if err := checkPlace(city, next, locChanged, districtSent); err != nil {
			return domain.Fields{}, nil, nil, err
		}
	}
	currency := row.Currency
	if priceChanged {
		currency = nil
		if next.PricePerHourMinor != nil {
			currency = currencyFor(city, next)
		}
	}
	return next, changed, currency, nil
}

// fieldsOf — сохранённые поля строки в форме домена.
func fieldsOf(r pitchesdb.ReadPitchRow) domain.Fields {
	return domain.Fields{
		Name: r.Name, Address: r.Address, Location: domain.Point{Lat: r.Lat, Lon: r.Lon}, DistrictID: r.DistrictID,
		Surface: domain.Surface(r.Surface), Kind: domain.Kind(r.Kind), Formats: formatsOf(r.Formats),
		HasLighting: r.HasLighting, HasChangingRooms: r.HasChangingRooms, HasParking: r.HasParking,
		Bookable: r.Bookable, Free: r.Free, PricePerHourMinor: r.PricePerHourMinor, Note: r.Note,
	}
}

func updateParams(pitchID uuid.UUID, f domain.Fields, currency *string, a *App) pitchesdb.UpdatePitchFieldsParams {
	return pitchesdb.UpdatePitchFieldsParams{
		DistrictID: f.DistrictID, Name: f.Name, Address: f.Address, Lon: f.Location.Lon, Lat: f.Location.Lat,
		Surface: string(f.Surface), Kind: string(f.Kind), Formats: strs(f.Formats), HasLighting: f.HasLighting,
		HasChangingRooms: f.HasChangingRooms, HasParking: f.HasParking, Bookable: f.Bookable, Free: f.Free,
		PricePerHourMinor: f.PricePerHourMinor, Currency: currency, Note: f.Note, Now: a.d.Clock.Now(), ID: pitchID,
	}
}
