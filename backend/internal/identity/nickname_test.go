package identity_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/testkit/dbtest"
)

// nickUser — живой игрок с ником; id.
func nickUser(t *testing.T, owner *pgxpool.Pool, nick string) uuid.UUID {
	t.Helper()
	var id uuid.UUID
	if err := owner.QueryRow(context.Background(), `INSERT INTO users (email, email_verified_at, nickname, birth_date)
		VALUES (lower($1) || '@example.com', now(), $1, '2000-01-01') RETURNING id`, nick).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func ownerExec(t *testing.T, owner *pgxpool.Pool, q string, args ...any) {
	t.Helper()
	if _, err := owner.Exec(context.Background(), q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// quarantine — карантин ника (форма normalize_text) за прежним владельцем prev (nil — NULL) до now() + ttl.
func quarantine(t *testing.T, owner *pgxpool.Pool, nick string, prev any, ttl string) {
	t.Helper()
	ownerExec(t, owner, `INSERT INTO nickname_reservations (nickname_normalized, previous_user_id, released_at, expires_at)
		VALUES (normalize_text($1), $2, now(), now() + $3::interval)`, nick, prev, ttl)
}

type resolved struct {
	id      uuid.UUID
	current bool
	ok      bool
}

func resolveIn(t *testing.T, pool *pgxpool.Pool, nick string) resolved {
	t.Helper()
	var r resolved
	err := pgx.BeginTxFunc(context.Background(), pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		r.id, r.current, r.ok, err = identity.ResolveNickname(context.Background(), tx, nick)
		return err
	})
	if err != nil {
		t.Fatalf("ResolveNickname(%q): %v", nick, err)
	}
	return r
}

// ResolveNickname (спека players §3.6, §10.4, m13): текущий ник живого — current; живой карантин живого прежнего
// владельца — current=false; истёкший карантин, удалённый (текущий или прежний), карантин без владельца, неизвестный —
// ok=false; ник, занятый другим, — его текущий владелец; любая форма записи (регистр, двойники) — тот же аккаунт.
// Под ролями прода, которые его вызывают: api (публичная карточка) и admin (админка).
func TestResolveNickname(t *testing.T) {
	t.Parallel()
	for _, role := range []string{"api", "admin"} {
		t.Run(role, func(t *testing.T) {
			t.Parallel()
			p := dbtest.NewPoolsAs(t, role)
			striker := nickUser(t, p.Owner, "Striker")
			tomcat := nickUser(t, p.Owner, "tomcat")
			renamed := nickUser(t, p.Owner, "newname")
			quarantine(t, p.Owner, "OldName", renamed, "1 day")
			quarantine(t, p.Owner, "expiredname", renamed, "-1 second")
			taker := nickUser(t, p.Owner, "taken")
			quarantine(t, p.Owner, "taken", renamed, "1 day")
			ghost := nickUser(t, p.Owner, "ghost")
			ownerExec(t, p.Owner, `UPDATE users SET status = 'deleted' WHERE id = $1`, ghost)
			gonePrev := nickUser(t, p.Owner, "gone_new")
			ownerExec(t, p.Owner, `UPDATE users SET status = 'deleted' WHERE id = $1`, gonePrev)
			quarantine(t, p.Owner, "gone_old", gonePrev, "1 day")
			quarantine(t, p.Owner, "orphan", nil, "1 day")
			leaving := nickUser(t, p.Owner, "leaving")
			ownerExec(t, p.Owner, `UPDATE users SET status = 'pending_deletion', status_before_deletion = 'active',
				deletion_requested_at = now(), purge_at = now() + interval '30 days' WHERE id = $1`, leaving)

			for _, c := range []struct {
				name, nick string
				want       resolved
			}{
				{"текущий", "Striker", resolved{striker, true, true}},
				{"регистр", "sTRIKER", resolved{striker, true, true}},
				{"двойники кириллицей", "ТОМСАТ", resolved{tomcat, true, true}},
				{"карантин живого", "oldname", resolved{renamed, false, true}},
				{"карантин истёк", "expiredname", resolved{}},
				{"ник занят другим", "TAKEN", resolved{taker, true, true}},
				{"удалённый текущий", "ghost", resolved{}},
				{"удалённый прежний", "gone_old", resolved{}},
				{"карантин без владельца", "orphan", resolved{}},
				{"период удаления — живой", "leaving", resolved{leaving, true, true}},
				{"неизвестный", "nobody", resolved{}},
				{"пусто", "", resolved{}},
			} {
				if got := resolveIn(t, p.As, c.nick); got != c.want {
					t.Errorf("%s (%q): %+v, ждали %+v", c.name, c.nick, got, c.want)
				}
			}
		})
	}
}

// Граница карантина (TTL): expires_at = now() транзакции — истёк; на микросекунду позже — живой.
func TestResolveNicknameQuarantineBoundary(t *testing.T) {
	t.Parallel()
	pool := dbtest.NewPool(t)
	ctx := context.Background()
	owner := nickUser(t, pool, "edge_owner")
	err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO nickname_reservations (nickname_normalized, previous_user_id, released_at,
			expires_at) VALUES (normalize_text('edge_now'), $1, now(), now()),
			(normalize_text('edge_later'), $1, now(), now() + interval '1 microsecond')`, owner); err != nil {
			return err
		}
		for _, c := range []struct {
			nick string
			want resolved
		}{
			{"edge_now", resolved{}},
			{"edge_later", resolved{owner, false, true}},
		} {
			var got resolved
			var err error
			if got.id, got.current, got.ok, err = identity.ResolveNickname(ctx, tx, c.nick); err != nil {
				return err
			}
			if got != c.want {
				t.Errorf("%s: %+v, ждали %+v", c.nick, got, c.want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
