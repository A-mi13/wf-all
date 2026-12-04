package pitchestest

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/id"
)

// Execer — пул владельца базы (посев в обход прав ролей).
type Execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// City — страна (код Code, валюта Currency — пусто: RUB, включена ли Enabled) и живой город в ней с центром
// (Lat, Lon; оба нуля — 45.0, 41.9).
type City struct {
	Code     string
	Currency string
	Enabled  bool
	Lat, Lon float64
}

// SeedCity — страна и город; id города.
func SeedCity(ctx context.Context, db Execer, c City) (uuid.UUID, error) {
	cur := c.Currency
	if cur == "" {
		cur = "RUB"
	}
	lat, lon := c.Lat, c.Lon
	if lat == 0 && lon == 0 {
		lat, lon = 45.0, 41.9
	}
	if _, err := db.Exec(ctx, `INSERT INTO countries (code, name, currency, default_locale, phone_prefix,
		week_starts_on, min_signup_age, age_of_majority, is_enabled)
		VALUES ($1::text, 'Страна ' || $1::text, $2, 'ru', '+999', 1, 14, 18, $3)`, c.Code, cur, c.Enabled); err != nil {
		return uuid.Nil, fmt.Errorf("pitchestest: страна %s: %w", c.Code, err)
	}
	var cityID uuid.UUID
	if err := db.QueryRow(ctx, `INSERT INTO cities (country_id, name, slug, timezone, status, centroid)
		SELECT id, 'Город ' || code, lower(code) || '-city', 'Europe/Moscow', 'live',
		       ST_SetSRID(ST_MakePoint($3, $2), 4326)::geography
		  FROM countries WHERE code = $1 RETURNING id`, c.Code, lat, lon).Scan(&cityID); err != nil {
		return uuid.Nil, fmt.Errorf("pitchestest: город %s: %w", c.Code, err)
	}
	return cityID, nil
}

// SeedDistrict — действующий район города; id.
func SeedDistrict(ctx context.Context, db Execer, cityID uuid.UUID, name string) (uuid.UUID, error) {
	did := id.New()
	if _, err := db.Exec(ctx, `INSERT INTO districts (id, city_id, name, created_at) VALUES ($1, $2, $3, now())`,
		did, cityID, name); err != nil {
		return uuid.Nil, fmt.Errorf("pitchestest: район: %w", err)
	}
	return did, nil
}

// SeedUser — аккаунт игрока с ником nick (город не задан); id.
func SeedUser(ctx context.Context, db Execer, nick string) (uuid.UUID, error) {
	var uid uuid.UUID
	if err := db.QueryRow(ctx, `INSERT INTO users (email, email_verified_at, nickname, birth_date)
		VALUES ('u' || md5($1) || '@example.com', now(), $1, '2000-01-01') RETURNING id`, nick).Scan(&uid); err != nil {
		return uuid.Nil, fmt.Errorf("pitchestest: игрок %s: %w", nick, err)
	}
	return uid, nil
}

// SeedCaptain — игрок nick и его Principal с допуском капитана в городе cityID (допуск сервис берёт из сессии —
// Principal.Roles, строка role_assignments ему не нужна). Срезы Principal новые на каждый вызов.
func SeedCaptain(ctx context.Context, db Execer, nick string, cityID uuid.UUID) (*auth.Principal, error) {
	uid, err := SeedUser(ctx, db, nick)
	if err != nil {
		return nil, err
	}
	return &auth.Principal{UserID: uid, Status: "active",
		Roles: []auth.Role{{Name: "captain", ScopeType: "city", ScopeID: cityID}}}, nil
}

// Pitch — поле для посева. Статус и поля решения пишутся прямым SQL по CHECK 0030: published, closed — решение
// модератора (reviewed_*); rejected — reject_code (RejectCode, пусто — duplicate) и RejectComment; closed — closed_at,
// close_code; merged — MergedInto, Reviewed — было ли опубликовано (R6). Пустые Name, Surface, Kind, Formats —
// умолчания; точка (Lat, Lon) обязательна; Price — с валютой Currency (пусто — RUB). CreatedAt нулевое — now().
type Pitch struct {
	CityID, By    uuid.UUID
	Name          string
	Lat, Lon      float64
	Status        string
	Surface, Kind string
	Formats       []string
	Free          bool
	Price         *int64
	Currency      string
	DistrictID    *uuid.UUID
	RejectCode    string
	RejectComment *string
	MergedInto    uuid.UUID
	Reviewed      bool
	CreatedAt     time.Time
}

// SeedPitch — строка pitches; id.
func SeedPitch(ctx context.Context, db Execer, p Pitch) (uuid.UUID, error) {
	pid := id.New()
	name, surface, kind, formats, status := or(p.Name, "Поле"), or(p.Surface, "artificial"), or(p.Kind, "outdoor"),
		p.Formats, or(p.Status, "pending")
	if len(formats) == 0 {
		formats = []string{"5x5"}
	}
	var currency any
	if p.Price != nil {
		currency = or(p.Currency, "RUB")
	}
	var created any = p.CreatedAt
	if p.CreatedAt.IsZero() {
		created = nil
	}
	reviewed := status == "published" || status == "closed" || status == "merged" && p.Reviewed
	var rejectCode, mergedInto any
	if status == "rejected" {
		rejectCode = or(p.RejectCode, "duplicate")
	}
	if status == "merged" {
		mergedInto = p.MergedInto
	}
	if _, err := db.Exec(ctx, `INSERT INTO pitches (id, city_id, district_id, name, address, location, surface, kind,
		formats, free, price_per_hour_minor, currency, submitted_by, status, reviewed_at, reviewed_by_staff_id,
		reviewed_by_label, reject_code, reject_comment, closed_at, close_code, merged_into_id, version, created_at,
		updated_at)
		VALUES ($1, $2, $3, $4, 'ул. Тестовая, 1', ST_SetSRID(ST_MakePoint($6, $5), 4326)::geography,
		        $7::text::pitch_surface, $8::text::pitch_kind, ($9::text[])::match_format[], $10, $11, $12, $13,
		        $14::text::pitch_status,
		        CASE WHEN $15::boolean THEN now() END, CASE WHEN $15::boolean THEN gen_random_uuid() END,
		        CASE WHEN $15::boolean THEN 'Модератор' END,
		        $16, $17, CASE WHEN $14::text = 'closed' THEN now() END, CASE WHEN $14::text = 'closed' THEN 'gone' END,
		        $18, 1, coalesce($19, now()), coalesce($19, now()))`,
		pid, p.CityID, p.DistrictID, name, p.Lat, p.Lon, surface, kind, formats, p.Free, p.Price, currency, p.By,
		status, reviewed, rejectCode, p.RejectComment, mergedInto, created); err != nil {
		return uuid.Nil, fmt.Errorf("pitchestest: поле: %w", err)
	}
	return pid, nil
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
