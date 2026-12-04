package pitches_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/identity"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/pitchestest"
)

// Права §3.1, город, правила полей §3.3, предел 75 км, район, валюта страны города; ответ — карточка автора.
func TestCreatePitch(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	in := func(f domain.Fields) pitches.CreateInput { return pitches.CreateInput{CityID: e.city, Fields: f} }

	t.Run("права и город", func(t *testing.T) {
		_, err := svc.Create(ctx, e.player(t, "no_role"), in(fields(center)), "")
		wantCode(t, err, http.StatusForbidden, pitches.CodeNotCaptain)
		other := e.seedCity(t, pitchestest.City{Code: "XB", Enabled: true})
		_, err = svc.Create(ctx, e.captainIn(t, "other_city", other), in(fields(center)), "")
		wantCode(t, err, http.StatusForbidden, pitches.CodeNotCaptain)
		_, err = svc.Create(ctx, restricted(e.captain(t, "sanctioned")), in(fields(center)), "")
		wantCode(t, err, http.StatusForbidden, identity.CodeRestricted)
		off := e.seedCity(t, pitchestest.City{Code: "XC", Enabled: false})
		_, err = svc.Create(ctx, e.captainIn(t, "off_city", off), pitches.CreateInput{CityID: off, Fields: fields(center)}, "")
		wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeCityNotFound)
		_, err = svc.Create(ctx, e.captain(t, "no_city"), pitches.CreateInput{CityID: uuid.New(), Fields: fields(center)}, "")
		wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeCityNotFound)
		if n := e.count(t, `SELECT count(*) FROM pitches`); n != 0 {
			t.Fatalf("полей %d после отказов", n)
		}
	})

	t.Run("75 км включительно", func(t *testing.T) {
		p := e.captain(t, "far")
		if _, err := svc.Create(ctx, p, in(fields(north(center, 75_000))), ""); err != nil {
			t.Fatalf("75 000 м: %v", err)
		}
		_, err := svc.Create(ctx, p, in(fields(north(center, 75_001))), "")
		wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeTooFarFromCity)
	})

	t.Run("район", func(t *testing.T) {
		p := e.captain(t, "district")
		live := e.district(t, e.city, "Юго-Западный")
		archived := e.district(t, e.city, "Старый")
		e.exec(t, `UPDATE districts SET archived_at = now() WHERE id = $1`, archived)
		foreign := e.district(t, e.seedCity(t, pitchestest.City{Code: "XD", Enabled: true}), "Чужой")
		for _, d := range []uuid.UUID{archived, foreign, uuid.New()} {
			f := fields(center)
			f.DistrictID = &d
			_, err := svc.Create(ctx, p, in(f), "")
			wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeDistrictNotFound)
		}
		f := fields(center)
		f.DistrictID = &live
		got, err := svc.Create(ctx, p, in(f), "")
		if err != nil {
			t.Fatal(err)
		}
		if got.District == nil || got.District.ID != live || got.District.Name != "Юго-Западный" {
			t.Fatalf("район %+v", got.District)
		}
	})

	t.Run("цена и бесплатное", func(t *testing.T) {
		p := e.captain(t, "price")
		f := fields(center)
		f.Free, f.PricePerHourMinor = true, ptr[int64](250000)
		_, err := svc.Create(ctx, p, in(f), "")
		wantField(t, err, "price_per_hour_minor", "conflict")
		for _, v := range []int64{0, domain.MaxPriceMinor + 1} {
			f := fields(center)
			f.PricePerHourMinor = ptr(v)
			_, err := svc.Create(ctx, p, in(f), "")
			wantField(t, err, "price_per_hour_minor", "range")
		}
		_, err = svc.Create(ctx, p, in(domain.Fields{}), "")
		wantField(t, err, "name", "length")
	})

	t.Run("валюта страны города", func(t *testing.T) {
		kz := e.seedCity(t, pitchestest.City{Code: "XE", Currency: "KZT", Enabled: true})
		p := e.captainIn(t, "currency", kz)
		f := fields(center)
		f.PricePerHourMinor = ptr(domain.MaxPriceMinor)
		got, err := svc.Create(ctx, p, pitches.CreateInput{CityID: kz, Fields: f}, "")
		if err != nil {
			t.Fatal(err)
		}
		if got.Currency == nil || *got.Currency != "KZT" || *got.PricePerHourMinor != domain.MaxPriceMinor {
			t.Fatalf("цена %v %v", got.PricePerHourMinor, got.Currency)
		}
		got, err = svc.Create(ctx, p, pitches.CreateInput{CityID: kz, Fields: fields(center)}, "")
		if err != nil {
			t.Fatal(err)
		}
		if got.Currency != nil || got.PricePerHourMinor != nil {
			t.Fatalf("без цены: цена %v, валюта %v", got.PricePerHourMinor, got.Currency)
		}
	})

	t.Run("карточка автора и событие", func(t *testing.T) {
		p := e.captain(t, "author")
		f := fields(center)
		f.Name, f.Note = "  Площадка у школы ", ptr("Вход со двора")
		f.Formats = []domain.Format{domain.Format7x7, domain.Format5x5}
		got, err := svc.Create(ctx, p, in(f), "")
		if err != nil {
			t.Fatal(err)
		}
		want := pitches.Pitch{ID: got.ID, CityID: e.city, Name: "Площадка у школы", Address: "ул. Ленина, 25",
			Location: center, Surface: domain.SurfaceArtificial, Kind: domain.KindOutdoor,
			Formats: []domain.Format{domain.Format5x5, domain.Format7x7}, Bookable: true, Note: ptr("Вход со двора"),
			Shoes: []domain.ShoeClass{domain.ShoeAG, domain.ShoeTF}, Photos: []pitches.PitchPhoto{},
			Status: domain.StatusPending, AddedByMe: true, CanAddPhoto: true, Version: 1, CreatedAt: testNow}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("карточка\nесть  %+v\nждали %+v", got, want)
		}
		evs := e.events(t, got.ID)
		wantPayload := map[string]any{"pitch_id": got.ID.String(), "city_id": e.city.String(),
			"submitted_by": p.UserID.String()}
		if len(evs) != 1 || evs[0].Type != pitches.EventSubmitted || evs[0].Version != 1 ||
			!reflect.DeepEqual(evs[0].Payload, wantPayload) {
			t.Fatalf("события %+v", evs)
		}
	})
}

// Предел 5 полей на проверке (Р17): шестое — 409; на пятом два создания разом — ровно одно проходит. Внешняя
// транзакция теста держит тот же advisory-замок автора, оба создания встают на него (pg_stat_activity), затем замок
// отпускается: без замка в сценарии оба посчитали бы 4 и записали бы по полю.
func TestCreatePitchPendingLimit(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()

	t.Run("шестое", func(t *testing.T) {
		p := e.captain(t, "six")
		for range domain.MaxPendingPerAuthor {
			e.pitch(t, pitchestest.Pitch{By: p.UserID})
		}
		e.pitch(t, pitchestest.Pitch{By: p.UserID, Status: "published"}) // не на проверке — не в счёт
		_, err := svc.Create(ctx, p, pitches.CreateInput{CityID: e.city, Fields: fields(center)}, "")
		wantCode(t, err, http.StatusConflict, pitches.CodeTooManyPending)
	})

	t.Run("барьер на пятом", func(t *testing.T) {
		p := e.captain(t, "race")
		for range domain.MaxPendingPerAuthor - 1 {
			e.pitch(t, pitchestest.Pitch{By: p.UserID})
		}
		hold, err := e.owner.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hold.Rollback(ctx) }()
		if _, err := hold.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('pitches.pending:' || $1::uuid::text, 0))`,
			p.UserID); err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		for i := range errs {
			wg.Go(func() {
				<-start
				_, errs[i] = svc.Create(ctx, p, pitches.CreateInput{CityID: e.city, Fields: fields(center)}, "")
			})
		}
		close(start)
		ok := lockWaiters(t, e, 2)
		_ = hold.Rollback(ctx)
		wg.Wait()
		if !ok {
			t.Fatalf("создания не встали на замок предела автора; итоги %v", errs)
		}
		created, conflict := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				created++
			case problem(t, err).Code == pitches.CodeTooManyPending:
				conflict++
			default:
				t.Fatalf("ошибка %v", err)
			}
		}
		if created != 1 || conflict != 1 {
			t.Fatalf("создано %d, 409 — %d", created, conflict)
		}
		if n := e.count(t, `SELECT count(*) FROM pitches WHERE submitted_by = $1 AND status = 'pending'`, p.UserID); n != 5 {
			t.Fatalf("на проверке %d", n)
		}
	})
}

// lockWaiters — ждёт, пока n запросов клона встанут на замок (pg_stat_activity), не дольше 30 с; не дождался — false
// (вызывающий сначала отпускает участников, затем падает). Прецедент — identity/internal/app/captaincy_test.go.
func lockWaiters(t *testing.T, e *env, n int) bool {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		if e.count(t, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database()
			AND wait_event_type = 'Lock'`) >= n {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Правка своего поля на проверке (§3.2 п. 4): не автор — 404, не pending — 409, санкция — 403; null очищает
// необязательное; событие changed {fields, author}; без изменений — ни записи, ни события.
func TestUpdatePending(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	author := e.captain(t, "upd_author")
	create := func(t *testing.T) pitches.Pitch {
		t.Helper()
		f := fields(center)
		f.Note = ptr("Вход со двора")
		got, err := svc.Create(ctx, author, pitches.CreateInput{CityID: e.city, Fields: f}, "")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	nameTo := func(s string) domain.Patch { return domain.Patch{Name: domain.Opt[string]{Set: true, V: s}} }

	t.Run("не автор и нет поля", func(t *testing.T) {
		pid := create(t).ID
		_, err := svc.UpdatePending(ctx, e.captain(t, "upd_other"), pid, nameTo("Чужое"), "")
		wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
		_, err = svc.UpdatePending(ctx, author, uuid.New(), nameTo("Нет"), "")
		wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	})

	t.Run("не на проверке", func(t *testing.T) {
		for _, st := range []string{"published", "rejected", "closed"} {
			pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: st})
			_, err := svc.UpdatePending(ctx, author, pid, nameTo("Новое"), "")
			wantCode(t, err, http.StatusConflict, pitches.CodeNotPending)
		}
	})

	t.Run("санкция", func(t *testing.T) {
		pid := create(t).ID
		_, err := svc.UpdatePending(ctx, restricted(author), pid, nameTo("Новое"), "")
		wantCode(t, err, http.StatusForbidden, identity.CodeRestricted)
	})

	t.Run("null очищает и событие", func(t *testing.T) {
		pid := create(t).ID
		got, err := svc.UpdatePending(ctx, author, pid, domain.Patch{Note: domain.Opt[string]{Set: true, Null: true}}, "")
		if err != nil {
			t.Fatal(err)
		}
		if got.Note != nil || got.Version != 2 {
			t.Fatalf("note %v, version %d", got.Note, got.Version)
		}
		evs := e.events(t, pid)
		want := map[string]any{"pitch_id": pid.String(), "city_id": e.city.String(), "fields": []any{"note"},
			"source": "author"}
		if len(evs) != 2 || evs[1].Type != pitches.EventChanged || evs[1].Version != 2 ||
			!reflect.DeepEqual(evs[1].Payload, want) {
			t.Fatalf("события %+v", evs)
		}
	})

	t.Run("без изменений", func(t *testing.T) {
		cur := create(t)
		got, err := svc.UpdatePending(ctx, author, cur.ID, nameTo("  "+cur.Name+" "), "")
		if err != nil {
			t.Fatal(err)
		}
		if got.Version != 1 || len(e.events(t, cur.ID)) != 1 {
			t.Fatalf("version %d, событий %d", got.Version, len(e.events(t, cur.ID)))
		}
	})

	t.Run("правила и 75 км", func(t *testing.T) {
		pid := create(t).ID
		_, err := svc.UpdatePending(ctx, author, pid, nameTo(""), "")
		wantField(t, err, "name", "length")
		_, err = svc.UpdatePending(ctx, author, pid,
			domain.Patch{Location: domain.Opt[domain.Point]{Set: true, V: north(center, 75_001)}}, "")
		wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeTooFarFromCity)
		got, err := svc.UpdatePending(ctx, author, pid,
			domain.Patch{Location: domain.Opt[domain.Point]{Set: true, V: north(center, 75_000)}}, "")
		if err != nil || got.Location != north(center, 75_000) {
			t.Fatalf("75 000 м: %v %+v", err, got.Location)
		}
	})
}

// Review Focus 1: район заархивирован после создания — карточка отдаёт district = null; правка без района проходит, а
// присланный этот район — 422 district_not_found.
func TestArchivedDistrictAfterCreate(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	p := e.captain(t, "arch")
	d := e.district(t, e.city, "Центральный")
	f := fields(center)
	f.DistrictID = &d
	created, err := svc.Create(ctx, p, pitches.CreateInput{CityID: e.city, Fields: f}, "")
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE districts SET archived_at = now() WHERE id = $1`, d)
	got, err := svc.Get(ctx, p, created.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.District != nil {
		t.Fatalf("архивный район в карточке: %+v", got.District)
	}
	if _, err := svc.UpdatePending(ctx, p, created.ID,
		domain.Patch{Name: domain.Opt[string]{Set: true, V: "Новое имя"}}, ""); err != nil {
		t.Fatalf("правка без района: %v", err)
	}
	_, err = svc.UpdatePending(ctx, p, created.ID, domain.Patch{DistrictID: domain.Opt[uuid.UUID]{Set: true, V: d}}, "")
	wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeDistrictNotFound)
	var stored *uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT district_id FROM pitches WHERE id = $1`, created.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == nil || *stored != d {
		t.Fatalf("район в строке %v", stored)
	}
}

// Review Focus 2: валюта ставится при записи цены — смена валюты страны после создания не трогает прежнюю цену; новая
// цена — новая валюта; бесплатное без цены — валюты нет.
func TestCurrencyOnlyOnPriceWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	p := e.captain(t, "cur")
	f := fields(center)
	f.PricePerHourMinor = ptr[int64](250000)
	created, err := svc.Create(ctx, p, pitches.CreateInput{CityID: e.city, Fields: f}, "")
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE countries SET currency = 'KZT' WHERE code = 'XA'`)
	got, err := svc.UpdatePending(ctx, p, created.ID, domain.Patch{Name: domain.Opt[string]{Set: true, V: "Другое"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Currency == nil || *got.Currency != "RUB" {
		t.Fatalf("правка имени: валюта %v", deref(got.Currency))
	}
	got, err = svc.UpdatePending(ctx, p, created.ID,
		domain.Patch{PricePerHourMinor: domain.Opt[int64]{Set: true, V: 300000}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Currency == nil || *got.Currency != "KZT" || *got.PricePerHourMinor != 300000 {
		t.Fatalf("правка цены: %v %v", got.PricePerHourMinor, got.Currency)
	}
	got, err = svc.UpdatePending(ctx, p, created.ID, domain.Patch{Free: domain.Opt[bool]{Set: true, V: true},
		PricePerHourMinor: domain.Opt[int64]{Set: true, Null: true}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Currency != nil || got.PricePerHourMinor != nil || !got.Free {
		t.Fatalf("бесплатное: %v %v %v", got.Free, got.PricePerHourMinor, got.Currency)
	}
	var raw []byte
	if err := e.owner.QueryRow(ctx, `SELECT payload FROM outbox WHERE aggregate_id = $1 AND aggregate_version = 4`,
		created.ID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var pl struct{ Fields []string }
	if err := json.Unmarshal(raw, &pl); err != nil || !reflect.DeepEqual(pl.Fields, []string{"free", "price_per_hour_minor"}) {
		t.Fatalf("payload %s (%v)", raw, err)
	}
}
