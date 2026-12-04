package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
)

// Create — новое поле на проверке (спека §3.2 п. 2). До транзакции: город (geo.City — нет или страна выключена:
// ErrCityNotFoundInput), права §3.1, правила полей (domain.ValidateNew), предел 75 км от центра, район из действующих,
// валюта страны города при цене (R4). В одной db.InTx: замок предела автора (advisory по автору) → счёт полей на
// проверке < 5, иначе ErrTooManyPending → INSERT (pending, version 1) → событие pitches.submitted → чтение карточки.
func (a *App) Create(ctx context.Context, p *auth.Principal, in CreateInput, locale string) (Pitch, error) {
	city, err := a.d.Geo.City(ctx, in.CityID, locale)
	if err != nil {
		if errors.Is(err, geo.ErrCityNotFound) {
			return Pitch{}, ErrCityNotFoundInput
		}
		return Pitch{}, fmt.Errorf("pitches: город: %w", err)
	}
	if err := checkCaptain(p, in.CityID); err != nil {
		return Pitch{}, err
	}
	f, fe := domain.ValidateNew(in.Fields)
	if fe != nil {
		return Pitch{}, fe
	}
	if err := checkPlace(&city, f, true, f.DistrictID != nil); err != nil {
		return Pitch{}, err
	}
	pitchID := id.New()
	var s snapshot
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		if err := q.LockPendingQuota(ctx, p.UserID); err != nil {
			return fmt.Errorf("pitches: замок предела: %w", err)
		}
		n, err := q.CountPending(ctx, p.UserID)
		if err != nil {
			return fmt.Errorf("pitches: счёт полей на проверке: %w", err)
		}
		if n >= domain.MaxPendingPerAuthor {
			return ErrTooManyPending
		}
		if err := q.InsertPitch(ctx, insertParams(pitchID, in.CityID, p.UserID, f, currencyFor(&city, f), a.d.Clock.Now())); err != nil {
			return fmt.Errorf("pitches: запись поля: %w", err)
		}
		if _, err := events.Publish(ctx, Submitted(PitchRef{ID: pitchID, CityID: in.CityID, Version: 1}, p.UserID)); err != nil {
			return err
		}
		row, err := readRow(ctx, tx, pitchID, p.UserID)
		if err != nil {
			return err
		}
		s, err = withPhotos(ctx, tx, row)
		return err
	})
	if err != nil {
		return Pitch{}, err
	}
	return a.assemble(ctx, p, s, &city)
}

// checkPlace — проверки, которым нужен город: точка не дальше 75 км от центра (если checkLocation), район — из
// действующих районов города (если checkDistrict и район задан).
func checkPlace(city *geo.CityDetails, f domain.Fields, checkLocation, checkDistrict bool) error {
	center := domain.Point{Lat: city.Location.Lat, Lon: city.Location.Lon}
	if checkLocation && domain.TooFar(center, f.Location) {
		return ErrTooFar
	}
	if checkDistrict && f.DistrictID != nil && !slices.ContainsFunc(city.Districts, func(d geo.District) bool {
		return d.ID == *f.DistrictID
	}) {
		return ErrDistrictNotFound
	}
	return nil
}

// currencyFor — валюта цены: страны города при цене, без цены — nil (жёсткое правило 2, R4).
func currencyFor(city *geo.CityDetails, f domain.Fields) *string {
	if f.PricePerHourMinor == nil {
		return nil
	}
	c := city.Currency
	return &c
}

func insertParams(pitchID, cityID, userID uuid.UUID, f domain.Fields, currency *string, now time.Time) pitchesdb.InsertPitchParams {
	return pitchesdb.InsertPitchParams{
		ID: pitchID, CityID: cityID, DistrictID: f.DistrictID, Name: f.Name, Address: f.Address,
		Lon: f.Location.Lon, Lat: f.Location.Lat, Surface: string(f.Surface), Kind: string(f.Kind),
		Formats: strs(f.Formats), HasLighting: f.HasLighting, HasChangingRooms: f.HasChangingRooms,
		HasParking: f.HasParking, Bookable: f.Bookable, Free: f.Free, PricePerHourMinor: f.PricePerHourMinor,
		Currency: currency, Note: f.Note, SubmittedBy: userID, Now: now,
	}
}
