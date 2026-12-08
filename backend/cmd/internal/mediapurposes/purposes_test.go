//go:build !wf_e2e

package mediapurposes

import (
	"slices"
	"testing"

	"wf/backend/internal/media"
)

// R12: прод-сборка (без тега wf_e2e) — ровно боевые цели владельцев (план pitches: pitch_photo), ни одной тестовой;
// проверка содержимого выключена; реестр собирается.
func TestProdPurposes(t *testing.T) {
	t.Parallel()
	if p := Purposes(); len(p) != 1 || p[0].Name != "pitch_photo" {
		t.Fatalf("прод-сборка: цели %v", p)
	}
	r, err := Registry()
	if err != nil || !slices.Equal(r.Names(), []string{"pitch_photo"}) {
		t.Fatalf("реестр прод-сборки: %v %v", r, err)
	}
	if Check() != media.CheckOff {
		t.Fatal("прод-сборка: проверка содержимого не CheckOff")
	}
}
