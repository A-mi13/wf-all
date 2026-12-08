package pitches_test

import (
	"context"
	"net/http"
	"testing"

	"wf/backend/internal/pitches"
	"wf/backend/internal/platform/httpx"
	"wf/backend/internal/platform/perm"
)

// TestQueryInvalidUTF8 — q с невалидным UTF-8 (?q=%FF; ревью Task 9 m1): публичный список города, поиск и очередь
// админки — 400 validation.failed по query.q, а не 500 (Postgres отвергает такую строку параметра — 22021).
func TestQueryInvalidUTF8(t *testing.T) {
	t.Parallel()
	e := newEnvAs(t, "admin")
	ctx := context.Background()
	viewer := e.player(t, "qu_viewer")
	adm, st := e.admin(), staffAs(perm.Owner)
	for _, q := range []string{"\xff", "шко\xffла"} {
		_, err1 := e.svc().ListCity(ctx, viewer, e.city, pitches.ListFilter{Q: q}, "")
		_, err2 := adm.Search(ctx, st, pitches.AdminSearch{CityID: e.city, Q: q})
		_, err3 := adm.Queue(ctx, st, pitches.QueueFilter{Q: q})
		for i, err := range []error{err1, err2, err3} {
			if err == nil {
				t.Fatalf("q=%q, вызов %d: нет ошибки", q, i+1)
			}
			if p := problem(t, err); p.Status != http.StatusBadRequest || p.Code != httpx.CodeValidationFailed ||
				len(p.Errors) != 1 || p.Errors[0].Field != "query.q" {
				t.Fatalf("q=%q, вызов %d: %+v", q, i+1, p)
			}
		}
	}
}
