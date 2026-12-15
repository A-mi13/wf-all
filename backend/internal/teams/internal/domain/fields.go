// Package domain — чистые правила teams без БД, HTTP и часов (спека teams §3.2–§3.7, §11.1; план teams 1, R6, R8,
// R9, R10, R12, R13): поля команды и их проверка, лимиты состава, slug, условия вступления, код ссылки-приглашения,
// видимость капитана. Время, город, страна и возраст передаёт вызывающий (сервис).
package domain

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"wf/backend/internal/platform/displayname"
	"wf/backend/internal/platform/freetext"
)

// Format — формат игры (enum match_format, 0004).
type Format string

const (
	Format5x5   Format = "5x5"
	Format6x6   Format = "6x6"
	Format7x7   Format = "7x7"
	Format8x8   Format = "8x8"
	Format9x9   Format = "9x9"
	Format11x11 Format = "11x11"
)

// Color — цвет формы (TeamColor, R12): закрытый список, его же повторяет CHECK teams_colors (0032).
type Color string

const (
	ColorWhite  Color = "white"
	ColorBlack  Color = "black"
	ColorRed    Color = "red"
	ColorBlue   Color = "blue"
	ColorNavy   Color = "navy"
	ColorSky    Color = "sky"
	ColorGreen  Color = "green"
	ColorYellow Color = "yellow"
	ColorOrange Color = "orange"
	ColorPurple Color = "purple"
	ColorMaroon Color = "maroon"
	ColorGrey   Color = "grey"
)

// Colors — все цвета R12 в порядке контракта.
var Colors = []Color{ColorWhite, ColorBlack, ColorRed, ColorBlue, ColorNavy, ColorSky, ColorGreen, ColorYellow,
	ColorOrange, ColorPurple, ColorMaroon, ColorGrey}

// Имена полей — как в контракте (тела createTeam, updateTeam, renameTeam, заявки): поле FieldError.
const (
	FieldName          = "name"
	FieldDescription   = "description"
	FieldMessage       = "message"
	FieldPrimaryFormat = "primary_format"
	FieldRosterLimit   = "roster_limit"
	FieldMinAge        = "min_age"
	FieldMaxAge        = "max_age"
	FieldColors        = "colors"
)

// Правила FieldError (контракт validation.failed).
const (
	RuleRequired = "required"
	RuleLength   = freetext.RuleLength
	RuleFormat   = freetext.RuleFormat
	RuleContent  = freetext.RuleContent
	RuleRange    = "range"
	RuleEnum     = "enum"
	RuleMismatch = "mismatch"
	RuleConflict = "conflict"
)

// Константы домена (спека §3.3, §11.1; правятся коммитом с тестом). Длины — в символах хранимой формы (NFC, крайние
// пробелы обрезаны), как считает freetext.Check и CHECK char_length в 0032.
const (
	NameMin        = 2
	NameMax        = 40
	DescriptionMax = 300
	MessageMax     = 200
	MaxAge         = 99
	ShirtMin       = 1
	ShirtMax       = 99
	SlugMax        = 100
)

// Сроки (спека §11.1, Р46): ссылка, приглашение, заявка, повтор после отказа, переименование, смена порогов.
const (
	LinkTTL         = 30 * 24 * time.Hour
	InvitationTTL   = 14 * 24 * time.Hour
	RequestTTL      = 30 * 24 * time.Hour
	Cooldown        = 7 * 24 * time.Hour
	RenameEvery     = 90 * 24 * time.Hour
	ThresholdsEvery = 24 * time.Hour
)

// FieldError — нарушение правила поля (422 validation.failed): имя поля контракта и правило. Значения поля в ошибке
// нет — она может попасть в журнал сервера.
type FieldError struct{ Field, Rule string }

func (e *FieldError) Error() string { return "teams: field " + e.Field + ": " + e.Rule }

// rosterBounds — лимит состава по формату (спека §3.3, Р11; CHECK teams_roster_by_format в 0032).
var rosterBounds = map[Format][2]int{
	Format5x5:   {5, 12},
	Format6x6:   {6, 14},
	Format7x7:   {7, 16},
	Format8x8:   {8, 18},
	Format9x9:   {9, 20},
	Format11x11: {11, 25},
}

// RosterBounds — допустимый лимит состава формата f, включительно; неизвестный формат — ok=false.
func RosterBounds(f Format) (lo, hi int, ok bool) {
	b, ok := rosterBounds[f]
	return b[0], b[1], ok
}

// CleanName — название в форме хранения (Р17): freetext.CleanNFC («как ввели», «№» остаётся «№»), длина 2–40 символов
// этой формы — иначе RuleLength, затем freetext.Check (класс символов — RuleFormat, мат, ссылки, телефоны — RuleContent;
// содержимое — по NFKC-копии внутри Check).
func CleanName(s string) (string, *FieldError) {
	s = freetext.CleanNFC(s)
	if n := utf8.RuneCountInString(s); n < NameMin || n > NameMax {
		return "", &FieldError{FieldName, RuleLength}
	}
	if rule := freetext.Check(s, NameMax); rule != "" {
		return "", &FieldError{FieldName, rule}
	}
	return s, nil
}

// Respelling — next — исправление написания cur (решение пользователя 15.12; перепроверка волны I-W1): «скелеты»
// названий совпадают и не пусты. Скелет — NFKC, свёртка регистра (cases.Fold: и греческая ς — σ), NFD без меток Mn
// (ё → е), только буквы и цифры любой письменности. Ключ уникальности normalize_text оставляет лишь латиницу, а-яё и цифры, поэтому у греческого, CJK,
// украинской і он пуст или частичен; одного совпадения ключа мало — иначе смена названия целиком прошла бы без квоты.
// Эмодзи и знаки в скелет не входят: «Быки» → «Быки 🐂» — исправление.
func Respelling(cur, next string) bool {
	a := skeleton(cur)
	return a != "" && a == skeleton(next)
}

func skeleton(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(cases.Fold().String(norm.NFKC.String(s))) {
		if !unicode.Is(unicode.Mn, r) && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CleanDescription — описание в форме хранения (Р20): CleanNFC, ≤ 300 символов, freetext.Check (одна строка — внутри
// Check: перевод строки — RuleFormat). Пусто после очистки (в том числе одни пробелы) — "" без ошибки: «описания нет»,
// сервис пишет NULL (CHECK 0032 не пускает пустую строку).
func CleanDescription(s string) (string, *FieldError) {
	s = freetext.CleanNFC(s)
	if s == "" {
		return "", nil
	}
	if rule := freetext.Check(s, DescriptionMax); rule != "" {
		return "", &FieldError{FieldDescription, rule}
	}
	return s, nil
}

// CleanMessage — сообщение заявки в форме хранения (Р23): CleanNFC, ≤ 200 символов, класс символов displayname.OK
// (перевод строки, bidi, невидимые — RuleFormat); содержимое не проверяется. Пусто после очистки — "" без ошибки:
// «сообщения нет», сервис пишет NULL (CHECK 0032 не пускает пустую строку).
func CleanMessage(s string) (string, *FieldError) {
	s = freetext.CleanNFC(s)
	if s == "" {
		return "", nil
	}
	if utf8.RuneCountInString(s) > MessageMax {
		return "", &FieldError{FieldMessage, RuleLength}
	}
	if !displayname.OK(s) {
		return "", &FieldError{FieldMessage, RuleFormat}
	}
	return s, nil
}

// Settings — редактируемые настройки команды (createTeam, updateTeam). nil у MinAge, MaxAge, Description, Colors — не
// заданы. Description — уже после CleanDescription.
type Settings struct {
	Format         Format
	RosterLimit    int
	MinAge, MaxAge *int
	Description    *string
	Colors         *[2]Color
}

// ValidateSettings — формат, пороги и цвета (спека §3.3, R12); ошибка — первое нарушенное поле в этом порядке.
// Формат: пусто — RuleRequired, не из match_format — RuleEnum. Пороги: min_age в [minSignupAge, 99], max_age в
// [minSignupAge, 99] и не меньше min_age (на max_age) — иначе RuleRange; max_age ниже min_signup_age страны не пустил бы
// никого (младше порога регистрации игроков нет). Цвета: каждый из списка R12 — иначе RuleEnum, два одинаковых —
// RuleConflict. Лимит состава не проверяет: его правило зависит от числа активных и операции (RosterLimitOK; правка —
// 409 roster_limit_invalid), описание — CleanDescription.
func ValidateSettings(s Settings, minSignupAge int) *FieldError {
	switch _, _, ok := RosterBounds(s.Format); {
	case s.Format == "":
		return &FieldError{FieldPrimaryFormat, RuleRequired}
	case !ok:
		return &FieldError{FieldPrimaryFormat, RuleEnum}
	}
	if s.MinAge != nil && (*s.MinAge < minSignupAge || *s.MinAge > MaxAge) {
		return &FieldError{FieldMinAge, RuleRange}
	}
	if s.MaxAge != nil && (*s.MaxAge < minSignupAge || *s.MaxAge > MaxAge || s.MinAge != nil && *s.MaxAge < *s.MinAge) {
		return &FieldError{FieldMaxAge, RuleRange}
	}
	if s.Colors != nil {
		for _, c := range s.Colors {
			if !slices.Contains(Colors, c) {
				return &FieldError{FieldColors, RuleEnum}
			}
		}
		if s.Colors[0] == s.Colors[1] {
			return &FieldError{FieldColors, RuleConflict}
		}
	}
	return nil
}

// RosterLimitOK — лимит в пределах формата и не ниже числа активных не скрытых членов (Р22, R9). Неизвестный формат —
// false.
func RosterLimitOK(f Format, limit, activeCount int) bool {
	lo, hi, ok := RosterBounds(f)
	return ok && limit >= lo && limit <= hi && limit >= activeCount
}

// OverLimit — активных не скрытых больше лимита (R9: отмена удаления вернула человека сверх лимита).
func OverLimit(activeCount, limit int) bool { return activeCount > limit }

// ThresholdsChanged — изменился хотя бы один возрастной порог (значение, а не указатель; nil ≠ значение). Прочие поля
// не в счёт: «пороги не чаще раза в сутки» (Р46) касается только их.
func ThresholdsChanged(old, next Settings) bool {
	return !sameAge(old.MinAge, next.MinAge) || !sameAge(old.MaxAge, next.MaxAge)
}

func sameAge(a, b *int) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// DisplayName — отображаемое имя (Р18): название и название города на языке страны через пробел — «Быки Ставрополь».
func DisplayName(name, cityName string) string { return name + " " + cityName }
