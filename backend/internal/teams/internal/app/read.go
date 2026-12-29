package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Get — карточка команды (спека §3.8): видят все вошедшие, распущенную — тоже (status archived). Нет команды или её
// город не виден (страна выключена) — ErrNotFound.
func (a *App) Get(ctx context.Context, viewerID, teamID uuid.UUID, locale string) (Team, error) {
	row, err := readTeam(ctx, teamsdb.New(a.d.DB), teamID, viewerID)
	if err != nil {
		return Team{}, err
	}
	_, city, err := a.cityOrNotFound(ctx, row.CityID, locale)
	if err != nil {
		return Team{}, err
	}
	return a.assemble(row, city, viewerID), nil
}

// GetBySlug — карточка по любому slug команды (Р19, Р57): прежний slug отдаёт команду с текущим slug.
func (a *App) GetBySlug(ctx context.Context, viewerID uuid.UUID, slug, locale string) (Team, error) {
	if !domain.ValidSlug(slug) {
		return Team{}, ErrNotFound
	}
	teamID, err := teamsdb.New(a.d.DB).TeamBySlug(ctx, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	if err != nil {
		return Team{}, fmt.Errorf("teams: slug: %w", err)
	}
	return a.Get(ctx, viewerID, teamID, locale)
}

// readTeam — строка карточки команды глазами viewerID (пул или транзакция сценария); нет — ErrNotFound.
func readTeam(ctx context.Context, q *teamsdb.Queries, teamID, viewerID uuid.UUID) (teamsdb.ReadTeamsRow, error) {
	rows, err := q.ReadTeams(ctx, teamsdb.ReadTeamsParams{ViewerID: viewerID, Ids: []uuid.UUID{teamID}})
	if err != nil {
		return teamsdb.ReadTeamsRow{}, fmt.Errorf("teams: карточка: %w", err)
	}
	if len(rows) == 0 {
		return teamsdb.ReadTeamsRow{}, ErrNotFound
	}
	return rows[0], nil
}

// viewerRole — роль смотрящего: только активный член (в распущенной команде ролей нет ни у кого).
func viewerRole(r teamsdb.ReadTeamsRow, viewerID uuid.UUID) *domain.Role {
	if !r.ViewerMember {
		return nil
	}
	role := domain.RoleMember
	switch {
	case viewerID == r.CaptainID:
		role = domain.RoleCaptain
	case r.ViceCaptainID != nil && *r.ViceCaptainID == viewerID:
		role = domain.RoleVice
	}
	return &role
}

func isLead(role *domain.Role) bool {
	return role != nil && (*role == domain.RoleCaptain || *role == domain.RoleVice)
}

func lastConsent(r teamsdb.ReadTeamsRow) *domain.Consent {
	if !r.HasConsent {
		return nil
	}
	return &domain.Consent{Visible: r.ConsentVisible, TextVersion: r.ConsentVersion}
}

func ageOf(has bool, years int32) *int {
	if !has {
		return nil
	}
	n := int(years)
	return &n
}

// summaryOf — поля TeamSummary глазами смотрящего роли role (R9, R6, Р46).
func (a *App) summaryOf(r teamsdb.ReadTeamsRow, city TeamCity, role *domain.Role) Summary {
	now := a.d.Clock.Now()
	s := Summary{
		ID: r.ID, Slug: r.Slug, Name: r.Name, DisplayName: r.DisplayName, City: city,
		PrimaryFormat: domain.Format(r.PrimaryFormat), RosterLimit: int(r.RosterLimit),
		MinAge: intPtr(r.MinAge), MaxAge: intPtr(r.MaxAge), Colors: colorsOf(r.Colors), Status: r.Status,
		PauseReason: r.PauseReason, ArchivedAt: r.ArchivedAt, ArchiveReason: r.ArchiveReason,
		ActiveCount: int(r.ActiveCount),
		Recruiting:  r.Status == domain.StatusActive && int(r.ActiveCount) < int(r.RosterLimit),
		CreatedAt:   r.CreatedAt, Version: r.Version,
	}
	if isLead(role) {
		s.OverLimit = domain.OverLimit(int(r.ActiveCount), int(r.RosterLimit))
		s.ThresholdsAvailableAt = after(r.ThresholdsChangedAt, domain.ThresholdsEvery, now)
	}
	if role != nil && *role == domain.RoleCaptain {
		s.CaptainVisibilityNeeded = domain.CaptainVisibilityNeeded(r.CaptainAdult, lastConsent(r), a.d.Consent.Version)
		c := a.d.Consent
		s.CaptainConsent = &c
		s.RenameAvailableAt = after(r.RenamedAt, domain.RenameEvery, now)
	}
	return s
}

// after — когда истечёт срок every от at; уже истёк или at нет — nil.
func after(at *time.Time, every time.Duration, now time.Time) *time.Time {
	if at == nil {
		return nil
	}
	t := at.Add(every)
	if !t.After(now) {
		return nil
	}
	return &t
}

// assemble — карточка (схема Team) глазами viewerID.
func (a *App) assemble(r teamsdb.ReadTeamsRow, city TeamCity, viewerID uuid.UUID) Team {
	role := viewerRole(r, viewerID)
	return Team{Summary: a.summaryOf(r, city, role), Description: r.Description, Captain: a.captainView(r, viewerID, role),
		MyRole: role}
}

// captainPublic — ник капитана виден постороннему (R6, Р48): не в периоде удаления и живое согласие взрослого капитана
// по текущей версии текста. Одно правило на карточку и VisibleCaptains.
func (a *App) captainPublic(r teamsdb.ReadTeamsRow) bool {
	return !r.CaptainHidden && domain.CaptainVisible(r.CaptainAdult, lastConsent(r), a.d.Consent.Version)
}

// MaxVisibleCaptains — предел разных команд в одном VisibleCaptains.
const MaxVisibleCaptains = 100

// CaptainName — капитан, ник которого виден постороннему.
type CaptainName struct {
	UserID   uuid.UUID
	Nickname string
}

// VisibleCaptains — капитаны команд teamIDs, видимые постороннему, одним запросом; команды без согласия (и
// несуществующей) в карте нет. Порядок и повторы не важны; больше MaxVisibleCaptains разных — ошибка вызывающего.
func (a *App) VisibleCaptains(ctx context.Context, teamIDs []uuid.UUID) (map[uuid.UUID]CaptainName, error) {
	out := map[uuid.UUID]CaptainName{}
	ids := slices.Clone(teamIDs)
	slices.SortFunc(ids, func(x, y uuid.UUID) int { return bytes.Compare(x[:], y[:]) })
	ids = slices.Compact(ids)
	if len(ids) > MaxVisibleCaptains {
		return nil, fmt.Errorf("teams: капитаны %d команд разом, предел %d", len(ids), MaxVisibleCaptains)
	}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := teamsdb.New(a.d.DB).ReadTeams(ctx, teamsdb.ReadTeamsParams{ViewerID: uuid.Nil, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("teams: видимые капитаны: %w", err)
	}
	for _, r := range rows {
		if a.captainPublic(r) {
			out[r.ID] = CaptainName{UserID: r.CaptainID, Nickname: r.CaptainNickname}
		}
	}
	return out, nil
}

// captainView — строка капитана (R6, R21, Р45): сам капитан видит себя; член — если капитан не в периоде удаления;
// посторонний — только при живом согласии текущей версии взрослого капитана (domain.CaptainVisible). organizer —
// всегда (открытая роль, П6); позиция, номер и дата — капитану и вице, у скрытого — нет.
func (a *App) captainView(r teamsdb.ReadTeamsRow, viewerID uuid.UUID, role *domain.Role) MemberView {
	visible := viewerID == r.CaptainID || !r.CaptainHidden && role != nil || a.captainPublic(r)
	organizer := domain.Organizer(ageOf(r.CaptainHasAge, r.CaptainAge),
		domain.Thresholds{MinAge: intPtr(r.MinAge), MaxAge: intPtr(r.MaxAge)})
	v := MemberView{Hidden: !visible, Role: domain.RoleCaptain, Organizer: &organizer}
	if visible {
		uid, nick := r.CaptainID, r.CaptainNickname
		v.UserID, v.Nickname = &uid, &nick
	}
	if visible && isLead(role) {
		v.Details = true
		if r.CaptainPosition != "" {
			p := r.CaptainPosition
			v.Position = &p
		}
		v.ShirtNumber = intPtr(r.CaptainShirt)
		v.JoinedAt = r.CaptainJoinedAt
	}
	return v
}
