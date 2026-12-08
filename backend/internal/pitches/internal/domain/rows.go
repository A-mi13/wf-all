package domain

import "github.com/google/uuid"

// EditRow — строка предложения «Поле · Сейчас · Предлагают» (схема PitchEditRow): имя поля §3.3 и значения в форме
// PitchUpdate (location — {lat, lon}, formats — массив, нет значения — nil).
type EditRow struct {
	Field             string
	Current, Proposed any
}

// EditRows — строки предложения p к текущему состоянию cur (спека §3.4 п. 3): только поля, где «предлагают» ≠
// «сейчас» (Diff — та же форма сравнения, что при подаче), в порядке §3.3. Пусто — всё уже совпало.
func EditRows(cur Fields, p Patch) []EditRow {
	d := Diff(cur, p)
	now := patchOf(cur)
	nf, df := now.fields(), d.fields()
	out := []EditRow{}
	for i, f := range df {
		if f.set() {
			out = append(out, EditRow{Field: f.name(), Current: nf[i].value(), Proposed: f.value()})
		}
	}
	return out
}

// patchOf — все поля cur как присланные значения (нет значения у необязательного — null).
func patchOf(f Fields) Patch {
	opt := func(p *string) Opt[string] {
		if p == nil {
			return Opt[string]{Set: true, Null: true}
		}
		return Opt[string]{Set: true, V: *p}
	}
	p := Patch{
		Name: given(f.Name), Address: given(f.Address), Location: given(f.Location), Surface: given(f.Surface),
		Kind: given(f.Kind), Formats: given(f.Formats), HasLighting: given(f.HasLighting),
		HasChangingRooms: given(f.HasChangingRooms), HasParking: given(f.HasParking), Bookable: given(f.Bookable),
		Free: given(f.Free), Note: opt(f.Note),
		DistrictID:        Opt[uuid.UUID]{Set: true, Null: f.DistrictID == nil},
		PricePerHourMinor: Opt[int64]{Set: true, Null: f.PricePerHourMinor == nil},
	}
	if f.DistrictID != nil {
		p.DistrictID.V = *f.DistrictID
	}
	if f.PricePerHourMinor != nil {
		p.PricePerHourMinor.V = *f.PricePerHourMinor
	}
	return p
}

func given[T any](v T) Opt[T] { return Opt[T]{Set: true, V: v} }
