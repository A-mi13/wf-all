package teams

import (
	"github.com/google/uuid"

	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/app"
)

// События teams (спека §9) — контракт для подписчиков будущих модулей (matches, notify, stats). Источник — сценарии
// internal/app (они публикуют события в своей транзакции и корень не импортируют), здесь — те же имена и конструкторы.
// Агрегат team — id команды и teams.version после изменения. Payload — только id и коды (TestEventPayloadsNoPII), схема
// v1. Обращения (join_requested, join_decided, invited, invitation_decided) — Task 7.
const (
	EventCreated      = app.EventCreated
	EventUpdated      = app.EventUpdated
	EventRenamed      = app.EventRenamed
	EventDisbanded    = app.EventDisbanded
	EventMemberJoined = app.EventMemberJoined
	EventMemberLeft   = app.EventMemberLeft
	EventVice         = app.EventVice
	// обращения (Task 7)
	EventJoinRequested     = app.EventJoinRequested
	EventJoinDecided       = app.EventJoinDecided
	EventInvited           = app.EventInvited
	EventInvitationDecided = app.EventInvDecided
	AggregateTeam          = app.AggregateTeam
)

// Значения полей payload: источник правки, путь вступления, статус ухода.
const (
	SourceTeam          = app.SourceTeam
	SourceModerator     = app.SourceModerator
	PathCreate          = app.PathCreate
	PathLink            = app.PathLink
	PathRequest         = app.PathRequest
	PathInvite          = app.PathInvite
	MemberStatusLeft    = app.MemberStatusLeft
	MemberStatusRemoved = app.MemberStatusRemoved
	// источник заявки и решение по обращению (Task 7)
	SourceRequest     = app.SourceRequest
	SourceLink        = app.SourceLink
	DecisionAccepted  = app.DecisionAccepted
	DecisionDeclined  = app.DecisionDeclined
	DecisionWithdrawn = app.DecisionWithdrawn
	DecisionCancelled = app.DecisionCancelled
)

// Агрегат и payload событий.
type (
	TeamRef             = app.TeamRef
	CreatedPayload      = app.CreatedPayload
	UpdatedPayload      = app.UpdatedPayload
	RenamedPayload      = app.RenamedPayload
	DisbandedPayload    = app.DisbandedPayload
	MemberJoinedPayload = app.MemberJoinedPayload
	MemberLeftPayload   = app.MemberLeftPayload
	ViceChangedPayload  = app.ViceChangedPayload
	// обращения (Task 7)
	JoinRequestedPayload     = app.JoinRequestedPayload
	JoinDecidedPayload       = app.JoinDecidedPayload
	InvitedPayload           = app.InvitedPayload
	InvitationDecidedPayload = app.InvitationDecidedPayload
)

// EventTypes — все события модуля (сверка каталога в тестах).
func EventTypes() []string { return app.EventTypes() }

// Created — teams.created {team_id, city_id, captain_id}.
func Created(r TeamRef, captainID uuid.UUID) events.Event { return app.Created(r, captainID) }

// Updated — teams.updated {team_id, city_id, fields, source}.
func Updated(r TeamRef, fields []string, source string) events.Event {
	return app.Updated(r, fields, source)
}

// Renamed — teams.renamed {team_id, city_id, source}.
func Renamed(r TeamRef, source string) events.Event { return app.Renamed(r, source) }

// Disbanded — teams.disbanded {team_id, city_id, archive_reason}.
func Disbanded(r TeamRef, archiveReason string) events.Event { return app.Disbanded(r, archiveReason) }

// MemberJoined — teams.member_joined {team_id, user_id, path}.
func MemberJoined(r TeamRef, userID uuid.UUID, path string) events.Event {
	return app.MemberJoined(r, userID, path)
}

// MemberLeft — teams.member_left {team_id, user_id, status, reason}.
func MemberLeft(r TeamRef, userID uuid.UUID, status, reason string) events.Event {
	return app.MemberLeft(r, userID, status, reason)
}

// ViceChanged — teams.vice_changed {team_id, from, to}.
func ViceChanged(r TeamRef, from, to *uuid.UUID) events.Event { return app.ViceChanged(r, from, to) }

// JoinRequested — teams.join_requested {team_id, request_id, user_id, source}.
func JoinRequested(r TeamRef, requestID, userID uuid.UUID, source string) events.Event {
	return app.JoinRequested(r, requestID, userID, source)
}

// JoinDecided — teams.join_decided {team_id, request_id, user_id, decision, reason}.
func JoinDecided(r TeamRef, requestID, userID uuid.UUID, decision string, reason *string) events.Event {
	return app.JoinDecided(r, requestID, userID, decision, reason)
}

// Invited — teams.invited {team_id, invitation_id, user_id, invited_by}.
func Invited(r TeamRef, invitationID, userID, invitedBy uuid.UUID) events.Event {
	return app.Invited(r, invitationID, userID, invitedBy)
}

// InvitationDecided — teams.invitation_decided {team_id, invitation_id, user_id, invited_by, decision}.
func InvitationDecided(r TeamRef, invitationID, userID uuid.UUID, invitedBy *uuid.UUID, decision string) events.Event {
	return app.InvitationDecided(r, invitationID, userID, invitedBy, decision)
}

// Капитанство (план 2, R13): пауза и её снятие, причины авто-архива брошенной команды.
const (
	EventPaused        = app.EventPaused
	EventResumed       = app.EventResumed
	ArchiveAbandoned   = app.ArchiveAbandoned
	LeaveTeamAbandoned = app.LeaveTeamAbandoned
)

// Payload паузы и её снятия.
type (
	PausedPayload  = app.PausedPayload
	ResumedPayload = app.ResumedPayload
)

// Paused — teams.paused {team_id, city_id, pause_reason}.
func Paused(r TeamRef, pauseReason string) events.Event { return app.Paused(r, pauseReason) }

// Resumed — teams.resumed {team_id, city_id}.
func Resumed(r TeamRef) events.Event { return app.Resumed(r) }

// Передача капитанства и запрос «капитан пропал» (план 2, R9–R12).
const (
	EventCaptainChanged  = app.EventCaptainChanged
	EventTransferStarted = app.EventTransferStarted
	EventTransferDecided = app.EventTransferDecided
	EventClaimDecided    = app.EventClaimDecided
	// запрос «капитан пропал» подан (Task 7)
	EventCaptaincyClaimed = app.EventCaptaincyClaimed
	ViaTransfer           = app.ViaTransfer
	ViaCityChange         = app.ViaCityChange
)

// Payload передачи и запроса.
type (
	CaptainChangedPayload  = app.CaptainChangedPayload
	TransferStartedPayload = app.TransferStartedPayload
	TransferDecidedPayload = app.TransferDecidedPayload
	ClaimDecidedPayload    = app.ClaimDecidedPayload
	ClaimedPayload         = app.ClaimedPayload
)

// CaptainChanged — teams.captain_changed {team_id, city_id, from, to, via}.
func CaptainChanged(r TeamRef, from, to uuid.UUID, via string) events.Event {
	return app.CaptainChanged(r, from, to, via)
}

// TransferStarted — teams.transfer_started {team_id, city_id, transfer_id, from, to, source}.
func TransferStarted(r TeamRef, transferID, from, to uuid.UUID, source string) events.Event {
	return app.TransferStarted(r, transferID, from, to, source)
}

// TransferDecided — teams.transfer_decided {team_id, city_id, transfer_id, from_user_id, to_user_id, status,
// failure_code}.
func TransferDecided(r TeamRef, transferID, from, to uuid.UUID, status string, failureCode *string) events.Event {
	return app.TransferDecided(r, transferID, from, to, status, failureCode)
}

// ClaimDecided — teams.claim_decided {team_id, city_id, claim_id, claimant_id, status, close_reason}.
func ClaimDecided(r TeamRef, claimID, claimantID uuid.UUID, status string, closeReason *string) events.Event {
	return app.ClaimDecided(r, claimID, claimantID, status, closeReason)
}

// CaptaincyClaimed — teams.captaincy_claimed {team_id, city_id, claim_id, claimant_id, basis}.
func CaptaincyClaimed(r TeamRef, claimID, claimantID uuid.UUID, basis string) events.Event {
	return app.CaptaincyClaimed(r, claimID, claimantID, basis)
}
