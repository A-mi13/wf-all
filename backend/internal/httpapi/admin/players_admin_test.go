package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/players"
	playersadmin "wf/backend/internal/players/admin"
)

// Админка players через весь конвейер admin-api (спека players §7.1–§7.2, план Task 6): настоящие staff (сессии,
// связь «сотрудник → игрок»), сценарии players под ролью admin, ответы сверяются с контрактом (e.v).

// livePlayers — настоящий хендлер players на пуле теста (связь сотрудника — staff.LinkedPlayerTx, как в сборке).
func livePlayers(pool *pgxpool.Pool, clk clock.Clock) *playersadmin.Handler {
	return playersadmin.New(players.NewAdmin(players.AdminDeps{DB: pool, Clock: clk, StaffLinks: staffLinksTx{}}))
}

// profilePlayer — игрок города city (uuid.Nil — без города) со строкой профиля: имя, клуб и девиз заполнены.
func (e *staffEnv) profilePlayer(nick string, city uuid.UUID) uuid.UUID {
	e.t.Helper()
	uid := e.player(nick)
	if city != uuid.Nil {
		e.exec(`UPDATE users SET city_id = $2 WHERE id = $1`, uid, city)
	}
	e.exec(`INSERT INTO player_profiles (user_id, display_name, favourite_club, motto, created_at, updated_at)
		VALUES ($1, 'Имя Игрока', 'Клуб Игрока', 'Девиз Игрока', now(), now())`, uid)
	return uid
}

func nickHeaders(nick string) []string {
	return []string{"X-WF-Lookup-Nickname", nick, "X-WF-Access-Reason", accessReason}
}

func profilePath(uid uuid.UUID) string { return "/v1/players/profiles/" + uid.String() }

const clearBody = `{"fields":["motto"],"reason_code":"spam"}`

// TestPlayersAdminPermissions — владелец, админ, модератор своего и чужого города, поддержка × поиск, профиль,
// очистка: модератор чужого города — 404 (как identity), поддержка — читает, очистка — 403 конвейера (права нет);
// игрок без города — 404 всем, кому конвейер пропустил операцию.
func TestPlayersAdminPermissions(t *testing.T) {
	t.Parallel()
	e := newIdentityStaffEnv(t)
	own, foreign := e.city("pp-own"), e.city("pp-foreign")
	uid := e.profilePlayer("pp_player", own)
	noCity := e.profilePlayer("pp_nocity", uuid.Nil)
	const ok, nf, forbidden = http.StatusOK, http.StatusNotFound, http.StatusForbidden
	subjects := []struct {
		name                   string
		m                      member
		lookup, profile, clear int
	}{
		{"owner", e.owners(1)[0], ok, ok, ok},
		{"admin", e.firstLogin("admin.pp@wf.example", string(perm.Admin)), ok, ok, ok},
		{"moderator-own", e.firstLoginModerator("mod.own@wf.example", own), ok, ok, ok},
		{"moderator-foreign", e.firstLoginModerator("mod.foreign@wf.example", foreign), nf, nf, nf},
		{"support", e.firstLogin("support.pp@wf.example", string(perm.Support)), ok, ok, forbidden},
	}
	codeOf := map[int]string{nf: players.CodeNotFound, forbidden: httpx.CodeForbidden}
	for _, s := range subjects {
		for _, c := range []struct {
			op, method, path, key, body string
			hdr                         []string
			want                        int
		}{
			{"lookup", http.MethodGet, "/v1/players/lookup", "", "", nickHeaders("pp_player"), s.lookup},
			{"profile", http.MethodGet, profilePath(uid), "", "", []string{"X-WF-Access-Reason", accessReason}, s.profile},
			{"clear", http.MethodPost, profilePath(uid) + "/clear-fields", uuid.NewString(), clearBody, nil, s.clear},
			{"lookup без города", http.MethodGet, "/v1/players/lookup", "", "", nickHeaders("pp_nocity"), nf},
			{"profile без города", http.MethodGet, profilePath(noCity), "", "", []string{"X-WF-Access-Reason", accessReason}, nf},
			{"clear без города", http.MethodPost, profilePath(noCity) + "/clear-fields", uuid.NewString(), clearBody, nil,
				map[bool]int{true: forbidden, false: nf}[s.name == "support"]},
		} {
			rec := e.send(c.method, c.path, s.m.token, c.key, c.body, c.hdr...)
			if rec.Code != c.want {
				t.Errorf("%s × %s: %d %s, ждали %d", s.name, c.op, rec.Code, rec.Body.String(), c.want)
			}
			if code, ok := codeOf[c.want]; ok && !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
				t.Errorf("%s × %s: %s, ждали %s", s.name, c.op, rec.Body.String(), code)
			}
		}
	}
	if got := e.count(`SELECT count(*) FROM player_profiles WHERE user_id = $1 AND motto IS NOT NULL`, noCity); got != 1 {
		t.Fatalf("игрок без города очищен")
	}
}

// TestPlayersAdminReasonRequired — причина обязательна обеим операциям чтения: нет заголовка — 400 валидатора,
// битая кодировка — 400, короче 3 символов — 422 по header.X-WF-Access-Reason (pdheader); с причиной — запись
// журнала с этой причиной; поиск без результата — тоже запись.
func TestPlayersAdminReasonRequired(t *testing.T) {
	t.Parallel()
	e := newIdentityStaffEnv(t)
	uid := e.profilePlayer("reason_player", e.city("pp-reason"))
	owner := e.owners(1)[0]
	for _, c := range []struct {
		name, path string
		hdr        []string
		status     int
	}{
		{"профиль без причины", profilePath(uid), nil, http.StatusBadRequest},
		{"профиль битая кодировка", profilePath(uid), []string{"X-WF-Access-Reason", "%D0%"}, http.StatusBadRequest},
		{"профиль коротко", profilePath(uid), []string{"X-WF-Access-Reason", "ab"}, http.StatusUnprocessableEntity},
		{"поиск без причины", "/v1/players/lookup", []string{"X-WF-Lookup-Nickname", "reason_player"}, http.StatusBadRequest},
		{"поиск коротко", "/v1/players/lookup", []string{"X-WF-Lookup-Nickname", "reason_player", "X-WF-Access-Reason", "ab"},
			http.StatusUnprocessableEntity},
	} {
		rec := e.send(http.MethodGet, c.path, owner.token, "", "", c.hdr...)
		if rec.Code != c.status || !strings.Contains(rec.Body.String(), `"field":"header.X-WF-Access-Reason"`) {
			t.Errorf("%s: %d %s, ждали %d по header.X-WF-Access-Reason", c.name, rec.Code, rec.Body.String(), c.status)
		}
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action LIKE 'players.%'`); n != 0 {
		t.Fatalf("записей журнала до причины: %d", n)
	}
	wantStatus(t, e.send(http.MethodGet, profilePath(uid), owner.token, "", "", "X-WF-Access-Reason", accessReason), http.StatusOK)
	wantStatus(t, e.send(http.MethodGet, "/v1/players/lookup", owner.token, "", "", nickHeaders("reason_player")...), http.StatusOK)
	wantProblem(t, e.send(http.MethodGet, "/v1/players/lookup", owner.token, "", "", nickHeaders("nobody_pp")...),
		http.StatusNotFound, players.CodeNotFound)
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action IN ('players.profile_read', 'players.lookup')
		AND reason = 'обращение 4812' AND actor_staff_id = $1`, owner.id); n != 3 {
		t.Fatalf("записей с причиной %d, ждали 3 (профиль, найден, не найден)", n)
	}
}

// TestLookupByNickname — поиск через конвейер: текущий ник в другом регистре — 200 по контракту с Cache-Control
// private, no-store; ник в карантине (expires_at от now() базы) — текущий владелец; ник удалённого — 404; неверная
// кодировка заголовка — 400; 64 кириллических символа — не 422 (404: такого ника нет), 65 — 422 maxLength.
func TestLookupByNickname(t *testing.T) {
	t.Parallel()
	e := newIdentityStaffEnv(t)
	city := e.city("pp-lookup")
	uid := e.profilePlayer("look_now", city)
	gone := e.profilePlayer("look_gone", city)
	e.exec(`UPDATE users SET status = 'deleted' WHERE id = $1`, gone)
	e.exec(`INSERT INTO nickname_reservations (nickname_normalized, previous_user_id, expires_at)
		VALUES (normalize_text('look_old'), $1, now() + interval '1 day')`, uid)
	owner := e.owners(1)[0]
	for _, nick := range []string{"LOOK_NOW", "look_old"} {
		rec := e.send(http.MethodGet, "/v1/players/lookup", owner.token, "", "", nickHeaders(nick)...)
		wantStatus(t, rec, http.StatusOK)
		var got struct {
			UserID   uuid.UUID `json:"user_id"`
			Nickname string    `json:"nickname"`
			CityID   uuid.UUID `json:"city_id"`
			Status   string    `json:"status"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.UserID != uid || got.Nickname != "look_now" ||
			got.CityID != city || got.Status != "active" || rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: %v %s %q", nick, err, rec.Body.String(), rec.Header().Get("Cache-Control"))
		}
	}
	wantProblem(t, e.send(http.MethodGet, "/v1/players/lookup", owner.token, "", "", nickHeaders("look_gone")...),
		http.StatusNotFound, players.CodeNotFound)
	wantProblem(t, e.send(http.MethodGet, "/v1/players/lookup", owner.token, "", "", nickHeaders(strings.Repeat("%D0%96", 64))...),
		http.StatusNotFound, players.CodeNotFound)
	for _, c := range []struct {
		nick   string
		status int
		rule   string
	}{{"look%D0", http.StatusBadRequest, "format"}, {strings.Repeat("%D0%96", 65), http.StatusUnprocessableEntity, "maxLength"}} {
		rec := e.send(http.MethodGet, "/v1/players/lookup", owner.token, "", "", nickHeaders(c.nick)...)
		wantProblem(t, rec, c.status, httpx.CodeValidationFailed)
		if !strings.Contains(rec.Body.String(), `{"field":"header.X-WF-Lookup-Nickname","code":"`+c.rule+`"}`) {
			t.Fatalf("%s: %s", c.nick, rec.Body.String())
		}
	}
}

// TestClearFieldsIdempotent — повтор очистки с тем же Idempotency-Key после «обрыва» отдаёт сохранённый ответ: одно
// событие, одна запись журнала, версия + 1 один раз.
func TestClearFieldsIdempotent(t *testing.T) {
	t.Parallel()
	e := newIdentityStaffEnv(t)
	uid := e.profilePlayer("idem_player", e.city("pp-idem"))
	owner := e.owners(1)[0]
	key := uuid.NewString()
	first := e.send(http.MethodPost, profilePath(uid)+"/clear-fields", owner.token, key, clearBody)
	wantStatus(t, first, http.StatusOK)
	again := e.send(http.MethodPost, profilePath(uid)+"/clear-fields", owner.token, key, clearBody)
	wantStatus(t, again, http.StatusOK)
	// сохранённый ответ хранится jsonb: сравнение — по значению, не по байтам
	var a, b map[string]any
	if json.Unmarshal(first.Body.Bytes(), &a) != nil || json.Unmarshal(again.Body.Bytes(), &b) != nil ||
		!reflect.DeepEqual(a, b) || a["motto"] != nil || a["display_name"] == nil {
		t.Fatalf("повтор: %s, первый %s", again.Body.String(), first.Body.String())
	}
	ctx := context.Background()
	var events, audits int
	var version int64
	if err := e.owner.QueryRow(ctx, `SELECT (SELECT count(*) FROM outbox WHERE aggregate_id = $1),
		(SELECT count(*) FROM audit_log WHERE action = 'players.fields_cleared' AND object_id = $1),
		(SELECT version FROM player_profiles WHERE user_id = $1)`, uid).Scan(&events, &audits, &version); err != nil {
		t.Fatal(err)
	}
	if events != 1 || audits != 1 || version != 2 {
		t.Fatalf("событий %d, записей %d, версия %d — ждали 1, 1, 2", events, audits, version)
	}
}
