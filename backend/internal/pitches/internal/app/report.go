package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/id"
)

// ReportInput — тело reportPitchPhoto: код причины (открытый enum контракта, формат держит CHECK) и необязательный
// комментарий ("" — нет).
type ReportInput struct{ ReasonCode, Comment string }

// ReportPhoto — жалоба игрока на фото (спека §3.5.2): в одной db.InTx — FOR SHARE поля отдельным оператором (§3.13;
// нет поля — ErrNotFound) → время жалобы — сразу после замка (R12) → не видно (§3.6) — ErrNotFound (раньше прочих
// проверок) → комментарий — domain.CheckReportComment (*domain.FieldError) → фото у поля и живо (R5), иначе
// ErrPhotoNotFound → INSERT … ON CONFLICT по открытой паре DO NOTHING: повтор и параллельная жалоба той же пары — nil
// (ответ 202 тот же). Санкции не проверяются (Р34); событий и аудита нет; комментарий в журнал не пишется.
func (a *App) ReportPhoto(ctx context.Context, userID, pitchID, photoID uuid.UUID, in ReportInput) error {
	return db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		if _, err := q.SharePitch(ctx, pitchID); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return fmt.Errorf("pitches: замок поля: %w", err)
		}
		now := a.d.Clock.Now()
		row, err := readRow(ctx, tx, pitchID, userID)
		if err != nil {
			return err
		}
		if ok, err := a.visible(ctx, tx, row, userID); err != nil {
			return err
		} else if !ok {
			return ErrNotFound
		}
		var comment *string
		if in.Comment != "" {
			c, fe := domain.CheckReportComment(in.Comment)
			if fe != nil {
				return fe
			}
			comment = &c
		}
		live, err := q.LivePhotoOfPitch(ctx, pitchesdb.LivePhotoOfPitchParams{ObjectID: photoID, PitchID: pitchID})
		if err != nil {
			return fmt.Errorf("pitches: фото поля: %w", err)
		}
		if !live {
			return ErrPhotoNotFound
		}
		if err := q.InsertPhotoReport(ctx, pitchesdb.InsertPhotoReportParams{ID: id.New(), ObjectID: photoID,
			ReporterID: userID, ReasonCode: in.ReasonCode, Comment: comment, Now: now}); err != nil {
			return fmt.Errorf("pitches: запись жалобы: %w", err)
		}
		return nil
	})
}
