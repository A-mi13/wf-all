package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/page"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// cityListSet — набор курсора списка города (Р7): поменял поля сортировки — поменяй имя и Kinds.
const cityListSet = "teams.city(name_normalized,id)"

var cityListKinds = []page.Kind{page.KindString, page.KindUUID}

// ListFilter — фильтры listCityTeams (Р7): Format nil — любой; FitsMyAge, Recruiting — false: без фильтра; Cursor —
// page v2; Limit — page.Limit (≤ 0 — 20, больше 100 — 100).
type ListFilter struct {
	Format                *domain.Format
	FitsMyAge, Recruiting bool
	Cursor                string
	Limit                 int
}

// SummaryPage — страница команд; NextCursor nil — конец.
type SummaryPage struct {
	Items      []Summary
	NextCursor *string
}

// HistoryItem — членство в истории игрока (схема TeamHistoryItem).
type HistoryItem struct {
	Team        Summary
	Role        domain.Role
	Status      string
	JoinedAt    time.Time
	LeftAt      *time.Time
	LeaveReason *string
}

// HistoryPage — страница истории; NextCursor nil — конец.
type HistoryPage struct {
	Items      []HistoryItem
	NextCursor *string
}

// ListCity — команды города (спека §3.8, Р7, R9, R19): active и paused (статус в карточке), по (name_normalized, id),
// курсор page v2; format; recruiting — active и активных не скрытых меньше лимита; fits_my_age — возраст смотрящего из
// identity_read_users по правилу domain.FitsAge. Город не виден — пустая страница.
func (a *App) ListCity(ctx context.Context, viewerID, cityID uuid.UUID, f ListFilter, locale string) (SummaryPage, error) {
	limit := page.Limit(&f.Limit)
	params := teamsdb.CityTeamPageParams{CityID: cityID, Recruiting: f.Recruiting, FitsMyAge: f.FitsMyAge,
		RowLimit: int64(limit + 1)}
	if f.Cursor != "" {
		k, err := page.DecodeKeyset(f.Cursor, cityListSet, cityListKinds...)
		if err != nil {
			return SummaryPage{}, err
		}
		params.After, params.AfterName, params.AfterID = true, k.Values[0].(string), k.Values[1].(uuid.UUID)
	}
	_, city, err := a.cityView(ctx, cityID, locale)
	if errors.Is(err, errCityHidden) {
		return SummaryPage{Items: []Summary{}}, nil
	}
	if err != nil {
		return SummaryPage{}, err
	}
	if f.Format != nil {
		s := string(*f.Format)
		params.Format = &s
	}
	q := teamsdb.New(a.d.DB)
	if f.FitsMyAge {
		age, err := q.ViewerAge(ctx, viewerID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return SummaryPage{}, fmt.Errorf("teams: возраст смотрящего: %w", err)
		}
		params.HasAge, params.Age = age.HasAge, age.AgeYears
	}
	rows, err := q.CityTeamPage(ctx, params)
	if err != nil {
		return SummaryPage{}, fmt.Errorf("teams: список города: %w", err)
	}
	var next *string
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		c := page.EncodeKeyset(page.Keyset{Set: cityListSet, Values: []any{last.NameNormalized, last.ID}},
			cityListKinds...)
		next = &c
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	items, err := a.summaries(ctx, q, viewerID, ids, locale, map[uuid.UUID]TeamCity{cityID: city})
	if err != nil {
		return SummaryPage{}, err
	}
	return SummaryPage{Items: items, NextCursor: next}, nil
}

// ListMine — команды, где игрок активный член (кроме archived), по названию; команда в невидимом городе не входит.
func (a *App) ListMine(ctx context.Context, userID uuid.UUID, locale string) ([]Summary, error) {
	q := teamsdb.New(a.d.DB)
	ids, err := q.MyTeamIDs(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("teams: мои команды: %w", err)
	}
	return a.summaries(ctx, q, userID, ids, locale, map[uuid.UUID]TeamCity{})
}

// History — все членства игрока с датами, новые сверху (спека §3.7), курсор page v1 (joined_at, id членства). Роль —
// captain, если игрок капитан команды сейчас (в том числе распущенной), vice — вице активного членства, иначе member:
// прошлые роли не хранятся. Команда в городе выключенной страны не входит: фильтр в запросе (MyHistory), иначе страница
// пустела бы при живом курсоре; пропуск после geo — только если страну выключили между запросом и geo.
func (a *App) History(ctx context.Context, userID uuid.UUID, cursor string, limit int, locale string) (HistoryPage, error) {
	n := page.Limit(&limit)
	params := teamsdb.MyHistoryParams{UserID: userID, RowLimit: int64(n + 1)}
	if cursor != "" {
		c, err := page.Decode(cursor)
		if err != nil {
			return HistoryPage{}, err
		}
		params.After, params.AfterAt, params.AfterID = true, c.CreatedAt, c.ID
	}
	q := teamsdb.New(a.d.DB)
	rows, err := q.MyHistory(ctx, params)
	if err != nil {
		return HistoryPage{}, fmt.Errorf("teams: история: %w", err)
	}
	var next *string
	if len(rows) > n {
		rows = rows[:n]
		last := rows[n-1]
		c := page.Encode(page.Cursor{CreatedAt: last.JoinedAt, ID: last.ID})
		next = &c
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.TeamID)
	}
	teamRows, err := q.ReadTeams(ctx, teamsdb.ReadTeamsParams{ViewerID: userID, Ids: ids})
	if err != nil {
		return HistoryPage{}, fmt.Errorf("teams: команды истории: %w", err)
	}
	byID := make(map[uuid.UUID]teamsdb.ReadTeamsRow, len(teamRows))
	for _, r := range teamRows {
		byID[r.ID] = r
	}
	cities := map[uuid.UUID]TeamCity{}
	out := HistoryPage{Items: make([]HistoryItem, 0, len(rows)), NextCursor: next}
	for _, m := range rows {
		tr, ok := byID[m.TeamID]
		if !ok {
			continue
		}
		city, ok, err := a.cachedCity(ctx, cities, tr.CityID, locale)
		if err != nil {
			return HistoryPage{}, err
		}
		if !ok {
			continue
		}
		role := domain.RoleMember
		switch {
		case tr.CaptainID == userID:
			role = domain.RoleCaptain
		case m.Status == "active" && tr.ViceCaptainID != nil && *tr.ViceCaptainID == userID:
			role = domain.RoleVice
		}
		out.Items = append(out.Items, HistoryItem{Team: a.summaryOf(tr, city, viewerRole(tr, userID)), Role: role,
			Status: m.Status, JoinedAt: m.JoinedAt, LeftAt: m.LeftAt, LeaveReason: m.LeaveReason})
	}
	return out, nil
}

// summaries — карточки списка ids в их порядке глазами viewerID; команда в невидимом городе пропускается.
func (a *App) summaries(ctx context.Context, q *teamsdb.Queries, viewerID uuid.UUID, ids []uuid.UUID, locale string,
	cities map[uuid.UUID]TeamCity,
) ([]Summary, error) {
	out := make([]Summary, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ReadTeams(ctx, teamsdb.ReadTeamsParams{ViewerID: viewerID, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("teams: карточки списка: %w", err)
	}
	byID := make(map[uuid.UUID]teamsdb.ReadTeamsRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	for _, tid := range ids {
		r, ok := byID[tid]
		if !ok {
			continue
		}
		city, ok, err := a.cachedCity(ctx, cities, r.CityID, locale)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, a.summaryOf(r, city, viewerRole(r, viewerID)))
		}
	}
	return out, nil
}

// cachedCity — TeamCity из кэша запроса или geo; не виден — ok=false (в кэш тоже: второй раз geo не зовётся).
func (a *App) cachedCity(ctx context.Context, cache map[uuid.UUID]TeamCity, cityID uuid.UUID,
	locale string,
) (TeamCity, bool, error) {
	if c, ok := cache[cityID]; ok {
		return c, c.ID != uuid.Nil, nil
	}
	_, c, err := a.cityView(ctx, cityID, locale)
	if errors.Is(err, errCityHidden) {
		cache[cityID] = TeamCity{}
		return TeamCity{}, false, nil
	}
	if err != nil {
		return TeamCity{}, false, err
	}
	cache[cityID] = c
	return c, true, nil
}
