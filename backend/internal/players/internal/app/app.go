// Package app — сценарии players (спека players §3.1–§3.6, §4): свой профиль, видимость и журнал согласий, карточки.
// Корень players собирает App в New и даёт её типы псевдонимами, поэтому app корень не импортирует (иначе цикл):
// ошибки сценариев — сигнальные (ErrNotFound…) и *domain.FieldError, в коды контракта их переводит корень; события и их
// конструкторы — здесь (events.go), корень их переэкспортирует.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/flags"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/internal/store/playersdb"
)

// FlagPublicProfiles — глобальный выключатель публичных карточек (спека §11.1, план R4).
const FlagPublicProfiles = "players_public_profiles"

// Сигнальные ошибки сценариев; корень переводит их в *httpx.Error по кодам спеки §6.4.
var (
	ErrNotFound          = errors.New("players: карточки нет")
	ErrConsentOutdated   = errors.New("players: версия согласия не текущая")
	ErrPublicNotAllowed  = errors.New("players: игрок не совершеннолетний")
	ErrPublicDisabled    = errors.New("players: показ всем выключен")
	ErrProfileIncomplete = errors.New("players: профиль не заполнен")
)

// Access — порт «по делу» (спека players §10.1, teams §10.2): уровень AccessNone | AccessCore | AccessRelated; корень
// players.CardAccess с тем же набором методов.
type Access interface {
	Name() string
	Access(ctx context.Context, q pgx.Tx, viewerID, playerID uuid.UUID) (string, error)
}

// ConsentText — текущая версия и ссылка текста согласия (план R7); пустая версия — текст не опубликован.
type ConsentText struct{ Version, URL string }

// Deps — зависимости сценариев (корень players.Deps без своего типа порта).
type Deps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	Geo        geo.Service
	Consent    ConsentText
	WebOrigin  string // API_WEB_PUBLIC_ORIGIN: схема и хост; пусто — share_url всегда null
	CardAccess []Access
}

// App — сценарии players.
type App struct{ d Deps }

// New — сборка; без пула, часов или geo, с nil-портом — паника (ошибка сборки, отказ старта).
func New(d Deps) *App {
	if d.DB == nil || d.Clock == nil || d.Geo == nil || slices.Contains(d.CardAccess, nil) {
		panic("players: New без пула, часов, geo или с пустым портом CardAccess")
	}
	return &App{d: d}
}

// Consent — согласие в своём профиле: принятая версия (nil — не принимал или отозвал) и текущий текст.
type Consent struct {
	AcceptedVersion     *string
	CurrentVersion, URL string
}

// Visibility — показ всем в своём профиле (схема PlayerVisibility).
type Visibility struct {
	Public                bool // согласие дано и не отозвано (public_since)
	Effective             bool // is_public из players_read_profiles
	PublicFields          []domain.PublicField
	PublicSince           *time.Time
	Consent               Consent
	PublicConsentOutdated bool
	PublicAllowed         bool // adult и флаг включён
}

// Profile — свой профиль (схема PlayerProfile; avatar до economy — всегда null, его ставит HTTP-слой).
type Profile struct {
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
	AgeYears              *int // свой возраст — всегда; nil — нет города
	ProfileComplete       bool
	Visibility            Visibility
	ShareURL              *string
	Version               int64
}

// VisibilityInput — тело PUT видимости; Client — mobile | web (журнал согласий, client_kind).
type VisibilityInput struct {
	Public         bool
	ConsentVersion string
	Fields         []domain.PublicField
	Client         string
}

// Значения access карточки (PlayerCardAccess) и ответа порта Access. AccessNone наружу не уходит (это 404).
const (
	AccessNone    = ""
	AccessCore    = "core"
	AccessOwn     = "own"
	AccessRelated = "related"
	AccessPublic  = "public"
)

// Card — карточка для вошедшего (схема PlayerCard без avatar): ядро и поля по уровню доступа.
type Card struct {
	UserID uuid.UUID `json:"user_id"`
	domain.Card
	Access string `json:"access"`
}

// PublicCard — карточка гостя (схема PublicPlayerCard без avatar): ровно domain.Project(…, AccessPublic, …), Nickname —
// текущий ник, без user_id.
type PublicCard struct {
	domain.Card
	ViaOldNickname bool `json:"via_old_nickname"`
}

// stateOf — состояние домена из строки чтения (строки профиля нет — пустое состояние, Times не nil).
func stateOf(r playersdb.ReadPlayerRow) domain.State {
	s := domain.State{
		Primary: (*domain.Position)(r.PrimaryPosition), Secondary: (*domain.Position)(r.SecondaryPosition),
		Claimed: (*domain.Skill)(r.ClaimedSkill), Confirmed: (*domain.Skill)(r.ConfirmedSkill),
		DisplayName: r.DisplayName, Foot: (*domain.Foot)(r.PreferredFoot), HeightCM: intPtr(r.HeightCm),
		ShirtNumber: intPtr(r.ShirtNumber), Club: r.FavouriteClub, Motto: r.Motto, Times: times(r.PreferredTimes),
	}
	if r.ConfirmedSkillMatches != nil {
		s.ConfirmedMatches = int(*r.ConfirmedSkillMatches)
	}
	if r.ShowAge != nil {
		s.ShowAge = *r.ShowAge
	}
	return s
}

// lockedState — состояние домена из строки под замком.
func lockedState(p playersdb.LockProfileRow) domain.State {
	return domain.State{
		Primary: (*domain.Position)(p.PrimaryPosition), Secondary: (*domain.Position)(p.SecondaryPosition),
		Claimed: (*domain.Skill)(p.ClaimedSkill), Confirmed: (*domain.Skill)(p.ConfirmedSkill),
		ConfirmedMatches: int(p.ConfirmedSkillMatches), DisplayName: p.DisplayName, ShowAge: p.ShowAge,
		Foot: (*domain.Foot)(p.PreferredFoot), HeightCM: intPtr(p.HeightCm), ShirtNumber: intPtr(p.ShirtNumber),
		Club: p.FavouriteClub, Motto: p.Motto, Times: times(p.PreferredTimes),
	}
}

func intPtr(v *int16) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

func times(ts []string) []domain.PlayTime {
	out := make([]domain.PlayTime, 0, len(ts))
	for _, t := range ts {
		out = append(out, domain.PlayTime(t))
	}
	return out
}

func publicFields(fs []string) []domain.PublicField {
	out := make([]domain.PublicField, 0, len(fs))
	for _, f := range fs {
		out = append(out, domain.PublicField(f))
	}
	return out
}

func ageOf(r playersdb.ReadPlayerRow) *int {
	if !r.HasAge {
		return nil
	}
	n := int(r.AgeYears)
	return &n
}

// publicEnabled — глобальный флаг показа всем в транзакции сценария; строки флага нет — выключен (как в
// players_read_profiles).
func publicEnabled(ctx context.Context, tx pgx.Tx) (bool, error) {
	on, err := flags.NewStore(tx).EnabledGlobally(ctx, FlagPublicProfiles)
	if errors.Is(err, flags.ErrUnknownFlag) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("players: флаг показа всем: %w", err)
	}
	return on, nil
}

// readTx — чтение в транзакции только для чтения (порты «по делу» получают её).
func (a *App) readTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, a.d.DB, pgx.TxOptions{AccessMode: pgx.ReadOnly}, fn)
}

// loadProfile — свой профиль в транзакции tx (после записи — уже новое состояние).
func (a *App) loadProfile(ctx context.Context, tx pgx.Tx, userID uuid.UUID) (Profile, error) {
	r, err := playersdb.New(tx).ReadPlayer(ctx, userID)
	if err != nil {
		return Profile{}, fmt.Errorf("players: свой профиль: %w", err)
	}
	on, err := publicEnabled(ctx, tx)
	if err != nil {
		return Profile{}, err
	}
	return a.profileOf(r, on), nil
}

// profileOf — свой профиль из строки чтения; строки профиля нет — умолчания (version 1 — как у новой строки).
func (a *App) profileOf(r playersdb.ReadPlayerRow, flagOn bool) Profile {
	s := stateOf(r)
	p := Profile{
		PrimaryPosition: s.Primary, SecondaryPosition: s.Secondary, ClaimedSkill: s.Claimed,
		ConfirmedSkill: s.Confirmed, ConfirmedSkillMatches: s.ConfirmedMatches, EffectiveSkill: domain.EffectiveSkill(s),
		DisplayName: s.DisplayName, ShowAge: s.ShowAge, PreferredFoot: s.Foot, HeightCM: s.HeightCM,
		ShirtNumber: s.ShirtNumber, FavouriteClub: s.Club, Motto: s.Motto, PreferredTimes: s.Times,
		AgeYears: ageOf(r), ProfileComplete: domain.Complete(s), Version: 1,
	}
	if r.Version != nil {
		p.Version = *r.Version
	}
	v := Visibility{
		Public: r.PublicSince != nil, Effective: r.IsPublic, PublicFields: publicFields(r.PublicFields),
		PublicSince: r.PublicSince, PublicAllowed: r.Adult && flagOn,
		Consent: Consent{AcceptedVersion: r.PublicConsentVersion, CurrentVersion: a.d.Consent.Version,
			URL: a.d.Consent.URL},
	}
	// по прежнему согласию при опубликованной новой версии (§3.4); без текста предложить нечего
	v.PublicConsentOutdated = v.Public && a.d.Consent.Version != "" &&
		(r.PublicConsentVersion == nil || *r.PublicConsentVersion != a.d.Consent.Version)
	p.Visibility = v
	if r.IsPublic && a.d.WebOrigin != "" {
		u := a.d.WebOrigin + "/p/" + url.PathEscape(r.Nickname)
		p.ShareURL = &u
	}
	return p
}
