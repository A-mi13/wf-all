package pdheader_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/pdheader"
)

// problemOf — статус, код и поля ProblemError (не ProblemError — Fatal).
func problemOf(t *testing.T, err error) httpx.Problem {
	t.Helper()
	pe, ok := errors.AsType[httpx.ProblemError](err)
	if !ok {
		t.Fatalf("ошибка %v — не ProblemError", err)
	}
	return pe.Problem()
}

func wantField(t *testing.T, name string, err error, status int, field, rule string) {
	t.Helper()
	p := problemOf(t, err)
	if p.Status != status || p.Code != httpx.CodeValidationFailed || len(p.Errors) != 1 || p.Errors[0].Field != field ||
		rule != "" && p.Errors[0].Code != rule {
		t.Errorf("%s: %+v, ждали %d validation.failed по %s %s", name, p, status, field, rule)
	}
}

// TestPdheaderSameAsIdentity — перенос identity/admin/headers.go (план players R2) без изменения поведения: случаи
// TestDecodeAccessReason identity дословно на pdheader.AccessReason, пределы и отказы почты — на pdheader.Lookup в
// байтах; ник — в рунах (ревью T1: 64 кириллических символа — не 422, 65 — 422 maxLength).
func TestPdheaderSameAsIdentity(t *testing.T) {
	t.Parallel()
	t.Run("AccessReason", func(t *testing.T) {
		t.Parallel()
		const field = "header.X-WF-Access-Reason"
		ok := map[string]string{
			"%D0%BE%D0%B1%D1%80%D0%B0%D1%89%D0%B5%D0%BD%D0%B8%D0%B5%204812": "обращение 4812",
			"abc":                         "abc",
			"%D1%8F%D1%8F%D1%8F":          "яяя", // 3 руны, 6 байт
			strings.Repeat("%D1%8F", 200): strings.Repeat("я", 200),
			"ticket-42%3A%20%D0%BF%D0%BE%D1%87%D1%82%D0%B0": "ticket-42: почта",
			"cafe%CC%81": "café", // комбинирующий знак при букве — видимый текст
		}
		for raw, want := range ok {
			if got, err := pdheader.AccessReason(raw); err != nil || got != want {
				t.Errorf("%q → %q %v, ждали %q", raw, got, err, want)
			}
		}
		for _, raw := range []string{"%D0%", "%ZZabc", "abc%", "%FF%FE%FD"} {
			_, err := pdheader.AccessReason(raw)
			wantField(t, raw, err, http.StatusBadRequest, field, "format")
		}
		for _, raw := range []string{"", "ab", "%D1%8F%D1%8F", "%20%20%20"} {
			_, err := pdheader.AccessReason(raw)
			wantField(t, raw, err, http.StatusUnprocessableEntity, field, "minLength")
		}
		_, err := pdheader.AccessReason(strings.Repeat("%D1%8F", 201))
		wantField(t, "201 руна", err, http.StatusUnprocessableEntity, field, "maxLength")
		for _, raw := range []string{"%00%00%00", "abc%0Adef", "abc%1B", "%E2%80%8B%E2%80%8B%E2%80%8B", "ab%E2%80%8B",
			"abc%C2%85", "%E2%80%AEabc", "abc%EF%BB%BF",
			"abc%E2%80%A8def", "abc%E2%80%A9def", "%CC%81%CC%81%CC%81", "%20%CC%81%CC%81%CC%81%20", "%E2%83%9D%E2%83%9D%E2%83%9D"} {
			_, err := pdheader.AccessReason(raw)
			wantField(t, raw, err, http.StatusUnprocessableEntity, field, "format")
		}
	})
	t.Run("LookupBytes", func(t *testing.T) {
		t.Parallel()
		const field = "header.X-WF-Lookup-Email"
		if got, err := pdheader.Lookup("ivan.petrov%40mail.example", field, 254, pdheader.Bytes); err != nil ||
			got != "ivan.petrov@mail.example" {
			t.Fatalf("почта: %q %v", got, err)
		}
		for _, raw := range []string{"ivan%40mail%2", "%E0%A4%A"} {
			_, err := pdheader.Lookup(raw, field, 254, pdheader.Bytes)
			wantField(t, raw, err, http.StatusBadRequest, field, "format")
		}
		// 127 кириллических букв — 254 байта (предел), 128 — 256 байт
		if _, err := pdheader.Lookup(strings.Repeat("%D1%8F", 127), field, 254, pdheader.Bytes); err != nil {
			t.Fatalf("254 байта: %v", err)
		}
		_, err := pdheader.Lookup(strings.Repeat("%D1%8F", 128), field, 254, pdheader.Bytes)
		wantField(t, "256 байт", err, http.StatusUnprocessableEntity, field, "maxLength")
		for _, raw := range []string{"ivan%00%40mail.example", "iv%E2%80%8Ban%40mail.example", "ivan%40mail.example%0A"} {
			_, err := pdheader.Lookup(raw, field, 254, pdheader.Bytes)
			wantField(t, raw, err, http.StatusUnprocessableEntity, field, "format")
		}
		wantField(t, "Invalid", pdheader.Invalid(field, "format"), http.StatusUnprocessableEntity, field, "format")
	})
	t.Run("LookupRunes", func(t *testing.T) {
		t.Parallel()
		const field = "header.X-WF-Lookup-Nickname"
		got, err := pdheader.Lookup(strings.Repeat("%D0%96", 64), field, 64, pdheader.Runes)
		if err != nil || got != strings.Repeat("Ж", 64) {
			t.Fatalf("64 руны (128 байт): %q %v", got, err)
		}
		_, err = pdheader.Lookup(strings.Repeat("%D0%96", 65), field, 64, pdheader.Runes)
		wantField(t, "65 рун", err, http.StatusUnprocessableEntity, field, "maxLength")
		_, err = pdheader.Lookup("kosta%E2%80%8B10", field, 64, pdheader.Runes)
		wantField(t, "ZWSP", err, http.StatusUnprocessableEntity, field, "format")
		_, err = pdheader.Lookup("kosta%D0", field, 64, pdheader.Runes)
		wantField(t, "битая", err, http.StatusBadRequest, field, "format")
	})
}
