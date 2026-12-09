// Package rawbody — сырое тело частичной правки поля в ctx (решение плана pitches R3): сгенерированные PitchUpdate и
// тела правки не отличают null от отсутствия поля, а strict-хендлер тела не видит. Звено ставят конвейеры public и
// admin (ChiServerOptions.Middlewares) со своими списками операций — pitcheshttp.RawBody (updateMyPendingPitch,
// proposePitchEdit) и pitchesadmin.RawBody (updatePitchAdmin); разбирает тело domain.ParsePatch.
package rawbody

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"wf/backend/internal/platform/httpx"
)

type key struct{}

// ErrNotWired — тела нет в ctx: звено не подключено к сборке или операция не в его списке. Сбой (500), а не «ничего не
// прислано».
var ErrNotWired = errors.New("pitches: тело запроса не сохранено — звено rawbody не подключено")

// Middleware — тело операций из ops (operationId без учёта регистра: oapi-codegen вшивает его в контракт с заглавной
// буквы) в ctx до разбора strict-сервером; хендлер читает r.Body заново. Тело уже ограничено (httpx.LimitBody) и
// проверено валидатором контракта; прочие операции звено пропускает без чтения.
func Middleware(ops ...string) func(http.Handler) http.Handler {
	listed := func(id string) bool {
		return slices.ContainsFunc(ops, func(op string) bool { return strings.EqualFold(op, id) })
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rt, ok := httpx.RouteFrom(r.Context())
			if !ok || r.Body == nil || !listed(rt.Operation().OperationID) {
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
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), key{}, body)))
		})
	}
}

// From — сырое тело операции из ctx; нет — ErrNotWired.
func From(ctx context.Context) ([]byte, error) {
	b, ok := ctx.Value(key{}).([]byte)
	if !ok {
		return nil, ErrNotWired
	}
	return b, nil
}
