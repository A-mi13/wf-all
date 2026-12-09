package domain

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func set[T any](v T) Opt[T] { return Opt[T]{Set: true, V: v} }
func null[T any]() Opt[T]   { return Opt[T]{Set: true, Null: true} }

// storedFields — сохранённое поле с ценой, заметкой и районом.
func storedFields() Fields {
	f := validFields()
	d, p, n := uuid.MustParse("01938000-0000-7000-8000-000000000001"), int64(1500), "вход со двора"
	f.DistrictID, f.PricePerHourMinor, f.Note = &d, &p, &n
	return f
}

func TestParsePatch(t *testing.T) {
	d := uuid.MustParse("01938000-0000-7000-8000-0000000000aa")
	cases := []struct {
		name, raw string
		want      Patch
		fe        *FieldError
	}{
		{"пусто", `{}`, Patch{}, nil},
		{"note null", `{"note": null}`, Patch{Note: null[string]()}, nil},
		{"district_id null", `{"district_id": null}`, Patch{DistrictID: null[uuid.UUID]()}, nil},
		{"цена null", `{"price_per_hour_minor": null}`, Patch{PricePerHourMinor: null[int64]()}, nil},
		{"значения", `{"name": "Арена", "location": {"lat": 55.5, "lon": -37.25}, "district_id": "` + d.String() +
			`", "formats": ["7x7", "5x5"], "free": true, "price_per_hour_minor": 10000000000}`,
			Patch{Name: set("Арена"), Location: set(Point{55.5, -37.25}), DistrictID: set(d),
				Formats: set([]Format{Format7x7, Format5x5}), Free: set(true), PricePerHourMinor: set(int64(10_000_000_000))}, nil},
		{"city_id", `{"city_id": "` + d.String() + `"}`, Patch{}, &FieldError{"city_id", "format"}},
		{"currency", `{"currency": "RUB"}`, Patch{}, &FieldError{"currency", "format"}},
		{"неизвестный ключ", `{"size_m": 40}`, Patch{}, &FieldError{"size_m", "format"}},
		{"name null", `{"name": null}`, Patch{}, &FieldError{"name", "required"}},
		{"location null", `{"location": null}`, Patch{}, &FieldError{"location", "required"}},
		{"formats null", `{"formats": null}`, Patch{}, &FieldError{"formats", "required"}},
		{"флаг null", `{"has_parking": null}`, Patch{}, &FieldError{"has_parking", "required"}},
		{"free null", `{"free": null}`, Patch{}, &FieldError{"free", "required"}},
		{"name числом", `{"name": 5}`, Patch{}, &FieldError{"name", "format"}},
		{"цена дробью", `{"price_per_hour_minor": 1.5}`, Patch{}, &FieldError{"price_per_hour_minor", "format"}},
		{"district_id не uuid", `{"district_id": "x"}`, Patch{}, &FieldError{"district_id", "format"}},
		{"location без lon", `{"location": {"lat": 1}}`, Patch{}, &FieldError{"location", "format"}},
		{"location с лишним ключом", `{"location": {"lat": 1, "lon": 2, "alt": 3}}`, Patch{}, &FieldError{"location", "format"}},
		{"location с lat null", `{"location": {"lat": null, "lon": 2}}`, Patch{}, &FieldError{"location", "format"}},
		{"тело не объект", `[]`, Patch{}, &FieldError{"", "format"}},
		{"тело null", `null`, Patch{}, &FieldError{"", "format"}},
		{"тело битое", `{"name": `, Patch{}, &FieldError{"", "format"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, fe := ParsePatch(json.RawMessage(c.raw))
			if !reflect.DeepEqual(fe, c.fe) {
				t.Fatalf("ParsePatch(%s): ошибка %v, ждали %v", c.raw, fe, c.fe)
			}
			if c.fe == nil && !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParsePatch(%s) = %+v, ждали %+v", c.raw, got, c.want)
			}
		})
	}
	if p, _ := ParsePatch(json.RawMessage(`{}`)); !p.Empty() {
		t.Error("{} — не Empty()")
	}
	if p, _ := ParsePatch(json.RawMessage(`{"note": null}`)); p.Empty() {
		t.Error(`{"note": null} — Empty()`)
	}
}

// fullPatch — все 14 полей присланы; nullable — null, чтобы круг прошёл и через Null.
func fullPatch() Patch {
	return Patch{
		Name: set("Арена <1>"), Address: set("ул. Мира, 1"), Location: set(Point{55.123456789, -179.999}),
		DistrictID: null[uuid.UUID](), Surface: set(SurfaceRubber), Kind: set(KindIndoor),
		Formats: set([]Format{Format5x5, Format11x11}), HasLighting: set(true), HasChangingRooms: set(false),
		HasParking: set(true), Bookable: set(false), Free: set(true), PricePerHourMinor: null[int64](),
		Note: null[string](),
	}
}

func TestPatchJSONRoundTrip(t *testing.T) {
	d := uuid.MustParse("01938000-0000-7000-8000-0000000000bb")
	withValues := fullPatch()
	withValues.DistrictID, withValues.PricePerHourMinor, withValues.Note = set(d), set(int64(1)), set("как пройти")
	for name, p := range map[string]Patch{
		"пусто":           {},
		"все поля, null":  fullPatch(),
		"все поля, знач.": withValues,
		"одно поле":       {Kind: set(KindCovered)},
	} {
		raw := p.JSON()
		got, fe := ParsePatch(raw)
		if fe != nil || !reflect.DeepEqual(got, p) {
			t.Errorf("%s: ParsePatch(%s) = %+v, %v; ждали %+v", name, raw, got, fe, p)
		}
	}
	if got := string(Patch{Note: null[string](), Free: set(false)}.JSON()); got != `{"free":false,"note":null}` {
		t.Errorf("JSON() = %s: только присланные поля, null — null", got)
	}
	if got := string(Patch{Formats: Opt[[]Format]{Set: true}}.JSON()); got != `{"formats":[]}` {
		t.Errorf("JSON() пустого набора = %s, ждали [] (не null)", got)
	}
}

// Ключи Patch.JSON() — ровно ключи CHECK pitch_edit_proposals_changes_keys (0030): хранимые changes читает тот же
// ParsePatch, лишний или переименованный ключ база отвергла бы.
func TestPatchKeysMatchMigration(t *testing.T) {
	sql, err := os.ReadFile("../../../../migrations/0030_pitches.sql")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)pitch_edit_proposals_changes_keys CHECK.*?ARRAY\[(.*?)\]`).FindSubmatch(sql)
	if m == nil {
		t.Fatal("CHECK pitch_edit_proposals_changes_keys не найден в 0030")
	}
	var want []string
	for _, k := range regexp.MustCompile(`'([a-z_]+)'`).FindAllSubmatch(m[1], -1) {
		want = append(want, string(k[1]))
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(fullPatch().JSON(), &obj); err != nil {
		t.Fatal(err)
	}
	var got []string
	for k := range obj {
		got = append(got, k)
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("ключи Patch.JSON() %v, CHECK 0030 %v", got, want)
	}
}

func TestMerge(t *testing.T) {
	cases := []struct {
		name    string
		p       Patch
		edit    func(*Fields) // ожидаемое слитое из storedFields; nil — ошибка
		changed []string
		fe      *FieldError
	}{
		{"пустой патч", Patch{}, func(*Fields) {}, nil, nil},
		{"free при сохранённой цене", Patch{Free: set(true)}, nil, nil, &FieldError{"price_per_hour_minor", "conflict"}},
		{"free и цена null", Patch{Free: set(true), PricePerHourMinor: null[int64]()},
			func(f *Fields) { f.Free, f.PricePerHourMinor = true, nil }, []string{"free", "price_per_hour_minor"}, nil},
		{"цена 0", Patch{PricePerHourMinor: set(int64(0))}, nil, nil, &FieldError{"price_per_hour_minor", "range"}},
		{"цена 10¹⁰", Patch{PricePerHourMinor: set(int64(10_000_000_000))},
			func(f *Fields) { f.PricePerHourMinor = ptr(int64(10_000_000_000)) }, []string{"price_per_hour_minor"}, nil},
		{"цена 10¹⁰+1", Patch{PricePerHourMinor: set(int64(10_000_000_001))}, nil, nil, &FieldError{"price_per_hour_minor", "range"}},
		{"name 80", Patch{Name: set(strings.Repeat("я", 80))},
			func(f *Fields) { f.Name = strings.Repeat("я", 80) }, []string{"name"}, nil},
		{"name 81", Patch{Name: set(strings.Repeat("я", 81))}, nil, nil, &FieldError{"name", "length"}},
		{"address 200", Patch{Address: set(strings.Repeat("д", 200))},
			func(f *Fields) { f.Address = strings.Repeat("д", 200) }, []string{"address"}, nil},
		{"address 201", Patch{Address: set(strings.Repeat("д", 201))}, nil, nil, &FieldError{"address", "length"}},
		{"note 300", Patch{Note: set(strings.Repeat("н", 300))},
			func(f *Fields) { f.Note = ptr(strings.Repeat("н", 300)) }, []string{"note"}, nil},
		{"note 301", Patch{Note: set(strings.Repeat("н", 301))}, nil, nil, &FieldError{"note", "length"}},
		{"note с переводом строки", Patch{Note: set("вход\nсо двора")}, nil, nil, &FieldError{"note", "format"}},
		{"note null", Patch{Note: null[string]()}, func(f *Fields) { f.Note = nil }, []string{"note"}, nil},
		{"lat 90.000001", Patch{Location: set(Point{90.000001, 37})}, nil, nil, &FieldError{"location", "range"}},
		{"formats пусто", Patch{Formats: set([]Format{})}, nil, nil, &FieldError{"formats", "length"}},
		{"formats 7", Patch{Formats: set(append(append([]Format{}, formats...), Format6x6))}, nil, nil, &FieldError{"formats", "length"}},
		{"formats повтор", Patch{Formats: set([]Format{Format6x6, Format6x6})}, nil, nil, &FieldError{"formats", "format"}},
		{"formats неизвестное", Patch{Formats: set([]Format{"3x3"})}, nil, nil, &FieldError{"formats", "enum"}},
		{"surface неизвестное", Patch{Surface: set(Surface("ice"))}, nil, nil, &FieldError{"surface", "enum"}},
		{"name null", Patch{Name: null[string]()}, nil, nil, &FieldError{"name", "required"}},
		{"location null", Patch{Location: null[Point]()}, nil, nil, &FieldError{"location", "required"}},
		{"флаг null", Patch{Bookable: null[bool]()}, nil, nil, &FieldError{"bookable", "required"}},
		// изменённые — ровно реально отличающиеся
		{"те же значения", Patch{Name: set("  Арена на Тюленева "), Formats: set([]Format{Format7x7, Format5x5}),
			Kind: set(KindOutdoor), Bookable: set(true), PricePerHourMinor: set(int64(1500))}, func(*Fields) {}, nil, nil},
		{"одно из многих", Patch{Name: set("Арена на Тюленева"), Kind: set(KindCovered), HasParking: set(false)},
			func(f *Fields) { f.Kind = KindCovered }, []string{"kind"}, nil},
		{"formats — порядок сетки", Patch{Formats: set([]Format{Format11x11, Format5x5})},
			func(f *Fields) { f.Formats = []Format{Format5x5, Format11x11} }, []string{"formats"}, nil},
		{"сдвиг пина", Patch{Location: set(Point{55.6339001, 37.5167})},
			func(f *Fields) { f.Location.Lat = 55.6339001 }, []string{"location"}, nil},
		{"все поля", Patch{Name: set("Новое"), Address: set("ул. Мира, 1"), Location: set(Point{55, 37}),
			DistrictID: null[uuid.UUID](), Surface: set(SurfaceSand), Kind: set(KindCovered),
			Formats: set([]Format{Format6x6}), HasLighting: set(true), HasChangingRooms: set(true),
			HasParking: set(true), Bookable: set(false), Free: set(true), PricePerHourMinor: null[int64](), Note: set("Тут")},
			func(f *Fields) {
				*f = Fields{Name: "Новое", Address: "ул. Мира, 1", Location: Point{55, 37}, Surface: SurfaceSand,
					Kind: KindCovered, Formats: []Format{Format6x6}, HasLighting: true, HasChangingRooms: true,
					HasParking: true, Free: true, Note: ptr("Тут")}
			},
			[]string{"name", "address", "location", "district_id", "surface", "kind", "formats", "has_lighting",
				"has_changing_rooms", "has_parking", "bookable", "free", "price_per_hour_minor", "note"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cur := storedFields()
			got, changed, fe := Merge(cur, c.p)
			if !reflect.DeepEqual(fe, c.fe) {
				t.Fatalf("Merge: ошибка %v, ждали %v", fe, c.fe)
			}
			if c.fe != nil {
				return
			}
			want := storedFields()
			c.edit(&want)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("Merge = %+v, ждали %+v", got, want)
			}
			if !slices.Equal(changed, c.changed) {
				t.Errorf("изменённые = %v, ждали %v", changed, c.changed)
			}
			if !reflect.DeepEqual(cur, storedFields()) {
				t.Errorf("Merge изменил сохранённое: %+v", cur)
			}
		})
	}
}

// Текст проверяется только у реально изменённых полей: сохранённое название, которое не прошло бы расширенный
// стоп-лист, не мешает править соседние поля и не мешает форме, присылающей все поля.
func TestMergeChecksOnlyChangedText(t *testing.T) {
	cur := storedFields()
	cur.Name = "Fuck Arena"
	if _, changed, fe := Merge(cur, Patch{Name: set("Fuck Arena"), Kind: set(KindIndoor)}); fe != nil ||
		!slices.Equal(changed, []string{"kind"}) {
		t.Fatalf("неизменённое название проверено: %v, %v", changed, fe)
	}
	if _, _, fe := Merge(cur, Patch{Name: set("Fuck Arena 2")}); !reflect.DeepEqual(fe, &FieldError{"name", "content"}) {
		t.Fatalf("изменённое название: %v, ждали content", fe)
	}
}

// Слитое не делит память с сохранённым: запись в результат не меняет cur.
func TestMergeNoAliasing(t *testing.T) {
	cur := storedFields()
	got, _, fe := Merge(cur, Patch{Kind: set(KindIndoor)})
	if fe != nil {
		t.Fatal(fe)
	}
	got.Formats[0] = "x"
	*got.PricePerHourMinor = 1
	*got.Note = "x"
	got.DistrictID[0] = 0xff
	if !reflect.DeepEqual(cur, storedFields()) {
		t.Fatalf("Merge делит память с сохранённым: %+v", cur)
	}
}

func TestDiff(t *testing.T) {
	cur := storedFields()
	cases := []struct {
		name string
		p    Patch
		want Patch
	}{
		{"всё совпало", Patch{Name: set(" Арена на Тюленева "), Address: set(cur.Address), Location: set(cur.Location),
			DistrictID: set(*cur.DistrictID), Surface: set(cur.Surface), Kind: set(cur.Kind),
			Formats: set([]Format{Format7x7, Format5x5}), HasLighting: set(false), HasChangingRooms: set(false),
			HasParking: set(false), Bookable: set(true), Free: set(false), PricePerHourMinor: set(int64(1500)),
			Note: set("вход со двора")}, Patch{}},
		{"совпавшие выброшены", Patch{Name: set("Арена на Тюленева"), Kind: set(KindIndoor), Bookable: set(true)},
			Patch{Kind: set(KindIndoor)}},
		{"formats другим набором", Patch{Formats: set([]Format{Format11x11, Format5x5})},
			Patch{Formats: set([]Format{Format5x5, Format11x11})}},
		{"сдвиг пина — правка", Patch{Location: set(Point{cur.Location.Lat, cur.Location.Lon + 1e-9})},
			Patch{Location: set(Point{cur.Location.Lat, cur.Location.Lon + 1e-9})}},
		{"null у заданного — правка", Patch{Note: null[string](), PricePerHourMinor: null[int64]()},
			Patch{Note: null[string](), PricePerHourMinor: null[int64]()}},
		{"текст — в форме хранения", Patch{Note: set("  во двор  ")}, Patch{Note: set("во двор")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Diff(cur, c.p)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Diff = %+v, ждали %+v", got, c.want)
			}
			if reflect.DeepEqual(c.want, Patch{}) != got.Empty() {
				t.Fatalf("Empty() = %v", got.Empty())
			}
		})
	}
	// null у незаданного — совпадение
	empty := validFields()
	if got := Diff(empty, Patch{Note: null[string](), DistrictID: null[uuid.UUID](), PricePerHourMinor: null[int64]()}); !got.Empty() {
		t.Fatalf("null у незаданного не выброшен: %+v", got)
	}
}
