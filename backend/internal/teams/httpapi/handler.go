// Package httpapi — публичные ручки модуля teams (тег teams контракта public, спека teams §6.2): команды, состав,
// ссылка-приглашение, приглашения по нику, заявки, вице-капитан, капитанство, пауза и смена города.
// Handler встраивается в internal/httpapi/public.Server: тег операции = модуль-реализатор (apitest.TagViolations).
//
// Раскладка: teams.go — команда, согласие капитана, вице, списки; members.go — состав; links.go — ссылка-приглашение,
// превью и вступление по коду; requests.go — приглашения по нику и заявки; captaincy.go — передача, «капитан пропал»,
// снятие паузы; city.go — смена города (ответ — Me identity). Ручка без логики домена: тело — во вход
// сервиса, ответ сервиса — в схему контракта, ошибки сервиса (*httpx.Error с кодами модуля, 422 по полю) — как есть.
// Нулевое значение Handler — каждая операция отвечает 501 http.not_implemented. Сквозные тесты через весь конвейер на
// сборке процесса — cmd/api/teams_test.go, teams_captaincy_test.go.
package httpapi

import (
	"context"
	"net/http"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/i18n"
	"wf/backend/internal/teams"
)

// Handler — ручки teams. Нулевое значение — заглушка: каждая операция отвечает 501.
type Handler struct {
	svc teams.Service
	me  MeSource
}

// MeSource — ответ getMe identity (identityhttp.Handler): им отвечает changeMyCity, сам teams Me не собирает (план
// teams 2, R20).
type MeSource interface {
	GetMe(ctx context.Context, req oapi.GetMeRequestObject) (oapi.GetMeResponseObject, error)
}

// New — ручки на сервисе teams (teams.New) и обработчике identity того же процесса; без любого из них — паника (ошибка
// сборки: changeMyCity без me упал бы уже после смены города).
func New(svc teams.Service, me MeSource) Handler {
	if svc == nil || me == nil {
		panic("teams: ручки без сервиса или без MeSource")
	}
	return Handler{svc: svc, me: me}
}

// errNotImplemented — ответ нулевого Handler.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// errUnauthenticated — операция без principal (валидатор контракта отвечает 401 раньше; защита в глубину).
var errUnauthenticated = httpx.NewError(http.StatusUnauthorized, httpx.CodeUnauthenticated)

// Cache-Control (спека §6.2): каждый ответ с телом — данные вошедшего, права на каждый запрос; ответ с кодом ссылки —
// no-store (П8, Р56).
const (
	cachePrivate = "private, no-store"
	cacheNoStore = "no-store"
)

// countryLocale — язык сценариев без заголовка Accept-Language в контракте: название города в ответах teams — всегда
// на языке страны города (схема TeamCity), язык запроса на них не влияет.
const countryLocale = ""

// principal — вошедший игрок.
func principal(ctx context.Context) (*auth.Principal, error) {
	p, ok := auth.From(ctx)
	if !ok || p == nil {
		return nil, errUnauthenticated
	}
	return p, nil
}

// locale — язык текста согласия капитана по Accept-Language (createTeam, setTeamCaptainVisibility): первый
// поддерживаемый; нет — "" (сервис пишет язык страны города).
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
