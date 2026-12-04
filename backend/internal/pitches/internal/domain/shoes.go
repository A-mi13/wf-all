package domain

import (
	"fmt"
	"slices"
)

// shoeRow — строка таблицы §3.7: покрытие, типы площадки, классы обуви (первый — рекомендованный).
type shoeRow struct {
	surface Surface
	kinds   []Kind
	shoes   []ShoeClass
}

var (
	outdoorCovered = []Kind{KindOutdoor, KindCovered}
	anyKind        = []Kind{KindOutdoor, KindCovered, KindIndoor}
)

// shoeRows — таблица спеки §3.7. Новое покрытие или тип без строки здесь — паника на старте (buildShoes).
var shoeRows = []shoeRow{
	{SurfaceNatural, anyKind, []ShoeClass{ShoeFGSG, ShoeTF}},
	{SurfaceArtificial, anyKind, []ShoeClass{ShoeAG, ShoeTF}},
	{SurfaceGround, anyKind, []ShoeClass{ShoeTF, ShoeFGSG}},
	{SurfaceAsphalt, anyKind, []ShoeClass{ShoeTF, ShoeIC}},
	{SurfaceRubber, outdoorCovered, []ShoeClass{ShoeTF, ShoeIC}},
	{SurfaceRubber, []Kind{KindIndoor}, []ShoeClass{ShoeIC}}, // в зале резина — наливной пол
	{SurfaceParquet, anyKind, []ShoeClass{ShoeIC}},
	{SurfaceSportFloor, anyKind, []ShoeClass{ShoeIC}},
	{SurfaceSand, anyKind, []ShoeClass{ShoeBarefootSand}},
}

type shoeKey struct {
	s Surface
	k Kind
}

var shoes = buildShoes(shoeRows)

// buildShoes — таблица по сочетаниям; каждое Surface × Kind — ровно одна строка с непустым списком, иначе паника
// (ошибка программиста: новое значение перечисления без строки таблицы).
func buildShoes(rows []shoeRow) map[shoeKey][]ShoeClass {
	m := make(map[shoeKey][]ShoeClass, len(surfaces)*len(kinds))
	for _, r := range rows {
		for _, k := range r.kinds {
			key := shoeKey{r.surface, k}
			if _, dup := m[key]; dup || len(r.shoes) == 0 {
				panic(fmt.Sprintf("pitches/domain: таблица обуви: строка %s/%s повторена или пуста", r.surface, k))
			}
			m[key] = r.shoes
		}
	}
	for _, s := range surfaces {
		for _, k := range kinds {
			if _, ok := m[shoeKey{s, k}]; !ok {
				panic(fmt.Sprintf("pitches/domain: таблица обуви: нет строки %s/%s", s, k))
			}
		}
	}
	return m
}

// Shoes — классы обуви для покрытия и типа (спека §3.7), первый — рекомендованный; копия. Неизвестное сочетание —
// nil.
func Shoes(s Surface, k Kind) []ShoeClass { return slices.Clone(shoes[shoeKey{s, k}]) }
