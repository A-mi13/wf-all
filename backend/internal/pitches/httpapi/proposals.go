package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/pitches"
	"wf/backend/internal/pitches/internal/rawbody"
	"wf/backend/internal/platform/httpx"
)

// ProposePitchEdit — POST /v1/pitches/{pitchId}/edit-proposals: предложение правки опубликованного поля; changes — из
// сырого тела (RawBody, R3: null очистки — правка), правило поля — 422 по body.changes.<поле> (сервис).
func (h Handler) ProposePitchEdit(ctx context.Context, req oapi.ProposePitchEditRequestObject) (oapi.ProposePitchEditResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := rawbody.From(ctx)
	if err != nil {
		return nil, err
	}
	var body struct {
		Changes json.RawMessage `json:"changes"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		// форму тела проверил валидатор контракта; сюда доходит только рассинхрон с ним — ответ как у валидатора
		return nil, httpx.NewFieldError("body", "format")
	}
	changes, err := patchOf(body.Changes, "body.changes")
	if err != nil {
		return nil, err
	}
	out, err := h.svc.ProposeEdit(ctx, p, req.PitchId, changes)
	if err != nil {
		return nil, err
	}
	return proposalResponse{status: http.StatusCreated, body: proposalOf(out)}, nil
}

// ListMyPitchEditProposals — GET /v1/me/pitch-edit-proposals: свои предложения, новые сверху.
func (h Handler) ListMyPitchEditProposals(ctx context.Context, req oapi.ListMyPitchEditProposalsRequestObject) (oapi.ListMyPitchEditProposalsResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.ListMyProposals(ctx, p.UserID, or(req.Params.Cursor, ""), or(req.Params.Limit, 0))
	if err != nil {
		return nil, err
	}
	items := make([]proposalJSON, 0, len(out.Items))
	for _, x := range out.Items {
		items = append(items, proposalOf(x))
	}
	return proposalResponse{status: http.StatusOK, body: proposalPageJSON{Items: items, NextCursor: out.NextCursor}}, nil
}

// WithdrawPitchEditProposal — POST /v1/pitch-edit-proposals/{proposalId}/withdraw: отзыв своего предложения.
func (h Handler) WithdrawPitchEditProposal(ctx context.Context, req oapi.WithdrawPitchEditProposalRequestObject) (oapi.WithdrawPitchEditProposalResponseObject, error) {
	if h.svc == nil {
		return nil, errNotImplemented
	}
	p, err := principal(ctx)
	if err != nil {
		return nil, err
	}
	out, err := h.svc.WithdrawProposal(ctx, p.UserID, req.ProposalId)
	if err != nil {
		return nil, err
	}
	return proposalResponse{status: http.StatusOK, body: proposalOf(out)}, nil
}

// proposalJSON — схема PitchEditProposal. Своя, а не oapi.PitchEditProposal: changes — Patch.JSON (только изменённые
// поля, очистка — ключ со значением null), а сгенерированный PitchUpdate с omitempty потерял бы null очистки.
type proposalJSON struct {
	ID         uuid.UUID       `json:"id"`
	PitchID    uuid.UUID       `json:"pitch_id"`
	PitchName  string          `json:"pitch_name"`
	Changes    json.RawMessage `json:"changes"`
	Status     string          `json:"status"`
	RejectCode *string         `json:"reject_code"`
	Comment    *string         `json:"comment"`
	CreatedAt  time.Time       `json:"created_at"`
	DecidedAt  *time.Time      `json:"decided_at"`
}

// proposalPageJSON — схема PitchEditProposalPage.
type proposalPageJSON struct {
	Items      []proposalJSON `json:"items"`
	NextCursor *string        `json:"next_cursor"`
}

func proposalOf(x pitches.Proposal) proposalJSON {
	var decided *time.Time
	if x.DecidedAt != nil {
		d := x.DecidedAt.UTC()
		decided = &d
	}
	return proposalJSON{ID: x.ID, PitchID: x.PitchID, PitchName: x.PitchName, Changes: x.Changes.JSON(),
		Status: string(x.Status), RejectCode: x.RejectCode, Comment: x.Comment, CreatedAt: x.CreatedAt.UTC(),
		DecidedAt: decided}
}

// proposalResponse — ответ с предложением или их страницей (status и тело по контракту операции), Cache-Control —
// cachePrivate; реализует ответы трёх операций предложений strict-сервера.
type proposalResponse struct {
	status int
	body   any
}

func (r proposalResponse) visit(w http.ResponseWriter) error {
	var buf bytes.Buffer
	if err := json.NewEncoder(&buf).Encode(r.body); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", cachePrivate)
	w.WriteHeader(r.status)
	_, err := buf.WriteTo(w)
	return err
}

func (r proposalResponse) VisitProposePitchEditResponse(w http.ResponseWriter) error {
	return r.visit(w)
}

func (r proposalResponse) VisitListMyPitchEditProposalsResponse(w http.ResponseWriter) error {
	return r.visit(w)
}

func (r proposalResponse) VisitWithdrawPitchEditProposalResponse(w http.ResponseWriter) error {
	return r.visit(w)
}
