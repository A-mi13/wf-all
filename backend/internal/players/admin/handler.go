// Package admin — ручки модуля players в админке (тег players контракта admin, спека players §7.2): поиск игрока по
// нику, игровой профиль без ПД, очистка свободного текста профиля. Handler встраивается в internal/httpapi/admin.Server
// указателем: тег операции = модуль-реализатор (apitest.TagViolations).
//
// План players, Task 1 (контракт до кода): нулевое значение Handler — каждая операция отвечает 501
// http.not_implemented; такие операции — в pendingPlayers стража TestNoStubOperations (internal/httpapi/admin).
// Настоящие ручки на админском сервисе players — Task 6.
package admin

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/httpx"
)

// Handler — админские ручки players. Нулевое значение — заглушка: каждая операция отвечает 501.
type Handler struct{}

// errNotImplemented — ответ операции, которую этап плана ещё не реализовал.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// FindPlayerByNickname — GET /v1/players/lookup.
func (*Handler) FindPlayerByNickname(context.Context, oapi.FindPlayerByNicknameRequestObject) (oapi.FindPlayerByNicknameResponseObject, error) {
	return nil, errNotImplemented
}

// GetPlayerProfileAdmin — GET /v1/players/profiles/{userId}.
func (*Handler) GetPlayerProfileAdmin(context.Context, oapi.GetPlayerProfileAdminRequestObject) (oapi.GetPlayerProfileAdminResponseObject, error) {
	return nil, errNotImplemented
}

// ClearPlayerProfileFields — POST /v1/players/profiles/{userId}/clear-fields.
func (*Handler) ClearPlayerProfileFields(context.Context, oapi.ClearPlayerProfileFieldsRequestObject) (oapi.ClearPlayerProfileFieldsResponseObject, error) {
	return nil, errNotImplemented
}
