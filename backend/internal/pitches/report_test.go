package pitches_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
)

// Жалоба на фото (спека §3.5.2, R12, Р34, Р35): видимое поле и живое фото у него; повтор при открытой — без строки,
// ответ тот же; после решения пара жалуется снова; санкции не мешают; комментарий — класс символов; created_at —
// часы сервиса.
func TestReportPhoto(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	author := e.captain(t, "rep_author")
	me := e.player(t, "rep_me")
	second := e.player(t, "rep_second")
	pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	ph := e.photo(t, pub, author.UserID, media.StateReady, testNow)
	open := func(reporter uuid.UUID) int {
		t.Helper()
		return e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1 AND reporter_id = $2
			AND resolved_at IS NULL`, ph, reporter)
	}
	all := func() int {
		t.Helper()
		return e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1`, ph)
	}

	in := pitches.ReportInput{ReasonCode: "people", Comment: "  На фото мой ребёнок  "}
	if err := svc.ReportPhoto(ctx, me.UserID, pub, ph, in); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1 AND reporter_id = $2
		AND reason_code = 'people' AND comment = 'На фото мой ребёнок' AND created_at = $3`, ph, me.UserID, testNow); n != 1 {
		t.Fatalf("строка жалобы: %d", n)
	}
	// повтор при открытой (другая причина) — тот же ответ, строки нет
	if err := svc.ReportPhoto(ctx, me.UserID, pub, ph, pitches.ReportInput{ReasonCode: "offensive"}); err != nil {
		t.Fatalf("повтор: %v", err)
	}
	if n := all(); n != 1 {
		t.Fatalf("после повтора строк %d", n)
	}
	// после решения «оставить» — новая строка той же пары
	e.exec(t, `UPDATE pitch_photo_reports SET resolved_at = now(), resolved_by_staff_id = gen_random_uuid(),
		resolved_by_label = 'Модератор', comment = NULL WHERE object_id = $1`, ph)
	if err := svc.ReportPhoto(ctx, me.UserID, pub, ph, pitches.ReportInput{ReasonCode: "not_this_pitch"}); err != nil {
		t.Fatal(err)
	}
	if n, o := all(), open(me.UserID); n != 2 || o != 1 {
		t.Fatalf("после решения: строк %d, открытых %d", n, o)
	}
	// второй игрок; жалоба автора на своё фото и санкция captain не мешают
	if err := svc.ReportPhoto(ctx, second.UserID, pub, ph, pitches.ReportInput{ReasonCode: "other", Comment: "Ник 42"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReportPhoto(ctx, author.UserID, pub, ph, pitches.ReportInput{ReasonCode: "other"}); err != nil {
		t.Fatalf("санкция/своё фото: %v", err)
	}
	if o := open(second.UserID) + open(author.UserID); o != 2 {
		t.Fatalf("открытых второго и автора: %d", o)
	}

	// комментарий: перевод строки, bidi, невидимый — 422 format; строк не прибавилось
	before := all()
	for _, c := range []string{"строка\nвторая", "текст \u202eперевёрнут", "сло\u200bво"} {
		err := svc.ReportPhoto(ctx, e.player(t, "rep_fmt_"+uuid.NewString()[:8]).UserID, pub, ph,
			pitches.ReportInput{ReasonCode: "other", Comment: c})
		wantField(t, err, "comment", "format")
	}
	if n := all(); n != before {
		t.Fatalf("строк после отказов формата: %d → %d", before, n)
	}

	// поле не видно — 404 not_found (и с негодным комментарием: видимость раньше); фото не у поля, не живое — 404
	// photo_not_found
	hidden := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	hiddenPh := e.photo(t, hidden, author.UserID, media.StateReady, testNow)
	err := svc.ReportPhoto(ctx, me.UserID, hidden, hiddenPh, pitches.ReportInput{ReasonCode: "people"})
	wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	err = svc.ReportPhoto(ctx, me.UserID, hidden, hiddenPh, pitches.ReportInput{ReasonCode: "people", Comment: "а\nб"})
	wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	err = svc.ReportPhoto(ctx, me.UserID, uuid.New(), ph, pitches.ReportInput{ReasonCode: "people"})
	wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	pub2 := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	rejected := e.photo(t, pub, author.UserID, media.StateRejected, testNow)
	for _, c := range []struct{ pitch, photo uuid.UUID }{{pub2, ph}, {pub, uuid.New()}, {pub, rejected}} {
		err := svc.ReportPhoto(ctx, me.UserID, c.pitch, c.photo, pitches.ReportInput{ReasonCode: "people"})
		wantCode(t, err, http.StatusNotFound, pitches.CodePhotoNotFound)
	}
	// санкция captain у жалобщика не мешает (Р34)
	r := e.captain(t, "rep_restricted")
	if err := svc.ReportPhoto(ctx, restricted(r).UserID, pub, ph, pitches.ReportInput{ReasonCode: "people"}); err != nil {
		t.Fatal(err)
	}
}

// Две параллельные жалобы одной пары (барьер): внешняя транзакция держит незакоммиченную открытую жалобу пары, обе
// вставки ждут её на частичном уникальном индексе; откат внешней — одна вставка проходит, вторая DO NOTHING; обе без
// ошибки, строка одна.
func TestReportPhotoConcurrent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	author := e.captain(t, "rc_author")
	me := e.player(t, "rc_me")
	pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	ph := e.photo(t, pub, author.UserID, media.StateReady, testNow)

	hold, err := e.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `INSERT INTO pitch_photo_reports (id, object_id, reporter_id, reason_code, created_at)
		VALUES (gen_random_uuid(), $1, $2, 'people', $3)`, ph, me.UserID, testNow.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	var errs [2]error
	var wg sync.WaitGroup
	for i := range 2 {
		wg.Go(func() {
			errs[i] = svc.ReportPhoto(ctx, me.UserID, pub, ph, pitches.ReportInput{ReasonCode: "offensive"})
		})
	}
	ok := lockWaiters(t, e, 2)
	_ = hold.Rollback(ctx)
	wg.Wait()
	if !ok {
		t.Fatalf("жалобы не встали на индекс пары; итоги %v", errs)
	}
	for i, err := range errs {
		if err != nil {
			t.Fatalf("жалоба %d: %v", i, err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1`, ph); n != 1 {
		t.Fatalf("строк жалоб: %d", n)
	}
}
