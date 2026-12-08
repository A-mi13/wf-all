package pitches

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/media/intx"
	"wf/backend/internal/pitches/internal/app"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
)

// Типы ответов и входа — псевдонимы типов сценариев (internal/app): корень собирает app в New, поэтому app корень не
// импортирует. Поля — 1:1 со схемами контракта (Pitch, PitchSummary, NearbyPitch, PitchPhoto, PitchDistrict,
// PitchRejection); в схемы контракта их переводит HTTP-слой.
type (
	Pitch        = app.Pitch
	PitchSummary = app.PitchSummary
	NearbyPitch  = app.NearbyPitch
	PitchPhoto   = app.PitchPhoto
	District     = app.District
	Rejection    = app.Rejection
	SummaryPage  = app.SummaryPage // NextCursor nil — конец
	CreateInput  = app.CreateInput
	// ListFilter — фильтры listCityPitches (R2, R7): пустой срез и nil Free — без фильтра; Q — сырой ввод; Limit 1–500
	// (≤ 0 — 100, больше — 500), Cursor — page v2.
	ListFilter = app.ListFilter
	// Proposal — своё предложение правки (схема PitchEditProposal): PitchName — текущее название поля, Changes — только
	// изменённые поля (Patch.JSON — тело changes ответа); ProposalPage — страница, NextCursor nil — конец.
	Proposal       = app.Proposal
	ProposalPage   = app.ProposalPage
	ProposalStatus = app.ProposalStatus
	// ReportInput — тело reportPitchPhoto: код причины и необязательный комментарий ("" — нет).
	ReportInput = app.ReportInput
	// Point — точка WGS-84 (градусы); Patch — частичное изменение поля в трёх состояниях (R3: domain.ParsePatch).
	// Псевдонимы — чтобы подписи Service называли типы снаружи модуля (подделки сервиса в тестах сборок).
	Point = domain.Point
	Patch = domain.Patch
)

// Статусы предложения (enum pitch_edit_status).
const (
	ProposalPending   = app.ProposalPending
	ProposalAccepted  = app.ProposalAccepted
	ProposalRejected  = app.ProposalRejected
	ProposalWithdrawn = app.ProposalWithdrawn
	ProposalClosed    = app.ProposalClosed
)

// Service — сценарии игрока над полями (спека §3.1–§3.3, §3.6). Ошибки — *httpx.Error (ErrNotFound и др.; правило
// поля — 422 validation.failed по body.<поле>; негодный курсор — page.ErrBadCursor; пустой q — 400 по query.q) или
// прочие (500).
type Service interface {
	// Create — новое поле на проверке (§3.2): одна db.InTx (замок предела автора → счёт → запись → событие).
	Create(ctx context.Context, p *auth.Principal, in CreateInput, locale string) (Pitch, error)
	// UpdatePending — правка своего поля на проверке (§3.2 п. 4): не автор — ErrNotFound; без изменений — без записи.
	UpdatePending(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, patch Patch, locale string) (Pitch, error)
	// Get — карточка (видимость §3.6, R6): не видно — ErrNotFound, ошибка порта «по делу» — 500.
	Get(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, locale string) (Pitch, error)
	// ListCity — опубликованные поля города (§3.6): город не виден — ErrCityNotFound.
	ListCity(ctx context.Context, p *auth.Principal, cityID uuid.UUID, f ListFilter, locale string) (SummaryPage, error)
	// Nearby — опубликованные и свои на проверке в 150 м от пина (§3.2 п. 1): город не виден — ErrCityNotFound.
	Nearby(ctx context.Context, p *auth.Principal, cityID uuid.UUID, at Point, locale string) ([]NearbyPitch, error)
	// ListMine — свои поля всех статусов, новые сверху (§3.6): курсор page v1, limit — page.Limit.
	ListMine(ctx context.Context, userID uuid.UUID, cursor string, limit int, locale string) (SummaryPage, error)
	// ProposeEdit — предложение правки опубликованного поля (§3.4 п. 2): одна db.InTx (FOR SHARE поля → правила →
	// INSERT → pitches.edit_proposed). Не видно — ErrNotFound, не published — ErrNotPublished, всё совпало —
	// ErrNothingToChange, своё открытое есть (и двойной клик — 23505) — ErrEditPendingExists; правило поля — 422 по
	// body.changes.<поле>.
	ProposeEdit(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, changes Patch) (Proposal, error)
	// WithdrawProposal — отзыв своего (§3.4 п. 4): чужое или нет — ErrProposalNotFound, не pending — ErrProposalClosed.
	WithdrawProposal(ctx context.Context, userID, proposalID uuid.UUID) (Proposal, error)
	// ListMyProposals — свои предложения, новые сверху (§3.6): курсор page v1, limit — page.Limit.
	ListMyProposals(ctx context.Context, userID uuid.UUID, cursor string, limit int) (ProposalPage, error)
	// StartPhotoUpload — «начать загрузку» фото (§3.5): проверки чтением без db.InTx (единственная — внутри
	// media.NewUpload). Не видно — ErrNotFound; rejected, closed, merged — ErrNotPublished (R18); pending не автора,
	// published без допуска — ErrNotCaptain; санкция — ErrRestricted; 3 живых — ErrPhotoLimit; коды media — как есть
	// (none — 503 media.unavailable).
	StartPhotoUpload(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, d media.Declared) (media.Ticket, error)
	// AttachPhoto — «завершить» (§3.5, §3.13): ConfirmUpload до транзакции, затем одна db.InTx (FOR UPDATE поля →
	// права заново → уже у поля — тот же ответ → предел → INSERT → AttachInTx). Ошибки — как у StartPhotoUpload и
	// коды media (object_unavailable, upload_incomplete, upload_expired).
	AttachPhoto(ctx context.Context, p *auth.Principal, pitchID, uploadID uuid.UUID, locale string) (Pitch, error)
	// DeletePhoto — удаление своего фото (§3.5, R16): одна db.InTx (FOR UPDATE поля → DELETE своей строки →
	// DetachInTx); не видно, чужое или нет — ErrPhotoNotFound.
	DeletePhoto(ctx context.Context, p *auth.Principal, pitchID, photoID uuid.UUID, locale string) (Pitch, error)
	// ReportPhoto — жалоба на фото (§3.5.2): nil и при повторе (ответ 202 тот же). Не видно — ErrNotFound, фото нет
	// у поля или оно не живое — ErrPhotoNotFound, комментарий — 422 по body.comment; санкции не мешают.
	ReportPhoto(ctx context.Context, userID, pitchID, photoID uuid.UUID, in ReportInput) error
}

// Deps — зависимости сервиса (cmd/api).
type Deps struct {
	DB    *pgxpool.Pool
	Clock clock.Clock
	Geo   geo.Service   // город: видимость, центр, районы без архивных, валюта страны (R4)
	Media media.Service // фото и обложки (Images), can_add_photo (Available), билеты и «завершить»
	// MediaTx — операции media в транзакции поля (прикрепить и открепить фото; пара intx pitches → media)
	MediaTx *intx.Tx
	// PitchAccess — порты «по делу» (спека §10.1); до matches — пустой срез
	PitchAccess []PitchAccess
}

// New — сервис; без пула, часов, geo, media или MediaTx, с nil-портом — паника (ошибка сборки).
func New(d Deps) Service {
	access := make([]app.Access, 0, len(d.PitchAccess))
	for _, a := range d.PitchAccess {
		access = append(access, a)
	}
	return &service{a: app.New(app.Deps{DB: d.DB, Clock: d.Clock, Geo: d.Geo, Media: d.Media,
		MediaTx: d.MediaTx, PitchAccess: access})}
}

type service struct{ a *app.App }

func (s *service) Create(ctx context.Context, p *auth.Principal, in CreateInput, locale string) (Pitch, error) {
	out, err := s.a.Create(ctx, p, in, locale)
	return out, clientError(err)
}

func (s *service) UpdatePending(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, patch domain.Patch,
	locale string,
) (Pitch, error) {
	out, err := s.a.UpdatePending(ctx, p, pitchID, patch, locale)
	return out, clientError(err)
}

func (s *service) Get(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, locale string) (Pitch, error) {
	out, err := s.a.Get(ctx, p, pitchID, locale)
	return out, clientError(err)
}

func (s *service) ListCity(ctx context.Context, p *auth.Principal, cityID uuid.UUID, f ListFilter,
	locale string,
) (SummaryPage, error) {
	out, err := s.a.ListCity(ctx, p, cityID, f, locale)
	return out, clientError(err)
}

func (s *service) Nearby(ctx context.Context, p *auth.Principal, cityID uuid.UUID, at domain.Point,
	locale string,
) ([]NearbyPitch, error) {
	out, err := s.a.Nearby(ctx, p, cityID, at, locale)
	return out, clientError(err)
}

func (s *service) ListMine(ctx context.Context, userID uuid.UUID, cursor string, limit int,
	locale string,
) (SummaryPage, error) {
	out, err := s.a.ListMine(ctx, userID, cursor, limit, locale)
	return out, clientError(err)
}

// errBadQuery — q из одних знаков после normalize_text (R7): тот же ответ, что у geo.
var errBadQuery = httpx.NewFieldError("query.q", "minLength")

// codeErrors — сигнальная ошибка сценария → ответ клиенту (спека §6.4).
var codeErrors = []struct{ from, to error }{
	{app.ErrNotFound, ErrNotFound},
	{app.ErrCityNotFound, ErrCityNotFound},
	{app.ErrCityNotFoundInput, ErrCityNotFoundBody},
	{app.ErrNotCaptain, ErrNotCaptain},
	{app.ErrRestricted, ErrRestricted},
	{app.ErrTooFar, ErrTooFarFromCity},
	{app.ErrDistrictNotFound, ErrDistrictNotFound},
	{app.ErrTooManyPending, ErrTooManyPending},
	{app.ErrNotPending, ErrNotPending},
	{app.ErrBadQuery, errBadQuery},
	{app.ErrNotPublished, ErrNotPublished},
	{app.ErrEditPendingExists, ErrEditPendingExists},
	{app.ErrNothingToChange, ErrNothingToChange},
	{app.ErrProposalNotFound, ErrProposalNotFound},
	{app.ErrProposalClosed, ErrProposalClosed},
	{app.ErrPhotoLimit, ErrPhotoLimit},
	{app.ErrPhotoNotFound, ErrPhotoNotFound},
	// решения модератора (admin, R10)
	{app.ErrVersionConflict, ErrVersionConflict},
	{app.ErrInvalidTransition, ErrInvalidTransition},
	{app.ErrSelfAction, ErrSelfAction},
	// слияние вдвоём (Task 10)
	{app.ErrConfirmMismatch, ErrConfirmMismatch},
	{app.ErrMergeInvalid, ErrMergeInvalid},
}

func (s *service) ProposeEdit(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, changes domain.Patch) (Proposal, error) {
	out, err := s.a.ProposeEdit(ctx, p, pitchID, changes)
	return out, clientErrorAt(err, "body.changes.")
}

func (s *service) WithdrawProposal(ctx context.Context, userID, proposalID uuid.UUID) (Proposal, error) {
	out, err := s.a.WithdrawProposal(ctx, userID, proposalID)
	return out, clientError(err)
}

func (s *service) ListMyProposals(ctx context.Context, userID uuid.UUID, cursor string, limit int) (ProposalPage, error) {
	out, err := s.a.ListMyProposals(ctx, userID, cursor, limit)
	return out, clientError(err)
}

func (s *service) StartPhotoUpload(ctx context.Context, p *auth.Principal, pitchID uuid.UUID,
	d media.Declared,
) (media.Ticket, error) {
	out, err := s.a.StartPhotoUpload(ctx, p, pitchID, d)
	return out, clientError(err)
}

func (s *service) AttachPhoto(ctx context.Context, p *auth.Principal, pitchID, uploadID uuid.UUID,
	locale string,
) (Pitch, error) {
	out, err := s.a.AttachPhoto(ctx, p, pitchID, uploadID, locale)
	return out, clientError(err)
}

func (s *service) DeletePhoto(ctx context.Context, p *auth.Principal, pitchID, photoID uuid.UUID,
	locale string,
) (Pitch, error) {
	out, err := s.a.DeletePhoto(ctx, p, pitchID, photoID, locale)
	return out, clientError(err)
}

func (s *service) ReportPhoto(ctx context.Context, userID, pitchID, photoID uuid.UUID, in ReportInput) error {
	return clientError(s.a.ReportPhoto(ctx, userID, pitchID, photoID, in))
}

// clientError — ошибка сценария в ответ клиенту: коды модуля, нарушение правила поля — 422 validation.failed по
// body.<поле>; прочее — как есть (page.ErrBadCursor — 400; иное — 500, текст только в журнал сервера).
func clientError(err error) error { return clientErrorAt(err, "body.") }

// clientErrorAt — clientError с префиксом поля тела: у предложения правила полей — по body.changes.<поле> (контракт
// proposePitchEdit).
func clientErrorAt(err error, prefix string) error {
	if err == nil {
		return nil
	}
	for _, c := range codeErrors {
		if errors.Is(err, c.from) {
			return c.to
		}
	}
	if fe, ok := errors.AsType[*domain.FieldError](err); ok {
		return fieldProblem{field: prefix + fe.Field, rule: fe.Rule}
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
