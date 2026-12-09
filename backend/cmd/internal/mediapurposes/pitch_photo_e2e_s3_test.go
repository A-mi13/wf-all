package mediapurposes

// Живой путь фото поля на dev-Garage (план pitches, Task 6; спека pitches §3.5, §12 «Фото»): `bash scripts/s3.sh up`
// и `eval "$(bash scripts/s3.sh env)"`; без переменных — пропуск, при CI=true — падение (blobtest.S3Env). Здесь, а не
// в internal/pitches: исполнитель media.process (media/jobs) модулю pitches импортировать нельзя
// (archtest.TestModuleImportsRespectBoundaries), а этот пакет — реестр целей бинарников: проверяется боевой реестр.

import (
	"bytes"
	"context"
	"image"
	"image/color"
	imgpng "image/png"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/media/intx"
	"wf/backend/internal/media/jobs"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/blob"
	"wf/backend/internal/platform/blob/blobopen"
	"wf/backend/internal/platform/blob/blobtest"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/config"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/ratelimit"
	"wf/backend/internal/platform/testkit/dbtest"
)

// s3WebBase — публичный адрес вариантов: сайт бакета wf-pub (порт — WF_S3_WEB_PORT, как у scripts/s3.sh).
func s3WebBase() string {
	port := os.Getenv("WF_S3_WEB_PORT")
	if port == "" {
		port = "13902"
	}
	return "http://" + blobtest.S3BucketPub + ".web.localhost:" + port + "/"
}

func s3Open(t *testing.T, env blobtest.S3, k blobtest.S3Key) blob.Opened {
	t.Helper()
	o, err := blobopen.Open(context.Background(), config.Blob{
		Backend: "s3", S3Endpoint: env.Endpoint, S3PublicEndpoint: env.PublicEndpoint, S3Region: env.Region,
		S3BucketIn: blobtest.S3BucketIn, S3BucketPub: blobtest.S3BucketPub, S3BucketPriv: blobtest.S3BucketPriv,
		S3AccessKey: k.AccessKey, S3SecretKey: k.SecretKey, MediaPublicBaseURL: s3WebBase(),
	}, clock.System)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// rolePool — пул той же базы под ролью role (права grants.sql применены NewPoolsAs).
func rolePool(t *testing.T, owner *pgxpool.Pool, role string) *pgxpool.Pool {
	t.Helper()
	cfg := owner.Config().Copy()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE "+pgx.Identifier{role}.Sanitize())
		return err
	}
	p, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.NRGBA{R: uint8(x * 4), G: uint8(y * 4), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := imgpng.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// postTicket — форма POST по билету, как у клиента: поля билета, файл последним полем "file".
func postTicket(t *testing.T, tk media.Ticket, body []byte) (int, string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range tk.Fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := w.CreateFormFile("file", "upload")
	if err == nil {
		_, err = fw.Write(body)
	}
	if err == nil {
		err = w.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), tk.Method, tk.URL, &buf)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, string(msg)
}

// fetch — GET адреса; *.localhost соединяется с 127.0.0.1 с исходным Host (резолвер Windows *.localhost не знает).
func fetch(t *testing.T, raw string) (int, http.Header, []byte) {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	host := u.Host
	if name, port, ok := strings.Cut(u.Host, ":"); ok && strings.HasSuffix(name, ".localhost") {
		u.Host = "127.0.0.1:" + port
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, b
}

// Фото поля на S3 (план pitches Task 6): боевой реестр (pitch_photo), ключи процессов по R2. Капитан города —
// StartPhotoUpload (билет api) → форма POST в Garage → AttachPhoto (HEAD входящего, AttachInTx) → media.process
// воркером → ready, все три варианта WebP по публичному адресу сайта бакета → DeletePhoto → объект detached.
func TestPitchPhotoE2ES3(t *testing.T) {
	t.Parallel()
	env := blobtest.S3Env(t)
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	pools := dbtest.NewPoolsAs(t, "api")
	reg, err := Registry()
	if err != nil {
		t.Fatal(err)
	}
	apiBlob, workerBlob := s3Open(t, env, env.API), s3Open(t, env, env.Worker)
	ms, err := media.New(media.Deps{Pool: pools.As, Clock: clock.System, Registry: reg, Blob: apiBlob,
		Limiter: ratelimit.NewPG(pools.As, clock.System, ratelimit.Players), Log: log})
	if err != nil {
		t.Fatal(err)
	}
	ins, err := river.NewClient(riverpgxv5.New(pools.As), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	mtx, err := intx.New(intx.Deps{Clock: clock.System, Registry: reg, River: ins, PublicBaseURL: apiBlob.PublicBaseURL,
		Log: log})
	if err != nil {
		t.Fatal(err)
	}
	svc := pitches.New(pitches.Deps{DB: pools.As, Clock: clock.System, Geo: geo.New(pools.As), Media: ms, MediaTx: mtx})
	pw, err := jobs.NewProcessWorker(jobs.WorkerDeps{Pool: rolePool(t, pools.Owner, "worker"), Clock: clock.System,
		Registry: reg, Blob: workerBlob, Check: Check(), Log: log})
	if err != nil {
		t.Fatal(err)
	}

	city, err := pitchestest.SeedCity(ctx, pools.Owner, pitchestest.City{Code: "XA", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	author, err := pitchestest.SeedUser(ctx, pools.Owner, "s3_author")
	if err != nil {
		t.Fatal(err)
	}
	pitchID, err := pitchestest.SeedPitch(ctx, pools.Owner, pitchestest.Pitch{CityID: city, By: author,
		Status: "published", Lat: 45.0, Lon: 41.9})
	if err != nil {
		t.Fatal(err)
	}
	captain, err := pitchestest.SeedCaptain(ctx, pools.Owner, "s3_captain", city)
	if err != nil {
		t.Fatal(err)
	}

	data := testPNG(t, 64, 48)
	tk, err := svc.StartPhotoUpload(ctx, captain, pitchID, media.Declared{ContentType: "image/png",
		Bytes: int64(len(data))})
	if err != nil {
		t.Fatalf("StartPhotoUpload: %v", err)
	}
	oid := tk.UploadID
	t.Cleanup(func() {
		c := context.Background()
		_ = workerBlob.Buckets.In.Delete(c, oid.String())
		_ = workerBlob.Buckets.Pub.List(c, oid.String()+"/", func(key string) error {
			return workerBlob.Buckets.Pub.Delete(c, key)
		})
	})
	if status, msg := postTicket(t, tk, data); status != http.StatusNoContent {
		t.Fatalf("загрузка по билету: %d %s", status, msg)
	}
	got, err := svc.AttachPhoto(ctx, captain, pitchID, oid, "")
	if err != nil {
		t.Fatalf("AttachPhoto: %v", err)
	}
	if len(got.Photos) != 1 || got.Photos[0].ID != oid || got.Photos[0].Image.State != media.StateProcessing {
		t.Fatalf("после прикрепления: %+v", got.Photos)
	}

	job := &river.Job[jobs.ProcessArgs]{JobRow: &rivertype.JobRow{ID: 1, Attempt: 1, MaxAttempts: 10,
		Kind: "media.process"}, Args: jobs.ProcessArgs{V: 1, ObjectID: oid}}
	if err := pw.Work(ctx, job); err != nil {
		t.Fatalf("media.process: %v", err)
	}
	card, err := svc.Get(ctx, captain, pitchID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(card.Photos) != 1 || card.Photos[0].Image.State != media.StateReady {
		t.Fatalf("после обработки: %+v", card.Photos)
	}
	for _, v := range pitches.Purpose().Variants {
		vv := card.Photos[0].Image.Variants[v.Name]
		if want := s3WebBase() + oid.String() + "/" + v.Name + ".webp"; vv.URL != want || vv.ContentType != "image/webp" ||
			vv.Width != 64 || vv.Height != 48 {
			t.Fatalf("вариант %s: %+v, ждали адрес %q", v.Name, vv, want)
		}
		status, hdr, b := fetch(t, vv.URL)
		if status != http.StatusOK || hdr.Get("Content-Type") != "image/webp" || len(b) < 12 ||
			string(b[:4]) != "RIFF" || string(b[8:12]) != "WEBP" {
			t.Fatalf("сайт бакета %s: %d %v", v.Name, status, hdr)
		}
	}

	after, err := svc.DeletePhoto(ctx, captain, pitchID, oid, "")
	if err != nil {
		t.Fatalf("DeletePhoto: %v", err)
	}
	if len(after.Photos) != 0 {
		t.Fatalf("после удаления: %+v", after.Photos)
	}
	var state string
	if err := pools.Owner.QueryRow(ctx, `SELECT state FROM media_objects WHERE id = $1`, oid).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != string(media.StateDetached) {
		t.Fatalf("объект после удаления: %s", state)
	}
	if n := countRows(t, pools.Owner, `SELECT count(*) FROM river_job WHERE kind = 'media.purge'`); n == 0 {
		t.Fatal("нет задачи media.purge")
	}
}

func countRows(t *testing.T, p *pgxpool.Pool, q string) int {
	t.Helper()
	var n int
	if err := p.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
