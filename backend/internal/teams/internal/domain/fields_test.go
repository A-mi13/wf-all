package domain

import (
	"strings"
	"testing"
	"time"
)

// Невидимые и bidi-символы — через rune: в исходнике их не видно глазами.
var (
	rlo  = string(rune(0x202E)) // RIGHT-TO-LEFT OVERRIDE
	zwsp = string(rune(0x200B)) // ZERO WIDTH SPACE
)

func ptr[T any](v T) *T { return &v }

// TestConstants — константы спеки §3.3, §11.1 и Р46: правятся только вместе с этим тестом.
func TestConstants(t *testing.T) {
	ints := []struct {
		name      string
		got, want int
	}{
		{"NameMin", NameMin, 2}, {"NameMax", NameMax, 40}, {"DescriptionMax", DescriptionMax, 300},
		{"MessageMax", MessageMax, 200}, {"MaxAge", MaxAge, 99}, {"ShirtMin", ShirtMin, 1},
		{"ShirtMax", ShirtMax, 99}, {"SlugMax", SlugMax, 100},
	}
	for _, c := range ints {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
	day := 24 * time.Hour
	durs := []struct {
		name      string
		got, want time.Duration
	}{
		{"LinkTTL", LinkTTL, 30 * day}, {"InvitationTTL", InvitationTTL, 14 * day},
		{"RequestTTL", RequestTTL, 30 * day}, {"Cooldown", Cooldown, 7 * day},
		{"RenameEvery", RenameEvery, 90 * day}, {"ThresholdsEvery", ThresholdsEvery, day},
	}
	for _, c := range durs {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.name, c.got, c.want)
		}
	}
	want := []Color{"white", "black", "red", "blue", "navy", "sky", "green", "yellow", "orange", "purple", "maroon",
		"grey"}
	if strings.Join(colorStrings(Colors), ",") != strings.Join(colorStrings(want), ",") {
		t.Errorf("Colors = %v, want %v (R12)", Colors, want)
	}
}

func colorStrings(cs []Color) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = string(c)
	}
	return out
}

func TestRosterBounds(t *testing.T) {
	cases := []struct {
		f      Format
		lo, hi int
		ok     bool
	}{
		{Format5x5, 5, 12, true}, {Format6x6, 6, 14, true}, {Format7x7, 7, 16, true},
		{Format8x8, 8, 18, true}, {Format9x9, 9, 20, true}, {Format11x11, 11, 25, true},
		{"4x4", 0, 0, false}, {"", 0, 0, false}, {"5X5", 0, 0, false},
	}
	for _, c := range cases {
		lo, hi, ok := RosterBounds(c.f)
		if lo != c.lo || hi != c.hi || ok != c.ok {
			t.Errorf("RosterBounds(%q) = %d, %d, %v; want %d, %d, %v", c.f, lo, hi, ok, c.lo, c.hi, c.ok)
		}
	}
}

// textCase — вход, ожидаемая форма хранения и ошибка (nil — годно).
type textCase struct {
	name, in, want string
	err            *FieldError
}

func runText(t *testing.T, fn func(string) (string, *FieldError), cases []textCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, fe := fn(c.in)
			if (fe == nil) != (c.err == nil) || fe != nil && *fe != *c.err {
				t.Fatalf("ошибка = %v, want %v", fe, c.err)
			}
			if fe == nil && got != c.want {
				t.Fatalf("форма = %q, want %q", got, c.want)
			}
		})
	}
}

func TestCleanName(t *testing.T) {
	length := &FieldError{FieldName, RuleLength}
	format := &FieldError{FieldName, RuleFormat}
	content := &FieldError{FieldName, RuleContent}
	runText(t, CleanName, []textCase{
		{"один символ", "Б", "", length},
		{"два символа", "Бы", "Бы", nil},
		{"пусто", "", "", length},
		{"одни пробелы", "   ", "", length},
		{"40 символов", strings.Repeat("я", 40), strings.Repeat("я", 40), nil},
		{"41 символ", strings.Repeat("я", 41), "", length},
		// длина — по NFC: 40 «ё» из двух кодовых точек каждая (80 в NFD) — годно, хранится составными
		{"40 NFD → NFC", strings.Repeat("\u0435\u0308", 40), strings.Repeat("ё", 40), nil},
		{"№ сохраняется", "Школа №25", "Школа №25", nil},
		{"крайние пробелы", "  Быки  ", "Быки", nil},
		{"перевод строки", "Бы\nки", "", format},
		{"bidi", "Быки" + rlo + "ок", "", format},
		{"невидимый", "Бы" + zwsp + "ки", "", format},
		{"ссылка", "vk.com/byki", "", content},
		{"телефон 7 цифр", "Быки 999-12-34", "", content},
		{"мат", "Fuck FC", "", content},
	})
}

func TestCleanDescription(t *testing.T) {
	length := &FieldError{FieldDescription, RuleLength}
	runText(t, CleanDescription, []textCase{
		{"пусто — нет описания", "", "", nil},
		{"одни пробелы — нет описания", "   ", "", nil},
		{"300", strings.Repeat("д", 300), strings.Repeat("д", 300), nil},
		{"301", strings.Repeat("д", 301), "", length},
		{"крайние пробелы", "  Играем по средам ", "Играем по средам", nil},
		{"перевод строки", "строка\nвторая", "", &FieldError{FieldDescription, RuleFormat}},
		{"ссылка", "пишите t.me/byki", "", &FieldError{FieldDescription, RuleContent}},
	})
}

func TestCleanMessage(t *testing.T) {
	format := &FieldError{FieldMessage, RuleFormat}
	runText(t, CleanMessage, []textCase{
		{"пусто — нет сообщения", "", "", nil},
		{"одни пробелы — нет сообщения", "  ", "", nil},
		{"200", strings.Repeat("м", 200), strings.Repeat("м", 200), nil},
		{"201", strings.Repeat("м", 201), "", &FieldError{FieldMessage, RuleLength}},
		{"перевод строки", "мне 15\nиграю", "", format},
		{"bidi", "мне 15" + rlo, "", format},
		{"невидимый", "мне" + zwsp + "15", "", format},
		{"только невидимый", zwsp, "", format},
		{"годное", "мне 15, играю в защите", "мне 15, играю в защите", nil},
		// содержимое не проверяется (Р23)
		{"телефон не проверяется", "звоните 8 900 123 45 67", "звоните 8 900 123 45 67", nil},
		{"NFC", "\u0415\u0308ж", "Ёж", nil},
	})
}

func TestValidateSettings(t *testing.T) {
	const signup = 14
	base := func() Settings { return Settings{Format: Format7x7, RosterLimit: 16} }
	cases := []struct {
		name string
		edit func(*Settings)
		want *FieldError
	}{
		{"годное без порогов и цветов", func(*Settings) {}, nil},
		{"формат пуст", func(s *Settings) { s.Format = "" }, &FieldError{FieldPrimaryFormat, RuleRequired}},
		{"формат неизвестен", func(s *Settings) { s.Format = "4x4" }, &FieldError{FieldPrimaryFormat, RuleEnum}},
		{"лимит не проверяется (RosterLimitOK)", func(s *Settings) { s.RosterLimit = 99 }, nil},
		{"min = min_signup_age", func(s *Settings) { s.MinAge = ptr(signup) }, nil},
		{"min на 1 меньше", func(s *Settings) { s.MinAge = ptr(signup - 1) }, &FieldError{FieldMinAge, RuleRange}},
		{"min 100", func(s *Settings) { s.MinAge = ptr(100) }, &FieldError{FieldMinAge, RuleRange}},
		{"min = max", func(s *Settings) { s.MinAge, s.MaxAge = ptr(16), ptr(16) }, nil},
		{"min > max", func(s *Settings) { s.MinAge, s.MaxAge = ptr(17), ptr(16) }, &FieldError{FieldMaxAge, RuleRange}},
		{"max 99", func(s *Settings) { s.MaxAge = ptr(99) }, nil},
		{"max 100", func(s *Settings) { s.MaxAge = ptr(100) }, &FieldError{FieldMaxAge, RuleRange}},
		{"max ниже min_signup_age", func(s *Settings) { s.MaxAge = ptr(signup - 1) }, &FieldError{FieldMaxAge, RuleRange}},
		{"цвета годные", func(s *Settings) { s.Colors = &[2]Color{ColorWhite, ColorMaroon} }, nil},
		{"цвета одинаковые", func(s *Settings) { s.Colors = &[2]Color{ColorRed, ColorRed} },
			&FieldError{FieldColors, RuleConflict}},
		{"цвет не из списка", func(s *Settings) { s.Colors = &[2]Color{"pink", ColorRed} },
			&FieldError{FieldColors, RuleEnum}},
		{"второй цвет не из списка", func(s *Settings) { s.Colors = &[2]Color{ColorRed, "pink"} },
			&FieldError{FieldColors, RuleEnum}},
		{"цвет пуст", func(s *Settings) { s.Colors = &[2]Color{ColorRed, ""} }, &FieldError{FieldColors, RuleEnum}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := base()
			c.edit(&s)
			got := ValidateSettings(s, signup)
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				t.Fatalf("ValidateSettings = %v, want %v", got, c.want)
			}
		})
	}
}

func TestRosterLimitOK(t *testing.T) {
	cases := []struct {
		f             Format
		limit, active int
		want          bool
	}{
		{Format7x7, 16, 0, true},
		{Format7x7, 17, 0, false},
		{Format7x7, 7, 0, true},
		{Format7x7, 6, 0, false},
		{Format8x8, 8, 9, false},
		{Format8x8, 9, 9, true},
		{"4x4", 5, 0, false},
	}
	for _, c := range cases {
		if got := RosterLimitOK(c.f, c.limit, c.active); got != c.want {
			t.Errorf("RosterLimitOK(%s, %d, %d) = %v, want %v", c.f, c.limit, c.active, got, c.want)
		}
	}
	if !OverLimit(6, 5) {
		t.Error("OverLimit(6, 5) = false, want true")
	}
	if OverLimit(5, 5) {
		t.Error("OverLimit(5, 5) = true, want false")
	}
}

func TestThresholdsChanged(t *testing.T) {
	cases := []struct {
		name     string
		old, new Settings
		want     bool
	}{
		{"оба без порогов", Settings{}, Settings{}, false},
		{"те же значения, другие указатели", Settings{MinAge: ptr(14), MaxAge: ptr(17)},
			Settings{MinAge: ptr(14), MaxAge: ptr(17)}, false},
		{"min появился", Settings{}, Settings{MinAge: ptr(14)}, true},
		{"min снят", Settings{MinAge: ptr(14)}, Settings{}, true},
		{"min изменился", Settings{MinAge: ptr(14)}, Settings{MinAge: ptr(15)}, true},
		{"max изменился", Settings{MaxAge: ptr(17)}, Settings{MaxAge: ptr(18)}, true},
		{"прочие поля не в счёт", Settings{Format: Format5x5, RosterLimit: 5},
			Settings{Format: Format7x7, RosterLimit: 16, Description: ptr("x"), Colors: &[2]Color{ColorRed, ColorBlue}},
			false},
	}
	for _, c := range cases {
		if got := ThresholdsChanged(c.old, c.new); got != c.want {
			t.Errorf("%s: ThresholdsChanged = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestDisplayName(t *testing.T) {
	if got := DisplayName("Быки", "Ставрополь"); got != "Быки Ставрополь" {
		t.Fatalf("DisplayName = %q", got)
	}
}

func TestRespelling(t *testing.T) {
	for _, c := range []struct {
		cur, next string
		want      bool
	}{
		{"фк спартак", "ФК Спартак", true},
		{"Шпак", "Шпак!", true},
		{"Ежи", "Ёжи", true},
		{"Спартак2", "Спартак-2", true},
		{"Byki", "Ｂｙｋｉ", true},
		{"Быки", "Быки 🐂", true}, // эмодзи не меняет название по смыслу
		{"Ολυμπιακός", "Παναθηναϊκός", false},
		{"Ολυμπιακός", "ΟΛΥΜΠΙΑΚΟΣ", true},
		{"Быки 🐂 東京", "Быки 🐂 大阪", false},
		{"Сокіл", "Сокол", false},
		{"Быки", "Волки", false},
		{"🐂🐂", "🐂", false}, // пустой скелет — не исправление
	} {
		if got := Respelling(c.cur, c.next); got != c.want {
			t.Errorf("Respelling(%q, %q) = %v, want %v", c.cur, c.next, got, c.want)
		}
	}
}
