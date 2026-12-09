package pitches_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
)

// Ключ поиска и дублей — NFKC-копия названия (решение пользователя 08.12, миграция 0031): название хранится в NFC «как
// ввели» (П10), а name_normalized = normalize_text(normalize(name, NFKC)) и q — через ту же NFKC-копию. Без неё «㎡»,
// надстрочные цифры и буквы в кружках выпадали из ключа: «Зал 100㎡» не находился по «100м2», «Поле²» ≠ «Поле2».
// «№»/«No» совпадали и раньше (unaccent) — не сломаны.
func TestListCityNFKCKey(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	by := e.captain(t, "nfkc_author").UserID
	viewer := e.player(t, "nfkc_viewer")
	pub := func(name string) uuid.UUID {
		return e.pitch(t, pitchestest.Pitch{By: by, Status: "published", Name: name})
	}
	hall := pub("Зал 100㎡")
	sup := pub("Поле²")
	plain := pub("Поле2")
	arena := pub("Ⓐrena")
	circled := pub("Корт ①")
	numSign := pub("Школа №25")
	numLatin := pub("Школа No25")
	pub("Зал 100") // q «100㎡» без NFKC-копии свёлся бы к «100» и нашёл бы и его

	key := func(id uuid.UUID) string {
		t.Helper()
		var k string
		if err := e.owner.QueryRow(ctx, `SELECT name_normalized FROM pitches WHERE id = $1`, id).Scan(&k); err != nil {
			t.Fatal(err)
		}
		return k
	}
	for _, c := range []struct {
		name string
		a, b uuid.UUID
	}{{"Поле² и Поле2", sup, plain}, {"Школа №25 и Школа No25", numSign, numLatin}} {
		if ka, kb := key(c.a), key(c.b); ka != kb {
			t.Errorf("%s: ключи %q и %q, ждали один", c.name, ka, kb)
		}
	}
	// хранение не меняется: название — как ввели (NFC)
	var stored string
	if err := e.owner.QueryRow(ctx, `SELECT name FROM pitches WHERE id = $1`, hall).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != "Зал 100㎡" {
		t.Fatalf("название хранится как %q", stored)
	}

	sorted := func(ids ...uuid.UUID) []uuid.UUID {
		out := slices.Clone(ids)
		slices.SortFunc(out, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
		return out
	}
	twins := sorted(sup, plain) // тёзки по ключу — по id
	nums := sorted(numSign, numLatin)
	for _, c := range []struct {
		q    string
		want []uuid.UUID
	}{
		{"100м2", []uuid.UUID{hall}},
		{"100m2", []uuid.UUID{hall}},
		{"100㎡", []uuid.UUID{hall}},
		{"Поле2", twins},
		{"поле²", twins},
		{"arena", []uuid.UUID{arena}},
		{"Ⓐrena", []uuid.UUID{arena}},
		{"корт 1", []uuid.UUID{circled}},
		{"школа №25", nums},
		{"школа No25", nums},
	} {
		got, err := svc.ListCity(ctx, viewer, e.city, pitches.ListFilter{Q: c.q}, "")
		if err != nil {
			t.Fatalf("q=%q: %v", c.q, err)
		}
		if ids := idsOf(got.Items); !slices.Equal(ids, c.want) {
			t.Errorf("q=%q: %v, ждали %v", c.q, ids, c.want)
		}
	}

	// курсор по (name_normalized, id) с тёзками по NFKC-ключу: каждое по разу, без потерь
	var seen []uuid.UUID
	f := pitches.ListFilter{Limit: 1}
	for range 10 {
		got, err := svc.ListCity(ctx, viewer, e.city, f, "")
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, idsOf(got.Items)...)
		if got.NextCursor == nil {
			break
		}
		f.Cursor = *got.NextCursor
	}
	all, err := svc.ListCity(ctx, viewer, e.city, pitches.ListFilter{}, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := idsOf(all.Items); len(want) != 8 || !slices.Equal(seen, want) {
		t.Fatalf("страницы по одному: %v, весь список %v", seen, want)
	}
}
