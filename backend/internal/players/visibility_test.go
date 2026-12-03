package players_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/players"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/playerstest"
)

func grant(fields ...domain.PublicField) players.VisibilityInput {
	return players.VisibilityInput{Public: true, ConsentVersion: consentV, Fields: fields, Client: "mobile"}
}

func revoke() players.VisibilityInput {
	return players.VisibilityInput{Public: false, Client: "web"}
}

// Отказы включения по порядку проверок (флаг → совершеннолетие → заполненность → версия согласия → набор полей): код,
// ни строки журнала, ни события, профиль не изменён.
func TestSetVisibilityRefusals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ready := e.user(t, "ready")
	e.profile(t, ready, playerstest.Profile{Primary: "MID"})
	incomplete := e.user(t, "incomplete")
	e.profile(t, incomplete, playerstest.Profile{})
	noRow := e.user(t, "norow")
	minor := e.seedUser(t, playerstest.User{Nickname: "minor", CityID: e.city, Birth: testNow.AddDate(-16, 0, 0)})
	e.profile(t, minor, playerstest.Profile{Primary: "GK"})
	homeless := e.seedUser(t, playerstest.User{Nickname: "homeless"})
	e.profile(t, homeless, playerstest.Profile{Primary: "GK"})

	cases := []struct {
		name string
		uid  uuid.UUID
		svc  players.Service
		in   players.VisibilityInput
		want error
	}{
		{"несовершеннолетний", minor, e.svc(), grant(), players.ErrPublicNotAllowed},
		{"без города — возраст неизвестен", homeless, e.svc(), grant(), players.ErrPublicNotAllowed},
		{"не заполнен", incomplete, e.svc(), grant(), players.ErrProfileIncomplete},
		{"нет строки", noRow, e.svc(), grant(), players.ErrProfileIncomplete},
		{"версия другая", ready, e.svc(), players.VisibilityInput{Public: true, ConsentVersion: "old", Client: "web"},
			players.ErrConsentOutdated},
		{"версии нет", ready, e.svc(), players.VisibilityInput{Public: true, Client: "web"}, players.ErrConsentOutdated},
		{"текст не опубликован", ready, e.svc(withConsent(players.ConsentText{})),
			players.VisibilityInput{Public: true, Client: "web"}, players.ErrConsentOutdated},
		// порядок: несовершеннолетний и не заполненный — первым совершеннолетие
		{"несовершеннолетний раньше версии", minor, e.svc(), players.VisibilityInput{Public: true, Client: "web"},
			players.ErrPublicNotAllowed},
	}
	for _, c := range cases {
		if _, err := c.svc.SetVisibility(context.Background(), c.uid, c.in); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, ждали %v", c.name, err, c.want)
		}
	}
	_, err := e.svc().SetVisibility(context.Background(), ready, grant("display_name", "phone"))
	if fe := fieldProblem(t, err); fe.Field != "body.public_fields" || fe.Code != "enum" {
		t.Errorf("чужое поле: %+v", fe)
	}
	// флаг выключен — первым, раньше совершеннолетия
	e.exec(t, `UPDATE feature_flags SET enabled_globally = false WHERE key = 'players_public_profiles'`)
	for _, uid := range []uuid.UUID{ready, minor} {
		if _, err := e.svc().SetVisibility(context.Background(), uid, grant()); !errors.Is(err, players.ErrPublicDisabled) {
			t.Errorf("флаг выключен: %v", err)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM player_public_consents`); n != 0 {
		t.Errorf("строк журнала при отказах: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM player_profiles WHERE public_since IS NOT NULL OR version <> 1`); n != 0 {
		t.Errorf("отказ изменил %d профилей", n)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox`); n != 0 {
		t.Errorf("событий при отказах: %d", n)
	}
}

// Включение, смена набора, отзыв — ровно по строке журнала (действие, версия, набор, клиент) и событию; повтор того же
// состояния — ни строки, ни события, public_since не сдвинут; отзыв сохраняет набор полей.
func TestSetVisibilityJournal(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "journal")
	e.profile(t, uid, playerstest.Profile{Primary: "MID"})
	svc := e.svc()
	ctx := context.Background()

	p, err := svc.SetVisibility(ctx, uid, grant("motto", "display_name"))
	if err != nil {
		t.Fatal(err)
	}
	if !p.Visibility.Public || !p.Visibility.Effective || p.Visibility.PublicSince == nil ||
		!p.Visibility.PublicSince.Equal(testNow) || p.Version != 2 {
		t.Fatalf("включение: %+v", p)
	}
	e.clock.Advance(time.Hour)
	// тот же набор в другом порядке — то же состояние
	if p, err = svc.SetVisibility(ctx, uid, grant("display_name", "motto")); err != nil || p.Version != 2 ||
		!p.Visibility.PublicSince.Equal(testNow) {
		t.Fatalf("повтор: версия %d, since %v, %v", p.Version, p.Visibility.PublicSince, err)
	}
	if p, err = svc.SetVisibility(ctx, uid, grant("age")); err != nil || p.Version != 3 ||
		!p.Visibility.PublicSince.Equal(testNow.Add(time.Hour)) {
		t.Fatalf("смена набора: %+v, %v", p, err)
	}
	if p, err = svc.SetVisibility(ctx, uid, players.VisibilityInput{Public: false, Fields: []domain.PublicField{"motto"},
		Client: "web"}); err != nil || p.Visibility.Public || p.Visibility.PublicSince != nil ||
		!reflect.DeepEqual(p.Visibility.PublicFields, []domain.PublicField{"age"}) || p.Version != 4 {
		t.Fatalf("отзыв: %+v, %v", p.Visibility, err)
	}
	if p, err = svc.SetVisibility(ctx, uid, revoke()); err != nil || p.Version != 4 {
		t.Fatalf("повтор отзыва: %d, %v", p.Version, err)
	}

	type row struct {
		Action  string
		Version *string
		Fields  []string
		Client  string
		At      time.Time
	}
	rows, err := e.owner.Query(ctx, `SELECT action, consent_version, public_fields, client_kind::text, created_at
		FROM player_public_consents WHERE user_id = $1 ORDER BY id`, uid)
	if err != nil {
		t.Fatal(err)
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.Action, &r.Version, &r.Fields, &r.Client, &r.At); err != nil {
			t.Fatal(err)
		}
		slices.Sort(r.Fields)
		r.At = r.At.UTC()
		got = append(got, r)
	}
	want := []row{
		{"granted", ptr(consentV), []string{"display_name", "motto"}, "mobile", testNow},
		{"fields_changed", ptr(consentV), []string{"age"}, "mobile", testNow.Add(time.Hour)},
		{"revoked", nil, []string{"age"}, "web", testNow.Add(time.Hour)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("журнал %+v, ждали %+v", got, want)
	}
	var pub []bool
	for _, ev := range e.events(t, uid) {
		if ev.Type != players.EventVisibilityChanged || ev.Payload["user_id"] != uid.String() || len(ev.Payload) != 2 {
			t.Errorf("событие %+v", ev)
		}
		pub = append(pub, ev.Payload["public"].(bool))
	}
	if !reflect.DeepEqual(pub, []bool{true, true, false}) {
		t.Errorf("события public %v", pub)
	}
}

// Отзыв работает всегда: при выключенном флаге и у ставшего несовершеннолетним (переезд в страну с порогом 21).
func TestSetVisibilityRevokeAlways(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	strict := e.seedCity(t, playerstest.City{Code: "XT", Majority: 30, Enabled: true})
	moved := e.seedUser(t, playerstest.User{Nickname: "moved", CityID: strict})
	e.profile(t, moved, playerstest.Profile{Primary: "MID", Public: true, ConsentVersion: consentV})
	flagged := e.user(t, "flagged")
	e.profile(t, flagged, playerstest.Profile{Primary: "MID", Public: true, ConsentVersion: consentV})
	e.exec(t, `UPDATE feature_flags SET enabled_globally = false WHERE key = 'players_public_profiles'`)
	for _, uid := range []uuid.UUID{moved, flagged} {
		p, err := e.svc().SetVisibility(context.Background(), uid, revoke())
		if err != nil || p.Visibility.Public {
			t.Errorf("отзыв: %+v, %v", p.Visibility, err)
		}
		if got := e.consents(t, uid); !reflect.DeepEqual(got, []string{"revoked"}) {
			t.Errorf("журнал %v", got)
		}
	}
}

// Сбой после вставки журнала (событие не легло в outbox) — откат всего: ни профиля, ни журнала.
func TestSetVisibilityRollback(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "vrollback")
	e.profile(t, uid, playerstest.Profile{Primary: "MID"})
	e.failOutbox(t, players.EventVisibilityChanged)
	if _, err := e.svc().SetVisibility(context.Background(), uid, grant()); err == nil {
		t.Fatal("ждали ошибку события")
	}
	if n := e.count(t, `SELECT count(*) FROM player_public_consents`); n != 0 {
		t.Errorf("журнал без профиля: %d строк", n)
	}
	if n := e.count(t, `SELECT count(*) FROM player_profiles WHERE public_since IS NULL AND version = 1`); n != 1 {
		t.Error("профиль изменён без события")
	}
}

// Два параллельных включения скрытого — действие из состояния под замком: granted, затем fields_changed (не два
// granted); итог — набор второго, журнал в порядке коммитов.
func TestSetVisibilityConcurrent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "vrace")
	e.profile(t, uid, playerstest.Profile{Primary: "MID"})
	svc := e.svc()
	ins := []players.VisibilityInput{grant("motto"), grant("display_name")}
	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range ins {
		wg.Go(func() {
			<-start
			_, errs[i] = svc.SetVisibility(context.Background(), uid, ins[i])
		})
	}
	close(start)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("ошибки %v / %v", errs[0], errs[1])
	}
	if got := e.consents(t, uid); !reflect.DeepEqual(got, []string{"granted", "fields_changed"}) {
		t.Fatalf("журнал %v", got)
	}
	var last, stored []string
	if err := e.owner.QueryRow(context.Background(), `SELECT (SELECT public_fields FROM player_public_consents
		WHERE user_id = $1 ORDER BY id DESC LIMIT 1), public_fields FROM player_profiles WHERE user_id = $1`, uid).
		Scan(&last, &stored); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(last, stored) {
		t.Errorf("последняя строка журнала %v, профиль %v", last, stored)
	}
}
