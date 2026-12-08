package freetext

import (
	"strings"
	"testing"
	"unicode"
)

// Пределы, с которыми модули зовут Check: players (display_name, favourite_club — 40, motto — 80; спека players
// §3.2) и pitches (address — 200; спека pitches §3.3).
const (
	maxName    = 40
	maxClub    = 40
	maxMotto   = 80
	maxAddress = 200
)

// Случаи перенесены из players TestCheckText без правки ожиданий (спека pitches Р10: перенос без изменения
// поведения players); поле заменено его пределом. Невидимые символы и латинские двойники — только
// escape-последовательностями и комментарием, что где: в исходнике их не видно глазами (спека players §3.7).
func TestCheck(t *testing.T) {
	cases := []struct {
		name, in string
		max      int
		rule     string
	}{
		// длины — после NFKC и обрезки, в символах
		{"имя обычное", "Иван Петров", maxName, ""},
		{"имя пустое", "", maxName, "length"},
		{"имя из пробелов", " \u00A0\u3000 ", maxName, "length"},
		{"имя 40", strings.Repeat("я", 40), maxName, ""},
		{"имя 41", strings.Repeat("я", 41), maxName, "length"},
		{"имя 40 эмодзи", strings.Repeat("⚽", 40), maxName, ""},
		{"имя 40 и пробелы по краям", "  " + strings.Repeat("я", 40) + "  ", maxName, ""},
		{"клуб 40", strings.Repeat("z", 40), maxClub, ""},
		{"клуб 41", strings.Repeat("z", 41), maxClub, "length"},
		{"девиз 80", strings.Repeat("я", 80), maxMotto, ""},
		{"девиз 81", strings.Repeat("я", 81), maxMotto, "length"},
		// невидимые, bidi, управляющие — format
		{"имя с RLO (bidi)", "Ivan\u202Etxt", maxName, "format"},
		{"имя с LRI (bidi)", "Иван \u2066x\u2069", maxName, "format"},
		{"имя с ZWSP", "Иван\u200BП.", maxName, "format"},
		{"имя из одних ударений", "\u0301\u0301", maxName, "format"},
		{"имя с ZWJ в эмодзи", "Иван \U0001F468\u200D\U0001F4BB", maxName, ""},
		{"девиз в две строки", "Играю\nвсегда", maxMotto, "format"},
		{"девиз с разделителем строк", "Играю\u2028всегда", maxMotto, "format"},
		{"клуб с ZWSP внутри мата", "х\u200Bуй", maxClub, "format"},
		// мат — корень с начала слова, словоформы
		{"корень", "хуй", maxMotto, "content"},
		{"заглавные", "ХУЙ", maxMotto, "content"},
		{"словоформа …ать", "не ебать", maxMotto, "content"},
		{"словоформа …ый", "пиздатый футбол", maxMotto, "content"},
		{"словоформа с ё", "хуёвый", maxMotto, "content"},
		{"приставка отдельным корнем", "Заебали", maxMotto, "content"},
		{"после знака препинания", "Иван-бля", maxName, "content"},
		{"после цифры — не начало слова", "2сука", maxMotto, ""},
		{"английский корень", "Fuck FC", maxClub, "content"},
		{"английская словоформа", "fucking great", maxMotto, "content"},
		// внутри слова не ловится
		{"внутри слова (застрахуйся)", "Застрахуйся", maxMotto, ""},
		{"внутри слова (Scunthorpe)", "Scunthorpe United", maxClub, ""},
		{"начало, но не корень (сукно)", "Сукно", maxMotto, ""},
		// исключения целыми словами
		{"исключение бляха", "Бляха-муха", maxMotto, ""},
		{"исключение мандарин", "Мандарин", maxName, ""},
		{"исключение педикюр", "Педикюр", maxMotto, ""},
		{"исключение чмокнуть", "чмокнуть", maxMotto, ""},
		{"исключение Slutsk", "FC Slutsk", maxClub, ""},
		{"исключение Dickens", "Dickens", maxName, ""},
		{"исключение prickly", "prickly", maxMotto, ""},
		{"корень без исключения (манда)", "манда", maxMotto, "content"},
		{"корень без исключения (dick)", "dick", maxName, "content"},
		// латинские двойники, совместимые формы и диакритика
		{"двойники x и y латиницей", "xyй", maxName, "content"},         // x, y — латинские
		{"двойник X латиницей с кириллицей", "XУЙ", maxName, "content"}, // X — латинская
		{"сука латиницей", "cyka", maxMotto, "content"},                 // c, y, k, a — латинские
		{"кириллическая с в английском", "fuсk", maxMotto, "content"},   // U+0441 — кириллическая с
		{"полноширинные (NFKC)", "\uFF46\uFF55\uFF43\uFF4B", maxMotto, "content"},
		{"ударение внутри корня", "ху\u0301й", maxMotto, "content"},
		{"диакритика латиницы", "fück", maxMotto, "content"}, // U+00FC
		// ссылки, почта, телефон, упоминание
		{"схема", "https://example.org", maxMotto, "content"},
		{"схема без домена", "ftp://x", maxMotto, "content"},
		{"www", "заходи на www.site", maxMotto, "content"},
		{"домен", "пиши в t.me/ivan", maxMotto, "content"},
		{"домен заглавными", "VK.COM", maxClub, "content"},
		{"кириллический домен", "сайт.рф", maxMotto, "content"},
		{"почта", "ivan@mail.ru", maxMotto, "content"},
		{"упоминание", "спроси @ivan", maxMotto, "content"},
		{"упоминание кириллицей", "спроси @Иван", maxMotto, "content"},
		{"телефон со скобками", "+7 (999) 123-45-67", maxMotto, "content"},
		{"телефон с точками", "звони 999.123.45.67", maxMotto, "content"},
		{"телефон 7 цифр", "123-45-67", maxMotto, "content"},
		{"6 цифр — не телефон", "12-34-56", maxMotto, ""},
		{"годы через слово", "С 1998 по 2024", maxMotto, ""},
		{"сокращения с точкой", "Играю с 2010 г. и т.д.", maxMotto, ""},
		{"инициал с точкой", "Иван П.", maxName, ""},
		{"дробь", "Бегу 1.5 км", maxMotto, ""},
		{"собака без буквы", "Я @ дома", maxMotto, ""},
		// ложные отказы (финальное ревью players: B m3, T3 m1): точка без пробела — домен только перед TLD из
		// списка, диапазон лет — не телефон, фамилии и слова с корнем в начале — исключения
		{"сокращение клуба Man.Utd", "Man.Utd", maxClub, ""},
		{"сокращение клуба St.Pauli", "St.Pauli", maxClub, ""},
		{"инициал без пробела", "А.Аршавин", maxName, ""},
		{"слово после точки начинается с зоны", "И.Мельников", maxName, ""}, // «ме» нормализуется в зону me
		{"фамилия Сукачёв", "Иван Сукачёв", maxName, ""},
		{"мандала", "Мандала", maxMotto, ""},
		{"годы через дефис", "Играю 1998-2024", maxMotto, ""},
		{"годы через дефис с пробелами", "1998 - 2024 гг.", maxMotto, ""},
		{"домен com", "example.com", maxMotto, "content"},
		{"домен со ссылкой", "vk.com/x", maxMotto, "content"},
		{"www с доменом", "www.x.ru", maxMotto, "content"},
		{"латинский домен рф", "site.рф", maxMotto, "content"},
		{"домен с дефисом в метке", "my-club.ru", maxMotto, "content"},
		{"TLD кириллическими двойниками", "vk.сом", maxMotto, "content"}, // с, о, м — кириллические
		// ссылка с путём — при любой зоне; частые зоны без пути — из списка (перепроверка волны W1, W1-I1)
		{"ссылка с путём boosty.to", "донаты: boosty.to/kosta", maxMotto, "content"},
		{"ссылка с путём youtu.be", "youtu.be/abc", maxMotto, "content"},
		{"ссылка с путём linktr.ee", "linktr.ee/kosta", maxMotto, "content"},
		{"ссылка с путём goo.gl", "goo.gl/x", maxMotto, "content"},
		{"ссылка с путём t.co", "t.co/x", maxMotto, "content"},
		{"зона bet без пути", "melbet.bet", maxMotto, "content"},
		{"зона vip без пути", "casino.vip", maxMotto, "content"},
		{"слово после точки начинается с зоны top", "Ф.Торрес", maxName, ""}, // «тор» нормализуется в зону top
		{"телефон с пробелами", "+7 999 123-45-67", maxMotto, "content"},
		{"телефон слитно", "89991234567", maxMotto, "content"},
		{"телефон, оканчивающийся годами", "+7 999 1998-2024", maxMotto, "content"},
		// адрес поля (спека pitches §3.3): индекс, номер дома и корпус проходят — телефон от 7 цифр подряд,
		// запятая разделяет; сокращения улиц без пробела — не домен
		{"адрес с индексом", "117465, Москва, ул. Генерала Тюленева, д. 4", maxAddress, ""},
		{"дом и корпус", "д. 14 корп. 2", maxAddress, ""},
		{"улица без пробела", "ул.Мира", maxAddress, ""},
		{"проспект и дробь дома", "пр-т Мира 1/3", maxAddress, ""},
		{"телефон в адресе", "+7 (495) 123-45-67", maxAddress, "content"},
		{"адрес 200", strings.Repeat("д", 200), maxAddress, ""},
		{"адрес 201", strings.Repeat("д", 201), maxAddress, "length"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Check(Clean(c.in), c.max); got != c.rule {
				t.Fatalf("Check(Clean(%+q), %d) = %q, ждали %q", c.in, c.max, got, c.rule)
			}
		})
	}
}

// Clean — форма хранения: NFKC и обрезка крайних пробелов (в том числе неразрывных и идеографических).
func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"  Арена  ":         "Арена",
		"\u3000Арена\u00A0": "Арена",
		"\uFF21\uFF22":      "AB", // полноширинные
		"Ё":                 "Ё",  // NFKC не снимает диакритику
		"":                  "",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%+q) = %+q, ждали %+q", in, got, want)
		}
	}
}

// CleanNFC — форма хранения «как ввели» (pitches, П10): NFC-композиция, совместимые символы («№», лигатуры,
// полноширинные, «½», «㎡») не раскрываются, крайние пробелы (в том числе U+00A0 и U+3000) обрезаются, внутренние
// остаются как есть. Невидимые и составные символы — escape-последовательностями.
func TestCleanNFC(t *testing.T) {
	for in, want := range map[string]string{
		"  Арена  ":           "Арена",
		"\u3000Арена\u00A0":   "Арена",
		"\u00A0\u3000 \t":     "",
		"Школа №25":           "Школа №25",
		"е\u0308лка":          "ёлка",          // е + U+0308 → ё
		"Шко\u0301ла":         "Шко\u0301ла",   // о + U+0301: составной формы нет — метка остаётся
		"ＡＢ":                  "ＡＢ",            // полноширинные
		"ﬁnal ½ ㎡":            "ﬁnal ½ ㎡",      // лигатура fi, ½, ㎡
		"Арена\u00A0на\u3000": "Арена\u00A0на", // внутренний NBSP — как есть
		"":                    "",
	} {
		if got := CleanNFC(in); got != want {
			t.Errorf("CleanNFC(%+q) = %+q, ждали %+q", in, got, want)
		}
	}
}

// Содержимое проверяется по NFKC-копии и для текста в форме CleanNFC: мат, ссылка, почта, упоминание и телефон,
// записанные полноширинными символами или лигатурами, ловятся; совместимые символы без нарушения годны, а длина
// считается по хранимой (NFC) форме: «½» и «№» — по одному символу, хотя в NFKC — три и два.
func TestCheckNFCForm(t *testing.T) {
	cases := []struct {
		name, in string
		max      int
		rule     string
	}{
		{"мат полноширинный", "ｆｕｃｋ", maxMotto, "content"},
		{"мат с меткой внутри корня (NFD)", "ху\u0306й", maxMotto, "content"},
		{"ссылка с полноширинной точкой", "vk．com", maxMotto, "content"},
		{"ссылка с лигатурой", "ﬁfa．ru", maxMotto, "content"},
		{"почта полноширинная", "ivan＠mail．ru", maxMotto, "content"},
		{"упоминание полноширинным @", "спроси ＠ivan", maxMotto, "content"},
		{"телефон полноширинный", "＋７ （９９９） １２３-４５-６７", maxMotto, "content"},
		{"номер школы", "Школа №25", maxName, ""},
		{"лигатура без нарушения", "ﬁnal", maxName, ""},
		{"80 с «№» и «½»", "№½" + strings.Repeat("я", 78), maxMotto, ""},
		{"81 с «№»", "№" + strings.Repeat("я", 80), maxMotto, "length"},
		{"80 «№» и NBSP, U+3000 по краям", "\u00A0\u3000" + strings.Repeat("№", 80) + "\u3000\u00A0", maxMotto, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Check(CleanNFC(c.in), c.max); got != c.rule {
				t.Fatalf("Check(CleanNFC(%+q), %d) = %q, ждали %q", c.in, c.max, got, c.rule)
			}
		})
	}
}

// Списки — своего формата и объёма (спека players §3.7: ≥ 30 корней ru, ≥ 15 en): каждая строка — одно слово в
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
