package httpapi_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"

	matcheshttp "wf/backend/internal/matches/httpapi"
	"wf/backend/internal/platform/httpx"
)

// План matches 1, Task 1а: нулевой Handler реализует все 45 операций тега matches, каждая отвечает 501
// http.not_implemented (не паникой и не пустым 200).
func TestZeroHandlerNotImplemented(t *testing.T) {
	t.Parallel()
	v := reflect.ValueOf(matcheshttp.Handler{})
	for i := range v.NumMethod() {
		name, ft := v.Type().Method(i).Name, v.Method(i).Type()
		out := v.Method(i).Call([]reflect.Value{reflect.ValueOf(context.Background()), reflect.Zero(ft.In(1))})
		err, _ := out[1].Interface().(error)
		pe, ok := errors.AsType[httpx.ProblemError](err)
		if !out[0].IsNil() || !ok || pe.Problem().Status != http.StatusNotImplemented || pe.Problem().Code != httpx.CodeNotImplemented {
			t.Errorf("%s: ответ %v, ошибка %v — ждали 501 http.not_implemented", name, out[0], err)
		}
	}
	if v.NumMethod() != 45 {
		t.Fatalf("операций %d, ждали 45", v.NumMethod())
	}
}
