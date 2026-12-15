package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"

	identityrekey "wf/backend/internal/identity/rekey"
	"wf/backend/internal/platform/keys"
	teamsrekey "wf/backend/internal/teams/rekey"
)

// Разовые команды api — без базы: разбор аргументов и окружения до подключения (поведение с базой —
// identity/rekey.TestRekey под ролью api).

func TestCommandRejectsUnknown(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"identity"}, {"identity", "rekeys"}, {"geo", "import"},
		{"identity", "rekey", "extra"}, {"identity", "rekey", "--dry"}} {
		err := dispatch(context.Background(), args, nil, io.Discard, io.Discard)
		if !errors.Is(err, errUsage) || !strings.Contains(err.Error(), "identity rekey [--dry-run]") {
			t.Fatalf("%q: %v; want errUsage с подсказкой", args, err)
		}
	}
}

// Команда teams rekey (план teams 1, Task 9, R18): неизвестная форма — ошибка использования (код выхода 2) с подсказкой;
// кольцо API_TEAMS_INVITE_KEYS — до базы (нет или битое — ошибка с именем ключа без подключения); --dry-run
// разбирается и доходит до подключения к базе. Поведение с базой — teams/rekey.TestRekey под ролью api.
func TestTeamsRekeyCommand(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"teams"}, {"teams", "rekeys"}, {"teams", "rekey", "extra"},
		{"teams", "rekey", "--dry"}} {
		err := dispatch(context.Background(), args, nil, io.Discard, io.Discard)
		if !errors.Is(err, errUsage) || exitCode(err) != 2 || !strings.Contains(err.Error(), "teams rekey [--dry-run]") {
			t.Fatalf("%q: %v; want errUsage с подсказкой", args, err)
		}
	}
	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	const dbURL = "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1"
	for name, tc := range map[string]struct {
		environ []string
		args    []string
		want    string
	}{
		"нет кольца":   {[]string{dbURL}, nil, "TEAMS_INVITE_KEYS"},
		"битое кольцо": {[]string{dbURL, "API_TEAMS_INVITE_KEYS=bad"}, nil, "API_TEAMS_INVITE_KEYS"},
		"нет базы":     {[]string{"API_TEAMS_INVITE_KEYS=" + key}, nil, "DATABASE_URL"},
		"dry-run":      {[]string{dbURL, "API_TEAMS_INVITE_KEYS=" + key, "API_EMBED_WORKER=true"}, []string{"--dry-run"}, "127.0.0.1"},
	} {
		err := dispatch(context.Background(), append([]string{"teams", "rekey"}, tc.args...), tc.environ, io.Discard, io.Discard)
		if err == nil || errors.Is(err, errUsage) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "WORKER_") {
			t.Fatalf("%s: %v; want ошибку про %s", name, err, tc.want)
		}
	}
}

// Итог teams rekey: числа отчёта; нечитаемые строки (ключ ушёл из кольца) — ошибка с подсказкой (код выхода 1);
// чисто — совет, когда убирать старый ключ; --dry-run — «ничего не записано».
func TestPrintTeamsRekey(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	if err := printTeamsRekey(&out, teamsrekey.Report{Scanned: 3, Resealed: 2, Skipped: 1}, false); err != nil ||
		!strings.Contains(out.String(), "под старыми ключами 3, перешифровано 2, пропущено (перевыпущены) 1") ||
		!strings.Contains(out.String(), "повторите") {
		t.Fatalf("итог: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := printTeamsRekey(&out, teamsrekey.Report{}, false); err != nil ||
		!strings.Contains(out.String(), "старые ключи можно убрать из API_TEAMS_INVITE_KEYS") {
		t.Fatalf("чисто: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := printTeamsRekey(&out, teamsrekey.Report{Scanned: 2}, true); err != nil ||
		!strings.Contains(out.String(), "пробный прогон") || strings.Contains(out.String(), "можно убрать") {
		t.Fatalf("пробный: %v\n%s", err, out.String())
	}
	out.Reset()
	err := printTeamsRekey(&out, teamsrekey.Report{Scanned: 1, Failed: 1}, false)
	if err == nil || exitCode(err) != 1 || !strings.Contains(err.Error(), "API_TEAMS_INVITE_KEYS") {
		t.Fatalf("нечитаемые: %v", err)
	}
}

// m2 ревью 4: код выхода — как у worker и admin-api: опечатка в команде — 2, прочие ошибки (нечитаемые строки,
// конфиг, база) — 1.
func TestExitCode(t *testing.T) {
	t.Parallel()
	err := dispatch(context.Background(), []string{"identity", "rekeys"}, nil, io.Discard, io.Discard)
	if code := exitCode(err); code != 2 {
		t.Fatalf("опечатка: код %d (%v), ждали 2", code, err)
	}
	unreadable := printRekey(io.Discard, identityrekey.Report{CurrentKey: "cur",
		UnreadableMFA: []uuid.UUID{uuid.MustParse("01930000-0000-7000-8000-000000000003")}})
	if code := exitCode(unreadable); unreadable == nil || code != 1 {
		t.Fatalf("нечитаемые строки: код %d (%v), ждали 1", code, unreadable)
	}
	if code := exitCode(errors.New("сбой базы")); code != 1 {
		t.Fatalf("прочая ошибка: код %d, ждали 1", code)
	}
}

func TestRekeyNeedsRingBeforeDatabase(t *testing.T) {
	t.Parallel()
	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		environ []string
		want    string
	}{
		"нет кольца": {[]string{"API_DATABASE_URL=postgres://127.0.0.1:1/x"}, "SECRET_KEYS"},
		"битое кольцо": {[]string{"API_DATABASE_URL=postgres://127.0.0.1:1/x", "API_IDENTITY_SECRET_KEYS=bad",
			"API_IDENTITY_DEVICE_KEYS=" + key, "API_IDENTITY_TOTP_ISSUER=WF"}, "API_IDENTITY_SECRET_KEYS"},
		"нет базы": {[]string{"API_IDENTITY_SECRET_KEYS=" + key, "API_IDENTITY_DEVICE_KEYS=" + key,
			"API_IDENTITY_TOTP_ISSUER=WF"}, "DATABASE_URL"},
	} {
		err := dispatch(context.Background(), []string{"identity", "rekey"}, tc.environ, io.Discard, io.Discard)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: %v; want ошибку про %s", name, err, tc.want)
		}
	}
}

// Прогон прерван (обрыв соединения посреди пачки) — сначала то, что успели (перешифровано до обрыва, нечитаемые уже
// найденные), без совета убирать ключи, затем ошибка с подсказкой «повторите»; прогон не начался — только ошибка.
func TestRekeyInterruptedPrintsPartial(t *testing.T) {
	t.Parallel()
	bad := uuid.MustParse("01930000-0000-7000-8000-000000000002")
	runErr := errors.New("conn reset")
	var out bytes.Buffer
	err := reportRekey(&out, identityrekey.Report{CurrentKey: "cur", MFA: 3, MFABefore: map[string]int{"old": 5},
		UnreadableMFA: []uuid.UUID{bad}}, runErr)
	if !errors.Is(err, runErr) || !strings.Contains(err.Error(), "повторите") {
		t.Fatalf("ошибка: %v", err)
	}
	for _, w := range []string{"текущий ключ cur", "прогон прерван", "перешифровано до обрыва: секретов TOTP 3",
		"до old=5", "нечитаемые секреты TOTP (id аккаунтов): " + bad.String()} {
		if !strings.Contains(out.String(), w) {
			t.Fatalf("в выводе нет %q:\n%s", w, out.String())
		}
	}
	for _, no := range []string{"можно убрать", "после"} {
		if strings.Contains(out.String(), no) {
			t.Fatalf("в частичном итоге %q:\n%s", no, out.String())
		}
	}
	out.Reset()
	if err := reportRekey(&out, identityrekey.Report{}, runErr); !errors.Is(err, runErr) || out.Len() != 0 {
		t.Fatalf("прогон не начался: %v, вывод %q", err, out.String())
	}
	out.Reset()
	if err := reportRekey(&out, identityrekey.Report{CurrentKey: "cur", RecoveryOldKeys: map[string]int{}}, nil); err != nil ||
		!strings.Contains(out.String(), "по числам старые ключи можно убрать") {
		t.Fatalf("полный прогон: %v\n%s", err, out.String())
	}
}

func TestPrintRekeyReport(t *testing.T) {
	t.Parallel()
	bad := uuid.MustParse("01930000-0000-7000-8000-000000000001")
	for name, tc := range map[string]struct {
		rep     identityrekey.Report
		want    []string
		wantErr bool
	}{
		"чисто": {rep: identityrekey.Report{CurrentKey: "cur", MFA: 2, Apple: 1,
			MFABefore: map[string]int{"old": 2}, MFAAfter: map[string]int{"cur": 2}, AppleBefore: map[string]int{"old": 1},
			AppleAfter: map[string]int{"cur": 1}, RecoveryOldKeys: map[string]int{}},
			want: []string{"текущий ключ cur", "перешифровано: секретов TOTP 2, refresh-токенов Apple 1",
				"секреты TOTP по ключам: до old=2; после cur=2", "резервные коды под старыми ключами: нет",
				"по числам старые ключи можно убрать", "не раньше 7 дней"}},
		"коды под старым": {rep: identityrekey.Report{CurrentKey: "cur", MFAAfter: map[string]int{"cur": 1},
			AppleAfter: map[string]int{}, RecoveryOldKeys: map[string]int{"old": 3}},
			want: []string{"резервные коды под старыми ключами: old=3", "старые ключи убирать нельзя"}},
		"пробный": {rep: identityrekey.Report{CurrentKey: "cur", DryRun: true, MFA: 4, MFABefore: map[string]int{"old": 4}},
			want: []string{"пробный прогон", "было бы перешифровано: секретов TOTP 4"}},
		"нечитаемые": {rep: identityrekey.Report{CurrentKey: "cur", UnreadableMFA: []uuid.UUID{bad}},
			want: []string{"нечитаемые секреты TOTP (id аккаунтов): " + bad.String()}, wantErr: true},
	} {
		var out bytes.Buffer
		err := printRekey(&out, tc.rep)
		for _, w := range tc.want {
			if !strings.Contains(out.String(), w) {
				t.Fatalf("%s: в выводе нет %q:\n%s", name, w, out.String())
			}
		}
		if (err != nil) != tc.wantErr {
			t.Fatalf("%s: ошибка %v, want %v", name, err, tc.wantErr)
		}
	}
}

// Команда identity rekey идёт через dispatch мимо run: флаг встроенного воркера она не читает и WORKER_* не требует —
// ошибка прежняя (о базе), не о WORKER_.
func TestRekeyIgnoresEmbedFlag(t *testing.T) {
	t.Parallel()
	key, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{"API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1", "API_EMBED_WORKER=true",
		"API_IDENTITY_SECRET_KEYS=" + key, "API_IDENTITY_DEVICE_KEYS=" + key, "API_IDENTITY_TOTP_ISSUER=WF"}
	err = dispatch(context.Background(), []string{"identity", "rekey", "--dry-run"}, env, io.Discard, io.Discard)
	if err == nil || strings.Contains(err.Error(), "WORKER_") || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("err = %v, ждали ошибку подключения без WORKER_", err)
	}
}
