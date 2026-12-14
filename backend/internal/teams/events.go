package teams

import (
	"github.com/google/uuid"

	"wf/backend/internal/platform/events"
	"wf/backend/internal/teams/internal/app"
)

// События teams (спека §9) — контракт для подписчиков будущих модулей (matches, notify, stats). Источник — сценарии
// internal/app (они публикуют события в своей транзакции и корень не импортируют), здесь — те же имена и конструкторы.
// Агрегат team — id команды и teams.version после изменения. Payload — только id и коды (TestEventPayloadsNoPII), схема
// v1. Обращения (join_requested, join_decided, invited, invitation_decided) добавляет Task 7.
const (
	EventCreated      = app.EventCreated
	EventUpdated      = app.EventUpdated
	EventRenamed      = app.EventRenamed
	EventDisbanded    = app.EventDisbanded
	EventMemberJoined = app.EventMemberJoined
	EventMemberLeft   = app.EventMemberLeft
	EventVice         = app.EventVice
	AggregateTeam     = app.AggregateTeam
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
