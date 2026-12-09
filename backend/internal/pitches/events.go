package pitches

import (
	"github.com/google/uuid"

	"wf/backend/internal/pitches/internal/app"
	"wf/backend/internal/platform/events"
)

// События pitches (спека §9) — контракт для подписчиков будущих модулей (matches, notify, economy, moderation).
// Источник — сценарии internal/app (они публикуют события в своей транзакции и корень не импортируют), здесь — те же
// имена и конструкторы. Агрегат pitch — id поля и pitches.version после изменения; pitch_edit_proposal — id и версия
// предложения. Payload — только id, коды и имена полей (TestEventPayloadsNoPII), схема v1.
const (
	EventSubmitted    = app.EventSubmitted
	EventPublished    = app.EventPublished
	EventRejected     = app.EventRejected
	EventChanged      = app.EventChanged
	EventClosed       = app.EventClosed
	EventMerged       = app.EventMerged
	EventEditProposed = app.EventEditProposed
	EventEditDecided  = app.EventEditDecided
	AggregatePitch    = app.AggregatePitch
	AggregateProposal = app.AggregateProposal
)

// Источник pitches.changed и решение pitches.edit_decided.
const (
	SourceAuthor     = app.SourceAuthor
	SourceModerator  = app.SourceModerator
	SourceProposal   = app.SourceProposal
	DecisionAccepted = app.DecisionAccepted
	DecisionRejected = app.DecisionRejected
	DecisionClosed   = app.DecisionClosed
)

// Агрегаты и payload событий.
type (
	PitchRef            = app.PitchRef
	ProposalRef         = app.ProposalRef
	SubmittedPayload    = app.SubmittedPayload
	PublishedPayload    = app.PublishedPayload
	RejectedPayload     = app.RejectedPayload
	ChangedPayload      = app.ChangedPayload
	ClosedPayload       = app.ClosedPayload
	MergedPayload       = app.MergedPayload
	EditProposedPayload = app.EditProposedPayload
	EditDecidedPayload  = app.EditDecidedPayload
)

// EventTypes — все события модуля (сверка каталога в тестах).
func EventTypes() []string { return app.EventTypes() }

// Submitted — pitches.submitted {pitch_id, city_id, submitted_by}.
func Submitted(r PitchRef, by uuid.UUID) events.Event { return app.Submitted(r, by) }

// Published — pitches.published {pitch_id, city_id, submitted_by}.
func Published(r PitchRef, by uuid.UUID) events.Event { return app.Published(r, by) }

// Rejected — pitches.rejected {pitch_id, city_id, submitted_by, reason_code}.
func Rejected(r PitchRef, by uuid.UUID, reasonCode string) events.Event {
	return app.Rejected(r, by, reasonCode)
}

// Changed — pitches.changed {pitch_id, city_id, fields, source}.
func Changed(r PitchRef, fields []string, source string) events.Event {
	return app.Changed(r, fields, source)
}

// Closed — pitches.closed {pitch_id, city_id, reason_code}.
func Closed(r PitchRef, reasonCode string) events.Event { return app.Closed(r, reasonCode) }

// Merged — pitches.merged {pitch_id, into_pitch_id, city_id}.
func Merged(r PitchRef, into uuid.UUID) events.Event { return app.Merged(r, into) }

// EditProposed — pitches.edit_proposed {proposal_id, pitch_id, city_id, proposed_by}.
func EditProposed(r ProposalRef, pitchID, cityID, by uuid.UUID) events.Event {
	return app.EditProposed(r, pitchID, cityID, by)
}

// EditDecided — pitches.edit_decided {proposal_id, pitch_id, proposed_by, decision, reason_code}.
func EditDecided(r ProposalRef, pitchID, by uuid.UUID, decision string, reasonCode *string) events.Event {
	return app.EditDecided(r, pitchID, by, decision, reasonCode)
}
