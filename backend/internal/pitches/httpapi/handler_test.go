package httpapi_test

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/pitches"
	pitcheshttp "wf/backend/internal/pitches/httpapi"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/rawbody"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
)

// Ручки без конвейера (сквозные тесты — cmd/api/pitches_test.go): нулевой Handler, проверка точки до сценария, форма
// changes предложения (null очистки), звено сырого тела не подключено.

// fakeService — сервис-подделка: запоминает вызовы, предложения отдаёт proposal.
type fakeService struct {
	pitches.Service
	calls    []string
	proposal pitches.Proposal
}

func (f *fakeService) Nearby(context.Context, *auth.Principal, uuid.UUID, domain.Point, string) ([]pitches.NearbyPitch, error) {
	f.calls = append(f.calls, "Nearby")
	return nil, nil
}

func (f *fakeService) UpdatePending(context.Context, *auth.Principal, uuid.UUID, domain.Patch, string) (pitches.Pitch, error) {
	f.calls = append(f.calls, "UpdatePending")
	return pitches.Pitch{}, nil
}

func (f *fakeService) WithdrawProposal(context.Context, uuid.UUID, uuid.UUID) (pitches.Proposal, error) {
	f.calls = append(f.calls, "WithdrawProposal")
	return f.proposal, nil
}

func (f *fakeService) ListMyProposals(context.Context, uuid.UUID, string, int) (pitches.ProposalPage, error) {
	f.calls = append(f.calls, "ListMyProposals")
	return pitches.ProposalPage{Items: []pitches.Proposal{f.proposal}}, nil
}

func withPlayer() context.Context {
	return auth.With(context.Background(), &auth.Principal{UserID: uuid.New(), SessionID: uuid.New(), Status: "active"})
}

// problemOf — Problem ошибки ручки (ошибки ручек — ProblemError: *httpx.Error и коды модуля).
func problemOf(t *testing.T, err error) httpx.Problem {
	t.Helper()
	var pe interface{ Problem() httpx.Problem }
	if !errors.As(err, &pe) {
		t.Fatalf("ошибка %v — не Problem", err)
	}
	return pe.Problem()
}

// Нулевое значение Handler — каждая операция отвечает 501 http.not_implemented, сервис не нужен.
func TestZeroHandlerNotImplemented(t *testing.T) {
	t.Parallel()
	h := reflect.ValueOf(pitcheshttp.Handler{})
	n := 0
	for i := range h.NumMethod() {
		m := h.Type().Method(i)
		if m.Type.NumIn() != 3 || m.Type.NumOut() != 2 {
			continue
		}
		n++
		out := h.Method(i).Call([]reflect.Value{reflect.ValueOf(withPlayer()), reflect.New(m.Type.In(2)).Elem()})
		err, _ := out[1].Interface().(error)
		if err == nil {
			t.Errorf("%s: без ошибки", m.Name)
			continue
		}
		if p := problemOf(t, err); p.Status != http.StatusNotImplemented || p.Code != httpx.CodeNotImplemented {
			t.Errorf("%s: %d %s", m.Name, p.Status, p.Code)
		}
	}
	if n != 13 {
		t.Fatalf("операций %d, ждали 13", n)
	}
}

// Точка «рядом» проверяется до сценария (backend-http.md: явная проверка точки до PostGIS): NaN, ±Inf и выход за
// диапазон — 400 validation.failed по полю координаты, сервис не вызывается.
func TestNearbyChecksPointBeforeService(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		lat, lon    float64
		field, rule string
	}{
		{math.NaN(), 41.9, "query.lat", "type"},
		{45, math.Inf(1), "query.lon", "type"},
		{90.000001, 41.9, "query.lat", "maximum"},
		{45, -180.5, "query.lon", "minimum"},
	} {
		f := &fakeService{}
		_, err := pitcheshttp.New(f).FindNearbyPitches(withPlayer(), oapi.FindNearbyPitchesRequestObject{
			Params: oapi.FindNearbyPitchesParams{CityId: uuid.New(), Lat: c.lat, Lon: c.lon}})
		p := problemOf(t, err)
		if p.Status != http.StatusBadRequest || p.Code != httpx.CodeValidationFailed || len(p.Errors) != 1 ||
			p.Errors[0].Field != c.field || p.Errors[0].Code != c.rule {
			t.Errorf("(%v, %v): %+v", c.lat, c.lon, p)
		}
		if len(f.calls) != 0 {
			t.Errorf("(%v, %v): сервис вызван %v", c.lat, c.lon, f.calls)
		}
	}
	// граница включительно — сценарий вызывается
	f := &fakeService{}
	if _, err := pitcheshttp.New(f).FindNearbyPitches(withPlayer(), oapi.FindNearbyPitchesRequestObject{
		Params: oapi.FindNearbyPitchesParams{CityId: uuid.New(), Lat: -90, Lon: 180}}); err != nil || len(f.calls) != 1 {
		t.Fatalf("граница: %v %v", err, f.calls)
	}
}

// changes предложения в ответе — Patch.JSON: очистка (null) остаётся ключом со значением null (сгенерированный
// PitchUpdate с omitempty потерял бы её), отсутствующие поля не появляются.
func TestProposalChangesKeepNull(t *testing.T) {
	t.Parallel()
	decided := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	f := &fakeService{proposal: pitches.Proposal{ID: uuid.New(), PitchID: uuid.New(), PitchName: "Школа №25, коробка",
		Changes: domain.Patch{Note: domain.Opt[string]{Set: true, Null: true},
			HasLighting: domain.Opt[bool]{Set: true, V: true}},
		Status: pitches.ProposalWithdrawn, CreatedAt: decided.Add(-time.Hour), DecidedAt: &decided}}
	h := pitcheshttp.New(f)
	w, err := h.WithdrawPitchEditProposal(withPlayer(), oapi.WithdrawPitchEditProposalRequestObject{ProposalId: f.proposal.ID})
	if err != nil {
		t.Fatal(err)
	}
	l, err := h.ListMyPitchEditProposals(withPlayer(), oapi.ListMyPitchEditProposalsRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	for name, visit := range map[string]func(http.ResponseWriter) error{
		"withdraw": w.VisitWithdrawPitchEditProposalResponse, "list": l.VisitListMyPitchEditProposalsResponse,
	} {
		rec := httptest.NewRecorder()
		if err := visit(rec); err != nil {
			t.Fatal(err)
		}
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, `"changes":{"has_lighting":true,"note":null}`) ||
			rec.Header().Get("Cache-Control") != "private, no-store" ||
			rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%s: %d %v %s", name, rec.Code, rec.Header(), body)
		}
	}
}

// Звено сырого тела не подключено к сборке — сбой (500), а не «ничего не прислано».
func TestUpdateWithoutRawBody(t *testing.T) {
	t.Parallel()
	f := &fakeService{}
	_, err := pitcheshttp.New(f).UpdateMyPendingPitch(withPlayer(), oapi.UpdateMyPendingPitchRequestObject{PitchId: uuid.New()})
	if !errors.Is(err, rawbody.ErrNotWired) || len(f.calls) != 0 {
		t.Fatalf("%v %v", err, f.calls)
	}
}
