// Package pitchestest — тестовые порты «по делу» и посев полей для тестов pitches и модулей, которые его собирают:
// в сборки api, worker и admin-api не входит.
package pitchestest

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/pitches"
)

type relatedTo struct{ viewer, pitch uuid.UUID }

func (relatedTo) Name() string { return "pitchestest.related" }

func (r relatedTo) Related(_ context.Context, _ pgx.Tx, viewerID, pitchID uuid.UUID) (bool, error) {
	return viewerID == r.viewer && pitchID == r.pitch, nil
}

// RelatedTo — порт «по делу»: true ровно для пары (viewer, pitch), к базе не обращается.
func RelatedTo(viewer, pitch uuid.UUID) pitches.PitchAccess {
	return relatedTo{viewer: viewer, pitch: pitch}
}

type failing struct{ err error }

func (failing) Name() string { return "pitchestest.failing" }

func (f failing) Related(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (bool, error) {
	return false, f.err
}

// FailingAccess — порт, который всегда отвечает ошибкой err (сбой соседа: карточка — 500, не 404).
func FailingAccess(err error) pitches.PitchAccess { return failing{err: err} }
