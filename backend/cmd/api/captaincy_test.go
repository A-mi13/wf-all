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
	"wf/backend/internal/teams/teamstest"
)

// Прод-сборка (без тега wf_e2e) подключает ровно RequiredCaptainChecks (спека players §10.2, спека teams §10.1):
// players.profile_complete — настоящая проверка в транзакции заявки под ролью api (нет профиля — profile_incomplete,
// основная позиция задана — выполнено); teams.city_captaincy — настоящая проверка teams (капитан команды города —
// captain_elsewhere_in_city, без команды — выполнено). Пакеты identitytest и teamstest в зависимостях бинарника
// отсутствуют.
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
	check := func(c identity.CaptainCheck, user uuid.UUID, city ...uuid.UUID) (reason string, ok bool, err error) {
		cityID := uuid.New()
		if len(city) > 0 {
			cityID = city[0]
		}
		err = db.InTx(ctx, pools.As, func(ctx context.Context, tx pgx.Tx) error {
			reason, ok, err = c.Check(ctx, tx, user, cityID)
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
			city, capID := seedCaptainTeam(t, pools.Owner, "CA")
			if reason, ok, err := check(c, capID, city); err != nil || ok || reason != "captain_elsewhere_in_city" {
				t.Errorf("%s капитана команды города: %q %v %v — ждали captain_elsewhere_in_city", c.Name(), reason, ok, err)
			}
			if reason, ok, err := check(c, empty, city); err != nil || !ok || reason != "" {
				t.Errorf("%s без команды: %q %v %v — ждали выполнено", c.Name(), reason, ok, err)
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
	for _, bad := range []string{"wf/backend/internal/identity/identitytest", "wf/backend/internal/teams/teamstest"} {
		if slices.Contains(deps, bad) {
			t.Fatalf("прод-бинарник тянет %s", bad)
		}
	}
}

// seedCaptainTeam — страна code с городом и команда в нём с капитаном посевом (пул владельца); город и капитан.
func seedCaptainTeam(t *testing.T, owner teamstest.Execer, code string) (city, capID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	city, err := teamstest.SeedCity(ctx, owner, teamstest.City{Code: code, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if capID, err = teamstest.SeedUser(ctx, owner, teamstest.User{Nick: "cap_team_" + code, CityID: city}); err != nil {
		t.Fatal(err)
	}
	if _, err := teamstest.SeedTeam(ctx, owner, teamstest.Team{CityID: city, CaptainID: capID}); err != nil {
		t.Fatal(err)
	}
	return city, capID
}
