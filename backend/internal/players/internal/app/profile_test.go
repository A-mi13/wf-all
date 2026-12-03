package app

import (
	"errors"
	"fmt"
	"strings"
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

// Предпроверка ника ссылки — только дешёвые границы (решение контроллера, раунд 1 ревью Task 4): не пусто, корректный
// UTF-8, ≤ 64 символов после NFKC, без управляющих. Правила формы identity не повторяются — их решает ResolveNickname
// (единый 404): ник любой письменности, в том числе с комбинирующими знаками (деванагари, тайский), и старые ники до
// правил 0025 доходят до базы.
func TestNicknameForm(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]bool{
		"tomcat": true, "Костя_10": true, "ТОМСАТ": true, "ｔｏｍ": true, "राहुल": true, "ปั้น": true,
		"ab": true, "bad nick": true, "x@y.z": true, strings.Repeat("я", 64): true,
		"": false, strings.Repeat("я", 65): false, "a\x00b": false, "a\nb": false,
		"a\u0085b": false, "a\x7fb": false, "\xffab": false,
	} {
		if got := nicknameForm(s); got != want {
			t.Errorf("%q: %v, ждали %v", s, got, want)
		}
	}
}
