package intx_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/intx"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/testkit/dbtest"
)

// env — клон базы: owner — посев, as — роль прода.
type env struct {
	t     *testing.T
	owner *pgxpool.Pool
	as    *pgxpool.Pool
	city  uuid.UUID
}

func newEnv(t *testing.T, role string) *env {
	t.Helper()
	p := dbtest.NewPoolsAs(t, role)
	city, err := pitchestest.SeedCity(context.Background(), p.Owner, pitchestest.City{Code: "XA", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return &env{t: t, owner: p.Owner, as: p.As, city: city}
}

func (e *env) user(nick string) uuid.UUID {
	e.t.Helper()
	uid, err := pitchestest.SeedUser(context.Background(), e.owner, nick)
	if err != nil {
		e.t.Fatal(err)
	}
	return uid
}

func (e *env) pitch(p pitchestest.Pitch) uuid.UUID {
	e.t.Helper()
	p.CityID, p.Lat, p.Lon = e.city, 45.0, 41.9
	pid, err := pitchestest.SeedPitch(context.Background(), e.owner, p)
	if err != nil {
		e.t.Fatal(err)
	}
	return pid
}

// use — UseInTx в своей закоммиченной db.InTx.
func (e *env) use(x *intx.Tx, pitchID, userID uuid.UUID) (ref intx.PitchRef, err error) {
	err = db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		ref, err = x.UseInTx(ctx, tx, pitchID, userID)
		return err
	})
	return ref, err
}

func with(a ...pitches.PitchAccess) *intx.Tx { return intx.New(intx.Deps{PitchAccess: a}) }

// TestUseInTx — статус поля × автор, посторонний, «по делу» (спека pitches §3.9, §10.2): опубликованное — всем, на
// проверке — автору и «по делу», прочее и несуществующее — одна ErrPitchUnavailable (и там, где карточка видна).
func TestUseInTx(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	author, stranger, related := e.user("use_author"), e.user("use_stranger"), e.user("use_related")
	main := e.pitch(pitchestest.Pitch{By: author, Status: "published"})
	for _, tc := range []struct {
		name                      string
		pitch                     pitchestest.Pitch
		author, stranger, related bool
	}{
		{"опубликовано", pitchestest.Pitch{Status: "published"}, true, true, true},
		{"на проверке", pitchestest.Pitch{Status: "pending"}, true, false, true},
		{"отклонено", pitchestest.Pitch{Status: "rejected"}, false, false, false},
		{"закрыто", pitchestest.Pitch{Status: "closed"}, false, false, false},
		{"слито опубликованным", pitchestest.Pitch{Status: "merged", Reviewed: true, MergedInto: main}, false, false, false},
		{"слито с проверки", pitchestest.Pitch{Status: "merged", MergedInto: main}, false, false, false},
	} {
		tc.pitch.By = author
		pid := e.pitch(tc.pitch)
		x := with(pitchestest.RelatedTo(related, pid))
		for _, who := range []struct {
			name string
			id   uuid.UUID
			ok   bool
		}{{"автор", author, tc.author}, {"посторонний", stranger, tc.stranger}, {"по делу", related, tc.related}} {
			ref, err := e.use(x, pid, who.id)
			switch {
			case !who.ok && !errors.Is(err, intx.ErrPitchUnavailable):
				t.Errorf("%s, %s: %v, ждали ErrPitchUnavailable", tc.name, who.name, err)
			case !who.ok && ref != intx.PitchRef{}:
				t.Errorf("%s, %s: с отказом отдано %+v", tc.name, who.name, ref)
			case who.ok && (err != nil || ref != intx.PitchRef{ID: pid, CityID: e.city, Status: tc.pitch.Status,
				Bookable: true, Version: 1}):
				t.Errorf("%s, %s: %+v %v", tc.name, who.name, ref, err)
			}
		}
	}
	if _, err := e.use(with(), uuid.New(), author); !errors.Is(err, intx.ErrPitchUnavailable) {
		t.Fatalf("нет поля: %v", err)
	}
	free := e.pitch(pitchestest.Pitch{By: author, Status: "published"})
	if _, err := e.owner.Exec(context.Background(), `UPDATE pitches SET bookable = false, version = 4 WHERE id = $1`,
		free); err != nil {
		t.Fatal(err)
	}
	if ref, err := e.use(with(), free, stranger); err != nil || ref.Bookable || ref.Version != 4 {
		t.Fatalf("без брони: %+v %v", ref, err)
	}
	// FOR SHARE требует права UPDATE хотя бы на один столбец: у worker оно колоночное
	for _, role := range []string{"worker", "admin"} {
		t.Run("роль "+role, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t, role)
			u := e.user("use_role")
			if _, err := e.use(with(), e.pitch(pitchestest.Pitch{By: u}), u); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestUseInTxPortError — сбой порта «по делу» и обрыв запроса — своя ошибка, а не «поле недоступно»; опубликованному
// полю и автору порт не нужен.
func TestUseInTxPortError(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	boom := errors.New("сосед недоступен")
	x := with(pitchestest.FailingAccess(boom))
	author, stranger := e.user("pe_author"), e.user("pe_stranger")
	pending := e.pitch(pitchestest.Pitch{By: author})
	if _, err := e.use(x, pending, stranger); !errors.Is(err, boom) || errors.Is(err, intx.ErrPitchUnavailable) {
		t.Fatalf("сбой порта: %v", err)
	}
	if _, err := e.use(x, pending, author); err != nil {
		t.Fatalf("автор: %v", err)
	}
	if _, err := e.use(x, e.pitch(pitchestest.Pitch{By: author, Status: "published"}), stranger); err != nil {
		t.Fatalf("опубликованное: %v", err)
	}
	err := db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		_, err := x.UseInTx(canceled, tx, pending, author)
		return err
	})
	if !errors.Is(err, context.Canceled) || errors.Is(err, intx.ErrPitchUnavailable) {
		t.Fatalf("отмена: %v", err)
	}
}

// TestNewNilPort — пустой порт — отказ сборки, а не паника в запросе (как у pitches.New).
func TestNewNilPort(t *testing.T) {
	t.Parallel()
	defer func() {
		if recover() == nil {
			t.Fatal("New с пустым портом не отказал")
		}
	}()
	with(nil)
}

// TestIntxTxMismatch — tx другого db.InTx и ctx без транзакции — отказ; SAVEPOINT той же транзакции — можно.
func TestIntxTxMismatch(t *testing.T) {
	t.Parallel()
	e := newEnv(t, "api")
	x, u := with(), e.user("mm_user")
	pid := e.pitch(pitchestest.Pitch{By: u, Status: "published"})
	if err := db.InTx(context.Background(), e.as, func(ctx context.Context, tx pgx.Tx) error {
		if err := db.InTx(context.Background(), e.as, func(_ context.Context, other pgx.Tx) error {
			if _, err := x.UseInTx(ctx, other, pid, u); !errors.Is(err, intx.ErrTxMismatch) {
				t.Errorf("tx другого db.InTx: %v", err)
			}
			return nil
		}); err != nil {
			return err
		}
		if _, err := x.UseInTx(context.Background(), tx, pid, u); !errors.Is(err, intx.ErrTxMismatch) {
			t.Errorf("ctx без транзакции: %v", err)
		}
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := x.UseInTx(ctx, sp, pid, u); err != nil {
			t.Errorf("под SAVEPOINT: %v", err)
		}
		return sp.Rollback(ctx)
	}); err != nil {
		t.Fatal(err)
	}
}
