// Package httpapi — публичные ручки модуля pitches (тег pitches контракта public, спека pitches §6.2): поля города,
// «рядом с пином», карточка, своё поле на проверке, предложения правок, фото и жалобы на фото. Handler встраивается
// в internal/httpapi/public.Server: тег операции = модуль-реализатор (apitest.TagViolations).
//
// Раскладка: pitches.go — карточка, добавление и правка своего поля; lists.go — списки и «рядом»; proposals.go —
// предложения правок; photos.go — фото, жалобы и схемы media. Тела частичной правки (PitchUpdate, changes
// предложения) — из ctx: звено RawBody (его ставит public.NewHandler) → domain.ParsePatch (R3: null ≠ нет поля).
// Нулевое значение Handler — каждая операция отвечает 501 http.not_implemented. Сквозные тесты через весь конвейер
// public с настоящим media — cmd/api/pitches_test.go (archtest: сборке internal/httpapi media/intx недоступен).
package httpapi

import (
	"context"
	"encoding/json"
	"math"
	"net/http"

	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/rawbody"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
)

// RawBody — звено chi-обёртки публичного API (ChiServerOptions.Middlewares, ставит public.NewHandler): сырое тело
// частичной правки поля и предложения правки — в ctx до разбора strict-сервером (R3: null ≠ нет поля).
var RawBody = rawbody.Middleware("updateMyPendingPitch", "proposePitchEdit")

// Handler — ручки pitches. Нулевое значение — заглушка: каждая операция отвечает 501.
type Handler struct {
	svc pitches.Service
}

// New — ручки на сервисе pitches (pitches.New).
func New(svc pitches.Service) Handler { return Handler{svc: svc} }

// errNotImplemented — ответ нулевого Handler.
var errNotImplemented = httpx.NewError(http.StatusNotImplemented, httpx.CodeNotImplemented)

// errUnauthenticated — операция без principal (валидатор контракта отвечает 401 раньше; защита в глубину).
var errUnauthenticated = httpx.NewError(http.StatusUnauthorized, httpx.CodeUnauthenticated)

// cachePrivate — Cache-Control каждого ответа с телом (спека §6.2): данные для вошедшего, права — на каждый запрос.
const cachePrivate = "private, no-store"

// cityLocale — язык справочника города для сценариев: операции pitches Accept-Language не объявляют, а из города
// ответ несёт только район — его название на языке страны города (схема PitchDistrict), переводов у районов нет.
const cityLocale = ""

// principal — вошедший игрок.
func principal(ctx context.Context) (*auth.Principal, error) {
	p, ok := auth.From(ctx)
	if !ok || p == nil {
		return nil, errUnauthenticated
	}
	return p, nil
}

// patchOf — сырое тело частичной правки в domain.Patch (R3). Нарушение формы (тип значения, неизвестный ключ,
// city_id, currency, null у обязательного) валидатор контракта отвергает раньше; здесь — тот же 400 validation.failed
// по полю prefix+<поле> (поле пусто — prefix без точки: тело целиком).
func patchOf(raw json.RawMessage, prefix string) (domain.Patch, error) {
	p, fe := domain.ParsePatch(raw)
	if fe == nil {
		return p, nil
	}
	field := prefix + "." + fe.Field
	if fe.Field == "" {
		field = prefix
	}
	return domain.Patch{}, httpx.NewFieldError(field, fe.Rule)
}

// checkPoint — явная проверка пина до сценария (backend-http.md, как geo): валидатор контракта NaN, ±Inf и выход за
// диапазон отвергает, но PostGIS принял бы их молча — хендлер не полагается на один слой.
func checkPoint(lat, lon float64) error {
	if err := checkCoord("query.lat", lat, 90); err != nil {
		return err
	}
	return checkCoord("query.lon", lon, 180)
}

func checkCoord(field string, v, limit float64) error {
	switch {
	case math.IsNaN(v) || math.IsInf(v, 0):
		return httpx.NewFieldError(field, "type")
	case v < -limit:
		return httpx.NewFieldError(field, "minimum")
	case v > limit:
		return httpx.NewFieldError(field, "maximum")
	}
	return nil
}
