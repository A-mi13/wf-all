package players

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CardAccess — порт доступа «по делу» к карточке (спека §10.1), по образцу портов капитанства identity: Related
// зовётся в транзакции чтения карточки (q) и отвечает, связан ли смотрящий с игроком (заявка в команду капитана, общий
// состав, общий матч — решают реализации teams и matches). true любого порта — полная карточка (access = related);
// ошибка — сбой (500), а не «доступа нет». До teams и matches портов нет (план R5); тестовые — playerstest.
type CardAccess interface {
	Name() string // "teams.related", "matches.related"
	Related(ctx context.Context, q pgx.Tx, viewerID, playerID uuid.UUID) (bool, error)
}
