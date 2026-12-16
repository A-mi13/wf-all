package app

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/db"
)

func changeCity(e *env, uid, city uuid.UUID) error {
	return db.InTx(context.Background(), e.a.pool, func(ctx context.Context, tx pgx.Tx) error {
		return e.a.ChangeCityInTx(ctx, tx, uid, city)
	})
}

// §10.2: город сменён — users.city_id, версия + 1, событие city_changed (from/to), аудит; тот же город — ничего; нет
// города или страна выключена — ErrCityNotFound без записей; нет аккаунта и удалённый — свои ошибки.
func TestChangeCityInTx(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "city_move")
	_, _, _, ver0 := userState(t, e, uid)
	if err := changeCity(e, uid, cities.main); err != nil {
		t.Fatal(err)
	}
	if _, _, _, ver := userState(t, e, uid); ver != ver0 || count(t, e.owner, `SELECT count(*) FROM outbox`) != 0 {
		t.Fatal("тот же город что-то записал")
	}
	for name, c := range map[string]uuid.UUID{"выключенная страна": cities.disabled, "нет города": uuid.New()} {
		if err := changeCity(e, uid, c); !errors.Is(err, ErrCityNotFound) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if err := changeCity(e, uid, cities.other); err != nil {
		t.Fatal(err)
	}
	_, _, _, ver := userState(t, e, uid)
	if ver != ver0+1 || count(t, e.owner, `SELECT count(*) FROM users WHERE id = $1 AND city_id = $2`, uid, cities.other) != 1 {
		t.Fatalf("город не сменён: версия %d (было %d)", ver, ver0)
	}
	var raw []byte
	var ev int64
	if err := e.owner.QueryRow(context.Background(), `SELECT payload, aggregate_version FROM outbox WHERE event_type = $1
		AND aggregate_id = $2`, identity.EventCityChanged, uid).Scan(&raw, &ev); err != nil {
		t.Fatal(err)
	}
	var p identity.CityChangedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	if p.UserID != uid || p.FromCityID != cities.main || p.ToCityID != cities.other || ev != ver {
		t.Fatalf("city_changed %+v v%d", p, ev)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM audit_log WHERE action = $1 AND object_id = $2 AND actor_user_id = $2`,
		ActionCityChanged, uid); n != 1 {
		t.Fatal("аудит смены города")
	}
	if err := changeCity(e, uuid.New(), cities.main); !errors.Is(err, identity.ErrUserNotFound) {
		t.Fatalf("нет аккаунта: %v", err)
	}
	acctExec(t, e, `UPDATE users SET status = 'deleted' WHERE id = $1`, uid)
	if err := changeCity(e, uid, cities.main); !errors.Is(err, ErrUserDeleted) {
		t.Fatalf("удалённый: %v", err)
	}
}

// R39 (Q6, вариант (а)): смена города отзывает открытую заявку прежнего города — withdrawn с событием и письмом
// captain_application_withdrawn_city в той же tx; паузы нет — подача в новом городе сразу проходит; допуск прежнего
// города на месте.
func TestChangeCityWithdrawNoCooldown(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "city_withdraw")
	ctx := context.Background()
	open, err := e.a.SubmitCaptainApplication(ctx, uid, CaptainApplicationInput{Note: ptr("играю по средам")})
	if err != nil {
		t.Fatal(err)
	}
	permitApp := grantPermit(t, e, uid, cities.disabled) // допуск другого города — не трогается
	if err := changeCity(e, uid, cities.other); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'withdrawn'
		AND closed_at = $2 AND version = 2 AND reviewed_at IS NULL`, open.ID, testNow); n != 1 {
		t.Fatal("заявка прежнего города не отозвана")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM outbox WHERE event_type = $1 AND aggregate_id = $2
		AND aggregate_version = 2`, identity.EventCaptainApplicationWithdrawn, open.ID); n != 1 {
		t.Fatal("события отзыва нет")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM river_job WHERE kind = 'mail.send' AND args->>'mail' = $1
		AND args->>'ref' = $2`, MailCaptainApplicationWithdrawnCity, open.ID.String()); n != 1 {
		t.Fatal("письма об отзыве нет")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM role_assignments WHERE application_id = $1 AND revoked_at IS NULL`,
		permitApp); n != 1 {
		t.Fatal("допуск прежнего города снят")
	}
	got, err := e.a.SubmitCaptainApplication(ctx, uid, CaptainApplicationInput{Note: ptr("новый город")})
	if err != nil || got.CityID != cities.other {
		t.Fatalf("подача в новом городе после отзыва сменой города: %+v %v", got, err)
	}
	if c, err := e.a.MyCaptaincy(ctx, uid); err != nil || c.AvailableAt != nil {
		t.Fatalf("пауза после отзыва сменой города: %+v %v", c, err)
	}
}

// План teams 2, R21: смена города не отзывает заявку «принимает команду» (она в городе команды) — открытая обычная
// заявка прежнего города отзывается с письмом, помеченная остаётся pending без события и письма.
func TestChangeCityKeepsHandover(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "city_handover")
	ctx := context.Background()
	plain, err := e.a.SubmitCaptainApplication(ctx, uid, CaptainApplicationInput{})
	if err != nil {
		t.Fatal(err)
	}
	marked, err := handover(e, uid, cities.other, uuid.New(), uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	var third uuid.UUID
	if err := e.owner.QueryRow(ctx, `INSERT INTO cities (country_id, name, slug, timezone, status, centroid)
		SELECT id, 'Третий QA', 'qa-three', 'America/New_York', 'live', ST_SetSRID(ST_MakePoint(42.1, 45.2), 4326)::geography
		FROM countries WHERE code = 'QA' RETURNING id`).Scan(&third); err != nil {
		t.Fatal(err)
	}
	if err := changeCity(e, uid, third); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'withdrawn'`, plain.ID); n != 1 {
		t.Fatal("обычная заявка прежнего города не отозвана")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'pending'
		AND version = 1`, marked); n != 1 {
		t.Fatal("заявка «принимает команду» отозвана сменой города")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM outbox WHERE event_type = $1 AND aggregate_id = $2`,
		identity.EventCaptainApplicationWithdrawn, marked); n != 0 {
		t.Fatal("событие отзыва помеченной")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM river_job WHERE kind = 'mail.send' AND args->>'mail' = $1`,
		MailCaptainApplicationWithdrawnCity); n != 1 {
		t.Fatalf("писем об отзыве %d, ждали 1 (только обычной)", n)
	}
}

// Раунд 1 ревью Task 3, I-2: обычная заявка помечена передачей, игрок переехал (R21 её не отозвал) — снятие пометки
// отзывает её (withdrawn, событие, без письма): открытые заявки без пометки — только в текущем городе. Пометку другой
// передачи не трогает; без переезда — только снятие (TestClearHandoverApp).
func TestClearHandoverAfterMove(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	uid, cities := captaincyPlayer(t, e, "city_ho_move")
	ctx := context.Background()
	open, err := e.a.SubmitCaptainApplication(ctx, uid, CaptainApplicationInput{})
	if err != nil {
		t.Fatal(err)
	}
	transfer := uuid.New()
	if _, err := handover(e, uid, cities.main, transfer, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if err := changeCity(e, uid, cities.other); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'pending'`, open.ID); n != 1 {
		t.Fatal("помеченная отозвана сменой города")
	}
	mails := count(t, e.owner, `SELECT count(*) FROM river_job`)
	if err := clearHandover(e.a, open.ID, uuid.New()); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'pending'
		AND team_handover = $2`, open.ID, transfer); n != 1 {
		t.Fatal("чужая передача тронула заявку")
	}
	later := testNow.Add(time.Hour)
	if err := db.InTx(ctx, e.a.pool, func(ctx context.Context, tx pgx.Tx) error {
		return ClearHandoverInTx(ctx, tx, open.ID, transfer, later)
	}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, e.owner, `SELECT count(*) FROM captain_applications WHERE id = $1 AND status = 'withdrawn'
		AND closed_at = $2 AND version = 3`, open.ID, later); n != 1 {
		t.Fatal("заявка прежнего города не отозвана при снятии пометки")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM outbox WHERE event_type = $1 AND aggregate_id = $2
		AND aggregate_version = 3`, identity.EventCaptainApplicationWithdrawn, open.ID); n != 1 {
		t.Fatal("события отзыва нет")
	}
	if n := count(t, e.owner, `SELECT count(*) FROM river_job`); n != mails {
		t.Fatal("отзыв при снятии пометки шлёт письмо")
	}
}
