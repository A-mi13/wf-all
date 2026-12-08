package admin_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/pitches"
	pitchesadmin "wf/backend/internal/pitches/admin"
	"wf/backend/internal/platform/auth"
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

// livePitches — собранный хендлер pitches на подставном сервисе (TestNoStubOperations, тест прав).
func livePitches() *pitchesadmin.Handler { return pitchesadmin.New(&fakePitches{}) }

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
