package players

import (
	"wf/backend/internal/platform/events"
	"wf/backend/internal/players/internal/app"
)

// События players (спека §9) — контракт для подписчиков будущих модулей (matches, stats, notify). Источник — сценарии
// internal/app (они публикуют события в своей транзакции и корень не импортируют), здесь — те же имена и конструкторы.
// Агрегат player_profile: id игрока и player_profiles.version после изменения. Payload без значений полей, ника и даты
// рождения (TestEventPayloadsNoPII), схема v1.
const (
	EventProfileUpdated    = app.EventProfileUpdated
	EventVisibilityChanged = app.EventVisibilityChanged
	EventFieldsCleared     = app.EventFieldsCleared
	AggregateProfile       = app.AggregateProfile
)

// Payload событий.
type (
	ProfileRef               = app.ProfileRef
	ProfileUpdatedPayload    = app.ProfileUpdatedPayload
	VisibilityChangedPayload = app.VisibilityChangedPayload
	FieldsClearedPayload     = app.FieldsClearedPayload
)

// EventTypes — все события модуля (сверка каталога в тестах).
func EventTypes() []string { return app.EventTypes() }

// ProfileUpdated — players.profile_updated {user_id, fields}.
func ProfileUpdated(r ProfileRef, fields []string) events.Event { return app.ProfileUpdated(r, fields) }

// VisibilityChanged — players.visibility_changed {user_id, public}.
func VisibilityChanged(r ProfileRef, public bool) events.Event {
	return app.VisibilityChanged(r, public)
}

// FieldsCleared — players.fields_cleared {user_id, fields, reason_code}.
func FieldsCleared(r ProfileRef, fields []string, reasonCode string) events.Event {
	return app.FieldsCleared(r, fields, reasonCode)
}
