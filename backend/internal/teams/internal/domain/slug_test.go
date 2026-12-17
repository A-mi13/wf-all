package domain

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

var (
	teamA = uuid.MustParse("019b1a2c-0000-7000-8000-00000000abcd")
	teamB = uuid.MustParse("019b1a2c-0000-7000-8000-0000000fffff")
)

func TestTranslitAndSlug(t *testing.T) {
	cases := []struct{ city, name, want string }{
		{"stavropol", "Быки", "stavropol-byki"},
		{"stavropol", "Ёжики", "stavropol-yozhiki"},
		{"riga", "Rīgas Vilki", "riga-rigas-vilki"},
		{"berlin", "Straße", "berlin-strasse"},
		{"athens", "Ελλάδα", "athens-ellada"},
		{"stavropol", "ＦＣ Быки", "stavropol-fc-byki"},
		{"stavropol", "Школа №25", "stavropol-shkola-no25"},
		{"skopje", "Ѓорѓе", "skopje-gjorgje"},
	}
	for _, c := range cases {
		if got := SlugBase(c.city, c.name, teamA); got != c.want {
			t.Errorf("SlugBase(%q, %q) = %q, want %q", c.city, c.name, got, c.want)
		}
	}

	// транслит пуст — <город>-team-<6 base36 из id>: детерминирован и различает команды
	fallback := regexp.MustCompile(`^beijing-team-[0-9a-z]{6}$`)
	a, b := SlugBase("beijing", "北京队", teamA), SlugBase("beijing", "北京队", teamB)
	if !fallback.MatchString(a) || !fallback.MatchString(b) {
		t.Fatalf("SlugBase без транслита = %q, %q", a, b)
	}
	if a == b || a != SlugBase("beijing", "北京队", teamA) {
		t.Fatalf("SlugBase без транслита: %q и %q — не по id", a, b)
	}

	// длинные город и название — ≤ 100, без хвостового дефиса, разрез по границе части
	city := "velikiy-novgorod-" + strings.Repeat("x", 30)
	name := "Щщщщщщщщщ Щщщщщщщщщ Щщщщщщщщщ Щщщщщщщщщ"
	long := SlugBase(city, name, teamA)
	full := city + "-" + Translit(name)
	if len(long) > SlugMax || !ValidSlug(long) || !strings.HasPrefix(full, long) ||
		full[len(long)] != '-' {
		t.Fatalf("длинный SlugBase = %q (%d), полный %q", long, len(long), full)
	}

	// slug города на весь предел — база равна ему
	maxCity := strings.Repeat("a", SlugMax)
	if got := SlugBase(maxCity, "Быки", teamA); got != maxCity {
		t.Fatalf("SlugBase(город 100) = %q", got)
	}
	for _, s := range []string{a, b, long} {
		if !ValidSlug(s) {
			t.Errorf("ValidSlug(%q) = false", s)
		}
	}
}

func TestSlugCandidates(t *testing.T) {
	first := func(base string, n int) []string {
		var out []string
		for s := range SlugCandidates(base) {
			out = append(out, s)
			if len(out) == n {
				break
			}
		}
		return out
	}
	if got, want := first("stavropol-byki", 3), []string{"stavropol-byki", "stavropol-byki-2", "stavropol-byki-3"}; !slices.Equal(got, want) {
		t.Fatalf("SlugCandidates = %v, want %v", got, want)
	}
	// база на весь предел: суффикс режет базу по границе части
	base := strings.Repeat("a", 50) + "-" + strings.Repeat("b", 49)
	got := first(base, 12)
	if got[0] != base || got[1] != strings.Repeat("a", 50)+"-2" || len(got) != 12 {
		t.Fatalf("SlugCandidates(длинная) = %v", got[:2])
	}
	for _, s := range got {
		if len(s) > SlugMax || !ValidSlug(s) {
			t.Errorf("кандидат %q (%d) негоден", s, len(s))
		}
	}
	if got := first("", 3); len(got) != 0 {
		t.Fatalf("SlugCandidates(\"\") = %v", got)
	}
}

func TestValidSlug(t *testing.T) {
	cases := []struct {
		s    string
		want bool
	}{
		{"a", true}, {"stavropol-byki-2", true}, {strings.Repeat("a", 100), true},
		{"", false}, {"-a", false}, {"a-", false}, {"a--b", false}, {"A", false}, {"a_b", false},
		{"ё", false}, {strings.Repeat("a", 101), false}, {"a b", false},
	}
	for _, c := range cases {
		if got := ValidSlug(c.s); got != c.want {
			t.Errorf("ValidSlug(%q) = %v, want %v", c.s, got, c.want)
		}
	}
}

// TestSlugFallback — запасной slug после исчерпания кандидатов (F4): <база>-<6 знаков base36 из id>, база обрезается
// под суффикс, результат проходит ValidSlug.
func TestSlugFallback(t *testing.T) {
	id := uuid.MustParse("01930000-0000-7000-8000-000000000123")
	if got, want := SlugFallback("xa-city-orly", id), "xa-city-orly-"+idTail(id); got != want {
		t.Fatalf("SlugFallback = %q, want %q", got, want)
	}
	long := strings.Repeat("a", 50) + "-" + strings.Repeat("b", 49)
	got := SlugFallback(long, id)
	if len(got) > SlugMax || !ValidSlug(got) || !strings.HasSuffix(got, "-"+idTail(id)) {
		t.Fatalf("SlugFallback(длинная) = %q", got)
	}
}
