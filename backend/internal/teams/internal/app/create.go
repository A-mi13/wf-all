package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/flags"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Уникальные индексы teams (0032), нарушение которых — ответ клиенту, а не 500.
const (
	keyCityName       = "teams_city_name_key"
	keyCaptainPerCity = "teams_one_per_captain_per_city"
)

// Поля выбора о показе ника (контракт: TeamCreate.captain_visibility, TeamCaptainVisibilityInput.text_version).
const (
	fieldCaptainVisibility = "captain_visibility"
	fieldTextVersion       = "text_version"
)

// Источники строки журнала согласий (CHECK team_captain_consents_source).
const (
	consentSourceCreate   = "create"
	consentSourceSettings = "settings"
)

// Create — новая команда (спека §3.2, Р16). До транзакции: город игрока (identity_read_users; нет — ErrForbiddenRole),
// geo.City (страна выключена — ErrForbiddenRole), название, описание, настройки (ValidateSettings по min_signup_age
// страны) и лимит (RosterLimitOK с нулём активных — ErrRosterLimitInvalid). В одной db.InTx: флаг teams в городе (R7) →
// живой допуск в городе → санкция captain → неархивная команда капитана в городе (ErrCaptainElsewhere) → выбор о
// показе ника (R6, поправка 1) → slug строкой истории → INSERT teams (version 1) → членство капитана → строка журнала
// согласий (взрослый и текущая версия непуста) → teams.created, teams.member_joined {create}. Гонка двух созданий —
// 23505 индексов названия и «один капитан в городе» → ErrNameTaken, ErrCaptainElsewhere.
func (a *App) Create(ctx context.Context, userID uuid.UUID, in CreateInput, locale string) (Team, error) {
	q := teamsdb.New(a.d.DB)
	user, err := q.UserFacts(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && user.CityID == nil {
		return Team{}, ErrForbiddenRole
	}
	if err != nil {
		return Team{}, fmt.Errorf("teams: игрок: %w", err)
	}
	cityID := *user.CityID
	cd, city, err := a.cityView(ctx, cityID, locale)
	if errors.Is(err, errCityHidden) {
		return Team{}, ErrForbiddenRole
	}
	if err != nil {
		return Team{}, err
	}
	name, fe := domain.CleanName(in.Name)
	if fe != nil {
		return Team{}, fe
	}
	s, err := cleanSettings(in.Settings, cd.MinSignupAge)
	if err != nil {
		return Team{}, err
	}
	if !domain.RosterLimitOK(s.Format, s.RosterLimit, 0) {
		return Team{}, ErrRosterLimitInvalid
	}
	teamID, now := id.New(), a.d.Clock.Now()
	var row teamsdb.ReadTeamsRow
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		if err := a.checkCreate(ctx, tx, q, userID, cityID); err != nil {
			return err
		}
		write, err := a.checkVisibility(user.Adult, in.Visibility, fieldCaptainVisibility, fieldCaptainVisibility)
		if err != nil {
			return err
		}
		slug, err := claimSlug(ctx, q, teamID, city.Slug, name, now)
		if err != nil {
			return err
		}
		if err := q.InsertTeam(ctx, teamsdb.InsertTeamParams{ID: teamID, CityID: cityID, Name: name,
			DisplayName: domain.DisplayName(name, city.Name), Slug: slug, CaptainID: userID,
			PrimaryFormat: string(s.Format), RosterLimit: smallint(s.RosterLimit), MinAge: int16Ptr(s.MinAge),
			MaxAge: int16Ptr(s.MaxAge), Description: s.Description, Colors: colorsArg(s.Colors), Now: now}); err != nil {
			return fmt.Errorf("teams: запись команды: %w", err)
		}
		if err := q.InsertActiveMember(ctx, teamsdb.InsertActiveMemberParams{ID: id.New(), TeamID: teamID,
			UserID: userID, Now: now}); err != nil {
			return fmt.Errorf("teams: членство капитана: %w", err)
		}
		if write {
			if err := q.InsertConsent(ctx, teamsdb.InsertConsentParams{ID: id.New(), TeamID: teamID, UserID: userID,
				Visible: in.Visibility.Visible, TextVersion: in.Visibility.TextVersion, Source: consentSourceCreate,
				Locale: consentLocale(locale, cd.DefaultLocale), Now: now}); err != nil {
				return fmt.Errorf("teams: согласие капитана: %w", err)
			}
		}
		ref := TeamRef{ID: teamID, CityID: cityID, Version: 1}
		if _, err := events.Publish(ctx, Created(ref, userID)); err != nil {
			return err
		}
		if _, err := events.Publish(ctx, MemberJoined(ref, userID, PathCreate)); err != nil {
			return err
		}
		row, err = readTeam(ctx, q, teamID, userID)
		return err
	})
	if err != nil {
		return Team{}, uniqueToCode(err)
	}
	return a.assemble(row, city, userID), nil
}

// checkCreate — условия создания под транзакцией (спека §3.1, Р16, R7): флаг, допуск, санкция, место капитана.
func (a *App) checkCreate(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, userID, cityID uuid.UUID) error {
	on, err := flags.NewStore(tx).Enabled(ctx, FlagTeams, cityID)
	if err != nil {
		return fmt.Errorf("teams: флаг: %w", err)
	}
	if !on {
		return ErrFeatureDisabled
	}
	permit, err := q.HasCaptainPermit(ctx, teamsdb.HasCaptainPermitParams{UserID: userID, CityID: cityID})
	if err != nil {
		return fmt.Errorf("teams: допуск: %w", err)
	}
	if !permit {
		return ErrForbiddenRole
	}
	restricted, err := q.HasRestriction(ctx, teamsdb.HasRestrictionParams{UserID: userID, Capability: RestrictionCaptain})
	if err != nil {
		return fmt.Errorf("teams: ограничения: %w", err)
	}
	if restricted {
		return ErrRestricted
	}
	elsewhere, err := q.CaptainHasTeamInCity(ctx, teamsdb.CaptainHasTeamInCityParams{CaptainID: userID, CityID: cityID})
	if err != nil {
		return fmt.Errorf("teams: команды капитана: %w", err)
	}
	if elsewhere {
		return ErrCaptainElsewhere
	}
	return nil
}

// checkVisibility — выбор о показе ника (R6, поправка 1): строка журнала пишется, только если капитан взрослый и
// текущая версия текста непуста (иначе write=false, выбор игнорируется). Тогда выбор обязателен (нет — FieldError
// missingField/required), версия в нём непуста при любом visible (нет — FieldError versionField/required), visible: true
// с версией не текущей — ErrConsentOutdated; visible: false пишется с присланной версией.
func (a *App) checkVisibility(adult bool, in *VisibilityInput, missingField, versionField string) (bool, error) {
	current := a.d.Consent.Version
	switch {
	case !adult || current == "":
		return false, nil
	case in == nil:
		return false, &domain.FieldError{Field: missingField, Rule: domain.RuleRequired}
	case in.TextVersion == "":
		return false, &domain.FieldError{Field: versionField, Rule: domain.RuleRequired}
	case in.Visible && in.TextVersion != current:
		return false, ErrConsentOutdated
	}
	return true, nil
}

// cleanSettings — описание в форме хранения (пусто — nil: CHECK 0032 не пускает пустую строку) и ValidateSettings.
func cleanSettings(s domain.Settings, minSignupAge int) (domain.Settings, error) {
	if s.Description != nil {
		d, fe := domain.CleanDescription(*s.Description)
		if fe != nil {
			return domain.Settings{}, fe
		}
		s.Description = nil
		if d != "" {
			s.Description = &d
		}
	}
	if fe := domain.ValidateSettings(s, minSignupAge); fe != nil {
		return domain.Settings{}, fe
	}
	return s, nil
}

// uniqueToCode — 23505 уникальных индексов команды в коды модуля (Global Constraints: не 500).
func uniqueToCode(err error) error {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	if !ok || pgErr.Code != "23505" {
		return err
	}
	switch pgErr.ConstraintName {
	case keyCityName:
		return ErrNameTaken
	case keyCaptainPerCity:
		return ErrCaptainElsewhere
	}
	return err
}
