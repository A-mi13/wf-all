package domain

import (
	"reflect"
	"testing"
)

// Таблица спеки §3.7 — все 24 сочетания явно, без копирования из кода; первый класс — рекомендованный.
func TestShoesTable(t *testing.T) {
	type key struct {
		s Surface
		k Kind
	}
	fgTF, agTF, tfFG, tfIC := []ShoeClass{"fg_sg", "tf"}, []ShoeClass{"ag", "tf"}, []ShoeClass{"tf", "fg_sg"}, []ShoeClass{"tf", "ic"}
	ic, sand := []ShoeClass{"ic"}, []ShoeClass{"barefoot_sand"}
	want := map[key][]ShoeClass{
		{"natural", "outdoor"}: fgTF, {"natural", "covered"}: fgTF, {"natural", "indoor"}: fgTF,
		{"artificial", "outdoor"}: agTF, {"artificial", "covered"}: agTF, {"artificial", "indoor"}: agTF,
		{"ground", "outdoor"}: tfFG, {"ground", "covered"}: tfFG, {"ground", "indoor"}: tfFG,
		{"asphalt", "outdoor"}: tfIC, {"asphalt", "covered"}: tfIC, {"asphalt", "indoor"}: tfIC,
		{"rubber", "outdoor"}: tfIC, {"rubber", "covered"}: tfIC, {"rubber", "indoor"}: ic,
		{"parquet", "outdoor"}: ic, {"parquet", "covered"}: ic, {"parquet", "indoor"}: ic,
		{"sport_floor", "outdoor"}: ic, {"sport_floor", "covered"}: ic, {"sport_floor", "indoor"}: ic,
		{"sand", "outdoor"}: sand, {"sand", "covered"}: sand, {"sand", "indoor"}: sand,
	}
	if len(want) != 24 || len(surfaces)*len(kinds) != 24 {
		t.Fatalf("сочетаний: эталон %d, перечисления %d×%d — новое значение без строки таблицы", len(want), len(surfaces), len(kinds))
	}
	for _, s := range surfaces {
		for _, k := range kinds {
			if got := Shoes(s, k); !reflect.DeepEqual(got, want[key{s, k}]) {
				t.Errorf("Shoes(%s, %s) = %v, по таблице §3.7 %v", s, k, got, want[key{s, k}])
			}
		}
	}
	// результат — копия: запись в него не портит таблицу
	Shoes(SurfaceRubber, KindIndoor)[0] = "x"
	if got := Shoes(SurfaceRubber, KindIndoor); !reflect.DeepEqual(got, ic) {
		t.Errorf("таблица испорчена записью в результат: %v", got)
	}
	if got := Shoes("ice", KindOutdoor); got != nil {
		t.Errorf("неизвестное покрытие = %v, ждали nil", got)
	}
}

// Таблица без строки сочетания или с повтором — паника на старте (init зовёт buildShoes).
func TestBuildShoesPanics(t *testing.T) {
	full := append([]shoeRow{}, shoeRows...)
	noClasses := append([]shoeRow{}, full...)
	noClasses[len(noClasses)-1].shoes = nil
	for name, rows := range map[string][]shoeRow{
		"нет строки":   full[:len(full)-1],
		"повтор":       append(append([]shoeRow{}, full...), full[0]),
		"пустой класс": noClasses,
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: buildShoes не паниковал", name)
				}
			}()
			buildShoes(rows)
		}()
	}
}
