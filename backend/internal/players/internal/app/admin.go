package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/audit"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/internal/store/playersdb"
)

// Админские сценарии players (спека §7.1–§7.2, план Task 6) под ролью admin: профиль игрока с причиной, поиск по нику,
// очистка свободного текста. Сотрудник — auth.StaffFrom(ctx): права не вовсе (не allow и не scoped) — 403
// (ErrForbidden); игрока нет, удалён, без города или Decide(право, город игрока) != Allow — единый ErrNotFound с той же
// работой с базой на каждой ветке. Значения полей и ник — не в журнале и не в событиях: в аудите — имена полей, код
// причины; причина доступа (заголовок) и комментарий очистки — audit_log.reason.

// Права и журнал админки.
const (
	PermProfilesRead     = "players.profiles.read"
	PermProfilesModerate = "players.profiles.moderate"

	ActionProfileRead   = "players.profile_read"
	ActionLookup        = "players.lookup"
	ActionFieldsCleared = "players.fields_cleared"
	objectPlayer        = "player_profile"

	reasonOther   = "other"
	adminConsents = 20 // последние записи журнала согласий в профиле сотрудника (AdminConsents LIMIT)
)

// Сигнальные ошибки админских сценариев; корень переводит их в коды контракта.
var (
	ErrForbidden  = errors.New("players: нет права у сотрудника")
	ErrSelfAction = errors.New("players: своя учётка игрока")
)

// clearable — поля, которые очищает сотрудник, в порядке ответа и события (PlayerClearableField).
var clearable = []domain.PublicField{domain.FieldDisplayName, domain.FieldFavouriteClub, domain.FieldMotto}

// AdminDeps — зависимости админских сценариев (cmd/admin-api: пул роли admin).
type AdminDeps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	StaffLinks identity.StaffLinks
}

// Admin — админские сценарии players.
type Admin struct{ d AdminDeps }

// NewAdmin — сборка; без пула, часов или порта связи — паника (ошибка сборки).
func NewAdmin(d AdminDeps) *Admin {
	if d.DB == nil || d.Clock == nil || d.StaffLinks == nil {
		panic("players: NewAdmin без пула, часов или StaffLinks")
	}
	return &Admin{d: d}
}

// Actor — снимок сессии сотрудника для очистки: id учётки и её версия при загрузке сессии (auth.Staff.Version).
type Actor struct {
	StaffID uuid.UUID
	Version int64
}

// ClearInput — тело clearPlayerProfileFields: поля (только display_name | favourite_club | motto), код причины,
// комментарий (обязателен при other).
type ClearInput struct {
	Fields              []domain.PublicField
	ReasonCode, Comment string
}

// LookupResult — игрок, найденный по нику (PlayerLookup).
type LookupResult struct {
	UserID   uuid.UUID
	Nickname string
	CityID   uuid.UUID
	Status   string
}

// AdminConsent — запись журнала согласий (AdminPlayerConsent).
type AdminConsent struct {
	Action         string
	ConsentVersion *string
	PublicFields   []domain.PublicField
	ClientKind     string
	CreatedAt      time.Time
}

// AdminVisibility — показ всем для сотрудника (AdminPlayerVisibility).
type AdminVisibility struct {
	Public, Effective bool
	PublicFields      []domain.PublicField
	PublicSince       *time.Time
	ConsentVersion    *string
}

// AdminProfile — профиль для сотрудника (AdminPlayerProfile): без почты, телефона, даты рождения и возраста.
type AdminProfile struct {
	UserID                uuid.UUID
	Nickname              string
	CityID                uuid.UUID
	Status                string
	Adult                 bool
	PrimaryPosition       *domain.Position
	SecondaryPosition     *domain.Position
	ClaimedSkill          *domain.Skill
	ConfirmedSkill        *domain.Skill
	ConfirmedSkillMatches int
	EffectiveSkill        *domain.Skill
	DisplayName           *string
	ShowAge               bool
	PreferredFoot         *domain.Foot
	HeightCM              *int
	ShirtNumber           *int
	FavouriteClub         *string
	Motto                 *string
	PreferredTimes        []domain.PlayTime
	ProfileComplete       bool
	Visibility            AdminVisibility
	Consents              []AdminConsent
	Version               int64 // player_profiles.version; строки нет — 1
}

// staffFor — сотрудник запроса с правом perm (allow или scoped), иначе ErrForbidden.
func staffFor(ctx context.Context, perm string) (*auth.Staff, error) {
	st, ok := auth.StaffFrom(ctx)
	if !ok || st == nil || st.Stage != auth.StageActive || st.Reauth {
		return nil, ErrForbidden
	}
	if g := st.Grant(perm); g != auth.GrantAllow && g != auth.GrantScoped {
		return nil, ErrForbidden
	}
	return st, nil
}

// visiblePlayer — игрок для сотрудника одним запросом (ReadPlayer по id; uuid.Nil — та же работа и «нет»): нет,
// удалён, без города, Decide(perm, город) != Allow — ok = false.
func visiblePlayer(ctx context.Context, tx pgx.Tx, st *auth.Staff, perm string, userID uuid.UUID) (playersdb.ReadPlayerRow, bool, error) {
	r, err := playersdb.New(tx).ReadPlayer(ctx, userID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return r, false, nil
	case err != nil:
		return r, false, fmt.Errorf("players: игрок для сотрудника: %w", err)
	}
	ok := r.Status != playersdb.UserStatusDeleted && r.CityID != nil && st.Decide(perm, *r.CityID) == auth.Allow
	return r, ok, nil
}

// entry — запись журнала от сотрудника запроса.
func entry(ctx context.Context, st *auth.Staff, action string) audit.Entry {
	m := approvals.MetaFrom(ctx)
	return audit.Entry{ActorStaffID: st.StaffID, ActorRole: st.Role, ActorLabel: st.Label, Action: action,
		ObjectType: objectPlayer, IP: m.IP, UserAgent: m.UserAgent}
}

// AdminProfile — getPlayerProfileAdmin: профиль и запись players.profile_read с причиной в одной транзакции; не виден
// — ErrNotFound без записи (как контакты заявителя identity).
func (a *Admin) AdminProfile(ctx context.Context, userID uuid.UUID, reason string) (AdminProfile, error) {
	st, err := staffFor(ctx, PermProfilesRead)
	if err != nil {
		return AdminProfile{}, err
	}
	var out AdminProfile
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		r, ok, err := visiblePlayer(ctx, tx, st, PermProfilesRead, userID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		if out, err = adminProfileOf(ctx, tx, r); err != nil {
			return err
		}
		e := entry(ctx, st, ActionProfileRead)
		e.ObjectID, e.ScopeCityID, e.Reason = r.ID, *r.CityID, reason
		return audit.WriteRead(ctx, tx, e)
	})
	return out, err
}

// LookupByNickname — findPlayerByNickname: identity.ResolveNickname (форма normalize_text, карантин → текущий
// владелец, удалённый — нет) и ReadPlayer — на каждой ветке (неразрешённый ник — uuid.Nil); запись players.lookup с
// причиной коммитится и без результата (after {"result": "not_found"}, без объекта и города). Ника в записи нет.
func (a *Admin) LookupByNickname(ctx context.Context, nick, reason string) (LookupResult, error) {
	st, err := staffFor(ctx, PermProfilesRead)
	if err != nil {
		return LookupResult{}, err
	}
	var (
		out   LookupResult
		found bool
	)
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		uid, _, ok, err := identity.ResolveNickname(ctx, tx, nick)
		if err != nil {
			return fmt.Errorf("players: поиск по нику: %w", err)
		}
		if !ok {
			uid = uuid.Nil
		}
		r, visible, err := visiblePlayer(ctx, tx, st, PermProfilesRead, uid)
		if err != nil {
			return err
		}
		e := entry(ctx, st, ActionLookup)
		e.Reason = reason
		if !visible {
			e.After = map[string]any{"result": "not_found"}
			return audit.WriteRead(ctx, tx, e)
		}
		found = true
		out = LookupResult{UserID: r.ID, Nickname: r.Nickname, CityID: *r.CityID, Status: string(r.Status)}
		e.ObjectID, e.ScopeCityID = r.ID, *r.CityID
		return audit.WriteRead(ctx, tx, e)
	})
	if err != nil {
		return LookupResult{}, err
	}
	if !found {
		return LookupResult{}, ErrNotFound
	}
	return out, nil
}

// normalizeClear — поля в порядке clearable без повторов; поле вне трёх — ошибка вызывающего (500: контракт отвергает
// его валидатором); other без комментария (пусто или одни пробелы) — 422 body.comment required.
func normalizeClear(in ClearInput) ([]domain.PublicField, error) {
	for _, f := range in.Fields {
		if !slices.Contains(clearable, f) {
			return nil, fmt.Errorf("players: поле %q не очищается сотрудником", f)
		}
	}
	if in.ReasonCode == reasonOther && strings.TrimSpace(in.Comment) == "" {
		return nil, &domain.FieldError{Field: "comment", Rule: domain.RuleRequired}
	}
	out := make([]domain.PublicField, 0, len(clearable))
	for _, f := range clearable {
		if slices.Contains(in.Fields, f) {
			out = append(out, f)
		}
	}
	return out, nil
}

// ClearFields — clearPlayerProfileFields (одна db.InTx под Idempotency-Key): игрок для сотрудника (нет, удалён, без
// города, чужой город — ErrNotFound) → строка профиля FOR UPDATE (строки нет — все поля пусты: заготовку admin не
// создаёт, INSERT у него нет) → связь сотрудника, перечитанная портом под замком его учётки (своя учётка — 409
// self_action) → версия учётки ≠ снимку сессии — 403 → очистка непустых из выбранных, version + 1, событие
// fields_cleared; уже пустые — без записи и события. Запись players.fields_cleared пишется всегда (причина есть):
// after — имена очищенных полей, код причины, версия; комментарий — reason; прежнего текста нет.
func (a *Admin) ClearFields(ctx context.Context, act Actor, userID uuid.UUID, in ClearInput) (AdminProfile, error) {
	st, err := staffFor(ctx, PermProfilesModerate)
	if err != nil {
		return AdminProfile{}, err
	}
	fields, err := normalizeClear(in)
	if err != nil {
		return AdminProfile{}, err
	}
	var out AdminProfile
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		r, ok, err := visiblePlayer(ctx, tx, st, PermProfilesModerate, userID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		q := playersdb.New(tx)
		cur, err := q.LockProfile(ctx, userID)
		hasRow := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("players: замок профиля: %w", err)
		}
		linked, version, err := a.d.StaffLinks.LinkedUser(ctx, tx, act.StaffID)
		if err != nil {
			return fmt.Errorf("players: связь сотрудника: %w", err)
		}
		if linked == userID {
			return ErrSelfAction
		}
		// роль, города, выключение и сброс поднимают версию учётки: изменилась после загрузки сессии — права снимка
		// устарели (как identity R38); учётка под FOR SHARE до коммита
		if version != act.Version {
			return ErrForbidden
		}
		var cleared []string
		if hasRow {
			cleared = nonEmpty(cur, fields)
		}
		after := map[string]any{"fields": cleared, "reason_code": in.ReasonCode}
		if cleared == nil {
			after["fields"] = []string{}
		}
		if len(cleared) > 0 {
			v, err := q.ClearProfileFields(ctx, playersdb.ClearProfileFieldsParams{
				ClearDisplayName:   slices.Contains(cleared, string(domain.FieldDisplayName)),
				ClearFavouriteClub: slices.Contains(cleared, string(domain.FieldFavouriteClub)),
				ClearMotto:         slices.Contains(cleared, string(domain.FieldMotto)),
				Now:                a.d.Clock.Now(), UserID: userID})
			if err != nil {
				return fmt.Errorf("players: очистка профиля: %w", err)
			}
			after["version"] = v
			if _, err := events.Publish(ctx, FieldsCleared(ProfileRef{UserID: userID, Version: v}, cleared, in.ReasonCode)); err != nil {
				return err
			}
		}
		e := entry(ctx, st, ActionFieldsCleared)
		e.ObjectID, e.ScopeCityID, e.Reason, e.After = userID, *r.CityID, strings.TrimSpace(in.Comment), after
		if err := audit.Write(ctx, e); err != nil {
			return err
		}
		r, err = q.ReadPlayer(ctx, userID)
		if err != nil {
			return fmt.Errorf("players: профиль после очистки: %w", err)
		}
		out, err = adminProfileOf(ctx, tx, r)
		return err
	})
	return out, err
}

// nonEmpty — имена выбранных полей, у которых в строке есть текст.
func nonEmpty(p playersdb.LockProfileRow, fields []domain.PublicField) []string {
	var out []string
	for _, f := range fields {
		var v *string
		switch f {
		case domain.FieldDisplayName:
			v = p.DisplayName
		case domain.FieldFavouriteClub:
			v = p.FavouriteClub
		case domain.FieldMotto:
			v = p.Motto
		}
		if v != nil {
			out = append(out, string(f))
		}
	}
	return out
}

// adminProfileOf — профиль сотрудника из строки чтения и журнала согласий (последние adminConsents, новые сверху).
func adminProfileOf(ctx context.Context, tx pgx.Tx, r playersdb.ReadPlayerRow) (AdminProfile, error) {
	rows, err := playersdb.New(tx).AdminConsents(ctx, r.ID)
	if err != nil {
		return AdminProfile{}, fmt.Errorf("players: журнал согласий: %w", err)
	}
	s := stateOf(r)
	p := AdminProfile{
		UserID: r.ID, Nickname: r.Nickname, CityID: *r.CityID, Status: string(r.Status), Adult: r.Adult,
		PrimaryPosition: s.Primary, SecondaryPosition: s.Secondary, ClaimedSkill: s.Claimed, ConfirmedSkill: s.Confirmed,
		ConfirmedSkillMatches: s.ConfirmedMatches, EffectiveSkill: domain.EffectiveSkill(s), DisplayName: s.DisplayName,
		ShowAge: s.ShowAge, PreferredFoot: s.Foot, HeightCM: s.HeightCM, ShirtNumber: s.ShirtNumber,
		FavouriteClub: s.Club, Motto: s.Motto, PreferredTimes: s.Times, ProfileComplete: domain.Complete(s),
		Visibility: AdminVisibility{Public: r.PublicSince != nil, Effective: r.IsPublic,
			PublicFields: publicFields(r.PublicFields), PublicSince: r.PublicSince, ConsentVersion: r.PublicConsentVersion},
		Consents: make([]AdminConsent, 0, min(len(rows), adminConsents)),
		Version:  1,
	}
	if r.Version != nil {
		p.Version = *r.Version
	}
	for _, c := range rows {
		p.Consents = append(p.Consents, AdminConsent{Action: c.Action, ConsentVersion: c.ConsentVersion,
			PublicFields: publicFields(c.PublicFields), ClientKind: string(c.ClientKind), CreatedAt: c.CreatedAt})
	}
	return p, nil
}
