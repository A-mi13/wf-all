package teams_test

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
	"wf/backend/internal/teams"
)

// -update перезаписывает golden-файлы (go test ./internal/teams/ -run TestEventPayloadsGolden -update), затем
// node_modules/.bin/prettier --write backend/internal/teams/testdata — иначе pre-commit отклонит формат.
var update = flag.Bool("update", false, "перезаписать testdata/*.golden.json")

var (
	evTeam  = uuid.MustParse("01930000-0000-7000-8000-000000000001")
	evCity  = uuid.MustParse("01930000-0000-7000-8000-000000000002")
	evUser  = uuid.MustParse("01930000-0000-7000-8000-000000000003")
	evOther = uuid.MustParse("01930000-0000-7000-8000-000000000004")
	evReq   = uuid.MustParse("01930000-0000-7000-8000-000000000005")
	evRef   = teams.TeamRef{ID: evTeam, CityID: evCity, Version: 3}
)

// allEvents — по конструктору на событие каталога (спека §9); имя — golden-файл.
func allEvents() map[string]events.Event {
	return map[string]events.Event{
		"created":       teams.Created(evRef, evUser),
		"updated":       teams.Updated(evRef, []string{"roster_limit", "description", "colors"}, teams.SourceTeam),
		"renamed":       teams.Renamed(evRef, teams.SourceTeam),
		"disbanded":     teams.Disbanded(evRef, "disbanded"),
		"member_joined": teams.MemberJoined(evRef, evUser, teams.PathCreate),
		"member_left":   teams.MemberLeft(evRef, evUser, teams.MemberStatusLeft, "team_disbanded"),
		"vice_changed":  teams.ViceChanged(evRef, &evUser, &evOther),
		// обращения (Task 7): id обращения и коды, без сообщения заявки
		"join_requested":     teams.JoinRequested(evRef, evReq, evUser, teams.SourceLink),
		"join_decided":       teams.JoinDecided(evRef, evReq, evUser, teams.DecisionDeclined, ptr("not_a_fit")),
		"invited":            teams.Invited(evRef, evReq, evUser, evOther),
		"invitation_decided": teams.InvitationDecided(evRef, evReq, evUser, &evOther, teams.DecisionAccepted),
		// капитанство (план 2, R13)
		"paused":           teams.Paused(evRef, "captain_away"),
		"resumed":          teams.Resumed(evRef),
		"captain_changed":  teams.CaptainChanged(evRef, evUser, evOther, teams.ViaTransfer),
		"transfer_started": teams.TransferStarted(evRef, evReq, evUser, evOther, "captain"),
		"transfer_decided": teams.TransferDecided(evRef, evReq, evUser, evOther, "failed", ptr("captain_elsewhere_in_city")),
		"claim_decided":    teams.ClaimDecided(evRef, evReq, evUser, "withdrawn", ptr("captain_changed")),
		// «капитан пропал» (Task 7): основание без дня активности капитана (Р59)
		"captaincy_claimed": teams.CaptaincyClaimed(evRef, evReq, evUser, "captain_inactive"),
	}
}

// Конверт и payload каждого события равны golden-файлу: подписчики будущих модулей читают ровно эту схему.
func TestEventPayloadsGolden(t *testing.T) {
	t.Parallel()
	evs := allEvents()
	if len(evs) != len(teams.EventTypes()) {
		t.Fatalf("конструкторов %d, событий в каталоге %d", len(evs), len(teams.EventTypes()))
	}
	types := map[string]bool{}
	for name, e := range evs {
		types[e.Type] = true
		if e.Type != "teams."+name || e.SchemaVersion != 1 || e.AggregateType != teams.AggregateTeam ||
			e.AggregateID != evTeam || e.AggregateVersion != 3 {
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
	for _, typ := range teams.EventTypes() {
		if !types[typ] {
			t.Errorf("событие %s без конструктора в тесте", typ)
		}
	}
}

// Payload — только id и коды (спека §9, §3.15, Р38): ни названия, ни описания, ни display_name, ни ника — по ключам
// JSON любой вложенности и по значениям-строкам golden; конструктор копирует список полей и указатели.
func TestEventPayloadsNoPII(t *testing.T) {
	t.Parallel()
	banned := []string{"name", "description", "nickname", "message", "slug", "birth", "age", "email", "phone"}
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
	fields := []string{"description"}
	e := teams.Updated(evRef, fields, teams.SourceTeam)
	fields[0] = "Быки"
	if p := e.Payload.(teams.UpdatedPayload); p.Fields[0] != "description" {
		t.Errorf("payload делит срез с вызывающим: %v", p.Fields)
	}
	from := evUser
	v := teams.ViceChanged(evRef, &from, nil)
	from = evOther
	if p := v.Payload.(teams.ViceChangedPayload); *p.From != evUser || p.To != nil {
		t.Errorf("payload делит указатель с вызывающим: %+v", p)
	}
}

// Позвавшего нет — invited_by: null, а не пропуск ключа; id позвавшего копируется.
func TestInvitationDecidedInvitedBy(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(teams.InvitationDecided(evRef, evReq, evUser, nil, teams.DecisionDeclined).Payload)
	if err != nil || !strings.Contains(string(raw), `"invited_by":null`) {
		t.Fatalf("без позвавшего: %s %v", raw, err)
	}
	by := evOther
	e := teams.InvitationDecided(evRef, evReq, evUser, &by, teams.DecisionDeclined)
	by = evTeam
	if p := e.Payload.(teams.InvitationDecidedPayload); p.InvitedBy == nil || *p.InvitedBy != evOther {
		t.Fatalf("invited_by: %v", p.InvitedBy)
	}
}
