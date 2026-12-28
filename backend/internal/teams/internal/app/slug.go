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
	base := domain.SlugBase(citySlug, name, teamID)
	n := 0
	for cand := range domain.SlugCandidates(base) {
		if n++; n > slugAttempts {
			break
		}
		slug, ok, err := tryClaimSlug(ctx, q, teamID, cand, now)
		if err != nil || ok {
			return slug, err
		}
	}
	// F4 плана 2: кандидаты исчерпаны — запасной <base>-<6 знаков base36 из id>; занят и он — ошибка
	slug, ok, err := tryClaimSlug(ctx, q, teamID, domain.SlugFallback(base, teamID), now)
	if err != nil || ok {
		return slug, err
	}
	return "", fmt.Errorf("teams: свободного slug нет за %d попыток и запасного", slugAttempts)
}

// tryClaimSlug — занять кандидата строкой истории; занят этой же командой (переименование назад) — он и есть; занят
// другой — ok=false.
func tryClaimSlug(ctx context.Context, q *teamsdb.Queries, teamID uuid.UUID, cand string, now time.Time) (string,
	bool, error,
) {
	slug, err := q.ClaimSlug(ctx, teamsdb.ClaimSlugParams{Slug: cand, TeamID: teamID, Now: now})
	if err == nil {
		return slug, true, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", false, fmt.Errorf("teams: slug: %w", err)
	}
	owner, err := q.SlugOwner(ctx, cand)
	if err != nil {
		return "", false, fmt.Errorf("teams: владелец slug: %w", err)
	}
	if owner != teamID {
		return "", false, nil
	}
	return cand, true, nil
}
