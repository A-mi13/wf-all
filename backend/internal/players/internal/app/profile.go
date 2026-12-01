package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/internal/store/playersdb"
)

// MyProfile — свой профиль (спека §3.1): строки нет — умолчания, в базу ничего не пишется.
func (a *App) MyProfile(ctx context.Context, userID uuid.UUID) (Profile, error) {
	var out Profile
	err := a.readTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = a.loadProfile(ctx, tx, userID)
		return err
	})
	return out, err
}

// UpdateMyProfile — частичное изменение (спека §3.1) в одной db.InTx: заготовка → FOR UPDATE → domain.Merge (правила
// полей и проверка текста, слитое состояние) → запись с version + 1 → событие profile_updated с именами полей. Без
// изменений — без записи и события (заготовка новой строки остаётся: version 1, те же умолчания). Ошибка правила —
// *domain.FieldError; 23514 из базы — тоже FieldError по ограничению (страховка, не 500).
func (a *App) UpdateMyProfile(ctx context.Context, userID uuid.UUID, p domain.Patch) (Profile, error) {
	var out Profile
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		cur, err := a.lock(ctx, tx, userID)
		if err != nil {
			return err
		}
		next, changed, err := domain.Merge(lockedState(cur), p)
		if err != nil {
			return err
		}
		if len(changed) > 0 {
			version, err := playersdb.New(tx).UpdateProfileFields(ctx, fieldsParams(userID, next, a.d.Clock.Now()))
			if err != nil {
				return checkViolation(err)
			}
			if _, err := events.Publish(ctx, ProfileUpdated(ProfileRef{UserID: userID, Version: version}, changed)); err != nil {
				return err
			}
		}
		out, err = a.loadProfile(ctx, tx, userID)
		return err
	})
	return out, err
}

// lock — заготовка и строка профиля под замком (порядок Global Constraints плана).
func (a *App) lock(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (playersdb.LockProfileRow, error) {
	q := playersdb.New(tx)
	if err := q.SeedProfile(ctx, playersdb.SeedProfileParams{UserID: userID, Now: a.d.Clock.Now()}); err != nil {
		return playersdb.LockProfileRow{}, fmt.Errorf("players: заготовка профиля: %w", err)
	}
	p, err := q.LockProfile(ctx, userID)
	if err != nil {
		return playersdb.LockProfileRow{}, fmt.Errorf("players: замок профиля: %w", err)
	}
	return p, nil
}

func fieldsParams(userID uuid.UUID, s domain.State, now time.Time) playersdb.UpdateProfileFieldsParams {
	ts := make([]string, 0, len(s.Times))
	for _, t := range s.Times {
		ts = append(ts, string(t))
	}
	return playersdb.UpdateProfileFieldsParams{
		PrimaryPosition: (*playersdb.PlayerPosition)(s.Primary), SecondaryPosition: (*playersdb.PlayerPosition)(s.Secondary),
		ClaimedSkill: (*playersdb.SkillLevel)(s.Claimed), DisplayName: s.DisplayName, ShowAge: s.ShowAge,
		PreferredFoot: (*string)(s.Foot), HeightCm: int16Ptr(s.HeightCM), ShirtNumber: int16Ptr(s.ShirtNumber),
		FavouriteClub: s.Club, Motto: s.Motto, PreferredTimes: ts, Now: now, UserID: userID,
	}
}

// int16Ptr — значения уже в пределах домена (рост 120–230, номер 1–99).
func int16Ptr(v *int) *int16 {
	if v == nil {
		return nil
	}
	n := int16(*v) //nolint:gosec // пределы проверил domain.Merge (HeightMax, ShirtMax), CHECK — защита в глубину
	return &n
}

// checkFields — ограничение player_profiles → поле контракта и правило (23514 → 422 validation.failed).
var checkFields = map[string]domain.FieldError{
	"player_profiles_secondary_differs": {Field: domain.NameSecondaryPosition, Rule: domain.RuleConflict},
	"player_profiles_secondary_not_any": {Field: domain.NameSecondaryPosition, Rule: domain.RuleConflict},
	"player_profiles_height":            {Field: domain.NameHeightCM, Rule: domain.RuleRange},
	"player_profiles_shirt":             {Field: domain.NameShirtNumber, Rule: domain.RuleRange},
	"player_profiles_display_name":      {Field: domain.NameDisplayName, Rule: domain.RuleLength},
	"player_profiles_favourite_club":    {Field: domain.NameFavouriteClub, Rule: domain.RuleLength},
	"player_profiles_motto":             {Field: domain.NameMotto, Rule: domain.RuleLength},
	"player_profiles_foot":              {Field: domain.NamePreferredFoot, Rule: domain.RuleEnum},
	"player_profiles_times_distinct":    {Field: domain.NamePreferredTimes, Rule: domain.RuleFormat},
}

// checkViolation — нарушение CHECK профиля (23514), дошедшее до базы мимо домена, — *domain.FieldError по полю
// ограничения; ограничения, которых правка полей не касается (версия, пара согласия), и прочее — обёрнутая ошибка
// (500: это ошибка сервера, а не ввода).
func checkViolation(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23514" {
		if fe, ok := checkFields[pg.ConstraintName]; ok {
			return &fe
		}
	}
	return fmt.Errorf("players: запись профиля: %w", err)
}
