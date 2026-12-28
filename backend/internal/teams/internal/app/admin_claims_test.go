package app

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/teamstest"
)

// Решения модератора по запросам «капитан пропал» (спека §3.12, §7.2, R17) под ролью admin; запрос и принятие
// передачи — сценарии игрока под ролью api на той же базе.

// aenv — клон под ролью admin (as): adm — сценарии сотрудника, api — сценарии игрока под ролью api (пул apiPool),
// other — второй город (XB).
type aenv struct {
	*wenv
	clock   *clocktest.Fake
	adm     *Admin
	api     *App
	apiPool *pgxpool.Pool
	other   uuid.UUID
}

// dbLinks — порт identity.StaffLinks прямым чтением staff_player_links и версии учётки (как staff.LinkedPlayerTx).
type dbLinks struct{}

func (dbLinks) LinkedUser(ctx context.Context, tx pgx.Tx, staffID uuid.UUID) (uuid.UUID, int64, error) {
	var uid *uuid.UUID
	var version int64
	if err := tx.QueryRow(ctx, `SELECT l.user_id, a.version FROM staff_accounts a
		LEFT JOIN staff_player_links l ON l.staff_id = a.id WHERE a.id = $1 FOR SHARE OF a`, staffID).Scan(&uid,
		&version); err != nil {
		return uuid.Nil, 0, err
	}
	if uid == nil {
		return uuid.Nil, version, nil
	}
	return *uid, version, nil
}

func newClaimAdminEnv(t *testing.T) *aenv {
	t.Helper()
	e := newEnvAs(t, "admin")
	clk := clocktest.New(statusNow)
	other, err := teamstest.SeedCity(context.Background(), e.owner, teamstest.City{Code: "XB", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := e.owner.Config().Copy()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE api")
		return err
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &aenv{wenv: e, clock: clk, other: other, apiPool: pool, api: apiApp(t, pool, clk, consentTest),
		adm: NewAdmin(AdminDeps{DB: e.as, Clock: clk, Geo: geo.New(e.as), StaffLinks: dbLinks{}})}
}

// apiApp — сценарии игрока на пуле роли api с identity/intx (порты условий разрешают всё) и текстом согласия consent.
func apiApp(t *testing.T, pool *pgxpool.Pool, clk *clocktest.Fake, consent ConsentText) *App {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	ins, err := river.NewClient(riverpgxv5.New(pool), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	x, err := intx.New(intx.Deps{Pool: pool, Clock: clk, Geo: geo.New(pool), River: ins, Log: log,
		CaptainChecks: []identity.CaptainCheck{allowCheck(identity.CheckProfileComplete),
			allowCheck(identity.CheckCityCaptaincy)}})
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{DB: pool, Clock: clk, Geo: geo.New(pool), Consent: consent, InviteKeys: teamstest.TestRing(t),
		Identity: x})
}

// staffOf — учётка сотрудника (версия 1) и его сессия с правами роли.
func (e *aenv) staffOf(role perm.Role, cities ...uuid.UUID) *auth.Staff {
	e.t.Helper()
	sid := uuid.New()
	e.exec(`INSERT INTO staff_accounts (id, email, display_name, created_at) VALUES ($1, $2, 'Сотрудник', now())`,
		sid, sid.String()[:8]+"@wf.example")
	return &auth.Staff{StaffID: sid, SessionID: uuid.New(), Role: string(role), CityIDs: cities, Stage: auth.StageActive,
		Grants: perm.Grants(role), Version: 1, Label: "Сотрудник " + string(role)}
}

// link — связь сотрудника с учёткой игрока (версия учётки + 1, сессия — снимок после связи).
func (e *aenv) link(st *auth.Staff, uid uuid.UUID) {
	e.t.Helper()
	e.exec(`INSERT INTO staff_player_links (staff_id, user_id, created_by, created_at) VALUES ($1, $2, $1, now())`,
		st.StaffID, uid)
	e.exec(`UPDATE staff_accounts SET version = version + 1 WHERE id = $1`, st.StaffID)
	st.Version++
}

// squadIn — команда города city на паузе captain_banned: капитан с допуском, вице vice (с допуском); id команды,
// капитана и вице.
func (e *aenv) squadIn(city uuid.UUID, prefix string) (teamID, captainID, viceID uuid.UUID) {
	e.t.Helper()
	ctx := context.Background()
	mk := func(nick string) uuid.UUID {
		uid, err := teamstest.SeedUser(ctx, e.owner, teamstest.User{Nick: nick, CityID: city})
		if err != nil {
			e.t.Fatal(err)
		}
		if err := teamstest.SeedPermit(ctx, e.owner, uid, city); err != nil {
			e.t.Fatal(err)
		}
		return uid
	}
	captainID, viceID = mk(prefix+"_cap"), mk(prefix+"_vice")
	teamID, err := teamstest.SeedTeam(ctx, e.owner, teamstest.Team{CityID: city, CaptainID: captainID,
		Status: "paused", PauseReason: domain.PauseCaptainBanned})
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := teamstest.SeedMember(ctx, e.owner, teamID, viceID, "vice"); err != nil {
		e.t.Fatal(err)
	}
	return teamID, captainID, viceID
}

// claimBy — запрос вице через сценарий игрока (api) с выбором «показывать»; id запроса.
func (e *aenv) claimBy(teamID, userID uuid.UUID) uuid.UUID {
	e.t.Helper()
	c, err := e.api.Claim(context.Background(), userID, teamID, ClaimInput{ReasonCode: "captain_unreachable",
		Visibility: visible()}, "")
	if err != nil {
		e.t.Fatalf("Claim: %v", err)
	}
	return c.ID
}

func claimIDs(p AdminClaimPage) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(p.Items))
	for _, it := range p.Items {
		out = append(out, it.ID)
	}
	return out
}

// textLeaks — строки audit_log и outbox, где встречается s (тексты и ники — никогда, Р38).
func (e *aenv) textLeaks(s string) int {
	e.t.Helper()
	return e.count(`SELECT (SELECT count(*) FROM audit_log WHERE coalesce(before::text, '') || coalesce(after::text, '')
		LIKE '%' || $1 || '%') + (SELECT count(*) FROM outbox WHERE payload::text LIKE '%' || $1 || '%')`, s)
}

// TestAdminClaimsScope — модератор видит и решает только свои города: список — его город, фильтр города или команды
// вне скоупа — пустая страница, одобрение и отказ чужого — ErrNotFound; поддержка — список всех, решения —
// ErrForbidden; владелец — всё.
func TestAdminClaimsScope(t *testing.T) {
	t.Parallel()
	e := newClaimAdminEnv(t)
	ctx := context.Background()
	ta, _, va := e.squadIn(e.city, "sa")
	tb, _, vb := e.squadIn(e.other, "sb")
	ca, cb := e.claimBy(ta, va), e.claimBy(tb, vb)
	e.exec(`UPDATE team_captaincy_claims SET created_at = $2 WHERE id = $1`, ca, statusNow.Add(-2*time.Hour))
	e.exec(`UPDATE team_captaincy_claims SET created_at = $2 WHERE id = $1`, cb, statusNow.Add(-time.Hour))
	mod := e.staffOf(perm.Moderator, e.city)
	sup := e.staffOf(perm.Support)
	own := e.staffOf(perm.Owner)

	p, err := e.adm.ListClaims(ctx, mod, AdminClaimFilter{})
	if err != nil || !slices.Equal(claimIDs(p), []uuid.UUID{ca}) || p.NextCursor != nil {
		t.Fatalf("список модератора: %v %v", claimIDs(p), err)
	}
	it := p.Items[0]
	var display string
	if err := e.owner.QueryRow(ctx, `SELECT display_name FROM teams WHERE id = $1`, ta).Scan(&display); err != nil {
		t.Fatal(err)
	}
	if it.TeamID != ta || it.TeamName != display || it.CityID != e.city || it.Claimant.UserID != va ||
		it.Claimant.Nickname != "sa_vice" || it.Claimant.Role != domain.RoleVice ||
		it.Basis != domain.ClaimBasisTeamPaused || it.ReasonCode != "captain_unreachable" || it.Status != ClaimPending ||
		it.DecidedAt != nil || it.DecidedByLabel != nil {
		t.Fatalf("строка: %+v", it)
	}
	for name, f := range map[string]AdminClaimFilter{"city": {CityID: &e.other}, "team": {TeamID: &tb},
		"team_and_own_city": {CityID: &e.city, TeamID: &tb}} {
		if p, err := e.adm.ListClaims(ctx, mod, f); err != nil || len(p.Items) != 0 {
			t.Fatalf("фильтр %s вне скоупа: %v %v", name, claimIDs(p), err)
		}
	}
	if p, err := e.adm.ListClaims(ctx, mod, AdminClaimFilter{TeamID: &ta}); err != nil ||
		!slices.Equal(claimIDs(p), []uuid.UUID{ca}) {
		t.Fatalf("фильтр своей команды: %v %v", claimIDs(p), err)
	}
	for _, st := range []*auth.Staff{sup, own} {
		if p, err := e.adm.ListClaims(ctx, st, AdminClaimFilter{}); err != nil ||
			!slices.Equal(claimIDs(p), []uuid.UUID{ca, cb}) {
			t.Fatalf("список %s: %v %v", st.Role, claimIDs(p), err)
		}
	}
	if p, err := e.adm.ListClaims(ctx, own, AdminClaimFilter{TeamID: &tb}); err != nil ||
		!slices.Equal(claimIDs(p), []uuid.UUID{cb}) {
		t.Fatalf("фильтр команды владельцем: %v %v", claimIDs(p), err)
	}

	_, err = e.adm.ApproveClaim(ctx, mod, cb)
	wantErr(t, err, ErrNotFound)
	_, err = e.adm.RejectClaim(ctx, mod, cb, "captain_active")
	wantErr(t, err, ErrNotFound)
	_, err = e.adm.ApproveClaim(ctx, mod, uuid.New())
	wantErr(t, err, ErrNotFound)
	_, err = e.adm.ApproveClaim(ctx, sup, ca)
	wantErr(t, err, ErrForbidden)
	_, err = e.adm.RejectClaim(ctx, sup, ca, "captain_active")
	wantErr(t, err, ErrForbidden)
	if n := e.count(`SELECT count(*) FROM team_captaincy_claims WHERE status <> 'pending'`) +
		e.count(`SELECT count(*) FROM captaincy_transfers`) + e.count(`SELECT count(*) FROM audit_log`); n != 0 {
		t.Fatalf("отказ изменил данные: %d", n)
	}
}

// TestAdminClaimsOrder — порядок и курсор: открытые — старые первыми (created_at, id); решённые — новые первыми
// (decided_at DESC, id DESC); status "" — открытые; негодный курсор — ошибка.
func TestAdminClaimsOrder(t *testing.T) {
	t.Parallel()
	e := newClaimAdminEnv(t)
	ctx := context.Background()
	own := e.staffOf(perm.Owner)
	var ids []uuid.UUID
	for i, p := range []string{"o1", "o2", "o3"} {
		tid, _, vice := e.squadIn(e.city, p)
		c := e.claimBy(tid, vice)
		e.exec(`UPDATE team_captaincy_claims SET created_at = $2 WHERE id = $1`, c,
			statusNow.Add(time.Duration(i-3)*time.Hour))
		ids = append(ids, c)
	}
	p1, err := e.adm.ListClaims(ctx, own, AdminClaimFilter{Limit: 2})
	if err != nil || !slices.Equal(claimIDs(p1), ids[:2]) || p1.NextCursor == nil {
		t.Fatalf("первая страница: %v %v", claimIDs(p1), err)
	}
	p2, err := e.adm.ListClaims(ctx, own, AdminClaimFilter{Limit: 2, Cursor: *p1.NextCursor})
	if err != nil || !slices.Equal(claimIDs(p2), ids[2:]) || p2.NextCursor != nil {
		t.Fatalf("вторая страница: %v %v", claimIDs(p2), err)
	}
	// отклонены в порядке o1, o3 — новые первыми: o3, o1
	for i, c := range []uuid.UUID{ids[0], ids[2]} {
		e.clock.Set(statusNow.Add(time.Duration(i+1) * time.Hour))
		if _, err := e.adm.RejectClaim(ctx, own, c, "insufficient_info"); err != nil {
			t.Fatal(err)
		}
	}
	rejected := ClaimRejected
	d1, err := e.adm.ListClaims(ctx, own, AdminClaimFilter{Status: rejected, Limit: 1})
	if err != nil || !slices.Equal(claimIDs(d1), []uuid.UUID{ids[2]}) || d1.NextCursor == nil {
		t.Fatalf("решённые, первая: %v %v", claimIDs(d1), err)
	}
	if d1.Items[0].DecidedByLabel == nil || *d1.Items[0].DecidedByLabel != own.Label {
		t.Fatalf("подпись решения: %+v", d1.Items[0])
	}
	d2, err := e.adm.ListClaims(ctx, own, AdminClaimFilter{Status: rejected, Limit: 1, Cursor: *d1.NextCursor})
	if err != nil || !slices.Equal(claimIDs(d2), []uuid.UUID{ids[0]}) || d2.NextCursor != nil {
		t.Fatalf("решённые, вторая: %v %v", claimIDs(d2), err)
	}
	if p, err := e.adm.ListClaims(ctx, own, AdminClaimFilter{}); err != nil ||
		!slices.Equal(claimIDs(p), []uuid.UUID{ids[1]}) {
		t.Fatalf("status \"\" — открытые: %v %v", claimIDs(p), err)
	}
	// курсор открытых не годится для решённых (другой набор полей)
	if _, err := e.adm.ListClaims(ctx, own, AdminClaimFilter{Status: rejected,
		Cursor: *p1.NextCursor}); err == nil {
		t.Fatal("чужой курсор принят")
	}
}

// TestAdminApproveClaim — R17, Р52: открытая передача — ErrTransferExists (просроченная — истекает и не мешает);
// одобрение — передача pending от текущего капитана к заявителю (source claim, claim_id, выбор о нике из запроса, срок
// 7 дней), запрос approved с подписью сотрудника; claim_decided и transfer_started, аудит teams.claim_approved без
// текстов; повтор — ErrRequestClosed; U5 — ErrSelfAction; капитан удалён («надгробие») — передача от него, принятие
// под ролью api проходит.
func TestAdminApproveClaim(t *testing.T) {
	t.Parallel()
	e := newClaimAdminEnv(t)
	ctx := context.Background()
	mod := e.staffOf(perm.Moderator, e.city)
	tid, capID, vice := e.squadIn(e.city, "ap")
	m := e.user("ap_m", false)
	e.member(tid, m)
	c := e.claimBy(tid, vice)
	if _, err := teamstest.SeedTransfer(ctx, e.owner, tid, capID, m, "pending", statusNow.Add(time.Hour),
		uuid.Nil); err != nil {
		t.Fatal(err)
	}
	_, err := e.adm.ApproveClaim(ctx, mod, c)
	wantErr(t, err, ErrTransferExists)

	now := statusNow.Add(2 * time.Hour)
	e.clock.Set(now)
	got, err := e.adm.ApproveClaim(ctx, mod, c)
	if err != nil || got.ID != c || got.Status != ClaimApproved || got.DecidedAt == nil || !got.DecidedAt.Equal(now) ||
		got.DecidedByLabel == nil || *got.DecidedByLabel != mod.Label {
		t.Fatalf("одобрение: %+v %v", got, err)
	}
	var trID, from, to uuid.UUID
	var expires time.Time
	if err := e.owner.QueryRow(ctx, `SELECT id, from_user_id, to_user_id, expires_at FROM captaincy_transfers
		WHERE team_id = $1 AND status = 'pending' AND source = 'claim' AND claim_id = $2 AND consent_visible
		AND consent_version = $3 AND consent_locale = 'ru'`, tid, c, consentTest.Version).Scan(&trID, &from, &to,
		&expires); err != nil {
		t.Fatalf("передача по запросу: %v", err)
	}
	if from != capID || to != vice || !expires.Equal(now.Add(domain.TransferTTL)) {
		t.Fatalf("передача %v → %v до %v", from, to, expires)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE team_id = $1 AND status = 'expired'`, tid); n != 1 {
		t.Fatal("просроченная передача не истекла")
	}
	evs := e.events(tid)
	if len(evs) < 2 || !startsWith(evs[len(evs)-2], EventClaimDecided+` {"status": "approved"`) ||
		!startsWith(evs[len(evs)-1], EventTransferStarted) {
		t.Fatalf("события %v", evs)
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action = 'teams.claim_approved' AND object_id = $1
		AND actor_staff_id = $2 AND scope_city_id = $3 AND after->>'claim_id' = $4 AND after->>'transfer_id' = $5
		AND after ? 'version'`, tid, mod.StaffID, e.city, c.String(), trID.String()); n != 1 {
		t.Fatalf("аудит одобрения: %d", n)
	}
	var name string
	if err := e.owner.QueryRow(ctx, `SELECT name FROM teams WHERE id = $1`, tid).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if n := e.textLeaks(name) + e.textLeaks("ap_vice"); n != 0 {
		t.Fatalf("тексты в аудите и событиях: %d", n)
	}
	_, err = e.adm.ApproveClaim(ctx, mod, c)
	wantErr(t, err, ErrRequestClosed)

	// U5: связанная учётка сотрудника — член команды
	t2, _, v2 := e.squadIn(e.city, "ap2")
	c2 := e.claimBy(t2, v2)
	self := e.staffOf(perm.Moderator, e.city)
	e.link(self, v2)
	_, err = e.adm.ApproveClaim(ctx, self, c2)
	wantErr(t, err, ErrSelfAction)

	// «надгробие»: капитан удалён — передача от него, принятие под api проходит
	t3, cap3, v3 := e.squadIn(e.city, "ap3")
	e.exec(`UPDATE teams SET pause_reason = 'captain_deleted' WHERE id = $1`, t3)
	e.deleted(cap3)
	c3 := e.claimBy(t3, v3)
	if _, err := e.adm.ApproveClaim(ctx, mod, c3); err != nil {
		t.Fatalf("одобрение от удалённого: %v", err)
	}
	var tr3 uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT id FROM captaincy_transfers WHERE claim_id = $1 AND from_user_id = $2`, c3,
		cap3).Scan(&tr3); err != nil {
		t.Fatalf("передача от удалённого: %v", err)
	}
	if out, err := e.api.AcceptTransfer(ctx, v3, tr3, nil, ""); err != nil || out.Status != TransferAccepted {
		t.Fatalf("принятие от удалённого под api: %+v %v", out, err)
	}
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND captain_id = $2`, t3, v3) +
		e.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'left'
			AND leave_reason = 'account_deleted'`, t3, cap3); n != 2 {
		t.Fatalf("смена капитана от удалённого: %d", n)
	}
	teamstest.WantRecipients(t, e.owner, "teams.claim_decided approved", "teams.transfer_decided accepted")
}

// TestAdminRejectClaim — код вне перечисления — ErrBadRejectReason без записи; отказ — rejected с reject_reason и
// подписью, claim_decided {rejected}, аудит teams.claim_rejected {claim_id, reject_reason}; повтор — ErrRequestClosed.
func TestAdminRejectClaim(t *testing.T) {
	t.Parallel()
	e := newClaimAdminEnv(t)
	ctx := context.Background()
	mod := e.staffOf(perm.Moderator, e.city)
	tid, _, vice := e.squadIn(e.city, "rj")
	c := e.claimBy(tid, vice)
	_, err := e.adm.RejectClaim(ctx, mod, c, "nope")
	wantErr(t, err, ErrBadRejectReason)
	got, err := e.adm.RejectClaim(ctx, mod, c, "captain_active")
	if err != nil || got.Status != ClaimRejected || got.DecidedByLabel == nil || *got.DecidedByLabel != mod.Label {
		t.Fatalf("отказ: %+v %v", got, err)
	}
	if n := e.count(`SELECT count(*) FROM team_captaincy_claims WHERE id = $1 AND reject_reason = 'captain_active'
		AND decided_by_staff_id = $2`, c, mod.StaffID); n != 1 {
		t.Fatal("reject_reason не записан")
	}
	if n := e.count(`SELECT count(*) FROM audit_log WHERE action = 'teams.claim_rejected' AND object_id = $1
		AND after->>'claim_id' = $2 AND after->>'reject_reason' = 'captain_active'`, tid, c.String()); n != 1 {
		t.Fatalf("аудит отказа: %d", n)
	}
	evs := e.events(tid)
	if !startsWith(evs[len(evs)-1], EventClaimDecided+` {"status": "rejected"`) ||
		e.count(`SELECT count(*) FROM captaincy_transfers`) != 0 {
		t.Fatalf("события %v", evs)
	}
	_, err = e.adm.RejectClaim(ctx, mod, c, "other")
	wantErr(t, err, ErrRequestClosed)
	teamstest.WantRecipients(t, e.owner, "teams.claim_decided rejected")
}

// TestClaimThenTransferFlow — R8, Р52: запрос с выбором о нике → одобрение → заявитель принимает передачу без тела
// (выбор уже в передаче) → капитан сменился, запрос остаётся approved, строка журнала source claim, повторных
// запросов нет. Сохранённый выбор visible: true устарел (текст согласия обновился) — consent_outdated, телом — проходит.
func TestClaimThenTransferFlow(t *testing.T) {
	t.Parallel()
	e := newClaimAdminEnv(t)
	ctx := context.Background()
	mod := e.staffOf(perm.Moderator, e.city)
	tid, capID, vice := e.squadIn(e.city, "fl")
	c := e.claimBy(tid, vice)
	if _, err := e.adm.ApproveClaim(ctx, mod, c); err != nil {
		t.Fatal(err)
	}
	var trID uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT id FROM captaincy_transfers WHERE claim_id = $1`, c).Scan(&trID); err != nil {
		t.Fatal(err)
	}
	if out, err := e.api.AcceptTransfer(ctx, vice, trID, nil, ""); err != nil || out.Status != TransferAccepted {
		t.Fatalf("принятие без тела: %+v %v", out, err)
	}
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND captain_id = $2 AND vice_captain_id IS NULL`, tid,
		vice); n != 1 {
		t.Fatal("капитан не сменился")
	}
	if n := e.count(`SELECT count(*) FROM team_captaincy_claims WHERE team_id = $1`, tid) +
		e.count(`SELECT count(*) FROM team_captaincy_claims WHERE id = $1 AND status = 'approved'`, c); n != 2 {
		t.Fatalf("запросы после смены капитана: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND user_id = $2 AND source = 'claim'
		AND visible`, tid, vice); n != 1 {
		t.Fatal("выбор из запроса не перенесён в журнал")
	}
	if n := e.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'active'`, tid,
		capID); n != 1 {
		t.Fatal("прежний капитан вышел из состава")
	}

	// текст согласия обновился после запроса: сохранённый visible: true устарел
	t2, _, v2 := e.squadIn(e.city, "fl2")
	c2 := e.claimBy(t2, v2)
	if _, err := e.adm.ApproveClaim(ctx, mod, c2); err != nil {
		t.Fatal(err)
	}
	var tr2 uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT id FROM captaincy_transfers WHERE claim_id = $1`, c2).Scan(&tr2); err != nil {
		t.Fatal(err)
	}
	newer := ConsentText{Version: "2027-01-01", URL: consentTest.URL}
	api2 := apiApp(t, e.apiPool, e.clock, newer)
	_, err := api2.AcceptTransfer(ctx, v2, tr2, nil, "")
	if !errors.Is(err, ErrConsentOutdated) {
		t.Fatalf("устаревший сохранённый выбор: %v", err)
	}
	if out, err := api2.AcceptTransfer(ctx, v2, tr2, &VisibilityInput{Visible: true, TextVersion: newer.Version},
		""); err != nil || out.Status != TransferAccepted {
		t.Fatalf("принятие с новым выбором: %+v %v", out, err)
	}
}

// TestApproveClaimVsArchive — §3.16: одобрение и архив модератором в обоих порядках очереди на замок команды, без
// 40P01. Одобрение раньше — архив закрывает передачу (cancelled), запрос остаётся approved; архив раньше — одобрение
// ErrRequestClosed (запрос закрыт team_archived).
func TestApproveClaimVsArchive(t *testing.T) {
	t.Parallel()
	for _, approveFirst := range []bool{true, false} {
		name := "archive_first"
		if approveFirst {
			name = "approve_first"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newClaimAdminEnv(t)
			ctx := context.Background()
			mod := e.staffOf(perm.Moderator, e.city)
			own := e.staffOf(perm.Owner)
			tid, _, vice := e.squadIn(e.city, "aa")
			c := e.claimBy(tid, vice)
			var version int64
			if err := e.owner.QueryRow(ctx, `SELECT version FROM teams WHERE id = $1`, tid).Scan(&version); err != nil {
				t.Fatal(err)
			}
			release := teamstest.HoldTeam(t, e.owner, tid)
			var wg sync.WaitGroup
			var approveErr, archiveErr error
			approve := func() { _, approveErr = e.adm.ApproveClaim(ctx, mod, c) }
			archive := func() { _, archiveErr = e.adm.Archive(ctx, own, tid, "inactive", version) }
			first, second := archive, approve
			if approveFirst {
				first, second = approve, archive
			}
			wg.Go(first)
			teamstest.WaitLockWaiters(t, e.owner, 1)
			wg.Go(second)
			teamstest.WaitLockWaiters(t, e.owner, 2)
			release()
			wg.Wait()
			noDeadlock(t, "одобрение", approveErr)
			noDeadlock(t, "архив", archiveErr)
			if archiveErr != nil {
				t.Fatalf("архив: %v", archiveErr)
			}
			if approveFirst && approveErr != nil || !approveFirst && !errors.Is(approveErr, ErrRequestClosed) {
				t.Fatalf("одобрение: %v", approveErr)
			}
			if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE team_id = $1 AND status <> 'cancelled'`,
				tid); n != 0 {
				t.Fatal("передача пережила архив")
			}
			want := []string{"teams.claim_decided withdrawn"}
			if approveFirst {
				want = []string{"teams.claim_decided approved", "teams.transfer_decided cancelled"}
			}
			teamstest.WantRecipients(t, e.owner, want...)
		})
	}
}
