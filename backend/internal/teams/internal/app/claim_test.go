package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/teamstest"
)

// Запрос «капитан пропал» игроком (спека §3.12, R16, R8, Р59) под ролью api.

// claimTeam — команда города env со статусом status (paused — с причиной reason) и капитаном с допуском; vice — первый
// из members становится вице.
func (e *tenv) claimTeam(prefix, status, reason string, vice bool, members ...uuid.UUID) (teamID, captainID uuid.UUID) {
	e.t.Helper()
	captainID = e.user(prefix+"_cap", true)
	teamID = e.team(teamstest.Team{CaptainID: captainID, Status: status, PauseReason: reason})
	for i, m := range members {
		role := "member"
		if i == 0 && vice {
			role = "vice"
		}
		if _, err := teamstest.SeedMember(context.Background(), e.owner, teamID, m, role); err != nil {
			e.t.Fatal(err)
		}
	}
	return teamID, captainID
}

// lastActive — день последней активности игрока (users.last_seen_on → identity_read_last_active).
func (e *wenv) lastActive(uid uuid.UUID, day time.Time) {
	e.t.Helper()
	e.exec(`UPDATE users SET last_seen_on = $2::date WHERE id = $1`, uid, day.UTC().Format(time.DateOnly))
}

func reason() ClaimInput { return ClaimInput{ReasonCode: "captain_unreachable"} }

func wantNotAllowed(t *testing.T, err error, at time.Time) {
	t.Helper()
	na, ok := errors.AsType[*ClaimNotAllowedError](err)
	if !ok || !na.AvailableAt.Equal(at) {
		t.Fatalf("ошибка %v, ждали claim_not_allowed с available_at %v", err, at)
	}
}

// TestClaimAllowed — R16: пауза без капитана — вице, основание team_paused; нет вице — рядовой; вице есть — рядовой
// 403; капитан 403; посторонний 403; архивная — 404; причина вне перечисления — 422 body.reason_code enum.
func TestClaimAllowed(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	vice, m, stranger := e.user("ca_vice", false), e.user("ca_m", false), e.user("ca_x", false)
	t1, cap1 := e.claimTeam("ca1", "paused", domain.PauseCaptainBanned, true, vice, m)

	_, err := e.a.Claim(ctx, vice, t1, ClaimInput{ReasonCode: "nope"}, "")
	if fe, ok := errors.AsType[*domain.FieldError](err); !ok || fe.Field != fieldReasonCode || fe.Rule != domain.RuleEnum {
		t.Fatalf("причина вне перечисления: %v", err)
	}
	for _, who := range []uuid.UUID{m, cap1, stranger} {
		_, err := e.a.Claim(ctx, who, t1, reason(), "")
		wantErr(t, err, ErrForbiddenRole)
	}
	c, err := e.a.Claim(ctx, vice, t1, reason(), "")
	if err != nil || c.Basis != domain.ClaimBasisTeamPaused || c.Status != ClaimPending || c.TeamID != t1 ||
		c.DecidedAt != nil || !c.CreatedAt.Equal(statusNow) {
		t.Fatalf("вице на паузе captain_banned: %+v %v", c, err)
	}
	evs := e.events(t1)
	if len(evs) != 1 || !startsWith(evs[0], EventCaptaincyClaimed+` {"basis": "team_paused", "city_id"`) {
		t.Fatalf("события %v", evs)
	}

	// нет вице: рядовой при неактивном капитане (61 день) — 201 captain_inactive
	m2 := e.user("ca_m2", false)
	t2, cap2 := e.claimTeam("ca2", "", "", false, m2)
	e.lastActive(cap2, statusNow.AddDate(0, 0, -61))
	if c, err := e.a.Claim(ctx, m2, t2, reason(), ""); err != nil || c.Basis != domain.ClaimBasisCaptainInactive {
		t.Fatalf("рядовой без вице: %+v %v", c, err)
	}

	// пауза captain_deleted — team_paused, день активности не нужен
	m3 := e.user("ca_m3", false)
	t3, _ := e.claimTeam("ca3", "paused", domain.PauseCaptainDeleted, false, m3)
	if c, err := e.a.Claim(ctx, m3, t3, reason(), ""); err != nil || c.Basis != domain.ClaimBasisTeamPaused {
		t.Fatalf("пауза captain_deleted: %+v %v", c, err)
	}

	// архивная — 404 (у распущенной запросов нет)
	t4, cap4 := e.claimTeam("ca4", "archived", "", false)
	_, err = e.a.Claim(ctx, cap4, t4, reason(), "")
	wantErr(t, err, ErrNotFound)
	_, err = e.a.Claim(ctx, vice, uuid.New(), reason(), "")
	wantErr(t, err, ErrNotFound)
}

// TestClaimAllowedViceAbsent — R16 (решение 17.12): вице скрыт или в живом бане login — отсутствует: рядовой член —
// 201, сам вице, капитан и посторонний — 403; бан истёк (users.status ещё banned) или бана нет — вице присутствует:
// рядовой — 403, вице — 201.
func TestClaimAllowedViceAbsent(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	past, future := time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour)
	stranger := e.user("va_x", false)
	for _, c := range []struct {
		name   string
		setup  func(vice uuid.UUID)
		absent bool
	}{
		{"hidden", func(v uuid.UUID) {
			if err := teamstest.SetStatus(ctx, e.owner, v, "pending_deletion"); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"banned", func(v uuid.UUID) { e.ban(v, &future) }, true},
		{"banned_forever", func(v uuid.UUID) { e.ban(v, nil) }, true},
		{"ban_expired", func(v uuid.UUID) { e.ban(v, &past) }, false},
		{"captain_restricted", func(v uuid.UUID) {
			e.exec(`INSERT INTO user_restrictions (id, user_id, capability, source_id, created_at)
				VALUES ($1, $2, 'captain', $3, now())`, id.New(), v, id.New())
		}, false},
		{"present", func(uuid.UUID) {}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			vice, m := e.user("va_v_"+c.name, false), e.user("va_m_"+c.name, false)
			tid, capID := e.claimTeam("va_"+c.name, "paused", domain.PauseCaptainBanned, true, vice, m)
			c.setup(vice)
			allowed, denied := vice, m
			if c.absent {
				allowed, denied = m, vice
			}
			for _, who := range []uuid.UUID{denied, capID, stranger} {
				_, err := e.a.Claim(ctx, who, tid, reason(), "")
				wantErr(t, err, ErrForbiddenRole)
			}
			if got, err := e.a.Claim(ctx, allowed, tid, reason(), ""); err != nil || got.Status != ClaimPending ||
				e.count(`SELECT count(*) FROM team_captaincy_claims WHERE id = $1 AND claimant_id = $2`, got.ID,
					allowed) != 1 {
				t.Fatalf("запрос: %+v %v", got, err)
			}
		})
	}
}

// TestClaimInactive — Р59, R16: визит 59 дней назад — claim_not_allowed с available_at = начало суток UTC после
// last_active_on + 60 дней; за секунду до границы — тот же ответ; ровно на границе — 201 captain_inactive;
// captain_away + 61 день — 201. Наружу — только сутки.
func TestClaimInactive(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	vice := e.user("ci_vice", false)
	tid, capID := e.claimTeam("ci", "", "", true, vice)
	e.lastActive(capID, statusNow.AddDate(0, 0, -59)) // 2026-10-16
	at := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)

	_, err := e.a.Claim(ctx, vice, tid, reason(), "")
	wantNotAllowed(t, err, at)
	e.clock.Set(at.Add(-time.Second))
	_, err = e.a.Claim(ctx, vice, tid, reason(), "")
	wantNotAllowed(t, err, at)
	if n := e.count(`SELECT count(*) FROM team_captaincy_claims`); n != 0 {
		t.Fatalf("отказ записал запрос: %d", n)
	}
	e.clock.Set(at)
	if c, err := e.a.Claim(ctx, vice, tid, reason(), ""); err != nil || c.Basis != domain.ClaimBasisCaptainInactive {
		t.Fatalf("ровно available_at: %+v %v", c, err)
	}

	m := e.user("ci_m", false)
	away, capAway := e.claimTeam("ci_away", "paused", domain.PauseCaptainAway, false, m)
	e.lastActive(capAway, at.AddDate(0, 0, -61))
	if c, err := e.a.Claim(ctx, m, away, reason(), ""); err != nil || c.Basis != domain.ClaimBasisCaptainInactive {
		t.Fatalf("captain_away + 61 день: %+v %v", c, err)
	}
}

// TestClaimExists — второй открытый запрос — ErrClaimExists; после отзыва — проходит.
func TestClaimExists(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	vice := e.user("ce_vice", false)
	tid, _ := e.claimTeam("ce", "paused", domain.PauseCaptainPermitRevoked, true, vice)
	c, err := e.a.Claim(ctx, vice, tid, reason(), "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.a.Claim(ctx, vice, tid, reason(), "")
	wantErr(t, err, ErrClaimExists)
	if w, err := e.a.WithdrawClaim(ctx, vice, c.ID); err != nil || w.Status != ClaimWithdrawn || w.DecidedAt == nil {
		t.Fatalf("отзыв: %+v %v", w, err)
	}
	if _, err := e.a.Claim(ctx, vice, tid, reason(), ""); err != nil {
		t.Fatalf("после отзыва: %v", err)
	}
}

// TestClaimConcurrent — два члена команды без вице подают запрос разом (общий старт): один — запрос, второй —
// ErrClaimExists (замок команды; 23505 team_captaincy_claims_open_key — тоже claim_exists, не 500).
func TestClaimConcurrent(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	a, b := e.user("cc_a", false), e.user("cc_b", false)
	tid, _ := e.claimTeam("cc", "paused", domain.PauseCaptainBanned, false, a, b)
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, who := range []uuid.UUID{a, b} {
		wg.Go(func() {
			<-start
			_, errs[i] = e.a.Claim(ctx, who, tid, reason(), "")
		})
	}
	close(start)
	wg.Wait()
	ok, exists := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, ErrClaimExists):
			exists++
		default:
			t.Fatalf("гонка запросов: %v", err)
		}
	}
	if ok != 1 || exists != 1 || e.count(`SELECT count(*) FROM team_captaincy_claims WHERE team_id = $1`, tid) != 1 {
		t.Fatalf("успехов %d, claim_exists %d", ok, exists)
	}
}

// TestClaimConsent — R8: visible: true со старой версией — ErrConsentOutdated без записи; выбор сохраняется в запросе
// (язык — страны города, Accept-Language у операции нет); без выбора — поля пусты.
func TestClaimConsent(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	vice := e.user("cv_vice", false)
	tid, _ := e.claimTeam("cv", "paused", domain.PauseCaptainBanned, true, vice)
	_, err := e.a.Claim(ctx, vice, tid, ClaimInput{ReasonCode: "other",
		Visibility: &VisibilityInput{Visible: true, TextVersion: "2020-01-01"}}, "")
	wantErr(t, err, ErrConsentOutdated)
	c, err := e.a.Claim(ctx, vice, tid, ClaimInput{ReasonCode: "team_stalled", Visibility: visible()}, "")
	if err != nil {
		t.Fatal(err)
	}
	if c.ReasonCode != "team_stalled" || e.count(`SELECT count(*) FROM team_captaincy_claims WHERE id = $1
		AND consent_visible AND consent_version = $2 AND consent_locale = 'ru'`, c.ID, consentTest.Version) != 1 {
		t.Fatal("выбор о нике не сохранён в запросе")
	}
	if _, err := e.a.WithdrawClaim(ctx, vice, c.ID); err != nil {
		t.Fatal(err)
	}
	c2, err := e.a.Claim(ctx, vice, tid, reason(), "")
	if err != nil || e.count(`SELECT count(*) FROM team_captaincy_claims WHERE id = $1 AND consent_visible IS NULL`,
		c2.ID) != 1 {
		t.Fatalf("без выбора: %v", err)
	}
}

// TestWithdrawClaim — заявитель: pending → withdrawn, teams.claim_decided {withdrawn, close_reason: null}; чужой и
// несуществующий — ErrNotFound; повтор — ErrRequestClosed.
func TestWithdrawClaim(t *testing.T) {
	t.Parallel()
	e := newTransferEnv(t)
	ctx := context.Background()
	vice, m := e.user("cw_vice", false), e.user("cw_m", false)
	tid, capID := e.claimTeam("cw", "paused", domain.PauseCaptainBanned, true, vice, m)
	c, err := e.a.Claim(ctx, vice, tid, reason(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []uuid.UUID{m, capID} {
		_, err := e.a.WithdrawClaim(ctx, who, c.ID)
		wantErr(t, err, ErrNotFound)
	}
	_, err = e.a.WithdrawClaim(ctx, vice, uuid.New())
	wantErr(t, err, ErrNotFound)
	w, err := e.a.WithdrawClaim(ctx, vice, c.ID)
	if err != nil || w.Status != ClaimWithdrawn || w.DecidedAt == nil || !w.DecidedAt.Equal(statusNow) {
		t.Fatalf("отзыв: %+v %v", w, err)
	}
	_, err = e.a.WithdrawClaim(ctx, vice, c.ID)
	wantErr(t, err, ErrRequestClosed)
	evs := e.events(tid)
	want := EventClaimDecided + ` {"status": "withdrawn", "city_id"`
	if len(evs) != 2 || !startsWith(evs[1], want) || e.count(`SELECT count(*) FROM team_captaincy_claims
		WHERE id = $1 AND close_reason IS NULL`, c.ID) != 1 {
		t.Fatalf("события %v", evs)
	}
	teamstest.WantRecipients(t, e.owner, "teams.claim_decided withdrawn")
}

// TestWithdrawClaimVsDisband — §3.16: отзыв запроса и роспуск в обоих порядках очереди на замок команды. Порядок
// «команда → запрос»; «запрос раньше команды» в WithdrawClaim — 40P01 в порядке «роспуск, затем отзыв». Роспуск
// раньше — отзыв ErrRequestClosed (запрос закрыт team_archived).
func TestWithdrawClaimVsDisband(t *testing.T) {
	t.Parallel()
	for _, withdrawFirst := range []bool{true, false} {
		name := "disband_first"
		if withdrawFirst {
			name = "withdraw_first"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newTransferEnv(t)
			ctx := context.Background()
			vice := e.user("wd_vice", false)
			tid, capID := e.claimTeam("wd", "paused", domain.PauseCaptainBanned, true, vice)
			c, err := e.a.Claim(ctx, vice, tid, reason(), "")
			if err != nil {
				t.Fatal(err)
			}
			var teamName string
			var version int64
			if err := e.owner.QueryRow(ctx, `SELECT name, version FROM teams WHERE id = $1`, tid).Scan(&teamName,
				&version); err != nil {
				t.Fatal(err)
			}
			release := teamstest.HoldTeam(t, e.owner, tid)
			var wg sync.WaitGroup
			var withdrawErr, disbandErr error
			withdraw := func() { _, withdrawErr = e.a.WithdrawClaim(ctx, vice, c.ID) }
			disband := func() { _, disbandErr = e.a.Disband(ctx, capID, tid, version, teamName, "ru") }
			first, second := disband, withdraw
			if withdrawFirst {
				first, second = withdraw, disband
			}
			wg.Go(first)
			teamstest.WaitLockWaiters(t, e.owner, 1)
			wg.Go(second)
			teamstest.WaitLockWaiters(t, e.owner, 2)
			release()
			wg.Wait()
			noDeadlock(t, "отзыв", withdrawErr)
			noDeadlock(t, "роспуск", disbandErr)
			if disbandErr != nil {
				t.Fatalf("роспуск: %v", disbandErr)
			}
			if withdrawFirst && withdrawErr != nil || !withdrawFirst && !errors.Is(withdrawErr, ErrRequestClosed) {
				t.Fatalf("отзыв: %v", withdrawErr)
			}
		})
	}
}
