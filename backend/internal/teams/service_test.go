package teams_test

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Условия создания (спека §3.1, §3.2, Р16, R7, R19): допуск в текущем городе, санкция, место капитана, флаг.
func TestCreateTeamConditions(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()

	noPermit := e.player(t, "no_permit")
	_, err := s.Create(ctx, noPermit, createIn("Без допуска"), "ru")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)

	otherCity := e.seedCity(t, teamstest.City{Code: "XB", Enabled: true})
	elsewhere := e.player(t, "permit_elsewhere")
	e.permit(t, elsewhere, otherCity)
	_, err = s.Create(ctx, elsewhere, createIn("Чужой допуск"), "ru")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)

	noCity := e.user(t, teamstest.User{Nick: "no_city"})
	e.permit(t, noCity, e.city)
	_, err = s.Create(ctx, noCity, createIn("Без города"), "ru")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)

	offCity := e.seedCity(t, teamstest.City{Code: "XC", Enabled: false})
	off := e.user(t, teamstest.User{Nick: "country_off", CityID: offCity})
	e.permit(t, off, offCity)
	_, err = s.Create(ctx, off, createIn("Страна выключена"), "ru")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)

	restricted := e.captain(t, "restricted")
	if err := teamstest.SeedRestriction(ctx, e.owner, restricted, "captain"); err != nil {
		t.Fatal(err)
	}
	_, err = s.Create(ctx, restricted, createIn("Санкция"), "ru")
	wantCode(t, err, http.StatusForbidden, identity.CodeRestricted)

	busy := e.captain(t, "busy")
	e.create(t, s, busy, createIn("Первая"))
	_, err = s.Create(ctx, busy, createIn("Вторая"), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeCaptainElsewhereInCity)

	// приостановленная команда тоже держит место (Р53), архивная — нет
	paused := e.captain(t, "paused_cap")
	e.team(t, teamstest.Team{CaptainID: paused, Status: "paused"})
	_, err = s.Create(ctx, paused, createIn("После паузы"), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeCaptainElsewhereInCity)
	archived := e.captain(t, "archived_cap")
	e.team(t, teamstest.Team{CaptainID: archived, Status: "archived"})
	e.create(t, s, archived, createIn("После роспуска"))

	// флаг: снять «везде», город не в списке — 409 feature_disabled; город в списке — можно
	e.exec(t, `UPDATE feature_flags SET enabled_globally = false WHERE key = 'teams'`)
	flagCap := e.captain(t, "flag_cap")
	_, err = s.Create(ctx, flagCap, createIn("Флаг"), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeFeatureDisabled)
	e.exec(t, `UPDATE feature_flags SET enabled_city_ids = ARRAY[$1::uuid] WHERE key = 'teams'`, e.city)
	e.create(t, s, flagCap, createIn("Флаг"))
}

// Поля, согласие и итог создания (§3.2, §3.3, R6, поправки 1, 3, 4): капитан — активный член, события, журнал.
func TestCreateTeamFields(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()

	capID := e.captain(t, "kosta_10")
	in := createIn("Быки")
	in.Settings.Description = ptr("   ")
	tm := e.create(t, s, capID, in)
	if tm.Slug != "xa-city-byki" || tm.DisplayName != "Быки Город XA" || tm.City.Slug != "xa-city" ||
		tm.City.Name != "Город XA" || tm.Description != nil || tm.Version != 1 || tm.Status != "active" {
		t.Fatalf("карточка: %+v", tm)
	}
	if tm.MyRole == nil || *tm.MyRole != teams.Role("captain") || tm.ActiveCount != 1 || !tm.Recruiting ||
		tm.CaptainVisibilityNeeded || tm.CaptainConsent == nil || *tm.CaptainConsent != consentV1 ||
		tm.RenameAvailableAt != nil || tm.ThresholdsAvailableAt != nil {
		t.Fatalf("поля капитана: %+v", tm.Summary)
	}
	if tm.Captain.Hidden || tm.Captain.Nickname == nil || *tm.Captain.Nickname != "kosta_10" || !tm.Captain.Details ||
		tm.Captain.JoinedAt == nil || !tm.Captain.JoinedAt.Equal(testNow) {
		t.Fatalf("капитан: %+v", tm.Captain)
	}
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'active'
		AND joined_at = $3`, tm.ID, capID, testNow); n != 1 {
		t.Fatalf("членство капитана: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND user_id = $2 AND visible
		AND text_version = $3 AND source = 'create' AND locale = 'ru'`, tm.ID, capID, consentV1.Version); n != 1 {
		t.Fatalf("строк журнала согласий: %d", n)
	}
	if got := e.events(t, tm.ID); !slices.Equal(got, []string{teams.EventCreated, teams.EventMemberJoined}) {
		t.Fatalf("события: %v", got)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND (payload::text LIKE '%Быки%'
		OR payload::text LIKE '%kosta%')`, tm.ID); n != 0 {
		t.Fatal("текст в payload событий")
	}

	// «Быки» занято в городе (и «быки» — тот же ключ)
	other := e.captain(t, "other")
	for _, name := range []string{"Быки", "быки"} {
		_, err := s.Create(ctx, other, createIn(name), "ru")
		wantCode(t, err, http.StatusConflict, teams.CodeNameTaken)
	}
	// порог ниже min_signup_age страны, лимит вне формата, лишний текст
	low := createIn("Малыши")
	low.Settings.MinAge = ptr(12)
	_, err := s.Create(ctx, other, low, "ru")
	wantField(t, err, "body.min_age", "range")
	big := createIn("Большие")
	big.Settings.RosterLimit = 30
	_, err = s.Create(ctx, other, big, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeRosterLimitInvalid)
	_, err = s.Create(ctx, other, createIn("Б"), "ru")
	wantField(t, err, "body.name", "length")
	// два одинаковых цвета — правило conflict (контракт TeamColors)
	twins := createIn("Близнецы")
	twins.Settings.Colors = &[2]teams.Color{"red", "red"}
	_, err = s.Create(ctx, other, twins, "ru")
	wantField(t, err, "body.colors", "conflict")

	// взрослый без выбора и выбор без версии — 422 required; visible: true старой версии — consent_outdated
	noChoice := createIn("Без выбора")
	noChoice.Visibility = nil
	_, err = s.Create(ctx, other, noChoice, "ru")
	wantField(t, err, "body.captain_visibility", "required")
	noVersion := createIn("Без версии")
	noVersion.Visibility = &teams.VisibilityInput{Visible: false}
	_, err = s.Create(ctx, other, noVersion, "ru")
	wantField(t, err, "body.captain_visibility", "required")
	stale := createIn("Старая версия")
	stale.Visibility = &teams.VisibilityInput{Visible: true, TextVersion: "2026-01-01"}
	_, err = s.Create(ctx, other, stale, "ru")
	wantCode(t, err, http.StatusUnprocessableEntity, teams.CodeConsentOutdated)
	// visible: false старой версии — пишется с присланной версией
	hide := createIn("Скрытые")
	hide.Visibility = &teams.VisibilityInput{Visible: false, TextVersion: "2026-01-01"}
	hidden := e.create(t, s, other, hide)
	if n := e.count(t, `SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND NOT visible
		AND text_version = '2026-01-01'`, hidden.ID); n != 1 || !hidden.CaptainVisibilityNeeded {
		t.Fatalf("visible: false старой версии: строк %d, needed %v", n, hidden.CaptainVisibilityNeeded)
	}

	// несовершеннолетний с выбором — 201, строки журнала нет, капитан скрыт постороннему
	minor := e.user(t, teamstest.User{Nick: "minor_cap", CityID: e.city, Birth: teamstest.Born(16)})
	e.permit(t, minor, e.city)
	young := e.create(t, s, minor, createIn("Юниоры"))
	if n := e.count(t, `SELECT count(*) FROM team_captain_consents WHERE team_id = $1`, young.ID); n != 0 {
		t.Fatalf("строк журнала у несовершеннолетнего: %d", n)
	}
	seen, err := s.Get(ctx, other, young.ID, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if !seen.Captain.Hidden || seen.Captain.Nickname != nil || seen.Captain.UserID != nil || young.CaptainVisibilityNeeded {
		t.Fatalf("несовершеннолетний капитан: %+v, needed %v", seen.Captain, young.CaptainVisibilityNeeded)
	}
}

// Два параллельных создания одного капитана (и двух капитанов с одним названием) через барьер: ровно одно — 201,
// второе — 409, ни одного 500; строки истории slug проигравшего откатились (Review Focus, Global Constraints).
func TestCreateTeamConcurrent(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	capID := e.captain(t, "racer")
	a, b := e.captain(t, "racer_a"), e.captain(t, "racer_b")
	cases := []struct {
		users [2]uuid.UUID
		names [2]string
		code  string
	}{
		{[2]uuid.UUID{capID, capID}, [2]string{"Альфа", "Бета"}, teams.CodeCaptainElsewhereInCity},
		{[2]uuid.UUID{a, b}, [2]string{"Гамма", "Гамма"}, teams.CodeNameTaken},
	}
	for _, c := range cases {
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		for i := range 2 {
			wg.Go(func() {
				<-start
				_, errs[i] = s.Create(context.Background(), c.users[i], createIn(c.names[i]), "ru")
			})
		}
		close(start)
		wg.Wait()
		ok := 0
		for _, err := range errs {
			if err == nil {
				ok++
				continue
			}
			wantCode(t, err, http.StatusConflict, c.code)
		}
		if ok != 1 {
			t.Fatalf("%v: успешных %d, ошибки %v", c.names, ok, errs)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM team_slug_history h LEFT JOIN teams t ON t.id = h.team_id
		WHERE t.id IS NULL`); n != 0 {
		t.Fatalf("строк истории без команды: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM teams`); n != 2 {
		t.Fatalf("команд %d, ждали 2", n)
	}
}

// slug навсегда (Review Focus 3, Р19, Р57): старый slug открывает команду с текущим, чужой старый slug не выдаётся,
// slug распущенной занят навсегда, её название — свободно; свой прежний slug при переименовании назад — снова он.
func TestSlugHistoryForever(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	cap1, cap2, cap3 := e.captain(t, "cap_one"), e.captain(t, "cap_two"), e.captain(t, "cap_three")

	a := e.create(t, s, cap1, createIn("Быки"))
	if a.Slug != "xa-city-byki" {
		t.Fatalf("slug A: %s", a.Slug)
	}
	a, err := s.Rename(ctx, cap1, a.ID, "Волки", a.Version, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if a.Slug != "xa-city-volki" {
		t.Fatalf("slug после переименования: %s", a.Slug)
	}
	got, err := s.GetBySlug(ctx, cap2, "xa-city-byki", "ru")
	if err != nil || got.ID != a.ID || got.Slug != "xa-city-volki" {
		t.Fatalf("старый slug: %v %+v", err, got.Summary)
	}
	b := e.create(t, s, cap2, createIn("Быки"))
	if b.Slug != "xa-city-byki-2" {
		t.Fatalf("новая «Быки»: %s", b.Slug)
	}
	if _, err := s.Disband(ctx, cap1, a.ID, a.Version, "Волки", "ru"); err != nil {
		t.Fatal(err)
	}
	c := e.create(t, s, cap3, createIn("Волки"))
	if c.Slug != "xa-city-volki-2" {
		t.Fatalf("slug распущенной выдан снова: %s", c.Slug)
	}
	got, err = s.GetBySlug(ctx, cap3, "xa-city-volki", "ru")
	if err != nil || got.ID != a.ID || got.Status != "archived" {
		t.Fatalf("slug распущенной: %v %+v", err, got.Summary)
	}
	_, err = s.GetBySlug(ctx, cap3, "xa-city-nope", "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.GetBySlug(ctx, cap3, "Not A Slug", "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)

	// переименование назад: свой прежний slug, а не суффикс
	b, err = s.Rename(ctx, cap2, b.ID, "Совы", b.Version, "ru")
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Advance(90 * 24 * time.Hour)
	b, err = s.Rename(ctx, cap2, b.ID, "Быки", b.Version, "ru")
	if err != nil || b.Slug != "xa-city-byki-2" {
		t.Fatalf("переименование назад: %v %s", err, b.Slug)
	}
}

// updateIn — тело updateTeam из карточки с правкой fn.
func updateIn(tm teams.Team, fn func(*teams.Settings)) teams.UpdateInput {
	s := teams.Settings{Format: tm.PrimaryFormat, RosterLimit: tm.RosterLimit, MinAge: tm.MinAge, MaxAge: tm.MaxAge,
		Description: tm.Description, Colors: tm.Colors}
	if fn != nil {
		fn(&s)
	}
	return teams.UpdateInput{Version: tm.Version, Settings: s}
}

// Правка (§3.3, §3.7, R4, Р21, Р22, Р46, поправка 6): роли, версия, лимит, пороги раз в сутки, no_longer_eligible.
func TestUpdateTeam(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "upd_cap")
	tm := e.create(t, s, capID, createIn("Правка"))
	vice := e.player(t, "upd_vice")
	young := e.user(t, teamstest.User{Nick: "upd_young", CityID: e.city, Birth: teamstest.Born(17)})
	ghost := e.user(t, teamstest.User{Nick: "upd_ghost", CityID: e.city, Birth: teamstest.Born(17), Hidden: true})
	member := e.player(t, "upd_member")
	stranger := e.player(t, "upd_stranger")
	e.member(t, tm.ID, vice, "vice")
	e.member(t, tm.ID, young, "member")
	e.member(t, tm.ID, ghost, "member")
	e.member(t, tm.ID, member, "member")
	tm, err := s.Get(ctx, capID, tm.ID, "ru")
	if err != nil {
		t.Fatal(err)
	}

	for _, who := range []uuid.UUID{member, stranger} {
		_, err := s.Update(ctx, who, tm.ID, updateIn(tm, nil), "ru")
		wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	}
	_, err = s.Update(ctx, capID, uuid.New(), updateIn(tm, nil), "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)

	// вице правит описание: событие без текста; ничего не изменилось — без записи
	res, err := s.Update(ctx, vice, tm.ID, updateIn(tm, func(s *teams.Settings) { s.Description = ptr("Играем по средам") }), "ru")
	if err != nil {
		t.Fatal(err)
	}
	if res.Team.Version != tm.Version+1 || res.Team.Description == nil || len(res.NoLongerEligible) != 0 {
		t.Fatalf("правка вице: %+v", res)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.updated'
		AND payload->'fields' = '["description"]'::jsonb AND payload::text NOT LIKE '%средам%'`, tm.ID); n != 1 {
		t.Fatalf("событие updated: %d", n)
	}
	same, err := s.Update(ctx, vice, tm.ID, updateIn(res.Team, nil), "ru")
	if err != nil || same.Team.Version != res.Team.Version {
		t.Fatalf("без изменений: %v %d", err, same.Team.Version)
	}
	// старая версия — 409
	_, err = s.Update(ctx, capID, tm.ID, updateIn(tm, nil), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeVersionConflict)
	tm = res.Team

	// смена формата пересчитывает предел лимита: 11x11 c лимитом 20 → 5x5 при том же лимите — 409
	res, err = s.Update(ctx, capID, tm.ID, updateIn(tm, func(s *teams.Settings) { s.Format = "11x11"; s.RosterLimit = 20 }), "ru")
	if err != nil {
		t.Fatal(err)
	}
	tm = res.Team
	_, err = s.Update(ctx, capID, tm.ID, updateIn(tm, func(s *teams.Settings) { s.Format = "5x5" }), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeRosterLimitInvalid)

	// пороги: max_age 16 — no_longer_eligible члены 17 и 30 лет (вице и капитан 30 — нет, П6; скрытый 17 — нет,
	// поправка 6)
	res, err = s.Update(ctx, capID, tm.ID, updateIn(tm, func(s *teams.Settings) { s.MaxAge = ptr(16) }), "ru")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.NoLongerEligible, []uuid.UUID{young, member}) {
		t.Fatalf("no_longer_eligible %v, ждали %s, %s", res.NoLongerEligible, young, member)
	}
	tm = res.Team
	if tm.ThresholdsAvailableAt == nil || !tm.ThresholdsAvailableAt.Equal(testNow.Add(24*time.Hour)) {
		t.Fatalf("thresholds_available_at: %v", tm.ThresholdsAvailableAt)
	}
	// вторая правка порогов за сутки — 409 с available_at; правка без порогов — проходит
	e.clock.Advance(23 * time.Hour)
	_, err = s.Update(ctx, capID, tm.ID, updateIn(tm, func(s *teams.Settings) { s.MaxAge = nil }), "ru")
	p := wantCode(t, err, http.StatusConflict, teams.CodeThresholdsTooSoon)
	if p.AvailableAt == nil || !p.AvailableAt.Equal(testNow.Add(24*time.Hour)) {
		t.Fatalf("available_at: %v", p.AvailableAt)
	}
	res, err = s.Update(ctx, capID, tm.ID, updateIn(tm, func(s *teams.Settings) {
		s.Colors = &[2]teams.Color{"red", "white"}
	}), "ru")
	if err != nil {
		t.Fatal(err)
	}
	tm = res.Team
	// ровно через сутки — можно
	e.clock.Set(testNow.Add(24 * time.Hour))
	if _, err := s.Update(ctx, capID, tm.ID, updateIn(tm, func(s *teams.Settings) { s.MaxAge = nil }), "ru"); err != nil {
		t.Fatalf("правка порогов ровно через сутки: %v", err)
	}

	// пауза без капитана — 409 team_not_active (captain_away — можно, TestUpdatePausedAway)
	pausedCap := e.captain(t, "upd_paused")
	paused := e.team(t, teamstest.Team{CaptainID: pausedCap, Status: "paused", PauseReason: "captain_permit_revoked"})
	pt, err := s.Get(ctx, pausedCap, paused, "ru")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Update(ctx, pausedCap, paused, updateIn(pt, nil), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
}

// Лимит ниже числа активных не скрытых и признак over_limit (R9, Р22).
func TestOverLimitFlag(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "ol_cap")
	tid := e.team(t, teamstest.Team{CaptainID: capID, Format: "5x5", Limit: 5})
	vice := e.player(t, "ol_vice")
	e.member(t, tid, vice, "vice")
	var members []uuid.UUID
	for _, nick := range []string{"ol_m1", "ol_m2", "ol_m3"} {
		m := e.player(t, nick)
		e.member(t, tid, m, "member")
		members = append(members, m)
	}
	tm, err := s.Get(ctx, capID, tid, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if tm.ActiveCount != 5 || tm.OverLimit || tm.Recruiting {
		t.Fatalf("5 из 5: %+v", tm.Summary)
	}
	// шестой (отмена удаления сверх лимита) — over_limit у капитана и вице, у члена false
	sixth := e.player(t, "ol_m4")
	e.member(t, tid, sixth, "member")
	for who, want := range map[uuid.UUID]bool{capID: true, vice: true, members[0]: false} {
		got, err := s.Get(ctx, who, tid, "ru")
		if err != nil {
			t.Fatal(err)
		}
		if got.OverLimit != want || got.ActiveCount != 6 {
			t.Fatalf("%s: over_limit %v, active %d", who, got.OverLimit, got.ActiveCount)
		}
	}
	tm, err = s.Get(ctx, capID, tid, "ru")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Update(ctx, capID, tid, updateIn(tm, func(s *teams.Settings) { s.Description = ptr("x") }), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeRosterLimitInvalid)
	// лимит 12 (не ниже 6) — можно
	if _, err := s.Update(ctx, capID, tid, updateIn(tm, func(s *teams.Settings) { s.RosterLimit = 12 }), "ru"); err != nil {
		t.Fatal(err)
	}
}

// Переименование (§3.3, Р18, Р19): только капитан, раз в 90 дней, занятое — name_taken, display_name заново.
func TestRename(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "ren_cap")
	tm := e.create(t, s, capID, createIn("Лисы"))
	vice := e.player(t, "ren_vice")
	e.member(t, tm.ID, vice, "vice")
	e.create(t, s, e.captain(t, "ren_other"), createIn("Ежи"))

	_, err := s.Rename(ctx, vice, tm.ID, "Волки", tm.Version, "ru")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	_, err = s.Rename(ctx, capID, tm.ID, "Ежи", tm.Version, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeNameTaken)
	_, err = s.Rename(ctx, capID, tm.ID, "Волки", tm.Version+5, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeVersionConflict)

	// точное совпадение хранимой формы (после CleanName) — без записи
	same, err := s.Rename(ctx, capID, tm.ID, "  Лисы ", tm.Version, "ru")
	if err != nil || same.Version != tm.Version || same.Name != "Лисы" || e.renames(t, tm.ID) != 0 {
		t.Fatalf("то же название: %v %+v", err, same.Summary)
	}
	// тот же ключ, другое написание — исправление: применяется, событие есть, квоту не тратит (renamed_at NULL)
	fix, err := s.Rename(ctx, capID, tm.ID, "ЛИСЫ", tm.Version, "ru")
	if err != nil || fix.Name != "ЛИСЫ" || fix.DisplayName != "ЛИСЫ Город XA" || fix.Version != tm.Version+1 ||
		fix.Slug != tm.Slug || fix.RenameAvailableAt != nil || e.renames(t, tm.ID) != 1 {
		t.Fatalf("исправление написания: %v %+v", err, fix.Summary)
	}
	tm, err = s.Rename(ctx, capID, tm.ID, "Волки", fix.Version, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if tm.Name != "Волки" || tm.DisplayName != "Волки Город XA" || tm.RenameAvailableAt == nil ||
		!tm.RenameAvailableAt.Equal(testNow.Add(90*24*time.Hour)) {
		t.Fatalf("после переименования: %+v", tm.Summary)
	}
	if got := e.events(t, tm.ID); got[len(got)-1] != teams.EventRenamed {
		t.Fatalf("события: %v", got)
	}
	// через день — исправление написания: квота не проверяется и не тратится, renamed_at и slug прежние (транслит
	// «vol-ki» другой — slug всё равно не меняется)
	e.clock.Set(testNow.Add(24 * time.Hour))
	fix, err = s.Rename(ctx, capID, tm.ID, "ВОЛ-КИ", tm.Version, "ru")
	if err != nil || fix.Name != "ВОЛ-КИ" || fix.Version != tm.Version+1 || fix.Slug != tm.Slug ||
		fix.RenameAvailableAt == nil || !fix.RenameAvailableAt.Equal(testNow.Add(90*24*time.Hour)) ||
		e.renames(t, tm.ID) != 3 {
		t.Fatalf("исправление через день: %v %+v", err, fix.Summary)
	}
	if n := e.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND renamed_at = $2`, tm.ID, testNow); n != 1 {
		t.Fatal("исправление написания сдвинуло renamed_at")
	}
	if n := e.count(t, `SELECT count(*) FROM team_slug_history WHERE team_id = $1`, tm.ID); n != 2 {
		t.Fatalf("строк истории slug: %d", n)
	}
	tm = fix
	// обычное переименование — по-прежнему от прежнего renamed_at
	e.clock.Set(testNow.Add(89 * 24 * time.Hour))
	_, err = s.Rename(ctx, capID, tm.ID, "Совы", tm.Version, "ru")
	p := wantCode(t, err, http.StatusConflict, teams.CodeRenameTooSoon)
	if p.AvailableAt == nil || !p.AvailableAt.Equal(testNow.Add(90*24*time.Hour)) {
		t.Fatalf("available_at: %v", p.AvailableAt)
	}
	// точное совпадение при исчерпанной квоте — тоже 200 без записи
	if same, err = s.Rename(ctx, capID, tm.ID, "ВОЛ-КИ", tm.Version, "ru"); err != nil || same.Version != tm.Version ||
		e.renames(t, tm.ID) != 3 {
		t.Fatalf("то же название при квоте: %v %+v", err, same.Summary)
	}
	e.clock.Set(testNow.Add(90 * 24 * time.Hour))
	if _, err := s.Rename(ctx, capID, tm.ID, "Совы", tm.Version, "ru"); err != nil {
		t.Fatalf("через 90 дней: %v", err)
	}
}

// Исправление написания — только при том же ключе и том же «скелете» (буквы и цифры любой письменности без регистра и
// меток): у греческого, CJK, украинской і ключ normalize_text пуст или частичен — смена названия по такому ключу —
// обычное переименование (квота, renamed_at, slug).
func TestRenameRespellSkeleton(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	yesterday := testNow.Add(-24 * time.Hour)
	for i, c := range []struct {
		from, to string
		respell  bool
	}{
		{"фк спартак", "ФК Спартак", true},
		{"Шпак", "Шпак!", true},
		{"Быки", "Быки 🐂", true},
		{"Ολυμπιακός", "Παναθηναϊκός", false},
		{"Медведи 🐻 東京", "Медведи 🐻 大阪", false},
		{"Сокіл", "Сокол", false},
	} {
		t.Run(c.to, func(t *testing.T) {
			capID := e.player(t, fmt.Sprintf("skel_%d", i))
			tid := e.team(t, teamstest.Team{CaptainID: capID, Name: c.from, RenamedAt: &yesterday})
			before, err := s.Get(ctx, capID, tid, "ru")
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.Rename(ctx, capID, tid, c.to, before.Version, "ru")
			if !c.respell {
				wantCode(t, err, http.StatusConflict, teams.CodeRenameTooSoon)
				return
			}
			if err != nil || got.Name != c.to || got.Version != before.Version+1 || got.Slug != before.Slug {
				t.Fatalf("исправление %q → %q: %v %+v", c.from, c.to, err, got.Summary)
			}
		})
	}
}

// Роспуск (§3.13, Р32, R19): только капитан, подтверждение названием, обращения, ссылка и состав закрыты, повтор —
// team_not_active, капитан снова создаёт команду в городе.
func TestDisband(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "dis_cap")
	tm := e.create(t, s, capID, createIn("Тигры"))
	vice, member, applicant, invitee, late := e.player(t, "dis_vice"), e.player(t, "dis_member"),
		e.player(t, "dis_applicant"), e.player(t, "dis_invitee"), e.player(t, "dis_late")
	e.member(t, tm.ID, vice, "vice")
	e.member(t, tm.ID, member, "member")
	for uid, kind := range map[uuid.UUID]string{applicant: "request", invitee: "invite"} {
		if _, err := teamstest.SeedRequest(ctx, e.owner, tm.ID, uid, kind, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := teamstest.SeedRequest(ctx, e.owner, tm.ID, late, "request", testNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := teamstest.SeedLink(ctx, e.owner, tm.ID, capID); err != nil {
		t.Fatal(err)
	}

	_, err := s.Disband(ctx, vice, tm.ID, tm.Version, "Тигры", "ru")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	_, err = s.Disband(ctx, capID, tm.ID, tm.Version, "Тигр", "ru")
	wantField(t, err, "body.confirm_name", "mismatch")

	out, err := s.Disband(ctx, capID, tm.ID, tm.Version, "  Тигры ", "ru")
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != "archived" || out.ArchiveReason == nil || *out.ArchiveReason != "disbanded" ||
		out.ArchivedAt == nil || out.ActiveCount != 0 || out.MyRole != nil || out.Recruiting {
		t.Fatalf("распущенная: %+v", out.Summary)
	}
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND status = 'left'
		AND leave_reason = 'team_disbanded' AND left_at = $2`, tm.ID, testNow); n != 3 {
		t.Fatalf("ушедших: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM team_join_requests WHERE team_id = $1 AND status = 'cancelled'
		AND close_reason = 'team_disbanded'`, tm.ID); n != 2 {
		t.Fatalf("закрытых обращений: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM team_join_requests WHERE team_id = $1 AND status = 'expired'
		AND user_id = $2`, tm.ID, late); n != 1 {
		t.Fatalf("просроченное: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM team_invite_links WHERE team_id = $1 AND revoked_at = $2`, tm.ID,
		testNow); n != 1 {
		t.Fatal("ссылка не отозвана")
	}
	want := []string{teams.EventCreated, teams.EventMemberJoined, teams.EventDisbanded, teams.EventMemberLeft,
		teams.EventMemberLeft, teams.EventMemberLeft}
	if got := e.events(t, tm.ID); !slices.Equal(got, want) {
		t.Fatalf("события: %v", got)
	}
	_, err = s.Disband(ctx, capID, tm.ID, out.Version, "Тигры", "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	seen, err := s.Get(ctx, member, tm.ID, "ru")
	if err != nil || seen.Status != "archived" {
		t.Fatalf("бывший член видит распущенную: %v %s", err, seen.Status)
	}
	again := e.create(t, s, capID, createIn("Тигры"))
	if again.ID == tm.ID {
		t.Fatal("та же команда")
	}
}

// Видимость капитана (R6, Р43, Р45, П6, поправки 1, 2, 5): живое согласие текущей версии, отзыв, смена версии,
// несовершеннолетний, возраст неизвестен, organizer у скрытого, пустой конфиг.
func TestCaptainVisibility(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "vis_cap")
	stranger, member := e.player(t, "vis_stranger"), e.player(t, "vis_member")
	in := createIn("Орлы")
	in.Settings.MinAge, in.Settings.MaxAge = ptr(14), ptr(17)
	tm := e.create(t, s, capID, in)
	e.member(t, tm.ID, member, "member")

	view := func(svc teams.Service, who uuid.UUID) teams.Team {
		t.Helper()
		got, err := svc.Get(ctx, who, tm.ID, "ru")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// версия из CaptainConsent() — капитан виден постороннему; organizer (30 лет при 14–17) — да
	if s.CaptainConsent() != consentV1 {
		t.Fatalf("CaptainConsent: %+v", s.CaptainConsent())
	}
	c := view(s, stranger).Captain
	if c.Hidden || c.Nickname == nil || *c.Nickname != "vis_cap" || c.Organizer == nil || !*c.Organizer || c.Details {
		t.Fatalf("капитан постороннему: %+v", c)
	}
	// отзыв — скрыт сразу (organizer остаётся), члену виден
	tm, err := s.SetCaptainVisibility(ctx, capID, tm.ID, teams.VisibilityInput{Visible: false,
		TextVersion: consentV1.Version}, "en")
	if err != nil || tm.CaptainVisibilityNeeded {
		t.Fatalf("отзыв: %v needed %v", err, tm.CaptainVisibilityNeeded)
	}
	c = view(s, stranger).Captain
	if !c.Hidden || c.Nickname != nil || c.UserID != nil || c.Organizer == nil || !*c.Organizer {
		t.Fatalf("после отзыва: %+v", c)
	}
	if c := view(s, member).Captain; c.Hidden {
		t.Fatal("член не видит капитана")
	}
	if n := e.count(t, `SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND source = 'settings'
		AND locale = 'en' AND NOT visible`, tm.ID); n != 1 {
		t.Fatalf("строка отзыва: %d", n)
	}
	// версия обязательна; visible: true старой — consent_outdated; visible: false старой — 200 и строка
	_, err = s.SetCaptainVisibility(ctx, capID, tm.ID, teams.VisibilityInput{Visible: true}, "ru")
	wantField(t, err, "body.text_version", "required")
	_, err = s.SetCaptainVisibility(ctx, capID, tm.ID, teams.VisibilityInput{Visible: true, TextVersion: "old"}, "ru")
	wantCode(t, err, http.StatusUnprocessableEntity, teams.CodeConsentOutdated)
	if _, err := s.SetCaptainVisibility(ctx, capID, tm.ID, teams.VisibilityInput{Visible: false, TextVersion: "old"},
		"ru"); err != nil {
		t.Fatal(err)
	}
	if n := e.count(t, `SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND text_version = 'old'`,
		tm.ID); n != 1 {
		t.Fatalf("строка старой версии: %d", n)
	}
	_, err = s.SetCaptainVisibility(ctx, member, tm.ID, teams.VisibilityInput{Visible: true,
		TextVersion: consentV1.Version}, "ru")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	// согласие заново — виден; смена версии в конфиге — скрыт, captain_visibility_needed
	e.clock.Advance(time.Minute)
	if _, err := s.SetCaptainVisibility(ctx, capID, tm.ID, teams.VisibilityInput{Visible: true,
		TextVersion: consentV1.Version}, "ru"); err != nil {
		t.Fatal(err)
	}
	if view(s, stranger).Captain.Hidden {
		t.Fatal("после согласия скрыт")
	}
	v2 := e.svcWith(teams.ConsentText{Version: "2027-01-01", URL: consentV1.URL})
	if !view(v2, stranger).Captain.Hidden || !view(v2, capID).CaptainVisibilityNeeded {
		t.Fatal("смена версии: капитан виден или не спрошен")
	}
	if view(v2, member).CaptainVisibilityNeeded || view(v2, stranger).CaptainConsent != nil {
		t.Fatal("поля капитана не капитану")
	}

	// несовершеннолетний — скрыт всегда, setTeamCaptainVisibility — 200 без строки
	minor := e.user(t, teamstest.User{Nick: "vis_minor", CityID: e.city, Birth: teamstest.Born(16)})
	minorTeam := e.team(t, teamstest.Team{CaptainID: minor})
	if err := teamstest.SeedConsent(ctx, e.owner, minorTeam, minor, true, consentV1.Version, time.Time{}); err != nil {
		t.Fatal(err)
	}
	mt, err := s.SetCaptainVisibility(ctx, minor, minorTeam, teams.VisibilityInput{Visible: true,
		TextVersion: consentV1.Version}, "ru")
	if err != nil || mt.CaptainVisibilityNeeded {
		t.Fatalf("несовершеннолетний: %v %+v", err, mt.Summary)
	}
	if n := e.count(t, `SELECT count(*) FROM team_captain_consents WHERE team_id = $1`, minorTeam); n != 1 {
		t.Fatalf("строк у несовершеннолетнего: %d", n)
	}
	if got, _ := s.Get(ctx, stranger, minorTeam, "ru"); !got.Captain.Hidden {
		t.Fatal("несовершеннолетний капитан виден")
	}
	// возраст неизвестен (нет города) — как несовершеннолетний (поправка 5)
	unknown := e.user(t, teamstest.User{Nick: "vis_unknown"})
	unknownTeam := e.team(t, teamstest.Team{CaptainID: unknown})
	if err := teamstest.SeedConsent(ctx, e.owner, unknownTeam, unknown, true, consentV1.Version, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(ctx, stranger, unknownTeam, "ru"); !got.Captain.Hidden || *got.Captain.Organizer {
		t.Fatalf("капитан без возраста: %+v", got.Captain)
	}
	// капитан в периоде удаления (Р48) — скрыт и постороннему, и члену
	if err := teamstest.SetStatus(ctx, e.owner, capID, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	if !view(s, stranger).Captain.Hidden || !view(s, member).Captain.Hidden {
		t.Fatal("капитан в периоде удаления виден")
	}

	// пустой конфиг — взрослый без выбора: 201, строки нет, captain_visibility_needed false, скрыт
	empty := e.svcWith(teams.ConsentText{})
	noText := createIn("Без текста")
	noText.Visibility = nil
	nt := e.create(t, empty, e.captain(t, "vis_empty"), noText)
	if n := e.count(t, `SELECT count(*) FROM team_captain_consents WHERE team_id = $1`, nt.ID); n != 0 ||
		nt.CaptainVisibilityNeeded || nt.CaptainConsent == nil || nt.CaptainConsent.Version != "" {
		t.Fatalf("пустой конфиг: строк %d, %+v", n, nt.Summary)
	}
	if got, _ := empty.Get(ctx, stranger, nt.ID, "ru"); !got.Captain.Hidden {
		t.Fatal("при пустом конфиге капитан виден")
	}
}

// Вице (§3.9, П6, Р30): кандидат — активный член не капитан, вне порогов — можно, снятие null, событие.
func TestSetVice(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "vc_cap")
	in := createIn("Вице")
	in.Settings.MinAge, in.Settings.MaxAge = ptr(14), ptr(17)
	tm := e.create(t, s, capID, in)
	adult, stranger := e.player(t, "vc_adult"), e.player(t, "vc_stranger")
	e.member(t, tm.ID, adult, "member")

	_, err := s.SetVice(ctx, capID, tm.ID, &stranger, tm.Version, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.SetVice(ctx, capID, tm.ID, &capID, tm.Version, "ru")
	wantField(t, err, "body.user_id", "conflict")
	_, err = s.SetVice(ctx, adult, tm.ID, &adult, tm.Version, "ru")
	wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
	_, err = s.SetVice(ctx, capID, tm.ID, &adult, tm.Version+1, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeVersionConflict)

	tm, err = s.SetVice(ctx, capID, tm.ID, &adult, tm.Version, "ru")
	if err != nil || tm.Version != 2 {
		t.Fatalf("назначение вне порогов: %v %d", err, tm.Version)
	}
	if got, _ := s.Get(ctx, adult, tm.ID, "ru"); got.MyRole == nil || *got.MyRole != teams.Role("vice") ||
		got.ThresholdsAvailableAt != nil || got.CaptainConsent != nil || !got.Captain.Details {
		t.Fatalf("вице: %+v", got)
	}
	same, err := s.SetVice(ctx, capID, tm.ID, &adult, tm.Version, "ru")
	if err != nil || same.Version != tm.Version {
		t.Fatalf("тот же вице: %v %d", err, same.Version)
	}
	tm, err = s.SetVice(ctx, capID, tm.ID, nil, tm.Version, "ru")
	if err != nil || tm.Version != 3 {
		t.Fatalf("снятие: %v %d", err, tm.Version)
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.vice_changed'
		AND ((payload->>'from' IS NULL AND payload->>'to' = $2) OR (payload->>'from' = $2 AND payload->>'to' IS NULL))`,
		tm.ID, adult.String()); n != 2 {
		t.Fatalf("событий vice_changed: %d", n)
	}
}

// Deps.Identity обязателен: без него принятие передачи и смена города отвечали бы 500 — ошибка сборки, а не запроса.
func TestNewWithoutIdentityPanics(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	defer func() {
		if r, _ := recover().(string); !strings.Contains(r, "Deps.Identity") {
			t.Fatalf("паника %q, ждали отказ сборки без Deps.Identity", r)
		}
	}()
	teams.New(teams.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), InviteKeys: e.ring})
}

// TestVisibleCaptains — ник капитана по действующему согласию (спека matches §2, §3.8): в карте ровно те команды, чья
// карточка показывает капитана постороннему, и с тем же ником.
func TestVisibleCaptains(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	stranger := e.player(t, "vc_stranger")
	consent := func(teamID, uid uuid.UUID, visible bool, version string, at time.Time) {
		t.Helper()
		if err := teamstest.SeedConsent(ctx, e.owner, teamID, uid, visible, version, at); err != nil {
			t.Fatal(err)
		}
	}
	team := func(capID uuid.UUID) uuid.UUID { t.Helper(); return e.team(t, teamstest.Team{CaptainID: capID}) }
	// showing — команда взрослого капитана с согласием текущей версии
	showing := func(nick string) (teamID, capID uuid.UUID) {
		t.Helper()
		capID = e.player(t, nick)
		teamID = team(capID)
		consent(teamID, capID, true, consentV1.Version, testNow)
		return teamID, capID
	}

	want := map[uuid.UUID]teams.CaptainName{}
	names := map[uuid.UUID]string{}
	add := func(name string, teamID uuid.UUID, visible *teams.CaptainName) {
		names[teamID] = name
		if visible != nil {
			want[teamID] = *visible
		}
	}

	ok, okCap := showing("vc_ok")
	add("согласие текущей версии", ok, &teams.CaptainName{UserID: okCap, Nickname: "vc_ok"})
	again, againCap := showing("vc_again")
	consent(again, againCap, false, consentV1.Version, testNow.Add(time.Minute))
	consent(again, againCap, true, consentV1.Version, testNow.Add(2*time.Minute))
	add("согласие после отзыва", again, &teams.CaptainName{UserID: againCap, Nickname: "vc_again"})

	oldCap := e.player(t, "vc_old")
	old := team(oldCap)
	consent(old, oldCap, true, "old", testNow)
	add("согласие старой версии", old, nil)
	revoked, revokedCap := showing("vc_revoked")
	consent(revoked, revokedCap, false, consentV1.Version, testNow.Add(time.Minute))
	add("отозвано", revoked, nil)
	add("выбора не было", team(e.player(t, "vc_none")), nil)
	minor := e.user(t, teamstest.User{Nick: "vc_minor", CityID: e.city, Birth: teamstest.Born(16)})
	minorTeam := team(minor)
	consent(minorTeam, minor, true, consentV1.Version, testNow)
	add("несовершеннолетний", minorTeam, nil)
	leaving, leavingCap := showing("vc_leaving")
	if err := teamstest.SetStatus(ctx, e.owner, leavingCap, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	add("период удаления", leaving, nil)
	// капитан сменился: согласие прежнего не переходит, своё — действует
	silent, _ := showing("vc_former1")
	next := e.player(t, "vc_next")
	e.member(t, silent, next, "member")
	e.exec(t, `UPDATE teams SET captain_id = $2 WHERE id = $1`, silent, next)
	add("новый капитан без согласия", silent, nil)
	spoken, _ := showing("vc_former2")
	speaker := e.player(t, "vc_speaker")
	e.member(t, spoken, speaker, "member")
	e.exec(t, `UPDATE teams SET captain_id = $2 WHERE id = $1`, spoken, speaker)
	consent(spoken, speaker, true, consentV1.Version, testNow.Add(-time.Hour))
	add("новый капитан с согласием", spoken, &teams.CaptainName{UserID: speaker, Nickname: "vc_speaker"})

	ids := []uuid.UUID{uuid.New()} // неизвестная команда — просто нет в карте
	for id := range names {
		ids = append(ids, id, id)
	}
	got, err := s.VisibleCaptains(ctx, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Errorf("команд %d, ждали %d: %+v", len(got), len(want), got)
	}
	for id, name := range names {
		w, visible := want[id]
		if g, in := got[id]; in != visible || g != w {
			t.Errorf("%s: %+v (есть %v), ждали %+v (есть %v)", name, g, in, w, visible)
		}
		card, err := s.Get(ctx, stranger, id, "ru")
		if err != nil {
			t.Fatal(err)
		}
		if g, in := got[id]; card.Captain.Hidden == in ||
			in && (*card.Captain.Nickname != g.Nickname || *card.Captain.UserID != g.UserID) {
			t.Errorf("%s: карта %+v (есть %v) расходится с карточкой %+v", name, g, in, card.Captain)
		}
	}
	// текста согласия нет в конфиге — скрыты все
	if got, err := e.svcWith(teams.ConsentText{}).VisibleCaptains(ctx, ids); err != nil || len(got) != 0 {
		t.Fatalf("без текста: %+v %v", got, err)
	}
}

// TestVisibleCaptainsInput — пустой список — пустая карта; повторы не считаются; больше 100 разных команд — ошибка
// вызывающего, а не молча обрезанный ответ.
func TestVisibleCaptainsInput(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	if got, err := s.VisibleCaptains(ctx, nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("пусто: %+v %v", got, err)
	}
	ids := make([]uuid.UUID, 100)
	for i := range ids {
		ids[i] = uuid.New()
	}
	if _, err := s.VisibleCaptains(ctx, append(slices.Clone(ids), ids...)); err != nil {
		t.Fatalf("100 команд с повторами: %v", err)
	}
	if _, err := s.VisibleCaptains(ctx, append(ids, uuid.New())); err == nil {
		t.Fatal("101 команда: нет ошибки")
	}
}
