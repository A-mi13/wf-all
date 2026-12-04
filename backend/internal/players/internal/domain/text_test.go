package domain

import (
	"strings"
	"testing"
)

// Пределы по полям и имя поля в ошибке; правила текста (класс символов, стоп-лист, ссылки, телефоны) — в
// platform/freetext (TestCheck): спека pitches Р10.
func TestCheckText(t *testing.T) {
	cases := []struct {
		name, field, in, rule string
	}{
		// длины по полям — после NFKC и обрезки, в символах
		{"имя обычное", "display_name", "Иван Петров", ""},
		{"имя пустое", "display_name", "", "length"},
		{"имя 40", "display_name", strings.Repeat("я", 40), ""},
		{"имя 41", "display_name", strings.Repeat("я", 41), "length"},
		{"имя 40 и пробелы по краям", "display_name", "  " + strings.Repeat("я", 40) + "  ", ""},
		{"клуб 40", "favourite_club", strings.Repeat("z", 40), ""},
		{"клуб 41", "favourite_club", strings.Repeat("z", 41), "length"},
		{"девиз 80", "motto", strings.Repeat("я", 80), ""},
		{"девиз 81", "motto", strings.Repeat("я", 81), "length"},
		// правило freetext приходит с именем поля
		{"девиз в две строки", "motto", "Играю\nвсегда", "format"},
		{"мат в клубе", "favourite_club", "Fuck FC", "content"},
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
	t.Run("неизвестное поле — паника", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("CheckText(\"note\", …) не паниковал")
			}
		}()
		_ = CheckText("note", "текст")
	})
}
