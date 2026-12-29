package grants_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/grants"
	"wf/backend/internal/platform/testkit/dbtest"
)

// Страж спеки бэкенда §12.7 и спеки «Сотрудники и админка geo» §3.3 (D3): под api и worker нельзя
// прочитать staff_* и approvals, под api — изменить audit_log, под worker — прочитать credentials (кроме
// user_id для удаления). admin-api исполняет задачи River очереди staff — права на служебные таблицы
// River у admin как у воркера. credentials с 0025 есть в схеме (CREATE … IF NOT EXISTS — пусто; права identity
// целиком — grants_identity_test.go); пробные последовательности тест создаёт сам: правило должно сработать по
// имени. Перед Apply тест раздаёт
// всем ролям всё на проверяемые объекты — так отказы доказывают, что Apply права отзывает, а не просто
// не выдаёт (свежий кластер широких умолчаний не имеет).
func TestRolePrivileges(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	for _, ddl := range []string{
		"CREATE TABLE IF NOT EXISTS credentials (user_id uuid, password_hash text)",
		"CREATE SEQUENCE IF NOT EXISTS staff_probe_seq",
		"CREATE SEQUENCE IF NOT EXISTS approvals_probe_seq",
		"GRANT ALL ON credentials, audit_log, event_inbox, outbox, goose_db_version, idempotency_keys, river_job, river_leader, " +
			"river_queue, river_notification TO api, admin, worker",
		"GRANT ALL ON countries, regions, cities, districts, country_names, region_names, city_names, city_slug_history, " +
			"geonames_imports, geonames_places, geonames_place_names, geonames_admin1, geonames_admin1_names, app_versions " +
			"TO api, admin, worker",
		"GRANT ALL ON staff_accounts, staff_roles, staff_role_cities, staff_mfa, staff_recovery_codes, staff_invites, " +
			"staff_sessions, staff_idempotency_keys, staff_rate_limits, approvals TO api, admin, worker",
		"GRANT ALL ON rate_limits, humancheck_spent TO api, admin, worker",
		"GRANT ALL ON SEQUENCE staff_probe_seq, approvals_probe_seq TO api, admin, worker",
	} {
		if _, err := db.ExecContext(ctx, ddl); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 { // идемпотентность: второй прогон не падает и не меняет итог
		if err := grants.Apply(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		role, sql string
		allowed   bool
	}{
		{"api", "UPDATE audit_log SET reason = reason", false},
		{"api", "DELETE FROM audit_log", false},
		{"api", "SELECT 1 FROM audit_log", false},
		{"api", "INSERT INTO audit_log (action, object_type, actor_role) VALUES ('test.probe', 'probe', 'system')", true},
		{"api", "SELECT 1 FROM event_inbox", false},
		{"api", "SELECT 1 FROM outbox", false},
		// версия схемы (план C, R3): admin-api и воркер ждут её при старте — читают все, пишет только мигратор
		{"api", "SELECT max(version_id) FROM goose_db_version WHERE is_applied", true},
		{"admin", "SELECT max(version_id) FROM goose_db_version WHERE is_applied", true},
		{"worker", "SELECT max(version_id) FROM goose_db_version WHERE is_applied", true},
		{"api", "INSERT INTO goose_db_version (version_id, is_applied) VALUES (999999, true)", false},
		{"admin", "INSERT INTO goose_db_version (version_id, is_applied) VALUES (999999, true)", false},
		{"worker", "INSERT INTO goose_db_version (version_id, is_applied) VALUES (999999, true)", false},
		{"api", "UPDATE goose_db_version SET is_applied = is_applied WHERE false", false},
		{"admin", "UPDATE goose_db_version SET is_applied = is_applied WHERE false", false},
		{"worker", "UPDATE goose_db_version SET is_applied = is_applied WHERE false", false},
		{"api", "DELETE FROM goose_db_version WHERE false", false},
		{"admin", "DELETE FROM goose_db_version WHERE false", false},
		{"worker", "DELETE FROM goose_db_version WHERE false", false},
		{"admin", "TRUNCATE goose_db_version", false},
		{"api", "SELECT 1 FROM feature_flags", true},
		{"admin", "SELECT 1 FROM audit_log", true},
		{"admin", "UPDATE audit_log SET reason = reason", false},
		// SELECT 1 под колоночным правом (user_id) PostgreSQL пропускает — проверяем полную строку
		{"worker", "SELECT * FROM credentials", false},
		{"worker", "SELECT password_hash FROM credentials", false},
		// WHERE читает user_id — без SELECT (user_id) удаление аккаунта упало бы с 42501
		{"worker", "DELETE FROM credentials WHERE user_id = gen_random_uuid()", true},
		{"worker", "SELECT 1 FROM event_inbox", true},
		// рантайм воркера: relay забирает пачку outbox, River держит лидерство и очереди
		{"worker", "SELECT 1 FROM outbox FOR UPDATE SKIP LOCKED", true},
		{"worker", "SELECT 1 FROM river_leader", true},
		{"worker", "SELECT 1 FROM river_queue", true},
		// River на лидере ежедневно переиндексирует river_job (REINDEX … CONCURRENTLY) — нужен
		// MAINTAIN; обычный REINDEX проверяет то же право и допустим в транзакции
		{"worker", "REINDEX INDEX river_job_kind", true},
		{"api", "REINDEX INDEX river_job_kind", false},
		// рантайм API: публикация события в транзакции запроса
		{"api", "INSERT INTO outbox (id, event_type, schema_version, aggregate_type, aggregate_id, aggregate_version, payload) " +
			"VALUES (gen_random_uuid(), 'test.probe', 1, 'probe', gen_random_uuid(), 1, '{}')", true},
		{"api", "SELECT 1 FROM river_leader", false},
		// край платформы (план 3/3): API считает лимиты, тратит решения PoW, ведёт ключи
		// идемпотентности; воркер чистит просроченное
		{"api", "INSERT INTO rate_limits (key, tat) VALUES ('probe', now()) ON CONFLICT (key) DO UPDATE SET tat = excluded.tat", true},
		{"api", "SELECT tat FROM rate_limits WHERE key = 'probe'", true},
		{"api", "INSERT INTO humancheck_spent (signature, expires_at) VALUES ('probe', now()) ON CONFLICT DO NOTHING", true},
		{"api", "INSERT INTO idempotency_keys (user_id, key, endpoint, request_hash) VALUES (gen_random_uuid(), 'probe', '/p', 'h')", true},
		{"api", "UPDATE idempotency_keys SET response_status = 200, response_headers = '{}' WHERE false", true},
		{"worker", "DELETE FROM rate_limits WHERE tat < now()", true},
		{"worker", "DELETE FROM humancheck_spent WHERE expires_at < now()", true},
		{"worker", "DELETE FROM idempotency_keys WHERE expires_at < now()", true},
		{"api", "DELETE FROM rate_limits WHERE tat < now()", true},
		{"worker", "INSERT INTO rate_limits (key, tat) VALUES ('probe', now()) ON CONFLICT (key) DO UPDATE SET tat = excluded.tat", true},
		// лимиты admin-api — своя таблица (план B, R2): api с DML на них стирал бы счётчики перебора входа
		// сотрудника (email:<hmac>, staff_auth) или закрывал вход всем большим tat; у admin на rate_limits
		// ничего (admin-api туда не ходит; периодику ratelimit.cleanup лидер только ставит в river_job)
		{"admin", "INSERT INTO staff_rate_limits (key, tat) VALUES ('probe', now()) ON CONFLICT (key) DO UPDATE SET tat = excluded.tat", true},
		{"admin", "SELECT tat FROM staff_rate_limits WHERE key = 'probe'", true},
		{"admin", "UPDATE staff_rate_limits SET tat = tat WHERE false", true},
		{"admin", "DELETE FROM staff_rate_limits WHERE tat < now()", true},
		{"api", "SELECT 1 FROM staff_rate_limits", false},
		{"api", "INSERT INTO staff_rate_limits (key, tat) VALUES ('probe', now())", false},
		{"api", "UPDATE staff_rate_limits SET tat = tat WHERE false", false},
		{"api", "DELETE FROM staff_rate_limits WHERE false", false},
		{"worker", "SELECT 1 FROM staff_rate_limits", false},
		{"worker", "DELETE FROM staff_rate_limits WHERE tat < now()", false},
		{"admin", "SELECT 1 FROM rate_limits", false},
		{"admin", "INSERT INTO rate_limits (key, tat) VALUES ('probe', now()) ON CONFLICT (key) DO UPDATE SET tat = excluded.tat", false},
		{"admin", "UPDATE rate_limits SET tat = tat WHERE false", false},
		{"admin", "DELETE FROM rate_limits WHERE tat < now()", false},
		// ключи идемпотентности admin-api — своя таблица (финальное ревью I-1): ответы сотрудников с ПД
		// читает, пишет и чистит только admin; api и worker — ничего (api иначе читал бы почты и имена,
		// подменял сохранённый ответ и снимал ключ)
		{"admin", "INSERT INTO staff_idempotency_keys (user_id, key, endpoint, request_hash) VALUES (gen_random_uuid(), 'probe', '/p', 'h')", true},
		{"admin", "SELECT response_body FROM staff_idempotency_keys", true},
		{"admin", "UPDATE staff_idempotency_keys SET response_status = 200 WHERE false", true},
		{"admin", "DELETE FROM staff_idempotency_keys WHERE expires_at < now()", true},
		{"api", "SELECT response_body FROM staff_idempotency_keys", false},
		{"api", "INSERT INTO staff_idempotency_keys (user_id, key, endpoint, request_hash) VALUES (gen_random_uuid(), 'probe', '/p', 'h')", false},
		{"api", "UPDATE staff_idempotency_keys SET response_body = '{}' WHERE false", false},
		{"api", "DELETE FROM staff_idempotency_keys WHERE false", false},
		{"worker", "SELECT 1 FROM staff_idempotency_keys", false},
		{"worker", "DELETE FROM staff_idempotency_keys WHERE expires_at < now()", false},
		// ключи игроков admin-api не нужны (ходит только в staff_idempotency_keys) — у admin ничего
		// (least privilege; периодику idempotency.cleanup лидер admin-api только ставит в river_job)
		{"admin", "SELECT 1 FROM idempotency_keys", false},
		{"admin", "INSERT INTO idempotency_keys (user_id, key, endpoint, request_hash) VALUES (gen_random_uuid(), 'probe', '/p', 'h')", false},
		{"admin", "UPDATE idempotency_keys SET response_status = 200 WHERE false", false},
		{"admin", "DELETE FROM idempotency_keys WHERE expires_at < now()", false},
		// справочник geo (спека geo §3.8): API только читает справочник, источник без журнала и
		// версии приложения
		{"api", "SELECT 1 FROM countries", true},
		{"api", "SELECT 1 FROM regions", true},
		{"api", "SELECT 1 FROM region_names", true},
		{"api", "INSERT INTO regions (country_id, name) SELECT id, 'Проба' FROM countries WHERE code = 'RU'", false},
		{"api", "SELECT 1 FROM cities", true},
		{"api", "SELECT 1 FROM districts", true},
		{"api", "SELECT 1 FROM country_names", true},
		{"api", "SELECT 1 FROM city_names", true},
		{"api", "SELECT 1 FROM city_slug_history", true},
		{"api", "SELECT 1 FROM geonames_places", true},
		{"api", "SELECT 1 FROM geonames_place_names", true},
		{"api", "SELECT 1 FROM geonames_admin1", true},
		{"api", "SELECT 1 FROM geonames_admin1_names", true},
		{"api", "SELECT 1 FROM app_versions", true},
		{"api", "SELECT 1 FROM geo_read_city_settings", true},
		{"api", "SELECT 1 FROM geonames_imports", false},
		{"api", "UPDATE cities SET name = name WHERE false", false},
		{"api", "DELETE FROM countries WHERE false", false},
		{"api", "INSERT INTO city_names (city_id, locale, name) SELECT id, 'de', 'Probe' FROM cities LIMIT 1", false},
		{"api", "DELETE FROM geonames_places WHERE false", false},
		{"api", "UPDATE app_versions SET version = version WHERE false", false},
		// админка: читает всё, включая журнал импорта; правит справочник и версии; удаляет только
		// переводы и строки истории slug (районы архивируются, города и страны не удаляются); источник
		// пишет только воркер
		{"admin", "SELECT 1 FROM geonames_imports", true},
		{"admin", "SELECT 1 FROM geonames_place_names", true},
		{"admin", "SELECT 1 FROM geonames_places", true},
		{"admin", "SELECT 1 FROM geonames_admin1", true},
		// создание страны и правила страны (geo 2/2), регион при активации города
		{"admin", "INSERT INTO countries (code, name, currency, default_locale, phone_prefix, min_signup_age, age_of_majority) " +
			"VALUES ('KZ', 'Казахстан', 'KZT', 'ru', '+7', 14, 18)", true},
		{"admin", "UPDATE countries SET is_enabled = is_enabled WHERE false", true},
		{"admin", "INSERT INTO regions (country_id, name) SELECT id, 'Проба' FROM countries WHERE code = 'RU'", true},
		{"admin", "UPDATE regions SET name = name WHERE false", true},
		{"admin", "INSERT INTO geonames_imports (country_code, status, started_at) VALUES ('RU', 'running', now())", false},
		{"admin", "UPDATE geonames_places SET population = population WHERE false", false},
		{"admin", "INSERT INTO cities (country_id, name, slug, timezone, centroid) " +
			"SELECT id, 'Проба', 'probe', 'Europe/Moscow', 'SRID=4326;POINT(41.9 45.0)'::geography FROM countries WHERE code = 'RU'", true},
		{"admin", "UPDATE districts SET archived_at = now() WHERE false", true},
		{"admin", "INSERT INTO city_slug_history (slug, city_id, replaced_at) SELECT 'stavropol-old', id, now() FROM cities WHERE slug = 'stavropol'", true},
		{"admin", "DELETE FROM city_names WHERE false", true},
		{"admin", "DELETE FROM region_names WHERE false", true},
		{"admin", "DELETE FROM country_names WHERE false", true},
		{"admin", "DELETE FROM cities WHERE false", false},
		{"admin", "DELETE FROM districts WHERE false", false},
		{"admin", "DELETE FROM countries WHERE false", false},
		// возврат к своему старому slug удаляет его из истории (спека сотрудников §3.3, план B)
		{"admin", "DELETE FROM city_slug_history WHERE false", true},
		{"api", "DELETE FROM city_slug_history WHERE false", false},
		{"worker", "DELETE FROM city_slug_history WHERE false", false},
		{"admin", "INSERT INTO app_versions (platform, min_version, recommended_version, store_url) " +
			"VALUES ('ios', '1.0.0', '1.1.0', 'https://apps.apple.com/app/id1') " +
			"ON CONFLICT (platform) DO UPDATE SET min_version = excluded.min_version, version = app_versions.version + 1", true},
		{"admin", "DELETE FROM app_versions WHERE false", false},
		// воркер: источник целиком; сверка импорта (§5.4) — UPDATE городов и регионов, только
		// недостающие переводы городов и регионов; страны — только чтение; остальное geo закрыто
		{"worker", "INSERT INTO geonames_imports (country_code, status, started_at) VALUES ('RU', 'running', now())", true},
		{"worker", "UPDATE geonames_imports SET status = 'failed', finished_at = now() WHERE false", true},
		{"worker", "DELETE FROM geonames_places WHERE false", true},
		{"worker", "UPDATE geonames_admin1 SET ascii_name = ascii_name WHERE false", true},
		{"worker", "DELETE FROM geonames_admin1_names WHERE false", true},
		{"worker", "INSERT INTO geonames_place_names (geoname_id, locale, name) SELECT geoname_id, 'ru', 'Проба' FROM geonames_places LIMIT 1", true},
		{"worker", "UPDATE cities SET geoname_id = geoname_id, version = version + 1 WHERE false", true},
		{"worker", "UPDATE regions SET geoname_admin1_code = geoname_admin1_code WHERE false", true},
		{"worker", "INSERT INTO city_names (city_id, locale, name) SELECT id, 'de', 'Stawropol' FROM cities WHERE slug = 'stavropol' ON CONFLICT DO NOTHING", true},
		{"worker", "INSERT INTO region_names (region_id, locale, name) SELECT id, 'de', 'Region Stawropol' FROM regions LIMIT 1 ON CONFLICT DO NOTHING", true},
		{"worker", "SELECT 1 FROM countries", true},
		{"worker", "SELECT 1 FROM country_names", true},
		{"worker", "INSERT INTO cities (country_id, name, slug, timezone, centroid) SELECT country_id, name, 'probe', timezone, centroid FROM cities LIMIT 1", false},
		{"worker", "DELETE FROM regions WHERE false", false},
		{"worker", "UPDATE city_names SET name = name WHERE false", false},
		{"worker", "DELETE FROM city_names WHERE false", false},
		{"worker", "UPDATE countries SET name = name WHERE false", false},
		{"worker", "INSERT INTO country_names (country_id, locale, name) SELECT id, 'de', 'Russland' FROM countries LIMIT 1", false},
		{"worker", "SELECT 1 FROM districts", false},
		{"worker", "SELECT 1 FROM city_slug_history", false},
		{"worker", "SELECT 1 FROM app_versions", false},
		// сотрудники (спека «Сотрудники и админка geo» §3.3, D3): только admin; воркер и api — ничего
		{"api", "SELECT 1 FROM staff_accounts", false},
		{"api", "SELECT 1 FROM staff_sessions", false},
		{"api", "SELECT 1 FROM staff_invites", false},
		{"api", "INSERT INTO staff_accounts (id, email, display_name, created_at) VALUES (gen_random_uuid(), 'probe@example.com', 'Проба', now())", false},
		{"worker", "SELECT 1 FROM staff_accounts", false},
		{"worker", "SELECT 1 FROM staff_invites", false},
		{"worker", "DELETE FROM staff_sessions WHERE false", false},
		{"worker", "UPDATE staff_mfa SET key_id = key_id WHERE false", false},
		{"worker", "SELECT 1 FROM staff_recovery_codes", false},
		{"admin", "SELECT 1 FROM staff_role_cities", true},
		{"admin", "INSERT INTO staff_accounts (id, email, display_name, created_at) VALUES (gen_random_uuid(), 'probe@example.com', 'Проба', now())", true},
		{"admin", "UPDATE staff_mfa SET key_id = key_id WHERE false", true},
		{"admin", "DELETE FROM staff_sessions WHERE false", true},
		{"admin", "DELETE FROM staff_invites WHERE false", true},
		// подтверждения вдвоём (D2): admin создаёт, решает и чистит решённые старше 180 дней; api и worker — ничего
		{"admin", "INSERT INTO approvals (id, action, permission, payload, requested_by, requested_by_label, requested_at, expires_at) " +
			"VALUES (gen_random_uuid(), 'staff.invite', 'staff.roles.grant', '{\"v\": 1}', gen_random_uuid(), 'Проба', now(), now() + interval '1 day')", true},
		{"admin", "UPDATE approvals SET status = status WHERE false", true},
		{"admin", "DELETE FROM approvals WHERE false", true},
		{"api", "SELECT 1 FROM approvals", false},
		{"worker", "SELECT 1 FROM approvals", false},
		// последовательности staff_* и approvals_* — только admin (M12)
		{"admin", "SELECT nextval('staff_probe_seq')", true},
		{"admin", "SELECT nextval('approvals_probe_seq')", true},
		{"api", "SELECT nextval('staff_probe_seq')", false},
		{"api", "SELECT nextval('approvals_probe_seq')", false},
		{"worker", "SELECT nextval('staff_probe_seq')", false},
		// River в admin-api (D3): исполнение задач очереди staff и обязанности лидера — как у воркера
		{"admin", "DELETE FROM river_job WHERE false", true},
		{"admin", "REINDEX INDEX river_job_kind", true},
		{"admin", "SELECT 1 FROM river_leader", true},
		{"admin", "SELECT 1 FROM river_queue", true},
		// river_client и river_client_queue River v7 удалил (0016_river_v7.sql); остались job, leader, queue, notification
		{"admin", "DELETE FROM river_notification WHERE false", true},
		{"admin", "UPDATE river_queue SET paused_at = paused_at WHERE false", true},
		{"api", "DELETE FROM river_job WHERE false", false},
		{"api", "SELECT 1 FROM river_queue", false},
	}
	for _, c := range cases {
		t.Run(c.role+": "+c.sql, func(t *testing.T) {
			err := asRole(ctx, t, db, c.role, c.sql)
			var pg *pgconn.PgError
			denied := errors.As(err, &pg) && pg.Code == "42501" // insufficient_privilege
			switch {
			case c.allowed && err != nil:
				t.Fatalf("ждали доступ, получили: %v", err)
			case !c.allowed && !denied:
				t.Fatalf("ждали отказ в правах (42501), получили: %v", err)
			}
		})
	}
}

// mediaMatrix — права ролей на объекты media по спеке media §5.3: S — SELECT, I — INSERT, U — UPDATE, D — DELETE,
// T — TRUNCATE (ни у кого).
var mediaMatrix = map[string][3]string{ // api, worker, admin
	"media_objects":      {"SIU", "SUD", "SIU"},
	"media_uploads":      {"SID", "SD", "SID"},
	"media_variants":     {"S", "SID", "S"},
	"media_read_objects": {"S", "S", "S"},
}

// Страж спеки media §5.3: каждая клетка — ровно по матрице (TRUNCATE — никому), плюс исполнение под ролью: запрещённое
// — 42501, нужное сценариям (прикрепление, публикация вариантов, чистка, обезличивание) — проходит. Перед Apply всем
// ролям выдано всё: отказ доказывает, что Apply отзывает.
func TestMediaGrants(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "GRANT ALL ON media_objects, media_uploads, media_variants, media_read_objects "+
		"TO api, admin, worker"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := grants.Apply(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	privs := map[byte]string{'S': "SELECT", 'I': "INSERT", 'U': "UPDATE", 'D': "DELETE", 'T': "TRUNCATE"}
	for table, row := range mediaMatrix {
		for i, role := range [3]string{"api", "worker", "admin"} {
			for _, p := range []byte("SIUDT") {
				want := strings.IndexByte(row[i], p) >= 0
				var got bool
				if err := db.QueryRowContext(ctx, `SELECT has_table_privilege($1, $2, $3)`, role, "public."+table,
					privs[p]).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("%s %s %s: есть %v, по §5.3 %v", role, privs[p], table, got, want)
				}
			}
		}
	}

	const object = `INSERT INTO media_objects (id, purpose, visibility, state, uploaded_by_user, declared_type,
		declared_bytes, created_at) VALUES (gen_random_uuid(), 'e2e_image', 'public', 'pending_upload', gen_random_uuid(),
		'image/png', 10, now())`
	const variant = `INSERT INTO media_variants (object_id, name, blob_key, content_type) SELECT id, 'thumb', 'k', 'image/webp'
		FROM media_objects LIMIT 0`
	for _, c := range []struct {
		role, sql string
		allowed   bool
	}{
		{"api", object, true},
		{"admin", object, true},
		{"worker", object, false},
		{"api", "DELETE FROM media_objects WHERE false", false},
		{"admin", "DELETE FROM media_objects WHERE false", false},
		{"api", "UPDATE media_objects SET state = 'uploaded', version = version + 1 WHERE false", true},
		{"api", "DELETE FROM media_uploads WHERE object_id = gen_random_uuid()", true},
		{"api", variant, false},
		{"admin", variant, false},
		{"admin", "DELETE FROM media_variants WHERE false", false},
		{"api", "DELETE FROM media_variants WHERE false", false},
		{"worker", variant, true},
		{"worker", "DELETE FROM media_variants WHERE object_id = gen_random_uuid()", true},
		{"worker", "DELETE FROM media_objects WHERE id = gen_random_uuid()", true},
		{"worker", "DELETE FROM media_uploads WHERE expires_at < now()", true},
		{"worker", "INSERT INTO media_uploads SELECT * FROM media_uploads LIMIT 0", false},
		{"worker", "UPDATE media_objects SET uploaded_by_user = NULL WHERE uploaded_by_user = gen_random_uuid()", true},
		{"worker", "UPDATE media_uploads SET expires_at = now() WHERE false", false},
		{"api", "UPDATE media_uploads SET expires_at = now() WHERE false", false},
		{"api", "SELECT id, variants FROM media_read_objects", true},
		{"worker", "TRUNCATE media_objects CASCADE", false},
		{"api", "TRUNCATE media_uploads", false},
	} {
		t.Run(c.role+": "+c.sql, func(t *testing.T) {
			err := asRole(ctx, t, db, c.role, c.sql)
			var pg *pgconn.PgError
			denied := errors.As(err, &pg) && pg.Code == "42501"
			switch {
			case c.allowed && err != nil:
				t.Fatalf("ждали доступ, получили: %v", err)
			case !c.allowed && !denied:
				t.Fatalf("ждали отказ в правах (42501), получили: %v", err)
			}
		})
	}
}

// playersMatrix — права ролей на объекты players по спеке players §5.3 (обозначения — как у mediaMatrix). Колоночный
// UPDATE admin на player_profiles has_table_privilege не видит — он проверяется исполнением ниже.
var playersMatrix = map[string][3]string{ // api, worker, admin
	"player_profiles":        {"SIU", "SD", "S"},
	"player_public_consents": {"SI", "SD", "S"},
	"players_read_profiles":  {"S", "S", "S"},
	"identity_read_users":    {"S", "S", "S"},
}

// Страж спеки players §5.3: каждая клетка — ровно по матрице; под ролью разрешённое проходит, запрещённое — 42501:
// api не удаляет профиль и не правит журнал согласий, admin очищает только свободный текст (колоночный UPDATE) и не
// меняет позицию, worker не вставляет. Перед Apply всем ролям выдано всё: отказ доказывает, что Apply отзывает.
func TestPlayersGrants(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "GRANT ALL ON player_profiles, player_public_consents, players_read_profiles "+
		"TO api, admin, worker"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := grants.Apply(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	privs := map[byte]string{'S': "SELECT", 'I': "INSERT", 'U': "UPDATE", 'D': "DELETE", 'T': "TRUNCATE"}
	for table, row := range playersMatrix {
		for i, role := range [3]string{"api", "worker", "admin"} {
			for _, p := range []byte("SIUDT") {
				want := strings.IndexByte(row[i], p) >= 0
				var got bool
				if err := db.QueryRowContext(ctx, `SELECT has_table_privilege($1, $2, $3)`, role, "public."+table,
					privs[p]).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("%s %s %s: есть %v, по §5.3 %v", role, privs[p], table, got, want)
				}
			}
		}
	}

	const profile = `INSERT INTO player_profiles (user_id, primary_position, created_at, updated_at)
		VALUES (gen_random_uuid(), 'MID', now(), now())`
	const consent = `INSERT INTO player_public_consents (id, user_id, action, consent_version, public_fields, client_kind,
		created_at) VALUES (gen_random_uuid(), gen_random_uuid(), 'granted', 'v1', '{}', 'web', now())`
	for _, c := range []struct {
		role, sql string
		allowed   bool
	}{
		// FK на users проверяется после прав: 23503 — право есть; WHERE false — без строк
		{"api", "UPDATE player_profiles SET motto = NULL, primary_position = 'GK', version = version + 1 WHERE false", true},
		{"api", "SELECT * FROM player_profiles FOR UPDATE", true},
		{"api", "DELETE FROM player_profiles WHERE false", false},
		{"api", "UPDATE player_public_consents SET action = action WHERE false", false},
		{"api", "DELETE FROM player_public_consents WHERE false", false},
		{"admin", "UPDATE player_profiles SET motto = NULL, display_name = NULL, favourite_club = NULL, version = version + 1, " +
			"updated_at = now() WHERE user_id = gen_random_uuid()", true},
		{"admin", "UPDATE player_profiles SET primary_position = 'GK' WHERE false", false},
		{"admin", "UPDATE player_profiles SET public_since = NULL WHERE false", false},
		{"admin", profile, false},
		{"admin", consent, false},
		{"admin", "DELETE FROM player_profiles WHERE false", false},
		{"worker", profile, false},
		{"worker", consent, false},
		{"worker", "UPDATE player_profiles SET motto = NULL WHERE false", false},
		{"worker", "DELETE FROM player_profiles WHERE user_id IN (SELECT id FROM identity_read_users WHERE deleted)", true},
		{"worker", "DELETE FROM player_public_consents WHERE user_id = gen_random_uuid()", true},
		{"api", "SELECT user_id, is_public, effective_skill FROM players_read_profiles", true},
		{"api", "SELECT adult, age_years FROM identity_read_users", true},
	} {
		t.Run(c.role+": "+c.sql, func(t *testing.T) {
			err := asRole(ctx, t, db, c.role, c.sql)
			var pg *pgconn.PgError
			denied := errors.As(err, &pg) && pg.Code == "42501"
			switch {
			case c.allowed && err != nil:
				t.Fatalf("ждали доступ, получили: %v", err)
			case !c.allowed && !denied:
				t.Fatalf("ждали отказ в правах (42501), получили: %v", err)
			}
		})
	}
	// вставка api — право есть (отказ — только по FK, не 42501)
	for _, q := range []string{profile, consent} {
		err := asRole(ctx, t, db, "api", q)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "23503" {
			t.Errorf("api %s: ждали 23503 (право есть, нет игрока), получили: %v", q, err)
		}
	}
}

// pitchesMatrix — права ролей на объекты pitches по спеке pitches §5.3 (обозначения — как у mediaMatrix). Колоночный
// UPDATE (updated_at) worker на pitches has_table_privilege не видит — он проверяется исполнением ниже.
var pitchesMatrix = map[string][3]string{ // api, worker, admin
	"pitches":              {"SIU", "S", "SU"},
	"pitch_photos":         {"SID", "SD", "SUD"},
	"pitch_edit_proposals": {"SIU", "S", "SU"},
	"pitch_photo_reports":  {"SI", "S", "SU"},
	"pitches_read_pitches": {"S", "S", "S"},
}

// Страж спеки pitches §5.3: каждая клетка — ровно по матрице; под ролью: строки поля и предложений не удаляет никто,
// worker берёт замок поля (FOR UPDATE — колоночный UPDATE (updated_at)), но не меняет его; admin отмечает просмотр
// фото; жалобы не удаляет никто, а удаление фото с открытыми жалобами проходит у всех трёх ролей — каскад исполняет
// ссылочный триггер от имени владельца (§13). Перед Apply всем ролям выдано всё: отказ доказывает, что Apply отзывает.
func TestPitchesGrants(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "GRANT ALL ON pitches, pitch_photos, pitch_edit_proposals, pitch_photo_reports, "+
		"pitches_read_pitches TO api, admin, worker"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := grants.Apply(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	privs := map[byte]string{'S': "SELECT", 'I': "INSERT", 'U': "UPDATE", 'D': "DELETE", 'T': "TRUNCATE"}
	for table, row := range pitchesMatrix {
		for i, role := range [3]string{"api", "worker", "admin"} {
			for _, p := range []byte("SIUDT") {
				want := strings.IndexByte(row[i], p) >= 0
				var got bool
				if err := db.QueryRowContext(ctx, `SELECT has_table_privilege($1, $2, $3)`, role, "public."+table,
					privs[p]).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("%s %s %s: есть %v, по §5.3 %v", role, privs[p], table, got, want)
				}
			}
		}
		for _, role := range []string{"api", "worker", "admin"} {
			var got bool
			if err := db.QueryRowContext(ctx, `SELECT has_function_privilege($1,
				'public.nearby_pitches(uuid, double precision, double precision, double precision)', 'EXECUTE')`,
				role).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if !got {
				t.Errorf("%s: нет EXECUTE nearby_pitches", role)
			}
		}
	}

	for _, c := range []struct {
		role, sql string
		allowed   bool
	}{
		{"api", "DELETE FROM pitches WHERE false", false},
		{"admin", "DELETE FROM pitches WHERE false", false},
		{"worker", "DELETE FROM pitches WHERE false", false},
		{"api", "DELETE FROM pitch_edit_proposals WHERE false", false},
		{"admin", "DELETE FROM pitch_edit_proposals WHERE false", false},
		{"worker", "DELETE FROM pitch_edit_proposals WHERE false", false},
		{"api", "SELECT id FROM pitches WHERE id = gen_random_uuid() FOR UPDATE", true},
		{"admin", "SELECT id FROM pitches WHERE id = gen_random_uuid() FOR UPDATE", true},
		// подписчик media (спека §3.5, §3.13): замок поля без права менять его строки
		{"worker", "SELECT id FROM pitches WHERE id = gen_random_uuid() FOR UPDATE", true},
		{"worker", "UPDATE pitches SET name = name WHERE false", false},
		{"worker", "UPDATE pitches SET status = status WHERE false", false},
		{"worker", "UPDATE pitch_edit_proposals SET status = status WHERE false", false},
		{"worker", "DELETE FROM pitch_photos WHERE pitch_id = gen_random_uuid()", true},
		{"worker", "UPDATE pitch_photos SET reviewed_at = reviewed_at WHERE false", false},
		{"admin", "UPDATE pitch_photos SET reviewed_at = now(), reviewed_by_staff_id = gen_random_uuid(), " +
			"reviewed_by_label = 'М' WHERE false", true},
		{"admin", "UPDATE pitch_photo_reports SET resolved_at = now(), comment = NULL WHERE false", true},
		{"admin", "INSERT INTO pitch_photos SELECT * FROM pitch_photos LIMIT 0", false},
		{"admin", "INSERT INTO pitches (id) SELECT id FROM pitches LIMIT 0", false},
		{"api", "UPDATE pitch_photos SET reviewed_at = now() WHERE false", false},
		{"api", "UPDATE pitch_photo_reports SET resolved_at = now() WHERE false", false},
		{"api", "INSERT INTO pitch_photo_reports SELECT * FROM pitch_photo_reports LIMIT 0", true},
		{"api", "DELETE FROM pitch_photo_reports WHERE false", false},
		{"admin", "DELETE FROM pitch_photo_reports WHERE false", false},
		{"worker", "DELETE FROM pitch_photo_reports WHERE false", false},
		{"api", "SELECT pitch_id, status, version FROM pitches_read_pitches", true},
		{"worker", "SELECT id FROM nearby_pitches(gen_random_uuid(), 45, 42)", true},
	} {
		t.Run(c.role+": "+c.sql, func(t *testing.T) {
			err := asRole(ctx, t, db, c.role, c.sql)
			var pg *pgconn.PgError
			denied := errors.As(err, &pg) && pg.Code == "42501"
			switch {
			case c.allowed && err != nil:
				t.Fatalf("ждали доступ, получили: %v", err)
			case !c.allowed && !denied:
				t.Fatalf("ждали отказ в правах (42501), получили: %v", err)
			}
		})
	}

	// удаление фото с открытой жалобой: каскад без права DELETE на жалобы (спека §5.3, §13)
	var photo string
	if err := db.QueryRowContext(ctx, `WITH u AS (
		INSERT INTO users (email, email_verified_at, nickname, birth_date)
		VALUES ('pitch.grants@example.com', now(), 'pitch_grants', '2000-01-01') RETURNING id
	), p AS (
		INSERT INTO pitches (id, city_id, name, address, location, surface, kind, formats, submitted_by, status,
			reviewed_by_staff_id, reviewed_by_label, reviewed_at, created_at, updated_at)
		SELECT gen_random_uuid(), c.id, 'Поле', 'ул. Мира, 1', 'SRID=4326;POINT(41.97 45.04)'::geography, 'artificial',
			'outdoor', '{5x5}', u.id, 'published', gen_random_uuid(), 'М', now(), now(), now()
		  FROM cities c, u WHERE c.slug = 'stavropol' RETURNING id, submitted_by
	), ph AS (
		INSERT INTO pitch_photos (object_id, pitch_id, added_by_user, created_at)
		SELECT gen_random_uuid(), p.id, p.submitted_by, now() FROM p RETURNING object_id, added_by_user
	), r AS (
		INSERT INTO pitch_photo_reports (id, object_id, reporter_id, reason_code, comment, created_at)
		SELECT gen_random_uuid(), ph.object_id, ph.added_by_user, 'other', 'жалоба', now() FROM ph
	)
	SELECT object_id::text FROM ph`).Scan(&photo); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"api", "admin", "worker"} {
		t.Run("cascade "+role, func(t *testing.T) {
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback() }()
			if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE "+role); err != nil {
				t.Fatal(err)
			}
			res, err := tx.ExecContext(ctx, `DELETE FROM pitch_photos WHERE object_id = $1`, photo)
			if err != nil {
				t.Fatalf("удаление фото с открытой жалобой: %v", err)
			}
			if n, _ := res.RowsAffected(); n != 1 {
				t.Fatalf("удалено фото: %d", n)
			}
			var left int
			if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1`,
				photo).Scan(&left); err != nil {
				t.Fatal(err)
			}
			if left != 0 {
				t.Fatalf("жалоб после удаления фото: %d", left)
			}
		})
	}
}

// asRole исполняет запрос под ролью в транзакции и откатывает её: проверки не меняют данные.
func asRole(ctx context.Context, t *testing.T, db *sql.DB, role, query string) error {
	t.Helper()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "SET LOCAL ROLE "+role); err != nil {
		t.Fatalf("SET ROLE %s: %v — роли создаёт deploy/dev/initdb/20_wf.sql", role, err)
	}
	_, err = tx.ExecContext(ctx, query)
	return err
}

// teamsMatrix — права ролей на объекты teams по матрице плана teams-1 R22 и плана teams-2 R5 (обозначения — как у
// mediaMatrix). Колоночные права has_table_privilege не видит — они проверяются исполнением ниже: worker на teams —
// UPDATE (status, pause_reason, away_since, archived_at, archive_reason, captain_id, vice_captain_id, version,
// updated_at); admin на team_invite_links — SELECT пяти колонок и UPDATE (revoked_at); worker на team_invite_links —
// SELECT (team_id, revoked_at, expires_at) и UPDATE (revoked_at).
var teamsMatrix = map[string][3]string{ // api, worker, admin
	"teams":                 {"SIU", "S", "SU"},
	"team_slug_history":     {"SI", "S", "SI"},
	"team_members":          {"SIU", "SU", "SU"},
	"team_join_requests":    {"SIU", "SU", "SU"},
	"team_invite_links":     {"SIU", "", ""},
	"team_captain_consents": {"SI", "SID", "S"},
	"captaincy_transfers":   {"SIU", "SU", "SIU"},
	"team_captaincy_claims": {"SIU", "SU", "SU"},
	"teams_read_teams":      {"S", "S", "S"},
	"teams_read_members":    {"S", "S", "S"},
}

// Страж R22 плана teams-1 и R5 плана teams-2 (спека teams §5.3): каждая клетка — ровно по матрице; под ролью: DELETE
// команд, составов, передач и запросов капитанства — никому, шифротекст ссылки admin и worker не видят (только
// отзывают), worker берёт замок команды и меняет статус, архив и капитанов, но не название, журнал согласий чистит
// только worker. Перед Apply всем ролям выдано всё: отказ доказывает, что Apply отзывает.
func TestTeamsGrants(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, "GRANT ALL ON teams, team_slug_history, team_members, team_join_requests, "+
		"team_invite_links, team_captain_consents, captaincy_transfers, team_captaincy_claims, teams_read_teams, "+
		"teams_read_members "+
		"TO api, admin, worker"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := grants.Apply(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	privs := map[byte]string{'S': "SELECT", 'I': "INSERT", 'U': "UPDATE", 'D': "DELETE", 'T': "TRUNCATE"}
	for table, row := range teamsMatrix {
		for i, role := range [3]string{"api", "worker", "admin"} {
			for _, p := range []byte("SIUDT") {
				want := strings.IndexByte(row[i], p) >= 0
				var got bool
				if err := db.QueryRowContext(ctx, `SELECT has_table_privilege($1, $2, $3)`, role, "public."+table,
					privs[p]).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("%s %s %s: есть %v, по R22 %v", role, privs[p], table, got, want)
				}
			}
		}
	}

	for _, c := range []struct {
		role, sql string
		allowed   bool
	}{
		{"api", "DELETE FROM teams WHERE false", false},
		{"api", "DELETE FROM team_members WHERE false", false},
		{"admin", "DELETE FROM teams WHERE false", false},
		{"worker", "DELETE FROM team_members WHERE false", false},
		{"api", "DELETE FROM team_join_requests WHERE false", false},
		{"api", "DELETE FROM team_invite_links WHERE false", false},
		{"api", "SELECT id FROM teams WHERE id = gen_random_uuid() FOR UPDATE", true},
		{"admin", "SELECT id FROM teams WHERE id = gen_random_uuid() FOR UPDATE", true},
		// подписчик снимает вице (R22), пересчитывает статус, авто-архивирует и завершает передачу (R5): замок команды
		// и колонки статуса, архива и капитанов; название и прочее — нет
		{"worker", "SELECT id FROM teams WHERE id = gen_random_uuid() FOR UPDATE", true},
		{"worker", "UPDATE teams SET name = name WHERE false", false},
		{"worker", "UPDATE teams SET description = description WHERE false", false},
		{"worker", "UPDATE teams SET status = status, pause_reason = pause_reason, captain_id = captain_id " +
			"WHERE id = gen_random_uuid()", true},
		{"worker", "UPDATE teams SET away_since = NULL, archived_at = NULL, archive_reason = NULL " +
			"WHERE id = gen_random_uuid()", true},
		{"worker", "UPDATE teams SET vice_captain_id = NULL, version = version + 1, updated_at = now() " +
			"WHERE id = gen_random_uuid()", true},
		{"worker", "INSERT INTO teams (id) SELECT id FROM teams LIMIT 0", false},
		{"worker", "UPDATE team_members SET status = 'left' WHERE false", true},
		{"worker", "INSERT INTO team_slug_history SELECT * FROM team_slug_history LIMIT 0", false},
		// ссылка: admin видит пять колонок и отзывает; шифротекст и хэш — нет; worker (авто-архив, R5) — три колонки и
		// отзыв
		{"admin", "SELECT team_id, mode, created_at, expires_at, revoked_at FROM team_invite_links", true},
		{"admin", "SELECT code_enc FROM team_invite_links", false},
		{"admin", "SELECT code_hash FROM team_invite_links", false},
		{"admin", "SELECT * FROM team_invite_links", false},
		{"admin", "UPDATE team_invite_links SET revoked_at = now() WHERE team_id = gen_random_uuid()", true},
		{"admin", "UPDATE team_invite_links SET mode = 'direct' WHERE false", false},
		{"admin", "INSERT INTO team_invite_links SELECT * FROM team_invite_links LIMIT 0", false},
		{"worker", "UPDATE team_invite_links SET revoked_at = now() WHERE team_id = gen_random_uuid() " +
			"AND revoked_at IS NULL AND expires_at > now()", true},
		{"worker", "SELECT code_enc FROM team_invite_links", false},
		{"worker", "SELECT code_hash FROM team_invite_links", false},
		{"worker", "UPDATE team_invite_links SET mode = 'direct' WHERE false", false},
		{"worker", "INSERT INTO team_invite_links SELECT * FROM team_invite_links LIMIT 0", false},
		{"worker", "DELETE FROM team_invite_links WHERE false", false},
		{"api", "SELECT code_enc FROM team_invite_links", true},
		// журнал согласий: только вставка у api, чистка при удалении аккаунта — worker; worker переносит выбор из
		// передачи при её завершении (R5)
		{"worker", "DELETE FROM team_captain_consents WHERE user_id = gen_random_uuid()", true},
		{"worker", "INSERT INTO team_captain_consents SELECT * FROM team_captain_consents LIMIT 0", true},
		{"worker", "UPDATE team_captain_consents SET visible = visible WHERE false", false},
		{"api", "DELETE FROM team_captain_consents WHERE false", false},
		{"api", "UPDATE team_captain_consents SET visible = visible WHERE false", false},
		{"admin", "INSERT INTO team_captain_consents SELECT * FROM team_captain_consents LIMIT 0", false},
		// передачи и запросы капитанства (R5): DELETE — никому; admin создаёт передачу по одобренному запросу, но
		// запрос не заводит; worker не создаёт ни того, ни другого
		{"admin", "INSERT INTO captaincy_transfers SELECT * FROM captaincy_transfers LIMIT 0", true},
		{"admin", "DELETE FROM captaincy_transfers WHERE false", false},
		{"api", "DELETE FROM captaincy_transfers WHERE false", false},
		{"worker", "DELETE FROM captaincy_transfers WHERE false", false},
		{"worker", "INSERT INTO captaincy_transfers SELECT * FROM captaincy_transfers LIMIT 0", false},
		{"worker", "UPDATE captaincy_transfers SET status = status WHERE false", true},
		{"api", "UPDATE team_captaincy_claims SET status = status WHERE false", true},
		{"api", "DELETE FROM team_captaincy_claims WHERE false", false},
		{"admin", "INSERT INTO team_captaincy_claims SELECT * FROM team_captaincy_claims LIMIT 0", false},
		{"admin", "UPDATE team_captaincy_claims SET status = status WHERE false", true},
		{"worker", "INSERT INTO team_captaincy_claims SELECT * FROM team_captaincy_claims LIMIT 0", false},
		{"worker", "DELETE FROM team_captaincy_claims WHERE false", false},
		{"api", "SELECT team_id, active_count FROM teams_read_teams", true},
		{"worker", "SELECT team_id, leave_reason FROM teams_read_members", true},
	} {
		t.Run(c.role+": "+c.sql, func(t *testing.T) {
			err := asRole(ctx, t, db, c.role, c.sql)
			var pg *pgconn.PgError
			denied := errors.As(err, &pg) && pg.Code == "42501"
			switch {
			case c.allowed && err != nil:
				t.Fatalf("ждали доступ, получили: %v", err)
			case !c.allowed && !denied:
				t.Fatalf("ждали отказ в правах (42501), получили: %v", err)
			}
		})
	}
}

// matchesMatrix — табличные права ролей на объекты matches (спека matches §5.3, план matches-1, Task 2; обозначения — как
// у mediaMatrix). Колоночный UPDATE у admin has_table_privilege не видит — он проверяется ниже по столбцам.
var matchesMatrix = map[string][3]string{ // api, worker, admin
	"matches":                   {"SIUD", "SUD", "S"},
	"match_slots":               {"SIUD", "SIUD", "S"},
	"match_goalkeepers":         {"SIUD", "SIUD", "S"},
	"match_participants":        {"SIU", "SIU", "S"},
	"match_challenges":          {"SIU", "SIU", "S"},
	"match_challenge_responses": {"SIU", "SIU", "S"},
	"match_comments":            {"", "", ""},
	"position_reservations":     {"", "", ""},
	"matches_read_matches":      {"S", "S", "S"},
	"matches_read_participants": {"S", "S", "S"},
}

// matchesAdminUpdate — столбцы, которые меняет admin: отмена матча и закрытие участия, мест и вызовов вместе с ней.
var matchesAdminUpdate = map[string][]string{
	"matches": {"status", "cancelled_at", "cancel_code", "cancel_source", "cancel_note", "cancelled_by_staff_id",
		"cancelled_by_staff_label", "pitch_conflict_id", "version", "edit_version", "schedule_version", "updated_at"},
	"match_participants":        {"state", "ended_at", "ended_by", "end_code", "closed_from", "offer_expires_at"},
	"match_slots":               {"user_id", "held_until"},
	"match_challenges":          {"status", "close_code", "decided_at"},
	"match_challenge_responses": {"status", "decided_at"},
	"match_goalkeepers":         nil,
	"match_comments":            nil,
	"position_reservations":     nil,
}

// Права matches: каждая клетка — ровно по матрице, столбцы admin — ровно по списку; под ролями — замок матча у всех
// трёх, удаление черновика с каскадом у api и worker (на дочерние строки DELETE у них нет или не нужен), отмена у admin.
// Перед Apply всем ролям выдано всё: отказ доказывает, что Apply отзывает.
func TestMatchesGrants(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	for table := range matchesMatrix {
		if _, err := db.ExecContext(ctx, "GRANT ALL ON "+table+" TO api, admin, worker"); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := grants.Apply(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	privs := map[byte]string{'S': "SELECT", 'I': "INSERT", 'U': "UPDATE", 'D': "DELETE", 'T': "TRUNCATE"}
	for table, row := range matchesMatrix {
		for i, role := range matrixRoles {
			for _, p := range []byte("SIUDT") {
				want := strings.IndexByte(row[i], p) >= 0
				var got bool
				if err := db.QueryRowContext(ctx, `SELECT has_table_privilege($1, $2, $3)`, role, "public."+table,
					privs[p]).Scan(&got); err != nil {
					t.Fatal(err)
				}
				if got != want {
					t.Errorf("%s %s %s: есть %v, по матрице %v", role, privs[p], table, got, want)
				}
			}
		}
	}
	for table, want := range matchesAdminUpdate {
		var got string
		if err := db.QueryRowContext(ctx, `SELECT coalesce(string_agg(attname, ',' ORDER BY attname), '') FROM pg_attribute
			WHERE attrelid = $1::regclass AND attnum > 0 AND NOT attisdropped
			  AND has_column_privilege('admin', attrelid, attnum, 'UPDATE')`, table).Scan(&got); err != nil {
			t.Fatal(err)
		}
		slices.Sort(want)
		if got != strings.Join(want, ",") {
			t.Errorf("admin UPDATE %s: %s, ждали %s", table, got, strings.Join(want, ","))
		}
	}

	// черновик с местом и участником: удаление и отмена идут по настоящим строкам, а не по пустой таблице
	for _, q := range []string{
		`INSERT INTO users (email, email_verified_at, nickname, birth_date) VALUES ('m@example.com', now(), 'grants_captain', '2000-01-01')`,
		`INSERT INTO teams (id, city_id, name, display_name, slug, captain_id, primary_format, roster_limit, status, version,
			created_at, updated_at) SELECT gen_random_uuid(), c.id, 'Быки', 'Быки', 'byki', u.id, '5x5', 12, 'active', 1, now(), now()
			FROM cities c, users u WHERE c.slug = 'stavropol'`,
		`INSERT INTO pitches (id, city_id, name, address, location, surface, kind, formats, submitted_by, status,
			reviewed_by_staff_id, reviewed_by_label, reviewed_at, created_at, updated_at)
			SELECT gen_random_uuid(), t.city_id, 'Поле', 'ул. Мира, 1', ST_GeogFromText('SRID=4326;POINT(41.97 45.04)'),
			'artificial', 'outdoor', '{5x5}', t.captain_id, 'published', gen_random_uuid(), 'Мария К.', now(), now(), now()
			FROM teams t`,
		`INSERT INTO matches (id, slug, city_id, pitch_id, type, visibility, status, format, home_team_id, starts_at, ends_at,
			blocks_pitch, is_minor, is_free, gk_rotation, bench_per_side, bench_pays, min_players, created_by, reschedule_count,
			quorum_check, quorum_warned_stage, version, edit_version, schedule_version, created_at, updated_at)
			SELECT gen_random_uuid(), 'grants0000', t.city_id, p.id, 'pickup', 'public', 'draft', '5x5', t.id, now(),
			now() + interval '1 hour', true, false, true, false, 0, true, 8, t.captain_id, 0, true, 0, 1, 1, 0, now(), now()
			FROM teams t, pitches p`,
		`INSERT INTO match_participants (match_id, user_id, state, side, source, offer_no, confirmed_at, refilled_before_start,
			brings_ball, brings_bibs) SELECT id, created_by, 'confirmed', 'home', 'join', 0, now(), false, false, false FROM matches`,
		`INSERT INTO match_slots (match_id, side, slot_no, is_bench, position, user_id)
			SELECT id, 'home', 1, false, 'GK', created_by FROM matches`,
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	const (
		create = `INSERT INTO matches SELECT * FROM matches LIMIT 0`
		lock   = `SELECT id FROM matches FOR UPDATE`
		cancel = `UPDATE matches SET status = 'cancelled', published_at = now(), cancelled_at = now(), cancel_code = 'fake',
			cancel_source = 'moderator', cancelled_by_staff_id = gen_random_uuid(), cancelled_by_staff_label = 'Мария К.'`
	)
	for _, c := range []struct {
		role, sql string
		allowed   bool
	}{
		{"api", lock, true},
		{"worker", lock, true},
		{"admin", lock, true},
		{"api", create, true},
		{"worker", create, false},
		{"admin", create, false},
		{"api", `DELETE FROM matches`, true},
		{"worker", `DELETE FROM matches`, true},
		{"admin", `DELETE FROM matches`, false},
		{"api", `DELETE FROM match_participants`, false},
		{"worker", `DELETE FROM match_participants`, false},
		{"admin", `UPDATE matches SET starts_at = starts_at`, false},
		{"admin", `UPDATE matches SET description = 'x'`, false},
		{"admin", cancel, false}, // published_at — не дело admin: опубликованный матч уже с ним
		{"admin", strings.Replace(cancel, "published_at = now(), ", "", 1) + ` WHERE status <> 'draft'`, true},
		{"admin", `UPDATE match_participants SET state = 'closed', ended_at = now(), end_code = 'match_cancelled',
			closed_from = state, offer_expires_at = NULL`, true},
		{"admin", `UPDATE match_participants SET side = side`, false},
		{"admin", `UPDATE match_slots SET user_id = NULL, held_until = NULL`, true},
		{"admin", `UPDATE match_slots SET position = position`, false},
		{"api", `SELECT 1 FROM match_comments`, false},
		{"worker", `SELECT 1 FROM match_comments`, false},
		{"admin", `SELECT 1 FROM match_comments`, false},
		{"api", `SELECT 1 FROM position_reservations`, false},
		{"api", `SELECT place_hidden, filled FROM matches_read_matches`, true},
		{"worker", `SELECT end_code, is_bench FROM matches_read_participants`, true},
		{"admin", `SELECT end_code FROM matches_read_participants`, true},
	} {
		t.Run(c.role+": "+c.sql, func(t *testing.T) {
			err := asRole(ctx, t, db, c.role, c.sql)
			var pg *pgconn.PgError
			denied := errors.As(err, &pg) && pg.Code == "42501"
			switch {
			case c.allowed && err != nil:
				t.Fatalf("ждали доступ, получили: %v", err)
			case !c.allowed && !denied:
				t.Fatalf("ждали отказ в правах (42501), получили: %v", err)
			}
		})
	}
}
