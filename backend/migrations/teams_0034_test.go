package migrations_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/testkit/dbtest"
)

// teamsCaptaincyVersion — 0034_teams_captaincy.sql (план teams-2, Task 1, R5–R7): тип team_transfer_status,
// team_captaincy_claims, captaincy_transfers заново, team_abandoned в причинах закрытия обращения.
const teamsCaptaincyVersion = 34

// guard0034 и guardDown0034 — тексты предохранителей 0034 (план teams-2, R6).
const (
	guard0034     = "0034: в captaincy_transfers есть строки — пересоздание рассчитано на пустую (план teams-2, R6)"
	guardDown0034 = "0034 down: есть передачи, запросы капитанства или обращения, закрытые с team_abandoned — откат " +
		"рассчитан на их отсутствие (план teams-2, R6)"
)

// insertClaim — открытый запрос капитанства «капитан пропал»; id — строкой.
const insertClaim = `INSERT INTO team_captaincy_claims (id, team_id, claimant_id, basis, reason_code, status, created_at)
VALUES (gen_random_uuid(), $1, $2, 'captain_inactive', 'captain_unreachable', 'pending', now()) RETURNING id::text`

// insertTransfer — открытая передача от капитана: pending — со сроком, awaiting_permit — с заявкой и без срока.
const insertTransfer = `INSERT INTO captaincy_transfers (id, team_id, from_user_id, to_user_id, source, status, expires_at,
	application_id, created_at)
VALUES (gen_random_uuid(), $1, $2, $3, 'captain', $4::text::team_transfer_status,
	CASE WHEN $4 = 'pending' THEN now() + interval '7 days' END,
	CASE WHEN $4 = 'awaiting_permit' THEN gen_random_uuid() END, now())
RETURNING id::text`

// Предохранитель (R6): строка captaincy_transfers по схеме 0004 — понятный отказ текстом предохранителя (P0001), версия
// остаётся 33, строка цела.
func TestTeamsCaptaincyMigrationGuard(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	if err := migrateTo(t, db, identityHandoverVersion); err != nil {
		t.Fatalf("down до 0033: %v", err)
	}
	captain := identityUser(t, db, "guard.transfer.from@example.com", "guard_transfer_from")
	player := identityUser(t, db, "guard.transfer.to@example.com", "guard_transfer_to")
	team := addTeam(t, db, captain, "Быки", "stavropol-byki")
	execArgs(t, db, `INSERT INTO captaincy_transfers (team_id, from_user_id, to_user_id) VALUES ($1, $2, $3)`,
		team, captain, player)
	err := migrateTo(t, db, teamsCaptaincyVersion)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "P0001" || pg.Message != guard0034 {
		t.Fatalf("ждали отказ предохранителя %q (P0001), получили: %v", guard0034, err)
	}
	if v := dbVersion(t, db); v != identityHandoverVersion {
		t.Fatalf("версия после отказа = %d", v)
	}
	if got := queryString(t, db, `SELECT status::text || ' ' || initiated_by FROM captaincy_transfers`); got != "pending captain" {
		t.Fatalf("строка 0004 тронута: %s", got)
	}
}

// team_abandoned (авто-архив закрывает обращения общим archiveLocked, ревью плана I4): у cancelled — проходит,
// незнакомый код — 23514.
func TestJoinRequestCloseAbandoned(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	captain := identityUser(t, db, "abandoned.captain@example.com", "abandoned_captain")
	a := identityUser(t, db, "abandoned.a@example.com", "abandoned_a")
	b := identityUser(t, db, "abandoned.b@example.com", "abandoned_b")
	team := addTeam(t, db, captain, "Быки", "stavropol-byki")
	const closeAs = `UPDATE team_join_requests SET status = 'cancelled', decided_at = now(), close_reason = $2 WHERE id = $1`
	execArgs(t, db, closeAs, addRequest(t, db, team, a, "request", ""), "team_abandoned")
	wantArgsError(t, db, "23514", "team_join_requests_close_reason", closeAs, addRequest(t, db, team, b, "invite", captain),
		"team_foo")
}

// CHECK 0034 (R6, R7): по строке на каждое правило — 23514 с именем ограничения, каждое нарушение задевает ровно одно
// правило; затем допустимые переходы проходят.
func TestTeamsCaptaincyChecks(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	captain := identityUser(t, db, "cap.checks.captain@example.com", "cap_checks_captain")
	player := identityUser(t, db, "cap.checks.player@example.com", "cap_checks_player")
	team := addTeam(t, db, captain, "Быки", "stavropol-byki")
	transfer := queryString(t, db, insertTransfer, team, captain, player, "pending")
	claim := queryString(t, db, insertClaim, team, player)

	for _, c := range []struct{ constraint, set string }{
		{"captaincy_transfers_expires", `expires_at = NULL`},
		{"captaincy_transfers_expires", `status = 'accepted', decided_at = now()`},
		{"captaincy_transfers_awaiting_permit", `status = 'awaiting_permit', expires_at = NULL`},
		{"captaincy_transfers_failed", `status = 'failed', expires_at = NULL, decided_at = now()`},
		{"captaincy_transfers_failed", `failure_code = 'application_withdrawn'`},
		{"captaincy_transfers_claim", `source = 'claim'`},
		{"captaincy_transfers_claim", `claim_id = '` + claim + `'`},
		{"captaincy_transfers_source", `source = 'moderator'`},
		{"captaincy_transfers_not_self", `to_user_id = from_user_id`},
		{"captaincy_transfers_decided", `decided_at = now()`},
		{"captaincy_transfers_decided", `status = 'awaiting_permit', expires_at = NULL, application_id = gen_random_uuid(),
			decided_at = now()`},
		{"captaincy_transfers_decided", `status = 'cancelled', expires_at = NULL`},
		{"captaincy_transfers_consent", `consent_visible = true`},
		{"captaincy_transfers_consent", `consent_visible = true, consent_version = 'v1'`},
		{"captaincy_transfers_consent", `consent_version = 'v1', consent_locale = 'ru'`},
		{"captaincy_transfers_consent_version", `consent_visible = true, consent_version = '', consent_locale = 'ru'`},
		{"captaincy_transfers_consent_version", `consent_visible = true, consent_version = repeat('v', 65),
			consent_locale = 'ru'`},
		{"captaincy_transfers_consent_locale", `consent_visible = true, consent_version = 'v1', consent_locale = 'RU'`},
	} {
		t.Run(c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE captaincy_transfers SET `+c.set+` WHERE id = $1`, transfer)
		})
	}

	const decided = `decided_at = now(), decided_by_staff_id = gen_random_uuid(), decided_by_label = 'Модератор'`
	for _, c := range []struct{ constraint, set string }{
		{"team_captaincy_claims_basis", `basis = 'captain_banned'`},
		{"team_captaincy_claims_reason_code", `reason_code = 'bored'`},
		{"team_captaincy_claims_status", `status = 'cancelled', decided_at = now()`},
		{"team_captaincy_claims_rejected", `status = 'rejected', ` + decided},
		{"team_captaincy_claims_rejected", `reject_reason = 'other'`},
		{"team_captaincy_claims_reject_reason", `status = 'rejected', reject_reason = 'rude', ` + decided},
		{"team_captaincy_claims_close_reason", `close_reason = 'team_archived'`},
		{"team_captaincy_claims_close_reason", `status = 'approved', close_reason = 'team_archived', ` + decided},
		{"team_captaincy_claims_close_reason", `status = 'withdrawn', decided_at = now(), close_reason = 'moderator'`},
		{"team_captaincy_claims_consent", `consent_visible = false`},
		{"team_captaincy_claims_consent", `consent_locale = 'ru'`},
		{"team_captaincy_claims_consent_version", `consent_visible = false, consent_version = repeat('v', 65),
			consent_locale = 'ru'`},
		{"team_captaincy_claims_consent_locale", `consent_visible = false, consent_version = 'v1', consent_locale = 'rus'`},
		{"team_captaincy_claims_decided", `decided_at = now()`},
		{"team_captaincy_claims_decided", `status = 'withdrawn'`},
		{"team_captaincy_claims_decided_by", `status = 'approved', decided_at = now()`},
		{"team_captaincy_claims_decided_by", `status = 'approved', decided_at = now(), decided_by_staff_id = gen_random_uuid()`},
		{"team_captaincy_claims_decided_by", `status = 'withdrawn', ` + decided},
		{"team_captaincy_claims_decided_by_label", `status = 'approved', decided_at = now(),
			decided_by_staff_id = gen_random_uuid(), decided_by_label = ' '`},
		{"team_captaincy_claims_decided_by_label", `status = 'approved', decided_at = now(),
			decided_by_staff_id = gen_random_uuid(), decided_by_label = repeat('м', 121)`},
	} {
		t.Run(c.constraint+" "+c.set, func(t *testing.T) {
			wantArgsError(t, db, "23514", c.constraint, `UPDATE team_captaincy_claims SET `+c.set+` WHERE id = $1`, claim)
		})
	}

	// допустимые переходы передачи: выбор о нике, ожидание допуска, неудача; по одобренному запросу — с claim_id
	for _, set := range []string{
		`consent_visible = true, consent_version = repeat('v', 64), consent_locale = 'en'`,
		`status = 'awaiting_permit', expires_at = NULL, application_id = gen_random_uuid()`,
		`status = 'failed', failure_code = 'application_withdrawn', decided_at = now()`,
	} {
		execArgs(t, db, `UPDATE captaincy_transfers SET `+set+` WHERE id = $1`, transfer)
	}
	execArgs(t, db, `UPDATE team_captaincy_claims SET consent_visible = true, consent_version = 'v1', consent_locale = 'ru',
		status = 'approved', `+decided+` WHERE id = $1`, claim)
	execArgs(t, db, `INSERT INTO captaincy_transfers (id, team_id, from_user_id, to_user_id, source, claim_id, status,
		created_at, decided_at) VALUES (gen_random_uuid(), $1, $2, $3, 'claim', $4, 'accepted', now(), now())`,
		team, captain, player, claim)
	other := queryString(t, db, insertClaim, team, player)
	execArgs(t, db, `UPDATE team_captaincy_claims SET status = 'rejected', reject_reason = 'captain_active', `+decided+
		` WHERE id = $1`, other)
	withdrawn := queryString(t, db, insertClaim, team, player)
	execArgs(t, db, `UPDATE team_captaincy_claims SET status = 'withdrawn', decided_at = now(),
		close_reason = 'team_abandoned' WHERE id = $1`, withdrawn)
}

// Уникальность (R6, R7): одна открытая передача команды (pending и awaiting_permit вместе); закрытая не мешает; один
// открытый запрос капитанства команды.
func TestTeamsCaptaincyUniqueness(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	captain := identityUser(t, db, "cap.uniq.captain@example.com", "cap_uniq_captain")
	a := identityUser(t, db, "cap.uniq.a@example.com", "cap_uniq_a")
	b := identityUser(t, db, "cap.uniq.b@example.com", "cap_uniq_b")
	team := addTeam(t, db, captain, "Быки", "stavropol-byki")
	first := queryString(t, db, insertTransfer, team, captain, a, "pending")
	wantArgsError(t, db, "23505", "captaincy_transfers_open_key", insertTransfer, team, captain, b, "awaiting_permit")
	execArgs(t, db, `UPDATE captaincy_transfers SET status = 'cancelled', expires_at = NULL, decided_at = now()
		WHERE id = $1`, first)
	queryString(t, db, insertTransfer, team, captain, b, "awaiting_permit")
	wantArgsError(t, db, "23505", "captaincy_transfers_open_key", insertTransfer, team, captain, a, "pending")

	queryString(t, db, insertClaim, team, a)
	wantArgsError(t, db, "23505", "team_captaincy_claims_open_key", insertClaim, team, b)

	// одна живая передача на заявку (R4, ревью Task 3 r1): вторая awaiting_permit с той же заявкой — 23505; закрытая
	// с той же заявкой не мешает
	other := addTeam(t, db, a, "Орлы", "stavropol-orly")
	const awaitingWith = `INSERT INTO captaincy_transfers (id, team_id, from_user_id, to_user_id, source, status,
		application_id, created_at) VALUES (gen_random_uuid(), $1, $2, $3, 'captain', 'awaiting_permit',
		(SELECT application_id FROM captaincy_transfers WHERE team_id = $4 AND application_id IS NOT NULL), now())
		RETURNING id::text`
	wantArgsError(t, db, "23505", "captaincy_transfers_application_idx", awaitingWith, other, a, b, team)
	execArgs(t, db, `UPDATE captaincy_transfers SET status = 'failed', failure_code = 'captain_elsewhere_in_city',
		decided_at = now() WHERE team_id = $1 AND status = 'awaiting_permit'`, team)
	queryString(t, db, awaitingWith, other, a, b, team)
}

// Откат (R6): на пустых таблицах — схема 0033 в точности (эталон — база, собранная накатом только до 0033):
// captaincy_transfers по 0004 (колонки, тип application_status, индекс captaincy_transfers_open_key), прежний CHECK
// причин закрытия; повторный накат — та же схема. Есть запрос капитанства или обращение team_abandoned — отказ
// предохранителя, версия остаётся 34.
func TestTeamsCaptaincyDown(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	// эталон — на версии 0034, а не на голове: иначе тест сломает первая же следующая миграция
	if err := migrateTo(t, db, teamsCaptaincyVersion); err != nil {
		t.Fatalf("до 0034: %v", err)
	}
	up := snapshotOf(t, db, identitySnapshotSQL)
	if err := migrateTo(t, db, 0); err != nil {
		t.Fatalf("down до 0: %v", err)
	}
	if err := migrateTo(t, db, identityHandoverVersion); err != nil {
		t.Fatalf("up до 0033: %v", err)
	}
	before := snapshotOf(t, db, identitySnapshotSQL)
	for _, want := range []string{
		"col captaincy_transfers.status application_status not null default 'pending'::application_status",
		"col captaincy_transfers.initiated_by text not null default 'captain'::text",
		"idx CREATE UNIQUE INDEX captaincy_transfers_open_key ON public.captaincy_transfers USING btree (team_id) " +
			"WHERE (status = 'pending'::application_status)",
	} {
		if !slices.Contains(before, want) {
			t.Errorf("в эталоне 0033 нет %q", want)
		}
	}
	if err := migrateTo(t, db, teamsCaptaincyVersion); err != nil {
		t.Fatalf("up 0034: %v", err)
	}
	if again := snapshotOf(t, db, identitySnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("накат на эталоне дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}
	if err := migrateTo(t, db, identityHandoverVersion); err != nil {
		t.Fatalf("down 0034 на пустой: %v", err)
	}
	if after := snapshotOf(t, db, identitySnapshotSQL); !slices.Equal(after, before) {
		t.Fatalf("откат 0034 дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(after, before), missingFrom(before, after))
	}
	if err := migrateTo(t, db, teamsCaptaincyVersion); err != nil {
		t.Fatalf("up 0034 снова: %v", err)
	}
	if again := snapshotOf(t, db, identitySnapshotSQL); !slices.Equal(again, up) {
		t.Fatalf("повторный накат дал другую схему:\nлишнее: %q\nпропало: %q", missingFrom(again, up), missingFrom(up, again))
	}

	captain := identityUser(t, db, "down.cap.captain@example.com", "down_cap_captain")
	player := identityUser(t, db, "down.cap.player@example.com", "down_cap_player")
	team := addTeam(t, db, captain, "Быки", "stavropol-byki")
	wantRefused := func(t *testing.T) {
		t.Helper()
		err := migrateTo(t, db, identityHandoverVersion)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "P0001" || pg.Message != guardDown0034 {
			t.Fatalf("ждали отказ отката %q (P0001), получили: %v", guardDown0034, err)
		}
		if v := dbVersion(t, db); v != teamsCaptaincyVersion {
			t.Fatalf("версия после отказа отката = %d", v)
		}
	}
	claim := queryString(t, db, insertClaim, team, player)
	wantRefused(t)
	execArgs(t, db, `DELETE FROM team_captaincy_claims WHERE id = $1`, claim)
	execArgs(t, db, `UPDATE team_join_requests SET status = 'cancelled', decided_at = now(), close_reason = 'team_abandoned'
		WHERE id = $1`, addRequest(t, db, team, player, "request", ""))
	wantRefused(t)
}
