package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/teams"
)

// Запросы «капитан пропал» через конвейер admin-api на настоящем сервисе под ролью admin (план teams 2, Task 9); права
// конвейера по всем ролям — TestPermissionsAllOperations, сценарии подробно — internal/teams/internal/app.

// seedClaim — открытый запрос капитанства члена команды nick; id запроса и заявителя.
func (e *staffEnv) seedClaim(team uuid.UUID, nick string) (claim, claimant uuid.UUID) {
	e.t.Helper()
	claimant, claim = e.player(nick), uuid.New()
	e.exec(`INSERT INTO team_members (id, team_id, user_id, status, joined_at, created_at, updated_at)
		VALUES ($1, $2, $3, 'active', now(), now(), now())`, uuid.New(), team, claimant)
	e.exec(`INSERT INTO team_captaincy_claims (id, team_id, claimant_id, basis, reason_code, status, created_at)
		VALUES ($1, $2, $3, 'captain_inactive', 'captain_unreachable', 'pending', now())`, claim, team, claimant)
	return claim, claimant
}

// Три операции: список (город, команда, статус, скоуп модератора — чужое не ошибка, а пустая страница), одобрение и
// отказ (повтор ключа — тот же ответ), каждый код x-error-codes решений; день активности капитана в ответ не попадает.
func TestAdminClaimsHTTP(t *testing.T) {
	t.Parallel()
	e := newIdentityStaffEnv(t)
	own, foreign := e.city("cl-own"), e.city("cl-foreign")
	owner := e.owners(1)[0]
	modOwn := e.firstLoginModerator("mod.own.cl@wf.example", own)
	modForeign := e.firstLoginModerator("mod.foreign.cl@wf.example", foreign)
	support := e.firstLogin("support.cl@wf.example", string(perm.Support))
	t1, _ := e.seedTeam("Быки", "cl_cap1", own)
	t2, _ := e.seedTeam("Волки", "cl_cap2", own)
	t3, _ := e.seedTeam("Рыси", "cl_cap3", foreign)
	c1, who1 := e.seedClaim(t1, "cl_who1")
	c2, _ := e.seedClaim(t2, "cl_who2")
	c3, _ := e.seedClaim(t3, "cl_who3")

	list := func(m member, query string) []string {
		t.Helper()
		rec := e.send(http.MethodGet, "/v1/captaincy-claims"+query, m.token, "", "")
		wantStatus(t, rec, http.StatusOK)
		if rec.Header().Get("Cache-Control") != "private, no-store" || strings.Contains(rec.Body.String(), "active_on") {
			t.Fatalf("список: %v %s", rec.Header(), rec.Body.String())
		}
		var page struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		ids := make([]string, 0, len(page.Items))
		for _, it := range page.Items {
			ids = append(ids, it.ID)
		}
		slices.Sort(ids)
		return ids
	}
	ids := func(in ...uuid.UUID) []string {
		out := make([]string, 0, len(in))
		for _, id := range in {
			out = append(out, id.String())
		}
		slices.Sort(out)
		return out
	}
	for name, c := range map[string]struct {
		m     member
		query string
		want  []string
	}{
		"владелец — все открытые":           {owner, "", ids(c1, c2, c3)},
		"поддержка читает":                  {support, "", ids(c1, c2, c3)},
		"модератор — свой город":            {modOwn, "", ids(c1, c2)},
		"фильтр команды":                    {owner, "?team_id=" + t2.String(), ids(c2)},
		"фильтр команды чужого города":      {modOwn, "?team_id=" + t3.String(), ids()},
		"фильтр города":                     {owner, "?city_id=" + foreign.String(), ids(c3)},
		"фильтр чужого города у модератора": {modOwn, "?city_id=" + foreign.String(), ids()},
		"одобренных нет":                    {owner, "?status=approved", ids()},
	} {
		if got := list(c.m, c.query); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, ждали %v", name, got, c.want)
		}
	}
	bad := e.send(http.MethodGet, "/v1/captaincy-claims?cursor=garbage", owner.token, "", "")
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), `"field":"query.cursor"`) {
		t.Fatalf("негодный курсор: %d %s", bad.Code, bad.Body.String())
	}

	path := func(claim uuid.UUID, verb string) string {
		return "/v1/captaincy-claims/" + claim.String() + "/" + verb
	}
	const reject = `{"reason_code":"captain_active"}`
	fail := func(what string, m member, p, body string, status int, code string) {
		t.Helper()
		rec := e.send(http.MethodPost, p, m.token, uuid.NewString(), body)
		if rec.Code != status || !strings.Contains(rec.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("%s: %d %s, ждали %d %s", what, rec.Code, rec.Body.String(), status, code)
		}
	}
	for verb, body := range map[string]string{"approve": "", "reject": reject} {
		fail(verb+": нет запроса", owner, path(uuid.New(), verb), body, 404, teams.CodeNotFound)
		fail(verb+": чужой город", modForeign, path(c1, verb), body, 404, teams.CodeNotFound)
		fail(verb+": поддержка", support, path(c1, verb), body, 403, httpx.CodeForbidden)
	}
	// связанная учётка модератора — член команды (U5)
	e.exec(`INSERT INTO staff_player_links (staff_id, user_id, created_by, created_at) VALUES ($1, $2, $3, now())`,
		modOwn.id, who1, owner.id)
	fail("одобрение своей команды", modOwn, path(c1, "approve"), "", 409, teams.CodeSelfAction)
	fail("отказ своей команде", modOwn, path(c1, "reject"), reject, 409, teams.CodeSelfAction)

	// код отказа вне перечисления — 400 body.reason_code (запрос нарушает контракт: мимо сверки теста)
	v := e.v
	e.v = nil
	rec := e.send(http.MethodPost, path(c2, "reject"), owner.token, uuid.NewString(), `{"reason_code":"rude"}`)
	e.v = v
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"field":"body.reason_code"`) {
		t.Fatalf("неверный код отказа: %d %s", rec.Code, rec.Body.String())
	}

	decide := func(p, body, status string) {
		t.Helper()
		key := uuid.NewString()
		first := e.send(http.MethodPost, p, owner.token, key, body)
		wantStatus(t, first, http.StatusOK)
		if s := first.Body.String(); !strings.Contains(s, `"status":"`+status+`"`) || strings.Contains(s, `"decided_by_label":null`) ||
			first.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: %s", p, s)
		}
		if again := e.send(http.MethodPost, p, owner.token, key, body); again.Code != http.StatusOK || !sameJSON(t, again, first) {
			t.Fatalf("повтор ключа %s: %d %s", p, again.Code, again.Body.String())
		}
	}
	decide(path(c1, "approve"), "", "approved")
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE team_id = $1 AND to_user_id = $2 AND claim_id = $3
		AND status = 'pending'`, t1, who1, c1); n != 1 {
		t.Fatalf("передач по запросу %d", n)
	}
	decide(path(c2, "reject"), reject, "rejected")
	fail("одобрение решённого", owner, path(c1, "approve"), "", 409, teams.CodeRequestClosed)
	fail("отказ по решённому", owner, path(c2, "reject"), reject, 409, teams.CodeRequestClosed)
	if got := list(owner, "?status=approved"); !slices.Equal(got, ids(c1)) {
		t.Fatalf("одобренные: %v", got)
	}
	c4, _ := e.seedClaim(t1, "cl_who4")
	fail("открытая передача есть", owner, path(c4, "approve"), "", 409, teams.CodeTransferExists)
}

// Клиент оборвал запрос (ctx отменён) сразу после коммита решения: одобрение, отказ и решение о команде (moderate — общий
// каркас очистки, переименования и архива) отвечают 200, повтор тем же ключом — сохранённый ответ, а не
// replay_unavailable (ревью Task 9, m1; тот же приём — TestImmediateActionAnswersAfterCancel).
func TestTeamsDecisionAnswersAfterCancel(t *testing.T) {
	t.Parallel()
	e := newIdentityStaffEnv(t)
	owner := e.owners(1)[0]
	city := e.city("cut-teams")
	t1, _ := e.seedTeam("Быки", "cut_cap1", city)
	t2, _ := e.seedTeam("Волки", "cut_cap2", city)
	c1, _ := e.seedClaim(t1, "cut_who1")
	c2, _ := e.seedClaim(t2, "cut_who2")
	for _, c := range []struct{ name, path, body, want string }{
		{"одобрение", "/v1/captaincy-claims/" + c1.String() + "/approve", "", `"status":"approved"`},
		{"отказ", "/v1/captaincy-claims/" + c2.String() + "/reject", `{"reason_code":"captain_active"}`, `"status":"rejected"`},
		{"архив", "/v1/teams/" + t2.String() + "/archive", `{"reason_code":"inactive","version":` + e.teamVersion(t2) + `}`,
			`"status":"archived"`},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		cut := func(context.Context) { cancel() }
		e.commits.onCommit.Store(&cut)
		key := uuid.NewString()
		rec := e.sendCtx(ctx, http.MethodPost, c.path, owner.token, key, c.body)
		e.commits.onCommit.Store(nil)
		if ctx.Err() == nil {
			t.Errorf("%s: коммита не было — шов не сработал: %d %s", c.name, rec.Code, rec.Body.String())
		}
		cancel()
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), c.want) {
			t.Errorf("%s после обрыва: %d %s", c.name, rec.Code, rec.Body.String())
			continue
		}
		if again := e.send(http.MethodPost, c.path, owner.token, key, c.body); again.Code != http.StatusOK || !replayed(again) ||
			!sameJSON(t, again, rec) {
			t.Errorf("%s, повтор ключа: %d %s", c.name, again.Code, again.Body.String())
		}
	}
}
