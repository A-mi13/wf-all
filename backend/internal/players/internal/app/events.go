package app

import (
	"slices"

	"github.com/google/uuid"

	"wf/backend/internal/platform/events"
)

// События players (спека §9): агрегат player_profile — user_id и player_profiles.version после изменения в той же tx.
// Payload — только id, имена полей и непрофильные значения: значений полей, ника, даты рождения нет
// (TestEventPayloadsNoPII). Корень players переэкспортирует имена и конструкторы.
const (
	EventProfileUpdated    = "players.profile_updated"
	EventVisibilityChanged = "players.visibility_changed"
	EventFieldsCleared     = "players.fields_cleared"
	AggregateProfile       = "player_profile"
	eventSchemaVersion     = 1
)

// EventTypes — все события модуля (сверка каталога в тестах).
func EventTypes() []string {
	return []string{EventProfileUpdated, EventVisibilityChanged, EventFieldsCleared}
}

// ProfileRef — агрегат player_profile: id игрока и версия профиля после изменения.
type ProfileRef struct {
	UserID  uuid.UUID
	Version int64
}

// ProfileUpdatedPayload — players.profile_updated: имена изменённых полей (имена контракта).
type ProfileUpdatedPayload struct {
	UserID uuid.UUID `json:"user_id"`
	Fields []string  `json:"fields"`
}

// VisibilityChangedPayload — players.visibility_changed: действует ли согласие на показ всем после изменения.
type VisibilityChangedPayload struct {
	UserID uuid.UUID `json:"user_id"`
	Public bool      `json:"public"`
}

// FieldsClearedPayload — players.fields_cleared: очищенные сотрудником поля и код причины (текста полей нет).
type FieldsClearedPayload struct {
	UserID     uuid.UUID `json:"user_id"`
	Fields     []string  `json:"fields"`
	ReasonCode string    `json:"reason_code"`
}

func profileEvent(typ string, r ProfileRef, payload any) events.Event {
	return events.Event{Type: typ, SchemaVersion: eventSchemaVersion, AggregateType: AggregateProfile,
		AggregateID: r.UserID, AggregateVersion: r.Version, Payload: payload}
}

// ProfileUpdated — игрок изменил поля профиля (список не пуст — вызывающий проверяет).
func ProfileUpdated(r ProfileRef, fields []string) events.Event {
	return profileEvent(EventProfileUpdated, r, ProfileUpdatedPayload{UserID: r.UserID, Fields: slices.Clone(fields)})
}

// VisibilityChanged — согласие на показ всем дано, изменён набор полей или отозвано.
func VisibilityChanged(r ProfileRef, public bool) events.Event {
	return profileEvent(EventVisibilityChanged, r, VisibilityChangedPayload{UserID: r.UserID, Public: public})
}

// FieldsCleared — сотрудник очистил свободный текст (план players, Task 6).
func FieldsCleared(r ProfileRef, fields []string, reasonCode string) events.Event {
	return profileEvent(EventFieldsCleared, r,
		FieldsClearedPayload{UserID: r.UserID, Fields: slices.Clone(fields), ReasonCode: reasonCode})
}
