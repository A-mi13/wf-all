package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Rename — переименование (спека §3.3, Р18, Р19, Р57). До транзакции: город команды и geo.City (slug города и название
// на языке страны; не виден — ErrNotFound). В одной db.InTx: замок команды → только капитан (иначе ErrForbiddenRole) →
// active → версия → 90 дней с прошлого переименования (ErrRenameTooSoon с available_at) → CleanName → то же название по
// ключу уникальности — без записи → новый slug строкой истории (прежние остаются навсегда; свой прежний — снова он) →
// name, display_name, slug, renamed_at, version + 1 → teams.renamed. Занято в городе — 23505 → ErrNameTaken.
func (a *App) Rename(ctx context.Context, actorID, teamID uuid.UUID, name string, version int64,
	locale string,
) (Team, error) {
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
	now := a.d.Clock.Now()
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
		if st.Status != domain.StatusActive {
			return ErrTeamNotActive
		}
		if st.Version != version {
			return ErrVersionConflict
		}
		if st.RenamedAt != nil {
			if at := st.RenamedAt.Add(domain.RenameEvery); at.After(now) {
				return &TooSoonError{Err: ErrRenameTooSoon, At: at}
			}
		}
		clean, fe := domain.CleanName(name)
		if fe != nil {
			return fe
		}
		same, err := q.SameName(ctx, teamsdb.SameNameParams{Name: clean, ID: teamID})
		if err != nil {
			return fmt.Errorf("teams: сверка названия: %w", err)
		}
		if !same {
			slug, err := claimSlug(ctx, q, teamID, city.Slug, clean, now)
			if err != nil {
				return err
			}
			v, err := q.RenameTeam(ctx, teamsdb.RenameTeamParams{Name: clean,
				DisplayName: domain.DisplayName(clean, city.Name), Slug: slug, Now: now, ID: teamID})
			if err != nil {
				return fmt.Errorf("teams: переименование: %w", err)
			}
			if _, err := events.Publish(ctx, Renamed(TeamRef{ID: teamID, CityID: cityID, Version: v},
				SourceTeam)); err != nil {
				return err
			}
		}
		row, err = readTeam(ctx, q, teamID, actorID)
		return err
	})
	if err != nil {
		return Team{}, uniqueToCode(err)
	}
	return a.assemble(row, city, actorID), nil
}
