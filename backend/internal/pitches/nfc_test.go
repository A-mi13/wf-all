package pitches_test

import (
	"context"
	"strings"
	"testing"

	"wf/backend/internal/pitches"
)

// Тексты из домена на границе длины проходят CHECK 0030 (char_length(btrim(…)) 1–80/200/300) и хранятся «как ввели»
// в NFC (П10): «№» не превращается в «No», пробелы U+00A0 и U+3000 по краям обрезаны, NFD собран.
func TestCreatePitchTextNFC(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	nbsp, ideo, diaeresis := string(rune(0x00A0)), string(rune(0x3000)), string(rune(0x0308))
	f := fields(center)
	f.Name = nbsp + ideo + "№" + strings.Repeat("я", 79) + ideo + nbsp
	f.Address = ideo + "Е" + diaeresis + strings.Repeat("½", 199) + nbsp
	note := nbsp + strings.Repeat("ﬁ", 300) + ideo
	f.Note = &note
	got, err := e.svc().Create(ctx, e.captain(t, "nfc_author"), pitches.CreateInput{CityID: e.city, Fields: f}, "")
	if err != nil {
		t.Fatal(err)
	}
	wantName, wantAddr := "№"+strings.Repeat("я", 79), "Ё"+strings.Repeat("½", 199)
	if got.Name != wantName || got.Address != wantAddr || *got.Note != strings.Repeat("ﬁ", 300) {
		t.Fatalf("ответ не в хранимой форме: %+q %+q", got.Name, got.Address)
	}
	if n := e.count(t, `SELECT count(*) FROM pitches WHERE id = $1 AND name = $2 AND address = $3
		AND char_length(name) = 80 AND char_length(address) = 200 AND char_length(note) = 300`,
		got.ID, wantName, wantAddr); n != 1 {
		t.Fatal("в базе не та форма или длина")
	}
}
