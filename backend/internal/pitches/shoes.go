package pitches

import "wf/backend/internal/pitches/internal/domain"

// PhotoOwnerType — тип владельца фото поля в media (R15): OwnerRef{Type: PhotoOwnerType, ID: pitch_id}; подписчик
// событий media пропускает события с иным owner_type.
const PhotoOwnerType = domain.PhotoOwnerType

// Перечисления поля для соседей (matches, notify) — те же значения, что в домене и контракте.
type (
	Surface   = domain.Surface
	Kind      = domain.Kind
	ShoeClass = domain.ShoeClass
)

// Shoes — классы обуви для покрытия и типа (спека §3.7, §10.4), первый — рекомендованный; копия. Неизвестное
// сочетание — nil. Обёртка над доменом, чтобы matches и notify не повторяли таблицу.
func Shoes(s Surface, k Kind) []ShoeClass { return domain.Shoes(s, k) }
