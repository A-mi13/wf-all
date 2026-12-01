package players

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/players/internal/app"
)

// ReasonProfileIncomplete — причина отказа капитанства (значение CaptainIneligibility контракта identity).
const ReasonProfileIncomplete = "profile_incomplete"

// ProfileCompleteCheck — условие капитанства players.profile_complete (спека §10.2, план R6): в транзакции заявки
// читает profile_complete из players_read_profiles; строки нет или основная позиция не задана —
// ("profile_incomplete", false); сбой чтения — ошибка (500), а не «не выполнено». Город условию не нужен.
func ProfileCompleteCheck() identity.CaptainCheck { return profileComplete{} }

type profileComplete struct{}

func (profileComplete) Name() string { return identity.CheckProfileComplete }

func (profileComplete) Check(ctx context.Context, q pgx.Tx, userID, _ uuid.UUID) (string, bool, error) {
	ok, err := app.ProfileComplete(ctx, q, userID)
	switch {
	case err != nil:
		return "", false, err
	case !ok:
		return ReasonProfileIncomplete, false, nil
	}
	return "", true, nil
}
