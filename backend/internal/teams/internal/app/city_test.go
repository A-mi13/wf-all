package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/teamstest"
)

// newCity — ещё один город (своя страна code): enabled false — страна выключена, город не виден.
func (e *tenv) newCity(code string, enabled bool) uuid.UUID {
	e.t.Helper()
	c, err := teamstest.SeedCity(context.Background(), e.owner, teamstest.City{Code: code, Enabled: enabled})
	if err != nil {
		e.t.Fatal(err)
	}
	return c
}

// allowTwoTeams — снять индекс «один капитан — одна неархивная команда в городе» в клоне теста. На живой схеме двух
// таких команд не бывает, но контракт и R19 говорят о списке: «всё или ничего» проверяется и на двух.
func (e *tenv) allowTwoTeams() { e.t.Helper(); e.exec(`DROP INDEX teams_one_per_captain_per_city`) }

// inCity — команда капитана в городе city (e.team — всегда в городе env).
func (e *tenv) inCity(city, captain uuid.UUID) uuid.UUID {
	e.t.Helper()
	tid, err := teamstest.SeedTeam(context.Background(), e.owner, teamstest.Team{CityID: city, CaptainID: captain})
	if err != nil {
		e.t.Fatal(err)
	}
	return tid
}

func (e *tenv) vice(teamID, uid uuid.UUID) {
	e.t.Helper()
	if _, err := teamstest.SeedMember(context.Background(), e.owner, teamID, uid, "vice"); err != nil {
		e.t.Fatal(err)
	}
}

// application — своя открытая заявка игрока в капитаны в городе (подана до передачи: handover_created = false).
func (e *tenv) application(uid, city uuid.UUID) {
	e.t.Helper()
	e.exec(`INSERT INTO captain_applications (id, user_id, city_id, proposed_format, phone, status, created_at,
		updated_at) VALUES (gen_random_uuid(), $1, $2, '7×7', '+79990001122', 'pending', now(), now())`, uid, city)
}

func (e *tenv) livesIn(uid, city uuid.UUID) bool {
	e.t.Helper()
	return e.count(`SELECT count(*) FROM users WHERE id = $1 AND city_id = $2`, uid, city) == 1
}

// snapshot — всё, что может записать смена города: команды, передачи, запросы, заявки, аккаунты, события, аудит, письма.
func (e *tenv) snapshot() string {
	e.t.Helper()
	var parts []string
	for _, sql := range []string{
		`SELECT concat_ws(',', id, captain_id, vice_captain_id, status, pause_reason, away_since, version, updated_at)
			FROM teams ORDER BY id`,
		`SELECT concat_ws(',', id, status, decided_at) FROM captaincy_transfers ORDER BY id`,
		`SELECT concat_ws(',', id, status, team_handover, version) FROM captain_applications ORDER BY id`,
		`SELECT concat_ws(',', id, city_id, version) FROM users ORDER BY id`,
		`SELECT concat_ws(',', 'outbox', count(*)) FROM outbox`,
		`SELECT concat_ws(',', 'audit', count(*)) FROM audit_log`,
		`SELECT concat_ws(',', 'jobs', count(*)) FROM river_job`,
	} {
		rows, err := e.owner.Query(context.Background(), sql)
		if err != nil {
			e.t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			e.t.Fatal(err)
		}
		parts = append(parts, got...)
	}
	return strings.Join(parts, "\n")
}

func wantCityField(t *testing.T, err error, field, rule string) {
	t.Helper()
	if fe, ok := errors.AsType[*domain.FieldError](err); !ok || fe.Field != field || fe.Rule != rule {
		t.Fatalf("ошибка %v, ждали поле %s %s", err, field, rule)
	}
}

// TestPreviewCityChange — R19, §3.14: команды-капитанство текущего города; vice.available — candidacy (Р53); тот же
// город — пусто; невидимый город — 422 city_id.
func TestPreviewCityChange(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	b, c, off := e.newCity("XB", true), e.newCity("XC", true), e.newCity("XD", false)
	e.allowTwoTeams()
	capID := e.user("pv_cap", true)
	good, noPermit := e.user("pv_good", true), e.user("pv_noperm", false)
	t1, t2 := e.team(teamstest.Team{CaptainID: capID, Name: "Быки"}), e.team(teamstest.Team{CaptainID: capID, Name: "Волки"})
	e.inCity(b, capID)
	e.vice(t1, good)
	e.vice(t2, noPermit)

	got, err := e.a.PreviewCityChange(ctx, capID, c, "")
	if err != nil || !got.ChoicesRequired || len(got.CaptainOf) != 2 {
		t.Fatalf("превью %+v %v", got, err)
	}
	for _, tm := range got.CaptainOf {
		want := CityChangeTeam{TeamID: t1, Name: "Быки", Vice: &CityChangeVice{UserID: good, Available: true}}
		if tm.TeamID == t2 {
			want = CityChangeTeam{TeamID: t2, Name: "Волки", Vice: &CityChangeVice{UserID: noPermit}}
		}
		if tm.TeamID != want.TeamID || tm.Name != want.Name || tm.Vice == nil || *tm.Vice != *want.Vice {
			t.Fatalf("команда %+v (вице %+v), ждали %+v", tm, tm.Vice, want)
		}
	}

	// вице с допуском, но: капитан другой команды города, забанен — недоступен; скрыт (период удаления, Р48: в составе его
	// не видит никто) или вице нет — nil
	busy, hidden, banned := e.user("pv_busy", true), e.user("pv_hidden", true), e.user("pv_banned", true)
	e.team(teamstest.Team{CaptainID: busy})
	if err := teamstest.SetStatus(ctx, e.owner, hidden, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(72 * time.Hour)
	e.ban(banned, &until)
	for i, v := range []uuid.UUID{busy, hidden, banned, uuid.Nil} {
		cp := e.user(fmt.Sprintf("pv_cap%d", i), true)
		tid := e.team(teamstest.Team{CaptainID: cp})
		if v != uuid.Nil {
			e.vice(tid, v)
		}
		got, err := e.a.PreviewCityChange(ctx, cp, b, "")
		if err != nil || len(got.CaptainOf) != 1 {
			t.Fatalf("случай %d: %+v %v", i, got, err)
		}
		none := v == uuid.Nil || v == hidden
		if vc := got.CaptainOf[0].Vice; none && vc != nil || !none && (vc == nil || vc.UserID != v || vc.Available) {
			t.Fatalf("случай %d: вице %+v", i, vc)
		}
	}

	// команды прежнего города не спрашиваются: живёт в C, команды — в A и B
	e.exec(`UPDATE users SET city_id = $2 WHERE id = $1`, capID, c)
	for name, city := range map[string]uuid.UUID{"команды не в текущем городе": e.city, "тот же город": c} {
		if got, err := e.a.PreviewCityChange(ctx, capID, city, ""); err != nil || got.ChoicesRequired || len(got.CaptainOf) != 0 {
			t.Fatalf("%s: %+v %v", name, got, err)
		}
	}
	e.exec(`UPDATE users SET city_id = $2 WHERE id = $1`, capID, e.city)
	if got, err := e.a.PreviewCityChange(ctx, capID, e.city, ""); err != nil || got.ChoicesRequired || len(got.CaptainOf) != 0 {
		t.Fatalf("тот же город с командами: %+v %v", got, err)
	}
	for _, city := range []uuid.UUID{off, uuid.New()} {
		_, err := e.a.PreviewCityChange(ctx, capID, city, "")
		wantCityField(t, err, fieldCityID, domain.RuleEnum)
	}
}

// TestChangeCityChoices — R19: pause — paused/captain_away и away_since; stay_remote — команда без изменений;
// transfer_to_vice — капитан вице, прежний — член, открытая передача cancelled (пометка заявки снята), запрос закрыт,
// строки передачи нет, выбора о нике нет — капитан скрыт. Город сменён, допуск прежнего города на месте (Р41).
func TestChangeCityChoices(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	b := e.newCity("XB", true)
	moved := func(uid uuid.UUID) {
		t.Helper()
		if !e.livesIn(uid, b) {
			t.Fatal("город не сменён")
		}
		if n := e.count(`SELECT count(*) FROM outbox WHERE event_type = $1 AND aggregate_id = $2`,
			identity.EventCityChanged, uid); n != 1 {
			t.Fatalf("событий city_changed %d", n)
		}
		if n := e.count(`SELECT count(*) FROM identity_read_captain_permits WHERE user_id = $1 AND city_id = $2`, uid,
			e.city); n != 1 {
			t.Fatal("допуск прежнего города отозван")
		}
	}

	t1, c1 := e.squad("cc_pause", false)
	if err := e.a.ChangeCity(ctx, c1, b, []CityChoice{{TeamID: t1, Choice: ChoicePause}}); err != nil {
		t.Fatal(err)
	}
	moved(c1)
	if st, reason, v := e.state(t1); st != domain.StatusPaused || reason != domain.PauseCaptainAway || v != 2 {
		t.Fatalf("пауза: %s/%s v%d", st, reason, v)
	}
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND away_since = $2`, t1, statusNow); n != 1 {
		t.Fatal("away_since не now")
	}
	if evs := e.events(t1); len(evs) != 1 || !startsWith(evs[0], EventPaused) {
		t.Fatalf("события паузы %v", evs)
	}

	t2, c2 := e.squad("cc_stay", false)
	if err := e.a.ChangeCity(ctx, c2, b, []CityChoice{{TeamID: t2, Choice: ChoiceStayRemote}}); err != nil {
		t.Fatal(err)
	}
	moved(c2)
	if st, _, v := e.state(t2); st != domain.StatusActive || v != 1 || len(e.events(t2)) != 0 {
		t.Fatalf("stay_remote изменил команду: %s v%d %v", st, v, e.events(t2))
	}

	vice, m := e.user("cc_vice", true), e.user("cc_m", false)
	t3, c3 := e.squad("cc_tr", true, vice, m)
	e.application(m, e.city)
	tr := e.start(t3, c3, m)
	if _, err := e.a.AcceptTransfer(ctx, m, tr.ID, visible(), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := teamstest.SeedClaim(ctx, e.owner, t3, vice); err != nil {
		t.Fatal(err)
	}
	before := len(e.events(t3))
	if err := e.a.ChangeCity(ctx, c3, b, []CityChoice{{TeamID: t3, Choice: ChoiceTransferToVice}}); err != nil {
		t.Fatal(err)
	}
	moved(c3)
	if captain, v := e.captainOf(t3); captain != vice || v != nil {
		t.Fatalf("капитан %v, вице %v", captain, v)
	}
	for what, q := range map[string]string{
		"прежний капитан — член": `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'active'`,
		"открытая передача cancelled, новой строки нет": `SELECT count(*) FROM captaincy_transfers WHERE team_id = $1
			AND status = 'cancelled' AND from_user_id = $2 AND (SELECT count(*) FROM captaincy_transfers WHERE team_id = $1) = 1`,
		"captain_changed {via: city_change}": `SELECT count(*) FROM outbox WHERE aggregate_id = $1
			AND event_type = 'teams.captain_changed' AND payload->>'via' = 'city_change' AND payload->>'from' = $2::uuid::text`,
	} {
		if n := e.count(q, t3, c3); n != 1 {
			t.Errorf("%s: %d", what, n)
		}
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND status = 'pending'
		AND team_handover IS NULL`, m); n != 1 {
		t.Error("пометка заявки закрытой передачи не снята")
	}
	if n := e.count(`SELECT count(*) FROM team_captaincy_claims WHERE team_id = $1 AND status = 'withdrawn'
		AND close_reason = 'captain_changed'`, t3); n != 1 {
		t.Error("открытый запрос не закрыт")
	}
	if n := e.count(`SELECT count(*) FROM team_captain_consents WHERE team_id = $1`, t3); n != 0 {
		t.Error("записан выбор о нике, которого вице не делал")
	}
	var types []string
	for _, ev := range e.events(t3)[before:] {
		types = append(types, ev[:strings.IndexByte(ev, ' ')])
	}
	if want := []string{EventTransferDecided, EventVice, EventClaimDecided, EventCaptainChanged}; !slices.Equal(types, want) {
		t.Errorf("события %v, ждали %v", types, want)
	}
	if tm, err := e.a.Get(ctx, vice, t3, ""); err != nil || !tm.CaptainVisibilityNeeded {
		t.Errorf("новому капитану выбор не нужен: %+v %v", tm.Summary, err)
	}
	if tm, err := e.a.Get(ctx, e.user("cc_x", false), t3, ""); err != nil || !tm.Captain.Hidden {
		t.Errorf("новый капитан без согласия виден постороннему: %+v %v", tm.Captain, err)
	}
	teamstest.WantRecipients(t, e.owner, "teams.transfer_decided cancelled", "teams.claim_decided withdrawn")
}

// TestChangeCityAtomic — Review Focus 4: отказ на любом шаге — ни строки (snapshot), в том числе пауза второй команды
// из того же запроса и отказ identity уже после записей команд.
func TestChangeCityAtomic(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	b := e.newCity("XB", true)
	e.allowTwoTeams()
	vice := e.user("at_vice", false)
	t1, capID := e.squad("at", false)
	t2 := e.team(teamstest.Team{CaptainID: capID})
	e.vice(t2, vice)
	foreign, _ := e.squad("at_f", false)
	pause1 := CityChoice{TeamID: t1, Choice: ChoicePause}
	stay2 := CityChoice{TeamID: t2, Choice: ChoiceStayRemote}
	vice2 := CityChoice{TeamID: t2, Choice: ChoiceTransferToVice}
	refuse := func(name string, check func(error), choices ...CityChoice) {
		t.Helper()
		before := e.snapshot()
		err := e.a.ChangeCity(ctx, capID, b, choices)
		if err == nil {
			t.Fatalf("%s: прошло", name)
		}
		check(err)
		if after := e.snapshot(); after != before {
			t.Fatalf("%s: записано\nдо:\n%s\nпосле:\n%s", name, before, after)
		}
	}
	is := func(want error) func(error) { return func(err error) { t.Helper(); wantErr(t, err, want) } }
	field := func(rule string) func(error) {
		return func(err error) { t.Helper(); wantCityField(t, err, fieldCaptaincyChoices, rule) }
	}

	refuse("ответов нет", is(ErrCityChangeNeedsChoices))
	refuse("ответ на одну из двух", is(ErrCityChangeNeedsChoices), pause1)
	refuse("нет ответа и чужая команда", is(ErrCityChangeNeedsChoices), pause1, CityChoice{TeamID: foreign, Choice: ChoicePause})
	refuse("чужая команда", field(domain.RuleConflict), pause1, stay2, CityChoice{TeamID: foreign, Choice: ChoicePause})
	refuse("повтор команды", field(domain.RuleConflict), pause1, stay2, pause1)
	refuse("ответ вне списка", field(domain.RuleEnum), pause1, CityChoice{TeamID: t2, Choice: "leave"})
	refuse("вице без допуска", is(ErrChoiceUnavailable), pause1, vice2)
	refuse("вице нет", is(ErrChoiceUnavailable), CityChoice{TeamID: t1, Choice: ChoiceTransferToVice}, stay2)
	if err := teamstest.SeedPermit(ctx, e.owner, vice, e.city); err != nil {
		t.Fatal(err)
	}
	if err := teamstest.SetStatus(ctx, e.owner, vice, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	refuse("вице скрыт", is(ErrChoiceUnavailable), pause1, vice2)
	if err := teamstest.SetStatus(ctx, e.owner, vice, "active"); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(72 * time.Hour)
	e.ban(vice, &until)
	refuse("вице забанен", is(ErrChoiceUnavailable), pause1, vice2)
}

// TestChangeCityRefusedByIdentity — отказ identity после записей команд (страна выключена или аккаунт удалён между
// проверкой города и транзакцией): 422 city_id и ErrUserGone, пауза и смена капитана откатились.
func TestChangeCityRefusedByIdentity(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		spoil string
		check func(*testing.T, error)
	}{
		"страна выключена": {`UPDATE countries SET is_enabled = false WHERE code = 'XB' AND $1::uuid IS NOT NULL`,
			func(t *testing.T, err error) { t.Helper(); wantCityField(t, err, fieldCityID, domain.RuleEnum) }},
		"аккаунт удалён": {`UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`,
			func(t *testing.T, err error) { t.Helper(); wantErr(t, err, ErrUserGone) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newTransferEnv(t)
			b := e.newCity("XB", true)
			vice := e.user("ri_vice", true)
			tid, capID := e.squad("ri", true, vice)
			var before string
			e.a.hooks = &hooks{beforeCityLocks: func() { e.exec(tc.spoil, capID); before = e.snapshot() }}
			err := e.a.ChangeCity(context.Background(), capID, b, []CityChoice{{TeamID: tid, Choice: ChoiceTransferToVice}})
			tc.check(t, err)
			if after := e.snapshot(); after != before {
				t.Fatalf("записано\nдо:\n%s\nпосле:\n%s", before, after)
			}
		})
	}
}

// TestChangeCityViceRace — вице создал свою команду города между проверкой и записью (23505 одного капитана в городе):
// ErrChoiceUnavailable, не 500; город прежний.
func TestChangeCityViceRace(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	b := e.newCity("XB", true)
	vice := e.user("vr_vice", true)
	tid, capID := e.squad("vr", true, vice)
	e.a.hooks = &hooks{beforeComplete: func() { e.team(teamstest.Team{CaptainID: vice}) }}
	err := e.a.ChangeCity(context.Background(), capID, b, []CityChoice{{TeamID: tid, Choice: ChoiceTransferToVice}})
	wantErr(t, err, ErrChoiceUnavailable)
	if captain, _ := e.captainOf(tid); captain != capID || !e.livesIn(capID, e.city) {
		t.Fatal("капитан или город сменились")
	}
}

// TestChangeCityNoTeams — §3.14, R21: не капитан (вице не спрашивается) — город сменён, открытая обычная заявка
// прежнего города withdrawn, заявка «принимает команду» — нет.
func TestChangeCityNoTeams(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	b, c := e.newCity("XB", true), e.newCity("XC", true)
	uid := e.user("nt_u", false)
	tid, capID := e.squad("nt", true, uid)
	e.exec(`UPDATE users SET city_id = $2 WHERE id = $1`, uid, b)
	e.application(uid, b)
	tr := e.start(tid, capID, uid)
	if _, err := e.a.AcceptTransfer(ctx, uid, tr.ID, visible(), ""); err != nil {
		t.Fatal(err)
	}
	if err := e.a.ChangeCity(ctx, uid, c, nil); err != nil {
		t.Fatal(err)
	}
	if !e.livesIn(uid, c) {
		t.Fatal("город не сменён")
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND city_id = $2
		AND status = 'withdrawn'`, uid, b); n != 1 {
		t.Fatal("обычная заявка прежнего города не отозвана")
	}
	if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND team_handover = $2
		AND status = 'pending'`, uid, tr.ID); n != 1 {
		t.Fatal("заявка «принимает команду» отозвана")
	}
}

// TestChangeCityKeepsHandover — Р42, R21 (решение 28.12): передача awaiting_permit и помеченная ею заявка в прежнем
// городе (поданная раньше передачи) после смены города прежние, команда без изменений, ответа по ней не нужно.
func TestChangeCityKeepsHandover(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	b := e.newCity("XB", true)
	uid := e.user("kh_u", false)
	tid, capID := e.squad("kh", false, uid)
	e.application(uid, e.city)
	tr := e.start(tid, capID, uid)
	if _, err := e.a.AcceptTransfer(ctx, uid, tr.ID, visible(), ""); err != nil {
		t.Fatal(err)
	}
	if got, err := e.a.PreviewCityChange(ctx, uid, b, ""); err != nil || len(got.CaptainOf) != 0 {
		t.Fatalf("команда передачи в превью: %+v %v", got, err)
	}
	events := len(e.events(tid))
	if err := e.a.ChangeCity(ctx, uid, b, nil); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM captaincy_transfers tr JOIN captain_applications a ON a.id = tr.application_id
		WHERE tr.id = $1 AND tr.status = 'awaiting_permit' AND a.status = 'pending' AND a.team_handover = tr.id
		AND a.city_id = $2`, tr.ID, e.city); n != 1 {
		t.Fatal("передача или помеченная заявка изменились")
	}
	if _, _, v := e.state(tid); v != 1 || len(e.events(tid)) != events || !e.livesIn(uid, b) {
		t.Fatalf("команда передачи тронута (v%d) или город прежний", v)
	}
}

// TestChangeCitySameCity — ревью плана m4: тот же город — без ошибки и записей, ответов не требует; присланные ответы
// не применяются (повтор уже прошедшего запроса с новым ключом).
func TestChangeCitySameCity(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	tid, capID := e.squad("sc", false)
	before := e.snapshot()
	for _, choices := range [][]CityChoice{nil, {{TeamID: tid, Choice: ChoicePause}}} {
		if err := e.a.ChangeCity(context.Background(), capID, e.city, choices); err != nil {
			t.Fatal(err)
		}
		if after := e.snapshot(); after != before {
			t.Fatalf("записано\nдо:\n%s\nпосле:\n%s", before, after)
		}
	}
}

// TestChangeCityNewCaptaincyUnderLock — ревью плана m9: между чтением набора и замками игрок стал капитаном команды
// города — ErrCityChangeNeedsChoices, город прежний; и с ответом по ней: её замок не взят по порядку id, клиент
// перечитывает превью.
func TestChangeCityNewCaptaincyUnderLock(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	b := e.newCity("XB", true)
	uid := e.user("nc_u", true)
	tid, _ := e.squad("nc", false, uid)
	e.a.hooks = &hooks{beforeCityLocks: func() { e.exec(`UPDATE teams SET captain_id = $2 WHERE id = $1`, tid, uid) }}
	for _, choices := range [][]CityChoice{nil, {{TeamID: tid, Choice: ChoicePause}}} {
		e.exec(`UPDATE teams SET captain_id = (SELECT id FROM users WHERE nickname = 'nc_cap') WHERE id = $1`, tid)
		wantErr(t, e.a.ChangeCity(ctx, uid, b, choices), ErrCityChangeNeedsChoices)
		if st, _, v := e.state(tid); !e.livesIn(uid, e.city) || st != domain.StatusActive || v != 1 {
			t.Fatalf("город сменён или команда тронута: %s v%d", st, v)
		}
	}
}
