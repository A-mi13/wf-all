package pitches_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
)

// Матрица видимости (спека §3.6, §12, R6): автор / «по делу» (тестовый порт) / капитан города / посторонний × статусы
// → карточка или тот же 404, что у несуществующего; причина отказа — только автору; сбой порта — ошибка, не 404.
func TestVisibilityMatrix(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	author := e.captain(t, "vis_author")
	related := e.player(t, "vis_related")
	cityCaptain := e.captain(t, "vis_captain")
	stranger := e.player(t, "vis_stranger")
	target := e.pitch(t, pitchestest.Pitch{By: cityCaptain.UserID, Status: "published", Name: "Основное"})
	comment := "Это поле уже есть"
	cases := []struct {
		name   string
		seed   pitchestest.Pitch
		author bool // видят: автор, «по делу», капитан города, посторонний
		rel    bool
		capt   bool
		strg   bool
	}{
		{"pending", pitchestest.Pitch{Status: "pending"}, true, true, false, false},
		{"published", pitchestest.Pitch{Status: "published"}, true, true, true, true},
		{"rejected", pitchestest.Pitch{Status: "rejected", RejectComment: &comment}, true, false, false, false},
		{"closed", pitchestest.Pitch{Status: "closed"}, true, true, true, true},
		{"merged_published", pitchestest.Pitch{Status: "merged", MergedInto: target, Reviewed: true}, true, true, true, true},
		{"merged_pending", pitchestest.Pitch{Status: "merged", MergedInto: target}, true, true, false, false},
	}
	ids := make([]uuid.UUID, len(cases))
	ports := make([]pitches.PitchAccess, 0, len(cases))
	for i, c := range cases {
		c.seed.By = author.UserID
		ids[i] = e.pitch(t, c.seed)
		ports = append(ports, pitchestest.RelatedTo(related.UserID, ids[i]))
	}
	svc := e.svc(withAccess(ports...))
	check := func(t *testing.T, name string, got pitches.Pitch, err error, want, isAuthor, rejected bool) {
		t.Helper()
		if !want {
			wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
			return
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if (got.Rejection != nil) != (isAuthor && rejected) {
			t.Fatalf("%s: rejection %+v", name, got.Rejection)
		}
		if isAuthor && rejected && (got.Rejection.Code != "duplicate" || got.Rejection.Comment == nil ||
			*got.Rejection.Comment != comment) {
			t.Fatalf("%s: rejection %+v", name, *got.Rejection)
		}
		if got.AddedByMe != isAuthor {
			t.Fatalf("%s: added_by_me %v", name, got.AddedByMe)
		}
	}
	for i, c := range cases {
		rejected := c.seed.Status == "rejected"
		for _, v := range []struct {
			who      string
			want     bool
			isAuthor bool
			get      func() (pitches.Pitch, error)
		}{
			{"автор", c.author, true, func() (pitches.Pitch, error) { return svc.Get(ctx, author, ids[i], "") }},
			{"по делу", c.rel, false, func() (pitches.Pitch, error) { return svc.Get(ctx, related, ids[i], "") }},
			{"капитан", c.capt, false, func() (pitches.Pitch, error) { return svc.Get(ctx, cityCaptain, ids[i], "") }},
			{"посторонний", c.strg, false, func() (pitches.Pitch, error) { return svc.Get(ctx, stranger, ids[i], "") }},
		} {
			got, err := v.get()
			check(t, c.name+"/"+v.who, got, err, v.want, v.isAuthor, rejected)
			if v.want && c.seed.Status == "merged" && (got.MergedIntoID == nil || *got.MergedIntoID != target) {
				t.Fatalf("%s/%s: merged_into_id %v", c.name, v.who, got.MergedIntoID)
			}
		}
	}
	// несуществующее — тот же ответ
	_, err := svc.Get(ctx, author, uuid.New(), "")
	wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)

	// сбой порта — 500, не «не видно»
	boom := errors.New("matches: сбой")
	_, err = e.svc(withAccess(pitchestest.FailingAccess(boom))).Get(ctx, stranger, ids[0], "")
	if !errors.Is(err, boom) {
		t.Fatalf("сбой порта: %v", err)
	}
	if _, ok := errors.AsType[httpx.ProblemError](err); ok {
		t.Fatalf("сбой порта отдан кодом клиента: %v", err)
	}
}

// Флаги карточки (R13): can_add_photo — хранилище, права §3.1, живых < 3, нет санкции; can_propose_edit — допуск в
// городе, published, нет своего открытого предложения, нет санкции.
func TestCanFlags(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	author := e.captain(t, "can_author")
	cityCaptain := e.captain(t, "can_captain")
	related := e.player(t, "can_related")
	pending := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	published := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	svc := e.svc(withAccess(pitchestest.RelatedTo(related.UserID, pending)))
	get := func(t *testing.T, s pitches.Service, p *auth.Principal, id uuid.UUID) pitches.Pitch {
		t.Helper()
		got, err := s.Get(ctx, p, id, "")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	flags := func(t *testing.T, name string, got pitches.Pitch, photo, propose bool) {
		t.Helper()
		if got.CanAddPhoto != photo || got.CanProposeEdit != propose {
			t.Fatalf("%s: can_add_photo %v (ждали %v), can_propose_edit %v (ждали %v)", name, got.CanAddPhoto, photo,
				got.CanProposeEdit, propose)
		}
	}
	flags(t, "автор pending", get(t, svc, author, pending), true, false)
	flags(t, "автор pending без хранилища", get(t, e.svc(withoutStorage()), author, pending), false, false)
	flags(t, "автор pending под санкцией", get(t, svc, restricted(author), pending), false, false)
	flags(t, "чужой pending «по делу»", get(t, svc, related, pending), false, false)
	flags(t, "капитан published", get(t, svc, cityCaptain, published), true, true)
	flags(t, "капитан published под санкцией", get(t, svc, restricted(cityCaptain), published), false, false)
	flags(t, "без допуска published", get(t, svc, e.player(t, "can_nobody"), published), false, false)

	// живые фото: отклонённое и снятое не в счёт (R5); третье живое закрывает добавление
	at := testNow
	e.photo(t, pending, author.UserID, media.StateRejected, at)
	e.photo(t, pending, author.UserID, media.StateTakenDown, at.Add(time.Second))
	e.photo(t, pending, author.UserID, media.StateReady, at.Add(2*time.Second))
	e.photo(t, pending, author.UserID, media.StateProcessing, at.Add(3*time.Second))
	got := get(t, svc, author, pending)
	flags(t, "два живых", got, true, false)
	if len(got.Photos) != 2 || got.Photos[0].Image.State != media.StateReady || !got.Photos[0].AddedByMe {
		t.Fatalf("фото %+v", got.Photos)
	}
	e.photo(t, pending, cityCaptain.UserID, media.StateUploaded, at.Add(4*time.Second))
	got = get(t, svc, author, pending)
	flags(t, "три живых", got, false, false)
	if len(got.Photos) != 3 || got.Photos[2].AddedByMe {
		t.Fatalf("фото %+v", got.Photos)
	}

	// своё открытое предложение закрывает новое; решённое — нет
	e.exec(t, `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, decided_at, created_at,
		updated_at) VALUES (gen_random_uuid(), $1, $2, '{"name": "Новое"}', 'withdrawn', now(), now(), now())`,
		published, cityCaptain.UserID)
	flags(t, "решённое предложение", get(t, svc, cityCaptain, published), true, true)
	e.exec(t, `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, created_at, updated_at)
		VALUES (gen_random_uuid(), $1, $2, '{"name": "Новое"}', 'pending', now(), now())`, published, cityCaptain.UserID)
	flags(t, "своё открытое предложение", get(t, svc, cityCaptain, published), true, false)
	flags(t, "чужое открытое предложение", get(t, svc, author, published), true, true)
}
