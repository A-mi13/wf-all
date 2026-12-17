package app

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// lockState — замок строки команды отдельным оператором (спека §3.16) и её состояние следующим (новый снимок под
// замком); нет команды — ErrNotFound.
func lockState(ctx context.Context, q *teamsdb.Queries, teamID uuid.UUID) (teamsdb.TeamStateRow, error) {
	if _, err := q.LockTeam(ctx, teamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return teamsdb.TeamStateRow{}, ErrNotFound
		}
		return teamsdb.TeamStateRow{}, fmt.Errorf("teams: замок команды: %w", err)
	}
	st, err := q.TeamState(ctx, teamID)
	if err != nil {
		return teamsdb.TeamStateRow{}, fmt.Errorf("teams: команда: %w", err)
	}
	return st, nil
}

// isCaptain, isVice — роль по teams.captain_id / vice_captain_id (спека §3.1, спека бэкенда §4.5).
func isCaptain(st teamsdb.TeamStateRow, userID uuid.UUID) bool { return st.CaptainID == userID }

func isVice(st teamsdb.TeamStateRow, userID uuid.UUID) bool {
	return st.ViceCaptainID != nil && *st.ViceCaptainID == userID
}

// editable — капитан (и вице) ведут команду: active или пауза captain_away (R13 плана 2, Р44, Р60; ревью плана I9);
// прочие паузы и архив — ErrTeamNotActive.
func editable(st teamsdb.TeamStateRow) bool {
	return st.Status == domain.StatusActive ||
		st.Status == domain.StatusPaused && st.PauseReason != nil && *st.PauseReason == domain.PauseCaptainAway
}

// settingsOf — сохранённые настройки команды в форме домена.
func settingsOf(st teamsdb.TeamStateRow) domain.Settings {
	return domain.Settings{Format: domain.Format(st.PrimaryFormat), RosterLimit: int(st.RosterLimit),
		MinAge: intPtr(st.MinAge), MaxAge: intPtr(st.MaxAge), Description: st.Description, Colors: colorsOf(st.Colors)}
}

// changedFields — имена полей контракта, которые отличаются (порядок контракта TeamUpdate).
func changedFields(old, next domain.Settings) []string {
	var out []string
	if old.Format != next.Format {
		out = append(out, domain.FieldPrimaryFormat)
	}
	if old.RosterLimit != next.RosterLimit {
		out = append(out, domain.FieldRosterLimit)
	}
	if !sameInt(old.MinAge, next.MinAge) {
		out = append(out, domain.FieldMinAge)
	}
	if !sameInt(old.MaxAge, next.MaxAge) {
		out = append(out, domain.FieldMaxAge)
	}
	if !sameStr(old.Description, next.Description) {
		out = append(out, domain.FieldDescription)
	}
	if !slices.Equal(colorsArg(old.Colors), colorsArg(next.Colors)) {
		out = append(out, domain.FieldColors)
	}
	return out
}

func sameInt(a, b *int) bool    { return a == nil && b == nil || a != nil && b != nil && *a == *b }
func sameStr(a, b *string) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }

// Update — правка настроек (спека §3.3, §3.7, R4, Р22, Р46). До транзакции: город команды и geo.City (min_signup_age;
// не виден — ErrNotFound). В одной db.InTx: замок команды → капитан или вице (иначе ErrForbiddenRole: команда видна
// всем) → active или пауза captain_away (editable, иначе ErrTeamNotActive) → версия → описание и ValidateSettings →
// RosterLimitOK по активным не скрытым (R9) → пороги изменились, а с прошлой правки порогов меньше суток — ErrThresholdsTooSoon с available_at → запись
// version + 1 → no_longer_eligible (только при смене порогов; активные не скрытые, П6) → teams.updated {fields}.
// Ничего не изменилось — без записи и события.
func (a *App) Update(ctx context.Context, actorID, teamID uuid.UUID, in UpdateInput, locale string) (UpdateResult, error) {
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return UpdateResult{}, ErrNotFound
	}
	if err != nil {
		return UpdateResult{}, fmt.Errorf("teams: город команды: %w", err)
	}
	cd, city, err := a.cityOrNotFound(ctx, cityID, locale)
	if err != nil {
		return UpdateResult{}, err
	}
	now := a.d.Clock.Now()
	var out UpdateResult
	var row teamsdb.ReadTeamsRow
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) && !isVice(st, actorID) {
			return ErrForbiddenRole
		}
		if !editable(st) {
			return ErrTeamNotActive
		}
		if st.Version != in.Version {
			return ErrVersionConflict
		}
		next, err := cleanSettings(in.Settings, cd.MinSignupAge)
		if err != nil {
			return err
		}
		active, err := q.ActiveVisibleCount(ctx, teamID)
		if err != nil {
			return fmt.Errorf("teams: число активных: %w", err)
		}
		if !domain.RosterLimitOK(next.Format, next.RosterLimit, int(active)) {
			return ErrRosterLimitInvalid
		}
		old := settingsOf(st)
		thresholds := domain.ThresholdsChanged(old, next)
		if thresholds && st.ThresholdsChangedAt != nil {
			if at := st.ThresholdsChangedAt.Add(domain.ThresholdsEvery); at.After(now) {
				return &TooSoonError{Err: ErrThresholdsTooSoon, At: at}
			}
		}
		if fields := changedFields(old, next); len(fields) > 0 {
			version, err := q.UpdateSettings(ctx, teamsdb.UpdateSettingsParams{PrimaryFormat: string(next.Format),
				RosterLimit: smallint(next.RosterLimit), MinAge: int16Ptr(next.MinAge), MaxAge: int16Ptr(next.MaxAge),
				Description: next.Description, Colors: colorsArg(next.Colors), ThresholdsChanged: thresholds, Now: now,
				ID: teamID})
			if err != nil {
				return fmt.Errorf("teams: правка команды: %w", err)
			}
			if thresholds {
				if out.NoLongerEligible, err = noLongerEligible(ctx, q, teamID, st, next); err != nil {
					return err
				}
			}
			if _, err := events.Publish(ctx, Updated(TeamRef{ID: teamID, CityID: cityID, Version: version}, fields,
				SourceTeam)); err != nil {
				return err
			}
		}
		row, err = readTeam(ctx, q, teamID, actorID)
		return err
	})
	if err != nil {
		return UpdateResult{}, err
	}
	out.Team = a.assemble(row, city, actorID)
	return out, nil
}

// noLongerEligible — активные не скрытые члены вне новых порогов (Р21; поправка 6: id скрытого капитану не уходит);
// капитан и вице не входят (П6).
func noLongerEligible(ctx context.Context, q *teamsdb.Queries, teamID uuid.UUID, st teamsdb.TeamStateRow,
	next domain.Settings,
) ([]uuid.UUID, error) {
	rows, err := q.ActiveVisibleAges(ctx, teamID)
	if err != nil {
		return nil, fmt.Errorf("teams: возраст членов: %w", err)
	}
	ms := make([]domain.MemberAge, 0, len(rows))
	for _, r := range rows {
		role := domain.RoleMember
		switch {
		case isCaptain(st, r.UserID):
			role = domain.RoleCaptain
		case isVice(st, r.UserID):
			role = domain.RoleVice
		}
		ms = append(ms, domain.MemberAge{UserID: r.UserID, Role: role, AgeYears: ageOf(r.HasAge, r.AgeYears)})
	}
	return domain.NoLongerEligible(ms, domain.Thresholds{MinAge: next.MinAge, MaxAge: next.MaxAge}), nil
}
