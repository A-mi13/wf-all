package main

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/httpx"
)

// Сборка players в admin-api (план players, Task 6): хендлер собран на сервисе (не нулевой — тот ответил бы 501);
// без сотрудника в ctx ручка отвечает 401, до сервиса.
func TestAssemblePlayersHandler(t *testing.T) {
	t.Parallel()
	a := newTestEnv(t).assemble()
	if a.players == nil {
		t.Fatal("хендлер players не собран")
	}
	_, err := a.players.FindPlayerByNickname(context.Background(), oapi.FindPlayerByNicknameRequestObject{})
	pe, ok := errors.AsType[httpx.ProblemError](err)
	if !ok || pe.Problem().Status != http.StatusUnauthorized {
		t.Fatalf("ручка собранного players без сотрудника: %v, ждали 401", err)
	}
}
