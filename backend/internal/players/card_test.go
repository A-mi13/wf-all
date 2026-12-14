package players_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/players"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/playerstest"
)

// keys — JSON-ключи карточки (по ним сверяется набор полей, как в domain.TestProjectMatrix).
func keys(t *testing.T, v any) []string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

var (
	coreKeys = []string{"access", "city", "claimed_skill", "effective_skill", "nickname", "primary_position",
		"secondary_position", "user_id"}
	fullKeys = slices.Sorted(slices.Values(append([]string{"age_years", "display_name", "motto"}, coreKeys...)))
)

// Матрица доступа (спека §3.3, §12): смотрящий (сам, «по делу», посторонний) × состояние игрока. Скрытый
// (pending_deletion) и забаненный — 404 всем, и «по делу» тоже (порты после скрытия); «по делу» у публичного — полная
// карточка с access=related, а не публичная; нет строки — пустая карточка с ником для своих и «по делу».
func TestCardAccessMatrix(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	viewerRel := e.user(t, "captain")
	stranger := e.user(t, "stranger")
	full := playerstest.Profile{Primary: "MID", DisplayName: "Костя", Motto: "Вперёд", ShowAge: true}
	mk := func(nick string, u playerstest.User, p *playerstest.Profile) uuid.UUID {
		u.Nickname = nick
		if u.CityID == uuid.Nil {
			u.CityID = e.city
		}
		uid := e.seedUser(t, u)
		if p != nil {
			e.profile(t, uid, *p)
		}
		return uid
	}
	pub := full
	pub.Public, pub.ConsentVersion, pub.Fields = true, consentV, []string{"display_name"}
	pubEmpty := full
	pubEmpty.Public, pubEmpty.ConsentVersion = true, consentV
	who := map[string]uuid.UUID{
		"публичен":                mk("p_public", playerstest.User{}, &pub),
		"публичен без полей":      mk("p_public_empty", playerstest.User{}, &pubEmpty),
		"скрыт":                   mk("p_hidden", playerstest.User{}, &full),
		"несовершеннолетний":      mk("p_minor", playerstest.User{Birth: testNow.AddDate(-15, 0, 0)}, &pub),
		"pending_deletion":        mk("p_leaving", playerstest.User{Status: "pending_deletion"}, &pub),
		"banned":                  mk("p_banned", playerstest.User{Status: "banned"}, &pub),
		"нет строки":              mk("p_norow", playerstest.User{}, nil),
		"suspended — не скрывает": mk("p_suspended", playerstest.User{Status: "suspended"}, &pub),
	}
	var access []players.CardAccess
	for _, uid := range who {
		access = append(access, playerstest.RelatedTo(viewerRel, uid))
	}
	svc := e.svc(withAccess(access...))
	pubKeys := slices.Sorted(slices.Values(append([]string{"display_name"}, coreKeys...)))
	ownEmpty := slices.Sorted(slices.Values(append([]string{"age_years"}, coreKeys...)))
	const nf = "404"
	cases := []struct {
		player string
		self   string // access или 404
		rel    string
		other  string
		keys   map[string][]string // ключи карточки по access
	}{
		{"публичен", "own", "related", "public", map[string][]string{"public": pubKeys}},
		{"публичен без полей", "own", "related", "public", map[string][]string{"public": coreKeys}},
		{"скрыт", "own", "related", nf, nil},
		{"несовершеннолетний", "own", "related", nf, nil},
		{"pending_deletion", nf, nf, nf, nil},
		{"banned", nf, nf, nf, nil},
		{"нет строки", "own", "related", nf, map[string][]string{"own": ownEmpty, "related": coreKeys}},
		{"suspended — не скрывает", "own", "related", "public", nil},
	}
	for _, c := range cases {
		uid := who[c.player]
		for _, v := range []struct {
			name   string
			viewer uuid.UUID
			want   string
		}{{"сам", uid, c.self}, {"по делу", viewerRel, c.rel}, {"посторонний", stranger, c.other}} {
			card, err := svc.Card(ctx, v.viewer, uid, "ru")
			if v.want == nf {
				if !errors.Is(err, players.ErrNotFound) {
					t.Errorf("%s × %s: %v, ждали ErrNotFound", c.player, v.name, err)
				}
				continue
			}
			if err != nil {
				t.Errorf("%s × %s: %v", c.player, v.name, err)
				continue
			}
			want, ok := c.keys[card.Access]
			if !ok {
				want = fullKeys
				if card.Access == "public" {
					want = pubKeys
				}
			}
			if card.Access != v.want || card.UserID != uid || !reflect.DeepEqual(keys(t, card), want) {
				t.Errorf("%s × %s: access %s, ключи %v; ждали %s, %v", c.player, v.name, card.Access,
					keys(t, card), v.want, want)
			}
		}
	}
	if _, err := svc.Card(ctx, stranger, uuid.New(), "ru"); !errors.Is(err, players.ErrNotFound) {
		t.Errorf("нет игрока: %v", err)
	}
	// город карточки: id, адрес и название; без города и в выключенной стране — null
	c, err := svc.Card(ctx, stranger, who["публичен"], "ru")
	if err != nil || c.City == nil || *c.City != (domain.CityRef{ID: e.city, Slug: "xq-city", Name: "Город XQ"}) {
		t.Errorf("город: %+v, %v", c.City, err)
	}
	off := e.seedCity(t, playerstest.City{Code: "XF", Majority: 18, Enabled: false})
	for _, u := range []playerstest.User{{Nickname: "no_city"}, {Nickname: "off_city", CityID: off}} {
		uid := e.seedUser(t, u)
		e.profile(t, uid, full)
		if c, err := svc.Card(ctx, uid, uid, "ru"); err != nil || c.City != nil {
			t.Errorf("%s: город %+v, %v", u.Nickname, c.City, err)
		}
	}
	// сбой порта — ошибка (500), не 404; себя порт не спрашивают
	boom := errors.New("teams недоступен")
	broken := e.svc(withAccess(playerstest.FailingAccess(boom)))
	if _, err := broken.Card(ctx, stranger, who["публичен"], "ru"); !errors.Is(err, boom) {
		t.Errorf("порт сломан: %v", err)
	}
	if _, err := broken.Card(ctx, who["скрыт"], who["скрыт"], "ru"); err != nil {
		t.Errorf("своя карточка при сломанном порте: %v", err)
	}
}

// Уровни портов (спека teams §10.2, П10, план teams R5): порт отвечает уровнем, players берёт наибольший из портов и
// public. core — только ядро, без необязательных полей и возраста (show_age включён); core и related той же пары —
// related при любом порядке портов; core у публичного — public. Неизвестное значение и ошибка порта — сбой с именем
// порта (500), не 404 и не повышение; скрытый — 404 до портов; никто не дал уровня — 404 (AccessNone наружу не уходит).
func TestCardAccessLevels(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	viewer := e.user(t, "lvl_viewer")
	full := playerstest.Profile{Primary: "MID", DisplayName: "Костя", Motto: "Вперёд", ShowAge: true}
	pubProfile := full
	pubProfile.Public, pubProfile.ConsentVersion, pubProfile.Fields = true, consentV, []string{"display_name", "age"}
	mk := func(nick string, u playerstest.User, p playerstest.Profile) uuid.UUID {
		u.Nickname, u.CityID = nick, e.city
		uid := e.seedUser(t, u)
		e.profile(t, uid, p)
		return uid
	}
	private := mk("lvl_private", playerstest.User{}, full)
	minor := mk("lvl_minor", playerstest.User{Birth: testNow.AddDate(-15, 0, 0)}, full)
	public := mk("lvl_public", playerstest.User{}, pubProfile)
	hidden := mk("lvl_hidden", playerstest.User{Status: "pending_deletion"}, full)
	pubKeys := slices.Sorted(slices.Values(append([]string{"age_years", "display_name"}, coreKeys...)))

	ok := func(name string, svc players.Service, player uuid.UUID, wantAccess string, wantKeys []string) {
		t.Helper()
		card, err := svc.Card(ctx, viewer, player, "ru")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			return
		}
		if card.Access != wantAccess || !reflect.DeepEqual(keys(t, card), wantKeys) {
			t.Errorf("%s: access %q, ключи %v; ждали %q, %v", name, card.Access, keys(t, card), wantAccess, wantKeys)
		}
	}
	ok("core", e.svc(withAccess(playerstest.CoreTo(viewer, private))), private, players.AccessCore, coreKeys)
	ok("core несовершеннолетнего", e.svc(withAccess(playerstest.CoreTo(viewer, minor))), minor, "core", coreKeys)
	ok("core, затем related", e.svc(withAccess(playerstest.CoreTo(viewer, private),
		playerstest.RelatedTo(viewer, private))), private, players.AccessRelated, fullKeys)
	ok("related, затем core", e.svc(withAccess(playerstest.RelatedTo(viewer, private),
		playerstest.CoreTo(viewer, private))), private, "related", fullKeys)
	ok("core у публичного", e.svc(withAccess(playerstest.CoreTo(viewer, public))), public, players.AccessPublic,
		pubKeys)
	ok("без портов — публичный", e.svc(), public, "public", pubKeys)

	notFound := func(name string, svc players.Service, player uuid.UUID) {
		t.Helper()
		if _, err := svc.Card(ctx, viewer, player, "ru"); !errors.Is(err, players.ErrNotFound) {
			t.Errorf("%s: %v, ждали ErrNotFound", name, err)
		}
	}
	notFound("без портов — закрытый", e.svc(), private)
	notFound("core чужой пары", e.svc(withAccess(playerstest.CoreTo(viewer, public))), private)
	notFound("скрытый — до портов", e.svc(withAccess(playerstest.BadLevel("full"))), hidden)

	// fail-closed: значение вне AccessNone | AccessCore | AccessRelated и ошибка порта — сбой с именем порта
	boom := errors.New("teams недоступен")
	for _, c := range []struct {
		name string
		svc  players.Service
		port string
	}{
		{"BadLevel full", e.svc(withAccess(playerstest.BadLevel("full"))), "playerstest.bad_level"},
		{"BadLevel own", e.svc(withAccess(playerstest.BadLevel(players.AccessOwn))), "playerstest.bad_level"},
		{"BadLevel public", e.svc(withAccess(playerstest.BadLevel(players.AccessPublic))), "playerstest.bad_level"},
		{"Failing", e.svc(withAccess(playerstest.FailingAccess(boom))), "playerstest.failing"},
		{"related, затем Failing", e.svc(withAccess(playerstest.RelatedTo(viewer, public),
			playerstest.FailingAccess(boom))), "playerstest.failing"},
	} {
		for _, player := range []uuid.UUID{private, public} {
			_, err := c.svc.Card(ctx, viewer, player, "ru")
			if err == nil || errors.Is(err, players.ErrNotFound) || !strings.Contains(err.Error(), c.port) {
				t.Errorf("%s: %v, ждали сбой порта %s", c.name, err, c.port)
			}
		}
	}
}

// Публичная карточка по нику: текущий (любая форма записи — via_old_nickname=false), прежний в карантине — карточка
// текущего владельца с его ником и via_old_nickname=true; истёкший карантин, ник занятый другим (не публичным),
// удалённый, скрытый, несовершеннолетний, выключенный флаг — один 404.
func TestPublicCard(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	pub := playerstest.Profile{Primary: "FWD", DisplayName: "Костя", Motto: "Вперёд", ShowAge: true, Public: true,
		ConsentVersion: consentV, Fields: []string{"motto", "age"}}
	seed := func(nick string, u playerstest.User, p playerstest.Profile) uuid.UUID {
		u.Nickname = nick
		if u.CityID == uuid.Nil {
			u.CityID = e.city
		}
		uid := e.seedUser(t, u)
		e.profile(t, uid, p)
		return uid
	}
	quarantine := func(nick string, prev uuid.UUID, ttl string) {
		e.exec(t, `INSERT INTO nickname_reservations (nickname_normalized, previous_user_id, released_at, expires_at)
			VALUES (normalize_text($1), $2, now(), now() + $3::interval)`, nick, prev, ttl)
	}
	seed("tomcat", playerstest.User{}, pub)
	renamed := seed("newname", playerstest.User{}, pub)
	quarantine("OldName", renamed, "1 day")
	quarantine("expiredname", renamed, "-1 second")
	seed("taken", playerstest.User{}, playerstest.Profile{Primary: "GK"})
	quarantine("taken", renamed, "1 day")
	gone := seed("ghost", playerstest.User{}, pub)
	e.exec(t, `UPDATE users SET status = 'deleted' WHERE id = $1`, gone)
	seed("hidden", playerstest.User{}, playerstest.Profile{Primary: "GK"})
	// ник с комбинирующими знаками (деванагари) — формы identity, в users напрямую: предпроверка его не отсекает (I1)
	seed("राहुल", playerstest.User{}, pub)
	seed("kid", playerstest.User{Birth: testNow.AddDate(-15, 0, 0)}, pub)
	svc := e.svc()

	wantKeys := []string{"age_years", "city", "claimed_skill", "effective_skill", "motto", "nickname",
		"primary_position", "secondary_position", "via_old_nickname"}
	for _, c := range []struct {
		name, nick, nickname string
		via                  bool
	}{
		{"текущий", "tomcat", "tomcat", false},
		{"регистр", "TomCat", "tomcat", false},
		{"кириллица", "ТОМСАТ", "tomcat", false},
		{"старый ник", "oldname", "newname", true},
		{"старый ник в иной форме", "OLDNAME", "newname", true},
		{"деванагари", "राहुल", "राहुल", false},
	} {
		card, err := svc.PublicCard(ctx, c.nick, "ru")
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if card.Nickname != c.nickname || card.ViaOldNickname != c.via || !reflect.DeepEqual(keys(t, card), wantKeys) ||
			card.City == nil || card.AgeYears == nil {
			t.Errorf("%s: %+v, ключи %v", c.name, card, keys(t, card))
		}
	}
	for _, nick := range []string{"expiredname", "taken", "ghost", "hidden", "kid", "nobody"} {
		if _, err := svc.PublicCard(ctx, nick, "ru"); !errors.Is(err, players.ErrNotFound) {
			t.Errorf("%s: %v, ждали ErrNotFound", nick, err)
		}
	}
	e.exec(t, `UPDATE feature_flags SET enabled_globally = false WHERE key = 'players_public_profiles'`)
	if _, err := svc.PublicCard(ctx, "tomcat", "ru"); !errors.Is(err, players.ErrNotFound) {
		t.Errorf("флаг выключен: %v", err)
	}
}

// Неверная форма ника — 404 без запроса к базе: пул закрыт, и всё равно ErrNotFound, а не ошибка соединения.
func TestPublicCardBadFormNoDB(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	pool.Close()
	svc := players.New(players.Deps{DB: pool, Clock: clocktest.New(testNow), Geo: geo.New(pool)})
	bad := []string{"", strings.Repeat("я", 65), "a\x00b", "a\nb", "\xffab"}
	for _, nick := range bad {
		if _, err := svc.PublicCard(context.Background(), nick, "ru"); !errors.Is(err, players.ErrNotFound) {
			t.Errorf("%q: %v, ждали ErrNotFound", nick, err)
		}
	}
	// форма верна — запрос к закрытому пулу: ошибка, не 404 (страж проверяет не вхолостую)
	if _, err := svc.PublicCard(context.Background(), "tomcat", "ru"); err == nil || errors.Is(err, players.ErrNotFound) {
		t.Errorf("верная форма на закрытом пуле: %v", err)
	}
}
