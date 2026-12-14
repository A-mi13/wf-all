// Package playerstest — тестовые порты «по делу» и посев игроков для тестов players и модулей, которые его собирают
// (план players R5): в сборки api и admin-api не входит.
package playerstest

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/players"
)

// pairLevel — порт с уровнем level ровно для пары (viewer, player), прочим — AccessNone; к базе не обращается.
type pairLevel struct {
	name           string
	viewer, player uuid.UUID
	level          string
}

func (p pairLevel) Name() string { return p.name }

func (p pairLevel) Access(_ context.Context, _ pgx.Tx, viewerID, playerID uuid.UUID) (string, error) {
	if viewerID == p.viewer && playerID == p.player {
		return p.level, nil
	}
	return players.AccessNone, nil
}

// RelatedTo — порт «по делу»: AccessRelated ровно для пары (viewer, player), иначе AccessNone.
func RelatedTo(viewer, player uuid.UUID) players.CardAccess {
	return pairLevel{name: "playerstest.related", viewer: viewer, player: player, level: players.AccessRelated}
}

// CoreTo — порт П10: AccessCore ровно для пары (viewer, player), иначе AccessNone.
func CoreTo(viewer, player uuid.UUID) players.CardAccess {
	return pairLevel{name: "playerstest.core", viewer: viewer, player: player, level: players.AccessCore}
}

type badLevel struct{ level string }

func (badLevel) Name() string { return "playerstest.bad_level" }

func (b badLevel) Access(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (string, error) {
	return b.level, nil
}

// BadLevel — порт, который всегда отвечает level, без ошибки (тест fail-closed: неизвестное значение — 500).
func BadLevel(level string) players.CardAccess { return badLevel{level: level} }

type failing struct{ err error }

func (failing) Name() string { return "playerstest.failing" }

func (f failing) Access(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (string, error) {
	return players.AccessNone, f.err
}

// FailingAccess — порт, который всегда отвечает ошибкой err (сбой соседа: карточка — 500, не 404).
func FailingAccess(err error) players.CardAccess { return failing{err: err} }
