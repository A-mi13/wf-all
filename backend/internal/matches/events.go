package matches

import (
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/matches/internal/app"
	"wf/backend/internal/matches/internal/rule"
	"wf/backend/internal/platform/events"
)

// События matches (спека §9) — контракт для подписчиков (notify, results, reputation, stats). Публикуют их сценарии
// internal/app в своей транзакции, здесь — те же имена, тела и конструкторы. Агрегат match — id матча и matches.version
// после изменения. Тело — id, коды, признаки и schedule_version (TestEventsNoSensitive); каждое несёт by_user_id: null —
// система или модератор. Время, поле и людей подписчик читает из matches_read_matches и matches_read_participants;
// closed_from — тоже там. Образцы тел — testdata/*.golden.json.
const (
	EventPublished          = app.EventPublished
	EventUpdated            = app.EventUpdated
	EventRescheduled        = app.EventRescheduled
	EventRescheduleClosed   = app.EventRescheduleClosed
	EventConfirmed          = app.EventConfirmed
	EventQuorumWarning      = app.EventQuorumWarning
	EventCancelled          = app.EventCancelled
	EventStarted            = app.EventStarted
	EventFinished           = app.EventFinished
	EventExpired            = app.EventExpired
	EventRosterChanged      = app.EventRosterChanged
	EventRequested          = app.EventRequested
	EventRequestDecided     = app.EventRequestDecided
	EventInvited            = app.EventInvited
	EventInviteDeclined     = app.EventInviteDeclined
	EventSpotOffered        = app.EventSpotOffered
	EventSpotOpen           = app.EventSpotOpen
	EventParticipantRemoved = app.EventParticipantRemoved
	EventOpponentJoined     = app.EventOpponentJoined
	EventOpponentLeft       = app.EventOpponentLeft
	EventChallengeCreated   = app.EventChallengeCreated
	EventChallengeResponded = app.EventChallengeResponded
	EventChallengeClosed    = app.EventChallengeClosed

	AggregateMatch = app.AggregateMatch
)

// Агрегат и тела событий.
type (
	MatchRef                  = app.MatchRef
	MatchPayload              = app.MatchPayload
	UpdatedPayload            = app.UpdatedPayload
	RescheduledPayload        = app.RescheduledPayload
	ConfirmedPayload          = app.ConfirmedPayload
	QuorumWarningPayload      = app.QuorumWarningPayload
	CancelledPayload          = app.CancelledPayload
	RosterChangedPayload      = app.RosterChangedPayload
	RequestedPayload          = app.RequestedPayload
	RequestDecidedPayload     = app.RequestDecidedPayload
	InvitedPayload            = app.InvitedPayload
	InviteDeclinedPayload     = app.InviteDeclinedPayload
	SpotOfferedPayload        = app.SpotOfferedPayload
	SpotOpenPayload           = app.SpotOpenPayload
	ParticipantRemovedPayload = app.ParticipantRemovedPayload
	OpponentPayload           = app.OpponentPayload
	ChallengeCreatedPayload   = app.ChallengeCreatedPayload
	ChallengeRespondedPayload = app.ChallengeRespondedPayload
	ChallengeClosedPayload    = app.ChallengeClosedPayload
)

// Перечисления полей тела.
type (
	Side               = rule.Side
	RosterChange       = rule.RosterChange
	CancelCode         = rule.CancelCode
	CancelSource       = rule.CancelSource
	RemoveReason       = rule.EndCode // reason_code исключения — часть причин конца участия
	UpdateSource       = app.UpdateSource
	RequestDecision    = app.RequestDecision
	ChallengeCloseCode = rule.ChallengeCloseCode
)

// Значения полей тела.
const (
	SideHome = rule.SideHome
	SideAway = rule.SideAway

	// roster_changed.change (R24)
	ChangeJoined            = rule.ChangeJoined
	ChangeLeft              = rule.ChangeLeft
	ChangePromoted          = rule.ChangePromoted
	ChangeAdded             = rule.ChangeAdded
	ChangeOfferExpired      = rule.ChangeOfferExpired
	ChangeRescheduleDropped = rule.ChangeRescheduleDropped
	ChangeTeamLeft          = rule.ChangeTeamLeft
	ChangeAccountGone       = rule.ChangeAccountGone

	// cancelled.code и cancelled.source
	CancelWeather          = rule.CancelWeather
	CancelPitchProblem     = rule.CancelPitchProblem
	CancelNotEnoughPlayers = rule.CancelNotEnoughPlayers
	CancelChangedPlans     = rule.CancelChangedPlans
	CancelOther            = rule.CancelOther
	CancelFake             = rule.CancelFake
	CancelNoBooking        = rule.CancelNoBooking
	CancelUnsafe           = rule.CancelUnsafe
	CancelRules            = rule.CancelRules
	CancelPitchGone        = rule.CancelPitchGone
	CancelOrganizerGone    = rule.CancelOrganizerGone
	CancelledByCaptain     = rule.SourceCaptain
	CancelledByModerator   = rule.SourceModerator
	CancelledBySystem      = rule.SourceSystem

	// participant_removed.reason_code
	RemoveNoPlace   = rule.EndNoPlace
	RemoveRules     = rule.EndRules
	RemoveDuplicate = rule.EndDuplicate
	RemoveOther     = rule.EndOther

	// updated.source
	UpdatedByLeader      = app.UpdatedByLeader
	UpdatedByPitchMerged = app.UpdatedByPitchMerged

	// имена в updated.fields
	FieldVisibility   = app.FieldVisibility
	FieldBenchPerSide = app.FieldBenchPerSide
	FieldMinPlayers   = app.FieldMinPlayers
	FieldMinAge       = app.FieldMinAge
	FieldMaxAge       = app.FieldMaxAge
	FieldMinSkill     = app.FieldMinSkill
	FieldMaxSkill     = app.FieldMaxSkill
	FieldPositions    = app.FieldPositions
	FieldPrice        = app.FieldPrice
	FieldPayee        = app.FieldPayee
	FieldBenchPays    = app.FieldBenchPays
	FieldGKRotation   = app.FieldGKRotation
	FieldDescription  = app.FieldDescription
	FieldAwayRent     = app.FieldAwayRent
	FieldRoster       = app.FieldRoster
	FieldPitch        = app.FieldPitch

	// request_decided.decision
	DecisionConfirmed = app.DecisionConfirmed
	DecisionWaitlist  = app.DecisionWaitlist
	DecisionRejected  = app.DecisionRejected

	// challenge_closed.code
	ChallengeMatched        = rule.ChallengeMatched
	ChallengeDeclined       = rule.ChallengeDeclined
	ChallengeExpired        = rule.ChallengeExpired
	ChallengeWithdrawn      = rule.ChallengeWithdrawn
	ChallengeMatchCancelled = rule.ChallengeMatchCancelled
	ChallengeMatchChanged   = rule.ChallengeMatchChanged
)

// UpdateFields — все имена updated.fields; MoneyFields — те, что меняют долю игрока или получателя: одно из них в fields —
// «изменились деньги».
var (
	UpdateFields = app.UpdateFields
	MoneyFields  = app.MoneyFields
)

// EventTypes — все события модуля (сверка каталога в тестах).
func EventTypes() []string { return app.EventTypes() }

// Published — матч опубликован.
func Published(r MatchRef, by *uuid.UUID) events.Event {
	return app.Published(r, by)
}

// Updated — правка матча; fields не пуст (проверяет вызывающий) и копируется.
func Updated(r MatchRef, by *uuid.UUID, fields []string, source UpdateSource) events.Event {
	return app.Updated(r, by, fields, source)
}

// Rescheduled — матч перенесён со времени was на next, у каждого — пояс своего поля: перенос бывает и в город другого
// пояса. Времена идут только на признаки urgent и early: в теле события их нет.
func Rescheduled(r MatchRef, by *uuid.UUID, was time.Time, wasLoc *time.Location, next time.Time, nextLoc *time.Location,
	now time.Time) events.Event {
	return app.Rescheduled(r, by, was, wasLoc, next, nextLoc, now)
}

// RescheduleClosed — срок ответа на перенос вышел.
func RescheduleClosed(r MatchRef) events.Event {
	return app.RescheduleClosed(r)
}

// Confirmed — матч состоится: собрался минимум или ведущий нажал «Играем всё равно» (forced).
func Confirmed(r MatchRef, by *uuid.UUID, forced bool) events.Event {
	return app.Confirmed(r, by, forced)
}

// QuorumWarning — минимума нет на ступени stage (1 или 2).
func QuorumWarning(r MatchRef, stage int) events.Event {
	return app.QuorumWarning(r, stage)
}

// Cancelled — матч отменён.
func Cancelled(r MatchRef, by *uuid.UUID, code CancelCode, source CancelSource) events.Event {
	return app.Cancelled(r, by, code, source)
}

// Started — матч начался.
func Started(r MatchRef) events.Event {
	return app.Started(r)
}

// Finished — время матча вышло.
func Finished(r MatchRef) events.Event {
	return app.Finished(r)
}

// Expired — протокол не подан в срок.
func Expired(r MatchRef) events.Event {
	return app.Expired(r)
}

// RosterChanged — состав или очередь изменились на одного человека; исключение ведущим — ParticipantRemoved (R24).
func RosterChanged(r MatchRef, by *uuid.UUID, userID uuid.UUID, side *Side, change RosterChange) events.Event {
	return app.RosterChanged(r, by, userID, side, change)
}

// Requested — игрок попросился в матч.
func Requested(r MatchRef, by *uuid.UUID, userID uuid.UUID, side *Side) events.Event {
	return app.Requested(r, by, userID, side)
}

// RequestDecided — ведущий решил просьбу.
func RequestDecided(r MatchRef, by *uuid.UUID, userID uuid.UUID, decision RequestDecision) events.Event {
	return app.RequestDecided(r, by, userID, decision)
}

// Invited — ведущий позвал игрока.
func Invited(r MatchRef, by *uuid.UUID, userID uuid.UUID) events.Event {
	return app.Invited(r, by, userID)
}

// InviteDeclined — игрок отказался от приглашения invitedBy.
func InviteDeclined(r MatchRef, by *uuid.UUID, userID, invitedBy uuid.UUID) events.Event {
	return app.InviteDeclined(r, by, userID, invitedBy)
}

// SpotOffered — место удержано за человеком из очереди; offerNo — match_participants.offer_no.
func SpotOffered(r MatchRef, by *uuid.UUID, userID uuid.UUID, offerNo int, side Side) events.Event {
	return app.SpotOffered(r, by, userID, offerNo, side)
}

// SpotOpen — свободное место берёт первый из очереди.
func SpotOpen(r MatchRef, by *uuid.UUID, side *Side) events.Event {
	return app.SpotOpen(r, by, side)
}

// ParticipantRemoved — ведущий исключил игрока.
func ParticipantRemoved(r MatchRef, by *uuid.UUID, userID uuid.UUID, side Side, reason RemoveReason) events.Event {
	return app.ParticipantRemoved(r, by, userID, side, reason)
}

// OpponentJoined — команда teamID стала гостями матча.
func OpponentJoined(r MatchRef, by *uuid.UUID, teamID uuid.UUID) events.Event {
	return app.OpponentJoined(r, by, teamID)
}

// OpponentLeft — гости teamID снялись или сняты.
func OpponentLeft(r MatchRef, by *uuid.UUID, teamID uuid.UUID) events.Event {
	return app.OpponentLeft(r, by, teamID)
}

// ChallengeCreated — хозяева ищут соперника; toTeamID nil — открытый вызов.
func ChallengeCreated(r MatchRef, by *uuid.UUID, challengeID uuid.UUID, toTeamID *uuid.UUID) events.Event {
	return app.ChallengeCreated(r, by, challengeID, toTeamID)
}

// ChallengeResponded — команда teamID откликнулась на вызов.
func ChallengeResponded(r MatchRef, by *uuid.UUID, challengeID uuid.UUID, toTeamID *uuid.UUID, teamID uuid.UUID) events.Event {
	return app.ChallengeResponded(r, by, challengeID, toTeamID, teamID)
}

// ChallengeClosed — вызов закрыт с кодом.
func ChallengeClosed(r MatchRef, by *uuid.UUID, challengeID uuid.UUID, toTeamID *uuid.UUID, code ChallengeCloseCode) events.Event {
	return app.ChallengeClosed(r, by, challengeID, toTeamID, code)
}
