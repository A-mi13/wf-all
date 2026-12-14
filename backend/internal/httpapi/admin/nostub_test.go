package admin_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
)

// Страж «заглушек не осталось» (Task 10b): собранный сервер (настоящие staff, geo и подтверждения, как
// сборка 10c) ни на одной операции контракта не отвечает 501 http.not_implemented. Запрос — годный по
// схеме (строки теста прав), от активного владельца; анонимные — без cookie (вход с cookie погасил бы
// сессию владельца, D9), выход — последним. Ответ хендлера — любой, кроме 501 и отказа конвейера.
// Временного списка заглушек identity нет: pendingOps плана B (R17) удалён в его Task 16, список identity плана I-1 (R2) —
// в Task 12 плана I-4 (R1), когда все операции admin реализованы; players — в Task 6 плана players (pendingPlayers
// удалён), pitches — в Task 10 плана pitches (pendingPitches удалён, R11). Исключение — временные списки teams (план
// teams 1, R1): pendingTeams1 (часть 1, до Task 10) и pendingTeams2 (часть 2, до плана teams-2) — такая операция обязана
// ответить ровно 501 в формате Problem. Новая операция контракта без хендлера — падение.
func TestNoStubOperations(t *testing.T) {
	t.Parallel()
	// действия geo и identity «вдвоём» — как в сборке admin-api (Task 13; I-2 Task 17): без них страны и сброс 2FA
	// отвечали бы 501; players — настоящий хендлер (план players, Task 6); pitches — подделка сервиса с действием
	// pitches.merge в реестре (план pitches, Task 10); teams — нулевой хендлер (501, списки pendingTeams1/2)
	e := newIdentityStaffEnv(t)
	owner := e.firstLogin("olga.v@wf.example", string(perm.Owner))
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	pending := slices.Concat(pendingTeams1, pendingTeams2)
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
						t.Errorf("%s: в pendingTeams1 или pendingTeams2, а ответ %d %s — реализована? убрать из списка", id, rec.Code, body)
					}
					return
				case stub:
					t.Errorf("%s: заглушка вне pendingTeams1 и pendingTeams2 — %d %s", id, rec.Code, body)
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

// Срок временных списков teams (план teams 1, R1): (а) каждое имя pendingTeams1 и pendingTeams2 есть в контракте; (б) у
// операции тег teams; (в) список ⊆ своего замороженного множества; (г) списки не пересекаются; (д) замороженные
// множества по алфавиту, их SHA-256 = константы, их имена есть в контракте. Проба на подставных списках ловит каждое
// нарушение — страж не вакуумен и после опустошения списков.
func TestPendingTeamsExpire(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	lists := []teamsPending{
		{"pendingTeams1", pendingTeams1, pendingTeams1AtFreeze},
		{"pendingTeams2", pendingTeams2, pendingTeams2AtFreeze},
	}
	for _, v := range teamsPendingViolations(spec, lists...) {
		t.Error(v)
	}
	ids := map[string]bool{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			ids[opID(op)] = true
		}
	}
	for _, c := range []struct {
		name, sha string
		frozen    []string
	}{
		{"pendingTeams1AtFreeze", pendingTeams1AtFreezeSHA256, pendingTeams1AtFreeze},
		{"pendingTeams2AtFreeze", pendingTeams2AtFreezeSHA256, pendingTeams2AtFreeze},
	} {
		if !slices.IsSorted(c.frozen) {
			t.Errorf("%s: не по алфавиту", c.name)
		}
		sum := sha256.Sum256([]byte(strings.Join(c.frozen, "\n")))
		if got := hex.EncodeToString(sum[:]); got != c.sha {
			t.Errorf("%s изменён (SHA-256 %s): замороженное множество правится только через контроллера плана teams "+
				"вместе с константой SHA-256 (план teams 1, R1)", c.name, got)
		}
		for _, id := range c.frozen {
			if !ids[id] {
				t.Errorf("%s: %s — нет в контракте", c.name, id)
			}
		}
	}
	// проба: нет в контракте, чужой тег, вне замороженного множества, имя в обоих списках — каждое ловится
	got := teamsPendingViolations(spec,
		teamsPending{"a", []string{"getNothing", "listGeoCities", "listTeams", "getTeam"}, []string{"listGeoCities", "listTeams", "getTeam"}},
		teamsPending{"b", []string{"getTeam"}, []string{"getTeam"}})
	want := []string{
		"a: getNothing — нет в замороженном множестве",
		"a: getNothing — нет в контракте",
		"a: listGeoCities — тег [geo], а в списках teams бывают только операции teams",
		"getTeam — в двух списках (a, b)",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("проба стража:\n%v\nждали:\n%v", got, want)
	}
}

// teamsPending — временный список заглушек teams и его замороженное множество.
type teamsPending struct {
	name        string
	ops, frozen []string
}

// teamsPendingViolations — нарушения срока списков заглушек teams по алфавиту.
func teamsPendingViolations(spec *openapi3.T, lists ...teamsPending) []string {
	tags := map[string][]string{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			tags[opID(op)] = op.Tags
		}
	}
	var out []string
	owner := map[string]string{}
	for _, l := range lists {
		for _, id := range l.ops {
			tag, ok := tags[id]
			switch {
			case !ok:
				out = append(out, l.name+": "+id+" — нет в контракте")
			case !slices.Equal(tag, []string{"teams"}):
				out = append(out, l.name+": "+id+" — тег ["+strings.Join(tag, ",")+"], а в списках teams бывают только операции teams")
			}
			if !slices.Contains(l.frozen, id) {
				out = append(out, l.name+": "+id+" — нет в замороженном множестве")
			}
			if prev, ok := owner[id]; ok && prev != l.name {
				out = append(out, id+" — в двух списках ("+prev+", "+l.name+")")
			}
			owner[id] = l.name
		}
	}
	slices.Sort(out)
	return out
}
