package teams_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/staff"
	"wf/backend/internal/teams"
	"wf/backend/internal/teams/teamstest"
)

// Админские сценарии teams (спека §7.1–§7.2; план teams 1, Task 10, R16, R17, R23) под ролью admin: таблица, карточка,
// очистка описания, принудительное переименование, архив. Сотрудник — auth.Staff с правами роли и строкой staff_accounts
// (порт StaffLinks — настоящий staff.LinkedPlayerTx, как cmd/admin-api/staff_links.go). Статус archived — по контракту
// (решение контроллера): архив архивной — 200 без записи, очистка и переименование архивной — разрешены.

// staffLinks — порт identity.StaffLinks над staff.LinkedPlayerTx.
type staffLinks struct{}

func (staffLinks) LinkedUser(ctx context.Context, tx pgx.Tx, staffID uuid.UUID) (uuid.UUID, int64, error) {
	return staff.LinkedPlayerTx(ctx, tx, staffID)
}

// newAdminEnv — env под ролью admin: город XA (e.city) и второй город XB (other).
func newAdminEnv(t *testing.T) (*env, uuid.UUID) {
	t.Helper()
	p := dbtest.NewPoolsAs(t, "admin")
	e := &env{owner: p.Owner, as: p.As, clock: clocktest.New(testNow), ring: teamstest.TestRing(t)}
	e.city = e.seedCity(t, teamstest.City{Code: "XA", Enabled: true})
	return e, e.seedCity(t, teamstest.City{Code: "XB", Enabled: true})
}

func (e *env) adm() teams.AdminService {
	return teams.NewAdmin(teams.AdminDeps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), StaffLinks: staffLinks{}})
}

// apiSvc — сервис игрока на той же базе под ролью api (капитан переименовывает и создаёт команду рядом с админкой).
func (e *env) apiSvc(t *testing.T) teams.Service {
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
	return teams.New(teams.Deps{DB: pool, Clock: e.clock, Geo: geo.New(pool), Consent: consentV1, InviteKeys: e.ring,
		WebOrigin: "https://wf.example", Identity: teamstest.Identity(t, pool, e.clock)})
}

// staffOf — учётка сотрудника в базе (версия 1) и его сессия с правами роли.
func (e *env) staffOf(t *testing.T, role perm.Role, cities ...uuid.UUID) *auth.Staff {
	t.Helper()
	sid := uuid.New()
	e.exec(t, `INSERT INTO staff_accounts (id, email, display_name, created_at) VALUES ($1, $2, 'Сотрудник', now())`,
		sid, sid.String()[:8]+"@wf.example")
	return &auth.Staff{StaffID: sid, SessionID: uuid.New(), Role: string(role), CityIDs: cities, Stage: auth.StageActive,
		Grants: perm.Grants(role), Version: 1, Label: "Сотрудник " + string(role)}
}

// link — связь «сотрудник → учётка игрока» (staff_player_links) с подъёмом версии учётки, как PutPlayerLink; сессия
// получает новую версию (снимок после связи).
func (e *env) link(t *testing.T, st *auth.Staff, uid uuid.UUID) {
	t.Helper()
	e.exec(t, `INSERT INTO staff_player_links (staff_id, user_id, created_by, created_at) VALUES ($1, $2, $1, now())`,
		st.StaffID, uid)
	e.exec(t, `UPDATE staff_accounts SET version = version + 1 WHERE id = $1`, st.StaffID)
	st.Version++
}

// audits — записи журнала по команде: действие → число.
func (e *env) audits(t *testing.T, teamID uuid.UUID, action string) int {
	t.Helper()
	return e.count(t, `SELECT count(*) FROM audit_log WHERE object_id = $1 AND action = $2`, teamID, action)
}

// payloads — payload событий команды типа eventType по порядку записи.
func (e *env) payloads(t *testing.T, teamID uuid.UUID, eventType string) []string {
	t.Helper()
	rows, err := e.owner.Query(context.Background(), `SELECT payload::text FROM outbox WHERE aggregate_type = 'team'
		AND aggregate_id = $1 AND event_type = $2 ORDER BY id`, teamID, eventType)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

// textLeaks — число строк audit_log и outbox, где встречается s (тексты — никогда, Р38).
func (e *env) textLeaks(t *testing.T, s string) int {
	t.Helper()
	return e.count(t, `SELECT (SELECT count(*) FROM audit_log WHERE coalesce(before::text, '') || coalesce(after::text, '')
		LIKE '%' || $1 || '%') + (SELECT count(*) FROM outbox WHERE payload::text LIKE '%' || $1 || '%')`, s)
}

func teamIDs(p teams.AdminTeamPage) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(p.Items))
	for _, it := range p.Items {
		out = append(out, it.ID)
	}
	return out
}

// adminTeams — команда A в городе env (капитан cap) и команда B во втором городе.
func adminTeams(t *testing.T, e *env, other uuid.UUID) (a, b, capA uuid.UUID) {
	t.Helper()
	capA = e.player(t, "cap_a")
	capB := e.user(t, teamstest.User{Nick: "cap_b", CityID: other})
	a = e.team(t, teamstest.Team{CaptainID: capA, Name: "Альфа"})
	b = e.team(t, teamstest.Team{CityID: other, CaptainID: capB, Name: "Бета"})
	return a, b, capA
}

// TestAdminTeamsScope — модератор видит только свои города (чужая команда и действия над ней — 404 раньше версии и
// U5, фильтр чужого города — пустая страница); поддержка — список и карточка 200, действия — 403 auth.forbidden; владелец — всё.
func TestAdminTeamsScope(t *testing.T) {
	t.Parallel()
	e, other := newAdminEnv(t)
	ctx := context.Background()
	svc := e.adm()
	a, b, _ := adminTeams(t, e, other)
	mod := e.staffOf(t, perm.Moderator, e.city)
	sup := e.staffOf(t, perm.Support)
	own := e.staffOf(t, perm.Owner)

	p, err := svc.List(ctx, mod, teams.AdminListFilter{})
	if err != nil || !slices.Equal(teamIDs(p), []uuid.UUID{a}) {
		t.Fatalf("список модератора: %v %v", teamIDs(p), err)
	}
	if p, err = svc.List(ctx, mod, teams.AdminListFilter{CityID: &other}); err != nil || len(p.Items) != 0 {
		t.Fatalf("фильтр чужого города: %v %v", teamIDs(p), err)
	}
	for _, st := range []*auth.Staff{sup, own} {
		if p, err = svc.List(ctx, st, teams.AdminListFilter{}); err != nil || !slices.Equal(teamIDs(p), []uuid.UUID{a, b}) {
			t.Fatalf("список %s: %v %v", st.Role, teamIDs(p), err)
		}
		if tm, err := svc.Team(ctx, st, b); err != nil || tm.ID != b {
			t.Fatalf("карточка %s: %v", st.Role, err)
		}
	}
	if tm, err := svc.Team(ctx, mod, a); err != nil || tm.ID != a || !tm.CanModerate {
		t.Fatalf("карточка своего города: %+v %v", tm, err)
	}
	if tm, err := svc.Team(ctx, sup, a); err != nil || tm.CanModerate {
		t.Fatalf("поддержка: can_moderate %v %v", tm.CanModerate, err)
	}
	_, err = svc.Team(ctx, mod, b)
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)
	_, err = svc.Team(ctx, mod, uuid.New())
	wantCode(t, err, http.StatusNotFound, teams.CodeNotFound)

	actions := map[string]func(st *auth.Staff, id uuid.UUID, version int64) error{
		"clear": func(st *auth.Staff, id uuid.UUID, version int64) error {
			_, err := svc.ClearDescription(ctx, st, id, "offensive", version)
			return err
		},
		"rename": func(st *auth.Staff, id uuid.UUID, version int64) error {
			_, err := svc.ForceRename(ctx, st, id, "Новое имя", "offensive", version)
			return err
		},
		"archive": func(st *auth.Staff, id uuid.UUID, version int64) error {
			_, err := svc.Archive(ctx, st, id, "inactive", version)
			return err
		},
	}
	// модератор чужого города, связанный с капитаном команды b (U5), — тоже 404: право в городе раньше U5 и версии
	modLinked := e.staffOf(t, perm.Moderator, e.city)
	var capB uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT captain_id FROM teams WHERE id = $1`, b).Scan(&capB); err != nil {
		t.Fatal(err)
	}
	e.link(t, modLinked, capB)
	for name, act := range actions {
		t.Run(name, func(t *testing.T) {
			wantCode(t, act(mod, b, 1), http.StatusNotFound, teams.CodeNotFound)
			// устаревшая версия команды чужого города — 404, а не 409 version_conflict
			wantCode(t, act(mod, b, 99), http.StatusNotFound, teams.CodeNotFound)
			wantCode(t, act(modLinked, b, 99), http.StatusNotFound, teams.CodeNotFound)
			wantCode(t, act(mod, uuid.New(), 1), http.StatusNotFound, teams.CodeNotFound)
			wantCode(t, act(sup, a, 1), http.StatusForbidden, httpx.CodeForbidden)
		})
	}
	if v := e.count(t, `SELECT count(*) FROM teams WHERE version <> 1 OR status <> 'active'`); v != 0 ||
		e.count(t, `SELECT count(*) FROM audit_log`) != 0 {
		t.Fatalf("отказ изменил команды: %d", v)
	}
}

// TestAdminListFilters — поиск по name_normalized (регистр, ё/е), статус, город, курсор (name_normalized, id); q пуст
// после нормализации или с одним NUL — 400 query.q; негодный курсор — 400.
func TestAdminListFilters(t *testing.T) {
	t.Parallel()
	e, other := newAdminEnv(t)
	ctx := context.Background()
	svc := e.adm()
	a, b, _ := adminTeams(t, e, other)
	capC := e.player(t, "cap_c")
	c := e.team(t, teamstest.Team{CaptainID: capC, Name: "Ёжики", Status: "archived"})
	own := e.staffOf(t, perm.Owner)

	p, err := svc.List(ctx, own, teams.AdminListFilter{Q: "ЕЖИ"})
	if err != nil || !slices.Equal(teamIDs(p), []uuid.UUID{c}) {
		t.Fatalf("q: %v %v", teamIDs(p), err)
	}
	if p.Items[0].Status != "archived" || p.Items[0].CityID != e.city || p.Items[0].CityName == "" ||
		p.Items[0].Captain.Nickname != "cap_c" || p.Items[0].Captain.Deleted {
		t.Fatalf("строка: %+v", p.Items[0])
	}
	active := "active"
	if p, err = svc.List(ctx, own, teams.AdminListFilter{Status: &active}); err != nil ||
		!slices.Equal(teamIDs(p), []uuid.UUID{a, b}) {
		t.Fatalf("status: %v %v", teamIDs(p), err)
	}
	if p, err = svc.List(ctx, own, teams.AdminListFilter{CityID: &other}); err != nil ||
		!slices.Equal(teamIDs(p), []uuid.UUID{b}) {
		t.Fatalf("город: %v %v", teamIDs(p), err)
	}
	var got []uuid.UUID
	cursor := ""
	for range 4 {
		p, err := svc.List(ctx, own, teams.AdminListFilter{Cursor: cursor, Limit: 1})
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, teamIDs(p)...)
		if p.NextCursor == nil {
			break
		}
		cursor = *p.NextCursor
	}
	if !slices.Equal(got, []uuid.UUID{a, b, c}) {
		t.Fatalf("курсор: %v", got)
	}
	for _, q := range []string{"!!!", "\x00", "\xff"} {
		_, err := svc.List(ctx, own, teams.AdminListFilter{Q: q})
		p := wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)
		if len(p.Errors) != 1 || p.Errors[0].Field != "query.q" {
			t.Fatalf("q %q: %+v", q, p.Errors)
		}
	}
	_, err = svc.List(ctx, own, teams.AdminListFilter{Cursor: "негодный"})
	wantCode(t, err, http.StatusBadRequest, httpx.CodeValidationFailed)
}

// TestAdminTeamCard — весь состав со скрытым (hidden: true), удалённый капитан — deleted и псевдоним; числа открытых
// заявок и приглашений (просроченная не считается), живая ссылка; история slug после переименования — две строки.
func TestAdminTeamCard(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	ctx := context.Background()
	svc := e.adm()
	capID := e.player(t, "card_cap")
	tid := e.team(t, teamstest.Team{CaptainID: capID, Name: "Карточка"})
	vice := e.player(t, "card_vice")
	e.member(t, tid, vice, "vice")
	gone := e.user(t, teamstest.User{Nick: "card_hidden", CityID: e.city, Hidden: true})
	e.member(t, tid, gone, "member")
	e.exec(t, `UPDATE team_members SET position = 'GK', shirt_number = 1 WHERE team_id = $1 AND user_id = $2`, tid, vice)
	asker := e.player(t, "card_asker")
	if _, err := teamstest.SeedRequest(ctx, e.owner, tid, asker, "request", time.Time{}); err != nil {
		t.Fatal(err)
	}
	late := e.player(t, "card_late")
	if _, err := teamstest.SeedRequest(ctx, e.owner, tid, late, "request", testNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	invited := e.player(t, "card_invited")
	if _, err := teamstest.SeedInvitation(ctx, e.owner, tid, invited, capID, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := teamstest.SeedLink(ctx, e.owner, tid, capID); err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, capID)
	// посев ставит slug с now() базы — раньше часов сценария, как было бы при создании
	e.exec(t, `UPDATE team_slug_history SET created_at = $2 WHERE team_id = $1`, tid, testNow.Add(-time.Hour))
	own := e.staffOf(t, perm.Owner)

	tm, err := svc.Team(ctx, own, tid)
	if err != nil {
		t.Fatal(err)
	}
	if !tm.Captain.Deleted || tm.Captain.UserID != capID || !strings.HasPrefix(tm.Captain.Nickname, "deleted-") {
		t.Fatalf("капитан: %+v", tm.Captain)
	}
	if tm.OpenRequests != 1 || tm.OpenInvitations != 1 || !tm.LinkActive || tm.ActiveCount != 1 {
		t.Fatalf("числа: заявок %d, приглашений %d, ссылка %v, активных %d", tm.OpenRequests, tm.OpenInvitations,
			tm.LinkActive, tm.ActiveCount)
	}
	if len(tm.Members) != 3 {
		t.Fatalf("состав: %+v", tm.Members)
	}
	byID := map[uuid.UUID]teams.AdminMember{}
	for _, m := range tm.Members {
		byID[m.UserID] = m
	}
	if m := byID[gone]; !m.Hidden || m.Nickname != "card_hidden" || m.Role != teams.Role("member") {
		t.Fatalf("скрытый: %+v", m)
	}
	if m := byID[vice]; m.Hidden || m.Role != teams.Role("vice") || m.Position == nil || *m.Position != "GK" ||
		m.ShirtNumber == nil || *m.ShirtNumber != 1 {
		t.Fatalf("вице: %+v", m)
	}
	if m := byID[capID]; m.Role != teams.Role("captain") || !m.Hidden {
		t.Fatalf("удалённый капитан в составе: %+v", m)
	}
	if len(tm.SlugHistory) != 1 || tm.SlugHistory[0].Slug != tm.Slug {
		t.Fatalf("история до переименования: %+v", tm.SlugHistory)
	}

	renamed, err := svc.ForceRename(ctx, own, tid, "Новая карточка", "offensive", tm.Version)
	if err != nil {
		t.Fatal(err)
	}
	if len(renamed.SlugHistory) != 2 || renamed.SlugHistory[0].Slug != renamed.Slug ||
		renamed.SlugHistory[1].Slug != tm.Slug {
		t.Fatalf("история после переименования: %+v", renamed.SlugHistory)
	}
}

// TestAdminForceRename — через 1 день после переименования капитаном проходит (лимит 90 дней к модератору не
// применяется), старый slug в истории, renamed_at = сейчас; занятое название — 409 name_taken; правило поля — 422
// body.name; устаревшая версия — 409; то же название — 200 без записи; тот же ключ уникальности с другим написанием —
// исправление (renamed_at и slug прежние); архивная — разрешено; аудит и события без названий.
func TestAdminForceRename(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	ctx := context.Background()
	svc := e.adm()
	api := e.apiSvc(t)
	capID := e.captain(t, "rn_cap")
	e.clock.Set(testNow.Add(-48 * time.Hour))
	created := e.create(t, api, capID, createIn("Старое Имя"))
	e.clock.Set(testNow.Add(-24 * time.Hour)) // переименование капитаном — сутки назад
	byCap, err := api.Rename(ctx, capID, created.ID, "Капитанское Имя", created.Version, "ru")
	if err != nil {
		t.Fatal(err)
	}
	e.clock.Set(testNow)
	busyCap := e.captain(t, "rn_busy")
	e.create(t, api, busyCap, createIn("Занятое Имя"))
	mod := e.staffOf(t, perm.Moderator, e.city)

	_, err = svc.ForceRename(ctx, mod, created.ID, "занятое имя", "offensive", byCap.Version)
	wantCode(t, err, http.StatusConflict, teams.CodeNameTaken)
	_, err = svc.ForceRename(ctx, mod, created.ID, "Я", "offensive", byCap.Version)
	wantField(t, err, "body.name", "length")
	_, err = svc.ForceRename(ctx, mod, created.ID, "Модераторское Имя", "offensive", byCap.Version-1)
	wantCode(t, err, http.StatusConflict, teams.CodeVersionConflict)

	tm, err := svc.ForceRename(ctx, mod, created.ID, "Модераторское Имя", "offensive", byCap.Version)
	if err != nil {
		t.Fatal(err)
	}
	if tm.Name != "Модераторское Имя" || tm.Version != byCap.Version+1 || tm.Slug == byCap.Slug ||
		len(tm.SlugHistory) != 3 || tm.SlugHistory[1].Slug != byCap.Slug {
		t.Fatalf("после переименования: %+v", tm)
	}
	var renamedAt time.Time
	if err := e.owner.QueryRow(ctx, `SELECT renamed_at FROM teams WHERE id = $1`, created.ID).Scan(&renamedAt); err != nil ||
		!renamedAt.Equal(testNow) {
		t.Fatalf("renamed_at %v (%v), ждали %v", renamedAt, err, testNow)
	}
	if got := e.payloads(t, created.ID, teams.EventRenamed); len(got) != 2 || !strings.Contains(got[1], `"source": "moderator"`) {
		t.Fatalf("события renamed: %v", got)
	}
	if n := e.audits(t, created.ID, "teams.force_renamed"); n != 1 {
		t.Fatalf("аудит: %d", n)
	}
	for _, s := range []string{"Старое Имя", "Капитанское Имя", "Модераторское Имя", "Модераторское"} {
		if n := e.textLeaks(t, s); n != 0 {
			t.Fatalf("название %q в аудите или событиях: %d", s, n)
		}
	}
	// точное совпадение хранимой формы — 200 без записи
	same, err := svc.ForceRename(ctx, mod, created.ID, " Модераторское Имя ", "offensive", tm.Version)
	if err != nil || same.Version != tm.Version || e.audits(t, created.ID, "teams.force_renamed") != 1 {
		t.Fatalf("то же название: %+v %v", same, err)
	}
	// тот же ключ, другое написание — исправление: применяется, renamed_at и slug прежние, событие и аудит без названий
	e.clock.Set(testNow.Add(time.Hour))
	fix, err := svc.ForceRename(ctx, mod, created.ID, "модераторское имя", "offensive", tm.Version)
	if err != nil || fix.Name != "модераторское имя" || fix.Version != tm.Version+1 || fix.Slug != tm.Slug ||
		len(fix.SlugHistory) != 3 || e.audits(t, created.ID, "teams.force_renamed") != 2 {
		t.Fatalf("исправление написания: %+v %v", fix, err)
	}
	if err := e.owner.QueryRow(ctx, `SELECT renamed_at FROM teams WHERE id = $1`, created.ID).Scan(&renamedAt); err != nil ||
		!renamedAt.Equal(testNow) {
		t.Fatalf("исправление сдвинуло renamed_at: %v (%v)", renamedAt, err)
	}
	if got := e.payloads(t, created.ID, teams.EventRenamed); len(got) != 3 || !strings.Contains(got[2], `"source": "moderator"`) {
		t.Fatalf("события renamed после исправления: %v", got)
	}
	if n := e.textLeaks(t, "модераторское"); n != 0 {
		t.Fatalf("название в аудите или событиях: %d", n)
	}

	// архивная — разрешено (оскорбительное название на видимой всем карточке)
	archCap := e.player(t, "rn_arch")
	arch := e.team(t, teamstest.Team{CaptainID: archCap, Name: "Архивное", Status: "archived"})
	at, err := svc.ForceRename(ctx, mod, arch, "Чистое", "offensive", 1)
	if err != nil || at.Name != "Чистое" || at.Status != "archived" || at.Version != 2 ||
		e.audits(t, arch, "teams.force_renamed") != 1 {
		t.Fatalf("архивная: %+v %v", at, err)
	}
}

// TestAdminForceRenameSkeleton — тот же ключ normalize_text (у греческого — пустой), другой скелет — обычное
// переименование модератором: renamed_at = сейчас, новый slug строкой истории.
func TestAdminForceRenameSkeleton(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	ctx := context.Background()
	svc := e.adm()
	yesterday := testNow.Add(-24 * time.Hour)
	tid := e.team(t, teamstest.Team{CaptainID: e.player(t, "skel_cap"), Name: "Ολυμπιακός", RenamedAt: &yesterday})
	mod := e.staffOf(t, perm.Moderator, e.city)
	before, err := svc.Team(ctx, mod, tid)
	if err != nil {
		t.Fatal(err)
	}
	tm, err := svc.ForceRename(ctx, mod, tid, "Παναθηναϊκός", "offensive", before.Version)
	if err != nil || tm.Name != "Παναθηναϊκός" || tm.Slug == before.Slug || len(tm.SlugHistory) != len(before.SlugHistory)+1 {
		t.Fatalf("переименование: %v %+v", err, tm)
	}
	var renamedAt time.Time
	if err := e.owner.QueryRow(ctx, `SELECT renamed_at FROM teams WHERE id = $1`, tid).Scan(&renamedAt); err != nil ||
		!renamedAt.Equal(testNow) {
		t.Fatalf("renamed_at %v (%v), ждали %v", renamedAt, err, testNow)
	}
}

// TestAdminArchive — обращения cancelled/team_archived, ссылка отозвана, члены left/team_archived, события disbanded
// {archive_reason: moderator} и member_left; повтор (и со старой версией) — 200 с карточкой без записи; устаревшая
// версия активной — 409; капитан создаёт новую команду в городе — 201.
func TestAdminArchive(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	ctx := context.Background()
	svc := e.adm()
	api := e.apiSvc(t)
	capID := e.captain(t, "ar_cap")
	created := e.create(t, api, capID, createIn("Архив"))
	m := e.player(t, "ar_member")
	e.member(t, created.ID, m, "member")
	asker := e.player(t, "ar_asker")
	rid, err := teamstest.SeedRequest(ctx, e.owner, created.ID, asker, "request", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	invited := e.player(t, "ar_invited")
	iid, err := teamstest.SeedInvitation(ctx, e.owner, created.ID, invited, capID, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err := teamstest.SeedLink(ctx, e.owner, created.ID, capID); err != nil {
		t.Fatal(err)
	}
	mod := e.staffOf(t, perm.Moderator, e.city)

	_, err = svc.Archive(ctx, mod, created.ID, "inactive", created.Version+1)
	wantCode(t, err, http.StatusConflict, teams.CodeVersionConflict)

	tm, err := svc.Archive(ctx, mod, created.ID, "inactive", created.Version)
	if err != nil {
		t.Fatal(err)
	}
	if tm.Status != "archived" || tm.ArchiveReason == nil || *tm.ArchiveReason != "moderator" || tm.LinkActive ||
		tm.OpenRequests != 0 || tm.OpenInvitations != 0 || len(tm.Members) != 0 {
		t.Fatalf("карточка: %+v", tm)
	}
	if n := e.count(t, `SELECT count(*) FROM team_join_requests WHERE id = ANY($1) AND status = 'cancelled'
		AND close_reason = 'team_archived'`, []uuid.UUID{rid, iid}); n != 2 {
		t.Fatalf("обращения: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM team_members WHERE team_id = $1 AND status = 'left'
		AND leave_reason = 'team_archived'`, created.ID); n != 2 {
		t.Fatalf("члены: %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM team_invite_links WHERE team_id = $1 AND revoked_at IS NOT NULL`,
		created.ID); n != 1 {
		t.Fatal("ссылка не отозвана")
	}
	dis := e.payloads(t, created.ID, teams.EventDisbanded)
	left := e.payloads(t, created.ID, teams.EventMemberLeft)
	if len(dis) != 1 || !strings.Contains(dis[0], `"archive_reason": "moderator"`) || len(left) != 2 ||
		!strings.Contains(left[0], `"reason": "team_archived"`) {
		t.Fatalf("события: %v %v", dis, left)
	}
	if e.audits(t, created.ID, "teams.archived") != 1 {
		t.Fatal("нет записи аудита")
	}
	for _, v := range []int64{tm.Version, created.Version} {
		again, err := svc.Archive(ctx, mod, created.ID, "inactive", v)
		if err != nil || again.Version != tm.Version || again.Status != "archived" {
			t.Fatalf("повтор с версией %d: %+v %v", v, again, err)
		}
	}
	if e.audits(t, created.ID, "teams.archived") != 1 || len(e.payloads(t, created.ID, teams.EventDisbanded)) != 1 {
		t.Fatal("повтор архива записал")
	}
	if _, err := api.Create(ctx, capID, createIn("Архив"), "ru"); err != nil {
		t.Fatalf("новая команда капитана: %v", err)
	}
}

// TestAdminSelfAction (R17) — сотрудник, связанный с активным членом команды, — 409 self_action на всех трёх
// действиях; связь, внесённая, пока действие ждёт замок учётки (барьер, как
// TestStaffLinkedPlayerTxSeesLinkCommittedWhileWaiting), — тоже 409; версия учётки ≠ снимку сессии — 403.
func TestAdminSelfAction(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	ctx := context.Background()
	svc := e.adm()
	capID := e.player(t, "self_cap")
	tid := e.team(t, teamstest.Team{CaptainID: capID, Name: "Своя"})
	e.exec(t, `UPDATE teams SET description = 'Описание' WHERE id = $1`, tid)
	m := e.player(t, "self_member")
	e.member(t, tid, m, "member")
	a := e.staffOf(t, perm.Owner)
	e.link(t, a, m)

	_, err := svc.ClearDescription(ctx, a, tid, "offensive", 1)
	wantCode(t, err, http.StatusConflict, teams.CodeSelfAction)
	_, err = svc.ForceRename(ctx, a, tid, "Чужая", "offensive", 1)
	wantCode(t, err, http.StatusConflict, teams.CodeSelfAction)
	_, err = svc.Archive(ctx, a, tid, "inactive", 1)
	wantCode(t, err, http.StatusConflict, teams.CodeSelfAction)

	// связь с игроком вне команды — не U5
	b := e.staffOf(t, perm.Owner)
	e.link(t, b, e.player(t, "self_outsider"))
	stale := *b
	stale.Version--
	_, err = svc.ClearDescription(ctx, &stale, tid, "offensive", 1)
	wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)

	// связь внесена, пока действие ждёт замок учётки
	c := e.staffOf(t, perm.Owner)
	hold, err := e.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	if _, err := hold.Exec(ctx, `SELECT 1 FROM staff_accounts WHERE id = $1 FOR UPDATE`, c.StaffID); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `INSERT INTO staff_player_links (staff_id, user_id, created_by, created_at)
		VALUES ($1, $2, $1, now())`, c.StaffID, capID); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `UPDATE staff_accounts SET version = version + 1 WHERE id = $1`, c.StaffID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := svc.Archive(ctx, c, tid, "inactive", 1)
		done <- err
	}()
	teamstest.WaitLockWaiters(t, e.owner, 1)
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wantCode(t, <-done, http.StatusConflict, teams.CodeSelfAction)
	if n := e.count(t, `SELECT count(*) FROM teams WHERE id = $1 AND version = 1 AND status = 'active'
		AND description IS NOT NULL`, tid); n != 1 || e.count(t, `SELECT count(*) FROM audit_log`) != 0 {
		t.Fatal("отказ U5 изменил команду")
	}
}

// TestAdminClearDescription — описание NULL, version + 1, событие updated {fields: [description], source: moderator},
// аудит teams.description_cleared; текста описания нет ни в аудите, ни в событии; уже пусто — 200 без записи;
// устаревшая версия — 409; архивная — разрешено.
func TestAdminClearDescription(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	ctx := context.Background()
	svc := e.adm()
	capID := e.player(t, "clr_cap")
	tid := e.team(t, teamstest.Team{CaptainID: capID, Name: "Чистка"})
	const text = "Звоните Ивану 89991234567"
	e.exec(t, `UPDATE teams SET description = $2 WHERE id = $1`, tid, text)
	mod := e.staffOf(t, perm.Moderator, e.city)

	_, err := svc.ClearDescription(ctx, mod, tid, "personal_data", 2)
	wantCode(t, err, http.StatusConflict, teams.CodeVersionConflict)
	tm, err := svc.ClearDescription(ctx, mod, tid, "personal_data", 1)
	if err != nil || tm.Description != nil || tm.Version != 2 {
		t.Fatalf("очистка: %+v %v", tm, err)
	}
	got := e.payloads(t, tid, teams.EventUpdated)
	if len(got) != 1 || !strings.Contains(got[0], `"fields": ["description"]`) ||
		!strings.Contains(got[0], `"source": "moderator"`) {
		t.Fatalf("событие: %v", got)
	}
	if e.audits(t, tid, "teams.description_cleared") != 1 {
		t.Fatal("нет записи аудита")
	}
	var scope uuid.UUID
	if err := e.owner.QueryRow(ctx, `SELECT scope_city_id FROM audit_log WHERE object_id = $1`, tid).Scan(&scope); err != nil ||
		scope != e.city {
		t.Fatalf("scope_city_id %v %v", scope, err)
	}
	for _, s := range []string{text, "Ивану", "89991234567"} {
		if n := e.textLeaks(t, s); n != 0 {
			t.Fatalf("текст %q в аудите или событиях: %d", s, n)
		}
	}
	again, err := svc.ClearDescription(ctx, mod, tid, "personal_data", 2)
	if err != nil || again.Version != 2 || e.audits(t, tid, "teams.description_cleared") != 1 {
		t.Fatalf("уже пусто: %+v %v", again, err)
	}

	archCap := e.player(t, "clr_arch")
	arch := e.team(t, teamstest.Team{CaptainID: archCap, Name: "Архивная", Status: "archived"})
	e.exec(t, `UPDATE teams SET description = $2 WHERE id = $1`, arch, text)
	at, err := svc.ClearDescription(ctx, mod, arch, "personal_data", 1)
	if err != nil || at.Description != nil || at.Version != 2 || e.audits(t, arch, "teams.description_cleared") != 1 {
		t.Fatalf("архивная: %+v %v", at, err)
	}
}
