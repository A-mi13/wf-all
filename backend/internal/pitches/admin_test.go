package pitches_test

import (
	"context"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/page"
	"wf/backend/internal/platform/perm"
)

// Админские чтения pitches (спека §7.1–§7.2, §7.4, §3.5.1–§3.5.2; план Task 8) под ролью admin: очередь, поиск,
// карточка, предложение, жалобы на фото.

// noLinks — связи «сотрудник → игрок» нет ни у кого (чтениям связь не нужна).
type noLinks struct{}

func (noLinks) LinkedUser(context.Context, pgx.Tx, uuid.UUID) (uuid.UUID, int64, error) {
	return uuid.Nil, 0, nil
}

type adminOpt func(*pitches.AdminDeps)

func adminWithoutStorage() adminOpt {
	return func(d *pitches.AdminDeps) { d.Media = noStorage{d.Media} }
}

// admin — админский сервис на пуле env (роль admin — newEnvAs(t, "admin")).
func (e *env) admin(opts ...adminOpt) pitches.AdminService {
	d := pitches.AdminDeps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), Media: e.media, MediaTx: e.mediaTx,
		StaffLinks: noLinks{}}
	for _, o := range opts {
		o(&d)
	}
	return pitches.NewAdmin(d)
}

// staffAs — сотрудник роли role в активной сессии (права — perm.Grants), модератор — с городами cities.
func staffAs(role perm.Role, cities ...uuid.UUID) *auth.Staff {
	return &auth.Staff{StaffID: uuid.New(), SessionID: uuid.New(), Role: string(role), CityIDs: cities,
		Stage: auth.StageActive, Grants: perm.Grants(role), Label: "Сотрудник " + string(role)}
}

// reviewed — фото отмечено просмотренным.
func (e *env) reviewed(t *testing.T, photoID uuid.UUID) {
	t.Helper()
	e.exec(t, `UPDATE pitch_photos SET reviewed_at = now(), reviewed_by_staff_id = gen_random_uuid(),
		reviewed_by_label = 'Модератор' WHERE object_id = $1`, photoID)
}

// report — открытая жалоба игрока by на фото в момент at.
func (e *env) report(t *testing.T, photoID, by uuid.UUID, reason, comment string, at time.Time) {
	t.Helper()
	var c any
	if comment != "" {
		c = comment
	}
	e.exec(t, `INSERT INTO pitch_photo_reports (id, object_id, reporter_id, reason_code, comment, created_at)
		VALUES (gen_random_uuid(), $1, $2, $3, $4, $5)`, photoID, by, reason, c, at)
}

// proposal — открытое предложение игрока by к полю с changes (JSON) в момент at; id.
func (e *env) proposal(t *testing.T, pitchID, by uuid.UUID, changes string, at time.Time) uuid.UUID {
	t.Helper()
	pid := uuid.Must(uuid.NewV7())
	e.exec(t, `INSERT INTO pitch_edit_proposals (id, pitch_id, proposed_by, changes, status, version, created_at,
		updated_at) VALUES ($1, $2, $3, $4::jsonb, 'pending', 1, $5, $5)`, pid, pitchID, by, changes, at)
	return pid
}

// projectNorth — точка в m метрах строго к северу от p (ST_Project по сфероиду, как в базе; ревью плана m1).
func (e *env) projectNorth(t *testing.T, p domain.Point, m float64) domain.Point {
	t.Helper()
	var out domain.Point
	if err := e.owner.QueryRow(context.Background(), `SELECT ST_Y(g::geometry), ST_X(g::geometry)
		FROM (SELECT ST_Project(ST_MakePoint($2::float8, $1::float8)::geography, $3::float8, 0::float8) AS g) s`, p.Lat, p.Lon, m).
		Scan(&out.Lat, &out.Lon); err != nil {
		t.Fatal(err)
	}
	return out
}

// queueAll — все страницы очереди с размером limit.
func queueAll(t *testing.T, svc pitches.AdminService, st *auth.Staff, f pitches.QueueFilter, limit int) []pitches.QueueItem {
	t.Helper()
	var out []pitches.QueueItem
	f.Limit = limit
	for range 20 {
		pg, err := svc.Queue(context.Background(), st, f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, pg.Items...)
		if pg.NextCursor == nil {
			return out
		}
		f.Cursor = *pg.NextCursor
	}
	t.Fatal("очередь не кончилась за 20 страниц")
	return nil
}

// TestQueueKinds — по элементу каждого вида, «старые сверху», курсор: два непросмотренных фото поля — один элемент
// photos (since — старейшее живое; отклонённое и просмотренное не считаются); фото поля на проверке элемента photos не
// дают; закрытое поле с непросмотренным фото — элемент photos (r1-m4); жалобы двух игроков на одно фото — один элемент
// с report_count 2.
func TestQueueKinds(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	author := e.captain(t, "qk_author")
	r1, r2 := e.player(t, "qk_rep1"), e.player(t, "qk_rep2")
	h := func(n int) time.Time { return testNow.Add(-time.Duration(n) * time.Hour) }
	pNew := e.pitch(t, pitchestest.Pitch{By: author.UserID, Name: "Новое поле", CreatedAt: h(10)})
	e.photo(t, pNew, author.UserID, media.StateReady, h(6)) // поле на проверке — без элемента photos
	pPub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Name: "Опубликованное", Status: "published",
		CreatedAt: h(20), Lat: center.Lat + 0.1, Lon: center.Lon})
	e.photo(t, pPub, author.UserID, media.StateRejected, h(9)) // отклонённое — не живое
	ph1 := e.photo(t, pPub, author.UserID, media.StateReady, h(8))
	ph2 := e.photo(t, pPub, author.UserID, media.StateReady, h(7))
	rep := e.photo(t, pPub, author.UserID, media.StateReady, h(15))
	e.reviewed(t, rep)
	e.report(t, rep, r1.UserID, "people", "", h(3))
	e.report(t, rep, r2.UserID, "offensive", "", h(2))
	edit := e.proposal(t, pPub, r1.UserID, `{"note": "Вход с парка"}`, h(5))
	pClosed := e.pitch(t, pitchestest.Pitch{By: author.UserID, Name: "Закрытое", Status: "closed", CreatedAt: h(30),
		Lat: center.Lat + 0.2, Lon: center.Lon})
	phc := e.photo(t, pClosed, author.UserID, media.StateReady, h(4))

	items := queueAll(t, e.admin(), staffAs(perm.Owner), pitches.QueueFilter{}, 2)
	type key struct {
		kind  string
		pitch uuid.UUID
		since time.Time
	}
	got := make([]key, 0, len(items))
	for _, it := range items {
		got = append(got, key{it.Kind, it.Pitch.ID, it.Since})
	}
	want := []key{{pitches.KindNew, pNew, h(10)}, {pitches.KindPhotos, pPub, h(8)}, {pitches.KindEdit, pPub, h(5)},
		{pitches.KindPhotos, pClosed, h(4)}, {pitches.KindPhotoReport, pPub, h(3)}}
	if !slices.Equal(got, want) {
		t.Fatalf("очередь:\n%v\nждали:\n%v", got, want)
	}
	if it := items[0]; it.Author == nil || it.Author.UserID != author.UserID || it.Author.Nickname == nil ||
		*it.Author.Nickname != "qk_author" || it.Pitch.Name != "Новое поле" || it.Pitch.CityName == "" {
		t.Fatalf("элемент new: %+v", it)
	}
	if it := items[1]; it.Author != nil || len(it.Photos) != 2 || it.Photos[0].ID != ph1 || it.Photos[1].ID != ph2 ||
		it.Photos[0].AddedBy.UserID != author.UserID || it.Photo != nil || it.ReportCount != nil {
		t.Fatalf("элемент photos: %+v", it)
	}
	if it := items[2]; it.ProposalID == nil || *it.ProposalID != edit || it.Author == nil || it.Author.UserID != r1.UserID {
		t.Fatalf("элемент edit: %+v", it)
	}
	if it := items[3]; len(it.Photos) != 1 || it.Photos[0].ID != phc {
		t.Fatalf("элемент photos закрытого поля: %+v", it)
	}
	it := items[4]
	if it.Photo == nil || it.Photo.ID != rep || it.ReportCount == nil || *it.ReportCount != 2 ||
		!slices.Equal(it.Reasons, []pitches.QueueReason{{Code: "offensive", Count: 1}, {Code: "people", Count: 1}}) {
		t.Fatalf("элемент photo_report: %+v", it)
	}
	// вкладка — фильтр вида
	k := pitches.KindPhotos
	if got := queueAll(t, e.admin(), staffAs(perm.Owner), pitches.QueueFilter{Kind: &k}, 20); len(got) != 2 {
		t.Fatalf("вкладка photos: %d элементов", len(got))
	}
}

// TestQueueFlags — флаги §7.4 при чтении: дубль в 145 м — флаг, в 155 м — нет; 30 500 м от центра — far_from_center,
// 29 500 м — нет (точки — ST_Project строго на север, метрика флага — сфера, запас ±500 м); без живых фото — no_photo;
// без хранилища no_photo нет нигде, элементов фото нет, photos_available: false. Фильтр flag.
func TestQueueFlags(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	by := e.captain(t, "qf_author").UserID
	seed := func(name, status string, at domain.Point, photo bool) uuid.UUID {
		id := e.pitch(t, pitchestest.Pitch{By: by, Name: name, Status: status, Lat: at.Lat, Lon: at.Lon})
		if photo {
			e.photo(t, id, by, media.StateReady, testNow)
		}
		return id
	}
	p1 := e.projectNorth(t, center, 2_000)
	dup := seed("Дубль рядом", "pending", p1, true)
	seed("Основное 145", "published", e.projectNorth(t, p1, 145), false)
	p2 := e.projectNorth(t, center, 5_000)
	clean := seed("Чистое", "pending", p2, true)
	seed("Соседнее 155", "published", e.projectNorth(t, p2, 155), false)
	far := seed("Далеко", "pending", e.projectNorth(t, center, 30_500), true)
	near := seed("Не далеко", "pending", e.projectNorth(t, center, 29_500), true)
	noPhoto := seed("Без фото", "pending", e.projectNorth(t, center, 10_000), false)
	e.photo(t, noPhoto, by, media.StateRejected, testNow) // отклонённое — не живое

	flags := func(svc pitches.AdminService, f pitches.QueueFilter) (map[uuid.UUID][]string, bool) {
		pg, err := svc.Queue(context.Background(), staffAs(perm.Admin), f)
		if err != nil {
			t.Fatal(err)
		}
		out := map[uuid.UUID][]string{}
		for _, it := range pg.Items {
			if it.Kind != pitches.KindNew {
				t.Errorf("элемент %s %s в очереди", it.Kind, it.Pitch.Name)
			}
			out[it.Pitch.ID] = it.Flags
		}
		return out, pg.PhotosAvailable
	}
	got, available := flags(e.admin(), pitches.QueueFilter{Limit: 100})
	want := map[uuid.UUID][]string{dup: {pitches.FlagDuplicateNearby}, clean: {}, far: {pitches.FlagFarFromCenter},
		near: {}, noPhoto: {pitches.FlagNoPhoto}}
	if !available || len(got) != len(want) {
		t.Fatalf("очередь: %v (photos_available %v)", got, available)
	}
	for id, w := range want {
		if !slices.Equal(got[id], w) {
			t.Errorf("флаги %s: %v, ждали %v", id, got[id], w)
		}
	}
	f := pitches.FlagFarFromCenter
	if got, _ := flags(e.admin(), pitches.QueueFilter{Flag: &f}); len(got) != 1 || got[far] == nil {
		t.Fatalf("фильтр far_from_center: %v", got)
	}
	// без хранилища: no_photo не вычисляется, элементов фото нет
	got, available = flags(e.admin(adminWithoutStorage()), pitches.QueueFilter{Limit: 100})
	want[noPhoto] = []string{}
	if available {
		t.Fatal("photos_available без хранилища")
	}
	for id, w := range want {
		if !slices.Equal(got[id], w) {
			t.Errorf("без хранилища, флаги %s: %v, ждали %v", id, got[id], w)
		}
	}
	np := pitches.FlagNoPhoto
	if got, _ := flags(e.admin(adminWithoutStorage()), pitches.QueueFilter{Flag: &np}); len(got) != 0 {
		t.Fatalf("фильтр no_photo без хранилища: %v", got)
	}
}

// TestQueueScope — модератор видит очередь только своих городов (чужой city_id — пустая страница, без городов — ничего);
// админ, владелец и поддержка — все города.
func TestQueueScope(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	other := e.seedCity(t, pitchestest.City{Code: "XB", Enabled: true})
	by := e.captain(t, "qs_author").UserID
	own := e.pitch(t, pitchestest.Pitch{By: by, Name: "Своё"})
	foreign := e.pitch(t, pitchestest.Pitch{By: by, Name: "Чужое", CityID: other})
	ids := func(st *auth.Staff, f pitches.QueueFilter) []uuid.UUID {
		var out []uuid.UUID
		for _, it := range queueAll(t, e.admin(), st, f, 20) {
			out = append(out, it.Pitch.ID)
		}
		slices.SortFunc(out, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
		return out
	}
	both := []uuid.UUID{own, foreign}
	slices.SortFunc(both, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	for _, c := range []struct {
		name string
		st   *auth.Staff
		f    pitches.QueueFilter
		want []uuid.UUID
	}{
		{"модератор", staffAs(perm.Moderator, e.city), pitches.QueueFilter{}, []uuid.UUID{own}},
		{"модератор, чужой city_id", staffAs(perm.Moderator, e.city), pitches.QueueFilter{CityID: &other}, nil},
		{"модератор, свой city_id", staffAs(perm.Moderator, e.city), pitches.QueueFilter{CityID: &e.city}, []uuid.UUID{own}},
		{"модератор без городов", staffAs(perm.Moderator), pitches.QueueFilter{}, nil},
		{"владелец", staffAs(perm.Owner), pitches.QueueFilter{}, both},
		{"админ", staffAs(perm.Admin), pitches.QueueFilter{}, both},
		{"поддержка", staffAs(perm.Support), pitches.QueueFilter{}, both},
		{"поддержка, city_id", staffAs(perm.Support), pitches.QueueFilter{CityID: &other}, []uuid.UUID{foreign}},
	} {
		if got := ids(c.st, c.f); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, ждали %v", c.name, got, c.want)
		}
	}
}

// TestQueueDeletedAuthor (Review Focus 4) — автор удалён: элемент есть, author.deleted, ника нет (не «deleted-…»).
func TestQueueDeletedAuthor(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	gone := e.captain(t, "qd_gone").UserID
	pid := e.pitch(t, pitchestest.Pitch{By: gone})
	e.exec(t, `UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone)
	items := queueAll(t, e.admin(), staffAs(perm.Owner), pitches.QueueFilter{}, 20)
	if len(items) != 1 || items[0].Pitch.ID != pid || items[0].Author == nil {
		t.Fatalf("очередь: %+v", items)
	}
	if a := items[0].Author; !a.Deleted || a.Nickname != nil || a.UserID != gone {
		t.Fatalf("автор: %+v", a)
	}
	card, err := e.admin().Pitch(context.Background(), staffAs(perm.Owner), pid, "")
	if err != nil {
		t.Fatal(err)
	}
	if !card.Author.Deleted || card.Author.Nickname != nil {
		t.Fatalf("автор карточки: %+v", card.Author)
	}
}

// TestQueueSearch — q очереди: подстрока NFKC-ключа (как список города, 0031); NUL — не 500 (выбрасывается, как любой
// не-буквенный знак); пусто после нормализации — 400 по query.q; негодный курсор — 400.
func TestQueueSearch(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	by := e.captain(t, "qq_author").UserID
	arena := e.pitch(t, pitchestest.Pitch{By: by, Name: "Ⓐrena №25"})
	e.pitch(t, pitchestest.Pitch{By: by, Name: "Школа", Lat: center.Lat + 0.1, Lon: center.Lon})
	svc, st := e.admin(), staffAs(perm.Owner)
	for _, q := range []string{"arena", "AREN", "аre\x00na"} {
		pg, err := svc.Queue(context.Background(), st, pitches.QueueFilter{Q: q})
		if err != nil {
			t.Fatalf("q %q: %v", q, err)
		}
		if len(pg.Items) != 1 || pg.Items[0].Pitch.ID != arena {
			t.Fatalf("q %q: %+v", q, pg.Items)
		}
	}
	for _, q := range []string{"\x00", "!!!", "\x00 —"} {
		_, err := svc.Queue(context.Background(), st, pitches.QueueFilter{Q: q})
		if p := problem(t, err); p.Status != http.StatusBadRequest || len(p.Errors) != 1 || p.Errors[0].Field != "query.q" {
			t.Fatalf("q %q: %+v", q, p)
		}
	}
	_, err := svc.Queue(context.Background(), st, pitches.QueueFilter{Cursor: "garbage"})
	if p := problem(t, err); p.Status != http.StatusBadRequest {
		t.Fatalf("негодный курсор: %+v", p)
	}
	// курсор поиска (чужой набор) очереди не годится
	_, err = svc.Queue(context.Background(), st, pitches.QueueFilter{Cursor: page.EncodeKeyset(page.Keyset{
		Set: "pitches.search(name_normalized,id)", Values: []any{"a", arena}}, page.KindString, page.KindUUID)})
	if p := problem(t, err); p.Status != http.StatusBadRequest {
		t.Fatalf("курсор поиска: %+v", p)
	}
}

// TestSearchAdminScope — поиск полей города: модератору чужого города — пустая страница (не 403), своего — поля по
// названию с фильтром статусов и курсором; q — как у очереди.
func TestSearchAdminScope(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	by := e.captain(t, "sa_author").UserID
	b := e.pitch(t, pitchestest.Pitch{By: by, Name: "Бета", Status: "published"})
	a := e.pitch(t, pitchestest.Pitch{By: by, Name: "Альфа", Status: "published", Lat: center.Lat + 0.1, Lon: center.Lon})
	e.pitch(t, pitchestest.Pitch{By: by, Name: "Гамма", Status: "rejected", Lat: center.Lat + 0.2, Lon: center.Lon})
	svc := e.admin()
	other := e.seedCity(t, pitchestest.City{Code: "XC", Enabled: true})
	pg, err := svc.Search(context.Background(), staffAs(perm.Moderator, other),
		pitches.AdminSearch{CityID: e.city})
	if err != nil || len(pg.Items) != 0 || pg.NextCursor != nil {
		t.Fatalf("модератор чужого города: %+v %v", pg, err)
	}
	st := staffAs(perm.Moderator, e.city)
	f := pitches.AdminSearch{CityID: e.city, Statuses: []domain.Status{domain.StatusPublished}, Limit: 1}
	var got []uuid.UUID
	for range 5 {
		pg, err := svc.Search(context.Background(), st, f)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range pg.Items {
			got = append(got, it.ID)
			if it.Status != domain.StatusPublished || it.CityID != e.city || it.Version != 1 || it.Address == "" {
				t.Fatalf("элемент: %+v", it)
			}
		}
		if pg.NextCursor == nil {
			break
		}
		f.Cursor = *pg.NextCursor
	}
	if !slices.Equal(got, []uuid.UUID{a, b}) {
		t.Fatalf("поиск: %v, ждали %v", got, []uuid.UUID{a, b})
	}
	pg, err = svc.Search(context.Background(), st, pitches.AdminSearch{CityID: e.city, Q: "гам\x00ма"})
	if err != nil || len(pg.Items) != 1 || pg.Items[0].Name != "Гамма" {
		t.Fatalf("q: %+v %v", pg, err)
	}
	_, err = svc.Search(context.Background(), st, pitches.AdminSearch{CityID: e.city, Q: "\x00"})
	if p := problem(t, err); p.Status != http.StatusBadRequest || p.Errors[0].Field != "query.q" {
		t.Fatalf("пустой q: %+v", p)
	}
}

// TestGetPitchAdmin — карточка: похожие в 150 м (pending и published, кроме самого поля, с расстоянием и статусом),
// флаги, фото с отметкой просмотра и автором, открытые предложения, решение; can_merge у владельца и админа true, у
// модератора false; модератор чужого города — 404 (как нет поля).
func TestGetPitchAdmin(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	author := e.captain(t, "gp_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Name: "Карточка", Status: "published"})
	near := e.pitch(t, pitchestest.Pitch{By: author.UserID, Name: "Рядом", Lat: north(center, 80).Lat, Lon: center.Lon})
	e.pitch(t, pitchestest.Pitch{By: author.UserID, Name: "Отклонено рядом", Status: "rejected",
		Lat: north(center, 50).Lat, Lon: center.Lon})
	e.pitch(t, pitchestest.Pitch{By: author.UserID, Name: "Далеко", Lat: north(center, 400).Lat, Lon: center.Lon})
	seen := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(-2*time.Hour))
	e.reviewed(t, seen)
	fresh := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(-time.Hour))
	e.photo(t, pid, author.UserID, media.StateRejected, testNow) // не живое — нет в карточке
	prop := e.proposal(t, pid, author.UserID, `{"note": "Вход с парка"}`, testNow)
	svc := e.admin()
	for _, c := range []struct {
		st       *auth.Staff
		canMerge bool
	}{{staffAs(perm.Owner), true}, {staffAs(perm.Admin), true}, {staffAs(perm.Moderator, e.city), false},
		{staffAs(perm.Support), false}} {
		card, err := svc.Pitch(context.Background(), c.st, pid, "")
		if err != nil {
			t.Fatalf("%s: %v", c.st.Role, err)
		}
		if card.CanMerge != c.canMerge {
			t.Errorf("%s: can_merge %v", c.st.Role, card.CanMerge)
		}
		if len(card.Similar) != 1 || card.Similar[0].ID != near || card.Similar[0].Status != domain.StatusPending ||
			card.Similar[0].DistanceM != 80 || card.Similar[0].Name != "Рядом" {
			t.Fatalf("похожие: %+v", card.Similar)
		}
		if !slices.Equal(card.Flags, []string{pitches.FlagDuplicateNearby}) || !card.PhotosAvailable {
			t.Fatalf("флаги: %v", card.Flags)
		}
		if len(card.Photos) != 2 || card.Photos[0].ID != seen || card.Photos[0].ReviewedAt == nil ||
			card.Photos[1].ID != fresh || card.Photos[1].ReviewedAt != nil || *card.Photos[1].AddedBy.Nickname != "gp_author" {
			t.Fatalf("фото: %+v", card.Photos)
		}
		if len(card.OpenProposals) != 1 || card.OpenProposals[0].ID != prop {
			t.Fatalf("предложения: %+v", card.OpenProposals)
		}
		if card.Decision.ReviewedAt == nil || card.Decision.ReviewedByLabel == nil || card.Status != domain.StatusPublished ||
			card.CityName == "" || card.Version != 1 || card.UpdatedAt.IsZero() {
			t.Fatalf("карточка: %+v", card)
		}
	}
	other := e.seedCity(t, pitchestest.City{Code: "XD", Enabled: true})
	_, err := svc.Pitch(context.Background(), staffAs(perm.Moderator, other), pid, "")
	wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	_, err = svc.Pitch(context.Background(), staffAs(perm.Owner), uuid.New(), "")
	wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	// без хранилища — фото нет, no_photo не ставится
	card, err := e.admin(adminWithoutStorage()).Pitch(context.Background(), staffAs(perm.Owner), near, "")
	if err != nil || card.PhotosAvailable || len(card.Photos) != 0 || slices.Contains(card.Flags, pitches.FlagNoPhoto) {
		t.Fatalf("без хранилища: %+v %v", card, err)
	}
}

// TestProposalRows — строки предложения к текущему состоянию (§3.4 п. 3): модератор изменил поле так, что оно совпало с
// «предлагают», — строка скрыта; остальные — «сейчас · предлагают»; модератор чужого города — 404 proposal_not_found.
func TestProposalRows(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	author := e.captain(t, "pr_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Name: "Поле", Status: "published", Surface: "natural"})
	prop := e.proposal(t, pid, author.UserID, `{"surface": "artificial", "note": "Вход с парка"}`, testNow)
	svc, st := e.admin(), staffAs(perm.Moderator, e.city)
	got, err := svc.Proposal(context.Background(), st, prop)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 2 || got.Rows[0].Field != "surface" || got.Rows[0].Current != domain.SurfaceNatural ||
		got.Rows[0].Proposed != domain.SurfaceArtificial || got.Rows[1].Field != "note" || got.Rows[1].Current != nil {
		t.Fatalf("строки: %+v", got.Rows)
	}
	if got.PitchID != pid || got.CityID != e.city || got.PitchVersion != 1 || got.Status != pitches.ProposalPending ||
		got.Author.UserID != author.UserID || got.PitchName != "Поле" {
		t.Fatalf("предложение: %+v", got)
	}
	// модератор поменял покрытие на предложенное — строка surface скрыта
	e.exec(t, `UPDATE pitches SET surface = 'artificial', version = version + 1 WHERE id = $1`, pid)
	got, err = svc.Proposal(context.Background(), st, prop)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rows) != 1 || got.Rows[0].Field != "note" || got.PitchVersion != 2 {
		t.Fatalf("после правки: %+v", got)
	}
	other := e.seedCity(t, pitchestest.City{Code: "XE", Enabled: true})
	_, err = svc.Proposal(context.Background(), staffAs(perm.Moderator, other), prop)
	wantCode(t, err, http.StatusNotFound, pitches.CodeProposalNotFound)
	_, err = svc.Proposal(context.Background(), st, uuid.New())
	wantCode(t, err, http.StatusNotFound, pitches.CodeProposalNotFound)
}

// TestListPhotoReportsRights — жалобы на фото: поддержка — 403 auth.forbidden (права нет); модератор чужого города —
// 404 not_found; модератор своего — комментарии и created_at с микросекундами базы; фото не этого поля — 404
// photo_not_found.
func TestListPhotoReportsRights(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	author := e.captain(t, "lr_author")
	rep := e.player(t, "lr_rep")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	ph := e.photo(t, pid, author.UserID, media.StateReady, testNow)
	at := time.Date(2026, 12, 4, 9, 15, 42, 123456000, time.UTC)
	e.report(t, ph, rep.UserID, "people", "На фото мой ребёнок", at)
	svc := e.admin()
	_, err := svc.PhotoReports(context.Background(), staffAs(perm.Support), pid, ph)
	wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	other := e.seedCity(t, pitchestest.City{Code: "XF", Enabled: true})
	_, err = svc.PhotoReports(context.Background(), staffAs(perm.Moderator, other), pid, ph)
	wantCode(t, err, http.StatusNotFound, pitches.CodeNotFound)
	got, err := svc.PhotoReports(context.Background(), staffAs(perm.Moderator, e.city), pid, ph)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ReasonCode != "people" || got[0].Comment == nil || *got[0].Comment != "На фото мой ребёнок" ||
		!got[0].CreatedAt.Equal(at) {
		t.Fatalf("жалобы: %+v", got)
	}
	_, err = svc.PhotoReports(context.Background(), staffAs(perm.Owner), pid, uuid.New())
	wantCode(t, err, http.StatusNotFound, pitches.CodePhotoNotFound)
}

// TestAdminStageDenied — сценарий не доверяет конвейеру: сессия не active или под Reauth — 403 на каждое чтение.
func TestAdminStageDenied(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	pid := e.pitch(t, pitchestest.Pitch{By: e.captain(t, "sd_author").UserID})
	reauth := staffAs(perm.Owner)
	reauth.Reauth = true
	setup := staffAs(perm.Owner)
	setup.Stage = auth.StageSetup
	svc := e.admin()
	for _, st := range []*auth.Staff{reauth, setup} {
		_, err := svc.Queue(context.Background(), st, pitches.QueueFilter{})
		wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
		_, err = svc.Pitch(context.Background(), st, pid, "")
		wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
		_, err = svc.Search(context.Background(), st, pitches.AdminSearch{CityID: e.city})
		wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
		_, err = svc.Proposal(context.Background(), st, uuid.New())
		wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
		_, err = svc.PhotoReports(context.Background(), st, pid, uuid.New())
		wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	}
}
