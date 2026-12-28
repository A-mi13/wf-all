package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/domain"
	"wf/backend/internal/teams/internal/store/teamsdb"
)

// Точки входа подписчика teams.captaincy (R14) и сверки (R23): функции пакета в транзакции вызывающего (доставка
// события или своя транзакция сверки под ролью worker). identity/intx не зовут — кроме intx.ClearHandoverInTx внутри
// archiveLocked при авто-архиве. Замки — §3.16: строки teams по возрастанию id, затем передачи.

// FailureApplicationWithdrawn — код неудачи передачи: заявка «принимает команду» отозвана (R15).
const FailureApplicationWithdrawn = "application_withdrawn"

// Решение по заявке identity, которым передача awaiting_permit доводится (R14, R23 п. 4).
const (
	applicationApproved  = "approved"
	applicationRejected  = "rejected"
	applicationWithdrawn = "withdrawn"
)

// OnUserChanged — бан, снятие бана, период удаления, его отмена, удаление (R13, R14): пересчёт неархивных команд, где
// userID капитан, — замки по возрастанию id, роль и статус перечитаны под замком.
func OnUserChanged(ctx context.Context, tx pgx.Tx, userID uuid.UUID, now time.Time) error {
	q := teamsdb.New(tx)
	ids, err := q.CaptainTeams(ctx, userID)
	if err != nil {
		return fmt.Errorf("teams: команды капитана: %w", err)
	}
	return recomputeCaptainTeams(ctx, tx, q, ids, userID, now)
}

// OnPermitChanged — допуск в городе cityID отозван (R14): пересчёт команд города, где userID капитан.
func OnPermitChanged(ctx context.Context, tx pgx.Tx, userID, cityID uuid.UUID, now time.Time) error {
	q := teamsdb.New(tx)
	ids, err := q.CaptainTeamsInCity(ctx, teamsdb.CaptainTeamsInCityParams{UserID: userID, CityID: cityID})
	if err != nil {
		return fmt.Errorf("teams: команды капитана в городе: %w", err)
	}
	return recomputeCaptainTeams(ctx, tx, q, ids, userID, now)
}

// recomputeCaptainTeams — замки команд ids по возрастанию; под замком: не архивная и userID всё ещё капитан —
// recomputeLocked.
func recomputeCaptainTeams(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, ids []uuid.UUID, userID uuid.UUID,
	now time.Time,
) error {
	for _, teamID := range ids {
		st, err := lockState(ctx, q, teamID)
		if err != nil {
			return err
		}
		if st.Status == domain.StatusArchived || !isCaptain(st, userID) {
			continue
		}
		if _, err := recomputeLocked(ctx, tx, q, st, now); err != nil {
			return err
		}
	}
	return nil
}

// OnPermitGranted — допуск по заявке applicationID выдан (R14, Review Focus 1): сначала замки всех затронутых команд
// по возрастанию id (команды передач этой заявки, ждущих допуска, и команды userID в городе), затем передачи FOR UPDATE
// по created_at — каждая доводится как одобренная (resolveAwaitingLocked: кандидат → завершение или failed с первой
// причиной); затем пересчёт команд города, где userID капитан. Передача, отменённая или закрытая до события, не
// найдётся — без изменений; допуск не трогается (Р41).
func OnPermitGranted(ctx context.Context, tx pgx.Tx, applicationID, userID, cityID uuid.UUID, now time.Time) error {
	q := teamsdb.New(tx)
	ids, err := q.AwaitingTransferTeams(ctx, &applicationID)
	if err != nil {
		return fmt.Errorf("teams: команды передач заявки: %w", err)
	}
	own, err := q.CaptainTeamsInCity(ctx, teamsdb.CaptainTeamsInCityParams{UserID: userID, CityID: cityID})
	if err != nil {
		return fmt.Errorf("teams: команды капитана в городе: %w", err)
	}
	ids = sortedUnique(append(ids, own...))
	for _, teamID := range ids {
		if _, err := lockState(ctx, q, teamID); err != nil {
			return err
		}
	}
	trs, err := q.LockAwaitingTransfers(ctx, teamsdb.LockAwaitingTransfersParams{ApplicationID: &applicationID,
		TeamIds: ids})
	if err != nil {
		return fmt.Errorf("teams: передачи заявки под замком: %w", err)
	}
	for _, tr := range trs {
		st, err := q.TeamState(ctx, tr.TeamID)
		if err != nil {
			return fmt.Errorf("teams: команда: %w", err)
		}
		if err := resolveAwaitingLocked(ctx, tx, q, st, tr, applicationApproved, now); err != nil {
			return err
		}
	}
	for _, teamID := range ids {
		st, err := q.TeamState(ctx, teamID)
		if err != nil {
			return fmt.Errorf("teams: команда: %w", err)
		}
		if st.Status == domain.StatusArchived || !isCaptain(st, userID) || st.CityID != cityID {
			continue
		}
		if _, err := recomputeLocked(ctx, tx, q, st, now); err != nil {
			return err
		}
	}
	return nil
}

// OnApplicationClosed — заявка applicationID закрыта без допуска (R14): отказ модератора (status rejected) или отзыв
// (status failed, failureCode application_withdrawn). Передачи заявки, ждущие допуска, — под замками своих команд
// (по возрастанию id) → rejected или failed с кодом, teams.transfer_decided. Передач нет — ничего.
func OnApplicationClosed(ctx context.Context, tx pgx.Tx, applicationID uuid.UUID, status, failureCode string,
	now time.Time,
) error {
	decision := applicationRejected
	switch {
	case status == TransferRejected && failureCode == "":
	case status == TransferFailed && failureCode == FailureApplicationWithdrawn:
		decision = applicationWithdrawn
	default:
		return fmt.Errorf("teams: закрытие заявки: статус %q, код %q", status, failureCode)
	}
	q := teamsdb.New(tx)
	ids, err := q.AwaitingTransferTeams(ctx, &applicationID)
	if err != nil {
		return fmt.Errorf("teams: команды передач заявки: %w", err)
	}
	if len(ids) == 0 {
		return nil
	}
	for _, teamID := range ids {
		if _, err := lockState(ctx, q, teamID); err != nil {
			return err
		}
	}
	trs, err := q.LockAwaitingTransfers(ctx, teamsdb.LockAwaitingTransfersParams{ApplicationID: &applicationID,
		TeamIds: ids})
	if err != nil {
		return fmt.Errorf("teams: передачи заявки под замком: %w", err)
	}
	for _, tr := range trs {
		st, err := q.TeamState(ctx, tr.TeamID)
		if err != nil {
			return fmt.Errorf("teams: команда: %w", err)
		}
		if err := resolveAwaitingLocked(ctx, tx, q, st, tr, decision, now); err != nil {
			return err
		}
	}
	return nil
}

// resolveAwaitingLocked — передача tr, ждущая допуска, под замками команды st и передачи доводится решением по заявке
// (одно место для подписчика и сверки, R23 п. 4): approved — candidacy: пусто — completeTransferLocked под точкой
// сохранения (23505 одного капитана в городе — гонка со своей командой принимающего — откат к точке и
// failed/captain_elsewhere_in_city, не ошибка доставки), иначе failed с первой причиной (R15); rejected — rejected;
// withdrawn — failed/application_withdrawn. Пометку заявки не снимает: заявка уже решена.
func resolveAwaitingLocked(ctx context.Context, tx pgx.Tx, q *teamsdb.Queries, st teamsdb.TeamStateRow,
	tr teamsdb.CaptaincyTransfer, decision string, now time.Time,
) error {
	switch decision {
	case applicationRejected:
		return finishTransfer(ctx, q, st, tr, TransferRejected, "", now)
	case applicationWithdrawn:
		return finishTransfer(ctx, q, st, tr, TransferFailed, FailureApplicationWithdrawn, now)
	case applicationApproved:
	default:
		return fmt.Errorf("teams: неизвестное решение по заявке %q", decision)
	}
	reasons, err := candidacy(ctx, q, st, tr.ToUserID)
	if err != nil {
		return err
	}
	if len(reasons) > 0 {
		return finishTransfer(ctx, q, st, tr, TransferFailed, reasons[0], now)
	}
	if _, err := tx.Exec(ctx, "SAVEPOINT teams_complete_transfer"); err != nil {
		return fmt.Errorf("teams: точка сохранения: %w", err)
	}
	err = completeTransferLocked(ctx, tx, q, st, tr, now, ViaTransfer)
	if errors.Is(err, errCaptainElsewhere) {
		if _, err := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT teams_complete_transfer"); err != nil {
			return fmt.Errorf("teams: откат к точке сохранения: %w", err)
		}
		return finishTransfer(ctx, q, st, tr, TransferFailed, domain.CandidacyCaptainElsewhere, now)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT teams_complete_transfer"); err != nil {
		return fmt.Errorf("teams: точка сохранения: %w", err)
	}
	return nil
}

// finishTransfer — передача, ждавшая допуска, закрыта системой: rejected или failed с кодом; teams.transfer_decided.
func finishTransfer(ctx context.Context, q *teamsdb.Queries, st teamsdb.TeamStateRow, tr teamsdb.CaptaincyTransfer,
	status, failureCode string, now time.Time,
) error {
	var code *string
	if status == TransferFailed {
		code = &failureCode
		if err := q.FailTransfer(ctx, teamsdb.FailTransferParams{FailureCode: failureCode, Now: now,
			ID: tr.ID}); err != nil {
			return fmt.Errorf("teams: передача не состоялась: %w", err)
		}
	} else if _, err := q.CloseTransfer(ctx, teamsdb.CloseTransferParams{Status: status, Now: now,
		ID: tr.ID}); err != nil {
		return fmt.Errorf("teams: передача закрыта: %w", err)
	}
	_, err := events.Publish(ctx, TransferDecided(TeamRef{ID: st.ID, CityID: st.CityID, Version: st.Version}, tr.ID,
		tr.FromUserID, tr.ToUserID, status, code))
	return err
}

// sortedUnique — id по возрастанию без повторов (порядок замков §3.16).
func sortedUnique(ids []uuid.UUID) []uuid.UUID {
	slices.SortFunc(ids, func(x, y uuid.UUID) int { return slices.Compare(x[:], y[:]) })
	return slices.Compact(ids)
}
