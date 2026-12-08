package public_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	pitcheshttp "wf/backend/internal/pitches/httpapi"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
)

// Ручки pitches на сборке public (план pitches, Task 7). Сквозные тесты с настоящим сервисом pitches и media —
// cmd/api/pitches_test.go (TestPitchesHTTP*, TestPitchesNoStore, TestPitchesSame404, TestPitchesRateLimitClasses,
// TestPitchesNoneStorage): сборке сервера archtest не даёт импортировать media/intx и pitchestest, без которых
// pitches.New не собрать. Здесь — маршруты контракта и подделка сервиса для стража «без заглушек».

// nostubPitches — сервис pitches для TestNoStubOperations: каждая операция отвечает «нет» своего ресурса (404) — то,
// что ответил бы настоящий сервис на id из opsBase; точка и тело правки — псевдонимы корня pitches.Point и
// pitches.Patch. Все 13 операций на настоящем сервисе — TestPitchesNoStore (cmd/api).
type nostubPitches struct{ pitches.Service }

func (nostubPitches) Nearby(context.Context, *auth.Principal, uuid.UUID, pitches.Point, string) ([]pitches.NearbyPitch, error) {
	return nil, pitches.ErrCityNotFound
}

func (nostubPitches) UpdatePending(context.Context, *auth.Principal, uuid.UUID, pitches.Patch, string) (pitches.Pitch, error) {
	return pitches.Pitch{}, pitches.ErrNotFound
}

func (nostubPitches) ProposeEdit(context.Context, *auth.Principal, uuid.UUID, pitches.Patch) (pitches.Proposal, error) {
	return pitches.Proposal{}, pitches.ErrNotFound
}

// Подделка переопределяет все 13 операций: ни одна не доходит до встроенного nil-интерфейса (паника — 500 recover,
// неотличимая от сбоя конвейера; ревью T7 m3).
func TestNostubPitchesNoPanic(t *testing.T) {
	t.Parallel()
	ctx, p, id := context.Background(), &auth.Principal{UserID: uuid.New()}, uuid.New()
	var s pitches.Service = nostubPitches{}
	_, e1 := s.Nearby(ctx, p, id, pitches.Point{Lat: 45, Lon: 41.9}, "")
	_, e2 := s.UpdatePending(ctx, p, id, pitches.Patch{}, "")
	_, e3 := s.ProposeEdit(ctx, p, id, pitches.Patch{})
	if !errors.Is(e1, pitches.ErrCityNotFound) || !errors.Is(e2, pitches.ErrNotFound) || !errors.Is(e3, pitches.ErrNotFound) {
		t.Fatalf("ответы подделки: %v %v %v", e1, e2, e3)
	}
}

func (nostubPitches) Create(context.Context, *auth.Principal, pitches.CreateInput, string) (pitches.Pitch, error) {
	return pitches.Pitch{}, pitches.ErrCityNotFoundBody
}

func (nostubPitches) Get(context.Context, *auth.Principal, uuid.UUID, string) (pitches.Pitch, error) {
	return pitches.Pitch{}, pitches.ErrNotFound
}

func (nostubPitches) ListCity(context.Context, *auth.Principal, uuid.UUID, pitches.ListFilter, string) (pitches.SummaryPage, error) {
	return pitches.SummaryPage{}, pitches.ErrCityNotFound
}

func (nostubPitches) ListMine(context.Context, uuid.UUID, string, int, string) (pitches.SummaryPage, error) {
	return pitches.SummaryPage{Items: []pitches.PitchSummary{}}, nil
}

func (nostubPitches) WithdrawProposal(context.Context, uuid.UUID, uuid.UUID) (pitches.Proposal, error) {
	return pitches.Proposal{}, pitches.ErrProposalNotFound
}

func (nostubPitches) ListMyProposals(context.Context, uuid.UUID, string, int) (pitches.ProposalPage, error) {
	return pitches.ProposalPage{Items: []pitches.Proposal{}}, nil
}

func (nostubPitches) StartPhotoUpload(context.Context, *auth.Principal, uuid.UUID, media.Declared) (media.Ticket, error) {
	return media.Ticket{}, pitches.ErrNotFound
}

func (nostubPitches) AttachPhoto(context.Context, *auth.Principal, uuid.UUID, uuid.UUID, string) (pitches.Pitch, error) {
	return pitches.Pitch{}, pitches.ErrNotFound
}

func (nostubPitches) DeletePhoto(context.Context, *auth.Principal, uuid.UUID, uuid.UUID, string) (pitches.Pitch, error) {
	return pitches.Pitch{}, pitches.ErrPhotoNotFound
}

func (nostubPitches) ReportPhoto(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, pitches.ReportInput) error {
	return pitches.ErrNotFound
}

// nostubPitchesHandler — ручки pitches сборки testOptions.
var nostubPitchesHandler = pitcheshttp.New(nostubPitches{})

// Ловушка путей (бриф Task 1): литеральный сегмент рядом с параметром-uuid — роутер контракта (по нему работают
// валидатор, права и лимиты) отдаёт запрос своей операции, а не соседней с {param} (прецедент /v1/cities/nearest).
// Сквозной ответ /v1/pitches/nearby по схеме NearbyPitchList (chi тоже не отдаёт его getPitch) — TestPitchesHTTPLists
// в cmd/api.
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
