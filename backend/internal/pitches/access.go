package pitches

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PitchAccess — порт видимости «по делу» (спека §10.1), по образцу players.CardAccess: Related зовётся в транзакции
// чтения карточки (q) для поля на проверке (и слитого, не бывшего опубликованным — R6) и отвечает, связан ли смотрящий
// с полем (участник или создатель матча на нём — решает реализация matches). true любого порта — карточка видна;
// ошибка — сбой (500), а не «не видно». До matches портов нет; тестовые — pitchestest.
type PitchAccess interface {
	Name() string // "matches.related"
	Related(ctx context.Context, q pgx.Tx, viewerID, pitchID uuid.UUID) (bool, error)
}
