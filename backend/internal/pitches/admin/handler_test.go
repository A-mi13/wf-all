package admin_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/internal/geo"
	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/media"
	"wf/backend/internal/media/intx"
	"wf/backend/internal/pitches"
	pitchesadmin "wf/backend/internal/pitches/admin"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/blob"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/ratelimit"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

// Ручки чтения pitches в админке на настоящем сервисе (роль admin, хранилище в памяти): ответ — JSON, как его
// отдаёт strict-сервер (Visit…Response).

var testNow = time.Date(2026, 12, 4, 18, 40, 0, 0, time.UTC)

const mediaBaseURL = "http://media.test"

type noLinks struct{}

func (noLinks) LinkedUser(context.Context, pgx.Tx, uuid.UUID) (uuid.UUID, int64, error) {
	return uuid.Nil, 0, nil
}

// env — посев (owner) и собранный хендлер на пуле admin.
type env struct {
	owner pitchestest.Execer
	h     *pitchesadmin.Handler
	city  uuid.UUID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	p := dbtest.NewPoolsAs(t, "admin")
	clk := clocktest.New(testNow)
	signer, err := blob.NewDevSigner([]byte("pitches-admin-test-sign-key-0123456789"), mediaBaseURL, clk)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := media.NewRegistry(pitches.Purpose())
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	ms, err := media.New(media.Deps{Pool: p.As, Clock: clk, Registry: reg,
		Blob: blob.Opened{Buckets: blob.NewMemoryBuckets(), Presigner: signer, Purger: blob.NoopPurger{}, Dev: signer,
			PublicBaseURL: mediaBaseURL + "/_media/pub/", Available: true},
		Limiter: ratelimit.NewPG(p.As, clk, ratelimit.Staff), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	ins, err := river.NewClient(riverpgxv5.New(p.As), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	mtx, err := intx.New(intx.Deps{Clock: clk, Registry: reg, River: ins, PublicBaseURL: mediaBaseURL + "/_media/pub/",
		Log: log})
	if err != nil {
		t.Fatal(err)
	}
	svc := pitches.NewAdmin(pitches.AdminDeps{DB: p.As, Clock: clk, Geo: geo.New(p.As), Media: ms, MediaTx: mtx,
		StaffLinks: noLinks{}})
	city, err := pitchestest.SeedCity(context.Background(), p.Owner, pitchestest.City{Code: "XA", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	h := pitchesadmin.New(svc)
	// слияние (Task 10): действие pitches.merge в реестре; проверку инициатора и замок акторов регистрирует staff —
	// здесь заглушки
	areg := approvals.NewRegistry()
	h.RegisterApprovals(areg, approvals.New(p.As, clk, areg))
	areg.SetInitiatorCheck(func(context.Context, pgx.Tx, approvals.Approval) error { return nil })
	areg.SetActorLock(func(context.Context, pgx.Tx, approvals.Approval, *auth.Staff) error { return nil })
	if err := areg.Validate(); err != nil {
		t.Fatal(err)
	}
	return &env{owner: p.Owner, h: h, city: city}
}

func staffAs(role perm.Role, cities ...uuid.UUID) *auth.Staff {
	return &auth.Staff{StaffID: uuid.New(), SessionID: uuid.New(), Role: string(role), CityIDs: cities,
		Stage: auth.StageActive, Grants: perm.Grants(role), Label: "Сотрудник " + string(role)}
}

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.owner.Exec(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// reportedPhoto — опубликованное поле города env с живым фото и открытыми жалобами двух игроков (комментарий —
// comment, время второй — с микросекундами at); id поля и фото.
func (e *env) reportedPhoto(t *testing.T, comment string, at time.Time) (uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	by, err := pitchestest.SeedUser(ctx, e.owner, "ra_author")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: e.city, By: by, Status: "published",
		Lat: 45.0, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	ph, err := pitchestest.SeedPhoto(ctx, e.owner, pid, by, media.StateReady, testNow.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE pitch_photos SET reviewed_at = now(), reviewed_by_staff_id = gen_random_uuid(),
		reviewed_by_label = 'Модератор' WHERE object_id = $1`, ph)
	for i, nick := range []string{"ra_rep1", "ra_rep2"} {
		rep, err := pitchestest.SeedUser(ctx, e.owner, nick)
		if err != nil {
			t.Fatal(err)
		}
		e.exec(t, `INSERT INTO pitch_photo_reports (id, object_id, reporter_id, reason_code, comment, created_at)
			VALUES (gen_random_uuid(), $1, $2, 'people', $3, $4)`, ph, rep, comment, at.Add(time.Duration(i-1)*time.Minute))
	}
	return pid, ph
}

// visit — JSON ответа strict-ручки (как его пишет сервер).
func visit(t *testing.T, resp interface {
	VisitListPitchQueueResponse(http.ResponseWriter) error
}) string {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := resp.VisitListPitchQueueResponse(rec); err != nil {
		t.Fatal(err)
	}
	return rec.Body.String()
}

// TestPhotoReportItemNoComments — элемент photo_report очереди ни у одной роли не несёт текста комментария жалобы
// (Р36: комментарии — только listPitchPhotoReports по праву pitches.photo_reports.read); элемент при этом есть.
func TestPhotoReportItemNoComments(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const comment = "На фото мой ребёнок Петя"
	e.reportedPhoto(t, comment, testNow)
	for _, st := range []*auth.Staff{staffAs(perm.Owner), staffAs(perm.Admin), staffAs(perm.Moderator, e.city),
		staffAs(perm.Support)} {
		resp, err := e.h.ListPitchQueue(auth.WithStaff(context.Background(), st), oapi.ListPitchQueueRequestObject{})
		if err != nil {
			t.Fatalf("%s: %v", st.Role, err)
		}
		body := visit(t, resp)
		if !strings.Contains(body, `"kind":"photo_report"`) || !strings.Contains(body, `"report_count":2`) {
			t.Fatalf("%s: нет элемента photo_report: %s", st.Role, body)
		}
		if strings.Contains(body, comment) || strings.Contains(body, "Петя") {
			t.Fatalf("%s: комментарий жалобы в очереди: %s", st.Role, body)
		}
	}
}

// TestListPhotoReportsJSON — комментарии и created_at с микросекундами в JSON listPitchPhotoReports (граница
// reported_until для dismiss); поддержка — 403 сценария.
func TestListPhotoReportsJSON(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	at := time.Date(2026, 12, 4, 9, 15, 42, 123456000, time.UTC)
	pid, ph := e.reportedPhoto(t, "Номер машины читается", at)
	req := oapi.ListPitchPhotoReportsRequestObject{PitchId: pid, PhotoId: ph}
	resp, err := e.h.ListPitchPhotoReports(auth.WithStaff(context.Background(), staffAs(perm.Moderator, e.city)), req)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if err := resp.VisitListPitchPhotoReportsResponse(rec); err != nil {
		t.Fatal(err)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"created_at":"2026-12-04T09:15:42.123456Z"`) ||
		!strings.Contains(body, `"comment":"Номер машины читается"`) || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("ответ: %s %v", body, rec.Header())
	}
	_, err = e.h.ListPitchPhotoReports(auth.WithStaff(context.Background(), staffAs(perm.Support)), req)
	if pe, ok := errors.AsType[httpx.ProblemError](err); !ok || pe.Problem().Status != http.StatusForbidden {
		t.Fatalf("поддержка: %v", err)
	}
}

// Нулевой хендлер — 501 на чтения (тесты конвейера); собранный без сотрудника в ctx — 401 до сервиса.
func TestReadHandlersZeroAndAnonymous(t *testing.T) {
	t.Parallel()
	status := func(err error) int {
		pe, ok := errors.AsType[httpx.ProblemError](err)
		if !ok {
			t.Fatalf("ошибка %v — не ProblemError", err)
		}
		return pe.Problem().Status
	}
	for _, c := range []struct {
		h    *pitchesadmin.Handler
		want int
	}{{&pitchesadmin.Handler{}, http.StatusNotImplemented}, {pitchesadmin.New(pitches.AdminService(nil)), http.StatusNotImplemented},
		{pitchesadmin.New(stubService{}), http.StatusUnauthorized}} {
		ctx := context.Background()
		_, err := c.h.ListPitchQueue(ctx, oapi.ListPitchQueueRequestObject{})
		_, err2 := c.h.SearchPitchesAdmin(ctx, oapi.SearchPitchesAdminRequestObject{})
		_, err3 := c.h.GetPitchAdmin(ctx, oapi.GetPitchAdminRequestObject{})
		_, err4 := c.h.GetPitchEditProposalAdmin(ctx, oapi.GetPitchEditProposalAdminRequestObject{})
		_, err5 := c.h.ListPitchPhotoReports(ctx, oapi.ListPitchPhotoReportsRequestObject{})
		for _, err := range []error{err, err2, err3, err4, err5} {
			if got := status(err); got != c.want {
				t.Fatalf("ответ %d, ждали %d", got, c.want)
			}
		}
	}
}

// stubService — сервис, который не должен вызываться (без сотрудника ручка отвечает раньше).
type stubService struct{ pitches.AdminService }
