package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/identity/intx"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Сигнальные ошибки передачи капитанства (план teams 2, R9, R10); корень переводит их в коды контракта.
var (
	ErrTransferExists = errors.New("teams: открытая передача капитанства уже есть")
	ErrTransferClosed = errors.New("teams: передача капитанства закрыта")
	// errCaptainElsewhere — 23505 teams_one_per_captain_per_city при завершении: принимающий между проверкой и записью
	// стал капитаном другой команды города (R10, отказ 2 ревью плана)
	errCaptainElsewhere = errors.New("teams: принимающий уже капитан неархивной команды города")
)

// HandoverIneligibleError — стать капитаном нельзя (409 teams.handover_ineligible, R10): Reasons — значения
// CaptainIneligibility identity, AvailableAt — конец паузы после отказа (nil — нет).
type HandoverIneligibleError struct {
	Reasons     []string
	AvailableAt *time.Time
}

func (e *HandoverIneligibleError) Error() string {
	return fmt.Sprintf("teams: стать капитаном нельзя: %v", e.Reasons)
}

// Ограничения схемы, нарушение которых — гонка, а не сбой (R6, R10).
const (
	keyOnePerCaptain       = "teams_one_per_captain_per_city"
	keyTransferOpen        = "captaincy_transfers_open_key"
	keyTransferApplication = "captaincy_transfers_application_idx"
	fieldToUserID          = "to_user_id"
)

// Transfer — передача капитанства (схема CaptaincyTransfer): статус — с ленивым истечением pending.
type Transfer struct {
	ID, TeamID, FromUserID, ToUserID uuid.UUID
	Status                           string
	FailureCode                      *string
	ExpiresAt                        *time.Time
	CreatedAt                        time.Time
	DecidedAt                        *time.Time
}

// Claim — запрос «капитан пропал» (схема TeamCaptaincyClaim); сценарии запроса — Task 7.
type Claim struct {
	ID, TeamID                uuid.UUID
	Basis, ReasonCode, Status string
	CreatedAt                 time.Time
	DecidedAt                 *time.Time
}

// Captaincy — открытые передача и запрос команды (схема TeamCaptaincy; nil — нет).
type Captaincy struct {
	Transfer *Transfer
	Claim    *Claim
}

// transferOf — строка передачи в форме ответа: pending с вышедшим сроком — expired, decided_at — срок (R3 плана 1).
func transferOf(r teamsdb.CaptaincyTransfer, now time.Time) Transfer {
	t := Transfer{ID: r.ID, TeamID: r.TeamID, FromUserID: r.FromUserID, ToUserID: r.ToUserID, Status: string(r.Status),
		FailureCode: r.FailureCode, ExpiresAt: utcPtr(r.ExpiresAt), CreatedAt: r.CreatedAt.UTC(),
		DecidedAt: utcPtr(r.DecidedAt)}
	if t.Status == TransferPending && r.ExpiresAt != nil && !r.ExpiresAt.After(now) {
		t.Status, t.DecidedAt, t.ExpiresAt = TransferExpired, utcPtr(r.ExpiresAt), nil
	}
	return t
}

// pendingLive — передача ждёт принимающего: pending и срок не вышел (R9).
func pendingLive(r teamsdb.CaptaincyTransfer, now time.Time) bool {
	return string(r.Status) == TransferPending && r.ExpiresAt != nil && r.ExpiresAt.After(now)
}

// StartTransfer — капитан предлагает капитанство (спека §3.10, Р33, R9). До транзакции: себе — 422
// body.to_user_id conflict; команда видна. Одна db.InTx: замок команды → только капитан (ErrForbiddenRole) → не
// archived (пауза можно: так капитан выходит из неё) → принимающий — активный не скрытый член (иначе ErrNotFound) →
// просроченная открытая — expired → открытая есть — ErrTransferExists (и 23505 captaincy_transfers_open_key) → pending
// на 7 дней, teams.transfer_started {source: captain}.
func (a *App) StartTransfer(ctx context.Context, actorID, teamID, toUserID uuid.UUID) (Transfer, error) {
	if toUserID == actorID {
		return Transfer{}, &domain.FieldError{Field: fieldToUserID, Rule: domain.RuleConflict}
	}
	if err := a.visibleTeam(ctx, teamID); err != nil {
		return Transfer{}, err
	}
	now := a.d.Clock.Now()
	var out Transfer
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if !isCaptain(st, actorID) {
			return ErrForbiddenRole
		}
		if st.Status == domain.StatusArchived {
			return ErrTeamNotActive
		}
		if err := visibleMember(ctx, q, teamID, toUserID); err != nil {
			return err
		}
		if err := q.ExpireStaleTransfer(ctx, teamsdb.ExpireStaleTransferParams{TeamID: teamID, Now: now}); err != nil {
			return fmt.Errorf("teams: истечение передачи: %w", err)
		}
		open, err := q.OpenTransferExists(ctx, teamsdb.OpenTransferExistsParams{TeamID: teamID, Now: now})
		if err != nil {
			return fmt.Errorf("teams: открытая передача: %w", err)
		}
		if open {
			return ErrTransferExists
		}
		trID := id.New()
		if err := q.InsertTransfer(ctx, teamsdb.InsertTransferParams{ID: trID, TeamID: teamID, FromUserID: actorID,
			ToUserID: toUserID, ExpiresAt: now.Add(domain.TransferTTL), Now: now}); err != nil {
			if isUnique(err, keyTransferOpen) {
				return ErrTransferExists
			}
			return fmt.Errorf("teams: передача: %w", err)
		}
		ref := TeamRef{ID: teamID, CityID: st.CityID, Version: st.Version}
		if _, err := events.Publish(ctx, TransferStarted(ref, trID, actorID, toUserID, TransferSourceCaptain)); err != nil {
			return err
		}
		out, err = readTransfer(ctx, q, trID, now)
		return err
	})
	if err != nil {
		return Transfer{}, err
	}
	return out, nil
}

// CancelTransfer — капитан отменяет открытую передачу (R9): pending (непросроченная) или awaiting_permit — cancelled;
// у awaiting_permit пометка заявки снимается (intx.ClearHandoverInTx, R3). Не капитан: член — ErrForbiddenRole,
// посторонний — ErrNotFound; закрыта — ErrTransferClosed.
func (a *App) CancelTransfer(ctx context.Context, actorID, transferID uuid.UUID) (Transfer, error) {
	return a.decideTransfer(ctx, transferID, func(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries,
		st teamsdb.TeamStateRow, tr teamsdb.CaptaincyTransfer, now time.Time,
	) error {
		if !isCaptain(st, actorID) {
			member, err := isActiveMember(ctx, q, st.ID, actorID)
			if err != nil {
				return err
			}
			if member {
				return ErrForbiddenRole
			}
			return ErrNotFound
		}
		if !pendingLive(tr, now) && string(tr.Status) != TransferAwaiting {
			return ErrTransferClosed
		}
		return closeTransfer(ctx, tx, q, st, tr, TransferCancelled, now)
	})
}

// DeclineTransfer — принимающий отказывается (R9): только pending непросроченная, иначе ErrTransferClosed; чужая —
// ErrNotFound.
func (a *App) DeclineTransfer(ctx context.Context, userID, transferID uuid.UUID) (Transfer, error) {
	return a.decideTransfer(ctx, transferID, func(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries,
		st teamsdb.TeamStateRow, tr teamsdb.CaptaincyTransfer, now time.Time,
	) error {
		if tr.ToUserID != userID {
			return ErrNotFound
		}
		if !pendingLive(tr, now) {
			return ErrTransferClosed
		}
		return closeTransfer(ctx, tx, q, st, tr, TransferDeclined, now)
	})
}

// decideTransfer — общая часть сценариев по id передачи (правило замков плана 1): чтение без замка — команда (нет —
// ErrNotFound), команда видна → одна db.InTx: замок команды → передача той же команды FOR UPDATE → fn → передача после
// решения.
func (a *App) decideTransfer(ctx context.Context, transferID uuid.UUID,
	fn func(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow, tr teamsdb.CaptaincyTransfer,
		now time.Time) error,
) (Transfer, error) {
	ref, err := teamsdb.New(a.d.DB).TransferRef(ctx, transferID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, ErrNotFound
	}
	if err != nil {
		return Transfer{}, fmt.Errorf("teams: передача: %w", err)
	}
	if err := a.visibleTeam(ctx, ref.TeamID); err != nil {
		return Transfer{}, err
	}
	now := a.d.Clock.Now()
	var out Transfer
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, tr, err := lockTransfer(ctx, q, ref.TeamID, transferID)
		if err != nil {
			return err
		}
		if err := fn(ctx, tx, q, st, tr, now); err != nil {
			return err
		}
		out, err = readTransfer(ctx, q, transferID, now)
		return err
	})
	if err != nil {
		return Transfer{}, err
	}
	return out, nil
}

// lockTransfer — замок команды, затем передачи той же команды (нет — ErrNotFound).
func lockTransfer(ctx context.Context, q *teamsdb.Queries, teamID, transferID uuid.UUID) (teamsdb.TeamStateRow,
	teamsdb.CaptaincyTransfer, error,
) {
	st, err := lockState(ctx, q, teamID)
	if err != nil {
		return st, teamsdb.CaptaincyTransfer{}, err
	}
	tr, err := q.LockTransfer(ctx, teamsdb.LockTransferParams{ID: transferID, TeamID: teamID})
	if errors.Is(err, pgx.ErrNoRows) {
		return st, tr, ErrNotFound
	}
	if err != nil {
		return st, tr, fmt.Errorf("teams: передача под замком: %w", err)
	}
	return st, tr, nil
}

func readTransfer(ctx context.Context, q *teamsdb.Queries, transferID uuid.UUID, now time.Time) (Transfer, error) {
	r, err := q.ReadTransfer(ctx, transferID)
	if err != nil {
		return Transfer{}, fmt.Errorf("teams: передача: %w", err)
	}
	return transferOf(r, now), nil
}

// closeTransfer — открытая передача закрыта статусом status (declined, cancelled; просроченная pending — expired):
// awaiting_permit — снять пометку заявки (intx.ClearHandoverInTx, R3) → teams.transfer_decided.
func closeTransfer(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
	tr teamsdb.CaptaincyTransfer, status string, now time.Time,
) error {
	got, err := q.CloseTransfer(ctx, teamsdb.CloseTransferParams{Status: status, Now: now, ID: tr.ID})
	if err != nil {
		return fmt.Errorf("teams: закрытие передачи: %w", err)
	}
	if string(tr.Status) == TransferAwaiting && tr.ApplicationID != nil {
		if err := intx.ClearHandoverInTx(ctx, tx, *tr.ApplicationID, tr.ID, now); err != nil {
			return fmt.Errorf("teams: пометка заявки: %w", err)
		}
	}
	_, err = events.Publish(ctx, TransferDecided(TeamRef{ID: st.ID, CityID: st.CityID, Version: st.Version}, tr.ID,
		got, nil))
	return err
}

// AcceptTransfer — принимающий подтверждает передачу (спека §3.10, Р42, Р53, Р54, R8, R10). До транзакции: передача
// есть и она ему (иначе ErrNotFound), команда видна, город (язык строки журнала). Одна db.InTx: замок команды →
// передача FOR UPDATE → pending непросроченная (иначе ErrTransferClosed) → выбор о нике (checkVisibility, как у
// createTeam; пишется в передачу) → candidacy: not_member — ErrTransferClosed (R12), banned/restricted/
// captain_elsewhere_in_city — HandoverIneligibleError; только no_permit — другая awaiting_permit того же города
// (R4) — captain_elsewhere_in_city, иначе SubmitHandoverApplicationInTx (город команды): успех — awaiting_permit;
// допуск появился (ErrAlreadyPermitted) — снова candidacy и завершение; отказ identity — его причины; нет причин —
// completeTransferLocked (23505 одного капитана в городе — captain_elsewhere_in_city).
func (a *App) AcceptTransfer(ctx context.Context, userID, transferID uuid.UUID, vis *VisibilityInput,
	locale string,
) (Transfer, error) {
	ref, err := teamsdb.New(a.d.DB).TransferRef(ctx, transferID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && ref.ToUserID != userID {
		return Transfer{}, ErrNotFound
	}
	if err != nil {
		return Transfer{}, fmt.Errorf("teams: передача: %w", err)
	}
	cityID, err := teamsdb.New(a.d.DB).TeamCity(ctx, ref.TeamID)
	if err != nil {
		return Transfer{}, fmt.Errorf("teams: город команды: %w", err)
	}
	cd, _, err := a.cityOrNotFound(ctx, cityID, locale)
	if err != nil {
		return Transfer{}, err
	}
	now := a.d.Clock.Now()
	var out Transfer
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := teamsdb.New(tx)
		st, tr, err := lockTransfer(ctx, q, ref.TeamID, transferID)
		if err != nil {
			return err
		}
		if tr.ToUserID != userID {
			return ErrNotFound
		}
		if !pendingLive(tr, now) {
			return ErrTransferClosed
		}
		user, err := q.UserFacts(ctx, userID)
		if err != nil {
			return fmt.Errorf("teams: принимающий: %w", err)
		}
		// без тела — выбор, скопированный в передачу из запроса «пропал» (R8): проверяется теми же правилами
		// (устаревший visible: true — consent_outdated) и не переписывается
		in := vis
		if in == nil && tr.ConsentVisible != nil && tr.ConsentVersion != nil {
			in = &VisibilityInput{Visible: *tr.ConsentVisible, TextVersion: *tr.ConsentVersion}
		}
		write, err := a.checkVisibility(user.Adult, in, fieldCaptainVisibility, fieldCaptainVisibility)
		if err != nil {
			return err
		}
		if write && vis != nil {
			loc := consentLocale(locale, cd.DefaultLocale)
			if err := q.SetTransferConsent(ctx, teamsdb.SetTransferConsentParams{Visible: &vis.Visible,
				Version: vis.TextVersion, Locale: loc, ID: tr.ID}); err != nil {
				return fmt.Errorf("teams: выбор о нике в передаче: %w", err)
			}
			tr.ConsentVisible, tr.ConsentVersion, tr.ConsentLocale = &vis.Visible, &vis.TextVersion, &loc
		}
		if err := a.acceptLocked(ctx, tx, q, st, tr, now); err != nil {
			return err
		}
		out, err = readTransfer(ctx, q, transferID, now)
		return err
	})
	if err != nil {
		return Transfer{}, err
	}
	return out, nil
}

// acceptLocked — ветки принятия под замками команды и передачи (R10).
func (a *App) acceptLocked(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
	tr teamsdb.CaptaincyTransfer, now time.Time,
) error {
	reasons, err := candidacy(ctx, q, st, tr.ToUserID)
	if err != nil {
		return err
	}
	if err := hardIneligible(reasons); err != nil {
		return err
	}
	if slices.Contains(reasons, domain.CandidacyNoPermit) {
		other, err := q.AwaitingTransferInCity(ctx, teamsdb.AwaitingTransferInCityParams{UserID: tr.ToUserID,
			CityID: st.CityID, TeamID: st.ID})
		if err != nil {
			return fmt.Errorf("teams: передачи игрока в городе: %w", err)
		}
		if other {
			return elsewhere()
		}
		a.hook(func(h *hooks) func() { return h.beforeSubmit })
		if a.d.Identity == nil {
			return errors.New("teams: заявка «принимает команду» без identity (Deps.Identity)")
		}
		appID, err := a.d.Identity.SubmitHandoverApplicationInTx(ctx, tx, tr.ToUserID, st.CityID, tr.ID, st.ID)
		switch he, ok := errors.AsType[*intx.HandoverIneligibleError](err); {
		case ok:
			return &HandoverIneligibleError{Reasons: slices.Clone(he.Reasons), AvailableAt: utcPtr(he.AvailableAt)}
		case errors.Is(err, intx.ErrAlreadyPermitted):
			// допуск выдан, пока ждали замок заявки: проверка заново и завершение в этой же транзакции
			if reasons, err = candidacy(ctx, q, st, tr.ToUserID); err != nil {
				return err
			}
			if err := hardIneligible(reasons); err != nil {
				return err
			}
			if slices.Contains(reasons, domain.CandidacyNoPermit) {
				return errors.New("teams: identity: допуск есть, а teams его не видит")
			}
		case errors.Is(err, intx.ErrUserNotFound), errors.Is(err, intx.ErrUserDeleted):
			return ErrTransferClosed
		case errors.Is(err, intx.ErrCityNotFound):
			return ErrNotFound
		case err != nil:
			return fmt.Errorf("teams: заявка «принимает команду»: %w", err)
		default:
			if err := q.SetTransferAwaiting(ctx, teamsdb.SetTransferAwaitingParams{ApplicationID: &appID,
				ID: tr.ID}); err != nil {
				if isUnique(err, keyTransferApplication) {
					return elsewhere()
				}
				return fmt.Errorf("teams: передача ждёт допуска: %w", err)
			}
			_, err := events.Publish(ctx, TransferDecided(TeamRef{ID: st.ID, CityID: st.CityID, Version: st.Version},
				tr.ID, TransferAwaiting, nil))
			return err
		}
	}
	a.hook(func(h *hooks) func() { return h.beforeComplete })
	if err := completeTransferLocked(ctx, tx, q, st, tr, now, ViaTransfer); err != nil {
		if errors.Is(err, errCaptainElsewhere) {
			return elsewhere()
		}
		return err
	}
	return nil
}

// hardIneligible — причины кандидатуры, кроме no_permit, в ответ (R10): not_member — передача по сути закрыта
// (уход закрывает её, R12); banned → restricted (коды CaptainIneligibility identity).
func hardIneligible(reasons []string) error {
	var out []string
	for _, r := range reasons {
		switch r {
		case domain.CandidacyNotMember:
			return ErrTransferClosed
		case domain.CandidacyBanned, domain.CandidacyRestricted:
			if !slices.Contains(out, domain.CandidacyRestricted) {
				out = append(out, domain.CandidacyRestricted)
			}
		case domain.CandidacyCaptainElsewhere:
			out = append(out, r)
		}
	}
	if len(out) > 0 {
		return &HandoverIneligibleError{Reasons: out}
	}
	return nil
}

func elsewhere() error {
	return &HandoverIneligibleError{Reasons: []string{domain.CandidacyCaptainElsewhere}}
}

// isUnique — 23505 ограничения name.
func isUnique(err error, name string) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == "23505" && pgErr.ConstraintName == name
}

// Captaincy — открытые передача и запрос команды (getTeamCaptaincy): команда видна (иначе ErrNotFound), смотрящий —
// активный не скрытый член (иначе ErrForbiddenRole); просроченная pending — не открытая.
func (a *App) Captaincy(ctx context.Context, viewerID, teamID uuid.UUID) (Captaincy, error) {
	if err := a.visibleTeam(ctx, teamID); err != nil {
		return Captaincy{}, err
	}
	q := teamsdb.New(a.d.DB)
	member, err := q.IsActiveVisibleMember(ctx, teamsdb.IsActiveVisibleMemberParams{TeamID: teamID, UserID: viewerID})
	if err != nil {
		return Captaincy{}, fmt.Errorf("teams: членство: %w", err)
	}
	if !member {
		return Captaincy{}, ErrForbiddenRole
	}
	now := a.d.Clock.Now()
	var out Captaincy
	tr, err := q.OpenTransferOfTeam(ctx, teamsdb.OpenTransferOfTeamParams{TeamID: teamID, Now: now})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return Captaincy{}, fmt.Errorf("teams: открытая передача: %w", err)
	default:
		t := transferOf(tr, now)
		out.Transfer = &t
	}
	c, err := q.OpenClaimOfTeam(ctx, teamID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return Captaincy{}, fmt.Errorf("teams: открытый запрос: %w", err)
	default:
		out.Claim = &Claim{ID: c.ID, TeamID: c.TeamID, Basis: c.Basis, ReasonCode: c.ReasonCode, Status: c.Status,
			CreatedAt: c.CreatedAt.UTC(), DecidedAt: utcPtr(c.DecidedAt)}
	}
	return out, nil
}
