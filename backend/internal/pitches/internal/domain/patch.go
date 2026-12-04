package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/google/uuid"

	"wf/backend/internal/platform/freetext"
)

// Opt — поле частичного изменения в трёх состояниях (план R3): Set=false — поле не прислано (не трогать),
// Set && Null — прислан null (очистить), иначе — значение V.
type Opt[T any] struct {
	Set, Null bool
	V         T
}

// Patch — частичное изменение поля (PitchUpdate, changes предложения, updatePitchAdmin; спека §3.3): все поля §3.3,
// кроме city_id и currency.
type Patch struct {
	Name, Address                             Opt[string]
	Location                                  Opt[Point]
	DistrictID                                Opt[uuid.UUID]
	Surface                                   Opt[Surface]
	Kind                                      Opt[Kind]
	Formats                                   Opt[[]Format]
	HasLighting, HasChangingRooms, HasParking Opt[bool]
	Bookable, Free                            Opt[bool]
	PricePerHourMinor                         Opt[int64]
	Note                                      Opt[string]
}

// Empty — ни одно поле не прислано.
func (p Patch) Empty() bool {
	for _, f := range p.fields() {
		if f.set() {
			return false
		}
	}
	return true
}

// ParsePatch — тело в Patch по полям (план R3): ключа нет — не Set; null — Set и Null (у обязательного поля и флагов —
// required: их нельзя очистить); иначе — значение. city_id, currency (не меняются через правку) и неизвестный ключ —
// format с именем ключа (первый по алфавиту); значение не того типа — format по полю. Тело не объект — format с
// пустым именем поля (тело целиком). Значения правилами §3.3 не проверяются — это Merge и ValidateNew.
func ParsePatch(raw json.RawMessage) (Patch, *FieldError) {
	var m map[string]json.RawMessage
	if t := bytes.TrimSpace(raw); len(t) == 0 || t[0] != '{' || json.Unmarshal(t, &m) != nil {
		return Patch{}, &FieldError{"", RuleFormat}
	}
	var p Patch
	byName := make(map[string]patchField, len(m))
	for _, f := range p.fields() {
		byName[f.name()] = f
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		f, ok := byName[k]
		if !ok {
			return Patch{}, &FieldError{k, RuleFormat} // city_id, currency и неизвестные
		}
		if fe := f.parse(m[k]); fe != nil {
			return Patch{}, fe
		}
	}
	return p, nil
}

// JSON — форма хранения changes предложения: только присланные поля, Null — null, location — {lat, lon}, пустой
// набор formats — []. Ключи — ровно ключи CHECK pitch_edit_proposals_changes_keys (0030). Значение, которое
// encoding/json не кодирует (NaN, ±Inf в location), — ошибка программиста: location проверяется раньше.
func (p Patch) JSON() json.RawMessage {
	out := make(map[string]any)
	for _, f := range p.fields() {
		if f.set() {
			out[f.name()] = f.value()
		}
	}
	b, err := json.Marshal(out)
	if err != nil {
		panic(fmt.Sprintf("pitches/domain: Patch.JSON: %v", err))
	}
	return b
}

// Merge — слияние частичного изменения с сохранённым полем (спека §3.3, §3.4): не присланное остаётся, null
// очищает необязательное (у обязательного — required), значение проверяется правилами поля. Свободный текст
// приводится к форме хранения и проверяется freetext только если отличается от сохранённого: сохранённое значение
// под расширенным стоп-листом не мешает форме, присылающей все поля. free вместе с ценой проверяется на слитом
// состоянии (сохранённое + присланное) — conflict по price_per_hour_minor. Возвращает слитое (не делит память с
// cur, formats в порядке сетки) и имена реально изменённых полей в порядке §3.3; ошибка — первое нарушенное поле.
func Merge(cur Fields, p Patch) (Fields, []string, *FieldError) {
	next := cur
	next.Formats = slices.Clone(cur.Formats)
	next.DistrictID, next.PricePerHourMinor, next.Note = clonePtr(cur.DistrictID), clonePtr(cur.PricePerHourMinor), clonePtr(cur.Note)
	var fe *FieldError
	if next.Name, fe = mergeText(NameName, cur.Name, p.Name, NameMax); fe != nil {
		return Fields{}, nil, fe
	}
	if next.Address, fe = mergeText(NameAddress, cur.Address, p.Address, AddressMax); fe != nil {
		return Fields{}, nil, fe
	}
	if p.Location.Set {
		if p.Location.Null {
			return Fields{}, nil, &FieldError{NameLocation, RuleRequired}
		}
		if fe = checkPoint(p.Location.V); fe != nil {
			return Fields{}, nil, fe
		}
		next.Location = p.Location.V
	}
	if p.DistrictID.Set {
		next.DistrictID = nil
		if !p.DistrictID.Null {
			next.DistrictID = ptr(p.DistrictID.V)
		}
	}
	if next.Surface, fe = mergeEnum(NameSurface, cur.Surface, p.Surface, surfaces); fe != nil {
		return Fields{}, nil, fe
	}
	if next.Kind, fe = mergeEnum(NameKind, cur.Kind, p.Kind, kinds); fe != nil {
		return Fields{}, nil, fe
	}
	if p.Formats.Set {
		if p.Formats.Null {
			return Fields{}, nil, &FieldError{NameFormats, RuleRequired}
		}
		if next.Formats, fe = normFormats(p.Formats.V); fe != nil {
			return Fields{}, nil, fe
		}
	}
	for _, b := range []struct {
		name string
		dst  *bool
		o    Opt[bool]
	}{
		{NameHasLighting, &next.HasLighting, p.HasLighting},
		{NameHasChangingRooms, &next.HasChangingRooms, p.HasChangingRooms},
		{NameHasParking, &next.HasParking, p.HasParking},
		{NameBookable, &next.Bookable, p.Bookable},
		{NameFree, &next.Free, p.Free},
	} {
		if b.o.Set {
			if b.o.Null {
				return Fields{}, nil, &FieldError{b.name, RuleRequired}
			}
			*b.dst = b.o.V
		}
	}
	if o := p.PricePerHourMinor; o.Set {
		next.PricePerHourMinor = nil
		if !o.Null {
			if fe = checkPrice(o.V); fe != nil {
				return Fields{}, nil, fe
			}
			next.PricePerHourMinor = ptr(o.V)
		}
	}
	if o := p.Note; o.Set {
		next.Note = nil
		if !o.Null {
			c := freetext.Clean(o.V)
			if cur.Note == nil || c != *cur.Note {
				if c, fe = checkText(NameNote, c, NoteMax); fe != nil {
					return Fields{}, nil, fe
				}
			}
			next.Note = &c
		}
	}
	if fe = checkFreePrice(next); fe != nil {
		return Fields{}, nil, fe
	}
	return next, changedFields(cur, next), nil
}

// Diff — частичное изменение без полей, совпадающих с текущими (спека §3.4 п. 2): тексты сравниваются в форме
// хранения (и в ней же остаются), formats — как набор (остаётся в порядке сетки), location — точно (сдвиг пина и
// есть правка), null необязательного — совпадение, если значения нет. Правила полей не проверяются — это Merge.
func Diff(cur Fields, p Patch) Patch {
	out := p
	text := func(o *Opt[string], cur string) {
		if o.Set && !o.Null {
			if o.V = freetext.Clean(o.V); o.V == cur {
				*o = Opt[string]{}
			}
		}
	}
	text(&out.Name, cur.Name)
	text(&out.Address, cur.Address)
	if o := &out.Note; o.Set {
		if !o.Null {
			o.V = freetext.Clean(o.V)
		}
		if same(*o, cur.Note) {
			*o = Opt[string]{}
		}
	}
	dropEq(&out.Location, cur.Location)
	if same(out.DistrictID, cur.DistrictID) {
		out.DistrictID = Opt[uuid.UUID]{}
	}
	dropEq(&out.Surface, cur.Surface)
	dropEq(&out.Kind, cur.Kind)
	if o := &out.Formats; o.Set && !o.Null {
		if sameFormats(o.V, cur.Formats) {
			*o = Opt[[]Format]{}
		} else {
			o.V = gridOrder(o.V)
		}
	}
	dropEq(&out.HasLighting, cur.HasLighting)
	dropEq(&out.HasChangingRooms, cur.HasChangingRooms)
	dropEq(&out.HasParking, cur.HasParking)
	dropEq(&out.Bookable, cur.Bookable)
	dropEq(&out.Free, cur.Free)
	if same(out.PricePerHourMinor, cur.PricePerHourMinor) {
		out.PricePerHourMinor = Opt[int64]{}
	}
	return out
}

// changedFields — имена полей, значение которых изменилось, в порядке §3.3.
func changedFields(cur, next Fields) []string {
	var out []string
	add := func(name string, changed bool) {
		if changed {
			out = append(out, name)
		}
	}
	add(NameName, cur.Name != next.Name)
	add(NameAddress, cur.Address != next.Address)
	add(NameLocation, cur.Location != next.Location)
	add(NameDistrictID, !eqPtr(cur.DistrictID, next.DistrictID))
	add(NameSurface, cur.Surface != next.Surface)
	add(NameKind, cur.Kind != next.Kind)
	add(NameFormats, !sameFormats(cur.Formats, next.Formats))
	add(NameHasLighting, cur.HasLighting != next.HasLighting)
	add(NameHasChangingRooms, cur.HasChangingRooms != next.HasChangingRooms)
	add(NameHasParking, cur.HasParking != next.HasParking)
	add(NameBookable, cur.Bookable != next.Bookable)
	add(NameFree, cur.Free != next.Free)
	add(NamePricePerHour, !eqPtr(cur.PricePerHourMinor, next.PricePerHourMinor))
	add(NameNote, !eqPtr(cur.Note, next.Note))
	return out
}

// mergeText — обязательный текст: null — required; значение в форме хранения проверяется, только если отличается
// от сохранённого.
func mergeText(name, cur string, o Opt[string], limit int) (string, *FieldError) {
	switch {
	case !o.Set:
		return cur, nil
	case o.Null:
		return "", &FieldError{name, RuleRequired}
	}
	c := freetext.Clean(o.V)
	if c == cur {
		return cur, nil
	}
	return checkText(name, c, limit)
}

func mergeEnum[T comparable](name string, cur T, o Opt[T], all []T) (T, *FieldError) {
	switch {
	case !o.Set:
		return cur, nil
	case o.Null:
		return cur, &FieldError{name, RuleRequired}
	}
	return o.V, enum(name, o.V, all)
}

// same — необязательное поле Patch совпадает с сохранённым (null — с отсутствием значения).
func same[T comparable](o Opt[T], cur *T) bool {
	if !o.Set {
		return false
	}
	if o.Null {
		return cur == nil
	}
	return cur != nil && *cur == o.V
}

// dropEq — обязательное поле: присланное значение, равное сохранённому, выбрасывается (null остаётся — его отвергнет
// Merge).
func dropEq[T comparable](o *Opt[T], cur T) {
	if o.Set && !o.Null && o.V == cur {
		*o = Opt[T]{}
	}
}

// gridOrder — новый срез: известные форматы в порядке сетки, затем прочие в исходном порядке (их отвергнет Merge).
func gridOrder(in []Format) []Format {
	out := make([]Format, 0, len(in))
	for _, g := range formats {
		for _, f := range in {
			if f == g {
				out = append(out, f)
			}
		}
	}
	for _, f := range in {
		if !slices.Contains(formats, f) {
			out = append(out, f)
		}
	}
	return out
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	return ptr(*p)
}

// patchField — поле Patch для разбора и кодирования: имя ключа, присланность, значение для JSON, разбор из JSON.
type patchField interface {
	name() string
	set() bool
	value() any
	parse(json.RawMessage) *FieldError
}

type optField[T any] struct {
	key      string
	o        *Opt[T]
	nullable bool
	decode   func(json.RawMessage) (T, error) // nil — json.Unmarshal
	encode   func(T) any                      // nil — само значение
}

func (f optField[T]) name() string { return f.key }
func (f optField[T]) set() bool    { return f.o.Set }

func (f optField[T]) value() any {
	switch {
	case f.o.Null:
		return nil
	case f.encode != nil:
		return f.encode(f.o.V)
	}
	return f.o.V
}

func (f optField[T]) parse(raw json.RawMessage) *FieldError {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if !f.nullable {
			return &FieldError{f.key, RuleRequired}
		}
		*f.o = Opt[T]{Set: true, Null: true}
		return nil
	}
	var v T
	var err error
	if f.decode != nil {
		v, err = f.decode(raw)
	} else {
		err = json.Unmarshal(raw, &v)
	}
	if err != nil {
		return &FieldError{f.key, RuleFormat}
	}
	*f.o = Opt[T]{Set: true, V: v}
	return nil
}

// jsonPoint — location в теле: оба ключа обязательны числами, других ключей нет.
type jsonPoint struct {
	Lat *float64 `json:"lat"`
	Lon *float64 `json:"lon"`
}

func decodePoint(raw json.RawMessage) (Point, error) {
	var j jsonPoint
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&j); err != nil {
		return Point{}, err
	}
	if j.Lat == nil || j.Lon == nil {
		return Point{}, fmt.Errorf("location: нужны lat и lon")
	}
	return Point{Lat: *j.Lat, Lon: *j.Lon}, nil
}

func encodePoint(p Point) any { return jsonPoint{Lat: &p.Lat, Lon: &p.Lon} }

// encodeFormats — пустой набор кодируется [], а не null.
func encodeFormats(v []Format) any { return append([]Format{}, v...) }

// fields — поля Patch в порядке §3.3 (указатели на поля p: разбор пишет в них).
func (p *Patch) fields() []patchField {
	return []patchField{
		optField[string]{key: NameName, o: &p.Name},
		optField[string]{key: NameAddress, o: &p.Address},
		optField[Point]{key: NameLocation, o: &p.Location, decode: decodePoint, encode: encodePoint},
		optField[uuid.UUID]{key: NameDistrictID, o: &p.DistrictID, nullable: true},
		optField[Surface]{key: NameSurface, o: &p.Surface},
		optField[Kind]{key: NameKind, o: &p.Kind},
		optField[[]Format]{key: NameFormats, o: &p.Formats, encode: encodeFormats},
		optField[bool]{key: NameHasLighting, o: &p.HasLighting},
		optField[bool]{key: NameHasChangingRooms, o: &p.HasChangingRooms},
		optField[bool]{key: NameHasParking, o: &p.HasParking},
		optField[bool]{key: NameBookable, o: &p.Bookable},
		optField[bool]{key: NameFree, o: &p.Free},
		optField[int64]{key: NamePricePerHour, o: &p.PricePerHourMinor, nullable: true},
		optField[string]{key: NameNote, o: &p.Note, nullable: true},
	}
}
