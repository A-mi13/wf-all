// Package admin — ручки модуля teams в админке (тег teams контракта admin, спека teams §7.2): список и карточка
// команды, очистка описания, принудительное переименование, архив (часть 1); запросы «капитан пропал» (часть 2, план
// teams-2). Handler встраивается в internal/httpapi/admin.Server указателем: тег операции = модуль-реализатор
// (apitest.TagViolations).
//
// План teams 1, Task 2 (контракт до кода, П5): нулевое значение Handler — каждая операция отвечает 501
// http.not_implemented (временные списки pendingTeams1 и pendingTeams2, R1). Настоящие ручки части 1 на
// teams.AdminService — Task 10; части 2 — план teams-2.
package admin

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/httpx"
)

// Handler — админские ручки teams. Нулевое значение — заглушка: каждая операция отвечает 501; сервис, конструктор и
// проверку собранности ready() (по образцу pitches/admin) добавляет Task 10.
type Handler struct{}

// errNotImplemented — ответ операции, которую этап плана ещё не реализовал.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// --- часть 1 (до Task 10 — 501) ---

func (h *Handler) ListTeams(context.Context, oapi.ListTeamsRequestObject) (oapi.ListTeamsResponseObject, error) {
	return nil, errNotImplemented
}

func (h *Handler) GetTeam(context.Context, oapi.GetTeamRequestObject) (oapi.GetTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h *Handler) ClearTeamDescription(context.Context, oapi.ClearTeamDescriptionRequestObject) (oapi.ClearTeamDescriptionResponseObject, error) {
	return nil, errNotImplemented
}

func (h *Handler) ForceRenameTeam(context.Context, oapi.ForceRenameTeamRequestObject) (oapi.ForceRenameTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h *Handler) ArchiveTeam(context.Context, oapi.ArchiveTeamRequestObject) (oapi.ArchiveTeamResponseObject, error) {
	return nil, errNotImplemented
}

// --- часть 2 (план teams-2; до него — 501) ---

func (h *Handler) ListCaptaincyClaims(context.Context, oapi.ListCaptaincyClaimsRequestObject) (oapi.ListCaptaincyClaimsResponseObject, error) {
	return nil, errNotImplemented
}

func (h *Handler) ApproveCaptaincyClaim(context.Context, oapi.ApproveCaptaincyClaimRequestObject) (oapi.ApproveCaptaincyClaimResponseObject, error) {
	return nil, errNotImplemented
}

func (h *Handler) RejectCaptaincyClaim(context.Context, oapi.RejectCaptaincyClaimRequestObject) (oapi.RejectCaptaincyClaimResponseObject, error) {
	return nil, errNotImplemented
}
