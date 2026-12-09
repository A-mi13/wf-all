package app

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/geo"
	"wf/backend/internal/media"
	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/page"
)

// Виды элементов очереди (PitchQueueKind).
const (
	KindNew         = "new"
	KindEdit        = "edit"
	KindPhotos      = "photos"
	KindPhotoReport = "photo_report"
)

// Наборы курсоров админки (page v2): поменял поля сортировки — поменяй имя и Kinds.
const (
	queueSet  = "pitches.queue(since,id)"
	searchSet = "pitches.search(name_normalized,id)"
)

var (
	queueKinds  = []page.Kind{page.KindTime, page.KindUUID}
	searchKinds = []page.Kind{page.KindString, page.KindUUID}
)

// QueueFilter — параметры listPitchQueue: CityID nil — все доступные города; Kind, Flag nil — без фильтра (Flag
// оставляет только элементы new); Q — сырой ввод; Limit — page.Limit; Locale — согласованный язык названий городов
// ("" — язык страны).
type QueueFilter struct {
	CityID     *uuid.UUID
	Kind, Flag *string
	Q, Cursor  string
	Limit      int
	Locale     string
}

// QueuePitch — поле элемента очереди (схема PitchQueuePitch).
type QueuePitch struct {
	ID, CityID     uuid.UUID
	Name, CityName string
}

// QueuePhoto — непросмотренное фото элемента photos (схема PitchQueuePhoto).
type QueuePhoto struct {
	ID        uuid.UUID
	Image     media.Image
	AddedBy   Author
	CreatedAt time.Time
}

// QueueReportedPhoto — фото элемента photo_report (схема PitchQueueReportedPhoto).
type QueueReportedPhoto struct {
	ID    uuid.UUID
	Image media.Image
}

// QueueReason — причина открытых жалоб и их число (схема PitchQueueReason).
type QueueReason struct {
	Code  string
	Count int
}

// QueueItem — элемент очереди (схема PitchQueueItem): набор зависит от Kind, поля другого вида — nil. Комментариев
// жалоб нет ни у одного вида (Р36).
type QueueItem struct {
	Kind        string
	Pitch       QueuePitch
	Author      *Author // new — автор поля, edit — автор предложения
	Since       time.Time
	Flags       []string // только у new
	ProposalID  *uuid.UUID
	Photos      []QueuePhoto        // только у photos
	Photo       *QueueReportedPhoto // только у photo_report
	ReportCount *int
	Reasons     []QueueReason // только у photo_report
}

// QueuePage — страница очереди: NextCursor nil — конец; PhotosAvailable — хранилище файлов подключено.
type QueuePage struct {
	Items           []QueueItem
	NextCursor      *string
	PhotosAvailable bool
}

// scope — города, доступные сотруднику с правом perm: all — глобальная роль; иначе — копия городов модератора
// (не-nil срез: модератор без городов не видит ничего, а не всё).
func scope(st *auth.Staff, perm string) (all bool, cities []uuid.UUID) {
	if st.Grant(perm) == auth.GrantAllow {
		return true, []uuid.UUID{}
	}
	return false, append(make([]uuid.UUID, 0, len(st.CityIDs)), st.CityIDs...)
}

// normQuery — форма поиска q (R7): NUL выбрасывается до SQL (не буква и не цифра — normalize_text выбросил бы его сам,
// а текстовый параметр с NUL Postgres отвергает), затем NormalizeQuery (NFKC — ключ name_normalized, 0031); пусто —
// ErrBadQuery; пустой ввод — без фильтра (nil). Невалидный UTF-8 (?q=%FF — валидатор контракта его пропускает) —
// тоже ErrBadQuery до SQL: Postgres отвергает такую строку параметра (22021 — было бы 500).
func normQuery(ctx context.Context, q *pitchesdb.Queries, raw string) (*string, error) {
	if raw == "" {
		return nil, nil
	}
	if !utf8.ValidString(raw) {
		return nil, ErrBadQuery
	}
	norm, err := q.NormalizeQuery(ctx, strings.ReplaceAll(raw, "\x00", ""))
	if err != nil {
		return nil, fmt.Errorf("pitches: поиск: %w", err)
	}
	if norm == "" {
		return nil, ErrBadQuery
	}
	return &norm, nil
}

// Queue — listPitchQueue (§7.2, §3.5.1–§3.5.2, §7.4): четыре вида одним запросом с общим порядком «старые сверху» и
// курсором (since, id); модератор — только свои города (CityID вне скоупа — пустая страница); флаги — у new, no_photo
// и элементы фото — только при хранилище. Подробности страницы — в том же снимке; изображения — одним media.Images.
func (a *Admin) Queue(ctx context.Context, st *auth.Staff, f QueueFilter) (QueuePage, error) {
	if err := staffFor(st, PermRead); err != nil {
		return QueuePage{}, err
	}
	all, cities := scope(st, PermRead)
	limit := page.Limit(&f.Limit)
	available := a.d.Media.Available()
	params := pitchesdb.QueuePageParams{Kind: f.Kind, Flag: f.Flag, RowLimit: int64(limit + 1),
		RadiusM: domain.DuplicateRadiusM, PhotosAvailable: available, FarM: domain.FarFlagM, AllCities: all,
		CityIds: cities, CityID: f.CityID}
	if f.Cursor != "" {
		k, err := page.DecodeKeyset(f.Cursor, queueSet, queueKinds...)
		if err != nil {
			return QueuePage{}, err
		}
		params.After, params.AfterSince, params.AfterID = true, k.Values[0].(time.Time), k.Values[1].(uuid.UUID)
	}
	var (
		rows    []pitchesdb.QueuePageRow
		pitches map[uuid.UUID]pitchesdb.QueuePitchesRow
		authors map[uuid.UUID]pitchesdb.QueueProposalAuthorsRow
		photos  map[uuid.UUID][]pitchesdb.QueueUnreviewedPhotosRow
		reasons map[uuid.UUID][]pitchesdb.QueueReportReasonsRow
		more    bool
	)
	err := a.snapshotTx(ctx, func(tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		var err error
		if params.Q, err = normQuery(ctx, q, f.Q); err != nil {
			return err
		}
		if rows, err = q.QueuePage(ctx, params); err != nil {
			return fmt.Errorf("pitches: очередь: %w", err)
		}
		if more = len(rows) > limit; more {
			rows = rows[:limit]
		}
		pitches, authors, photos, reasons, err = queueDetails(ctx, q, rows)
		return err
	})
	if err != nil {
		return QueuePage{}, err
	}
	out := QueuePage{Items: make([]QueueItem, 0, len(rows)), PhotosAvailable: available}
	if more {
		last := rows[len(rows)-1]
		c := page.EncodeKeyset(page.Keyset{Set: queueSet, Values: []any{last.Since, last.ItemID}}, queueKinds...)
		out.NextCursor = &c
	}
	imgs, err := a.queueImages(ctx, rows, photos)
	if err != nil {
		return QueuePage{}, err
	}
	cache := map[uuid.UUID]*geo.CityDetails{}
	for _, r := range rows {
		p := pitches[r.PitchID]
		_, cityName, err := a.cityName(ctx, p.CityID, p.CityName, f.Locale, cache)
		if err != nil {
			return QueuePage{}, err
		}
		it := QueueItem{Kind: r.Kind, Pitch: QueuePitch{ID: p.ID, CityID: p.CityID, Name: p.Name, CityName: cityName},
			Since: r.Since.UTC(), Flags: append([]string{}, r.Flags...)}
		switch r.Kind {
		case KindNew:
			au := authorOf(p.SubmittedBy, p.Nickname, p.Deleted)
			it.Author = &au
		case KindEdit:
			e := authors[r.ItemID]
			au := authorOf(e.ProposedBy, e.Nickname, e.Deleted)
			it.Author, it.ProposalID = &au, &r.ItemID
		case KindPhotos:
			it.Photos = []QueuePhoto{}
			for _, ph := range photos[r.PitchID] {
				if img, ok := imgs[ph.ObjectID]; ok {
					it.Photos = append(it.Photos, QueuePhoto{ID: ph.ObjectID, Image: img,
						AddedBy: authorOf(ph.AddedByUser, ph.Nickname, ph.Deleted), CreatedAt: ph.CreatedAt.UTC()})
				}
			}
		case KindPhotoReport:
			img, ok := imgs[r.ItemID]
			if !ok {
				continue // объекта нет в media — показывать нечего
			}
			it.Photo = &QueueReportedPhoto{ID: r.ItemID, Image: img}
			it.Reasons = []QueueReason{}
			n := 0
			for _, rr := range reasons[r.ItemID] {
				it.Reasons = append(it.Reasons, QueueReason{Code: rr.ReasonCode, Count: int(rr.Reports)})
				n += int(rr.Reports)
			}
			it.ReportCount = &n
		}
		out.Items = append(out.Items, it)
	}
	return out, nil
}

// queueDetails — подробности страницы очереди в том же снимке: поля, авторы предложений, непросмотренные фото полей
// элементов photos и причины жалоб элементов photo_report (без комментариев).
func queueDetails(ctx context.Context, q *pitchesdb.Queries, rows []pitchesdb.QueuePageRow) (
	map[uuid.UUID]pitchesdb.QueuePitchesRow, map[uuid.UUID]pitchesdb.QueueProposalAuthorsRow,
	map[uuid.UUID][]pitchesdb.QueueUnreviewedPhotosRow, map[uuid.UUID][]pitchesdb.QueueReportReasonsRow, error,
) {
	var pitchIDs, proposalIDs, photoPitches, reportPhotos []uuid.UUID
	for _, r := range rows {
		pitchIDs = append(pitchIDs, r.PitchID)
		switch r.Kind {
		case KindEdit:
			proposalIDs = append(proposalIDs, r.ItemID)
		case KindPhotos:
			photoPitches = append(photoPitches, r.PitchID)
		case KindPhotoReport:
			reportPhotos = append(reportPhotos, r.ItemID)
		}
	}
	pitches := map[uuid.UUID]pitchesdb.QueuePitchesRow{}
	authors := map[uuid.UUID]pitchesdb.QueueProposalAuthorsRow{}
	photos := map[uuid.UUID][]pitchesdb.QueueUnreviewedPhotosRow{}
	reasons := map[uuid.UUID][]pitchesdb.QueueReportReasonsRow{}
	if len(rows) == 0 {
		return pitches, authors, photos, reasons, nil
	}
	ps, err := q.QueuePitches(ctx, pitchIDs)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("pitches: поля очереди: %w", err)
	}
	for _, p := range ps {
		pitches[p.ID] = p
	}
	if len(proposalIDs) > 0 {
		as, err := q.QueueProposalAuthors(ctx, proposalIDs)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("pitches: авторы предложений: %w", err)
		}
		for _, a := range as {
			authors[a.ID] = a
		}
	}
	if len(photoPitches) > 0 {
		phs, err := q.QueueUnreviewedPhotos(ctx, photoPitches)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("pitches: новые фото: %w", err)
		}
		for _, ph := range phs {
			photos[ph.PitchID] = append(photos[ph.PitchID], ph)
		}
	}
	if len(reportPhotos) > 0 {
		rs, err := q.QueueReportReasons(ctx, reportPhotos)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("pitches: причины жалоб: %w", err)
		}
		for _, r := range rs {
			reasons[r.ObjectID] = append(reasons[r.ObjectID], r)
		}
	}
	return pitches, authors, photos, reasons, nil
}

// queueImages — изображения страницы одним media.Images: фото элементов photos и photo_report.
func (a *Admin) queueImages(ctx context.Context, rows []pitchesdb.QueuePageRow,
	photos map[uuid.UUID][]pitchesdb.QueueUnreviewedPhotosRow,
) (map[uuid.UUID]media.Image, error) {
	var ids []uuid.UUID
	for _, r := range rows {
		switch r.Kind {
		case KindPhotos:
			for _, ph := range photos[r.PitchID] {
				ids = append(ids, ph.ObjectID)
			}
		case KindPhotoReport:
			ids = append(ids, r.ItemID)
		}
	}
	return a.images(ctx, ids)
}

// Search — searchPitchesAdmin (§7.2, R7): поля города по названию и статусу, порядок (name_normalized, id), курсор
// page v2; город вне скоупа модератора — пустая страница (не ошибка). q и курсор проверяются раньше скоупа: ответ
// 400 не зависит от города.
func (a *Admin) Search(ctx context.Context, st *auth.Staff, f AdminSearch) (AdminSummaryPage, error) {
	if err := staffFor(st, PermRead); err != nil {
		return AdminSummaryPage{}, err
	}
	limit := page.Limit(&f.Limit)
	params := pitchesdb.SearchPitchesParams{CityID: f.CityID, Statuses: strs(f.Statuses), RowLimit: int64(limit + 1)}
	if f.Cursor != "" {
		k, err := page.DecodeKeyset(f.Cursor, searchSet, searchKinds...)
		if err != nil {
			return AdminSummaryPage{}, err
		}
		params.After, params.AfterName, params.AfterID = true, k.Values[0].(string), k.Values[1].(uuid.UUID)
	}
	q := pitchesdb.New(a.d.DB)
	var err error
	if params.Q, err = normQuery(ctx, q, f.Q); err != nil {
		return AdminSummaryPage{}, err
	}
	out := AdminSummaryPage{Items: []AdminPitchSummary{}}
	if st.Decide(PermRead, f.CityID) != auth.Allow {
		return out, nil
	}
	rows, err := q.SearchPitches(ctx, params)
	if err != nil {
		return AdminSummaryPage{}, fmt.Errorf("pitches: поиск сотрудника: %w", err)
	}
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[limit-1]
		c := page.EncodeKeyset(page.Keyset{Set: searchSet, Values: []any{deref(last.NameNormalized), last.ID}},
			searchKinds...)
		out.NextCursor = &c
	}
	for _, r := range rows {
		out.Items = append(out.Items, AdminPitchSummary{ID: r.ID, CityID: r.CityID, Name: r.Name, Address: r.Address,
			Status: domain.Status(r.Status), Location: domain.Point{Lat: r.Lat, Lon: r.Lon}, Version: r.Version})
	}
	return out, nil
}
