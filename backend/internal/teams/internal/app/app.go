// Package app — сценарии teams игрока (спека teams §3.1–§3.9, §3.13; план teams 1, Task 5–7): создание, карточка,
// правка, переименование, роспуск, согласие капитана, вице, состав, списки. Корень teams собирает App в New и даёт её
// типы псевдонимами, поэтому app корень не импортирует (иначе цикл): ошибки сценариев — сигнальные (ErrNotFound…),
// *domain.FieldError и TooSoonError (срок available_at); в коды контракта их переводит корень; события и их
// конструкторы — здесь (events.go), корень их переэкспортирует.
package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/keys"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Сигнальные ошибки сценариев; корень переводит их в *httpx.Error по кодам спеки §6.4 (codes.go).
var (
	ErrNotFound           = errors.New("teams: команды нет или она не видна")
	ErrForbiddenRole      = errors.New("teams: роль в команде не та или нет живого допуска в городе")
	ErrRestricted         = errors.New("teams: возможность captain закрыта санкцией")
	ErrVersionConflict    = errors.New("teams: версия команды не совпала")
	ErrCaptainElsewhere   = errors.New("teams: уже капитан неархивной команды города")
	ErrNameTaken          = errors.New("teams: название занято в городе")
	ErrRenameTooSoon      = errors.New("teams: переименование раньше 90 дней")
	ErrRosterLimitInvalid = errors.New("teams: лимит вне формата или ниже числа активных")
	ErrThresholdsTooSoon  = errors.New("teams: пороги менялись меньше суток назад")
	ErrTeamNotActive      = errors.New("teams: команда не активна")
	ErrFeatureDisabled    = errors.New("teams: флаг teams выключен в городе")
	ErrConsentOutdated    = errors.New("teams: версия текста согласия капитана устарела")
)

// TooSoonError — отказ по сроку (rename_too_soon, thresholds_too_soon): Err — сигнальная ошибка, At — когда можно
// снова (available_at ответа).
type TooSoonError struct {
	Err error
	At  time.Time
}

func (e *TooSoonError) Error() string {
	return e.Err.Error() + " (до " + e.At.UTC().Format(time.RFC3339) + ")"
}
func (e *TooSoonError) Unwrap() error { return e.Err }

// errCityHidden — город не виден (страны нет или она выключена): создание — ErrForbiddenRole, чтения и правка —
// ErrNotFound.
var errCityHidden = errors.New("teams: город команды не виден")

// FlagTeams — ключ флага модуля (R7); RestrictionCaptain — санкция (спека §3.1).
const (
	FlagTeams          = "teams"
	RestrictionCaptain = "captain"
)

// ConsentText — текст согласия на показ ника капитана (R6): версия и ссылка; пустая версия — текста нет.
type ConsentText struct{ Version, URL string }

// Deps — зависимости сценариев (корень teams.Deps): InviteKeys — кольцо кодов ссылок (R18), Log — журнал ошибок ключа
// ссылки (nil — без журнала).
type Deps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	Geo        geo.Service
	Consent    ConsentText
	WebOrigin  string
	InviteKeys *keys.Ring
	Log        *slog.Logger
	// Identity — операции identity в транзакции teams (заявка «принимает команду», R10; смена города, R19) для
	// сценариев игрока; наличие проверяет teams.New. У NewAdmin — nil: сценарии сотрудника его не зовут.
	Identity *intx.Tx
}

// App — сценарии teams игрока; hooks — точки синхронизации тестов пакета (nil в проде).
type App struct {
	d     Deps
	hooks *hooks
}

// hooks — точки синхронизации тестов пакета app: ставит только тест.
type hooks struct {
	// beforeSubmit — принятие передачи: проверки teams пройдены, заявка identity ещё не подана
	beforeSubmit func()
	// beforeComplete — завершение передачи: кандидатура проверена, captain_id ещё не записан
	beforeComplete func()
	// beforeCityLocks — смена города: набор команд прочитан, их замки ещё не взяты
	beforeCityLocks func()
}

func (a *App) hook(f func(*hooks) func()) {
	if a.hooks != nil {
		if fn := f(a.hooks); fn != nil {
			fn()
		}
	}
}

// New — сборка; без пула, часов, geo или кольца кодов ссылок — паника (ошибка сборки, отказ старта).
func New(d Deps) *App {
	if d.DB == nil || d.Clock == nil || d.Geo == nil || d.InviteKeys == nil {
		panic("teams: New без пула, часов, geo или кольца кодов ссылок")
	}
	if d.Log == nil {
		d.Log = slog.New(slog.DiscardHandler)
	}
	return &App{d: d}
}

// CaptainConsent — текст согласия из конфигурации (без базы).
func (a *App) CaptainConsent() ConsentText { return a.d.Consent }

// TeamCity — город команды (схема TeamCity): название — на языке страны города.
type TeamCity struct {
	ID         uuid.UUID
	Slug, Name string
}

// MemberView — строка состава по роли смотрящего (схема TeamMemberView, R21). Hidden — человек скрыт: UserID и
// Nickname nil. Organizer — только у строки капитана (nil у остальных), приходит и у скрытого (П6). Details — смотрящий
// капитан или вице: Position, ShirtNumber, JoinedAt есть в ответе (nil — не заданы); false — этих полей в ответе нет.
type MemberView struct {
	Hidden      bool
	UserID      *uuid.UUID
	Nickname    *string
	Role        domain.Role
	Organizer   *bool
	Details     bool
	Position    *string
	ShirtNumber *int
	JoinedAt    *time.Time
}

// Summary — команда в списке (схема TeamSummary): поля капитана и вице (OverLimit, ThresholdsAvailableAt) и капитана
// (CaptainVisibilityNeeded, CaptainConsent, RenameAvailableAt) остальным — false и nil.
type Summary struct {
	ID                      uuid.UUID
	Slug, Name, DisplayName string
	City                    TeamCity
	PrimaryFormat           domain.Format
	RosterLimit             int
	MinAge, MaxAge          *int
	Colors                  *[2]domain.Color
	Status                  string
	PauseReason             *string
	ArchivedAt              *time.Time
	ArchiveReason           *string
	ActiveCount             int
	Recruiting, OverLimit   bool
	CaptainVisibilityNeeded bool
	CaptainConsent          *ConsentText
	RenameAvailableAt       *time.Time
	ThresholdsAvailableAt   *time.Time
	CreatedAt               time.Time
	Version                 int64
}

// Team — карточка команды (схема Team): Summary, описание, капитан по правилу видимости (R6, R21, Р45) и роль
// смотрящего (nil — не в составе).
type Team struct {
	Summary
	Description *string
	Captain     MemberView
	MyRole      *domain.Role
}

// VisibilityInput — выбор о показе ника капитана (TeamCaptainVisibility, TeamCaptainVisibilityInput): TextVersion ""
// — версия не прислана.
type VisibilityInput struct {
	Visible     bool
	TextVersion string
}

// CreateInput — тело createTeam: название как ввели, настройки (описание — сырой ввод, nil — нет) и выбор о показе
// ника (nil — поле не прислано).
type CreateInput struct {
	Name       string
	Settings   domain.Settings
	Visibility *VisibilityInput
}

// UpdateInput — тело updateTeam (R4): версия и все настройки (описание — сырой ввод, nil — очистить).
type UpdateInput struct {
	Version  int64
	Settings domain.Settings
}

// UpdateResult — итог правки: карточка и члены вне новых порогов (только при изменении порогов).
type UpdateResult struct {
	Team             Team
	NoLongerEligible []uuid.UUID
}

// cityView — город команды: правила страны (geo.City) и TeamCity с названием на языке страны (Р18: второй вызов
// с DefaultLocale, если язык запроса другой). Не виден — errCityHidden.
func (a *App) cityView(ctx context.Context, cityID uuid.UUID, locale string) (geo.CityDetails, TeamCity, error) {
	c, err := a.d.Geo.City(ctx, cityID, locale)
	if errors.Is(err, geo.ErrCityNotFound) {
		return geo.CityDetails{}, TeamCity{}, errCityHidden
	}
	if err != nil {
		return geo.CityDetails{}, TeamCity{}, fmt.Errorf("teams: город %s: %w", cityID, err)
	}
	name := c.Name
	if c.DefaultLocale != locale {
		own, err := a.d.Geo.City(ctx, cityID, c.DefaultLocale)
		if errors.Is(err, geo.ErrCityNotFound) {
			return geo.CityDetails{}, TeamCity{}, errCityHidden
		}
		if err != nil {
			return geo.CityDetails{}, TeamCity{}, fmt.Errorf("teams: город %s: %w", cityID, err)
		}
		name = own.Name
	}
	return c, TeamCity{ID: cityID, Slug: c.Slug, Name: name}, nil
}

// cityOrNotFound — cityView для чтений и правок: невидимый город — ErrNotFound.
func (a *App) cityOrNotFound(ctx context.Context, cityID uuid.UUID, locale string) (geo.CityDetails, TeamCity, error) {
	c, tc, err := a.cityView(ctx, cityID, locale)
	if errors.Is(err, errCityHidden) {
		return c, tc, ErrNotFound
	}
	return c, tc, err
}

// cityVisible — город команды виден (страна включена): иначе ErrNotFound, как у карточки (единый 404). Для сценариев
// без языка ответа: название города не нужно, только факт видимости.
func (a *App) cityVisible(ctx context.Context, cityID uuid.UUID) error {
	_, err := a.d.Geo.City(ctx, cityID, "")
	if errors.Is(err, geo.ErrCityNotFound) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("teams: город %s: %w", cityID, err)
	}
	return nil
}

// visibleTeam — команда есть и её город виден (до транзакции сценария); иначе ErrNotFound.
func (a *App) visibleTeam(ctx context.Context, teamID uuid.UUID) error {
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("teams: город команды: %w", err)
	}
	return a.cityVisible(ctx, cityID)
}

// consentLocale — язык строки журнала согласия (CHECK ^[a-z]{2}$): язык запроса, иначе язык страны города.
func consentLocale(locale, fallback string) string {
	if len(locale) == 2 && locale[0] >= 'a' && locale[0] <= 'z' && locale[1] >= 'a' && locale[1] <= 'z' {
		return locale
	}
	return fallback
}

func intPtr(v *int16) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

func int16Ptr(v *int) *int16 {
	if v == nil {
		return nil
	}
	n := smallint(*v)
	return &n
}

// smallint — значение для колонки smallint: вызывающий уже проверил домен (лимит ≤ 25, порог ≤ 99, номер ≤ 99);
// вне int16 — 0, его отвергнет CHECK (23514 → 500, а не тихое переполнение).
func smallint(v int) int16 {
	if v < math.MinInt16 || v > math.MaxInt16 {
		return 0
	}
	return int16(v)
}

// colorsOf — text[] из базы (NULL или ровно два по CHECK) в форму домена.
func colorsOf(cs []string) *[2]domain.Color {
	if len(cs) != 2 {
		return nil
	}
	return &[2]domain.Color{domain.Color(cs[0]), domain.Color(cs[1])}
}

// colorsArg — цвета в параметр text[]: nil — NULL.
func colorsArg(c *[2]domain.Color) []string {
	if c == nil {
		return nil
	}
	return []string{string(c[0]), string(c[1])}
}
