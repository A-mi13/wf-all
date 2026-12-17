package app

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Капитанство (план teams 2): функции пакета, не методы *App — их зовут и сценарии игрока, и воркер со сверкой, у
// которых App нет (app.New требует кольцо кодов и geo; ревью плана I1).

// recomputeLocked — пересчёт статуса команды st под уже взятым её замком (R13, Р49, П9): факты капитана → брошена
// (удалён или бессрочный бан и нет других активных не скрытых членов) — archiveLocked(abandoned, team_abandoned);
// иначе причина паузы изменилась — запись статуса, version + 1 и teams.paused {pause_reason} или teams.resumed; не
// изменилась — ничего. Архивная команда не пересчитывается. Пишет колонками R5 (подписчик — роль worker). Возвращает
// итоговый статус.
func recomputeLocked(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
	now time.Time,
) (string, error) {
	if st.Status == domain.StatusArchived {
		return st.Status, nil
	}
	f, err := q.CaptainFacts(ctx, st.ID)
	if err != nil {
		return "", fmt.Errorf("teams: факты капитана: %w", err)
	}
	facts := domain.CaptainFacts{Deleted: f.Deleted, Hidden: f.Hidden, Banned: f.Banned,
		BannedForever: f.BannedForever, PermitLive: f.PermitLive, CaptainRestricted: f.CaptainRestricted, Away: f.Away}
	if domain.Abandoned(facts, int(f.OthersActive)) {
		if _, err := archiveLocked(ctx, tx, q, st.ID, st.CityID, now, ArchiveAbandoned, LeaveTeamAbandoned); err != nil {
			return "", err
		}
		return domain.StatusArchived, nil
	}
	reason := domain.PauseReason(facts)
	current := ""
	if st.PauseReason != nil {
		current = *st.PauseReason
	}
	if reason == current {
		return st.Status, nil
	}
	status, pause := domain.StatusActive, (*string)(nil)
	if reason != "" {
		status, pause = domain.StatusPaused, &reason
	}
	v, err := q.SetTeamStatus(ctx, teamsdb.SetTeamStatusParams{Status: status, PauseReason: pause, Now: now, ID: st.ID})
	if err != nil {
		return "", fmt.Errorf("teams: статус команды: %w", err)
	}
	ref := TeamRef{ID: st.ID, CityID: st.CityID, Version: v}
	ev := Resumed(ref)
	if reason != "" {
		ev = Paused(ref, reason)
	}
	if _, err := events.Publish(ctx, ev); err != nil {
		return "", err
	}
	return status, nil
}

// candidacy — факты кандидата userID в капитаны команды st (Р53) → причины domain.CaptainCandidacy; одна функция для
// передачи, подписчика, смены города и превью. Пусто — может.
func candidacy(ctx context.Context, q *teamsdb.Queries, st teamsdb.TeamStateRow, userID uuid.UUID) ([]string, error) {
	f, err := q.CandidateFacts(ctx, teamsdb.CandidateFactsParams{UserID: userID, TeamID: st.ID})
	if err != nil {
		return nil, fmt.Errorf("teams: кандидат в капитаны: %w", err)
	}
	return domain.CaptainCandidacy(domain.CandidateFacts{ActiveMember: f.ActiveMember, Hidden: f.Hidden,
		Banned: f.Banned, CaptainRestricted: f.CaptainRestricted, PermitLive: f.PermitLive,
		CaptainElsewhere: f.CaptainElsewhere}), nil
}
