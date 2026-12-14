package teams_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Принятие ∥ роспуск (спека §3.16): внешняя транзакция держит команду; роспуск встаёт в очередь первым, принятие заявки
// вторым; после отпускания роспуск закрывает заявку (cancelled), принятие видит её закрытой — 409 request_closed, без
// 40P01 и 500. Порядок «заявка раньше команды» в принятии дал бы взаимную блокировку на каждом прогоне.
func TestAcceptVsDisband(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "ad_cap")
	tm := e.create(t, s, capID, createIn("Замки"))
	req := e.request(t, tm.ID, e.player(t, "ad_app"), time.Time{})

	release := teamstest.HoldTeam(t, e.owner, tm.ID)
	disband, accept := make(chan error, 1), make(chan error, 1)
	go func() { _, err := s.Disband(ctx, capID, tm.ID, tm.Version, tm.Name, "ru"); disband <- err }()
	teamstest.WaitLockWaiters(t, e.owner, 1)
	go func() { _, err := s.AcceptRequest(ctx, capID, req); accept <- err }()
	teamstest.WaitLockWaiters(t, e.owner, 2)
	release()
	if err := <-disband; err != nil {
		t.Fatalf("роспуск: %v", err)
	}
	wantCode(t, <-accept, http.StatusConflict, teams.CodeRequestClosed)
	if st := e.reqStatus(t, req); st != "cancelled" {
		t.Fatalf("заявка %s", st)
	}
	if n := e.activeCount(t, tm.ID); n != 0 {
		t.Fatalf("активных %d", n)
	}
}
