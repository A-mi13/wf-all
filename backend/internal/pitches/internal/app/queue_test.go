package app

import (
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/platform/auth"
	"wf/backend/internal/platform/perm"
)

// Скоуп списков (backend-platform.md, журнал): глобальная роль — все города; модератор — не-nil копия его городов
// (без городов — ни одного, а не все), выбор — по GrantAllow, а не по длине среза.
func TestScope(t *testing.T) {
	city := uuid.New()
	mod := &auth.Staff{Role: string(perm.Moderator), CityIDs: []uuid.UUID{city}, Grants: perm.Grants(perm.Moderator)}
	all, cities := scope(mod, PermRead)
	if all || len(cities) != 1 || cities[0] != city {
		t.Fatalf("модератор: all %v, города %v", all, cities)
	}
	cities[0] = uuid.Nil
	if mod.CityIDs[0] != city {
		t.Fatal("скоуп делит память с CityIDs сессии")
	}
	all, cities = scope(&auth.Staff{Role: string(perm.Moderator), Grants: perm.Grants(perm.Moderator)}, PermRead)
	if all || cities == nil || len(cities) != 0 {
		t.Fatalf("модератор без городов: all %v, города %#v", all, cities)
	}
	for _, r := range []perm.Role{perm.Owner, perm.Admin, perm.Support} {
		if all, _ := scope(&auth.Staff{Role: string(r), Grants: perm.Grants(r)}, PermRead); !all {
			t.Fatalf("%s: не все города", r)
		}
	}
}
