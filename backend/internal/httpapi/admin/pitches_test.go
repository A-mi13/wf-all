package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/httpapi/admin/oapi"
	"wf/backend/internal/pitches"
	pitchesadmin "wf/backend/internal/pitches/admin"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
)

// Чтения pitches через конвейер admin-api (план pitches, Task 8). Сценарии и их скоуп проверяются на настоящем
// сервисе в internal/pitches (admin_test.go) и internal/pitches/admin (JSON очереди и жалоб): отсюда media/intx и
// pitchestest недоступны (archtest — немодульный httpapi видит у модуля только корень, httpapi и admin), а сервис без
// MediaTx не собирается. Здесь — маршруты chi, права конвейера и передача параметров на подставном сервисе.

// fakePitches — подставной pitches.AdminService: запоминает вызванную операцию, сотрудника и фильтр очереди; очередь и
// поиск — пустые страницы, карточка, предложение и жалобы — 404 (как у несуществующего id).
type fakePitches struct {
	mu    sync.Mutex
	ops   []string
	staff *auth.Staff
	queue pitches.QueueFilter
	loc   string
	// решения (Task 9): последний Actor и аргументы; decErr — ответ каждого решения (nil — успех)
	actor  pitches.Actor
	args   []any
	decErr error
	// db — пул решений: успех проходит пустой закоммиченной db.InTx (идемпотентность отвергает успех мутации без
	// транзакции — 500)
	db *pgxpool.Pool
}

func (f *fakePitches) record(op string, st *auth.Staff) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops, f.staff = append(f.ops, op), st
}

func (f *fakePitches) Queue(_ context.Context, st *auth.Staff, q pitches.QueueFilter) (pitches.QueuePage, error) {
	f.record("queue", st)
	f.mu.Lock()
	f.queue = q
	f.mu.Unlock()
	return pitches.QueuePage{}, nil
}

func (f *fakePitches) Search(_ context.Context, st *auth.Staff, _ pitches.AdminSearch) (pitches.AdminSummaryPage, error) {
	f.record("search", st)
	return pitches.AdminSummaryPage{}, nil
}

func (f *fakePitches) Pitch(_ context.Context, st *auth.Staff, _ uuid.UUID, locale string) (pitches.AdminPitch, error) {
	f.record("pitch", st)
	f.mu.Lock()
	f.loc = locale
	f.mu.Unlock()
	return pitches.AdminPitch{}, pitches.ErrNotFound
}

func (f *fakePitches) Proposal(_ context.Context, st *auth.Staff, _ uuid.UUID) (pitches.AdminProposal, error) {
	f.record("proposal", st)
	return pitches.AdminProposal{}, pitches.ErrProposalNotFound
}

func (f *fakePitches) PhotoReports(_ context.Context, st *auth.Staff, _, _ uuid.UUID) ([]pitches.PhotoReport, error) {
	f.record("reports", st)
	return nil, pitches.ErrNotFound
}

// decided — вызов решения: операция, сотрудник, аргументы; ответ — decErr, успех — пустая db.InTx на f.db.
func (f *fakePitches) decided(ctx context.Context, op string, a pitches.Actor, args ...any) error {
	f.record(op, a.Staff)
	f.mu.Lock()
	f.actor, f.args = a, args
	err, pool := f.decErr, f.db
	f.mu.Unlock()
	if err != nil || pool == nil {
		return err
	}
	return db.InTx(ctx, pool, func(context.Context, pgx.Tx) error { return nil })
}

func (f *fakePitches) Publish(ctx context.Context, a pitches.Actor, id uuid.UUID, v int64, photos []uuid.UUID) (pitches.AdminPitch, error) {
	return pitches.AdminPitch{}, f.decided(ctx, "publish", a, id, v, photos)
}

func (f *fakePitches) Reject(ctx context.Context, a pitches.Actor, id uuid.UUID, in pitches.Decision) (pitches.AdminPitch, error) {
	return pitches.AdminPitch{}, f.decided(ctx, "reject", a, id, in)
}

func (f *fakePitches) Update(ctx context.Context, a pitches.Actor, id uuid.UUID, v int64, p pitches.Patch) (pitches.AdminPitch, error) {
	return pitches.AdminPitch{}, f.decided(ctx, "update", a, id, v, p)
}

func (f *fakePitches) Close(ctx context.Context, a pitches.Actor, id uuid.UUID, in pitches.Decision) (pitches.AdminPitch, error) {
	return pitches.AdminPitch{}, f.decided(ctx, "close", a, id, in)
}

func (f *fakePitches) AcceptProposal(ctx context.Context, a pitches.Actor, id uuid.UUID, v int64) (pitches.AdminProposal, error) {
	return pitches.AdminProposal{}, f.decided(ctx, "accept", a, id, v)
}

func (f *fakePitches) RejectProposal(ctx context.Context, a pitches.Actor, id uuid.UUID, in pitches.Reason) (pitches.AdminProposal, error) {
	return pitches.AdminProposal{}, f.decided(ctx, "reject_proposal", a, id, in)
}

func (f *fakePitches) TakeDownPhoto(ctx context.Context, a pitches.Actor, id, ph uuid.UUID, code string) (pitches.AdminPitch, error) {
	return pitches.AdminPitch{}, f.decided(ctx, "take_down", a, id, ph, code)
}

func (f *fakePitches) ReviewPhotos(ctx context.Context, a pitches.Actor, id uuid.UUID, photos []uuid.UUID) (pitches.AdminPitch, error) {
	return pitches.AdminPitch{}, f.decided(ctx, "review", a, id, photos)
}

func (f *fakePitches) DismissReports(ctx context.Context, a pitches.Actor, id, ph uuid.UUID, until time.Time) (pitches.AdminPitch, error) {
	return pitches.AdminPitch{}, f.decided(ctx, "dismiss", a, id, ph, until)
}

// RequestMerge — запрос слияния (Task 10): успех — запрос подтверждения pending с payload {v: 1}.
func (f *fakePitches) RequestMerge(ctx context.Context, a pitches.Actor, id uuid.UUID, in pitches.MergeInput,
	svc *approvals.Service, _ approvals.Meta,
) (approvals.Approval, error) {
	if err := f.decided(ctx, "merge", a, id, in, svc); err != nil {
		return approvals.Approval{}, err
	}
	now := time.Now().UTC()
	return approvals.Approval{ID: uuid.New(), Action: pitches.ActionMerge, Permission: pitches.PermMerge,
		Status: approvals.StatusPending, Payload: []byte(`{"v":1}`), RequestedBy: a.Staff.StaffID,
		RequestedByLabel: a.Staff.Label, RequestedAt: now, ExpiresAt: now.Add(approvals.TTL)}, nil
}

// MergeAction — действие pitches.merge подделки: исполнитель ничего не делает.
func (*fakePitches) MergeAction() approvals.Action {
	return approvals.Action{Name: pitches.ActionMerge, Permission: pitches.PermMerge, LockActors: true,
		Exec: func(context.Context, pgx.Tx, json.RawMessage, *auth.Staff) error { return nil }}
}

// livePitches — собранный хендлер pitches на подставном сервисе (TestNoStubOperations, тест прав); mergePitch отвечает
// 501, пока не вызван RegisterApprovals (сборка — как в cmd/admin-api).
func livePitches() *pitchesadmin.Handler {
	return pitchesadmin.New(&fakePitches{decErr: pitches.ErrNotFound}) // решения — 404, как у несуществующего id
}

// Слияние через конвейер admin-api (Task 10): владелец — 202 с запросом подтверждения (тело и сервис подтверждений
// доходят до сервиса), Cache-Control private; модератор и поддержка — 403 конвейера без вызова (у них права merge нет);
// коды pitches.* из x-error-codes операции доходят со своим статусом.
func TestPitchesMergeRoute(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	fake := &fakePitches{db: o.DB}
	owner := staffOf(perm.Owner, auth.StageActive, false)
	o.Sessions = &fakeSessions{staff: map[string]*auth.Staff{
		"tok":     owner,
		"support": staffOf(perm.Support, auth.StageActive, false),
		"mod":     staffOf(perm.Moderator, auth.StageActive, false, uuid.New()),
	}}
	ph := pitchesadmin.New(fake)
	reg := approvals.NewRegistry()
	svc := approvals.New(o.DB, o.Clock, reg)
	ph.RegisterApprovals(reg, svc)
	o.Pitches = ph
	h := newHandler(t, o)
	pid, into := uuid.New(), uuid.New()
	path := "/v1/pitches/" + pid.String() + "/merge"
	body := `{"into_pitch_id":"` + into.String() + `","source_version":3,"target_version":5,"confirm":"Школа №25",` +
		`"reason_code":"other","comment":"Дубль"}`
	rec := serve(h, call(http.MethodPost, path, "tok", body))
	fake.mu.Lock()
	ops, args, actor := fake.ops, fake.args, fake.actor
	fake.mu.Unlock()
	if rec.Code != http.StatusAccepted || rec.Header().Get("Cache-Control") != "private, no-store" ||
		!strings.Contains(rec.Body.String(), `"action":"pitches.merge"`) || len(ops) != 1 || ops[0] != "merge" ||
		actor.Staff == nil || actor.Staff.StaffID != owner.StaffID {
		t.Fatalf("merge: %d %s, вызовы %v", rec.Code, rec.Body.String(), ops)
	}
	if args[0] != pid || args[1] != (pitches.MergeInput{IntoID: into, SourceVersion: 3, TargetVersion: 5,
		Confirm: "Школа №25", ReasonCode: "other", Comment: "Дубль"}) || args[2] != svc {
		t.Fatalf("аргументы: %v", args)
	}
	for _, tok := range []string{"support", "mod"} {
		fake.mu.Lock()
		fake.ops = nil
		fake.mu.Unlock()
		if rec := serve(h, call(http.MethodPost, path, tok, body)); rec.Code != http.StatusForbidden ||
			!strings.Contains(rec.Body.String(), `"code":"auth.forbidden"`) || len(fake.ops) != 0 {
			t.Errorf("%s: %d %s, вызовы %v", tok, rec.Code, rec.Body.String(), fake.ops)
		}
	}
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]*httpx.Error{}
	for _, e := range []*httpx.Error{pitches.ErrNotFound, pitches.ErrVersionConflict, pitches.ErrConfirmMismatch,
		pitches.ErrMergeInvalid} {
		codes[e.Problem().Code] = e
	}
	n := 0
	listed, _ := opByID(t, spec, "mergePitch").Extensions["x-error-codes"].([]any)
	for _, raw := range listed {
		e, ok := codes[raw.(string)]
		if !ok {
			continue
		}
		n++
		fake.mu.Lock()
		fake.decErr = e
		fake.mu.Unlock()
		if rec := serve(h, call(http.MethodPost, path, "tok", body)); rec.Code != e.Problem().Status ||
			!strings.Contains(rec.Body.String(), `"code":"`+e.Problem().Code+`"`) {
			t.Errorf("%s: %d %s", e.Problem().Code, rec.Code, rec.Body.String())
		}
	}
	if n != len(codes) {
		t.Fatalf("в x-error-codes mergePitch %d кодов pitches из %d", n, len(codes))
	}
}

// Ловушка путей (бриф Task 1): литеральный сегмент рядом с параметром-uuid — роутер контракта (по нему работают
// валидатор, права и лимиты) отдаёт запрос своей операции, а не соседней с {param}. (Перенесён из удалённого
// pending_pitches_test.go, Task 10.)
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
		{http.MethodPost, pitch + "/merge", "mergePitch"},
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

// Маршруты chi рядом (ловушка Task 1): /v1/pitches/queue — очередь, а не карточка с pitchId = "queue";
// /v1/pitches/{uuid} — карточка; язык Accept-Language доходит до сервиса.
func TestPitchesReadRoutes(t *testing.T) {
	t.Parallel()
	fake := &fakePitches{}
	o := testOptions(t)
	owner := staffOf(perm.Owner, auth.StageActive, false)
	o.Sessions = &fakeSessions{staff: map[string]*auth.Staff{"tok": owner}}
	o.Pitches = pitchesadmin.New(fake)
	h := newHandler(t, o)
	pid := uuid.New().String()
	for _, c := range []struct {
		path, op string
		status   int
		hdr      []string
	}{
		{"/v1/pitches/queue?limit=100&kind=new", "queue", http.StatusOK, []string{"Accept-Language", "en-GB, ru;q=0.5"}},
		{"/v1/pitches?city_id=" + uuid.NewString(), "search", http.StatusOK, nil},
		{"/v1/pitches/" + pid, "pitch", http.StatusNotFound, []string{"Accept-Language", "en"}},
		{"/v1/pitch-edit-proposals/" + pid, "proposal", http.StatusNotFound, nil},
		{"/v1/pitches/" + pid + "/photos/" + pid + "/reports", "reports", http.StatusNotFound, nil},
	} {
		fake.mu.Lock()
		fake.ops = nil
		fake.mu.Unlock()
		rec := serve(h, withHeaders(call(http.MethodGet, c.path, "tok", ""), c.hdr))
		fake.mu.Lock()
		ops, st := fake.ops, fake.staff
		fake.mu.Unlock()
		if rec.Code != c.status || len(ops) != 1 || ops[0] != c.op || st == nil || st.StaffID != owner.StaffID {
			t.Errorf("%s: %d %s, вызовы %v", c.path, rec.Code, rec.Body.String(), ops)
		}
		if c.status == http.StatusOK && (rec.Header().Get("Cache-Control") != "private, no-store" ||
			!strings.Contains(rec.Body.String(), `"items":[]`)) {
			t.Errorf("%s: %v %s", c.path, rec.Header(), rec.Body.String())
		}
	}
	if fake.queue.Locale != "en" || fake.queue.Kind == nil || *fake.queue.Kind != "new" || fake.queue.Limit != 100 ||
		fake.loc != "en" {
		t.Fatalf("параметры: очередь %+v, карточка %q", fake.queue, fake.loc)
	}
}

// Комментарии жалоб — право pitches.photo_reports.read: поддержке — 403 конвейера, сервис не зовётся; модератору —
// проход до сервиса (город поля решает сценарий: чужой — 404).
func TestPitchPhotoReportsPipelineRights(t *testing.T) {
	t.Parallel()
	fake := &fakePitches{}
	o := testOptions(t)
	o.Sessions = &fakeSessions{staff: map[string]*auth.Staff{
		"support": staffOf(perm.Support, auth.StageActive, false),
		"mod":     staffOf(perm.Moderator, auth.StageActive, false, uuid.New()),
	}}
	o.Pitches = pitchesadmin.New(fake)
	h := newHandler(t, o)
	pid := uuid.NewString()
	path := "/v1/pitches/" + pid + "/photos/" + pid + "/reports"
	rec := serve(h, call(http.MethodGet, path, "support", ""))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), `"code":"auth.forbidden"`) || len(fake.ops) != 0 {
		t.Fatalf("поддержка: %d %s, вызовы %v", rec.Code, rec.Body.String(), fake.ops)
	}
	if rec := serve(h, call(http.MethodGet, path, "mod", "")); rec.Code != http.StatusNotFound || len(fake.ops) != 1 {
		t.Fatalf("модератор: %d %s, вызовы %v", rec.Code, rec.Body.String(), fake.ops)
	}
}

// decisionCase — запрос решения pitches (план Task 9) и что сервис обязан получить.
type decisionCase struct {
	opID, op, method, path, body string
	check                        func(t *testing.T, a pitches.Actor, args []any)
}

func decisionCases(pid, ph uuid.UUID) []decisionCase {
	p, photo := "/v1/pitches/"+pid.String(), "/v1/pitches/"+pid.String()+"/photos/"+ph.String()
	until := time.Date(2026, 12, 4, 9, 15, 42, 123456000, time.UTC)
	return []decisionCase{
		{"publishPitch", "publish", http.MethodPost, p + "/publish", `{"version":3,"photo_ids":["` + ph.String() + `"]}`,
			func(t *testing.T, a pitches.Actor, args []any) {
				if args[0] != pid || args[1] != int64(3) || !slices.Equal(args[2].([]uuid.UUID), []uuid.UUID{ph}) || a.Locale != "en" {
					t.Errorf("publish: %v %q", args, a.Locale)
				}
			}},
		{"rejectPitch", "reject", http.MethodPost, p + "/reject", `{"version":4,"reason_code":"other","comment":"Дубль"}`,
			func(t *testing.T, _ pitches.Actor, args []any) {
				if args[1] != (pitches.Decision{Version: 4, ReasonCode: "other", Comment: "Дубль"}) {
					t.Errorf("reject: %v", args)
				}
			}},
		{"updatePitchAdmin", "update", http.MethodPatch, p, `{"version":5,"note":null,"surface":"natural"}`,
			func(t *testing.T, _ pitches.Actor, args []any) {
				// звено RawBody: null очищает, отсутствующее не трогается (R3)
				patch := args[2].(pitches.Patch)
				if args[1] != int64(5) || !patch.Note.Set || !patch.Note.Null || !patch.Surface.Set ||
					patch.Surface.V != "natural" || patch.HasParking.Set || patch.Name.Set {
					t.Errorf("update: %v %+v", args[1], patch)
				}
			}},
		{"closePitch", "close", http.MethodPost, p + "/close", `{"version":6,"reason_code":"no_longer_exists"}`,
			func(t *testing.T, _ pitches.Actor, args []any) {
				if args[1] != (pitches.Decision{Version: 6, ReasonCode: "no_longer_exists"}) {
					t.Errorf("close: %v", args)
				}
			}},
		{"acceptPitchEditProposal", "accept", http.MethodPost, "/v1/pitch-edit-proposals/" + pid.String() + "/accept",
			`{"pitch_version":7}`, func(t *testing.T, _ pitches.Actor, args []any) {
				if args[0] != pid || args[1] != int64(7) {
					t.Errorf("accept: %v", args)
				}
			}},
		{"rejectPitchEditProposal", "reject_proposal", http.MethodPost, "/v1/pitch-edit-proposals/" + pid.String() + "/reject",
			`{"reason_code":"incorrect","comment":"Не так"}`, func(t *testing.T, _ pitches.Actor, args []any) {
				if args[1] != (pitches.Reason{ReasonCode: "incorrect", Comment: "Не так"}) {
					t.Errorf("reject proposal: %v", args)
				}
			}},
		{"takeDownPitchPhoto", "take_down", http.MethodPost, photo + "/take-down", `{"reason_code":"people"}`,
			func(t *testing.T, _ pitches.Actor, args []any) {
				if args[0] != pid || args[1] != ph || args[2] != "people" {
					t.Errorf("take down: %v", args)
				}
			}},
		{"reviewPitchPhotos", "review", http.MethodPost, p + "/photos/review", `{"photo_ids":["` + ph.String() + `"]}`,
			func(t *testing.T, _ pitches.Actor, args []any) {
				if !slices.Equal(args[1].([]uuid.UUID), []uuid.UUID{ph}) {
					t.Errorf("review: %v", args)
				}
			}},
		{"dismissPitchPhotoReports", "dismiss", http.MethodPost, photo + "/reports/dismiss",
			`{"reported_until":"2026-12-04T09:15:42.123456Z"}`, func(t *testing.T, _ pitches.Actor, args []any) {
				if args[1] != ph || !args[2].(time.Time).Equal(until) {
					t.Errorf("dismiss: %v", args)
				}
			}},
	}
}

// Решения через конвейер admin-api (Task 9): 9 ручек доходят до сервиса с телом и сотрудником (у updatePitchAdmin —
// через звено RawBody: тело с тремя состояниями), ответ 200 с Cache-Control private; поддержка — 403 конвейера без
// вызова; модератор — до сервиса (чужой город решает сценарий — 404); каждый код pitches.* из x-error-codes операции
// доходит до клиента со своим статусом.
func TestPitchesDecisionRoutes(t *testing.T) {
	t.Parallel()
	o := testOptions(t)
	fake := &fakePitches{db: o.DB}
	owner := staffOf(perm.Owner, auth.StageActive, false)
	o.Sessions = &fakeSessions{staff: map[string]*auth.Staff{
		"tok":     owner,
		"support": staffOf(perm.Support, auth.StageActive, false),
		"mod":     staffOf(perm.Moderator, auth.StageActive, false, uuid.New()),
	}}
	o.Pitches = pitchesadmin.New(fake)
	h := newHandler(t, o)
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	codes := map[string]*httpx.Error{}
	for _, e := range []*httpx.Error{pitches.ErrNotFound, pitches.ErrProposalNotFound, pitches.ErrPhotoNotFound,
		pitches.ErrVersionConflict, pitches.ErrInvalidTransition, pitches.ErrProposalClosed, pitches.ErrSelfAction,
		pitches.ErrNothingToChange, pitches.ErrDistrictNotFound, pitches.ErrTooFarFromCity} {
		codes[e.Problem().Code] = e
	}
	reset := func(err error) {
		fake.mu.Lock()
		fake.ops, fake.args, fake.decErr = nil, nil, err
		fake.mu.Unlock()
	}
	pid, ph := uuid.New(), uuid.New()
	for _, c := range decisionCases(pid, ph) {
		reset(nil)
		rec := serve(h, withHeaders(call(c.method, c.path, "tok", c.body), []string{"Accept-Language", "en"}))
		fake.mu.Lock()
		ops, args, actor := fake.ops, fake.args, fake.actor
		fake.mu.Unlock()
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "private, no-store" || len(ops) != 1 ||
			ops[0] != c.op || actor.Staff == nil || actor.Staff.StaffID != owner.StaffID {
			t.Errorf("%s: %d %s, вызовы %v", c.opID, rec.Code, rec.Body.String(), ops)
			continue
		}
		c.check(t, actor, args)

		reset(nil)
		if rec := serve(h, call(c.method, c.path, "support", c.body)); rec.Code != http.StatusForbidden ||
			!strings.Contains(rec.Body.String(), `"code":"auth.forbidden"`) || len(fake.ops) != 0 {
			t.Errorf("%s поддержка: %d %s, вызовы %v", c.opID, rec.Code, rec.Body.String(), fake.ops)
		}
		reset(pitches.ErrNotFound)
		if rec := serve(h, call(c.method, c.path, "mod", c.body)); rec.Code != http.StatusNotFound || len(fake.ops) != 1 {
			t.Errorf("%s модератор чужого города: %d %s", c.opID, rec.Code, rec.Body.String())
		}
		op := opByID(t, spec, c.opID)
		listed, _ := op.Extensions["x-error-codes"].([]any)
		n := 0
		for _, raw := range listed {
			e, ok := codes[raw.(string)]
			if !ok {
				continue // validation.failed — правило поля сценария, его код из ошибки сервиса
			}
			n++
			reset(e)
			rec := serve(h, call(c.method, c.path, "tok", c.body))
			if rec.Code != e.Problem().Status || !strings.Contains(rec.Body.String(), `"code":"`+e.Problem().Code+`"`) {
				t.Errorf("%s %s: %d %s", c.opID, e.Problem().Code, rec.Code, rec.Body.String())
			}
		}
		if n == 0 {
			t.Errorf("%s: в x-error-codes нет кодов pitches", c.opID)
		}
	}
}

// opByID — операция контракта admin по operationId.
func opByID(t *testing.T, spec *openapi3.T, id string) *openapi3.Operation {
	t.Helper()
	for _, item := range spec.Paths.Map() {
		for _, op := range item.Operations() {
			if strings.EqualFold(op.OperationID, id) {
				return op
			}
		}
	}
	t.Fatalf("операции %s нет в контракте", id)
	return nil
}
