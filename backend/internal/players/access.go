package players

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CardAccess — порт доступа «по делу» к карточке (спека players §10.1, спека teams §10.2, П10), по образцу портов
// капитанства identity: Access зовётся в транзакции чтения карточки (q) и отвечает уровнем доступа смотрящего к игроку
// — AccessNone (связи нет), AccessCore (только ядро: правило П10 применяет сам порт) или AccessRelated (полная
// карточка). Из всех портов и public берётся наибольший уровень; иное значение и ошибка — сбой (500, fail-closed), а не
// «доступа нет». Реализации — teams («teams.related»), позже matches; тестовые — playerstest.
type CardAccess interface {
	Name() string // "teams.related", позже "matches.related"
	Access(ctx context.Context, q pgx.Tx, viewerID, playerID uuid.UUID) (string, error)
}
