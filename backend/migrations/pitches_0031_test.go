package migrations_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"wf/backend/internal/platform/testkit/dbtest"
)

// pitchesNFKCVersion — 0031_pitches_name_nfkc.sql (решение пользователя 08.12): ключ pitches.name_normalized — по
// NFKC-копии названия.
const pitchesNFKCVersion = 31

// 0031: name_normalized = normalize_text(normalize(name, NFKC)) — существующие строки пересчитаны («㎡» → «м2»,
// «²» → «2», «Ⓐ» → «а»), индекс списка города на месте; откат возвращает выражение 0030 и ключи без NFKC, повторный
// накат — ту же схему.
func TestPitchesNameNFKCMigration(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if err := migrateTo(t, db, pitchesVersion); err != nil {
		t.Fatalf("down до 0030: %v", err)
	}
	before := snapshotOf(t, db, pitchesSnapshotSQL)
	u := identityUser(t, db, "nfkc@example.com", "nfkc")
	ids := map[string]string{}
	for _, name := range []string{"Зал 100㎡", "Поле²", "Ⓐrena", "Школа №25"} {
		id := addPitch(t, db, u, validPitch("published", "", false))
		execArgs(t, db, `UPDATE pitches SET name = $2 WHERE id = $1`, id, name)
		ids[name] = id
	}
	keys := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for name, id := range ids {
			out[name] = queryString(t, db, `SELECT name_normalized FROM pitches WHERE id = $1`, id)
		}
		return out
	}
	// ожидаемые ключи — той же функцией базы: без NFKC (0030) и по NFKC-копии (0031); у «№» они совпадают
	old, nfkc := map[string]string{}, map[string]string{}
	for name := range ids {
		old[name] = queryString(t, db, `SELECT normalize_text($1)`, name)
		nfkc[name] = queryString(t, db, `SELECT normalize_text(normalize($1, NFKC))`, name)
		if differs := old[name] != nfkc[name]; differs == (name == "Школа №25") {
			t.Fatalf("%s: ключ 0030 %q, по NFKC %q", name, old[name], nfkc[name])
		}
	}
	if nfkc["Поле²"] != queryString(t, db, `SELECT normalize_text('Поле2')`) {
		t.Fatalf("Поле² по NFKC %q ≠ Поле2", nfkc["Поле²"])
	}
	if got := keys(); !maps.Equal(got, old) {
		t.Fatalf("ключи 0030: %q, ждали %q", got, old)
	}

	if err := migrateTo(t, db, pitchesNFKCVersion); err != nil {
		t.Fatalf("up 0031: %v", err)
	}
	up := snapshotOf(t, db, pitchesSnapshotSQL)
	if got := keys(); !maps.Equal(got, nfkc) {
		t.Fatalf("ключи 0031: %q, ждали %q", got, nfkc)
	}
	expr := queryString(t, db, `SELECT generation_expression FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'pitches' AND column_name = 'name_normalized'`)
	if !strings.Contains(expr, "NFKC") {
		t.Fatalf("выражение name_normalized 0031: %s", expr)
	}
	const idx = "idx CREATE INDEX pitches_city_published_idx ON public.pitches USING btree (city_id, name_normalized) WHERE (status = 'published'::pitch_status)"
	if !slices.Contains(up, idx) || !slices.Contains(before, idx) {
		t.Fatalf("индекс списка города: 0030 %v, 0031 %v", slices.Contains(before, idx), slices.Contains(up, idx))
	}
	// хранение не меняется
	if got := queryString(t, db, `SELECT name FROM pitches WHERE id = $1`, ids["Зал 100㎡"]); got != "Зал 100㎡" {
		t.Fatalf("название после 0031: %q", got)
	}

	if err := migrateTo(t, db, pitchesVersion); err != nil {
		t.Fatalf("down 0031: %v", err)
	}
	if after := snapshotOf(t, db, pitchesSnapshotSQL); !slices.Equal(after, before) {
		t.Fatalf("откат 0031 дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(after, before), missingFrom(before, after))
	}
	if got := keys(); !maps.Equal(got, old) {
		t.Fatalf("ключи после отката: %q, ждали %q", got, old)
	}
	if err := migrateTo(t, db, pitchesNFKCVersion); err != nil {
		t.Fatalf("up 0031 снова: %v", err)
	}
	if again := snapshotOf(t, db, pitchesSnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("повторный накат 0031 дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}
}
