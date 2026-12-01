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

// pendingPlayers — операции players контракта admin, которые собранный сервер ещё не исполняет: нулевой
// playersadmin.Handler отвечает 501 http.not_implemented (план players, Task 1: контракт до кода). Единственное
// исключение из строгого «ни одной 501» TestNoStubOperations admin. Реализовала задача операцию — убрать её отсюда;
// Task 6 плана players опустошает список и удаляет его вместе с pendingPlayersAtStart, хэшем и
// TestPendingPlayersExpire — admin снова строгий.
var pendingPlayers = []string{"findPlayerByNickname", "getPlayerProfileAdmin", "clearPlayerProfileFields"}

// pendingPlayersAtStartSHA256 — SHA-256 pendingPlayersAtStart (TestPendingPlayersExpire).
const pendingPlayersAtStartSHA256 = "0466c55a714dcb33a9900eaad76a71da135947f5ef6acd2162f6a4e8aa47c5c5"

// pendingPlayersAtStart — исходное множество заглушек players admin (Task 1): не меняется — его SHA-256 сверяется с
// константой; уменьшается только pendingPlayers, его подмножество («список только убывает»).
var pendingPlayersAtStart = []string{
	// по алфавиту (TestPendingPlayersExpire)
	"clearPlayerProfileFields", "findPlayerByNickname", "getPlayerProfileAdmin",
}

// Срок временного списка players: (а) каждое имя pendingPlayers есть в контракте; (б) у операции тег players;
// (в) список ⊆ pendingPlayersAtStart, без повторов; (г) pendingPlayersAtStart по алфавиту и его SHA-256 = константа.
// Проба на подставных списках держит проверку не вакуумной и после опустошения списка.
func TestPendingPlayersExpire(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range pendingPlayersViolations(spec, pendingPlayers, pendingPlayersAtStart) {
		t.Error(v)
	}
	if !slices.IsSorted(pendingPlayersAtStart) {
		t.Error("pendingPlayersAtStart: не по алфавиту")
	}
	sum := sha256.Sum256([]byte(strings.Join(pendingPlayersAtStart, "\n")))
	if got := hex.EncodeToString(sum[:]); got != pendingPlayersAtStartSHA256 {
		t.Errorf("pendingPlayersAtStart изменён (SHA-256 %s): исходное множество заглушек players не растёт — "+
			"реализованную операцию убирают из pendingPlayers, а не добавляют сюда", got)
	}
	// проба: операции нет в контракте, чужой тег, вне исходного множества, повтор — каждое ловится
	got := pendingPlayersViolations(spec, []string{"getNothing", "getStaffMe", "getPlayerProfileAdmin",
		"getPlayerProfileAdmin"}, []string{"getStaffMe", "getPlayerProfileAdmin"})
	want := []string{
		"pendingPlayers: getNothing — нет в pendingPlayersAtStart",
		"pendingPlayers: getNothing — нет в контракте",
		"pendingPlayers: getPlayerProfileAdmin — повтор",
		"pendingPlayers: getStaffMe — тег [staff], а в списке только players",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("проба стража:\n%v\nждали:\n%v", got, want)
	}
}

// pendingPlayersViolations — нарушения срока списка заглушек players по алфавиту.
func pendingPlayersViolations(spec *openapi3.T, pending, start []string) []string {
	tags := map[string][]string{}
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			tags[opID(op)] = op.Tags
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, id := range pending {
		if seen[id] {
			out = append(out, "pendingPlayers: "+id+" — повтор")
			continue
		}
		seen[id] = true
		tag, ok := tags[id]
		switch {
		case !ok:
			out = append(out, "pendingPlayers: "+id+" — нет в контракте")
		case !slices.Equal(tag, []string{"players"}):
			out = append(out, "pendingPlayers: "+id+" — тег ["+strings.Join(tag, ",")+"], а в списке только players")
		}
		if !slices.Contains(start, id) {
			out = append(out, "pendingPlayers: "+id+" — нет в pendingPlayersAtStart")
		}
	}
	slices.Sort(out)
	return out
}
