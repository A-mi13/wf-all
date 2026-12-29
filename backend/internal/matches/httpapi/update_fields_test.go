package httpapi_test

import (
	"slices"
	"testing"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/matches"
)

// Имена в updated.fields — ровно изменяемые свойства MatchUpdate контракта и две правки не через updateMatch: notify узнаёт
// поля по строкам, и опечатка молча оставила бы человека без уведомления. edit_version — не поле матча.
func TestUpdateFieldsMatchContract(t *testing.T) {
	t.Parallel()
	spec, err := oapi.GetSpec()
	if err != nil {
		t.Fatal(err)
	}
	ref := spec.Components.Schemas["MatchUpdate"]
	if ref == nil || ref.Value == nil {
		t.Fatal("нет схемы MatchUpdate")
	}
	want := []string{"pitch", "roster"}
	for name := range ref.Value.Properties {
		if name != "edit_version" {
			want = append(want, name)
		}
	}
	slices.Sort(want)
	if got := slices.Sorted(slices.Values(matches.UpdateFields)); !slices.Equal(got, want) {
		t.Errorf("UpdateFields %v, в контракте %v", got, want)
	}
	// смена денег: любое из полей меняет долю игрока или получателя
	if got := slices.Sorted(slices.Values(matches.MoneyFields)); !slices.Equal(got,
		[]string{"away_rent", "bench_pays", "payee_user_id", "price"}) {
		t.Errorf("MoneyFields %v", got)
	}
}
