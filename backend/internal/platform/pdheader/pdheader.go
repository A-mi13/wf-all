// Package pdheader — заголовки ПД админки (план players R2; перенос identity/admin/headers.go без изменения поведения):
// причина доступа X-WF-Access-Reason и значение поиска X-WF-Lookup-* (почта identity, ник players) — UTF-8 в
// percent-encoding (encodeURIComponent; символы вне алфавита отсекает pattern валидатора контракта). Функции — над
// сырой строкой заголовка из typed-параметра strict-хендлера; имя поля ошибки (header.X-WF-…) — параметр.
// Битая кодировка (обрыв «%», не hex, не UTF-8 после декодирования) — 400 validation.failed по полю заголовка;
// значение после декодирования вне правил — 422 validation.failed по тому же полю.
package pdheader

import (
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"wf/backend/internal/platform/emailaddr"
	"wf/backend/internal/platform/httpx"
)

// FieldAccessReason — поле ошибки причины доступа.
const FieldAccessReason = "header.X-WF-Access-Reason"

const (
	minAccessReason = 3   // символов (рун) после декодирования и обрезки пробелов
	maxAccessReason = 200 // символов
)

// Length — мера длины значения поиска для предела Lookup.
type Length func(string) int

// Bytes — длина в байтах (почта: предел emailaddr — 254 байта).
func Bytes(s string) int { return len(s) }

// Runes — длина в символах (рунах; ник: контракт — «≤ 64 символов после декодирования»).
func Runes(s string) int { return utf8.RuneCountInString(s) }

// problem — validation.failed по полю заголовка со статусом 400 или 422: у httpx.NewFieldError статус всегда 400.
type problem struct {
	status      int
	field, rule string
}

func (e problem) Error() string {
	return "httpx: " + httpx.CodeValidationFailed + ": " + e.field + " " + e.rule
}

func (e problem) Problem() httpx.Problem {
	return httpx.Problem{Status: e.status, Code: httpx.CodeValidationFailed,
		Errors: []httpx.FieldError{{Field: e.field, Code: e.rule}}}
}

// Invalid — 422 validation.failed по полю заголовка с правилом rule (значение декодировано, но не годится: например,
// не адрес почты).
func Invalid(field, rule string) error {
	return problem{status: http.StatusUnprocessableEntity, field: field, rule: rule}
}

// Decode — percent-decoding значения заголовка; битая кодировка — 400 format по field.
func Decode(raw, field string) (string, error) {
	s, err := url.PathUnescape(raw)
	if err != nil || !utf8.ValidString(s) {
		return "", problem{status: http.StatusBadRequest, field: field, rule: "format"}
	}
	return s, nil
}

// VisibleText — нет управляющих (C0, C1, DEL, перевод строки) и невидимых символов (emailaddr.IsInvisible: Cf, ZWSP,
// bidi, BOM, заполнители), разделителей строки и абзаца (U+2028, U+2029 — Zl, Zp: перевод строки в журнале), и не
// строка из одних комбинирующих знаков (Mn, Me, Mc) с пробелами — она проходит минимум длины, а на вид пуста (m2
// итогового ревью Б). NUL Postgres в text не примет (500), невидимые дают пустую на вид запись журнала (I1 ревью W1).
// Иначе — 422 format по field. Пустая строка и одни пробелы — не здесь (minLength вызывающего).
func VisibleText(s, field string) error {
	marks, base := false, false
	for _, r := range s {
		switch {
		case unicode.IsControl(r) || emailaddr.IsInvisible(r) || unicode.In(r, unicode.Zl, unicode.Zp):
			return Invalid(field, "format")
		case unicode.IsMark(r):
			marks = true
		case !unicode.IsSpace(r):
			base = true
		}
	}
	if marks && !base {
		return Invalid(field, "format")
	}
	return nil
}

// AccessReason — причина доступа к ПД: после декодирования без управляющих и невидимых символов, без крайних
// пробелов 3–200 символов, иначе 422 (minLength, maxLength). Причина уходит только в audit_log.reason, не в логи.
func AccessReason(raw string) (string, error) {
	s, err := Decode(raw, FieldAccessReason)
	if err != nil {
		return "", err
	}
	if err := VisibleText(s, FieldAccessReason); err != nil {
		return "", err
	}
	s = strings.TrimSpace(s)
	switch n := utf8.RuneCountInString(s); {
	case n < minAccessReason:
		return "", Invalid(FieldAccessReason, "minLength")
	case n > maxAccessReason:
		return "", Invalid(FieldAccessReason, "maxLength")
	}
	return s, nil
}

// Lookup — значение поиска X-WF-Lookup-* по полю field: декодирование (битое — 400), видимый текст (422 format),
// длина по мере length не больше limit (иначе 422 maxLength). Значение не обрезается: каноническую форму и правила
// формы (почта — emailaddr.Normalize, ник — normalize_text в базе) решает вызывающий.
func Lookup(raw, field string, limit int, length Length) (string, error) {
	s, err := Decode(raw, field)
	if err != nil {
		return "", err
	}
	if err := VisibleText(s, field); err != nil {
		return "", err
	}
	if length(s) > limit {
		return "", Invalid(field, "maxLength")
	}
	return s, nil
}
