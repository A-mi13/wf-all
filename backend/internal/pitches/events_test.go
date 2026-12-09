package pitches_test

import (
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/pitches"
	"wf/backend/internal/platform/events"
)

// -update перезаписывает golden-файлы (go test ./internal/pitches/ -run TestEventPayloadsGolden -update), затем
// node_modules/.bin/prettier --write backend/internal/pitches/testdata — иначе pre-commit отклонит формат.
var update = flag.Bool("update", false, "перезаписать testdata/*.golden.json")

var (
	evPitch    = uuid.MustParse("01930000-0000-7000-8000-000000000001")
	evCity     = uuid.MustParse("01930000-0000-7000-8000-000000000002")
	evUser     = uuid.MustParse("01930000-0000-7000-8000-000000000003")
	evInto     = uuid.MustParse("01930000-0000-7000-8000-000000000004")
	evProposal = uuid.MustParse("01930000-0000-7000-8000-000000000005")
	evRef      = pitches.PitchRef{ID: evPitch, CityID: evCity, Version: 3}
	evPropRef  = pitches.ProposalRef{ID: evProposal, Version: 2}
)

// allEvents — по конструктору на событие каталога (спека §9); имя — golden-файл.
func allEvents() map[string]events.Event {
	code := "incorrect"
	return map[string]events.Event{
		"submitted":     pitches.Submitted(evRef, evUser),
		"published":     pitches.Published(evRef, evUser),
		"rejected":      pitches.Rejected(evRef, evUser, "duplicate"),
		"changed":       pitches.Changed(evRef, []string{"name", "note", "surface"}, pitches.SourceAuthor),
		"closed":        pitches.Closed(evRef, "gone"),
		"merged":        pitches.Merged(evRef, evInto),
		"edit_proposed": pitches.EditProposed(evPropRef, evPitch, evCity, evUser),
		"edit_decided":  pitches.EditDecided(evPropRef, evPitch, evUser, pitches.DecisionRejected, &code),
	}
}

// Конверт и payload каждого события равны golden-файлу: подписчики будущих модулей читают ровно эту схему.
func TestEventPayloadsGolden(t *testing.T) {
	t.Parallel()
	evs := allEvents()
	if len(evs) != len(pitches.EventTypes()) {
		t.Fatalf("конструкторов %d, событий в каталоге %d", len(evs), len(pitches.EventTypes()))
	}
	types := map[string]bool{}
	for name, e := range evs {
		types[e.Type] = true
		agg, ver := pitches.AggregatePitch, int64(3)
		if strings.HasPrefix(name, "edit_") {
			agg, ver = pitches.AggregateProposal, 2
		}
		if e.Type != "pitches."+name || e.SchemaVersion != 1 || e.AggregateType != agg || e.AggregateVersion != ver {
			t.Errorf("%s: конверт %+v", name, e)
		}
		got, err := json.MarshalIndent(struct {
			Type             string `json:"type"`
			SchemaVersion    int    `json:"schema_version"`
			AggregateType    string `json:"aggregate_type"`
			AggregateID      string `json:"aggregate_id"`
			AggregateVersion int64  `json:"aggregate_version"`
			Payload          any    `json:"payload"`
		}{e.Type, e.SchemaVersion, e.AggregateType, e.AggregateID.String(), e.AggregateVersion, e.Payload}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, '\n')
		path := filepath.Join("testdata", name+".golden.json")
		if *update {
			if err := os.WriteFile(path, got, 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := fs.ReadFile(os.DirFS("testdata"), name+".golden.json")
		if err != nil {
			t.Fatalf("%s: %v (сгенерировать — -update)", name, err)
		}
		// сравнение по значению JSON: golden-файлы форматирует prettier (pre-commit)
		var g, w any
		if err := json.Unmarshal(got, &g); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(want, &w); err != nil {
			t.Fatalf("%s: golden не JSON: %v", name, err)
		}
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s: payload расходится с golden\nесть:\n%s\nждали:\n%s", name, got, want)
		}
	}
	for _, typ := range pitches.EventTypes() {
		if !types[typ] {
			t.Errorf("событие %s без конструктора в тесте", typ)
		}
	}
}

// Payload — только id, коды и имена полей (спека §9, §3.8): ни названия, ни адреса, ни заметки, ни комментариев — по
// ключам JSON любой вложенности; конструктор копирует список полей (вызывающий не меняет payload задним числом).
func TestEventPayloadsNoPII(t *testing.T) {
	t.Parallel()
	banned := []string{"name", "address", "note", "comment", "phone", "email", "nickname", "location"}
	var walk func(name string, v any)
	walk = func(name string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, sub := range x {
				for _, b := range banned {
					if strings.Contains(strings.ToLower(k), b) {
						t.Errorf("%s: ключ %q — свободный текст или ПД", name, k)
					}
				}
				walk(name, sub)
			}
		case []any:
			for _, sub := range x {
				walk(name, sub)
			}
		}
	}
	for name, e := range allEvents() {
		raw, err := json.Marshal(e.Payload)
		if err != nil {
			t.Fatal(err)
		}
		var m any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		walk(name, m)
	}
	fields := []string{"note"}
	e := pitches.Changed(evRef, fields, pitches.SourceAuthor)
	fields[0] = "Школа №25"
	if p := e.Payload.(pitches.ChangedPayload); p.Fields[0] != "note" {
		t.Errorf("payload делит срез с вызывающим: %v", p.Fields)
	}
}
