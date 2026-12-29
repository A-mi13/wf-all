// Package intx — операция pitches в транзакции вызывающего модуля (спека pitches §3.9, §10.2; спека бэкенда §4.4): поле
// матча под FOR SHARE. Импортировать пакет могут только пары archtest.IntxPairs (matches).
//
// Обязанности вызывающего:
//   - tx — транзакция db.InTx из ctx или её SAVEPOINT; иначе ErrTxMismatch до любых запросов;
//   - порядок замков (спека matches §3.13): команды → поле → матчи. Решения по полю (FOR UPDATE) ждут коммита
//     вызывающего, поэтому матч, закоммиченный раньше отказа, получит событие.
package intx

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/app"
	"wf/backend/internal/platform/db"
)

// PitchRef — поле матча: город, статус (published или pending), бронь по времени, версия.
type PitchRef = app.UsedPitch

// Ошибки: сравнивать errors.Is.
var (
	// ErrPitchUnavailable — поля нет, оно не видно пользователю или матч на нём не провести (rejected, closed, merged).
	ErrPitchUnavailable = app.ErrPitchUnavailable
	// ErrTxMismatch — tx параметра на другом соединении, чем транзакция db.InTx в ctx (или ctx без транзакции).
	ErrTxMismatch = errors.New("pitches/intx: tx параметра не совпадает с транзакцией ctx")
)

// Deps — порты «по делу» (те же, что у pitches.Deps).
type Deps struct {
	PitchAccess []pitches.PitchAccess
}

// Tx — операции pitches в транзакции вызывающего.
type Tx struct{ access []app.Access }

// New — сборка; пустой порт — паника (ошибка сборки, как у pitches.New).
func New(d Deps) *Tx {
	if slices.Contains(d.PitchAccess, nil) {
		panic("pitches/intx: New с пустым портом PitchAccess")
	}
	access := make([]app.Access, 0, len(d.PitchAccess))
	for _, a := range d.PitchAccess {
		access = append(access, a)
	}
	return &Tx{access: access}
}

// UseInTx — поле под матч пользователя userID: строка FOR SHARE, затем статус и видимость под замком: published —
// всем, pending — автору и «по делу»; иначе ErrPitchUnavailable. Сбой порта — его ошибка, а не ErrPitchUnavailable.
func (t *Tx) UseInTx(ctx context.Context, tx pgx.Tx, pitchID, userID uuid.UUID) (PitchRef, error) {
	// соединение, а не объект: SAVEPOINT вызывающего — другой pgx.Tx на том же соединении той же транзакции
	if got, ok := db.TxFrom(ctx); !ok || got.Conn() != tx.Conn() {
		return PitchRef{}, ErrTxMismatch
	}
	return app.UseInTx(ctx, tx, t.access, pitchID, userID)
}
