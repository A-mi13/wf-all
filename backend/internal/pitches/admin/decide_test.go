package admin_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/media"
	pitchesadmin "wf/backend/internal/pitches/admin"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
)

// Ручки решений pitches (план Task 9) на настоящем сервисе: JSON ответа, как его пишет strict-сервер. Сценарии —
// internal/pitches (decide_test.go, photo_admin_test.go), конвейер и коды — internal/httpapi/admin.

// TestDecisionHandlersJSON — publishPitch и reviewPitchPhotos отдают AdminPitch после решения (статус, версия,
// reviewed_at фото), acceptPitchEditProposal — AdminPitchEditProposal с comment = null (контракт: comment не null
// только у rejected); у всех Cache-Control private, no-store.
func TestDecisionHandlersJSON(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	by, err := pitchestest.SeedUser(ctx, e.owner, "dh_author")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: e.city, By: by, Lat: 45.0, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	ph, err := pitchestest.SeedPhoto(ctx, e.owner, pid, by, media.StateReady, testNow.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	sctx := auth.WithStaff(ctx, staffAs(perm.Moderator, e.city))
	resp, err := e.h.PublishPitch(sctx, oapi.PublishPitchRequestObject{PitchId: pid,
		Body: &oapi.PitchPublishRequest{Version: 1, PhotoIds: []uuid.UUID{ph}}})
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := resp.VisitPublishPitchResponse(rec); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `"status":"published"`) || !strings.Contains(body, `"version":2`) ||
		strings.Contains(body, `"reviewed_at":null`) || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("publish: %d %s %v", rec.Code, body, rec.Header())
	}

	prop := uuid.Must(uuid.NewV7())
	e.exec(t, `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, version, created_at,
		updated_at) VALUES ($1, $2, $3, '{"has_parking": true}', 'pending', 1, $4, $4)`, prop, pid, by, testNow)
	aresp, err := e.h.AcceptPitchEditProposal(sctx, oapi.AcceptPitchEditProposalRequestObject{ProposalId: prop,
		Body: &oapi.PitchEditAcceptRequest{PitchVersion: 2}})
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	if err := aresp.VisitAcceptPitchEditProposalResponse(rec); err != nil {
		t.Fatal(err)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"status":"accepted"`) || !strings.Contains(body, `"comment":null`) ||
		!strings.Contains(body, `"pitch_version":3`) || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("accept: %s", body)
	}
}

// Нулевой хендлер — 501 на каждое решение; собранный без сотрудника в ctx — 401 до сервиса.
func TestDecisionHandlersZeroAndAnonymous(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		h    *pitchesadmin.Handler
		want int
	}{{&pitchesadmin.Handler{}, http.StatusNotImplemented}, {pitchesadmin.New(stubService{}), http.StatusUnauthorized}} {
		ctx := context.Background()
		_, e1 := c.h.PublishPitch(ctx, oapi.PublishPitchRequestObject{Body: &oapi.PitchPublishRequest{}})
		_, e2 := c.h.RejectPitch(ctx, oapi.RejectPitchRequestObject{Body: &oapi.PitchRejectRequest{}})
		_, e3 := c.h.UpdatePitchAdmin(ctx, oapi.UpdatePitchAdminRequestObject{Body: &oapi.PitchAdminUpdate{}})
		_, e4 := c.h.ClosePitch(ctx, oapi.ClosePitchRequestObject{Body: &oapi.PitchCloseRequest{}})
		_, e5 := c.h.AcceptPitchEditProposal(ctx, oapi.AcceptPitchEditProposalRequestObject{Body: &oapi.PitchEditAcceptRequest{}})
		_, e6 := c.h.RejectPitchEditProposal(ctx, oapi.RejectPitchEditProposalRequestObject{Body: &oapi.PitchEditRejectRequest{}})
		_, e7 := c.h.TakeDownPitchPhoto(ctx, oapi.TakeDownPitchPhotoRequestObject{Body: &oapi.PitchPhotoTakeDownRequest{}})
		_, e8 := c.h.ReviewPitchPhotos(ctx, oapi.ReviewPitchPhotosRequestObject{Body: &oapi.PitchPhotoReviewRequest{}})
		_, e9 := c.h.DismissPitchPhotoReports(ctx, oapi.DismissPitchPhotoReportsRequestObject{
			Body: &oapi.PitchPhotoReportsDismissRequest{}})
		for i, err := range []error{e1, e2, e3, e4, e5, e6, e7, e8, e9} {
			pe, ok := errors.AsType[httpx.ProblemError](err)
			if !ok || pe.Problem().Status != c.want {
				t.Fatalf("решение %d: %v, ждали %d", i+1, err, c.want)
			}
		}
	}
}

// Звено RawBody не подключено (тела нет в ctx) — сбой 500, а не «ничего не прислано» (R3).
func TestUpdatePitchAdminNeedsRawBody(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	sctx := auth.WithStaff(context.Background(), staffAs(perm.Owner))
	_, err := e.h.UpdatePitchAdmin(sctx, oapi.UpdatePitchAdminRequestObject{PitchId: uuid.New(),
		Body: &oapi.PitchAdminUpdate{Version: 1}})
	if err == nil {
		t.Fatal("без звена RawBody правка прошла")
	}
	if _, ok := errors.AsType[httpx.ProblemError](err); ok {
		t.Fatalf("без звена — ответ клиенту %v, ждали сбой", err)
	}
}
