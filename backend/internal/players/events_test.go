package players_test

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

	"wf/backend/internal/platform/events"
	"wf/backend/internal/players"
)

// -update перезаписывает golden-файлы (go test ./internal/players/ -run TestEventPayloadsGolden -update), затем
// node_modules/.bin/prettier --write backend/internal/players/testdata/events — иначе pre-commit отклонит формат.
var update = flag.Bool("update", false, "перезаписать testdata/events/*.golden.json")

var (
	evUser = uuid.MustParse("01930000-0000-7000-8000-000000000001")
	evRef  = players.ProfileRef{UserID: evUser, Version: 3}
)

// allEvents — по конструктору на событие каталога (спека §9); имя — golden-файл.
func allEvents() map[string]events.Event {
	return map[string]events.Event{
		"profile_updated":    players.ProfileUpdated(evRef, []string{"primary_position", "display_name"}),
		"visibility_changed": players.VisibilityChanged(evRef, true),
		"fields_cleared":     players.FieldsCleared(evRef, []string{"motto"}, "offensive"),
	}
}

// Конверт и payload каждого события равны golden-файлу: подписчики будущих модулей читают ровно эту схему.
func TestEventPayloadsGolden(t *testing.T) {
	t.Parallel()
	evs := allEvents()
	if len(evs) != len(players.EventTypes()) {
		t.Fatalf("конструкторов %d, событий в каталоге %d", len(evs), len(players.EventTypes()))
	}
	types := map[string]bool{}
	for name, e := range evs {
		types[e.Type] = true
		if e.Type != "players."+name || e.SchemaVersion != 1 || e.AggregateType != players.AggregateProfile ||
			e.AggregateID != evUser || e.AggregateVersion != 3 {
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
		path := filepath.Join("testdata", "events", name+".golden.json")
		if *update {
			if err := os.WriteFile(path, got, 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := fs.ReadFile(os.DirFS(filepath.Join("testdata", "events")), name+".golden.json")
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
	for _, typ := range players.EventTypes() {
		if !types[typ] {
			t.Errorf("событие %s без конструктора в тесте", typ)
		}
	}
}

// Payload — только id, имена полей и коды (спека §9, §1.4): ни значений свободного текста, ни ника, ни даты рождения —
// по ключам JSON любой вложенности; конструктор копирует список полей (вызывающий не меняет payload задним числом).
func TestEventPayloadsNoPII(t *testing.T) {
	t.Parallel()
	banned := []string{"display_name", "motto", "nickname", "birth", "favourite_club", "height", "age", "email"}
	var walk func(name string, v any)
	walk = func(name string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, sub := range x {
				for _, b := range banned {
					if strings.Contains(strings.ToLower(k), b) {
						t.Errorf("%s: ключ %q — ПД", name, k)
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
	fields := []string{"motto"}
	e := players.ProfileUpdated(evRef, fields)
	fields[0] = "Костя"
	if p := e.Payload.(players.ProfileUpdatedPayload); p.Fields[0] != "motto" {
		t.Errorf("payload делит срез с вызывающим: %v", p.Fields)
	}
}
