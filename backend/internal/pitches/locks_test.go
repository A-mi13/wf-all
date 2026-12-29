package pitches_test

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	pitchesintx "wf/backend/internal/pitches/intx"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/perm"
)

// Стражи порядка замков (спека §3.13; план — Global Constraints P-I3): внешняя транзакция держит FOR UPDATE поля
// (pitchestest.HoldPitch), ветки встают в очередь по одной (pitchestest.WaitLockWaiters), затем замок отпускается.
// Неверный порядок замков (подсадки в отчёте Task 9) даёт 40P01 или сироту на каждом прогоне.

// playerSvc — сервис игрока на той же базе под ролью api (решения модератора — под admin в e.as).
func (e *env) playerSvc(t *testing.T) pitches.Service {
	t.Helper()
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
	return pitches.New(pitches.Deps{DB: pool, Clock: e.clock, Geo: geo.New(pool), Media: e.media, MediaTx: e.mediaTx})
}

// noDeadlock — ни одна ветка не получила 40P01.
func noDeadlock(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if pe, ok := errors.AsType[*pgconn.PgError](err); ok && pe.Code == "40P01" {
			t.Fatalf("взаимная блокировка: %v", err)
		}
	}
}

// TestProposeVsClose — закрытие встало в очередь замка поля раньше предложения: предложение (FOR SHARE поля) ждёт
// коммита закрытия и видит closed — 409 not_published; открытых предложений к закрытому полю нет (§3.4 п. 5).
func TestProposeVsClose(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	ctx := context.Background()
	admin, player := e.decider(), e.playerSvc(t)
	author := e.captain(t, "pvc_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	capt := e.captain(t, "pvc_capt")
	mod := e.member(t, perm.Moderator, e.city)

	release := pitchestest.HoldPitch(t, e.owner, pid)
	var wg sync.WaitGroup
	var closeErr, propErr error
	wg.Go(func() {
		_, closeErr = admin.Close(ctx, act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "no_longer_exists"})
	})
	pitchestest.WaitLockWaiters(t, e.owner, 1)
	wg.Go(func() {
		_, propErr = player.ProposeEdit(ctx, capt, pid, pitches.Patch{HasParking: domain.Opt[bool]{Set: true, V: true}})
	})
	pitchestest.WaitLockWaiters(t, e.owner, 2)
	release()
	wg.Wait()
	noDeadlock(t, closeErr, propErr)
	if closeErr != nil {
		t.Fatalf("закрытие: %v", closeErr)
	}
	if propErr != nil {
		wantCode(t, propErr, http.StatusConflict, pitches.CodeNotPublished)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals e JOIN pitches p ON p.id = e.pitch_id
		WHERE p.id = $1 AND p.status = 'closed' AND e.status = 'pending'`, pid); n != 0 {
		t.Fatalf("сирот у закрытого поля: %d", n)
	}
}

// TestAcceptVsClose — закрытие и принятие одного поля: принятие ждёт поле, ничего не держа (предложение — после
// замка поля, §3.13), и получает 409 proposal_closed; без 40P01.
func TestAcceptVsClose(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	ctx := context.Background()
	admin := e.decider()
	author := e.captain(t, "avc_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	prop := e.proposal(t, pid, e.captain(t, "avc_prop").UserID, `{"has_parking": true}`, testNow)
	m1, m2 := e.member(t, perm.Moderator, e.city), e.member(t, perm.Moderator, e.city)

	release := pitchestest.HoldPitch(t, e.owner, pid)
	var wg sync.WaitGroup
	var closeErr, acceptErr error
	wg.Go(func() {
		_, closeErr = admin.Close(ctx, act(m1), pid, pitches.Decision{Version: 1, ReasonCode: "not_accessible"})
	})
	pitchestest.WaitLockWaiters(t, e.owner, 1)
	wg.Go(func() { _, acceptErr = admin.AcceptProposal(ctx, act(m2), prop, 1) })
	pitchestest.WaitLockWaiters(t, e.owner, 2)
	release()
	wg.Wait()
	noDeadlock(t, closeErr, acceptErr)
	if closeErr != nil {
		t.Fatalf("закрытие: %v", closeErr)
	}
	wantCode(t, acceptErr, http.StatusConflict, pitches.CodeProposalClosed)
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE id = $1 AND status = 'closed'`, prop); n != 1 {
		t.Fatal("предложение не закрыто")
	}
}

// TestRejectVsDeletePhoto — отклонение поля и удаление фото автором: без 40P01; фото удалено одним из двоих (строки
// нет, объект detached), второй — 404 photo_not_found.
func TestRejectVsDeletePhoto(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	ctx := context.Background()
	admin, player := e.decider(), e.playerSvc(t)
	author := e.captain(t, "rvd_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	ph := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(-time.Hour))
	mod := e.member(t, perm.Moderator, e.city)

	release := pitchestest.HoldPitch(t, e.owner, pid)
	var wg sync.WaitGroup
	var rejectErr, deleteErr error
	wg.Go(func() {
		_, rejectErr = admin.Reject(ctx, act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "not_a_pitch"})
	})
	pitchestest.WaitLockWaiters(t, e.owner, 1)
	wg.Go(func() { _, deleteErr = player.DeletePhoto(ctx, author, pid, ph, "") })
	pitchestest.WaitLockWaiters(t, e.owner, 2)
	release()
	wg.Wait()
	noDeadlock(t, rejectErr, deleteErr)
	if rejectErr != nil {
		t.Fatalf("отклонение: %v", rejectErr)
	}
	wantCode(t, deleteErr, http.StatusNotFound, pitches.CodePhotoNotFound)
	if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE object_id = $1`, ph); n != 0 {
		t.Fatal("строка фото осталась")
	}
	if n := e.count(t, `SELECT count(*) FROM media_objects WHERE id = $1 AND state = 'detached'`, ph); n != 1 {
		t.Fatal("объект не откреплён")
	}
}

// TestUseInTxVsReject — матч на поле «на проверке» и настоящее отклонение (спека §3.9). Отклонение раньше — матч ждёт
// поле и получает ErrPitchUnavailable; матч раньше — отклонение ждёт его коммита (событие отказа придёт к уже видимому
// матчу).
func TestUseInTxVsReject(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	admin, matches := e.decider(), pitchesintx.New(pitchesintx.Deps{})
	mod := e.member(t, perm.Moderator, e.city)
	author := e.captain(t, "uvr_author").UserID
	use := func(pid uuid.UUID, hold func()) (err error) {
		return db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
			if _, err := matches.UseInTx(ctx, tx, pid, author); err != nil {
				return err
			}
			hold()
			return nil
		})
	}
	reject := func(pid uuid.UUID) error {
		_, err := admin.Reject(context.Background(), act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "duplicate"})
		return err
	}

	t.Run("отклонение раньше", func(t *testing.T) {
		pid := e.pitch(t, pitchestest.Pitch{By: author})
		release := pitchestest.HoldPitch(t, e.owner, pid)
		var wg sync.WaitGroup
		var rejectErr, useErr error
		wg.Go(func() { rejectErr = reject(pid) })
		pitchestest.WaitLockWaiters(t, e.owner, 1)
		wg.Go(func() { useErr = use(pid, func() {}) })
		pitchestest.WaitLockWaiters(t, e.owner, 2)
		release()
		wg.Wait()
		if rejectErr != nil || !errors.Is(useErr, pitchesintx.ErrPitchUnavailable) {
			t.Fatalf("отклонение %v, матч %v", rejectErr, useErr)
		}
	})
	t.Run("матч раньше", func(t *testing.T) {
		pid := e.pitch(t, pitchestest.Pitch{By: author, Lat: center.Lat + 0.01, Lon: center.Lon})
		held, commit := make(chan struct{}), make(chan struct{})
		useDone, rejectDone := make(chan error, 1), make(chan error, 1)
		go func() { useDone <- use(pid, func() { close(held); <-commit }) }()
		select {
		case <-held:
		case err := <-useDone:
			t.Fatalf("матч: %v", err)
		}
		go func() { rejectDone <- reject(pid) }()
		func() { // транзакция матча завершается и при t.Fatal ожидания
			defer close(commit)
			pitchestest.WaitLockWaiters(t, e.owner, 1)
			if n := e.count(t, `SELECT count(*) FROM pitches WHERE id = $1 AND status = 'pending'`, pid); n != 1 {
				t.Error("поле отклонено до коммита матча")
			}
		}()
		if err := <-useDone; err != nil {
			t.Fatalf("матч: %v", err)
		}
		if err := <-rejectDone; err != nil {
			t.Fatalf("отклонение после матча: %v", err)
		}
	})
}
