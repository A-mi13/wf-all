package teams

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/teams/internal/app"
)

// Админские сценарии teams (спека §7.1–§7.2; план teams 1, Task 10) для admin-api: типы — псевдонимы internal/app 1:1
// со схемами контракта admin (AdminTeam, AdminTeamSummary, AdminTeamMember, AdminTeamSlug…), ошибки — коды контракта:
// 404 teams.not_found (нет команды или чужой город модератора — один ответ), 403 auth.forbidden (права нет вовсе,
// сессия не active, версия учётки ≠ снимку сессии), 409 teams.self_action (U5), teams.version_conflict,
// teams.name_taken, 422 validation.failed по body.name, 400 по query.q и query.cursor. Статус archived — по контракту:
// архив архивной — 200 без записи, очистка и переименование архивной разрешены.
type (
	AdminTeam        = app.AdminTeam
	AdminTeamSummary = app.AdminTeamSummary
	AdminTeamPage    = app.AdminTeamPage // NextCursor nil — конец
	AdminMember      = app.AdminMember
	AdminCaptain     = app.AdminCaptain // у удалённой учётки Nickname — псевдоним, Deleted — true
	AdminSlug        = app.AdminSlug
	// AdminListFilter — параметры listTeams: CityID nil — все доступные города; Q "" — без поиска; Status nil — все;
	// Cursor — page v2; Limit — page.Limit.
	AdminListFilter = app.AdminListFilter
	// Запросы «капитан пропал» (план 2, Task 7): AdminClaim — схема AdminCaptaincyClaim (TeamName — название с городом,
	// DecidedByLabel nil — не решён сотрудником), AdminClaimFilter — параметры listCaptaincyClaims (Status "" —
	// pending), AdminClaimPage — страница (NextCursor nil — конец).
	AdminClaim       = app.AdminClaim
	AdminClaimant    = app.AdminClaimant
	AdminClaimFilter = app.AdminClaimFilter
	AdminClaimPage   = app.AdminClaimPage
)

// Права админки teams (platform/perm).
const (
	PermRead         = app.PermRead
	PermModerate     = app.PermModerate
	PermDecideClaims = app.PermDecideClaims
)

// AdminService — сценарии сотрудника над командами; st — сотрудник запроса (auth.StaffFrom).
type AdminService interface {
	// List — таблица команд (§7.3): модератору — только его города, фильтр чужого города — пустая страница.
	List(ctx context.Context, st *auth.Staff, f AdminListFilter) (AdminTeamPage, error)
	// Team — карточка любого статуса: весь активный состав (скрытые — hidden), история slug, открытые обращения числом.
	Team(ctx context.Context, st *auth.Staff, teamID uuid.UUID) (AdminTeam, error)

	// Решения модератора (§7.2): одна db.InTx (замок команды первым), право teams.teams.moderate в городе команды, U5,
	// версия; аудит с scope_city_id = город команды без текстов (Р38), событие — в той же транзакции.

	// ClearDescription — описание NULL (уже пусто — 200 без записи), teams.updated {fields: [description], source:
	// moderator}.
	ClearDescription(ctx context.Context, st *auth.Staff, teamID uuid.UUID, reasonCode string, version int64) (AdminTeam, error)
	// ForceRename — новое название без лимита 90 дней (renamed_at = сейчас, R16), прежний slug — в истории.
	ForceRename(ctx context.Context, st *auth.Staff, teamID uuid.UUID, name, reasonCode string, version int64) (AdminTeam, error)
	// Archive — архив (П9) как роспуск с archive_reason moderator; уже archived — 200 с карточкой без записи.
	Archive(ctx context.Context, st *auth.Staff, teamID uuid.UUID, reasonCode string, version int64) (AdminTeam, error)

	// Запросы «капитан пропал» (§3.12, §7.3, R17). Список — право teams.teams.read в скоупе (фильтр города или команды
	// вне скоупа — пустая страница); решения — teams.captaincy.decide: одна db.InTx, замок команды → право в городе
	// (чужой — 404) → U5 → запрос pending (иначе 409 teams.request_closed).

	// ListClaims — открытые старые первыми, решённые новые первыми.
	ListClaims(ctx context.Context, st *auth.Staff, f AdminClaimFilter) (AdminClaimPage, error)
	// ApproveClaim — передача pending от текущего капитана к заявителю (Р52: капитаном его делает только принятие);
	// открытая передача есть — 409 teams.transfer_exists.
	ApproveClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID) (AdminClaim, error)
	// RejectClaim — отказ с кодом TeamCaptaincyClaimRejectReason (иначе 400 validation.failed body.reason_code).
	RejectClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID, reasonCode string) (AdminClaim, error)
}

// AdminDeps — зависимости админских сценариев (cmd/admin-api: пул роли admin, связь «сотрудник → игрок» — U5).
type AdminDeps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	Geo        geo.Service
	StaffLinks identity.StaffLinks
}

// NewAdmin — админский сервис; без любой зависимости — паника (ошибка сборки).
func NewAdmin(d AdminDeps) AdminService {
	return &adminService{a: app.NewAdmin(app.AdminDeps{DB: d.DB, Clock: d.Clock, Geo: d.Geo, StaffLinks: d.StaffLinks})}
}

// ErrSelfAction — действие над командой, где связанная учётка сотрудника — активный член (U5, R17).
var ErrSelfAction = httpx.NewError(http.StatusConflict, CodeSelfAction)

var (
	// errForbidden — нет права у сотрудника (как конвейер admin-api).
	errForbidden = httpx.NewError(http.StatusForbidden, httpx.CodeForbidden)
	// errBadQuery — q пуст после нормализации (контракт: 400 validation.failed по query.q).
	errBadQuery = httpx.NewFieldError("query.q", "minLength")
	// errBadRejectReason — код отказа вне перечисления (контракт: 400 validation.failed по body.reason_code).
	errBadRejectReason = httpx.NewFieldError("body.reason_code", "enum")
)

type adminService struct{ a *app.Admin }

func (s *adminService) List(ctx context.Context, st *auth.Staff, f AdminListFilter) (AdminTeamPage, error) {
	out, err := s.a.List(ctx, st, f)
	return out, adminError(err)
}

func (s *adminService) Team(ctx context.Context, st *auth.Staff, teamID uuid.UUID) (AdminTeam, error) {
	out, err := s.a.Team(ctx, st, teamID)
	return out, adminError(err)
}

func (s *adminService) ClearDescription(ctx context.Context, st *auth.Staff, teamID uuid.UUID, reasonCode string,
	version int64,
) (AdminTeam, error) {
	out, err := s.a.ClearDescription(ctx, st, teamID, reasonCode, version)
	return out, adminError(err)
}

func (s *adminService) ForceRename(ctx context.Context, st *auth.Staff, teamID uuid.UUID, name, reasonCode string,
	version int64,
) (AdminTeam, error) {
	out, err := s.a.ForceRename(ctx, st, teamID, name, reasonCode, version)
	return out, adminError(err)
}

func (s *adminService) Archive(ctx context.Context, st *auth.Staff, teamID uuid.UUID, reasonCode string,
	version int64,
) (AdminTeam, error) {
	out, err := s.a.Archive(ctx, st, teamID, reasonCode, version)
	return out, adminError(err)
}

func (s *adminService) ListClaims(ctx context.Context, st *auth.Staff, f AdminClaimFilter) (AdminClaimPage, error) {
	out, err := s.a.ListClaims(ctx, st, f)
	return out, adminError(err)
}

func (s *adminService) ApproveClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID) (AdminClaim, error) {
	out, err := s.a.ApproveClaim(ctx, st, claimID)
	return out, adminError(err)
}

func (s *adminService) RejectClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID, reasonCode string,
) (AdminClaim, error) {
	out, err := s.a.RejectClaim(ctx, st, claimID, reasonCode)
	return out, adminError(err)
}

// adminError — сигналы админских сценариев в коды контракта admin; прочее — как clientError (коды модуля, правило
// поля — 422 body.<поле>, page.ErrBadCursor — 400, иное — 500).
func adminError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, app.ErrForbidden):
		return errForbidden
	case errors.Is(err, app.ErrSelfAction):
		return ErrSelfAction
	case errors.Is(err, app.ErrBadQuery):
		return errBadQuery
	case errors.Is(err, app.ErrBadRejectReason):
		return errBadRejectReason
	}
	return clientError(err)
}
