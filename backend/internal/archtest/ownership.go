package archtest

import (
	"fmt"
	"path"
	"strings"

	"go.yaml.in/yaml/v3"

	"wf/backend/internal/archtest/sqlscan"
)

// Kind — вид объекта схемы.
type Kind int

const (
	Table Kind = iota
	View
	Function
)

func (k Kind) String() string { return [...]string{"table", "view", "function"}[k] }

// Object — объект схемы и его модуль-владелец (спека бэкенда §4.1). Пишет объект только
// владелец; чужой модуль читает только экспортированные представления и вызывает только
// экспортированные функции (§4.2).
type Object struct {
	Kind     Kind
	Owner    string
	Exported bool
}

func table(owner string) Object { return Object{Kind: Table, Owner: owner} }

// Schema — владельцы всех объектов схемы public, кроме объектов расширений (PostGIS и др.)
// и служебных объектов River (ownerByPrefix). Новая таблица без записи здесь роняет
// TestEverySchemaObjectHasOwner, удалённая — тоже.
var Schema = map[string]Object{
	// platform
	"audit_log":        table("platform"),
	"outbox":           table("platform"),
	"event_inbox":      table("platform"),
	"event_cursors":    table("platform"),
	"idempotency_keys": table("platform"),
	// ключи идемпотентности admin-api: права только admin (I-1)
	"staff_idempotency_keys": table("platform"),
	"rate_limits":            table("platform"),
	// лимиты admin-api: права только admin (план B, R2)
	"staff_rate_limits": table("platform"),
	"humancheck_spent":  table("platform"),
	"feature_flags":     table("platform"),
	"app_versions":      table("platform"),
	"approvals":         table("platform"), // подтверждение вдвоём (D2)
	"goose_db_version":  table("platform"),

	"normalize_text":           {Function, "platform", true},
	"immutable_unaccent":       {Function, "platform", true},
	"age_years":                {Function, "platform", true},
	"set_updated_at":           {Function, "platform", false},
	"audit_log_is_append_only": {Function, "platform", false},
	"outbox_notify":            {Function, "platform", false},

	// geo (спека geo §2)
	"countries":              table("geo"),
	"regions":                table("geo"),
	"cities":                 table("geo"),
	"districts":              table("geo"),
	"country_names":          table("geo"),
	"region_names":           table("geo"),
	"city_names":             table("geo"),
	"city_slug_history":      table("geo"),
	"geonames_imports":       table("geo"),
	"geonames_places":        table("geo"),
	"geonames_place_names":   table("geo"),
	"geonames_admin1":        table("geo"),
	"geonames_admin1_names":  table("geo"),
	"geo_read_city_settings": {View, "geo", true},

	// staff (спека «Сотрудники и админка geo» §3.1)
	"staff_accounts":          table("staff"),
	"staff_roles":             table("staff"),
	"staff_role_cities":       table("staff"),
	"staff_mfa":               table("staff"),
	"staff_recovery_codes":    table("staff"),
	"staff_invites":           table("staff"),
	"staff_sessions":          table("staff"),
	"staff_role_cities_check": {Function, "staff", false},
	// связь «сотрудник → учётка игрока» (спека identity §7.6): права только admin
	"staff_player_links": table("staff"),

	// identity (спека identity §5)
	"users":                 table("identity"),
	"sessions":              table("identity"),
	"role_assignments":      table("identity"),
	"nickname_reservations": table("identity"),
	"nickname_changes":      table("identity"),
	"reserved_nicknames":    table("identity"),
	"credentials":           table("identity"),
	"auth_codes":            table("identity"),
	"auth_challenges":       table("identity"),
	"devices":               table("identity"),
	"device_accounts":       table("identity"),
	"refresh_tokens":        table("identity"),
	"user_mfa":              table("identity"),
	"user_recovery_codes":   table("identity"),
	"user_identities":       table("identity"),
	"passkeys":              table("identity"),
	"security_events":       table("identity"),
	"user_restrictions":     table("identity"),
	"consents":              table("identity"),
	"mfa_resets":            table("identity"),
	// заявки в капитаны — identity, а не teams (спека identity §2.3)
	"captain_applications": table("identity"),

	"identity_read_users":           {View, "identity", true},
	"identity_read_linked_accounts": {View, "identity", true},
	"identity_read_captain_permits": {View, "identity", true},
	"identity_read_restrictions":    {View, "identity", true},
	// статистика способов входа для admin-api (0027, R2): агрегаты без user_id
	"identity_read_auth_method_usage": {View, "identity", true},
	// день последней активности и статус заявки на капитанство — для teams (план teams-2, R1, R23)
	"identity_read_last_active":          {View, "identity", true},
	"identity_read_captain_applications": {View, "identity", true},
	// возраст игрока на дату матча (план matches-1, R19); EXECUTE — api и worker
	"identity_age_on": {Function, "identity", true},

	// media (спека media §5): владельцы читают объект только через представление (без «кто загрузил»)
	"media_objects":      table("media"),
	"media_uploads":      table("media"),
	"media_variants":     table("media"),
	"media_read_objects": {View, "media", true},

	// players (спека players §5): профиль и журнал согласий на распространение; соседи читают позиции, уровень и
	// is_public только через представление
	"player_profiles":        table("players"),
	"player_public_consents": table("players"),
	"players_read_profiles":  {View, "players", true},

	// pitches (спека pitches §5): поле, фото, предложения правки, жалобы на фото; соседи читают поле только через
	// представление (без note и решений модератора) и функцию кандидатов в дубли
	"pitches":              table("pitches"),
	"pitch_photos":         table("pitches"),
	"pitch_edit_proposals": table("pitches"),
	"pitch_photo_reports":  table("pitches"),
	"pitches_read_pitches": {View, "pitches", true},
	"nearby_pitches":       {Function, "pitches", true},

	// teams (спека teams §5, §10.3): команда, история slug, состав, обращения, ссылка, журнал согласий капитана;
	// соседи (matches, stats) читают команду и состав только через представления
	"teams":                 table("teams"),
	"team_slug_history":     table("teams"),
	"team_members":          table("teams"),
	"team_join_requests":    table("teams"),
	"team_invite_links":     table("teams"),
	"team_captain_consents": table("teams"),
	"captaincy_transfers":   table("teams"),
	// запрос капитанства «капитан пропал» (план teams-2, R7); тип team_transfer_status (0034) — тоже teams
	"team_captaincy_claims": table("teams"),
	"teams_read_teams":      {View, "teams", true},
	"teams_read_members":    {View, "teams", true},

	// --- matches ---
	// спека matches §5, §10.3: матч, места, участие, порядок вратарей, вызовы; тип match_participant_state (0037) — тоже
	// matches; соседи читают матч и людей только через представления
	"matches":                            table("matches"),
	"match_slots":                        table("matches"),
	"match_participants":                 table("matches"),
	"match_goalkeepers":                  table("matches"),
	"match_challenges":                   table("matches"),
	"match_challenge_responses":          table("matches"),
	"match_comments":                     table("matches"),
	"position_reservations":              table("matches"),
	"matches_read_matches":               {View, "matches", true},
	"matches_read_participants":          {View, "matches", true},
	"matches_set_slot":                   {Function, "matches", false},
	"position_reservations_revoke_limit": {Function, "matches", false},

	// results
	"match_reports": table("results"),
	"match_events":  table("results"),
	"match_votes":   table("results"),
	"match_ratings": table("results"),

	// stats
	"player_stats_daily": table("stats"),
	"team_stats_daily":   table("stats"),
	"team_ratings":       table("stats"),
	"team_stat_resets":   table("stats"),

	// reputation
	"reliability_snapshots":      table("reputation"),
	"reliability_reset_requests": table("reputation"),
	"payment_notes":              table("reputation"),
	"payment_flags":              table("reputation"),
	"payment_flag_disputes":      table("reputation"),

	// economy
	"wallets":           table("economy"),
	"ledger_entries":    table("economy"),
	"subscriptions":     table("economy"),
	"catalog_items":     table("economy"),
	"user_inventory":    table("economy"),
	"team_inventory":    table("economy"),
	"achievements":      table("economy"),
	"user_achievements": table("economy"),
	"lootbox_types":     table("economy"),
	"lootbox_grants":    table("economy"),
	"quests":            table("economy"),
	"user_quests":       table("economy"),
	"referrals":         table("economy"),

	// competitions, predictions
	"competitions":      table("competitions"),
	"competition_teams": table("competitions"),
	"predictions":       table("predictions"),

	// moderation
	"abuse_reports": table("moderation"),
	"sanctions":     table("moderation"),
	"anomaly_flags": table("moderation"),

	// --- notify ---
	"notifications":            table("notify"),
	"notification_preferences": table("notify"),
	"notification_settings":    table("notify"),
	"push_tokens":              table("notify"),

	// ads
	"ad_placements": table("ads"),
	"ad_dismissals": table("ads"),
}

// ownerByPrefix — объекты, которые создаёт не наш код: миграции River (набор таблиц
// и функций меняется от версии к версии).
var ownerByPrefix = map[string]string{"river_": "platform"}

func ownerOf(name string) (Object, bool) {
	if o, ok := Schema[name]; ok {
		return o, true
	}
	for prefix, owner := range ownerByPrefix {
		if strings.HasPrefix(name, prefix) {
			return Object{Kind: Table, Owner: owner}, true
		}
	}
	return Object{}, false
}

// ownershipViolations — нарушения владения в SQL модуля module (спека §4.1–4.2).
func ownershipViolations(module string, u sqlscan.Usage) []string {
	var out []string
	for _, name := range u.Writes {
		o, ok := ownerOf(name)
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("пишет %s — объекта нет в archtest.Schema", name))
		case o.Kind != Table:
			out = append(out, fmt.Sprintf("пишет в %s — это не таблица", name))
		case o.Owner != module:
			out = append(out, fmt.Sprintf("пишет чужую таблицу %s (владелец %s)", name, o.Owner))
		}
	}
	for _, name := range u.Reads {
		o, ok := ownerOf(name)
		switch {
		case !ok:
			out = append(out, fmt.Sprintf("читает %s — объекта нет в archtest.Schema", name))
		case o.Owner == module, o.Kind == View && o.Exported:
		default:
			out = append(out, fmt.Sprintf("читает %s модуля %s — чужое читается только из экспортированного представления (спека §4.2)", name, o.Owner))
		}
	}
	for _, name := range u.Functions {
		o, ok := Schema[name]
		if !ok || o.Kind != Function {
			continue // встроенные функции, функции расширений и River
		}
		if o.Owner != module && !o.Exported {
			out = append(out, fmt.Sprintf("вызывает %s модуля %s — функция не экспортирована", name, o.Owner))
		}
	}
	return out
}

// queryGlobs — где страж владения ищет SQL модулей (пути от internal/).
var queryGlobs = []string{"*/queries/*.sql", "platform/*/queries/*.sql"}

// sqlcQueriesViolations сверяет backend/sqlc.yaml со стражем владения: каждый queries —
// каталог internal/<модуль>/queries/ (модуль из Layers) или internal/platform/<пакет>/queries/,
// и queryGlobs его покрывают. dirs — сколько путей queries проверено.
func sqlcQueriesViolations(cfg []byte) (dirs int, violations []string, err error) {
	var c struct {
		SQL []struct {
			Queries any `yaml:"queries"`
		} `yaml:"sql"`
	}
	if err := yaml.Unmarshal(cfg, &c); err != nil {
		return 0, nil, fmt.Errorf("sqlc.yaml: %w", err)
	}
	for i, entry := range c.SQL {
		var paths []string
		switch q := entry.Queries.(type) {
		case string:
			paths = []string{q}
		case []any:
			for _, item := range q {
				s, ok := item.(string)
				if !ok {
					return 0, nil, fmt.Errorf("sqlc.yaml: sql[%d].queries: %v — не строка", i, item)
				}
				paths = append(paths, s)
			}
		case nil:
			violations = append(violations, fmt.Sprintf("sqlc.yaml: sql[%d] без queries", i))
		default:
			return 0, nil, fmt.Errorf("sqlc.yaml: sql[%d].queries: неожиданный тип %T", i, q)
		}
		for _, q := range paths {
			dirs++
			if v := queriesDirViolation(q); v != "" {
				violations = append(violations, fmt.Sprintf("sqlc.yaml: sql[%d].queries %s: %s", i, q, v))
			}
		}
	}
	return dirs, violations, nil
}

func queriesDirViolation(q string) string {
	p := path.Clean(strings.ReplaceAll(q, `\`, "/"))
	seg := strings.Split(p, "/")
	switch {
	case len(seg) == 3 && seg[0] == "internal" && seg[2] == "queries":
		if _, ok := Layers[seg[1]]; !ok {
			return fmt.Sprintf("%s — не модуль из archtest.Layers", seg[1])
		}
	case len(seg) == 4 && seg[0] == "internal" && seg[1] == "platform" && seg[3] == "queries":
	default:
		return "SQL модуля — только в internal/<модуль>/queries/ или internal/platform/<пакет>/queries/ (каталог), иначе страж владения его не увидит"
	}
	rel := strings.TrimPrefix(p, "internal/") + "/probe.sql"
	for _, g := range queryGlobs {
		if ok, _ := path.Match(g, rel); ok {
			return ""
		}
	}
	return "каталог не покрыт queryGlobs стража владения"
}
