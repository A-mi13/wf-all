package domain_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"wf/backend/internal/players/internal/domain"
)

func ptr[T any](v T) *T { return &v }

func set[T any](v T) domain.Opt[T] { return domain.Opt[T]{Set: true, V: v} }

func null[T any]() domain.Opt[T] { return domain.Opt[T]{Set: true, Null: true} }

// full — заполненный профиль: все необязательные поля заданы.
func full() domain.State {
	return domain.State{
		Primary: ptr(domain.PositionMID), Secondary: ptr(domain.PositionFWD),
		Claimed: ptr(domain.SkillAmateur), Confirmed: ptr(domain.SkillExperienced), ConfirmedMatches: 4,
		DisplayName: ptr("Иван"), ShowAge: true, Foot: ptr(domain.FootLeft), HeightCM: ptr(180), ShirtNumber: ptr(10),
		Club: ptr("Спартак"), Motto: ptr("Вперёд"),
		Times: []domain.PlayTime{domain.PlayTimeWeekdayEvening, domain.PlayTimeWeekendMorning},
	}
}

// with — копия full с правкой.
func with(f func(*domain.State)) domain.State {
	s := full()
	f(&s)
	return s
}

func TestMerge(t *testing.T) {
	empty := domain.State{Times: []domain.PlayTime{}}
	cases := []struct {
		name    string
		cur     domain.State
		patch   domain.Patch
		want    domain.State
		changed []string
		err     *domain.FieldError
	}{
		{name: "пустое изменение ничего не трогает", cur: full(), want: full()},
		{name: "отсутствующие поля не трогаются", cur: full(),
			patch: domain.Patch{HeightCM: set(181)},
			want:  with(func(s *domain.State) { s.HeightCM = ptr(181) }), changed: []string{"height_cm"}},
		{name: "null очищает необязательные", cur: full(),
			patch: domain.Patch{Secondary: null[domain.Position](), Claimed: null[domain.Skill](),
				DisplayName: null[string](), Foot: null[domain.Foot](), HeightCM: null[int](), ShirtNumber: null[int](),
				Club: null[string](), Motto: null[string](), Times: null[[]domain.PlayTime]()},
			want: domain.State{Primary: ptr(domain.PositionMID), Confirmed: ptr(domain.SkillExperienced),
				ConfirmedMatches: 4, ShowAge: true, Times: []domain.PlayTime{}},
			changed: []string{"secondary_position", "claimed_skill", "display_name", "preferred_foot", "height_cm",
				"shirt_number", "favourite_club", "motto", "preferred_times"}},
		{name: "null у заданной основной позиции — required", cur: full(),
			patch: domain.Patch{Primary: null[domain.Position]()},
			err:   &domain.FieldError{Field: "primary_position", Rule: "required"}},
		{name: "null у пустой основной позиции — без изменений", cur: empty,
			patch: domain.Patch{Primary: null[domain.Position]()}, want: empty},
		{name: "онбординг: основная позиция", cur: domain.State{},
			patch:   domain.Patch{Primary: set(domain.PositionANY), Claimed: set(domain.SkillNovice)},
			want:    domain.State{Primary: ptr(domain.PositionANY), Claimed: ptr(domain.SkillNovice), Times: []domain.PlayTime{}},
			changed: []string{"primary_position", "claimed_skill"}},
		{name: "основная = сохранённой второй — conflict по второй", cur: full(),
			patch: domain.Patch{Primary: set(domain.PositionFWD)},
			err:   &domain.FieldError{Field: "secondary_position", Rule: "conflict"}},
		{name: "вторая = основной в одном запросе — conflict", cur: empty,
			patch: domain.Patch{Primary: set(domain.PositionGK), Secondary: set(domain.PositionGK)},
			err:   &domain.FieldError{Field: "secondary_position", Rule: "conflict"}},
		{name: "вторая ANY — conflict", cur: full(), patch: domain.Patch{Secondary: set(domain.PositionANY)},
			err: &domain.FieldError{Field: "secondary_position", Rule: "conflict"}},
		{name: "обмен позиций одним запросом", cur: full(),
			patch: domain.Patch{Primary: set(domain.PositionFWD), Secondary: set(domain.PositionMID)},
			want: with(func(s *domain.State) {
				s.Primary, s.Secondary = ptr(domain.PositionFWD), ptr(domain.PositionMID)
			}),
			changed: []string{"primary_position", "secondary_position"}},
		{name: "рост 119", cur: full(), patch: domain.Patch{HeightCM: set(119)},
			err: &domain.FieldError{Field: "height_cm", Rule: "range"}},
		{name: "рост 231", cur: full(), patch: domain.Patch{HeightCM: set(231)},
			err: &domain.FieldError{Field: "height_cm", Rule: "range"}},
		{name: "рост 120 и номер 99 — края", cur: full(), patch: domain.Patch{HeightCM: set(120), ShirtNumber: set(99)},
			want:    with(func(s *domain.State) { s.HeightCM, s.ShirtNumber = ptr(120), ptr(99) }),
			changed: []string{"height_cm", "shirt_number"}},
		{name: "рост 230 и номер 1 — края", cur: full(), patch: domain.Patch{HeightCM: set(230), ShirtNumber: set(1)},
			want:    with(func(s *domain.State) { s.HeightCM, s.ShirtNumber = ptr(230), ptr(1) }),
			changed: []string{"height_cm", "shirt_number"}},
		{name: "номер 0", cur: full(), patch: domain.Patch{ShirtNumber: set(0)},
			err: &domain.FieldError{Field: "shirt_number", Rule: "range"}},
		{name: "номер 100", cur: full(), patch: domain.Patch{ShirtNumber: set(100)},
			err: &domain.FieldError{Field: "shirt_number", Rule: "range"}},
		{name: "время с повтором — format", cur: full(),
			patch: domain.Patch{Times: set([]domain.PlayTime{domain.PlayTimeWeekdayDay, domain.PlayTimeWeekdayDay})},
			err:   &domain.FieldError{Field: "preferred_times", Rule: "format"}},
		{name: "время [] — пустой срез", cur: full(), patch: domain.Patch{Times: set([]domain.PlayTime{})},
			want:    with(func(s *domain.State) { s.Times = []domain.PlayTime{} }),
			changed: []string{"preferred_times"}},
		{name: "время null — пустой срез", cur: full(), patch: domain.Patch{Times: null[[]domain.PlayTime]()},
			want:    with(func(s *domain.State) { s.Times = []domain.PlayTime{} }),
			changed: []string{"preferred_times"}},
		{name: "время [] при пустом — не изменение", cur: domain.State{}, patch: domain.Patch{Times: set[[]domain.PlayTime](nil)},
			want: domain.State{Times: []domain.PlayTime{}}},
		{name: "время в другом порядке — не изменение, порядок сетки", cur: full(),
			patch: domain.Patch{Times: set([]domain.PlayTime{domain.PlayTimeWeekendMorning, domain.PlayTimeWeekdayEvening})},
			want:  full()},
		{name: "время — порядок сетки", cur: empty,
			patch: domain.Patch{Times: set([]domain.PlayTime{domain.PlayTimeWeekendEvening, domain.PlayTimeWeekdayMorning})},
			want: domain.State{Times: []domain.PlayTime{domain.PlayTimeWeekdayMorning,
				domain.PlayTimeWeekendEvening}},
			changed: []string{"preferred_times"}},
		{name: "те же значения — не изменение", cur: full(),
			patch: domain.Patch{Primary: set(domain.PositionMID), Claimed: set(domain.SkillAmateur), DisplayName: set("Иван"),
				ShowAge: set(true), HeightCM: set(180), Motto: set("Вперёд"), Foot: set(domain.FootBoth)},
			want: with(func(s *domain.State) { s.Foot = ptr(domain.FootBoth) }), changed: []string{"preferred_foot"}},
		{name: "show_age меняется", cur: full(), patch: domain.Patch{ShowAge: set(false)},
			want: with(func(s *domain.State) { s.ShowAge = false }), changed: []string{"show_age"}},
		{name: "show_age null — required", cur: full(), patch: domain.Patch{ShowAge: null[bool]()},
			err: &domain.FieldError{Field: "show_age", Rule: "required"}},
		{name: "неизвестная позиция — enum", cur: full(), patch: domain.Patch{Primary: set(domain.Position("XX"))},
			err: &domain.FieldError{Field: "primary_position", Rule: "enum"}},
		{name: "неизвестная вторая позиция — enum", cur: full(), patch: domain.Patch{Secondary: set(domain.Position("gk"))},
			err: &domain.FieldError{Field: "secondary_position", Rule: "enum"}},
		{name: "неизвестный уровень — enum", cur: full(), patch: domain.Patch{Claimed: set(domain.Skill("pro"))},
			err: &domain.FieldError{Field: "claimed_skill", Rule: "enum"}},
		{name: "неизвестная нога — enum", cur: full(), patch: domain.Patch{Foot: set(domain.Foot(""))},
			err: &domain.FieldError{Field: "preferred_foot", Rule: "enum"}},
		{name: "неизвестное время — enum", cur: full(), patch: domain.Patch{Times: set([]domain.PlayTime{"night"})},
			err: &domain.FieldError{Field: "preferred_times", Rule: "enum"}},
		{name: "текст: NFKC и обрезка", cur: full(),
			patch:   domain.Patch{DisplayName: set("  Ｉｖａｎ  "), Club: set(" Зенит ")},
			want:    with(func(s *domain.State) { s.DisplayName, s.Club = ptr("Ivan"), ptr("Зенит") }),
			changed: []string{"display_name", "favourite_club"}},
		{name: "текст: те же после обрезки — не изменение", cur: full(), patch: domain.Patch{DisplayName: set(" Иван ")},
			want: full()},
		{name: "имя пустое — length (не очистка)", cur: full(), patch: domain.Patch{DisplayName: set("   ")},
			err: &domain.FieldError{Field: "display_name", Rule: "length"}},
		{name: "имя с bidi — format", cur: full(), patch: domain.Patch{DisplayName: set("Ivan\u202Etxt")},
			err: &domain.FieldError{Field: "display_name", Rule: "format"}},
		{name: "девиз со ссылкой — content", cur: full(), patch: domain.Patch{Motto: set("пиши в t.me/ivan")},
			err: &domain.FieldError{Field: "motto", Rule: "content"}},
		{name: "клуб 41 символ — length", cur: full(), patch: domain.Patch{Club: set(strings.Repeat("я", 41))},
			err: &domain.FieldError{Field: "favourite_club", Rule: "length"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, changed, err := domain.Merge(c.cur, c.patch)
			if c.err != nil {
				var fe *domain.FieldError
				if !errors.As(err, &fe) || *fe != *c.err {
					t.Fatalf("ошибка %v, ждали %+v", err, *c.err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ошибка %v", err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("состояние\n%+v\nждали\n%+v", got, c.want)
			}
			if !slices.Equal(changed, c.changed) {
				t.Errorf("изменены %v, ждали %v", changed, c.changed)
			}
		})
	}
}

// Результат Merge не делит срез времени с сохранённым состоянием: правка одного не меняет другое.
func TestMergeDoesNotAlias(t *testing.T) {
	cur := full()
	got, _, err := domain.Merge(cur, domain.Patch{HeightCM: set(181)})
	if err != nil {
		t.Fatal(err)
	}
	got.Times[0] = domain.PlayTimeWeekdayMorning
	if cur.Times[0] != domain.PlayTimeWeekdayEvening {
		t.Fatalf("Merge отдал общий срез: %v", cur.Times)
	}
}

// Ошибка поля не несёт значения: она может попасть в журнал сервера (ПД).
func TestFieldErrorHasNoValue(t *testing.T) {
	_, _, err := domain.Merge(full(), domain.Patch{Motto: set("пиши на ivan@mail.ru")})
	if err == nil || strings.Contains(err.Error(), "ivan") {
		t.Fatalf("ошибка %v", err)
	}
}

func TestEffectiveSkill(t *testing.T) {
	cases := []struct {
		name    string
		matches int
		conf    *domain.Skill
		want    *domain.Skill
	}{
		{"9 матчей — заявленный", 9, ptr(domain.SkillSemiPro), ptr(domain.SkillAmateur)},
		{"10 матчей — подтверждённый", 10, ptr(domain.SkillSemiPro), ptr(domain.SkillSemiPro)},
		{"подтверждённого нет — заявленный", 12, nil, ptr(domain.SkillAmateur)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := domain.State{Claimed: ptr(domain.SkillAmateur), Confirmed: c.conf, ConfirmedMatches: c.matches}
			if got := domain.EffectiveSkill(s); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("EffectiveSkill = %v, ждали %v", got, *c.want)
			}
		})
	}
	if got := domain.EffectiveSkill(domain.State{}); got != nil {
		t.Fatalf("без уровней — %v, ждали nil", *got)
	}
}

func TestComplete(t *testing.T) {
	if domain.Complete(domain.State{Claimed: ptr(domain.SkillAmateur)}) {
		t.Fatal("без основной позиции профиль не заполнен")
	}
	if !domain.Complete(domain.State{Primary: ptr(domain.PositionANY)}) {
		t.Fatal("с основной позицией профиль заполнен")
	}
}
