package teams_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/keys"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// genKey — новый ключ кольца в форме окружения.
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

// linkRow — шифротекст, ключ и hash ссылки команды (пулом владельца).
func (e *env) linkRow(t *testing.T, teamID uuid.UUID) (enc []byte, keyID string, hash []byte) {
	t.Helper()
	if err := e.owner.QueryRow(context.Background(), `SELECT code_enc, key_id, code_hash FROM team_invite_links
		WHERE team_id = $1`, teamID).Scan(&enc, &keyID, &hash); err != nil {
		t.Fatal(err)
	}
	return enc, keyID, hash
}

// Выпуск и чтение (§3.4, П8, R18): капитан и вице; выпуск гасит прежний код (превью старого — invite_invalid); чтение
// отдаёт тот же код дважды; ссылка — /t/<slug>#invite=<код>, срок 30 дней; член и посторонний — 403; режим вне
// перечисления — 422; отзыв — чтение и превью invite_invalid; веб не настроен — url nil.
func TestLinkIssueAndGet(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "li_cap", teamstest.Team{})
	vice, member, stranger := e.player(t, "li_vice"), e.player(t, "li_m"), e.player(t, "li_s")
	e.member(t, teamID, vice, "vice")
	e.member(t, teamID, member, "member")
	var slug string
	if err := e.owner.QueryRow(ctx, `SELECT slug FROM teams WHERE id = $1`, teamID).Scan(&slug); err != nil {
		t.Fatal(err)
	}

	l1, err := s.IssueLink(ctx, capID, teamID, "request")
	if err != nil {
		t.Fatal(err)
	}
	if len(l1.Code) != 22 || l1.Mode != "request" || l1.URL == nil ||
		*l1.URL != "https://wf.example/t/"+slug+"#invite="+l1.Code || !l1.CreatedAt.Equal(testNow) ||
		!l1.ExpiresAt.Equal(testNow.Add(30*24*time.Hour)) {
		t.Fatalf("ссылка %+v", l1)
	}
	for _, who := range []uuid.UUID{capID, capID, vice} {
		got, err := s.Link(ctx, who, teamID)
		if err != nil || got.Code != l1.Code || got.URL == nil || *got.URL != *l1.URL || got.Mode != l1.Mode ||
			!got.ExpiresAt.Equal(l1.ExpiresAt) {
			t.Fatalf("чтение: %v %+v", err, got)
		}
	}
	for _, who := range []uuid.UUID{member, stranger} {
		_, err := s.IssueLink(ctx, who, teamID, "direct")
		wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
		_, err = s.Link(ctx, who, teamID)
		wantCode(t, err, http.StatusForbidden, teams.CodeForbiddenRole)
		wantCode(t, s.RevokeLink(ctx, who, teamID), http.StatusForbidden, teams.CodeForbiddenRole)
	}
	_, err = s.IssueLink(ctx, capID, teamID, "open")
	wantField(t, err, "body.mode", "enum")
	_, err = s.IssueLink(ctx, capID, uuid.Must(uuid.NewV7()), "direct")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)

	l2, err := s.IssueLink(ctx, vice, teamID, "direct")
	if err != nil || l2.Code == l1.Code || l2.Mode != "direct" {
		t.Fatalf("перевыпуск: %v %+v", err, l2)
	}
	_, err = s.PreviewInvite(ctx, l1.Code, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeInviteInvalid)
	p, err := s.PreviewInvite(ctx, l2.Code, "en")
	if err != nil || !p.Valid || p.Mode != "direct" || p.Team.Name == "" || p.Team.CityName != "Город XA" ||
		p.Team.ActiveCount != 3 || p.Team.PrimaryFormat != "7x7" {
		t.Fatalf("превью: %v %+v", err, p)
	}

	if err := s.RevokeLink(ctx, vice, teamID); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeLink(ctx, capID, teamID); err != nil {
		t.Fatalf("повтор отзыва: %v", err)
	}
	_, err = s.Link(ctx, capID, teamID)
	wantCode(t, err, http.StatusNotFound, teams.CodeInviteInvalid)
	_, err = s.PreviewInvite(ctx, l2.Code, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeInviteInvalid)

	noWeb := teams.New(teams.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), Consent: consentV1, InviteKeys: e.ring,
		Identity: e.idtx})
	l3, err := noWeb.IssueLink(ctx, capID, teamID, "request")
	if err != nil || l3.URL != nil {
		t.Fatalf("без веба: %v %+v", err, l3)
	}
}

// Открытого кода в базе нет (П8, спека §12): code_enc ≠ код и не содержит его подстрокой, code_hash = sha256(кода),
// в outbox кода нет.
func TestLinkNoPlainCode(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	teamID, capID := e.squad(t, "lp_cap", teamstest.Team{})
	l, err := s.IssueLink(ctx, capID, teamID, "direct")
	if err != nil {
		t.Fatal(err)
	}
	enc, keyID, hash := e.linkRow(t, teamID)
	sum := sha256.Sum256([]byte(l.Code))
	if bytes.Contains(enc, []byte(l.Code)) || !bytes.Equal(hash, sum[:]) || keyID != e.ring.CurrentID() {
		t.Fatalf("строка ссылки: enc содержит код %v, hash %x, ключ %s", bytes.Contains(enc, []byte(l.Code)), hash, keyID)
	}
	if n := e.count(t, `SELECT count(*) FROM team_invite_links WHERE position(convert_to($1, 'UTF8') IN code_enc) > 0`,
		l.Code); n != 0 {
		t.Fatal("код подстрокой в code_enc")
	}
	if n := e.count(t, `SELECT count(*) FROM outbox WHERE payload::text LIKE '%' || $1 || '%'`, l.Code); n != 0 {
		t.Fatal("код в outbox")
	}
}

// Перешифровка при чтении (R18, §11.1a): ссылка под старым ключом, кольцо [new, old] — чтение отдаёт тот же код, ключ
// строки стал new; кольцо без ключа строки — 404 invite_invalid и запись журнала с team_id и key_id без кода.
func TestLinkRekeyOnRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ctx := context.Background()
	oldKey, newKey := genKey(t), genKey(t)
	oldRing, rotated, onlyNew := ringOf(t, oldKey), ringOf(t, newKey, oldKey), ringOf(t, newKey)
	teamID, capID := e.squad(t, "lr_cap", teamstest.Team{})
	l, err := e.svcRing(oldRing).IssueLink(ctx, capID, teamID, "request")
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.svcRing(rotated).Link(ctx, capID, teamID)
	if err != nil || got.Code != l.Code {
		t.Fatalf("чтение после ротации: %v %+v", err, got)
	}
	enc, keyID, _ := e.linkRow(t, teamID)
	if keyID != rotated.CurrentID() {
		t.Fatalf("ключ строки %s, ждали %s", keyID, rotated.CurrentID())
	}
	if pt, err := onlyNew.Open(enc, keyID, teamstest.InviteAAD(teamID)); err != nil || string(pt) != l.Code {
		t.Fatalf("шифротекст новым ключом: %v", err)
	}

	t2, cap2 := e.squad(t, "lr_cap2", teamstest.Team{})
	l2, err := e.svcRing(oldRing).IssueLink(ctx, cap2, t2, "direct")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	logged := teams.New(teams.Deps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), Consent: consentV1, InviteKeys: onlyNew,
		Log: slog.New(slog.NewJSONHandler(&buf, nil)), Identity: e.idtx})
	_, err = logged.Link(ctx, cap2, t2)
	wantCode(t, err, http.StatusNotFound, teams.CodeInviteInvalid)
	line := buf.String()
	if !strings.Contains(line, t2.String()) || !strings.Contains(line, oldRing.CurrentID()) ||
		strings.Contains(line, l2.Code) || !json.Valid([]byte(strings.TrimSpace(line))) {
		t.Fatalf("журнал ошибки ключа: %q", line)
	}
}

// Недействительный код (спека §3.4, Global Constraints): нет такого, отозван, истёк (и ровно в момент истечения),
// погашен перевыпуском, команда на паузе и распущена, страна выключена, неверная форма — побайтно один ответ.
func TestPreviewInvalidSame(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	codes := map[string]string{"нет такого": "QUFBQUFBQUFBQUFBQUFBQQ", "форма": "abc", "плюс": "+AAAAAAAAAAAAAAAAAAAAA",
		"пусто": ""}
	revoked, capR := e.squad(t, "pi_r", teamstest.Team{})
	codes["отозван"] = e.linkCode(t, revoked, capR, "direct", time.Time{})
	if err := s.RevokeLink(ctx, capR, revoked); err != nil {
		t.Fatal(err)
	}
	expired, capE := e.squad(t, "pi_e", teamstest.Team{})
	codes["истёк"] = e.linkCode(t, expired, capE, "direct", testNow.Add(-time.Second))
	edge, capEd := e.squad(t, "pi_edge", teamstest.Team{})
	codes["ровно срок"] = e.linkCode(t, edge, capEd, "direct", testNow)
	reissued, capRe := e.squad(t, "pi_re", teamstest.Team{})
	codes["погашен"] = e.linkCode(t, reissued, capRe, "direct", time.Time{})
	if _, err := s.IssueLink(ctx, capRe, reissued, "direct"); err != nil {
		t.Fatal(err)
	}
	paused, capP := e.squad(t, "pi_p", teamstest.Team{Status: "paused"})
	codes["пауза"] = e.linkCode(t, paused, capP, "direct", time.Time{})
	archived, capA := e.squad(t, "pi_a", teamstest.Team{Status: "archived"})
	codes["распущена"] = e.linkCode(t, archived, capA, "direct", time.Time{})
	offCity := e.seedCity(t, teamstest.City{Code: "XB", Enabled: false})
	off, capO := e.squad(t, "pi_off", teamstest.Team{CityID: offCity})
	codes["страна выключена"] = e.linkCode(t, off, capO, "direct", time.Time{})

	want, err := json.Marshal(problem(teams.ErrInviteInvalid))
	if err != nil {
		t.Fatal(err)
	}
	for name, code := range codes {
		_, err := s.PreviewInvite(ctx, code, "ru")
		if err != teams.ErrInviteInvalid { //nolint:errorlint // одна и та же ошибка-значение на каждой ветке
			t.Errorf("%s: %v — ждали ErrInviteInvalid", name, err)
			continue
		}
		got, _ := json.Marshal(problem(err))
		if !bytes.Equal(got, want) {
			t.Errorf("%s: %s ≠ %s", name, got, want)
		}
		_, err = s.JoinByInvite(ctx, e.player(t, "pi_j_"+strings.ReplaceAll(name, " ", "_")), code, nil)
		if name == "пауза" {
			wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
			continue
		}
		wantCode(t, err, http.StatusNotFound, teams.CodeInviteInvalid)
	}
}
