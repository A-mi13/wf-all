package pitches

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/media"
	"wf/backend/internal/media/intx"
	"wf/backend/internal/pitches/internal/app"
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
	Decision          = app.Decision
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
)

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
	// Task 9, 10 дописывают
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

// adminError — сигналы админских сценариев в коды контракта; прочее — как clientError.
func adminError(err error) error {
	if errors.Is(err, app.ErrForbidden) {
		return errForbidden
	}
	return clientError(err)
}
