// Package httpapi — публичные ручки модуля teams (тег teams контракта public, спека teams §6.2): команды, состав,
// ссылка-приглашение, приглашения по нику, заявки, вице-капитан (часть 1) и капитанство (часть 2, план teams-2).
// Handler встраивается в internal/httpapi/public.Server: тег операции = модуль-реализатор (apitest.TagViolations).
//
// Раскладка: teams.go — команда, согласие капитана, вице, списки; members.go — состав; links.go — ссылка-приглашение,
// превью и вступление по коду; requests.go — приглашения по нику и заявки. Ручка без логики домена: тело — во вход
// сервиса, ответ сервиса — в схему контракта, ошибки сервиса (*httpx.Error с кодами модуля, 422 по полю) — как есть.
// Нулевое значение Handler — каждая операция отвечает 501 http.not_implemented; часть 2 — 501 до плана teams-2
// (pendingTeams2, R1). Сквозные тесты через весь конвейер на сборке процесса — cmd/api/teams_test.go.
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
}

// New — ручки на сервисе teams (teams.New).
func New(svc teams.Service) Handler { return Handler{svc: svc} }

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

// --- часть 2 (план teams-2; до него — 501) ---

func (h Handler) StartCaptaincyTransfer(context.Context, oapi.StartCaptaincyTransferRequestObject) (oapi.StartCaptaincyTransferResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) CancelCaptaincyTransfer(context.Context, oapi.CancelCaptaincyTransferRequestObject) (oapi.CancelCaptaincyTransferResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) AcceptCaptaincyTransfer(context.Context, oapi.AcceptCaptaincyTransferRequestObject) (oapi.AcceptCaptaincyTransferResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) DeclineCaptaincyTransfer(context.Context, oapi.DeclineCaptaincyTransferRequestObject) (oapi.DeclineCaptaincyTransferResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) GetTeamCaptaincy(context.Context, oapi.GetTeamCaptaincyRequestObject) (oapi.GetTeamCaptaincyResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ClaimTeamCaptaincy(context.Context, oapi.ClaimTeamCaptaincyRequestObject) (oapi.ClaimTeamCaptaincyResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) WithdrawTeamCaptaincyClaim(context.Context, oapi.WithdrawTeamCaptaincyClaimRequestObject) (oapi.WithdrawTeamCaptaincyClaimResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ResumeTeam(context.Context, oapi.ResumeTeamRequestObject) (oapi.ResumeTeamResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) PreviewCityChange(context.Context, oapi.PreviewCityChangeRequestObject) (oapi.PreviewCityChangeResponseObject, error) {
	return nil, errNotImplemented
}

func (h Handler) ChangeMyCity(context.Context, oapi.ChangeMyCityRequestObject) (oapi.ChangeMyCityResponseObject, error) {
	return nil, errNotImplemented
}
