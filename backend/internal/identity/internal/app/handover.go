package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity"
	"wf/backend/internal/identity/internal/store/identitydb"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
)

// Заявка в капитаны «принимает команду» (план teams 2, Task 3; спека teams §3.10, §10.5; решения R2–R4, R21, R22):
// сценарии identity/intx в транзакции teams (подтверждение передачи капитанства, её отмена и неудача). Город заявки —
// город команды (Р42), не текущий город игрока; правило условий — то же evaluateCaptaincy с портами (кроме «заявка уже
// есть» — тогда пометка на ней). Порядок замков (R7): users → captain_applications.

// HandoverIneligibleError — заявку «принимает команду» подать нельзя: Reasons — CaptainIneligibility в
// domain.ReasonOrder (пусто — не nil), AvailableAt — конец паузы 7 дней после отказа (nil — паузы нет).
type HandoverIneligibleError struct {
	Reasons     []string
	AvailableAt *time.Time
}

func (e *HandoverIneligibleError) Error() string {
	return fmt.Sprintf("identity: заявку «принимает команду» подать нельзя: %v", e.Reasons)
}

// ErrAlreadyPermitted — допуск капитана в городе уже есть (гонка с решением модератора): заявка не нужна,
// передачу завершает вызывающий.
var ErrAlreadyPermitted = errors.New("identity: допуск капитана в городе уже есть")

// SubmitHandoverApplicationInTx — заявка в капитаны в городе cityID с пометкой передачи transferID команды teamID
// (одна tx вызывающего): lockUser (нет — identity.ErrUserNotFound, период удаления или удалён — ErrUserDeleted) →
// город (нет или страна выключена — ErrCityNotFound) → открытая заявка игрока в cityID FOR UPDATE (решение модератора
// по ней — ждём его коммита: правило видит выданный допуск или отказ; ревью плана I8) → evaluateCaptaincy: допуск есть —
// ErrAlreadyPermitted; причины или пауза — *HandoverIneligibleError → открытая заявка есть — пометка на ней (R4:
// версия + 1, без события и аудита) → иначе новая заявка без формы с handover_created, событие
// captain_application_submitted и аудит подачи (автор — игрок). Всё после замка users — под SAVEPOINT: отказ не
// оставляет записей в tx вызывающего.
func (a *App) SubmitHandoverApplicationInTx(ctx context.Context, tx pgx.Tx, userID, cityID, transferID, teamID uuid.UUID) (uuid.UUID, error) {
	u, err := a.lockUser(ctx, tx, userID)
	if errors.Is(err, errUserGone) {
		return uuid.Nil, identity.ErrUserNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	if u.Status == identitydb.UserStatusDeleted || u.Status == identitydb.UserStatusPendingDeletion {
		return uuid.Nil, ErrUserDeleted
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return uuid.Nil, fmt.Errorf("identity: точка сохранения заявки передачи: %w", err)
	}
	got, err := a.submitHandover(ctx, sp, userID, cityID, transferID, teamID)
	if err != nil {
		if rbErr := sp.Rollback(ctx); rbErr != nil {
			return uuid.Nil, errors.Join(err, rbErr)
		}
		return uuid.Nil, err
	}
	if err := sp.Commit(ctx); err != nil {
		return uuid.Nil, fmt.Errorf("identity: точка сохранения заявки передачи: %w", err)
	}
	return got, nil
}

func (a *App) submitHandover(ctx context.Context, tx pgx.Tx, userID, cityID, transferID, teamID uuid.UUID) (uuid.UUID, error) {
	q := identitydb.New(tx)
	city, err := q.CaptaincyCity(ctx, cityID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !city.CountryEnabled) {
		return uuid.Nil, ErrCityNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("identity: город заявки передачи: %w", err)
	}
	open, err := q.LockOpenCaptainApplication(ctx, identitydb.LockOpenCaptainApplicationParams{UserID: userID, CityID: cityID})
	if errors.Is(err, pgx.ErrNoRows) {
		open = uuid.Nil
	} else if err != nil {
		return uuid.Nil, fmt.Errorf("identity: открытая заявка под замком: %w", err)
	}
	now := a.clock.Now()
	v, err := a.evaluateCaptaincy(ctx, tx, userID, cityID, now)
	if err != nil {
		return uuid.Nil, err
	}
	if v.Permitted {
		return uuid.Nil, ErrAlreadyPermitted
	}
	if len(v.Reasons) > 0 || v.AvailableAt != nil {
		return uuid.Nil, &HandoverIneligibleError{Reasons: append([]string{}, v.Reasons...), AvailableAt: v.AvailableAt}
	}
	if open != uuid.Nil {
		if err := q.MarkCaptainApplicationHandover(ctx, identitydb.MarkCaptainApplicationHandoverParams{
			TransferID: transferID, TeamID: teamID, ID: open}); err != nil {
			return uuid.Nil, fmt.Errorf("identity: пометка заявки передачей: %w", err)
		}
		return open, nil
	}
	r, err := q.InsertHandoverCaptainApplication(ctx, identitydb.InsertHandoverCaptainApplicationParams{ID: id.New(),
		UserID: userID, CityID: cityID, TransferID: transferID, TeamID: teamID, Now: now})
	if err != nil {
		return uuid.Nil, fmt.Errorf("identity: заявка передачи: %w", err)
	}
	ref := identity.ApplicationRef{ID: r.ID, Version: r.Version}
	if _, err := events.Publish(ctx, identity.CaptainApplicationSubmitted(ref, userID, cityID)); err != nil {
		return uuid.Nil, err
	}
	if err := a.auditApplication(ctx, ActionCaptainApplicationSubmitted, userID, r, nil,
		map[string]any{"status": applicationPending, "version": r.Version}); err != nil {
		return uuid.Nil, err
	}
	return r.ID, nil
}

// ClearHandoverInTx — снять пометку transferID с заявки applicationID (R3; tx вызывающего, без зависимостей App):
// заявка pending и помечена именно этой передачей — FOR UPDATE, иначе ничего (другая передача, решена, отозвана,
// нет). Заявка создана передачей (handover_created) или не в текущем городе игрока (переехал, пока заявка была
// помечена: R21 её не отозвал; раунд 1 ревью Task 3, I-2) — отзыв: withdrawn, closed_at = now (часы вызывающего),
// версия + 1, событие captain_application_withdrawn, без письма (River нет) и паузы: иначе модератор выдал бы допуск
// без команды или в чужом городе. Иначе пометка снимается (версия + 1, без события). users не под замком (у admin нет
// UPDATE на users, и порядок был бы обратным): город игрока — отдельным чтением после замка заявки.
func ClearHandoverInTx(ctx context.Context, tx pgx.Tx, applicationID, transferID uuid.UUID, now time.Time) error {
	q := identitydb.New(tx)
	r, err := q.LockHandoverApplication(ctx, identitydb.LockHandoverApplicationParams{ID: applicationID,
		TransferID: transferID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("identity: заявка передачи под замком: %w", err)
	}
	withdraw := r.HandoverCreated
	if !withdraw {
		// отдельный оператор после замка — новый снимок (backend-schema: «замок строки и чтение другой — двумя
		// операторами»); у удалённого город NULL — тоже отзыв
		city, err := q.CaptaincyUserCity(ctx, r.UserID)
		if err != nil {
			return fmt.Errorf("identity: город игрока: %w", err)
		}
		withdraw = city == nil || *city != r.CityID
	}
	if !withdraw {
		if err := q.ClearCaptainApplicationHandover(ctx, r.ID); err != nil {
			return fmt.Errorf("identity: снятие пометки передачи: %w", err)
		}
		return nil
	}
	w, err := q.WithdrawHandoverCaptainApplication(ctx, identitydb.WithdrawHandoverCaptainApplicationParams{Now: &now,
		ID: r.ID})
	if err != nil {
		return fmt.Errorf("identity: отзыв заявки передачи: %w", err)
	}
	_, err = events.Publish(ctx, identity.CaptainApplicationWithdrawn(identity.ApplicationRef{ID: w.ID, Version: w.Version},
		w.UserID, w.CityID))
	return err
}
