package domain

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

// Составные и невидимые символы — через rune: в исходнике их не видно глазами.
var (
	diaeresis = string(rune(0x0308)) // COMBINING DIAERESIS: «е» + он = «ё» в NFD
	nbsp      = string(rune(0x00A0)) // NO-BREAK SPACE
	ideoSpace = string(rune(0x3000)) // IDEOGRAPHIC SPACE
)

// Тексты поля хранятся «как ввели» в NFC (решение пользователя П10): «№», «½», лигатуры не раскрываются, NFD
// собирается, крайние пробелы (и U+00A0, U+3000) обрезаются; длина — символов хранимой формы.
func TestValidateNewKeepsNFC(t *testing.T) {
	f := validFields()
	note := nbsp + "Вход со двора, ½ этажа" + ideoSpace
	f.Name, f.Address, f.Note = "  Школа №25 ", "ул. Е"+diaeresis+"лочная, 1", &note
	got, fe := ValidateNew(f)
	if fe != nil {
		t.Fatalf("ValidateNew: %v", fe)
	}
	if got.Name != "Школа №25" || got.Address != "ул. Ёлочная, 1" || *got.Note != "Вход со двора, ½ этажа" {
		t.Fatalf("форма хранения: %+q %+q %+q", got.Name, got.Address, *got.Note)
	}
	for _, c := range []struct {
		name string
		in   string
		want *FieldError
	}{
		{"name 80 с «№»", "№" + strings.Repeat("я", 79), nil},
		{"name 80 с «№» и пробелами NBSP, U+3000 по краям", nbsp + ideoSpace + strings.Repeat("№", 80) + ideoSpace + nbsp, nil},
		{"name 81 с «№»", "№" + strings.Repeat("я", 80), &FieldError{NameName, RuleLength}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := validFields()
			f.Name = c.in
			if _, fe := ValidateNew(f); !reflect.DeepEqual(fe, c.want) {
				t.Fatalf("ValidateNew = %v, ждали %v", fe, c.want)
			}
		})
	}
}

// Прислано то же значение в другой форме нормализации (NFD) — изменения нет ни у Merge, ни у Diff: сравнение идёт с
// хранимой NFC-формой. Новое значение с «№» хранится с «№».
func TestMergeDiffNFC(t *testing.T) {
	cur := storedFields()
	cur.Name = "Ёлка №1"
	nfd := "Е" + diaeresis + "лка №1"
	if _, changed, fe := Merge(cur, Patch{Name: set(" " + nfd + nbsp)}); fe != nil || len(changed) != 0 {
		t.Fatalf("Merge того же в NFD: изменено %v, ошибка %v", changed, fe)
	}
	if d := Diff(cur, Patch{Name: set(nfd)}); !d.Empty() {
		t.Fatalf("Diff того же в NFD не пуст: %+v", d)
	}
	got, changed, fe := Merge(cur, Patch{Name: set("Школа №25"), Note: set("½ этажа")})
	if fe != nil || got.Name != "Школа №25" || *got.Note != "½ этажа" || !slices.Equal(changed, []string{NameName, NameNote}) {
		t.Fatalf("Merge: %+q %+q %v %v", got.Name, *got.Note, changed, fe)
	}
	if d := Diff(cur, Patch{Address: set("ул. Е" + diaeresis + "лочная")}); d.Address.V != "ул. Ёлочная" {
		t.Fatalf("Diff: адрес не в NFC: %+q", d.Address.V)
	}
}
