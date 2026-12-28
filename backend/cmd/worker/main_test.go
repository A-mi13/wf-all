package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	geojobs "wf/backend/internal/geo/jobs"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
)

// mailEnv — почта, кольцо identity и хранилище обязательны режиму воркера (разовым командам — нет); в тестах — адрес,
// на котором никто не слушает: письма не отправляются, пока модули не поставят задачу; хранилище — none.
var mailEnv = []string{"WORKER_MAIL_SMTP_ADDR=127.0.0.1:1", "WORKER_MAIL_FROM=WF <noreply@wf.local>", "WORKER_MAIL_SMTP_TLS=none",
	identityEnv, blobNone}

// blobNone — хранилище выключено (режим стенда).
const blobNone = "WORKER_BLOB_BACKEND=none"

// identityEnv — кольцо identity воркера (план I-2, Task 4): 32 нулевых байта в base64, только для тестов.
const identityEnv = "WORKER_IDENTITY_SECRET_KEYS=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// Режиму воркера кольцо identity обязательно (письма с кодами): нет или пусто — отказ старта до подключения к базе,
// ошибка называет ключ (база недостижима: иначе ошибка была бы о подключении).
func TestRunRequiresIdentityKeys(t *testing.T) {
	t.Parallel()
	// всё окружение воркера, кроме кольца identity (по префиксу, а не позиции в mailEnv — Task 4 m2)
	mail := slices.DeleteFunc(slices.Clone(mailEnv), func(kv string) bool {
		return strings.HasPrefix(kv, "WORKER_IDENTITY_SECRET_KEYS=")
	})
	if len(mail) != len(mailEnv)-1 {
		t.Fatalf("кольца identity в mailEnv нет: %q", mailEnv)
	}
	// битый ключ (не base64 32 байт) — тоже отказ старта до базы, а не ошибка первого письма (Task 19)
	for _, ring := range []string{"", "WORKER_IDENTITY_SECRET_KEYS=", "WORKER_IDENTITY_SECRET_KEYS=not-a-key"} {
		env := append(append([]string{}, mail...), "WORKER_DATABASE_URL=postgres://w@127.0.0.1:1/wf?connect_timeout=1")
		if ring != "" {
			env = append(env, ring)
		}
		if err := run(context.Background(), nil, env, io.Discard, io.Discard); err == nil ||
			!strings.Contains(err.Error(), "WORKER_IDENTITY_SECRET_KEYS") {
			t.Errorf("%q: err = %v", ring, err)
		}
	}
}

func TestRunFailsWithoutConfig(t *testing.T) {
	t.Parallel()
	err := run(context.Background(), nil, nil, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "WORKER_DATABASE_URL") {
		t.Fatalf("err = %v", err)
	}
}

// Пачка 0 зациклила бы Drain, нулевой опрос уронил бы NewTicker паникой: воркер отказывается
// стартовать до подключения к базе и называет ключ окружения.
func TestRunRejectsInvalidRelayConfig(t *testing.T) {
	t.Parallel()
	// Адрес недостижим: если проверка не сработает, ошибка будет о подключении, не о ключе.
	base := "WORKER_DATABASE_URL=postgres://w@127.0.0.1:1/wf?connect_timeout=1"
	for _, tc := range []struct{ kv, key string }{
		{"WORKER_RELAY_BATCH=0", "WORKER_RELAY_BATCH"},
		{"WORKER_RELAY_BATCH=-5", "WORKER_RELAY_BATCH"},
		{"WORKER_RELAY_POLL=0s", "WORKER_RELAY_POLL"},
		{"WORKER_RELAY_POLL=-1s", "WORKER_RELAY_POLL"},
	} {
		t.Run(tc.kv, func(t *testing.T) {
			err := run(context.Background(), nil, append(mailEnv, base, tc.kv), io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("err = %v, ждали ошибку с %s", err, tc.key)
			}
		})
	}
}

// Воркер поднимает relay: событие, лежавшее в outbox, становится опубликованным; по отмене
// ctx воркер останавливается без ошибки.
func TestRunPublishesPendingEventsAndStops(t *testing.T) {
	t.Parallel()
	url := dbtest.NewURL(t)
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.InTx(context.Background(), pool, func(ctx context.Context, _ pgx.Tx) error {
		_, err := events.Publish(ctx, events.Event{
			Type: "teams.member_joined", SchemaVersion: 1, AggregateType: "team",
			AggregateID: id.New(), AggregateVersion: 1, Payload: map[string]string{},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel) // run остановится и при падении теста до cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, nil, append(mailEnv, "WORKER_DATABASE_URL="+url), io.Discard, io.Discard) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var left int
		if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM outbox WHERE published_at IS NULL").Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("relay воркера не опубликовал событие")
		}
		time.Sleep(100 * time.Millisecond)
	}
	// периодика — общий список платформы (periodic.Jobs, P27): лидер-воркер ставит все четыре чистки
	for {
		var kinds int
		if err := pool.QueryRow(context.Background(), `SELECT count(DISTINCT kind) FROM river_job
			WHERE kind IN ('events.cleanup', 'ratelimit.cleanup', 'humancheck.cleanup', 'idempotency.cleanup')`).Scan(&kinds); err != nil {
			t.Fatal(err)
		}
		if kinds == 4 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("воркер поставил %d из 4 периодических чисток", kinds)
		}
		time.Sleep(100 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("остановка: %v", err)
	}
}

func TestReplayCommandValidatesArguments(t *testing.T) {
	t.Parallel()
	env := append(mailEnv, "WORKER_DATABASE_URL="+dbtest.NewURL(t))
	cases := map[string][]string{
		"неизвестная команда":   {"events", "rewind"},
		"нет --since":           {"events", "replay", "--type", "teams.member_joined", "--subscriber", "notify.roster"},
		"битое --since":         {"events", "replay", "--type", "teams.member_joined", "--subscriber", "notify.roster", "--since", "вчера"},
		"неизвестный подписчик": {"events", "replay", "--type", "teams.member_joined", "--subscriber", "notify.roster", "--since", "2026-10-01T00:00:00Z"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			if err := run(context.Background(), args, env, io.Discard, io.Discard); err == nil {
				t.Fatal("ждали ошибку")
			}
		})
	}
}

// Переигровка писем не шлёт: WORKER_MAIL_* ей не нужны — команда доходит до events.Replay.
func TestReplayDoesNotRequireMail(t *testing.T) {
	t.Parallel()
	env := []string{"WORKER_DATABASE_URL=" + dbtest.NewURL(t)}
	args := []string{"events", "replay", "--type", "teams.member_joined", "--subscriber", "notify.roster", "--since", "2026-10-01T00:00:00Z"}
	if err := run(context.Background(), args, env, io.Discard, io.Discard); !errors.Is(err, events.ErrUnknownSubscription) {
		t.Fatalf("err = %v — ждали отказ Replay (подписчика нет), а не требование почты", err)
	}
}

// Переигровка ставит задачу доставки: клиент только для вставки, созданный до реестра подписчиков, — тот же, что у
// Replay (план matches 1, R26). Второй запуск дубля не ставит.
func TestReplayInsertsDeliveries(t *testing.T) {
	t.Parallel()
	url := dbtest.NewURL(t)
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.InTx(context.Background(), pool, func(ctx context.Context, _ pgx.Tx) error {
		_, err := events.Publish(ctx, events.Event{
			Type: "identity.user_deleted", SchemaVersion: 1, AggregateType: "user",
			AggregateID: id.New(), AggregateVersion: 1, Payload: map[string]string{},
		})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	args := []string{"events", "replay", "--type", "identity.user_deleted", "--subscriber", "teams.members", "--since", "2026-10-01T00:00:00Z"}
	for _, want := range []string{"поставлено задач доставки: 1\n", "поставлено задач доставки: 0\n"} {
		var out bytes.Buffer
		if err := run(context.Background(), args, []string{"WORKER_DATABASE_URL=" + url}, &out, io.Discard); err != nil {
			t.Fatal(err)
		}
		if out.String() != want {
			t.Fatalf("вывод %q, ждали %q", out.String(), want)
		}
	}
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM river_job WHERE kind = 'events.deliver'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("задач events.deliver %d, ждали 1", n)
	}
}

// Воркеру почта обязательна: без WORKER_MAIL_* — отказ старта до подключения к базе.
func TestRunRequiresMail(t *testing.T) {
	t.Parallel()
	env := []string{"WORKER_DATABASE_URL=postgres://w@127.0.0.1:1/wf?connect_timeout=1"}
	if err := run(context.Background(), nil, env, io.Discard, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "WORKER_MAIL_SMTP_ADDR") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRejectsInvalidMailConfig(t *testing.T) {
	t.Parallel()
	env := []string{"WORKER_DATABASE_URL=postgres://w@127.0.0.1:1/wf?connect_timeout=1",
		"WORKER_MAIL_SMTP_ADDR=nohost", "WORKER_MAIL_FROM=WF <noreply@wf.local>"}
	err := run(context.Background(), nil, env, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "mail") {
		t.Fatalf("err = %v — битый адрес SMTP должен остановить старт до подключения к базе", err)
	}
}

// Источник GeoNames проверяется на старте, до подключения к базе: ошибка называет ключ.
func TestRunRejectsInvalidGeoNamesConfig(t *testing.T) {
	t.Parallel()
	base := "WORKER_DATABASE_URL=postgres://w@127.0.0.1:1/wf?connect_timeout=1"
	for _, tc := range []struct{ kv, key string }{
		{"WORKER_GEONAMES_BASE_URL=http://download.geonames.org", "WORKER_GEONAMES_BASE_URL"},
		{"WORKER_GEONAMES_BASE_URL=download.geonames.org", "WORKER_GEONAMES_BASE_URL"},
		{"WORKER_GEONAMES_MAX_COMPRESSED=0", "WORKER_GEONAMES_MAX_COMPRESSED"},
		{"WORKER_GEONAMES_MAX_UNCOMPRESSED=-1", "WORKER_GEONAMES_MAX_UNCOMPRESSED"},
		// дополнительный корень источника (Task 23): файла нет — отказ до базы, а не x509 на первом импорте
		{"WORKER_GEONAMES_CA_FILE=" + filepath.Join(t.TempDir(), "nope.pem"), "WORKER_GEONAMES_CA_FILE"},
	} {
		t.Run(tc.kv, func(t *testing.T) {
			err := run(context.Background(), []string{"geo", "import", "--country", "RU"}, []string{base, tc.kv}, io.Discard, io.Discard)
			if err == nil || !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("err = %v, ждали ошибку с %s", err, tc.key)
			}
		})
	}
}

func TestGeoImportCommandValidatesArguments(t *testing.T) {
	t.Parallel()
	env := []string{"WORKER_DATABASE_URL=" + dbtest.NewURL(t)}
	if err := run(context.Background(), []string{"geo", "import"}, env, io.Discard, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "--country") {
		t.Fatalf("без --country: %v", err)
	}
	if err := run(context.Background(), []string{"geo", "import", "--cuntry", "RU"}, env, io.Discard, io.Discard); err == nil {
		t.Fatal("неизвестный флаг принят")
	}
	if err := run(context.Background(), []string{"geo", "export"}, env, io.Discard, io.Discard); err == nil {
		t.Fatal("неизвестная команда принята")
	}
	// страны нет в справочнике — отказ до загрузки (адрес источника недостижим: дошли бы до сети —
	// ошибка была бы другой)
	env = append(env, "WORKER_GEONAMES_BASE_URL=https://127.0.0.1:1")
	if err := run(context.Background(), []string{"geo", "import", "--country", "ZZ"}, env, io.Discard, io.Discard); !errors.Is(err, geojobs.ErrCountryNotFound) {
		t.Fatalf("ZZ: %v", err)
	}
}

// geonamesTLS — выгрузка RU из выдержек testdata пакета source на TLS-сервере.
func geonamesTLS(t *testing.T) *httptest.Server {
	t.Helper()
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join("..", "..", "internal", "geo", "internal", "source", "testdata", name)) //nolint:gosec // выдержки GeoNames репо
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	zipOf := func(body []byte) []byte {
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		w, err := zw.Create("RU.txt")
		if err == nil {
			_, err = w.Write(body)
		}
		if err == nil {
			err = zw.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	files := map[string][]byte{
		"/export/dump/admin1CodesASCII.txt":  read("admin1CodesASCII.txt"),
		"/export/dump/RU.zip":                zipOf(read("RU.txt")),
		"/export/dump/alternatenames/RU.zip": zipOf(read("alternateNamesV2-RU.txt")),
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Итог команды: счётчики и перечень slug по каждой категории сверки; значения и длины списков
// (4/1/2/3) разные и ненулевые — перепутанное или потерянное поле не пройдёт.
func TestPrintGeoSummary(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	printGeoSummary(&out, "RU", geojobs.Summary{
		ImportID:       uuid.MustParse("c41bb0df-449d-46fe-bacd-e9dd35dd3395"),
		PlacesUpserted: 3, PlacesRemoved: 5, PlacesMissing: 7, PlacesSkipped: 2, NamesUpserted: 12,
		Linked: []string{"a", "a2", "a3", "a4"}, Ambiguous: []string{"b"}, NotFound: []string{"c", "d"},
		Conflict: []string{"e", "f", "g"},
	})
	got := out.String()
	for _, want := range []string{
		"импорт RU завершён, журнал geonames_imports c41bb0df-449d-46fe-bacd-e9dd35dd3395\n",
		"мест: 3, удалено: 5, пропало из источника (держит город): 7, названий: 12\n",
		"пропущено (таймзона): 2\n",
		"сверка городов: привязано 4, неоднозначно 1, не найдено 2, конфликт 3\n",
		"  неоднозначно: b\n", "  не найдено: c\n", "  не найдено: d\n",
		"  конфликт: e\n", "  конфликт: f\n", "  конфликт: g\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("нет строки %q в выводе:\n%s", want, got)
		}
	}
}

// Команда оператора импортирует синхронно в своём процессе: задачу River не ставит, почта не
// нужна, журнал — без сотрудника и без задачи, аудит — от operator. Часы машины оператора отстают на час —
// started_at строки всё равно по времени базы (ревью G7 m9, geojobs.OperatorClock).
// Кольца identity у команды нет (план I-2, Task 4): разовым командам оно не нужно, импорт без него проходит.
func TestGeoImportCommandRunsSynchronously(t *testing.T) {
	t.Parallel()
	url := dbtest.NewURL(t)
	srv := geonamesTLS(t)
	h := host{clock: clocktest.New(time.Now().Add(-time.Hour)), httpClient: srv.Client()}
	var out bytes.Buffer
	env := []string{"WORKER_DATABASE_URL=" + url, "WORKER_GEONAMES_BASE_URL=" + srv.URL}
	if err := runOn(context.Background(), h, []string{"geo", "import", "--country", "ru"}, env, &out, io.Discard); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "мест: 3") || !strings.Contains(out.String(), "пропущено (таймзона): 0") ||
		!strings.Contains(out.String(), "конфликт 0") {
		t.Fatalf("вывод:\n%s", out.String())
	}
	pool, err := pgxpool.New(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var places, jobs int
	var status, role string
	var skew time.Duration
	var startedBy *uuid.UUID
	var riverJob *int64
	if err := pool.QueryRow(context.Background(), `SELECT
		(SELECT count(*) FROM geonames_places),
		(SELECT count(*) FROM river_job WHERE kind = 'geo.import'),
		(SELECT status FROM geonames_imports),
		(SELECT started_by FROM geonames_imports),
		(SELECT river_job_id FROM geonames_imports),
		(SELECT actor_role FROM audit_log WHERE action = 'geo.import'),
		(SELECT now() - started_at FROM geonames_imports)`).
		Scan(&places, &jobs, &status, &startedBy, &riverJob, &role, &skew); err != nil {
		t.Fatal(err)
	}
	if skew < 0 || skew > time.Minute {
		t.Errorf("started_at строки оператора отстоит от времени базы на %s — часы машины оператора", skew)
	}
	if places != 3 || jobs != 0 || status != "succeeded" || startedBy != nil || riverJob != nil || role != "operator" {
		t.Fatalf("мест %d, задач %d, журнал %s %v %v, аудит %q", places, jobs, status, startedBy, riverJob, role)
	}
}

// WORKER_GEONAMES_CA_FILE (план B, Task 23): без подставленного клиента воркер собирает свой — системные корни плюс
// корень из файла; сервер с тестовым сертификатом httptest (как фикстура живого e2e) принят, импорт проходит.
// Без ключа тот же сервер — x509 (не вакуумно: системные корни ему не доверяют).
func TestGeoImportCommandTrustsCAFile(t *testing.T) {
	t.Parallel()
	srv := geonamesTLS(t)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	h := host{clock: clocktest.New(time.Now())}
	args := []string{"geo", "import", "--country", "RU"}
	base := []string{"WORKER_DATABASE_URL=" + dbtest.NewURL(t), "WORKER_GEONAMES_BASE_URL=" + srv.URL}
	var out bytes.Buffer
	if err := runOn(context.Background(), h, args, base, &out, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "x509") {
		t.Fatalf("без корня: err = %v, ждали x509", err)
	}
	out.Reset()
	if err := runOn(context.Background(), h, args, append(base, "WORKER_GEONAMES_CA_FILE="+ca), &out, io.Discard); err != nil {
		t.Fatalf("с корнем из файла: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "мест: 3") {
		t.Fatalf("вывод:\n%s", out.String())
	}
}

// geo 1 Task 11 M4: лишние позиционные аргументы разовых команд, неизвестная команда, неизвестный флаг и нет
// обязательного флага — ошибка использования: usage в тексте, код выхода 2 (как у admin-api); прочие отказы — 1.
func TestCommandUsageErrors(t *testing.T) {
	t.Parallel()
	env := []string{"WORKER_DATABASE_URL=" + dbtest.NewURL(t)}
	for _, args := range [][]string{
		{"geo", "import", "--country", "RU", "лишнее"},
		{"geo", "import", "лишнее", "--country", "RU"},
		{"events", "replay", "--type", "geo.city_linked", "--subscriber", "a.b", "--since", "2026-10-01T00:00:00Z", "лишнее"},
		{"geo", "import"},
		{"geo", "import", "--cuntry", "RU"},
		{"geo", "export"},
		{"events", "replay", "--type", "geo.city_linked"},
	} {
		err := run(context.Background(), args, env, io.Discard, io.Discard)
		if !errors.Is(err, errUsage) || exitCode(err) != 2 || !strings.Contains(err.Error(), "geo import --country") {
			t.Errorf("%q: %v (код %d)", args, err, exitCode(err))
		}
	}
	if code := exitCode(geojobs.ErrCountryNotFound); code != 1 {
		t.Fatalf("прочий отказ: код %d", code)
	}
}

// Предупреждение SMTP opportunistic на нелокальном хосте — в журнал воркера (logOut в формате WORKER_LOG_FORMAT), а не
// стандартным логгером до slog.SetDefault (ревью плана C, m2).
func TestRunWarnsOpportunisticSMTPInServiceLog(t *testing.T) {
	t.Parallel()
	var logBuf bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	env := []string{"WORKER_DATABASE_URL=postgres://w@127.0.0.1:1/wf?connect_timeout=1", "WORKER_LOG_FORMAT=json", identityEnv,
		"WORKER_MAIL_SMTP_ADDR=smtp.example.com:587", "WORKER_MAIL_FROM=WF <noreply@wf.local>", "WORKER_MAIL_SMTP_TLS=opportunistic", blobNone}
	if err := run(ctx, nil, env, io.Discard, &logBuf); err == nil {
		t.Fatal("база недостижима, а run вернул nil")
	}
	if out := logBuf.String(); !strings.Contains(out, `"level":"WARN"`) || !strings.Contains(out, "opportunistic") ||
		!strings.Contains(out, "smtp.example.com") {
		t.Fatalf("нет предупреждения opportunistic в журнале воркера: %q", out)
	}
}

// Ревью m4: SIGTERM, пока открывается пул (холодный старт Neon, ping — секунды), — штатная остановка: run = nil
// (код выхода 0), а не «db: ping: context canceled». Без отмены та же недостижимая база — ошибка подключения.
func TestRunStopsDuringDBOpen(t *testing.T) {
	t.Parallel()
	env := append(slices.Clone(mailEnv), "WORKER_DATABASE_URL=postgres://w@127.0.0.1:1/wf?connect_timeout=1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := run(ctx, nil, env, io.Discard, io.Discard); err != nil {
		t.Fatalf("отмена во время открытия пула: %v", err)
	}
	if err := run(context.Background(), nil, env, io.Discard, io.Discard); err == nil ||
		!strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("без отмены err = %v, ждали ошибку подключения", err)
	}
}
