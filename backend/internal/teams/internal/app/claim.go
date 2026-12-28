package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// ErrClaimExists — открытый запрос «капитан пропал» у команды уже есть (409 teams.claim_exists, R16).
var ErrClaimExists = errors.New("teams: открытый запрос «капитан пропал» уже есть")

// keyClaimOpen — одна открытая на команду (0034): 23505 — гонка, а не сбой.
const keyClaimOpen = "team_captaincy_claims_open_key"

// claimReasons — TeamCaptaincyClaimReason (CHECK team_captaincy_claims_reason_code).
var claimReasons = []string{"captain_unreachable", "team_stalled", "other"}

// ClaimNotAllowedError — основания «пропал» нет (409 teams.claim_not_allowed): AvailableAt — начало суток UTC, с
// которого запрос разрешён (Р59: точнее суток наружу не уходит — ни в ответ, ни в журнал).
type ClaimNotAllowedError struct{ AvailableAt time.Time }

func (e *ClaimNotAllowedError) Error() string {
	return "teams: основания «капитан пропал» нет"
}

// ClaimInput — тело claimTeamCaptaincy: код причины (TeamCaptaincyClaimReason) и выбор о показе ника (nil — не
// прислан).
type ClaimInput struct {
	ReasonCode string
	Visibility *VisibilityInput
}

// Claim — запрос «капитан пропал» (спека §3.12, Р35, Р59, R8, R16). До транзакции: причина из перечисления (иначе
// 422 body.reason_code enum), команда есть и её город виден (иначе ErrNotFound). Одна db.InTx: замок команды →
// archived — ErrNotFound (у распущенной запросов нет) → роль (claimantRole): не та — ErrForbiddenRole → основание
// domain.ClaimBasis (пауза без капитана — team_paused; иначе день активности капитана из identity_read_last_active,
// нет строки — удалён, день нулевой) → нет — ClaimNotAllowedError с началом суток → открытый запрос есть —
// ErrClaimExists (и 23505) → выбор о нике (checkVisibility, как у createTeam; хранится в запросе, язык — страны
// города) → pending и teams.captaincy_claimed {claim_id, claimant_id, basis}.
func (a *App) Claim(ctx context.Context, userID, teamID uuid.UUID, in ClaimInput, locale string) (Claim, error) {
	if !slices.Contains(claimReasons, in.ReasonCode) {
		return Claim{}, &domain.FieldError{Field: fieldReasonCode, Rule: domain.RuleEnum}
	}
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, teamID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Claim{}, ErrNotFound
	}
	if err != nil {
		return Claim{}, fmt.Errorf("teams: город команды: %w", err)
	}
	cd, _, err := a.cityOrNotFound(ctx, cityID, locale)
	if err != nil {
		return Claim{}, err
	}
	now := a.d.Clock.Now()
	var out Claim
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if st.Status == domain.StatusArchived {
			return ErrNotFound
		}
		if err := claimantRole(ctx, q, st, userID); err != nil {
			return err
		}
		basis, err := claimBasis(ctx, q, st, now)
		if err != nil {
			return err
		}
		if _, err := q.OpenClaimOfTeam(ctx, teamID); err == nil {
			return ErrClaimExists
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("teams: открытый запрос: %w", err)
		}
		user, err := q.UserFacts(ctx, userID)
		if err != nil {
			return fmt.Errorf("teams: заявитель: %w", err)
		}
		// выбор в запросе необязателен (контракт): не дан — его спросит принятие передачи (R8)
		write := false
		if in.Visibility != nil {
			if write, err = a.checkVisibility(user.Adult, in.Visibility, fieldCaptainVisibility,
				fieldCaptainVisibility); err != nil {
				return err
			}
		}
		params := teamsdb.InsertClaimParams{ID: id.New(), TeamID: teamID, ClaimantID: userID, Basis: basis,
			ReasonCode: in.ReasonCode, Now: now}
		if write {
			loc := consentLocale(locale, cd.DefaultLocale)
			params.ConsentVisible, params.ConsentVersion, params.ConsentLocale = &in.Visibility.Visible,
				&in.Visibility.TextVersion, &loc
		}
		if err := q.InsertClaim(ctx, params); err != nil {
			if isUnique(err, keyClaimOpen) {
				return ErrClaimExists
			}
			return fmt.Errorf("teams: запрос «капитан пропал»: %w", err)
		}
		ref := TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}
		if _, err := events.Publish(ctx, CaptaincyClaimed(ref, params.ID, userID, basis)); err != nil {
			return err
		}
		out, err = readClaim(ctx, q, params.ID)
		return err
	})
	if err != nil {
		return Claim{}, err
	}
	return out, nil
}

// claimantRole — кто может просить (R16): не капитан; активный не скрытый член; вице есть — только он; вице отсутствует
// (viceAbsent) — любой такой член, кроме самого вице.
func claimantRole(ctx context.Context, q *teamsdb.Queries, st teamsdb.TeamStateRow, userID uuid.UUID) error {
	if isCaptain(st, userID) {
		return ErrForbiddenRole
	}
	member, err := q.IsActiveVisibleMember(ctx, teamsdb.IsActiveVisibleMemberParams{TeamID: st.ID, UserID: userID})
	if err != nil {
		return fmt.Errorf("teams: членство: %w", err)
	}
	if !member {
		return ErrForbiddenRole
	}
	if st.ViceCaptainID == nil {
		return nil
	}
	absent, err := viceAbsent(ctx, q, st.ID, *st.ViceCaptainID)
	if err != nil {
		return err
	}
	if isVice(st, userID) == absent {
		return ErrForbiddenRole
	}
	return nil
}

// viceAbsent — вице скрыт (период удаления, удалён) или в живом бане login: команда считается оставшейся без вице
// (R16). Бан — по правилу CaptainFacts (R13), не users.status: restricted здесь не подходит, он держит вице
// забаненным и после истечения срока.
func viceAbsent(ctx context.Context, q *teamsdb.Queries, teamID, viceID uuid.UUID) (bool, error) {
	f, err := q.CandidateFacts(ctx, teamsdb.CandidateFactsParams{UserID: viceID, TeamID: teamID})
	if err != nil {
		return false, fmt.Errorf("teams: факты вице: %w", err)
	}
	return f.Hidden || f.Banned, nil
}

// claimBasis — основание запроса (domain.ClaimBasis, Р59): день активности читается, только если пауза не даёт
// основания сама; нет строки в identity_read_last_active (капитан удалён, пересчёт ещё не дошёл) — нулевой день.
// Нельзя — ClaimNotAllowedError с началом суток (день активности дальше не уходит).
func claimBasis(ctx context.Context, q *teamsdb.Queries, st teamsdb.TeamStateRow, now time.Time) (string, error) {
	pause := ""
	if st.PauseReason != nil {
		pause = *st.PauseReason
	}
	if b, _ := domain.ClaimBasis(pause, time.Time{}, time.Time{}); b == domain.ClaimBasisTeamPaused {
		return b, nil
	}
	var last time.Time
	d, err := q.CaptainLastActive(ctx, st.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return "", fmt.Errorf("teams: активность капитана: %w", err)
	case d.Valid:
		last = d.Time
	}
	basis, at := domain.ClaimBasis(pause, last, now)
	if basis == "" {
		return "", &ClaimNotAllowedError{AvailableAt: at}
	}
	return basis, nil
}

func readClaim(ctx context.Context, q *teamsdb.Queries, claimID uuid.UUID) (Claim, error) {
	r, err := q.ReadClaim(ctx, claimID)
	if err != nil {
		return Claim{}, fmt.Errorf("teams: запрос «капитан пропал»: %w", err)
	}
	return Claim{ID: r.ID, TeamID: r.TeamID, Basis: r.Basis, ReasonCode: r.ReasonCode, Status: r.Status,
		CreatedAt: r.CreatedAt.UTC(), DecidedAt: utcPtr(r.DecidedAt)}, nil
}

// WithdrawClaim — заявитель отзывает свой открытый запрос (withdrawTeamCaptaincyClaim): чтение без замка — команда
// и заявитель (нет или чужой — ErrNotFound; заявитель у запроса не меняется), команда видна → одна db.InTx: замок
// команды → запрос той же команды FOR UPDATE → pending (иначе ErrRequestClosed) → withdrawn без close_reason,
// teams.claim_decided.
func (a *App) WithdrawClaim(ctx context.Context, userID, claimID uuid.UUID) (Claim, error) {
	ref, err := teamsdb.New(a.d.DB).ClaimRef(ctx, claimID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && ref.ClaimantID != userID {
		return Claim{}, ErrNotFound
	}
	if err != nil {
		return Claim{}, fmt.Errorf("teams: запрос «капитан пропал»: %w", err)
	}
	if err := a.visibleTeam(ctx, ref.TeamID); err != nil {
		return Claim{}, err
	}
	now := a.d.Clock.Now()
	var out Claim
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, c, err := lockClaim(ctx, q, ref.TeamID, claimID)
		if err != nil {
			return err
		}
		if c.Status != ClaimPending {
			return ErrRequestClosed
		}
		if err := q.WithdrawOwnClaim(ctx, teamsdb.WithdrawOwnClaimParams{Now: now, ID: claimID}); err != nil {
			return fmt.Errorf("teams: отзыв запроса: %w", err)
		}
		if _, err := events.Publish(ctx, ClaimDecided(TeamRef{ID: st.ID, CityID: st.CityID, Version: st.Version},
			claimID, c.ClaimantID, ClaimWithdrawn, nil)); err != nil {
			return err
		}
		out, err = readClaim(ctx, q, claimID)
		return err
	})
	if err != nil {
		return Claim{}, err
	}
	return out, nil
}

// lockClaim — замок команды, затем запроса той же команды (нет — ErrNotFound): порядок §3.16.
func lockClaim(ctx context.Context, q *teamsdb.Queries, teamID, claimID uuid.UUID) (teamsdb.TeamStateRow,
	teamsdb.TeamCaptaincyClaim, error,
) {
	st, err := lockState(ctx, q, teamID)
	if err != nil {
		return st, teamsdb.TeamCaptaincyClaim{}, err
	}
	c, err := q.LockClaim(ctx, teamsdb.LockClaimParams{ID: claimID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return st, c, ErrNotFound
	}
	if err != nil {
		return st, c, fmt.Errorf("teams: запрос под замком: %w", err)
	}
	return st, c, nil
}
