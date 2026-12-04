package domain

import "wf/backend/internal/platform/freetext"

// textMax — предел длины свободного текста по полю, в символах после NFKC и обрезки (спека §3.2); минимум — 1.
var textMax = map[string]int{NameDisplayName: 40, NameFavouriteClub: 40, NameMotto: 80}

// cleanText — форма хранения свободного текста: NFKC, крайние пробелы обрезаны (freetext.Clean).
func cleanText(s string) string { return freetext.Clean(s) }

// CheckText — проверка свободного текста display_name, favourite_club, motto (спека §3.2, §3.7) в форме хранения
// (cleanText) с пределом поля из textMax: правило — platform/freetext (длина — length, класс символов — format, мат,
// ссылки, почта, телефоны, @упоминания — content; спека pitches Р10: перенос без изменения поведения). Неизвестное
// поле — ошибка программиста, паника.
func CheckText(field, s string) *FieldError {
	limit, ok := textMax[field]
	if !ok {
		panic("players/domain: CheckText: неизвестное поле " + field)
	}
	if rule := freetext.Check(cleanText(s), limit); rule != "" {
		return &FieldError{field, rule}
	}
	return nil
}
