// Package admin — ручки модуля teams в админке (тег teams контракта admin, спека teams §7.2): список и карточка
// команды, очистка описания, принудительное переименование, архив (часть 1); запросы «капитан пропал» (часть 2, план
// teams-2). Handler встраивается в internal/httpapi/admin.Server указателем: тег операции = модуль-реализатор
// (apitest.TagViolations).
//
// Нулевое значение Handler — заглушка: каждая операция отвечает 501 http.not_implemented (тесты конвейера). Собранный
// New — на teams.AdminService (план teams 1, Task 10): чтения — read.go, решения модератора — decide.go. Операции
// части 2 отвечают 501 всегда (pendingTeams2, R1) — до плана teams-2.
package admin

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/teams"
)

// Handler — админские ручки teams. Нулевое значение — заглушка (501); собранный New — на teams.AdminService.
type Handler struct {
	svc teams.AdminService
}

// New — ручки на админском сервисе teams (cmd/admin-api: teams.NewAdmin на пуле admin); nil — заглушка (501).
func New(svc teams.AdminService) *Handler { return &Handler{svc: svc} }

// cachePrivate — ответы зависят от сотрудника и его прав (контракт: CachePrivate).
const cachePrivate = "private, no-store"

var (
	// errNotImplemented — ответ операции, которую этап плана ещё не реализовал.
	errNotImplemented  = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)
	errUnauthenticated = httpx.NewError(http.StatusUnauthorized, httpx.CodeUnauthenticated)
)

// ready — собран ли хендлер (нулевой — 501).
func (h *Handler) ready() bool { return h != nil && h.svc != nil }

// staff — сотрудник запроса собранного хендлера: нулевой хендлер — 501, сотрудника нет (конвейер ставит его до
// хендлера) — 401.
func (h *Handler) staff(ctx context.Context) (*auth.Staff, error) {
	if !h.ready() {
		return nil, errNotImplemented
	}
	st, ok := auth.StaffFrom(ctx)
	if !ok || st == nil {
		return nil, errUnauthenticated
	}
	return st, nil
}

// --- часть 2 (план teams-2; до него — 501 и у собранного хендлера) ---

func (h *Handler) ListCaptaincyClaims(context.Context, oapi.ListCaptaincyClaimsRequestObject) (oapi.ListCaptaincyClaimsResponseObject, error) {
	return nil, errNotImplemented
}

func (h *Handler) ApproveCaptaincyClaim(context.Context, oapi.ApproveCaptaincyClaimRequestObject) (oapi.ApproveCaptaincyClaimResponseObject, error) {
	return nil, errNotImplemented
}

func (h *Handler) RejectCaptaincyClaim(context.Context, oapi.RejectCaptaincyClaimRequestObject) (oapi.RejectCaptaincyClaimResponseObject, error) {
	return nil, errNotImplemented
}
