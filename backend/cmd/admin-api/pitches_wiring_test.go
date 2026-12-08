package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/httpapi/admin"
	"wf/backend/internal/media"
	pitchesmod "wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/clock"
)

// Сборка pitches в admin-api (план pitches, Task 8, R17): wirePitches после newMedia собирает хендлер на том же
// media-ките, что у сервера (MediaTx не nil — решения модератора с фото, Task 9); проверка реестра — отдельный шаг
// после неё.
func TestWirePitchesUsesMediaKit(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	a := e.assemble()
	env := e.environ("ADMIN_BLOB_BACKEND=fs", "ADMIN_BLOB_FS_ROOT="+t.TempDir(),
		"ADMIN_BLOB_FS_BASE_URL=http://127.0.0.1:8080", "ADMIN_BLOB_DEV_SIGN_KEY="+e.key)
	b, reg, err := openBlob(context.Background(), env, clock.System)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	mk, err := newMedia(log, a.deps.Pool, b, reg, a.deps.Clock, a.deps.Limiter, a.deps.River)
	if err != nil {
		t.Fatal(err)
	}
	if a.pitches != nil {
		t.Fatal("assemble собрал pitches — ему нужен media-кит сервера (R17)")
	}
	wirePitches(&a, mk, log)
	d := a.pitchesDeps
	if a.pitches == nil || d.MediaTx == nil || d.MediaTx != mk.tx || d.Media != mk.svc || d.DB != a.deps.Pool ||
		d.StaffLinks == nil || d.Geo == nil {
		t.Fatalf("pitches собран не на media-ките сервера: %+v", d)
	}
	if err := a.validate(); err != nil {
		t.Fatal(err)
	}
	// Task 10: действие pitches.merge — в реестре собранного admin-api (wirePitches, R17)
	if acts := a.reg.Actions(); !slices.Contains(acts, pitchesmod.ActionMerge) {
		t.Fatalf("в реестре нет %s: %v", pitchesmod.ActionMerge, acts)
	}
	// без хука замка акторов (его ставит staff) проверка реестра отказывает с именем действия
	bare := approvals.NewRegistry()
	bare.SetInitiatorCheck(func(context.Context, pgx.Tx, approvals.Approval) error { return nil })
	a.pitches.RegisterApprovals(bare, approvals.New(a.deps.Pool, clock.System, bare))
	if err := (&assembly{reg: bare}).validate(); err == nil || !strings.Contains(err.Error(), pitchesmod.ActionMerge) {
		t.Fatalf("validate без хука замка акторов: %v", err)
	}
}

// Слияние на собранном сервере (Task 10): запрос владельцем — 202, подтверждение другим админом через
// approveApproval — 200 executed на настоящих проверке инициатора и замке акторов staff; фото слитого откреплено
// (MediaTx сборки не nil). Повтор mergePitch и publishPitch тем же Idempotency-Key — тот же ответ без второй записи
// (ревью Task 9). q с невалидным UTF-8 — 400 query.q, а не 500.
func TestServerMergePitch(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	ctx := context.Background()
	city, err := pitchestest.SeedCity(ctx, e.owner, pitchestest.City{Code: "XA", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	by, err := pitchestest.SeedUser(ctx, e.owner, "merge_author")
	if err != nil {
		t.Fatal(err)
	}
	src, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: city, By: by, Name: "Школа №25",
		Status: "published", Lat: 45.0, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	into, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: city, By: by, Name: "Основное",
		Status: "published", Lat: 45.001, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: city, By: by, Name: "Новое",
		Lat: 45.002, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	photo, err := pitchestest.SeedPhoto(ctx, e.owner, src, by, media.StateReady, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	_, olga := e.staffSession("olga@wf.example", "owner")
	_, boris := e.staffSession("boris@wf.example", "admin")
	e.extra = []string{"ADMIN_BLOB_BACKEND=fs", "ADMIN_BLOB_FS_ROOT=" + t.TempDir(),
		"ADMIN_BLOB_FS_BASE_URL=http://127.0.0.1:8080", "ADMIN_BLOB_DEV_SIGN_KEY=" + e.key}
	cancel, done := e.startServer()

	mergeBody := `{"into_pitch_id":"` + into.String() + `","source_version":1,"target_version":1,"confirm":"школа №25"}`
	key := uuid.NewString()
	code, body := e.requestKey(http.MethodPost, "/v1/pitches/"+src.String()+"/merge", olga, mergeBody, key)
	if code != http.StatusAccepted || !strings.Contains(body, `"action":"pitches.merge"`) {
		t.Fatalf("merge: %d %s", code, body)
	}
	code2, body2 := e.requestKey(http.MethodPost, "/v1/pitches/"+src.String()+"/merge", olga, mergeBody, key)
	if code2 != code || !sameJSON(t, body, body2) || e.count(`SELECT count(*) FROM approvals WHERE action = 'pitches.merge'`) != 1 {
		t.Fatalf("повтор merge: %d %s", code2, body2)
	}
	var apID uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT id FROM approvals WHERE action = 'pitches.merge'`).Scan(&apID); err != nil {
		t.Fatal(err)
	}
	if code, body := e.request(http.MethodPost, "/v1/approvals/"+apID.String()+"/approve", boris, `{}`); code != http.StatusOK ||
		!strings.Contains(body, `"executed"`) {
		t.Fatalf("approve: %d %s", code, body)
	}
	if e.count(`SELECT count(*) FROM pitches WHERE id = $1 AND status = 'merged' AND merged_into_id = $2`, src, into) != 1 ||
		e.count(`SELECT count(*) FROM pitch_photos WHERE pitch_id = $1`, src) != 0 ||
		e.count(`SELECT count(*) FROM media_objects WHERE id = $1 AND state = 'detached'`, photo) != 1 {
		t.Fatal("слияние не исполнено или фото не откреплено")
	}

	// повтор решения модератора тем же ключом — тот же ответ, вторая запись не создаётся
	pkey := uuid.NewString()
	pub := `{"version":1,"photo_ids":[]}`
	code, body = e.requestKey(http.MethodPost, "/v1/pitches/"+pending.String()+"/publish", olga, pub, pkey)
	if code != http.StatusOK || !strings.Contains(body, `"status":"published"`) {
		t.Fatalf("publish: %d %s", code, body)
	}
	code2, body2 = e.requestKey(http.MethodPost, "/v1/pitches/"+pending.String()+"/publish", olga, pub, pkey)
	if code2 != code || !sameJSON(t, body, body2) ||
		e.count(`SELECT count(*) FROM audit_log WHERE action = 'pitches.published' AND object_id = $1`, pending) != 1 ||
		e.count(`SELECT count(*) FROM pitches WHERE id = $1 AND version = 2`, pending) != 1 {
		t.Fatalf("повтор publish: %d %s", code2, body2)
	}

	// q с невалидным UTF-8 валидатор контракта пропускает — сценарий отвечает 400 по query.q
	if code, body := e.request(http.MethodGet, "/v1/pitches?city_id="+city.String()+"&q=%FF", olga, ""); code != http.StatusBadRequest ||
		!strings.Contains(body, `"query.q"`) {
		t.Fatalf("q=%%FF: %d %s", code, body)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("остановка: %v", err)
	}
}

// Собранный сервер (run) отвечает на чтения pitches настоящими ручками, а не 501: очередь с полем на проверке
// (хранилища нет — photos_available: false), карточка поля.
func TestServerServesPitchQueue(t *testing.T) {
	t.Parallel()
	e := newTestEnv(t)
	ctx := context.Background()
	city, err := pitchestest.SeedCity(ctx, e.owner, pitchestest.City{Code: "XA", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	by, err := pitchestest.SeedUser(ctx, e.owner, "wiring_author")
	if err != nil {
		t.Fatal(err)
	}
	pid, err := pitchestest.SeedPitch(ctx, e.owner, pitchestest.Pitch{CityID: city, By: by, Name: "Коробка у школы",
		Lat: 45.0, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	_, tok := e.staffSession("olga@wf.example", "owner")
	cancel, done := e.startServer()
	code, body := e.request(http.MethodGet, "/v1/pitches/queue?limit=100", tok, "")
	if code != http.StatusOK || !strings.Contains(body, pid.String()) || !strings.Contains(body, `"photos_available":false`) {
		t.Fatalf("очередь: %d %s", code, body)
	}
	if code, body := e.request(http.MethodGet, "/v1/pitches/"+pid.String(), tok, ""); code != http.StatusOK ||
		!strings.Contains(body, `"name":"Коробка у школы"`) {
		t.Fatalf("карточка: %d %s", code, body)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("остановка: %v", err)
	}
}

// requestKey — мутация к поднятому admin-api с заданным Idempotency-Key (повтор того же действия).
func (e *testEnv) requestKey(method, path, tok, body, key string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, "http://"+e.addr+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(&http.Cookie{Name: admin.CookieName(true), Value: tok, Path: "/", HttpOnly: true, Secure: true,
		SameSite: http.SameSiteStrictMode})
	req.Header.Set("Origin", testOrigin)
	req.Header.Set("X-WF-Admin", "1")
	req.Header.Set("Idempotency-Key", key)
	resp, err := (&http.Client{Transport: &http.Transport{DisableKeepAlives: true}}).Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// sameJSON — тела равны как JSON (повтор по ключу отдаёт сохранённое тело из jsonb: порядок ключей и пробелы другие).
func sameJSON(t *testing.T, a, b string) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal([]byte(a), &x); err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	if err := json.Unmarshal([]byte(b), &y); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}
