package players_test

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/players"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/playerstest"
)

func set[T any](v T) domain.Opt[T] { return domain.Opt[T]{Set: true, V: v} }

// Строки профиля нет — умолчания (всё пусто, version 1, не заполнен, согласия нет), свой возраст и текущий текст
// согласия; в базу ничего не пишется.
func TestMyProfileDefaultsNoWrite(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "fresh")
	p, err := e.svc().MyProfile(context.Background(), uid)
	if err != nil {
		t.Fatal(err)
	}
	if p.PrimaryPosition != nil || p.ProfileComplete || p.Version != 1 || p.ShowAge || len(p.PreferredTimes) != 0 ||
		p.PreferredTimes == nil || p.AgeYears == nil || *p.AgeYears < 26 || p.ShareURL != nil {
		t.Errorf("умолчания: %+v", p)
	}
	v := p.Visibility
	if v.Public || v.Effective || v.PublicSince != nil || len(v.PublicFields) != 0 || !v.PublicAllowed ||
		v.Consent.AcceptedVersion != nil || v.Consent.CurrentVersion != consentV || v.PublicConsentOutdated {
		t.Errorf("видимость по умолчанию: %+v", v)
	}
	if n := e.count(t, `SELECT count(*) FROM player_profiles`); n != 0 {
		t.Errorf("строк профиля %d, ждали 0", n)
	}
}

// Публичный игрок: share_url — <origin>/p/<ник в URL-кодировке>; без WebOrigin — null; согласие по прежней версии —
// public_consent_outdated; несовершеннолетний — показ по согласию не действует (effective=false, без ссылки).
func TestMyProfileShareAndOutdated(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "Костя_10")
	e.profile(t, uid, playerstest.Profile{Primary: "MID", Public: true, ConsentVersion: "old"})
	p, err := e.svc(withOrigin("https://wf.example")).MyProfile(context.Background(), uid)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://wf.example/p/%D0%9A%D0%BE%D1%81%D1%82%D1%8F_10"
	if p.ShareURL == nil || *p.ShareURL != want || !p.Visibility.Effective || !p.Visibility.PublicConsentOutdated ||
		p.Visibility.Consent.AcceptedVersion == nil || *p.Visibility.Consent.AcceptedVersion != "old" {
		t.Errorf("публичный: share %v, видимость %+v", p.ShareURL, p.Visibility)
	}
	if p, err := e.svc().MyProfile(context.Background(), uid); err != nil || p.ShareURL != nil {
		t.Errorf("без WebOrigin: share %v, %v", p.ShareURL, err)
	}
	minor := e.seedUser(t, playerstest.User{Nickname: "kid", CityID: e.city, Birth: testNow.AddDate(-15, 0, 0)})
	e.profile(t, minor, playerstest.Profile{Primary: "GK", Public: true, ConsentVersion: consentV})
	p, err = e.svc(withOrigin("https://wf.example")).MyProfile(context.Background(), minor)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Visibility.Public || p.Visibility.Effective || p.Visibility.PublicAllowed || p.ShareURL != nil {
		t.Errorf("несовершеннолетний: share %v, видимость %+v", p.ShareURL, p.Visibility)
	}
}

// Нарушение правила поля доходит до клиента 422 validation.failed с полем body.<поле> и правилом; ничего не пишется.
func TestUpdateMyProfileFieldErrors(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "rules")
	e.profile(t, uid, playerstest.Profile{Primary: "DEF", Secondary: "MID"})
	cases := []struct {
		name        string
		patch       domain.Patch
		field, rule string
	}{
		{"вторая равна основной", domain.Patch{Secondary: set(domain.PositionDEF)}, "body.secondary_position", "conflict"},
		{"основную не очистить", domain.Patch{Primary: domain.Opt[domain.Position]{Set: true, Null: true}},
			"body.primary_position", "required"},
		{"рост", domain.Patch{HeightCM: set(300)}, "body.height_cm", "range"},
		{"ссылка в девизе", domain.Patch{Motto: set("пиши t.me/x")}, "body.motto", "content"},
	}
	for _, c := range cases {
		_, err := e.svc().UpdateMyProfile(context.Background(), uid, c.patch)
		if fe := fieldProblem(t, err); fe.Field != c.field || fe.Code != c.rule {
			t.Errorf("%s: %+v, ждали %s/%s", c.name, fe, c.field, c.rule)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM player_profiles WHERE user_id = $1 AND version = 1`, uid); n != 1 {
		t.Error("отказ изменил профиль")
	}
	if evs := e.events(t, uid); len(evs) != 0 {
		t.Errorf("события при отказе: %+v", evs)
	}
}

// Первое сохранение создаёт профиль: version 2 (заготовка 1 + запись), событие profile_updated с именами изменённых
// полей без значений; preferred_times — в порядке сетки.
func TestUpdateMyProfileEventNoValues(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "onboard")
	p, err := e.svc().UpdateMyProfile(context.Background(), uid, domain.Patch{
		Primary: set(domain.PositionFWD), DisplayName: set("  Костя "), Motto: set("До конца"),
		Times: set([]domain.PlayTime{domain.PlayTimeWeekendDay, domain.PlayTimeWeekdayMorning})})
	if err != nil {
		t.Fatal(err)
	}
	if p.Version != 2 || !p.ProfileComplete || p.DisplayName == nil || *p.DisplayName != "Костя" ||
		!reflect.DeepEqual(p.PreferredTimes, []domain.PlayTime{domain.PlayTimeWeekdayMorning, domain.PlayTimeWeekendDay}) {
		t.Errorf("профиль %+v", p)
	}
	evs := e.events(t, uid)
	want := []outboxEvent{{Type: players.EventProfileUpdated, Version: 2, Payload: map[string]any{
		"user_id": uid.String(), "fields": []any{"primary_position", "display_name", "motto", "preferred_times"}}}}
	if !reflect.DeepEqual(evs, want) {
		t.Errorf("события %+v, ждали %+v", evs, want)
	}
}

// Патч без изменений — 200 с профилем, без события и без роста версии (заготовка новой строки — version 1, как
// умолчания).
func TestUpdateMyProfileNoEffect(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "noop")
	e.profile(t, uid, playerstest.Profile{Primary: "GK"})
	fresh := e.user(t, "noop_fresh")
	for _, c := range []struct {
		uid   uuid.UUID
		patch domain.Patch
	}{
		{uid, domain.Patch{Primary: set(domain.PositionGK), ShowAge: set(false)}},
		{fresh, domain.Patch{Secondary: domain.Opt[domain.Position]{Set: true, Null: true}}},
	} {
		p, err := e.svc().UpdateMyProfile(context.Background(), c.uid, c.patch)
		if err != nil || p.Version != 1 {
			t.Errorf("%v: версия %d, %v", c.uid, p.Version, err)
		}
		if evs := e.events(t, c.uid); len(evs) != 0 {
			t.Errorf("событие без изменений: %+v", evs)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM player_profiles WHERE version <> 1`); n != 0 {
		t.Errorf("версия выросла у %d", n)
	}
}

// Сбой после записи (событие не легло в outbox) — откат: профиль прежний.
func TestUpdateMyProfileRollback(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "rollback")
	e.profile(t, uid, playerstest.Profile{Primary: "GK"})
	e.failOutbox(t, players.EventProfileUpdated)
	if _, err := e.svc().UpdateMyProfile(context.Background(), uid, domain.Patch{Primary: set(domain.PositionMID)}); err == nil {
		t.Fatal("ждали ошибку события")
	}
	if n := e.count(t, `SELECT count(*) FROM player_profiles WHERE user_id = $1 AND primary_position = 'GK'
		AND version = 1`, uid); n != 1 {
		t.Error("профиль изменён без события")
	}
}

// Хранится DEF/MID; PATCH {primary: MID} ∥ PATCH {secondary: FWD} — замок строки: оба без 500, итог согласован (CHECK
// цел); MID первым — conflict, FWD первым — оба успешны.
func TestUpdateConcurrentPositions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "race")
	e.profile(t, uid, playerstest.Profile{Primary: "DEF", Secondary: "MID"})
	svc := e.svc()
	patches := []domain.Patch{{Primary: set(domain.PositionMID)}, {Secondary: set(domain.PositionFWD)}}
	errs := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range patches {
		wg.Go(func() {
			<-start
			_, errs[i] = svc.UpdateMyProfile(context.Background(), uid, patches[i])
		})
	}
	close(start)
	wg.Wait()
	var primary, secondary string
	if err := e.owner.QueryRow(context.Background(), `SELECT primary_position::text, secondary_position::text
		FROM player_profiles WHERE user_id = $1`, uid).Scan(&primary, &secondary); err != nil {
		t.Fatal(err)
	}
	switch {
	case errs[0] == nil && errs[1] == nil:
		if primary != "MID" || secondary != "FWD" {
			t.Errorf("оба успешны, итог %s/%s", primary, secondary)
		}
	case errs[1] == nil:
		if fe := fieldProblem(t, errs[0]); fe.Field != "body.secondary_position" || fe.Code != "conflict" ||
			primary != "DEF" || secondary != "FWD" {
			t.Errorf("MID первым: %+v, итог %s/%s", fe, primary, secondary)
		}
	default:
		t.Errorf("ошибки %v / %v, итог %s/%s", errs[0], errs[1], primary, secondary)
	}
}

// Мутация под Idempotency-Key — ровно одна db.InTx на вызов: с изменением, без изменений и при отказе.
func TestMutationsSingleTx(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid := e.user(t, "onetx")
	svc := e.svc()
	calls := 0
	ctx := db.WithTxHook(context.Background(), func(context.Context, pgx.Tx) (func(bool), error) {
		calls++
		return nil, nil
	})
	steps := []func() error{
		func() error {
			_, err := svc.UpdateMyProfile(ctx, uid, domain.Patch{Primary: set(domain.PositionGK)})
			return err
		},
		func() error {
			_, err := svc.UpdateMyProfile(ctx, uid, domain.Patch{Primary: set(domain.PositionGK)})
			return err
		},
		func() error {
			_, err := svc.UpdateMyProfile(ctx, uid, domain.Patch{HeightCM: set(10)})
			if err == nil {
				return errors.New("ждали отказ")
			}
			return nil
		},
		func() error {
			_, err := svc.SetVisibility(ctx, uid, players.VisibilityInput{Public: true, ConsentVersion: consentV,
				Client: "web"})
			return err
		},
		func() error {
			_, err := svc.SetVisibility(ctx, uid, players.VisibilityInput{Public: true, ConsentVersion: "x",
				Client: "web"})
			if !errors.Is(err, players.ErrConsentOutdated) {
				return err
			}
			return nil
		},
	}
	for i, step := range steps {
		calls = 0
		if err := step(); err != nil {
			t.Fatalf("шаг %d: %v", i, err)
		}
		if calls != 1 {
			t.Errorf("шаг %d: транзакций %d, ждали 1", i, calls)
		}
	}
}
