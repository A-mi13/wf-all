package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/audit"
)

// Решения модератора по фото и жалобам (спека §3.5, §3.5.1, §3.5.2; план Task 9): снятие, «оставить» новые фото,
// «оставить» по жалобам. Версии поля нет: решение несёт то, что модератор видел (photo_ids, reported_until — ревью
// спеки R1-I2). Замки — §3.13: FOR UPDATE поля → строки фото и жалоб → объект media (intx). U5 нет (о месте).

const (
	auditKeyReportsClosed = "reports_closed"
	auditKeyCount         = "count"
	auditKeyReasons       = "reasons"
)

// lockPhoto — строка фото этого поля под замком (после замка поля); нет — ErrPhotoNotFound.
func lockPhoto(ctx context.Context, q *pitchesdb.Queries, pitchID, photoID uuid.UUID) error {
	_, err := q.LockPitchPhoto(ctx, pitchesdb.LockPitchPhotoParams{ObjectID: photoID, PitchID: pitchID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrPhotoNotFound
	}
	if err != nil {
		return fmt.Errorf("pitches: замок фото: %w", err)
	}
	return nil
}

// TakeDownPhoto — takeDownPitchPhoto (§3.5, §3.5.2): строка фото поля (нет — ErrPhotoNotFound) → число открытых
// жалоб → DELETE строки (жалобы — каскадом) → media/intx.TakeDownInTx с кодом причины (аудит и событие media); аудит
// pitches.photo_taken_down {object_id, reports_closed}.
func (a *Admin) TakeDownPhoto(ctx context.Context, act Actor, pitchID, photoID uuid.UUID, reasonCode string) (AdminPitch, error) {
	return a.decidePitch(ctx, act, pitchID, nil, func(ctx context.Context, tx pgx.Tx, q *pitchesdb.Queries,
		row pitchesdb.ReadPitchRow,
	) error {
		if err := lockPhoto(ctx, q, pitchID, photoID); err != nil {
			return err
		}
		open, err := q.CountOpenReports(ctx, photoID)
		if err != nil {
			return fmt.Errorf("pitches: жалобы фото: %w", err)
		}
		if err := q.DeletePitchPhoto(ctx, pitchesdb.DeletePitchPhotoParams{ObjectID: photoID, PitchID: pitchID}); err != nil {
			return fmt.Errorf("pitches: снятие фото: %w", err)
		}
		st := act.Staff
		if err := a.d.MediaTx.TakeDownInTx(ctx, tx, photoID, media.Actor{StaffID: st.StaffID, Role: st.Role,
			Label: st.Label}, reasonCode); err != nil {
			return err
		}
		e := entry(ctx, st, ActionPhotoTakenDown, objectPhoto, photoID, row.CityID)
		e.After = map[string]any{auditKeyObjectID: photoID, auditKeyPitchID: pitchID, auditKeyReasonCode: reasonCode,
			auditKeyReportsClosed: open}
		e.Reason = reasonCode
		return audit.Write(ctx, e)
	})
}

// ReviewPhotos — reviewPitchPhotos (§3.5.1): отмечает просмотренными только перечисленные фото этого поля с
// reviewed_at IS NULL (просмотренные, снятые и чужие пропускаются — два модератора могут нажать разом); аудит
// pitches.photos_reviewed на каждое отмеченное фото; событий нет.
func (a *Admin) ReviewPhotos(ctx context.Context, act Actor, pitchID uuid.UUID, photoIDs []uuid.UUID) (AdminPitch, error) {
	return a.decidePitch(ctx, act, pitchID, nil, func(ctx context.Context, _ pgx.Tx, q *pitchesdb.Queries,
		row pitchesdb.ReadPitchRow,
	) error {
		ids, err := a.markReviewed(ctx, q, act.Staff, pitchID, photoIDs)
		if err != nil {
			return err
		}
		for _, id := range ids {
			e := entry(ctx, act.Staff, ActionPhotosReviewed, objectPhoto, id, row.CityID)
			e.After = map[string]any{auditKeyObjectID: id, auditKeyPitchID: pitchID}
			if err := audit.Write(ctx, e); err != nil {
				return err
			}
		}
		return nil
	})
}

// DismissReports — dismissPitchPhotoReports (§3.5.2): строка фото поля (нет — ErrPhotoNotFound) → открытые жалобы
// с created_at <= until закрываются (resolved_*, comment = NULL); поданные позже остаются. Закрыто ≥ 1 — фото
// отмечается просмотренным и аудит pitches.photo_reports_dismissed {object_id, count, reasons} без комментариев;
// 0 — без изменений и аудита.
func (a *Admin) DismissReports(ctx context.Context, act Actor, pitchID, photoID uuid.UUID, until time.Time) (AdminPitch, error) {
	return a.decidePitch(ctx, act, pitchID, nil, func(ctx context.Context, _ pgx.Tx, q *pitchesdb.Queries,
		row pitchesdb.ReadPitchRow,
	) error {
		if err := lockPhoto(ctx, q, pitchID, photoID); err != nil {
			return err
		}
		st := act.Staff
		codes, err := q.DismissReports(ctx, pitchesdb.DismissReportsParams{Now: a.d.Clock.Now(), StaffID: st.StaffID,
			StaffLabel: st.Label, ObjectID: photoID, Until: until})
		if err != nil {
			return fmt.Errorf("pitches: решение по жалобам: %w", err)
		}
		if len(codes) == 0 {
			return nil
		}
		if _, err := a.markReviewed(ctx, q, st, pitchID, []uuid.UUID{photoID}); err != nil {
			return err
		}
		reasons := slices.Clone(codes)
		slices.Sort(reasons)
		e := entry(ctx, st, ActionReportsDismissed, objectPhoto, photoID, row.CityID)
		e.After = map[string]any{auditKeyObjectID: photoID, auditKeyPitchID: pitchID, auditKeyCount: len(codes),
			auditKeyReasons: slices.Compact(reasons)}
		return audit.Write(ctx, e)
	})
}
