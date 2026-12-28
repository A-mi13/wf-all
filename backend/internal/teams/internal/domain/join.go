package domain

import (
	"slices"

	"github.com/google/uuid"
)

// Role — роль в команде (TeamRole, R13).
type Role string

const (
	RoleCaptain Role = "captain"
	RoleVice    Role = "vice"
	RoleMember  Role = "member"
)

// Reason — причина отказа во вступлении (TeamJoinIneligibility, R13; 409 teams.join_ineligible {reasons}).
type Reason string

const (
	ReasonAccountRestricted Reason = "account_restricted" // бан или период удаления
	ReasonAgeUnknown        Reason = "age_unknown"
	ReasonProfileIncomplete Reason = "profile_incomplete"
	ReasonTooOld            Reason = "too_old"
	ReasonTooYoung          Reason = "too_young"
)

// Статусы команды (enum team_status), которые различают правила обращений (R10).
const (
	StatusActive   = "active"
	StatusPaused   = "paused"
	StatusArchived = "archived"
)

// Причины паузы (CHECK teams_pause_reason; R13 плана 2): порядок выбора — PauseReason.
const (
	PauseCaptainDeleted       = "captain_deleted"
	PauseCaptainBanned        = "captain_banned"
	PauseCaptainPermitRevoked = "captain_permit_revoked"
	PauseCaptainAway          = "captain_away"
)

// Candidate — то, что условия вступления знают об игроке: бан, период удаления (Hidden), profile_complete, возраст на
// сегодня (nil — неизвестен: нет даты рождения или города).
type Candidate struct {
	Banned, Hidden, ProfileComplete bool
	AgeYears                        *int
}

// Thresholds — возрастные пороги команды включительно; nil — порога нет.
type Thresholds struct{ MinAge, MaxAge *int }

// Ineligibility — одна функция условий вступления на все пути (спека §3.7, Р26; ссылка, заявка, приглашение — при
// создании обращения самим игроком и при любом принятии): бан или период удаления — account_restricted, профиль не
// заполнен — profile_incomplete, возраст вне порогов — ageReason. Пусто — годен; причины — по алфавиту, без повторов.
// Статус команды, членство и лимит проверяет сервис (CanCreateRequest, CanDecideOpen, RosterLimitOK).
func Ineligibility(c Candidate, t Thresholds) []Reason {
	var out []Reason
	if c.Banned || c.Hidden {
		out = append(out, ReasonAccountRestricted)
	}
	if !c.ProfileComplete {
		out = append(out, ReasonProfileIncomplete)
	}
	if r := ageReason(c.AgeYears, t); r != "" {
		out = append(out, r)
	}
	slices.Sort(out)
	return out
}

// ageReason — причина по возрасту: порогов нет — ""; возраст неизвестен при любом пороге — age_unknown; младше
// min_age — too_young; старше max_age — too_old. Границы включительно (Review Focus 4).
func ageReason(age *int, t Thresholds) Reason {
	switch {
	case t.MinAge == nil && t.MaxAge == nil:
		return ""
	case age == nil:
		return ReasonAgeUnknown
	case t.MinAge != nil && *age < *t.MinAge:
		return ReasonTooYoung
	case t.MaxAge != nil && *age > *t.MaxAge:
		return ReasonTooOld
	}
	return ""
}

// FitsAge — возраст в пределах порогов (признак fits_age у заявок, fits_my_age списка): порогов нет — true; возраст
// неизвестен при порогах — false.
func FitsAge(age *int, t Thresholds) bool { return ageReason(age, t) == "" }

// MemberAge — активный член и его возраст на сегодня (nil — неизвестен).
type MemberAge struct {
	UserID   uuid.UUID
	Role     Role
	AgeYears *int
}

// NoLongerEligible — члены вне новых порогов (Р21; ответ правки — только id, без возраста) в порядке ms. Капитан и вице
// в список не входят никогда (П6: пороги — только для игроков).
func NoLongerEligible(ms []MemberAge, t Thresholds) []uuid.UUID {
	var out []uuid.UUID
	for _, m := range ms {
		if m.Role == RoleMember && !FitsAge(m.AgeYears, t) {
			out = append(out, m.UserID)
		}
	}
	return out
}

// Organizer — капитан сам не проходит пороги своей команды (Р45, П6: подпись «организатор»). Порогов нет или возраст
// капитана неизвестен — false: признак раскрывает только известное «вне порогов».
func Organizer(captainAge *int, t Thresholds) bool {
	r := ageReason(captainAge, t)
	return r == ReasonTooYoung || r == ReasonTooOld
}

// CanCreateRequest — можно создать обращение (ссылка, заявка, приглашение): только active (R10, Р44).
func CanCreateRequest(status string) bool { return status == StatusActive }

// CanDecideOpen — можно принять или отклонить уже открытое обращение: active или paused (R10, Р44, Р60).
func CanDecideOpen(status string) bool { return status == StatusActive || status == StatusPaused }
