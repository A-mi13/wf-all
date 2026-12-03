package domain

import (
	_ "embed"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"wf/backend/internal/platform/displayname"
)

// textMax — предел длины свободного текста по полю, в символах после NFKC и обрезки (спека §3.2); минимум — 1.
var textMax = map[string]int{NameDisplayName: 40, NameFavouriteClub: 40, NameMotto: 80}

var (
	//go:embed profanity_ru.txt
	profanityRU string
	//go:embed profanity_en.txt
	profanityEN string
	//go:embed profanity_allow_ru.txt
	profanityAllowRU string
	//go:embed profanity_allow_en.txt
	profanityAllowEN string

	rootsRU, allowRU = parseList(profanityRU), parseList(profanityAllowRU)
	rootsEN, allowEN = parseList(profanityEN), parseList(profanityAllowEN)
	roots            = append(append([]string{}, rootsRU...), rootsEN...)
	allowed          = setOf(allowRU, allowEN)
)

// twins — строчные латинские буквы, неотличимые от кириллических: та же таблица, что translate в
// normalize_text (миграция 0023, 'abcehkmoptxy' → 'авсенкмортху').
var twins = map[rune]rune{
	'a': 'а', 'b': 'в', 'c': 'с', 'e': 'е', 'h': 'н', 'k': 'к',
	'm': 'м', 'o': 'о', 'p': 'р', 't': 'т', 'x': 'х', 'y': 'у',
}

// tlds — зоны, которые без пути читаются как домен (vk.com, сайт.рф, melbet.bet): явный список, а не «любые две буквы
// после точки» — иначе отказ получают «Man.Utd», «St.Pauli», «А.Аршавин» (финальное ревью players, B m3). Ссылку с путём
// ловит pathLink при любой зоне. Сравнение — в нормализованной форме (normalize): «vk.сом» кириллицей тоже домен. «to»
// и «co» не входят: нормализуются в «то», «со».
var tlds = []string{
	"ru", "su", "рф", "com", "net", "org", "info", "biz", "me", "io", "pro", "online", "site", "xyz", "shop",
	"club", "top", "live", "bet", "vip", "pl", "be",
	"ua", "by", "kz", "uz", "de", "uk", "us", "eu", "tv", "cc", "gg", "ly", "app", "dev",
}

var (
	// domainLike — домен без пути: буква или цифра, точка, зона из tlds и за ней конец или не буква и не цифра.
	domainLike = regexp.MustCompile(`[\p{L}\p{N}]\.(?:` + alternation(tlds) + `)(?:[^\p{L}\p{N}]|$)`)
	// pathLink — ссылка с путём при любой зоне: буква или цифра, точка, 2+ буквы, «/» (boosty.to/x, youtu.be/x).
	pathLink = regexp.MustCompile(`[\p{L}\p{N}]\.\p{L}{2,}/`)
	// yearRange — диапазон лет «1998-2024» (пробелы у дефиса допустимы): восемь цифр, но не телефон.
	yearRange = regexp.MustCompile(`^(?:19|20)\d\d ?- ?(?:19|20)\d\d$`)
	// emailLike — «@ с точкой справа» в том же слове.
	emailLike = regexp.MustCompile(`@\S*\.`)
	// mention — «@упоминание»: @ и сразу буква.
	mention = regexp.MustCompile(`@\p{L}`)
)

// phoneDigits — столько цифр подряд (с разделителями phoneSeps между ними) читается как телефон.
const (
	phoneDigits = 7
	phoneSeps   = " -()+."
)

// cleanText — форма хранения свободного текста: NFKC, крайние пробелы обрезаны.
func cleanText(s string) string { return strings.TrimFunc(norm.NFKC.String(s), unicode.IsSpace) }

// CheckText — проверка свободного текста display_name, favourite_club, motto (спека §3.2, §3.7) в форме хранения
// (cleanText): длина 1…textMax символов — иначе length; класс символов displayname.OK (управляющие — в том числе
// перевод строки, bidi, невидимые вне эмодзи) — иначе format; по нормализованной форме (normalize) мат, ссылки,
// почта, телефоны и @упоминания — content. Что именно не понравилось, ошибка не говорит (не учим обходить список).
// Неизвестное поле — ошибка программиста, паника.
func CheckText(field, s string) *FieldError {
	limit, ok := textMax[field]
	if !ok {
		panic("players/domain: CheckText: неизвестное поле " + field)
	}
	c := cleanText(s)
	if n := utf8.RuneCountInString(c); n < 1 || n > limit {
		return &FieldError{field, RuleLength}
	}
	if !displayname.OK(c) {
		return &FieldError{field, RuleFormat}
	}
	n := normalize(c)
	if profane(n) || strings.Contains(n, "://") || strings.Contains(n, "www.") || domainLike.MatchString(n) ||
		pathLink.MatchString(n) || emailLike.MatchString(n) || mention.MatchString(n) || hasPhone(n) {
		return &FieldError{field, RuleContent}
	}
	return nil
}

// normalize — форма для сравнения со стоп-листом (спека §3.7, как normalize_text): NFKC, нижний регистр, снятая
// диакритика (ё → е; й остаётся й — краткая после и сохраняется), латинские двойники — в кириллицу. Ударение и
// иная метка внутри слова не разрывают корень.
func normalize(s string) string {
	var b strings.Builder
	var prev rune
	for _, r := range norm.NFD.String(strings.ToLower(norm.NFKC.String(s))) {
		if unicode.Is(unicode.Mn, r) && (r != 0x0306 || prev != 'и') {
			continue
		}
		if c, ok := twins[r]; ok {
			r = c
		}
		b.WriteRune(r)
		prev = r
	}
	return norm.NFC.String(b.String())
}

// profane — слово начинается с корня стоп-листа и не стоит в исключениях целиком. Слово — подряд буквы и цифры:
// корень внутри слова не ищется («застрахуйся», «Scunthorpe»).
func profane(n string) bool {
	for _, w := range strings.FieldsFunc(n, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if allowed[w] {
			continue
		}
		for _, root := range roots {
			if strings.HasPrefix(w, root) {
				return true
			}
		}
	}
	return false
}

// hasPhone — phoneDigits и больше цифр подряд, между которыми только разделители phoneSeps; такой отрезок целиком из
// диапазона лет (yearRange) — не телефон.
func hasPhone(n string) bool {
	for _, run := range strings.FieldsFunc(n, func(r rune) bool { return !unicode.IsDigit(r) && !strings.ContainsRune(phoneSeps, r) }) {
		if yearRange.MatchString(strings.Trim(run, phoneSeps)) {
			continue
		}
		digits := 0
		for _, r := range run {
			if unicode.IsDigit(r) {
				digits++
			}
		}
		if digits >= phoneDigits {
			return true
		}
	}
	return false
}

// alternation — слова в нормализованной форме через «|» для регулярного выражения.
func alternation(ws []string) string {
	out := make([]string, len(ws))
	for i, w := range ws {
		out[i] = regexp.QuoteMeta(normalize(w))
	}
	return strings.Join(out, "|")
}

// parseList — строки списка в нормализованной форме; пустые и комментарии (#) пропускаются.
func parseList(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, normalize(l))
		}
	}
	return out
}

func setOf(lists ...[]string) map[string]bool {
	m := map[string]bool{}
	for _, l := range lists {
		for _, w := range l {
			m[w] = true
		}
	}
	return m
}
