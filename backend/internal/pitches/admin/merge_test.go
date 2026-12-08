package admin_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/pitches"
	pitchesadmin "wf/backend/internal/pitches/admin"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
)

// TestMergePitchHandler — mergePitch на настоящем сервисе (Task 10): 202 ApprovalAccepted (действие pitches.merge,
// pending, payload без названий) с Cache-Control private, no-store; тело доходит до сервиса (reason_code, comment).
func TestMergePitchHandler(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	by, err := pitchestest.SeedUser(ctx, e.owner, "mh_author")
	if err != nil {
		t.Fatal(err)
	}
	src, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: e.city, By: by, Name: "Школа №25",
		Status: "published", Lat: 45.0, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	into, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: e.city, By: by, Name: "Основное",
		Status: "published", Lat: 45.001, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	reason := oapi.PitchMergeOther
	comment := "Одна коробка"
	resp, err := e.h.MergePitch(auth.WithStaff(ctx, staffAs(perm.Admin)), oapi.MergePitchRequestObject{PitchId: src,
		Body: &oapi.PitchMergeRequest{IntoPitchId: into, SourceVersion: 1, TargetVersion: 1, Confirm: "школа №25",
			ReasonCode: &reason, Comment: &comment}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := resp.VisitMergePitchResponse(rec); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	if rec.Code != http.StatusAccepted || !strings.Contains(body, `"action":"pitches.merge"`) ||
		!strings.Contains(body, `"status":"pending"`) || !strings.Contains(body, `"reason_code":"other"`) ||
		!strings.Contains(body, `"comment":"Одна коробка"`) || strings.Contains(body, "Школа") ||
		rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("merge: %d %s %v", rec.Code, body, rec.Header())
	}
	// ошибка сценария — код контракта как есть
	_, err = e.h.MergePitch(auth.WithStaff(ctx, staffAs(perm.Admin)), oapi.MergePitchRequestObject{PitchId: src,
		Body: &oapi.PitchMergeRequest{IntoPitchId: into, SourceVersion: 1, TargetVersion: 1, Confirm: "Другое"}})
	if pe, ok := errors.AsType[httpx.ProblemError](err); !ok || pe.Problem().Code != pitches.CodeConfirmMismatch {
		t.Fatalf("confirm: %v", err)
	}
}

// Нулевой хендлер и собранный без RegisterApprovals — 501; собранный без сотрудника в ctx — 401 до сервиса;
// RegisterApprovals у нулевого ничего не регистрирует.
func TestMergePitchZeroAndAnonymous(t *testing.T) {
	t.Parallel()
	registered := pitchesadmin.New(mergeStub{})
	reg := approvals.NewRegistry()
	registered.RegisterApprovals(reg, &approvals.Service{})
	if got := reg.Actions(); len(got) != 1 || got[0] != pitches.ActionMerge {
		t.Fatalf("реестр: %v", got)
	}
	empty := approvals.NewRegistry()
	(&pitchesadmin.Handler{}).RegisterApprovals(empty, &approvals.Service{})
	if got := empty.Actions(); len(got) != 0 {
		t.Fatalf("нулевой зарегистрировал %v", got)
	}
	for _, c := range []struct {
		h    *pitchesadmin.Handler
		want int
	}{
		{&pitchesadmin.Handler{}, http.StatusNotImplemented},
		{pitchesadmin.New(mergeStub{}), http.StatusNotImplemented},
		{registered, http.StatusUnauthorized},
	} {
		_, err := c.h.MergePitch(context.Background(), oapi.MergePitchRequestObject{PitchId: uuid.New(),
			Body: &oapi.PitchMergeRequest{}})
		if pe, ok := errors.AsType[httpx.ProblemError](err); !ok || pe.Problem().Status != c.want {
			t.Fatalf("%v, ждали %d", err, c.want)
		}
	}
}

// mergeStub — сервис, у которого вызывается только MergeAction (регистрация); прочее — паника вложенного nil.
type mergeStub struct{ pitches.AdminService }

func (mergeStub) MergeAction() approvals.Action {
	return approvals.Action{Name: pitches.ActionMerge, Permission: pitches.PermMerge, LockActors: true,
		Exec: func(context.Context, pgx.Tx, json.RawMessage, *auth.Staff) error { return nil }}
}
