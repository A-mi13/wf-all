package pitches

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/media"
	"wf/backend/internal/media/intx"
	"wf/backend/internal/pitches/internal/app"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
)

// Админские сценарии pitches (спека §7.1–§7.2, §7.4) для admin-api: типы — псевдонимы internal/app 1:1 со схемами
// контракта admin (AdminPitch, PitchQueueItem, AdminPitchEditProposal, PitchPhotoReport…), ошибки — коды контракта:
// 404 pitches.not_found / proposal_not_found / photo_not_found (нет или чужой город модератора — один ответ), 403
// auth.forbidden (права нет вовсе, сессия не active), 400 validation.failed по query.q и query.cursor.
type (
	Author            = app.Author // PitchAuthor: у удалённого Nickname nil
	AdminPitch        = app.AdminPitch
	AdminPhoto        = app.AdminPhoto
	Similar           = app.Similar
	OpenProposalRef   = app.OpenProposalRef
	PitchDecision     = app.PitchDecision
	AdminPitchSummary = app.AdminPitchSummary
	AdminSummaryPage  = app.AdminSummaryPage // NextCursor nil — конец
	// AdminSearch — параметры searchPitchesAdmin (R7): Statuses пусто — все; курсор — как у списка города (R2).
	AdminSearch   = app.AdminSearch
	AdminProposal = app.AdminProposal
	PhotoReport   = app.PhotoReport
	// QueueFilter — параметры listPitchQueue: CityID nil — все доступные города; Kind, Flag nil — без фильтра; Locale —
	// язык названий городов ("" — язык страны).
	QueueFilter        = app.QueueFilter
	QueueItem          = app.QueueItem
	QueuePitch         = app.QueuePitch
	QueuePhoto         = app.QueuePhoto
	QueueReportedPhoto = app.QueueReportedPhoto
	QueueReason        = app.QueueReason
	QueuePage          = app.QueuePage
	// Actor — сотрудник решения (подпись — Staff.Label, версия учётки — Staff.Version) и язык названия города ответа.
	Actor = app.Actor
	// Decision — решение по полю: версия из карточки, код причины, комментарий ("" — нет).
	Decision = app.Decision
	// Reason — решение по предложению: код причины и комментарий ("" — нет).
	Reason = app.Reason
	// MergeInput — тело mergePitch: основное поле, версии обоих полей, confirm, код причины и комментарий ("" — нет).
	MergeInput = app.MergeInput
)

// ActionMerge — действие «вдвоём» слияния дублей в реестре подтверждений (спека §3.10 п. 4).
const ActionMerge = app.ActionMerge

// Права админки pitches (platform/perm), виды элементов очереди и флаги (§7.4).
const (
	PermRead             = app.PermRead
	PermModerate         = app.PermModerate
	PermMerge            = app.PermMerge
	PermPhotoReportsRead = app.PermPhotoReportsRead

	KindNew         = app.KindNew
	KindEdit        = app.KindEdit
	KindPhotos      = app.KindPhotos
	KindPhotoReport = app.KindPhotoReport

	FlagDuplicateNearby = app.FlagDuplicateNearby
	FlagNoPhoto         = app.FlagNoPhoto
	FlagFarFromCenter   = app.FlagFarFromCenter
)

// AdminService — сценарии сотрудника над полями; st — сотрудник запроса (auth.StaffFrom).
type AdminService interface {
	// Queue — очередь модератора (§7.2, §3.5.1–§3.5.2): четыре вида, старые сверху, курсор (since, id); модератор —
	// только свои города.
	Queue(ctx context.Context, st *auth.Staff, f QueueFilter) (QueuePage, error)
	// Search — поля города по названию и статусу (выбор основного при слиянии); чужой город модератора — пусто.
	Search(ctx context.Context, st *auth.Staff, f AdminSearch) (AdminSummaryPage, error)
	// Pitch — карточка поля любого статуса; locale — язык названия города.
	Pitch(ctx context.Context, st *auth.Staff, pitchID uuid.UUID, locale string) (AdminPitch, error)
	// Proposal — предложение правки со строками, ещё отличающимися от текущих значений (§3.4 п. 3).
	Proposal(ctx context.Context, st *auth.Staff, proposalID uuid.UUID) (AdminProposal, error)
	// PhotoReports — открытые жалобы на фото с комментариями (право pitches.photo_reports.read, Р36).
	PhotoReports(ctx context.Context, st *auth.Staff, pitchID, photoID uuid.UUID) ([]PhotoReport, error)

	// Решения модератора (§3.4 п. 5, §3.5–§3.5.2, §3.8, §7.2): одна db.InTx на решение (FOR UPDATE поля первым,
	// §3.13), аудит с scope_city_id = город поля без свободного текста (§3.8). Право pitches.pitches.moderate: нет
	// вовсе — 403 auth.forbidden, чужой город модератора — тот же 404, что несуществующее; версия поля не та — 409
	// version_conflict, решение не к статусу — 409 invalid_transition; U5 (publish, reject, решения по предложениям) —
	// 409 self_action; версия учётки ≠ снимку сессии — 403.

	// Publish — pending → published; отмечает просмотренными только photoIDs этого поля (§3.5.1).
	Publish(ctx context.Context, a Actor, pitchID uuid.UUID, version int64, photoIDs []uuid.UUID) (AdminPitch, error)
	// Reject — pending → rejected; other без комментария — 422 body.comment required; фото открепляются (Р20).
	Reject(ctx context.Context, a Actor, pitchID uuid.UUID, in Decision) (AdminPitch, error)
	// Update — правка pending или published (§3.8); без изменений — 200 без записи (R10).
	Update(ctx context.Context, a Actor, pitchID uuid.UUID, version int64, p Patch) (AdminPitch, error)
	// Close — published → closed; открытые предложения закрываются (§3.4 п. 5).
	Close(ctx context.Context, a Actor, pitchID uuid.UUID, in Decision) (AdminPitch, error)
	// AcceptProposal — правила §3.3 заново на слитом состоянии; поле version + 1.
	AcceptProposal(ctx context.Context, a Actor, proposalID uuid.UUID, pitchVersion int64) (AdminProposal, error)
	// RejectProposal — отклонение предложения с кодом (other — комментарий обязателен).
	RejectProposal(ctx context.Context, a Actor, proposalID uuid.UUID, in Reason) (AdminProposal, error)
	// TakeDownPhoto — снятие фото с кодом причины: открытые жалобы уходят каскадом, их число — в аудите.
	TakeDownPhoto(ctx context.Context, a Actor, pitchID, photoID uuid.UUID, reasonCode string) (AdminPitch, error)
	// ReviewPhotos — «оставить» новые фото: отмечаются только перечисленные (§3.5.1).
	ReviewPhotos(ctx context.Context, a Actor, pitchID uuid.UUID, photoIDs []uuid.UUID) (AdminPitch, error)
	// DismissReports — «оставить» по жалобам: закрываются открытые с created_at <= until (§3.5.2).
	DismissReports(ctx context.Context, a Actor, pitchID, photoID uuid.UUID, until time.Time) (AdminPitch, error)

	// Слияние вдвоём (§3.10, R8, R9; Task 10). RequestMerge — mergePitch: право pitches.pitches.merge (deny — 403
	// auth.forbidden), одна db.InTx (её же ждёт Idempotency-Key): оба поля читаются без замка; исходного нет — 404
	// not_found; пара не та (§3.10 п. 2) — 422 merge_invalid; confirm не совпал с ключом названия исходного (NFKC, R8)
	// — 422 confirm_mismatch; версия любого поля ≠ — 409 version_conflict; иначе запрос approvals (202).
	RequestMerge(ctx context.Context, a Actor, sourceID uuid.UUID, in MergeInput, approvalsSvc *approvals.Service,
		m approvals.Meta) (approvals.Approval, error)
	// MergeAction — действие pitches.merge для реестра подтверждений (LockActors, исполнитель под savepoint).
	MergeAction() approvals.Action
}

// AdminDeps — зависимости админских сценариев (cmd/admin-api: пул роли admin, тот же media-кит, что у сервера,
// связь «сотрудник → игрок» — U5 решений).
type AdminDeps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	Geo        geo.Service
	Media      media.Service
	MediaTx    *intx.Tx
	StaffLinks identity.StaffLinks
}

// NewAdmin — админский сервис; без любой зависимости — паника (ошибка сборки).
func NewAdmin(d AdminDeps) AdminService {
	return &adminService{a: app.NewAdmin(app.AdminDeps{DB: d.DB, Clock: d.Clock, Geo: d.Geo, Media: d.Media,
		MediaTx: d.MediaTx, StaffLinks: d.StaffLinks})}
}

type adminService struct{ a *app.Admin }

// errForbidden — нет права у сотрудника (как конвейер admin-api).
var errForbidden = httpx.NewError(http.StatusForbidden, httpx.CodeForbidden)

func (s *adminService) Queue(ctx context.Context, st *auth.Staff, f QueueFilter) (QueuePage, error) {
	out, err := s.a.Queue(ctx, st, f)
	return out, adminError(err)
}

func (s *adminService) Search(ctx context.Context, st *auth.Staff, f AdminSearch) (AdminSummaryPage, error) {
	out, err := s.a.Search(ctx, st, f)
	return out, adminError(err)
}

func (s *adminService) Pitch(ctx context.Context, st *auth.Staff, pitchID uuid.UUID, locale string) (AdminPitch, error) {
	out, err := s.a.Pitch(ctx, st, pitchID, locale)
	return out, adminError(err)
}

func (s *adminService) Proposal(ctx context.Context, st *auth.Staff, proposalID uuid.UUID) (AdminProposal, error) {
	out, err := s.a.Proposal(ctx, st, proposalID)
	return out, adminError(err)
}

func (s *adminService) PhotoReports(ctx context.Context, st *auth.Staff, pitchID, photoID uuid.UUID) ([]PhotoReport, error) {
	out, err := s.a.PhotoReports(ctx, st, pitchID, photoID)
	return out, adminError(err)
}

func (s *adminService) Publish(ctx context.Context, a Actor, pitchID uuid.UUID, version int64,
	photoIDs []uuid.UUID,
) (AdminPitch, error) {
	out, err := s.a.Publish(ctx, a, pitchID, version, photoIDs)
	return out, adminError(err)
}

func (s *adminService) Reject(ctx context.Context, a Actor, pitchID uuid.UUID, in Decision) (AdminPitch, error) {
	out, err := s.a.Reject(ctx, a, pitchID, in)
	return out, adminError(err)
}

func (s *adminService) Update(ctx context.Context, a Actor, pitchID uuid.UUID, version int64, p Patch) (AdminPitch, error) {
	out, err := s.a.Update(ctx, a, pitchID, version, p)
	return out, adminError(err)
}

func (s *adminService) Close(ctx context.Context, a Actor, pitchID uuid.UUID, in Decision) (AdminPitch, error) {
	out, err := s.a.Close(ctx, a, pitchID, in)
	return out, adminError(err)
}

func (s *adminService) AcceptProposal(ctx context.Context, a Actor, proposalID uuid.UUID,
	pitchVersion int64,
) (AdminProposal, error) {
	out, err := s.a.AcceptProposal(ctx, a, proposalID, pitchVersion)
	return out, adminErrorAt(err, "body.changes.") // контракт: validation.failed по body.changes.<поле>
}

func (s *adminService) RejectProposal(ctx context.Context, a Actor, proposalID uuid.UUID, in Reason) (AdminProposal, error) {
	out, err := s.a.RejectProposal(ctx, a, proposalID, in)
	return out, adminError(err)
}

func (s *adminService) TakeDownPhoto(ctx context.Context, a Actor, pitchID, photoID uuid.UUID,
	reasonCode string,
) (AdminPitch, error) {
	out, err := s.a.TakeDownPhoto(ctx, a, pitchID, photoID, reasonCode)
	return out, adminError(err)
}

func (s *adminService) ReviewPhotos(ctx context.Context, a Actor, pitchID uuid.UUID, photoIDs []uuid.UUID) (AdminPitch, error) {
	out, err := s.a.ReviewPhotos(ctx, a, pitchID, photoIDs)
	return out, adminError(err)
}

func (s *adminService) DismissReports(ctx context.Context, a Actor, pitchID, photoID uuid.UUID,
	until time.Time,
) (AdminPitch, error) {
	out, err := s.a.DismissReports(ctx, a, pitchID, photoID, until)
	return out, adminError(err)
}

func (s *adminService) RequestMerge(ctx context.Context, a Actor, sourceID uuid.UUID, in MergeInput,
	approvalsSvc *approvals.Service, m approvals.Meta,
) (approvals.Approval, error) {
	out, err := s.a.RequestMerge(ctx, a, sourceID, in, approvalsSvc, m)
	return out, adminError(err)
}

// MergeAction — исполнитель отдаёт ошибки как есть: ErrStale и сбои понимает платформа, кодов модуля у действия нет.
func (s *adminService) MergeAction() approvals.Action { return s.a.MergeAction() }

// adminError — сигналы админских сценариев в коды контракта; прочее — как clientError.
func adminError(err error) error { return adminErrorAt(err, "body.") }

// adminErrorAt — adminError с префиксом поля правила (принятие предложения — body.changes.<поле>).
func adminErrorAt(err error, prefix string) error {
	if errors.Is(err, app.ErrForbidden) {
		return errForbidden
	}
	return clientErrorAt(err, prefix)
}
