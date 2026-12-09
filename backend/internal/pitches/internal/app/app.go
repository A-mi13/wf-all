// Package app — сценарии pitches игрока (спека pitches §3.1–§3.3, §3.6, §4): создание поля, правка своего поля на
// проверке, карточка с видимостью, список города, «рядом с пином», «Мои площадки». Корень pitches собирает App в New и
// даёт её типы псевдонимами, поэтому app корень не импортирует (иначе цикл): ошибки сценариев — сигнальные
// (ErrNotFound…) и *domain.FieldError, в коды контракта их переводит корень; события и их конструкторы — здесь
// (events.go), корень их переэкспортирует.
package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/media/intx"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
)

// Сигнальные ошибки сценариев; корень переводит их в *httpx.Error по кодам спеки §6.4.
var (
	ErrNotFound          = errors.New("pitches: поля нет или оно не видно")
	ErrCityNotFound      = errors.New("pitches: города нет или он не виден")           // чтения — 404
	ErrCityNotFoundInput = errors.New("pitches: город поля в теле не найден")          // создание — 422
	ErrNotCaptain        = errors.New("pitches: нет допуска капитана в городе")        // 403
	ErrRestricted        = errors.New("pitches: возможность captain закрыта санкцией") // 403 identity.restricted
	ErrTooFar            = errors.New("pitches: точка дальше предела от центра города")
	ErrDistrictNotFound  = errors.New("pitches: района нет в городе или он в архиве")
	ErrTooManyPending    = errors.New("pitches: у автора предел полей на проверке")
	ErrNotPending        = errors.New("pitches: поле уже не на проверке")
	ErrBadQuery          = errors.New("pitches: q пуст после normalize_text") // 400 validation.failed query.q (R7)
)

// RoleCaptain, ScopeCity — допуск капитана в городе (Principal.Roles); RestrictionCaptain — санкция (Р14).
const (
	RoleCaptain        = "captain"
	ScopeCity          = "city"
	RestrictionCaptain = "captain"
)

// Access — порт «по делу» (спека §10.1); корень pitches.PitchAccess с тем же набором методов.
type Access interface {
	Name() string
	Related(ctx context.Context, q pgx.Tx, viewerID, pitchID uuid.UUID) (bool, error)
}

// Deps — зависимости сценариев (корень pitches.Deps без своего типа порта).
type Deps struct {
	DB          *pgxpool.Pool
	Clock       clock.Clock
	Geo         geo.Service
	Media       media.Service
	MediaTx     *intx.Tx // операции media в транзакции поля: прикрепить, открепить фото
	PitchAccess []Access
}

// App — сценарии pitches игрока.
type App struct{ d Deps }

// New — сборка; без пула, часов, geo, media или media/intx, с nil-портом — паника (ошибка сборки, отказ старта).
func New(d Deps) *App {
	if d.DB == nil || d.Clock == nil || d.Geo == nil || d.Media == nil || d.MediaTx == nil ||
		slices.Contains(d.PitchAccess, nil) {
		panic("pitches: New без пула, часов, geo, media, media/intx или с пустым портом PitchAccess")
	}
	return &App{d: d}
}

// District — район поля (схема PitchDistrict).
type District struct {
	ID   uuid.UUID
	Name string
}

// Rejection — решение об отказе (схема PitchRejection): только автору.
type Rejection struct {
	Code    string
	Comment *string
}

// PitchPhoto — фото поля (схема PitchPhoto): ID = object_id.
type PitchPhoto struct {
	ID        uuid.UUID
	Image     media.Image
	AddedByMe bool
}

// Pitch — карточка поля (схема Pitch): набор зависит от смотрящего (Rejection — только автору, Can* — для него).
type Pitch struct {
	ID, CityID                                uuid.UUID
	District                                  *District
	Name, Address                             string
	Location                                  domain.Point
	Surface                                   domain.Surface
	Kind                                      domain.Kind
	Formats                                   []domain.Format
	HasLighting, HasChangingRooms, HasParking bool
	Bookable, Free                            bool
	PricePerHourMinor                         *int64
	Currency                                  *string
	Note                                      *string
	Shoes                                     []domain.ShoeClass
	Photos                                    []PitchPhoto
	Status                                    domain.Status
	MergedIntoID                              *uuid.UUID
	Rejection                                 *Rejection
	AddedByMe, CanProposeEdit, CanAddPhoto    bool
	Version                                   int64
	CreatedAt                                 time.Time
}

// PitchSummary — поле в списке (схема PitchSummary); Rejection — только в ListMine у rejected.
type PitchSummary struct {
	ID                uuid.UUID
	Name              string
	District          *District
	Location          domain.Point
	Surface           domain.Surface
	Kind              domain.Kind
	Formats           []domain.Format
	Free              bool
	PricePerHourMinor *int64
	Currency          *string
	Cover             *media.Image
	Status            domain.Status
	Rejection         *Rejection
}

// NearbyPitch — поле рядом с пином (схема NearbyPitch): расстояние до пина, метры, округлено.
type NearbyPitch struct {
	PitchSummary
	DistanceM int
}

// SummaryPage — страница списка; NextCursor nil — конец.
type SummaryPage struct {
	Items      []PitchSummary
	NextCursor *string
}

// CreateInput — тело createPitch: город и поля §3.3.
type CreateInput struct {
	CityID uuid.UUID
	Fields domain.Fields
}

// ListFilter — фильтры listCityPitches (R2, R7): пустой срез и nil Free — без фильтра; Q — сырой ввод; Limit 1–500
// (≤ 0 — 100, больше — 500).
type ListFilter struct {
	Kinds    []domain.Kind
	Surfaces []domain.Surface
	Formats  []domain.Format
	Free     *bool
	Q        string
	Cursor   string
	Limit    int
}

// readTx — чтение в транзакции только для чтения (порты «по делу» получают её).
func (a *App) readTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, a.d.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, fn)
}

// cityOf — город поля для районов: не виден (страна выключена) — nil без ошибки; прочие ошибки geo — сбой.
func (a *App) cityOf(ctx context.Context, cityID uuid.UUID, locale string) (*geo.CityDetails, error) {
	c, err := a.d.Geo.City(ctx, cityID, locale)
	if errors.Is(err, geo.ErrCityNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("pitches: город %s: %w", cityID, err)
	}
	return &c, nil
}

// districtOf — район из действующих районов города (архивного там нет — nil, Р26).
func districtOf(c *geo.CityDetails, id *uuid.UUID) *District {
	if c == nil || id == nil {
		return nil
	}
	for _, d := range c.Districts {
		if d.ID == *id {
			return &District{ID: d.ID, Name: d.Name}
		}
	}
	return nil
}

func formatsOf(fs []string) []domain.Format {
	out := make([]domain.Format, 0, len(fs))
	for _, f := range fs {
		out = append(out, domain.Format(f))
	}
	return out
}

func strs[T ~string](vs []T) []string {
	out := make([]string, 0, len(vs))
	for _, v := range vs {
		out = append(out, string(v))
	}
	return out
}

// images — изображения media пачкой (после транзакции: у media свой пул).
func (a *App) images(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]media.Image, error) {
	if len(ids) == 0 {
		return map[uuid.UUID]media.Image{}, nil
	}
	m, err := a.d.Media.Images(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("pitches: фото: %w", err)
	}
	return m, nil
}

// checkCaptain — права §3.1 на добавление в городе: допуск, затем санкция.
func checkCaptain(p *auth.Principal, cityID uuid.UUID) error {
	if !p.HasRole(RoleCaptain, ScopeCity, cityID) {
		return ErrNotCaptain
	}
	if p.Restricted(RestrictionCaptain) {
		return ErrRestricted
	}
	return nil
}
