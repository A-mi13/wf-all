// Package app — сценарии модуля matches. Пока здесь только события: их тела нужны подписчикам раньше кода матчей (план
// matches 1, Task 1б).
package app

import (
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/matches/internal/rule"
	"wf/backend/internal/platform/events"
)

// События matches (спека §9): агрегат match — matches.id и matches.version после изменения в той же tx. В теле только id,
// коды, признаки и schedule_version: времени, поля, адреса, ников, возраста и текстов нет (TestEventsNoSensitive) — нужное
// подписчик читает из matches_read_matches и matches_read_participants. Корень matches переэкспортирует имена и
// конструкторы. Приглашение своего id не имеет: это строка участия (матч и user_id).
const (
	EventPublished          = "matches.published"
	EventUpdated            = "matches.updated"
	EventRescheduled        = "matches.rescheduled"
	EventRescheduleClosed   = "matches.reschedule_closed"
	EventConfirmed          = "matches.confirmed"
	EventQuorumWarning      = "matches.quorum_warning"
	EventCancelled          = "matches.cancelled"
	EventStarted            = "matches.started"
	EventFinished           = "matches.finished"
	EventExpired            = "matches.expired"
	EventRosterChanged      = "matches.roster_changed"
	EventRequested          = "matches.requested"
	EventRequestDecided     = "matches.request_decided"
	EventInvited            = "matches.invited"
	EventInviteDeclined     = "matches.invite_declined"
	EventSpotOffered        = "matches.spot_offered"
	EventSpotOpen           = "matches.spot_open"
	EventParticipantRemoved = "matches.participant_removed"
	EventOpponentJoined     = "matches.opponent_joined"
	EventOpponentLeft       = "matches.opponent_left"
	EventChallengeCreated   = "matches.challenge_created"
	EventChallengeResponded = "matches.challenge_responded"
	EventChallengeClosed    = "matches.challenge_closed"

	AggregateMatch     = "match"
	eventSchemaVersion = 1
)

// EventTypes — все события модуля в порядке спеки §9 (сверка каталога в тестах).
func EventTypes() []string {
	return []string{EventPublished, EventUpdated, EventRescheduled, EventRescheduleClosed, EventConfirmed,
		EventQuorumWarning, EventCancelled, EventStarted, EventFinished, EventExpired, EventRosterChanged, EventRequested,
		EventRequestDecided, EventInvited, EventInviteDeclined, EventSpotOffered, EventSpotOpen, EventParticipantRemoved,
		EventOpponentJoined, EventOpponentLeft, EventChallengeCreated, EventChallengeResponded, EventChallengeClosed}
}

// UpdateSource — откуда правка (matches.updated).
type UpdateSource string

const (
	UpdatedByLeader      UpdateSource = "leader"       // ведущий: updateMatch, смена места и отметок
	UpdatedByPitchMerged UpdateSource = "pitch_merged" // поле слили, матч переехал (R25)
)

// Имена в fields события matches.updated: свойства MatchUpdate контракта (кроме edit_version) и две правки не через
// updateMatch.
const (
	FieldVisibility   = "visibility"
	FieldBenchPerSide = "bench_per_side"
	FieldMinPlayers   = "min_players"
	FieldMinAge       = "min_age"
	FieldMaxAge       = "max_age"
	FieldMinSkill     = "min_skill"
	FieldMaxSkill     = "max_skill"
	FieldPositions    = "positions"
	FieldPrice        = "price"
	FieldPayee        = "payee_user_id"
	FieldBenchPays    = "bench_pays"
	FieldGKRotation   = "gk_rotation"
	FieldDescription  = "description"
	FieldAwayRent     = "away_rent"

	FieldRoster = "roster" // смена места внутри состава и отметки (R24)
	FieldPitch  = "pitch"  // переезд при слиянии поля (R25)
)

// UpdateFields — все имена; с контрактом сверяет TestUpdateFieldsMatchContract (matches/httpapi). MoneyFields — те, что меняют долю игрока
// или получателя: одно из них в fields — «изменились деньги».
var (
	UpdateFields = []string{FieldVisibility, FieldBenchPerSide, FieldMinPlayers, FieldMinAge, FieldMaxAge, FieldMinSkill,
		FieldMaxSkill, FieldPositions, FieldPrice, FieldPayee, FieldBenchPays, FieldGKRotation, FieldDescription, FieldAwayRent,
		FieldRoster, FieldPitch}
	MoneyFields = []string{FieldPrice, FieldPayee, FieldBenchPays, FieldAwayRent}
)

// RequestDecision — чем кончилась просьба (matches.request_decided).
type RequestDecision string

const (
	DecisionConfirmed RequestDecision = "confirmed" // место есть
	DecisionWaitlist  RequestDecision = "waitlist"  // одобрена, мест нет
	DecisionRejected  RequestDecision = "rejected"
)

// MatchRef — агрегат match после изменения: id, город матча, matches.version и matches.schedule_version.
type MatchRef struct {
	ID, CityID      uuid.UUID
	Version         int64
	ScheduleVersion int64
}

// MatchPayload — общее тело всех событий модуля; у published, reschedule_closed, started, finished и expired — всё тело.
// ByUserID — кто сделал (себе уведомлений не шлют); null — система или модератор.
type MatchPayload struct {
	MatchID         uuid.UUID  `json:"match_id"`
	CityID          uuid.UUID  `json:"city_id"`
	ScheduleVersion int64      `json:"schedule_version"`
	ByUserID        *uuid.UUID `json:"by_user_id"`
}

// UpdatedPayload — matches.updated: имена изменённых полей и источник; значений нет.
type UpdatedPayload struct {
	MatchPayload
	Fields []string     `json:"fields"`
	Source UpdateSource `json:"source"`
}

// RescheduledPayload — matches.rescheduled: признаки срочности; самих времён нет.
type RescheduledPayload struct {
	MatchPayload
	Urgent bool `json:"urgent"`
	Early  bool `json:"early"`
}

// ConfirmedPayload — matches.confirmed; Forced — ведущий нажал «Играем всё равно», а не собрался минимум.
type ConfirmedPayload struct {
	MatchPayload
	Forced bool `json:"forced"`
}

// QuorumWarningPayload — matches.quorum_warning: ступень 1 (T−8 ч) или 2 (T−3 ч).
type QuorumWarningPayload struct {
	MatchPayload
	Stage int `json:"stage"`
}

// CancelledPayload — matches.cancelled: код причины и кто отменил; комментария нет.
type CancelledPayload struct {
	MatchPayload
	Code   rule.CancelCode   `json:"code"`
	Source rule.CancelSource `json:"source"`
}

// RosterChangedPayload — matches.roster_changed: по одному на человека. Side — сторона места, которое он занял или
// освободил, будучи подтверждённым. Подтверждён не был (ушёл из очереди, отозвал просьбу, отказался от предложения или
// дал ему истечь) — null, даже если сторону он выбирал: left со стороной значит «состав поредел».
type RosterChangedPayload struct {
	MatchPayload
	UserID uuid.UUID         `json:"user_id"`
	Side   *rule.Side        `json:"side"`
	Change rule.RosterChange `json:"change"`
}

// RequestedPayload — matches.requested: кто просится и на какую сторону (null — на любую).
type RequestedPayload struct {
	MatchPayload
	UserID uuid.UUID  `json:"user_id"`
	Side   *rule.Side `json:"side"`
}

// RequestDecidedPayload — matches.request_decided: чья просьба и решение; причины отказа нет.
type RequestDecidedPayload struct {
	MatchPayload
	UserID   uuid.UUID       `json:"user_id"`
	Decision RequestDecision `json:"decision"`
}

// InvitedPayload — matches.invited: кого позвали; кто позвал — ByUserID.
type InvitedPayload struct {
	MatchPayload
	UserID uuid.UUID `json:"user_id"`
}

// InviteDeclinedPayload — matches.invite_declined: кто отказался и кто его звал.
type InviteDeclinedPayload struct {
	MatchPayload
	UserID    uuid.UUID `json:"user_id"`
	InvitedBy uuid.UUID `json:"invited_by"`
}

// SpotOfferedPayload — matches.spot_offered: кому предложили место, номер его предложения и сторона места.
type SpotOfferedPayload struct {
	MatchPayload
	UserID  uuid.UUID `json:"user_id"`
	OfferNo int       `json:"offer_no"`
	Side    rule.Side `json:"side"`
}

// SpotOpenPayload — matches.spot_open: место берёт первый нажавший; Side null — очередь общая.
type SpotOpenPayload struct {
	MatchPayload
	Side *rule.Side `json:"side"`
}

// ParticipantRemovedPayload — matches.participant_removed: кого исключил ведущий, с какой стороны и код причины
// (no_place, rules, duplicate, other).
type ParticipantRemovedPayload struct {
	MatchPayload
	UserID     uuid.UUID    `json:"user_id"`
	Side       rule.Side    `json:"side"`
	ReasonCode rule.EndCode `json:"reason_code"`
}

// OpponentPayload — matches.opponent_joined и matches.opponent_left: команда гостей.
type OpponentPayload struct {
	MatchPayload
	TeamID uuid.UUID `json:"team_id"`
}

// ChallengeCreatedPayload — matches.challenge_created: вызов и адресат (null — открытый, «любая в городе»).
type ChallengeCreatedPayload struct {
	MatchPayload
	ChallengeID uuid.UUID  `json:"challenge_id"`
	ToTeamID    *uuid.UUID `json:"to_team_id"`
}

// ChallengeRespondedPayload — matches.challenge_responded: вызов, его адресат (null — открытый) и ответившая команда.
type ChallengeRespondedPayload struct {
	MatchPayload
	ChallengeID uuid.UUID  `json:"challenge_id"`
	ToTeamID    *uuid.UUID `json:"to_team_id"`
	TeamID      uuid.UUID  `json:"team_id"`
}

// ChallengeClosedPayload — matches.challenge_closed: вызов, его адресат (null — открытый) и код закрытия.
type ChallengeClosedPayload struct {
	MatchPayload
	ChallengeID uuid.UUID               `json:"challenge_id"`
	ToTeamID    *uuid.UUID              `json:"to_team_id"`
	Code        rule.ChallengeCloseCode `json:"code"`
}

// matchEvent — конверт события агрегата match.
func matchEvent(typ string, r MatchRef, payload any) events.Event {
	return events.Event{Type: typ, SchemaVersion: eventSchemaVersion, AggregateType: AggregateMatch,
		AggregateID: r.ID, AggregateVersion: r.Version, Payload: payload}
}

// commonBody — общее тело; by копируется.
func commonBody(r MatchRef, by *uuid.UUID) MatchPayload {
	return MatchPayload{MatchID: r.ID, CityID: r.CityID, ScheduleVersion: r.ScheduleVersion, ByUserID: clonePtr(by)}
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// У конструкторов событий, которые бывают только по расписанию (reschedule_closed, quorum_warning, started, finished,
// expired), by нет — это всегда система. У остальных by обязателен в вызове: nil — система или модератор.

// Published — матч опубликован.
func Published(r MatchRef, by *uuid.UUID) events.Event {
	return matchEvent(EventPublished, r, commonBody(r, by))
}

// Updated — правка матча; fields не пуст (проверяет вызывающий) и копируется.
func Updated(r MatchRef, by *uuid.UUID, fields []string, source UpdateSource) events.Event {
	return matchEvent(EventUpdated, r, UpdatedPayload{MatchPayload: commonBody(r, by),
		Fields: append([]string{}, fields...), Source: source})
}

// Rescheduled — матч перенесён со времени was на next, у каждого — пояс своего поля: перенос бывает и в город другого
// пояса. Времена идут только на признаки urgent и early: в теле события их нет.
func Rescheduled(r MatchRef, by *uuid.UUID, was time.Time, wasLoc *time.Location, next time.Time, nextLoc *time.Location,
	now time.Time) events.Event {
	wasUrgent, wasEarly := startFlags(was, now, wasLoc)
	nextUrgent, nextEarly := startFlags(next, now, nextLoc)
	return matchEvent(EventRescheduled, r, RescheduledPayload{MatchPayload: commonBody(r, by),
		Urgent: wasUrgent || nextUrgent, Early: wasEarly || nextEarly})
}

// startFlags — признаки одного времени старта (спека §9): early требует и раннего часа по поясу поля, и близости у одного
// и того же времени. Час — по местным часам, а не от начала суток: в день перевода часов они расходятся.
func startFlags(start, now time.Time, loc *time.Location) (urgent, early bool) {
	local := start.In(loc)
	clockTime := time.Duration(local.Hour())*time.Hour + time.Duration(local.Minute())*time.Minute
	urgent = start.Sub(now) < rule.RescheduleUrgentLead
	return urgent, urgent && clockTime < rule.EarlyStartBefore
}

// RescheduleClosed — срок ответа на перенос вышел.
func RescheduleClosed(r MatchRef) events.Event {
	return matchEvent(EventRescheduleClosed, r, commonBody(r, nil))
}

// Confirmed — матч состоится: собрался минимум или ведущий нажал «Играем всё равно» (forced).
func Confirmed(r MatchRef, by *uuid.UUID, forced bool) events.Event {
	return matchEvent(EventConfirmed, r, ConfirmedPayload{MatchPayload: commonBody(r, by), Forced: forced})
}

// QuorumWarning — минимума нет на ступени stage (1 или 2).
func QuorumWarning(r MatchRef, stage int) events.Event {
	return matchEvent(EventQuorumWarning, r, QuorumWarningPayload{MatchPayload: commonBody(r, nil), Stage: stage})
}

// Cancelled — матч отменён.
func Cancelled(r MatchRef, by *uuid.UUID, code rule.CancelCode, source rule.CancelSource) events.Event {
	return matchEvent(EventCancelled, r, CancelledPayload{MatchPayload: commonBody(r, by), Code: code, Source: source})
}

// Started — матч начался.
func Started(r MatchRef) events.Event { return matchEvent(EventStarted, r, commonBody(r, nil)) }

// Finished — время матча вышло.
func Finished(r MatchRef) events.Event { return matchEvent(EventFinished, r, commonBody(r, nil)) }

// Expired — протокол не подан в срок.
func Expired(r MatchRef) events.Event { return matchEvent(EventExpired, r, commonBody(r, nil)) }

// RosterChanged — состав или очередь изменились на одного человека; исключение ведущим — ParticipantRemoved (R24).
func RosterChanged(r MatchRef, by *uuid.UUID, userID uuid.UUID, side *rule.Side, change rule.RosterChange) events.Event {
	return matchEvent(EventRosterChanged, r,
		RosterChangedPayload{MatchPayload: commonBody(r, by), UserID: userID, Side: clonePtr(side), Change: change})
}

// Requested — игрок попросился в матч.
func Requested(r MatchRef, by *uuid.UUID, userID uuid.UUID, side *rule.Side) events.Event {
	return matchEvent(EventRequested, r, RequestedPayload{MatchPayload: commonBody(r, by), UserID: userID, Side: clonePtr(side)})
}

// RequestDecided — ведущий решил просьбу.
func RequestDecided(r MatchRef, by *uuid.UUID, userID uuid.UUID, decision RequestDecision) events.Event {
	return matchEvent(EventRequestDecided, r,
		RequestDecidedPayload{MatchPayload: commonBody(r, by), UserID: userID, Decision: decision})
}

// Invited — ведущий позвал игрока.
func Invited(r MatchRef, by *uuid.UUID, userID uuid.UUID) events.Event {
	return matchEvent(EventInvited, r, InvitedPayload{MatchPayload: commonBody(r, by), UserID: userID})
}

// InviteDeclined — игрок отказался от приглашения invitedBy.
func InviteDeclined(r MatchRef, by *uuid.UUID, userID, invitedBy uuid.UUID) events.Event {
	return matchEvent(EventInviteDeclined, r,
		InviteDeclinedPayload{MatchPayload: commonBody(r, by), UserID: userID, InvitedBy: invitedBy})
}

// SpotOffered — место удержано за человеком из очереди; offerNo — match_participants.offer_no.
func SpotOffered(r MatchRef, by *uuid.UUID, userID uuid.UUID, offerNo int, side rule.Side) events.Event {
	return matchEvent(EventSpotOffered, r,
		SpotOfferedPayload{MatchPayload: commonBody(r, by), UserID: userID, OfferNo: offerNo, Side: side})
}

// SpotOpen — свободное место берёт первый из очереди.
func SpotOpen(r MatchRef, by *uuid.UUID, side *rule.Side) events.Event {
	return matchEvent(EventSpotOpen, r, SpotOpenPayload{MatchPayload: commonBody(r, by), Side: clonePtr(side)})
}

// ParticipantRemoved — ведущий исключил игрока.
func ParticipantRemoved(r MatchRef, by *uuid.UUID, userID uuid.UUID, side rule.Side, reason rule.EndCode) events.Event {
	return matchEvent(EventParticipantRemoved, r,
		ParticipantRemovedPayload{MatchPayload: commonBody(r, by), UserID: userID, Side: side, ReasonCode: reason})
}

// OpponentJoined — команда teamID стала гостями матча.
func OpponentJoined(r MatchRef, by *uuid.UUID, teamID uuid.UUID) events.Event {
	return matchEvent(EventOpponentJoined, r, OpponentPayload{MatchPayload: commonBody(r, by), TeamID: teamID})
}

// OpponentLeft — гости teamID снялись или сняты.
func OpponentLeft(r MatchRef, by *uuid.UUID, teamID uuid.UUID) events.Event {
	return matchEvent(EventOpponentLeft, r, OpponentPayload{MatchPayload: commonBody(r, by), TeamID: teamID})
}

// ChallengeCreated — хозяева ищут соперника; toTeamID nil — открытый вызов.
func ChallengeCreated(r MatchRef, by *uuid.UUID, challengeID uuid.UUID, toTeamID *uuid.UUID) events.Event {
	return matchEvent(EventChallengeCreated, r,
		ChallengeCreatedPayload{MatchPayload: commonBody(r, by), ChallengeID: challengeID, ToTeamID: clonePtr(toTeamID)})
}

// ChallengeResponded — команда teamID откликнулась на вызов.
func ChallengeResponded(r MatchRef, by *uuid.UUID, challengeID uuid.UUID, toTeamID *uuid.UUID, teamID uuid.UUID) events.Event {
	return matchEvent(EventChallengeResponded, r, ChallengeRespondedPayload{MatchPayload: commonBody(r, by),
		ChallengeID: challengeID, ToTeamID: clonePtr(toTeamID), TeamID: teamID})
}

// ChallengeClosed — вызов закрыт с кодом.
func ChallengeClosed(r MatchRef, by *uuid.UUID, challengeID uuid.UUID, toTeamID *uuid.UUID, code rule.ChallengeCloseCode) events.Event {
	return matchEvent(EventChallengeClosed, r, ChallengeClosedPayload{MatchPayload: commonBody(r, by),
		ChallengeID: challengeID, ToTeamID: clonePtr(toTeamID), Code: code})
}
