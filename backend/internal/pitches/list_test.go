package pitches_test

import (
	"context"
	"math"
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/httpx"
)

func idsOf(items []pitches.PitchSummary) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(items))
	for _, it := range items {
		out = append(out, it.ID)
	}
	return out
}

// Список города (спека §3.6, R2, R7): только published; фильтры kind, surface, format (хотя бы один), free; поиск по
// name_normalized (регистр, латинские двойники, ё/е); порядок (name_normalized, id) и курсор без потерь и повторов;
// обложка — первое живое фото ready.
func TestListCity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	by := e.captain(t, "list_author").UserID
	viewer := e.player(t, "list_viewer")
	s1 := e.pitch(t, pitchestest.Pitch{By: by, Status: "published", Name: "Школа №25"})
	s2 := e.pitch(t, pitchestest.Pitch{By: by, Status: "published", Name: "Школа №25", Surface: "natural",
		Kind: "covered", Formats: []string{"7x7", "11x11"}, Free: true})
	if s2.String() < s1.String() {
		s1, s2 = s2, s1 // тёзки — по id
	}
	birch := e.pitch(t, pitchestest.Pitch{By: by, Status: "published", Name: "Берёзка", Surface: "asphalt",
		Kind: "indoor", Formats: []string{"6x6"}, Price: ptr[int64](100000)})
	for _, st := range []string{"pending", "rejected", "closed"} {
		e.pitch(t, pitchestest.Pitch{By: by, Status: st, Name: "Школа №25 " + st})
	}
	e.pitch(t, pitchestest.Pitch{By: by, Status: "merged", Name: "Школа №25 слита", MergedInto: s1, Reviewed: true})
	other := e.seedCity(t, pitchestest.City{Code: "XB", Enabled: true})
	e.pitch(t, pitchestest.Pitch{CityID: other, By: by, Status: "published", Name: "Школа №25"})
	cover := e.photo(t, s1, by, media.StateReady, testNow)
	e.photo(t, s1, by, media.StateReady, testNow.Add(time.Second))
	e.photo(t, s2, by, media.StateRejected, testNow)
	e.photo(t, s2, by, media.StateProcessing, testNow.Add(time.Second))

	list := func(t *testing.T, f pitches.ListFilter) pitches.SummaryPage {
		t.Helper()
		got, err := svc.ListCity(ctx, viewer, e.city, f, "")
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	all := []uuid.UUID{birch, s1, s2}
	cases := []struct {
		name string
		f    pitches.ListFilter
		want []uuid.UUID
	}{
		{"все", pitches.ListFilter{}, all},
		{"kind", pitches.ListFilter{Kinds: []domain.Kind{domain.KindCovered}}, []uuid.UUID{s2}},
		{"surface", pitches.ListFilter{Surfaces: []domain.Surface{domain.SurfaceArtificial, domain.SurfaceAsphalt}},
			[]uuid.UUID{birch, s1}},
		{"format", pitches.ListFilter{Formats: []domain.Format{domain.Format11x11}}, []uuid.UUID{s2}},
		{"formats", pitches.ListFilter{Formats: []domain.Format{domain.Format6x6, domain.Format5x5}},
			[]uuid.UUID{birch, s1}},
		{"free", pitches.ListFilter{Free: ptr(true)}, []uuid.UUID{s2}},
		{"paid", pitches.ListFilter{Free: ptr(false)}, []uuid.UUID{birch, s1}},
		{"q регистр", pitches.ListFilter{Q: "ШКОЛА"}, []uuid.UUID{s1, s2}},
		{"q латинская o", pitches.ListFilter{Q: "шкoла"}, []uuid.UUID{s1, s2}},
		{"q с номером", pitches.ListFilter{Q: "школа №25"}, []uuid.UUID{s1, s2}},
		{"q ё/е", pitches.ListFilter{Q: "березка"}, []uuid.UUID{birch}},
		{"q е/ё", pitches.ListFilter{Q: "БЕРЁЗ"}, []uuid.UUID{birch}},
		{"q мимо", pitches.ListFilter{Q: "стадион"}, nil},
		// NUL выбрасывается до SQL (ревью T7/T8: Postgres отвергает NUL в тексте — 22021, было 500)
		{"q с NUL", pitches.ListFilter{Q: "шко\x00ла"}, []uuid.UUID{s1, s2}},
		{"limit 500", pitches.ListFilter{Limit: 500}, all},
	}
	for _, c := range cases {
		got := list(t, c.f)
		if ids := idsOf(got.Items); !slices.Equal(ids, c.want) || got.NextCursor != nil {
			t.Errorf("%s: %v next %v, ждали %v", c.name, ids, got.NextCursor, c.want)
		}
	}

	// курсор: limit=1 — каждое по разу, в порядке (name_normalized, id)
	var seen []uuid.UUID
	f := pitches.ListFilter{Limit: 1}
	for range 5 {
		got := list(t, f)
		seen = append(seen, idsOf(got.Items)...)
		if got.NextCursor == nil {
			break
		}
		f.Cursor = *got.NextCursor
	}
	if !slices.Equal(seen, all) {
		t.Fatalf("страницы по одному: %v, ждали %v", seen, all)
	}

	// обложка — первое ready; у s2 живое только processing — обложки нет
	got := list(t, pitches.ListFilter{})
	byID := map[uuid.UUID]pitches.PitchSummary{}
	for _, it := range got.Items {
		byID[it.ID] = it
	}
	if c := byID[s1].Cover; c == nil || c.ID != cover || c.State != media.StateReady {
		t.Fatalf("обложка s1 %+v", c)
	}
	if byID[s2].Cover != nil || byID[birch].Cover != nil {
		t.Fatalf("лишняя обложка: %+v %+v", byID[s2].Cover, byID[birch].Cover)
	}
	if b := byID[birch]; b.Currency == nil || *b.Currency != "RUB" || b.Rejection != nil ||
		b.Location != center || b.Status != domain.StatusPublished {
		t.Fatalf("строка списка %+v", b)
	}

	// q из одних знаков — 400 по query.q; негодный курсор — 400; город не виден — 404
	for _, q := range []string{"!!!", "\x00"} {
		_, err := svc.ListCity(ctx, viewer, e.city, pitches.ListFilter{Q: q}, "")
		p := problem(t, err)
		if p.Status != http.StatusBadRequest || p.Code != httpx.CodeValidationFailed || len(p.Errors) != 1 ||
			p.Errors[0].Field != "query.q" {
			t.Fatalf("q=%q: %+v", q, p)
		}
	}
	var err error
	_, err = svc.ListCity(ctx, viewer, e.city, pitches.ListFilter{Cursor: "мусор"}, "")
	wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)
	off := e.seedCity(t, pitchestest.City{Code: "XC", Enabled: false})
	for _, city := range []uuid.UUID{off, uuid.New()} {
		_, err = svc.ListCity(ctx, viewer, city, pitches.ListFilter{}, "")
		wantCode(t, err, http.StatusNotFound, pitches.CodeCityNotFound)
	}
}

// project — точка в d метрах от p по азимуту 45° на сфероиде (ST_Project, как у ST_DWithin по geography; ревью плана
// m1: гаверсинус домена на границе 150 м дал бы другой ответ, чем база).
func (e *env) project(t *testing.T, p domain.Point, d float64) domain.Point {
	t.Helper()
	var out domain.Point
	if err := e.owner.QueryRow(context.Background(), `SELECT ST_Y(g::geometry), ST_X(g::geometry)
		FROM (SELECT ST_Project(ST_MakePoint($2, $1)::geography, $3::float8, radians(45)) AS g) s`,
		p.Lat, p.Lon, d).Scan(&out.Lat, &out.Lon); err != nil {
		t.Fatal(err)
	}
	return out
}

// «Рядом с пином» (спека §3.2 п. 1): опубликованные и свои на проверке в 150 м, по расстоянию; чужое на проверке,
// своё отклонённое, поля другого города и дальше 150 м — нет.
func TestNearby(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	me := e.captain(t, "near_me")
	other := e.captain(t, "near_other")
	seed := func(by uuid.UUID, status string, d float64) uuid.UUID {
		at := e.project(t, center, d)
		return e.pitch(t, pitchestest.Pitch{By: by, Status: status, Lat: at.Lat, Lon: at.Lon})
	}
	in145 := seed(other.UserID, "published", 145)
	seed(other.UserID, "published", 155)
	mine := seed(me.UserID, "pending", 50)
	seed(other.UserID, "pending", 60)
	seed(me.UserID, "rejected", 10)
	elsewhere := e.seedCity(t, pitchestest.City{Code: "XB", Enabled: true})
	e.pitch(t, pitchestest.Pitch{CityID: elsewhere, By: other.UserID, Status: "published", Lat: center.Lat,
		Lon: center.Lon})

	got, err := svc.Nearby(ctx, me, e.city, center, "")
	if err != nil {
		t.Fatal(err)
	}
	ids, dist := []uuid.UUID{}, []int{}
	for _, n := range got {
		ids, dist = append(ids, n.ID), append(dist, n.DistanceM)
	}
	if !slices.Equal(ids, []uuid.UUID{mine, in145}) || !slices.Equal(dist, []int{50, 145}) {
		t.Fatalf("рядом: %v %v", ids, dist)
	}
	if got[0].Status != domain.StatusPending || got[1].Status != domain.StatusPublished {
		t.Fatalf("статусы %v %v", got[0].Status, got[1].Status)
	}
	if math.Abs(got[1].Location.Lat-center.Lat) > 0.01 {
		t.Fatalf("точка %+v", got[1].Location)
	}

	off := e.seedCity(t, pitchestest.City{Code: "XC", Enabled: false})
	_, err = svc.Nearby(ctx, me, off, center, "")
	wantCode(t, err, http.StatusNotFound, pitches.CodeCityNotFound)
}

// «Мои площадки» (спека §3.6): все статусы автора, новые сверху, курсор (created_at, id); причина отказа — у rejected.
func TestListMine(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	svc := e.svc()
	ctx := context.Background()
	me := e.captain(t, "mine_me").UserID
	other := e.captain(t, "mine_other").UserID
	comment := "Не та точка"
	target := e.pitch(t, pitchestest.Pitch{By: other, Status: "published", CreatedAt: testNow})
	var want []uuid.UUID
	for i, s := range []pitchestest.Pitch{
		{Status: "pending"}, {Status: "published"},
		{Status: "rejected", RejectCode: "wrong_location", RejectComment: &comment},
		{Status: "closed"}, {Status: "merged", MergedInto: target},
	} {
		s.By, s.CreatedAt = me, testNow.Add(time.Duration(i)*time.Minute)
		want = append([]uuid.UUID{e.pitch(t, s)}, want...)
	}
	got, err := svc.ListMine(ctx, me, "", 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if ids := idsOf(got.Items); !slices.Equal(ids, want) || got.NextCursor != nil {
		t.Fatalf("мои: %v, ждали %v", ids, want)
	}
	for _, it := range got.Items {
		if it.Status == domain.StatusRejected {
			if !reflect.DeepEqual(it.Rejection, &pitches.Rejection{Code: "wrong_location", Comment: &comment}) {
				t.Fatalf("rejection %+v", it.Rejection)
			}
		} else if it.Rejection != nil {
			t.Fatalf("%s: rejection %+v", it.Status, it.Rejection)
		}
	}
	var seen []uuid.UUID
	cursor := ""
	for range 5 {
		page, err := svc.ListMine(ctx, me, cursor, 2, "")
		if err != nil {
			t.Fatal(err)
		}
		seen = append(seen, idsOf(page.Items)...)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if !slices.Equal(seen, want) {
		t.Fatalf("страницы по два: %v, ждали %v", seen, want)
	}
	_, err = svc.ListMine(ctx, me, "мусор", 2, "")
	wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)
}
