package app

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/google/uuid"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/page"
)

// Размер страницы списка города (R2): по умолчанию 100, максимум 500 — на карту города нужны все пины.
const (
	CityListDefault = 100
	CityListMax     = 500
)

// cityListSet — набор курсора списка города (R2): поменял поля сортировки — поменяй имя и Kinds.
const cityListSet = "pitches.city(name_normalized,id)"

var cityListKinds = []page.Kind{page.KindString, page.KindUUID}

// ListCity — опубликованные поля города (спека §3.6): город не виден — ErrCityNotFound; фильтры kind, surface,
// format (хотя бы один из), free; q — подстрока name_normalized (пусто после normalize_text — ErrBadQuery, R7);
// порядок (name_normalized, id), курсор page v2.
func (a *App) ListCity(ctx context.Context, _ *auth.Principal, cityID uuid.UUID, f ListFilter, locale string) (SummaryPage, error) {
	city, err := a.visibleCity(ctx, cityID, locale)
	if err != nil {
		return SummaryPage{}, err
	}
	limit := f.Limit
	switch {
	case limit <= 0:
		limit = CityListDefault
	case limit > CityListMax:
		limit = CityListMax
	}
	params := pitchesdb.ListCityPitchesParams{CityID: cityID, Kinds: strs(f.Kinds), Surfaces: strs(f.Surfaces),
		Formats: strs(f.Formats), Free: f.Free, RowLimit: int64(limit + 1)}
	if f.Cursor != "" {
		k, err := page.DecodeKeyset(f.Cursor, cityListSet, cityListKinds...)
		if err != nil {
			return SummaryPage{}, err
		}
		params.After, params.AfterName, params.AfterID = true, k.Values[0].(string), k.Values[1].(uuid.UUID)
	}
	q := pitchesdb.New(a.d.DB)
	if f.Q != "" {
		norm, err := q.NormalizeQuery(ctx, f.Q)
		if err != nil {
			return SummaryPage{}, fmt.Errorf("pitches: поиск: %w", err)
		}
		if norm == "" {
			return SummaryPage{}, ErrBadQuery
		}
		params.Q = &norm
	}
	rows, err := q.ListCityPitches(ctx, params)
	if err != nil {
		return SummaryPage{}, fmt.Errorf("pitches: список города: %w", err)
	}
	var next *string
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		c := page.EncodeKeyset(page.Keyset{Set: cityListSet, Values: []any{deref(last.NameNormalized), last.ID}},
			cityListKinds...)
		next = &c
	}
	covers := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		covers = append(covers, r.CoverID)
	}
	imgs, err := a.covers(ctx, covers)
	if err != nil {
		return SummaryPage{}, err
	}
	items := make([]PitchSummary, 0, len(rows))
	for _, r := range rows {
		items = append(items, PitchSummary{ID: r.ID, Name: r.Name, District: districtOf(city, r.DistrictID),
			Location: domain.Point{Lat: r.Lat, Lon: r.Lon}, Surface: domain.Surface(r.Surface),
			Kind: domain.Kind(r.Kind), Formats: formatsOf(r.Formats), Free: r.Free,
			PricePerHourMinor: r.PricePerHourMinor, Currency: r.Currency, Cover: cover(imgs, r.CoverID),
			Status: domain.Status(r.Status)})
	}
	return SummaryPage{Items: items, NextCursor: next}, nil
}

// Nearby — поля в радиусе пина (спека §3.2 п. 1, DuplicateRadiusM): опубликованные и свои на проверке, по расстоянию;
// город не виден — ErrCityNotFound. Точку игрока сервер не хранит и не пишет в журнал.
func (a *App) Nearby(ctx context.Context, p *auth.Principal, cityID uuid.UUID, at domain.Point, locale string) ([]NearbyPitch, error) {
	city, err := a.visibleCity(ctx, cityID, locale)
	if err != nil {
		return nil, err
	}
	rows, err := pitchesdb.New(a.d.DB).NearbyPitches(ctx, pitchesdb.NearbyPitchesParams{Lon: at.Lon, Lat: at.Lat,
		CityID: cityID, RadiusM: domain.DuplicateRadiusM, ViewerID: p.UserID})
	if err != nil {
		return nil, fmt.Errorf("pitches: рядом: %w", err)
	}
	covers := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		covers = append(covers, r.CoverID)
	}
	imgs, err := a.covers(ctx, covers)
	if err != nil {
		return nil, err
	}
	out := make([]NearbyPitch, 0, len(rows))
	for _, r := range rows {
		out = append(out, NearbyPitch{DistanceM: int(math.Round(r.DistanceM)), PitchSummary: PitchSummary{
			ID: r.ID, Name: r.Name, District: districtOf(city, r.DistrictID),
			Location: domain.Point{Lat: r.Lat, Lon: r.Lon}, Surface: domain.Surface(r.Surface),
			Kind: domain.Kind(r.Kind), Formats: formatsOf(r.Formats), Free: r.Free,
			PricePerHourMinor: r.PricePerHourMinor, Currency: r.Currency, Cover: cover(imgs, r.CoverID),
			Status: domain.Status(r.Status)}})
	}
	return out, nil
}

// ListMine — свои поля всех статусов (спека §3.6 «Мои площадки»): новые сверху, курсор page v1 (created_at, id),
// limit — page.Limit; у rejected — код и комментарий модератора. Район — из города поля (не виден — null).
func (a *App) ListMine(ctx context.Context, userID uuid.UUID, cursor string, limit int, locale string) (SummaryPage, error) {
	n := page.Limit(&limit)
	params := pitchesdb.ListMyPitchesParams{UserID: userID, RowLimit: int64(n + 1)}
	if cursor != "" {
		c, err := page.Decode(cursor)
		if err != nil {
			return SummaryPage{}, err
		}
		params.After, params.AfterAt, params.AfterID = true, c.CreatedAt, c.ID
	}
	rows, err := pitchesdb.New(a.d.DB).ListMyPitches(ctx, params)
	if err != nil {
		return SummaryPage{}, fmt.Errorf("pitches: мои площадки: %w", err)
	}
	var next *string
	if len(rows) > n {
		rows = rows[:n]
		last := rows[n-1]
		c := page.Encode(page.Cursor{CreatedAt: last.CreatedAt, ID: last.ID})
		next = &c
	}
	covers := make([]uuid.UUID, 0, len(rows))
	cities := map[uuid.UUID]*geo.CityDetails{}
	for _, r := range rows {
		covers = append(covers, r.CoverID)
		if _, ok := cities[r.CityID]; !ok {
			c, err := a.cityOf(ctx, r.CityID, locale)
			if err != nil {
				return SummaryPage{}, err
			}
			cities[r.CityID] = c
		}
	}
	imgs, err := a.covers(ctx, covers)
	if err != nil {
		return SummaryPage{}, err
	}
	items := make([]PitchSummary, 0, len(rows))
	for _, r := range rows {
		s := PitchSummary{ID: r.ID, Name: r.Name, District: districtOf(cities[r.CityID], r.DistrictID),
			Location: domain.Point{Lat: r.Lat, Lon: r.Lon}, Surface: domain.Surface(r.Surface),
			Kind: domain.Kind(r.Kind), Formats: formatsOf(r.Formats), Free: r.Free,
			PricePerHourMinor: r.PricePerHourMinor, Currency: r.Currency, Cover: cover(imgs, r.CoverID),
			Status: domain.Status(r.Status)}
		if s.Status == domain.StatusRejected && r.RejectCode != nil {
			s.Rejection = &Rejection{Code: *r.RejectCode, Comment: r.RejectComment}
		}
		items = append(items, s)
	}
	return SummaryPage{Items: items, NextCursor: next}, nil
}

// visibleCity — город списка: нет или страна выключена — ErrCityNotFound (404).
func (a *App) visibleCity(ctx context.Context, cityID uuid.UUID, locale string) (*geo.CityDetails, error) {
	c, err := a.d.Geo.City(ctx, cityID, locale)
	if errors.Is(err, geo.ErrCityNotFound) {
		return nil, ErrCityNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("pitches: город %s: %w", cityID, err)
	}
	return &c, nil
}

// covers — обложки пачкой; нулевой id — обложки нет (read.sql).
func (a *App) covers(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]media.Image, error) {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id != uuid.Nil {
			out = append(out, id)
		}
	}
	return a.images(ctx, out)
}

func cover(imgs map[uuid.UUID]media.Image, id uuid.UUID) *media.Image {
	if img, ok := imgs[id]; ok && id != uuid.Nil {
		return &img
	}
	return nil
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
