package public_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"wf/backend/internal/httpapi/public/oapi"
)

// pendingPlayers — операции players публичного контракта, которые собранный сервер ещё не исполняет: нулевой
// playershttp.Handler отвечает 501 http.not_implemented (план players, Task 1: контракт до кода). Отдельно от
// замороженного pendingOps identity (его множество и хэш не трогаем). Реализовала задача операцию — убрать её отсюда
// (TestNoStubOperations: «убрать из pendingPlayers»); Task 5 плана players опустошает список, после неё список,
// pendingPlayersAtStart, хэш и TestPendingPlayersExpire удаляются.
var pendingPlayers = []string{"getMyPlayerProfile", "updateMyPlayerProfile", "setMyPlayerVisibility", "getPlayerCard",
	"getPublicPlayerCard"}

// pendingPlayersAtStartSHA256 — SHA-256 pendingPlayersAtStart (TestPendingPlayersExpire).
const pendingPlayersAtStartSHA256 = "859cc983a7f2c277e4287a6ba456653540a7587125f922fc850fde9d70c079a7"

// pendingPlayersAtStart — исходное множество заглушек players (Task 1): не меняется — его SHA-256 сверяется с
// константой; уменьшается только pendingPlayers, его подмножество, поэтому новая операция без хендлера или операция
// другого модуля в список не прячется («список только убывает»).
var pendingPlayersAtStart = []string{
	// по алфавиту (TestPendingPlayersExpire)
	"getMyPlayerProfile", "getPlayerCard", "getPublicPlayerCard", "setMyPlayerVisibility", "updateMyPlayerProfile",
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
	if got := frozenSHA256(pendingPlayersAtStart); got != pendingPlayersAtStartSHA256 {
		t.Errorf("pendingPlayersAtStart изменён (SHA-256 %s): исходное множество заглушек players не растёт — "+
			"реализованную операцию убирают из pendingPlayers, а не добавляют сюда", got)
	}
	// проба: операции нет в контракте, чужой тег, вне исходного множества, повтор — каждое ловится
	got := pendingPlayersViolations(spec, []string{"getNothing", "listCities", "getPlayerCard", "getPlayerCard"},
		[]string{"listCities", "getPlayerCard"})
	want := []string{
		"pendingPlayers: getNothing — нет в pendingPlayersAtStart",
		"pendingPlayers: getNothing — нет в контракте",
		"pendingPlayers: getPlayerCard — повтор",
		"pendingPlayers: listCities — тег [geo], а в списке только players",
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
