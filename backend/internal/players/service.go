package players

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/players/internal/app"
	"wf/backend/internal/players/internal/domain"
)

// Типы ответов и входа — псевдонимы типов сценариев (internal/app): корень собирает app в New, поэтому app корень не
// импортирует. Поля — 1:1 со схемами контракта (PlayerProfile, PlayerCard, PublicPlayerCard); avatar до economy всегда
// null — его ставит HTTP-слой.
type (
	Profile         = app.Profile
	Visibility      = app.Visibility
	Consent         = app.Consent
	Card            = app.Card
	PublicCard      = app.PublicCard
	ConsentText     = app.ConsentText     // R7: API_PUBLIC_PROFILE_CONSENT = <версия>|<url>; пусто — текста нет
	VisibilityInput = app.VisibilityInput // Client: mobile | web (client_kind журнала согласий)
)

// Значения Card.Access (PlayerCardAccess) и ответа порта CardAccess (AccessNone, AccessCore, AccessRelated).
// AccessNone наружу не уходит: карточки нет (404).
const (
	AccessNone    = app.AccessNone
	AccessCore    = app.AccessCore
	AccessOwn     = app.AccessOwn
	AccessRelated = app.AccessRelated
	AccessPublic  = app.AccessPublic
)

// Service — сценарии игрока (спека §3.1–§3.6). Ошибки — *httpx.Error (ErrNotFound и др., validation.failed 422 по
// полю body.<поле>) или прочие (500).
type Service interface {
	// MyProfile — свой профиль; строки нет — умолчания, в базу ничего не пишется.
	MyProfile(ctx context.Context, userID uuid.UUID) (Profile, error)
	// UpdateMyProfile — частичное изменение в одной db.InTx (заготовка → FOR UPDATE → слияние → запись → событие).
	UpdateMyProfile(ctx context.Context, userID uuid.UUID, p domain.Patch) (Profile, error)
	// SetVisibility — показ всем и журнал согласий в одной db.InTx.
	SetVisibility(ctx context.Context, userID uuid.UUID, v VisibilityInput) (Profile, error)
	// Card — карточка для вошедшего: own; иначе наибольший из уровней портов CardAccess (core, related) и public;
	// никто не дал уровня — ErrNotFound, сбой или неизвестный уровень порта — ошибка (500).
	Card(ctx context.Context, viewerID, playerID uuid.UUID, locale string) (Card, error)
	// PublicCard — карточка гостя по нику (старый ник из карантина — ViaOldNickname); иначе ErrNotFound.
	PublicCard(ctx context.Context, nickname, locale string) (PublicCard, error)
}

// Deps — зависимости сервиса (cmd/api).
type Deps struct {
	DB        *pgxpool.Pool
	Clock     clock.Clock
	Geo       geo.Service // город карточки (слой 0)
	Consent   ConsentText
	WebOrigin string // API_WEB_PUBLIC_ORIGIN: схема и хост без пути; пусто — share_url всегда null
	// CardAccess — порты «по делу» (спека players §10.1, teams §10.2): отвечают уровнем доступа; пустой срез — без них
	CardAccess []CardAccess
}

// New — сервис; без пула, часов или geo, с nil-портом — паника (ошибка сборки).
func New(d Deps) Service {
	access := make([]app.Access, 0, len(d.CardAccess))
	for _, c := range d.CardAccess {
		access = append(access, c)
	}
	return &service{a: app.New(app.Deps{DB: d.DB, Clock: d.Clock, Geo: d.Geo, Consent: d.Consent,
		WebOrigin: d.WebOrigin, CardAccess: access})}
}

type service struct{ a *app.App }

func (s *service) MyProfile(ctx context.Context, userID uuid.UUID) (Profile, error) {
	p, err := s.a.MyProfile(ctx, userID)
	return p, clientError(err)
}

func (s *service) UpdateMyProfile(ctx context.Context, userID uuid.UUID, p domain.Patch) (Profile, error) {
	out, err := s.a.UpdateMyProfile(ctx, userID, p)
	return out, clientError(err)
}

func (s *service) SetVisibility(ctx context.Context, userID uuid.UUID, v VisibilityInput) (Profile, error) {
	out, err := s.a.SetVisibility(ctx, userID, v)
	return out, clientError(err)
}

func (s *service) Card(ctx context.Context, viewerID, playerID uuid.UUID, locale string) (Card, error) {
	c, err := s.a.Card(ctx, viewerID, playerID, locale)
	return c, clientError(err)
}

func (s *service) PublicCard(ctx context.Context, nickname, locale string) (PublicCard, error) {
	c, err := s.a.PublicCard(ctx, nickname, locale)
	return c, clientError(err)
}

// codeErrors — сигнальная ошибка сценария → ответ клиенту (спека §6.4).
var codeErrors = []struct{ from, to error }{
	{app.ErrNotFound, ErrNotFound},
	{app.ErrConsentOutdated, ErrConsentOutdated},
	{app.ErrPublicNotAllowed, ErrPublicNotAllowed},
	{app.ErrPublicDisabled, ErrPublicDisabled},
	{app.ErrProfileIncomplete, ErrProfileIncomplete},
}

// clientError — ошибка сценария в ответ клиенту: коды модуля, нарушение правила поля — 422 validation.failed по
// body.<поле>; прочее — как есть (500, текст только в журнал сервера).
func clientError(err error) error {
	if err == nil {
		return nil
	}
	for _, c := range codeErrors {
		if errors.Is(err, c.from) {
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
