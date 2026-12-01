package players_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/players"
	"wf/backend/internal/players/playerstest"
)

// Порт капитанства players.profile_complete (спека §10.2) на транзакции тестовой базы под ролью api: нет строки и
// primary = NULL — ("profile_incomplete", false); задана — ("", true); имя — identity.CheckProfileComplete.
func TestProfileCompleteCheck(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	noRow := e.user(t, "cap_norow")
	empty := e.user(t, "cap_empty")
	e.profile(t, empty, playerstest.Profile{})
	done := e.user(t, "cap_done")
	e.profile(t, done, playerstest.Profile{Primary: "ANY"})
	check := players.ProfileCompleteCheck()
	if check.Name() != identity.CheckProfileComplete {
		t.Errorf("имя %q", check.Name())
	}
	for _, c := range []struct {
		uid    uuid.UUID
		reason string
		ok     bool
	}{{noRow, "profile_incomplete", false}, {empty, "profile_incomplete", false}, {done, "", true}} {
		err := pgx.BeginTxFunc(context.Background(), e.as, pgx.TxOptions{}, func(tx pgx.Tx) error {
			reason, ok, err := check.Check(context.Background(), tx, c.uid, e.city)
			if reason != c.reason || ok != c.ok {
				t.Errorf("%v: (%q, %v), ждали (%q, %v)", c.uid, reason, ok, c.reason, c.ok)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := identity.ValidateCaptainChecks([]identity.CaptainCheck{check,
		identity.UnavailableCheck(identity.CheckCityCaptaincy)}); err != nil {
		t.Errorf("набор прод-сборки: %v", err)
	}
}
