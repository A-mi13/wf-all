package admin_test

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"wf/backend/internal/httpapi/admin/oapi"
)

// pendingMatches — операции плана matches 1, которые есть в контракте admin, но ещё не исполняются (501
// http.not_implemented): тег matches и счётчики меню getMenuCounts (тег platform, R27). Снимает Task 12 — и удаляет файл.
var pendingMatches = []string{"listMatches", "getMatch", "cancelMatch", "getMenuCounts"}

// pendingMatchesAtFreeze — замороженное множество по алфавиту: уменьшается только pendingMatches, его подмножество.
var pendingMatchesAtFreeze = []string{"cancelMatch", "getMatch", "getMenuCounts", "listMatches"}

// pendingMatchesAtFreezeSHA256 — SHA-256 pendingMatchesAtFreeze; меняет только контроллер плана matches.
const pendingMatchesAtFreezeSHA256 = "fc7f0cf3293bcf6859c827e19aee0883c18200d89e6abbe207cd14c7cda05da8"

// matchesNotBuilt — пометка в описании операции, до которой план ещё не дошёл (в admin таких сейчас нет).
const matchesNotBuilt = "Ещё не построено"

// Срок временного списка — как TestPendingMatchesExpire в httpapi/public: каждое имя есть в контракте и принадлежит плану
// matches, список ⊆ замороженного множества, множество не меняли; операция matches с пометкой «Ещё не построено» — в
// списке.
func TestPendingMatchesExpire(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range pendingMatchesViolations(spec, pendingMatches, pendingMatchesAtFreeze) {
		t.Error(v)
	}
	if !slices.IsSorted(pendingMatchesAtFreeze) {
		t.Error("pendingMatchesAtFreeze: не по алфавиту")
	}
	if got := frozenSHA256(pendingMatchesAtFreeze); got != pendingMatchesAtFreezeSHA256 {
		t.Errorf("pendingMatchesAtFreeze изменён (SHA-256 %s): замороженное множество правится только через контроллера плана "+
			"matches вместе с pendingMatchesAtFreezeSHA256", got)
	}
	for _, id := range pendingMatchesAtFreeze {
		operation(t, spec, id) // нет в контракте — падение
	}
	// проба: нет в контракте, чужой тег (и у platform — всё, кроме счётчиков), вне множества, построенная с пометкой
	marked := operation(t, spec, "listMatches")
	plain := marked.Description
	marked.Description = matchesNotBuilt + ": 501. " + plain
	got := pendingMatchesViolations(spec, []string{"getNothing", "getTeam", "listAudit", "getMenuCounts"},
		[]string{"getMenuCounts", "getTeam", "listAudit"})
	marked.Description = plain
	want := []string{
		"listMatches: в описании «Ещё не построено», а в pendingMatches нет",
		"pendingMatches: getNothing — нет в pendingMatchesAtFreeze",
		"pendingMatches: getNothing — нет в контракте",
		"pendingMatches: getTeam — тег [teams], а не matches",
		"pendingMatches: listAudit — тег [platform], а не matches",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("проба стража:\n%v\nждали:\n%v", got, want)
	}
}

// ofMatchesPlan — операция плана matches: тег matches или счётчики меню (R27).
func ofMatchesPlan(id string, op *openapi3.Operation) bool {
	return slices.Equal(op.Tags, []string{"matches"}) || id == "getMenuCounts"
}

// pendingMatchesViolations — нарушения срока списка по алфавиту.
func pendingMatchesViolations(spec *openapi3.T, pending, frozen []string) []string {
	ops := map[string]*openapi3.Operation{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			ops[opID(op)] = op
		}
	}
	var out []string
	for _, id := range pending {
		op, ok := ops[id]
		switch {
		case !ok:
			out = append(out, "pendingMatches: "+id+" — нет в контракте")
		case !ofMatchesPlan(id, op):
			out = append(out, "pendingMatches: "+id+" — тег ["+strings.Join(op.Tags, ",")+"], а не matches")
		}
		if !slices.Contains(frozen, id) {
			out = append(out, "pendingMatches: "+id+" — нет в pendingMatchesAtFreeze")
		}
	}
	for id, op := range ops {
		if ofMatchesPlan(id, op) && strings.Contains(op.Description, matchesNotBuilt) && !slices.Contains(pending, id) {
			out = append(out, id+": в описании «"+matchesNotBuilt+"», а в pendingMatches нет")
		}
	}
	slices.Sort(out)
	return out
}

// frozenSHA256 — SHA-256 списка операций (строки через \n).
func frozenSHA256(ids []string) string {
	sum := sha256.Sum256([]byte(strings.Join(ids, "\n")))
	return hex.EncodeToString(sum[:])
}
