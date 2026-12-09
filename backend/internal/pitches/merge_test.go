package pitches_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
)

// Слияние дублей вдвоём (спека §3.10, §4, §9; план Task 10, R8, R9) под ролью admin: запрос (одна db.InTx, 202),
// исполнитель pitches.merge под savepoint approvals, порядок замков двух полей. Проверку инициатора и замок акторов
// регистрирует staff — здесь заглушки (как geo и identity); настоящие — cmd/admin-api (pitches_wiring_test.go).

// mergeEnv — env, админский сервис и подтверждения с действием pitches.merge на пуле admin.
type mergeEnv struct {
	*env
	svc pitches.AdminService
	ap  *approvals.Service
}

func newMergeEnv(t *testing.T) mergeEnv {
	t.Helper()
	e := newEnvAs(t, "admin")
	m := mergeEnv{env: e, svc: e.decider()}
	reg := approvals.NewRegistry()
	m.ap = approvals.New(e.as, e.clock, reg)
	reg.Register(m.svc.MergeAction())
	reg.SetInitiatorCheck(func(context.Context, pgx.Tx, approvals.Approval) error { return nil })
	reg.SetActorLock(func(context.Context, pgx.Tx, approvals.Approval, *auth.Staff) error { return nil })
	if err := reg.Validate(); err != nil {
		t.Fatal(err)
	}
	return m
}

func (m mergeEnv) request(st *auth.Staff, source uuid.UUID, in pitches.MergeInput) (approvals.Approval, error) {
	return m.svc.RequestMerge(context.Background(), act(st), source, in, m.ap, approvals.Meta{})
}

func (m mergeEnv) approve(st *auth.Staff, apID uuid.UUID) (approvals.Approval, error) {
	return m.ap.Approve(context.Background(), st, st.Label, approvals.Meta{}, apID, "")
}

// approvalState — статус и код ошибки запроса.
func (m mergeEnv) approvalState(t *testing.T, apID uuid.UUID) string {
	t.Helper()
	var s string
	if err := m.owner.QueryRow(context.Background(), `SELECT status::text || '/' || coalesce(error, '-') FROM approvals
		WHERE id = $1`, apID).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// mergeIn — годный запрос слияния в into с версиями 1 и подтверждением confirm.
func mergeIn(into uuid.UUID, confirm string) pitches.MergeInput {
	return pitches.MergeInput{IntoID: into, SourceVersion: 1, TargetVersion: 1, Confirm: confirm, ReasonCode: "duplicate"}
}

// TestMergeRequest — запрос слияния (§3.10 п. 2–4): владелец и админ — запрос approvals pending (payload R9 без
// названий, цель uuid.Nil, город поля); модератор — 403 auth.forbidden; пара не та — 422 merge_invalid; исходного нет —
// 404; версия любого поля — 409; other без комментария — 422 body.comment; NUL в confirm — не 500. Отказы запросов
// не создают.
func TestMergeRequest(t *testing.T) {
	t.Parallel()
	m := newMergeEnv(t)
	by := m.captain(t, "mr_author").UserID
	src := m.pitch(t, pitchestest.Pitch{By: by, Name: "Школа №25", Status: "published"})
	pend := m.pitch(t, pitchestest.Pitch{By: by, Name: "Школа №25 у входа", Lat: center.Lat + 0.001})
	into := m.pitch(t, pitchestest.Pitch{By: by, Name: "Школа №25, коробка", Status: "published", Lat: center.Lat + 0.002})
	intoPending := m.pitch(t, pitchestest.Pitch{By: by, Name: "Коробка", Lat: center.Lat + 0.003})
	other := m.seedCity(t, pitchestest.City{Code: "XB", Enabled: true})
	intoOther := m.pitch(t, pitchestest.Pitch{CityID: other, By: by, Name: "Чужая", Status: "published", Lat: 55.75, Lon: 37.6})
	rejected := m.pitch(t, pitchestest.Pitch{By: by, Name: "Отказ", Status: "rejected", Lat: center.Lat + 0.004})
	owner, admin := m.member(t, perm.Owner), m.member(t, perm.Admin)
	mod := m.member(t, perm.Moderator, m.city)

	ap, err := m.request(owner, src, pitches.MergeInput{IntoID: into, SourceVersion: 1, TargetVersion: 1,
		Confirm: "  школа №25 ", ReasonCode: "other", Comment: "Одна коробка, добавлена дважды"})
	if err != nil {
		t.Fatal(err)
	}
	if ap.Status != approvals.StatusPending || ap.Action != pitches.ActionMerge || ap.Permission != pitches.PermMerge ||
		ap.TargetID != uuid.Nil || ap.ScopeCityID != m.city || ap.RequestedBy != owner.StaffID {
		t.Fatalf("запрос %+v", ap)
	}
	var p map[string]any
	if err := json.Unmarshal(ap.Payload, &p); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"v": 1.0, "init_id": owner.StaffID.String(), "init_ver": 1.0, "source_id": src.String(),
		"target_id": into.String(), "city_id": m.city.String(), "source_version": 1.0, "target_version": 1.0,
		"reason_code": "other", "comment": "Одна коробка, добавлена дважды"}
	if len(p) != len(want) {
		t.Fatalf("payload %v, ждали %v", p, want)
	}
	for k, v := range want {
		if p[k] != v {
			t.Fatalf("payload[%s] = %v, ждали %v (%v)", k, p[k], v, p)
		}
	}
	if strings.Contains(string(ap.Payload), "Школа") {
		t.Fatalf("название поля в payload: %s", ap.Payload)
	}
	// админ сливает и pending; NUL в confirm выбрасывается до SQL (как в q), без reason_code — его нет в payload
	ap2, err := m.request(admin, pend, pitches.MergeInput{IntoID: into, SourceVersion: 1, TargetVersion: 1,
		Confirm: "Школа\x00 №25 у входа"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(ap2.Payload), "reason_code") || strings.Contains(string(ap2.Payload), "comment") {
		t.Fatalf("пустые поля в payload: %s", ap2.Payload)
	}

	_, err = m.request(mod, src, mergeIn(into, "Школа №25"))
	wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	for name, c := range map[string]struct {
		source uuid.UUID
		in     pitches.MergeInput
	}{
		"основное pending":  {src, mergeIn(intoPending, "Школа №25")},
		"другой город":      {src, mergeIn(intoOther, "Школа №25")},
		"в себя":            {src, mergeIn(src, "Школа №25")},
		"основного нет":     {src, mergeIn(uuid.New(), "Школа №25")},
		"исходное rejected": {rejected, mergeIn(into, "Отказ")},
		"основное rejected": {pend, mergeIn(rejected, "Школа №25 у входа")},
	} {
		_, err := m.request(owner, c.source, c.in)
		if p := problem(t, err); p.Status != http.StatusUnprocessableEntity || p.Code != pitches.CodeMergeInvalid {
			t.Errorf("%s: %+v", name, p)
		}
	}
	_, err = m.request(owner, uuid.New(), mergeIn(into, "Школа №25"))
	wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	for _, in := range []pitches.MergeInput{
		{IntoID: into, SourceVersion: 2, TargetVersion: 1, Confirm: "Школа №25"},
		{IntoID: into, SourceVersion: 1, TargetVersion: 0, Confirm: "Школа №25"},
	} {
		_, err = m.request(owner, src, in)
		wantCode(t, err, http.StatusConflict, pitches.CodeVersionConflict)
	}
	_, err = m.request(owner, src, pitches.MergeInput{IntoID: into, SourceVersion: 1, TargetVersion: 1,
		Confirm: "Школа №25", ReasonCode: "other", Comment: "  "})
	wantField(t, err, "comment", "required")
	_, err = m.request(owner, src, pitches.MergeInput{IntoID: into, SourceVersion: 1, TargetVersion: 1,
		Confirm: "Школа №25", ReasonCode: "duplicate", Comment: strings.Repeat("я", 1001)})
	wantField(t, err, "comment", "length")
	if n := m.count(t, `SELECT count(*) FROM approvals WHERE action = 'pitches.merge'`); n != 2 {
		t.Fatalf("запросов %d, ждали 2", n)
	}
	for _, id := range []uuid.UUID{src, pend, into} {
		if got := m.pitchState(t, id); !strings.Contains(got, " v1 ") || len(m.events(t, id)) != 0 {
			t.Fatalf("запрос изменил поле: %s", got)
		}
	}
}

// TestMergeConfirmNormalization — confirm сверяется с ключом названия исходного (R8, NFKC — решение 08.12, ruling
// контроллера): «№» ↔ «No», регистр, ё/е, латинские двойники, пробелы по краям — совпадает; «школа 25» (без «№») и
// «Школа №26» — 422 confirm_mismatch; название без букв и цифр — 422 всегда, даже на тот же ввод; NFKC-формы
// («Ⓐrena», полноширинные) — совпадают, как в ключе name_normalized (0031).
func TestMergeConfirmNormalization(t *testing.T) {
	t.Parallel()
	m := newMergeEnv(t)
	by := m.captain(t, "cn_author").UserID
	owner := m.member(t, perm.Owner)
	into := m.pitch(t, pitchestest.Pitch{By: by, Name: "Основное", Status: "published", Lat: center.Lat + 0.01})
	school := m.pitch(t, pitchestest.Pitch{By: by, Name: "Школа №25", Status: "published"})
	trees := m.pitch(t, pitchestest.Pitch{By: by, Name: "Ёлки", Status: "published", Lat: center.Lat + 0.001})
	bangs := m.pitch(t, pitchestest.Pitch{By: by, Name: "!!!", Status: "published", Lat: center.Lat + 0.002})
	arena := m.pitch(t, pitchestest.Pitch{By: by, Name: "Arena", Status: "published", Lat: center.Lat + 0.003})
	for _, c := range []struct {
		source  uuid.UUID
		confirm string
		ok      bool
	}{
		{school, "Школа №25", true},
		{school, "Школа No25", true},
		{school, "школа №25", true},
		{school, "ШКОЛА №25", true},
		{school, "Шкoлa №25", true}, // латинские o и a
		{school, "  Школа №25  ", true},
		{school, "школа 25", false},
		{school, "Школа №26", false},
		{school, "Школа", false},
		{trees, "елки", true},
		{trees, "ЁЛКИ", true},
		{trees, "ёлки!", true},
		{trees, "палки", false},
		{arena, "Ⓐrena", true}, // NFKC: буква в кружке — та же «a» ключа (голый normalize_text её выбросил бы)
		{arena, "ＡＲＥＮＡ", true},
		{bangs, "!!!", false},
		{bangs, "", false},
		{bangs, "???", false},
	} {
		_, err := m.request(owner, c.source, mergeIn(into, c.confirm))
		if c.ok && err != nil {
			t.Errorf("%q: %v", c.confirm, err)
		}
		if !c.ok {
			if err == nil {
				t.Errorf("%q: подтверждение прошло", c.confirm)
				continue
			}
			if p := problem(t, err); p.Status != http.StatusUnprocessableEntity || p.Code != pitches.CodeConfirmMismatch {
				t.Errorf("%q: %+v", c.confirm, p)
			}
		}
	}
}

// TestMergeApprove — подтверждение другим админом (§3.10 п. 5): исходное merged (merged_into_id, version + 1,
// reviewed_* опубликованного сохранены, у слитого pending — пусты: R6), строки фото удалены, объекты detached,
// открытые предложения closed с edit_decided {closed}, событие merged, аудит pitches.merged от подтверждающего
// (инициатор и approval_id — в after, комментарий — только в reason, названий нет); основное не меняется. Инициатор
// сам — 409 approval_self; модератор — 403; правка любого поля после запроса — failed (platform.approval_stale), поле
// не тронуто.
func TestMergeApprove(t *testing.T) {
	t.Parallel()
	m := newMergeEnv(t)
	ctx := context.Background()
	by := m.captain(t, "ma_author").UserID
	src := m.pitch(t, pitchestest.Pitch{By: by, Name: "Школа №25", Status: "published"})
	into := m.pitch(t, pitchestest.Pitch{By: by, Name: "Школа №25, коробка", Status: "published", Lat: center.Lat + 0.001})
	photo := m.photo(t, src, by, media.StateReady, testNow)
	prop := m.proposal(t, src, m.captain(t, "ma_prop").UserID, `{"has_parking": true}`, testNow)
	owner, admin := m.member(t, perm.Owner), m.member(t, perm.Admin)
	admin.Label = "Борис А."
	mod := m.member(t, perm.Moderator, m.city)

	ap, err := m.request(owner, src, pitches.MergeInput{IntoID: into, SourceVersion: 1, TargetVersion: 1,
		Confirm: "Школа №25", ReasonCode: "other", Comment: "Одна коробка"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.approve(owner, ap.ID)
	wantCode(t, err, http.StatusConflict, httpx.CodeApprovalSelf)
	_, err = m.approve(mod, ap.ID)
	wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	if got := m.pitchState(t, src); !strings.HasPrefix(got, "published v1 ") {
		t.Fatalf("отказ подтверждения изменил поле: %s", got)
	}

	done, err := m.approve(admin, ap.ID)
	if err != nil || done.Status != approvals.StatusExecuted {
		t.Fatalf("подтверждение: %+v %v", done, err)
	}
	if got := m.pitchState(t, src); got != "merged v2 reviewed=Модератор reject=-/- close=-" {
		t.Fatalf("исходное: %s", got)
	}
	var mergedInto uuid.UUID
	if err := m.owner.QueryRow(ctx, `SELECT merged_into_id FROM pitches WHERE id = $1`, src).Scan(&mergedInto); err != nil ||
		mergedInto != into {
		t.Fatalf("merged_into_id %v %v", mergedInto, err)
	}
	if got := m.pitchState(t, into); !strings.HasPrefix(got, "published v1 ") || len(m.events(t, into)) != 0 {
		t.Fatalf("основное изменилось: %s", got)
	}
	if n := m.count(t, `SELECT count(*) FROM pitch_photos WHERE pitch_id = $1`, src); n != 0 {
		t.Fatalf("строк фото слитого: %d", n)
	}
	if n := m.count(t, `SELECT count(*) FROM media_objects WHERE id = $1 AND state = 'detached'`, photo); n != 1 {
		t.Fatal("фото слитого не откреплено")
	}
	if n := m.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE id = $1 AND status = 'closed'`, prop); n != 1 {
		t.Fatal("предложение слитого не закрыто")
	}
	if evs := m.events(t, prop); len(evs) != 1 || evs[0].Type != pitches.EventEditDecided ||
		evs[0].Payload["decision"] != pitches.DecisionClosed {
		t.Fatalf("события предложения: %+v", evs)
	}
	evs := m.events(t, src)
	if len(evs) != 1 || evs[0].Type != pitches.EventMerged || evs[0].Version != 2 ||
		evs[0].Payload["pitch_id"] != src.String() || evs[0].Payload["into_pitch_id"] != into.String() ||
		evs[0].Payload["city_id"] != m.city.String() {
		t.Fatalf("события исходного: %+v", evs)
	}
	rows := m.audits(t, "pitches.merged")
	if len(rows) != 1 {
		t.Fatalf("аудит: %+v", rows)
	}
	r := rows[0]
	after := jsonOf(t, r.After)
	if r.ObjectID != src || r.ObjectType != "pitch" || r.ScopeCity != m.city || r.Label != "Борис А." ||
		r.Reason != "Одна коробка" || after["status"] != "merged" || after["merged_into_id"] != into.String() ||
		after["initiator_id"] != owner.StaffID.String() || after["approval_id"] != ap.ID.String() ||
		after["version"] != 2.0 || after["photos_detached"] != 1.0 || after["proposals_closed"] != 1.0 ||
		after["reason_code"] != "other" {
		t.Fatalf("аудит: %+v", r)
	}
	if strings.Contains(r.Before+r.After, "Школа") || strings.Contains(r.Before+r.After, "коробка") {
		t.Fatalf("свободный текст в before/after: %s %s", r.Before, r.After)
	}

	// слит pending: reviewed_* не появляются (R6 — «был опубликован» увидели бы все)
	pend := m.pitch(t, pitchestest.Pitch{By: by, Name: "Дубль", Lat: center.Lat + 0.002})
	ap, err = m.request(owner, pend, mergeIn(into, "Дубль"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.approve(admin, ap.ID); err != nil {
		t.Fatal(err)
	}
	if got := m.pitchState(t, pend); got != "merged v2 reviewed=- reject=-/- close=-" {
		t.Fatalf("слитый pending: %s", got)
	}
	if n := m.count(t, `SELECT count(*) FROM pitches WHERE id = $1 AND reviewed_at IS NULL`, pend); n != 1 {
		t.Fatal("у слитого pending reviewed_at")
	}

	// изменение версии любого поля до подтверждения — failed (stale), поля не тронуты
	for _, side := range []string{"source", "target"} {
		s := m.pitch(t, pitchestest.Pitch{By: by, Name: "Сквер " + side, Status: "published", Lat: center.Lat + 0.003})
		tg := m.pitch(t, pitchestest.Pitch{By: by, Name: "Сквер основной", Status: "published", Lat: center.Lat + 0.004})
		ap, err := m.request(owner, s, mergeIn(tg, "Сквер "+side))
		if err != nil {
			t.Fatal(err)
		}
		edited := s
		if side == "target" {
			edited = tg
		}
		if _, err := m.svc.Update(ctx, act(mod), edited, 1, pitches.Patch{HasParking: domain.Opt[bool]{Set: true,
			V: true}}); err != nil {
			t.Fatal(err)
		}
		out, err := m.approve(admin, ap.ID)
		if !errors.Is(err, approvals.ErrStale) || out.Status != approvals.StatusFailed {
			t.Fatalf("%s: %+v %v", side, out, err)
		}
		if got := m.approvalState(t, ap.ID); got != "failed/"+httpx.CodeApprovalStale {
			t.Fatalf("%s: запрос %s", side, got)
		}
		if got := m.pitchState(t, s); !strings.HasPrefix(got, "published ") {
			t.Fatalf("%s: исходное %s", side, got)
		}
	}
	if n := m.count(t, `SELECT count(*) FROM audit_log WHERE action = 'pitches.merged'`); n != 2 {
		t.Fatalf("аудит слияний: %d", n)
	}
}

// TestMergeCrossed — встречные слияния A→B и B→A (A.id < B.id), запросы созданы заранее (P-I3): внешняя транзакция
// держит A; подтверждение A→B встаёт в очередь на A, затем B→A — тоже на A (исполнитель берёт оба поля по
// возрастанию id и ничего не держит); после release первое исполняется, второе — failed (stale: основное слито), без
// 40P01. Порядок «исходное, потом основное» даёт 40P01 на каждом прогоне (подсадка в отчёте).
func TestMergeCrossed(t *testing.T) {
	t.Parallel()
	m := newMergeEnv(t)
	by := m.captain(t, "mx_author").UserID
	a := m.pitch(t, pitchestest.Pitch{By: by, Name: "Альфа", Status: "published"})
	b := m.pitch(t, pitchestest.Pitch{By: by, Name: "Бета", Status: "published", Lat: center.Lat + 0.001})
	if a.String() > b.String() {
		a, b = b, a
	}
	names := map[uuid.UUID]string{}
	for _, id := range []uuid.UUID{a, b} {
		var n string
		if err := m.owner.QueryRow(context.Background(), `SELECT name FROM pitches WHERE id = $1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		names[id] = n
	}
	owner, admin := m.member(t, perm.Owner), m.member(t, perm.Admin)
	ab, err := m.request(owner, a, mergeIn(b, names[a]))
	if err != nil {
		t.Fatal(err)
	}
	ba, err := m.request(owner, b, mergeIn(a, names[b]))
	if err != nil {
		t.Fatal(err)
	}

	release := pitchestest.HoldPitch(t, m.owner, a)
	var wg sync.WaitGroup
	var errAB, errBA error
	wg.Go(func() { _, errAB = m.approve(admin, ab.ID) })
	pitchestest.WaitLockWaiters(t, m.owner, 1)
	wg.Go(func() { _, errBA = m.approve(admin, ba.ID) })
	pitchestest.WaitLockWaiters(t, m.owner, 2)
	release()
	wg.Wait()
	noDeadlock(t, errAB, errBA)
	if errAB != nil || !errors.Is(errBA, approvals.ErrStale) {
		t.Fatalf("A→B: %v, B→A: %v", errAB, errBA)
	}
	if got := m.approvalState(t, ba.ID); got != "failed/"+httpx.CodeApprovalStale {
		t.Fatalf("B→A: %s", got)
	}
	if got := m.pitchState(t, a); !strings.HasPrefix(got, "merged v2 ") {
		t.Fatalf("A: %s", got)
	}
	if got := m.pitchState(t, b); !strings.HasPrefix(got, "published v1 ") {
		t.Fatalf("B: %s", got)
	}
}
