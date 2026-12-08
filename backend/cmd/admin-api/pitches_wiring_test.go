package main

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"wf/backend/internal/pitches/pitchestest"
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
