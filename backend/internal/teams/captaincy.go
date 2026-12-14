package teams

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// ReasonCaptainElsewhere — причина отказа капитанства (значение CaptainIneligibility контракта identity).
const ReasonCaptainElsewhere = "captain_elsewhere_in_city"

// CityCaptaincyCheck — условие капитанства teams.city_captaincy (спека §10.1, Р50): игрок не капитан неархивной
// команды города заявки, кроме паузы captain_permit_revoked (новый допуск вернёт команду) — ("", true); иначе
// ("captain_elsewhere_in_city", false). Читает teams в транзакции вызывающего без замков (подача заявки — роль api,
// решение — admin): единственность держит индекс teams_one_per_captain_per_city. Сбой чтения — ошибка (500).
func CityCaptaincyCheck() identity.CaptainCheck { return cityCaptaincy{} }

type cityCaptaincy struct{}

func (cityCaptaincy) Name() string { return identity.CheckCityCaptaincy }

func (cityCaptaincy) Check(ctx context.Context, q pgx.Tx, userID, cityID uuid.UUID) (string, bool, error) {
	blocked, err := teamsdb.New(q).CaptainBlocksCity(ctx, teamsdb.CaptainBlocksCityParams{UserID: userID, CityID: cityID})
	switch {
	case err != nil:
		return "", false, fmt.Errorf("teams: капитанство в городе: %w", err)
	case blocked:
		return ReasonCaptainElsewhere, false, nil
	}
	return "", true, nil
}
