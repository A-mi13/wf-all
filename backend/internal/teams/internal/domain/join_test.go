package domain

import (
	"slices"
	"testing"

	"github.com/google/uuid"
)

// eligible — игрок, которому нечего возразить, кроме возраста.
func eligible(age *int) Candidate { return Candidate{ProfileComplete: true, AgeYears: age} }

// TestIneligibilityAgeBounds — Review Focus 4: границы порогов включительно, неизвестный возраст при порогах, прочие
// причины и их порядок.
func TestIneligibilityAgeBounds(t *testing.T) {
	teen := Thresholds{MinAge: ptr(14), MaxAge: ptr(17)}
	cases := []struct {
		name string
		c    Candidate
		t    Thresholds
		want []Reason
	}{
		{"13 при 14–17", eligible(ptr(13)), teen, []Reason{ReasonTooYoung}},
		{"14 при 14–17", eligible(ptr(14)), teen, nil},
		{"17 при 14–17", eligible(ptr(17)), teen, nil},
		{"18 при 14–17", eligible(ptr(18)), teen, []Reason{ReasonTooOld}},
		{"нет возраста при 14–17", eligible(nil), teen, []Reason{ReasonAgeUnknown}},
		{"нет возраста без порогов", eligible(nil), Thresholds{}, nil},
		{"нет возраста при одном min", eligible(nil), Thresholds{MinAge: ptr(16)}, []Reason{ReasonAgeUnknown}},
		{"нет возраста при одном max", eligible(nil), Thresholds{MaxAge: ptr(40)}, []Reason{ReasonAgeUnknown}},
		{"99 при одном min", eligible(ptr(99)), Thresholds{MinAge: ptr(16)}, nil},
		{"15 при одном min 16", eligible(ptr(15)), Thresholds{MinAge: ptr(16)}, []Reason{ReasonTooYoung}},
		{"41 при одном max 40", eligible(ptr(41)), Thresholds{MaxAge: ptr(40)}, []Reason{ReasonTooOld}},
		{"бан", Candidate{Banned: true, ProfileComplete: true}, Thresholds{}, []Reason{ReasonAccountRestricted}},
		{"скрыт", Candidate{Hidden: true, ProfileComplete: true}, Thresholds{}, []Reason{ReasonAccountRestricted}},
		{"бан и скрыт — одна причина", Candidate{Banned: true, Hidden: true, ProfileComplete: true}, Thresholds{},
			[]Reason{ReasonAccountRestricted}},
		{"профиль не заполнен", Candidate{AgeYears: ptr(20)}, Thresholds{}, []Reason{ReasonProfileIncomplete}},
		{"все причины по алфавиту", Candidate{Banned: true, AgeYears: ptr(18)}, teen,
			[]Reason{ReasonAccountRestricted, ReasonProfileIncomplete, ReasonTooOld}},
		{"возраст неизвестен и профиль", Candidate{Hidden: true}, teen,
			[]Reason{ReasonAccountRestricted, ReasonAgeUnknown, ReasonProfileIncomplete}},
		{"молод и профиль", Candidate{AgeYears: ptr(13)}, teen, []Reason{ReasonProfileIncomplete, ReasonTooYoung}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Ineligibility(c.c, c.t)
			if !slices.Equal(got, c.want) {
				t.Fatalf("Ineligibility = %v, want %v", got, c.want)
			}
			if fits := FitsAge(c.c.AgeYears, c.t); fits != !slices.ContainsFunc(got, isAgeReason) {
				t.Fatalf("FitsAge = %v при причинах %v", fits, got)
			}
		})
	}
}

func isAgeReason(r Reason) bool {
	return r == ReasonTooYoung || r == ReasonTooOld || r == ReasonAgeUnknown
}

func TestNoLongerEligible(t *testing.T) {
	captain, vice := uuid.New(), uuid.New()
	ok, old, unknown, young := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	ms := []MemberAge{
		{captain, RoleCaptain, ptr(35)},
		{vice, RoleVice, ptr(30)},
		{ok, RoleMember, ptr(15)},
		{old, RoleMember, ptr(18)},
		{unknown, RoleMember, nil},
		{young, RoleMember, ptr(13)},
	}
	got := NoLongerEligible(ms, Thresholds{MinAge: ptr(14), MaxAge: ptr(17)})
	if want := []uuid.UUID{old, unknown, young}; !slices.Equal(got, want) {
		t.Fatalf("NoLongerEligible = %v, want %v (капитан %v, вице %v)", got, want, captain, vice)
	}
	if got := NoLongerEligible(ms, Thresholds{}); len(got) != 0 {
		t.Fatalf("NoLongerEligible без порогов = %v", got)
	}
	// капитан и вице без возраста при порогах — тоже не в списке (П6)
	got = NoLongerEligible([]MemberAge{{captain, RoleCaptain, nil}, {vice, RoleVice, nil}},
		Thresholds{MinAge: ptr(14)})
	if len(got) != 0 {
		t.Fatalf("NoLongerEligible(капитан и вице без возраста) = %v", got)
	}
}

func TestOrganizer(t *testing.T) {
	teen := Thresholds{MinAge: ptr(14), MaxAge: ptr(17)}
	cases := []struct {
		name string
		age  *int
		t    Thresholds
		want bool
	}{
		{"35 при 14–17", ptr(35), teen, true},
		{"13 при 14–17", ptr(13), teen, true},
		{"16 при 14–17", ptr(16), teen, false},
		{"35 без порогов", ptr(35), Thresholds{}, false},
		{"нет возраста при порогах", nil, teen, false},
		{"нет возраста без порогов", nil, Thresholds{}, false},
	}
	for _, c := range cases {
		if got := Organizer(c.age, c.t); got != c.want {
			t.Errorf("%s: Organizer = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestRequestStatus(t *testing.T) {
	cases := []struct {
		status         string
		create, decide bool
	}{
		{StatusActive, true, true},
		{StatusPaused, false, true},
		{StatusArchived, false, false},
		{"", false, false},
		{"ACTIVE", false, false},
	}
	for _, c := range cases {
		if got := CanCreateRequest(c.status); got != c.create {
			t.Errorf("CanCreateRequest(%q) = %v, want %v", c.status, got, c.create)
		}
		if got := CanDecideOpen(c.status); got != c.decide {
			t.Errorf("CanDecideOpen(%q) = %v, want %v", c.status, got, c.decide)
		}
	}
}
