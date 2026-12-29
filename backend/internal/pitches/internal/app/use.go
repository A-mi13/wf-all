package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
)

// ErrPitchUnavailable — матч на этом поле пользователю не создать (спека §3.9, §10.2): поля нет, не видно, отклонено,
// закрыто или слито — одна ошибка на все случаи.
var ErrPitchUnavailable = errors.New("pitches: поле недоступно для матча")

// UsedPitch — поле матча (спека §10.2; снаружи — intx.PitchRef).
type UsedPitch struct {
	ID, CityID uuid.UUID
	Status     string
	Bookable   bool
	Version    int64
}

// UseInTx — FOR SHARE строки поля отдельным оператором, затем статус и видимость (visibleTo) под замком: отклонение,
// закрытие и слияние берут FOR UPDATE и ждут коммита вызывающего.
func UseInTx(ctx context.Context, tx pgx.Tx, access []Access, pitchID, userID uuid.UUID) (UsedPitch, error) {
	q := pitchesdb.New(tx)
	if _, err := q.SharePitch(ctx, pitchID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return UsedPitch{}, ErrPitchUnavailable
		}
		return UsedPitch{}, fmt.Errorf("pitches: замок поля матча: %w", err)
	}
	p, err := q.UsePitch(ctx, pitchID)
	if err != nil {
		return UsedPitch{}, fmt.Errorf("pitches: поле матча: %w", err)
	}
	status := domain.Status(p.Status)
	if status != domain.StatusPublished && status != domain.StatusPending {
		return UsedPitch{}, ErrPitchUnavailable
	}
	ok, err := visibleTo(ctx, tx, access, visibility{ID: p.ID, SubmittedBy: p.SubmittedBy, Status: status,
		ReviewedAt: p.ReviewedAt}, userID)
	if err != nil {
		return UsedPitch{}, err
	}
	if !ok {
		return UsedPitch{}, ErrPitchUnavailable
	}
	return UsedPitch{ID: p.ID, CityID: p.CityID, Status: p.Status, Bookable: p.Bookable, Version: p.Version}, nil
}
