package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/auth"
)

// snapshot — строка карточки и живые фото поля, прочитанные в одной транзакции.
type snapshot struct {
	row    pitchesdb.ReadPitchRow
	photos []pitchesdb.LivePhotosRow
}

// Get — карточка поля (спека §3.6, R6) в одной транзакции чтения: нет поля или оно не видно смотрящему — ErrNotFound
// (единый ответ); ошибка порта «по делу» — сбой (500), не 404. Районы и фото — после транзакции (geo, media).
func (a *App) Get(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, locale string) (Pitch, error) {
	var s snapshot
	err := a.readTx(ctx, func(tx pgx.Tx) error {
		row, err := readRow(ctx, tx, pitchID, p.UserID)
		if err != nil {
			return err
		}
		ok, err := a.visible(ctx, tx, row, p.UserID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrNotFound
		}
		s, err = withPhotos(ctx, tx, row)
		return err
	})
	if err != nil {
		return Pitch{}, err
	}
	city, err := a.cityOf(ctx, s.row.CityID, locale)
	if err != nil {
		return Pitch{}, err
	}
	return a.assemble(ctx, p, s, city)
}

// readRow — строка карточки; нет — ErrNotFound.
func readRow(ctx context.Context, tx pgx.Tx, pitchID, viewerID uuid.UUID) (pitchesdb.ReadPitchRow, error) {
	row, err := pitchesdb.New(tx).ReadPitch(ctx, pitchesdb.ReadPitchParams{ViewerID: viewerID, ID: pitchID})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, ErrNotFound
	}
	if err != nil {
		return row, fmt.Errorf("pitches: карточка: %w", err)
	}
	return row, nil
}

// withPhotos — живые фото поля (R5) к строке.
func withPhotos(ctx context.Context, tx pgx.Tx, row pitchesdb.ReadPitchRow) (snapshot, error) {
	photos, err := pitchesdb.New(tx).LivePhotos(ctx, row.ID)
	if err != nil {
		return snapshot{}, fmt.Errorf("pitches: фото поля: %w", err)
	}
	return snapshot{row: row, photos: photos}, nil
}

// visible — видит ли игрок поле карточки (visibleTo).
func (a *App) visible(ctx context.Context, tx pgx.Tx, row pitchesdb.ReadPitchRow, viewerID uuid.UUID) (bool, error) {
	return visibleTo(ctx, tx, a.d.PitchAccess, visibility{ID: row.ID, SubmittedBy: row.SubmittedBy,
		Status: domain.Status(row.Status), ReviewedAt: row.ReviewedAt}, viewerID)
}

// visibility — что решает видимость поля.
type visibility struct {
	ID, SubmittedBy uuid.UUID
	Status          domain.Status
	ReviewedAt      *time.Time
}

// visibleTo — правило видимости (спека §3.6, R6), одно на карточку и UseInTx: published и closed — все вошедшие;
// rejected — только автор; pending — автор и любой порт «по делу» access; merged — как опубликованное, если поле было
// опубликовано (reviewed_at), иначе как pending.
func visibleTo(ctx context.Context, tx pgx.Tx, access []Access, p visibility, viewerID uuid.UUID) (bool, error) {
	author := p.SubmittedBy == viewerID
	switch p.Status {
	case domain.StatusPublished, domain.StatusClosed:
		return true, nil
	case domain.StatusRejected:
		return author, nil
	case domain.StatusMerged:
		if p.ReviewedAt != nil {
			return true, nil
		}
	case domain.StatusPending:
	default:
		return false, nil
	}
	if author {
		return true, nil
	}
	for _, port := range access {
		ok, err := port.Related(ctx, tx, viewerID, p.ID)
		if err != nil {
			return false, fmt.Errorf("pitches: порт %s: %w", port.Name(), err)
		}
		if ok {
			return true, nil
		}
	}
	return false, nil
}

// assemble — карточка для смотрящего p: причина отказа — только автору, флаги can_* — R13, район — из действующих
// районов города (архивный и невидимый город — null), фото — живые через media.Images (отсутствующие в media —
// пропускаются).
func (a *App) assemble(ctx context.Context, p *auth.Principal, s snapshot, city *geo.CityDetails) (Pitch, error) {
	r := s.row
	ids := make([]uuid.UUID, 0, len(s.photos))
	for _, ph := range s.photos {
		ids = append(ids, ph.ObjectID)
	}
	imgs, err := a.images(ctx, ids)
	if err != nil {
		return Pitch{}, err
	}
	photos := make([]PitchPhoto, 0, len(s.photos))
	for _, ph := range s.photos {
		if img, ok := imgs[ph.ObjectID]; ok {
			photos = append(photos, PitchPhoto{ID: ph.ObjectID, Image: img, AddedByMe: ph.AddedByUser == p.UserID})
		}
	}
	status := domain.Status(r.Status)
	author := r.SubmittedBy == p.UserID
	surface, kind := domain.Surface(r.Surface), domain.Kind(r.Kind)
	out := Pitch{
		ID: r.ID, CityID: r.CityID, District: districtOf(city, r.DistrictID), Name: r.Name, Address: r.Address,
		Location: domain.Point{Lat: r.Lat, Lon: r.Lon}, Surface: surface, Kind: kind, Formats: formatsOf(r.Formats),
		HasLighting: r.HasLighting, HasChangingRooms: r.HasChangingRooms, HasParking: r.HasParking,
		Bookable: r.Bookable, Free: r.Free, PricePerHourMinor: r.PricePerHourMinor, Currency: r.Currency, Note: r.Note,
		Shoes: domain.Shoes(surface, kind), Photos: photos, Status: status, MergedIntoID: r.MergedIntoID,
		AddedByMe: author, Version: r.Version, CreatedAt: r.CreatedAt.UTC(),
	}
	if author && status == domain.StatusRejected && r.RejectCode != nil {
		out.Rejection = &Rejection{Code: *r.RejectCode, Comment: r.RejectComment}
	}
	restricted := p.Restricted(RestrictionCaptain)
	captain := p.HasRole(RoleCaptain, ScopeCity, r.CityID)
	out.CanProposeEdit = status == domain.StatusPublished && captain && !r.OwnOpenProposal && !restricted
	// те же права, что у start/attach (canAddPhoto): R13
	out.CanAddPhoto = a.d.Media.Available() && len(s.photos) < domain.MaxPhotos && canAddPhoto(p, r) == nil
	return out, nil
}
