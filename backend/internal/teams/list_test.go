package teams_test

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

func names(items []teams.Summary) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		out = append(out, s.Name)
	}
	return out
}

// Список города (§3.8, Р7, R9, R19): без распущенных, пауза с пометкой, recruiting, fits_my_age, формат, тёзки другого
// города, курсор без потерь и дублей, невидимый город — пустая страница.
func TestListCity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	seed := func(name, status, format string, limit int, minAge, maxAge *int) uuid.UUID {
		return e.team(t, teamstest.Team{CaptainID: e.player(t, "c_"+name), Name: name, Status: status, Format: format,
			Limit: limit, MinAge: minAge, MaxAge: maxAge})
	}
	seed("Альфа", "", "", 0, nil, nil)
	seed("Бета", "paused", "", 0, nil, nil)
	seed("Гамма", "archived", "", 0, nil, nil)
	seed("Дельта", "", "", 0, ptr(14), ptr(17))
	full := seed("Ежи", "", "5x5", 5, nil, nil)
	seed("Жуки", "", "", 0, nil, ptr(17)) // только верхний порог: возраст неизвестен — не проходит
	for _, n := range []string{"f1", "f2", "f3", "f4"} {
		e.member(t, full, e.player(t, n), "member")
	}
	other := e.seedCity(t, teamstest.City{Code: "XB", Enabled: true})
	e.team(t, teamstest.Team{CityID: other, CaptainID: e.player(t, "c_other"), Name: "Альфа"})

	adult := e.player(t, "l_adult")
	teen := e.user(t, teamstest.User{Nick: "l_teen", CityID: e.city, Birth: teamstest.Born(16)})
	unknown := e.user(t, teamstest.User{Nick: "l_unknown"})
	list := func(viewer uuid.UUID, f teams.ListFilter) teams.SummaryPage {
		t.Helper()
		p, err := s.ListCity(ctx, viewer, e.city, f, "ru")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	all := list(adult, teams.ListFilter{})
	if got := names(all.Items); !slices.Equal(got, []string{"Альфа", "Бета", "Дельта", "Ежи", "Жуки"}) ||
		all.NextCursor != nil {
		t.Fatalf("все: %v", got)
	}
	if all.Items[1].Status != "paused" || all.Items[1].PauseReason == nil || all.Items[0].City.ID != e.city {
		t.Fatalf("пауза: %+v", all.Items[1])
	}
	if got := names(list(adult, teams.ListFilter{Recruiting: true}).Items); !slices.Equal(got, []string{"Альфа", "Дельта", "Жуки"}) {
		t.Fatalf("recruiting: %v", got)
	}
	for viewer, want := range map[uuid.UUID][]string{
		teen:    {"Альфа", "Бета", "Дельта", "Ежи", "Жуки"},
		adult:   {"Альфа", "Бета", "Ежи"},
		unknown: {"Альфа", "Бета", "Ежи"},
	} {
		if got := names(list(viewer, teams.ListFilter{FitsMyAge: true}).Items); !slices.Equal(got, want) {
			t.Fatalf("fits_my_age %s: %v, ждали %v", viewer, got, want)
		}
	}
	f5 := teams.Format("5x5")
	if got := names(list(adult, teams.ListFilter{Format: &f5}).Items); !slices.Equal(got, []string{"Ежи"}) {
		t.Fatalf("формат: %v", got)
	}
	// курсор при limit=1
	var paged []string
	cursor := ""
	for range 10 {
		p := list(adult, teams.ListFilter{Limit: 1, Cursor: cursor})
		paged = append(paged, names(p.Items)...)
		if p.NextCursor == nil {
			break
		}
		cursor = *p.NextCursor
	}
	if !slices.Equal(paged, names(all.Items)) {
		t.Fatalf("по страницам: %v", paged)
	}
	_, err := s.ListCity(ctx, adult, e.city, teams.ListFilter{Cursor: "nope"}, "ru")
	wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)
	off := e.seedCity(t, teamstest.City{Code: "XC", Enabled: false})
	e.team(t, teamstest.Team{CityID: off, CaptainID: e.player(t, "c_off"), Name: "Невидимые"})
	for _, city := range []uuid.UUID{off, uuid.New()} {
		p, err := s.ListCity(ctx, adult, city, teams.ListFilter{}, "ru")
		if err != nil || len(p.Items) != 0 || p.NextCursor != nil {
			t.Fatalf("невидимый город: %v %+v", err, p)
		}
	}
}

// Мои команды и история (§3.7): ушёл и вернулся — две строки, новые первыми; распущенная — не в «моих».
func TestHistory(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "hi_cap")
	tm := e.create(t, s, capID, createIn("История"))
	me := e.player(t, "hi_me")
	e.member(t, tm.ID, me, "member")
	if err := s.Leave(ctx, me, tm.ID); err != nil {
		t.Fatal(err)
	}
	e.member(t, tm.ID, me, "member")

	h, err := s.History(ctx, me, "", 0, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Items) != 2 || h.NextCursor != nil || h.Items[0].Status != "active" || h.Items[0].LeftAt != nil ||
		h.Items[1].Status != "left" || h.Items[1].LeftAt == nil || *h.Items[1].LeaveReason != "self" ||
		!h.Items[0].JoinedAt.After(h.Items[1].JoinedAt) || h.Items[0].Team.ID != tm.ID || h.Items[0].Role != "member" {
		t.Fatalf("история: %+v", h.Items)
	}
	p1, err := s.History(ctx, me, "", 1, "ru")
	if err != nil || len(p1.Items) != 1 || p1.NextCursor == nil || p1.Items[0].Status != "active" {
		t.Fatalf("страница 1: %v %+v", err, p1)
	}
	p2, err := s.History(ctx, me, *p1.NextCursor, 1, "ru")
	if err != nil || len(p2.Items) != 1 || p2.NextCursor != nil || p2.Items[0].Status != "left" {
		t.Fatalf("страница 2: %v %+v", err, p2)
	}
	_, err = s.History(ctx, me, "bad", 1, "ru")
	wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)

	mine, err := s.ListMine(ctx, me, "ru")
	if err != nil || len(mine) != 1 || mine[0].ID != tm.ID {
		t.Fatalf("мои: %v %+v", err, mine)
	}
	capMine, err := s.ListMine(ctx, capID, "ru")
	if err != nil || len(capMine) != 1 || capMine[0].CaptainConsent == nil || *capMine[0].CaptainConsent != consentV1 {
		t.Fatalf("мои капитана: %v %+v", err, capMine)
	}
	if _, err := s.Disband(ctx, capID, tm.ID, tm.Version, "История", "ru"); err != nil {
		t.Fatal(err)
	}
	if mine, err := s.ListMine(ctx, me, "ru"); err != nil || len(mine) != 0 {
		t.Fatalf("мои после роспуска: %v %+v", err, mine)
	}
	h, err = s.History(ctx, capID, "", 0, "ru")
	if err != nil || len(h.Items) != 1 || h.Items[0].Role != "captain" || *h.Items[0].LeaveReason != "team_disbanded" {
		t.Fatalf("история капитана: %v %+v", err, h.Items)
	}
}

// «Мои» и история (ревью m4): пауза входит с пометкой; команда в городе выключенной страны — не входит, как у
// ListCity и Get (404); страница истории не пустеет на невидимой команде и курсор не теряет следующую.
func TestListMineAndHistoryHidden(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	me := e.player(t, "mh_me")
	off := e.seedCity(t, teamstest.City{Code: "XC", Enabled: false})
	older := e.team(t, teamstest.Team{CaptainID: e.player(t, "mh_c1"), Name: "Альфа"})
	e.member(t, older, me, "member")
	hidden := e.team(t, teamstest.Team{CityID: off, CaptainID: e.user(t, teamstest.User{Nick: "mh_c2", CityID: off}),
		Name: "Невидимые"})
	e.member(t, hidden, me, "member")
	paused := e.team(t, teamstest.Team{CaptainID: e.player(t, "mh_c3"), Name: "Бета", Status: "paused"})
	e.member(t, paused, me, "member")

	mine, err := s.ListMine(ctx, me, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(mine); !slices.Equal(got, []string{"Альфа", "Бета"}) || mine[1].Status != "paused" ||
		mine[1].PauseReason == nil {
		t.Fatalf("мои: %v %+v", got, mine)
	}
	var seen []uuid.UUID
	cursor := ""
	for range 5 {
		p, err := s.History(ctx, me, cursor, 1, "ru")
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Items) != 1 {
			t.Fatalf("страница истории из %d строк (курсор %q)", len(p.Items), cursor)
		}
		seen = append(seen, p.Items[0].Team.ID)
		if p.NextCursor == nil {
			break
		}
		cursor = *p.NextCursor
	}
	if !slices.Equal(seen, []uuid.UUID{paused, older}) {
		t.Fatalf("история по страницам: %v, ждали %v", seen, []uuid.UUID{paused, older})
	}
}
