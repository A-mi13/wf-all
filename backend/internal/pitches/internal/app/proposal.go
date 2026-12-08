package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
	"wf/backend/internal/platform/id"
	"wf/backend/internal/platform/page"
)

// Сигнальные ошибки предложений правок; корень переводит их в коды спеки §6.4.
var (
	ErrNotPublished      = errors.New("pitches: поле не опубликовано")                // 409
	ErrEditPendingExists = errors.New("pitches: своё открытое предложение уже есть")  // 409
	ErrNothingToChange   = errors.New("pitches: все присланные значения совпали")     // 422
	ErrProposalNotFound  = errors.New("pitches: предложения нет или оно чужое")       // 404
	ErrProposalClosed    = errors.New("pitches: предложение уже решено или отозвано") // 409
)

// ProposalStatus — статус предложения (enum pitch_edit_status, 0030).
type ProposalStatus string

const (
	ProposalPending   ProposalStatus = "pending"
	ProposalAccepted  ProposalStatus = "accepted"
	ProposalRejected  ProposalStatus = "rejected"
	ProposalWithdrawn ProposalStatus = "withdrawn"
	ProposalClosed    ProposalStatus = "closed"
)

// openProposalKey — частичный уникальный индекс «одно открытое предложение на пару поле — автор» (0030).
const openProposalKey = "pitch_edit_proposals_open_key"

// Proposal — своё предложение правки (схема PitchEditProposal): PitchName — текущее название поля, Changes — только
// изменённые поля в форме хранения (план R3: хранимое читается тем же ParsePatch).
type Proposal struct {
	ID, PitchID uuid.UUID
	PitchName   string
	Changes     domain.Patch
	Status      ProposalStatus
	RejectCode  *string
	Comment     *string
	CreatedAt   time.Time
	DecidedAt   *time.Time
}

// ProposalPage — страница своих предложений; NextCursor nil — конец.
type ProposalPage struct {
	Items      []Proposal
	NextCursor *string
}

// ProposeEdit — предложение правки опубликованного поля (спека §3.4 п. 2). До транзакции: город поля (нет поля —
// ErrNotFound) и geo.City. В одной db.InTx: FOR SHARE поля отдельным оператором (§3.13) → чтение под замком → не
// видно (§3.6) — ErrNotFound → не published — ErrNotPublished → допуск в городе поля и санкция → domain.Diff (пусто —
// ErrNothingToChange) → domain.Merge (правила §3.3 на слитом; 75 км — если точка изменилась, район — если прислан
// значением; город нужен, а не виден — ErrNotFound) → своё открытое уже есть — ErrEditPendingExists → INSERT (pending,
// version 1; 23505 уникального индекса — тот же ErrEditPendingExists: двойной клик с разными ключами) →
// pitches.edit_proposed. Ошибка правила поля — *domain.FieldError (корень отдаёт её по body.changes.<поле>).
func (a *App) ProposeEdit(ctx context.Context, p *auth.Principal, pitchID uuid.UUID, changes domain.Patch) (Proposal, error) {
	cityID, err := pitchesdb.New(a.d.DB).PitchCity(ctx, pitchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, ErrNotFound
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("pitches: город поля: %w", err)
	}
	city, err := a.cityOf(ctx, cityID, "")
	if err != nil {
		return Proposal{}, err
	}
	var out Proposal
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		if _, err := q.SharePitch(ctx, pitchID); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return fmt.Errorf("pitches: замок поля: %w", err)
		}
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
		if domain.Status(row.Status) != domain.StatusPublished {
			return ErrNotPublished
		}
		if err := checkCaptain(p, row.CityID); err != nil {
			return err
		}
		cur := fieldsOf(row)
		diff := domain.Diff(cur, changes)
		if diff.Empty() {
			return ErrNothingToChange
		}
		next, changed, fe := domain.Merge(cur, diff)
		if fe != nil {
			return fe
		}
		locChanged := slices.Contains(changed, domain.NameLocation)
		districtSent := diff.DistrictID.Set && !diff.DistrictID.Null
		if city == nil && (locChanged || districtSent) {
			return ErrNotFound
		}
		if city != nil {
			if err := checkPlace(city, next, locChanged, districtSent); err != nil {
				return err
			}
		}
		if row.OwnOpenProposal {
			return ErrEditPendingExists
		}
		proposalID := id.New()
		created, err := q.InsertProposal(ctx, pitchesdb.InsertProposalParams{ID: proposalID, PitchID: pitchID,
			ProposedBy: p.UserID, Changes: diff.JSON(), Now: a.d.Clock.Now()})
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23505" &&
			pgErr.ConstraintName == openProposalKey {
			return ErrEditPendingExists
		}
		if err != nil {
			return fmt.Errorf("pitches: запись предложения: %w", err)
		}
		if _, err := events.Publish(ctx, EditProposed(ProposalRef{ID: proposalID, Version: 1}, pitchID, row.CityID,
			p.UserID)); err != nil {
			return err
		}
		out = Proposal{ID: proposalID, PitchID: pitchID, PitchName: row.Name, Changes: diff,
			Status: ProposalPending, CreatedAt: created.UTC()}
		return nil
	})
	if err != nil {
		return Proposal{}, err
	}
	return out, nil
}

// WithdrawProposal — отзыв своего предложения (спека §3.4 п. 4). Поле предложения — чтением до замков (чужое или
// нет — ErrProposalNotFound); в одной db.InTx: FOR UPDATE поля (§3.13 п. 1) → FOR UPDATE своего предложения → не
// pending — ErrProposalClosed → withdrawn, decided_at, version + 1. События у отзыва нет (спека §9).
func (a *App) WithdrawProposal(ctx context.Context, userID, proposalID uuid.UUID) (Proposal, error) {
	mine := pitchesdb.MyProposalPitchParams{ID: proposalID, UserID: userID}
	pitchID, err := pitchesdb.New(a.d.DB).MyProposalPitch(ctx, mine)
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, ErrProposalNotFound
	}
	if err != nil {
		return Proposal{}, fmt.Errorf("pitches: своё предложение: %w", err)
	}
	var out Proposal
	err = db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		if _, err := q.LockPitch(ctx, pitchID); err != nil {
			return fmt.Errorf("pitches: замок поля: %w", err)
		}
		status, err := q.LockMyProposal(ctx, pitchesdb.LockMyProposalParams{ID: proposalID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrProposalNotFound
		}
		if err != nil {
			return fmt.Errorf("pitches: замок предложения: %w", err)
		}
		if ProposalStatus(status) != ProposalPending {
			return ErrProposalClosed
		}
		if _, err := q.WithdrawProposal(ctx, pitchesdb.WithdrawProposalParams{ID: proposalID, Now: a.d.Clock.Now()}); err != nil {
			return fmt.Errorf("pitches: отзыв предложения: %w", err)
		}
		row, err := q.ReadMyProposal(ctx, pitchesdb.ReadMyProposalParams{ID: proposalID, UserID: userID})
		if err != nil {
			return fmt.Errorf("pitches: чтение предложения: %w", err)
		}
		out, err = proposalOf(row.ID, row.PitchID, row.PitchName, row.Changes, row.Status, row.RejectCode, row.Comment,
			row.CreatedAt, row.DecidedAt)
		return err
	})
	if err != nil {
		return Proposal{}, err
	}
	return out, nil
}

// ListMyProposals — свои предложения всех статусов с текущим названием поля (спека §3.6 «Мои предложения»): новые
// сверху, курсор page v1 (created_at, id), limit — page.Limit.
func (a *App) ListMyProposals(ctx context.Context, userID uuid.UUID, cursor string, limit int) (ProposalPage, error) {
	n := page.Limit(&limit)
	params := pitchesdb.ListMyProposalsParams{UserID: userID, RowLimit: int64(n + 1)}
	if cursor != "" {
		c, err := page.Decode(cursor)
		if err != nil {
			return ProposalPage{}, err
		}
		params.After, params.AfterAt, params.AfterID = true, c.CreatedAt, c.ID
	}
	rows, err := pitchesdb.New(a.d.DB).ListMyProposals(ctx, params)
	if err != nil {
		return ProposalPage{}, fmt.Errorf("pitches: мои предложения: %w", err)
	}
	var next *string
	if len(rows) > n {
		rows = rows[:n]
		last := rows[n-1]
		c := page.Encode(page.Cursor{CreatedAt: last.CreatedAt, ID: last.ID})
		next = &c
	}
	items := make([]Proposal, 0, len(rows))
	for _, r := range rows {
		pr, err := proposalOf(r.ID, r.PitchID, r.PitchName, r.Changes, r.Status, r.RejectCode, r.Comment, r.CreatedAt,
			r.DecidedAt)
		if err != nil {
			return ProposalPage{}, err
		}
		items = append(items, pr)
	}
	return ProposalPage{Items: items, NextCursor: next}, nil
}

// proposalOf — строка предложения в ответ: changes — тем же ParsePatch (R3); не разобрались — сбой (500): CHECK
// ключей 0030 и запись через Patch.JSON такого не допускают.
func proposalOf(proposalID, pitchID uuid.UUID, pitchName string, changes []byte, status string, rejectCode,
	comment *string, created time.Time, decided *time.Time,
) (Proposal, error) {
	patch, fe := domain.ParsePatch(changes)
	if fe != nil {
		// не %w: *domain.FieldError корень отдал бы клиенту как 422, а это сбой хранимого
		return Proposal{}, fmt.Errorf("pitches: changes предложения %s: %s", proposalID, fe.Error())
	}
	out := Proposal{ID: proposalID, PitchID: pitchID, PitchName: pitchName, Changes: patch,
		Status: ProposalStatus(status), RejectCode: rejectCode, Comment: comment, CreatedAt: created.UTC()}
	if decided != nil {
		d := decided.UTC()
		out.DecidedAt = &d
	}
	return out, nil
}
