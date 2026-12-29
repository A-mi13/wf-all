// Package admin — ручки модуля matches в админке (тег matches контракта admin, спека matches §7). Handler встраивается в
// internal/httpapi/admin.Server указателем: тег операции = модуль-реализатор (apitest.TagViolations).
//
// План matches 1, Task 1а (контракт до кода): нулевое значение Handler — каждая операция отвечает 501
// http.not_implemented; ручки на сервисе matches — Task 12.
package admin

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/httpx"
)

// Handler — админские ручки matches. Нулевое значение — заглушка: каждая операция отвечает 501.
type Handler struct{}

// errNotImplemented — ответ нулевого Handler.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

func (*Handler) ListMatches(context.Context, oapi.ListMatchesRequestObject) (oapi.ListMatchesResponseObject, error) {
	return nil, errNotImplemented
}

func (*Handler) GetMatch(context.Context, oapi.GetMatchRequestObject) (oapi.GetMatchResponseObject, error) {
	return nil, errNotImplemented
}

func (*Handler) CancelMatch(context.Context, oapi.CancelMatchRequestObject) (oapi.CancelMatchResponseObject, error) {
	return nil, errNotImplemented
}
