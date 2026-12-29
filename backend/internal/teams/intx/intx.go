// Package intx — операция teams в транзакции вызывающего модуля (спека matches §2, §3.13, Р24; спека бэкенда §4.4).
// Импортировать пакет могут только пары archtest.IntxPairs (matches).
//
// Обязанности вызывающего:
//   - tx — транзакция db.InTx из ctx или её SAVEPOINT; иначе ErrTxMismatch до любых запросов;
//   - порядок замков (спека matches §3.13): команды по возрастанию id → поле → матчи. Замок FOR SHARE живёт до конца
//     транзакции: сценарии teams (FOR UPDATE) ждут её коммита.
package intx

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/teams/internal/app"
)

// TeamHold — команда матча под замком: статус, капитан, живой вице, пороги; кто ведёт — Leader, HasLeader, CanCreate.
type TeamHold = app.TeamHold

// Ошибки: сравнивать errors.Is.
var (
	ErrTeamNotFound = app.ErrNotFound
	// ErrTxMismatch — tx параметра на другом соединении, чем транзакция db.InTx в ctx (или ctx без транзакции).
	ErrTxMismatch = errors.New("teams/intx: tx параметра не совпадает с транзакцией ctx")
)

// HoldTeamInTx — строка команды FOR SHARE отдельным оператором, затем факты под замком. Роль БД — любая (api, worker,
// admin); нет команды — ErrTeamNotFound.
func HoldTeamInTx(ctx context.Context, tx pgx.Tx, teamID uuid.UUID) (TeamHold, error) {
	// соединение, а не объект: SAVEPOINT вызывающего — другой pgx.Tx на том же соединении той же транзакции
	if got, ok := db.TxFrom(ctx); !ok || got.Conn() != tx.Conn() {
		return TeamHold{}, ErrTxMismatch
	}
	return app.HoldTeam(ctx, tx, teamID)
}
