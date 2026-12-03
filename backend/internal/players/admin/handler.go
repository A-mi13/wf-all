// Package admin — ручки модуля players в админке (тег players контракта admin, спека players §7.2): поиск игрока по
// нику, игровой профиль без ПД, очистка свободного текста профиля. Handler встраивается в internal/httpapi/admin.Server
// указателем: тег операции = модуль-реализатор (apitest.TagViolations). Тонкие ручки: сотрудник и заголовки ПД
// (platform/pdheader) → players.AdminService → ответ контракта. Ник и причина — только в памяти запроса: в журнал
// запросов заголовки не пишутся, причина — только audit_log.reason.
package admin

import (
	"context"
	"net/http"

	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/players"
)

// Handler — админские ручки players. Нулевое значение — заглушка: каждая операция отвечает 501 (тесты конвейера с
// нулевыми хендлерами); собранный New — на players.AdminService.
type Handler struct{ svc players.AdminService }

// New — ручки на админском сервисе players (cmd/admin-api: players.NewAdmin на пуле admin).
func New(svc players.AdminService) *Handler { return &Handler{svc: svc} }

// cachePrivate — ответы с ПД не кэшируются (контракт: CachePrivate).
const cachePrivate = "private, no-store"

var (
	errNotImplemented  = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)
	errUnauthenticated = httpx.NewError(http.StatusUnauthorized, httpx.CodeUnauthenticated)
	errNoBody          = httpx.NewFieldError("body", "required") // тело обязательно — валидатор отверг бы раньше
)

// staffOf — сотрудник запроса (конвейер ставит его до хендлера; нет — 401).
func staffOf(ctx context.Context) (*auth.Staff, error) {
	st, ok := auth.StaffFrom(ctx)
	if !ok || st == nil {
		return nil, errUnauthenticated
	}
	return st, nil
}

// ready — собран ли хендлер (нулевой — 501).
func (h *Handler) ready() bool { return h != nil && h.svc != nil }
