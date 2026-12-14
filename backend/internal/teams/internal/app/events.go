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
	AggregateTeam      = "team"
	eventSchemaVersion = 1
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
)

// EventTypes — все события модуля (сверка каталога в тестах).
func EventTypes() []string {
	return []string{EventCreated, EventUpdated, EventRenamed, EventDisbanded, EventMemberJoined, EventMemberLeft,
		EventVice}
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
