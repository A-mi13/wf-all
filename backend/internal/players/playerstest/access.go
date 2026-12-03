// Package playerstest — тестовые порты «по делу» и посев игроков для тестов players и модулей, которые его собирают
// (план players R5): в сборки api и admin-api не входит.
package playerstest

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/players"
)

type relatedTo struct{ viewer, player uuid.UUID }

func (relatedTo) Name() string { return "playerstest.related" }

func (r relatedTo) Related(_ context.Context, _ pgx.Tx, viewerID, playerID uuid.UUID) (bool, error) {
	return viewerID == r.viewer && playerID == r.player, nil
}

// RelatedTo — порт «по делу»: true ровно для пары (viewer, player), к базе не обращается.
func RelatedTo(viewer, player uuid.UUID) players.CardAccess {
	return relatedTo{viewer: viewer, player: player}
}

type failing struct{ err error }

func (failing) Name() string { return "playerstest.failing" }

func (f failing) Related(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (bool, error) {
	return false, f.err
}

// FailingAccess — порт, который всегда отвечает ошибкой err (сбой соседа: карточка — 500, не 404).
func FailingAccess(err error) players.CardAccess { return failing{err: err} }
