package pitches_test

import (
	"slices"
	"testing"

	"wf/backend/internal/media"
	"wf/backend/internal/pitches"
)

// Цель pitch_photo (спека §10.4, спека media §2.2): публичная, JPEG/PNG/WebP, 15 МиБ, 40 Мп, thumb 320 / card 960 /
// full 1920 WebP с потерями q80, владелец — только pitch_photo, проверка содержимого — порт (в прод-сборке CheckOff);
// реестр её принимает.
func TestPurpose(t *testing.T) {
	t.Parallel()
	p := pitches.Purpose()
	if _, err := media.NewRegistry(p); err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	want := []media.Variant{{Name: "thumb", MaxSide: 320, Lossy: true, Quality: 80},
		{Name: "card", MaxSide: 960, Lossy: true, Quality: 80}, {Name: "full", MaxSide: 1920, Lossy: true, Quality: 80}}
	if p.Name != "pitch_photo" || p.Visibility != media.VisibilityPublic || p.MaxBytes != 15<<20 ||
		p.MaxPixels != 40_000_000 || !p.ContentCheck || !slices.Equal(p.Variants, want) ||
		!slices.Equal(p.Inputs, []media.InputKind{media.InputJPEG, media.InputPNG, media.InputWebP}) ||
		!slices.Equal(p.OwnerTypes, []string{pitches.PhotoOwnerType}) {
		t.Fatalf("цель %+v", p)
	}
	// новый срез на вызов: правка копии не меняет цель
	p.Variants[0].MaxSide = 1
	if pitches.Purpose().Variants[0].MaxSide != 320 {
		t.Fatal("Purpose отдаёт общий срез")
	}
}
