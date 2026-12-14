package domain

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// cyrillic — кириллица (R8): таблица ru и буквы украинского, белорусского, сербского, македонского, казахского алфавитов.
// Ключи — составные буквы NFC (ё, й, ї, ў): поиск идёт до разложения на основу и метку.
var cyrillic = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "zh", 'з': "z", 'и': "i", 'й': "y",
	'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f",
	'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch", 'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
	'і': "i", 'ї': "yi", 'є': "ye", 'ґ': "g", 'ў': "u", 'ј': "j", 'љ': "lj", 'њ': "nj", 'ћ': "c", 'ђ': "dj", 'џ': "dz",
	'қ': "q", 'ғ': "gh", 'ү': "u", 'ұ': "u", 'ң': "ng", 'ө': "o", 'һ': "h", 'ә': "a",
}

// greek — греческий (R8); буквы с ударением и диерезисом раскладываются (NFD) и ищутся по основе.
var greek = map[rune]string{
	'α': "a", 'β': "v", 'γ': "g", 'δ': "d", 'ε': "e", 'ζ': "z", 'η': "i", 'θ': "th", 'ι': "i", 'κ': "k", 'λ': "l",
	'μ': "m", 'ν': "n", 'ξ': "x", 'ο': "o", 'π': "p", 'ρ': "r", 'σ': "s", 'ς': "s", 'τ': "t", 'υ': "y", 'φ': "f",
	'χ': "ch", 'ψ': "ps", 'ω': "o",
}

// latin — латинские буквы, которые NFD не раскладывает на основу и метку (R8).
var latin = map[rune]string{'ß': "ss", 'æ': "ae", 'ø': "o", 'ł': "l", 'đ': "d", 'þ': "th"}

// Translit — латинская запись названия для slug (R8, спека §13 п. 1; библиотеки нет — своя таблица): NFC, нижний
// регистр по таблицам Unicode (не зависит от локали процесса), затем по букве — кириллица и особая латиница по
// таблицам, прочее раскладывается (NFD): метки (Mn) снимаются, ASCII-буквы и цифры остаются, греческая основа — по
// таблице. Всё иное (пробел, знаки, эмодзи, прочие письменности) — граница части. Результат — ASCII [a-z0-9] частями
// через одиночный дефис, без дефисов по краям, как geo.Slugify; "" — ничего не осталось.
func Translit(s string) string {
	var b strings.Builder
	pending := false // перед следующей буквой нужен дефис
	emit := func(t string) {
		if t == "" {
			return
		}
		if pending && b.Len() > 0 {
			b.WriteByte('-')
		}
		pending = false
		b.WriteString(t)
	}
	for _, r := range norm.NFC.String(s) {
		r = unicode.ToLower(r)
		if t, ok := cyrillic[r]; ok {
			emit(t) // ъ и ь — пусто, но и не граница: «объезд» → «obezd»
			continue
		}
		if t, ok := latin[r]; ok {
			emit(t)
			continue
		}
		for _, d := range norm.NFD.String(string(r)) {
			switch t, ok := greek[d]; {
			case unicode.Is(unicode.Mn, d):
			case d >= 'a' && d <= 'z' || d >= '0' && d <= '9':
				emit(string(d))
			case ok:
				emit(t)
			default:
				pending = true
			}
		}
	}
	return b.String()
}
