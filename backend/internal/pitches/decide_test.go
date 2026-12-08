package pitches_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/pitchestest"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
	"wf/backend/internal/staff"
)

// Решения модератора (спека §3.4 п. 5, §3.5, §3.8, §3.11, §7.2, Р29; план Task 9) под ролью admin: переходы, U5,
// аудит без свободного текста, события, правила заново при принятии предложения.

// staffLinks — порт identity.StaffLinks над staff.LinkedPlayerTx (как cmd/admin-api/staff_links.go): связь и версия
// учётки перечитываются под замком её строки в транзакции решения (R38).
type staffLinks struct{}

func (staffLinks) LinkedUser(ctx context.Context, tx pgx.Tx, staffID uuid.UUID) (uuid.UUID, int64, error) {
	return staff.LinkedPlayerTx(ctx, tx, staffID)
}

// decider — админский сервис решений на пуле env с настоящим портом связи.
func (e *env) decider() pitches.AdminService {
	return pitches.NewAdmin(pitches.AdminDeps{DB: e.as, Clock: e.clock, Geo: geo.New(e.as), Media: e.media,
		MediaTx: e.mediaTx, StaffLinks: staffLinks{}})
}

// member — учётка сотрудника в базе (версия 1) и его сессия роли role (модератор — с городами cities).
func (e *env) member(t *testing.T, role perm.Role, cities ...uuid.UUID) *auth.Staff {
	t.Helper()
	id := uuid.New()
	e.exec(t, `INSERT INTO staff_accounts (id, email, display_name, created_at) VALUES ($1, $2, 'Ольга В.', now())`,
		id, id.String()[:8]+"@wf.example")
	return &auth.Staff{StaffID: id, SessionID: uuid.New(), Role: string(role), CityIDs: cities, Stage: auth.StageActive,
		Grants: perm.Grants(role), Version: 1, Label: "Ольга В."}
}

// link — связь «сотрудник → учётка игрока» (U5).
func (e *env) link(t *testing.T, st *auth.Staff, userID uuid.UUID) {
	t.Helper()
	e.exec(t, `INSERT INTO staff_player_links (staff_id, user_id, created_by, created_at) VALUES ($1, $2, $1, now())`,
		st.StaffID, userID)
}

func act(st *auth.Staff) pitches.Actor { return pitches.Actor{Staff: st} }

// auditRow — запись журнала: before/after — JSON текстом (поиск свободного текста).
type auditRow struct {
	ObjectID, ScopeCity uuid.UUID
	ObjectType          string
	Before, After       string
	Reason, Label       string
}

func (e *env) audits(t *testing.T, action string) []auditRow {
	t.Helper()
	rows, err := e.owner.Query(context.Background(), `SELECT object_id, coalesce(scope_city_id, '00000000-0000-0000-0000-000000000000'),
		object_type, coalesce(before::text, ''), coalesce(after::text, ''), coalesce(reason, ''), coalesce(actor_label, '')
		FROM audit_log WHERE action = $1 ORDER BY created_at, id`, action)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []auditRow
	for rows.Next() {
		var r auditRow
		if err := rows.Scan(&r.ObjectID, &r.ScopeCity, &r.ObjectType, &r.Before, &r.After, &r.Reason, &r.Label); err != nil {
			t.Fatal(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// jsonOf — before/after записи журнала объектом.
func jsonOf(t *testing.T, s string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("журнал %q: %v", s, err)
	}
	return m
}

// pitchState — статус, версия и поля решения строки поля одной строкой.
func (e *env) pitchState(t *testing.T, id uuid.UUID) string {
	t.Helper()
	var s string
	if err := e.owner.QueryRow(context.Background(), `SELECT status::text || ' v' || version
		|| ' reviewed=' || coalesce(reviewed_by_label, '-') || ' reject=' || coalesce(reject_code, '-') || '/'
		|| coalesce(reject_comment, '-') || ' close=' || coalesce(close_code, '-')
		FROM pitches WHERE id = $1`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// TestTransitions — переходы §4: publish не pending, close не published, reject published, update rejected —
// 409 invalid_transition; версия старая — 409 version_conflict (раньше перехода); принятие предложения к закрытому
// полю — invalid_transition. Строки не меняются, событий нет.
func TestTransitions(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	mod := e.member(t, perm.Moderator, e.city)
	author := e.captain(t, "tr_author")
	pending := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	published := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published", Lat: center.Lat + 0.01})
	rejected := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "rejected", Lat: center.Lat + 0.02})
	closed := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "closed", Lat: center.Lat + 0.03})
	orphan := e.proposal(t, closed, e.captain(t, "tr_prop").UserID, `{"note": "Вход с парка"}`, testNow)

	_, err := svc.Publish(ctx, act(mod), published, 1, nil)
	wantCode(t, err, http.StatusConflict, pitches.CodeInvalidTransition)
	_, err = svc.Close(ctx, act(mod), pending, pitches.Decision{Version: 1, ReasonCode: "no_longer_exists"})
	wantCode(t, err, http.StatusConflict, pitches.CodeInvalidTransition)
	_, err = svc.Reject(ctx, act(mod), published, pitches.Decision{Version: 1, ReasonCode: "duplicate"})
	wantCode(t, err, http.StatusConflict, pitches.CodeInvalidTransition)
	_, err = svc.Update(ctx, act(mod), rejected, 1, pitches.Patch{Surface: domain.Opt[domain.Surface]{Set: true,
		V: domain.SurfaceNatural}})
	wantCode(t, err, http.StatusConflict, pitches.CodeInvalidTransition)
	_, err = svc.AcceptProposal(ctx, act(mod), orphan, 1)
	wantCode(t, err, http.StatusConflict, pitches.CodeInvalidTransition)
	// версия раньше перехода: старая версия у не того статуса — тоже version_conflict
	for _, v := range []int64{0, 2} {
		_, err = svc.Publish(ctx, act(mod), pending, v, nil)
		wantCode(t, err, http.StatusConflict, pitches.CodeVersionConflict)
		_, err = svc.Close(ctx, act(mod), pending, pitches.Decision{Version: v, ReasonCode: "no_longer_exists"})
		wantCode(t, err, http.StatusConflict, pitches.CodeVersionConflict)
	}
	for _, id := range []uuid.UUID{pending, published, rejected, closed} {
		if got := e.pitchState(t, id); !strings.Contains(got, " v1 ") || len(e.events(t, id)) != 0 {
			t.Fatalf("отказ изменил поле: %s", got)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM audit_log WHERE action LIKE 'pitches.%'`); n != 0 {
		t.Fatalf("аудит отказов: %d", n)
	}
}

// TestDecideRights — поддержка (права moderate нет) — 403 auth.forbidden; модератор чужого города и
// несуществующее — тот же 404; версия учётки ≠ снимку сессии (роль или города сменились) — 403; сессия не active —
// 403. Ничего не меняется.
func TestDecideRights(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "rights_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	pub := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published", Lat: center.Lat + 0.01})
	ph := e.photo(t, pub, author.UserID, media.StateReady, testNow)
	prop := e.proposal(t, pub, e.captain(t, "rights_prop").UserID, `{"note": "Вход с парка"}`, testNow)
	other := e.seedCity(t, pitchestest.City{Code: "XB", Enabled: true})

	calls := func(st *auth.Staff, pitchID, proposalID uuid.UUID) []error {
		a := act(st)
		_, e1 := svc.Publish(ctx, a, pitchID, 1, nil)
		_, e2 := svc.Reject(ctx, a, pitchID, pitches.Decision{Version: 1, ReasonCode: "duplicate"})
		_, e3 := svc.Update(ctx, a, pitchID, 1, pitches.Patch{HasParking: domain.Opt[bool]{Set: true, V: true}})
		_, e4 := svc.Close(ctx, a, pitchID, pitches.Decision{Version: 1, ReasonCode: "no_longer_exists"})
		_, e5 := svc.TakeDownPhoto(ctx, a, pitchID, ph, "people")
		_, e6 := svc.ReviewPhotos(ctx, a, pitchID, []uuid.UUID{ph})
		_, e7 := svc.DismissReports(ctx, a, pitchID, ph, testNow)
		_, e8 := svc.AcceptProposal(ctx, a, proposalID, 1)
		_, e9 := svc.RejectProposal(ctx, a, proposalID, pitches.Reason{ReasonCode: "incorrect"})
		return []error{e1, e2, e3, e4, e5, e6, e7, e8, e9}
	}
	for _, err := range calls(e.member(t, perm.Support), pid, prop) {
		wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	}
	foreign := e.member(t, perm.Moderator, other)
	for i, err := range calls(foreign, pid, prop) {
		code := pitches.CodeNotFound
		if i >= 7 {
			code = pitches.CodeProposalNotFound
		}
		wantCode(t, err, http.StatusNotFound, code)
	}
	for i, err := range calls(e.member(t, perm.Moderator, e.city), uuid.New(), uuid.New()) {
		code := pitches.CodeNotFound
		if i >= 7 {
			code = pitches.CodeProposalNotFound
		}
		wantCode(t, err, http.StatusNotFound, code)
	}
	// версия учётки поднялась после загрузки сессии — права снимка устарели (R38)
	stale := e.member(t, perm.Moderator, e.city)
	e.exec(t, `UPDATE staff_accounts SET version = 2 WHERE id = $1`, stale.StaffID)
	_, err := svc.Publish(ctx, act(stale), pid, 1, nil)
	wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	_, err = svc.AcceptProposal(ctx, act(stale), prop, 1)
	wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	// сессия под Reauth — 403 сценария (не доверяет конвейеру)
	re := e.member(t, perm.Owner)
	re.Reauth = true
	_, err = svc.Close(ctx, act(re), pub, pitches.Decision{Version: 1, ReasonCode: "no_longer_exists"})
	wantCode(t, err, http.StatusForbidden, httpx.CodeForbidden)
	if got := e.pitchState(t, pid) + "|" + e.pitchState(t, pub); got != "pending v1 reviewed=- reject=-/- close=-|"+
		"published v1 reviewed=Модератор reject=-/- close=-" {
		t.Fatalf("отказы изменили поля: %s", got)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE status <> 'pending'`); n != 0 {
		t.Fatalf("отказы решили предложение")
	}
}

// TestPublish — pending → published: reviewed_* (подпись — Staff.Label), version + 1, событие published, аудит
// pitches.published со scope города; ответ — карточка после решения.
func TestPublish(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	author := e.captain(t, "pub_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	mod := e.member(t, perm.Moderator, e.city)
	card, err := svc.Publish(context.Background(), act(mod), pid, 1, []uuid.UUID{})
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != domain.StatusPublished || card.Version != 2 || card.Decision.ReviewedByLabel == nil ||
		*card.Decision.ReviewedByLabel != "Ольга В." || card.Decision.ReviewedAt == nil ||
		!card.Decision.ReviewedAt.Equal(testNow) {
		t.Fatalf("карточка %+v", card)
	}
	if got := e.pitchState(t, pid); got != "published v2 reviewed=Ольга В. reject=-/- close=-" {
		t.Fatalf("поле: %s", got)
	}
	evs := e.events(t, pid)
	if len(evs) != 1 || evs[0].Type != pitches.EventPublished || evs[0].Version != 2 ||
		evs[0].Payload["submitted_by"] != author.UserID.String() || evs[0].Payload["city_id"] != e.city.String() {
		t.Fatalf("события %+v", evs)
	}
	as := e.audits(t, "pitches.published")
	if len(as) != 1 || as[0].ObjectID != pid || as[0].ScopeCity != e.city || as[0].ObjectType != "pitch" ||
		as[0].Label != "Ольга В." || jsonOf(t, as[0].After)["status"] != "published" {
		t.Fatalf("аудит %+v", as)
	}
}

// TestRejectDetachesPhotos — pending → rejected: other без комментария (и из одних пробелов) — 422 body.comment
// required, длиннее 1000 — length; строки фото удалены (жалобы — каскадом), объекты media detached (Р20);
// reviewed_* — кто отклонил (контракт: «когда опубликовано или отклонено»); комментарий — в reject_comment и reason
// аудита, не в before/after; событие rejected {reason_code}.
func TestRejectDetachesPhotos(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "rej_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID})
	ph1 := e.photo(t, pid, author.UserID, media.StateReady, testNow.Add(-time.Hour))
	ph2 := e.photo(t, pid, author.UserID, media.StateProcessing, testNow)
	e.report(t, ph1, e.player(t, "rej_rep").UserID, "people", "Там мой сын", testNow)
	mod := e.member(t, perm.Moderator, e.city)

	_, err := svc.Reject(ctx, act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "other"})
	wantField(t, err, "comment", domain.RuleRequired)
	_, err = svc.Reject(ctx, act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "other", Comment: "   "})
	wantField(t, err, "comment", domain.RuleRequired)
	_, err = svc.Reject(ctx, act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "duplicate",
		Comment: strings.Repeat("я", 1001)})
	wantField(t, err, "comment", domain.RuleLength)

	const comment = "Это поле уже есть — «Школа 25, коробка»" // форма freetext.Clean (NFKC: «№» стал бы «No»)
	card, err := svc.Reject(ctx, act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "duplicate",
		Comment: "  " + comment + " "})
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != domain.StatusRejected || len(card.Photos) != 0 || card.Decision.RejectComment == nil ||
		*card.Decision.RejectComment != comment {
		t.Fatalf("карточка %+v", card)
	}
	if got := e.pitchState(t, pid); got != "rejected v2 reviewed=Ольга В. reject=duplicate/"+comment+" close=-" {
		t.Fatalf("поле: %s", got)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photos WHERE pitch_id = $1`, pid); n != 0 {
		t.Fatalf("строк фото %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_photo_reports`); n != 0 {
		t.Fatalf("жалоб %d", n)
	}
	if n := e.count(t, `SELECT count(*) FROM media_objects WHERE id = ANY($1) AND state = 'detached'`,
		[]uuid.UUID{ph1, ph2}); n != 2 {
		t.Fatalf("откреплено %d", n)
	}
	evs := e.events(t, pid)
	if len(evs) != 1 || evs[0].Type != pitches.EventRejected || evs[0].Payload["reason_code"] != "duplicate" {
		t.Fatalf("события %+v", evs)
	}
	as := e.audits(t, "pitches.rejected")
	if len(as) != 1 || as[0].Reason != comment || strings.Contains(as[0].Before+as[0].After, "Школа") ||
		jsonOf(t, as[0].After)["reason_code"] != "duplicate" || as[0].ScopeCity != e.city {
		t.Fatalf("аудит %+v", as)
	}
}

// TestAuditNoFreeText — правка модератора меняет note и surface: в before/after — fields ["note","surface"] и
// значения surface, текста note нет ни там, ни там (§3.8); событие changed {fields, moderator}; без изменений — 200
// без записи, аудита и события (R10); у pending — то же событие.
func TestAuditNoFreeText(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "anf_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	const oldNote, newNote = "Сторож Иван Петрович пускает", "Калитка у школы, код 1234"
	e.exec(t, `UPDATE pitches SET note = $2 WHERE id = $1`, pid, oldNote)
	mod := e.member(t, perm.Moderator, e.city)
	card, err := svc.Update(ctx, act(mod), pid, 1, pitches.Patch{
		Note:    domain.Opt[string]{Set: true, V: newNote},
		Surface: domain.Opt[domain.Surface]{Set: true, V: domain.SurfaceNatural}})
	if err != nil {
		t.Fatal(err)
	}
	if card.Version != 2 || card.Note == nil || *card.Note != newNote || card.Surface != domain.SurfaceNatural {
		t.Fatalf("карточка %+v", card)
	}
	as := e.audits(t, "pitches.updated")
	if len(as) != 1 {
		t.Fatalf("аудит %+v", as)
	}
	for _, s := range []string{as[0].Before, as[0].After} {
		if strings.Contains(s, "Иван") || strings.Contains(s, "Калитка") || strings.Contains(s, "1234") {
			t.Fatalf("текст note в журнале: %s", s)
		}
		if got, _ := json.Marshal(jsonOf(t, s)["fields"]); string(got) != `["note","surface"]` {
			t.Fatalf("fields %s в %s", got, s)
		}
	}
	if jsonOf(t, as[0].Before)["surface"] != "artificial" || jsonOf(t, as[0].After)["surface"] != "natural" ||
		as[0].ScopeCity != e.city {
		t.Fatalf("значения surface: %+v", as[0])
	}
	evs := e.events(t, pid)
	if len(evs) != 1 || evs[0].Type != pitches.EventChanged || evs[0].Payload["source"] != pitches.SourceModerator {
		t.Fatalf("события %+v", evs)
	}
	// без изменений — R10
	same, err := svc.Update(ctx, act(mod), pid, 2, pitches.Patch{Note: domain.Opt[string]{Set: true, V: newNote}})
	if err != nil || same.Version != 2 || len(e.audits(t, "pitches.updated")) != 1 || len(e.events(t, pid)) != 1 {
		t.Fatalf("правка без изменений: %+v %v", same, err)
	}
	// pending — тоже changed {moderator}
	pend := e.pitch(t, pitchestest.Pitch{By: author.UserID, Lat: center.Lat + 0.01})
	if _, err := svc.Update(ctx, act(mod), pend, 1, pitches.Patch{HasLighting: domain.Opt[bool]{Set: true, V: true}}); err != nil {
		t.Fatal(err)
	}
	if evs := e.events(t, pend); len(evs) != 1 || evs[0].Payload["source"] != pitches.SourceModerator {
		t.Fatalf("события pending %+v", evs)
	}
}

// TestUpdateAdminRules — правила §3.3 и проверки города модераторской правки: цена — валюта страны сейчас (Review
// Focus 2), присланный архивный район — 422 district_not_found, сохранённый архивный не перепроверяется (Review
// Focus 1), точка дальше 75 км — 422 too_far_from_city, free при цене — 422 conflict.
func TestUpdateAdminRules(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "uar_author")
	d := e.district(t, e.city, "Архивный")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published", DistrictID: &d})
	e.exec(t, `UPDATE districts SET archived_at = now() WHERE id = $1`, d)
	e.exec(t, `UPDATE countries SET currency = 'KZT' WHERE code = 'XA'`)
	mod := e.member(t, perm.Moderator, e.city)
	card, err := svc.Update(ctx, act(mod), pid, 1, pitches.Patch{PricePerHourMinor: domain.Opt[int64]{Set: true, V: 150000}})
	if err != nil {
		t.Fatal(err)
	}
	if card.Currency == nil || *card.Currency != "KZT" || card.PricePerHourMinor == nil || *card.PricePerHourMinor != 150000 {
		t.Fatalf("цена и валюта %+v %+v", deref(card.PricePerHourMinor), deref(card.Currency))
	}
	if after := jsonOf(t, e.audits(t, "pitches.updated")[0].After); after["currency"] != "KZT" ||
		after["price_per_hour_minor"] != float64(150000) {
		t.Fatalf("аудит цены %+v", after)
	}
	_, err = svc.Update(ctx, act(mod), pid, 2, pitches.Patch{DistrictID: domain.Opt[uuid.UUID]{Set: true, V: d}})
	wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeDistrictNotFound)
	_, err = svc.Update(ctx, act(mod), pid, 2, pitches.Patch{Location: domain.Opt[domain.Point]{Set: true,
		V: north(center, 75_100)}})
	wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeTooFarFromCity)
	_, err = svc.Update(ctx, act(mod), pid, 2, pitches.Patch{Free: domain.Opt[bool]{Set: true, V: true}})
	if p := problem(t, err); p.Status != http.StatusUnprocessableEntity || len(p.Errors) != 1 || p.Errors[0].Code != domain.RuleConflict {
		t.Fatalf("free при цене: %+v", p)
	}
	if got := e.pitchState(t, pid); !strings.HasPrefix(got, "published v2 ") {
		t.Fatalf("отказы изменили поле: %s", got)
	}
}

// TestCloseClosesProposals — published → closed (код причины, комментарий — только в reason аудита, у other —
// обязателен): открытые предложения → closed (decided_at, version + 1, комментария нет — контракт: comment не null
// только у rejected), по каждому edit_decided {closed, reason_code null}; отозванное не трогается; событие closed.
func TestCloseClosesProposals(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "close_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	c1, c2, c3 := e.captain(t, "close_p1"), e.captain(t, "close_p2"), e.captain(t, "close_p3")
	p1 := e.proposal(t, pid, c1.UserID, `{"note": "Вход с парка"}`, testNow.Add(-2*time.Hour))
	p2 := e.proposal(t, pid, c2.UserID, `{"has_parking": true}`, testNow.Add(-time.Hour))
	p3 := e.proposal(t, pid, c3.UserID, `{"has_lighting": true}`, testNow.Add(-time.Hour))
	e.exec(t, `UPDATE pitch_edit_proposals SET status = 'withdrawn', decided_at = now(), version = 2 WHERE id = $1`, p3)
	mod := e.member(t, perm.Moderator, e.city)

	_, err := svc.Close(ctx, act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "other"})
	wantField(t, err, "comment", domain.RuleRequired)
	const comment = "Коробку снесли летом"
	card, err := svc.Close(ctx, act(mod), pid, pitches.Decision{Version: 1, ReasonCode: "no_longer_exists",
		Comment: comment})
	if err != nil {
		t.Fatal(err)
	}
	if card.Status != domain.StatusClosed || card.Decision.CloseCode == nil || *card.Decision.CloseCode != "no_longer_exists" ||
		len(card.OpenProposals) != 0 {
		t.Fatalf("карточка %+v", card)
	}
	if got := e.pitchState(t, pid); got != "closed v2 reviewed=Модератор reject=-/- close=no_longer_exists" {
		t.Fatalf("поле: %s", got)
	}
	for _, p := range []uuid.UUID{p1, p2} {
		if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE id = $1 AND status = 'closed'
			AND decided_at = $2 AND version = 2 AND comment IS NULL AND reviewed_by_staff_id IS NULL`, p, testNow); n != 1 {
			t.Fatalf("предложение %s не закрыто", p)
		}
		evs := e.events(t, p)
		if len(evs) != 1 || evs[0].Type != pitches.EventEditDecided || evs[0].Version != 2 ||
			evs[0].Payload["decision"] != pitches.DecisionClosed || evs[0].Payload["reason_code"] != nil {
			t.Fatalf("события предложения %+v", evs)
		}
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE id = $1 AND status = 'withdrawn'`, p3); n != 1 ||
		len(e.events(t, p3)) != 0 {
		t.Fatal("отозванное тронуто")
	}
	evs := e.events(t, pid)
	if len(evs) != 1 || evs[0].Type != pitches.EventClosed || evs[0].Payload["reason_code"] != "no_longer_exists" {
		t.Fatalf("события поля %+v", evs)
	}
	as := e.audits(t, "pitches.closed")
	if len(as) != 1 || as[0].Reason != comment || strings.Contains(as[0].After, "снесли") ||
		jsonOf(t, as[0].After)["proposals_closed"] != float64(2) {
		t.Fatalf("аудит %+v", as)
	}
	// «Мои предложения» автора закрытого: комментария нет (Task 5, ревью)
	mine, err := e.svc().ListMyProposals(ctx, c1.UserID, "", 10)
	if err != nil || len(mine.Items) != 1 || mine.Items[0].Status != pitches.ProposalClosed || mine.Items[0].Comment != nil {
		t.Fatalf("мои предложения %+v %v", mine, err)
	}
}

// TestAcceptProposal — принятие: «стало» поверх текущего, version + 1 поля, предложение accepted (reviewed_*,
// decided_at, комментария нет), события changed {fields, proposal} и edit_decided {accepted}, аудит
// pitches.proposal_accepted без текста; повтор — 409 proposal_closed; поле изменилось — 409 version_conflict.
// Отклонение: other без комментария — 422, код и комментарий автору, edit_decided {rejected, reason_code}.
func TestAcceptProposal(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "acc_author")
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})
	prop := e.captain(t, "acc_prop")
	p1 := e.proposal(t, pid, prop.UserID, `{"note": "Вход с парка, сторож Иван", "surface": "natural"}`, testNow)
	mod := e.member(t, perm.Moderator, e.city)

	_, err := svc.AcceptProposal(ctx, act(mod), p1, 2)
	wantCode(t, err, http.StatusConflict, pitches.CodeVersionConflict)
	out, err := svc.AcceptProposal(ctx, act(mod), p1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != pitches.ProposalAccepted || out.Comment != nil || out.DecidedAt == nil || out.PitchVersion != 2 {
		t.Fatalf("предложение %+v", out)
	}
	var note, surface string
	if err := e.owner.QueryRow(ctx, `SELECT note, surface::text FROM pitches WHERE id = $1 AND version = 2`, pid).
		Scan(&note, &surface); err != nil || note != "Вход с парка, сторож Иван" || surface != "natural" {
		t.Fatalf("поле: %q %q %v", note, surface, err)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE id = $1 AND reviewed_by_label = 'Ольга В.'
		AND version = 2`, p1); n != 1 {
		t.Fatal("решение предложения не записано")
	}
	if evs := e.events(t, pid); len(evs) != 1 || evs[0].Type != pitches.EventChanged ||
		evs[0].Payload["source"] != pitches.SourceProposal || evs[0].Version != 2 {
		t.Fatalf("события поля %+v", evs)
	}
	if evs := e.events(t, p1); len(evs) != 1 || evs[0].Payload["decision"] != pitches.DecisionAccepted ||
		evs[0].Payload["proposed_by"] != prop.UserID.String() {
		t.Fatalf("события предложения %+v", evs)
	}
	as := e.audits(t, "pitches.proposal_accepted")
	if len(as) != 1 || strings.Contains(as[0].Before+as[0].After, "Иван") || as[0].ScopeCity != e.city ||
		jsonOf(t, as[0].After)["surface"] != "natural" {
		t.Fatalf("аудит %+v", as)
	}
	_, err = svc.AcceptProposal(ctx, act(mod), p1, 2)
	wantCode(t, err, http.StatusConflict, pitches.CodeProposalClosed)

	// отклонение
	p2 := e.proposal(t, pid, e.captain(t, "acc_prop2").UserID, `{"has_parking": true}`, testNow)
	_, err = svc.RejectProposal(ctx, act(mod), p2, pitches.Reason{ReasonCode: "other"})
	wantField(t, err, "comment", domain.RuleRequired)
	rej, err := svc.RejectProposal(ctx, act(mod), p2, pitches.Reason{ReasonCode: "incorrect",
		Comment: "Парковки нет — проверили"})
	if err != nil {
		t.Fatal(err)
	}
	if rej.Status != pitches.ProposalRejected || rej.RejectCode == nil || *rej.RejectCode != "incorrect" ||
		rej.Comment == nil || *rej.Comment != "Парковки нет — проверили" {
		t.Fatalf("отклонённое %+v", rej)
	}
	if evs := e.events(t, p2); len(evs) != 1 || evs[0].Payload["decision"] != pitches.DecisionRejected ||
		evs[0].Payload["reason_code"] != "incorrect" {
		t.Fatalf("события отклонения %+v", evs)
	}
	if as := e.audits(t, "pitches.proposal_rejected"); len(as) != 1 || as[0].Reason != "Парковки нет — проверили" ||
		strings.Contains(as[0].After, "Парковки") {
		t.Fatalf("аудит отклонения %+v", as)
	}
	_, err = svc.RejectProposal(ctx, act(mod), p2, pitches.Reason{ReasonCode: "incorrect"})
	wantCode(t, err, http.StatusConflict, pitches.CodeProposalClosed)
	if n := e.count(t, `SELECT version FROM pitches WHERE id = $1`, pid); n != 2 {
		t.Fatalf("отклонение предложения изменило поле: v%d", n)
	}
}

// TestAcceptRevalidates — правила заново при принятии: текст, записанный SQL в обход домена и не проходящий
// freetext, — 422 по body.changes.note; всё совпало с текущим — 422 nothing_to_change; цена после смены валюты страны
// — валюта текущая (Review Focus 2); {free: true} без price: null у поля, которому модератор потом поставил цену, —
// понятный 422 conflict, а не 500 (Task 2 m2).
func TestAcceptRevalidates(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	author := e.captain(t, "rv_author")
	mod := e.member(t, perm.Moderator, e.city)
	pid := e.pitch(t, pitchestest.Pitch{By: author.UserID, Status: "published"})

	bad := e.proposal(t, pid, e.captain(t, "rv_bad").UserID, `{"note": "звони +7 999 123-45-67"}`, testNow)
	_, err := svc.AcceptProposal(ctx, act(mod), bad, 1)
	p := problem(t, err)
	if p.Status != http.StatusUnprocessableEntity || p.Code != httpx.CodeValidationFailed || len(p.Errors) != 1 ||
		p.Errors[0].Field != "body.changes.note" {
		t.Fatalf("стоп-лист: %+v", p)
	}
	same := e.proposal(t, pid, e.captain(t, "rv_same").UserID, `{"surface": "artificial"}`, testNow)
	_, err = svc.AcceptProposal(ctx, act(mod), same, 1)
	wantCode(t, err, http.StatusUnprocessableEntity, pitches.CodeNothingToChange)

	e.exec(t, `UPDATE countries SET currency = 'KZT' WHERE code = 'XA'`)
	priced := e.proposal(t, pid, e.captain(t, "rv_price").UserID, `{"price_per_hour_minor": 200000}`, testNow)
	if _, err := svc.AcceptProposal(ctx, act(mod), priced, 1); err != nil {
		t.Fatal(err)
	}
	var cur string
	if err := e.owner.QueryRow(ctx, `SELECT currency FROM pitches WHERE id = $1`, pid).Scan(&cur); err != nil || cur != "KZT" {
		t.Fatalf("валюта %q %v", cur, err)
	}
	free := e.proposal(t, pid, e.captain(t, "rv_free").UserID, `{"free": true}`, testNow)
	_, err = svc.AcceptProposal(ctx, act(mod), free, 2)
	p = problem(t, err)
	if p.Status != http.StatusUnprocessableEntity || p.Code != httpx.CodeValidationFailed || len(p.Errors) != 1 ||
		p.Errors[0].Code != domain.RuleConflict {
		t.Fatalf("free при цене: %+v", p)
	}
	if n := e.count(t, `SELECT count(*) FROM pitch_edit_proposals WHERE status = 'pending'`); n != 3 {
		t.Fatalf("открытых %d", n)
	}
}

// TestSelfAction — U5 (Р29): публикация и отклонение своего поля, решение по своему предложению — 409 self_action;
// связь, внесённая параллельно, пока решение ждёт замок учётки, — тоже 409 (порт перечитывает её под замком, барьер
// как TestStaffLinkedPlayerTxSeesLinkCommittedWhileWaiting); правка и закрытие своего — проходят.
func TestSelfAction(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	mod := e.member(t, perm.Moderator, e.city)
	me := e.captain(t, "self_me")
	e.link(t, mod, me.UserID)
	own := e.pitch(t, pitchestest.Pitch{By: me.UserID})
	_, err := svc.Publish(ctx, act(mod), own, 1, nil)
	wantCode(t, err, http.StatusConflict, pitches.CodeSelfAction)
	_, err = svc.Reject(ctx, act(mod), own, pitches.Decision{Version: 1, ReasonCode: "duplicate"})
	wantCode(t, err, http.StatusConflict, pitches.CodeSelfAction)
	pub := e.pitch(t, pitchestest.Pitch{By: e.captain(t, "self_author").UserID, Status: "published",
		Lat: center.Lat + 0.01})
	myProp := e.proposal(t, pub, me.UserID, `{"has_parking": true}`, testNow)
	_, err = svc.AcceptProposal(ctx, act(mod), myProp, 1)
	wantCode(t, err, http.StatusConflict, pitches.CodeSelfAction)
	_, err = svc.RejectProposal(ctx, act(mod), myProp, pitches.Reason{ReasonCode: "incorrect"})
	wantCode(t, err, http.StatusConflict, pitches.CodeSelfAction)
	if got := e.pitchState(t, own); got != "pending v1 reviewed=- reject=-/- close=-" {
		t.Fatalf("self_action изменил поле: %s", got)
	}
	// правка и закрытие своего — о месте, а не о себе
	ownPub := e.pitch(t, pitchestest.Pitch{By: me.UserID, Status: "published", Lat: center.Lat + 0.02})
	if _, err := svc.Update(ctx, act(mod), own, 1, pitches.Patch{HasParking: domain.Opt[bool]{Set: true, V: true}}); err != nil {
		t.Fatalf("правка своего: %v", err)
	}
	if _, err := svc.Close(ctx, act(mod), ownPub, pitches.Decision{Version: 1, ReasonCode: "not_accessible"}); err != nil {
		t.Fatalf("закрытие своего: %v", err)
	}

	// связь во время ожидания замка учётки
	other := e.member(t, perm.Moderator, e.city)
	target := e.captain(t, "self_waiting")
	tp := e.pitch(t, pitchestest.Pitch{By: target.UserID, Lat: center.Lat + 0.03})
	hold, err := e.owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(ctx) }()
	for _, q := range []string{`SELECT 1 FROM staff_accounts WHERE id = $1 FOR UPDATE`,
		`INSERT INTO staff_player_links (staff_id, user_id, created_by, created_at) VALUES ($1, $2, $1, now())`,
		`UPDATE staff_accounts SET version = version + 1 WHERE id = $1`} {
		args := []any{other.StaffID}
		if strings.Contains(q, "$2") {
			args = append(args, target.UserID)
		}
		if _, err := hold.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := svc.Publish(ctx, act(other), tp, 1, nil)
		done <- err
	}()
	pitchestest.WaitLockWaiters(t, e.owner, 1)
	if err := hold.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	wantCode(t, <-done, http.StatusConflict, pitches.CodeSelfAction)
	if got := e.pitchState(t, tp); !strings.HasPrefix(got, "pending v1 ") {
		t.Fatalf("поле после self_action: %s", got)
	}
}

// TestDecideDeletedAuthor — автор поля и предлагающий удалены (Review Focus 4): публикация и решение по предложению
// проходят, U5 не срабатывает ложно (у сотрудника связи нет).
func TestDecideDeletedAuthor(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	svc := e.decider()
	ctx := context.Background()
	gone := e.captain(t, "del_author")
	pid := e.pitch(t, pitchestest.Pitch{By: gone.UserID})
	pub := e.pitch(t, pitchestest.Pitch{By: e.captain(t, "del_pub").UserID, Status: "published", Lat: center.Lat + 0.01})
	prop := e.proposal(t, pub, gone.UserID, `{"has_parking": true}`, testNow)
	e.exec(t, `UPDATE users SET status = 'deleted', deleted_at = now() WHERE id = $1`, gone.UserID)
	mod := e.member(t, perm.Moderator, e.city)
	card, err := svc.Publish(ctx, act(mod), pid, 1, nil)
	if err != nil || card.Status != domain.StatusPublished || !card.Author.Deleted {
		t.Fatalf("публикация удалённого: %+v %v", card.Author, err)
	}
	out, err := svc.AcceptProposal(ctx, act(mod), prop, 1)
	if err != nil || out.Status != pitches.ProposalAccepted || !out.Author.Deleted {
		t.Fatalf("принятие удалённого: %+v %v", out, err)
	}
}
