package domain

import (
	"encoding/json"
	"testing"
)

// Строки предложения (спека §3.4 п. 3, getPitchEditProposalAdmin): только поля, где «предлагают» ≠ «сейчас», в порядке
// §3.3; значения — в форме PitchUpdate (location — {lat, lon}, null — нет значения); текущее — из cur.
func TestEditRows(t *testing.T) {
	cur := storedFields() // заметка «вход со двора», цена 1500, район
	p := Patch{
		Name:              set(cur.Name),                         // совпало — скрыто
		Note:              set("вход со стороны парка"),          // изменилось
		Location:          set(Point{Lat: 45.5, Lon: 41.25}),     // изменилось
		Surface:           set(cur.Surface),                      // совпало — скрыто
		Formats:           set([]Format{Format11x11, Format5x5}), // изменилось, в порядке сетки
		PricePerHourMinor: null[int64](),                         // убрать цену
	}
	rows := EditRows(cur, p)
	got, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	want := `[{"Field":"location","Current":{"lat":` + num(cur.Location.Lat) + `,"lon":` + num(cur.Location.Lon) +
		`},"Proposed":{"lat":45.5,"lon":41.25}},` +
		`{"Field":"formats","Current":["5x5","7x7"],"Proposed":["5x5","11x11"]},` +
		`{"Field":"price_per_hour_minor","Current":1500,"Proposed":null},` +
		`{"Field":"note","Current":"вход со двора","Proposed":"вход со стороны парка"}]`
	if string(got) != want {
		t.Fatalf("строки:\n%s\nждали:\n%s", got, want)
	}
	if rows := EditRows(cur, Patch{Note: set(*cur.Note), DistrictID: set(*cur.DistrictID)}); len(rows) != 0 {
		t.Fatalf("всё совпало — строк нет, а %+v", rows)
	}
}

func num(f float64) string {
	b, _ := json.Marshal(f)
	return string(b)
}
