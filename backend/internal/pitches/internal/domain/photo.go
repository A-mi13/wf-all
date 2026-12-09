package domain

// Фото поля в media (спека §3.5, §10.4, R15): цель загрузки и тип владельца — одна строка "pitch_photo"; владелец
// объекта — OwnerRef{Type: PhotoOwnerType, ID: pitch_id}. Тип владельца входит в OwnerTypes ровно одной цели
// (backend-media.md): AttachInTx цель не принимает, сверяет только тип владельца.
const (
	PhotoPurpose   = "pitch_photo"
	PhotoOwnerType = "pitch_photo"
)
