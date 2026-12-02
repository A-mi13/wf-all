package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/players/internal/domain"
)

// opUpdateProfile — operationId PATCH /v1/me/player-profile (только его тело RawBody кладёт в ctx). Сравнение — без
// учёта регистра: oapi-codegen вшивает operationId в контракт с заглавной буквы (имя метода).
const opUpdateProfile = "updateMyPlayerProfile"

type rawBodyKey struct{}

// RawBody — звено chi-обёртки публичного API (ChiServerOptions.Middlewares, ставит public.NewHandler): тело
// updateMyPlayerProfile — в ctx до разбора strict-сервером. Сгенерированный PlayerProfileUpdate не отличает null от
// отсутствия поля (план R1), а strict-хендлер тела не видит. Тело уже ограничено (httpx.LimitBody) и проверено
// валидатором контракта; прочие операции звено пропускает без чтения.
func RawBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rt, ok := httpx.RouteFrom(r.Context())
		if !ok || !strings.EqualFold(rt.Operation().OperationID, opUpdateProfile) || r.Body == nil {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			// тело уже прочитал валидатор (413 и 400 — там); сюда доходит только сбой
			httpx.WriteProblem(w, r, http.StatusBadRequest, httpx.CodeRequestInvalid, "")
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), rawBodyKey{}, body)))
	})
}

// errNoRawBody — тела PATCH нет в ctx: RawBody не подключён к сборке. Сбой (500), а не «ничего не прислано».
var errNoRawBody = errors.New("players: тело PATCH не сохранено — звено RawBody не подключено")

// rawBody — тело PATCH из ctx.
func rawBody(ctx context.Context) ([]byte, error) {
	b, ok := ctx.Value(rawBodyKey{}).([]byte)
	if !ok {
		return nil, errNoRawBody
	}
	return b, nil
}

// Имена полей PlayerProfileUpdate (страж TestPatchFieldsMatchContract сверяет их с контрактом).
var patchFields = []string{domain.NamePrimaryPosition, domain.NameSecondaryPosition, domain.NameClaimedSkill,
	domain.NameDisplayName, domain.NameShowAge, domain.NamePreferredFoot, domain.NameHeightCM, domain.NameShirtNumber,
	domain.NameFavouriteClub, domain.NameMotto, domain.NamePreferredTimes}

// parsePatch — тело PATCH в domain.Patch по полям (план R1): поля нет — не Set; null — Set и Null; иначе — значение.
// show_age: null — как false (контракт: «null — как false»). Неизвестные поля и `{}` отверг валидатор контракта раньше
// (additionalProperties: false, minProperties: 1). Ошибка типа — 400 validation.failed по полю, без значения.
func parsePatch(raw []byte) (domain.Patch, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return domain.Patch{}, httpx.NewFieldError("body", "format")
	}
	var p domain.Patch
	for _, err := range []error{
		opt(m, domain.NamePrimaryPosition, &p.Primary),
		opt(m, domain.NameSecondaryPosition, &p.Secondary),
		opt(m, domain.NameClaimedSkill, &p.Claimed),
		opt(m, domain.NameDisplayName, &p.DisplayName),
		opt(m, domain.NameShowAge, &p.ShowAge),
		opt(m, domain.NamePreferredFoot, &p.Foot),
		opt(m, domain.NameHeightCM, &p.HeightCM),
		opt(m, domain.NameShirtNumber, &p.ShirtNumber),
		opt(m, domain.NameFavouriteClub, &p.Club),
		opt(m, domain.NameMotto, &p.Motto),
		opt(m, domain.NamePreferredTimes, &p.Times),
	} {
		if err != nil {
			return domain.Patch{}, err // первое поле с ошибкой
		}
	}
	if p.ShowAge.Null {
		p.ShowAge = domain.Opt[bool]{Set: true}
	}
	return p, nil
}

// opt — поле name тела в трёх состояниях.
func opt[T any](m map[string]json.RawMessage, name string, out *domain.Opt[T]) error {
	v, ok := m[name]
	if !ok {
		return nil
	}
	out.Set = true
	if bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		out.Null = true
		return nil
	}
	if err := json.Unmarshal(v, &out.V); err != nil {
		return httpx.NewFieldError("body."+name, "format")
	}
	return nil
}
