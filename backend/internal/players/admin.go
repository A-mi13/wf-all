package players

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/players/internal/app"
)

// Админские сценарии players (спека §7.1–§7.2, план Task 6) для admin-api: типы — псевдонимы internal/app (как у
// Service), ошибки — коды контракта: 404 players.not_found (нет, удалён, без города, чужой город модератора — один
// ответ), 409 players.self_action, 403 auth.forbidden (права нет вовсе, версия учётки сменилась), 422
// validation.failed по body.comment (other без комментария).
type (
	Actor           = app.Actor        // снимок сессии сотрудника: id учётки и auth.Staff.Version
	ClearInput      = app.ClearInput   // Fields — только display_name | favourite_club | motto
	LookupResult    = app.LookupResult // PlayerLookup
	AdminProfile    = app.AdminProfile // AdminPlayerProfile
	AdminVisibility = app.AdminVisibility
	AdminConsent    = app.AdminConsent
)

// Права админки players (platform/perm) и действия журнала.
const (
	PermProfilesRead     = app.PermProfilesRead
	PermProfilesModerate = app.PermProfilesModerate
	ActionProfileRead    = app.ActionProfileRead
	ActionLookup         = app.ActionLookup
	ActionFieldsCleared  = app.ActionFieldsCleared
)

// AdminService — сценарии сотрудника; сотрудник — auth.StaffFrom(ctx). Чтения пишут журнал с причиной reason
// (заголовок X-WF-Access-Reason, уже разобранный pdheader).
type AdminService interface {
	// AdminProfile — профиль игрока для сотрудника и запись players.profile_read.
	AdminProfile(ctx context.Context, userID uuid.UUID, reason string) (AdminProfile, error)
	// ClearFields — очистка свободного текста в одной db.InTx (Idempotency-Key): событие fields_cleared и журнал.
	ClearFields(ctx context.Context, a Actor, userID uuid.UUID, in ClearInput) (AdminProfile, error)
	// LookupByNickname — точный поиск по нику (карантин — текущий владелец); журнал и без результата.
	LookupByNickname(ctx context.Context, nick, reason string) (LookupResult, error)
}

// AdminDeps — зависимости админских сценариев (cmd/admin-api: пул роли admin, связь «сотрудник → игрок»).
type AdminDeps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	StaffLinks identity.StaffLinks
}

// NewAdmin — админский сервис; без пула, часов или StaffLinks — паника (ошибка сборки).
func NewAdmin(d AdminDeps) AdminService {
	return &adminService{a: app.NewAdmin(app.AdminDeps{DB: d.DB, Clock: d.Clock, StaffLinks: d.StaffLinks})}
}

type adminService struct{ a *app.Admin }

// errForbidden — нет права у сотрудника (как конвейер admin-api).
var errForbidden = httpx.NewError(http.StatusForbidden, httpx.CodeForbidden)

func (s *adminService) AdminProfile(ctx context.Context, userID uuid.UUID, reason string) (AdminProfile, error) {
	p, err := s.a.AdminProfile(ctx, userID, reason)
	return p, adminError(err)
}

func (s *adminService) ClearFields(ctx context.Context, a Actor, userID uuid.UUID, in ClearInput) (AdminProfile, error) {
	p, err := s.a.ClearFields(ctx, a, userID, in)
	return p, adminError(err)
}

func (s *adminService) LookupByNickname(ctx context.Context, nick, reason string) (LookupResult, error) {
	r, err := s.a.LookupByNickname(ctx, nick, reason)
	return r, adminError(err)
}

// adminError — сигналы админских сценариев в коды контракта; прочее — как clientError.
func adminError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, app.ErrForbidden):
		return errForbidden
	case errors.Is(err, app.ErrSelfAction):
		return ErrSelfAction
	}
	return clientError(err)
}
