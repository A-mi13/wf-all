package migrations_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/testkit/dbtest"
)

// pitchesVersion — 0030_pitches.sql (спека pitches §5): приведение заготовки 0005 (покрытия, статус pitch_status,
// колонки, CHECK пар «статус — поля»), pitch_photos, pitch_edit_proposals, pitch_photo_reports, nearby_pitches заново,
// pitches_read_pitches.
const pitchesVersion = 30

// guard0030 — начало текста предохранителя 0030 (спека §5.1 п. 0).
const guard0030 = "0030: в pitches есть строки — схема 0005 не переносится автоматически"

// pitchRow — строка pitches схемы 0030; meters — расстояние от точки pitchOrigin на север.
type pitchRow struct {
	status, surface, city string
	meters                float64
	reviewed              bool
	rejectCode, closeCode any
	mergedInto            any
}

// pitchOrigin — точка отсчёта строк pitchRow (в Ставрополе).
const pitchOrigin = `ST_GeogFromText('SRID=4326;POINT(41.97 45.04)')`

// validPitch — допустимая строка статуса status на верхних границах длин, цены и форматов (спека §3.3, §5.1 п. 5):
// published и closed — с решением модератора; rejected — с кодом и комментарием; closed — с кодом и временем;
// merged — со ссылкой into и решением, если reviewed (слито опубликованное, R6).
func validPitch(status, into string, reviewed bool) pitchRow {
	r := pitchRow{status: status, surface: "artificial", city: "stavropol"}
	switch status {
	case "published":
		r.reviewed = true
	case "rejected":
		r.rejectCode = "not_a_pitch"
	case "closed":
		r.reviewed, r.closeCode = true, "no_longer_exists"
	case "merged":
		r.reviewed, r.mergedInto = reviewed, into
	}
	return r
}

const insertPitch = `INSERT INTO pitches (id, city_id, name, address, location, surface, kind, formats, price_per_hour_minor,
	currency, note, submitted_by, status, reviewed_by_staff_id, reviewed_by_label, reviewed_at, reject_code, reject_comment,
	closed_at, close_code, merged_into_id, created_at, updated_at)
SELECT gen_random_uuid(), c.id, repeat('п', 80), repeat('а', 200), ST_Project(` + pitchOrigin + `, $1::float8, 0::float8),
	$2::text::pitch_surface, 'outdoor', '{5x5,6x6,7x7,8x8,9x9,11x11}', 10000000000, 'RUB', repeat('з', 300), $3::uuid,
	$4::text::pitch_status, CASE WHEN $5 THEN gen_random_uuid() END, CASE WHEN $5 THEN 'Мария К.' END,
	CASE WHEN $5 THEN now() END, $6::text, CASE WHEN $6::text IS NOT NULL THEN repeat('к', 1000) END,
	CASE WHEN $7::text IS NOT NULL THEN now() END, $7::text, $8::uuid, now(), now()
  FROM cities c WHERE c.slug = $9
RETURNING id::text`

func addPitch(t *testing.T, db *sql.DB, user string, r pitchRow) string {
	t.Helper()
	var id string
	if err := db.QueryRowContext(context.Background(), insertPitch, r.meters, r.surface, user, r.status, r.reviewed,
		r.rejectCode, r.closeCode, r.mergedInto, r.city).Scan(&id); err != nil {
		t.Fatalf("строка %+v: %v", r, err)
	}
	return id
}

const insertPhoto = `INSERT INTO pitch_photos (object_id, pitch_id, added_by_user, created_at, reviewed_at, reviewed_by_staff_id,
	reviewed_by_label) VALUES (gen_random_uuid(), $1, $2, now(), $3::timestamptz, $4::uuid, $5) RETURNING object_id::text`

const insertReport = `INSERT INTO pitch_photo_reports (id, object_id, reporter_id, reason_code, comment, created_at, resolved_at,
	resolved_by_staff_id, resolved_by_label) VALUES (gen_random_uuid(), $1, $2, $3, $4, now(), $5::timestamptz, $6::uuid, $7)`

const insertProposal = `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, reviewed_by_staff_id,
	reviewed_by_label, reject_code, comment, decided_at, created_at, updated_at)
VALUES (gen_random_uuid(), $1, $2, $3::jsonb, $4::text::pitch_edit_status, $5::uuid, $6, $7, $8, $9::timestamptz, now(), now())`

var (
	pitchStaff = "01930000-0000-7000-8000-0000000000c1"
	pitchAt    = time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
)

// Предохранитель (спека §5.1 п. 0): строка по схеме 0005 — понятный отказ текстом предохранителя (P0001), а не 23502
// на ADD COLUMN status … NOT NULL и не 23514; версия остаётся 29, строка цела.
func TestPitchesMigrationGuard(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if err := migrateTo(t, db, playersVersion); err != nil {
		t.Fatalf("down до 0029: %v", err)
	}
	u := identityUser(t, db, "guard@example.com", "guard")
	execArgs(t, db, `INSERT INTO pitches (city_id, name, address, location, surface, kind, submitted_by, status, reviewed_by,
		reviewed_at) SELECT id, 'Поле', 'ул. Мира, 1', `+pitchOrigin+`, 'artificial', 'outdoor', $1, 'approved', $1, now()
		FROM cities WHERE slug = 'stavropol'`, u)
	err := migrateTo(t, db, pitchesVersion)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "P0001" || !strings.HasPrefix(pg.Message, guard0030) {
		t.Fatalf("ждали отказ предохранителя %q (P0001), получили: %v", guard0030, err)
	}
	if v := dbVersion(t, db); v != playersVersion {
		t.Fatalf("версия после отказа = %d", v)
	}
	if got := queryString(t, db, `SELECT status::text FROM pitches`); got != "approved" {
		t.Fatalf("строка 0005 тронута: %s", got)
	}
}

// CHECK pitches (спека §5.1 п. 5): по строке на каждое правило — нарушение даёт 23514 с именем ограничения; допустимые
// (каждый статус с полным набором своих полей, merged — с решением и без) вставляются. Каждое нарушение задевает ровно
// одно правило (правила статусов взаимоисключающие по status).
func TestPitchesSchemaChecks(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	u := identityUser(t, db, "checks@example.com", "checks")
	ids := map[string]string{}
	for _, s := range []string{"pending", "published", "rejected", "closed"} {
		ids[s] = addPitch(t, db, u, validPitch(s, "", false))
	}
	ids["merged"] = addPitch(t, db, u, validPitch("merged", ids["published"], true))
	// слит pending: без решения модератора (R6 различает по reviewed_at)
	addPitch(t, db, u, validPitch("merged", ids["published"], false))

	for _, c := range []struct{ status, constraint, set string }{
		{"published", "pitches_name_len", `name = ''`},
		{"published", "pitches_name_len", `name = '   '`},
		{"published", "pitches_name_len", `name = repeat('п', 81)`},
		{"published", "pitches_address_len", `address = ''`},
		{"published", "pitches_address_len", `address = repeat('а', 201)`},
		{"published", "pitches_note_len", `note = ' '`},
		{"published", "pitches_note_len", `note = repeat('з', 301)`},
		{"published", "pitches_formats_len", `formats = '{}'`},
		{"published", "pitches_formats_len", `formats = '{5x5,7x7,5x5}'`},
		{"published", "pitches_formats_len", `formats = '{5x5,NULL}'`},
		{"published", "pitches_price_range", `price_per_hour_minor = 0`},
		{"published", "pitches_price_range", `price_per_hour_minor = -1`},
		{"published", "pitches_price_range", `price_per_hour_minor = 10000000001`},
		{"published", "pitches_price_currency", `currency = NULL`},
		{"published", "pitches_free_has_no_price", `free = true`},
		{"published", "pitches_status_published", `reviewed_at = NULL`},
		{"published", "pitches_status_published", `reviewed_by_staff_id = NULL`},
		{"published", "pitches_status_published", `reviewed_by_label = NULL`},
		{"published", "pitches_status_published", `reject_code = 'other'`},
		{"published", "pitches_status_published", `reject_comment = 'к'`},
		{"published", "pitches_status_published", `closed_at = now()`},
		{"published", "pitches_status_published", `close_code = 'other'`},
		{"published", "pitches_status_published", `merged_into_id = '` + pitchStaff + `'`},
		{"rejected", "pitches_status_rejected", `reject_code = NULL, reject_comment = NULL`},
		{"rejected", "pitches_status_rejected", `closed_at = now(), close_code = 'other'`},
		{"rejected", "pitches_status_rejected", `reviewed_at = now()`},
		{"rejected", "pitches_reject_comment_len", `reject_comment = ''`},
		{"rejected", "pitches_reject_comment_len", `reject_comment = repeat('к', 1001)`},
		{"rejected", "pitches_codes_format", `reject_code = 'Not_a_pitch'`},
		{"rejected", "pitches_codes_format", `reject_code = '_x'`},
		{"closed", "pitches_codes_format", `close_code = 'no-longer'`},
		{"closed", "pitches_status_closed", `reviewed_at = NULL, reviewed_by_staff_id = NULL, reviewed_by_label = NULL`},
		{"closed", "pitches_status_closed", `closed_at = NULL`},
		{"closed", "pitches_status_closed", `close_code = NULL`},
		{"closed", "pitches_status_closed", `reject_code = 'other'`},
		{"closed", "pitches_status_closed", `merged_into_id = '` + pitchStaff + `'`},
		{"merged", "pitches_status_merged", `merged_into_id = id`},
		{"merged", "pitches_status_merged", `merged_into_id = NULL`},
		{"merged", "pitches_status_merged", `closed_at = now(), close_code = 'other'`},
		{"merged", "pitches_status_merged", `reject_code = 'other'`},
		{"merged", "pitches_status_merged", `reviewed_by_label = NULL`},
		{"pending", "pitches_status_pending", `reviewed_at = now(), reviewed_by_staff_id = '` + pitchStaff + `', reviewed_by_label = 'М'`},
		{"pending", "pitches_status_pending", `reject_code = 'other'`},
		{"pending", "pitches_status_pending", `closed_at = now(), close_code = 'other'`},
		{"pending", "pitches_status_pending", `merged_into_id = '` + pitchStaff + `'`},
		{"pending", "pitches_status_published", `status = 'published'`},
	} {
		t.Run(c.status+" "+c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE pitches SET `+c.set+` WHERE id = $1`, ids[c.status])
		})
	}
	// допустимое: нижние границы, пробелы вокруг текста, необязательное — NULL, бесплатное без цены
	execArgs(t, db, `UPDATE pitches SET name = ' П ', address = 'А', note = 'З', formats = '{11x11}', price_per_hour_minor = 1
		WHERE id = $1`, ids["published"])
	execArgs(t, db, `UPDATE pitches SET note = NULL, price_per_hour_minor = NULL, currency = NULL, free = true
		WHERE id = $1`, ids["published"])
	execArgs(t, db, `UPDATE pitches SET reject_comment = NULL, reviewed_at = now(), reviewed_by_staff_id = $2,
		reviewed_by_label = 'М' WHERE id = $1`, ids["rejected"], pitchStaff)

	// pitch_photos: решение модератора — все три или ни одного
	execArgs(t, db, insertPhoto, ids["published"], u, nil, nil, nil)
	execArgs(t, db, insertPhoto, ids["published"], u, pitchAt, pitchStaff, "М")
	for _, args := range [][]any{{pitchAt, nil, nil}, {nil, pitchStaff, nil}, {pitchAt, pitchStaff, nil}} {
		wantArgsError(t, db, "23514", "pitch_photos_reviewed_all_or_none", insertPhoto, ids["published"], u, args[0], args[1], args[2])
	}

	// pitch_photo_reports: решение — все три или ни одного; комментарий ≤ 200 и только у открытой
	var photo string
	if err := db.QueryRowContext(context.Background(), insertPhoto, ids["published"], u, nil, nil, nil).Scan(&photo); err != nil {
		t.Fatal(err)
	}
	reporters := make([]string, 0, 8)
	for i := range 8 {
		reporters = append(reporters, identityUser(t, db, fmt.Sprintf("rep%d@example.com", i), fmt.Sprintf("rep_%d", i)))
	}
	execArgs(t, db, insertReport, photo, reporters[0], "inappropriate", strings.Repeat("ж", 200), nil, nil, nil)
	execArgs(t, db, insertReport, photo, reporters[1], "other", nil, pitchAt, pitchStaff, "М")
	for i, c := range []struct {
		constraint, reason     string
		comment, at, by, label any
	}{
		{"pitch_photo_reports_comment", "other", strings.Repeat("ж", 201), nil, nil, nil},
		{"pitch_photo_reports_comment", "other", " ", nil, nil, nil},
		{"pitch_photo_reports_comment", "other", "ник и 12", pitchAt, pitchStaff, "М"},
		{"pitch_photo_reports_resolved_all_or_none", "other", nil, pitchAt, nil, "М"},
		{"pitch_photo_reports_resolved_all_or_none", "other", nil, nil, pitchStaff, nil},
		{"pitch_photo_reports_reason_format", "Spam", nil, nil, nil, nil},
	} {
		t.Run(c.constraint+" "+c.reason, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, insertReport, photo, reporters[2+i], c.reason, c.comment, c.at, c.by, c.label)
		})
	}

	// pitch_edit_proposals: ключи changes — подмножество PitchUpdate (без city_id и currency), не пусто; поля решения —
	// по статусу
	pub := ids["published"]
	for _, c := range []struct {
		status              string
		by, label, code, at any
		changes, comment    string
	}{
		{"pending", nil, nil, nil, nil, `{"name": "Поле"}`, ""},
		{"accepted", pitchStaff, "М", nil, pitchAt, `{"surface": "rubber", "formats": ["5x5"]}`, ""},
		{"rejected", pitchStaff, "М", "duplicate", pitchAt, `{"note": null}`, strings.Repeat("к", 1000)},
		{"withdrawn", nil, nil, nil, pitchAt, `{"name": "a", "address": "b", "location": {"lat": 1, "lon": 2}, "district_id": null,
			"surface": "sand", "kind": "indoor", "formats": ["5x5"], "has_lighting": true, "has_changing_rooms": true,
			"has_parking": true, "bookable": false, "free": true, "price_per_hour_minor": null, "note": "c"}`, ""},
		{"closed", nil, nil, nil, pitchAt, `{"free": false}`, ""},
	} {
		u2 := identityUser(t, db, "prop_"+c.status+"@example.com", "prop_"+c.status)
		var comment any
		if c.comment != "" {
			comment = c.comment
		}
		execArgs(t, db, insertProposal, pub, u2, c.changes, c.status, c.by, c.label, c.code, comment, c.at)
	}
	for i, c := range []struct {
		constraint, status, changes  string
		by, label, code, comment, at any
	}{
		{"pitch_edit_proposals_changes_keys", "pending", `{"city_id": "` + pitchStaff + `"}`, nil, nil, nil, nil, nil},
		{"pitch_edit_proposals_changes_keys", "pending", `{"name": "a", "currency": "RUB"}`, nil, nil, nil, nil, nil},
		{"pitch_edit_proposals_changes_keys", "pending", `{}`, nil, nil, nil, nil, nil},
		{"pitch_edit_proposals_changes_keys", "pending", `[]`, nil, nil, nil, nil, nil},
		{"pitch_edit_proposals_changes_keys", "pending", `"name"`, nil, nil, nil, nil, nil},
		{"pitch_edit_proposals_changes_keys", "pending", `null`, nil, nil, nil, nil, nil},
		{"pitch_edit_proposals_status_fields", "pending", `{"name": "a"}`, nil, nil, nil, nil, pitchAt},
		{"pitch_edit_proposals_status_fields", "accepted", `{"name": "a"}`, nil, nil, nil, nil, pitchAt},
		{"pitch_edit_proposals_status_fields", "accepted", `{"name": "a"}`, pitchStaff, nil, nil, nil, pitchAt},
		{"pitch_edit_proposals_status_fields", "accepted", `{"name": "a"}`, pitchStaff, "М", "duplicate", nil, pitchAt},
		{"pitch_edit_proposals_status_fields", "rejected", `{"name": "a"}`, pitchStaff, "М", nil, nil, pitchAt},
		{"pitch_edit_proposals_status_fields", "withdrawn", `{"name": "a"}`, pitchStaff, "М", nil, nil, pitchAt},
		{"pitch_edit_proposals_status_fields", "closed", `{"name": "a"}`, nil, nil, nil, nil, nil},
		{"pitch_edit_proposals_comment_len", "rejected", `{"name": "a"}`, pitchStaff, "М", "other", strings.Repeat("к", 1001), pitchAt},
		{"pitch_edit_proposals_comment_len", "rejected", `{"name": "a"}`, pitchStaff, "М", "other", "", pitchAt},
		{"pitch_edit_proposals_reject_code_format", "rejected", `{"name": "a"}`, pitchStaff, "М", "Other", nil, pitchAt},
	} {
		t.Run(c.constraint+" "+c.status+" "+c.changes, func(t *testing.T) {
			u3 := identityUser(t, db, fmt.Sprintf("bad%d@example.com", i), fmt.Sprintf("bad_%d", i))
			wantArgsError(t, db, "23514", c.constraint, insertProposal, pub, u3, c.changes, c.status, c.by, c.label, c.code,
				c.comment, c.at)
		})
	}
}

// pitchesSnapshotSQL — форма pitches и всего, что на неё ссылается: колонки (тип, NULL, умолчание), ограничения,
// индексы, триггеры, перечисления, функция nearby_pitches (результат и тело), объекты pitch*, FK на pitches.
const pitchesSnapshotSQL = `
SELECT 'col ' || column_name || ' ' || udt_name || ' ' || is_nullable || ' ' || coalesce(column_default, '-')
       || ' ' || coalesce(generation_expression, '-')
  FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'pitches'
UNION ALL
SELECT 'con ' || conrelid::regclass::text || ' ' || conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint
 WHERE conrelid = 'pitches'::regclass OR confrelid = 'pitches'::regclass
UNION ALL
SELECT 'idx ' || indexdef FROM pg_indexes WHERE schemaname = 'public' AND tablename = 'pitches'
UNION ALL
SELECT 'trg ' || tgname FROM pg_trigger WHERE tgrelid = 'pitches'::regclass AND NOT tgisinternal
UNION ALL
SELECT 'type ' || t.typname || ' ' || string_agg(e.enumlabel, ',' ORDER BY e.enumsortorder)
  FROM pg_type t JOIN pg_enum e ON e.enumtypid = t.oid
 WHERE t.typname IN ('pitch_surface', 'pitch_kind', 'moderation_status', 'pitch_status', 'pitch_edit_status')
 GROUP BY t.typname
UNION ALL
SELECT 'fn ' || p.oid::regprocedure::text || ' ' || pg_get_function_result(p.oid) || ' ' || pg_get_function_arguments(p.oid)
       || ' ' || md5(p.prosrc)
  FROM pg_proc p WHERE p.proname = 'nearby_pitches'
UNION ALL
SELECT 'rel ' || c.relkind::text || ' ' || c.relname FROM pg_class c
 WHERE c.relnamespace = 'public'::regnamespace AND c.relname LIKE 'pitch%' AND c.relkind IN ('r', 'v')
ORDER BY 1`

// Откат (спека §5.1 п. 10): на пустой таблице — схема 0029 в точности (с точностью до порядка колонок); published →
// approved, closed → approved + deleted_at = closed_at, остальные статусы — те же; rubber — понятный отказ, версия 30;
// повторный накат — та же схема.
func TestPitchesMigrationDown(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	// форма — на версии 0030: следующие миграции (0031 — выражение name_normalized) её меняют
	if err := migrateTo(t, db, pitchesVersion); err != nil {
		t.Fatalf("down до 0030: %v", err)
	}
	up := snapshotOf(t, db, pitchesSnapshotSQL)
	if err := migrateTo(t, db, playersVersion); err != nil {
		t.Fatalf("down 0030 на пустой: %v", err)
	}
	before := snapshotOf(t, db, pitchesSnapshotSQL)
	for _, want := range []string{
		"col deleted_at timestamptz YES - -", "col reviewed_by uuid YES - -", "col photo_urls _text NO '{}'::text[] -",
		"col admin_phone text YES - -", "col is_bookable bool NO true -", "col typical_price_minor int8 YES - -",
		"col status moderation_status NO 'pending'::moderation_status -", "col id uuid NO gen_random_uuid() -",
		"col formats _match_format NO '{}'::match_format[] -",
		"type moderation_status pending,approved,rejected,merged",
		"type pitch_surface artificial,natural,ground,parquet,asphalt,sand", "trg pitches_updated_at",
	} {
		if !slices.Contains(before, want) {
			t.Errorf("после отката нет %q", want)
		}
	}
	if err := migrateTo(t, db, pitchesVersion); err != nil {
		t.Fatalf("up 0030: %v", err)
	}
	if again := snapshotOf(t, db, pitchesSnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("повторный накат дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}
	if err := migrateTo(t, db, playersVersion); err != nil {
		t.Fatal(err)
	}
	if after := snapshotOf(t, db, pitchesSnapshotSQL); !slices.Equal(after, before) {
		t.Fatalf("второй откат дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(after, before), missingFrom(before, after))
	}
	if err := migrateTo(t, db, pitchesVersion); err != nil {
		t.Fatal(err)
	}

	// данные: статус и deleted_at
	u := identityUser(t, db, "down@example.com", "down")
	rows := map[string]string{}
	for _, s := range []string{"pending", "published", "rejected", "closed"} {
		rows[s] = addPitch(t, db, u, validPitch(s, "", false))
	}
	rows["merged"] = addPitch(t, db, u, validPitch("merged", rows["published"], true))
	closedAt := queryString(t, db, `SELECT closed_at::text FROM pitches WHERE id = $1`, rows["closed"])
	if err := migrateTo(t, db, playersVersion); err != nil {
		t.Fatalf("down 0030 со строками: %v", err)
	}
	for _, c := range []struct{ was, want string }{
		{"pending", "pending -"}, {"published", "approved -"}, {"rejected", "rejected -"},
		{"closed", "approved " + closedAt}, {"merged", "merged -"},
	} {
		if got := queryString(t, db, `SELECT status::text || ' ' || coalesce(deleted_at::text, '-') FROM pitches WHERE id = $1`,
			rows[c.was]); got != c.want {
			t.Errorf("откат %s: %q, ждали %q", c.was, got, c.want)
		}
	}
	execArgs(t, db, `DELETE FROM pitches WHERE merged_into_id IS NOT NULL`)
	execArgs(t, db, `DELETE FROM pitches`)

	// rubber в старый тип не влезает — понятный отказ до изменений
	if err := migrateTo(t, db, pitchesVersion); err != nil {
		t.Fatal(err)
	}
	rubber := validPitch("pending", "", false)
	rubber.surface = "sport_floor"
	addPitch(t, db, u, rubber)
	rubber.surface = "rubber"
	addPitch(t, db, u, rubber)
	err := migrateTo(t, db, playersVersion)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "P0001" || !strings.Contains(pg.Message, "rubber") ||
		!strings.Contains(pg.Message, "sport_floor") {
		t.Fatalf("ждали понятный отказ отката (rubber, sport_floor), получили: %v", err)
	}
	if v := dbVersion(t, db); v != pitchesVersion {
		t.Fatalf("версия после отказа отката = %d", v)
	}
	execArgs(t, db, `DELETE FROM pitches`)
	if err := migrateTo(t, db, playersVersion); err != nil {
		t.Fatal(err)
	}
	if err := migrateTo(t, db, pitchesVersion); err != nil {
		t.Fatalf("up 0030 снова: %v", err)
	}
	if again := snapshotOf(t, db, pitchesSnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("накат после отказа дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}
}

// Триггера set_updated_at на pitches нет (спека §5.1 п. 1): updated_at — из clock.Clock параметром, now() его не
// перезаписывает.
func TestPitchesNoUpdatedAtTrigger(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if got := queryString(t, db, `SELECT count(*)::text FROM pg_trigger WHERE tgrelid = 'pitches'::regclass
		AND NOT tgisinternal`); got != "0" {
		t.Fatalf("триггеров на pitches: %s", got)
	}
	u := identityUser(t, db, "trigger@example.com", "trigger")
	id := addPitch(t, db, u, validPitch("pending", "", false))
	execArgs(t, db, `UPDATE pitches SET name = 'Поле', updated_at = $2 WHERE id = $1`, id, pitchAt)
	var got time.Time
	if err := db.QueryRowContext(context.Background(), `SELECT updated_at FROM pitches WHERE id = $1`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if !got.Equal(pitchAt) {
		t.Fatalf("updated_at = %v, ждали %v", got, pitchAt)
	}
}

// nearby_pitches (спека §5.1 п. 8): pending и published своего города в радиусе (по умолчанию 150 м) — по
// расстоянию, со status и submitted_by; rejected, closed, merged, чужой город и дальше радиуса — нет.
func TestNearbyPitchesFunction(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	u := identityUser(t, db, "nearby@example.com", "nearby")
	at := func(r pitchRow, m float64) pitchRow { r.meters = m; return r }
	pub := addPitch(t, db, u, at(validPitch("published", "", false), 140))
	pend := addPitch(t, db, u, at(validPitch("pending", "", false), 20))
	addPitch(t, db, u, at(validPitch("rejected", "", false), 30))
	addPitch(t, db, u, at(validPitch("closed", "", false), 40))
	addPitch(t, db, u, at(validPitch("merged", pub, true), 50))
	addPitch(t, db, u, at(validPitch("merged", pub, false), 60))
	far := addPitch(t, db, u, at(validPitch("published", "", false), 151))
	other := at(validPitch("published", "", false), 10)
	other.city = "mihaylovsk"
	addPitch(t, db, u, other)

	const call = `SELECT string_agg(id::text || ' ' || status::text || ' ' || submitted_by::text || ' ' ||
		round(distance_m)::text, '|' ORDER BY distance_m) FROM nearby_pitches(` + stavropol + `,
		ST_Y(` + pitchOrigin + `::geometry), ST_X(` + pitchOrigin + `::geometry)%s)`
	want := pend + " pending " + u + " 20|" + pub + " published " + u + " 140"
	if got := queryString(t, db, strings.Replace(call, "%s", "", 1)); got != want {
		t.Errorf("радиус по умолчанию:\n%s\nждали\n%s", got, want)
	}
	if got := queryString(t, db, strings.Replace(call, "%s", ", 200", 1)); got != want+"|"+far+" published "+u+" 151" {
		t.Errorf("радиус 200: %s", got)
	}
	if got := queryString(t, db, strings.Replace(call, "%s", ", 100", 1)); got != pend+" pending "+u+" 20" {
		t.Errorf("радиус 100: %s", got)
	}
	if got := queryString(t, db, `SELECT pg_get_function_result('nearby_pitches(uuid, double precision, double precision,
		double precision)'::regprocedure)`); got != "TABLE(id uuid, name text, status pitch_status, submitted_by uuid, "+
		"distance_m double precision)" {
		t.Errorf("результат функции: %s", got)
	}
}

// «Мои предложения» (ListMyProposals: WHERE proposed_by ORDER BY created_at DESC, id DESC, финальное ревью A m1) —
// индекс в порядке выдачи; таблица только растёт, без него каждый список — проход по всей истории предложений.
func TestPitchEditProposalsByAuthorIndex(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	const want = "CREATE INDEX pitch_edit_proposals_proposed_by_idx ON public.pitch_edit_proposals USING btree " +
		"(proposed_by, created_at DESC, id DESC)"
	got := queryStrings(t, db, `SELECT indexdef FROM pg_indexes WHERE schemaname = 'public'
		AND tablename = 'pitch_edit_proposals' ORDER BY indexname`)
	if !slices.Contains(got, want) {
		t.Fatalf("индекса «мои предложения» нет:\n%q\nждали %q", got, want)
	}
}

// formats без умолчания (финальное ревью A m2): '{}' из 0005 всегда нарушает pitches_formats_len — вставка без
// formats должна давать 23502 «NOT NULL», а не вводящее в заблуждение 23514. Откат возвращает умолчание 0005 —
// проверяет TestPitchesMigrationDown.
func TestPitchesFormatsNoDefault(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if got := queryString(t, db, `SELECT coalesce(column_default, '-') FROM information_schema.columns
		WHERE table_schema = 'public' AND table_name = 'pitches' AND column_name = 'formats'`); got != "-" {
		t.Fatalf("умолчание pitches.formats = %s, ждали без умолчания", got)
	}
}

// Одна открытая жалоба пары (спека §5.1 п. 7, Р34): вторая — 23505; после решения — новая строка; ON CONFLICT
// частичного индекса — без ошибки и без строки.
func TestPhotoReportsPartialUnique(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	u := identityUser(t, db, "photo@example.com", "photo")
	r := identityUser(t, db, "reporter@example.com", "reporter")
	pitch := addPitch(t, db, u, validPitch("published", "", false))
	var photo string
	if err := db.QueryRowContext(context.Background(), insertPhoto, pitch, u, nil, nil, nil).Scan(&photo); err != nil {
		t.Fatal(err)
	}
	execArgs(t, db, insertReport, photo, r, "inappropriate", "первая", nil, nil, nil)
	wantArgsError(t, db, "23505", "pitch_photo_reports_open_key", insertReport, photo, r, "other", nil, nil, nil, nil)
	const onConflict = `INSERT INTO pitch_photo_reports (id, object_id, reporter_id, reason_code, created_at)
		VALUES (gen_random_uuid(), $1, $2, 'other', now())
		ON CONFLICT (object_id, reporter_id) WHERE resolved_at IS NULL DO NOTHING`
	execArgs(t, db, onConflict, photo, r)
	if got := queryString(t, db, `SELECT count(*)::text FROM pitch_photo_reports`); got != "1" {
		t.Fatalf("строк после ON CONFLICT: %s", got)
	}
	execArgs(t, db, `UPDATE pitch_photo_reports SET resolved_at = now(), resolved_by_staff_id = $1, resolved_by_label = 'М',
		comment = NULL`, pitchStaff)
	execArgs(t, db, insertReport, photo, r, "other", "снова", nil, nil, nil)
	execArgs(t, db, onConflict, photo, r)
	if got := queryString(t, db, `SELECT count(*)::text || ' ' || count(*) FILTER (WHERE resolved_at IS NULL)::text
		FROM pitch_photo_reports`); got != "2 1" {
		t.Fatalf("строк после повторной жалобы: %s", got)
	}
}
