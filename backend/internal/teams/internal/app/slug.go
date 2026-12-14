package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// slugAttempts — предел кандидатов slug (base, base-2 … base-50): больше — сбой, а не бесконечный цикл (R8).
const slugAttempts = 50

// claimSlug — slug команды teamID (Р18, Р57, R8): кандидаты domain.SlugCandidates(SlugBase(…)) по очереди занимаются
// строкой team_slug_history (INSERT … ON CONFLICT DO NOTHING RETURNING; пусто — занят, следующий). Кандидат уже в
// истории этой же команды (переименование назад) — он и есть. Вызывать до записи teams с этим slug: история держит все
// slug, поэтому teams_slug_key тогда не конфликтует (FK истории отложен до COMMIT; ревью плана m1).
func claimSlug(ctx context.Context, q *teamsdb.Queries, teamID uuid.UUID, citySlug, name string,
	now time.Time,
) (string, error) {
	n := 0
	for cand := range domain.SlugCandidates(domain.SlugBase(citySlug, name, teamID)) {
		if n++; n > slugAttempts {
			break
		}
		slug, err := q.ClaimSlug(ctx, teamsdb.ClaimSlugParams{Slug: cand, TeamID: teamID, Now: now})
		if err == nil {
			return slug, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return "", fmt.Errorf("teams: slug: %w", err)
		}
		owner, err := q.SlugOwner(ctx, cand)
		if err != nil {
			return "", fmt.Errorf("teams: владелец slug: %w", err)
		}
		if owner == teamID {
			return cand, nil
		}
	}
	return "", fmt.Errorf("teams: свободного slug нет за %d попыток", slugAttempts)
}
