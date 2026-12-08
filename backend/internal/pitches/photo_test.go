package pitches_test

import (
	"bytes"
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/blob"
)

// declared — заявка файла фото (PNG, 10 байт; по билету кладётся ровно столько).
var declared = media.Declared{ContentType: "image/png", Bytes: 10}

// upload — «начать» и «загрузку по билету» игрока p к полю: билет и файл во входящем; upload_id.
func (e *env) upload(t *testing.T, svc pitches.Service, p *auth.Principal, pitchID uuid.UUID) uuid.UUID {
	t.Helper()
	tk, err := svc.StartPhotoUpload(context.Background(), p, pitchID, declared)
	if err != nil {
		t.Fatalf("StartPhotoUpload: %v", err)
	}
	e.putInbox(t, tk.UploadID)
	return tk.UploadID
}

func (e *env) putInbox(t *testing.T, uploadID uuid.UUID) {
	t.Helper()
	if err := e.inbox.Put(context.Background(), uploadID.String(), bytes.NewReader(make([]byte, declared.Bytes)),
		blob.PutOptions{ContentType: declared.ContentType}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) objectState(t *testing.T, oid uuid.UUID) string {
	t.Helper()
	var st string
	if err := e.owner.QueryRow(context.Background(), `SELECT state FROM media_objects WHERE id = $1`, oid).Scan(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

// photoIDs — id фото карточки по порядку.
func photoIDs(p pitches.Pitch) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(p.Photos))
	for _, ph := range p.Photos {
		out = append(out, ph.ID)
	}
	return out
}

// «Начать загрузку» (спека §3.5, §3.1, R5, R18): видимость раньше статуса и прав, статус раньше прав, предел живых —
// по состоянию media; без хранилища — 503 от media и can_add_photo = false.
func TestStartPhotoUpload(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	author := e.captain(t, "start_author")
	other := e.captain(t, "start_other")
	stranger := e.player(t, "start_stranger")
	mine := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})

	t.Run("видимость_и_статус", func(t *testing.T) {
		svc := e.svc(withAccess(pitchestest.RelatedTo(stranger.UserID, mine)))
		rejected := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "rejected"})
		closed := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "closed"})
		merged := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "merged", MergedInto: pub, Reviewed: true})
		cases := []struct {
			name   string
			p      *auth.Principal
			pitch  uuid.UUID
			status int
			code   string
		}{
			{"чужой pending", other, mine, http.StatusNotFound, pitches.CodeNotFound},
			{"нет поля", author, uuid.New(), http.StatusNotFound, pitches.CodeNotFound},
			{"по делу к чужому pending", stranger, mine, http.StatusForbidden, pitches.CodeNotCaptain},
			{"свой rejected", author, rejected, http.StatusConflict, pitches.CodeNotPublished},
			{"closed", other, closed, http.StatusConflict, pitches.CodeNotPublished},
			{"merged опубликованное", other, merged, http.StatusConflict, pitches.CodeNotPublished},
		}
		for _, c := range cases {
			_, err := svc.StartPhotoUpload(ctx, c.p, c.pitch, declared)
			wantCode(t, err, c.status, c.code)
		}
		if n := e.count(t, `SELECT count(*) FROM media_objects`); n != 0 {
			t.Fatalf("объектов media после отказов: %d", n)
		}
	})

	t.Run("права", func(t *testing.T) {
		svc := e.svc()
		_, err := svc.StartPhotoUpload(ctx, stranger, pub, declared)
		wantCode(t, err, http.StatusForbidden, pitches.CodeNotCaptain)
		_, err = svc.StartPhotoUpload(ctx, e.captainIn(t, "start_far", e.seedCity(t, pitchestest.City{Code: "XD",
			Enabled: true})), pub, declared)
		wantCode(t, err, http.StatusForbidden, pitches.CodeNotCaptain)
		_, err = svc.StartPhotoUpload(ctx, restricted(other), pub, declared)
		wantCode(t, err, http.StatusForbidden, "identity.restricted")
		_, err = svc.StartPhotoUpload(ctx, restricted(author), mine, declared)
		wantCode(t, err, http.StatusForbidden, "identity.restricted")
		// автор своего pending и капитан города к published — билет
		for _, c := range []struct {
			p     *auth.Principal
			pitch uuid.UUID
		}{{author, mine}, {other, pub}} {
			tk, err := svc.StartPhotoUpload(ctx, c.p, c.pitch, declared)
			if err != nil {
				t.Fatal(err)
			}
			if n := e.count(t, `SELECT count(*) FROM media_uploads WHERE object_id = $1 AND intended_owner_type = $2
				AND intended_owner_id = $3`, tk.UploadID, pitches.PhotoOwnerType, c.pitch); n != 1 {
				t.Fatalf("билет %s на поле %s: %d", tk.UploadID, c.pitch, n)
			}
		}
	})

	t.Run("предел", func(t *testing.T) {
		svc := e.svc()
		full := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		for i := range 2 {
			e.photo(t, full, author.UserID, media.StateReady, testNow.Add(time.Duration(i)*time.Second))
		}
		e.photo(t, full, author.UserID, media.StateRejected, testNow)  // R5: не живое
		e.photo(t, full, author.UserID, media.StateTakenDown, testNow) // R5: не живое
		if _, err := svc.StartPhotoUpload(ctx, other, full, declared); err != nil {
			t.Fatalf("третье при двух живых: %v", err)
		}
		e.photo(t, full, author.UserID, media.StateProcessing, testNow)
		before := e.count(t, `SELECT count(*) FROM media_objects`)
		_, err := svc.StartPhotoUpload(ctx, other, full, declared)
		wantCode(t, err, http.StatusConflict, pitches.CodePhotoLimit)
		if n := e.count(t, `SELECT count(*) FROM media_objects`); n != before {
			t.Fatalf("объект при отказе предела: %d → %d", before, n)
		}
	})

	t.Run("без_хранилища", func(t *testing.T) {
		svc := e.svc(withoutStorage())
		_, err := svc.StartPhotoUpload(ctx, author, mine, declared)
		wantCode(t, err, http.StatusServiceUnavailable, media.CodeUnavailable)
		_, err = svc.AttachPhoto(ctx, author, mine, uuid.New(), "")
		wantCode(t, err, http.StatusServiceUnavailable, media.CodeUnavailable)
		got, err := svc.Get(ctx, author, mine, "")
		if err != nil || got.CanAddPhoto {
			t.Fatalf("Get без хранилища: can_add_photo %v, %v", got.CanAddPhoto, err)
		}
	})
}

// «Завершить» (спека §3.5, §3.13): предел под FOR UPDATE поля, права заново, повтор — тот же ответ, фото к published —
// reviewed_at NULL; чужая загрузка — отказ media с откатом строки.
func TestAttachPhoto(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	author := e.captain(t, "attach_author")
	other := e.captain(t, "attach_other")

	t.Run("published", func(t *testing.T) {
		pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		up := e.upload(t, svc, other, pub)
		got, err := svc.AttachPhoto(ctx, other, pub, up, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Photos) != 1 || got.Photos[0].ID != up || got.Photos[0].Image.State != media.StateProcessing ||
			!got.Photos[0].AddedByMe || got.ID != pub {
			t.Fatalf("ответ %+v", got.Photos)
		}
		if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE object_id = $1 AND pitch_id = $2 AND added_by_user = $3
			AND reviewed_at IS NULL AND reviewed_by_staff_id IS NULL AND created_at = $4`, up, pub, other.UserID, testNow); n != 1 {
			t.Fatalf("строка фото к published: %d", n)
		}
		if st := e.objectState(t, up); st != string(media.StateUploaded) {
			t.Fatalf("объект %s", st)
		}
		if n := e.count(t, `SELECT count(*) FROM river_job WHERE kind = 'media.process' AND args->>'object_id' = $1`,
			up.String()); n != 1 {
			t.Fatalf("задач media.process: %d", n)
		}
	})

	t.Run("повтор", func(t *testing.T) {
		mine := e.pitch(t, pitchestest.Pitch{By: author.UserID})
		up := e.upload(t, svc, author, mine)
		first, err := svc.AttachPhoto(ctx, author, mine, up, "")
		if err != nil {
			t.Fatal(err)
		}
		again, err := svc.AttachPhoto(ctx, author, mine, up, "")
		if err != nil {
			t.Fatalf("повтор: %v", err)
		}
		if ids := photoIDs(again); len(ids) != 1 || ids[0] != up || len(first.Photos) != 1 {
			t.Fatalf("повтор: %v", ids)
		}
		if n := e.count(t, `SELECT count(*) FROM river_job WHERE kind = 'media.process' AND args->>'object_id' = $1`,
			up.String()); n != 1 {
			t.Fatalf("задач media.process после повтора: %d", n)
		}
	})

	t.Run("четвёртое", func(t *testing.T) {
		pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		ups := []uuid.UUID{e.upload(t, svc, other, pub)} // билет при нуле живых
		e.photo(t, pub, author.UserID, media.StateReady, testNow)
		e.photo(t, pub, author.UserID, media.StateUploaded, testNow)
		ups = append(ups, e.upload(t, svc, other, pub)) // билет при двух живых
		if _, err := svc.AttachPhoto(ctx, other, pub, ups[0], ""); err != nil {
			t.Fatalf("третье: %v", err)
		}
		_, err := svc.AttachPhoto(ctx, other, pub, ups[1], "")
		wantCode(t, err, http.StatusConflict, pitches.CodePhotoLimit)
		if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE object_id = $1`, ups[1]); n != 0 {
			t.Fatal("строка четвёртого фото записана")
		}
		if st := e.objectState(t, ups[1]); st != string(media.StatePendingUpload) {
			t.Fatalf("четвёртый объект %s", st)
		}
	})

	t.Run("права_заново", func(t *testing.T) {
		pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		up := e.upload(t, svc, other, pub)
		revoked := *other
		revoked.Roles = nil
		_, err := svc.AttachPhoto(ctx, &revoked, pub, up, "")
		wantCode(t, err, http.StatusForbidden, pitches.CodeNotCaptain)
		_, err = svc.AttachPhoto(ctx, restricted(other), pub, up, "")
		wantCode(t, err, http.StatusForbidden, "identity.restricted")
		// поле закрыли между start и attach — 409 not_published
		e.exec(t, `UPDATE pitches SET status = 'closed', closed_at = now(), close_code = 'gone' WHERE id = $1`, pub)
		_, err = svc.AttachPhoto(ctx, other, pub, up, "")
		wantCode(t, err, http.StatusConflict, pitches.CodeNotPublished)
		if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE pitch_id = $1`, pub); n != 0 {
			t.Fatalf("строк фото: %d", n)
		}
	})

	t.Run("чужая_загрузка", func(t *testing.T) {
		pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		pub2 := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		up := e.upload(t, svc, other, pub)
		// другой игрок завершает чужой билет; тот же игрок — к другому полю: INSERT прошёл, AttachInTx отказал — откат
		_, err := svc.AttachPhoto(ctx, author, pub, up, "")
		wantCode(t, err, http.StatusConflict, media.CodeObjectUnavailable)
		_, err = svc.AttachPhoto(ctx, other, pub2, up, "")
		wantCode(t, err, http.StatusConflict, media.CodeObjectUnavailable)
		if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE object_id = $1`, up); n != 0 {
			t.Fatalf("строк фото после отказа media: %d", n)
		}
	})

	// ревью I1: объект отклонён воркером, подписчик удалил строку; повтор «завершить» с новым ключом (ConfirmUpload без
	// билета — nil, AttachInTx на rejected к тому же владельцу — «повтор» без ошибки) не воскрешает строку
	t.Run("отклонённый_после_подписчика", func(t *testing.T) {
		pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		oid := e.photo(t, pub, other.UserID, media.StateRejected, testNow)
		e.exec(t, `DELETE FROM pitch_photos WHERE object_id = $1`, oid)
		_, err := svc.AttachPhoto(ctx, other, pub, oid, "")
		wantCode(t, err, http.StatusConflict, media.CodeObjectUnavailable)
		if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE object_id = $1`, oid); n != 0 {
			t.Fatalf("строка отклонённого фото воскрешена: %d", n)
		}
	})

	t.Run("без_файла", func(t *testing.T) {
		pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		tk, err := svc.StartPhotoUpload(ctx, other, pub, declared)
		if err != nil {
			t.Fatal(err)
		}
		_, err = svc.AttachPhoto(ctx, other, pub, tk.UploadID, "")
		wantCode(t, err, http.StatusConflict, media.CodeUploadIncomplete)
	})
}

// Барьер (спека §3.13, r1-m1): внешняя транзакция держит FOR UPDATE поля с двумя живыми фото, оба «завершить» встают
// на замок, затем замок отпускается. Разные загрузки — одна 200, вторая 409 photo_limit; одна загрузка двойным кликом
// (разные ключи идемпотентности) — обе 200 Pitch, строка одна.
func TestAttachPhotoConcurrent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	author := e.captain(t, "race_author")
	other := e.captain(t, "race_other")

	race := func(t *testing.T, pitchID uuid.UUID, ups [2]uuid.UUID) [2]error {
		t.Helper()
		hold, err := e.owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hold.Rollback(ctx) }()
		if _, err := hold.Exec(ctx, `SELECT id FROM pitches WHERE id = $1 FOR UPDATE`, pitchID); err != nil {
			t.Fatal(err)
		}
		var errs [2]error
		var wg sync.WaitGroup
		for i := range 2 {
			wg.Go(func() { _, errs[i] = svc.AttachPhoto(ctx, other, pitchID, ups[i], "") })
		}
		ok := lockWaiters(t, e, 2)
		_ = hold.Rollback(ctx)
		wg.Wait()
		if !ok {
			t.Fatalf("«завершить» не встали на замок поля; итоги %v", errs)
		}
		return errs
	}
	third := func(t *testing.T) uuid.UUID {
		t.Helper()
		pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		e.photo(t, pub, author.UserID, media.StateReady, testNow)
		e.photo(t, pub, author.UserID, media.StateReady, testNow)
		return pub
	}

	t.Run("разные_загрузки", func(t *testing.T) {
		pub := third(t)
		errs := race(t, pub, [2]uuid.UUID{e.upload(t, svc, other, pub), e.upload(t, svc, other, pub)})
		ok, limit := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case problem(t, err).Code == pitches.CodePhotoLimit:
				limit++
			default:
				t.Fatalf("ошибка %v", err)
			}
		}
		if ok != 1 || limit != 1 {
			t.Fatalf("200 — %d, 409 photo_limit — %d", ok, limit)
		}
		if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE pitch_id = $1`, pub); n != 3 {
			t.Fatalf("строк фото: %d", n)
		}
	})

	t.Run("двойной_клик", func(t *testing.T) {
		pub := third(t)
		up := e.upload(t, svc, other, pub)
		for i, err := range race(t, pub, [2]uuid.UUID{up, up}) {
			if err != nil {
				t.Fatalf("клик %d: %v", i, err)
			}
		}
		if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE object_id = $1`, up); n != 1 {
			t.Fatalf("строк фото: %d", n)
		}
		if n := e.count(t, `SELECT count(*) FROM river_job WHERE kind = 'media.process' AND args->>'object_id' = $1`,
			up.String()); n != 1 {
			t.Fatalf("задач media.process: %d", n)
		}
	})
}

// Удаление своего фото (спека §3.5, R16): FOR UPDATE поля → DELETE своей строки → DetachInTx; чужое и нет — 404
// photo_not_found; открытые жалобы уходят каскадом.
func TestDeletePhoto(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	author := e.captain(t, "del_author")
	other := e.captain(t, "del_other")
	pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	pub2 := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	mine := e.photo(t, pub, other.UserID, media.StateReady, testNow)
	theirs := e.photo(t, pub, author.UserID, media.StateReady, testNow)
	e.exec(t, `INSERT INTO pitch_photo_reports (id, object_id, reporter_id, reason_code, comment, created_at)
		VALUES (gen_random_uuid(), $1, $2, 'people', 'на фото люди', $3)`, mine, author.UserID, testNow)

	for _, c := range []struct {
		name         string
		pitch, photo uuid.UUID
	}{{"чужое", pub, theirs}, {"нет", pub, uuid.New()}, {"другое поле", pub2, mine}, {"нет поля", uuid.New(), mine}} {
		_, err := svc.DeletePhoto(ctx, other, c.pitch, c.photo, "")
		wantCode(t, err, http.StatusNotFound, pitches.CodePhotoNotFound)
	}
	if st := e.objectState(t, theirs); st != string(media.StateReady) {
		t.Fatalf("чужой объект %s", st)
	}

	got, err := svc.DeletePhoto(ctx, other, pub, mine, "")
	if err != nil {
		t.Fatal(err)
	}
	if ids := photoIDs(got); len(ids) != 1 || ids[0] != theirs {
		t.Fatalf("фото после удаления: %v", ids)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE object_id = $1`, mine); n != 0 {
		t.Fatal("строка фото осталась")
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports WHERE object_id = $1`, mine); n != 0 {
		t.Fatal("жалобы удалённого фото остались")
	}
	if st := e.objectState(t, mine); st != string(media.StateDetached) {
		t.Fatalf("объект после удаления %s", st)
	}
	if n := e.count(t, `SELECT count(*) FROM river_job WHERE kind = 'media.purge'`); n == 0 {
		t.Fatal("нет задачи media.purge")
	}
	_, err = svc.DeletePhoto(ctx, other, pub, mine, "")
	wantCode(t, err, http.StatusNotFound, pitches.CodePhotoNotFound)
}
