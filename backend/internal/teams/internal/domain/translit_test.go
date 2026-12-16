package domain

import (
	"regexp"
	"testing"
)

// slugForm — форма Translit и slug: [a-z0-9] частями через одиночный дефис.
var slugForm = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func TestTranslit(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Быки", "byki"},
		{"Ёжики", "yozhiki"},
		{"\u0415\u0308жики", "yozhiki"}, // ё из двух кодовых точек
		{"Рыжий Щит", "ryzhiy-shchit"},
		{"Объезд Цех Чаща Юла Яма Эхо Хата", "obezd-tsekh-chashcha-yula-yama-ekho-khata"},
		{"Rīgas Vilki", "rigas-vilki"},
		{"Straße", "strasse"},
		{"Ærø Łódź", "aero-lodz"},
		{"Þór Đak", "thor-dak"},
		{"ÄÖÜ ç ñ", "aou-c-n"},
		{"Ελλάδα", "ellada"},
		{"Ψάρι Θεός Χώρα Ξένος", "psari-theos-chora-xenos"},
		{"Їжак Ґанок Єва Іра", "yizhak-ganok-yeva-ira"},
		{"Ўсход", "uskhod"},
		{"Љубав Њива Ђак Џеп Ћуп Јелен", "ljubav-njiva-djak-dzep-cup-jelen"},
		{"Қазақ Ғалым Үй Ұлы Таң Өнер Һ Әлем", "qazaq-ghalym-uy-uly-tang-oner-h-alem"},
		{"北京队", ""},
		{"⚽⚽", ""},
		{"", ""},
		// NFKC внутри Translit (решение пользователя 14.12, R8): «№» → «No» без пробела перед цифрами — одна часть
		{"Школа №25", "shkola-no25"},
		{"Школа № 25", "shkola-no-25"},
		{"ＦＣ Быки", "fc-byki"},
		{"ＦＣ", "fc"},
		{"ﬁnal", "final"},
		// буквы вне таблиц NFD (решение 14.12)
		{"Œuvre cœur", "oeuvre-coeur"},
		{"Kırmızı", "kirmizi"},
		{"Ðorðe", "dorde"},
		{"Ѓорѓе", "gjorgje"},
		{"Ќерка Ѕвезда", "kjerka-dzvezda"},
		// кириллица с меткой вне таблицы — по основе после NFD (ревью m1): болгарские ѐ, ѝ, таджикские ӣ, ӯ
		{"Сѐ ѝ", "se-i"},
		{"Ӯро Ӣмон", "uro-imon"},
		{"  --Быки!!  ", "byki"},
		{"FC 2024", "fc-2024"},
		{"⚽ Быки ⚽", "byki"},
		{"Быки 北京 Тур", "byki-tur"},
	}
	for _, c := range cases {
		got := Translit(c.in)
		if got != c.want {
			t.Errorf("Translit(%q) = %q, want %q", c.in, got, c.want)
		}
		if got != "" && !slugForm.MatchString(got) {
			t.Errorf("Translit(%q) = %q — не форма slug", c.in, got)
		}
	}
}
