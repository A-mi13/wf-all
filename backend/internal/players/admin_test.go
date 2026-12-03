package players_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/platform/testkit/clocktest"
	"wf/backend/internal/platform/testkit/dbtest"
	"wf/backend/internal/players"
	"wf/backend/internal/players/internal/domain"
	"wf/backend/internal/players/playerstest"
	"wf/backend/internal/staff"
)

// Админские сценарии players (спека §7.1–§7.2, план Task 6) под ролью admin: профиль с причиной, поиск по нику,
// очистка свободного текста. Сотрудник — в ctx (auth.WithStaff), учётка — строка staff_accounts (порт StaffLinks —
// настоящий staff.LinkedPlayerTx, как в сборке cmd/admin-api).

// staffLinks — порт identity.StaffLinks над staff.LinkedPlayerTx (как cmd/admin-api/staff_links.go).
type staffLinks struct{}

func (staffLinks) LinkedUser(ctx context.Context, tx pgx.Tx, staffID uuid.UUID) (uuid.UUID, int64, error) {
	return staff.LinkedPlayerTx(ctx, tx, staffID)
}

// newAdminEnv — env под ролью admin: город XQ (e.city) и второй город XR (other).
func newAdminEnv(t *testing.T) (*env, uuid.UUID) {
	t.Helper()
	p := dbtest.NewPoolsAs(t, "admin")
	e := &env{owner: p.Owner, as: p.As, clock: clocktest.New(testNow)}
	e.city = e.seedCity(t, playerstest.City{Code: "XQ", Majority: 18, Enabled: true})
	return e, e.seedCity(t, playerstest.City{Code: "XR", Majority: 18, Enabled: true})
}

func (e *env) admin() players.AdminService {
	return players.NewAdmin(players.AdminDeps{DB: e.as, Clock: e.clock, StaffLinks: staffLinks{}})
}

// member — учётка сотрудника в базе (версия 1) и его сессия с правами роли.
func (e *env) member(t *testing.T, role perm.Role, cities ...uuid.UUID) *auth.Staff {
	t.Helper()
	id := uuid.New()
	e.exec(t, `INSERT INTO staff_accounts (id, email, display_name, created_at) VALUES ($1, $2, 'Сотрудник', now())`,
		id, id.String()[:8]+"@wf.example")
	return &auth.Staff{StaffID: id, SessionID: uuid.New(), Role: string(role), CityIDs: cities, Stage: auth.StageActive,
		Grants: perm.Grants(role), Version: 1, Label: "Сотрудник " + string(role)}
}

func asStaff(st *auth.Staff) context.Context { return auth.WithStaff(context.Background(), st) }

func actor(st *auth.Staff) players.Actor {
	return players.Actor{StaffID: st.StaffID, Version: st.Version}
}

func wantProblem(t *testing.T, name string, err error, status int, code string) {
	t.Helper()
	pe, ok := errors.AsType[httpx.ProblemError](err)
	if !ok || pe.Problem().Status != status || pe.Problem().Code != code {
		t.Fatalf("%s: %v, ждали %d %s", name, err, status, code)
	}
}

// texts — значения трёх полей свободного текста (NULL — "<nil>").
func (e *env) texts(t *testing.T, uid uuid.UUID) string {
	t.Helper()
	var s string
	if err := e.owner.QueryRow(context.Background(), `SELECT coalesce(display_name, '<nil>') || '|' ||
		coalesce(favourite_club, '<nil>') || '|' || coalesce(motto, '<nil>') || '|' || version
		FROM player_profiles WHERE user_id = $1`, uid).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

const (
	textName  = "Костя Секретный"
	textClub  = "Клуб Тайный"
	textMotto = "Девиз Скрытый"
)

// playerWithText — взрослый игрок города с заполненными именем, клубом и девизом.
func (e *env) playerWithText(t *testing.T, nick string, city uuid.UUID) uuid.UUID {
	t.Helper()
	uid := e.seedUser(t, playerstest.User{Nickname: nick, CityID: city})
	e.profile(t, uid, playerstest.Profile{Primary: "MID", DisplayName: textName, Motto: textMotto})
	e.exec(t, `UPDATE player_profiles SET favourite_club = $2 WHERE user_id = $1`, uid, textClub)
	return uid
}

var clearAll = []domain.PublicField{domain.FieldDisplayName, domain.FieldFavouriteClub, domain.FieldMotto}

// TestPlayersAdminAuditNoPII — журнал чтения, поиска (найден и нет) и очистки: причина — в reason, город — город
// игрока, в before/after нет значений display_name, favourite_club, motto и ника (спека §7.2, §9; бэкенд §7.6).
func TestPlayersAdminAuditNoPII(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	uid := e.playerWithText(t, "audit_pii", e.city)
	owner := e.member(t, perm.Owner)
	ctx, svc := asStaff(owner), e.admin()

	if _, err := svc.AdminProfile(ctx, uid, "обращение 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.LookupByNickname(ctx, "AUDIT_PII", "обращение 2"); err != nil {
		t.Fatal(err)
	}
	_, err := svc.LookupByNickname(ctx, "nobody_here", "обращение 3")
	wantProblem(t, "нет ника", err, http.StatusNotFound, players.CodeNotFound)
	if _, err := svc.ClearFields(ctx, actor(owner), uid, players.ClearInput{Fields: clearAll, ReasonCode: "other",
		Comment: "реклама в девизе"}); err != nil {
		t.Fatal(err)
	}
	rows, err := e.owner.Query(context.Background(), `SELECT action, coalesce(object_id::text, ''),
		coalesce(scope_city_id::text, ''), coalesce(reason, ''), coalesce(before::text, ''), coalesce(after::text, '')
		FROM audit_log WHERE actor_staff_id = $1 ORDER BY created_at, id`, owner.StaffID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var action, obj, city, reason, before, after string
		if err := rows.Scan(&action, &obj, &city, &reason, &before, &after); err != nil {
			t.Fatal(err)
		}
		for _, v := range []string{textName, textClub, textMotto, "audit_pii", "AUDIT_PII"} {
			if strings.Contains(before+after+reason, v) {
				t.Errorf("%s: в журнале %q — before %s after %s reason %q", action, v, before, after, reason)
			}
		}
		got = append(got, action+" "+obj+" "+city+" "+reason+" "+after)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	u, c := uid.String(), e.city.String()
	want := []string{
		"players.profile_read " + u + " " + c + " обращение 1 ",
		"players.lookup " + u + " " + c + " обращение 2 ",
		`players.lookup   обращение 3 {"result": "not_found"}`,
		"players.fields_cleared " + u + " " + c + ` реклама в девизе {"fields": ["display_name", "favourite_club", "motto"], "version": 2, "reason_code": "other"}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("журнал:\n%s\nждали:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestAdminProfile — профиль сотруднику: поля, видимость, adult, статус, 20 последних записей журнала согласий (новые
// сверху); без строки профиля — умолчания; нет права — 403; модератор чужого города, игрок без города, удалённый,
// несуществующий — один 404 без записи журнала.
func TestAdminProfile(t *testing.T) {
	t.Parallel()
	e, other := newAdminEnv(t)
	uid := e.playerWithText(t, "profile_admin", e.city)
	e.exec(t, `UPDATE player_profiles SET public_since = now(), public_consent_version = 'v7',
		public_fields = '{motto}' WHERE user_id = $1`, uid)
	for i := range 21 {
		e.exec(t, `INSERT INTO player_public_consents (id, user_id, action, consent_version, public_fields, client_kind,
			created_at) VALUES (gen_random_uuid(), $1, 'fields_changed', 'v' || $2::int, '{motto}', 'web',
			'2026-11-01'::timestamptz + make_interval(days => $2::int))`, uid, i)
	}
	owner := e.member(t, perm.Owner)
	svc := e.admin()
	p, err := svc.AdminProfile(asStaff(owner), uid, "обращение 1")
	if err != nil {
		t.Fatal(err)
	}
	if p.UserID != uid || p.Nickname != "profile_admin" || p.CityID != e.city || p.Status != "active" || !p.Adult ||
		p.DisplayName == nil || *p.DisplayName != textName || p.PrimaryPosition == nil || !p.ProfileComplete ||
		!p.Visibility.Public || p.Visibility.ConsentVersion == nil || *p.Visibility.ConsentVersion != "v7" ||
		len(p.Visibility.PublicFields) != 1 || p.Visibility.PublicSince == nil {
		t.Fatalf("профиль: %+v", p)
	}
	if len(p.Consents) != 20 || *p.Consents[0].ConsentVersion != "v20" || *p.Consents[19].ConsentVersion != "v1" ||
		p.Consents[0].ClientKind != "web" || p.Consents[0].Action != "fields_changed" {
		t.Fatalf("журнал согласий: %d %+v", len(p.Consents), p.Consents[0])
	}

	bare := e.seedUser(t, playerstest.User{Nickname: "bare_admin", CityID: e.city, Status: "pending_deletion"})
	p, err = svc.AdminProfile(asStaff(owner), bare, "обращение 2")
	if err != nil || p.Status != "pending_deletion" || p.DisplayName != nil || p.ProfileComplete ||
		p.Visibility.Public || p.Consents == nil || len(p.Consents) != 0 || p.PreferredTimes == nil {
		t.Fatalf("без строки профиля: %+v %v", p, err)
	}

	sup := e.member(t, perm.Support)
	if _, err := svc.AdminProfile(asStaff(sup), uid, "обращение 3"); err != nil {
		t.Fatalf("поддержка читает: %v", err)
	}
	noGrant := e.member(t, perm.Support)
	noGrant.Grants = nil
	_, err = svc.AdminProfile(asStaff(noGrant), uid, "обращение 4")
	wantProblem(t, "без права", err, http.StatusForbidden, httpx.CodeForbidden)

	audits := e.count(t, `SELECT count(*) FROM audit_log`)
	noCity := e.seedUser(t, playerstest.User{Nickname: "nocity_admin"})
	deleted := e.seedUser(t, playerstest.User{Nickname: "deleted_admin", CityID: e.city, Status: "deleted"})
	modForeign := e.member(t, perm.Moderator, other)
	for name, c := range map[string]struct {
		st  *auth.Staff
		uid uuid.UUID
	}{
		"модератор чужого": {modForeign, uid}, "без города": {owner, noCity}, "удалён": {owner, deleted},
		"нет игрока": {owner, uuid.New()},
	} {
		_, err := svc.AdminProfile(asStaff(c.st), c.uid, "обращение 5")
		wantProblem(t, name, err, http.StatusNotFound, players.CodeNotFound)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log`); n != audits {
		t.Fatalf("записей журнала у 404: %d, было %d", n, audits)
	}
	modOwn := e.member(t, perm.Moderator, e.city)
	if _, err := svc.AdminProfile(asStaff(modOwn), uid, "обращение 6"); err != nil {
		t.Fatalf("модератор своего: %v", err)
	}
}

// TestClearFields — очистка: поля → NULL, версия + 1, событие fields_cleared {user_id, fields, reason_code}; повтор
// (уже пусто) — 200 без события и записи версии, журнал пишется; без строки профиля — 200, строка не создаётся;
// other без комментария — 422 body.comment required; версия учётки ≠ снимку — 403; права и город — 403/404.
func TestClearFields(t *testing.T) {
	t.Parallel()
	e, other := newAdminEnv(t)
	uid := e.playerWithText(t, "clear_me", e.city)
	owner := e.member(t, perm.Owner)
	ctx, svc := asStaff(owner), e.admin()
	in := players.ClearInput{Fields: []domain.PublicField{domain.FieldMotto, domain.FieldDisplayName}, ReasonCode: "spam"}

	p, err := svc.ClearFields(ctx, actor(owner), uid, in)
	if err != nil {
		t.Fatal(err)
	}
	if p.DisplayName != nil || p.Motto != nil || p.FavouriteClub == nil || p.Version != 2 {
		t.Fatalf("ответ: %+v", p)
	}
	if got := e.texts(t, uid); got != "<nil>|"+textClub+"|<nil>|2" {
		t.Fatalf("строка: %s", got)
	}
	evs := e.events(t, uid)
	if len(evs) != 1 || evs[0].Type != players.EventFieldsCleared || evs[0].Version != 2 ||
		evs[0].Payload["reason_code"] != "spam" || len(evs[0].Payload["fields"].([]any)) != 2 ||
		evs[0].Payload["fields"].([]any)[0] != "display_name" {
		t.Fatalf("события: %+v", evs)
	}

	if _, err := svc.ClearFields(ctx, actor(owner), uid, in); err != nil {
		t.Fatalf("повтор: %v", err)
	}
	if got := e.texts(t, uid); got != "<nil>|"+textClub+"|<nil>|2" || len(e.events(t, uid)) != 1 {
		t.Fatalf("повтор записал: %s %d", got, len(e.events(t, uid)))
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE action = 'players.fields_cleared' AND object_id = $1`, uid); n != 2 {
		t.Fatalf("записей очистки %d, ждали 2", n)
	}

	bare := e.seedUser(t, playerstest.User{Nickname: "clear_bare", CityID: e.city})
	if _, err := svc.ClearFields(ctx, actor(owner), bare, in); err != nil {
		t.Fatalf("без строки профиля: %v", err)
	}
	if n := e.count(t, `SELECT count(*) FROM player_profiles WHERE user_id = $1`, bare); n != 0 || len(e.events(t, bare)) != 0 {
		t.Fatalf("без строки: строк %d, событий %d", n, len(e.events(t, bare)))
	}

	for _, comment := range []string{"", "   "} {
		_, err := svc.ClearFields(ctx, actor(owner), uid, players.ClearInput{Fields: clearAll, ReasonCode: "other",
			Comment: comment})
		pe, ok := errors.AsType[httpx.ProblemError](err)
		if !ok || pe.Problem().Status != http.StatusUnprocessableEntity || len(pe.Problem().Errors) != 1 ||
			pe.Problem().Errors[0] != (httpx.FieldError{Field: "body.comment", Code: "required"}) {
			t.Fatalf("other без комментария %q: %v", comment, err)
		}
	}

	fresh := e.playerWithText(t, "clear_stale", e.city)
	stale := *owner
	stale.Version = 0
	_, err = svc.ClearFields(asStaff(&stale), actor(&stale), fresh, in)
	wantProblem(t, "версия учётки", err, http.StatusForbidden, httpx.CodeForbidden)
	sup := e.member(t, perm.Support)
	_, err = svc.ClearFields(asStaff(sup), actor(sup), fresh, in)
	wantProblem(t, "поддержка", err, http.StatusForbidden, httpx.CodeForbidden)
	modForeign := e.member(t, perm.Moderator, other)
	_, err = svc.ClearFields(asStaff(modForeign), actor(modForeign), fresh, in)
	wantProblem(t, "модератор чужого", err, http.StatusNotFound, players.CodeNotFound)
	noCity := e.seedUser(t, playerstest.User{Nickname: "clear_nocity"})
	e.profile(t, noCity, playerstest.Profile{Motto: textMotto})
	_, err = svc.ClearFields(ctx, actor(owner), noCity, in)
	wantProblem(t, "без города", err, http.StatusNotFound, players.CodeNotFound)
	if got := e.texts(t, fresh); got != textName+"|"+textClub+"|"+textMotto+"|1" {
		t.Fatalf("отказы изменили строку: %s", got)
	}
	modOwn := e.member(t, perm.Moderator, e.city)
	if _, err := svc.ClearFields(asStaff(modOwn), actor(modOwn), fresh, in); err != nil {
		t.Fatalf("модератор своего: %v", err)
	}
}

// TestClearFieldsSelfAction — связь сотрудника с игроком → 409 players.self_action; связь, внесённая параллельно,
// пока очистка ждёт замок учётки (барьер, как TestStaffLinkedPlayerTxSeesLinkCommittedWhileWaiting), — тоже 409:
// порт перечитывает связь под замком. Строка не меняется, события нет.
func TestClearFieldsSelfAction(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	ctx0 := context.Background()
	in := players.ClearInput{Fields: clearAll, ReasonCode: "profanity"}
	svc := e.admin()

	linked := e.playerWithText(t, "self_linked", e.city)
	a := e.member(t, perm.Owner)
	e.exec(t, `INSERT INTO staff_player_links (staff_id, user_id, created_by, created_at) VALUES ($1, $2, $1, now())`,
		a.StaffID, linked)
	_, err := svc.ClearFields(asStaff(a), actor(a), linked, in)
	wantProblem(t, "связь", err, http.StatusConflict, players.CodeSelfAction)

	target := e.playerWithText(t, "self_waiting", e.city)
	b := e.member(t, perm.Owner)
	hold, err := e.owner.Begin(ctx0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx0) }()
	if _, err := hold.Exec(ctx0, `SELECT 1 FROM staff_accounts WHERE id = $1 FOR UPDATE`, b.StaffID); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx0, `INSERT INTO staff_player_links (staff_id, user_id, created_by, created_at)
		VALUES ($1, $2, $1, now())`, b.StaffID, target); err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx0, `UPDATE staff_accounts SET version = version + 1 WHERE id = $1`, b.StaffID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := svc.ClearFields(asStaff(b), actor(b), target, in)
		done <- err
	}()
	waitLockWaiters(t, e, 1)
	if err := hold.Commit(ctx0); err != nil {
		t.Fatal(err)
	}
	wantProblem(t, "связь во время ожидания", <-done, http.StatusConflict, players.CodeSelfAction)
	for _, uid := range []uuid.UUID{linked, target} {
		if got := e.texts(t, uid); got != textName+"|"+textClub+"|"+textMotto+"|1" || len(e.events(t, uid)) != 0 {
			t.Fatalf("self_action изменил: %s", got)
		}
	}
}

// waitLockWaiters — ждёт, пока n запросов базы теста встанут в ожидание замка (барьер вместо sleep).
func waitLockWaiters(t *testing.T, e *env, n int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for e.count(t, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`) < n {
		if time.Now().After(deadline) {
			t.Fatalf("ожидающих замок меньше %d", n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestClearFieldsRollback — сбой события откатывает всё: текст на месте, версии и записи журнала нет (D8).
func TestClearFieldsRollback(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	uid := e.playerWithText(t, "clear_rollback", e.city)
	owner := e.member(t, perm.Owner)
	e.failOutbox(t, players.EventFieldsCleared)
	if _, err := e.admin().ClearFields(asStaff(owner), actor(owner), uid, players.ClearInput{Fields: clearAll,
		ReasonCode: "spam"}); err == nil {
		t.Fatal("сбой события не дошёл")
	}
	if got := e.texts(t, uid); got != textName+"|"+textClub+"|"+textMotto+"|1" {
		t.Fatalf("откат: %s", got)
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE object_id = $1`, uid); n != 0 {
		t.Fatalf("журнал после отката: %d", n)
	}
}

// TestClearFieldsConcurrent — два сотрудника очищают одно поле разом (общий старт): оба 200, версия + 1 один раз,
// событие одно — второй ждёт FOR UPDATE и видит поле пустым.
func TestClearFieldsConcurrent(t *testing.T) {
	t.Parallel()
	e, _ := newAdminEnv(t)
	uid := e.playerWithText(t, "clear_race", e.city)
	svc := e.admin()
	in := players.ClearInput{Fields: []domain.PublicField{domain.FieldMotto}, ReasonCode: "spam"}
	sts := []*auth.Staff{e.member(t, perm.Owner), e.member(t, perm.Admin)}
	start := make(chan struct{})
	errs := make([]error, len(sts))
	var wg sync.WaitGroup
	for i, st := range sts {
		wg.Go(func() {
			<-start
			_, errs[i] = svc.ClearFields(asStaff(st), actor(st), uid, in)
		})
	}
	close(start)
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("ошибки: %v", errs)
	}
	if got := e.texts(t, uid); got != textName+"|"+textClub+"|<nil>|2" || len(e.events(t, uid)) != 1 {
		t.Fatalf("гонка: %s, событий %d", got, len(e.events(t, uid)))
	}
}

// TestLookupByNicknameService — поиск под ролью admin: текущий ник в любом регистре, ник в карантине (от now() базы) —
// текущий владелец, истёкший карантин, ник удалённого, игрок без города, модератор чужого города — 404.
func TestLookupByNicknameService(t *testing.T) {
	t.Parallel()
	e, other := newAdminEnv(t)
	uid := e.seedUser(t, playerstest.User{Nickname: "new_nick", CityID: e.city})
	gone := e.seedUser(t, playerstest.User{Nickname: "gone_nick", CityID: e.city, Status: "deleted"})
	e.exec(t, `INSERT INTO nickname_reservations (nickname_normalized, previous_user_id, expires_at)
		VALUES (normalize_text('old_nick'), $1, now() + interval '1 day'),
		       (normalize_text('stale_nick'), $1, now() - interval '1 second'),
		       (normalize_text('gone_old'), $2, now() + interval '1 day')`, uid, gone)
	noCity := e.seedUser(t, playerstest.User{Nickname: "nocity_nick"})
	owner := e.member(t, perm.Owner)
	svc := e.admin()
	for _, nick := range []string{"NEW_NICK", "old_nick"} {
		r, err := svc.LookupByNickname(asStaff(owner), nick, "обращение")
		if err != nil || r.UserID != uid || r.Nickname != "new_nick" || r.CityID != e.city || r.Status != "active" {
			t.Fatalf("%s: %+v %v", nick, r, err)
		}
	}
	modForeign := e.member(t, perm.Moderator, other)
	cases := map[string]*auth.Staff{"stale_nick": owner, "gone_nick": owner, "gone_old": owner, "nocity_nick": owner,
		"new_nick": modForeign, "no_such": owner}
	for nick, st := range cases {
		_, err := svc.LookupByNickname(asStaff(st), nick, "обращение")
		wantProblem(t, nick, err, http.StatusNotFound, players.CodeNotFound)
	}
	_ = noCity
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE action = 'players.lookup' AND object_id IS NULL`); n != len(cases) {
		t.Fatalf("записей поиска без результата %d, ждали %d", n, len(cases))
	}
}
