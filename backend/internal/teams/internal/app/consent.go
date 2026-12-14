package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// SetCaptainVisibility — капитан даёт или отзывает согласие на показ ника (спека §3.2, П7, Р43, R6, поправка 1). До
// транзакции: город команды и geo.City (карточка ответа, язык строки журнала; не виден — ErrNotFound). В одной db.InTx:
// замок команды → только капитан → не archived → капитан несовершеннолетний (или возраст неизвестен, поправка 5) или
// текущая версия текста пуста — без записи; иначе версия обязательна (нет — 422 body.text_version required),
// visible: true с версией не текущей — ErrConsentOutdated → строка журнала (source settings, язык запроса). Версию
// команды не меняет, события нет (журнал — не карточка).
func (a *App) SetCaptainVisibility(ctx context.Context, actorID, teamID uuid.UUID, in VisibilityInput,
	locale string,
) (Team, error) {
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("teams: город команды: %w", err)
	}
	cd, city, err := a.cityOrNotFound(ctx, cityID, locale)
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
		user, err := q.UserFacts(ctx, actorID)
		if err != nil {
			return fmt.Errorf("teams: капитан: %w", err)
		}
		write, err := a.checkVisibility(user.Adult, &in, fieldTextVersion, fieldTextVersion)
		if err != nil {
			return err
		}
		if write {
			if err := q.InsertConsent(ctx, teamsdb.InsertConsentParams{ID: id.New(), TeamID: teamID, UserID: actorID,
				Visible: in.Visible, TextVersion: in.TextVersion, Source: consentSourceSettings,
				Locale: consentLocale(locale, cd.DefaultLocale), Now: a.d.Clock.Now()}); err != nil {
				return fmt.Errorf("teams: согласие капитана: %w", err)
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
