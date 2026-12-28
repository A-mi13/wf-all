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
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/queue"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/teamstest"
)

// consentTest — текст согласия капитана в конфиге тестов передачи (R8).
var consentTest = ConsentText{Version: "2026-12-09", URL: "https://wf.example/legal/captain"}

// visible — выбор «показывать» текущей версии.
func visible() *VisibilityInput {
	return &VisibilityInput{Visible: true, TextVersion: consentTest.Version}
}

// tenv — сценарии игрока под ролью api: App с identity/intx (порты условий — разрешают всё: место капитана в городе
// проверяет candidacy teams) и часами clock.
type tenv struct {
	*wenv
	clock *clocktest.Fake
	a     *App
}

func newTransferEnv(t *testing.T) *tenv { t.Helper(); return newTransferEnvWith(t, consentTest) }

func newTransferEnvWith(t *testing.T, consent ConsentText) *tenv {
	t.Helper()
	e := newEnvAs(t, "api")
	clk := clocktest.New(statusNow)
	log := slog.New(slog.DiscardHandler)
	ins, err := river.NewClient(riverpgxv5.New(e.as), queue.InsertConfig(log))
	if err != nil {
		t.Fatal(err)
	}
	x, err := intx.New(intx.Deps{Pool: e.as, Clock: clk, Geo: geo.New(e.as), River: ins, Log: log,
		CaptainChecks: []identity.CaptainCheck{allowCheck(identity.CheckProfileComplete),
			allowCheck(identity.CheckCityCaptaincy)}})
	if err != nil {
		t.Fatal(err)
	}
	a := New(Deps{DB: e.as, Clock: clk, Geo: geo.New(e.as), Consent: consent, InviteKeys: teamstest.TestRing(t),
		Identity: x})
	return &tenv{wenv: e, clock: clk, a: a}
}

// squad — команда города env: капитан с допуском и члены (vice — первый, если withVice).
func (e *tenv) squad(prefix string, withVice bool, members ...uuid.UUID) (teamID, captainID uuid.UUID) {
	e.t.Helper()
	captainID = e.user(prefix+"_cap", true)
	teamID = e.team(teamstest.Team{CaptainID: captainID})
	for i, m := range members {
		role := "member"
		if i == 0 && withVice {
			role = "vice"
		}
		if _, err := teamstest.SeedMember(context.Background(), e.owner, teamID, m, role); err != nil {
			e.t.Fatal(err)
		}
	}
	return teamID, captainID
}

func (e *tenv) start(teamID, from, to uuid.UUID) Transfer {
	e.t.Helper()
	tr, err := e.a.StartTransfer(context.Background(), from, teamID, to)
	if err != nil {
		e.t.Fatalf("StartTransfer: %v", err)
	}
	return tr
}

// wantIneligible — HandoverIneligibleError с причинами reasons; возвращает available_at.
func wantIneligible(t *testing.T, err error, reasons ...string) *time.Time {
	t.Helper()
	he, ok := errors.AsType[*HandoverIneligibleError](err)
	if !ok || !slices.Equal(he.Reasons, reasons) {
		t.Fatalf("ошибка %v, ждали handover_ineligible %v", err, reasons)
	}
	return he.AvailableAt
}

func wantErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("ошибка %v, ждали %v", err, want)
	}
}

func (e *tenv) captainOf(teamID uuid.UUID) (captain uuid.UUID, vice *uuid.UUID) {
	e.t.Helper()
	if err := e.owner.QueryRow(context.Background(), `SELECT captain_id, vice_captain_id FROM teams WHERE id = $1`,
		teamID).Scan(&captain, &vice); err != nil {
		e.t.Fatal(err)
	}
	return captain, vice
}

// TestTransferStart — R9: капитан — pending на 7 дней и transfer_started; вице — ErrForbiddenRole; себе — 422 conflict;
// не член и скрытый — ErrNotFound; вторая открытая — ErrTransferExists; архивная — ErrTeamNotActive; пауза
// captain_away — можно.
func TestTransferStart(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	vice, m, hidden, stranger := e.user("ts_vice", false), e.user("ts_m", false), e.user("ts_h", false),
		e.user("ts_x", false)
	tid, capID := e.squad("ts", true, vice, m, hidden)
	if err := teamstest.SetStatus(ctx, e.owner, hidden, "pending_deletion"); err != nil {
		t.Fatal(err)
	}

	_, err := e.a.StartTransfer(ctx, vice, tid, m)
	wantErr(t, err, ErrForbiddenRole)
	_, err = e.a.StartTransfer(ctx, capID, tid, capID)
	if fe, ok := errors.AsType[*domain.FieldError](err); !ok || fe.Field != fieldToUserID || fe.Rule != domain.RuleConflict {
		t.Fatalf("себе: %v", err)
	}
	_, err = e.a.StartTransfer(ctx, capID, tid, stranger)
	wantErr(t, err, ErrNotFound)
	_, err = e.a.StartTransfer(ctx, capID, tid, hidden)
	wantErr(t, err, ErrNotFound)

	tr := e.start(tid, capID, m)
	if tr.Status != TransferPending || tr.ExpiresAt == nil || !tr.ExpiresAt.Equal(statusNow.Add(7*24*time.Hour)) ||
		tr.FromUserID != capID || tr.ToUserID != m {
		t.Fatalf("передача %+v", tr)
	}
	if n := e.count(`SELECT count(*) FROM outbox WHERE event_type = 'teams.transfer_started'
		AND payload->>'transfer_id' = $1 AND payload->>'source' = 'captain'`, tr.ID.String()); n != 1 {
		t.Fatal("нет teams.transfer_started")
	}
	_, err = e.a.StartTransfer(ctx, capID, tid, vice)
	wantErr(t, err, ErrTransferExists)

	// просроченная открытая не мешает новой: истекает при старте
	e.clock.Set(statusNow.Add(7*24*time.Hour + time.Second))
	if _, err := e.a.StartTransfer(ctx, capID, tid, vice); err != nil {
		t.Fatalf("после истечения: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'expired'
		AND decided_at = $2 AND expires_at IS NULL`, tr.ID, statusNow.Add(7*24*time.Hour)); n != 1 {
		t.Fatal("просроченная не стала expired")
	}

	awayCap, am := e.user("ts_acap", true), e.user("ts_am", false)
	away := e.team(teamstest.Team{CaptainID: awayCap, Status: domain.StatusPaused, PauseReason: domain.PauseCaptainAway})
	e.member(away, am)
	if _, err := e.a.StartTransfer(ctx, awayCap, away, am); err != nil {
		t.Fatalf("пауза captain_away: %v", err)
	}
	archCap := e.user("ts_arch", true)
	arch := e.team(teamstest.Team{CaptainID: archCap, Status: domain.StatusArchived})
	_, err = e.a.StartTransfer(ctx, archCap, arch, am)
	wantErr(t, err, ErrTeamNotActive)
}

// TestTransferAcceptWithPermit — R10, R11: допуск в городе команды — accepted, капитан — принимающий, прежний — член,
// вице-принимающий снят (vice_changed), captain_changed {via: transfer}, строка журнала source transfer, пауза
// captain_away снята.
func TestTransferAcceptWithPermit(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	vice := e.user("ap_vice", true)
	tid, capID := e.squad("ap", true, vice)
	// пороги, под которые принимающий не подходит: капитан от них свободен (П6)
	e.exec(`UPDATE teams SET status = 'paused', pause_reason = 'captain_away', away_since = now(), min_age = 98,
		max_age = 99 WHERE id = $1`, tid)
	tr := e.start(tid, capID, vice)

	got, err := e.a.AcceptTransfer(ctx, vice, tr.ID, visible(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != TransferAccepted || got.DecidedAt == nil || got.ExpiresAt != nil {
		t.Fatalf("передача %+v", got)
	}
	captain, v := e.captainOf(tid)
	if captain != vice || v != nil {
		t.Fatalf("капитан %v, вице %v", captain, v)
	}
	if n := e.count(`SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'active'`,
		tid, capID); n != 1 {
		t.Fatal("прежний капитан не член")
	}
	if n := e.count(`SELECT count(*) FROM team_captain_consents WHERE team_id = $1 AND user_id = $2
		AND source = 'transfer' AND visible AND text_version = $3 AND locale = 'ru'`, tid, vice, consentTest.Version); n != 1 {
		t.Fatal("нет строки журнала source transfer")
	}
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND status = 'active' AND away_since IS NULL`, tid); n != 1 {
		t.Fatal("пауза captain_away не снята")
	}
	if n := e.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = 'teams.captain_changed'
		AND payload->>'via' = 'transfer' AND payload->>'from' = $2 AND payload->>'to' = $3`, tid, capID.String(),
		vice.String()); n != 1 {
		t.Fatal("нет teams.captain_changed {via: transfer}")
	}
	for _, typ := range []string{"teams.vice_changed", "teams.resumed", "teams.transfer_decided"} {
		if n := e.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1 AND event_type = $2`, tid, typ); n != 1 {
			t.Fatalf("событий %s: %d", typ, n)
		}
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided accepted")
}

// TestTransferAcceptWithoutPermit — Р42, R10: допуска нет — awaiting_permit, заявка identity в городе команды (игрок
// живёт в другом), срока нет, капитан прежний, выбор о нике — в передаче, строки журнала нет.
func TestTransferAcceptWithoutPermit(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	home, err := teamstest.SeedCity(ctx, e.owner, teamstest.City{Code: "XH", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	m := e.user("wp_m", false)
	e.exec(`UPDATE users SET city_id = $2 WHERE id = $1`, m, home)
	tid, capID := e.squad("wp", false, m)
	tr := e.start(tid, capID, m)

	got, err := e.a.AcceptTransfer(ctx, m, tr.ID, visible(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != TransferAwaiting || got.ExpiresAt != nil || got.DecidedAt != nil {
		t.Fatalf("передача %+v", got)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers tr JOIN captain_applications a ON a.id = tr.application_id
		WHERE tr.id = $1 AND a.city_id = $2 AND a.user_id = $3 AND a.status = 'pending' AND a.team_handover = tr.id
		AND tr.consent_visible AND tr.consent_version = $4 AND tr.consent_locale = 'ru'`, tr.ID, e.city, m,
		consentTest.Version); n != 1 {
		t.Fatal("нет заявки в городе команды с пометкой или выбора в передаче")
	}
	if captain, _ := e.captainOf(tid); captain != capID {
		t.Fatal("капитан сменился")
	}
	if n := e.count(`SELECT count(*) FROM team_captain_consents WHERE user_id = $1`, m); n != 0 {
		t.Fatal("строка журнала до допуска")
	}
	if n := e.count(`SELECT count(*) FROM outbox WHERE event_type = 'teams.transfer_decided'
		AND payload->>'status' = 'awaiting_permit'`); n != 1 {
		t.Fatal("нет transfer_decided {awaiting_permit}")
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided awaiting_permit")
}

// TestTransferAcceptIneligible — R10, Р54: 15 лет при min_signup_age 16 — too_young, передача pending, заявки нет;
// отказ модератора 3 дня назад — available_at; капитан другой команды города (в том числе на паузе
// captain_permit_revoked) — captain_elsewhere_in_city без вызова identity (заявки нет при портах «всё разрешено»).
func TestTransferAcceptIneligible(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	strict, err := teamstest.SeedCity(ctx, e.owner, teamstest.City{Code: "XS", MinSignupAge: 16, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	young, err := teamstest.SeedUser(ctx, e.owner, teamstest.User{Nick: "ie_young", CityID: strict,
		Birth: teamstest.Born(15)})
	if err != nil {
		t.Fatal(err)
	}
	sCap := e.user("ie_scap", false)
	if err := teamstest.SeedPermit(ctx, e.owner, sCap, strict); err != nil {
		t.Fatal(err)
	}
	st, err := teamstest.SeedTeam(ctx, e.owner, teamstest.Team{CityID: strict, CaptainID: sCap})
	if err != nil {
		t.Fatal(err)
	}
	e.member(st, young)
	tr := e.start(st, sCap, young)
	_, err = e.a.AcceptTransfer(ctx, young, tr.ID, nil, "")
	wantIneligible(t, err, "too_young")
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'pending'`, tr.ID); n != 1 {
		t.Fatal("передача не pending")
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1`, young); n != 0 {
		t.Fatal("заявка создана")
	}

	rej := e.user("ie_rej", false)
	tid, capID := e.squad("ie", false, rej)
	decided := statusNow.Add(-3 * 24 * time.Hour)
	e.exec(`INSERT INTO captain_applications (user_id, city_id, status, reviewed_at, reviewed_by_label, rejection_code,
		closed_at) VALUES ($1, $2, 'rejected', $3, 'Модератор', 'insufficient_info', $3)`, rej, e.city, decided)
	tr2 := e.start(tid, capID, rej)
	_, err = e.a.AcceptTransfer(ctx, rej, tr2.ID, visible(), "")
	if at := wantIneligible(t, err); at == nil || !at.After(statusNow) {
		t.Fatalf("available_at %v", at)
	}

	for i, status := range []string{domain.StatusActive, domain.StatusPaused} {
		other := e.user("ie_other"+status, false)
		pause := ""
		if status == domain.StatusPaused {
			pause = domain.PauseCaptainPermitRevoked
		}
		e.team(teamstest.Team{CaptainID: other, Status: status, PauseReason: pause})
		t3, c3 := e.squad("ie_t"+string(rune('a'+i)), false, other)
		tr3 := e.start(t3, c3, other)
		_, err = e.a.AcceptTransfer(ctx, other, tr3.ID, visible(), "")
		wantIneligible(t, err, domain.CandidacyCaptainElsewhere)
		if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1`, other); n != 0 {
			t.Fatalf("%s: identity вызван — заявка есть", status)
		}
	}
}

// TestTransferConcurrentSameCity — R4, R6 (ревью Task 3 r1): игрок в двух вкладках принимает передачи команд X и Y
// одного города без допуска (барьер beforeSubmit — обе проверки teams пройдены) — одна awaiting_permit, вторая
// captain_elsewhere_in_city (23505 captaincy_transfers_application_idx), не 500; у заявки одна живая передача.
func TestTransferConcurrentSameCity(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m := e.user("cc_m", false)
	tx1, c1 := e.squad("cc1", false, m)
	tx2, c2 := e.squad("cc2", false, m)
	trX, trY := e.start(tx1, c1, m), e.start(tx2, c2, m)

	arrived, release := make(chan struct{}, 2), make(chan struct{})
	e.a.hooks = &hooks{beforeSubmit: func() { arrived <- struct{}{}; <-release }}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, id := range []uuid.UUID{trX.ID, trY.ID} {
		wg.Go(func() { _, errs[i] = e.a.AcceptTransfer(ctx, m, id, visible(), "") })
	}
	<-arrived
	<-arrived
	close(release)
	wg.Wait()
	ok, bad := 0, 0
	for _, err := range errs {
		if err == nil {
			ok++
			continue
		}
		wantIneligible(t, err, domain.CandidacyCaptainElsewhere)
		bad++
	}
	if ok != 1 || bad != 1 {
		t.Fatalf("итоги %v", errs)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE to_user_id = $1 AND status = 'awaiting_permit'`,
		m); n != 1 {
		t.Fatalf("живых передач %d", n)
	}
	if n := e.count(`SELECT count(*) FROM captain_applications a JOIN captaincy_transfers tr
		ON tr.id = a.team_handover AND tr.application_id = a.id AND tr.status = 'awaiting_permit'
		WHERE a.user_id = $1 AND a.status = 'pending'`, m); n != 1 {
		t.Fatal("пометка заявки не у живой передачи")
	}
}

// TestTransferOneLivePerApplication — R4 (ревью Task 3 I-1): при awaiting_permit команды X принятие передачи Y того же
// города — captain_elsewhere_in_city, пометка заявки — X; отмена X — заявка, созданная передачей, withdrawn; учётка в
// периоде удаления к моменту подачи (intx.ErrUserDeleted) — ErrTransferClosed, не 500.
func TestTransferOneLivePerApplication(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m := e.user("ol_m", false)
	tx1, c1 := e.squad("ol1", false, m)
	tx2, c2 := e.squad("ol2", false, m)
	trX, trY := e.start(tx1, c1, m), e.start(tx2, c2, m)
	if _, err := e.a.AcceptTransfer(ctx, m, trX.ID, visible(), ""); err != nil {
		t.Fatal(err)
	}
	_, err := e.a.AcceptTransfer(ctx, m, trY.ID, visible(), "")
	wantIneligible(t, err, domain.CandidacyCaptainElsewhere)
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND team_handover = $2
		AND status = 'pending'`, m, trX.ID); n != 1 {
		t.Fatal("пометка заявки не X")
	}
	if _, err := e.a.CancelTransfer(ctx, c1, trX.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND status = 'withdrawn'`, m); n != 1 {
		t.Fatal("заявка, созданная передачей, не отозвана")
	}

	g := e.user("ol_g", false)
	t3, c3 := e.squad("ol3", false, g)
	tr3 := e.start(t3, c3, g)
	e.a.hooks = &hooks{beforeSubmit: func() {
		if err := teamstest.SetStatus(ctx, e.owner, g, "pending_deletion"); err != nil {
			t.Error(err)
		}
	}}
	_, err = e.a.AcceptTransfer(ctx, g, tr3.ID, visible(), "")
	wantErr(t, err, ErrTransferClosed)
}

// TestTransferAcceptConsent — R8: взрослый без выбора при непустой версии — 422 captain_visibility required; старая
// версия с visible — ErrConsentOutdated; пустая версия в конфиге — выбор не нужен и не пишется.
func TestTransferAcceptConsent(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m := e.user("ac_m", true)
	tid, capID := e.squad("ac", false, m)
	tr := e.start(tid, capID, m)
	_, err := e.a.AcceptTransfer(ctx, m, tr.ID, nil, "")
	if fe, ok := errors.AsType[*domain.FieldError](err); !ok || fe.Field != fieldCaptainVisibility ||
		fe.Rule != domain.RuleRequired {
		t.Fatalf("без выбора: %v", err)
	}
	_, err = e.a.AcceptTransfer(ctx, m, tr.ID, &VisibilityInput{Visible: true, TextVersion: "2020-01-01"}, "")
	wantErr(t, err, ErrConsentOutdated)

	empty := &tenv{wenv: e.wenv, clock: e.clock, a: New(Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as),
		InviteKeys: teamstest.TestRing(t), Identity: e.a.d.Identity})}
	if _, err := empty.a.AcceptTransfer(ctx, m, tr.ID, nil, ""); err != nil {
		t.Fatalf("пустая версия: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM team_captain_consents WHERE user_id = $1`, m); n != 0 {
		t.Fatal("выбор записан при пустой версии")
	}
}

// TestTransferExpiredLazily — R9: pending через 7 дней + 1 с — принятие и отказ — ErrTransferClosed; Captaincy — nil.
func TestTransferExpiredLazily(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m := e.user("el_m", true)
	tid, capID := e.squad("el", false, m)
	tr := e.start(tid, capID, m)
	e.clock.Set(statusNow.Add(domain.TransferTTL))
	if c, err := e.a.Captaincy(ctx, m, tid); err != nil || c.Transfer != nil {
		t.Fatalf("ровно в срок открытой нет: %+v %v", c, err)
	}
	e.clock.Set(statusNow.Add(domain.TransferTTL - time.Second))
	if c, err := e.a.Captaincy(ctx, m, tid); err != nil || c.Transfer == nil {
		t.Fatalf("за секунду до срока: %+v %v", c, err)
	}
	e.clock.Set(statusNow.Add(domain.TransferTTL + time.Second))
	_, err := e.a.AcceptTransfer(ctx, m, tr.ID, visible(), "")
	wantErr(t, err, ErrTransferClosed)
	_, err = e.a.DeclineTransfer(ctx, m, tr.ID)
	wantErr(t, err, ErrTransferClosed)
	_, err = e.a.CancelTransfer(ctx, capID, tr.ID)
	wantErr(t, err, ErrTransferClosed)
}

// TestTransferCancelAwaiting — R3, R9: отмена awaiting_permit — cancelled, пометка открытой заявки (поданной раньше
// передачи) снята, заявка остаётся pending; член — ErrForbiddenRole, посторонний — ErrNotFound; отказ принимающего от
// pending — declined.
func TestTransferCancelAwaiting(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m, other := e.user("ca_m", false), e.user("ca_o", false)
	tid, capID := e.squad("ca", false, m, other)
	e.exec(`INSERT INTO captain_applications (id, user_id, city_id, proposed_format, phone, status, created_at,
		updated_at) VALUES (gen_random_uuid(), $1, $2, '7×7', '+79990001122', 'pending', now(), now())`, m, e.city)
	tr := e.start(tid, capID, m)
	if _, err := e.a.AcceptTransfer(ctx, m, tr.ID, visible(), ""); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND team_handover = $2`, m,
		tr.ID); n != 1 {
		t.Fatal("открытая заявка не помечена")
	}
	_, err := e.a.CancelTransfer(ctx, other, tr.ID)
	wantErr(t, err, ErrForbiddenRole)
	_, err = e.a.CancelTransfer(ctx, e.user("ca_x", false), tr.ID)
	wantErr(t, err, ErrNotFound)
	got, err := e.a.CancelTransfer(ctx, capID, tr.ID)
	if err != nil || got.Status != TransferCancelled {
		t.Fatalf("отмена: %+v %v", got, err)
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND team_handover IS NULL
		AND status = 'pending'`, m); n != 1 {
		t.Fatal("пометка не снята или заявка закрыта")
	}
	_, err = e.a.CancelTransfer(ctx, capID, tr.ID)
	wantErr(t, err, ErrTransferClosed)

	tr2 := e.start(tid, capID, other)
	_, err = e.a.DeclineTransfer(ctx, m, tr2.ID)
	wantErr(t, err, ErrNotFound)
	if got, err := e.a.DeclineTransfer(ctx, other, tr2.ID); err != nil || got.Status != TransferDeclined {
		t.Fatalf("отказ: %+v %v", got, err)
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided cancelled", "teams.transfer_decided declined")
}

// TestTransferClosedByLeave — R12: принимающий вышел — передача cancelled, его запрос — withdrawn/left_team; удалён
// капитаном — то же.
func TestTransferClosedByLeave(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m, r := e.user("cl_m", false), e.user("cl_r", false)
	tid, capID := e.squad("cl", false, m, r)
	tr := e.start(tid, capID, m)
	claim, err := teamstest.SeedClaim(ctx, e.owner, tid, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.a.Leave(ctx, m, tid); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'cancelled'`, tr.ID); n != 1 {
		t.Fatal("передача к ушедшему не закрыта")
	}
	if n := e.count(`SELECT count(*) FROM team_captaincy_claims WHERE id = $1 AND status = 'withdrawn'
		AND close_reason = 'left_team'`, claim); n != 1 {
		t.Fatal("запрос ушедшего не отозван")
	}
	// awaiting_permit: удаление из состава — cancelled и отзыв заявки, созданной передачей
	tr2 := e.start(tid, capID, r)
	if _, err := e.a.AcceptTransfer(ctx, r, tr2.ID, visible(), ""); err != nil {
		t.Fatal(err)
	}
	if err := e.a.RemoveMember(ctx, capID, tid, r, "other"); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'cancelled'`, tr2.ID); n != 1 {
		t.Fatal("передача к удалённому из состава не закрыта")
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND status = 'withdrawn'`, r); n != 1 {
		t.Fatal("заявка передачи не отозвана")
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided cancelled", "teams.claim_decided withdrawn")
}

// TestDisbandClosesCaptaincy — R12: роспуск с awaiting_permit и открытым запросом — cancelled, пометка снята, запрос
// withdrawn/team_archived.
func TestDisbandClosesCaptaincy(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m, r := e.user("dc_m", false), e.user("dc_r", false)
	tid, capID := e.squad("dc", false, m, r)
	// заявка подана раньше передачи: роспуск снимает пометку, заявка остаётся pending (R3)
	e.exec(`INSERT INTO captain_applications (id, user_id, city_id, proposed_format, phone, status, created_at,
		updated_at) VALUES (gen_random_uuid(), $1, $2, '7×7', '+79990001122', 'pending', now(), now())`, m, e.city)
	tr := e.start(tid, capID, m)
	if _, err := e.a.AcceptTransfer(ctx, m, tr.ID, visible(), ""); err != nil {
		t.Fatal(err)
	}
	claim, err := teamstest.SeedClaim(ctx, e.owner, tid, r)
	if err != nil {
		t.Fatal(err)
	}
	var name string
	var version int64
	if err := e.owner.QueryRow(ctx, `SELECT name, version FROM teams WHERE id = $1`, tid).Scan(&name,
		&version); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.Disband(ctx, capID, tid, version, name, "ru"); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'cancelled'`, tr.ID); n != 1 {
		t.Fatal("передача не закрыта роспуском")
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND team_handover IS NULL
		AND status = 'pending'`, m); n != 1 {
		t.Fatal("пометка не снята")
	}
	if n := e.count(`SELECT count(*) FROM team_captaincy_claims WHERE id = $1 AND status = 'withdrawn'
		AND close_reason = 'team_archived'`, claim); n != 1 {
		t.Fatal("запрос не закрыт роспуском")
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided cancelled", "teams.claim_decided withdrawn")
}

// TestCaptaincyVisibility — getTeamCaptaincy: член — открытые передача и запрос; посторонний — ErrForbiddenRole;
// невидимая команда — ErrNotFound.
func TestCaptaincyVisibility(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m, r := e.user("cv_m", false), e.user("cv_r", false)
	tid, capID := e.squad("cv", false, m, r)
	tr := e.start(tid, capID, m)
	claim, err := teamstest.SeedClaim(ctx, e.owner, tid, r)
	if err != nil {
		t.Fatal(err)
	}
	c, err := e.a.Captaincy(ctx, r, tid)
	if err != nil || c.Transfer == nil || c.Transfer.ID != tr.ID || c.Claim == nil || c.Claim.ID != claim {
		t.Fatalf("член: %+v %v", c, err)
	}
	_, err = e.a.Captaincy(ctx, e.user("cv_x", false), tid)
	wantErr(t, err, ErrForbiddenRole)
	off, err := teamstest.SeedCity(ctx, e.owner, teamstest.City{Code: "XC", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	offCap := e.user("cv_off", false)
	hiddenTeam, err := teamstest.SeedTeam(ctx, e.owner, teamstest.Team{CityID: off, CaptainID: offCap})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.a.Captaincy(ctx, offCap, hiddenTeam)
	wantErr(t, err, ErrNotFound)
}

// TestTransferCompleteOwnTeamRace — R10 (отказ 2 ревью плана): принимающий с допуском создал свою команду в городе
// между candidacy и записью — captain_elsewhere_in_city, не 500; передача остаётся pending.
func TestTransferCompleteOwnTeamRace(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	m := e.user("or_m", true)
	tid, capID := e.squad("or", false, m)
	tr := e.start(tid, capID, m)
	e.a.hooks = &hooks{beforeComplete: func() {
		if _, err := teamstest.SeedTeam(ctx, e.owner, teamstest.Team{CityID: e.city, CaptainID: m}); err != nil {
			t.Error(err)
		}
	}}
	_, err := e.a.AcceptTransfer(ctx, m, tr.ID, visible(), "")
	wantIneligible(t, err, domain.CandidacyCaptainElsewhere)
	if n := e.count(`SELECT count(*) FROM captaincy_transfers WHERE id = $1 AND status = 'pending'`, tr.ID); n != 1 {
		t.Fatal("передача не pending")
	}
}

// allowCheck — порт условий капитанства, который разрешает всё (identitytest тестам teams недоступен — archtest).
type allowCheck string

func (c allowCheck) Name() string { return string(c) }

func (allowCheck) Check(context.Context, pgx.Tx, uuid.UUID, uuid.UUID) (string, bool, error) {
	return "", true, nil
}
