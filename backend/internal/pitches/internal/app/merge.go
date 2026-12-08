package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wf/backend/internal/pitches/internal/domain"
	"wf/backend/internal/pitches/internal/store/pitchesdb"
	"wf/backend/internal/platform/approvals"
	"wf/backend/internal/platform/audit"
	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/db"
	"wf/backend/internal/platform/events"
)

// Слияние дублей вдвоём (спека §3.10, §4, §9; план Task 10, R8, R9, П5): запрос — RequestMerge (одна db.InTx ручки:
// чтение пары без замка, проверки, запрос approvals); исполнение — действие pitches.merge (execMerge под savepoint
// approvals, подтверждающий — другой админ или владелец). Замки исполнителя — §3.13: оба поля FOR UPDATE по
// возрастанию id (встречное слияние B→A ждёт тот же первый замок, а не держит второй — без 40P01), всё прочее — под
// ними. Своих кодов отказа у исполнителя нет: версия в payload ловит любое изменение полей после запроса — ErrStale.

// ActionMerge — действие «вдвоём» в реестре подтверждений.
const ActionMerge = "pitches.merge"

// ActionMerged — действие журнала исполнения слияния.
const ActionMerged = "pitches.merged"

const (
	auditKeyMergedInto  = "merged_into_id"
	auditKeyInitiatorID = "initiator_id"
	auditKeyApprovalID  = "approval_id"
)

// Сигнальные ошибки слияния; корень переводит их в коды контракта admin (R10).
var (
	ErrConfirmMismatch = errors.New("pitches: подтверждение не совпало с названием исходного поля") // 422
	ErrMergeInvalid    = errors.New("pitches: пару слить нельзя")                                   // 422
	// errBadMergePayload — payload не той формы или версии: сбой (откат, запрос pending), не бизнес-отказ
	errBadMergePayload = errors.New("pitches: payload pitches.merge не той формы")
)

// MergeInput — тело mergePitch: основное поле, версии обоих из карточек, подтверждение названием исходного, код
// причины и комментарий ("" — нет).
type MergeInput struct {
	IntoID                       uuid.UUID
	SourceVersion, TargetVersion int64
	Confirm, ReasonCode, Comment string
}

// mergePayload — payload pitches.merge (R9, v = 1): инициатор (approvals.Initiator — его читают проверка инициатора и
// хук замка акторов staff), пара, город (Target), версии, код и комментарий. Названий полей нет.
type mergePayload struct {
	V int `json:"v"`
	approvals.Initiator
	SourceID      uuid.UUID `json:"source_id"`
	TargetID      uuid.UUID `json:"target_id"`
	CityID        uuid.UUID `json:"city_id"`
	SourceVersion int64     `json:"source_version"`
	TargetVersion int64     `json:"target_version"`
	ReasonCode    string    `json:"reason_code,omitempty"`
	Comment       *string   `json:"comment,omitempty"`
}

// mergeable — пара по статусам (§3.10 п. 2, §4): исходное published или pending, основное published, один город, не
// само исходное.
func mergeable(sourceID, targetID uuid.UUID, src, tgt pitchesdb.MergeSideRow) bool {
	s := domain.Status(src.Status)
	return sourceID != targetID && (s == domain.StatusPublished || s == domain.StatusPending) &&
		domain.Status(tgt.Status) == domain.StatusPublished && src.CityID == tgt.CityID
}

// RequestMerge — mergePitch (§3.10 п. 2–4): право merge не deny (иначе ErrForbidden — 403, как конвейер); комментарий
// (other — обязателен, ≤ 1000); одна db.InTx: исходное без замка (нет — ErrNotFound) → основное (нет — ErrMergeInvalid)
// → пара (ErrMergeInvalid) → confirm против ключа названия исходного (NUL выбрасывается до SQL, как в q; ErrConfirm-
// Mismatch) → версии (ErrVersionConflict) → approvals.Request (аудит запроса пишет платформа). Поле не меняется.
func (a *Admin) RequestMerge(ctx context.Context, act Actor, sourceID uuid.UUID, in MergeInput,
	svc *approvals.Service, m approvals.Meta,
) (approvals.Approval, error) {
	st := act.Staff
	if st == nil || st.Stage != auth.StageActive || st.Reauth || st.Grant(PermMerge) == auth.GrantDeny {
		return approvals.Approval{}, ErrForbidden
	}
	comment, fe := domain.CheckDecisionComment(in.ReasonCode, in.Comment)
	if fe != nil {
		return approvals.Approval{}, fe
	}
	confirm := strings.ReplaceAll(in.Confirm, "\x00", "")
	var ap approvals.Approval
	err := db.InTx(ctx, a.d.DB, func(ctx context.Context, tx pgx.Tx) error {
		q := pitchesdb.New(tx)
		src, err := q.MergeSide(ctx, pitchesdb.MergeSideParams{Confirm: confirm, ID: sourceID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("pitches: исходное поле слияния: %w", err)
		}
		tgt, err := q.MergeSide(ctx, pitchesdb.MergeSideParams{ID: in.IntoID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrMergeInvalid
		}
		if err != nil {
			return fmt.Errorf("pitches: основное поле слияния: %w", err)
		}
		switch {
		case !mergeable(sourceID, in.IntoID, src, tgt):
			return ErrMergeInvalid
		case !src.Confirmed:
			return ErrConfirmMismatch
		case src.Version != in.SourceVersion || tgt.Version != in.TargetVersion:
			return ErrVersionConflict
		}
		ap, err = svc.Request(ctx, tx, st, st.Label, m, ActionMerge, mergePayload{V: 1,
			Initiator: approvals.InitiatorOf(st), SourceID: sourceID, TargetID: in.IntoID, CityID: src.CityID,
			SourceVersion: src.Version, TargetVersion: tgt.Version, ReasonCode: in.ReasonCode, Comment: comment})
		return err
	})
	return ap, err
}

// MergeAction — действие pitches.merge для реестра подтверждений (регистрирует pitches/admin в сборке admin-api до
// reg.Validate): право pitches.pitches.merge, цели-сотрудника нет, город — из payload (R9); учётки инициатора и
// подтверждающего перепроверяет хук staff (LockActors, R21).
func (a *Admin) MergeAction() approvals.Action {
	return approvals.Action{Name: ActionMerge, Permission: PermMerge, LockActors: true, Exec: a.execMerge,
		Target: func(raw json.RawMessage) (uuid.UUID, uuid.UUID) {
			var p mergePayload
			if err := json.Unmarshal(raw, &p); err != nil {
				return uuid.Nil, uuid.Nil
			}
			return uuid.Nil, p.CityID
		}}
}

// execMerge — исполнитель pitches.merge (§3.10 п. 5) под savepoint платформы, approver — подтверждающий с подписью
// решения. LockPitch обоих по возрастанию id → версии и статусы пары как при запросе, иначе ErrStale (failed,
// platform.approval_stale) → исходное merged (merged_into_id, version + 1; reviewed_* не трогаются) → строки фото
// удалены, объекты откреплены (Р20) → открытые предложения closed и edit_decided {closed} → событие merged → аудит
// pitches.merged от подтверждающего (инициатор и approval_id — в after, комментарий — в reason).
func (a *Admin) execMerge(ctx context.Context, tx pgx.Tx, raw json.RawMessage, approver *auth.Staff) error {
	var p mergePayload
	if err := json.Unmarshal(raw, &p); err != nil || p.V != 1 || p.SourceID == uuid.Nil || p.TargetID == uuid.Nil {
		return fmt.Errorf("%w: v%d: %w", errBadMergePayload, p.V, err)
	}
	q := pitchesdb.New(tx)
	first, second := p.SourceID, p.TargetID
	if second.String() < first.String() {
		first, second = second, first
	}
	for _, id := range []uuid.UUID{first, second} {
		if _, err := q.LockPitch(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return approvals.ErrStale // строки полей не удаляются (grants) — сюда не дойти
		} else if err != nil {
			return fmt.Errorf("pitches: замок поля слияния: %w", err)
		}
	}
	src, err := q.MergeSide(ctx, pitchesdb.MergeSideParams{ID: p.SourceID})
	if err != nil {
		return fmt.Errorf("pitches: исходное поле слияния: %w", err)
	}
	tgt, err := q.MergeSide(ctx, pitchesdb.MergeSideParams{ID: p.TargetID})
	if err != nil {
		return fmt.Errorf("pitches: основное поле слияния: %w", err)
	}
	if src.Version != p.SourceVersion || tgt.Version != p.TargetVersion || !mergeable(p.SourceID, p.TargetID, src, tgt) {
		return approvals.ErrStale
	}
	now := a.d.Clock.Now()
	v, err := q.MarkMerged(ctx, pitchesdb.MarkMergedParams{IntoID: p.TargetID, Now: now, ID: p.SourceID})
	if err != nil {
		return fmt.Errorf("pitches: слияние: %w", err)
	}
	objs, err := q.DeletePitchPhotos(ctx, p.SourceID)
	if err != nil {
		return fmt.Errorf("pitches: фото слитого: %w", err)
	}
	for _, oid := range objs {
		if err := a.d.MediaTx.DetachInTx(ctx, tx, oid, photoOwner(p.SourceID)); err != nil {
			return err
		}
	}
	closed, err := q.CloseOpenProposals(ctx, pitchesdb.CloseOpenProposalsParams{Now: now, PitchID: p.SourceID})
	if err != nil {
		return fmt.Errorf("pitches: предложения слитого поля: %w", err)
	}
	for _, c := range closed {
		if _, err := events.Publish(ctx, EditDecided(ProposalRef{ID: c.ID, Version: c.Version}, p.SourceID,
			c.ProposedBy, DecisionClosed, nil)); err != nil {
			return err
		}
	}
	if _, err := events.Publish(ctx, Merged(PitchRef{ID: p.SourceID, CityID: src.CityID, Version: v},
		p.TargetID)); err != nil {
		return err
	}
	approvalID, _ := approvals.ApprovalIDFrom(ctx)
	e := entry(ctx, approver, ActionMerged, objectPitch, p.SourceID, src.CityID)
	e.Before = map[string]any{auditKeyStatus: src.Status, auditKeyVersion: src.Version}
	after := map[string]any{auditKeyStatus: domain.StatusMerged, auditKeyMergedInto: p.TargetID,
		auditKeyVersion: v, auditKeyPhotosDetached: len(objs), auditKeyProposalsClosed: len(closed),
		auditKeyInitiatorID: p.ID, auditKeyApprovalID: approvalID}
	if p.ReasonCode != "" {
		after[auditKeyReasonCode] = p.ReasonCode
	}
	e.After = after
	if p.Comment != nil {
		e.Reason = *p.Comment
	}
	return audit.Write(ctx, e)
}
