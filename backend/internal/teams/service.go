package teams

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/keys"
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
	// Вступление (Task 7): ссылка с кодом, превью гостю, обращения, членство и исход вступления (Created — 201),
	// страницы обращений (NextCursor nil — конец).
	InviteLink     = app.InviteLink
	InvitePreview  = app.InvitePreview
	TeamPreview    = app.TeamPreview
	UserRef        = app.UserRef
	Invitation     = app.Invitation
	JoinRequest    = app.JoinRequest
	Membership     = app.Membership
	JoinOutcome    = app.JoinOutcome
	InvitationPage = app.InvitationPage
	RequestPage    = app.RequestPage
	// Капитанство (план 2, Task 5): передача (схема CaptaincyTransfer), запрос «пропал» (TeamCaptaincyClaim; сценарии —
	// Task 7), открытые передача и запрос команды (TeamCaptaincy, nil — нет).
	Transfer  = app.Transfer
	Claim     = app.Claim
	Captaincy = app.Captaincy
	// ClaimInput — тело claimTeamCaptaincy (Task 7): код причины TeamCaptaincyClaimReason, Visibility nil — выбор о
	// нике не прислан (его спросит принятие передачи).
	ClaimInput = app.ClaimInput
	// Смена города (Task 8; схемы CityChangePreview, CityChangeTeam, CityChangeVice, CityChangeChoice).
	CityChangePreview = app.CityChangePreview
	CityChangeTeam    = app.CityChangeTeam
	CityChangeVice    = app.CityChangeVice
	CityChoice        = app.CityChoice
	// CaptainName — капитан, ник которого виден постороннему (VisibleCaptains).
	CaptainName = app.CaptainName
	// Settings, Format, Color, Role — формы домена в подписях Service (подделки сервиса в тестах сборок).
	Settings = domain.Settings
	Format   = domain.Format
	Color    = domain.Color
	Role     = domain.Role
)

// Ответы по команде при смене города (TeamCaptaincyChoice).
const (
	ChoiceStayRemote     = app.ChoiceStayRemote
	ChoiceTransferToVice = app.ChoiceTransferToVice
	ChoicePause          = app.ChoicePause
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

	// Вступление (§3.4–§3.7, Task 7). Списки: status "" — все, иначе значение TeamRequestStatus (просроченное открытое
	// — expired, R3); cursor — page v1; limit — page.Limit.

	// IssueLink — новая ссылка капитаном или вице (гасит прежний код); код — только в ответе (R18).
	IssueLink(ctx context.Context, actorID, teamID uuid.UUID, mode string) (InviteLink, error)
	// Link — живая ссылка с кодом (П8); нет, истекла, отозвана, ключ ушёл из кольца — ErrInviteInvalid.
	Link(ctx context.Context, actorID, teamID uuid.UUID) (InviteLink, error)
	// RevokeLink — отзыв живой ссылки (нет живой — без ошибки).
	RevokeLink(ctx context.Context, actorID, teamID uuid.UUID) error
	// PreviewInvite — превью гостю по коду; любой недействительный код — один ErrInviteInvalid.
	PreviewInvite(ctx context.Context, code, locale string) (InvitePreview, error)
	// JoinByInvite — вступление по коду: direct — членство, request — заявка (Created), открытое приглашение —
	// принимается (Р55), уже член — членство.
	JoinByInvite(ctx context.Context, userID uuid.UUID, code string, message *string) (JoinOutcome, error)
	// Invite — приглашение по точному нику (возраст и профиль не проверяются, Р46); открытая заявка игрока —
	// принимается (Р55).
	Invite(ctx context.Context, actorID, teamID uuid.UUID, nickname string) (JoinOutcome, error)
	// TeamInvitations — приглашения команды капитану и вице, новые первыми.
	TeamInvitations(ctx context.Context, actorID, teamID uuid.UUID, status, cursor string, limit int) (InvitationPage, error)
	// CancelInvitation — отмена открытого приглашения капитаном или вице.
	CancelInvitation(ctx context.Context, actorID, invitationID uuid.UUID) (Invitation, error)
	// MyInvitations — приглашения игроку, новые первыми.
	MyInvitations(ctx context.Context, userID uuid.UUID, status, cursor string, limit int) (InvitationPage, error)
	// AcceptInvitation — принятие приглашения с проверками вступления; повтор принятого — текущее членство (Р4).
	AcceptInvitation(ctx context.Context, userID, invitationID uuid.UUID) (Membership, error)
	// DeclineInvitation — отказ приглашённого.
	DeclineInvitation(ctx context.Context, userID, invitationID uuid.UUID) (Invitation, error)
	// RequestToJoin — заявка с карточки (Created); открытая заявка — она же; открытое приглашение — принимается (Р55).
	RequestToJoin(ctx context.Context, userID, teamID uuid.UUID, message *string) (JoinOutcome, error)
	// TeamRequests — заявки команды капитану и вице (fits_age — у каждой), новые первыми.
	TeamRequests(ctx context.Context, actorID, teamID uuid.UUID, status, cursor string, limit int) (RequestPage, error)
	// AcceptRequest — принятие заявки с проверками на сегодня; повтор принятой — текущее членство (Б-04).
	AcceptRequest(ctx context.Context, actorID, requestID uuid.UUID) (Membership, error)
	// DeclineRequest — отказ по заявке с кодом TeamDeclineReason.
	DeclineRequest(ctx context.Context, actorID, requestID uuid.UUID, reasonCode string) (JoinRequest, error)
	// MyRequests — заявки игрока, новые первыми.
	MyRequests(ctx context.Context, userID uuid.UUID, status, cursor string, limit int) (RequestPage, error)
	// WithdrawRequest — отзыв своей открытой заявки.
	WithdrawRequest(ctx context.Context, userID, requestID uuid.UUID) (JoinRequest, error)

	// Капитанство (план 2, Task 5; спека §3.10, R8–R12).

	// StartTransfer — капитан предлагает капитанство активному не скрытому члену: pending на 7 дней.
	StartTransfer(ctx context.Context, actorID, teamID, toUserID uuid.UUID) (Transfer, error)
	// CancelTransfer — капитан отменяет открытую передачу (awaiting_permit — пометка заявки снимается).
	CancelTransfer(ctx context.Context, actorID, transferID uuid.UUID) (Transfer, error)
	// AcceptTransfer — принимающий подтверждает: допуск есть — accepted, нет — awaiting_permit и заявка identity в
	// городе команды; vis — выбор о показе ника (как у createTeam); стать капитаном нельзя — *HandoverIneligibleError.
	AcceptTransfer(ctx context.Context, userID, transferID uuid.UUID, vis *VisibilityInput, locale string) (Transfer, error)
	// DeclineTransfer — принимающий отказывается от открытой передачи.
	DeclineTransfer(ctx context.Context, userID, transferID uuid.UUID) (Transfer, error)
	// Captaincy — открытые передача и запрос команды членам состава (посторонний — ErrForbiddenRole).
	Captaincy(ctx context.Context, viewerID, teamID uuid.UUID) (Captaincy, error)

	// «Капитан пропал» и пауза (план 2, Task 7; спека §3.11, §3.12, R16, R18).

	// Claim — запрос вице (нет вице — активного члена): основание есть — pending и teams.captaincy_claimed; нет —
	// *ClaimNotAllowedError (available_at — начало суток, Р59); открытый есть — ErrClaimExists.
	Claim(ctx context.Context, userID, teamID uuid.UUID, in ClaimInput, locale string) (Claim, error)
	// WithdrawClaim — заявитель отзывает свой открытый запрос; чужой — ErrNotFound, закрытый — ErrRequestClosed.
	WithdrawClaim(ctx context.Context, userID, claimID uuid.UUID) (Claim, error)
	// Resume — капитан снимает паузу «пропал» (captain_away); статус — пересчётом, другая пауза остаётся; флага нет —
	// карточка без записи.
	Resume(ctx context.Context, actorID, teamID uuid.UUID, locale string) (Team, error)

	// Смена города (план 2, Task 8; спека §3.14, R19).

	// PreviewCityChange — команды, где игрок капитан в текущем городе (по ним ChangeCity ждёт ответ), и может ли вице
	// стать капитаном; тот же город — пусто; город не виден — CityFieldError query.city_id.
	PreviewCityChange(ctx context.Context, userID, cityID uuid.UUID, locale string) (CityChangePreview, error)
	// ChangeCity — новый город игрока и ответы по его командам, всё или ничего; тот же город — без записи и ответов.
	// Ответов не на все команды — ErrCityChangeNeedsChoices; вице не может стать капитаном — ErrChoiceUnavailable;
	// город не виден — CityFieldError body.city_id, лишний или повторный team_id — body.captaincy_choices.
	ChangeCity(ctx context.Context, userID, cityID uuid.UUID, choices []CityChoice) error

	// Соседям (спека matches §2, §3.8).

	// VisibleCaptains — капитаны команд, ник которых виден постороннему: взрослый, действующее согласие текущей версии,
	// не в периоде удаления (то же правило, что у карточки). Команды без согласия в карте нет. Один запрос; порядок и
	// повторы id не важны, больше 100 разных — ошибка вызывающего. Согласие дано на карточку команды и вошедших: показ в другом месте —
	// только под новой версией текста (спека matches §3.8).
	VisibleCaptains(ctx context.Context, teamIDs []uuid.UUID) (map[uuid.UUID]CaptainName, error)
}

// Deps — зависимости сервиса (cmd/api). Consent — разобранный API_TEAMS_CAPTAIN_CONSENT (ParseConsent), WebOrigin —
// origin веба для ссылок (пусто — url ссылки null), InviteKeys — кольцо API_TEAMS_INVITE_KEYS (R18), Log — журнал
// ошибок ключа ссылки (team_id, key_id; nil — без журнала).
type Deps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	Geo        geo.Service
	Consent    ConsentText
	WebOrigin  string
	InviteKeys *keys.Ring
	Log        *slog.Logger
	// Identity — операции identity в транзакции teams (заявка «принимает команду», R10; смена города, R19): intx.New с
	// портами CaptainChecks процесса; обязателен.
	Identity *intx.Tx
}

// New — сервис; без пула, часов, geo, кольца кодов ссылок или Identity — паника (ошибка сборки).
func New(d Deps) Service {
	if d.Identity == nil {
		panic("teams: New без операций identity (Deps.Identity)")
	}
	return &service{a: app.New(app.Deps{DB: d.DB, Clock: d.Clock, Geo: d.Geo, Consent: d.Consent,
		WebOrigin: d.WebOrigin, InviteKeys: d.InviteKeys, Log: d.Log, Identity: d.Identity})}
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
	// Вступление (Task 7): причины join_ineligible — reasons (WithReasons), сроки cooldown — available_at.
	ErrInviteInvalid   = httpx.NewError(http.StatusNotFound, CodeInviteInvalid)
	ErrPlayerNotFound  = httpx.NewError(http.StatusNotFound, CodePlayerNotFound)
	ErrAlreadyMember   = httpx.NewError(http.StatusConflict, CodeAlreadyMember)
	ErrInviteCooldown  = httpx.NewError(http.StatusConflict, CodeInviteCooldown)
	ErrRequestCooldown = httpx.NewError(http.StatusConflict, CodeRequestCooldown)
	ErrRequestClosed   = httpx.NewError(http.StatusConflict, CodeRequestClosed)
	ErrRosterFull      = httpx.NewError(http.StatusConflict, CodeRosterFull)
	ErrJoinIneligible  = httpx.NewError(http.StatusConflict, CodeJoinIneligible)
	// Капитанство (план 2): причины handover_ineligible — reasons и available_at (HandoverIneligibleError).
	ErrTransferExists     = httpx.NewError(http.StatusConflict, CodeTransferExists)
	ErrTransferClosed     = httpx.NewError(http.StatusConflict, CodeTransferClosed)
	ErrHandoverIneligible = httpx.NewError(http.StatusConflict, CodeHandoverIneligible)
	// «Капитан пропал» (Task 7): нет основания — ClaimNotAllowedError (available_at).
	ErrClaimExists     = httpx.NewError(http.StatusConflict, CodeClaimExists)
	ErrClaimNotAllowed = httpx.NewError(http.StatusConflict, CodeClaimNotAllowed)
	// Смена города (Task 8).
	ErrCityChangeNeedsChoices = httpx.NewError(http.StatusConflict, CodeCityChangeNeedsChoices)
	ErrChoiceUnavailable      = httpx.NewError(http.StatusConflict, CodeChoiceUnavailable)
	// errUserGone — аккаунт удалён, а сессия ещё пропущена: 401, как у операций identity.
	errUserGone = httpx.NewError(http.StatusUnauthorized, httpx.CodeUnauthenticated)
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
	{app.ErrInviteInvalid, ErrInviteInvalid},
	{app.ErrPlayerNotFound, ErrPlayerNotFound},
	{app.ErrAlreadyMember, ErrAlreadyMember},
	{app.ErrInviteCooldown, ErrInviteCooldown},
	{app.ErrRequestCooldown, ErrRequestCooldown},
	{app.ErrRequestClosed, ErrRequestClosed},
	{app.ErrRosterFull, ErrRosterFull},
	{app.ErrTransferExists, ErrTransferExists},
	{app.ErrTransferClosed, ErrTransferClosed},
	{app.ErrClaimExists, ErrClaimExists},
	{app.ErrCityChangeNeedsChoices, ErrCityChangeNeedsChoices},
	{app.ErrChoiceUnavailable, ErrChoiceUnavailable},
	{app.ErrUserGone, errUserGone},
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

func (s *service) VisibleCaptains(ctx context.Context, teamIDs []uuid.UUID) (map[uuid.UUID]CaptainName, error) {
	return s.a.VisibleCaptains(ctx, teamIDs)
}

func (s *service) IssueLink(ctx context.Context, actorID, teamID uuid.UUID, mode string) (InviteLink, error) {
	out, err := s.a.IssueLink(ctx, actorID, teamID, mode)
	return out, clientError(err)
}

func (s *service) Link(ctx context.Context, actorID, teamID uuid.UUID) (InviteLink, error) {
	out, err := s.a.Link(ctx, actorID, teamID)
	return out, clientError(err)
}

func (s *service) RevokeLink(ctx context.Context, actorID, teamID uuid.UUID) error {
	return clientError(s.a.RevokeLink(ctx, actorID, teamID))
}

func (s *service) PreviewInvite(ctx context.Context, code, locale string) (InvitePreview, error) {
	out, err := s.a.PreviewInvite(ctx, code, locale)
	return out, clientError(err)
}

func (s *service) JoinByInvite(ctx context.Context, userID uuid.UUID, code string, message *string) (JoinOutcome, error) {
	out, err := s.a.JoinByInvite(ctx, userID, code, message)
	return out, clientError(err)
}

func (s *service) Invite(ctx context.Context, actorID, teamID uuid.UUID, nickname string) (JoinOutcome, error) {
	out, err := s.a.Invite(ctx, actorID, teamID, nickname)
	return out, clientError(err)
}

func (s *service) TeamInvitations(ctx context.Context, actorID, teamID uuid.UUID, status, cursor string,
	limit int,
) (InvitationPage, error) {
	out, err := s.a.TeamInvitations(ctx, actorID, teamID, status, cursor, limit)
	return out, clientError(err)
}

func (s *service) CancelInvitation(ctx context.Context, actorID, invitationID uuid.UUID) (Invitation, error) {
	out, err := s.a.CancelInvitation(ctx, actorID, invitationID)
	return out, clientError(err)
}

func (s *service) MyInvitations(ctx context.Context, userID uuid.UUID, status, cursor string,
	limit int,
) (InvitationPage, error) {
	out, err := s.a.MyInvitations(ctx, userID, status, cursor, limit)
	return out, clientError(err)
}

func (s *service) AcceptInvitation(ctx context.Context, userID, invitationID uuid.UUID) (Membership, error) {
	out, err := s.a.AcceptInvitation(ctx, userID, invitationID)
	return out, clientError(err)
}

func (s *service) DeclineInvitation(ctx context.Context, userID, invitationID uuid.UUID) (Invitation, error) {
	out, err := s.a.DeclineInvitation(ctx, userID, invitationID)
	return out, clientError(err)
}

func (s *service) RequestToJoin(ctx context.Context, userID, teamID uuid.UUID, message *string) (JoinOutcome, error) {
	out, err := s.a.RequestToJoin(ctx, userID, teamID, message)
	return out, clientError(err)
}

func (s *service) TeamRequests(ctx context.Context, actorID, teamID uuid.UUID, status, cursor string,
	limit int,
) (RequestPage, error) {
	out, err := s.a.TeamRequests(ctx, actorID, teamID, status, cursor, limit)
	return out, clientError(err)
}

func (s *service) AcceptRequest(ctx context.Context, actorID, requestID uuid.UUID) (Membership, error) {
	out, err := s.a.AcceptRequest(ctx, actorID, requestID)
	return out, clientError(err)
}

func (s *service) DeclineRequest(ctx context.Context, actorID, requestID uuid.UUID, reasonCode string) (JoinRequest, error) {
	out, err := s.a.DeclineRequest(ctx, actorID, requestID, reasonCode)
	return out, clientError(err)
}

func (s *service) MyRequests(ctx context.Context, userID uuid.UUID, status, cursor string, limit int) (RequestPage, error) {
	out, err := s.a.MyRequests(ctx, userID, status, cursor, limit)
	return out, clientError(err)
}

func (s *service) WithdrawRequest(ctx context.Context, userID, requestID uuid.UUID) (JoinRequest, error) {
	out, err := s.a.WithdrawRequest(ctx, userID, requestID)
	return out, clientError(err)
}

// clientError — ошибка сценария в ответ клиенту: коды модуля (срок — с available_at), нарушение правила поля — 422
// validation.failed по body.<поле>; прочее — как есть (page.ErrBadCursor — 400; иное — 500, текст только в журнал).
func clientError(err error) error {
	if err == nil {
		return nil
	}
	if ce, ok := errors.AsType[*app.ClaimNotAllowedError](err); ok {
		return &ClaimNotAllowedError{AvailableAt: ce.AvailableAt}
	}
	if he, ok := errors.AsType[*app.HandoverIneligibleError](err); ok {
		return &HandoverIneligibleError{Reasons: he.Reasons, AvailableAt: he.AvailableAt}
	}
	if ie, ok := errors.AsType[*app.IneligibleError](err); ok {
		reasons := make([]string, 0, len(ie.Reasons))
		for _, r := range ie.Reasons {
			reasons = append(reasons, string(r))
		}
		return ErrJoinIneligible.WithReasons(reasons...)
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

// CityFieldError — 422 смены города: query.city_id, body.city_id (города нет, страна выключена — enum) или
// body.captaincy_choices (лишний или повторный team_id — conflict, ответ вне списка — enum).
type CityFieldError = fieldProblem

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

func (s *service) StartTransfer(ctx context.Context, actorID, teamID, toUserID uuid.UUID) (Transfer, error) {
	out, err := s.a.StartTransfer(ctx, actorID, teamID, toUserID)
	return out, clientError(err)
}

func (s *service) CancelTransfer(ctx context.Context, actorID, transferID uuid.UUID) (Transfer, error) {
	out, err := s.a.CancelTransfer(ctx, actorID, transferID)
	return out, clientError(err)
}

func (s *service) AcceptTransfer(ctx context.Context, userID, transferID uuid.UUID, vis *VisibilityInput,
	locale string,
) (Transfer, error) {
	out, err := s.a.AcceptTransfer(ctx, userID, transferID, vis, locale)
	return out, clientError(err)
}

func (s *service) DeclineTransfer(ctx context.Context, userID, transferID uuid.UUID) (Transfer, error) {
	out, err := s.a.DeclineTransfer(ctx, userID, transferID)
	return out, clientError(err)
}

func (s *service) Captaincy(ctx context.Context, viewerID, teamID uuid.UUID) (Captaincy, error) {
	out, err := s.a.Captaincy(ctx, viewerID, teamID)
	return out, clientError(err)
}

// HandoverIneligibleError — стать капитаном нельзя (409 teams.handover_ineligible, R10): Reasons — значения
// CaptainIneligibility identity (поле reasons), AvailableAt — конец паузы после отказа модератора (available_at; nil —
// нет). Ответ клиенту — Problem (httpx.ProblemError).
type HandoverIneligibleError struct {
	Reasons     []string
	AvailableAt *time.Time
}

func (e *HandoverIneligibleError) Error() string {
	return "httpx: " + CodeHandoverIneligible + ": " + strings.Join(e.Reasons, ",")
}

// Problem — 409 teams.handover_ineligible с reasons и available_at.
func (e *HandoverIneligibleError) Problem() httpx.Problem {
	he := ErrHandoverIneligible.WithReasons(e.Reasons...)
	if e.AvailableAt != nil {
		he = he.WithAvailableAt(*e.AvailableAt)
	}
	return he.Problem()
}

func (s *service) Claim(ctx context.Context, userID, teamID uuid.UUID, in ClaimInput, locale string) (Claim, error) {
	out, err := s.a.Claim(ctx, userID, teamID, in, locale)
	return out, clientError(err)
}

func (s *service) WithdrawClaim(ctx context.Context, userID, claimID uuid.UUID) (Claim, error) {
	out, err := s.a.WithdrawClaim(ctx, userID, claimID)
	return out, clientError(err)
}

func (s *service) Resume(ctx context.Context, actorID, teamID uuid.UUID, locale string) (Team, error) {
	out, err := s.a.Resume(ctx, actorID, teamID, locale)
	return out, clientError(err)
}

func (s *service) PreviewCityChange(ctx context.Context, userID, cityID uuid.UUID, locale string) (CityChangePreview, error) {
	out, err := s.a.PreviewCityChange(ctx, userID, cityID, locale)
	if fe, ok := errors.AsType[*domain.FieldError](err); ok {
		return out, fieldProblem{field: "query." + fe.Field, rule: fe.Rule}
	}
	return out, clientError(err)
}

func (s *service) ChangeCity(ctx context.Context, userID, cityID uuid.UUID, choices []CityChoice) error {
	return clientError(s.a.ChangeCity(ctx, userID, cityID, choices))
}

// ClaimNotAllowedError — основания «капитан пропал» нет (409 teams.claim_not_allowed, R16): AvailableAt — начало суток
// UTC, с которого запрос разрешён (Р59: точнее суток не раскрывается). Ответ клиенту — Problem (httpx.ProblemError).
type ClaimNotAllowedError struct{ AvailableAt time.Time }

func (e *ClaimNotAllowedError) Error() string {
	return "httpx: " + CodeClaimNotAllowed + ": " + e.AvailableAt.UTC().Format(time.RFC3339)
}

// Problem — 409 teams.claim_not_allowed с available_at.
func (e *ClaimNotAllowedError) Problem() httpx.Problem {
	return ErrClaimNotAllowed.WithAvailableAt(e.AvailableAt).Problem()
}
