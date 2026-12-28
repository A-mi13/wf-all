//go:build !wf_e2e

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/cmd/internal/workerhost"
	"wf/backend/internal/geo"
	"wf/backend/internal/httpapi/public"
	"wf/backend/internal/identity"
	identityadmin "wf/backend/internal/identity/admin"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Ручки части 2 (капитанство, «капитан пропал», пауза, смена города) через весь конвейер public на сборке процесса
// (план teams 2, Task 9): newTeams с intx на прод-портах captainChecks, ответ changeMyCity — ручка getMe identity.

// captaincyOps — 10 операций части 2 (спека teams §6.2).
var captaincyOps = []string{"startCaptaincyTransfer", "cancelCaptaincyTransfer", "acceptCaptaincyTransfer",
	"declineCaptaincyTransfer", "getTeamCaptaincy", "claimTeamCaptaincy", "withdrawTeamCaptaincyClaim", "resumeTeam",
	"previewCityChange", "changeMyCity"}

// problemBody — поля Problem, которые сверяют тесты части 2.
type problemBody struct {
	Code        string   `json:"code"`
	Reasons     []string `json:"reasons"`
	AvailableAt string   `json:"available_at"`
	Errors      []struct {
		Field string `json:"field"`
		Code  string `json:"code"`
	} `json:"errors"`
}

// opSeen — исходы операций, которые тест получил на настоящем сервисе: «ok» и коды ошибок.
type opSeen map[string]map[string]bool

func (s opSeen) mark(op, outcome string) {
	if s[op] == nil {
		s[op] = map[string]bool{}
	}
	s[op][outcome] = true
}

// ok — успех операции op со статусом status, private no-store; тело.
func (s opSeen) ok(t *testing.T, op string, rec *httptest.ResponseRecorder, status int) map[string]any {
	t.Helper()
	m := pitchesOK(t, op, rec, status)
	s.mark(op, "ok")
	return m
}

// fail — отказ операции op: статус, код и правило поля («поле правило»; "" — не сверять).
func (s opSeen) fail(t *testing.T, op string, rec *httptest.ResponseRecorder, status int, code, field string) problemBody {
	t.Helper()
	var p problemBody
	_ = json.Unmarshal(rec.Body.Bytes(), &p)
	if rec.Code != status || p.Code != code {
		t.Fatalf("%s: ждали %d %s, получили %d %s", op, status, code, rec.Code, rec.Body.String())
	}
	if field != "" && (len(p.Errors) != 1 || p.Errors[0].Field+" "+p.Errors[0].Code != field) {
		t.Fatalf("%s: поля %+v, ждали «%s»", op, p.Errors, field)
	}
	s.mark(op, code)
	return p
}

func (e *teamsEnv) member(t *testing.T, team, user uuid.UUID, role string) {
	t.Helper()
	if _, err := teamstest.SeedMember(context.Background(), e.owner, team, user, role); err != nil {
		t.Fatal(err)
	}
}

func (e *teamsEnv) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.owner.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// secondCity — ещё один город включённой страны.
func (e *teamsEnv) secondCity(t *testing.T, code string) uuid.UUID {
	t.Helper()
	id, err := teamstest.SeedCity(context.Background(), e.owner, teamstest.City{Code: code, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *teamsEnv) livesIn(t *testing.T, user, city uuid.UUID) bool {
	t.Helper()
	return e.countWhere(t, `SELECT count(*) FROM users WHERE id = $1 AND city_id = $2`, user, city) == 1
}

// cachedSessions — загрузчик сессий сборки под кэшем, который не истекает (часы стоят): сессия, загруженная до бана или
// удаления аккаунта, жива — как в проде до 5 с после события, но без гонки со временем прогона.
func cachedSessions(o *public.Options, _ *pgxpool.Pool) {
	o.Sessions = auth.NewCachedLoader(o.Sessions, 5*time.Second, clocktest.New(time.Now().UTC()), 100)
}

func cityBody(city uuid.UUID, choices ...string) string {
	return `{"city_id":"` + city.String() + `","captaincy_choices":[` + strings.Join(choices, ",") + `]}`
}

func choice(team uuid.UUID, answer string) string {
	return `{"team_id":"` + team.String() + `","choice":"` + answer + `"}`
}

const acceptVisible = `{"captain_visibility":{"visible":true,"text_version":"2026-12-09"}}`

// Каждая из 10 операций на настоящем сервисе: успех и каждый код её x-error-codes (недостающая пара — падение в конце);
// запросы и ответы сверяются с контрактом, успех — private, no-store.
func TestTeamsCaptaincyHTTP(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	seen := opSeen{}
	const get, post, patch = http.MethodGet, http.MethodPost, http.MethodPatch
	missing := uuid.NewString()
	base := func(id uuid.UUID) string { return "/v1/teams/" + id.String() }
	transfer := func(id, verb string) string { return "/v1/captaincy-transfers/" + id + "/" + verb }
	to := func(id uuid.UUID) string { return `{"to_user_id":"` + id.String() + `"}` }

	capID, capTok := e.player(t, "ch_cap", 0, true, true)
	permitted, permittedTok := e.player(t, "ch_permit", 0, true, true)
	plain, plainTok := e.player(t, "ch_plain", 0, false, true)
	noProfile, noProfileTok := e.player(t, "ch_noprof", 0, false, false)
	rejected, rejectedTok := e.player(t, "ch_reject", 0, false, true)
	_, strangerTok := e.player(t, "ch_stranger", 0, false, true)
	team := e.seedTeam(t, teamstest.Team{CaptainID: capID, Name: "Быки"})
	for _, m := range []uuid.UUID{permitted, plain, noProfile, rejected} {
		e.member(t, team, m, "member")
	}
	goneCap, goneTok := e.player(t, "ch_gone", 0, true, true)
	gone := e.seedTeam(t, teamstest.Team{CaptainID: goneCap, Status: "archived"})

	// --- передача
	start := base(team) + "/captaincy-transfers"
	begin := func(who uuid.UUID) string {
		t.Helper()
		m := seen.ok(t, "startCaptaincyTransfer", e.do(t, post, start, to(who), capTok), http.StatusCreated)
		if str(m, "status") != "pending" || str(m, "team_id") != team.String() || str(m, "from_user_id") != capID.String() ||
			str(m, "to_user_id") != who.String() || str(m, "expires_at") == "" || m["failure_code"] != nil || m["decided_at"] != nil {
			t.Fatalf("передача: %v", m)
		}
		return str(m, "id")
	}
	cancel := func(id string) {
		t.Helper()
		if m := seen.ok(t, "cancelCaptaincyTransfer", e.do(t, post, transfer(id, "cancel"), "", capTok), 200); str(m, "status") != "cancelled" ||
			str(m, "decided_at") == "" || m["expires_at"] != nil {
			t.Fatalf("отмена: %v", m)
		}
	}
	seen.fail(t, "startCaptaincyTransfer", e.do(t, post, "/v1/teams/"+missing+"/captaincy-transfers", to(plain), capTok), 404, teams.CodeNotFound, "")
	seen.fail(t, "startCaptaincyTransfer", e.do(t, post, start, to(plain), permittedTok), 403, teams.CodeForbiddenRole, "")
	seen.fail(t, "startCaptaincyTransfer", e.do(t, post, start, to(capID), capTok), 422, httpx.CodeValidationFailed, "body.to_user_id conflict")
	seen.fail(t, "startCaptaincyTransfer", e.do(t, post, base(gone)+"/captaincy-transfers", to(plain), goneTok), 409, teams.CodeTeamNotActive, "")
	seen.fail(t, "getTeamCaptaincy", e.do(t, get, "/v1/teams/"+missing+"/captaincy", "", capTok), 404, teams.CodeNotFound, "")
	seen.fail(t, "getTeamCaptaincy", e.do(t, get, base(team)+"/captaincy", "", strangerTok), 403, teams.CodeForbiddenRole, "")
	if m := seen.ok(t, "getTeamCaptaincy", e.do(t, get, base(team)+"/captaincy", "", plainTok), 200); len(m) != 2 || m["transfer"] != nil || m["claim"] != nil {
		t.Fatalf("нет открытых — оба поля null: %v", m)
	}

	tr := begin(plain)
	seen.fail(t, "startCaptaincyTransfer", e.do(t, post, start, to(permitted), capTok), 409, teams.CodeTransferExists, "")
	seen.fail(t, "acceptCaptaincyTransfer", e.do(t, post, transfer(tr, "accept"), acceptVisible, permittedTok), 404, teams.CodeNotFound, "")
	seen.fail(t, "acceptCaptaincyTransfer", e.do(t, post, transfer(tr, "accept"), `{}`, plainTok), 422, httpx.CodeValidationFailed,
		"body.captain_visibility required")
	seen.fail(t, "acceptCaptaincyTransfer", e.do(t, post, transfer(tr, "accept"),
		`{"captain_visibility":{"visible":true,"text_version":"2026-11-01"}}`, plainTok), 422, teams.CodeConsentOutdated, "")
	// допуска нет — ждёт решения по заявке «принимает команду»; команду ведёт прежний капитан
	if m := seen.ok(t, "acceptCaptaincyTransfer", e.do(t, post, transfer(tr, "accept"), acceptVisible, plainTok), 200); str(m, "status") != "awaiting_permit" || m["expires_at"] != nil {
		t.Fatalf("принятие без допуска: %v", m)
	}
	apps := pitchesOK(t, "listMyCaptainApplications", e.do(t, get, "/v1/me/captain-applications", "", plainTok), 200)["items"].([]any)
	if len(apps) != 1 || str(apps[0].(map[string]any), "team_handover", "transfer_id") != tr ||
		str(apps[0].(map[string]any), "team_handover", "team_id") != team.String() || str(apps[0].(map[string]any), "status") != "pending" {
		t.Fatalf("заявка «принимает команду»: %v", apps)
	}
	if m := seen.ok(t, "getTeamCaptaincy", e.do(t, get, base(team)+"/captaincy", "", plainTok), 200); str(m, "transfer", "id") != tr ||
		str(m, "transfer", "status") != "awaiting_permit" {
		t.Fatalf("капитанство: %v", m)
	}
	seen.fail(t, "cancelCaptaincyTransfer", e.do(t, post, transfer(missing, "cancel"), "", capTok), 404, teams.CodeNotFound, "")
	seen.fail(t, "cancelCaptaincyTransfer", e.do(t, post, transfer(tr, "cancel"), "", permittedTok), 403, teams.CodeForbiddenRole, "")
	cancel(tr)
	seen.fail(t, "cancelCaptaincyTransfer", e.do(t, post, transfer(tr, "cancel"), "", capTok), 409, teams.CodeTransferClosed, "")
	seen.fail(t, "acceptCaptaincyTransfer", e.do(t, post, transfer(tr, "accept"), acceptVisible, plainTok), 409, teams.CodeTransferClosed, "")
	seen.fail(t, "declineCaptaincyTransfer", e.do(t, post, transfer(tr, "decline"), "", plainTok), 409, teams.CodeTransferClosed, "")

	// стать капитаном нельзя: причина прод-порта профиля — reasons; пауза после отказа модератора — available_at
	tr = begin(noProfile)
	if p := seen.fail(t, "acceptCaptaincyTransfer", e.do(t, post, transfer(tr, "accept"), acceptVisible, noProfileTok), 409,
		teams.CodeHandoverIneligible, ""); !slices.Equal(p.Reasons, []string{"profile_incomplete"}) || p.AvailableAt != "" {
		t.Fatalf("handover_ineligible: %+v, ждали reasons [profile_incomplete]", p)
	}
	cancel(tr)
	reviewed := time.Now().UTC().Add(-3 * 24 * time.Hour).Truncate(time.Second)
	e.exec(t, `INSERT INTO captain_applications (user_id, city_id, status, reviewed_at, reviewed_by_label, rejection_code,
		closed_at) VALUES ($1, $2, 'rejected', $3, 'Модератор', 'insufficient_info', $3)`, rejected, e.city, reviewed)
	tr = begin(rejected)
	if p := seen.fail(t, "acceptCaptaincyTransfer", e.do(t, post, transfer(tr, "accept"), acceptVisible, rejectedTok), 409,
		teams.CodeHandoverIneligible, ""); !sameTime(p.AvailableAt, reviewed.Add(7*24*time.Hour)) {
		t.Fatalf("handover_ineligible: %+v, ждали available_at %v", p, reviewed.Add(7*24*time.Hour))
	}
	cancel(tr)

	tr = begin(permitted)
	seen.fail(t, "declineCaptaincyTransfer", e.do(t, post, transfer(tr, "decline"), "", plainTok), 404, teams.CodeNotFound, "")
	if m := seen.ok(t, "declineCaptaincyTransfer", e.do(t, post, transfer(tr, "decline"), "", permittedTok), 200); str(m, "status") != "declined" {
		t.Fatalf("отказ: %v", m)
	}
	tr = begin(permitted)
	if m := seen.ok(t, "acceptCaptaincyTransfer", e.do(t, post, transfer(tr, "accept"), acceptVisible, permittedTok), 200); str(m, "status") != "accepted" {
		t.Fatalf("принятие с допуском: %v", m)
	}
	if m := pitchesOK(t, "getTeam", e.do(t, get, base(team), "", strangerTok), 200); str(m, "captain", "nickname") != "ch_permit" {
		t.Fatalf("новый капитан с согласием на показ: %v", m["captain"])
	}

	// --- «капитан пропал»
	lostCap, _ := e.player(t, "ch_lost", 0, true, true)
	vice, viceTok := e.player(t, "ch_vice", 0, false, true)
	rank, rankTok := e.player(t, "ch_rank", 0, false, true)
	lost := e.seedTeam(t, teamstest.Team{CaptainID: lostCap})
	e.member(t, lost, vice, "vice")
	e.member(t, lost, rank, "member")
	claims := base(lost) + "/captaincy-claims"
	const reason = `{"reason_code":"captain_unreachable"}`
	seen.fail(t, "claimTeamCaptaincy", e.do(t, post, "/v1/teams/"+missing+"/captaincy-claims", reason, viceTok), 404, teams.CodeNotFound, "")
	seen.fail(t, "claimTeamCaptaincy", e.do(t, post, claims, reason, rankTok), 403, teams.CodeForbiddenRole, "")
	seen.fail(t, "claimTeamCaptaincy", e.raw(pitchesRequest(post, claims, `{"reason_code":"captain_rude"}`, viceTok)), 400,
		httpx.CodeValidationFailed, "body.reason_code enum")
	lastSeen := time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -10)
	e.exec(t, `UPDATE users SET last_seen_on = $2::date WHERE id = $1`, lostCap, lastSeen)
	if p := seen.fail(t, "claimTeamCaptaincy", e.do(t, post, claims, reason, viceTok), 409, teams.CodeClaimNotAllowed, ""); !sameTime(p.AvailableAt, lastSeen.AddDate(0, 0, 61)) {
		t.Fatalf("claim_not_allowed: available_at %q, ждали начало суток %v", p.AvailableAt, lastSeen.AddDate(0, 0, 61))
	}
	e.exec(t, `UPDATE users SET last_seen_on = $2::date WHERE id = $1`, lostCap, lastSeen.AddDate(0, 0, -90))
	seen.fail(t, "claimTeamCaptaincy", e.do(t, post, claims, `{"reason_code":"other","captain_visibility":{"visible":true,`+
		`"text_version":"2026-11-01"}}`, viceTok), 422, teams.CodeConsentOutdated, "")
	cl := seen.ok(t, "claimTeamCaptaincy", e.do(t, post, claims, reason, viceTok), http.StatusCreated)
	if str(cl, "status") != "pending" || str(cl, "basis") != "captain_inactive" || str(cl, "reason_code") != "captain_unreachable" ||
		str(cl, "team_id") != lost.String() || cl["decided_at"] != nil {
		t.Fatalf("запрос: %v", cl)
	}
	seen.fail(t, "claimTeamCaptaincy", e.do(t, post, claims, reason, viceTok), 409, teams.CodeClaimExists, "")
	if m := seen.ok(t, "getTeamCaptaincy", e.do(t, get, base(lost)+"/captaincy", "", rankTok), 200); m["transfer"] != nil || str(m, "claim", "id") != str(cl, "id") {
		t.Fatalf("капитанство с запросом: %v", m)
	}
	withdraw := "/v1/team-captaincy-claims/" + str(cl, "id") + "/withdraw"
	seen.fail(t, "withdrawTeamCaptaincyClaim", e.do(t, post, withdraw, "", rankTok), 404, teams.CodeNotFound, "")
	if m := seen.ok(t, "withdrawTeamCaptaincyClaim", e.do(t, post, withdraw, "", viceTok), 200); str(m, "status") != "withdrawn" || str(m, "decided_at") == "" {
		t.Fatalf("отзыв: %v", m)
	}
	seen.fail(t, "withdrawTeamCaptaincyClaim", e.do(t, post, withdraw, "", viceTok), 409, teams.CodeRequestClosed, "")

	// --- снятие паузы
	awayCap, awayTok := e.player(t, "ch_away", 0, true, true)
	away := e.seedTeam(t, teamstest.Team{CaptainID: awayCap, Status: "paused", PauseReason: "captain_away"})
	seen.fail(t, "resumeTeam", e.do(t, post, "/v1/teams/"+missing+"/resume", "", awayTok), 404, teams.CodeNotFound, "")
	seen.fail(t, "resumeTeam", e.do(t, post, base(away)+"/resume", "", strangerTok), 403, teams.CodeForbiddenRole, "")
	seen.fail(t, "resumeTeam", e.do(t, post, base(gone)+"/resume", "", goneTok), 409, teams.CodeTeamNotActive, "")
	if m := seen.ok(t, "resumeTeam", e.do(t, post, base(away)+"/resume", "", awayTok), 200); str(m, "status") != "active" || m["pause_reason"] != nil {
		t.Fatalf("пауза снята: %v", m)
	}

	// --- смена города
	b := e.secondCity(t, "TN")
	preview := func(city string) string { return "/v1/me/city-change-preview?city_id=" + city }
	seen.fail(t, "previewCityChange", e.do(t, get, preview(missing), "", awayTok), 422, httpx.CodeValidationFailed, "query.city_id enum")
	m := seen.ok(t, "previewCityChange", e.do(t, get, preview(b.String()), "", awayTok), 200)
	of := m["captain_of"].([]any)
	if m["choices_required"] != true || len(of) != 1 || str(of[0].(map[string]any), "team_id") != away.String() || of[0].(map[string]any)["vice"] != nil {
		t.Fatalf("превью: %v", m)
	}
	seen.fail(t, "changeMyCity", e.do(t, patch, "/v1/me/city", cityBody(uuid.New()), awayTok), 422, httpx.CodeValidationFailed, "body.city_id enum")
	seen.fail(t, "changeMyCity", e.do(t, patch, "/v1/me/city", cityBody(b), awayTok), 409, teams.CodeCityChangeNeedsChoices, "")
	seen.fail(t, "changeMyCity", e.do(t, patch, "/v1/me/city", cityBody(b, choice(away, "transfer_to_vice")), awayTok), 409, teams.CodeChoiceUnavailable, "")
	for name, choices := range map[string][]string{
		"лишняя команда": {choice(away, "pause"), choice(lost, "pause")},
		"повтор команды": {choice(away, "pause"), choice(away, "stay_remote")},
	} {
		rec := e.do(t, patch, "/v1/me/city", cityBody(b, choices...), awayTok)
		seen.fail(t, "changeMyCity", rec, 422, httpx.CodeValidationFailed, "body.captaincy_choices conflict")
		if !e.livesIn(t, awayCap, e.city) {
			t.Fatalf("%s: город сменён при отказе", name)
		}
	}
	// ответ вне перечисления отвергает валидатор контракта — 400 по элементу, до сервиса (его 422 enum не достигается)
	seen.fail(t, "changeMyCity", e.raw(pitchesRequest(patch, "/v1/me/city", cityBody(b, choice(away, "sell")), awayTok)), 400,
		httpx.CodeValidationFailed, "body.captaincy_choices.0.choice enum")
	if m := seen.ok(t, "changeMyCity", e.do(t, patch, "/v1/me/city", cityBody(b, choice(away, "pause")), awayTok), 200); str(m, "city_id") != b.String() {
		t.Fatalf("Me: %v", m)
	}
	if m := pitchesOK(t, "getTeam", e.do(t, get, base(away), "", awayTok), 200); str(m, "status") != "paused" || str(m, "pause_reason") != "captain_away" {
		t.Fatalf("команда после ответа pause: %v %v", m["status"], m["pause_reason"])
	}

	ops, err := opCodes(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range captaincyOps {
		for _, want := range append([]string{"ok"}, ops[op]...) {
			if !seen[op][want] {
				t.Errorf("%s: исход %s не получен на настоящем сервисе", op, want)
			}
		}
		if len(ops[op]) == 0 {
			t.Errorf("%s: нет x-error-codes в контракте", op)
		}
	}
}

// sameTime — RFC 3339 got равен моменту want.
func sameTime(got string, want time.Time) bool {
	at, err := time.Parse(time.RFC3339Nano, got)
	return err == nil && at.Equal(want)
}

// changeMyCity отвечает Me с новым городом (тело — как у getMe); без ответов у капитана — 409 и город прежний, у не
// капитана пустой список — 200; повтор с тем же Idempotency-Key — тот же ответ без второй смены; аккаунт удалён при ещё
// живой сессии — 401 сценария, как у операций identity.
func TestChangeMyCityReturnsMe(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{options: cachedSessions})
	b, c := e.secondCity(t, "TN"), e.secondCity(t, "TO")
	capID, capTok := e.player(t, "me_cap", 0, true, true)
	team := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	uid, tok := e.player(t, "me_plain", 0, false, true)
	const path = "/v1/me/city"

	wantProblem(t, "капитан без ответов", e.do(t, http.MethodPatch, path, cityBody(b), capTok), 409, teams.CodeCityChangeNeedsChoices, "")
	if !e.livesIn(t, capID, e.city) {
		t.Fatal("город сменён при needs_choices")
	}
	if m := pitchesOK(t, "капитан с ответом", e.do(t, http.MethodPatch, path, cityBody(b, choice(team, "stay_remote")), capTok), 200); str(m, "city_id") != b.String() {
		t.Fatalf("Me капитана: %v", m)
	}

	key := uuid.NewString()
	first := pitchesOK(t, "не капитан", e.doKey(t, http.MethodPatch, path, cityBody(b), tok, key), 200)
	me := pitchesOK(t, "getMe", e.do(t, http.MethodGet, "/v1/me", "", tok), 200)
	if str(first, "city_id") != b.String() || str(first, "id") != uid.String() || !reflect.DeepEqual(first, me) {
		t.Fatalf("ответ — не Me с новым городом:\n%v\ngetMe:\n%v", first, me)
	}
	pitchesOK(t, "дальше в C", e.do(t, http.MethodPatch, path, cityBody(c), tok), 200)
	again := pitchesOK(t, "повтор ключа", e.doKey(t, http.MethodPatch, path, cityBody(b), tok, key), 200)
	if !reflect.DeepEqual(again, first) || !e.livesIn(t, uid, c) {
		t.Fatalf("повтор ключа: %v, город C остался: %v", again, e.livesIn(t, uid, c))
	}
	if n := e.countWhere(t, `SELECT count(*) FROM outbox WHERE event_type = $1 AND aggregate_id = $2`,
		identity.EventCityChanged, uid); n != 2 {
		t.Fatalf("событий city_changed %d, ждали 2 (B и C)", n)
	}

	e.exec(t, `UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, uid)
	rec := e.raw(pitchesRequest(http.MethodPatch, path, cityBody(b), tok))
	wantProblem(t, "удалённый аккаунт", rec, 401, httpx.CodeUnauthenticated, "")
	if rec.Header().Get("WWW-Authenticate") != "" {
		t.Fatal("401 конвейера, а не сценария — проверка вхолостую")
	}
	if !e.livesIn(t, uid, c) {
		t.Fatal("город удалённого аккаунта сменён")
	}
}

// commitCut — трассировщик пула: успешный COMMIT транзакции, вставившей ключ идемпотентности, один раз зовёт cut (nil —
// ничего). pgx коммитит запросом «commit» на соединении транзакции.
type commitCut struct {
	cut   atomic.Pointer[context.CancelFunc]
	keyed atomic.Pointer[pgx.Conn]
}

type cutSQLKey struct{}

func (c *commitCut) TraceQueryStart(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if c.cut.Load() != nil && strings.Contains(d.SQL, "INSERT INTO idempotency_keys") {
		c.keyed.Store(conn)
	}
	return context.WithValue(ctx, cutSQLKey{}, d.SQL)
}

func (c *commitCut) TraceQueryEnd(ctx context.Context, conn *pgx.Conn, d pgx.TraceQueryEndData) {
	if sql, _ := ctx.Value(cutSQLKey{}).(string); sql != "commit" || d.Err != nil || c.keyed.Load() != conn {
		return
	}
	if f := c.cut.Swap(nil); f != nil {
		(*f)()
	}
}

// Обрыв запроса сразу после коммита смены города (ревью Task 9, I1): Me читается на ctx без отмены — ответ 200 с новым
// городом, а не 500; он сохранён под ключом — повтор тем же Idempotency-Key отдаёт его, а не replay_unavailable.
func TestChangeMyCityAnswersAfterCancel(t *testing.T) {
	t.Parallel()
	tr := &commitCut{}
	e := newTeamsEnv(t, teamsOpts{tracer: tr})
	b := e.secondCity(t, "TN")
	uid, tok := e.player(t, "cut_plain", 0, false, true)
	const path = "/v1/me/city"
	key := uuid.NewString()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tr.cut.Store(&cancel)
	r := pitchesRequest(http.MethodPatch, path, cityBody(b), tok).WithContext(ctx)
	r.Header.Set("Idempotency-Key", key)
	rec := e.v.Do(t, e.h, r)
	if ctx.Err() == nil || !e.livesIn(t, uid, b) {
		t.Fatalf("шов не сработал: ctx %v, ответ %d %s", ctx.Err(), rec.Code, rec.Body.String())
	}
	first := pitchesOK(t, "обрыв после коммита", rec, 200)
	if str(first, "city_id") != b.String() || str(first, "id") != uid.String() {
		t.Fatalf("Me после обрыва: %v", first)
	}
	rec = e.doKey(t, http.MethodPatch, path, cityBody(b), tok, key)
	if again := pitchesOK(t, "повтор ключа", rec, 200); rec.Header().Get("Idempotency-Replayed") != "true" ||
		!reflect.DeepEqual(again, first) {
		t.Fatalf("повтор ключа: %v %v, ждали сохранённый %v", rec.Header(), again, first)
	}
}

// Вице в бане login считается отсутствующим (R16): рядовой член подаёт запрос — 201, сам вице (сессия ещё в кэше) — 403.
// Забаненный вице в превью смены города — available: false, в периоде удаления — vice: null (Р48).
func TestTeamsAbsentViceHTTP(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{options: cachedSessions})
	b := e.secondCity(t, "TN")
	capID, capTok := e.player(t, "av_cap", 0, true, true)
	vice, viceTok := e.player(t, "av_vice", 0, true, true)
	rank, rankTok := e.player(t, "av_rank", 0, false, true)
	team := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	e.member(t, team, vice, "vice")
	e.member(t, team, rank, "member")
	e.exec(t, `UPDATE users SET last_seen_on = current_date - 90 WHERE id = $1`, capID)
	path, body := "/v1/teams/"+team.String()+"/captaincy-claims", `{"reason_code":"team_stalled"}`

	viceIn := func() any {
		t.Helper()
		m := pitchesOK(t, "превью", e.do(t, http.MethodGet, "/v1/me/city-change-preview?city_id="+b.String(), "", capTok), 200)
		return m["captain_of"].([]any)[0].(map[string]any)["vice"]
	}
	want := map[string]any{"user_id": vice.String(), "available": true}
	if got := viceIn(); !reflect.DeepEqual(got, want) {
		t.Fatalf("вице с допуском: %v", got)
	}
	pitchesOK(t, "сессия вице в кэше", e.do(t, http.MethodGet, "/v1/me/teams", "", viceTok), 200)
	wantProblem(t, "вице на месте — рядовой", e.do(t, http.MethodPost, path, body, rankTok), 403, teams.CodeForbiddenRole, "")
	if err := teamstest.SeedRestriction(context.Background(), e.owner, vice, "login"); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE users SET status = 'banned' WHERE id = $1`, vice)
	want["available"] = false
	if got := viceIn(); !reflect.DeepEqual(got, want) {
		t.Fatalf("забаненный вице: %v", got)
	}
	wantProblem(t, "забаненный вице", e.do(t, http.MethodPost, path, body, viceTok), 403, teams.CodeForbiddenRole, "")
	if m := pitchesOK(t, "рядовой", e.do(t, http.MethodPost, path, body, rankTok), 201); str(m, "status") != "pending" {
		t.Fatalf("запрос рядового: %v", m)
	}
	e.exec(t, `UPDATE user_restrictions SET lifted_at = now() WHERE user_id = $1`, vice)
	if err := teamstest.SetStatus(context.Background(), e.owner, vice, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	if got := viceIn(); got != nil {
		t.Fatalf("вице в периоде удаления: %v, ждали null", got)
	}
}

// Повтор мутаций капитанства с тем же Idempotency-Key — сохранённый ответ, а не transfer_exists/transfer_closed.
func TestTeamsCaptaincyIdempotent(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	capID, capTok := e.player(t, "ik_cap", 0, true, true)
	uid, tok := e.player(t, "ik_to", 0, false, true)
	team := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	e.member(t, team, uid, "member")
	twice := func(path, body, tok string, status int) map[string]any {
		t.Helper()
		key := uuid.NewString()
		a := pitchesOK(t, path, e.doKey(t, http.MethodPost, path, body, tok, key), status)
		if b := pitchesOK(t, "повтор "+path, e.doKey(t, http.MethodPost, path, body, tok, key), status); !reflect.DeepEqual(a, b) {
			t.Fatalf("повтор %s:\n%v\n%v", path, a, b)
		}
		return a
	}
	tr := twice("/v1/teams/"+team.String()+"/captaincy-transfers", `{"to_user_id":"`+uid.String()+`"}`, capTok, 201)
	twice("/v1/captaincy-transfers/"+str(tr, "id")+"/accept", acceptVisible, tok, 200)
	twice("/v1/captaincy-transfers/"+str(tr, "id")+"/cancel", "", capTok, 200)
	if n := e.countWhere(t, `SELECT count(*) FROM captain_applications WHERE user_id = $1`, uid); n != 1 {
		t.Fatalf("заявок %d, ждали одну", n)
	}
}

// noLinks — у сотрудника нет связанной учётки игрока (версия учётки — 0, как у снимка сессии теста).
type noLinks struct{}

func (noLinks) LinkedUser(context.Context, pgx.Tx, uuid.UUID) (uuid.UUID, int64, error) {
	return uuid.Nil, 0, nil
}

// rolePool — пул под ролью role на базе теста.
func (e *teamsEnv) rolePool(t *testing.T, role string) *pgxpool.Pool {
	t.Helper()
	p, err := pgxpool.New(context.Background(), asRole(t, e.owner, role))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// approveApplication — модератор одобряет заявку: ручка identity/admin под ролью admin с портами captainChecks. Тип
// запроса — oapi админки: его имя cmd/api не пишет (depguard), значение берётся из сигнатуры ручки.
func (e *teamsEnv) approveApplication(t *testing.T, app uuid.UUID) {
	t.Helper()
	pool, log := e.rolePool(t, "admin"), slog.New(slog.DiscardHandler)
	ins, err := river.NewClient(riverpgxv5.New(pool), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	h, err := identityadmin.New(identity.New(pool), identityadmin.Deps{Pool: pool, Clock: clock.System, River: ins,
		Geo: geo.New(pool), CaptainChecks: captainChecks(), StaffLinks: noLinks{}, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	req := requestOf(h.ApproveCaptainApplication)
	req.ApplicationId = app
	ctx := auth.WithStaff(context.Background(), &auth.Staff{StaffID: uuid.New(), SessionID: uuid.New(), Role: string(perm.Owner),
		Stage: auth.StageActive, Grants: perm.Grants(perm.Owner), Label: "Ольга В."})
	if _, err := h.ApproveCaptainApplication(ctx, req); err != nil {
		t.Fatalf("одобрение заявки: %v", err)
	}
}

// requestOf — пустой запрос strict-ручки op.
func requestOf[Req, Resp any](func(context.Context, Req) (Resp, error)) Req {
	var r Req
	return r
}

// deliver — доставка последнего события typ игрока user всем подписчикам воркера (реестр workerhost) под ролью worker.
func (e *teamsEnv) deliver(t *testing.T, typ string, user uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	var ev events.Envelope
	if err := e.owner.QueryRow(ctx, `SELECT id, event_type, schema_version, aggregate_type, aggregate_id,
		aggregate_version, occurred_at, payload FROM outbox WHERE event_type = $1 AND payload->>'user_id' = $2
		ORDER BY id DESC LIMIT 1`, typ, user.String()).Scan(&ev.ID, &ev.Type, &ev.SchemaVersion, &ev.AggregateType,
		&ev.AggregateID, &ev.AggregateVersion, &ev.OccurredAt, &ev.Payload); err != nil {
		t.Fatalf("событие %s: %v", typ, err)
	}
	pool, log := e.rolePool(t, "worker"), slog.New(slog.DiscardHandler)
	ins, err := river.NewClient(riverpgxv5.New(pool), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	reg, err := workerhost.Subscriptions(log, ins)
	if err != nil {
		t.Fatal(err)
	}
	subs := reg.For(typ)
	if len(subs) == 0 {
		t.Fatalf("на %s никто не подписан", typ)
	}
	for _, s := range subs {
		if err := db.InTx(ctx, pool, func(ctx context.Context, tx pgx.Tx) error { return s.Handle(ctx, tx, ev) }); err != nil {
			t.Fatalf("%s ← %s: %v", s.Subscriber, typ, err)
		}
	}
}

// Передача без допуска целиком: принятие → заявка «принимает команду» → модератор одобряет (admin-ручка identity, роль
// admin, прод-порты) → доставка captain_permit_granted подписчикам воркера → getTeam показывает нового капитана.
func TestTeamsCaptaincyFullFlow(t *testing.T) {
	t.Parallel()
	e := newTeamsEnv(t, teamsOpts{})
	capID, capTok := e.player(t, "ff_cap", 0, true, true)
	uid, tok := e.player(t, "ff_next", 0, false, true)
	_, strangerTok := e.player(t, "ff_str", 0, false, true)
	team := e.seedTeam(t, teamstest.Team{CaptainID: capID})
	e.member(t, team, uid, "member")
	base := "/v1/teams/" + team.String()

	tr := pitchesOK(t, "передача", e.do(t, http.MethodPost, base+"/captaincy-transfers", `{"to_user_id":"`+uid.String()+`"}`, capTok), 201)
	pitchesOK(t, "принятие", e.do(t, http.MethodPost, "/v1/captaincy-transfers/"+str(tr, "id")+"/accept", acceptVisible, tok), 200)
	if m := pitchesOK(t, "getTeam до решения", e.do(t, http.MethodGet, base, "", capTok), 200); str(m, "my_role") != "captain" {
		t.Fatalf("до решения команду ведёт прежний капитан: %v", m["my_role"])
	}
	apps := pitchesOK(t, "заявки", e.do(t, http.MethodGet, "/v1/me/captain-applications", "", tok), 200)["items"].([]any)
	e.approveApplication(t, uuid.MustParse(str(apps[0].(map[string]any), "id")))
	e.deliver(t, identity.EventCaptainPermitGranted, uid)

	if m := pitchesOK(t, "getTeam посторонним", e.do(t, http.MethodGet, base, "", strangerTok), 200); str(m, "captain", "nickname") != "ff_next" ||
		str(m, "status") != "active" {
		t.Fatalf("новый капитан: %v, статус %v", m["captain"], m["status"])
	}
	if m := pitchesOK(t, "getTeam новым капитаном", e.do(t, http.MethodGet, base, "", tok), 200); str(m, "my_role") != "captain" {
		t.Fatalf("роль нового капитана: %v", m["my_role"])
	}
	if m := pitchesOK(t, "капитанство", e.do(t, http.MethodGet, base+"/captaincy", "", capTok), 200); m["transfer"] != nil {
		t.Fatalf("открытая передача после завершения: %v", m)
	}
}
