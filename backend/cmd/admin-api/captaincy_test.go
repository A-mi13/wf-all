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
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams/teamstest"
)

// Прод-сборка (без тега wf_e2e; спека players §10.2, план players R6): ровно RequiredCaptainChecks;
// players.profile_complete — настоящая проверка (на транзакции тестовой базы под ролью admin: нет строки профиля —
// profile_incomplete, основная позиция задана — выполнено), teams.city_captaincy — настоящая проверка teams (капитан
// команды города — captain_elsewhere_in_city, без команды — выполнено). Тестовые пакеты identitytest, playerstest и
// teamstest в зависимостях бинарника отсутствуют.
func TestCaptainChecksProdBuild(t *testing.T) {
	t.Parallel()
	cs := captainChecks()
	if err := identity.ValidateCaptainChecks(cs); err != nil {
		t.Fatal(err)
	}
	pools := dbtest.NewPoolsAs(t, "admin")
	ctx := context.Background()
	var bare, done uuid.UUID
	for nick, id := range map[string]*uuid.UUID{"cap_bare": &bare, "cap_done": &done} {
		if err := pools.Owner.QueryRow(ctx, `INSERT INTO users (email, email_verified_at, nickname, birth_date)
			VALUES ($1 || '@example.com', now(), $1, '2000-01-01') RETURNING id`, nick).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pools.Owner.Exec(ctx, `INSERT INTO player_profiles (user_id, primary_position, created_at, updated_at)
		VALUES ($1, 'MID', now(), now())`, done); err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		switch c.Name() {
		case identity.CheckProfileComplete:
			if err := pgx.BeginTxFunc(ctx, pools.As, pgx.TxOptions{}, func(tx pgx.Tx) error {
				reason, ok, err := c.Check(ctx, tx, bare, uuid.New())
				if err != nil || ok || reason != "profile_incomplete" {
					t.Errorf("%s без профиля: %q %v %v", c.Name(), reason, ok, err)
				}
				reason, ok, err = c.Check(ctx, tx, done, uuid.New())
				if err != nil || !ok || reason != "" {
					t.Errorf("%s с позицией: %q %v %v — прод-сборка не проверяет профиль", c.Name(), reason, ok, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		case identity.CheckCityCaptaincy:
			city, err := teamstest.SeedCity(ctx, pools.Owner, teamstest.City{Code: "CA", Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := teamstest.SeedTeam(ctx, pools.Owner, teamstest.Team{CityID: city, CaptainID: done}); err != nil {
				t.Fatal(err)
			}
			if err := pgx.BeginTxFunc(ctx, pools.As, pgx.TxOptions{}, func(tx pgx.Tx) error {
				reason, ok, err := c.Check(ctx, tx, done, city)
				if err != nil || ok || reason != "captain_elsewhere_in_city" {
					t.Errorf("%s капитана команды города: %q %v %v — прод-сборка обходит правило", c.Name(), reason, ok, err)
				}
				reason, ok, err = c.Check(ctx, tx, bare, city)
				if err != nil || !ok || reason != "" {
					t.Errorf("%s без команды: %q %v %v", c.Name(), reason, ok, err)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		default:
			t.Errorf("неизвестный порт %s", c.Name())
		}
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
	for _, want := range []string{"wf/backend/internal/identity", "wf/backend/internal/players"} {
		if !slices.Contains(deps, want) {
			t.Fatalf("go list не вернул %s — проверка вхолостую", want)
		}
	}
	for _, bad := range []string{"wf/backend/internal/identity/identitytest", "wf/backend/internal/players/playerstest",
		"wf/backend/internal/teams/teamstest"} {
		if slices.Contains(deps, bad) {
			t.Fatalf("прод-бинарник тянет %s", bad)
		}
	}
}
