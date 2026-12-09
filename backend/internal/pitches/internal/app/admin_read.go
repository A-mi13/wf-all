package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wf/backend/internal/geo"
	"wf/backend/internal/identity"
	"wf/backend/internal/media"
	"wf/backend/internal/media/intx"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/clock"
)

// Админские сценарии pitches (спека §7.1–§7.2, §7.4; план Task 8 — чтения): очередь, поиск, карточка поля,
// предложение, жалобы на фото. Сотрудник — параметр st (ручка берёт его из auth.StaffFrom): сессия не active, под
// Reauth или права нет вовсе — ErrForbidden (403, как конвейер); объект чужого города модератора (Decide != Allow) —
// тот же 404, что и несуществующий, с той же работой с базой. Списки модератора — только его города.

// Права админки (platform/perm).
const (
	PermRead             = "pitches.pitches.read"
	PermModerate         = "pitches.pitches.moderate"
	PermMerge            = "pitches.pitches.merge"
	PermPhotoReportsRead = "pitches.photo_reports.read"
)

// Флаги поля (§7.4, PitchQueueFlag) — считаются при чтении.
const (
	FlagDuplicateNearby = "duplicate_nearby"
	FlagNoPhoto         = "no_photo"
	FlagFarFromCenter   = "far_from_center"
)

// ErrForbidden — у сотрудника нет права (или сессия не дошла до active): 403 auth.forbidden.
var ErrForbidden = errors.New("pitches: нет права у сотрудника")

// AdminDeps — зависимости админских сценариев (cmd/admin-api: пул роли admin, тот же media-кит, связь «сотрудник →
// игрок»).
type AdminDeps struct {
	DB         *pgxpool.Pool
	Clock      clock.Clock
	Geo        geo.Service
	Media      media.Service
	MediaTx    *intx.Tx
	StaffLinks identity.StaffLinks
}

// Admin — админские сценарии pitches; общие помощники (город, изображения, чтение) — у App.
type Admin struct {
	*App
	links identity.StaffLinks
}

// NewAdmin — сборка; без пула, часов, geo, media, media/intx или StaffLinks — паника (ошибка сборки, отказ старта).
func NewAdmin(d AdminDeps) *Admin {
	if d.StaffLinks == nil {
		panic("pitches: NewAdmin без StaffLinks")
	}
	return &Admin{App: New(Deps{DB: d.DB, Clock: d.Clock, Geo: d.Geo, Media: d.Media, MediaTx: d.MediaTx}),
		links: d.StaffLinks}
}

// Author — игрок — автор поля, предложения или фото (схема PitchAuthor): у удалённого Nickname nil.
type Author struct {
	UserID   uuid.UUID
	Nickname *string
	Deleted  bool
}

// AdminPhoto — живое фото в карточке (схема AdminPitchPhoto).
type AdminPhoto struct {
	ID         uuid.UUID
	Image      media.Image
	AddedBy    Author
	CreatedAt  time.Time
	ReviewedAt *time.Time
}

// Similar — похожее поле в 150 м (схема AdminPitchSimilar).
type Similar struct {
	ID        uuid.UUID
	Name      string
	Status    domain.Status
	DistanceM int
}

// OpenProposalRef — открытое предложение поля (схема AdminPitchProposalRef).
type OpenProposalRef struct {
	ID        uuid.UUID
	Author    Author
	CreatedAt time.Time
}

// PitchDecision — решение модератора по полю (схема AdminPitchDecision).
type PitchDecision struct {
	ReviewedAt      *time.Time
	ReviewedByLabel *string
	RejectCode      *string
	RejectComment   *string
	ClosedAt        *time.Time
	CloseCode       *string
}

// AdminPitch — карточка поля для сотрудника (схема AdminPitch).
type AdminPitch struct {
	ID, CityID                                uuid.UUID
	CityName                                  string
	District                                  *District
	Name, Address                             string
	Location                                  domain.Point
	Surface                                   domain.Surface
	Kind                                      domain.Kind
	Formats                                   []domain.Format
	HasLighting, HasChangingRooms, HasParking bool
	Bookable, Free                            bool
	PricePerHourMinor                         *int64
	Currency                                  *string
	CityCurrency                              string // валюта страны города (geo_read_city_settings): в ней сохранится новая цена
	Note                                      *string
	Status                                    domain.Status
	MergedIntoID                              *uuid.UUID
	Author                                    Author
	Photos                                    []AdminPhoto
	PhotosAvailable                           bool
	Flags                                     []string
	Similar                                   []Similar
	OpenProposals                             []OpenProposalRef
	Decision                                  PitchDecision
	CanMerge                                  bool
	Version                                   int64
	CreatedAt, UpdatedAt                      time.Time
}

// AdminPitchSummary — поле в поиске админки (схема AdminPitchSummary).
type AdminPitchSummary struct {
	ID, CityID    uuid.UUID
	Name, Address string
	Status        domain.Status
	Location      domain.Point
	Version       int64
}

// AdminSummaryPage — страница поиска; NextCursor nil — конец.
type AdminSummaryPage struct {
	Items      []AdminPitchSummary
	NextCursor *string
}

// AdminSearch — параметры searchPitchesAdmin (R7): Q — сырой ввод; Statuses пусто — все; курсор — как у списка
// города (R2), Limit — page.Limit (≤ 100).
type AdminSearch struct {
	CityID   uuid.UUID
	Q        string
	Statuses []domain.Status
	Cursor   string
	Limit    int
}

// AdminProposal — предложение для сотрудника (схема AdminPitchEditProposal): Rows — только отличающиеся от текущих.
type AdminProposal struct {
	ID, PitchID, CityID uuid.UUID
	CityCurrency        string // валюта страны города: в ней показывать и сохранять предложенную цену
	PitchName           string
	PitchVersion        int64
	Status              ProposalStatus
	Author              Author
	Rows                []domain.EditRow
	CreatedAt           time.Time
	DecidedAt           *time.Time
	RejectCode          *string
	Comment             *string
}

// PhotoReport — открытая жалоба на фото (схема PitchPhotoReport): без жалобщика; CreatedAt — с микросекундами базы.
type PhotoReport struct {
	ReasonCode string
	Comment    *string
	CreatedAt  time.Time
}

// staffFor — сотрудник с правом perm (allow или scoped) в активной сессии, иначе ErrForbidden.
func staffFor(st *auth.Staff, perm string) error {
	if st == nil || st.Stage != auth.StageActive || st.Reauth {
		return ErrForbidden
	}
	if g := st.Grant(perm); g != auth.GrantAllow && g != auth.GrantScoped {
		return ErrForbidden
	}
	return nil
}

// snapshotTx — чтения одного снимка (REPEATABLE READ, только чтение): страница и её подробности согласованы.
func (a *Admin) snapshotTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, a.d.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}

// cityName — название города на языке сотрудника; город не виден geo (страна выключена) — каноническое из строки.
func (a *Admin) cityName(ctx context.Context, cityID uuid.UUID, canonical, locale string,
	cache map[uuid.UUID]*geo.CityDetails,
) (*geo.CityDetails, string, error) {
	c, ok := cache[cityID]
	if !ok {
		var err error
		if c, err = a.cityOf(ctx, cityID, locale); err != nil {
			return nil, "", err
		}
		cache[cityID] = c
	}
	if c == nil {
		return nil, canonical, nil
	}
	return c, c.Name, nil
}

func authorOf(id uuid.UUID, nick string, deleted bool) Author {
	if deleted {
		return Author{UserID: id, Deleted: true}
	}
	return Author{UserID: id, Nickname: &nick}
}

// Pitch — getPitchAdmin (§7.2): карточка поля любого статуса в одном снимке; нет поля или чужой город модератора —
// ErrNotFound. Фото — только при хранилище (иначе пусто), изображения — media.Images после снимка; флаги §7.4 — из
// похожих (duplicate_nearby), живых фото (no_photo, только при хранилище) и расстояния до центра (far_from_center).
func (a *Admin) Pitch(ctx context.Context, st *auth.Staff, pitchID uuid.UUID, locale string) (AdminPitch, error) {
	if err := staffFor(st, PermRead); err != nil {
		return AdminPitch{}, err
	}
	var (
		row       pitchesdb.AdminReadPitchRow
		photos    []pitchesdb.AdminPitchPhotosRow
		similar   []pitchesdb.SimilarPitchesRow
		proposals []pitchesdb.OpenProposalsRow
	)
	err := a.snapshotTx(ctx, func(tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		var err error
		row, err = q.AdminReadPitch(ctx, pitchID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("pitches: карточка сотрудника: %w", err)
		}
		if st.Decide(PermRead, row.CityID) != auth.Allow {
			return ErrNotFound
		}
		if photos, err = q.AdminPitchPhotos(ctx, pitchID); err != nil {
			return fmt.Errorf("pitches: фото карточки: %w", err)
		}
		if similar, err = q.SimilarPitches(ctx, pitchesdb.SimilarPitchesParams{Lon: row.Lon, Lat: row.Lat,
			CityID: row.CityID, RadiusM: domain.DuplicateRadiusM, ID: pitchID}); err != nil {
			return fmt.Errorf("pitches: похожие: %w", err)
		}
		if proposals, err = q.OpenProposals(ctx, pitchID); err != nil {
			return fmt.Errorf("pitches: открытые предложения: %w", err)
		}
		return nil
	})
	if err != nil {
		return AdminPitch{}, err
	}
	city, cityName, err := a.cityName(ctx, row.CityID, row.CityName, locale, map[uuid.UUID]*geo.CityDetails{})
	if err != nil {
		return AdminPitch{}, err
	}
	available := a.d.Media.Available()
	out := AdminPitch{
		ID: row.ID, CityID: row.CityID, CityName: cityName, District: districtOf(city, row.DistrictID),
		Name: row.Name, Address: row.Address, Location: domain.Point{Lat: row.Lat, Lon: row.Lon},
		Surface: domain.Surface(row.Surface), Kind: domain.Kind(row.Kind), Formats: formatsOf(row.Formats),
		HasLighting: row.HasLighting, HasChangingRooms: row.HasChangingRooms, HasParking: row.HasParking,
		Bookable: row.Bookable, Free: row.Free, PricePerHourMinor: row.PricePerHourMinor, Currency: row.Currency,
		CityCurrency: row.CityCurrency, Note: row.Note, Status: domain.Status(row.Status), MergedIntoID: row.MergedIntoID,
		Author: authorOf(row.SubmittedBy, row.Nickname, row.Deleted), Photos: []AdminPhoto{},
		PhotosAvailable: available, Flags: []string{}, Similar: make([]Similar, 0, len(similar)),
		OpenProposals: make([]OpenProposalRef, 0, len(proposals)),
		Decision: PitchDecision{ReviewedAt: utcPtr(row.ReviewedAt), ReviewedByLabel: row.ReviewedByLabel,
			RejectCode: row.RejectCode, RejectComment: row.RejectComment, ClosedAt: utcPtr(row.ClosedAt),
			CloseCode: row.CloseCode},
		CanMerge: st.Grant(PermMerge) != auth.GrantDeny, Version: row.Version,
		CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(),
	}
	if available {
		ids := make([]uuid.UUID, 0, len(photos))
		for _, ph := range photos {
			ids = append(ids, ph.ObjectID)
		}
		imgs, err := a.images(ctx, ids)
		if err != nil {
			return AdminPitch{}, err
		}
		for _, ph := range photos {
			if img, ok := imgs[ph.ObjectID]; ok {
				out.Photos = append(out.Photos, AdminPhoto{ID: ph.ObjectID, Image: img,
					AddedBy: authorOf(ph.AddedByUser, ph.Nickname, ph.Deleted), CreatedAt: ph.CreatedAt.UTC(),
					ReviewedAt: utcPtr(ph.ReviewedAt)})
			}
		}
	}
	for _, s := range similar {
		out.Similar = append(out.Similar, Similar{ID: s.ID, Name: s.Name, Status: domain.Status(s.Status),
			DistanceM: int(math.Round(s.DistanceM))})
	}
	for _, p := range proposals {
		out.OpenProposals = append(out.OpenProposals, OpenProposalRef{ID: p.ID,
			Author: authorOf(p.ProposedBy, p.Nickname, p.Deleted), CreatedAt: p.CreatedAt.UTC()})
	}
	// флаги §7.4 в порядке перечисления контракта
	if len(similar) > 0 {
		out.Flags = append(out.Flags, FlagDuplicateNearby)
	}
	if available && len(photos) == 0 {
		out.Flags = append(out.Flags, FlagNoPhoto)
	}
	if row.CenterDistanceM > domain.FarFlagM {
		out.Flags = append(out.Flags, FlagFarFromCenter)
	}
	return out, nil
}

// Proposal — getPitchEditProposalAdmin (§7.2): предложение и строки «сейчас · предлагают» к текущему состоянию поля
// в одном снимке (§3.4 п. 3: совпавшие скрыты); нет или чужой город модератора — ErrProposalNotFound. Хранимые changes
// не разобрались — сбой (500).
func (a *Admin) Proposal(ctx context.Context, st *auth.Staff, proposalID uuid.UUID) (AdminProposal, error) {
	if err := staffFor(st, PermRead); err != nil {
		return AdminProposal{}, err
	}
	var (
		row pitchesdb.AdminReadProposalRow
		cur pitchesdb.ReadPitchRow
	)
	err := a.snapshotTx(ctx, func(tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		var err error
		row, err = q.AdminReadProposal(ctx, proposalID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrProposalNotFound
		}
		if err != nil {
			return fmt.Errorf("pitches: предложение для сотрудника: %w", err)
		}
		if st.Decide(PermRead, row.CityID) != auth.Allow {
			return ErrProposalNotFound
		}
		cur, err = readRow(ctx, tx, row.PitchID, uuid.Nil)
		return err
	})
	if err != nil {
		return AdminProposal{}, err
	}
	patch, fe := domain.ParsePatch(row.Changes)
	if fe != nil {
		return AdminProposal{}, fmt.Errorf("pitches: хранимые changes предложения %s: %s %s", row.ID, fe.Field, fe.Rule)
	}
	return AdminProposal{
		ID: row.ID, PitchID: row.PitchID, CityID: row.CityID, CityCurrency: row.CityCurrency, PitchName: row.PitchName,
		PitchVersion: row.PitchVersion, Status: ProposalStatus(row.Status),
		Author: authorOf(row.ProposedBy, row.Nickname, row.Deleted), Rows: domain.EditRows(fieldsOf(cur), patch),
		CreatedAt: row.CreatedAt.UTC(), DecidedAt: utcPtr(row.DecidedAt), RejectCode: row.RejectCode,
		Comment: row.Comment,
	}, nil
}

// PhotoReports — listPitchPhotoReports (§3.5.2, Р36): право pitches.photo_reports.read в городе поля (нет права —
// ErrForbidden; поле чужого города модератора или нет поля — ErrNotFound; фото нет у поля или оно не живое —
// ErrPhotoNotFound); открытые жалобы старые первыми, без жалобщика.
func (a *Admin) PhotoReports(ctx context.Context, st *auth.Staff, pitchID, photoID uuid.UUID) ([]PhotoReport, error) {
	if err := staffFor(st, PermPhotoReportsRead); err != nil {
		return nil, err
	}
	var rows []pitchesdb.OpenPhotoReportsRow
	err := a.snapshotTx(ctx, func(tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		cityID, err := q.PitchCity(ctx, pitchID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("pitches: город поля: %w", err)
		}
		if st.Decide(PermPhotoReportsRead, cityID) != auth.Allow {
			return ErrNotFound
		}
		live, err := q.LivePhotoOfPitch(ctx, pitchesdb.LivePhotoOfPitchParams{ObjectID: photoID, PitchID: pitchID})
		if err != nil {
			return fmt.Errorf("pitches: фото поля: %w", err)
		}
		if !live {
			return ErrPhotoNotFound
		}
		if rows, err = q.OpenPhotoReports(ctx, photoID); err != nil {
			return fmt.Errorf("pitches: жалобы на фото: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]PhotoReport, 0, len(rows))
	for _, r := range rows {
		out = append(out, PhotoReport{ReasonCode: r.ReasonCode, Comment: r.Comment, CreatedAt: r.CreatedAt.UTC()})
	}
	return out, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
