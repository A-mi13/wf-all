// Package httpapi — публичные ручки модуля players (тег players контракта public, спека players §6.2): свой профиль
// и его видимость, карточка игрока, публичная карточка по нику. Handler встраивается в internal/httpapi/public.Server:
// тег операции = модуль-реализатор (apitest.TagViolations).
//
// План players, Task 1 (контракт до кода): нулевое значение Handler — каждая операция отвечает 501
// http.not_implemented; такие операции — в pendingPlayers стража TestNoStubOperations (internal/httpapi/public).
// Настоящие ручки на сервисе players — Task 5.
package httpapi

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/httpx"
)

// Handler — ручки players. Нулевое значение — заглушка: каждая операция отвечает 501.
type Handler struct{}

// errNotImplemented — ответ операции, которую этап плана ещё не реализовал.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// GetMyPlayerProfile — GET /v1/me/player-profile.
func (Handler) GetMyPlayerProfile(context.Context, oapi.GetMyPlayerProfileRequestObject) (oapi.GetMyPlayerProfileResponseObject, error) {
	return nil, errNotImplemented
}

// UpdateMyPlayerProfile — PATCH /v1/me/player-profile.
func (Handler) UpdateMyPlayerProfile(context.Context, oapi.UpdateMyPlayerProfileRequestObject) (oapi.UpdateMyPlayerProfileResponseObject, error) {
	return nil, errNotImplemented
}

// SetMyPlayerVisibility — PUT /v1/me/player-profile/visibility.
func (Handler) SetMyPlayerVisibility(context.Context, oapi.SetMyPlayerVisibilityRequestObject) (oapi.SetMyPlayerVisibilityResponseObject, error) {
	return nil, errNotImplemented
}

// GetPlayerCard — GET /v1/players/{userId}.
func (Handler) GetPlayerCard(context.Context, oapi.GetPlayerCardRequestObject) (oapi.GetPlayerCardResponseObject, error) {
	return nil, errNotImplemented
}

// GetPublicPlayerCard — GET /v1/public/players/{nickname}.
func (Handler) GetPublicPlayerCard(context.Context, oapi.GetPublicPlayerCardRequestObject) (oapi.GetPublicPlayerCardResponseObject, error) {
	return nil, errNotImplemented
}
