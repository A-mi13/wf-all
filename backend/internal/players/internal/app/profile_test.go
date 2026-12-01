package app

import (
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/players/internal/domain"
)

// 23514 по ограничению поля, дошедшее до базы мимо домена, — FieldError этого поля (422), а не 500 (спека §3.1);
// ограничение не поля правки и прочие ошибки — сбой (500), обёрнутый с исходной ошибкой.
func TestCheckViolationTo422(t *testing.T) {
	t.Parallel()
	for name, want := range checkFields {
		err := checkViolation(fmt.Errorf("обёртка: %w", &pgconn.PgError{Code: "23514", ConstraintName: name}))
		fe, ok := errors.AsType[*domain.FieldError](err)
		if !ok || *fe != want {
			t.Errorf("%s: %v, ждали %+v", name, err, want)
		}
	}
	if len(checkFields) != 9 {
		t.Errorf("ограничений полей %d, ждали 9 (CHECK player_profiles по полям правки, 0029)", len(checkFields))
	}
	for _, err := range []error{
		&pgconn.PgError{Code: "23514", ConstraintName: "player_profiles_version_check"},
		&pgconn.PgError{Code: "23505", ConstraintName: "player_profiles_height"},
		errors.New("соединение"),
	} {
		got := checkViolation(err)
		if _, ok := errors.AsType[*domain.FieldError](got); ok || !errors.Is(got, err) {
			t.Errorf("%v → %v: ждали сбой с исходной ошибкой", err, got)
		}
	}
}

// Форма ника ссылки (спека identity §5.8, не строже её): 3–20 символов после NFKC, буквы любой письменности, цифры,
// «_», «.», «-».
func TestNicknameForm(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]bool{
		"tomcat": true, "Костя_10": true, "a.b-c": true, "ТОМСАТ": true, "abc": true, "abcdefghij0123456789": true,
		"": false, "ab": false, "abcdefghij01234567890": false, "bad nick": false, "x@y.z": false, "../etc": false,
		"a" + string(rune(0x200b)) + "bc": false, "ｔｏｍ": true, // полноширинные — после NFKC латиница
	} {
		if got := nicknameForm(s); got != want {
			t.Errorf("%q: %v, ждали %v", s, got, want)
		}
	}
}
