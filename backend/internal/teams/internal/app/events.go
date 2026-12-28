package app

import (
	"slices"

	"github.com/google/uuid"

	"wf/backend/internal/platform/events"
)

// События teams (спека §9): агрегат team — teams.id и teams.version после изменения в той же tx. Payload — только id,
// коды и имена полей: названий, описаний, display_name и ников нет (TestEventPayloadsNoPII), схема v1. Корень teams
// переэкспортирует имена и конструкторы; Task 7 дописывает обращения.
const (
	EventCreated       = "teams.created"
	EventUpdated       = "teams.updated"
	EventRenamed       = "teams.renamed"
	EventDisbanded     = "teams.disbanded"
	EventMemberJoined  = "teams.member_joined"
	EventMemberLeft    = "teams.member_left"
	EventVice          = "teams.vice_changed"
	EventJoinRequested = "teams.join_requested"
	EventJoinDecided   = "teams.join_decided"
	EventInvited       = "teams.invited"
	EventInvDecided    = "teams.invitation_decided"
	// капитанство (план teams 2, R13): статус команды по фактам капитана
	EventPaused  = "teams.paused"
	EventResumed = "teams.resumed"
	// передача капитанства и запрос «капитан пропал» (план teams 2, R9–R12)
	EventCaptainChanged  = "teams.captain_changed"
	EventTransferStarted = "teams.transfer_started"
	EventTransferDecided = "teams.transfer_decided"
	EventClaimDecided    = "teams.claim_decided"
	// запрос «капитан пропал» подан (план teams 2, Task 7, R16)
	EventCaptaincyClaimed = "teams.captaincy_claimed"
	AggregateTeam         = "team"
	eventSchemaVersion    = 1
)

// Источник правки (teams.updated, teams.renamed): team — капитан или вице; moderator — админка (R23, Task 10).
const (
	SourceTeam      = "team"
	SourceModerator = "moderator"
)

// Путь вступления (TeamJoinPath) и статус ухода (teams.member_left).
const (
	PathCreate          = "create"
	PathLink            = "link"
	PathRequest         = "request"
	PathInvite          = "invite"
	MemberStatusLeft    = "left"
	MemberStatusRemoved = "removed"
)

// Причины ухода (TeamLeaveReason) и роспуска (TeamArchiveReason), которые пишет Task 5–6.
const (
	LeaveSelf          = "self"
	LeaveRemoved       = "removed"
	LeaveTeamDisbanded = "team_disbanded"
	ArchiveDisbanded   = "disbanded"
	// архив модератором (П9, Task 10): archive_reason и причина ухода и закрытия обращений
	ArchiveModerator  = "moderator"
	LeaveTeamArchived = "team_archived"
	// авто-архив брошенной команды (П9, R13 плана 2): капитан удалён или забанен бессрочно, других членов нет
	ArchiveAbandoned   = "abandoned"
	LeaveTeamAbandoned = "team_abandoned"
)

// EventTypes — все события модуля (сверка каталога в тестах).
func EventTypes() []string {
	return []string{EventCreated, EventUpdated, EventRenamed, EventDisbanded, EventMemberJoined, EventMemberLeft,
		EventVice, EventJoinRequested, EventJoinDecided, EventInvited, EventInvDecided, EventPaused, EventResumed,
		EventCaptainChanged, EventTransferStarted, EventTransferDecided, EventClaimDecided, EventCaptaincyClaimed}
}

// Решение по обращению (teams.join_decided, teams.invitation_decided): заявку принимает или отклоняет капитан или вице,
// отзывает игрок; приглашение принимает или отклоняет игрок, отменяет капитан или вице.
const (
	DecisionAccepted  = "accepted"
	DecisionDeclined  = "declined"
	DecisionWithdrawn = "withdrawn"
	DecisionCancelled = "cancelled"
	// истекло (сверка teams.reconcile, план teams 2, R23)
	DecisionExpired = "expired"
)

// JoinRequestedPayload — teams.join_requested: заявка, игрок, источник (request, link); сообщения нет (Р38).
type JoinRequestedPayload struct {
	TeamID    uuid.UUID `json:"team_id"`
	RequestID uuid.UUID `json:"request_id"`
	UserID    uuid.UUID `json:"user_id"`
	Source    string    `json:"source"`
}

// JoinDecidedPayload — teams.join_decided: решение по заявке и код причины отказа (TeamDeclineReason; иначе null).
type JoinDecidedPayload struct {
	TeamID    uuid.UUID `json:"team_id"`
	RequestID uuid.UUID `json:"request_id"`
	UserID    uuid.UUID `json:"user_id"`
	Decision  string    `json:"decision"`
	Reason    *string   `json:"reason"`
}

// InvitedPayload — teams.invited: приглашение, приглашённый и пригласивший (капитан или вице).
type InvitedPayload struct {
	TeamID       uuid.UUID `json:"team_id"`
	InvitationID uuid.UUID `json:"invitation_id"`
	UserID       uuid.UUID `json:"user_id"`
	InvitedBy    uuid.UUID `json:"invited_by"`
}

// InvitationDecidedPayload — teams.invitation_decided: решение по приглашению; invited_by — кто пригласил (null — нет).
type InvitationDecidedPayload struct {
	TeamID       uuid.UUID  `json:"team_id"`
	InvitationID uuid.UUID  `json:"invitation_id"`
	UserID       uuid.UUID  `json:"user_id"`
	InvitedBy    *uuid.UUID `json:"invited_by"`
	Decision     string     `json:"decision"`
}

// JoinRequested — игрок подал заявку.
func JoinRequested(r TeamRef, requestID, userID uuid.UUID, source string) events.Event {
	return teamEvent(EventJoinRequested, r,
		JoinRequestedPayload{TeamID: r.ID, RequestID: requestID, UserID: userID, Source: source})
}

// JoinDecided — заявка принята, отклонена (с кодом) или отозвана; reason копируется.
func JoinDecided(r TeamRef, requestID, userID uuid.UUID, decision string, reason *string) events.Event {
	var rc *string
	if reason != nil {
		v := *reason
		rc = &v
	}
	return teamEvent(EventJoinDecided, r,
		JoinDecidedPayload{TeamID: r.ID, RequestID: requestID, UserID: userID, Decision: decision, Reason: rc})
}

// Invited — капитан или вице пригласил игрока.
func Invited(r TeamRef, invitationID, userID, invitedBy uuid.UUID) events.Event {
	return teamEvent(EventInvited, r,
		InvitedPayload{TeamID: r.ID, InvitationID: invitationID, UserID: userID, InvitedBy: invitedBy})
}

// InvitationDecided — приглашение принято, отклонено, отменено или истекло; invitedBy копируется.
func InvitationDecided(r TeamRef, invitationID, userID uuid.UUID, invitedBy *uuid.UUID, decision string) events.Event {
	return teamEvent(EventInvDecided, r, InvitationDecidedPayload{TeamID: r.ID, InvitationID: invitationID,
		UserID: userID, InvitedBy: cloneID(invitedBy), Decision: decision})
}

// TeamRef — агрегат team: id команды, город и версия команды после изменения.
type TeamRef struct {
	ID, CityID uuid.UUID
	Version    int64
}

// CreatedPayload — teams.created: команда, город, капитан.
type CreatedPayload struct {
	TeamID    uuid.UUID `json:"team_id"`
	CityID    uuid.UUID `json:"city_id"`
	CaptainID uuid.UUID `json:"captain_id"`
}

// UpdatedPayload — teams.updated: имена изменённых полей (имена контракта) и источник.
type UpdatedPayload struct {
	TeamID uuid.UUID `json:"team_id"`
	CityID uuid.UUID `json:"city_id"`
	Fields []string  `json:"fields"`
	Source string    `json:"source"`
}

// RenamedPayload — teams.renamed: только факт и источник (ни прежнего, ни нового названия, Р38).
type RenamedPayload struct {
	TeamID uuid.UUID `json:"team_id"`
	CityID uuid.UUID `json:"city_id"`
	Source string    `json:"source"`
}

// DisbandedPayload — teams.disbanded: причина архива (disbanded, moderator, abandoned).
type DisbandedPayload struct {
	TeamID        uuid.UUID `json:"team_id"`
	CityID        uuid.UUID `json:"city_id"`
	ArchiveReason string    `json:"archive_reason"`
}

// MemberJoinedPayload — teams.member_joined: игрок и путь (link, request, invite, create).
type MemberJoinedPayload struct {
	TeamID uuid.UUID `json:"team_id"`
	UserID uuid.UUID `json:"user_id"`
	Path   string    `json:"path"`
}

// MemberLeftPayload — teams.member_left: статус (left, removed) и код причины (TeamLeaveReason; у removed — код
// TeamRemoveReason).
type MemberLeftPayload struct {
	TeamID uuid.UUID `json:"team_id"`
	UserID uuid.UUID `json:"user_id"`
	Status string    `json:"status"`
	Reason string    `json:"reason"`
}

// ViceChangedPayload — teams.vice_changed: прежний и новый вице (null — не было, снят).
type ViceChangedPayload struct {
	TeamID uuid.UUID  `json:"team_id"`
	From   *uuid.UUID `json:"from"`
	To     *uuid.UUID `json:"to"`
}

func teamEvent(typ string, r TeamRef, payload any) events.Event {
	return events.Event{Type: typ, SchemaVersion: eventSchemaVersion, AggregateType: AggregateTeam,
		AggregateID: r.ID, AggregateVersion: r.Version, Payload: payload}
}

// Created — капитан создал команду.
func Created(r TeamRef, captainID uuid.UUID) events.Event {
	return teamEvent(EventCreated, r, CreatedPayload{TeamID: r.ID, CityID: r.CityID, CaptainID: captainID})
}

// Updated — настройки изменены (список не пуст — вызывающий проверяет); fields копируется.
func Updated(r TeamRef, fields []string, source string) events.Event {
	return teamEvent(EventUpdated, r,
		UpdatedPayload{TeamID: r.ID, CityID: r.CityID, Fields: slices.Clone(fields), Source: source})
}

// Renamed — команда переименована.
func Renamed(r TeamRef, source string) events.Event {
	return teamEvent(EventRenamed, r, RenamedPayload{TeamID: r.ID, CityID: r.CityID, Source: source})
}

// Disbanded — команда в архиве с причиной.
func Disbanded(r TeamRef, archiveReason string) events.Event {
	return teamEvent(EventDisbanded, r, DisbandedPayload{TeamID: r.ID, CityID: r.CityID, ArchiveReason: archiveReason})
}

// MemberJoined — игрок стал активным членом.
func MemberJoined(r TeamRef, userID uuid.UUID, path string) events.Event {
	return teamEvent(EventMemberJoined, r, MemberJoinedPayload{TeamID: r.ID, UserID: userID, Path: path})
}

// MemberLeft — членство закрыто (left или removed) с кодом причины.
func MemberLeft(r TeamRef, userID uuid.UUID, status, reason string) events.Event {
	return teamEvent(EventMemberLeft, r, MemberLeftPayload{TeamID: r.ID, UserID: userID, Status: status, Reason: reason})
}

// ViceChanged — вице назначен, сменён или снят; указатели копируются.
func ViceChanged(r TeamRef, from, to *uuid.UUID) events.Event {
	return teamEvent(EventVice, r, ViceChangedPayload{TeamID: r.ID, From: cloneID(from), To: cloneID(to)})
}

func cloneID(p *uuid.UUID) *uuid.UUID {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// PausedPayload — teams.paused: команда на паузе или сменила причину паузы (R13).
type PausedPayload struct {
	TeamID      uuid.UUID `json:"team_id"`
	CityID      uuid.UUID `json:"city_id"`
	PauseReason string    `json:"pause_reason"`
}

// ResumedPayload — teams.resumed: команда снова активна.
type ResumedPayload struct {
	TeamID uuid.UUID `json:"team_id"`
	CityID uuid.UUID `json:"city_id"`
}

// Paused — команда приостановлена с причиной (или причина паузы сменилась).
func Paused(r TeamRef, pauseReason string) events.Event {
	return teamEvent(EventPaused, r, PausedPayload{TeamID: r.ID, CityID: r.CityID, PauseReason: pauseReason})
}

// Resumed — пауза снята.
func Resumed(r TeamRef) events.Event {
	return teamEvent(EventResumed, r, ResumedPayload{TeamID: r.ID, CityID: r.CityID})
}

// Передача капитанства (R9–R12): источник передачи, путь смены капитана, статусы передачи.
const (
	TransferSourceCaptain = "captain"
	TransferSourceClaim   = "claim"
	ViaTransfer           = "transfer"
	ViaCityChange         = "city_change"
	TransferPending       = "pending"
	TransferAccepted      = "accepted"
	TransferDeclined      = "declined"
	TransferCancelled     = "cancelled"
	TransferExpired       = "expired"
	TransferAwaiting      = "awaiting_permit"
	TransferFailed        = "failed"
	TransferRejected      = "rejected"
	ClaimPending          = "pending"
	ClaimApproved         = "approved"
	ClaimRejected         = "rejected"
	ClaimWithdrawn        = "withdrawn"
	// причины, по которым система закрывает запрос «капитан пропал» (close_reason)
	ClaimCloseCaptainChanged = "captain_changed"
	ClaimCloseLeftTeam       = "left_team"
	ClaimCloseTeamArchived   = "team_archived"
	ClaimCloseTeamAbandoned  = "team_abandoned"
	ClaimCloseAccountDeleted = "account_deleted"
)

// CaptainChangedPayload — teams.captain_changed: прежний и новый капитан и путь (transfer, city_change).
type CaptainChangedPayload struct {
	TeamID uuid.UUID `json:"team_id"`
	CityID uuid.UUID `json:"city_id"`
	From   uuid.UUID `json:"from"`
	To     uuid.UUID `json:"to"`
	Via    string    `json:"via"`
}

// TransferStartedPayload — teams.transfer_started: передача, от кого, кому и источник (captain, claim).
type TransferStartedPayload struct {
	TeamID     uuid.UUID `json:"team_id"`
	CityID     uuid.UUID `json:"city_id"`
	TransferID uuid.UUID `json:"transfer_id"`
	From       uuid.UUID `json:"from"`
	To         uuid.UUID `json:"to"`
	Source     string    `json:"source"`
}

// TransferDecidedPayload — teams.transfer_decided: участники передачи, её новый статус и код неудачи (только у failed).
type TransferDecidedPayload struct {
	TeamID      uuid.UUID `json:"team_id"`
	CityID      uuid.UUID `json:"city_id"`
	TransferID  uuid.UUID `json:"transfer_id"`
	FromUserID  uuid.UUID `json:"from_user_id"`
	ToUserID    uuid.UUID `json:"to_user_id"`
	Status      string    `json:"status"`
	FailureCode *string   `json:"failure_code"`
}

// ClaimDecidedPayload — teams.claim_decided: заявитель, новый статус запроса и причина закрытия системой (иначе null).
type ClaimDecidedPayload struct {
	TeamID      uuid.UUID `json:"team_id"`
	CityID      uuid.UUID `json:"city_id"`
	ClaimID     uuid.UUID `json:"claim_id"`
	ClaimantID  uuid.UUID `json:"claimant_id"`
	Status      string    `json:"status"`
	CloseReason *string   `json:"close_reason"`
}

// CaptainChanged — капитан сменился.
func CaptainChanged(r TeamRef, from, to uuid.UUID, via string) events.Event {
	return teamEvent(EventCaptainChanged, r, CaptainChangedPayload{TeamID: r.ID, CityID: r.CityID, From: from, To: to,
		Via: via})
}

// TransferStarted — передача начата.
func TransferStarted(r TeamRef, transferID, from, to uuid.UUID, source string) events.Event {
	return teamEvent(EventTransferStarted, r, TransferStartedPayload{TeamID: r.ID, CityID: r.CityID,
		TransferID: transferID, From: from, To: to, Source: source})
}

// TransferDecided — передача от from к to сменила статус; failureCode копируется.
func TransferDecided(r TeamRef, transferID, from, to uuid.UUID, status string, failureCode *string) events.Event {
	return teamEvent(EventTransferDecided, r, TransferDecidedPayload{TeamID: r.ID, CityID: r.CityID,
		TransferID: transferID, FromUserID: from, ToUserID: to, Status: status, FailureCode: cloneStr(failureCode)})
}

// ClaimDecided — запрос «капитан пропал» заявителя claimantID решён или закрыт; closeReason копируется.
func ClaimDecided(r TeamRef, claimID, claimantID uuid.UUID, status string, closeReason *string) events.Event {
	return teamEvent(EventClaimDecided, r, ClaimDecidedPayload{TeamID: r.ID, CityID: r.CityID, ClaimID: claimID,
		ClaimantID: claimantID, Status: status, CloseReason: cloneStr(closeReason)})
}

func cloneStr(p *string) *string {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// ClaimedPayload — teams.captaincy_claimed: запрос, заявитель и основание (team_paused, captain_inactive); дня
// активности капитана нет (Р59).
type ClaimedPayload struct {
	TeamID     uuid.UUID `json:"team_id"`
	CityID     uuid.UUID `json:"city_id"`
	ClaimID    uuid.UUID `json:"claim_id"`
	ClaimantID uuid.UUID `json:"claimant_id"`
	Basis      string    `json:"basis"`
}

// CaptaincyClaimed — запрос «капитан пропал» подан.
func CaptaincyClaimed(r TeamRef, claimID, claimantID uuid.UUID, basis string) events.Event {
	return teamEvent(EventCaptaincyClaimed, r, ClaimedPayload{TeamID: r.ID, CityID: r.CityID, ClaimID: claimID,
		ClaimantID: claimantID, Basis: basis})
}
