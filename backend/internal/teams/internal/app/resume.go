package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Resume — resumeTeam (спека §3.11, Р44, Р49, R18): капитан снимает свою паузу «пропал». До транзакции: город команды
// и geo (карточка ответа; не виден — ErrNotFound). Одна db.InTx: замок команды → только капитан (ErrForbiddenRole) →
// не archived (ErrTeamNotActive) → флага away_since нет — без записи (повтор идемпотентен) → ClearAway (флаг и пауза
// captain_away одним оператором — CHECK teams_away) → recomputeLocked против причины до снятия: итоговый статус,
// версия и событие — только пересчётом (другая пауза остаётся). Ответ — карточка капитану в той же транзакции.
func (a *App) Resume(ctx context.Context, actorID, teamID uuid.UUID, locale string) (Team, error) {
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("teams: город команды: %w", err)
	}
	_, city, err := a.cityOrNotFound(ctx, cityID, locale)
	if err != nil {
		return Team{}, err
	}
	var row teamsdb.ReadTeamsRow
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) {
			return ErrForbiddenRole
		}
		if st.Status == domain.StatusArchived {
			return ErrTeamNotActive
		}
		if st.AwaySince != nil {
			now := a.d.Clock.Now()
			if err := q.ClearAway(ctx, teamsdb.ClearAwayParams{Now: now, ID: teamID}); err != nil {
				return fmt.Errorf("teams: снятие «пропал»: %w", err)
			}
			// пересчёт сравнивает с причиной до снятия: ClearAway снял captain_away без события — снятие паузы
			// публикует пересчёт
			cur, err := q.TeamState(ctx, teamID)
			if err != nil {
				return fmt.Errorf("teams: команда: %w", err)
			}
			cur.Status, cur.PauseReason = st.Status, st.PauseReason
			if _, err := recomputeLocked(ctx, tx, q, cur, now); err != nil {
				return err
			}
		}
		row, err = readTeam(ctx, q, teamID, actorID)
		return err
	})
	if err != nil {
		return Team{}, err
	}
	return a.assemble(row, city, actorID), nil
}
