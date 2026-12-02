//go:build !wf_e2e

package main

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/testkit/dbtest"
)

// Прод-сборка (без тега wf_e2e) подключает ровно RequiredCaptainChecks (спека players §10.2, план R6):
// players.profile_complete — настоящая проверка в транзакции заявки под ролью api (нет профиля — profile_incomplete,
// основная позиция задана — выполнено); teams.city_captaincy — «недоступно» до модуля teams. Пакет identitytest в
// зависимостях бинарника отсутствует.
func TestCaptainChecksProdBuild(t *testing.T) {
	t.Parallel()
	cs := captainChecks()
	if err := identity.ValidateCaptainChecks(cs); err != nil {
		t.Fatal(err)
	}
	pools := dbtest.NewPoolsAs(t, "api")
	ctx := context.Background()
	seed := func(nick string) uuid.UUID {
		var id uuid.UUID
		if err := pools.Owner.QueryRow(ctx, `INSERT INTO users (email, email_verified_at, nickname, birth_date)
			VALUES ($1 || '@example.com', now(), $1, '2000-01-01') RETURNING id`, nick).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	empty, complete := seed("cap_prod_empty"), seed("cap_prod_full")
	if _, err := pools.Owner.Exec(ctx, `INSERT INTO player_profiles (user_id, primary_position, created_at, updated_at)
		VALUES ($1, 'MID', now(), now())`, complete); err != nil {
		t.Fatal(err)
	}
	check := func(c identity.CaptainCheck, user uuid.UUID) (reason string, ok bool, err error) {
		err = db.InTx(ctx, pools.As, func(ctx context.Context, tx pgx.Tx) error {
			reason, ok, err = c.Check(ctx, tx, user, uuid.New())
			return err
		})
		return reason, ok, err
	}
	seen := map[string]bool{}
	for _, c := range cs {
		seen[c.Name()] = true
		switch c.Name() {
		case identity.CheckProfileComplete:
			if reason, ok, err := check(c, empty); err != nil || ok || reason != "profile_incomplete" {
				t.Errorf("%s без профиля: %q %v %v — ждали profile_incomplete", c.Name(), reason, ok, err)
			}
			if reason, ok, err := check(c, complete); err != nil || !ok || reason != "" {
				t.Errorf("%s с основной позицией: %q %v %v — ждали выполнено", c.Name(), reason, ok, err)
			}
		case identity.CheckCityCaptaincy:
			reason, ok, err := c.Check(ctx, nil, uuid.New(), uuid.New())
			if err != nil || ok || reason != "checks_unavailable" {
				t.Errorf("%s: %q %v %v — до teams только «недоступно»", c.Name(), reason, ok, err)
			}
		default:
			t.Errorf("неизвестный порт %s", c.Name())
		}
	}
	if len(seen) != len(identity.RequiredCaptainChecks) {
		t.Fatalf("порты %v", seen)
	}
	cmd := exec.CommandContext(ctx, "go", "list", "-deps", ".")
	cmd.Env = append(cmd.Environ(), "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok {
			t.Fatalf("go list: %v\n%s", err, ee.Stderr)
		}
		t.Fatal(err)
	}
	deps := strings.Fields(string(out))
	if !slices.Contains(deps, "wf/backend/internal/identity") {
		t.Fatal("go list не вернул identity — проверка вхолостую")
	}
	if slices.Contains(deps, "wf/backend/internal/identity/identitytest") {
		t.Fatal("прод-бинарник тянет identity/identitytest")
	}
}
