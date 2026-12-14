package teams_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// nicks — ники видимых членов состава по порядку.
func nicks(m teams.Members) []string {
	out := make([]string, 0, len(m.Members))
	for _, v := range m.Members {
		if v.Nickname != nil {
			out = append(out, *v.Nickname)
		}
	}
	return out
}

// Матрица видимости состава (спека §12, §3.8, R21, Р48, П2): посторонний / член / вице / капитан × члены публичный,
// непубличный, несовершеннолетний (публичным быть не может), в периоде удаления.
func TestMembersVisibilityMatrix(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "m_cap")
	tm := e.create(t, s, capID, createIn("Состав"))
	vice, mem := e.player(t, "m_vice"), e.player(t, "m_member")
	pub := e.user(t, teamstest.User{Nick: "m_public", CityID: e.city})
	e.exec(t, `UPDATE player_profiles SET public_since = now(), public_consent_version = 'v1' WHERE user_id = $1`, pub)
	priv := e.player(t, "m_private")
	minor := e.user(t, teamstest.User{Nick: "m_minor", CityID: e.city, Birth: teamstest.Born(16)})
	e.exec(t, `UPDATE player_profiles SET public_since = now(), public_consent_version = 'v1' WHERE user_id = $1`, minor)
	ghost := e.user(t, teamstest.User{Nick: "m_ghost", CityID: e.city})
	e.exec(t, `UPDATE player_profiles SET public_since = now(), public_consent_version = 'v1' WHERE user_id = $1`, ghost)
	for uid, role := range map[uuid.UUID]string{vice: "vice", mem: "member", pub: "member", priv: "member",
		minor: "member", ghost: "member"} {
		e.member(t, tm.ID, uid, role)
	}
	if err := teamstest.SetStatus(ctx, e.owner, ghost, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateMember(ctx, capID, tm.ID, priv, teams.MemberUpdate{Position: ptr("GK"),
		ShirtNumber: ptr(7)}); err != nil {
		t.Fatal(err)
	}
	stranger := e.player(t, "m_stranger")
	all := []string{"m_member", "m_minor", "m_private", "m_public", "m_vice"}

	cases := []struct {
		name    string
		viewer  uuid.UUID
		nicks   []string
		hidden  int
		details bool
	}{
		{"посторонний", stranger, []string{"m_public"}, 4, false},
		{"член", mem, all, 0, false},
		{"вице", vice, all, 0, true},
		{"капитан", capID, all, 0, true},
	}
	for _, c := range cases {
		got, err := s.Members(ctx, c.viewer, tm.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(nicks(got), c.nicks) || got.HiddenCount != c.hidden || len(got.Members) != len(c.nicks) {
			t.Fatalf("%s: ники %v, скрыто %d; ждали %v, %d", c.name, nicks(got), got.HiddenCount, c.nicks, c.hidden)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), ghost.String()) || strings.Contains(string(raw), "m_ghost") {
			t.Fatalf("%s: человек в периоде удаления в ответе", c.name)
		}
		if c.viewer == stranger && (strings.Contains(string(raw), priv.String()) ||
			strings.Contains(string(raw), minor.String()) || strings.Contains(string(raw), vice.String())) {
			t.Fatalf("%s: id непубличного члена в ответе: %s", c.name, raw)
		}
		for _, v := range got.Members {
			if v.Details != c.details || v.Hidden || v.UserID == nil {
				t.Fatalf("%s: строка %+v", c.name, v)
			}
			wantRole := teams.Role("member")
			if *v.UserID == vice {
				wantRole = "vice"
			}
			if v.Role != wantRole {
				t.Fatalf("%s: роль %s у %s", c.name, v.Role, *v.Nickname)
			}
			if *v.UserID == priv && c.details && (v.Position == nil || *v.Position != "GK" || v.ShirtNumber == nil ||
				*v.ShirtNumber != 7 || v.JoinedAt == nil) {
				t.Fatalf("%s: позиция и номер %+v", c.name, v)
			}
			if !c.details && (v.Position != nil || v.ShirtNumber != nil || v.JoinedAt != nil) {
				t.Fatalf("%s: позиция и номер не капитану и вице: %+v", c.name, v)
			}
		}
		if got.Captain.Hidden || got.Captain.Role != "captain" || got.Captain.Details != c.details {
			t.Fatalf("%s: капитан %+v", c.name, got.Captain)
		}
	}
	_, err := s.Members(ctx, stranger, uuid.New())
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)

	// распущенная — пустой состав
	if _, err := s.Disband(ctx, capID, tm.ID, tm.Version, "Состав", "ru"); err != nil {
		t.Fatal(err)
	}
	got, err := s.Members(ctx, stranger, tm.ID)
	if err != nil || len(got.Members) != 0 || got.HiddenCount != 0 {
		t.Fatalf("распущенная: %v %+v", err, got)
	}
}

// Человек в периоде удаления места не держит (Review Focus 1, R9): active_count, recruiting, состав, hidden_count,
// лимит; отмена удаления возвращает его сверх лимита — никто не выкинут, у капитана over_limit.
func TestHiddenMemberFreesSlot(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "h_cap")
	tid := e.team(t, teamstest.Team{CaptainID: capID, Format: "7x7", Limit: 8})
	var ids []uuid.UUID
	for i := range 7 {
		uid := e.player(t, "h_m"+string(rune('a'+i)))
		e.member(t, tid, uid, "member")
		ids = append(ids, uid)
	}
	ghost := ids[0]
	if err := teamstest.SetStatus(ctx, e.owner, ghost, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	tm, err := s.Get(ctx, capID, tid, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if tm.ActiveCount != 7 || !tm.Recruiting || tm.OverLimit {
		t.Fatalf("с человеком в периоде удаления: %+v", tm.Summary)
	}
	stranger := e.player(t, "h_stranger")
	for _, who := range []uuid.UUID{capID, ids[1], stranger} {
		m, err := s.Members(ctx, who, tid)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(m)
		if strings.Contains(string(raw), ghost.String()) {
			t.Fatalf("%s видит человека в периоде удаления", who)
		}
		if who == stranger && m.HiddenCount != 6 {
			t.Fatalf("hidden_count %d, ждали 6", m.HiddenCount)
		}
	}
	// лимит 7 — не ниже активных не скрытых, нижняя граница 7x7
	if _, err := s.Update(ctx, capID, tid, updateIn(tm, func(s *teams.Settings) { s.RosterLimit = 7 }), "ru"); err != nil {
		t.Fatalf("лимит 7: %v", err)
	}
	// отмена удаления — снова в составе сверх лимита, никто не выкинут
	if err := teamstest.SetStatus(ctx, e.owner, ghost, "active"); err != nil {
		t.Fatal(err)
	}
	tm, err = s.Get(ctx, capID, tid, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if tm.ActiveCount != 8 || tm.RosterLimit != 7 || !tm.OverLimit || tm.Recruiting {
		t.Fatalf("после отмены удаления: %+v", tm.Summary)
	}
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND status = 'active'`, tid); n != 8 {
		t.Fatalf("активных строк %d", n)
	}
	m, err := s.Members(ctx, capID, tid)
	if err != nil || !slices.ContainsFunc(m.Members, func(v teams.MemberView) bool { return *v.UserID == ghost }) {
		t.Fatalf("вернувшийся не в составе: %v", err)
	}
}
