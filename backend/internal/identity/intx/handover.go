package intx

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/identity/internal/app"
)

// Заявка в капитаны «принимает команду» (план teams 2, Task 3; спека teams §3.10, §10.5; R2–R4): вызывающий — teams,
// в транзакции подтверждения передачи капитанства (api), её отмены и неудачи (api, admin-api, воркер).

// HandoverIneligibleError — заявку подать нельзя: Reasons — CaptainIneligibility в порядке ReasonOrder (пусто — не
// nil), AvailableAt — конец паузы 7 дней после отказа (nil — паузы нет). Сравнивать errors.As.
type HandoverIneligibleError = app.HandoverIneligibleError

// ErrAlreadyPermitted — допуск капитана в городе уже есть (гонка с решением модератора): заявка не нужна, вызывающий
// завершает передачу сам.
var ErrAlreadyPermitted = app.ErrAlreadyPermitted

// SubmitHandoverApplicationInTx — заявка в капитаны в городе cityID (город команды, Р42) с пометкой передачи
// transferID команды teamID; возвращает id новой или помеченной открытой заявки (R4). Замки: users, затем
// captain_applications (вызывающий берёт свои строки teams раньше). Правило условий — для cityID с портами
// Deps.CaptainChecks на tx. Ошибки: *HandoverIneligibleError, ErrAlreadyPermitted, ErrUserDeleted (период удаления
// или удалён), ErrUserNotFound, ErrCityNotFound, ErrTxMismatch; отказ не оставляет записей в tx вызывающего
// (SAVEPOINT). Новая заявка — событие captain_application_submitted и аудит подачи (автор — игрок); пометка открытой —
// версия + 1 без события и аудита.
func (t *Tx) SubmitHandoverApplicationInTx(ctx context.Context, tx pgx.Tx, userID, cityID, transferID, teamID uuid.UUID) (uuid.UUID, error) {
	if err := sameTx(ctx, tx); err != nil {
		return uuid.Nil, err
	}
	return t.a.SubmitHandoverApplicationInTx(ctx, tx, userID, cityID, transferID, teamID)
}

// ClearHandoverInTx — снять пометку transferID с заявки applicationID, если она pending и помечена именно им (R3);
// иначе ничего. Заявку создала сама передача (handover_created) или она не в текущем городе игрока (переехал, пока
// заявка была помечена) — она отзывается (withdrawn, closed_at = now, событие captain_application_withdrawn, без
// письма). Без зависимостей (River, geo, порты): зовут api, admin-api и воркер; now — часы вызывающего. Аудит — у
// вызывающего. tx — на соединении транзакции ctx, иначе ErrTxMismatch.
func ClearHandoverInTx(ctx context.Context, tx pgx.Tx, applicationID, transferID uuid.UUID, now time.Time) error {
	if err := sameTx(ctx, tx); err != nil {
		return err
	}
	return app.ClearHandoverInTx(ctx, tx, applicationID, transferID, now)
}
