package public_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"wf/backend/internal/httpapi/public/oapi"
)

// pendingMatches — операции тега matches, которые есть в контракте, но ещё не исполняются (501 http.not_implemented;
// план matches 1, R2). Реализовала задача операцию — убрать её отсюда (TestNoStubOperations: «убрать из списка»). Этап 1
// снимает Task 11б, остаются операции планов 2 и 3; файл удаляет последняя задача плана 3.
var pendingMatches = slices.Concat(pendingMatches1, pendingMatches2, pendingMatches3)

var (
	pendingMatches1 = []string{"listCityMatches", "listMyMatches", "createMatch", "getMatchBySlug", "getMatch", "updateMatch",
		"deleteMatchDraft", "getPitchBusy", "publishMatch", "confirmMatch", "cancelMatch", "joinMatch", "leaveMatch",
		"acceptMatchOffer", "declineMatchOffer", "changeMyMatchSlot", "updateMyMatchMarks", "listMatchQueue",
		"listMatchRequests", "approveMatchRequest", "rejectMatchRequest", "addMatchParticipant", "moveMatchParticipant",
		"removeMatchParticipant"}
	pendingMatches2 = []string{"rescheduleMatch", "answerMatchReschedule", "inviteToMatch", "inviteTeamToMatch",
		"listMatchInvites", "revokeMatchInvite", "acceptMatchInvite", "declineMatchInvite", "getMatchGoalkeepers",
		"setMatchGoalkeepers"}
	pendingMatches3 = []string{"listCityChallenges", "listMyTeamChallenges", "createMatchChallenge", "cancelMatchChallenge",
		"acceptMatchChallenge", "declineMatchChallenge", "respondToChallenge", "withdrawChallengeResponse",
		"listChallengeResponses", "chooseChallengeResponse", "leaveAsAwayTeam"}
)

// pendingMatchesAtFreeze — замороженное множество: все операции matches контракта Task 1а, по алфавиту. Уменьшается только
// pendingMatches, его подмножество: новая операция или чужая в список не спрячется.
var pendingMatchesAtFreeze = []string{
	"acceptMatchChallenge", "acceptMatchInvite", "acceptMatchOffer", "addMatchParticipant", "answerMatchReschedule",
	"approveMatchRequest", "cancelMatch", "cancelMatchChallenge", "changeMyMatchSlot", "chooseChallengeResponse",
	"confirmMatch", "createMatch", "createMatchChallenge", "declineMatchChallenge", "declineMatchInvite",
	"declineMatchOffer", "deleteMatchDraft", "getMatch", "getMatchBySlug", "getMatchGoalkeepers", "getPitchBusy",
	"inviteTeamToMatch", "inviteToMatch", "joinMatch", "leaveAsAwayTeam", "leaveMatch", "listChallengeResponses",
	"listCityChallenges", "listCityMatches", "listMatchInvites", "listMatchQueue", "listMatchRequests", "listMyMatches",
	"listMyTeamChallenges", "moveMatchParticipant", "publishMatch", "rejectMatchRequest", "removeMatchParticipant",
	"rescheduleMatch", "respondToChallenge", "revokeMatchInvite", "setMatchGoalkeepers", "updateMatch",
	"updateMyMatchMarks", "withdrawChallengeResponse",
}

// pendingMatchesAtFreezeSHA256 — SHA-256 pendingMatchesAtFreeze; меняет только контроллер плана matches.
const pendingMatchesAtFreezeSHA256 = "00c4bb117dbb882185f19d7d42acc5888b686992615c0eddb7be19a8c05e0db6"

// matchesNotBuilt — пометка в описании операции планов 2 и 3: клиент видит её в Swagger.
const matchesNotBuilt = "Ещё не построено"

// Срок временного списка: каждое имя есть в контракте, тег — matches, список ⊆ замороженного множества, множество не
// меняли; операция matches с пометкой «Ещё не построено» обязана быть в списке — построили, а пометка осталась, тест падает. И обратно: операция планов 2 и 3 обязана нести пометку,
// иначе Swagger обещает работающую операцию, а клиент получает 501.
func TestPendingMatchesExpire(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	later := slices.Concat(pendingMatches2, pendingMatches3)
	for _, v := range pendingMatchesViolations(spec, pendingMatches, later, pendingMatchesAtFreeze) {
		t.Error(v)
	}
	if !slices.IsSorted(pendingMatchesAtFreeze) {
		t.Error("pendingMatchesAtFreeze: не по алфавиту")
	}
	if got := frozenSHA256(pendingMatchesAtFreeze); got != pendingMatchesAtFreezeSHA256 {
		t.Errorf("pendingMatchesAtFreeze изменён (SHA-256 %s): замороженное множество правится только через контроллера плана "+
			"matches вместе с pendingMatchesAtFreezeSHA256", got)
	}
	ids := opsIDs(spec)
	for _, id := range pendingMatchesAtFreeze {
		if !slices.Contains(ids, id) {
			t.Errorf("pendingMatchesAtFreeze: %s — нет в контракте", id)
		}
	}
	// проба: нет в контракте, чужой тег, вне множества, построенная операция с пометкой, непостроенная без неё
	built := slices.DeleteFunc(slices.Clone(pendingMatchesAtFreeze), func(id string) bool { return id == "rescheduleMatch" })
	got := pendingMatchesViolations(spec, append(built, "getNothing", "listCities"), []string{"inviteToMatch", "getMatch"},
		append(slices.Clone(built), "listCities"))
	want := []string{
		"getMatch: план 2 или 3, а в описании нет «Ещё не построено»",
		"pendingMatches: getNothing — нет в pendingMatchesAtFreeze",
		"pendingMatches: getNothing — нет в контракте",
		"pendingMatches: listCities — тег [geo], а не matches",
		"rescheduleMatch: в описании «Ещё не построено», а в pendingMatches нет",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("проба стража:\n%v\nждали:\n%v", got, want)
	}
}

// pendingMatchesViolations — нарушения срока списка по алфавиту; later — операции планов 2 и 3.
func pendingMatchesViolations(spec *openapi3.T, pending, later, frozen []string) []string {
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
		case !slices.Equal(op.Tags, []string{"matches"}):
			out = append(out, "pendingMatches: "+id+" — тег ["+strings.Join(op.Tags, ",")+"], а не matches")
		}
		if !slices.Contains(frozen, id) {
			out = append(out, "pendingMatches: "+id+" — нет в pendingMatchesAtFreeze")
		}
	}
	for id, op := range ops {
		if slices.Equal(op.Tags, []string{"matches"}) && strings.Contains(op.Description, matchesNotBuilt) &&
			!slices.Contains(pending, id) {
			out = append(out, id+": в описании «"+matchesNotBuilt+"», а в pendingMatches нет")
		}
	}
	for _, id := range later {
		if op, ok := ops[id]; ok && !strings.Contains(op.Description, matchesNotBuilt) {
			out = append(out, id+": план 2 или 3, а в описании нет «"+matchesNotBuilt+"»")
		}
	}
	slices.Sort(out)
	return out
}
