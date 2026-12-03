package domain

import (
	"strings"
	"testing"
	"unicode"
)

// Спека §3.7: невидимые символы и латинские двойники — только escape-последовательностями и комментарием, что
// где: в исходнике их не видно глазами.
func TestCheckText(t *testing.T) {
	cases := []struct {
		name, field, in, rule string
	}{
		// длины по полям — после NFKC и обрезки, в символах
		{"имя обычное", "display_name", "Иван Петров", ""},
		{"имя пустое", "display_name", "", "length"},
		{"имя из пробелов", "display_name", "  \u3000 ", "length"},
		{"имя 40", "display_name", strings.Repeat("я", 40), ""},
		{"имя 41", "display_name", strings.Repeat("я", 41), "length"},
		{"имя 40 эмодзи", "display_name", strings.Repeat("⚽", 40), ""},
		{"имя 40 и пробелы по краям", "display_name", "  " + strings.Repeat("я", 40) + "  ", ""},
		{"клуб 40", "favourite_club", strings.Repeat("z", 40), ""},
		{"клуб 41", "favourite_club", strings.Repeat("z", 41), "length"},
		{"девиз 80", "motto", strings.Repeat("я", 80), ""},
		{"девиз 81", "motto", strings.Repeat("я", 81), "length"},
		// невидимые, bidi, управляющие — format
		{"имя с RLO (bidi)", "display_name", "Ivan\u202Etxt", "format"},
		{"имя с LRI (bidi)", "display_name", "Иван \u2066x\u2069", "format"},
		{"имя с ZWSP", "display_name", "Иван\u200BП.", "format"},
		{"имя из одних ударений", "display_name", "\u0301\u0301", "format"},
		{"имя с ZWJ в эмодзи", "display_name", "Иван \U0001F468\u200D\U0001F4BB", ""},
		{"девиз в две строки", "motto", "Играю\nвсегда", "format"},
		{"девиз с разделителем строк", "motto", "Играю\u2028всегда", "format"},
		{"клуб с ZWSP внутри мата", "favourite_club", "х\u200Bуй", "format"},
		// мат — корень с начала слова, словоформы
		{"корень", "motto", "хуй", "content"},
		{"заглавные", "motto", "ХУЙ", "content"},
		{"словоформа …ать", "motto", "не ебать", "content"},
		{"словоформа …ый", "motto", "пиздатый футбол", "content"},
		{"словоформа с ё", "motto", "хуёвый", "content"},
		{"приставка отдельным корнем", "motto", "Заебали", "content"},
		{"после знака препинания", "display_name", "Иван-бля", "content"},
		{"после цифры — не начало слова", "motto", "2сука", ""},
		{"английский корень", "favourite_club", "Fuck FC", "content"},
		{"английская словоформа", "motto", "fucking great", "content"},
		// внутри слова не ловится
		{"внутри слова (застрахуйся)", "motto", "Застрахуйся", ""},
		{"внутри слова (Scunthorpe)", "favourite_club", "Scunthorpe United", ""},
		{"начало, но не корень (сукно)", "motto", "Сукно", ""},
		// исключения целыми словами
		{"исключение бляха", "motto", "Бляха-муха", ""},
		{"исключение мандарин", "display_name", "Мандарин", ""},
		{"исключение педикюр", "motto", "Педикюр", ""},
		{"исключение чмокнуть", "motto", "чмокнуть", ""},
		{"исключение Slutsk", "favourite_club", "FC Slutsk", ""},
		{"исключение Dickens", "display_name", "Dickens", ""},
		{"исключение prickly", "motto", "prickly", ""},
		{"корень без исключения (манда)", "motto", "манда", "content"},
		{"корень без исключения (dick)", "display_name", "dick", "content"},
		// латинские двойники, совместимые формы и диакритика
		{"двойники x и y латиницей", "display_name", "xyй", "content"},         // x, y — латинские
		{"двойник X латиницей с кириллицей", "display_name", "XУЙ", "content"}, // X — латинская
		{"сука латиницей", "motto", "cyka", "content"},                         // c, y, k, a — латинские
		{"кириллическая с в английском", "motto", "fuсk", "content"},           // U+0441 — кириллическая с
		{"полноширинные (NFKC)", "motto", "\uFF46\uFF55\uFF43\uFF4B", "content"},
		{"ударение внутри корня", "motto", "ху\u0301й", "content"},
		{"диакритика латиницы", "motto", "fück", "content"}, // U+00FC
		// ссылки, почта, телефон, упоминание
		{"схема", "motto", "https://example.org", "content"},
		{"схема без домена", "motto", "ftp://x", "content"},
		{"www", "motto", "заходи на www.site", "content"},
		{"домен", "motto", "пиши в t.me/ivan", "content"},
		{"домен заглавными", "favourite_club", "VK.COM", "content"},
		{"кириллический домен", "motto", "сайт.рф", "content"},
		{"почта", "motto", "ivan@mail.ru", "content"},
		{"упоминание", "motto", "спроси @ivan", "content"},
		{"упоминание кириллицей", "motto", "спроси @Иван", "content"},
		{"телефон со скобками", "motto", "+7 (999) 123-45-67", "content"},
		{"телефон с точками", "motto", "звони 999.123.45.67", "content"},
		{"телефон 7 цифр", "motto", "123-45-67", "content"},
		{"6 цифр — не телефон", "motto", "12-34-56", ""},
		{"годы через слово", "motto", "С 1998 по 2024", ""},
		{"сокращения с точкой", "motto", "Играю с 2010 г. и т.д.", ""},
		{"инициал с точкой", "display_name", "Иван П.", ""},
		{"дробь", "motto", "Бегу 1.5 км", ""},
		{"собака без буквы", "motto", "Я @ дома", ""},
		// ложные отказы (финальное ревью players: B m3, T3 m1): точка без пробела — домен только перед TLD из
		// списка, диапазон лет — не телефон, фамилии и слова с корнем в начале — исключения
		{"сокращение клуба Man.Utd", "favourite_club", "Man.Utd", ""},
		{"сокращение клуба St.Pauli", "favourite_club", "St.Pauli", ""},
		{"инициал без пробела", "display_name", "А.Аршавин", ""},
		{"слово после точки начинается с зоны", "display_name", "И.Мельников", ""}, // «ме» нормализуется в зону me
		{"фамилия Сукачёв", "display_name", "Иван Сукачёв", ""},
		{"мандала", "motto", "Мандала", ""},
		{"годы через дефис", "motto", "Играю 1998-2024", ""},
		{"годы через дефис с пробелами", "motto", "1998 - 2024 гг.", ""},
		{"домен com", "motto", "example.com", "content"},
		{"домен со ссылкой", "motto", "vk.com/x", "content"},
		{"www с доменом", "motto", "www.x.ru", "content"},
		{"латинский домен рф", "motto", "site.рф", "content"},
		{"домен с дефисом в метке", "motto", "my-club.ru", "content"},
		{"TLD кириллическими двойниками", "motto", "vk.сом", "content"}, // с, о, м — кириллические
		// ссылка с путём — при любой зоне; частые зоны без пути — из списка (перепроверка волны W1, W1-I1)
		{"ссылка с путём boosty.to", "motto", "донаты: boosty.to/kosta", "content"},
		{"ссылка с путём youtu.be", "motto", "youtu.be/abc", "content"},
		{"ссылка с путём linktr.ee", "motto", "linktr.ee/kosta", "content"},
		{"ссылка с путём goo.gl", "motto", "goo.gl/x", "content"},
		{"ссылка с путём t.co", "motto", "t.co/x", "content"},
		{"зона bet без пути", "motto", "melbet.bet", "content"},
		{"зона vip без пути", "motto", "casino.vip", "content"},
		{"слово после точки начинается с зоны top", "display_name", "Ф.Торрес", ""}, // «тор» нормализуется в зону top
		{"телефон с пробелами", "motto", "+7 999 123-45-67", "content"},
		{"телефон слитно", "motto", "89991234567", "content"},
		{"телефон, оканчивающийся годами", "motto", "+7 999 1998-2024", "content"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := CheckText(c.field, c.in)
			switch {
			case c.rule == "" && got != nil:
				t.Fatalf("CheckText(%s, %+q) = %+v, ждали ok", c.field, c.in, *got)
			case c.rule != "" && (got == nil || *got != FieldError{c.field, c.rule}):
				t.Fatalf("CheckText(%s, %+q) = %v, ждали %s", c.field, c.in, got, c.rule)
			}
		})
	}
}

// Списки — своего формата и объёма (спека §3.7: ≥ 30 корней ru, ≥ 15 en): каждая строка — одно слово в
// нормализованной форме, без повторов; исключение начинается с корня своего языка (иначе оно ничего не
// исключает); английский корень содержит латинскую букву без кириллического двойника — после нормализации он
// не совпадёт с русским словом.
func TestProfanityLists(t *testing.T) {
	for _, l := range []struct {
		name        string
		roots       []string
		allow       []string
		min         int
		needsLatins bool
	}{
		{"ru", rootsRU, allowRU, 30, false},
		{"en", rootsEN, allowEN, 15, true},
	} {
		if len(l.roots) < l.min {
			t.Errorf("%s: корней %d, нужно ≥ %d", l.name, len(l.roots), l.min)
		}
		seen := map[string]bool{}
		for _, w := range append(append([]string{}, l.roots...), l.allow...) {
			if seen[w] {
				t.Errorf("%s: повтор %q", l.name, w)
			}
			seen[w] = true
			if w == "" || strings.IndexFunc(w, func(r rune) bool { return !unicode.IsLetter(r) }) >= 0 {
				t.Errorf("%s: %q — не одно слово", l.name, w)
			}
		}
		for _, w := range l.allow {
			if !startsWithRoot(w, l.roots) {
				t.Errorf("%s: исключение %q не начинается ни с одного корня", l.name, w)
			}
		}
		if l.needsLatins {
			for _, r := range l.roots {
				if strings.IndexFunc(r, func(c rune) bool { return c >= 'a' && c <= 'z' }) < 0 {
					t.Errorf("%s: корень %q после нормализации — только кириллица", l.name, r)
				}
			}
		}
	}
}

func startsWithRoot(w string, roots []string) bool {
	for _, r := range roots {
		if strings.HasPrefix(w, r) {
			return true
		}
	}
	return false
}
