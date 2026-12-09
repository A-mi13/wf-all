package pitchestest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Детерминированная точка встречи стражей замков (план pitches, Global Constraints P-I3): внешняя транзакция теста
// держит FOR UPDATE строки поля (HoldPitch), ветки запускаются по одной, и каждая ждёт, пока число ожидающих замок не
// вырастет на единицу (WaitLockWaiters); затем внешняя транзакция откатывается (release). Прецедент —
// identity/internal/app/captaincy_test.go.

// lockWaitTimeout — потолок ожидания (в зелёном прогоне выходит сразу): 5 с не хватало под нагрузкой ./task ci.
const lockWaitTimeout = 30 * time.Second

// holds — незакрытые внешние транзакции HoldPitch по пулу: WaitLockWaiters по сроку отпускает их до t.Fatal (иначе
// ветки, вставшие на замок, держали бы соединения пула до таймаута пакета; ревью плана n3).
var holds = struct {
	sync.Mutex
	byPool map[*pgxpool.Pool][]func()
}{byPool: map[*pgxpool.Pool][]func(){}}

// HoldPitch — внешняя транзакция на pool (пул владельца базы) с SELECT … FOR UPDATE строки поля pitchID; release
// откатывает её (повторный вызов — без действия; при завершении теста — сам).
func HoldPitch(t testing.TB, pool *pgxpool.Pool, pitchID uuid.UUID) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT id FROM pitches WHERE id = $1 FOR UPDATE`, pitchID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatal(err)
	}
	var once sync.Once
	release = func() { once.Do(func() { _ = tx.Rollback(context.Background()) }) }
	holds.Lock()
	holds.byPool[pool] = append(holds.byPool[pool], release)
	holds.Unlock()
	t.Cleanup(func() { // пул живёт один тест: запись реестра уходит вместе с ним
		release()
		holds.Lock()
		delete(holds.byPool, pool)
		holds.Unlock()
	})
	return release
}

// WaitLockWaiters — ждёт, пока в базе пула не меньше n запросов встанут в ожидание замка (pg_stat_activity,
// datname = current_database() AND wait_event_type = 'Lock'), не дольше 30 с. pool — пул владельца: под ролью
// admin поле ожидания чужих сессий пустое. Не дождался — сначала откатывает внешние транзакции HoldPitch этого пула,
// затем t.Fatal.
func WaitLockWaiters(t testing.TB, pool *pgxpool.Pool, n int) {
	t.Helper()
	ctx := context.Background()
	deadline := time.Now().Add(lockWaitTimeout)
	for {
		var waiting int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database()
			AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			releaseHolds(pool)
			t.Fatal(err)
		}
		if waiting >= n {
			return
		}
		if time.Now().After(deadline) {
			releaseHolds(pool)
			t.Fatalf("ожидающих замок %d, ждали %d за %s", waiting, n, lockWaitTimeout)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func releaseHolds(pool *pgxpool.Pool) {
	holds.Lock()
	rs := holds.byPool[pool]
	delete(holds.byPool, pool)
	holds.Unlock()
	for _, r := range rs {
		r()
	}
}
