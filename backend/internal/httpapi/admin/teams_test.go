package admin_test

import (
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/teams"
	teamsadmin "wf/backend/internal/teams/admin"
)

// Ручки teams части 1 через конвейер admin-api (план teams 1, Task 10) на настоящем сервисе под ролью admin: права
// конвейера и скоуп сценария по ролям, ответы по контракту (e.v), идемпотентность решения. Сценарии подробно —
// internal/teams (admin_test.go); teamstest отсюда недоступен (archtest), посев — SQL.

// liveTeams — собранный хендлер teams на настоящем сервисе (TestNoStubOperations, тест прав, тесты ниже).
func liveTeams(pool *pgxpool.Pool, clk clock.Clock) *teamsadmin.Handler {
	return teamsadmin.New(teams.NewAdmin(teams.AdminDeps{DB: pool, Clock: clk, Geo: geo.New(pool),
		StaffLinks: staffLinksTx{}}))
}

// seedTeam — команда города city (активный капитан — игрок nick этого города, описание с ПД) и id капитана.
func (e *staffEnv) seedTeam(name, nick string, city uuid.UUID) (team, captain uuid.UUID) {
	e.t.Helper()
	captain = e.player(nick)
	e.exec(`UPDATE users SET city_id = $2 WHERE id = $1`, captain, city)
	team = uuid.New()
	slug := "t-" + team.String()[24:]
	e.exec(`INSERT INTO teams (id, city_id, name, display_name, slug, captain_id, primary_format, roster_limit,
		description, status, version, created_at, updated_at)
		VALUES ($1, $2, $3, $3, $4, $5, '7x7', 10, 'Звоните 89991234567', 'active', 1, now(), now())`,
		team, city, name, slug, captain)
	e.exec(`INSERT INTO team_slug_history (slug, team_id, created_at) VALUES ($1, $2, now())`, slug, team)
	e.exec(`INSERT INTO team_members (id, team_id, user_id, status, joined_at, created_at, updated_at)
		VALUES ($1, $2, $3, 'active', now(), now(), now())`, uuid.New(), team, captain)
	return team, captain
}

func (e *staffEnv) teamVersion(team uuid.UUID) string {
	e.t.Helper()
	return strconv.Itoa(e.count(`SELECT version::int FROM teams WHERE id = $1`, team))
}

// TestTeamsAdminPermissions — владелец, админ, модератор своего и чужого города, поддержка × таблица, карточка,
// очистка описания: модератор чужого города — 404 (команды в таблице нет), поддержка читает, решение — 403 конвейера.
func TestTeamsAdminPermissions(t *testing.T) {
	t.Parallel()
	e := newIdentityStaffEnv(t)
	own, foreign := e.city("tm-own"), e.city("tm-foreign")
	team, _ := e.seedTeam("Права", "tm_cap", own)
	const ok, nf, forbidden = http.StatusOK, http.StatusNotFound, http.StatusForbidden
	subjects := []struct {
		name              string
		m                 member
		rows, card, clear int
	}{
		{"owner", e.owners(1)[0], 1, ok, ok},
		{"admin", e.firstLogin("admin.tm@wf.example", string(perm.Admin)), 1, ok, ok},
		{"moderator-own", e.firstLoginModerator("mod.own.tm@wf.example", own), 1, ok, ok},
		{"moderator-foreign", e.firstLoginModerator("mod.foreign.tm@wf.example", foreign), 0, nf, nf},
		{"support", e.firstLogin("support.tm@wf.example", string(perm.Support)), 1, ok, forbidden},
	}
	codeOf := map[int]string{nf: teams.CodeNotFound, forbidden: httpx.CodeForbidden}
	for _, s := range subjects {
		rec := e.send(http.MethodGet, "/v1/teams", s.m.token, "", "")
		wantStatus(t, rec, ok)
		if n := strings.Count(rec.Body.String(), `"id":"`+team.String()+`"`); n != s.rows {
			t.Errorf("%s × таблица: %s, ждали строк %d", s.name, rec.Body.String(), s.rows)
		}
		for _, c := range []struct {
			op, method, path, key, body string
			want                        int
		}{
			{"card", http.MethodGet, "/v1/teams/" + team.String(), "", "", s.card},
			{"clear", http.MethodPost, "/v1/teams/" + team.String() + "/clear-description", uuid.NewString(),
				`{"reason_code":"personal_data","version":` + e.teamVersion(team) + `}`, s.clear},
		} {
			rec := e.send(c.method, c.path, s.m.token, c.key, c.body)
			if rec.Code != c.want {
				t.Errorf("%s × %s: %d %s, ждали %d", s.name, c.op, rec.Code, rec.Body.String(), c.want)
			}
			if code, ok := codeOf[c.want]; ok && !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
				t.Errorf("%s × %s: %s, ждали %s", s.name, c.op, rec.Body.String(), code)
			}
		}
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action = 'teams.description_cleared'`); n != 1 {
		t.Fatalf("записей очистки %d, ждали одну (дальше описание уже пусто)", n)
	}
}

// TestTeamsAdminCardAndArchive — карточка по контракту без возраста и даты рождения; архив под Idempotency-Key: повтор
// тем же ключом — тот же ответ без второй записи; повтор новым ключом со старой версией — 200 без записи (контракт).
func TestTeamsAdminCardAndArchive(t *testing.T) {
	t.Parallel()
	e := newIdentityStaffEnv(t)
	city := e.city("tm-card")
	team, _ := e.seedTeam("Карточка", "tm_card_cap", city)
	owner := e.owners(1)[0]

	rec := e.send(http.MethodGet, "/v1/teams/"+team.String(), owner.token, "", "")
	wantStatus(t, rec, http.StatusOK)
	body := rec.Body.String()
	if strings.Contains(body, "birth") || strings.Contains(body, `"age`) || !strings.Contains(body, `"nickname":"tm_card_cap"`) ||
		rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("карточка: %s", body)
	}

	path := "/v1/teams/" + team.String() + "/archive"
	key := uuid.NewString()
	first := e.send(http.MethodPost, path, owner.token, key, `{"reason_code":"inactive","version":1}`)
	wantStatus(t, first, http.StatusOK)
	again := e.send(http.MethodPost, path, owner.token, key, `{"reason_code":"inactive","version":1}`)
	if again.Code != http.StatusOK || !sameJSON(t, again, first) {
		t.Fatalf("повтор ключа: %d %s", again.Code, again.Body.String())
	}
	late := e.send(http.MethodPost, path, owner.token, uuid.NewString(), `{"reason_code":"inactive","version":1}`)
	if late.Code != http.StatusOK || !strings.Contains(late.Body.String(), `"archive_reason":"moderator"`) {
		t.Fatalf("архив архивной: %d %s", late.Code, late.Body.String())
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action = 'teams.archived' AND object_id = $1`, team); n != 1 {
		t.Fatalf("записей архива %d", n)
	}
	if n := e.count(`SELECT count(*) FROM outbox WHERE event_type = 'teams.disbanded' AND aggregate_id = $1`, team); n != 1 {
		t.Fatalf("событий disbanded %d", n)
	}
}
