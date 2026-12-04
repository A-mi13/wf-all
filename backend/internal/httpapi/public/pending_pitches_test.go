package public_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/platform/httpx"
)

// pendingPitches — операции pitches публичного контракта, которые собранный сервер ещё не исполняет: нулевой
// pitcheshttp.Handler отвечает 501 http.not_implemented (план pitches, Task 1, R11: контракт до кода). Отдельно от
// замороженного pendingOps identity. Реализовала задача операцию — убрать её отсюда (TestNoStubOperations: «убрать
// из pendingPitches»); Task 7 плана pitches опустошает список и удаляет его вместе с pendingPitchesAtStart, хэшем и
// TestPendingPitchesExpire.
var pendingPitches = []string{"listCityPitches", "findNearbyPitches", "getPitch", "createPitch", "updateMyPendingPitch",
	"listMyPitches", "proposePitchEdit", "listMyPitchEditProposals", "withdrawPitchEditProposal",
	"startPitchPhotoUpload", "attachPitchPhoto", "deletePitchPhoto", "reportPitchPhoto"}

// pendingPitchesAtStartSHA256 — SHA-256 pendingPitchesAtStart (TestPendingPitchesExpire).
const pendingPitchesAtStartSHA256 = "f2ad8843586de541d8ae4c3ba37207f3c2b91a2cb94ac0283a0b40c1d46872fd"

// pendingPitchesAtStart — исходное множество заглушек pitches (Task 1): не меняется — его SHA-256 сверяется с
// константой; уменьшается только pendingPitches, его подмножество, поэтому новая операция без хендлера или операция
// другого модуля в список не прячется («список только убывает»).
var pendingPitchesAtStart = []string{
	// по алфавиту (TestPendingPitchesExpire)
	"attachPitchPhoto", "createPitch", "deletePitchPhoto", "findNearbyPitches", "getPitch", "listCityPitches",
	"listMyPitchEditProposals", "listMyPitches", "proposePitchEdit", "reportPitchPhoto", "startPitchPhotoUpload",
	"updateMyPendingPitch", "withdrawPitchEditProposal",
}

// Срок временного списка pitches: (а) каждое имя pendingPitches есть в контракте; (б) у операции тег pitches;
// (в) список ⊆ pendingPitchesAtStart, без повторов; (г) pendingPitchesAtStart по алфавиту и его SHA-256 = константа.
// Проба на подставных списках держит проверку не вакуумной и после опустошения списка.
func TestPendingPitchesExpire(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range pendingPitchesViolations(spec, pendingPitches, pendingPitchesAtStart) {
		t.Error(v)
	}
	if !slices.IsSorted(pendingPitchesAtStart) {
		t.Error("pendingPitchesAtStart: не по алфавиту")
	}
	if got := frozenSHA256(pendingPitchesAtStart); got != pendingPitchesAtStartSHA256 {
		t.Errorf("pendingPitchesAtStart изменён (SHA-256 %s): исходное множество заглушек pitches не растёт — "+
			"реализованную операцию убирают из pendingPitches, а не добавляют сюда", got)
	}
	// проба: операции нет в контракте, чужой тег, вне исходного множества, повтор — каждое ловится
	got := pendingPitchesViolations(spec, []string{"getNothing", "listCities", "getPitch", "getPitch"},
		[]string{"listCities", "getPitch"})
	want := []string{
		"pendingPitches: getNothing — нет в pendingPitchesAtStart",
		"pendingPitches: getNothing — нет в контракте",
		"pendingPitches: getPitch — повтор",
		"pendingPitches: listCities — тег [geo], а в списке только pitches",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("проба стража:\n%v\nждали:\n%v", got, want)
	}
}

// pendingPitchesViolations — нарушения срока списка заглушек pitches по алфавиту.
func pendingPitchesViolations(spec *openapi3.T, pending, start []string) []string {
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
			out = append(out, "pendingPitches: "+id+" — повтор")
			continue
		}
		seen[id] = true
		tag, ok := tags[id]
		switch {
		case !ok:
			out = append(out, "pendingPitches: "+id+" — нет в контракте")
		case !slices.Equal(tag, []string{"pitches"}):
			out = append(out, "pendingPitches: "+id+" — тег ["+strings.Join(tag, ",")+"], а в списке только pitches")
		}
		if !slices.Contains(start, id) {
			out = append(out, "pendingPitches: "+id+" — нет в pendingPitchesAtStart")
		}
	}
	slices.Sort(out)
	return out
}

// Ловушка путей (бриф Task 1): литеральный сегмент рядом с параметром-uuid — роутер контракта (по нему работают
// валидатор, права и лимиты) отдаёт запрос своей операции, а не соседней с {param} (прецедент /v1/cities/nearest).
func TestPitchesStaticPathsRouted(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	routes, err := httpx.Routes(spec)
	if err != nil {
		t.Fatal(err)
	}
	const pitch = "/v1/pitches/0193b2d4-6a1e-7c3f-9b2d-4e5f6a7b8c91"
	for _, c := range []struct{ method, path, op string }{
		{http.MethodGet, "/v1/pitches/nearby?city_id=3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47&lat=45.04&lon=41.96", "findNearbyPitches"},
		{http.MethodGet, pitch, "getPitch"},
		{http.MethodPost, pitch + "/photos/uploads", "startPitchPhotoUpload"},
		{http.MethodPost, pitch + "/photos", "attachPitchPhoto"},
		{http.MethodDelete, pitch + "/photos/019a8f2e-4c1d-7b3a-9e21-5f0c8d7a6b42", "deletePitchPhoto"},
		{http.MethodPost, pitch + "/photos/019a8f2e-4c1d-7b3a-9e21-5f0c8d7a6b42/reports", "reportPitchPhoto"},
	} {
		var got string
		routes(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if rt, ok := httpx.RouteFrom(r.Context()); ok {
				got = rt.Operation().OperationID
			}
		})).ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(context.Background(), c.method, c.path, nil))
		if !strings.EqualFold(got, c.op) {
			t.Errorf("%s %s: операция %q, ждали %s", c.method, c.path, got, c.op)
		}
	}
}
