package teams_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Порт teams.city_captaincy (спека §10.1, Р50) на транзакции тестовой базы под ролями api (подача заявки) и admin
// (решение по заявке): нет команды — ok; капитан активной — captain_elsewhere_in_city; пауза captain_away — отказ;
// пауза captain_permit_revoked — ok (новый допуск вернёт команду); архивная — ok; команда в другом городе — ok; вице —
// ok (не капитан).
func TestCityCaptaincyCheck(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"api", "admin"} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			p := dbtest.NewPoolsAs(t, role)
			ctx := context.Background()
			city, err := teamstest.SeedCity(ctx, p.Owner, teamstest.City{Code: "CC", Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			other, err := teamstest.SeedCity(ctx, p.Owner, teamstest.City{Code: "CD", Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			user := func(nick string) uuid.UUID {
				uid, err := teamstest.SeedUser(ctx, p.Owner, teamstest.User{Nick: nick, CityID: city})
				if err != nil {
					t.Fatal(err)
				}
				return uid
			}
			team := func(tm teamstest.Team) uuid.UUID {
				if tm.CityID == uuid.Nil {
					tm.CityID = city
				}
				id, err := teamstest.SeedTeam(ctx, p.Owner, tm)
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			none, active, away, revoked, archived, elsewhere, vice := user("cc_none"), user("cc_active"),
				user("cc_away"), user("cc_revoked"), user("cc_arch"), user("cc_else"), user("cc_vice")
			team(teamstest.Team{CaptainID: active})
			team(teamstest.Team{CaptainID: away, Status: "paused", PauseReason: "captain_away"})
			team(teamstest.Team{CaptainID: revoked, Status: "paused", PauseReason: "captain_permit_revoked"})
			team(teamstest.Team{CaptainID: archived, Status: "archived"})
			team(teamstest.Team{CaptainID: elsewhere, CityID: other})
			withVice := team(teamstest.Team{CaptainID: user("cc_cap")})
			if _, err := teamstest.SeedMember(ctx, p.Owner, withVice, vice, "vice"); err != nil {
				t.Fatal(err)
			}
			c := teams.CityCaptaincyCheck()
			if c.Name() != identity.CheckCityCaptaincy {
				t.Fatalf("имя порта %q", c.Name())
			}
			for _, tc := range []struct {
				name string
				user uuid.UUID
				ok   bool
			}{{"нет команды", none, true}, {"капитан активной", active, false}, {"пауза captain_away", away, false},
				{"пауза captain_permit_revoked", revoked, true}, {"архивная", archived, true},
				{"другой город", elsewhere, true}, {"вице", vice, true}} {
				var (
					reason string
					ok     bool
				)
				if err := db.InTx(ctx, p.As, func(ctx context.Context, tx pgx.Tx) error {
					var err error
					reason, ok, err = c.Check(ctx, tx, tc.user, city)
					return err
				}); err != nil {
					t.Fatalf("%s: %v", tc.name, err)
				}
				wantReason := ""
				if !tc.ok {
					wantReason = "captain_elsewhere_in_city"
				}
				if ok != tc.ok || reason != wantReason {
					t.Errorf("%s: %q %v, ждали %q %v", tc.name, reason, ok, wantReason, tc.ok)
				}
			}
		})
	}
}
