package domain_test

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"wf/backend/internal/players/internal/domain"
)

// coreKeys — ядро карточки: всегда целиком (спека §3.3, П4).
var coreKeys = []string{"nickname", "primary_position", "secondary_position", "claimed_skill", "effective_skill", "city"}

// publicKeys — JSON-ключ карточки для каждого поля набора (спека §3.4): age — это age_years.
var publicKeys = map[domain.PublicField]string{
	domain.FieldDisplayName: "display_name", domain.FieldPreferredFoot: "preferred_foot",
	domain.FieldHeightCM: "height_cm", domain.FieldShirtNumber: "shirt_number",
	domain.FieldFavouriteClub: "favourite_club", domain.FieldMotto: "motto",
	domain.FieldPreferredTimes: "preferred_times", domain.FieldAge: "age_years",
}

var allPublic = []domain.PublicField{domain.FieldDisplayName, domain.FieldPreferredFoot, domain.FieldHeightCM,
	domain.FieldShirtNumber, domain.FieldFavouriteClub, domain.FieldMotto, domain.FieldPreferredTimes, domain.FieldAge}

func keysOf(t *testing.T, c domain.Card) []string {
	t.Helper()
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(m))
}

// Матрица: 5 уровней × show_age × все 256 наборов публичных полей × заполненный и пустой профиль × возраст есть
// и нет — ровно ожидаемые JSON-ключи карточки. Ожидание считается от правил §3.3–3.4, а не от кода Project.
func TestProjectMatrix(t *testing.T) {
	city := &domain.CityRef{ID: uuid.MustParse("01930000-0000-7000-8000-000000000001"), Slug: "msk", Name: "Москва"}
	states := map[string]domain.State{
		"заполненный": full(),
		"пустой":      {Primary: ptr(domain.PositionANY), Times: []domain.PlayTime{}},
	}
	for sname, base := range states {
		for _, showAge := range []bool{false, true} {
			for _, age := range []*int{nil, ptr(30)} {
				for mask := range 1 << len(allPublic) {
					var public []domain.PublicField
					for i, f := range allPublic {
						if mask&(1<<i) != 0 {
							public = append(public, f)
						}
					}
					s := base
					s.ShowAge = showAge
					filled := sname == "заполненный"
					for _, a := range []domain.Access{domain.AccessNone, domain.AccessCore, domain.AccessPublic,
						domain.AccessRelated, domain.AccessOwn} {
						got := domain.Project(s, "ivan", city, age, a, public)
						if a == domain.AccessNone {
							if !reflect.DeepEqual(got, domain.Card{}) {
								t.Fatalf("AccessNone: %+v, ждали пустую карточку", got)
							}
							continue
						}
						// ядро заполнено значениями, а не пустая карточка с теми же ключами
						if got.Nickname != "ivan" || !reflect.DeepEqual(got.City, city) ||
							!reflect.DeepEqual(got.Primary, s.Primary) {
							t.Fatalf("уровень %d: ядро %+v", a, got)
						}
						want := slices.Clone(coreKeys)
						// AccessCore (П10) — только ядро: ни необязательных полей, ни возраста даже при show_age
						for _, f := range allPublic {
							if a == domain.AccessCore {
								break
							}
							open := a != domain.AccessPublic || slices.Contains(public, f)
							switch {
							case f == domain.FieldAge:
								if age != nil && (a == domain.AccessOwn || showAge && open) {
									want = append(want, publicKeys[f])
								}
							case filled && open:
								want = append(want, publicKeys[f])
							}
						}
						slices.Sort(want)
						if k := keysOf(t, got); !slices.Equal(k, want) {
							t.Fatalf("%s, show_age=%v, возраст=%v, уровень %d, набор %v:\nключи %v\nждали %v",
								sname, showAge, age != nil, a, public, k, want)
						}
					}
				}
			}
		}
	}
}

// Гость не видит ничего вне набора ни при каком состоянии: по одному ключу набора на заполненном профиле с
// show_age — в карточке только ядро и этот ключ.
func TestProjectPublicOnlyChosen(t *testing.T) {
	s := full()
	for _, f := range allPublic {
		got := keysOf(t, domain.Project(s, "ivan", nil, ptr(30), domain.AccessPublic, []domain.PublicField{f}))
		want := slices.Sorted(slices.Values(append(slices.Clone(coreKeys), publicKeys[f])))
		if !slices.Equal(got, want) {
			t.Fatalf("набор {%s}: ключи %v, ждали %v", f, got, want)
		}
	}
	if got := domain.Project(s, "ivan", nil, ptr(30), domain.Access(99), allPublic); !reflect.DeepEqual(got, domain.Card{}) {
		t.Fatalf("неизвестный уровень: %+v, ждали пустую карточку", got)
	}
}

// Значения — из своих полей состояния (ключ не перепутан с соседним), ядро — с effective_skill и городом.
func TestProjectValues(t *testing.T) {
	city := &domain.CityRef{ID: uuid.MustParse("01930000-0000-7000-8000-000000000001"), Slug: "msk", Name: "Москва"}
	s := full()
	s.ConfirmedMatches = 10
	got := domain.Project(s, "ivan", city, ptr(30), domain.AccessOwn, nil)
	want := domain.Card{
		Nickname: "ivan", Primary: ptr(domain.PositionMID), Secondary: ptr(domain.PositionFWD),
		Claimed: ptr(domain.SkillAmateur), Effective: ptr(domain.SkillExperienced), City: city,
		DisplayName: ptr("Иван"), Foot: ptr(domain.FootLeft), HeightCM: ptr(180), ShirtNumber: ptr(10),
		Club: ptr("Спартак"), Motto: ptr("Вперёд"),
		Times:    []domain.PlayTime{domain.PlayTimeWeekdayEvening, domain.PlayTimeWeekendMorning},
		AgeYears: ptr(30),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("карточка\n%+v\nждали\n%+v", got, want)
	}
	b, err := json.Marshal(domain.Project(domain.State{Primary: ptr(domain.PositionGK)}, "ivan", nil, nil,
		domain.AccessPublic, nil))
	if err != nil {
		t.Fatal(err)
	}
	const wantJSON = `{"nickname":"ivan","primary_position":"GK","secondary_position":null,"claimed_skill":null,` +
		`"effective_skill":null,"city":null}`
	if string(b) != wantJSON {
		t.Fatalf("JSON %s\nждали %s", b, wantJSON)
	}
	b, err = json.Marshal(city)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"id":"01930000-0000-7000-8000-000000000001","slug":"msk","name":"Москва"}` {
		t.Fatalf("город %s", b)
	}
	// карточка не делит значения с состоянием
	*got.DisplayName, got.Times[0] = "Пётр", domain.PlayTimeWeekdayMorning
	if *s.DisplayName != "Иван" || s.Times[0] != domain.PlayTimeWeekdayEvening {
		t.Fatalf("Project отдал общие значения: %q %v", *s.DisplayName, s.Times)
	}
}

func TestValidPublicFields(t *testing.T) {
	cases := []struct {
		name string
		in   []domain.PublicField
		ok   bool
	}{
		{"все восемь", allPublic, true},
		{"пусто", []domain.PublicField{}, true},
		{"nil", nil, true},
		{"одно", []domain.PublicField{domain.FieldAge}, true},
		{"повтор", []domain.PublicField{domain.FieldMotto, domain.FieldMotto}, false},
		{"чужое поле", []domain.PublicField{"email"}, false},
		{"ключ карточки вместо поля", []domain.PublicField{"age_years"}, false},
		{"ядро", []domain.PublicField{"nickname"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := domain.ValidPublicFields(c.in); (err == nil) != c.ok {
				t.Fatalf("ValidPublicFields(%v) = %v, ждали ok=%v", c.in, err, c.ok)
			}
		})
	}
}
