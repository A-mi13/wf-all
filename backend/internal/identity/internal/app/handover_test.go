package app

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/identity/identitytest"
	"wf/backend/internal/identity/internal/domain"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/perm"
)

// Заявка «принимает команду» (план teams 2, Task 3; спека teams §3.10, §10.5; R2–R4): сценарии под ролью api (newEnv),
// транзакция — db.InTx с tx в ctx, как у вызывающего teams.

// handover — SubmitHandoverApplicationInTx в своей db.InTx.
func handover(e *env, uid, city, transfer, team uuid.UUID) (uuid.UUID, error) {
	var got uuid.UUID
	err := db.InTx(context.Background(), e.a.pool, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		got, err = e.a.SubmitHandoverApplicationInTx(ctx, tx, uid, city, transfer, team)
		return err
	})
	return got, err
}

// clearHandover — ClearHandoverInTx в своей db.InTx пула pool сценариев a.
func clearHandover(a *App, app, transfer uuid.UUID) error {
	return db.InTx(context.Background(), a.pool, func(ctx context.Context, tx pgx.Tx) error {
		return ClearHandoverInTx(ctx, tx, app, transfer, testNow)
	})
}

// Новая заявка в городе команды B у игрока города A: pending с пометкой (передача и команда), handover_created, формы
// нет, город заявки — B, город игрока не меняется; событие submitted версии 1, аудит подачи от игрока с городом B,
// писем нет; история своих заявок показывает пометку.
func TestSubmitHandoverNew(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "ho_new")
	transfer, team := uuid.New(), uuid.New()
	got, err := handover(e, uid, cities.other, transfer, team)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND user_id = $2 AND city_id = $3
		AND status = 'pending' AND team_handover = $4 AND team_handover_team_id = $5 AND handover_created AND version = 1
		AND is_probationary AND created_at = $6 AND proposed_format IS NULL AND note IS NULL AND phone IS NULL`,
		got, uid, cities.other, transfer, team, testNow); n != 1 {
		t.Fatal("строка заявки не та")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM users WHERE id = $1 AND city_id = $2`, uid, cities.main); n != 1 {
		t.Fatal("город игрока изменился")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM outbox WHERE event_type = $1 AND aggregate_id = $2
		AND aggregate_version = 1 AND payload->>'city_id' = $3::text`, identity.EventCaptainApplicationSubmitted, got,
		cities.other); n != 1 {
		t.Fatal("события подачи нет")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM audit_log WHERE action = $1 AND object_id = $2 AND actor_user_id = $3
		AND scope_city_id = $4`, ActionCaptainApplicationSubmitted, got, uid, cities.other); n != 1 {
		t.Fatal("аудита подачи нет")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM river_job`); n != 0 {
		t.Fatal("заявка передачи не шлёт писем")
	}
	list, _, err := e.a.ListMyCaptainApplications(context.Background(), uid, "", 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("история: %+v %v", list, err)
	}
	if h := list[0].TeamHandover; h == nil || h.TransferID != transfer || h.TeamID != team || list[0].CityID != cities.other {
		t.Fatalf("пометка в истории: %+v", list[0])
	}
}

// R4: открытая заявка в городе команды есть — пометка на ней (версия + 1, без события и аудита), новой нет;
// вторая передача на ту же заявку — пометка новая; handover_created не ставится (заявка игрока).
func TestSubmitHandoverMarksOpen(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "ho_mark")
	ctx := context.Background()
	open, err := e.a.SubmitCaptainApplication(ctx, uid, CaptainApplicationInput{Note: ptr("играю по средам")})
	if err != nil {
		t.Fatal(err)
	}
	events := func() int { return count(t, e.owner, `SELECT count(*) FROM outbox`) }
	audits := func() int { return count(t, e.owner, `SELECT count(*) FROM audit_log`) }
	ev0, au0 := events(), audits()
	t1, t2, team1, team2 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	got, err := handover(e, uid, cities.main, t1, team1)
	if err != nil || got != open.ID {
		t.Fatalf("пометка открытой: %v %v (ждали %v)", got, err, open.ID)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'pending'
		AND team_handover = $2 AND team_handover_team_id = $3 AND version = 2 AND NOT handover_created
		AND note = 'играю по средам'`, open.ID, t1, team1); n != 1 {
		t.Fatal("заявка не помечена")
	}
	if got, err := handover(e, uid, cities.main, t2, team2); err != nil || got != open.ID {
		t.Fatalf("вторая передача: %v %v", got, err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND team_handover = $2
		AND team_handover_team_id = $3 AND version = 3`, open.ID, t2, team2); n != 1 {
		t.Fatal("пометка второй передачи")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE user_id = $1`, uid); n != 1 {
		t.Fatalf("заявок %d", n)
	}
	if events() != ev0 || audits() != au0 {
		t.Fatal("пометка пишет событие или аудит")
	}
}

// Отказ — *HandoverIneligibleError с причинами и паузой; ни одной строки captain_applications от сценария, ни
// события, ни аудита (SAVEPOINT).
func TestSubmitHandoverIneligible(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		setup   func(t *testing.T, e *env, uid uuid.UUID, c captainCities)
		reasons []string
		until   *time.Time
	}{
		{"возраст", func(t *testing.T, e *env, uid uuid.UUID, _ captainCities) {
			acctExec(t, e, `UPDATE countries SET min_signup_age = 16 WHERE code = 'QA'`)
			acctExec(t, e, `UPDATE users SET birth_date = $2 WHERE id = $1`, uid, testNow.AddDate(-15, 0, -1))
		}, []string{domain.ReasonTooYoung}, nil},
		{"пауза после отказа", func(t *testing.T, e *env, uid uuid.UUID, c captainCities) {
			rejectedApp(t, e, uid, c.main, testNow.Add(-3*24*time.Hour))
		}, []string{}, ptr(testNow.Add(4 * 24 * time.Hour))},
		{"ограничение captain", func(t *testing.T, e *env, uid uuid.UUID, _ captainCities) {
			restrict(t, e, uid, "captain", nil)
		}, []string{domain.ReasonRestricted}, nil},
		{"профиль не заполнен", func(_ *testing.T, e *env, _ uuid.UUID, _ captainCities) {
			e.a.captainChecks = []identity.CaptainCheck{
				identitytest.DenyCheck(identity.CheckProfileComplete, domain.ReasonProfileIncomplete),
				identitytest.AllowCheck(identity.CheckCityCaptaincy)}
		}, []string{domain.ReasonProfileIncomplete}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			uid, cities := captaincyPlayer(t, e, "ho_inelig")
			tc.setup(t, e, uid, cities)
			apps0 := count(t, e.owner, `SELECT count(*) FROM captain_applications`)
			_, err := handover(e, uid, cities.other, uuid.New(), uuid.New())
			he, ok := errors.AsType[*HandoverIneligibleError](err)
			if !ok {
				t.Fatalf("ждали HandoverIneligibleError, получили %v", err)
			}
			if he.Reasons == nil || !slices.Equal(he.Reasons, tc.reasons) {
				t.Fatalf("причины %#v, ждали %#v", he.Reasons, tc.reasons)
			}
			if (he.AvailableAt == nil) != (tc.until == nil) || tc.until != nil && !he.AvailableAt.Equal(*tc.until) {
				t.Fatalf("available_at %v, ждали %v", he.AvailableAt, tc.until)
			}
			if n := count(t, e.owner, `SELECT count(*) FROM captain_applications`); n != apps0 {
				t.Fatal("отказ оставил заявку")
			}
			if n := count(t, e.owner, `SELECT count(*) FROM outbox`) + count(t, e.owner, `SELECT count(*) FROM audit_log`); n != 0 {
				t.Fatal("отказ оставил событие или аудит")
			}
		})
	}
}

// Допуск в городе команды уже есть — ErrAlreadyPermitted, заявки нет.
func TestSubmitHandoverPermitted(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "ho_permit")
	grantPermit(t, e, uid, cities.other)
	if _, err := handover(e, uid, cities.other, uuid.New(), uuid.New()); !errors.Is(err, ErrAlreadyPermitted) {
		t.Fatalf("ждали ErrAlreadyPermitted: %v", err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE status = 'pending'`); n != 0 {
		t.Fatal("заявка при допуске")
	}
}

// Аккаунт и город: период удаления и удалённый — ErrUserDeleted, нет аккаунта — ErrUserNotFound, нет города или
// страна выключена — ErrCityNotFound; ни одной записи.
func TestSubmitHandoverAccountAndCity(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "ho_acct")
	for name, c := range map[string]uuid.UUID{"нет города": uuid.New(), "страна выключена": cities.disabled} {
		if _, err := handover(e, uid, c, uuid.New(), uuid.New()); !errors.Is(err, ErrCityNotFound) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := handover(e, uuid.New(), cities.other, uuid.New(), uuid.New()); !errors.Is(err, identity.ErrUserNotFound) {
		t.Fatalf("нет аккаунта: %v", err)
	}
	acctExec(t, e, `UPDATE users SET status = 'pending_deletion', status_before_deletion = 'active',
		deletion_requested_at = $2, purge_at = $3 WHERE id = $1`, uid, testNow, testNow.Add(30*24*time.Hour))
	if _, err := handover(e, uid, cities.other, uuid.New(), uuid.New()); !errors.Is(err, ErrUserDeleted) {
		t.Fatalf("период удаления: %v", err)
	}
	acctExec(t, e, `UPDATE users SET status = 'deleted', status_before_deletion = NULL, deletion_requested_at = NULL,
		purge_at = NULL, deleted_at = $2 WHERE id = $1`, uid, testNow)
	if _, err := handover(e, uid, cities.other, uuid.New(), uuid.New()); !errors.Is(err, ErrUserDeleted) {
		t.Fatalf("удалённый: %v", err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications`) + count(t, e.owner, `SELECT count(*) FROM outbox`); n != 0 {
		t.Fatal("отказ что-то записал")
	}
}

// Ревью плана I8: модератор держит строку открытой заявки игрока (барьер после замка) — заявка передачи ждёт его
// коммита на замке заявки и видит итог: одобрение — ErrAlreadyPermitted, отказ — пауза 7 дней; пометки на решённой
// заявке нет, 40P01 нет.
func TestSubmitHandoverVsApprove(t *testing.T) {
	t.Parallel()
	for _, approve := range []bool{true, false} {
		name := "отказ"
		if approve {
			name = "одобрение"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := newCapEnv(t)
			ctx := context.Background()
			uid := c.player(t, "ho_race", c.c.main)
			app := c.pending(t, uid, c.c.other, testNow.Add(-time.Hour))
			owner := staffMember(perm.Owner, "Ольга", uuid.Nil)
			inside, resume := decideBarrier(c.adm)
			var wg sync.WaitGroup
			var decErr, hoErr error
			wg.Go(func() {
				if approve {
					_, decErr = c.adm.ApproveCaptainApplication(ctx, owner, app, nil)
				} else {
					_, decErr = c.adm.RejectCaptainApplication(ctx, owner, app, "insufficient_info", nil)
				}
			})
			waitInside(t, inside, resume, &wg)
			wg.Go(func() { _, hoErr = handover(c.env, uid, c.c.other, uuid.New(), uuid.New()) })
			waited := lockWaiters(t, c.owner, 1)
			close(resume)
			wg.Wait()
			if !waited {
				t.Fatalf("заявка передачи не ждала замка заявки: %v %v", decErr, hoErr)
			}
			if decErr != nil {
				t.Fatalf("решение: %v", decErr)
			}
			if approve {
				if !errors.Is(hoErr, ErrAlreadyPermitted) {
					t.Fatalf("после одобрения: %v", hoErr)
				}
			} else {
				he, ok := errors.AsType[*HandoverIneligibleError](hoErr)
				if !ok || he.AvailableAt == nil || !he.AvailableAt.Equal(domain.CooldownUntil(testNow)) {
					t.Fatalf("после отказа: %v", hoErr)
				}
			}
			if n := count(t, c.owner, `SELECT count(*) FROM captain_applications WHERE team_handover IS NOT NULL`); n != 0 {
				t.Fatal("пометка на решённой заявке")
			}
			if n := count(t, c.owner, `SELECT count(*) FROM captain_applications WHERE user_id = $1`, uid); n != 1 {
				t.Fatalf("заявок %d", n)
			}
		})
	}
}

// R3: снять пометку — только pending, помеченную именно этой передачей; созданная передачей — отзыв с событием без
// письма; повтор и чужая заявка — ничего.
func TestClearHandoverApp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "ho_clear")
	ctx := context.Background()
	open, err := e.a.SubmitCaptainApplication(ctx, uid, CaptainApplicationInput{})
	if err != nil {
		t.Fatal(err)
	}
	t1, t2 := uuid.New(), uuid.New()
	if _, err := handover(e, uid, cities.main, t1, uuid.New()); err != nil {
		t.Fatal(err)
	}
	created, err := handover(e, uid, cities.other, t2, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	// чужая передача — без изменений
	if err := clearHandover(e.a, open.ID, t2); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND team_handover = $2
		AND version = 2`, open.ID, t1); n != 1 {
		t.Fatal("чужая передача сняла пометку")
	}
	if err := clearHandover(e.a, open.ID, t1); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'pending'
		AND team_handover IS NULL AND team_handover_team_id IS NULL AND version = 3`, open.ID); n != 1 {
		t.Fatal("пометка не снята")
	}
	ev0 := count(t, e.owner, `SELECT count(*) FROM outbox`)
	if err := clearHandover(e.a, created, t2); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'withdrawn'
		AND closed_at = $2 AND version = 2`, created, testNow); n != 1 {
		t.Fatal("заявка передачи не отозвана")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM outbox WHERE event_type = $1 AND aggregate_id = $2
		AND aggregate_version = 2`, identity.EventCaptainApplicationWithdrawn, created); n != 1 {
		t.Fatal("события отзыва нет")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM river_job`); n != 0 {
		t.Fatal("отзыв передачей шлёт письмо")
	}
	// повтор — ничего
	if err := clearHandover(e.a, created, t2); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM outbox`); n != ev0+1 {
		t.Fatalf("событий %d, ждали %d", n, ev0+1)
	}
}
