// Package httpapi — публичные ручки модуля players (тег players контракта public, спека players §6.2): свой профиль
// и его видимость, карточка игрока, публичная карточка по нику. Handler встраивается в internal/httpapi/public.Server:
// тег операции = модуль-реализатор (apitest.TagViolations).
//
// Раскладка: profile.go — свой профиль и видимость, card.go — карточки, patch.go — разбор тела PATCH в трёх
// состояниях (план R1: сырое тело кладёт в ctx звено RawBody, его ставит public.NewHandler). Нулевое значение Handler
// — каждая операция отвечает 501 http.not_implemented (как identity, R2 плана I-1).
package httpapi

import (
	"context"
	"net/http"

	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/i18n"
	"wf/backend/internal/platform/peer"
	"wf/backend/internal/players"
)

// Handler — ручки players. Нулевое значение — заглушка: каждая операция отвечает 501.
type Handler struct {
	svc players.Service
}

// New — ручки на сервисе players (players.New).
func New(svc players.Service) Handler { return Handler{svc: svc} }

// errNotImplemented — ответ нулевого Handler.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// errUnauthenticated — операция с замком без principal (валидатор контракта отвечает 401 раньше; защита в глубину).
var errUnauthenticated = httpx.NewError(http.StatusUnauthorized, httpx.CodeUnauthenticated)

// Cache-Control ответов (спека §6.2): свои данные и карточка вошедшего — только у клиента; публичная карточка — нигде
// (отзыв согласия действует сразу, единственный кэш — у страницы веба).
const (
	cachePrivate = "private, no-store"
	cacheNoStore = "no-store"
)

// Значения client_kind журнала согласий (VisibilityInput.Client).
const (
	clientWeb    = "web"
	clientMobile = "mobile"
)

// principal — вошедший игрок.
func principal(ctx context.Context) (*auth.Principal, error) {
	p, ok := auth.From(ctx)
	if !ok || p == nil {
		return nil, errUnauthenticated
	}
	return p, nil
}

// clientKind — вид клиента для журнала согласий: только по peer (через BFF — web, иначе mobile), как
// identity/httpapi.ClientFrom; в auth.Principal вида клиента нет.
func clientKind(ctx context.Context) string {
	if peer.From(ctx).ViaBFF {
		return clientWeb
	}
	return clientMobile
}

// locale — язык названия города по Accept-Language (как geo): первый поддерживаемый; нет — "" (язык страны).
func locale(header *string) string {
	if header == nil {
		return ""
	}
	l, ok := i18n.Negotiate(*header, i18n.Supported)
	if !ok {
		return ""
	}
	return l
}
