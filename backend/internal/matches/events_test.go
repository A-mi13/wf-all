package matches_test

import (
	"encoding/json"
	"flag"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"wf/backend/internal/httpapi/public/oapi"
	"wf/backend/internal/matches"
	"wf/backend/internal/platform/events"
)

// -update перезаписывает golden-файлы (go test ./internal/matches/ -run TestEventsGolden -update), затем
// node_modules/.bin/prettier --write backend/internal/matches/testdata — иначе pre-commit отклонит формат.
var update = flag.Bool("update", false, "перезаписать testdata/*.golden.json")

var (
	evMatch     = uuid.MustParse("01930000-0000-7000-8000-000000000001")
	evCity      = uuid.MustParse("01930000-0000-7000-8000-000000000002")
	evBy        = uuid.MustParse("01930000-0000-7000-8000-000000000003")
	evUser      = uuid.MustParse("01930000-0000-7000-8000-000000000004")
	evInviter   = uuid.MustParse("01930000-0000-7000-8000-000000000005")
	evTeam      = uuid.MustParse("01930000-0000-7000-8000-000000000006")
	evToTeam    = uuid.MustParse("01930000-0000-7000-8000-000000000007")
	evChallenge = uuid.MustParse("01930000-0000-7000-8000-000000000008")
	evRef       = matches.MatchRef{ID: evMatch, CityID: evCity, Version: 7, ScheduleVersion: 3}
	evNow       = time.Date(2027, 1, 14, 12, 0, 0, 0, time.UTC)
	evZone      = time.FixedZone("UTC+3", 3*60*60)
)

func ptr[T any](v T) *T { return &v }

// allEvents — по конструктору на событие каталога (спека §9), все поля заполнены; имя — golden-файл. Перенос — 20:00
// сегодня → 09:00 через неделю: urgent и early различаются.
func allEvents() map[string]events.Event {
	home, away := ptr(matches.SideHome), ptr(matches.SideAway)
	return map[string]events.Event{
		"published": matches.Published(evRef, &evBy),
		"updated":   matches.Updated(evRef, &evBy, []string{matches.FieldPrice, matches.FieldPayee}, matches.UpdatedByLeader),
		"rescheduled": matches.Rescheduled(evRef, &evBy, time.Date(2027, 1, 14, 20, 0, 0, 0, evZone), evZone,
			time.Date(2027, 1, 21, 9, 0, 0, 0, evZone), evZone, evNow),
		"reschedule_closed":   matches.RescheduleClosed(evRef),
		"confirmed":           matches.Confirmed(evRef, &evBy, true),
		"quorum_warning":      matches.QuorumWarning(evRef, 2),
		"cancelled":           matches.Cancelled(evRef, &evBy, matches.CancelWeather, matches.CancelledByCaptain),
		"started":             matches.Started(evRef),
		"finished":            matches.Finished(evRef),
		"expired":             matches.Expired(evRef),
		"roster_changed":      matches.RosterChanged(evRef, &evBy, evUser, home, matches.ChangeAdded),
		"requested":           matches.Requested(evRef, &evUser, evUser, away),
		"request_decided":     matches.RequestDecided(evRef, &evBy, evUser, matches.DecisionWaitlist),
		"invited":             matches.Invited(evRef, &evBy, evUser),
		"invite_declined":     matches.InviteDeclined(evRef, &evUser, evUser, evInviter),
		"spot_offered":        matches.SpotOffered(evRef, &evBy, evUser, 2, matches.SideAway),
		"spot_open":           matches.SpotOpen(evRef, &evBy, away),
		"participant_removed": matches.ParticipantRemoved(evRef, &evBy, evUser, matches.SideHome, matches.RemoveNoPlace),
		"opponent_joined":     matches.OpponentJoined(evRef, &evBy, evTeam),
		"opponent_left":       matches.OpponentLeft(evRef, &evBy, evTeam),
		"challenge_created":   matches.ChallengeCreated(evRef, &evBy, evChallenge, &evToTeam),
		"challenge_responded": matches.ChallengeResponded(evRef, &evBy, evChallenge, &evToTeam, evTeam),
		"challenge_closed":    matches.ChallengeClosed(evRef, &evBy, evChallenge, &evToTeam, matches.ChallengeWithdrawn),
	}
}

// bareEvents — те же события, где всё необязательное пусто: сделала система, сторона любая, вызов открытый. События,
// у которых необязательного нет, — из allEvents.
func bareEvents() map[string]events.Event {
	out := allEvents()
	maps.Copy(out, map[string]events.Event{
		"published":   matches.Published(evRef, nil),
		"updated":     matches.Updated(evRef, nil, []string{matches.FieldPitch}, matches.UpdatedByPitchMerged),
		"rescheduled": matches.Rescheduled(evRef, nil, evNow.Add(72*time.Hour), evZone, evNow.Add(96*time.Hour), evZone, evNow),
		"confirmed":   matches.Confirmed(evRef, nil, false),
		"cancelled":   matches.Cancelled(evRef, nil, matches.CancelPitchGone, matches.CancelledBySystem),

		"roster_changed":      matches.RosterChanged(evRef, nil, evUser, nil, matches.ChangeAccountGone),
		"requested":           matches.Requested(evRef, nil, evUser, nil),
		"request_decided":     matches.RequestDecided(evRef, nil, evUser, matches.DecisionRejected),
		"invited":             matches.Invited(evRef, nil, evUser),
		"invite_declined":     matches.InviteDeclined(evRef, nil, evUser, evInviter),
		"spot_offered":        matches.SpotOffered(evRef, nil, evUser, 1, matches.SideHome),
		"spot_open":           matches.SpotOpen(evRef, nil, nil),
		"participant_removed": matches.ParticipantRemoved(evRef, nil, evUser, matches.SideAway, matches.RemoveOther),
		"opponent_joined":     matches.OpponentJoined(evRef, nil, evTeam),
		"opponent_left":       matches.OpponentLeft(evRef, nil, evTeam),
		"challenge_created":   matches.ChallengeCreated(evRef, nil, evChallenge, nil),
		"challenge_responded": matches.ChallengeResponded(evRef, nil, evChallenge, nil, evTeam),
		"challenge_closed":    matches.ChallengeClosed(evRef, nil, evChallenge, nil, matches.ChallengeExpired),
	})
	return out
}

// payloadOf — тело события, как его получит подписчик.
func payloadOf(t *testing.T, e events.Event) map[string]any {
	t.Helper()
	raw, err := json.Marshal(e.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// Конверт и тело каждого из 23 событий равны golden-файлу: notify пишет подписки ровно по этой схеме, раньше кода матчей.
func TestEventsGolden(t *testing.T) {
	t.Parallel()
	evs := allEvents()
	if types := matches.EventTypes(); len(evs) != 23 || len(types) != 23 {
		t.Fatalf("конструкторов %d, событий в каталоге %d, по спеке §9 — 23", len(evs), len(types))
	}
	for _, typ := range matches.EventTypes() {
		if _, ok := evs[strings.TrimPrefix(typ, "matches.")]; !ok {
			t.Errorf("событие %s без конструктора в тесте", typ)
		}
	}
	for name, e := range evs {
		if e.Type != "matches."+name || e.SchemaVersion != 1 || e.AggregateType != matches.AggregateMatch ||
			e.AggregateID != evMatch || e.AggregateVersion != 7 {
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
		if *update {
			if err := os.WriteFile(filepath.Join("testdata", name+".golden.json"), append(got, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := fs.ReadFile(os.DirFS("testdata"), name+".golden.json")
		if err != nil {
			t.Errorf("%s: %v (сгенерировать — -update)", name, err)
			continue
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
			t.Errorf("%s: тело расходится с golden\nесть:\n%s\nждали:\n%s", name, got, want)
		}
	}
	files, err := filepath.Glob(filepath.Join("testdata", "*.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if _, ok := evs[strings.TrimSuffix(filepath.Base(f), ".golden.json")]; !ok {
			t.Errorf("%s: golden без события", f)
		}
	}
}

// Набор полей каждого тела — ровно этот список (план matches 1, Task 1б; спека §9), выписан руками: golden перезаписывается
// флагом -update, а список — нет. Пустое необязательное поле уходит как null, а не пропадает.
func TestEventsFields(t *testing.T) {
	t.Parallel()
	common := []string{"match_id", "city_id", "schedule_version", "by_user_id"}
	extra := map[string][]string{
		"published":           {},
		"updated":             {"fields", "source"},
		"rescheduled":         {"urgent", "early"},
		"reschedule_closed":   {},
		"confirmed":           {"forced"},
		"quorum_warning":      {"stage"},
		"cancelled":           {"code", "source"},
		"started":             {},
		"finished":            {},
		"expired":             {},
		"roster_changed":      {"user_id", "side", "change"},
		"requested":           {"user_id", "side"},
		"request_decided":     {"user_id", "decision"},
		"invited":             {"user_id"},
		"invite_declined":     {"user_id", "invited_by"},
		"spot_offered":        {"user_id", "offer_no", "side"},
		"spot_open":           {"side"},
		"participant_removed": {"user_id", "side", "reason_code"},
		"opponent_joined":     {"team_id"},
		"opponent_left":       {"team_id"},
		"challenge_created":   {"challenge_id", "to_team_id"},
		"challenge_responded": {"challenge_id", "to_team_id", "team_id"},
		"challenge_closed":    {"challenge_id", "to_team_id", "code"},
	}
	for kind, evs := range map[string]map[string]events.Event{"полное": allEvents(), "пустое": bareEvents()} {
		if len(evs) != len(extra) {
			t.Fatalf("событий %d, строк таблицы %d", len(evs), len(extra))
		}
		for name, e := range evs {
			fields, ok := extra[name]
			if !ok {
				t.Errorf("%s: нет в таблице", name)
				continue
			}
			want := slices.Sorted(slices.Values(slices.Concat(common, fields)))
			if got := slices.Sorted(maps.Keys(payloadOf(t, e))); !slices.Equal(got, want) {
				t.Errorf("%s (%s): поля %v, ждали %v", name, kind, got, want)
			}
		}
	}
}

// Кто сделал — у каждого события: себе уведомлений не шлют. Ключ есть всегда, у системы — null; событие по расписанию
// автора не принимает вовсе.
func TestEventsHaveActor(t *testing.T) {
	t.Parallel()
	system := []string{"reschedule_closed", "quorum_warning", "started", "finished", "expired"}
	self := []string{"requested", "invite_declined"} // автор — сам игрок
	for name, e := range allEvents() {
		by, ok := payloadOf(t, e)["by_user_id"]
		var want any = evBy.String()
		switch {
		case slices.Contains(system, name):
			want = nil
		case slices.Contains(self, name):
			want = evUser.String()
		}
		if !ok || by != want {
			t.Errorf("%s: by_user_id %v (есть: %v), ждали %v", name, by, ok, want)
		}
	}
	for name, e := range bareEvents() {
		if by, ok := payloadOf(t, e)["by_user_id"]; !ok || by != nil {
			t.Errorf("%s от системы: by_user_id %v (есть: %v), ждали null", name, by, ok)
		}
	}
}

// Ни времени, ни поля, ни адреса, ни ника, ни возраста, ни текста (спека §9): запрет — по словам имён полей, а строки
// тела — только id и коды, поэтому время или текст не пройдут и под безобидным именем.
func TestEventsNoSensitive(t *testing.T) {
	t.Parallel()
	for name, e := range allEvents() {
		for _, v := range sensitive(payloadOf(t, e)) {
			t.Errorf("%s: %s", name, v)
		}
	}
	// страж не вакуумен
	probe := map[string]any{"starts_at": nil, "nickname": nil, "min_age": 18, "pitch_id": nil, "city_id": evCity.String(),
		"stage": 1, "code": "2027-01-14T20:00:00Z", "fields": []any{"price", "Играем спокойно"}}
	want := []string{"code: значение 2027-01-14T20:00:00Z", "fields: значение Играем спокойно", "min_age: имя", "nickname: имя",
		"pitch_id: имя", "starts_at: имя"}
	if got := sensitive(probe); !slices.Equal(got, want) {
		t.Fatalf("проба: %v, ждали %v", got, want)
	}
}

var (
	bannedWords = []string{"at", "time", "date", "day", "daypart", "hour", "starts", "ends", "start", "end", "until", "from",
		"deadline", "timezone", "pitch", "place", "address", "district", "location", "lat", "lon", "name", "nick", "nickname",
		"slug", "age", "birth", "minor", "adult", "text", "note", "comment", "description", "message", "email", "phone", "price",
		"rent", "amount"}
	safeValue = regexp.MustCompile(`^([a-z]+(_[a-z]+)*|[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12})$`)
)

// sensitive — нарушения тела по алфавиту: имя поля с запрещённым словом, строка — не id и не код.
func sensitive(payload map[string]any) []string {
	var bad []string
	check := func(k string, v any) {
		if s, ok := v.(string); ok && !safeValue.MatchString(s) {
			bad = append(bad, k+": значение "+s)
		}
	}
	for k, v := range payload {
		if slices.ContainsFunc(strings.Split(k, "_"), func(w string) bool { return slices.Contains(bannedWords, w) }) {
			bad = append(bad, k+": имя")
		}
		if list, ok := v.([]any); ok {
			for _, x := range list {
				check(k, x)
			}
			continue
		}
		check(k, v)
	}
	slices.Sort(bad)
	return bad
}

// Признаки переноса (спека §9): urgent — старое или новое время ближе 24 ч; early — одно и то же время ближе 24 ч и раньше
// 10:00 по поясу матча. Ранний час от одного времени и близость от другого ребёнка не будят. Перенос бывает и в город
// другого пояса: каждое время — по своему. Час — по местным часам, а не от начала суток: в день перевода они расходятся.
func TestRescheduledFlags(t *testing.T) {
	t.Parallel()
	zone := func(name string) *time.Location {
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatal(err)
		}
		return loc
	}
	msk, samara, riga := zone("Europe/Moscow"), zone("Europe/Samara"), zone("Europe/Riga") // +3, +4, +2/+3
	at := func(day, hour, minute int) time.Time { return time.Date(2027, 1, day, hour, minute, 0, 0, msk) }
	noon := at(14, 12, 0)
	for name, c := range map[string]struct {
		was, next, now  time.Time
		wasLoc, nextLoc *time.Location
		urgent, early   bool
	}{
		"20:00 сегодня → 09:00 через неделю":       {at(14, 20, 0), at(21, 9, 0), noon, msk, msk, true, false},
		"09:00 через неделю → 20:00 сегодня":       {at(21, 9, 0), at(14, 20, 0), noon, msk, msk, true, false},
		"прежнее 08:00 завтра → вечер через день":  {at(15, 8, 0), at(16, 20, 0), noon, msk, msk, true, true},
		"вечер через неделю → 09:59 завтра":        {at(21, 20, 0), at(15, 9, 59), noon, msk, msk, true, true},
		"ровно 10:00 завтра — не раннее":           {at(21, 20, 0), at(15, 10, 0), noon, msk, msk, true, false},
		"ровно 24 часа — не близко":                {at(15, 9, 0), at(21, 20, 0), at(14, 9, 0), msk, msk, false, false},
		"на секунду ближе 24 часов":                {at(15, 9, 0), at(21, 20, 0), at(14, 9, 0).Add(time.Second), msk, msk, true, true},
		"оба далеко, оба утром":                    {at(20, 8, 0), at(21, 8, 0), noon, msk, msk, false, false},
		"утро — по поясу матча, а не по UTC":       {at(15, 11, 0), at(21, 20, 0), noon, msk, msk, true, false},
		"тот же миг в поясе западнее — уже раннее": {at(15, 11, 0), at(21, 20, 0), noon, time.UTC, time.UTC, true, true},
		"весна в Риге, 10:30 — от начала суток 9,5 ч": {time.Date(2027, 3, 28, 10, 30, 0, 0, riga),
			time.Date(2027, 4, 10, 20, 0, 0, 0, riga), time.Date(2027, 3, 27, 20, 0, 0, 0, riga), riga, riga, true, false},
		"осень в Риге, 09:30 — от начала суток 10,5 ч": {time.Date(2027, 10, 31, 9, 30, 0, 0, riga),
			time.Date(2027, 11, 10, 20, 0, 0, 0, riga), time.Date(2027, 10, 30, 20, 0, 0, 0, riga), riga, riga, true, true},
		"прежние 09:30 в Челнах — в Ижевске уже 10:30": {at(15, 9, 30), time.Date(2027, 1, 21, 20, 0, 0, 0, samara), noon,
			msk, samara, true, true},
		"новые 10:30 в Ижевске — в Челнах ещё 09:30": {at(21, 20, 0), time.Date(2027, 1, 15, 10, 30, 0, 0, samara), noon,
			msk, samara, true, false},
	} {
		p, ok := matches.Rescheduled(evRef, &evBy, c.was, c.wasLoc, c.next, c.nextLoc, c.now).Payload.(matches.RescheduledPayload)
		if !ok || p.Urgent != c.urgent || p.Early != c.early {
			t.Errorf("%s: urgent %v, early %v; ждали %v, %v", name, p.Urgent, p.Early, c.urgent, c.early)
		}
	}
}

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

// Тело не делит память с вызывающим: событие строится под замком, а публикуется позже. Пустой список полей — [], а не null.
func TestEventsCopyArguments(t *testing.T) {
	t.Parallel()
	by, side, team, fields := evBy, matches.SideHome, evToTeam, []string{"price"}
	updated := matches.Updated(evRef, &by, fields, matches.UpdatedByLeader)
	roster := matches.RosterChanged(evRef, &by, evUser, &side, matches.ChangeLeft)
	created := matches.ChallengeCreated(evRef, &by, evChallenge, &team)
	by, side, team, fields[0] = evUser, matches.SideAway, evTeam, "Быки"
	if p := updated.Payload.(matches.UpdatedPayload); *p.ByUserID != evBy || p.Fields[0] != "price" {
		t.Errorf("updated: %+v", p)
	}
	if p := roster.Payload.(matches.RosterChangedPayload); *p.Side != matches.SideHome {
		t.Errorf("roster_changed: сторона %s", *p.Side)
	}
	if p := created.Payload.(matches.ChallengeCreatedPayload); *p.ToTeamID != evToTeam {
		t.Errorf("challenge_created: адресат %s", *p.ToTeamID)
	}
	if got := payloadOf(t, matches.Updated(evRef, nil, nil, matches.UpdatedByLeader))["fields"]; !reflect.DeepEqual(got, []any{}) {
		t.Errorf("fields пустого списка: %v", got)
	}
}
