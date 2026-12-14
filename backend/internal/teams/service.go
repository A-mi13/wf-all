package teams

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/teams/internal/app"
	"wf/backend/internal/teams/internal/domain"
)

// Типы ответов и входа — псевдонимы типов сценариев (internal/app): корень собирает app в New, поэтому app корень не
// импортирует. Поля — 1:1 со схемами контракта (Team, TeamSummary, TeamMemberView, TeamCity, TeamCaptainConsent,
// TeamUpdateResult); в схемы контракта их переводит HTTP-слой (Task 9).
type (
	Team         = app.Team
	Summary      = app.Summary
	MemberView   = app.MemberView
	TeamCity     = app.TeamCity
	ConsentText  = app.ConsentText
	UpdateResult = app.UpdateResult
	// CreateInput — тело createTeam: Settings.Description — сырой ввод (nil — нет; сервис чистит, пусто — нет),
	// Visibility nil — поле captain_visibility не прислано.
	CreateInput = app.CreateInput
	// UpdateInput — тело updateTeam (R4): все настройки, Settings.Description — сырой ввод (nil — очистить).
	UpdateInput = app.UpdateInput
	// VisibilityInput — выбор о показе ника: TextVersion "" — версия не прислана.
	VisibilityInput = app.VisibilityInput
	// Members — состав по роли смотрящего (TeamMembers); MemberUpdate — тело updateTeamMember (R4: nil — снять).
	Members      = app.Members
	MemberUpdate = app.MemberUpdate
	// ListFilter — фильтры listCityTeams (Format nil — любой; Limit — page.Limit; Cursor — page v2); SummaryPage,
	// HistoryPage — страницы (NextCursor nil — конец); HistoryItem — членство в истории.
	ListFilter  = app.ListFilter
	SummaryPage = app.SummaryPage
	HistoryPage = app.HistoryPage
	HistoryItem = app.HistoryItem
	// Settings, Format, Color, Role — формы домена в подписях Service (подделки сервиса в тестах сборок).
	Settings = domain.Settings
	Format   = domain.Format
	Color    = domain.Color
	Role     = domain.Role
)

// Service — сценарии игрока над командами (спека §3.1–§3.9, §3.13). Ошибки — *httpx.Error (ErrNotFound и др.; правило
// поля — 422 validation.failed по body.<поле>; срок — available_at) или прочие (500).
type Service interface {
	// Create — новая команда в текущем городе игрока (§3.2): одна db.InTx; капитан — активный член.
	Create(ctx context.Context, userID uuid.UUID, in CreateInput, locale string) (Team, error)
	// Get — карточка (§3.8): видят все вошедшие, распущенную — тоже; нет или город не виден — ErrNotFound.
	Get(ctx context.Context, viewerID, teamID uuid.UUID, locale string) (Team, error)
	// GetBySlug — карточка по любому slug команды (старый slug — та же команда с текущим slug).
	GetBySlug(ctx context.Context, viewerID uuid.UUID, slug, locale string) (Team, error)
	// Update — правка настроек капитаном или вице (§3.3, R4); NoLongerEligible — при смене порогов.
	Update(ctx context.Context, actorID, teamID uuid.UUID, in UpdateInput, locale string) (UpdateResult, error)
	// Rename — переименование капитаном раз в 90 дней (§3.3): новый slug, прежние — в истории навсегда.
	Rename(ctx context.Context, actorID, teamID uuid.UUID, name string, version int64, locale string) (Team, error)
	// Disband — роспуск капитаном (§3.13): archived, состав left, обращения закрыты, ссылка погашена.
	Disband(ctx context.Context, actorID, teamID uuid.UUID, version int64, confirmName, locale string) (Team, error)
	// SetCaptainVisibility — согласие капитана на показ ника или отзыв (R6); строка журнала — только взрослому при
	// непустой текущей версии.
	SetCaptainVisibility(ctx context.Context, actorID, teamID uuid.UUID, in VisibilityInput, locale string) (Team, error)
	// SetVice — назначить, сменить или снять вице (§3.9); nil снимает.
	SetVice(ctx context.Context, actorID, teamID uuid.UUID, viceID *uuid.UUID, version int64, locale string) (Team, error)
	// CaptainConsent — текущая версия и ссылка текста согласия (R6; getTeamCaptainConsent, Team.captain_consent).
	CaptainConsent() ConsentText
	// Members — состав по роли смотрящего (§3.8, R21): период удаления — нигде; нет команды — ErrNotFound.
	Members(ctx context.Context, viewerID, teamID uuid.UUID) (Members, error)
	// UpdateMember — позиция и номер члена капитаном или вице (§3.7, R4); номер занят — ErrShirtNumberTaken.
	UpdateMember(ctx context.Context, actorID, teamID, userID uuid.UUID, in MemberUpdate) (MemberView, error)
	// RemoveMember — удаление члена с кодом TeamRemoveReason (§3.7); вице не удаляет капитана и себя.
	RemoveMember(ctx context.Context, actorID, teamID, userID uuid.UUID, reasonCode string) error
	// Leave — выход из команды (§3.7): капитан — ErrCaptainCannotLeave, не член — ErrNotMember.
	Leave(ctx context.Context, userID, teamID uuid.UUID) error
	// ListCity — команды города active и paused по названию (Р7); невидимый город — пустая страница.
	ListCity(ctx context.Context, viewerID, cityID uuid.UUID, f ListFilter, locale string) (SummaryPage, error)
	// ListMine — мои текущие команды по названию.
	ListMine(ctx context.Context, userID uuid.UUID, locale string) ([]Summary, error)
	// History — все мои членства, новые сверху (курсор page v1, limit — page.Limit).
	History(ctx context.Context, userID uuid.UUID, cursor string, limit int, locale string) (HistoryPage, error)
}

// Deps — зависимости сервиса (cmd/api). Consent — разобранный API_TEAMS_CAPTAIN_CONSENT (ParseConsent), WebOrigin —
// origin веба для ссылок (Task 7).
type Deps struct {
	DB        *pgxpool.Pool
	Clock     clock.Clock
	Geo       geo.Service
	Consent   ConsentText
	WebOrigin string
}

// New — сервис; без пула, часов или geo — паника (ошибка сборки).
func New(d Deps) Service {
	return &service{a: app.New(app.Deps{DB: d.DB, Clock: d.Clock, Geo: d.Geo, Consent: d.Consent,
		WebOrigin: d.WebOrigin})}
}

// Ошибки сервиса — ответы клиенту по кодам спеки §6.4 (codes.go); ErrRestricted — codes.go.
var (
	ErrNotFound           = httpx.NewError(http.StatusNotFound, CodeNotFound)
	ErrForbiddenRole      = httpx.NewError(http.StatusForbidden, CodeForbiddenRole)
	ErrVersionConflict    = httpx.NewError(http.StatusConflict, CodeVersionConflict)
	ErrCaptainElsewhere   = httpx.NewError(http.StatusConflict, CodeCaptainElsewhereInCity)
	ErrNameTaken          = httpx.NewError(http.StatusConflict, CodeNameTaken)
	ErrRenameTooSoon      = httpx.NewError(http.StatusConflict, CodeRenameTooSoon)
	ErrRosterLimitInvalid = httpx.NewError(http.StatusConflict, CodeRosterLimitInvalid)
	ErrThresholdsTooSoon  = httpx.NewError(http.StatusConflict, CodeThresholdsTooSoon)
	ErrTeamNotActive      = httpx.NewError(http.StatusConflict, CodeTeamNotActive)
	ErrFeatureDisabled    = httpx.NewError(http.StatusConflict, CodeFeatureDisabled)
	ErrConsentOutdated    = httpx.NewError(http.StatusUnprocessableEntity, CodeConsentOutdated)
	ErrCaptainCannotLeave = httpx.NewError(http.StatusConflict, CodeCaptainCannotLeave)
	ErrShirtNumberTaken   = httpx.NewError(http.StatusConflict, CodeShirtNumberTaken)
	// ErrNotMember — выйти не из чего (не активный член или команды нет): тот же 404 teams.not_found.
	ErrNotMember = httpx.NewError(http.StatusNotFound, CodeNotFound)
)

// codeErrors — сигнальная ошибка сценария → ответ клиенту.
var codeErrors = []struct {
	from error
	to   *httpx.Error
}{
	{app.ErrNotFound, ErrNotFound},
	{app.ErrForbiddenRole, ErrForbiddenRole},
	{app.ErrRestricted, ErrRestricted},
	{app.ErrVersionConflict, ErrVersionConflict},
	{app.ErrCaptainElsewhere, ErrCaptainElsewhere},
	{app.ErrNameTaken, ErrNameTaken},
	{app.ErrRenameTooSoon, ErrRenameTooSoon},
	{app.ErrRosterLimitInvalid, ErrRosterLimitInvalid},
	{app.ErrThresholdsTooSoon, ErrThresholdsTooSoon},
	{app.ErrTeamNotActive, ErrTeamNotActive},
	{app.ErrFeatureDisabled, ErrFeatureDisabled},
	{app.ErrConsentOutdated, ErrConsentOutdated},
	{app.ErrCaptainCannotLeave, ErrCaptainCannotLeave},
	{app.ErrShirtNumberTaken, ErrShirtNumberTaken},
	{app.ErrNotMember, ErrNotMember},
}

type service struct{ a *app.App }

func (s *service) Create(ctx context.Context, userID uuid.UUID, in CreateInput, locale string) (Team, error) {
	out, err := s.a.Create(ctx, userID, in, locale)
	return out, clientError(err)
}

func (s *service) Get(ctx context.Context, viewerID, teamID uuid.UUID, locale string) (Team, error) {
	out, err := s.a.Get(ctx, viewerID, teamID, locale)
	return out, clientError(err)
}

func (s *service) GetBySlug(ctx context.Context, viewerID uuid.UUID, slug, locale string) (Team, error) {
	out, err := s.a.GetBySlug(ctx, viewerID, slug, locale)
	return out, clientError(err)
}

func (s *service) Update(ctx context.Context, actorID, teamID uuid.UUID, in UpdateInput, locale string) (UpdateResult, error) {
	out, err := s.a.Update(ctx, actorID, teamID, in, locale)
	return out, clientError(err)
}

func (s *service) Rename(ctx context.Context, actorID, teamID uuid.UUID, name string, version int64,
	locale string,
) (Team, error) {
	out, err := s.a.Rename(ctx, actorID, teamID, name, version, locale)
	return out, clientError(err)
}

func (s *service) Disband(ctx context.Context, actorID, teamID uuid.UUID, version int64, confirmName,
	locale string,
) (Team, error) {
	out, err := s.a.Disband(ctx, actorID, teamID, version, confirmName, locale)
	return out, clientError(err)
}

func (s *service) SetCaptainVisibility(ctx context.Context, actorID, teamID uuid.UUID, in VisibilityInput,
	locale string,
) (Team, error) {
	out, err := s.a.SetCaptainVisibility(ctx, actorID, teamID, in, locale)
	return out, clientError(err)
}

func (s *service) SetVice(ctx context.Context, actorID, teamID uuid.UUID, viceID *uuid.UUID, version int64,
	locale string,
) (Team, error) {
	out, err := s.a.SetVice(ctx, actorID, teamID, viceID, version, locale)
	return out, clientError(err)
}

func (s *service) CaptainConsent() ConsentText { return s.a.CaptainConsent() }

func (s *service) Members(ctx context.Context, viewerID, teamID uuid.UUID) (Members, error) {
	out, err := s.a.Members(ctx, viewerID, teamID)
	return out, clientError(err)
}

func (s *service) UpdateMember(ctx context.Context, actorID, teamID, userID uuid.UUID, in MemberUpdate) (MemberView, error) {
	out, err := s.a.UpdateMember(ctx, actorID, teamID, userID, in)
	return out, clientError(err)
}

func (s *service) RemoveMember(ctx context.Context, actorID, teamID, userID uuid.UUID, reasonCode string) error {
	return clientError(s.a.RemoveMember(ctx, actorID, teamID, userID, reasonCode))
}

func (s *service) Leave(ctx context.Context, userID, teamID uuid.UUID) error {
	return clientError(s.a.Leave(ctx, userID, teamID))
}

func (s *service) ListCity(ctx context.Context, viewerID, cityID uuid.UUID, f ListFilter,
	locale string,
) (SummaryPage, error) {
	out, err := s.a.ListCity(ctx, viewerID, cityID, f, locale)
	return out, clientError(err)
}

func (s *service) ListMine(ctx context.Context, userID uuid.UUID, locale string) ([]Summary, error) {
	out, err := s.a.ListMine(ctx, userID, locale)
	return out, clientError(err)
}

func (s *service) History(ctx context.Context, userID uuid.UUID, cursor string, limit int,
	locale string,
) (HistoryPage, error) {
	out, err := s.a.History(ctx, userID, cursor, limit, locale)
	return out, clientError(err)
}

// clientError — ошибка сценария в ответ клиенту: коды модуля (срок — с available_at), нарушение правила поля — 422
// validation.failed по body.<поле>; прочее — как есть (page.ErrBadCursor — 400; иное — 500, текст только в журнал).
func clientError(err error) error {
	if err == nil {
		return nil
	}
	for _, c := range codeErrors {
		if errors.Is(err, c.from) {
			if ts, ok := errors.AsType[*app.TooSoonError](err); ok {
				return c.to.WithAvailableAt(ts.At)
			}
			return c.to
		}
	}
	if fe, ok := errors.AsType[*domain.FieldError](err); ok {
		return fieldProblem{field: "body." + fe.Field, rule: fe.Rule}
	}
	return err
}

// fieldProblem — 422 validation.failed по полю (у httpx.NewFieldError всегда 400): правило поля сверх схемы контракта.
type fieldProblem struct{ field, rule string }

func (e fieldProblem) Error() string {
	return "httpx: " + httpx.CodeValidationFailed + ": " + e.field + " " + e.rule
}

func (e fieldProblem) Problem() httpx.Problem {
	return httpx.Problem{Status: http.StatusUnprocessableEntity, Code: httpx.CodeValidationFailed,
		Errors: []httpx.FieldError{{Field: e.field, Code: e.rule}}}
}

// CrestEntitlement — порт права на герб для economy (спека §10.4, R14): есть ли у команды предмет itemID. Читает в
// транзакции вызывающего.
type CrestEntitlement interface {
	HasCrest(ctx context.Context, q pgx.Tx, teamID, itemID uuid.UUID) (bool, error)
}

// NoCrest — реализация до economy: права нет никогда (потребителя в плане 1 нет).
func NoCrest() CrestEntitlement { return noCrest{} }

type noCrest struct{}

func (noCrest) HasCrest(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (bool, error) {
	return false, nil
}
