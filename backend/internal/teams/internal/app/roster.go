package app

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Members — состав команды по роли смотрящего (схема TeamMembers, R21): капитан (как в карточке), видимые члены по
// нику и число непоказанных (без людей в периоде удаления — их не видно и не считают, Р48).
type Members struct {
	Captain     MemberView
	Members     []MemberView
	HiddenCount int
}

// Members — состав (спека §3.8, R21, Р48): посторонний — капитан по R6/Р45 и члены с players_read_profiles.is_public
// (ник, роль, id), прочие — HiddenCount; член — все (ник, роль, id); капитан и вице — плюс позиция, номер, дата
// вступления. Период удаления — нигде, в HiddenCount не входит. Распущенная — пустой состав (капитан — как в карточке).
// Нет команды или её город не виден — ErrNotFound. Без транзакции: строки читаются одним снимком на запрос, гонка с правкой безвредна.
func (a *App) Members(ctx context.Context, viewerID, teamID uuid.UUID) (Members, error) {
	q := teamsdb.New(a.d.DB)
	row, err := readTeam(ctx, q, teamID, viewerID)
	if err != nil {
		return Members{}, err
	}
	if err := a.cityVisible(ctx, row.CityID); err != nil {
		return Members{}, err
	}
	role := viewerRole(row, viewerID)
	out := Members{Captain: a.captainView(row, viewerID, role), Members: []MemberView{}}
	if row.Status == domain.StatusArchived {
		return out, nil
	}
	rows, err := q.RosterMembers(ctx, teamsdb.RosterMembersParams{TeamID: teamID, CaptainID: row.CaptainID})
	if err != nil {
		return Members{}, fmt.Errorf("teams: состав: %w", err)
	}
	for _, r := range rows {
		if role == nil && !r.IsPublic {
			out.HiddenCount++
			continue
		}
		out.Members = append(out.Members, memberView(r, row.ViceCaptainID, isLead(role)))
	}
	return out, nil
}

// memberView — строка видимого члена: id, ник, роль (vice — по teams.vice_captain_id); details — позиция, номер, дата.
func memberView(r teamsdb.RosterMembersRow, viceID *uuid.UUID, details bool) MemberView {
	uid, nick := r.UserID, r.Nickname
	v := MemberView{UserID: &uid, Nickname: &nick, Role: domain.RoleMember}
	if viceID != nil && *viceID == r.UserID {
		v.Role = domain.RoleVice
	}
	if details {
		v.Details = true
		if r.Position != "" {
			p := r.Position
			v.Position = &p
		}
		v.ShirtNumber = intPtr(r.ShirtNumber)
		joined := r.JoinedAt
		v.JoinedAt = &joined
	}
	return v
}
