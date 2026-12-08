package admin_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/platform/httpx"
)

// pendingPitches — операции pitches контракта admin, которые собранный сервер ещё не исполняет: нулевой
// pitchesadmin.Handler отвечает 501 http.not_implemented (план pitches, Task 1, R11: контракт до кода). Единственное
// исключение из строгого «ни одной 501» TestNoStubOperations admin. Реализовала задача операцию — убрать её отсюда;
// Task 8 и 9 плана pitches убирают свои имена, Task 10 удаляет список вместе с pendingPitchesAtStart, хэшем и
// TestPendingPitchesExpire — admin снова строгий.
// Task 8 убрал чтения: listPitchQueue, searchPitchesAdmin, getPitchAdmin, getPitchEditProposalAdmin,
// listPitchPhotoReports. Task 9 убрал решения: publishPitch, rejectPitch, updatePitchAdmin, closePitch,
// acceptPitchEditProposal, rejectPitchEditProposal, takeDownPitchPhoto, reviewPitchPhotos, dismissPitchPhotoReports.
var pendingPitches = []string{"mergePitch"}

// pendingPitchesAtStartSHA256 — SHA-256 pendingPitchesAtStart (TestPendingPitchesExpire).
const pendingPitchesAtStartSHA256 = "68e55a5b43400e31b82dea6da5db14cb2145ad88a7bfa1564dcbbdfa17c9e684"

// pendingPitchesAtStart — исходное множество заглушек pitches admin (Task 1): не меняется — его SHA-256 сверяется с
// константой; уменьшается только pendingPitches, его подмножество («список только убывает»).
var pendingPitchesAtStart = []string{
	// по алфавиту (TestPendingPitchesExpire)
	"acceptPitchEditProposal", "closePitch", "dismissPitchPhotoReports", "getPitchAdmin", "getPitchEditProposalAdmin",
	"listPitchPhotoReports", "listPitchQueue", "mergePitch", "publishPitch", "rejectPitch", "rejectPitchEditProposal",
	"reviewPitchPhotos", "searchPitchesAdmin", "takeDownPitchPhoto", "updatePitchAdmin",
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
	sum := sha256.Sum256([]byte(strings.Join(pendingPitchesAtStart, "\n")))
	if got := hex.EncodeToString(sum[:]); got != pendingPitchesAtStartSHA256 {
		t.Errorf("pendingPitchesAtStart изменён (SHA-256 %s): исходное множество заглушек pitches не растёт — "+
			"реализованную операцию убирают из pendingPitches, а не добавляют сюда", got)
	}
	// проба: операции нет в контракте, чужой тег, вне исходного множества, повтор — каждое ловится
	got := pendingPitchesViolations(spec, []string{"getNothing", "getStaffMe", "getPitchAdmin", "getPitchAdmin"},
		[]string{"getStaffMe", "getPitchAdmin"})
	want := []string{
		"pendingPitches: getNothing — нет в pendingPitchesAtStart",
		"pendingPitches: getNothing — нет в контракте",
		"pendingPitches: getPitchAdmin — повтор",
		"pendingPitches: getStaffMe — тег [staff], а в списке только pitches",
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
// валидатор, права и лимиты) отдаёт запрос своей операции, а не соседней с {param}.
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
	const photo = pitch + "/photos/019a8f2e-4c1d-7b3a-9e21-5f0c8d7a6b42"
	for _, c := range []struct{ method, path, op string }{
		{http.MethodGet, "/v1/pitches/queue?limit=100", "listPitchQueue"},
		{http.MethodGet, "/v1/pitches?city_id=3f2c8e1a-9b4d-4c7e-a6f1-2d8b5e0c9a47", "searchPitchesAdmin"},
		{http.MethodGet, pitch, "getPitchAdmin"},
		{http.MethodPost, pitch + "/photos/review", "reviewPitchPhotos"},
		{http.MethodPost, photo + "/take-down", "takeDownPitchPhoto"},
		{http.MethodGet, photo + "/reports", "listPitchPhotoReports"},
		{http.MethodPost, photo + "/reports/dismiss", "dismissPitchPhotoReports"},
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
