package app

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/identity"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/teamstest"
)

// queued — first и second встают в очередь на замок команды tid (HoldTeam) именно в этом порядке, затем замок
// отпускается; возвращает после обеих.
func (e *tenv) queued(tid uuid.UUID, first, second func()) {
	e.t.Helper()
	release := teamstest.HoldTeam(e.t, e.owner, tid)
	var wg sync.WaitGroup
	wg.Go(first)
	teamstest.WaitLockWaiters(e.t, e.owner, 1)
	wg.Go(second)
	teamstest.WaitLockWaiters(e.t, e.owner, 2)
	release()
	wg.Wait()
}

// TestChangeCityVsTransferAccept — §3.16: капитан переезжает с transfer_to_vice ∥ вице принимает открытую передачу этой
// же команды. Смена города раньше — передача cancelled, принятие ErrTransferClosed; принятие раньше — игрок уже не
// капитан, его ответ лишний (422 captaincy_choices), город прежний. Капитан — вице в обоих порядках, без 40P01.
func TestChangeCityVsTransferAccept(t *testing.T) {
	t.Parallel()
	for name, cityFirst := range map[string]bool{"city_first": true, "accept_first": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newTransferEnv(t)
			ctx := context.Background()
			b := e.newCity("XB", true)
			vice := e.user("va_vice", true)
			tid, capID := e.squad("va", true, vice)
			tr := e.start(tid, capID, vice)
			var cityErr, acceptErr error
			change := func() {
				cityErr = e.a.ChangeCity(ctx, capID, b, []CityChoice{{TeamID: tid, Choice: ChoiceTransferToVice}})
			}
			accept := func() { _, acceptErr = e.a.AcceptTransfer(ctx, vice, tr.ID, visible(), "") }
			if cityFirst {
				e.queued(tid, change, accept)
			} else {
				e.queued(tid, accept, change)
			}
			noDeadlock(t, "смена города", cityErr)
			noDeadlock(t, "принятие", acceptErr)
			if cityFirst {
				if cityErr != nil {
					t.Fatalf("смена города: %v", cityErr)
				}
				wantErr(t, acceptErr, ErrTransferClosed)
			} else {
				if acceptErr != nil {
					t.Fatalf("принятие: %v", acceptErr)
				}
				wantCityField(t, cityErr, fieldCaptaincyChoices, domain.RuleConflict)
			}
			if captain, v := e.captainOf(tid); captain != vice || v != nil || e.livesIn(capID, b) != cityFirst {
				t.Fatalf("капитан %v, вице %v, переехал %v", captain, v, e.livesIn(capID, b))
			}
			if n := e.count(`SELECT count(*) FROM outbox WHERE aggregate_id = $1
				AND event_type = 'teams.captain_changed'`, tid); n != 1 {
				t.Fatalf("смен капитана %d", n)
			}
		})
	}
}

// TestChangeCityVsHandoverCancel — решение 28.12 (гонка с intx.ClearHandoverInTx): принимающий переезжает ∥ капитан
// отменяет передачу awaiting_permit; заявка подана раньше передачи (handover_created = false). В обоих порядках открытой
// заявки в прежнем городе не остаётся: снятие раньше — её отзывает смена города, позже — само снятие. Держит замок
// команд передач к игроку, взятый до ChangeCityInTx.
func TestChangeCityVsHandoverCancel(t *testing.T) {
	t.Parallel()
	for name, cityFirst := range map[string]bool{"city_first": true, "cancel_first": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newTransferEnv(t)
			ctx := context.Background()
			b := e.newCity("XB", true)
			uid := e.user("vh_u", false)
			tid, capID := e.squad("vh", false, uid)
			e.application(uid, e.city)
			tr := e.start(tid, capID, uid)
			if _, err := e.a.AcceptTransfer(ctx, uid, tr.ID, visible(), ""); err != nil {
				t.Fatal(err)
			}
			var cityErr, cancelErr error
			change := func() { cityErr = e.a.ChangeCity(ctx, uid, b, nil) }
			cancel := func() { _, cancelErr = e.a.CancelTransfer(ctx, capID, tr.ID) }
			if cityFirst {
				e.queued(tid, change, cancel)
			} else {
				e.queued(tid, cancel, change)
			}
			noDeadlock(t, "смена города", cityErr)
			noDeadlock(t, "отмена", cancelErr)
			if cityErr != nil || cancelErr != nil {
				t.Fatalf("смена города: %v, отмена: %v", cityErr, cancelErr)
			}
			if n := e.count(`SELECT count(*) FROM captain_applications WHERE user_id = $1 AND status = 'pending'`,
				uid); n != 0 || !e.livesIn(uid, b) {
				t.Fatalf("открытых заявок в прежнем городе %d", n)
			}
		})
	}
}

// TestChangeCityDoubleSubmit — два одинаковых запроса разом (две вкладки, разные Idempotency-Key): второй под замком
// видит уже новый город — без ошибки и без вторых записей.
func TestChangeCityDoubleSubmit(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	b := e.newCity("XB", true)
	tid, capID := e.squad("ds", false)
	errs := make([]error, 2)
	change := func(i int) func() {
		return func() {
			errs[i] = e.a.ChangeCity(context.Background(), capID, b, []CityChoice{{TeamID: tid, Choice: ChoicePause}})
		}
	}
	e.queued(tid, change(0), change(1))
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("итоги %v", errs)
	}
	if n := e.count(`SELECT count(*) FROM outbox WHERE event_type = $1`, identity.EventCityChanged); n != 1 ||
		len(e.events(tid)) != 1 || !e.livesIn(capID, b) {
		t.Fatalf("city_changed %d, события команды %v", n, e.events(tid))
	}
}

// TestChangeCityTwoTargets — две вкладки: A → B со stay_remote ∥ A → C с transfer_to_vice. Вторая под замком видит
// игрока уже в B: команда города A не спрашивается, ответ лишний (422 captaincy_choices) — капитан и город B прежние.
func TestChangeCityTwoTargets(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	b, c := e.newCity("XB", true), e.newCity("XC", true)
	tid, capID := e.squad("tt", true, e.user("tt_vice", true))
	var first, second error
	e.queued(tid,
		func() { first = e.a.ChangeCity(ctx, capID, b, []CityChoice{{TeamID: tid, Choice: ChoiceStayRemote}}) },
		func() {
			second = e.a.ChangeCity(ctx, capID, c, []CityChoice{{TeamID: tid, Choice: ChoiceTransferToVice}})
		})
	if first != nil {
		t.Fatalf("первая: %v", first)
	}
	wantCityField(t, second, fieldCaptaincyChoices, domain.RuleConflict)
	if captain, _ := e.captainOf(tid); captain != capID || !e.livesIn(capID, b) {
		t.Fatal("вторая вкладка сменила капитана или город")
	}
}
