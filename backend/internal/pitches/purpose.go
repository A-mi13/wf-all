package pitches

import (
	"wf/backend/internal/media"
	"wf/backend/internal/pitches/internal/domain"
)

// photoMaxBytes — предел файла фото поля (спека media §2.2: 15 МБ — двоичные мегабайты, как квоты media).
const photoMaxBytes = 15 << 20

// Purpose — цель загрузки фото поля (спека §3.5, §10.4; спека media §2.2): публичная, вход JPEG/PNG/WebP, 15 МиБ и
// 40 Мп, варианты thumb 320, card 960, full 1920 — WebP с потерями q80; владелец — только PhotoOwnerType; порт
// проверки содержимого вызывается (в прод-сборке он CheckOff — mediapurposes.Check). Строка в
// cmd/internal/mediapurposes.prodPurposes — одинаковый реестр у api, admin-api и воркера. Новый срез на вызов.
func Purpose() media.Purpose {
	return media.Purpose{
		Name:       domain.PhotoPurpose,
		Visibility: media.VisibilityPublic,
		Inputs:     []media.InputKind{media.InputJPEG, media.InputPNG, media.InputWebP},
		MaxBytes:   photoMaxBytes,
		MaxPixels:  40_000_000,
		Variants: []media.Variant{
			{Name: "thumb", MaxSide: 320, Lossy: true, Quality: 80},
			{Name: "card", MaxSide: 960, Lossy: true, Quality: 80},
			{Name: "full", MaxSide: 1920, Lossy: true, Quality: 80},
		},
		OwnerTypes:   []string{domain.PhotoOwnerType},
		ContentCheck: true,
	}
}
