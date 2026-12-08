package pitches_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/identity"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/id"
)

func set[T any](v T) domain.Opt[T] { return domain.Opt[T]{Set: true, V: v} }
func null[T any]() domain.Opt[T]   { return domain.Opt[T]{Set: true, Null: true} }

// seedProposal — строка pitch_edit_proposals прямым SQL владельцем по CHECK 0030: rejected — решение сотрудника с
// кодом и комментарием, прочие не pending — только decided_at.
func (e *env) seedProposal(t *testing.T, pitchID, by uuid.UUID, status, changes string, at time.Time) uuid.UUID {
	t.Helper()
	pid := id.New()
	e.exec(t, `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, reviewed_by_staff_id,
		reviewed_by_label, reject_code, comment, decided_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4::jsonb, $5::text::pitch_edit_status,
		        CASE WHEN $5::text = 'rejected' THEN gen_random_uuid() END,
		        CASE WHEN $5::text = 'rejected' THEN 'Модератор' END,
		        CASE WHEN $5::text = 'rejected' THEN 'no_change' END,
		        CASE WHEN $5::text = 'rejected' THEN 'Уже так' END,
		        CASE WHEN $5::text <> 'pending' THEN $6::timestamptz + interval '1 hour' END, $6, $6)`,
		pid, pitchID, by, changes, status, at)
	return pid
}

// storedChanges — changes предложения в базе.
func (e *env) storedChanges(t *testing.T, proposalID uuid.UUID) map[string]any {
	t.Helper()
	var raw []byte
	if err := e.owner.QueryRow(context.Background(), `SELECT changes FROM pitch_edit_proposals WHERE id = $1`,
		proposalID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Предложение правки (спека §3.4 п. 2): видимость (§3.6) раньше статуса, статус раньше прав; совпавшие значения
// отбрасываются, ничего не осталось — 422; правила — на слитом состоянии, ответ по body.changes.<поле>; одно открытое
// на пару; событие edit_proposed без значений полей.
func TestProposeEdit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	author := e.captain(t, "pe_author")
	me := e.captain(t, "pe_me")
	price := int64(1500)
	published := func(t *testing.T) uuid.UUID {
		t.Helper()
		return e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published", Price: &price})
	}
	indoor := domain.Patch{Kind: set(domain.KindIndoor)}

	t.Run("видимость и статус", func(t *testing.T) {
		target := published(t)
		for _, c := range []struct {
			name   string
			pitch  uuid.UUID
			status int
			code   string
		}{
			{"нет поля", uuid.New(), http.StatusNotFound, pitches.CodeNotFound},
			{"pending чужое", e.pitch(t, pitchestest.Pitch{By: author.UserID}), http.StatusNotFound, pitches.CodeNotFound},
			{"rejected чужое", e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "rejected"}), http.StatusNotFound, pitches.CodeNotFound},
			{"merged неопубликованное чужое", e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "merged", MergedInto: target}),
				http.StatusNotFound, pitches.CodeNotFound},
			{"pending своё", e.pitch(t, pitchestest.Pitch{By: me.UserID}), http.StatusConflict, pitches.CodeNotPublished},
			{"rejected своё", e.pitch(t, pitchestest.Pitch{By: me.UserID, Status: "rejected"}), http.StatusConflict, pitches.CodeNotPublished},
			{"closed", e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "closed"}), http.StatusConflict, pitches.CodeNotPublished},
			{"merged опубликованное", e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "merged", MergedInto: target, Reviewed: true}),
				http.StatusConflict, pitches.CodeNotPublished},
		} {
			_, err := svc.ProposeEdit(ctx, me, c.pitch, indoor)
			if err == nil {
				t.Fatalf("%s: нет ошибки", c.name)
			}
			if p := problem(t, err); p.Status != c.status || p.Code != c.code {
				t.Fatalf("%s: %d %s, ждали %d %s", c.name, p.Status, p.Code, c.status, c.code)
			}
		}
		// не видно — 404 раньше проверки прав: игрок без допуска получает тот же ответ, что о несуществующем
		_, err := svc.ProposeEdit(ctx, e.player(t, "pe_nobody"), e.pitch(t, pitchestest.Pitch{By: author.UserID}), indoor)
		wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	})

	t.Run("права", func(t *testing.T) {
		target := published(t)
		_, err := svc.ProposeEdit(ctx, e.player(t, "pe_player"), target, indoor)
		wantCode(t, err, http.StatusForbidden, pitches.CodeNotCaptain)
		other := e.seedCity(t, pitchestest.City{Code: "XB", Enabled: true})
		_, err = svc.ProposeEdit(ctx, e.captainIn(t, "pe_other_city", other), target, indoor)
		wantCode(t, err, http.StatusForbidden, pitches.CodeNotCaptain)
		_, err = svc.ProposeEdit(ctx, restricted(me), target, indoor)
		wantCode(t, err, http.StatusForbidden, identity.CodeRestricted)
		if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE pitch_id = $1`, target); n != 0 {
			t.Fatalf("записано предложений: %d", n)
		}
	})

	t.Run("всё совпало", func(t *testing.T) {
		target := published(t)
		for _, ch := range []domain.Patch{
			{},
			{Name: set("  Поле "), Kind: set(domain.KindOutdoor), Formats: set([]domain.Format{domain.Format5x5}),
				PricePerHourMinor: set(price), Free: set(false), Note: null[string](), DistrictID: null[uuid.UUID]()},
		} {
			_, err := svc.ProposeEdit(ctx, me, target, ch)
			wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeNothingToChange)
		}
	})

	t.Run("часть совпала — в changes только отличающиеся, событие без значений", func(t *testing.T) {
		target := published(t)
		got, err := svc.ProposeEdit(ctx, me, target, domain.Patch{Name: set("Поле"), Kind: set(domain.KindIndoor),
			Note: set("  Вход со двора  "), PricePerHourMinor: set(price)})
		if err != nil {
			t.Fatal(err)
		}
		want := domain.Patch{Kind: set(domain.KindIndoor), Note: set("Вход со двора")}
		if got.PitchID != target || got.PitchName != "Поле" || got.Status != pitches.ProposalPending ||
			!reflect.DeepEqual(got.Changes, want) || !got.CreatedAt.Equal(testNow) || got.DecidedAt != nil ||
			got.RejectCode != nil || got.Comment != nil {
			t.Fatalf("ответ %+v", got)
		}
		if m := e.storedChanges(t, got.ID); !reflect.DeepEqual(m, map[string]any{"kind": "indoor", "note": "Вход со двора"}) {
			t.Fatalf("changes в базе: %v", m)
		}
		evs := e.events(t, got.ID)
		if len(evs) != 1 || evs[0].Type != pitches.EventEditProposed || evs[0].Version != 1 ||
			!reflect.DeepEqual(evs[0].Payload, map[string]any{"proposal_id": got.ID.String(),
				"pitch_id": target.String(), "city_id": e.city.String(), "proposed_by": me.UserID.String()}) {
			t.Fatalf("события %+v", evs)
		}
		// второе открытое своё — 409; другой капитан — своё предложение
		_, err = svc.ProposeEdit(ctx, me, target, domain.Patch{Kind: set(domain.KindCovered)})
		wantCode(t, err, http.StatusConflict, pitches.CodeEditPendingExists)
		if _, err := svc.ProposeEdit(ctx, e.captain(t, "pe_second"), target, indoor); err != nil {
			t.Fatalf("другой капитан: %v", err)
		}
	})

	t.Run("правила на слитом", func(t *testing.T) {
		target := published(t)
		_, err := svc.ProposeEdit(ctx, me, target, domain.Patch{Free: set(true)})
		wantField(t, err, "changes.price_per_hour_minor", "conflict")
		_, err = svc.ProposeEdit(ctx, me, target, domain.Patch{Name: null[string]()})
		wantField(t, err, "changes.name", "required")
		_, err = svc.ProposeEdit(ctx, me, target, domain.Patch{Location: set(north(center, domain.MaxFromCenterM+100))})
		wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeTooFarFromCity)
		_, err = svc.ProposeEdit(ctx, me, target, domain.Patch{DistrictID: set(uuid.New())})
		wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeDistrictNotFound)
	})

	// m2 Task 2: Diff выбрасывает price:null при отсутствующей цене — {free: true, price: null} даёт понятный ответ,
	// не 500: у платного без цены — предложение {free: true}, у уже бесплатного — nothing_to_change
	t.Run("free с ценой null у поля без цены", func(t *testing.T) {
		ch := domain.Patch{Free: set(true), PricePerHourMinor: null[int64]()}
		noPrice := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
		got, err := svc.ProposeEdit(ctx, me, noPrice, ch)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Changes, domain.Patch{Free: set(true)}) {
			t.Fatalf("changes %+v", got.Changes)
		}
		free := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published", Free: true})
		_, err = svc.ProposeEdit(ctx, me, free, ch)
		wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeNothingToChange)
	})
}

// Двойной клик с разными ключами идемпотентности (спека §3.13): оба запроса проходят проверку «своего открытого нет»
// и упираются в уникальный индекс — одно 201, второе 409 edit_pending_exists, ни одного 500. Точка встречи — внешняя
// транзакция держит незакоммиченную строку той же пары: оба INSERT ждут её, затем она откатывается.
func TestProposeEditDoubleClick(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	me := e.captain(t, "dc_me")
	target := e.pitch(t, pitchestest.Pitch{By: e.captain(t, "dc_author").UserID, Status: "published"})
	hold, err := e.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status,
		created_at, updated_at) VALUES ($1, $2, $3, '{"kind": "covered"}', 'pending', now(), now())`,
		id.New(), target, me.UserID); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, kind := range []domain.Kind{domain.KindIndoor, domain.KindCovered} {
		wg.Go(func() {
			<-start
			_, errs[i] = svc.ProposeEdit(ctx, me, target, domain.Patch{Kind: set(kind)})
		})
	}
	close(start)
	ok := lockWaiters(t, e, 2)
	_ = hold.Rollback(ctx)
	wg.Wait()
	if !ok {
		t.Fatalf("предложения не встали на уникальный индекс; итоги %v", errs)
	}
	created, conflict := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			created++
		case problem(t, err).Code == pitches.CodeEditPendingExists && problem(t, err).Status == http.StatusConflict:
			conflict++
		default:
			t.Fatalf("ошибка %v", err)
		}
	}
	if created != 1 || conflict != 1 {
		t.Fatalf("создано %d, 409 — %d", created, conflict)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE pitch_id = $1 AND status = 'pending'`, target); n != 1 {
		t.Fatalf("открытых %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE event_type = 'pitches.edit_proposed'`); n != 1 {
		t.Fatalf("событий %d", n)
	}
}

// Отзыв своего (спека §3.4 п. 4): pending → withdrawn с decided_at и version + 1, без события; чужое и несуществующее
// — 404; повтор — 409; после отзыва можно предложить снова; два параллельных отзыва — один 200, второй 409.
func TestWithdrawProposal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	me := e.captain(t, "wd_me")
	target := e.pitch(t, pitchestest.Pitch{By: e.captain(t, "wd_author").UserID, Status: "published"})
	prop, err := svc.ProposeEdit(ctx, me, target, domain.Patch{Kind: set(domain.KindIndoor)})
	if err != nil {
		t.Fatal(err)
	}
	_, err = svc.WithdrawProposal(ctx, e.captain(t, "wd_stranger").UserID, prop.ID)
	wantCode(t, err, http.StatusNotFound, pitches.CodeProposalNotFound)
	_, err = svc.WithdrawProposal(ctx, me.UserID, uuid.New())
	wantCode(t, err, http.StatusNotFound, pitches.CodeProposalNotFound)

	e.clock.Advance(time.Minute)
	got, err := svc.WithdrawProposal(ctx, me.UserID, prop.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != pitches.ProposalWithdrawn || got.DecidedAt == nil || !got.DecidedAt.Equal(testNow.Add(time.Minute)) ||
		!got.CreatedAt.Equal(testNow) || got.PitchName != "Поле" ||
		!reflect.DeepEqual(got.Changes, domain.Patch{Kind: set(domain.KindIndoor)}) {
		t.Fatalf("ответ %+v", got)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE id = $1 AND status = 'withdrawn' AND version = 2`,
		prop.ID); n != 1 {
		t.Fatal("строка не отозвана или версия не та")
	}
	if evs := e.events(t, prop.ID); len(evs) != 1 {
		t.Fatalf("у отзыва есть событие: %+v", evs)
	}
	_, err = svc.WithdrawProposal(ctx, me.UserID, prop.ID)
	wantCode(t, err, http.StatusConflict, pitches.CodeProposalClosed)

	t.Run("параллельно", func(t *testing.T) {
		again, err := svc.ProposeEdit(ctx, me, target, domain.Patch{Kind: set(domain.KindCovered)})
		if err != nil {
			t.Fatalf("после отзыва — снова: %v", err)
		}
		hold, err := e.owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hold.Rollback(ctx) }()
		if _, err := hold.Exec(ctx, `SELECT id FROM pitches WHERE id = $1 FOR UPDATE`, target); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() {
				<-start
				_, errs[i] = svc.WithdrawProposal(ctx, me.UserID, again.ID)
			})
		}
		close(start)
		ok := lockWaiters(t, e, 2)
		_ = hold.Rollback(ctx)
		wg.Wait()
		if !ok {
			t.Fatalf("отзывы не встали на замок поля; итоги %v", errs)
		}
		done, closed := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				done++
			case problem(t, err).Code == pitches.CodeProposalClosed:
				closed++
			default:
				t.Fatalf("ошибка %v", err)
			}
		}
		if done != 1 || closed != 1 {
			t.Fatalf("отозвано %d, 409 — %d", done, closed)
		}
	})
}

// «Мои предложения» (спека §3.6): только свои, всех статусов, новые сверху; название поля — текущее; у rejected —
// код и комментарий; курсор page v1.
func TestListMyProposals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	me := e.captain(t, "lp_me").UserID
	author := e.captain(t, "lp_author").UserID
	var want []uuid.UUID
	for i, st := range []string{"withdrawn", "rejected", "closed", "accepted", "pending"} {
		p := e.pitch(t, pitchestest.Pitch{By: author, Status: "published", Name: "Поле " + st})
		if st == "accepted" {
			continue // accepted требует сотрудника без кода — не в посеве
		}
		want = append([]uuid.UUID{e.seedProposal(t, p, me, st, `{"kind": "indoor"}`, testNow.Add(time.Duration(i)*time.Minute))}, want...)
	}
	renamed := e.pitch(t, pitchestest.Pitch{By: author, Status: "published", Name: "Старое"})
	last := e.seedProposal(t, renamed, me, "pending", `{"free": true, "price_per_hour_minor": null}`, testNow.Add(time.Hour))
	want = append([]uuid.UUID{last}, want...)
	e.exec(t, `UPDATE pitches SET name = 'Школа №25' WHERE id = $1`, renamed)
	e.seedProposal(t, renamed, author, "pending", `{"kind": "covered"}`, testNow.Add(2*time.Hour)) // чужое

	got, err := svc.ListMyProposals(ctx, me, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]uuid.UUID, 0, len(got.Items))
	for _, it := range got.Items {
		ids = append(ids, it.ID)
	}
	if !slices.Equal(ids, want) || got.NextCursor != nil {
		t.Fatalf("мои: %v, ждали %v", ids, want)
	}
	first := got.Items[0]
	if first.PitchName != "Школа №25" || first.Status != pitches.ProposalPending ||
		!reflect.DeepEqual(first.Changes, domain.Patch{Free: set(true), PricePerHourMinor: null[int64]()}) {
		t.Fatalf("первое %+v", first)
	}
	for _, it := range got.Items {
		if it.Status == pitches.ProposalRejected {
			if it.RejectCode == nil || *it.RejectCode != "no_change" || it.Comment == nil || *it.Comment != "Уже так" ||
				it.DecidedAt == nil {
				t.Fatalf("rejected %+v", it)
			}
		} else if it.RejectCode != nil || it.Comment != nil || (it.Status == pitches.ProposalPending) != (it.DecidedAt == nil) {
			t.Fatalf("%s: %+v", it.Status, it)
		}
	}
	var seen []uuid.UUID
	cursor := ""
	for range 5 {
		page, err := svc.ListMyProposals(ctx, me, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range page.Items {
			seen = append(seen, it.ID)
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("страницы по два: %v, ждали %v", seen, want)
	}
	_, err = svc.ListMyProposals(ctx, me, "мусор", 2)
	wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)
}
