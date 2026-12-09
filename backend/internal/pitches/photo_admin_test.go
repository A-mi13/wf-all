package pitches_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/perm"
)

// Решения модератора по фото и жалобам (спека §3.5, §3.5.1, §3.5.2; план Task 9): граница «что видел модератор»
// (photo_ids, reported_until — ревью спеки R1-I2), снятие с каскадом жалоб, «оставить» без комментариев.

// queueItem — элемент очереди вида kind по полю pitchID (photo_report — по фото itemID); нет — nil.
func queueItem(t *testing.T, svc pitches.AdminService, st *auth.Staff, kind string, itemID uuid.UUID) *pitches.QueueItem {
	t.Helper()
	k := kind
	for _, it := range queueAll(t, svc, st, pitches.QueueFilter{Kind: &k}, 100) {
		switch {
		case kind == pitches.KindPhotoReport && it.Photo != nil && it.Photo.ID == itemID:
			return &it
		case kind != pitches.KindPhotoReport && it.Pitch.ID == itemID:
			return &it
		}
	}
	return nil
}

// reviewedSet — id фото поля с reviewed_at IS NOT NULL (по возрастанию, как uuid в базе).
func (e *env) reviewedSet(t *testing.T, pitchID uuid.UUID) []uuid.UUID {
	t.Helper()
	rows, err := e.owner.Query(context.Background(), `SELECT object_id FROM pitch_photos
		WHERE pitch_id = $1 AND reviewed_at IS NOT NULL ORDER BY object_id`, pitchID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func sorted(ids ...uuid.UUID) []uuid.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	return out
}

func adminPhotoIDs(card pitches.AdminPitch) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(card.Photos))
	for _, ph := range card.Photos {
		out = append(out, ph.ID)
	}
	return out
}

// TestPublishShownPhotosOnly (R1-I2) — модератор читает карточку с двумя фото → автор прикрепляет третье → Publish с
// прежними photo_ids: третье reviewed_at IS NULL и элемент photos в очереди; чужое фото и уже просмотренное в
// photo_ids пропускаются без ошибки (подпись прежнего просмотра не меняется). То же для ReviewPhotos: показанные
// отмечены, добавленное после показа остаётся в элементе; повтор и снятое — без ошибки и без новой записи журнала.
func TestPublishShownPhotosOnly(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "spo_author")
	mod := e.member(t, perm.Moderator, e.city)
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	ph1 := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(-2*time.Hour))
	ph2 := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(-time.Hour))
	card, err := svc.Pitch(ctx, mod, pid, "")
	if err != nil {
		t.Fatal(err)
	}
	shown := adminPhotoIDs(card)
	if len(shown) != 2 {
		t.Fatalf("в карточке %d фото", len(shown))
	}
	ph3 := e.photo(t, pid, author.UserID, media.StateReady, testNow) // прикреплено после открытия карточки
	other := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published", Lat: center.Lat + 0.01})
	foreign := e.photo(t, other, author.UserID, media.StateReady, testNow)
	out, err := svc.Publish(ctx, act(mod), pid, 1, append(shown, foreign))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := e.reviewedSet(t, pid), sorted(ph1, ph2); !slices.Equal(got, want) {
		t.Fatalf("просмотрены %v, ждали %v", got, want)
	}
	if len(e.reviewedSet(t, other)) != 0 {
		t.Fatal("чужое фото отмечено")
	}
	for _, ph := range out.Photos {
		if (ph.ReviewedAt == nil) != (ph.ID == ph3) {
			t.Fatalf("ответ: фото %s reviewed_at %v", ph.ID, ph.ReviewedAt)
		}
	}
	it := queueItem(t, svc, mod, pitches.KindPhotos, pid)
	if it == nil || len(it.Photos) != 1 || it.Photos[0].ID != ph3 {
		t.Fatalf("элемент photos: %+v", it)
	}

	// ReviewPhotos: элемент показан с ph3 → автор прикрепил ph4 → «оставить» прежние
	shownItem := []uuid.UUID{ph3}
	ph4 := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(time.Minute))
	if _, err := svc.ReviewPhotos(ctx, act(mod), pid, append(shownItem, ph1, foreign)); err != nil {
		t.Fatal(err)
	}
	if got, want := e.reviewedSet(t, pid), sorted(ph1, ph2, ph3); !slices.Equal(got, want) {
		t.Fatalf("после review %v, ждали %v", got, want)
	}
	if it := queueItem(t, svc, mod, pitches.KindPhotos, pid); it == nil || len(it.Photos) != 1 || it.Photos[0].ID != ph4 {
		t.Fatalf("элемент после review: %+v", it)
	}
	as := e.audits(t, "pitches.photos_reviewed")
	if len(as) != 1 || as[0].ObjectID != ph3 || as[0].ScopeCity != e.city || len(e.events(t, pid)) != 1 {
		t.Fatalf("аудит review %+v", as)
	}
	// повтор и несуществующее — без ошибки, без записей
	if _, err := svc.ReviewPhotos(ctx, act(mod), pid, []uuid.UUID{ph3, uuid.New()}); err != nil {
		t.Fatal(err)
	}
	if n := len(e.audits(t, "pitches.photos_reviewed")); n != 1 {
		t.Fatalf("повтор записал журнал: %d", n)
	}
	// второй модератор оставляет ph4 — элемент пропадает
	if _, err := svc.ReviewPhotos(ctx, act(e.member(t, perm.Admin)), pid, []uuid.UUID{ph4}); err != nil {
		t.Fatal(err)
	}
	if it := queueItem(t, svc, mod, pitches.KindPhotos, pid); it != nil {
		t.Fatalf("элемент остался: %+v", it)
	}
}

// TestDismissReportedUntil (R1-I2, R1-I3) — модератор читает жалобы → подаётся новая → Dismiss с прежним until:
// новая открыта, элемент photo_report в очереди с одной жалобой; закрытые — resolved_*, comment = NULL, фото отмечено
// просмотренным; аудит {object_id, count, reasons} без комментариев. Закрывать нечего — без изменений и аудита.
// Жалоба → «оставить» → жалоба той же пары — новая строка и элемент с одной жалобой.
func TestDismissReportedUntil(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "dru_author")
	mod := e.member(t, perm.Moderator, e.city)
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	ph := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(-3*time.Hour))
	r1, r2, r3 := e.player(t, "dru_r1"), e.player(t, "dru_r2"), e.player(t, "dru_r3")
	e.report(t, ph, r1.UserID, "offensive", "Неприличный жест Васи", testNow.Add(-2*time.Hour))
	e.report(t, ph, r2.UserID, "people", "", time.Date(2026, 12, 4, 17, 40, 0, 123456000, time.UTC))
	shown, err := svc.PhotoReports(ctx, mod, pid, ph)
	if err != nil || len(shown) != 2 {
		t.Fatalf("жалобы %+v %v", shown, err)
	}
	until := shown[len(shown)-1].CreatedAt // самая новая показанная, с микросекундами
	e.report(t, ph, r3.UserID, "people", "На фото мой ребёнок", until.Add(time.Microsecond))

	if _, err := svc.DismissReports(ctx, act(mod), pid, ph, until); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1 AND resolved_at = $2
		AND resolved_by_label = 'Ольга В.' AND comment IS NULL`, ph, testNow); n != 2 {
		t.Fatalf("закрыто %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE reporter_id = $1 AND resolved_at IS NULL
		AND comment IS NOT NULL`, r3.UserID); n != 1 {
		t.Fatal("новая жалоба закрыта вслепую")
	}
	if got := e.reviewedSet(t, pid); !slices.Equal(got, []uuid.UUID{ph}) {
		t.Fatalf("фото не отмечено просмотренным: %v", got)
	}
	it := queueItem(t, svc, mod, pitches.KindPhotoReport, ph)
	if it == nil || it.ReportCount == nil || *it.ReportCount != 1 {
		t.Fatalf("элемент photo_report: %+v", it)
	}
	as := e.audits(t, "pitches.photo_reports_dismissed")
	if len(as) != 1 || as[0].ObjectID != ph || as[0].ScopeCity != e.city || as[0].Reason != "" ||
		strings.Contains(as[0].Before+as[0].After, "Вас") {
		t.Fatalf("аудит %+v", as)
	}
	after := jsonOf(t, as[0].After)
	if after["count"] != float64(2) || after["object_id"] != ph.String() {
		t.Fatalf("after %v", after)
	}
	if rs, _ := after["reasons"].([]any); len(rs) != 2 || rs[0] != "offensive" || rs[1] != "people" {
		t.Fatalf("причины %v", after["reasons"])
	}
	// закрывать нечего (граница раньше открытой) — 200 без изменений и журнала
	if _, err := svc.DismissReports(ctx, act(mod), pid, ph, until); err != nil {
		t.Fatal(err)
	}
	if n := len(e.audits(t, "pitches.photo_reports_dismissed")); n != 1 {
		t.Fatalf("пустое «оставить» записало журнал: %d", n)
	}
	// R1-I3: «оставить» r3 → r1 жалуется снова — новая строка, элемент с одной жалобой
	if _, err := svc.DismissReports(ctx, act(mod), pid, ph, until.Add(time.Microsecond)); err != nil {
		t.Fatal(err)
	}
	e.report(t, ph, r1.UserID, "people", "", testNow)
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE reporter_id = $1`, r1.UserID); n != 2 {
		t.Fatalf("строк пары %d", n)
	}
	if it := queueItem(t, svc, mod, pitches.KindPhotoReport, ph); it == nil || *it.ReportCount != 1 {
		t.Fatalf("элемент после повторной жалобы: %+v", it)
	}
	// фото не этого поля — 404 photo_not_found
	other := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published", Lat: center.Lat + 0.01})
	_, err = svc.DismissReports(ctx, act(mod), other, ph, testNow)
	wantCode(t, err, http.StatusNotFound, pitches.CodePhotoNotFound)
}

// TestTakeDown — снятие: строки жалоб ушли каскадом (под ролью admin: ссылочный триггер — от владельца), в аудите
// reports_closed (только открытые), объект taken_down (аудит и событие media); фото чужого поля и повтор — 404
// photo_not_found; событий pitches нет.
func TestTakeDown(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "td_author")
	mod := e.member(t, perm.Moderator, e.city)
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	ph := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(-time.Hour))
	keep := e.photo(t, pid, author.UserID, media.StateReady, testNow)
	e.report(t, ph, e.player(t, "td_r1").UserID, "people", "Там дети", testNow)
	e.report(t, ph, e.player(t, "td_r2").UserID, "offensive", "", testNow)
	e.report(t, ph, e.player(t, "td_r3").UserID, "other", "", testNow.Add(-time.Hour))
	e.exec(t, `UPDATE pitch_photo_reports SET resolved_at = now(), resolved_by_staff_id = gen_random_uuid(),
		resolved_by_label = 'Модератор', comment = NULL WHERE reason_code = 'other'`)
	other := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published", Lat: center.Lat + 0.01})
	_, err := svc.TakeDownPhoto(ctx, act(mod), other, ph, "people")
	wantCode(t, err, http.StatusNotFound, pitches.CodePhotoNotFound)

	card, err := svc.TakeDownPhoto(ctx, act(mod), pid, ph, "people")
	if err != nil {
		t.Fatal(err)
	}
	if ids := adminPhotoIDs(card); !slices.Equal(ids, []uuid.UUID{keep}) {
		t.Fatalf("фото в карточке %v", ids)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE object_id = $1`, ph); n != 0 {
		t.Fatal("строка фото осталась")
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1`, ph); n != 0 {
		t.Fatalf("жалоб осталось %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM media_objects WHERE id = $1 AND state = 'taken_down'`, ph); n != 1 {
		t.Fatal("объект не снят")
	}
	as := e.audits(t, "pitches.photo_taken_down")
	if len(as) != 1 || as[0].ObjectID != ph || as[0].ScopeCity != e.city || as[0].Reason != "people" ||
		strings.Contains(as[0].After, "дети") {
		t.Fatalf("аудит %+v", as)
	}
	if after := jsonOf(t, as[0].After); after["reports_closed"] != float64(2) || after["object_id"] != ph.String() {
		t.Fatalf("after %v", after)
	}
	if n := len(e.audits(t, "media.object_taken_down")); n != 1 {
		t.Fatalf("аудит media %d", n)
	}
	if len(e.events(t, pid)) != 0 || len(e.events(t, ph)) != 1 {
		t.Fatalf("события поля %v, объекта %v", e.events(t, pid), e.events(t, ph))
	}
	_, err = svc.TakeDownPhoto(ctx, act(mod), pid, ph, "people")
	wantCode(t, err, http.StatusNotFound, pitches.CodePhotoNotFound)
}
