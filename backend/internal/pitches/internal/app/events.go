package app

import (
	"slices"

	"github.com/google/uuid"

	"wf/backend/internal/platform/events"
)

// События pitches (спека §9): агрегат pitch — pitches.id и pitches.version после изменения в той же tx; агрегат
// pitch_edit_proposal — id и version предложения. Payload — только id, коды и имена полей: названий, адресов, заметок
// и комментариев нет (TestEventPayloadsNoPII), схема v1. Корень pitches переэкспортирует имена и конструкторы.
const (
	EventSubmitted     = "pitches.submitted"
	EventPublished     = "pitches.published"
	EventRejected      = "pitches.rejected"
	EventChanged       = "pitches.changed"
	EventClosed        = "pitches.closed"
	EventMerged        = "pitches.merged"
	EventEditProposed  = "pitches.edit_proposed"
	EventEditDecided   = "pitches.edit_decided"
	AggregatePitch     = "pitch"
	AggregateProposal  = "pitch_edit_proposal"
	eventSchemaVersion = 1
)

// Источник изменения поля (pitches.changed).
const (
	SourceAuthor    = "author"
	SourceModerator = "moderator"
	SourceProposal  = "proposal"
)

// Решение по предложению (pitches.edit_decided): closed — поле закрыто или слито (§3.4 п. 5).
const (
	DecisionAccepted = "accepted"
	DecisionRejected = "rejected"
	DecisionClosed   = "closed"
)

// EventTypes — все события модуля (сверка каталога в тестах).
func EventTypes() []string {
	return []string{EventSubmitted, EventPublished, EventRejected, EventChanged, EventClosed, EventMerged,
		EventEditProposed, EventEditDecided}
}

// PitchRef — агрегат pitch: id поля, город и версия поля после изменения.
type PitchRef struct {
	ID, CityID uuid.UUID
	Version    int64
}

// ProposalRef — агрегат pitch_edit_proposal: id предложения и его версия после изменения.
type ProposalRef struct {
	ID      uuid.UUID
	Version int64
}

// SubmittedPayload — pitches.submitted и pitches.published: поле, город, автор.
type SubmittedPayload struct {
	PitchID     uuid.UUID `json:"pitch_id"`
	CityID      uuid.UUID `json:"city_id"`
	SubmittedBy uuid.UUID `json:"submitted_by"`
}

// PublishedPayload — pitches.published.
type PublishedPayload = SubmittedPayload

// RejectedPayload — pitches.rejected: код причины (комментария нет).
type RejectedPayload struct {
	PitchID     uuid.UUID `json:"pitch_id"`
	CityID      uuid.UUID `json:"city_id"`
	SubmittedBy uuid.UUID `json:"submitted_by"`
	ReasonCode  string    `json:"reason_code"`
}

// ChangedPayload — pitches.changed: имена изменённых полей (имена контракта) и источник.
type ChangedPayload struct {
	PitchID uuid.UUID `json:"pitch_id"`
	CityID  uuid.UUID `json:"city_id"`
	Fields  []string  `json:"fields"`
	Source  string    `json:"source"`
}

// ClosedPayload — pitches.closed: код причины.
type ClosedPayload struct {
	PitchID    uuid.UUID `json:"pitch_id"`
	CityID     uuid.UUID `json:"city_id"`
	ReasonCode string    `json:"reason_code"`
}

// MergedPayload — pitches.merged: исходное поле слито в основное.
type MergedPayload struct {
	PitchID     uuid.UUID `json:"pitch_id"`
	IntoPitchID uuid.UUID `json:"into_pitch_id"`
	CityID      uuid.UUID `json:"city_id"`
}

// EditProposedPayload — pitches.edit_proposed.
type EditProposedPayload struct {
	ProposalID uuid.UUID `json:"proposal_id"`
	PitchID    uuid.UUID `json:"pitch_id"`
	CityID     uuid.UUID `json:"city_id"`
	ProposedBy uuid.UUID `json:"proposed_by"`
}

// EditDecidedPayload — pitches.edit_decided: решение и код причины (у rejected; иначе null).
type EditDecidedPayload struct {
	ProposalID uuid.UUID `json:"proposal_id"`
	PitchID    uuid.UUID `json:"pitch_id"`
	ProposedBy uuid.UUID `json:"proposed_by"`
	Decision   string    `json:"decision"`
	ReasonCode *string   `json:"reason_code"`
}

func pitchEvent(typ string, r PitchRef, payload any) events.Event {
	return events.Event{Type: typ, SchemaVersion: eventSchemaVersion, AggregateType: AggregatePitch,
		AggregateID: r.ID, AggregateVersion: r.Version, Payload: payload}
}

func proposalEvent(typ string, r ProposalRef, payload any) events.Event {
	return events.Event{Type: typ, SchemaVersion: eventSchemaVersion, AggregateType: AggregateProposal,
		AggregateID: r.ID, AggregateVersion: r.Version, Payload: payload}
}

// Submitted — автор добавил поле (на проверке).
func Submitted(r PitchRef, by uuid.UUID) events.Event {
	return pitchEvent(EventSubmitted, r, SubmittedPayload{PitchID: r.ID, CityID: r.CityID, SubmittedBy: by})
}

// Published — модератор опубликовал поле.
func Published(r PitchRef, by uuid.UUID) events.Event {
	return pitchEvent(EventPublished, r, PublishedPayload{PitchID: r.ID, CityID: r.CityID, SubmittedBy: by})
}

// Rejected — модератор отклонил поле.
func Rejected(r PitchRef, by uuid.UUID, reasonCode string) events.Event {
	return pitchEvent(EventRejected, r,
		RejectedPayload{PitchID: r.ID, CityID: r.CityID, SubmittedBy: by, ReasonCode: reasonCode})
}

// Changed — поле изменено (список не пуст — вызывающий проверяет); fields копируется.
func Changed(r PitchRef, fields []string, source string) events.Event {
	return pitchEvent(EventChanged, r,
		ChangedPayload{PitchID: r.ID, CityID: r.CityID, Fields: slices.Clone(fields), Source: source})
}

// Closed — модератор закрыл поле.
func Closed(r PitchRef, reasonCode string) events.Event {
	return pitchEvent(EventClosed, r, ClosedPayload{PitchID: r.ID, CityID: r.CityID, ReasonCode: reasonCode})
}

// Merged — поле r слито в into.
func Merged(r PitchRef, into uuid.UUID) events.Event {
	return pitchEvent(EventMerged, r, MergedPayload{PitchID: r.ID, IntoPitchID: into, CityID: r.CityID})
}

// EditProposed — капитан предложил правку опубликованного поля.
func EditProposed(r ProposalRef, pitchID, cityID, by uuid.UUID) events.Event {
	return proposalEvent(EventEditProposed, r,
		EditProposedPayload{ProposalID: r.ID, PitchID: pitchID, CityID: cityID, ProposedBy: by})
}

// EditDecided — предложение решено: accepted, rejected (с кодом) или closed.
func EditDecided(r ProposalRef, pitchID, by uuid.UUID, decision string, reasonCode *string) events.Event {
	var code *string
	if reasonCode != nil {
		c := *reasonCode
		code = &c
	}
	return proposalEvent(EventEditDecided, r, EditDecidedPayload{ProposalID: r.ID, PitchID: pitchID, ProposedBy: by,
		Decision: decision, ReasonCode: code})
}
