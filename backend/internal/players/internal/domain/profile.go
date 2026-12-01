// Package domain — чистые правила players без БД и HTTP (спека players §3.2, §3.3, §3.4, §3.7): поля профиля и
// слияние частичного изменения, фильтр карточки по уровню доступа, проверка свободного текста.
package domain

import "slices"

// Position — позиция на поле (enum player_position).
type Position string

const (
	PositionGK  Position = "GK"
	PositionDEF Position = "DEF"
	PositionMID Position = "MID"
	PositionFWD Position = "FWD"
	PositionANY Position = "ANY" // «универсал»: только основная позиция
)

// Skill — ступень уровня игры (enum skill_level, 0003; семь ступеней docs/01).
type Skill string

const (
	SkillNovice          Skill = "novice"
	SkillNovicePlus      Skill = "novice_plus"
	SkillAmateur         Skill = "amateur"
	SkillAmateurPlus     Skill = "amateur_plus"
	SkillExperienced     Skill = "experienced"
	SkillExperiencedPlus Skill = "experienced_plus"
	SkillSemiPro         Skill = "semi_pro"
)

// Foot — рабочая нога.
type Foot string

const (
	FootLeft  Foot = "left"
	FootRight Foot = "right"
	FootBoth  Foot = "both"
)

// PlayTime — удобное время игры: сетка «будни/выходные × утро/день/вечер» (спека §3.2).
type PlayTime string

const (
	PlayTimeWeekdayMorning PlayTime = "weekday_morning"
	PlayTimeWeekdayDay     PlayTime = "weekday_day"
	PlayTimeWeekdayEvening PlayTime = "weekday_evening"
	PlayTimeWeekendMorning PlayTime = "weekend_morning"
	PlayTimeWeekendDay     PlayTime = "weekend_day"
	PlayTimeWeekendEvening PlayTime = "weekend_evening"
)

// Имена полей профиля — как в контракте: поле FieldError и список изменённых полей Merge.
const (
	NamePrimaryPosition   = "primary_position"
	NameSecondaryPosition = "secondary_position"
	NameClaimedSkill      = "claimed_skill"
	NameDisplayName       = "display_name"
	NameShowAge           = "show_age"
	NamePreferredFoot     = "preferred_foot"
	NameHeightCM          = "height_cm"
	NameShirtNumber       = "shirt_number"
	NameFavouriteClub     = "favourite_club"
	NameMotto             = "motto"
	NamePreferredTimes    = "preferred_times"
)

// Правила FieldError (контракт validation.failed).
const (
	RuleRequired = "required"
	RuleConflict = "conflict"
	RuleRange    = "range"
	RuleLength   = "length"
	RuleFormat   = "format"
	RuleContent  = "content"
	RuleEnum     = "enum"
)

// Пределы полей (спека §3.2).
const (
	HeightMin = 120
	HeightMax = 230
	ShirtMin  = 1
	ShirtMax  = 99
	// ConfirmMatches — с этого числа оценённых матчей основным становится подтверждённый уровень (docs/01).
	ConfirmMatches = 10
)

// State — сохранённое состояние профиля игрока. nil — поле не указано; Times — всегда не nil после Merge
// (пустой массив в базе, не NULL).
type State struct {
	Primary, Secondary    *Position
	Claimed, Confirmed    *Skill
	ConfirmedMatches      int
	DisplayName           *string
	ShowAge               bool
	Foot                  *Foot
	HeightCM, ShirtNumber *int
	Club, Motto           *string
	Times                 []PlayTime
}

// Opt — поле частичного изменения в трёх состояниях (план R1): Set=false — поле не прислано (не трогать),
// Set && Null — прислан null (очистить), иначе — значение V.
type Opt[T any] struct {
	Set, Null bool
	V         T
}

// Patch — тело PATCH /v1/me/player-profile после разбора: только поля, которые игрок меняет сам.
type Patch struct {
	Primary, Secondary    Opt[Position]
	Claimed               Opt[Skill]
	DisplayName           Opt[string]
	ShowAge               Opt[bool]
	Foot                  Opt[Foot]
	HeightCM, ShirtNumber Opt[int]
	Club, Motto           Opt[string]
	Times                 Opt[[]PlayTime]
}

// FieldError — нарушение правила поля (422 validation.failed): имя поля контракта и правило. Значения поля в
// ошибке нет — она может попасть в журнал сервера (ПД, спека §1.4).
type FieldError struct{ Field, Rule string }

func (e *FieldError) Error() string { return "players: field " + e.Field + ": " + e.Rule }

var (
	positions = []Position{PositionGK, PositionDEF, PositionMID, PositionFWD, PositionANY}
	skills    = []Skill{SkillNovice, SkillNovicePlus, SkillAmateur, SkillAmateurPlus, SkillExperienced,
		SkillExperiencedPlus, SkillSemiPro}
	feet = []Foot{FootLeft, FootRight, FootBoth}
	// playTimes — в порядке сетки: в нём Merge хранит набор (порядок присланного не важен).
	playTimes = []PlayTime{PlayTimeWeekdayMorning, PlayTimeWeekdayDay, PlayTimeWeekdayEvening,
		PlayTimeWeekendMorning, PlayTimeWeekendDay, PlayTimeWeekendEvening}
)

// Merge — слияние частичного изменения с сохранённым состоянием (спека §3.1, §3.2): не присланное поле
// остаётся, null очищает, значение проверяется правилами поля (текст — CheckText и хранится после NFKC и
// обрезки). Слитое состояние проверяется парой позиций: вторая не ANY и не равна основной — иначе conflict по
// secondary_position (сервер вторую позицию сам не сбрасывает). Заданную основную позицию очистить нельзя —
// required. Возвращает новое состояние (Times — не nil, в порядке сетки) и имена полей, значение которых
// изменилось; ошибка — *FieldError первого нарушенного поля. Сохранённые значения повторно не проверяются:
// расширенный стоп-лист не мешает править соседние поля (старый текст чистит сотрудник, §3.7).
func Merge(cur State, p Patch) (State, []string, error) {
	next, fe := merge(cur, p)
	if fe != nil {
		return State{}, nil, fe
	}
	return next, changedFields(cur, next), nil
}

func merge(cur State, p Patch) (State, *FieldError) {
	next := cur
	var fe *FieldError
	if p.Primary.Set && p.Primary.Null && cur.Primary != nil {
		return State{}, &FieldError{NamePrimaryPosition, RuleRequired}
	}
	if next.Primary, fe = mergePtr(cur.Primary, p.Primary, enumOf(NamePrimaryPosition, positions)); fe != nil {
		return State{}, fe
	}
	if next.Secondary, fe = mergePtr(cur.Secondary, p.Secondary, enumOf(NameSecondaryPosition, positions)); fe != nil {
		return State{}, fe
	}
	if next.Claimed, fe = mergePtr(cur.Claimed, p.Claimed, enumOf(NameClaimedSkill, skills)); fe != nil {
		return State{}, fe
	}
	if next.DisplayName, fe = mergePtr(cur.DisplayName, p.DisplayName, textOf(NameDisplayName)); fe != nil {
		return State{}, fe
	}
	if p.ShowAge.Set {
		if p.ShowAge.Null {
			return State{}, &FieldError{NameShowAge, RuleRequired}
		}
		next.ShowAge = p.ShowAge.V
	}
	if next.Foot, fe = mergePtr(cur.Foot, p.Foot, enumOf(NamePreferredFoot, feet)); fe != nil {
		return State{}, fe
	}
	if next.HeightCM, fe = mergePtr(cur.HeightCM, p.HeightCM, rangeOf(NameHeightCM, HeightMin, HeightMax)); fe != nil {
		return State{}, fe
	}
	if next.ShirtNumber, fe = mergePtr(cur.ShirtNumber, p.ShirtNumber, rangeOf(NameShirtNumber, ShirtMin, ShirtMax)); fe != nil {
		return State{}, fe
	}
	if next.Club, fe = mergePtr(cur.Club, p.Club, textOf(NameFavouriteClub)); fe != nil {
		return State{}, fe
	}
	if next.Motto, fe = mergePtr(cur.Motto, p.Motto, textOf(NameMotto)); fe != nil {
		return State{}, fe
	}
	next.Times = append([]PlayTime{}, cur.Times...) // не делить срез с сохранённым и не nil (пустой массив, не NULL)
	if p.Times.Set {
		if next.Times, fe = mergeTimes(p.Times); fe != nil {
			return State{}, fe
		}
	}
	if s := next.Secondary; s != nil && (*s == PositionANY || next.Primary != nil && *s == *next.Primary) {
		return State{}, &FieldError{NameSecondaryPosition, RuleConflict}
	}
	return next, nil
}

// mergePtr — необязательное поле: не прислано — прежнее значение, null — nil, иначе — значение после check.
func mergePtr[T any](cur *T, o Opt[T], check func(T) (T, *FieldError)) (*T, *FieldError) {
	switch {
	case !o.Set:
		return cur, nil
	case o.Null:
		return nil, nil
	}
	v, fe := check(o.V)
	if fe != nil {
		return nil, fe
	}
	return &v, nil
}

func enumOf[T comparable](name string, all []T) func(T) (T, *FieldError) {
	return func(v T) (T, *FieldError) {
		if !slices.Contains(all, v) {
			return v, &FieldError{name, RuleEnum}
		}
		return v, nil
	}
}

func rangeOf(name string, lo, hi int) func(int) (int, *FieldError) {
	return func(v int) (int, *FieldError) {
		if v < lo || v > hi {
			return v, &FieldError{name, RuleRange}
		}
		return v, nil
	}
}

func textOf(name string) func(string) (string, *FieldError) {
	return func(v string) (string, *FieldError) {
		if fe := CheckText(name, v); fe != nil {
			return v, fe
		}
		return cleanText(v), nil
	}
}

// mergeTimes — набор времени: null и [] — пустой набор; неизвестное значение — enum, повтор — format; хранится
// в порядке сетки.
func mergeTimes(o Opt[[]PlayTime]) ([]PlayTime, *FieldError) {
	seen := make(map[PlayTime]bool, len(playTimes))
	if !o.Null {
		for _, t := range o.V {
			switch {
			case !slices.Contains(playTimes, t):
				return nil, &FieldError{NamePreferredTimes, RuleEnum}
			case seen[t]:
				return nil, &FieldError{NamePreferredTimes, RuleFormat}
			}
			seen[t] = true
		}
	}
	out := []PlayTime{}
	for _, t := range playTimes {
		if seen[t] {
			out = append(out, t)
		}
	}
	return out, nil
}

// changedFields — имена полей, значение которых в next отличается от cur, в порядке контракта.
func changedFields(cur, next State) []string {
	var out []string
	add := func(name string, differ bool) {
		if differ {
			out = append(out, name)
		}
	}
	add(NamePrimaryPosition, !eqPtr(cur.Primary, next.Primary))
	add(NameSecondaryPosition, !eqPtr(cur.Secondary, next.Secondary))
	add(NameClaimedSkill, !eqPtr(cur.Claimed, next.Claimed))
	add(NameDisplayName, !eqPtr(cur.DisplayName, next.DisplayName))
	add(NameShowAge, cur.ShowAge != next.ShowAge)
	add(NamePreferredFoot, !eqPtr(cur.Foot, next.Foot))
	add(NameHeightCM, !eqPtr(cur.HeightCM, next.HeightCM))
	add(NameShirtNumber, !eqPtr(cur.ShirtNumber, next.ShirtNumber))
	add(NameFavouriteClub, !eqPtr(cur.Club, next.Club))
	add(NameMotto, !eqPtr(cur.Motto, next.Motto))
	add(NamePreferredTimes, !slices.Equal(cur.Times, next.Times))
	return out
}

func eqPtr[T comparable](a, b *T) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// EffectiveSkill — основной уровень (спека §3.2): подтверждённый, если он есть и оценённых матчей не меньше
// ConfirmMatches, иначе заявленный (может быть nil — «не указан»).
func EffectiveSkill(s State) *Skill {
	if s.Confirmed != nil && s.ConfirmedMatches >= ConfirmMatches {
		return s.Confirmed
	}
	return s.Claimed
}

// Complete — профиль заполнен (profile_complete, порт капитанства §10.2): задана основная позиция.
func Complete(s State) bool { return s.Primary != nil }
