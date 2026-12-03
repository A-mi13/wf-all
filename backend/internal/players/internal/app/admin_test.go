package app

import (
	"errors"
	"slices"
	"testing"

	"wf/backend/internal/players/internal/domain"
)

// Вход очистки (спека §7.2): поля — в порядке display_name, favourite_club, motto без повторов (событие и журнал не
// зависят от порядка в теле); поле вне трёх — ошибка сервера (контракт отвергает его раньше); other без комментария
// (пусто, одни пробелы) — FieldError comment required; у прочих причин комментарий не обязателен.
func TestNormalizeClear(t *testing.T) {
	t.Parallel()
	got, err := normalizeClear(ClearInput{Fields: []domain.PublicField{domain.FieldMotto, domain.FieldDisplayName,
		domain.FieldMotto}, ReasonCode: "spam"})
	if err != nil || !slices.Equal(got, []domain.PublicField{domain.FieldDisplayName, domain.FieldMotto}) {
		t.Fatalf("порядок: %v %v", got, err)
	}
	if _, err := normalizeClear(ClearInput{Fields: []domain.PublicField{domain.FieldHeightCM}, ReasonCode: "spam"}); err == nil {
		t.Fatal("height_cm очищается сотрудником")
	}
	for _, c := range []string{"", " \t "} {
		_, err := normalizeClear(ClearInput{Fields: []domain.PublicField{domain.FieldMotto}, ReasonCode: reasonOther, Comment: c})
		fe, ok := errors.AsType[*domain.FieldError](err)
		if !ok || *fe != (domain.FieldError{Field: "comment", Rule: domain.RuleRequired}) {
			t.Fatalf("other без комментария %q: %v", c, err)
		}
	}
	if _, err := normalizeClear(ClearInput{Fields: []domain.PublicField{domain.FieldMotto}, ReasonCode: reasonOther,
		Comment: "реклама"}); err != nil {
		t.Fatal(err)
	}
}
