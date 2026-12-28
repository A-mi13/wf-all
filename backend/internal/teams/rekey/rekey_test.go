package rekey_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/keys"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/rekey"
	"wf/backend/internal/teams/teamstest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

func genKey(t *testing.T) string {
	t.Helper()
	k, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func ringOf(t *testing.T, encoded ...string) *keys.Ring {
	t.Helper()
	r, err := keys.NewRing(encoded)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// fixture — город и команды с капитанами посевом (пул владельца).
type fixture struct {
	owner *pgxpool.Pool
	city  uuid.UUID
	n     int
}

func newFixture(t *testing.T, owner *pgxpool.Pool) *fixture {
	t.Helper()
	city, err := teamstest.SeedCity(context.Background(), owner, teamstest.City{Code: "RK", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{owner: owner, city: city}
}

// team — команда с капитаном; ссылка на ней с кодом под кольцом ring; id команды, капитана и код.
func (f *fixture) team(t *testing.T, ring *keys.Ring) (teamID, capID uuid.UUID, code string) {
	t.Helper()
	ctx := context.Background()
	f.n++
	capID, err := teamstest.SeedUser(ctx, f.owner, teamstest.User{Nick: "rk_cap_" + strconv.Itoa(f.n), CityID: f.city})
	if err != nil {
		t.Fatal(err)
	}
	teamID, err = teamstest.SeedTeam(ctx, f.owner, teamstest.Team{CityID: f.city, CaptainID: capID})
	if err != nil {
		t.Fatal(err)
	}
	code, err = teamstest.SeedLinkCode(ctx, f.owner, ring, teamID, capID, "direct", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return teamID, capID, code
}

// row — шифротекст и ключ ссылки команды.
func (f *fixture) row(t *testing.T, teamID uuid.UUID) ([]byte, string) {
	t.Helper()
	var enc []byte
	var kid string
	if err := f.owner.QueryRow(context.Background(), `SELECT code_enc, key_id FROM team_invite_links WHERE team_id = $1`,
		teamID).Scan(&enc, &kid); err != nil {
		t.Fatal(err)
	}
	return enc, kid
}

// opens — шифротекст строки открывается кольцом ring и равен code.
func (f *fixture) opens(t *testing.T, ring *keys.Ring, teamID uuid.UUID, code string) bool {
	t.Helper()
	enc, kid := f.row(t, teamID)
	pt, err := ring.Open(enc, kid, teamstest.InviteAAD(teamID))
	return err == nil && string(pt) == code
}

// Перешифровка (R18, §11.1a) под ролью api: три ссылки под старым ключом → Resealed 3, коды те же, ключ — текущий;
// dryRun ничего не пишет; строка под ключом не из кольца — Failed 1 и журнал с team_id и key_id без кода; строка под
// текущим ключом не считается.
func TestRekey(t *testing.T) {
	t.Parallel()
	pools := dbtest.NewPoolsAs(t, "api")
	ctx := context.Background()
	f := newFixture(t, pools.Owner)
	oldKey, newKey, lostKey := genKey(t), genKey(t), genKey(t)
	oldRing, rotated, lost := ringOf(t, oldKey), ringOf(t, newKey, oldKey), ringOf(t, lostKey)
	type link struct {
		team uuid.UUID
		code string
	}
	var olds []link
	for range 3 {
		tid, _, code := f.team(t, oldRing)
		olds = append(olds, link{tid, code})
	}
	lostTeam, _, lostCode := f.team(t, lost)
	curTeam, _, curCode := f.team(t, rotated)
	var buf bytes.Buffer
	d := rekey.Deps{Pool: pools.As, Ring: rotated, Log: slog.New(slog.NewTextHandler(&buf, nil))}

	rep, err := rekey.Run(ctx, d, true)
	if err != nil || rep != (rekey.Report{Scanned: 4, Failed: 1}) {
		t.Fatalf("dry-run: %v %+v", err, rep)
	}
	for _, l := range olds {
		if _, kid := f.row(t, l.team); kid != oldRing.CurrentID() {
			t.Fatalf("dry-run записал: %s", kid)
		}
	}

	buf.Reset()
	rep, err = rekey.Run(ctx, d, false)
	if err != nil || rep != (rekey.Report{Scanned: 4, Resealed: 3, Failed: 1}) {
		t.Fatalf("перешифровка: %v %+v", err, rep)
	}
	onlyNew := ringOf(t, newKey)
	for _, l := range olds {
		if !f.opens(t, onlyNew, l.team, l.code) {
			t.Fatalf("ссылка %s не под новым ключом или код другой", l.team)
		}
	}
	if !f.opens(t, lost, lostTeam, lostCode) || !f.opens(t, onlyNew, curTeam, curCode) {
		t.Fatal("строка с чужим ключом или текущая изменилась")
	}
	logged := buf.String()
	if !strings.Contains(logged, lostTeam.String()) || !strings.Contains(logged, lost.CurrentID()) ||
		strings.Contains(logged, lostCode) {
		t.Fatalf("журнал: %q", logged)
	}
	if rep, err := rekey.Run(ctx, d, false); err != nil || rep != (rekey.Report{Scanned: 1, Failed: 1}) {
		t.Fatalf("повтор: %v %+v", err, rep)
	}
}

// reissue — перевыпуск ссылки внешней транзакцией теста (как IssueLink: новый код, текущий ключ ring); новый код.
func reissue(ctx context.Context, t *testing.T, tx pgx.Tx, ring *keys.Ring, teamID uuid.UUID) string {
	t.Helper()
	code := base64.RawURLEncoding.EncodeToString(teamID[:]) // 16 байт — та же форма, что у кода IssueLink
	h := sha256.Sum256([]byte(code))
	enc, kid, err := ring.Seal([]byte(code), teamstest.InviteAAD(teamID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE team_invite_links SET code_hash = $2, code_enc = $3, key_id = $4 WHERE team_id = $1`,
		teamID, h[:], enc, kid); err != nil {
		t.Fatal(err)
	}
	return code
}

// holdLink — внешняя транзакция держит строку ссылки команды (FOR UPDATE); откат — при завершении теста.
func holdLink(ctx context.Context, t *testing.T, owner *pgxpool.Pool, teamID uuid.UUID) pgx.Tx {
	t.Helper()
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(ctx, `SELECT team_id FROM team_invite_links WHERE team_id = $1 FOR UPDATE`, teamID); err != nil {
		t.Fatal(err)
	}
	return tx
}

// Перешифровка ∥ перевыпуск (R18, ревью плана I7): внешняя транзакция держит строку ссылки, rekey встаёт в очередь на
// условный UPDATE, перевыпуск под внешней транзакцией коммитится — строка под новым кодом (её hash и шифротекст),
// превью нового кода — 200, Skipped 1. То же для перешифровки при чтении (Link) против перевыпуска: чтение отдаёт
// новый код. UPDATE «только по team_id» записал бы шифротекст старого кода под hash нового.
func TestRekeyVsReissue(t *testing.T) {
	t.Parallel()
	pools := dbtest.NewPoolsAs(t, "api")
	ctx := context.Background()
	f := newFixture(t, pools.Owner)
	oldKey, newKey := genKey(t), genKey(t)
	oldRing, rotated := ringOf(t, oldKey), ringOf(t, newKey, oldKey)
	clk := clocktest.New(time.Now().UTC())
	svc := teams.New(teams.Deps{DB: pools.As, Clock: clk, Geo: geo.New(pools.As), InviteKeys: rotated,
		Identity: teamstest.Identity(t, pools.As, clk)})

	// rekey.Run
	teamID, _, _ := f.team(t, oldRing)
	tx := holdLink(ctx, t, pools.Owner, teamID)
	type res struct {
		rep rekey.Report
		err error
	}
	done := make(chan res, 1)
	go func() {
		rep, err := rekey.Run(ctx, rekey.Deps{Pool: pools.As, Ring: rotated, Log: slog.New(slog.DiscardHandler)}, false)
		done <- res{rep, err}
	}()
	teamstest.WaitLockWaiters(t, pools.Owner, 1)
	code := reissue(ctx, t, tx, rotated, teamID)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.err != nil || r.rep != (rekey.Report{Scanned: 1, Skipped: 1}) {
		t.Fatalf("rekey ∥ перевыпуск: %v %+v", r.err, r.rep)
	}
	if !f.opens(t, rotated, teamID, code) {
		t.Fatal("шифротекст строки — не код перевыпуска")
	}
	if p, err := svc.PreviewInvite(ctx, code, "ru"); err != nil || !p.Valid {
		t.Fatalf("превью нового кода: %v", err)
	}

	// Link (перешифровка при чтении)
	t2, cap2, _ := f.team(t, oldRing)
	tx2 := holdLink(ctx, t, pools.Owner, t2)
	type linkRes struct {
		l   teams.InviteLink
		err error
	}
	got := make(chan linkRes, 1)
	go func() { l, err := svc.Link(ctx, cap2, t2); got <- linkRes{l, err} }()
	teamstest.WaitLockWaiters(t, pools.Owner, 1)
	code2 := reissue(ctx, t, tx2, rotated, t2)
	if err := tx2.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	lr := <-got
	if lr.err != nil || lr.l.Code != code2 {
		t.Fatalf("Link ∥ перевыпуск: %v %q, ждали код перевыпуска", lr.err, lr.l.Code)
	}
	if !f.opens(t, rotated, t2, code2) {
		t.Fatal("шифротекст строки — не код перевыпуска (Link)")
	}
}
