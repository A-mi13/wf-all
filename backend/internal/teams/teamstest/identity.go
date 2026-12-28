package teamstest

import (
	"context"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/queue"
)

// Identity — операции identity в транзакции teams (обязательный Deps.Identity) на пуле pool: порты условий
// капитанства разрешают всё (identitytest тестам teams недоступен — archtest). Прод-порты — сборка cmd/api.
func Identity(t testing.TB, pool *pgxpool.Pool, clk clock.Clock) *intx.Tx {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	ins, err := river.NewClient(riverpgxv5.New(pool), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	checks := make([]identity.CaptainCheck, 0, len(identity.RequiredCaptainChecks))
	for _, name := range identity.RequiredCaptainChecks {
		checks = append(checks, allowCheck(name))
	}
	x, err := intx.New(intx.Deps{Pool: pool, Clock: clk, Geo: geo.New(pool), River: ins, Log: log, CaptainChecks: checks})
	if err != nil {
		t.Fatal(err)
	}
	return x
}

type allowCheck string

func (c allowCheck) Name() string { return string(c) }

func (allowCheck) Check(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (string, bool, error) {
	return "", true, nil
}
