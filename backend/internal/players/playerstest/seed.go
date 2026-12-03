package playerstest

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Execer — пул владельца базы (посев в обход прав ролей).
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// City — страна (код Code, порог совершеннолетия Majority, включена ли Enabled) и живой город в ней с поясом TZ
// (пусто — Europe/Moscow).
type City struct {
	Code     string
	Majority int
	Enabled  bool
	TZ       string
}

// SeedCity — страна и город; id города.
func SeedCity(ctx context.Context, db Execer, c City) (uuid.UUID, error) {
	tz := c.TZ
	if tz == "" {
		tz = "Europe/Moscow"
	}
	if _, err := db.Exec(ctx, `INSERT INTO countries (code, name, currency, default_locale, phone_prefix,
		week_starts_on, min_signup_age, age_of_majority, is_enabled)
		VALUES ($1::text, 'Страна ' || $1::text, 'XXX', 'ru', '+999', 1, 14, $2, $3)`, c.Code, c.Majority, c.Enabled); err != nil {
		return uuid.Nil, fmt.Errorf("playerstest: страна %s: %w", c.Code, err)
	}
	var id uuid.UUID
	if err := db.QueryRow(ctx, `INSERT INTO cities (country_id, name, slug, timezone, status, centroid)
		SELECT id, 'Город ' || code, lower(code) || '-city', $2, 'live', ST_SetSRID(ST_MakePoint(41.9, 45.0), 4326)::geography
		  FROM countries WHERE code = $1 RETURNING id`, c.Code, tz).Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("playerstest: город %s: %w", c.Code, err)
	}
	return id, nil
}

// User — игрок для посева: ник, дата рождения (нулевая — 2000-01-01), город (uuid.Nil — без города) и статус
// (пусто — active; pending_deletion — с полями периода отмены).
type User struct {
	Nickname string
	Birth    time.Time
	CityID   uuid.UUID
	Status   string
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
	var id uuid.UUID
	if err := db.QueryRow(ctx, `INSERT INTO users (email, email_verified_at, nickname, birth_date, city_id)
		VALUES ('u' || md5($1) || '@example.com', now(), $1, $2, $3) RETURNING id`, u.Nickname, birth, city).Scan(&id); err != nil {
		return uuid.Nil, fmt.Errorf("playerstest: игрок: %w", err)
	}
	var err error
	switch u.Status {
	case "", "active":
	case "pending_deletion":
		_, err = db.Exec(ctx, `UPDATE users SET status = 'pending_deletion', status_before_deletion = 'active',
			deletion_requested_at = now(), purge_at = now() + interval '30 days' WHERE id = $1`, id)
	default:
		_, err = db.Exec(ctx, `UPDATE users SET status = $2::user_status WHERE id = $1`, id, u.Status)
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("playerstest: статус %s: %w", u.Status, err)
	}
	return id, nil
}

// Profile — строка профиля для посева: основная позиция (пусто — NULL), вторая, имя и девиз; Public — согласие на показ
// всем с версией ConsentVersion (пусто — v1) и набором Fields.
type Profile struct {
	Primary, Secondary string
	DisplayName, Motto string
	ShowAge            bool
	Public             bool
	ConsentVersion     string
	Fields             []string
}

func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// SeedProfile — строка player_profiles игрока (время — now() базы).
func SeedProfile(ctx context.Context, db Execer, userID uuid.UUID, p Profile) error {
	fields := p.Fields
	if fields == nil {
		fields = []string{}
	}
	var version any
	if p.Public {
		version = p.ConsentVersion
		if p.ConsentVersion == "" {
			version = "v1"
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO player_profiles (user_id, primary_position, secondary_position, display_name,
		motto, show_age, public_since, public_consent_version, public_fields, created_at, updated_at)
		VALUES ($1, $2::player_position, $3::player_position, $4, $5, $6, CASE WHEN $7::boolean THEN now() END, $8, $9::text[], now(), now())`,
		userID, nullText(p.Primary), nullText(p.Secondary), nullText(p.DisplayName), nullText(p.Motto), p.ShowAge,
		p.Public, version, fields); err != nil {
		return fmt.Errorf("playerstest: профиль: %w", err)
	}
	return nil
}
