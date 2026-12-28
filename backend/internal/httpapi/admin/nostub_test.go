package admin_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
)

// pendingMatches, pendingNotify — временные списки операций admin модулей matches и notify, которые есть в контракте, но
// ещё не исполняются (501 http.not_implemented). Пусты: операций нет. Имена вместе с замороженным множеством и стражем
// срока приносят задачи контрактов этих модулей.
var pendingMatches, pendingNotify []string

// Страж «заглушек не осталось» (Task 10b): собранный сервер (настоящие staff, geo и подтверждения, как
// сборка 10c) ни на одной операции контракта не отвечает 501 http.not_implemented. Запрос — годный по
// схеме (строки теста прав), от активного владельца; анонимные — без cookie (вход с cookie погасил бы
// сессию владельца, D9), выход — последним. Ответ хендлера — любой, кроме 501 и отказа конвейера.
// Временного списка заглушек identity нет: pendingOps плана B (R17) удалён в его Task 16, список identity плана I-1 (R2) —
// в Task 12 плана I-4 (R1), когда все операции admin реализованы; players — в Task 6 плана players (pendingPlayers
// удалён), pitches — в Task 10 плана pitches (pendingPitches удалён, R11), teams — в Task 10 плана teams 1 и Task 9
// плана teams 2. Исключение — временные списки pendingMatches и pendingNotify: такая операция обязана ответить ровно 501
// в формате Problem. Новая операция контракта без хендлера — падение.
func TestNoStubOperations(t *testing.T) {
	t.Parallel()
	// действия geo и identity «вдвоём» — как в сборке admin-api (Task 13; I-2 Task 17): без них страны и сброс 2FA
	// отвечали бы 501; players — настоящий хендлер (план players, Task 6); pitches — подделка сервиса с действием
	// pitches.merge в реестре (план pitches, Task 10); teams — настоящий хендлер (план teams 1, Task 10; план teams 2, Task 9)
	e := newIdentityStaffEnv(t)
	owner := e.firstLogin("olga.v@wf.example", string(perm.Owner))
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	pending := slices.Concat(pendingMatches, pendingNotify)
	var last []func()
	n := 0
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			req, ok := opsBase[opID(op)]
			if !ok {
				t.Errorf("%s: нет строки запроса (opsBase)", opID(op))
				continue
			}
			token := owner.token
			if op.Extensions["x-permission"] == perm.Anonymous {
				token = ""
			}
			check := func() {
				n++
				key := ""
				if req.method != http.MethodGet {
					key = uuid.NewString()
				}
				id := opID(op)
				rec := e.send(req.method, req.path, token, key, req.body, opsHeaders[id]...)
				body := rec.Body.String()
				stub := rec.Code == http.StatusNotImplemented || strings.Contains(body, `"code":"`+httpx.CodeNotImplemented+`"`)
				switch {
				case slices.Contains(pending, id):
					if rec.Code != http.StatusNotImplemented || !strings.Contains(body, `"code":"`+httpx.CodeNotImplemented+`"`) ||
						!strings.HasPrefix(rec.Header().Get("Content-Type"), "application/problem+json") {
						t.Errorf("%s: в pendingMatches или pendingNotify, а ответ %d %s — реализована? убрать из списка", id, rec.Code, body)
					}
					return
				case stub:
					t.Errorf("%s: заглушка вне pendingMatches и pendingNotify — %d %s", id, rec.Code, body)
				}
				if rec.Code == http.StatusUnauthorized || strings.Contains(body, `"code":"`+httpx.CodeSetupRequired+`"`) {
					t.Errorf("%s: не дошёл до хендлера — %d %s", id, rec.Code, body)
				}
			}
			if opID(op) == "staffLogout" {
				last = append(last, check)
				continue
			}
			check()
		}
	}
	for _, f := range last {
		f()
	}
	if n != len(opsBase) {
		t.Fatalf("проверено %d операций из %d", n, len(opsBase))
	}
}
