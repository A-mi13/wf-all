package domain

import (
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Невидимые и bidi-символы — через rune: в исходнике их не видно глазами.
var (
	rlo  = string(rune(0x202E)) // RIGHT-TO-LEFT OVERRIDE
	zwsp = string(rune(0x200B)) // ZERO WIDTH SPACE
)

// validFields — годное поле (спека §3.3).
func validFields() Fields {
	return Fields{
		Name:     "Арена на Тюленева",
		Address:  "117465, Москва, ул. Генерала Тюленева, д. 4",
		Location: Point{Lat: 55.6339, Lon: 37.5167},
		Surface:  SurfaceArtificial,
		Kind:     KindOutdoor,
		Formats:  []Format{Format5x5, Format7x7},
		Bookable: true,
	}
}

func TestValidateNew(t *testing.T) {
	price := func(v int64) *int64 { return &v }
	text := func(s string) *string { return &s }
	cases := []struct {
		name string
		edit func(*Fields)
		want *FieldError // nil — годно
	}{
		{"годное", func(*Fields) {}, nil},
		{"name 80", func(f *Fields) { f.Name = strings.Repeat("я", 80) }, nil},
		{"name 81", func(f *Fields) { f.Name = strings.Repeat("я", 81) }, &FieldError{"name", "length"}},
		{"name пусто", func(f *Fields) { f.Name = "   " }, &FieldError{"name", "length"}},
		{"name с телефоном", func(f *Fields) { f.Name = "Звони 999-12-34" }, &FieldError{"name", "content"}},
		{"address 200", func(f *Fields) { f.Address = strings.Repeat("д", 200) }, nil},
		{"address 201", func(f *Fields) { f.Address = strings.Repeat("д", 201) }, &FieldError{"address", "length"}},
		{"address с телефоном", func(f *Fields) { f.Address = "+7 (495) 123-45-67" }, &FieldError{"address", "content"}},
		{"note 300", func(f *Fields) { f.Note = text(strings.Repeat("н", 300)) }, nil},
		{"note 301", func(f *Fields) { f.Note = text(strings.Repeat("н", 301)) }, &FieldError{"note", "length"}},
		{"note пусто", func(f *Fields) { f.Note = text("") }, &FieldError{"note", "length"}},
		{"note в две строки", func(f *Fields) { f.Note = text("вход\nсо двора") }, &FieldError{"note", "format"}},
		{"lat 90", func(f *Fields) { f.Location.Lat = 90 }, nil},
		{"lat 90.000001", func(f *Fields) { f.Location.Lat = 90.000001 }, &FieldError{"location", "range"}},
		{"lat −90.000001", func(f *Fields) { f.Location.Lat = -90.000001 }, &FieldError{"location", "range"}},
		{"lon −180", func(f *Fields) { f.Location.Lon = -180 }, nil},
		{"lon 180.000001", func(f *Fields) { f.Location.Lon = 180.000001 }, &FieldError{"location", "range"}},
		{"surface неизвестное", func(f *Fields) { f.Surface = "ice" }, &FieldError{"surface", "enum"}},
		{"kind неизвестное", func(f *Fields) { f.Kind = "roof" }, &FieldError{"kind", "enum"}},
		{"formats пусто", func(f *Fields) { f.Formats = []Format{} }, &FieldError{"formats", "length"}},
		{"formats nil", func(f *Fields) { f.Formats = nil }, &FieldError{"formats", "length"}},
		{"formats 6", func(f *Fields) { f.Formats = append([]Format{}, formats...) }, nil},
		{"formats 7", func(f *Fields) { f.Formats = append(append([]Format{}, formats...), Format5x5) }, &FieldError{"formats", "length"}},
		{"formats повтор", func(f *Fields) { f.Formats = []Format{Format5x5, Format5x5} }, &FieldError{"formats", "format"}},
		{"formats неизвестное", func(f *Fields) { f.Formats = []Format{"4x4"} }, &FieldError{"formats", "enum"}},
		{"цена 0", func(f *Fields) { f.PricePerHourMinor = price(0) }, &FieldError{"price_per_hour_minor", "range"}},
		{"цена −1", func(f *Fields) { f.PricePerHourMinor = price(-1) }, &FieldError{"price_per_hour_minor", "range"}},
		{"цена 1", func(f *Fields) { f.PricePerHourMinor = price(1) }, nil},
		{"цена 10¹⁰", func(f *Fields) { f.PricePerHourMinor = price(10_000_000_000) }, nil},
		{"цена 10¹⁰+1", func(f *Fields) { f.PricePerHourMinor = price(10_000_000_001) }, &FieldError{"price_per_hour_minor", "range"}},
		{"free с ценой", func(f *Fields) { f.Free, f.PricePerHourMinor = true, price(1500) }, &FieldError{"price_per_hour_minor", "conflict"}},
		{"free без цены", func(f *Fields) { f.Free = true }, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := validFields()
			c.edit(&f)
			_, got := ValidateNew(f)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ValidateNew = %v, ждали %v", got, c.want)
			}
		})
	}
}

// ValidateNew отдаёт форму хранения и не делит память с входом.
func TestValidateNewStorageForm(t *testing.T) {
	f := validFields()
	d, p, n := uuid.New(), int64(1500), "  вход со двора  "
	f.Name, f.Address = "  Арена  ", " ул.Мира "
	f.Formats = []Format{Format11x11, Format5x5, Format7x7}
	f.DistrictID, f.PricePerHourMinor, f.Note = &d, &p, &n
	got, fe := ValidateNew(f)
	if fe != nil {
		t.Fatalf("ValidateNew: %v", fe)
	}
	if got.Name != "Арена" || got.Address != "ул.Мира" || *got.Note != "вход со двора" {
		t.Errorf("тексты не в форме хранения: %+q %+q %+q", got.Name, got.Address, *got.Note)
	}
	if want := []Format{Format5x5, Format7x7, Format11x11}; !reflect.DeepEqual(got.Formats, want) {
		t.Errorf("formats = %v, ждали порядок сетки %v", got.Formats, want)
	}
	if got.DistrictID == f.DistrictID || got.PricePerHourMinor == f.PricePerHourMinor || *got.DistrictID != d || *got.PricePerHourMinor != p {
		t.Error("указатели результата делят память со входом или значения потеряны")
	}
	got.Formats[0] = "x"
	if f.Formats[0] != Format11x11 {
		t.Error("formats результата делит память со входом")
	}
}

func TestCheckReportComment(t *testing.T) {
	cases := []struct {
		name, in, want, rule string
	}{
		{"200", strings.Repeat("ж", 200), strings.Repeat("ж", 200), ""},
		{"201", strings.Repeat("ж", 201), "", "length"},
		{"пробелы по краям", "  на фото люди ", "на фото люди", ""},
		{"пусто", "   ", "", "length"},
		{"перевод строки", "на фото\nлюди", "", "format"},
		{"bidi", "люди" + rlo + "тут", "", "format"},
		{"невидимый", "лю" + zwsp + "ди", "", "format"},
		// содержимое не проверяется (Р35): ник и класс ребёнка, мат, ссылки — жалоба может их цитировать
		{"ник и класс", "на фото мой ребёнок, ник petya_2012, 3 класс", "на фото мой ребёнок, ник petya_2012, 3 класс", ""},
		{"ссылка и телефон", "это не то поле, см. vk.com/x, +7 999 123-45-67", "это не то поле, см. vk.com/x, +7 999 123-45-67", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, fe := CheckReportComment(c.in)
			switch {
			case c.rule == "" && (fe != nil || got != c.want):
				t.Fatalf("CheckReportComment(%+q) = %+q, %v; ждали %+q", c.in, got, fe, c.want)
			case c.rule != "" && (fe == nil || *fe != FieldError{"comment", c.rule}):
				t.Fatalf("CheckReportComment(%+q) = %v, ждали %s", c.in, fe, c.rule)
			}
		})
	}
}

// Комментарий решения модератора (решение пользователя 09.12, «как у игрока»): управляющие (и \r — перевод строки
// только \n), bidi и невидимые символы — format; переводы строк и абзацы — можно; мат, ссылки, телефоны не
// проверяются (пишет сотрудник).
func TestCheckDecisionComment(t *testing.T) {
	cases := []struct {
		name, code, in, want, rule string
	}{
		{"1000", "duplicate", strings.Repeat("ж", 1000), strings.Repeat("ж", 1000), ""},
		{"1001", "duplicate", strings.Repeat("ж", 1001), "", "length"},
		{"пусто без other", "duplicate", "  \n ", "", ""},
		{"пусто при other", ReasonOther, "  \n ", "", "required"},
		{"пробелы и переводы по краям", "duplicate", "\n  дубль \n", "дубль", ""},
		{"перевод строки", "duplicate", "дубль\nсм. рядом", "дубль\nсм. рядом", ""},
		{"абзац", ReasonOther, "первое\n\nвторое", "первое\n\nвторое", ""},
		{"эмодзи с ZWJ", "duplicate", "ок \U0001F468\u200D\U0001F4BB", "ок \U0001F468\u200D\U0001F4BB", ""},
		{"возврат каретки", "duplicate", "дубль\r\nрядом", "", "format"},
		{"табуляция", "duplicate", "дубль\tрядом", "", "format"},
		{"NUL", "duplicate", "дубль\x00", "", "format"},
		{"NEL", "duplicate", "дубль\u0085рядом", "", "format"},
		{"разделитель строк", "duplicate", "дубль\u2028рядом", "", "format"},
		{"bidi", "duplicate", "дубль" + rlo + "тут", "", "format"},
		{"bidi изолят", "duplicate", "дубль \u2066x\u2069", "", "format"},
		{"невидимый", "duplicate", "ду" + zwsp + "бль", "", "format"},
		{"только невидимые", ReasonOther, "\u0301", "", "format"},
		{"ZWJ у перевода строки", "duplicate", "\U0001F468\n\u200D\U0001F4BB", "", "format"},
		// содержимое не проверяется: сотрудник цитирует ссылку или телефон из описания поля
		{"ссылка и телефон", "duplicate", "см. vk.com/x, +7 999 123-45-67", "см. vk.com/x, +7 999 123-45-67", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, fe := CheckDecisionComment(c.code, c.in)
			switch {
			case c.rule == "" && fe != nil:
				t.Fatalf("CheckDecisionComment(%q, %+q) = %v, ждали %+q", c.code, c.in, fe, c.want)
			case c.rule == "" && c.want == "" && got != nil:
				t.Fatalf("CheckDecisionComment(%q, %+q) = %+q, ждали nil", c.code, c.in, *got)
			case c.rule == "" && c.want != "" && (got == nil || *got != c.want):
				t.Fatalf("CheckDecisionComment(%q, %+q) = %v, ждали %+q", c.code, c.in, got, c.want)
			case c.rule != "" && (fe == nil || *fe != FieldError{"comment", c.rule}):
				t.Fatalf("CheckDecisionComment(%q, %+q) = %v, ждали %s", c.code, c.in, fe, c.rule)
			}
		})
	}
}

// Константы домена — ровно спека §11.1 и global.md плана (правятся коммитом с тестом).
func TestConstants(t *testing.T) {
	for name, c := range map[string][2]int64{
		"DuplicateRadiusM":    {DuplicateRadiusM, 150},
		"MaxFromCenterM":      {MaxFromCenterM, 75_000},
		"FarFlagM":            {FarFlagM, 30_000},
		"MaxPhotos":           {MaxPhotos, 3},
		"MaxPendingPerAuthor": {MaxPendingPerAuthor, 5},
		"ReportCommentMax":    {ReportCommentMax, 200},
		"DecisionCommentMax":  {DecisionCommentMax, 1000},
		"MaxPriceMinor":       {MaxPriceMinor, 1e10},
	} {
		if c[0] != c[1] {
			t.Errorf("%s = %d, по спеке %d", name, c[0], c[1])
		}
	}
}
