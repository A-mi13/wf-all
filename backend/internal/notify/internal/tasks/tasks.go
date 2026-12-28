// Package tasks — задачи River модуля notify: чем их ставят сценарии, подписчики и исполнители.
package tasks

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// Inserter ставит задачи River в транзакции данных; его реализует *river.Client[pgx.Tx] (queue.InsertConfig).
// InsertManyTx — пачкой: роспуск команды ставит до 50 задач сразу.
type Inserter interface {
	InsertTx(ctx context.Context, tx pgx.Tx, args river.JobArgs, opts *river.InsertOpts) (*rivertype.JobInsertResult, error)
	InsertManyTx(ctx context.Context, tx pgx.Tx, params []river.InsertManyParams) ([]*rivertype.JobInsertResult, error)
}

var _ Inserter = (*river.Client[pgx.Tx])(nil)
