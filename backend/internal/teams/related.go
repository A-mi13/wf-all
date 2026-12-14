package teams

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/players"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// RelatedName — имя порта карточки «по делу» (players.CardAccess).
const RelatedName = "teams.related"

// RelatedAccess — порт players.CardAccess «teams.related» (спека §10.2, Р47, П10, R5): одним запросом в транзакции
// вызывающего — связь есть, если оба активные члены одной неархивной команды или смотрящий — капитан или вице
// неархивной команды, куда у игрока открытая непросроченная заявка (source request и link; приглашение карточку не
// открывает). Уровень применяет сам порт (П10, fail-closed — ревью плана I5): игрок не adult (в том числе возраст
// неизвестен) и смотрящий не доказанно несовершеннолетний (возраст неизвестен или взрослый) — players.AccessCore; иначе
// players.AccessRelated; связи нет — players.AccessNone. Сбой чтения — ошибка (карточка — 500).
func RelatedAccess() players.CardAccess { return related{} }

type related struct{}

func (related) Name() string { return RelatedName }

func (related) Access(ctx context.Context, q pgx.Tx, viewerID, playerID uuid.UUID) (string, error) {
	f, err := teamsdb.New(q).RelatedFacts(ctx, teamsdb.RelatedFactsParams{ViewerID: viewerID, PlayerID: playerID})
	switch {
	case err != nil:
		return players.AccessNone, fmt.Errorf("teams: связь по делу: %w", err)
	case !f.Related:
		return players.AccessNone, nil
	case !f.PlayerAdult && f.ViewerMaybeAdult:
		return players.AccessCore, nil
	}
	return players.AccessRelated, nil
}
