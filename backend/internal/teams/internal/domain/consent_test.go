package domain

import "testing"

func TestCaptainConsent(t *testing.T) {
	const cur = "2026-12"
	cases := []struct {
		name            string
		adult           bool
		last            *Consent
		current         string
		visible, needed bool
	}{
		{"несовершеннолетний без строк", false, nil, cur, false, false},
		{"несовершеннолетний с показом текущей", false, &Consent{true, cur}, cur, false, false},
		{"взрослый без строк", true, nil, cur, false, true},
		{"показ текущей версии", true, &Consent{true, cur}, cur, true, false},
		{"показ старой версии", true, &Consent{true, "2026-01"}, cur, false, true},
		{"скрыт текущей версией", true, &Consent{false, cur}, cur, false, false},
		{"скрыт старой версией — спросить заново", true, &Consent{false, "2026-01"}, cur, false, true},
		{"текущая пуста, без строк", true, nil, "", false, false},
		{"текущая пуста, показ с версией", true, &Consent{true, "2026-01"}, "", false, false},
		{"текущая пуста, показ с пустой версией", true, &Consent{true, ""}, "", false, false},
	}
	for _, c := range cases {
		if got := CaptainVisible(c.adult, c.last, c.current); got != c.visible {
			t.Errorf("%s: CaptainVisible = %v, want %v", c.name, got, c.visible)
		}
		if got := CaptainVisibilityNeeded(c.adult, c.last, c.current); got != c.needed {
			t.Errorf("%s: CaptainVisibilityNeeded = %v, want %v", c.name, got, c.needed)
		}
	}
}
