package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
)

// Сигнальные ошибки фото; корень переводит их в коды спеки §6.4.
var (
	ErrPhotoLimit    = errors.New("pitches: у поля предел живых фото")      // 409
	ErrPhotoNotFound = errors.New("pitches: фото нет у поля или оно чужое") // 404
)

// photoOwner — владелец объекта фото в media (R15): поле.
func photoOwner(pitchID uuid.UUID) media.OwnerRef {
	return media.OwnerRef{Type: domain.PhotoOwnerType, ID: pitchID}
}

// canAddPhoto — права §3.1 на фото видимого поля: статус раньше прав (R18: капитан с допуском не видит «нет прав» у
// закрытого) — не pending и не published — ErrNotPublished; pending — только автор, published — допуск в городе поля,
// иначе ErrNotCaptain; затем санкция captain — ErrRestricted. Допуск — из сессии (спека §3.1).
func canAddPhoto(p *auth.Principal, row pitchesdb.ReadPitchRow) error {
	switch domain.Status(row.Status) {
	case domain.StatusPending:
		if row.SubmittedBy != p.UserID {
			return ErrNotCaptain
		}
	case domain.StatusPublished:
		if !p.HasRole(RoleCaptain, ScopeCity, row.CityID) {
			return ErrNotCaptain
		}
	default:
		return ErrNotPublished
	}
	if p.Restricted(RestrictionCaptain) {
		return ErrRestricted
	}
	return nil
}

// StartPhotoUpload — «начать загрузку» фото (спека §3.5): видимость (§3.6; не видно — ErrNotFound), права
// (canAddPhoto) и предел живых (R5; ранний отказ ErrPhotoLimit, точный держит AttachPhoto) — транзакцией только для
// чтения на пуле, не db.InTx: единственная db.InTx запроса с Idempotency-Key — внутри media.NewUpload (вторая дала бы
// 500). Затем NewUpload (none — 503 media.unavailable, лимиты media — его коды).
func (a *App) StartPhotoUpload(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, d media.Declared) (media.Ticket, error) {
	err := a.readTx(ctx, func(tx pgx.Tx) error {
		row, err := readRow(ctx, tx, pitchID, p.UserID)
		if err != nil {
			return err
		}
		if ok, err := a.visible(ctx, tx, row, p.UserID); err != nil {
			return err
		} else if !ok {
			return ErrNotFound
		}
		if err := canAddPhoto(p, row); err != nil {
			return err
		}
		live, err := pitchesdb.New(tx).LivePhotos(ctx, pitchID)
		if err != nil {
			return fmt.Errorf("pitches: фото поля: %w", err)
		}
		if len(live) >= domain.MaxPhotos {
			return ErrPhotoLimit
		}
		return nil
	})
	if err != nil {
		return media.Ticket{}, err
	}
	return a.d.Media.NewUpload(ctx, domain.PhotoPurpose, photoOwner(pitchID), media.Uploader{UserID: p.UserID}, d)
}

// AttachPhoto — «завершить» (спека §3.5, §3.13): media.ConfirmUpload (HEAD входящего, сеть) — до транзакции; в одной
// db.InTx: FOR UPDATE поля → видимость и права заново (могли смениться за 15 минут) → строка с этим объектом у поля
// уже есть — тот же ответ без проверки предела (двойной клик на третьем фото, r1-m1) → живых < 3 (иначе
// ErrPhotoLimit) → INSERT … ON CONFLICT DO NOTHING (reviewed_at NULL) → media/intx.AttachInTx (отказ media —
// откат строки). Ответ — карточка: строка и фото читаются в транзакции, районы и изображения — после коммита.
func (a *App) AttachPhoto(ctx context.Context, p *auth.Principal, pitchID, uploadID uuid.UUID, locale string) (Pitch, error) {
	owner, by := photoOwner(pitchID), media.Uploader{UserID: p.UserID}
	if err := a.d.Media.ConfirmUpload(ctx, uploadID, owner, by); err != nil {
		return Pitch{}, err
	}
	var s snapshot
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		row, err := a.lockVisible(ctx, tx, pitchID, p.UserID)
		if err != nil {
			return err
		}
		if err := canAddPhoto(p, row); err != nil {
			return err
		}
		q := pitchesdb.New(tx)
		attached, err := q.PhotoAttached(ctx, pitchesdb.PhotoAttachedParams{ObjectID: uploadID, PitchID: pitchID})
		if err != nil {
			return fmt.Errorf("pitches: фото у поля: %w", err)
		}
		if !attached {
			live, err := q.LivePhotos(ctx, pitchID)
			if err != nil {
				return fmt.Errorf("pitches: фото поля: %w", err)
			}
			if len(live) >= domain.MaxPhotos {
				return ErrPhotoLimit
			}
			if _, err := q.InsertPhoto(ctx, pitchesdb.InsertPhotoParams{ObjectID: uploadID, PitchID: pitchID,
				AddedByUser: p.UserID, Now: a.d.Clock.Now()}); err != nil {
				return fmt.Errorf("pitches: запись фото: %w", err)
			}
			img, err := a.d.MediaTx.AttachInTx(ctx, tx, uploadID, owner, by)
			if err != nil {
				return err
			}
			// повтор к уже отклонённому объекту (строку снял подписчик, билета нет — ConfirmUpload и AttachInTx
			// отвечают «повтор») — отказ с откатом строки, как у откреплённого и снятого (ревью I1)
			if img.State == media.StateRejected {
				return media.ErrObjectUnavailable
			}
		}
		s, err = withPhotos(ctx, tx, row)
		return err
	})
	if err != nil {
		return Pitch{}, err
	}
	return a.card(ctx, p, s, locale)
}

// DeletePhoto — удаление своего фото (спека §3.5, R16): в одной db.InTx — FOR UPDATE поля → поле не видно, фото чужое
// или его нет у поля — ErrPhotoNotFound → DELETE строки (открытые жалобы — каскадом) → media/intx.DetachInTx
// (конечный объект — без изменений). Санкции удалению не мешают (спека §3.1).
func (a *App) DeletePhoto(ctx context.Context, p *auth.Principal, pitchID, photoID uuid.UUID, locale string) (Pitch, error) {
	var s snapshot
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		row, err := a.lockVisible(ctx, tx, pitchID, p.UserID)
		if errors.Is(err, ErrNotFound) {
			return ErrPhotoNotFound
		}
		if err != nil {
			return err
		}
		_, err = pitchesdb.New(tx).DeleteMyPhoto(ctx, pitchesdb.DeleteMyPhotoParams{ObjectID: photoID, PitchID: pitchID,
			UserID: p.UserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPhotoNotFound
		}
		if err != nil {
			return fmt.Errorf("pitches: удаление фото: %w", err)
		}
		if err := a.d.MediaTx.DetachInTx(ctx, tx, photoID, photoOwner(pitchID)); err != nil {
			return err
		}
		s, err = withPhotos(ctx, tx, row)
		return err
	})
	if err != nil {
		return Pitch{}, err
	}
	return a.card(ctx, p, s, locale)
}

// lockVisible — FOR UPDATE поля отдельным оператором (§3.13 п. 1), затем строка карточки под замком и видимость
// (§3.6): нет поля или не видно — ErrNotFound.
func (a *App) lockVisible(ctx context.Context, tx pgx.Tx, pitchID, viewerID uuid.UUID) (pitchesdb.ReadPitchRow, error) {
	if _, err := pitchesdb.New(tx).LockPitch(ctx, pitchID); errors.Is(err, pgx.ErrNoRows) {
		return pitchesdb.ReadPitchRow{}, ErrNotFound
	} else if err != nil {
		return pitchesdb.ReadPitchRow{}, fmt.Errorf("pitches: замок поля: %w", err)
	}
	row, err := readRow(ctx, tx, pitchID, viewerID)
	if err != nil {
		return row, err
	}
	ok, err := a.visible(ctx, tx, row, viewerID)
	if err != nil {
		return row, err
	}
	if !ok {
		return row, ErrNotFound
	}
	return row, nil
}

// card — карточка после коммита: районы (geo) и изображения (media) — вне транзакции.
func (a *App) card(ctx context.Context, p *auth.Principal, s snapshot, locale string) (Pitch, error) {
	city, err := a.cityOf(ctx, s.row.CityID, locale)
	if err != nil {
		return Pitch{}, err
	}
	return a.assemble(ctx, p, s, city)
}
