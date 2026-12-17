package teams_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Ветки «команда распущена» и «версия» мутаций под замком (ревью Task 5–6, I1; спека §3.13, контракт: 409
// team_not_active, version_conflict): на распущенной команде ни одна мутация не пишет и не публикует событий
// (ArchiveTeam оставляет vice_captain_id — снять вице «второй вкладкой» нельзя); роспуск по устаревшей версии — 409;
// переименование на паузе — 409.
func TestArchivedAndVersionGuards(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "g_cap")
	tm := e.create(t, s, capID, createIn("Архив"))
	vice, member := e.player(t, "g_vice"), e.player(t, "g_member")
	e.member(t, tm.ID, vice, "member")
	e.member(t, tm.ID, member, "member")
	tm, err := s.SetVice(ctx, capID, tm.ID, &vice, tm.Version, "ru")
	if err != nil || tm.Version != 2 {
		t.Fatalf("вице: %v %d", err, tm.Version)
	}

	// роспуск по устаревшей версии — 409, команда жива
	_, err = s.Disband(ctx, capID, tm.ID, tm.Version-1, "Архив", "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeVersionConflict)
	if n := e.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND status = 'active'`, tm.ID); n != 1 {
		t.Fatal("роспуск по устаревшей версии прошёл")
	}

	out, err := s.Disband(ctx, capID, tm.ID, tm.Version, "Архив", "ru")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() [3]int {
		return [3]int{
			e.count(t, `SELECT count(*) FROM outbox WHERE aggregate_id = $1`, tm.ID),
			e.count(t, `SELECT count(*) FROM team_captain_consents WHERE team_id = $1`, tm.ID),
			e.count(t, `SELECT version::int FROM teams WHERE id = $1`, tm.ID),
		}
	}
	before := snapshot()
	_, err = s.SetVice(ctx, capID, tm.ID, nil, out.Version, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	_, err = s.SetVice(ctx, capID, tm.ID, &member, out.Version, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	_, err = s.SetCaptainVisibility(ctx, capID, tm.ID, teams.VisibilityInput{Visible: false,
		TextVersion: consentV1.Version}, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	_, err = s.UpdateMember(ctx, capID, tm.ID, member, teams.MemberUpdate{ShirtNumber: ptr(5)})
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	wantCode(t, s.RemoveMember(ctx, capID, tm.ID, member, "other"), http.StatusConflict, teams.CodeTeamNotActive)
	_, err = s.Rename(ctx, capID, tm.ID, "Новые", out.Version, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	_, err = s.Update(ctx, capID, tm.ID, updateIn(out, nil), "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
	if after := snapshot(); after != before {
		t.Fatalf("на распущенной команде записано: было %v, стало %v", before, after)
	}
	if n := e.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND vice_captain_id = $2`, tm.ID, vice); n != 1 {
		t.Fatal("вице распущенной команды изменён")
	}

	// пауза без капитана: переименование — 409 (captain_away — можно, TestUpdatePausedAway)
	pausedCap := e.captain(t, "g_pcap")
	paused := e.team(t, teamstest.Team{CaptainID: pausedCap, Status: "paused", PauseReason: "captain_banned"})
	_, err = s.Rename(ctx, pausedCap, paused, "Пауза", 1, "ru")
	wantCode(t, err, http.StatusConflict, teams.CodeTeamNotActive)
}

// Команда в городе выключенной страны — тот же 404, что у карточки (ревью m2, правило модуля «Форма сценария»,
// контракт: «команды нет или она вам не видна»): состав, правка члена, удаление, выход.
func TestHiddenCountryNotFound(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	off := e.seedCity(t, teamstest.City{Code: "XC", Enabled: false})
	capID := e.user(t, teamstest.User{Nick: "o_cap", CityID: off})
	member, stranger := e.user(t, teamstest.User{Nick: "o_member", CityID: off}), e.player(t, "o_stranger")
	tid := e.team(t, teamstest.Team{CityID: off, CaptainID: capID})
	e.member(t, tid, member, "member")

	_, err := s.Get(ctx, stranger, tid, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.Members(ctx, stranger, tid)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.UpdateMember(ctx, capID, tid, member, teams.MemberUpdate{ShirtNumber: ptr(9)})
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	wantCode(t, s.RemoveMember(ctx, capID, tid, member, "other"), http.StatusNotFound, teams.CodeNotFound)
	wantCode(t, s.Leave(ctx, member, tid), http.StatusNotFound, teams.CodeNotFound)
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND status = 'active'
		AND shirt_number IS NULL`, tid); n != 2 {
		t.Fatalf("состав в невидимом городе изменён: активных без номера %d", n)
	}
}

// Остальные ветки отказа мутаций (ревью Task 5–6, таблица «ветка → тест»): нет команды — 404 у каждой мутации и
// карточки; название переименования — 422 по body.name; цель в периоде удаления — 404 (R21: скрытого не видно никому).
func TestMutationNotFoundBranches(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	s := e.svc()
	ctx := context.Background()
	capID := e.captain(t, "nf_cap")
	tm := e.create(t, s, capID, createIn("Ветки"))
	ghost := e.user(t, teamstest.User{Nick: "nf_ghost", CityID: e.city})
	e.member(t, tm.ID, ghost, "member")
	if err := teamstest.SetStatus(ctx, e.owner, ghost, "pending_deletion"); err != nil {
		t.Fatal(err)
	}
	none := uuid.New()

	_, err := s.Get(ctx, capID, none, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.Rename(ctx, capID, none, "Ветки 2", 1, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.Disband(ctx, capID, none, 1, "Ветки", "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.SetCaptainVisibility(ctx, capID, none, teams.VisibilityInput{Visible: true,
		TextVersion: consentV1.Version}, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.SetVice(ctx, capID, none, nil, 1, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = s.UpdateMember(ctx, capID, none, ghost, teams.MemberUpdate{})
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	wantCode(t, s.RemoveMember(ctx, capID, none, ghost, "other"), http.StatusNotFound, teams.CodeNotFound)

	_, err = s.Rename(ctx, capID, tm.ID, "Б", tm.Version, "ru")
	wantField(t, err, "body.name", "length")

	_, err = s.UpdateMember(ctx, capID, tm.ID, ghost, teams.MemberUpdate{ShirtNumber: ptr(3)})
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	wantCode(t, s.RemoveMember(ctx, capID, tm.ID, ghost, "other"), http.StatusNotFound, teams.CodeNotFound)
	_, err = s.SetVice(ctx, capID, tm.ID, &ghost, tm.Version, "ru")
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND user_id = $2 AND status = 'active'
		AND shirt_number IS NULL`, tm.ID, ghost); n != 1 {
		t.Fatal("строка члена в периоде удаления изменена")
	}
}
