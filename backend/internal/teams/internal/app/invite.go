package app

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/platform/page"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Invite — приглашение по точному нику (спека §3.5, Р3, Р24, Р46, Р55). До транзакции: команда есть и город виден. Одна
// db.InTx: замок команды → капитан или вице → active (R10) → флаг (R7) → identity.ResolveNickname в этой же tx: нет
// ника или ник прежний (карантин) — ErrPlayerNotFound; игрок в бане, периоде удаления или удалён — тот же
// ErrPlayerNotFound (Р58) → уже член — ErrAlreadyMember → просроченное открытое пары — expired (R3) → открытая заявка
// игрока — принимается (joinLocked с лимитом, 200 member) → открытое приглашение — оно же (200) → отказ меньше 7 дней
// назад — ErrInviteCooldown с available_at → приглашение (invited_by, 14 дней), teams.invited. Возраст и профиль при
// создании не проверяются: ответ не должен выдавать возраст (Р46).
func (a *App) Invite(ctx context.Context, actorID, teamID uuid.UUID, nickname string) (JoinOutcome, error) {
	city, err := a.teamCity(ctx, teamID)
	if err != nil {
		return JoinOutcome{}, err
	}
	now := a.d.Clock.Now()
	var out JoinOutcome
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) && !isVice(st, actorID) {
			return ErrForbiddenRole
		}
		if !domain.CanCreateRequest(st.Status) {
			return ErrTeamNotActive
		}
		if err := flagOn(ctx, tx, st.CityID); err != nil {
			return err
		}
		uid, current, ok, err := identity.ResolveNickname(ctx, tx, nickname)
		if err != nil {
			return err
		}
		if !ok || !current {
			return ErrPlayerNotFound
		}
		hidden, err := restricted(ctx, q, uid)
		if err != nil {
			return err
		}
		if hidden {
			return ErrPlayerNotFound
		}
		member, err := isActiveMember(ctx, q, teamID, uid)
		if err != nil {
			return err
		}
		if member {
			return ErrAlreadyMember
		}
		open, ok, err := openOfPair(ctx, q, teamID, uid, now)
		if err != nil {
			return err
		}
		if ok && open.Kind == kindRequest {
			m, err := a.acceptOpen(ctx, tx, q, teamID, st, open.ID, uid, actorID, kindRequest, true, now)
			out = memberOut(m)
			return err
		}
		if ok {
			out, err = a.invitationOut(ctx, q, open.ID, teamID, actorID, city, true, false)
			return err
		}
		if err := cooldown(ctx, q, teamID, uid, kindInvite, ErrInviteCooldown, now); err != nil {
			return err
		}
		invID := id.New()
		if err := q.InsertRequest(ctx, teamsdb.InsertRequestParams{ID: invID, TeamID: teamID, UserID: uid,
			Kind: kindInvite, InvitedBy: &actorID, Now: now, ExpiresAt: now.Add(domain.InvitationTTL)}); err != nil {
			return fmt.Errorf("teams: приглашение: %w", err)
		}
		if _, err := events.Publish(ctx, Invited(TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}, invID, uid,
			actorID)); err != nil {
			return err
		}
		out, err = a.invitationOut(ctx, q, invID, teamID, actorID, city, true, true)
		return err
	})
	if err != nil {
		return JoinOutcome{}, err
	}
	return out, nil
}

// AcceptInvitation — приглашённый принимает (§3.5, §3.7, Р4). До транзакции: приглашение его (иначе ErrNotFound),
// команда видна. Одна db.InTx: замок команды → замок приглашения → уже accepted — текущее членство (повтор) → закрыто
// или просрочено — ErrRequestClosed → joinLocked (решение по открытому: active или paused, лимит) → accepted,
// teams.invitation_decided {accepted}.
func (a *App) AcceptInvitation(ctx context.Context, userID, invitationID uuid.UUID) (Membership, error) {
	ref, err := a.requestRef(ctx, invitationID, kindInvite)
	if err == nil && ref.UserID != userID {
		err = ErrNotFound
	}
	if err != nil {
		return Membership{}, err
	}
	if err := a.visibleTeam(ctx, ref.TeamID); err != nil {
		return Membership{}, err
	}
	now := a.d.Clock.Now()
	var out Membership
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, ref.TeamID)
		if err != nil {
			return err
		}
		r, err := lockRequest(ctx, q, invitationID, ref.TeamID)
		if err != nil {
			return err
		}
		if r.Status == RequestAccepted {
			out, err = membershipOf(ctx, q, st, ref.TeamID, userID)
			return err
		}
		if !isOpen(r, now) {
			return ErrRequestClosed
		}
		out, err = a.acceptOpen(ctx, tx, q, ref.TeamID, st, invitationID, userID, userID, kindInvite, false, now)
		return err
	})
	if err != nil {
		return Membership{}, err
	}
	return out, nil
}

// DeclineInvitation — приглашённый отказывает (§3.5): приглашение его (иначе ErrNotFound); замок команды → замок
// приглашения → закрыто или просрочено — ErrRequestClosed → declined, teams.invitation_decided {declined}. Повторно
// пригласить — через 7 дней.
func (a *App) DeclineInvitation(ctx context.Context, userID, invitationID uuid.UUID) (Invitation, error) {
	ref, err := a.requestRef(ctx, invitationID, kindInvite)
	if err == nil && ref.UserID != userID {
		err = ErrNotFound
	}
	if err != nil {
		return Invitation{}, err
	}
	return a.closeInvitation(ctx, ref, invitationID, userID, false, DecisionDeclined)
}

// CancelInvitation — капитан или вице отменяет открытое приглашение (§3.5): замок команды → роль → замок приглашения →
// приглашённый в бане или периоде удаления — ErrNotFound (поправка 2) → закрыто — ErrRequestClosed → cancelled.
func (a *App) CancelInvitation(ctx context.Context, actorID, invitationID uuid.UUID) (Invitation, error) {
	ref, err := a.requestRef(ctx, invitationID, kindInvite)
	if err != nil {
		return Invitation{}, err
	}
	return a.closeInvitation(ctx, ref, invitationID, actorID, true, DecisionCancelled)
}

// closeInvitation — отказ приглашённого (lead=false) или отмена капитаном и вице (lead=true) в одной db.InTx.
func (a *App) closeInvitation(ctx context.Context, ref teamsdb.RequestRefRow, invitationID, actorID uuid.UUID, lead bool,
	decision string,
) (Invitation, error) {
	city, err := a.teamCity(ctx, ref.TeamID)
	if err != nil {
		return Invitation{}, err
	}
	now := a.d.Clock.Now()
	var out Invitation
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, ref.TeamID)
		if err != nil {
			return err
		}
		if lead && !isCaptain(st, actorID) && !isVice(st, actorID) {
			return ErrForbiddenRole
		}
		r, err := lockRequest(ctx, q, invitationID, ref.TeamID)
		if err != nil {
			return err
		}
		if lead {
			hidden, err := restricted(ctx, q, r.UserID)
			if err != nil {
				return err
			}
			if hidden {
				return ErrNotFound
			}
		}
		if !isOpen(r, now) {
			return ErrRequestClosed
		}
		if err := decide(ctx, q, ref.TeamID, st, invitationID, r.UserID, actorID, kindInvite, decision, nil, now); err != nil {
			return err
		}
		o, err := a.invitationOut(ctx, q, invitationID, ref.TeamID, actorID, city, lead, false)
		if err != nil {
			return err
		}
		out = *o.Invitation
		return nil
	})
	if err != nil {
		return Invitation{}, err
	}
	return out, nil
}

// TeamInvitations — приглашения команды капитану и вице (§3.5, R3): адресат в бане или периоде удаления не виден,
// просроченное открытое — expired; без fits_age (Р47).
func (a *App) TeamInvitations(ctx context.Context, actorID, teamID uuid.UUID, status, cursor string,
	limit int,
) (InvitationPage, error) {
	rows, team, _, next, err := a.teamPage(ctx, actorID, teamID, kindInvite, status, cursor, limit)
	if err != nil {
		return InvitationPage{}, err
	}
	out := InvitationPage{Items: make([]Invitation, 0, len(rows)), NextCursor: next}
	for _, r := range rows {
		out.Items = append(out.Items, invitationOf(r, team, true))
	}
	return out, nil
}

// MyInvitations — приглашения игроку (§3.5, R3), новые первыми; без адресата.
func (a *App) MyInvitations(ctx context.Context, userID uuid.UUID, status, cursor string, limit int) (InvitationPage, error) {
	rows, teams, next, err := a.myPage(ctx, userID, kindInvite, status, cursor, limit)
	if err != nil {
		return InvitationPage{}, err
	}
	out := InvitationPage{Items: make([]Invitation, 0, len(rows)), NextCursor: next}
	for _, r := range rows {
		if t, ok := teams[r.TeamID]; ok {
			out.Items = append(out.Items, invitationOf(r, t.summary, false))
		}
	}
	return out, nil
}

// teamPage — страница обращений команды вида kind капитану и вице: команда есть и город виден (ErrNotFound), смотрящий —
// капитан или вице (ErrForbiddenRole); карточка команды и пороги — для fits_age.
func (a *App) teamPage(ctx context.Context, actorID, teamID uuid.UUID, kind, status, cursor string, limit int) (
	[]teamsdb.ReadRequestsRow, Summary, domain.Thresholds, *string, error,
) {
	city, err := a.teamCity(ctx, teamID)
	if err != nil {
		return nil, Summary{}, domain.Thresholds{}, nil, err
	}
	q := teamsdb.New(a.d.DB)
	tr, err := readTeam(ctx, q, teamID, actorID)
	if err != nil {
		return nil, Summary{}, domain.Thresholds{}, nil, err
	}
	role := viewerRole(tr, actorID)
	if !isLead(role) {
		return nil, Summary{}, domain.Thresholds{}, nil, ErrForbiddenRole
	}
	n := page.Limit(&limit)
	now := a.d.Clock.Now()
	params := teamsdb.TeamRequestPageParams{TeamID: teamID, Kind: kind, Status: statusArg(status), Now: now,
		RowLimit: int64(n + 1)}
	if cursor != "" {
		c, err := page.Decode(cursor)
		if err != nil {
			return nil, Summary{}, domain.Thresholds{}, nil, err
		}
		params.After, params.AfterAt, params.AfterID = true, c.CreatedAt, c.ID
	}
	ids, err := q.TeamRequestPage(ctx, params)
	if err != nil {
		return nil, Summary{}, domain.Thresholds{}, nil, fmt.Errorf("teams: обращения команды: %w", err)
	}
	var next *string
	if len(ids) > n {
		ids = ids[:n]
		c := page.Encode(page.Cursor{CreatedAt: ids[n-1].CreatedAt, ID: ids[n-1].ID})
		next = &c
	}
	idList := make([]uuid.UUID, 0, len(ids))
	for _, r := range ids {
		idList = append(idList, r.ID)
	}
	rows, err := requestRows(ctx, q, idList, now)
	if err != nil {
		return nil, Summary{}, domain.Thresholds{}, nil, err
	}
	return rows, a.summaryOf(tr, city, role), domain.Thresholds{MinAge: intPtr(tr.MinAge), MaxAge: intPtr(tr.MaxAge)},
		next, nil
}

// myTeam — карточка команды обращения игроку.
type myTeam struct{ summary Summary }

// myPage — страница обращений игрока вида kind с карточками команд (команда в невидимом городе не входит).
func (a *App) myPage(ctx context.Context, userID uuid.UUID, kind, status, cursor string, limit int) (
	[]teamsdb.ReadRequestsRow, map[uuid.UUID]myTeam, *string, error,
) {
	n := page.Limit(&limit)
	now := a.d.Clock.Now()
	params := teamsdb.MyRequestPageParams{UserID: userID, Kind: kind, Status: statusArg(status), Now: now,
		RowLimit: int64(n + 1)}
	if cursor != "" {
		c, err := page.Decode(cursor)
		if err != nil {
			return nil, nil, nil, err
		}
		params.After, params.AfterAt, params.AfterID = true, c.CreatedAt, c.ID
	}
	q := teamsdb.New(a.d.DB)
	ids, err := q.MyRequestPage(ctx, params)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("teams: мои обращения: %w", err)
	}
	var next *string
	if len(ids) > n {
		ids = ids[:n]
		c := page.Encode(page.Cursor{CreatedAt: ids[n-1].CreatedAt, ID: ids[n-1].ID})
		next = &c
	}
	idList := make([]uuid.UUID, 0, len(ids))
	for _, r := range ids {
		idList = append(idList, r.ID)
	}
	rows, err := requestRows(ctx, q, idList, now)
	if err != nil {
		return nil, nil, nil, err
	}
	var teamIDs []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for _, r := range rows {
		if !seen[r.TeamID] {
			seen[r.TeamID] = true
			teamIDs = append(teamIDs, r.TeamID)
		}
	}
	teams := make(map[uuid.UUID]myTeam, len(teamIDs))
	if len(teamIDs) == 0 {
		return rows, teams, next, nil
	}
	trs, err := q.ReadTeams(ctx, teamsdb.ReadTeamsParams{ViewerID: userID, Ids: teamIDs})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("teams: команды обращений: %w", err)
	}
	cities := map[uuid.UUID]TeamCity{}
	for _, tr := range trs {
		city, ok, err := a.cachedCity(ctx, cities, tr.CityID, "")
		if err != nil {
			return nil, nil, nil, err
		}
		if ok {
			teams[tr.ID] = myTeam{summary: a.summaryOf(tr, city, viewerRole(tr, userID))}
		}
	}
	return rows, teams, next, nil
}

// statusArg — фильтр статуса списка: "" — все.
func statusArg(status string) *string {
	if status == "" {
		return nil
	}
	return &status
}
