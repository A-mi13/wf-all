package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/audit"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/platform/page"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Запросы «капитан пропал» в админке (спека §3.12, §7.2–§7.3, Р52; план teams 2, Task 7, R17): список (право
// teams.teams.read в скоупе), одобрение и отказ (teams.captaincy.decide). Решение — одна db.InTx: замок команды →
// право в её городе (чужой — ErrNotFound) → U5 (checkSelf) → запрос той же команды FOR UPDATE, pending (иначе
// ErrRequestClosed) → действие, события и аудит без текстов. Модератор одобряет, но капитаном не делает (Р52):
// капитан меняется только принятием передачи заявителем в api.

// PermDecideClaims — право решений по запросам «капитан пропал» (platform/perm).
const PermDecideClaims = "teams.captaincy.decide"

// Действия журнала и ключи after решений по запросам.
const (
	ActionClaimApproved = "teams.claim_approved"
	ActionClaimRejected = "teams.claim_rejected"
	auditKeyClaimID     = "claim_id"
	auditKeyTransferID  = "transfer_id"
	auditKeyReject      = "reject_reason"
)

// ErrBadRejectReason — код отказа вне TeamCaptaincyClaimRejectReason (400 validation.failed body.reason_code; CHECK
// team_captaincy_claims_reject_reason дал бы 500).
var ErrBadRejectReason = errors.New("teams: код отказа по запросу вне перечисления")

// rejectReasons — TeamCaptaincyClaimRejectReason.
var rejectReasons = []string{"captain_active", "not_eligible", "insufficient_info", "other"}

// Наборы курсора списка: открытые — (created_at, id) по возрастанию, решённые — (decided_at, id) по убыванию;
// поменял поля сортировки — поменяй имя и Kinds.
const (
	claimPendingSet = "teams.claims.pending(created_at,id)"
	claimDecidedSet = "teams.claims.decided(decided_at,id)"
)

var claimKinds = []page.Kind{page.KindTime, page.KindUUID}

// AdminClaimant — заявитель (схема AdminCaptaincyClaimant): ник и роль в команде сейчас.
type AdminClaimant struct {
	UserID   uuid.UUID
	Nickname string
	Role     domain.Role
}

// AdminClaim — запрос для модератора (схема AdminCaptaincyClaim): TeamName — название с городом (display_name),
// DecidedByLabel — подпись решившего (nil — не решён сотрудником).
type AdminClaim struct {
	ID, TeamID                uuid.UUID
	TeamName                  string
	CityID                    uuid.UUID
	Claimant                  AdminClaimant
	Basis, ReasonCode, Status string
	CreatedAt                 time.Time
	DecidedAt                 *time.Time
	DecidedByLabel            *string
}

// AdminClaimPage — страница запросов; NextCursor nil — конец.
type AdminClaimPage struct {
	Items      []AdminClaim
	NextCursor *string
}

// AdminClaimFilter — параметры listCaptaincyClaims: CityID, TeamID nil — без фильтра; Status "" — pending; Cursor —
// page v2; Limit — page.Limit.
type AdminClaimFilter struct {
	CityID, TeamID *uuid.UUID
	Status         string
	Cursor         string
	Limit          int
}

// claimRow — общая форма строк трёх запросов списка и ответа.
type claimRow = teamsdb.AdminClaimRow

func adminClaimOf(r claimRow) AdminClaim {
	return AdminClaim{ID: r.ID, TeamID: r.TeamID, TeamName: r.TeamName, CityID: r.CityID,
		Claimant: AdminClaimant{UserID: r.ClaimantID, Nickname: r.ClaimantNickname, Role: domain.Role(r.ClaimantRole)},
		Basis:    r.Basis, ReasonCode: r.ReasonCode, Status: r.Status, CreatedAt: r.CreatedAt.UTC(),
		DecidedAt: utcPtr(r.DecidedAt), DecidedByLabel: r.DecidedByLabel}
}

// ListClaims — listCaptaincyClaims (§7.3, R17): запросы команд доступных сотруднику городов; фильтр города или команды
// вне скоупа модератора — пустая страница (не ошибка). Открытые — старые первыми, решённые — новые первыми; курсор
// проверяется раньше скоупа.
func (a *Admin) ListClaims(ctx context.Context, st *auth.Staff, f AdminClaimFilter) (AdminClaimPage, error) {
	if err := staffFor(st, PermRead); err != nil {
		return AdminClaimPage{}, err
	}
	status := f.Status
	if status == "" {
		status = ClaimPending
	}
	set := claimDecidedSet
	if status == ClaimPending {
		set = claimPendingSet
	}
	limit := page.Limit(&f.Limit)
	var (
		after   bool
		afterAt time.Time
		afterID uuid.UUID
	)
	if f.Cursor != "" {
		k, err := page.DecodeKeyset(f.Cursor, set, claimKinds...)
		if err != nil {
			return AdminClaimPage{}, err
		}
		after, afterAt, afterID = true, k.Values[0].(time.Time), k.Values[1].(uuid.UUID)
	}
	out := AdminClaimPage{Items: []AdminClaim{}}
	if f.CityID != nil && st.Decide(PermRead, *f.CityID) != auth.Allow {
		return out, nil
	}
	all, cities := scope(st, PermRead)
	q := teamsdb.New(a.d.DB)
	var rows []claimRow
	if status == ClaimPending {
		rs, err := q.AdminPendingClaims(ctx, teamsdb.AdminPendingClaimsParams{AllCities: all, CityIds: cities,
			CityID: f.CityID, TeamID: f.TeamID, After: after, AfterAt: afterAt, AfterID: afterID,
			RowLimit: int64(limit + 1)})
		if err != nil {
			return AdminClaimPage{}, fmt.Errorf("teams: открытые запросы: %w", err)
		}
		for _, r := range rs {
			rows = append(rows, claimRow(r))
		}
	} else {
		rs, err := q.AdminDecidedClaims(ctx, teamsdb.AdminDecidedClaimsParams{Status: status, AllCities: all,
			CityIds: cities, CityID: f.CityID, TeamID: f.TeamID, After: after, AfterAt: afterAt, AfterID: afterID,
			RowLimit: int64(limit + 1)})
		if err != nil {
			return AdminClaimPage{}, fmt.Errorf("teams: решённые запросы: %w", err)
		}
		for _, r := range rs {
			rows = append(rows, claimRow(r))
		}
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		key := last.CreatedAt
		if status != ClaimPending && last.DecidedAt != nil {
			key = *last.DecidedAt
		}
		c := page.EncodeKeyset(page.Keyset{Set: set, Values: []any{key, last.ID}}, claimKinds...)
		out.NextCursor = &c
	}
	for _, r := range rows {
		out.Items = append(out.Items, adminClaimOf(r))
	}
	return out, nil
}

// ApproveClaim — approveCaptaincyClaim (Р52, R17): открытая передача (просроченная pending сперва — expired) —
// ErrTransferExists (и 23505 captaincy_transfers_open_key); иначе передача pending от текущего captain_id команды к
// заявителю (source claim, claim_id, выбор о нике из запроса, срок 7 дней), запрос approved с подписью сотрудника,
// teams.claim_decided {approved} и teams.transfer_started {source: claim}, аудит teams.claim_approved {claim_id,
// transfer_id, version}.
func (a *Admin) ApproveClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID) (AdminClaim, error) {
	return a.decideClaim(ctx, st, claimID, func(ctx context.Context, q *teamsdb.Queries, ts teamsdb.TeamStateRow,
		c teamsdb.TeamCaptaincyClaim, now time.Time,
	) error {
		if err := q.ExpireStaleTransfer(ctx, teamsdb.ExpireStaleTransferParams{TeamID: ts.ID, Now: now}); err != nil {
			return fmt.Errorf("teams: истечение передачи: %w", err)
		}
		open, err := q.OpenTransferExists(ctx, teamsdb.OpenTransferExistsParams{TeamID: ts.ID, Now: now})
		if err != nil {
			return fmt.Errorf("teams: открытая передача: %w", err)
		}
		if open {
			return ErrTransferExists
		}
		trID := id.New()
		if err := q.InsertClaimTransfer(ctx, teamsdb.InsertClaimTransferParams{ID: trID, TeamID: ts.ID,
			FromUserID: ts.CaptainID, ToUserID: c.ClaimantID, ClaimID: &c.ID, ExpiresAt: now.Add(domain.TransferTTL),
			ConsentVisible: c.ConsentVisible, ConsentVersion: c.ConsentVersion, ConsentLocale: c.ConsentLocale,
			Now: now}); err != nil {
			if isUnique(err, keyTransferOpen) {
				return ErrTransferExists
			}
			return fmt.Errorf("teams: передача по запросу: %w", err)
		}
		if err := q.DecideClaim(ctx, teamsdb.DecideClaimParams{Status: ClaimApproved, StaffID: &st.StaffID,
			StaffLabel: st.Label, Now: now, ID: c.ID}); err != nil {
			return fmt.Errorf("teams: одобрение запроса: %w", err)
		}
		ref := TeamRef{ID: ts.ID, CityID: ts.CityID, Version: ts.Version}
		if _, err := events.Publish(ctx, ClaimDecided(ref, c.ID, c.ClaimantID, ClaimApproved, nil)); err != nil {
			return err
		}
		if _, err := events.Publish(ctx, TransferStarted(ref, trID, ts.CaptainID, c.ClaimantID,
			TransferSourceClaim)); err != nil {
			return err
		}
		return audit.Write(ctx, entry(ctx, st, ActionClaimApproved, ts.ID, ts.CityID, nil,
			map[string]any{auditKeyClaimID: c.ID, auditKeyTransferID: trID, auditKeyVersion: ts.Version}))
	})
}

// RejectClaim — rejectCaptaincyClaim (§3.12): код из перечисления (иначе ErrBadRejectReason до транзакции) → запрос
// rejected с reject_reason и подписью, teams.claim_decided {rejected}, аудит teams.claim_rejected {claim_id,
// reject_reason}.
func (a *Admin) RejectClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID, reasonCode string) (AdminClaim, error) {
	if err := staffFor(st, PermDecideClaims); err != nil {
		return AdminClaim{}, err
	}
	if !slices.Contains(rejectReasons, reasonCode) {
		return AdminClaim{}, ErrBadRejectReason
	}
	return a.decideClaim(ctx, st, claimID, func(ctx context.Context, q *teamsdb.Queries, ts teamsdb.TeamStateRow,
		c teamsdb.TeamCaptaincyClaim, now time.Time,
	) error {
		if err := q.DecideClaim(ctx, teamsdb.DecideClaimParams{Status: ClaimRejected, RejectReason: &reasonCode,
			StaffID: &st.StaffID, StaffLabel: st.Label, Now: now, ID: c.ID}); err != nil {
			return fmt.Errorf("teams: отказ по запросу: %w", err)
		}
		if _, err := events.Publish(ctx, ClaimDecided(TeamRef{ID: ts.ID, CityID: ts.CityID, Version: ts.Version}, c.ID,
			c.ClaimantID, ClaimRejected, nil)); err != nil {
			return err
		}
		return audit.Write(ctx, entry(ctx, st, ActionClaimRejected, ts.ID, ts.CityID, nil,
			map[string]any{auditKeyClaimID: c.ID, auditKeyReject: reasonCode}))
	})
}

// decideClaim — каркас решения по запросу (R17): право decide (нет вовсе — ErrForbidden); чтение без замка — команда
// запроса (нет — ErrNotFound); одна db.InTx: замок команды → право в её городе (не Allow — ErrNotFound) → U5 →
// запрос той же команды FOR UPDATE → pending (иначе ErrRequestClosed) → fn; после коммита — запрос для ответа
// (rereadTimeout).
func (a *Admin) decideClaim(ctx context.Context, st *auth.Staff, claimID uuid.UUID,
	fn func(ctx context.Context, q *teamsdb.Queries, ts teamsdb.TeamStateRow, c teamsdb.TeamCaptaincyClaim,
		now time.Time) error,
) (AdminClaim, error) {
	if err := staffFor(st, PermDecideClaims); err != nil {
		return AdminClaim{}, err
	}
	q0 := teamsdb.New(a.d.DB)
	ref, err := q0.ClaimRef(ctx, claimID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AdminClaim{}, ErrNotFound
	}
	if err != nil {
		return AdminClaim{}, fmt.Errorf("teams: запрос «капитан пропал»: %w", err)
	}
	now := a.d.Clock.Now()
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		ts, err := lockState(ctx, q, ref.TeamID)
		if err != nil {
			return err
		}
		if st.Decide(PermDecideClaims, ts.CityID) != auth.Allow {
			return ErrNotFound
		}
		if err := a.checkSelf(ctx, tx, q, st, ref.TeamID); err != nil {
			return err
		}
		c, err := q.LockClaim(ctx, teamsdb.LockClaimParams{ID: claimID, TeamID: ref.TeamID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("teams: запрос под замком: %w", err)
		}
		if c.Status != ClaimPending {
			return ErrRequestClosed
		}
		return fn(ctx, q, ts, c, now)
	})
	if err != nil {
		return AdminClaim{}, err
	}
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), rereadTimeout)
	defer cancel()
	r, err := q0.AdminClaim(rctx, claimID)
	if err != nil {
		return AdminClaim{}, fmt.Errorf("teams: запрос после решения: %w", err)
	}
	return adminClaimOf(r), nil
}
