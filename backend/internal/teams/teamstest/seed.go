// Package teamstest — посев и точки встречи замков для тестов teams (план teams 1, Task 5): страна и город, игроки,
// допуск и санкции капитана, профиль, команда, членство, согласие, обращения и ссылка — прямым SQL пулом владельца
// базы (в обход прав ролей и сценариев: статус, пауза, архив, «отмена удаления сверх лимита»).
package teamstest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/id"
	"wf/backend/internal/platform/keys"
)

// Execer — пул владельца базы (посев в обход прав ролей).
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// City — страна (код Code, порог регистрации MinSignupAge — 0: 14, совершеннолетия Majority — 0: 18, включена ли
// Enabled) и живой город в ней: название «Город <Code>», slug «<code>-city», пояс Europe/Moscow.
type City struct {
	Code                   string
	MinSignupAge, Majority int
	Enabled                bool
}

// SeedCity — страна и город; id города.
func SeedCity(ctx context.Context, db Execer, c City) (uuid.UUID, error) {
	signup, majority := c.MinSignupAge, c.Majority
	if signup == 0 {
		signup = 14
	}
	if majority == 0 {
		majority = 18
	}
	if _, err := db.Exec(ctx, `INSERT INTO countries (code, name, currency, default_locale, phone_prefix,
		week_starts_on, min_signup_age, age_of_majority, is_enabled)
		VALUES ($1::text, 'Страна ' || $1::text, 'XXX', 'ru', '+999', 1, $2, $3, $4)`,
		c.Code, signup, majority, c.Enabled); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: страна %s: %w", c.Code, err)
	}
	var cityID uuid.UUID
	if err := db.QueryRow(ctx, `INSERT INTO cities (country_id, name, slug, timezone, status, centroid)
		SELECT id, 'Город ' || code, lower(code) || '-city', 'Europe/Moscow', 'live',
		       ST_SetSRID(ST_MakePoint(41.9, 45.0), 4326)::geography
		  FROM countries WHERE code = $1 RETURNING id`, c.Code).Scan(&cityID); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: город %s: %w", c.Code, err)
	}
	return cityID, nil
}

// User — игрок: ник, дата рождения (нулевая — 2000-01-01), город (uuid.Nil — без города: возраст неизвестен),
// статус (пусто — active) и Hidden — период удаления (status pending_deletion с полями отмены).
type User struct {
	Nick   string
	Birth  time.Time
	CityID uuid.UUID
	Status string
	Hidden bool
}

// SeedUser — аккаунт игрока; id.
func SeedUser(ctx context.Context, db Execer, u User) (uuid.UUID, error) {
	birth := u.Birth
	if birth.IsZero() {
		birth = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	var city any
	if u.CityID != uuid.Nil {
		city = u.CityID
	}
	var uid uuid.UUID
	if err := db.QueryRow(ctx, `INSERT INTO users (email, email_verified_at, nickname, birth_date, city_id)
		VALUES ('u' || md5($1) || '@example.com', now(), $1, $2, $3) RETURNING id`, u.Nick, birth, city).Scan(&uid); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: игрок %s: %w", u.Nick, err)
	}
	status := u.Status
	if u.Hidden {
		status = "pending_deletion"
	}
	if err := SetStatus(ctx, db, uid, status); err != nil {
		return uuid.Nil, err
	}
	return uid, nil
}

// SetStatus — статус аккаунта: пусто или active — active (отмена удаления), pending_deletion — период удаления (Р48).
func SetStatus(ctx context.Context, db Execer, userID uuid.UUID, status string) error {
	var err error
	switch status {
	case "", "active":
		_, err = db.Exec(ctx, `UPDATE users SET status = 'active', status_before_deletion = NULL,
			deletion_requested_at = NULL, purge_at = NULL WHERE id = $1`, userID)
	case "pending_deletion":
		_, err = db.Exec(ctx, `UPDATE users SET status = 'pending_deletion', status_before_deletion = 'active',
			deletion_requested_at = now(), purge_at = now() + interval '30 days' WHERE id = $1`, userID)
	default:
		_, err = db.Exec(ctx, `UPDATE users SET status = $2::user_status WHERE id = $1`, userID, status)
	}
	if err != nil {
		return fmt.Errorf("teamstest: статус %s: %w", status, err)
	}
	return nil
}

// Born — дата рождения для возраста years полных лет на сегодня (now() базы и пояс Europe/Moscow: середина года от
// дня рождения, без границ суток).
func Born(years int) time.Time {
	return time.Now().UTC().AddDate(-years, -6, 0)
}

// SeedPermit — живой допуск капитана в городе (role_assignments captain/city).
func SeedPermit(ctx context.Context, db Execer, userID, cityID uuid.UUID) error {
	if _, err := db.Exec(ctx, `INSERT INTO role_assignments (user_id, role, scope_type, scope_id)
		VALUES ($1, 'captain', 'city', $2)`, userID, cityID); err != nil {
		return fmt.Errorf("teamstest: допуск: %w", err)
	}
	return nil
}

// SeedRestriction — бессрочное ограничение возможности (user_restrictions).
func SeedRestriction(ctx context.Context, db Execer, userID uuid.UUID, capability string) error {
	if _, err := db.Exec(ctx, `INSERT INTO user_restrictions (id, user_id, capability, source_id, created_at)
		VALUES ($1, $2, $3, $4, now())`, id.New(), userID, capability, id.New()); err != nil {
		return fmt.Errorf("teamstest: ограничение: %w", err)
	}
	return nil
}

// SeedProfile — профиль игрока: complete — основная позиция MID (profile_complete), public — согласие на показ всем
// (players_read_profiles.is_public — ещё и совершеннолетие, не скрыт, флаг).
func SeedProfile(ctx context.Context, db Execer, userID uuid.UUID, complete, public bool) error {
	var pos, version any
	if complete {
		pos = "MID"
	}
	if public {
		version = "v1"
	}
	if _, err := db.Exec(ctx, `INSERT INTO player_profiles (user_id, primary_position, public_since,
		public_consent_version, public_fields, created_at, updated_at)
		VALUES ($1, $2::player_position, CASE WHEN $3::boolean THEN now() END, $4, '{}'::text[], now(), now())`,
		userID, pos, public, version); err != nil {
		return fmt.Errorf("teamstest: профиль: %w", err)
	}
	return nil
}

// Team — команда для посева: город, капитан (активный член с JoinedAt — нулевое: now()), название (пусто — «Команда
// <хвост id>»), формат (пусто — 7x7) и лимит (0 — 10), пороги, статус (пусто — active; paused — PauseReason, пусто —
// captain_away; archived — disbanded, капитан не член), версия (0 — 1), RenamedAt и ThresholdsChangedAt.
type Team struct {
	CityID, CaptainID   uuid.UUID
	Name                string
	Format              string
	Limit               int
	MinAge, MaxAge      *int
	Status, PauseReason string
	Version             int64
	RenamedAt           *time.Time
	ThresholdsChangedAt *time.Time
	JoinedAt            time.Time
}

// SeedTeam — строка teams, её slug в истории («seed-<id>») и членство капитана; id команды.
func SeedTeam(ctx context.Context, db Execer, t Team) (uuid.UUID, error) {
	tid := id.New()
	name := t.Name
	if name == "" {
		name = "Команда " + tid.String()[30:]
	}
	format, limit, status, version := t.Format, t.Limit, t.Status, t.Version
	if format == "" {
		format = "7x7"
	}
	if limit == 0 {
		limit = 10
	}
	if status == "" {
		status = "active"
	}
	if version == 0 {
		version = 1
	}
	var pause, archived any
	switch status {
	case "paused":
		pause = t.PauseReason
		if t.PauseReason == "" {
			pause = "captain_away"
		}
	case "archived":
		archived = "disbanded"
	}
	slug := "seed-" + fmt.Sprintf("%x", sha256.Sum256(tid[:]))[:12]
	if _, err := db.Exec(ctx, `INSERT INTO teams (id, city_id, name, display_name, slug, captain_id, primary_format,
		roster_limit, min_age, max_age, status, pause_reason, away_since, archived_at, archive_reason, version, renamed_at,
		thresholds_changed_at, created_at, updated_at)
		VALUES ($1, $2, $3, $3 || ' Город', $4, $5, $6::text::match_format, $7, $8, $9, $10::text::team_status, $11::text,
		        CASE WHEN $11::text = 'captain_away' THEN now() END, CASE WHEN $12::text IS NOT NULL THEN now() END,
		        $12::text, $13, $14, $15, now(), now())`,
		tid, t.CityID, name, slug, t.CaptainID, format, limit, t.MinAge, t.MaxAge, status, pause, archived, version,
		t.RenamedAt, t.ThresholdsChangedAt); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: команда: %w", err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO team_slug_history (slug, team_id, created_at) VALUES ($1, $2, now())`,
		slug, tid); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: slug: %w", err)
	}
	if status != "archived" {
		if _, err := seedMembership(ctx, db, tid, t.CaptainID, t.JoinedAt); err != nil {
			return uuid.Nil, err
		}
	}
	return tid, nil
}

// SeedMember — активное членство игрока (role vice — ещё и teams.vice_captain_id); id строки членства.
func SeedMember(ctx context.Context, db Execer, teamID, userID uuid.UUID, role string) (uuid.UUID, error) {
	mid, err := seedMembership(ctx, db, teamID, userID, time.Time{})
	if err != nil {
		return uuid.Nil, err
	}
	if role == "vice" {
		if _, err := db.Exec(ctx, `UPDATE teams SET vice_captain_id = $2 WHERE id = $1`, teamID, userID); err != nil {
			return uuid.Nil, fmt.Errorf("teamstest: вице: %w", err)
		}
	}
	return mid, nil
}

func seedMembership(ctx context.Context, db Execer, teamID, userID uuid.UUID, joined time.Time) (uuid.UUID, error) {
	mid := id.New()
	var at any = joined
	if joined.IsZero() {
		at = nil
	}
	if _, err := db.Exec(ctx, `INSERT INTO team_members (id, team_id, user_id, status, joined_at, created_at, updated_at)
		VALUES ($1, $2, $3, 'active', coalesce($4, now()), now(), now())`, mid, teamID, userID, at); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: членство: %w", err)
	}
	return mid, nil
}

// SeedConsent — строка журнала выбора капитана (source create, язык ru) со временем at (нулевое — now()).
func SeedConsent(ctx context.Context, db Execer, teamID, userID uuid.UUID, visible bool, version string,
	at time.Time,
) error {
	var t any = at
	if at.IsZero() {
		t = nil
	}
	if _, err := db.Exec(ctx, `INSERT INTO team_captain_consents (id, team_id, user_id, visible, text_version, source,
		locale, created_at) VALUES ($1, $2, $3, $4, $5, 'create', 'ru', coalesce($6, now()))`,
		id.New(), teamID, userID, visible, version, t); err != nil {
		return fmt.Errorf("teamstest: согласие: %w", err)
	}
	return nil
}

// SeedRequest — открытое обращение: kind request (source request) или invite (invited_by — капитан команды), срок
// expiresAt (нулевой — через 30 дней); id.
func SeedRequest(ctx context.Context, db Execer, teamID, userID uuid.UUID, kind string, expiresAt time.Time) (uuid.UUID, error) {
	rid := id.New()
	var exp any = expiresAt
	if expiresAt.IsZero() {
		exp = nil
	}
	if _, err := db.Exec(ctx, `INSERT INTO team_join_requests (id, team_id, user_id, kind, status, source, invited_by,
		created_at, expires_at)
		SELECT $1, $2, $3, $4::text::join_request_kind, 'pending',
		       CASE WHEN $4::text = 'request' THEN 'request' END,
		       CASE WHEN $4::text = 'invite' THEN t.captain_id END,
		       now(), coalesce($5, now() + interval '30 days')
		  FROM teams t WHERE t.id = $2`, rid, teamID, userID, kind, exp); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: обращение: %w", err)
	}
	return rid, nil
}

// SeedLink — живая ссылка команды (режим request, срок 30 дней; код — случайные байты, не настоящий шифротекст).
func SeedLink(ctx context.Context, db Execer, teamID, createdBy uuid.UUID) error {
	lid := id.New()
	h := sha256.Sum256(lid[:])
	if _, err := db.Exec(ctx, `INSERT INTO team_invite_links (team_id, code_hash, code_enc, key_id, mode, created_by,
		created_at, expires_at) VALUES ($1, $2, '\x00'::bytea, 'k1', 'request', $3, now(), now() + interval '30 days')`,
		teamID, h[:], createdBy); err != nil {
		return fmt.Errorf("teamstest: ссылка: %w", err)
	}
	return nil
}

// TestRing — кольцо кодов ссылок из одного случайного ключа (тесты сервиса и rekey).
func TestRing(t testing.TB) *keys.Ring {
	t.Helper()
	k, err := keys.Generate()
	if err != nil {
		t.Fatal(err)
	}
	r, err := keys.NewRing([]string{k})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// InviteAAD — привязка шифротекста кода к строке ссылки (R18): «teams.invite:<team_id>».
func InviteAAD(teamID uuid.UUID) []byte { return []byte("teams.invite:" + teamID.String()) }

// SeedLinkCode — ссылка команды с настоящим кодом, зашифрованным ring (режим mode, срок expiresAt; нулевой — через 30
// дней); код.
func SeedLinkCode(ctx context.Context, db Execer, ring *keys.Ring, teamID, createdBy uuid.UUID, mode string,
	expiresAt time.Time,
) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	code := base64.RawURLEncoding.EncodeToString(b[:])
	h := sha256.Sum256([]byte(code))
	enc, kid, err := ring.Seal([]byte(code), InviteAAD(teamID))
	if err != nil {
		return "", err
	}
	var exp any = expiresAt
	if expiresAt.IsZero() {
		exp = nil
	}
	if _, err := db.Exec(ctx, `INSERT INTO team_invite_links (team_id, code_hash, code_enc, key_id, mode, created_by,
		created_at, expires_at) VALUES ($1, $2, $3, $4, $5, $6, now(), coalesce($7, now() + interval '30 days'))`,
		teamID, h[:], enc, kid, mode, createdBy, exp); err != nil {
		return "", fmt.Errorf("teamstest: ссылка: %w", err)
	}
	return code, nil
}

// SeedInvitation — открытое приглашение от invitedBy со сроком expiresAt (нулевой — через 14 дней); id.
func SeedInvitation(ctx context.Context, db Execer, teamID, userID, invitedBy uuid.UUID, expiresAt time.Time) (uuid.UUID, error) {
	rid := id.New()
	var exp any = expiresAt
	if expiresAt.IsZero() {
		exp = nil
	}
	if _, err := db.Exec(ctx, `INSERT INTO team_join_requests (id, team_id, user_id, kind, status, invited_by,
		created_at, expires_at) VALUES ($1, $2, $3, 'invite', 'pending', $4, now(), coalesce($5, now() + interval '14 days'))`,
		rid, teamID, userID, invitedBy, exp); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: приглашение: %w", err)
	}
	return rid, nil
}

// SeedTransfer — открытая передача капитанства от from к to (source captain): pending — со сроком expiresAt (нулевой —
// через 7 дней), awaiting_permit — с заявкой applicationID (uuid.Nil — случайный id без строки identity); id.
func SeedTransfer(ctx context.Context, db Execer, teamID, from, to uuid.UUID, status string, expiresAt time.Time,
	applicationID uuid.UUID,
) (uuid.UUID, error) {
	tid := id.New()
	var exp, app any
	if status == "pending" {
		exp = expiresAt
		if expiresAt.IsZero() {
			exp = time.Now().Add(7 * 24 * time.Hour)
		}
	}
	if status == "awaiting_permit" {
		app = applicationID
		if applicationID == uuid.Nil {
			app = id.New()
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO captaincy_transfers (id, team_id, from_user_id, to_user_id, source, status,
		expires_at, application_id, created_at) VALUES ($1, $2, $3, $4, 'captain', $5::text::team_transfer_status, $6,
		$7, now())`, tid, teamID, from, to, status, exp, app); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: передача: %w", err)
	}
	return tid, nil
}

// SeedClaim — открытый запрос «капитан пропал» игрока claimant (captain_inactive, captain_unreachable); id.
func SeedClaim(ctx context.Context, db Execer, teamID, claimant uuid.UUID) (uuid.UUID, error) {
	cid := id.New()
	if _, err := db.Exec(ctx, `INSERT INTO team_captaincy_claims (id, team_id, claimant_id, basis, reason_code, status,
		created_at) VALUES ($1, $2, $3, 'captain_inactive', 'captain_unreachable', 'pending', now())`,
		cid, teamID, claimant); err != nil {
		return uuid.Nil, fmt.Errorf("teamstest: запрос капитанства: %w", err)
	}
	return cid, nil
}
