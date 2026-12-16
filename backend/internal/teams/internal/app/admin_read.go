package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
	"wf/backend/internal/platform/page"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Админские сценарии teams (спека §7.1–§7.2; план teams 1, Task 10, R16, R17, R22): таблица команд, карточка
// сотрудника, решения модератора (admin_decide.go). Сотрудник — параметр st (ручка берёт его из auth.StaffFrom): сессия
// не active, под Reauth или права нет вовсе — ErrForbidden (403, как конвейер); команда чужого города модератора
// (Decide != Allow) — тот же ErrNotFound, что несуществующая. Списки модератора — только его города. Запросы — под
// ролью admin: код ссылки (code_hash, code_enc, key_id) не выбирается (R22).

// Права админки (platform/perm).
const (
	PermRead     = "teams.teams.read"
	PermModerate = "teams.teams.moderate"
)

// Сигнальные ошибки админки; корень переводит их в коды контракта admin.
var (
	ErrForbidden  = errors.New("teams: нет права у сотрудника")                                 // 403 auth.forbidden
	ErrSelfAction = errors.New("teams: действие над командой своей связанной учётки (U5, R17)") // 409 self_action
	ErrBadQuery   = errors.New("teams: q пуст после normalize_text")                            // 400 query.q
)

// adminListSet — набор курсора таблицы админки: поменял поля сортировки — поменяй имя и Kinds.
const adminListSet = "teams.admin(name_normalized,id)"

var adminListKinds = []page.Kind{page.KindString, page.KindUUID}

// AdminDeps — зависимости админских сценариев (cmd/admin-api: пул роли admin, связь «сотрудник → игрок» для U5).
type AdminDeps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	Geo        geo.Service
	StaffLinks identity.StaffLinks
}

// Admin — админские сценарии teams; общие помощники (город, slug, роспуск) — у App.
type Admin struct {
	*App
	links identity.StaffLinks
}

// NewAdmin — сборка; без пула, часов, geo или StaffLinks — паника (ошибка сборки, отказ старта). Кольцо кодов ссылок
// админке не нужно: код сотруднику не показывается (R22).
func NewAdmin(d AdminDeps) *Admin {
	if d.DB == nil || d.Clock == nil || d.Geo == nil || d.StaffLinks == nil {
		panic("teams: NewAdmin без пула, часов, geo или StaffLinks")
	}
	return &Admin{App: &App{d: Deps{DB: d.DB, Clock: d.Clock, Geo: d.Geo}}, links: d.StaffLinks}
}

// AdminCaptain — капитан для сотрудника (схемы AdminTeamCaptain, AdminTeamSummaryCaptain): у удалённой учётки
// Nickname — псевдоним, Deleted — true (Р39).
type AdminCaptain struct {
	UserID   uuid.UUID
	Nickname string
	Deleted  bool
}

// AdminMember — строка состава для сотрудника (схема AdminTeamMember): весь активный состав, скрытые — Hidden (Р48);
// без возраста.
type AdminMember struct {
	UserID      uuid.UUID
	Nickname    string
	Role        domain.Role
	Position    *string
	ShirtNumber *int
	JoinedAt    time.Time
	Hidden      bool
}

// AdminSlug — адрес из истории (схема AdminTeamSlug, R16).
type AdminSlug struct {
	Slug      string
	CreatedAt time.Time
}

// AdminTeam — карточка сотрудника (схема AdminTeam).
type AdminTeam struct {
	ID                      uuid.UUID
	Slug, Name, DisplayName string
	City                    TeamCity
	PrimaryFormat           domain.Format
	RosterLimit             int
	MinAge, MaxAge          *int
	Description             *string
	Colors                  *[2]domain.Color
	Status                  string
	PauseReason             *string
	ArchivedAt              *time.Time
	ArchiveReason           *string
	ActiveCount             int
	Recruiting              bool
	Captain                 AdminCaptain
	Members                 []AdminMember
	SlugHistory             []AdminSlug
	OpenRequests            int
	OpenInvitations         int
	LinkActive, CanModerate bool
	CreatedAt               time.Time
	Version                 int64
}

// AdminTeamSummary — строка таблицы (схема AdminTeamSummary): у капитана — ник и признак удалённой учётки.
type AdminTeamSummary struct {
	ID                uuid.UUID
	Name, DisplayName string
	CityID            uuid.UUID
	CityName          string
	Status            string
	Captain           AdminCaptain
	PrimaryFormat     domain.Format
	ActiveCount       int
}

// AdminTeamPage — страница таблицы; NextCursor nil — конец.
type AdminTeamPage struct {
	Items      []AdminTeamSummary
	NextCursor *string
}

// AdminListFilter — параметры listTeams: CityID nil — все доступные города; Q — сырой ввод ("" — без поиска); Status
// nil — все; Cursor — page v2; Limit — page.Limit.
type AdminListFilter struct {
	CityID *uuid.UUID
	Q      string
	Status *string
	Cursor string
	Limit  int
}

// staffFor — сотрудник с правом perm (allow или scoped) в активной сессии, иначе ErrForbidden.
func staffFor(st *auth.Staff, perm string) error {
	if st == nil || st.Stage != auth.StageActive || st.Reauth {
		return ErrForbidden
	}
	if g := st.Grant(perm); g != auth.GrantAllow && g != auth.GrantScoped {
		return ErrForbidden
	}
	return nil
}

// List — listTeams (§7.2, §7.3): команды доступных сотруднику городов по (name_normalized, id), курсор page v2; фильтр
// города вне скоупа модератора — пустая страница (не ошибка). q и курсор проверяются раньше скоупа: ответ 400 не
// зависит от города.
func (a *Admin) List(ctx context.Context, st *auth.Staff, f AdminListFilter) (AdminTeamPage, error) {
	if err := staffFor(st, PermRead); err != nil {
		return AdminTeamPage{}, err
	}
	limit := page.Limit(&f.Limit)
	params := teamsdb.AdminTeamPageParams{CityID: f.CityID, Status: f.Status, RowLimit: int64(limit + 1)}
	if f.Cursor != "" {
		k, err := page.DecodeKeyset(f.Cursor, adminListSet, adminListKinds...)
		if err != nil {
			return AdminTeamPage{}, err
		}
		params.After, params.AfterName, params.AfterID = true, k.Values[0].(string), k.Values[1].(uuid.UUID)
	}
	q := teamsdb.New(a.d.DB)
	var err error
	if params.Q, err = normQuery(ctx, q, f.Q); err != nil {
		return AdminTeamPage{}, err
	}
	out := AdminTeamPage{Items: []AdminTeamSummary{}}
	if f.CityID != nil && st.Decide(PermRead, *f.CityID) != auth.Allow {
		return out, nil
	}
	params.AllCities, params.CityIds = scope(st, PermRead)
	rows, err := q.AdminTeamPage(ctx, params)
	if err != nil {
		return AdminTeamPage{}, fmt.Errorf("teams: таблица админки: %w", err)
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		c := page.EncodeKeyset(page.Keyset{Set: adminListSet, Values: []any{last.NameNormalized, last.ID}},
			adminListKinds...)
		out.NextCursor = &c
	}
	cities := map[uuid.UUID]TeamCity{}
	for _, r := range rows {
		city, err := a.adminCity(ctx, r.CityID, r.CityName, r.CitySlug, cities)
		if err != nil {
			return AdminTeamPage{}, err
		}
		out.Items = append(out.Items, AdminTeamSummary{ID: r.ID, Name: r.Name, DisplayName: r.DisplayName,
			CityID: r.CityID, CityName: city.Name, Status: r.Status,
			Captain:       AdminCaptain{Nickname: r.CaptainNickname, Deleted: r.CaptainDeleted},
			PrimaryFormat: domain.Format(r.PrimaryFormat), ActiveCount: int(r.ActiveCount)})
	}
	return out, nil
}

// scope — города, доступные сотруднику с правом perm: all — глобальная роль; иначе — копия городов модератора
// (не-nil срез: модератор без городов не видит ничего, а не всё).
func scope(st *auth.Staff, perm string) (all bool, cities []uuid.UUID) {
	if st.Grant(perm) == auth.GrantAllow {
		return true, []uuid.UUID{}
	}
	return false, append(make([]uuid.UUID, 0, len(st.CityIDs)), st.CityIDs...)
}

// normQuery — форма поиска q (как pitches): NUL выбрасывается до SQL (normalize_text выбросил бы его сам, а текстовый
// параметр с NUL Postgres отвергает), невалидный UTF-8 — ErrBadQuery до SQL (22021 был бы 500); пустая нормализованная
// форма — ErrBadQuery; пустой ввод — без фильтра (nil).
func normQuery(ctx context.Context, q *teamsdb.Queries, raw string) (*string, error) {
	if raw == "" {
		return nil, nil
	}
	if !utf8.ValidString(raw) {
		return nil, ErrBadQuery
	}
	norm, err := q.AdminNormalizeQuery(ctx, strings.ReplaceAll(raw, "\x00", ""))
	if err != nil {
		return nil, fmt.Errorf("teams: поиск: %w", err)
	}
	if norm == "" {
		return nil, ErrBadQuery
	}
	return &norm, nil
}

// adminCity — город команды для сотрудника: название на языке страны (cityView, как у карточки игрока); город не виден
// geo (страна выключена) — каноническое название и slug из geo_read_city_settings: команда видна сотруднику и там.
// cache — на страницу (nil — без кэша).
func (a *Admin) adminCity(ctx context.Context, cityID uuid.UUID, canonical, slug string,
	cache map[uuid.UUID]TeamCity,
) (TeamCity, error) {
	if c, ok := cache[cityID]; ok {
		return c, nil
	}
	_, c, err := a.cityView(ctx, cityID, "")
	if errors.Is(err, errCityHidden) {
		c, err = TeamCity{ID: cityID, Slug: slug, Name: canonical}, nil
	}
	if err != nil {
		return TeamCity{}, err
	}
	if cache != nil {
		cache[cityID] = c
	}
	return c, nil
}

// Team — getTeam (§7.2, §7.3, R16): карточка любого статуса в одном снимке; нет команды или чужой город модератора —
// ErrNotFound (та же работа с базой: строка читается, затем сверяется город). can_moderate — право moderate не deny
// (кнопки; решает всё равно сервер).
func (a *Admin) Team(ctx context.Context, st *auth.Staff, teamID uuid.UUID) (AdminTeam, error) {
	if err := staffFor(st, PermRead); err != nil {
		return AdminTeam{}, err
	}
	var (
		row     teamsdb.AdminTeamCardRow
		members []teamsdb.AdminTeamMembersRow
		slugs   []teamsdb.AdminSlugHistoryRow
	)
	err := pgx.BeginTxFunc(ctx, a.d.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly},
		func(tx pgx.Tx) error {
			q := teamsdb.New(tx)
			var err error
			row, err = q.AdminTeamCard(ctx, teamsdb.AdminTeamCardParams{Now: a.d.Clock.Now(), ID: teamID})
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			if err != nil {
				return fmt.Errorf("teams: карточка сотрудника: %w", err)
			}
			if st.Decide(PermRead, row.CityID) != auth.Allow {
				return ErrNotFound
			}
			if members, err = q.AdminTeamMembers(ctx, teamID); err != nil {
				return fmt.Errorf("teams: состав для сотрудника: %w", err)
			}
			if slugs, err = q.AdminSlugHistory(ctx, teamID); err != nil {
				return fmt.Errorf("teams: история адресов: %w", err)
			}
			return nil
		})
	if err != nil {
		return AdminTeam{}, err
	}
	city, err := a.adminCity(ctx, row.CityID, row.CityName, row.CitySlug, nil)
	if err != nil {
		return AdminTeam{}, err
	}
	out := AdminTeam{
		ID: row.ID, Slug: row.Slug, Name: row.Name, DisplayName: row.DisplayName, City: city,
		PrimaryFormat: domain.Format(row.PrimaryFormat), RosterLimit: int(row.RosterLimit),
		MinAge: intPtr(row.MinAge), MaxAge: intPtr(row.MaxAge), Description: row.Description,
		Colors: colorsOf(row.Colors), Status: row.Status, PauseReason: row.PauseReason,
		ArchivedAt: utcPtr(row.ArchivedAt), ArchiveReason: row.ArchiveReason, ActiveCount: int(row.ActiveCount),
		Recruiting: row.Status == domain.StatusActive && int(row.ActiveCount) < int(row.RosterLimit),
		Captain:    AdminCaptain{UserID: row.CaptainID, Nickname: row.CaptainNickname, Deleted: row.CaptainDeleted},
		Members:    make([]AdminMember, 0, len(members)), SlugHistory: make([]AdminSlug, 0, len(slugs)),
		OpenRequests: int(row.OpenRequests), OpenInvitations: int(row.OpenInvitations), LinkActive: row.LinkActive,
		CanModerate: st.Grant(PermModerate) != auth.GrantDeny, CreatedAt: row.CreatedAt.UTC(), Version: row.Version,
	}
	for _, m := range members {
		role := domain.RoleMember
		switch {
		case m.UserID == row.CaptainID:
			role = domain.RoleCaptain
		case row.ViceCaptainID != nil && *row.ViceCaptainID == m.UserID:
			role = domain.RoleVice
		}
		v := AdminMember{UserID: m.UserID, Nickname: m.Nickname, Role: role, ShirtNumber: intPtr(m.ShirtNumber),
			JoinedAt: m.JoinedAt.UTC(), Hidden: m.Hidden}
		if m.Position != "" {
			p := m.Position
			v.Position = &p
		}
		out.Members = append(out.Members, v)
	}
	for _, s := range slugs {
		out.SlugHistory = append(out.SlugHistory, AdminSlug{Slug: s.Slug, CreatedAt: s.CreatedAt.UTC()})
	}
	return out, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
