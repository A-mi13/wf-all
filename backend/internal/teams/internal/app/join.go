package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/flags"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Сигнальные ошибки вступления; корень переводит их в коды спеки §6.4.
var (
	ErrInviteInvalid   = errors.New("teams: код ссылки недействителен")
	ErrPlayerNotFound  = errors.New("teams: ника нет или игрок недоступен")
	ErrAlreadyMember   = errors.New("teams: игрок уже в составе")
	ErrInviteCooldown  = errors.New("teams: приглашение отклонено меньше 7 дней назад")
	ErrRequestCooldown = errors.New("teams: заявка отклонена меньше 7 дней назад")
	ErrRequestClosed   = errors.New("teams: обращение закрыто")
	ErrRosterFull      = errors.New("teams: состав полон")
	ErrJoinIneligible  = errors.New("teams: вступить нельзя")
)

// IneligibleError — отказ во вступлении с причинами (TeamJoinIneligibility, по алфавиту, без возраста).
type IneligibleError struct{ Reasons []domain.Reason }

func (e *IneligibleError) Error() string { return ErrJoinIneligible.Error() }
func (e *IneligibleError) Unwrap() error { return ErrJoinIneligible }

// Исход вступления (TeamJoinOutcomeKind).
const (
	OutcomeInvitation = "invitation"
	OutcomeRequest    = "request"
	OutcomeMember     = "member"
)

// Режим ссылки (TeamInviteMode), вид и источник обращения, статусы обращения (team_request_status).
const (
	ModeRequest = "request"
	ModeDirect  = "direct"

	kindRequest = "request"
	kindInvite  = "invite"

	SourceRequest = "request"
	SourceLink    = "link"

	RequestPending   = "pending"
	RequestAccepted  = "accepted"
	RequestDeclined  = "declined"
	RequestWithdrawn = "withdrawn"
	RequestCancelled = "cancelled"
	RequestExpired   = "expired"
)

// InviteLink — живая ссылка с кодом (схема TeamInviteLink): URL nil — адрес веба не настроен.
type InviteLink struct {
	Code                 string
	URL                  *string
	Mode                 string
	CreatedAt, ExpiresAt time.Time
}

// TeamPreview — команда гостю по коду (схема TeamPreview): без людей.
type TeamPreview struct {
	Name, DisplayName, CityName string
	PrimaryFormat               domain.Format
	ActiveCount                 int
	MinAge, MaxAge              *int
}

// InvitePreview — превью по коду (схема TeamInvitePreview): Valid в ответе всегда true.
type InvitePreview struct {
	Team  TeamPreview
	Mode  string
	Valid bool
}

// UserRef — адресат обращения (схема TeamUserRef): видят капитан и вице.
type UserRef struct {
	UserID   uuid.UUID
	Nickname string
}

// Invitation — приглашение (схема TeamInvitation): User — капитану и вице, приглашённому nil.
type Invitation struct {
	ID                   uuid.UUID
	Team                 Summary
	User                 *UserRef
	Status               string
	CreatedAt, ExpiresAt time.Time
	DecidedAt            *time.Time
}

// JoinRequest — заявка (схема TeamJoinRequest): User и FitsAge — капитану и вице, заявителю nil.
type JoinRequest struct {
	ID                   uuid.UUID
	Team                 Summary
	User                 *UserRef
	Source               string
	Message              *string
	FitsAge              *bool
	Status               string
	DeclineReason        *string
	CreatedAt, ExpiresAt time.Time
	DecidedAt            *time.Time
}

// Membership — членство (схема TeamMembership).
type Membership struct {
	TeamID, UserID uuid.UUID
	Role           domain.Role
	Status         string
	JoinedAt       time.Time
	LeftAt         *time.Time
	LeaveReason    *string
}

// JoinOutcome — исход вступления (схема TeamJoinOutcome): по Outcome задано ровно одно из полей; Created — создано
// обращение (201), иначе 200.
type JoinOutcome struct {
	Outcome    string
	Created    bool
	Invitation *Invitation
	Request    *JoinRequest
	Membership *Membership
}

// InvitationPage, RequestPage — страницы обращений, новые первыми; NextCursor nil — конец.
type InvitationPage struct {
	Items      []Invitation
	NextCursor *string
}

type RequestPage struct {
	Items      []JoinRequest
	NextCursor *string
}

// joinMode — как вступает игрок (одна функция условий на все пути, спека §3.7, §12).
type joinMode struct {
	decide bool   // решение по уже открытому обращению: active или paused (R10, Р44); иначе — только active
	accept bool   // вступление: лимит и запись членства; false — только проверки (создание заявки)
	lead   bool   // решает капитан или вице: бан и период удаления — ErrNotFound, не account_restricted (поправка 2)
	path   string // TeamJoinPath события member_joined
}

// joinLocked — условия вступления под уже взятым замком команды (st — lockState): статус (CanDecideOpen или
// CanCreateRequest, иначе ErrTeamNotActive) → флаг teams в городе (R7) → уже активный член — ErrAlreadyMember →
// domain.Ineligibility по identity_read_users и players_read_profiles (IneligibleError) → при accept: активных не скрытых
// меньше лимита (R9, иначе ErrRosterFull) → членство active и teams.member_joined {path}. Возраст — на сегодня.
func (a *App) joinLocked(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, teamID uuid.UUID,
	st teamsdb.TeamStateRow, userID uuid.UUID, now time.Time, m joinMode,
) (Membership, error) {
	if m.decide && !domain.CanDecideOpen(st.Status) || !m.decide && !domain.CanCreateRequest(st.Status) {
		return Membership{}, ErrTeamNotActive
	}
	if err := flagOn(ctx, tx, st.CityID); err != nil {
		return Membership{}, err
	}
	member, err := isActiveMember(ctx, q, teamID, userID)
	if err != nil {
		return Membership{}, err
	}
	if member {
		return Membership{}, ErrAlreadyMember
	}
	c, err := q.JoinCandidate(ctx, userID)
	if err != nil {
		return Membership{}, fmt.Errorf("teams: игрок: %w", err)
	}
	if m.lead && (c.Banned || c.Hidden) {
		return Membership{}, ErrNotFound
	}
	if rs := domain.Ineligibility(domain.Candidate{Banned: c.Banned, Hidden: c.Hidden,
		ProfileComplete: c.ProfileComplete, AgeYears: ageOf(c.HasAge, c.AgeYears)},
		domain.Thresholds{MinAge: intPtr(st.MinAge), MaxAge: intPtr(st.MaxAge)}); len(rs) > 0 {
		return Membership{}, &IneligibleError{Reasons: rs}
	}
	if !m.accept {
		return Membership{}, nil
	}
	n, err := q.ActiveVisibleCount(ctx, teamID)
	if err != nil {
		return Membership{}, fmt.Errorf("teams: число активных: %w", err)
	}
	if int(n) >= int(st.RosterLimit) {
		return Membership{}, ErrRosterFull
	}
	if err := q.InsertActiveMember(ctx, teamsdb.InsertActiveMemberParams{ID: id.New(), TeamID: teamID, UserID: userID,
		Now: now}); err != nil {
		return Membership{}, fmt.Errorf("teams: членство: %w", err)
	}
	if _, err := events.Publish(ctx, MemberJoined(TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}, userID,
		m.path)); err != nil {
		return Membership{}, err
	}
	return Membership{TeamID: teamID, UserID: userID, Role: domain.RoleMember, Status: memberActive, JoinedAt: now}, nil
}

// memberActive — статус активного членства (TeamMemberStatus).
const memberActive = "active"

// flagOn — флаг teams включён в городе (R7), иначе ErrFeatureDisabled.
func flagOn(ctx context.Context, tx pgx.Tx, cityID uuid.UUID) error {
	on, err := flags.NewStore(tx).Enabled(ctx, FlagTeams, cityID)
	if err != nil {
		return fmt.Errorf("teams: флаг: %w", err)
	}
	if !on {
		return ErrFeatureDisabled
	}
	return nil
}

// isActiveMember — игрок активный член команды (в том числе в периоде удаления).
func isActiveMember(ctx context.Context, q *teamsdb.Queries, teamID, userID uuid.UUID) (bool, error) {
	_, err := q.ActiveMember(ctx, teamsdb.ActiveMemberParams{TeamID: teamID, UserID: userID})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("teams: членство: %w", err)
	}
	return true, nil
}

// restricted — игрок в бане или периоде удаления: его обращения капитану и вице не видны (спека §3.15, поправка 2).
func restricted(ctx context.Context, q *teamsdb.Queries, userID uuid.UUID) (bool, error) {
	c, err := q.JoinCandidate(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("teams: игрок: %w", err)
	}
	return c.Banned || c.Hidden, nil
}

// membershipOf — членство пары (активное, иначе последнее) с ролью по команде st.
func membershipOf(ctx context.Context, q *teamsdb.Queries, st teamsdb.TeamStateRow, teamID, userID uuid.UUID) (Membership, error) {
	r, err := q.PairMembership(ctx, teamsdb.PairMembershipParams{TeamID: teamID, UserID: userID})
	if err != nil {
		return Membership{}, fmt.Errorf("teams: членство: %w", err)
	}
	role := domain.RoleMember
	if r.Status == memberActive {
		switch {
		case isCaptain(st, userID):
			role = domain.RoleCaptain
		case isVice(st, userID):
			role = domain.RoleVice
		}
	}
	var leftAt *time.Time
	if r.LeftAt != nil {
		t := r.LeftAt.UTC()
		leftAt = &t
	}
	// время — в UTC, как у членства, только что созданного joinLocked (повтор «принять» отдаёт то же значение)
	return Membership{TeamID: teamID, UserID: userID, Role: role, Status: r.Status, JoinedAt: r.JoinedAt.UTC(),
		LeftAt: leftAt, LeaveReason: r.LeaveReason}, nil
}

// acceptOpen — принять открытое обращение под замками команды и обращения: joinLocked (решение по открытому, с лимитом)
// → accepted (decided_by) → join_decided (заявка) или invitation_decided (приглашение).
func (a *App) acceptOpen(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, teamID uuid.UUID, st teamsdb.TeamStateRow,
	reqID, userID, decidedBy uuid.UUID, kind string, lead bool, now time.Time,
) (Membership, error) {
	path := PathRequest
	if kind == kindInvite {
		path = PathInvite
	}
	m, err := a.joinLocked(ctx, tx, q, teamID, st, userID, now, joinMode{decide: true, accept: true, lead: lead, path: path})
	if err != nil {
		return Membership{}, err
	}
	if err := decide(ctx, q, teamID, st, reqID, userID, decidedBy, kind, DecisionAccepted, nil, now); err != nil {
		return Membership{}, err
	}
	return m, nil
}

// decide — закрыть открытое обращение решением и опубликовать join_decided или invitation_decided.
func decide(ctx context.Context, q *teamsdb.Queries, teamID uuid.UUID, st teamsdb.TeamStateRow, reqID, userID,
	decidedBy uuid.UUID, kind, decision string, reason *string, now time.Time,
) error {
	invitedBy, err := q.DecideRequest(ctx, teamsdb.DecideRequestParams{Status: decision, DecidedBy: &decidedBy, Now: now,
		DeclineReason: reason, ID: reqID})
	if err != nil {
		return fmt.Errorf("teams: решение по обращению: %w", err)
	}
	ref := TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}
	ev := JoinDecided(ref, reqID, userID, decision, reason)
	if kind == kindInvite {
		ev = InvitationDecided(ref, reqID, userID, invitedBy, decision)
	}
	_, err = events.Publish(ctx, ev)
	return err
}

// openOfPair — живое открытое обращение пары после перевода просроченного в expired (R3); ok=false — нет.
func openOfPair(ctx context.Context, q *teamsdb.Queries, teamID, userID uuid.UUID, now time.Time) (teamsdb.OpenOfPairRow,
	bool, error,
) {
	if err := q.ExpireStaleOfPair(ctx, teamsdb.ExpireStaleOfPairParams{Now: now, TeamID: teamID, UserID: userID}); err != nil {
		return teamsdb.OpenOfPairRow{}, false, fmt.Errorf("teams: истечение обращения: %w", err)
	}
	r, err := q.OpenOfPair(ctx, teamsdb.OpenOfPairParams{TeamID: teamID, UserID: userID, Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return teamsdb.OpenOfPairRow{}, false, nil
	}
	if err != nil {
		return teamsdb.OpenOfPairRow{}, false, fmt.Errorf("teams: открытое обращение: %w", err)
	}
	return r, true, nil
}

// cooldown — пару отклонили меньше 7 дней назад (Р4, Р24): TooSoonError{sig, когда можно}; иначе nil.
func cooldown(ctx context.Context, q *teamsdb.Queries, teamID, userID uuid.UUID, kind string, sig error,
	now time.Time,
) error {
	at, err := q.LastDeclinedAt(ctx, teamsdb.LastDeclinedAtParams{TeamID: teamID, UserID: userID, Kind: kind})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && at == nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("teams: прошлый отказ: %w", err)
	}
	if until := at.Add(domain.Cooldown); until.After(now) {
		return &TooSoonError{Err: sig, At: until}
	}
	return nil
}

// requestRef — обращение без замка (его команда — для замка первым, §3.16) вида kind; нет или другого вида — ErrNotFound.
func (a *App) requestRef(ctx context.Context, reqID uuid.UUID, kind string) (teamsdb.RequestRefRow, error) {
	r, err := teamsdb.New(a.d.DB).RequestRef(ctx, reqID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.Kind != kind {
		return teamsdb.RequestRefRow{}, ErrNotFound
	}
	if err != nil {
		return teamsdb.RequestRefRow{}, fmt.Errorf("teams: обращение: %w", err)
	}
	return r, nil
}

// lockRequest — замок обращения после замка команды (§3.16): та же команда (иначе ErrNotFound).
func lockRequest(ctx context.Context, q *teamsdb.Queries, reqID, teamID uuid.UUID) (teamsdb.LockRequestRow, error) {
	r, err := q.LockRequest(ctx, reqID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.TeamID != teamID {
		return teamsdb.LockRequestRow{}, ErrNotFound
	}
	if err != nil {
		return teamsdb.LockRequestRow{}, fmt.Errorf("teams: замок обращения: %w", err)
	}
	return r, nil
}

// isOpen — обращение открыто и не просрочено (ровно в момент истечения — истекло, R3).
func isOpen(r teamsdb.LockRequestRow, now time.Time) bool {
	return r.Status == RequestPending && r.ExpiresAt.After(now)
}

// teamCity — команда есть и её город виден (до транзакции; иначе ErrNotFound) и TeamCity для карточки ответа.
func (a *App) teamCity(ctx context.Context, teamID uuid.UUID) (TeamCity, error) {
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamCity{}, ErrNotFound
	}
	if err != nil {
		return TeamCity{}, fmt.Errorf("teams: город команды: %w", err)
	}
	_, city, err := a.cityOrNotFound(ctx, cityID, "")
	return city, err
}

// requestRows — обращения ids в их порядке: статус с ленивым истечением на now; у истёкшего decided_at — его срок
// (одно правило с ExpireStaleOfPair, роспуском и подписчиком удаления аккаунта).
func requestRows(ctx context.Context, q *teamsdb.Queries, ids []uuid.UUID, now time.Time) ([]teamsdb.ReadRequestsRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.ReadRequests(ctx, teamsdb.ReadRequestsParams{Now: now, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("teams: обращения: %w", err)
	}
	byID := make(map[uuid.UUID]teamsdb.ReadRequestsRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	out := make([]teamsdb.ReadRequestsRow, 0, len(ids))
	for _, rid := range ids {
		if r, ok := byID[rid]; ok {
			if r.Status == RequestExpired && r.DecidedAt == nil {
				at := r.ExpiresAt
				r.DecidedAt = &at
			}
			out = append(out, r)
		}
	}
	return out, nil
}

// joinRequestOf — заявка для ответа: lead — адресат и fits_age (без возраста, Р27); иначе без них.
func joinRequestOf(r teamsdb.ReadRequestsRow, team Summary, lead bool, t domain.Thresholds) JoinRequest {
	jr := JoinRequest{ID: r.ID, Team: team, Message: r.Message, Status: r.Status, DeclineReason: r.DeclineReason,
		CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, DecidedAt: r.DecidedAt}
	if r.Source != nil {
		jr.Source = *r.Source
	}
	if lead {
		jr.User = &UserRef{UserID: r.UserID, Nickname: r.Nickname}
		fits := domain.FitsAge(ageOf(r.HasAge, r.AgeYears), t)
		jr.FitsAge = &fits
	}
	return jr
}

// invitationOf — приглашение для ответа: lead — адресат; иначе без него. Возраста и fits_age нет (Р47).
func invitationOf(r teamsdb.ReadRequestsRow, team Summary, lead bool) Invitation {
	inv := Invitation{ID: r.ID, Team: team, Status: r.Status, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt,
		DecidedAt: r.DecidedAt}
	if lead {
		inv.User = &UserRef{UserID: r.UserID, Nickname: r.Nickname}
	}
	return inv
}

// oneRequest — обращение reqID с карточкой команды глазами viewerID и порогами команды команды в транзакции сценария.
func (a *App) oneRequest(ctx context.Context, q *teamsdb.Queries, reqID, teamID, viewerID uuid.UUID, city TeamCity) (teamsdb.ReadRequestsRow, Summary, domain.Thresholds, error) {
	rows, err := requestRows(ctx, q, []uuid.UUID{reqID}, a.d.Clock.Now())
	if err != nil {
		return teamsdb.ReadRequestsRow{}, Summary{}, domain.Thresholds{}, err
	}
	if len(rows) == 0 {
		return teamsdb.ReadRequestsRow{}, Summary{}, domain.Thresholds{}, ErrNotFound
	}
	tr, err := readTeam(ctx, q, teamID, viewerID)
	if err != nil {
		return teamsdb.ReadRequestsRow{}, Summary{}, domain.Thresholds{}, err
	}
	return rows[0], a.summaryOf(tr, city, viewerRole(tr, viewerID)),
		domain.Thresholds{MinAge: intPtr(tr.MinAge), MaxAge: intPtr(tr.MaxAge)}, nil
}

// requestOut, invitationOut — исходы с одним обращением (Created — создано).
func (a *App) requestOut(ctx context.Context, q *teamsdb.Queries, reqID, teamID, viewerID uuid.UUID, city TeamCity,
	lead, created bool,
) (JoinOutcome, error) {
	r, team, t, err := a.oneRequest(ctx, q, reqID, teamID, viewerID, city)
	if err != nil {
		return JoinOutcome{}, err
	}
	jr := joinRequestOf(r, team, lead, t)
	return JoinOutcome{Outcome: OutcomeRequest, Created: created, Request: &jr}, nil
}

func (a *App) invitationOut(ctx context.Context, q *teamsdb.Queries, reqID, teamID, viewerID uuid.UUID, city TeamCity,
	lead, created bool,
) (JoinOutcome, error) {
	r, team, _, err := a.oneRequest(ctx, q, reqID, teamID, viewerID, city)
	if err != nil {
		return JoinOutcome{}, err
	}
	inv := invitationOf(r, team, lead)
	return JoinOutcome{Outcome: OutcomeInvitation, Created: created, Invitation: &inv}, nil
}

func memberOut(m Membership) JoinOutcome { return JoinOutcome{Outcome: OutcomeMember, Membership: &m} }
