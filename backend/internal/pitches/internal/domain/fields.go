// Package domain — чистые правила pitches без БД и HTTP (спека pitches §3.3, §3.4, §3.5.2, §3.7, §11.1): поля
// площадки и их проверка, частичное изменение (Patch) и слияние, расстояние, классы обуви. Район, предел от центра
// города и валюта — не здесь: им нужен город (сервис, Task 4).
package domain

import (
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"wf/backend/internal/platform/displayname"
	"wf/backend/internal/platform/freetext"
)

// Surface — покрытие (enum pitch_surface, 0030; Р9 — окончательно).
type Surface string

const (
	SurfaceArtificial Surface = "artificial"
	SurfaceNatural    Surface = "natural"
	SurfaceGround     Surface = "ground"
	SurfaceParquet    Surface = "parquet"
	SurfaceAsphalt    Surface = "asphalt"
	SurfaceSand       Surface = "sand"
	SurfaceRubber     Surface = "rubber"
	SurfaceSportFloor Surface = "sport_floor"
)

// Kind — тип площадки (enum pitch_kind).
type Kind string

const (
	KindOutdoor Kind = "outdoor"
	KindIndoor  Kind = "indoor"
	KindCovered Kind = "covered"
)

// Format — формат игры (enum match_format, 0004).
type Format string

const (
	Format5x5   Format = "5x5"
	Format6x6   Format = "6x6"
	Format7x7   Format = "7x7"
	Format8x8   Format = "8x8"
	Format9x9   Format = "9x9"
	Format11x11 Format = "11x11"
)

// ShoeClass — класс обуви (спека §3.7).
type ShoeClass string

const (
	ShoeFGSG         ShoeClass = "fg_sg"
	ShoeAG           ShoeClass = "ag"
	ShoeTF           ShoeClass = "tf"
	ShoeIC           ShoeClass = "ic"
	ShoeBarefootSand ShoeClass = "barefoot_sand"
)

// Status — статус поля (enum pitch_status, спека §4).
type Status string

const (
	StatusPending   Status = "pending"
	StatusPublished Status = "published"
	StatusRejected  Status = "rejected"
	StatusClosed    Status = "closed"
	StatusMerged    Status = "merged"
)

// Имена полей — как в контракте (PitchCreate, PitchUpdate, ключи changes предложения): поле FieldError и список
// изменённых полей Merge. CityID и Currency в Patch не бывает (ParsePatch — format).
const (
	NameName             = "name"
	NameAddress          = "address"
	NameLocation         = "location"
	NameDistrictID       = "district_id"
	NameSurface          = "surface"
	NameKind             = "kind"
	NameFormats          = "formats"
	NameHasLighting      = "has_lighting"
	NameHasChangingRooms = "has_changing_rooms"
	NameHasParking       = "has_parking"
	NameBookable         = "bookable"
	NameFree             = "free"
	NamePricePerHour     = "price_per_hour_minor"
	NameNote             = "note"
	NameCityID           = "city_id"
	NameCurrency         = "currency"
	NameComment          = "comment"
)

// Правила FieldError (контракт validation.failed).
const (
	RuleRequired = "required"
	RuleConflict = "conflict"
	RuleRange    = "range"
	RuleLength   = freetext.RuleLength
	RuleFormat   = freetext.RuleFormat
	RuleContent  = freetext.RuleContent
	RuleEnum     = "enum"
)

// Константы домена (спека §11.1; правятся коммитом с тестом).
const (
	DuplicateRadiusM    = 150    // радиус кандидатов в дубли, м
	MaxFromCenterM      = 75_000 // предел от центра города, м; граница включительно
	FarFlagM            = 30_000 // флаг очереди «далеко от центра» — строго больше, м
	MaxPhotos           = 3      // живых фото на поле
	MaxPendingPerAuthor = 5      // полей pending у автора
	ReportCommentMax    = 200    // комментарий жалобы на фото, символов
	DecisionCommentMax  = 1000   // комментарий решения модератора, символов
)

// MaxPriceMinor — верхняя граница цены в минорных единицах (10¹⁰): защита от мусора и переполнения при расчёте
// аренды в matches.
const MaxPriceMinor int64 = 10_000_000_000

// Длины текстов (символов хранимой формы — NFC и обрезка крайних пробелов, П10; минимум — 1) и предел числа
// форматов. Обрезка любых unicode.IsSpace шире btrim CHECK 0030 (режет только U+0020), поэтому прошедшее домен
// CHECK char_length(btrim(…)) не уронит: те же кодовые точки, те же пределы.
const (
	NameMax    = 80
	AddressMax = 200
	NoteMax    = 300
	FormatsMax = 6
)

var (
	surfaces = []Surface{SurfaceArtificial, SurfaceNatural, SurfaceGround, SurfaceParquet, SurfaceAsphalt,
		SurfaceSand, SurfaceRubber, SurfaceSportFloor}
	kinds = []Kind{KindOutdoor, KindIndoor, KindCovered}
	// formats — в порядке сетки: в нём хранится набор (порядок присланного не важен).
	formats = []Format{Format5x5, Format6x6, Format7x7, Format8x8, Format9x9, Format11x11}
)

// Point — точка WGS-84, градусы.
type Point struct{ Lat, Lon float64 }

// Fields — поля площадки (спека §3.3) без city_id и currency (их ставит сервис по городу). nil у DistrictID,
// PricePerHourMinor, Note — не указано.
type Fields struct {
	Name, Address                             string
	Location                                  Point
	DistrictID                                *uuid.UUID
	Surface                                   Surface
	Kind                                      Kind
	Formats                                   []Format
	HasLighting, HasChangingRooms, HasParking bool
	Bookable, Free                            bool
	PricePerHourMinor                         *int64
	Note                                      *string
}

// FieldError — нарушение правила поля (422 validation.failed): имя поля контракта и правило. Значения поля в
// ошибке нет — она может попасть в журнал сервера.
type FieldError struct{ Field, Rule string }

func (e *FieldError) Error() string { return "pitches: field " + e.Field + ": " + e.Rule }

// ValidateNew — проверка полей нового поля (спека §3.3): тексты — storeText и freetext.Check (name 1–80, address
// 1–200, note 1–300), location в диапазонах (range), surface и kind — enum, formats — normFormats, цена
// 1…MaxPriceMinor (range), free вместе с ценой — conflict по price_per_hour_minor. Возвращает поля в форме хранения
// (тексты после storeText, formats в порядке сетки); ошибка — первое нарушенное поле в порядке таблицы §3.3.
func ValidateNew(f Fields) (Fields, *FieldError) {
	out := f
	var fe *FieldError
	if out.Name, fe = checkText(NameName, f.Name, NameMax); fe != nil {
		return Fields{}, fe
	}
	if out.Address, fe = checkText(NameAddress, f.Address, AddressMax); fe != nil {
		return Fields{}, fe
	}
	if fe = checkPoint(f.Location); fe != nil {
		return Fields{}, fe
	}
	if fe = enum(NameSurface, f.Surface, surfaces); fe != nil {
		return Fields{}, fe
	}
	if fe = enum(NameKind, f.Kind, kinds); fe != nil {
		return Fields{}, fe
	}
	if out.Formats, fe = normFormats(f.Formats); fe != nil {
		return Fields{}, fe
	}
	if f.PricePerHourMinor != nil {
		if fe = checkPrice(*f.PricePerHourMinor); fe != nil {
			return Fields{}, fe
		}
		out.PricePerHourMinor = ptr(*f.PricePerHourMinor)
	}
	if f.Note != nil {
		n, fe := checkText(NameNote, *f.Note, NoteMax)
		if fe != nil {
			return Fields{}, fe
		}
		out.Note = &n
	}
	if f.DistrictID != nil {
		out.DistrictID = ptr(*f.DistrictID)
	}
	if fe = checkFreePrice(out); fe != nil {
		return Fields{}, fe
	}
	return out, nil
}

// CheckReportComment — комментарий жалобы на фото (спека §3.5.2, Р35): форма хранения (freetext.Clean), длина
// 1…ReportCommentMax — иначе length, класс символов displayname.OK (без перевода строки, bidi и невидимых — они
// попали бы в админку) — иначе format. Содержимое (мат, ссылки, телефоны) не проверяется: жалоба может цитировать
// то, на что жалуется.
func CheckReportComment(s string) (string, *FieldError) {
	c := freetext.Clean(s)
	if n := utf8.RuneCountInString(c); n < 1 || n > ReportCommentMax {
		return "", &FieldError{NameComment, RuleLength}
	}
	if !displayname.OK(c) {
		return "", &FieldError{NameComment, RuleFormat}
	}
	return c, nil
}

// ReasonOther — код причины «другое» у решений модератора (отклонение поля и предложения, закрытие, слияние):
// комментарий обязателен (спека §3.8, §7.2).
const ReasonOther = "other"

// CheckDecisionComment — комментарий решения модератора (спека §3.11, §11.1): форма хранения freetext.Clean (NFKC,
// обрезка крайних пробелов), пусто после неё — комментария нет (nil); код ReasonOther без комментария — required;
// длиннее DecisionCommentMax — length; класс символов — как у свободного текста игрока (displayname.OK: управляющие,
// bidi, невидимые вне эмодзи — format), но перевод строки \n допустим (решение пользователя 09.12); \r — управляющий,
// отказ (админка шлёт \n). Мат, ссылки, телефоны не проверяются: пишет сотрудник, текст читают автор и журнал.
func CheckDecisionComment(reasonCode, s string) (*string, *FieldError) {
	c := freetext.Clean(s)
	if c == "" {
		if reasonCode == ReasonOther {
			return nil, &FieldError{NameComment, RuleRequired}
		}
		return nil, nil
	}
	if utf8.RuneCountInString(c) > DecisionCommentMax {
		return nil, &FieldError{NameComment, RuleLength}
	}
	// перевод строки — как пробел: тот же класс символов, ZWJ и селектор у перевода строки — отказ
	if !displayname.OK(strings.ReplaceAll(c, "\n", " ")) {
		return nil, &FieldError{NameComment, RuleFormat}
	}
	return &c, nil
}

// storeText — форма хранения названия, адреса и заметки (решение пользователя П10): NFC «как ввели» («№» остаётся
// «№»), крайние пробелы обрезаны; содержимое freetext.Check проверяет по NFKC-копии. Комментарии (жалоба, решения
// модератора) — в форме freetext.Clean.
func storeText(s string) string { return freetext.CleanNFC(s) }

// checkText — свободный текст поля: форма хранения (storeText) и правило freetext с пределом limit.
func checkText(name, s string, limit int) (string, *FieldError) {
	c := storeText(s)
	if rule := freetext.Check(c, limit); rule != "" {
		return "", &FieldError{name, rule}
	}
	return c, nil
}

// checkPoint — lat −90…90, lon −180…180 (NaN — вне диапазона).
func checkPoint(p Point) *FieldError {
	if !(p.Lat >= -90 && p.Lat <= 90 && p.Lon >= -180 && p.Lon <= 180) {
		return &FieldError{NameLocation, RuleRange}
	}
	return nil
}

func checkPrice(v int64) *FieldError {
	if v < 1 || v > MaxPriceMinor {
		return &FieldError{NamePricePerHour, RuleRange}
	}
	return nil
}

// checkFreePrice — бесплатное поле без цены (спека §3.3): проверяется на итоговом состоянии, сервер цену сам не
// снимает.
func checkFreePrice(f Fields) *FieldError {
	if f.Free && f.PricePerHourMinor != nil {
		return &FieldError{NamePricePerHour, RuleConflict}
	}
	return nil
}

func enum[T comparable](name string, v T, all []T) *FieldError {
	if !slices.Contains(all, v) {
		return &FieldError{name, RuleEnum}
	}
	return nil
}

// normFormats — набор форматов: 1…FormatsMax значений — иначе length; неизвестное — enum; повтор — format.
// Возвращает новый срез в порядке сетки.
func normFormats(in []Format) ([]Format, *FieldError) {
	if len(in) < 1 || len(in) > FormatsMax {
		return nil, &FieldError{NameFormats, RuleLength}
	}
	seen := make(map[Format]bool, len(in))
	for _, f := range in {
		switch {
		case !slices.Contains(formats, f):
			return nil, &FieldError{NameFormats, RuleEnum}
		case seen[f]:
			return nil, &FieldError{NameFormats, RuleFormat}
		}
		seen[f] = true
	}
	out := make([]Format, 0, len(in))
	for _, f := range formats {
		if seen[f] {
			out = append(out, f)
		}
	}
	return out, nil
}

// sameFormats — один и тот же набор без учёта порядка.
func sameFormats(a, b []Format) bool {
	if len(a) != len(b) {
		return false
	}
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

func ptr[T any](v T) *T { return &v }

func eqPtr[T comparable](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}
