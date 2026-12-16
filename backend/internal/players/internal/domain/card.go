package domain

import (
	"slices"

	"github.com/google/uuid"
)

// PublicField — поле, которое игрок открывает в публичной карточке (спека §3.4, public_fields).
type PublicField string

const (
	FieldDisplayName    PublicField = "display_name"
	FieldPreferredFoot  PublicField = "preferred_foot"
	FieldHeightCM       PublicField = "height_cm"
	FieldShirtNumber    PublicField = "shirt_number"
	FieldFavouriteClub  PublicField = "favourite_club"
	FieldMotto          PublicField = "motto"
	FieldPreferredTimes PublicField = "preferred_times"
	FieldAge            PublicField = "age" // в карточке — age_years, и только при show_age
)

// Access — уровень доступа смотрящего к карточке (спека players §3.3, спека teams П10). Порядок констант —
// старшинство: из нескольких уровней действует наибольший.
type Access int

const (
	AccessNone    Access = iota // карточки нет: вызывающий отвечает 404 players.not_found
	AccessCore                  // только ядро (П10: взрослый ↔ несовершеннолетний через команду; порт CardAccess)
	AccessPublic                // гость или посторонний, игрок публичен: ядро + public_fields
	AccessRelated               // «по делу» (порт CardAccess): ядро + всё заполненное
	AccessOwn                   // сам игрок: всё, возраст всегда
)

// CityRef — город игрока в карточке.
type CityRef struct {
	ID   uuid.UUID `json:"id"`
	Slug string    `json:"slug"`
	Name string    `json:"name"`
}

// Card — карточка игрока после фильтра Project. JSON-ключи — имена полей контракта: ядро уходит всегда (nil —
// null; City nil — игрок без города или город выключенной страны), необязательные поля — только заданные и
// разрешённые уровнем (omitempty), по их набору ключей сверяется фильтр (TestProjectMatrix). Аватар — до economy
// всегда стандартный (§3.5), его добавляет HTTP-слой.
type Card struct {
	Nickname  string    `json:"nickname"`
	Primary   *Position `json:"primary_position"`
	Secondary *Position `json:"secondary_position"`
	Claimed   *Skill    `json:"claimed_skill"`
	Effective *Skill    `json:"effective_skill"`
	City      *CityRef  `json:"city"`

	DisplayName *string    `json:"display_name,omitempty"`
	Foot        *Foot      `json:"preferred_foot,omitempty"`
	HeightCM    *int       `json:"height_cm,omitempty"`
	ShirtNumber *int       `json:"shirt_number,omitempty"`
	Club        *string    `json:"favourite_club,omitempty"`
	Motto       *string    `json:"motto,omitempty"`
	Times       []PlayTime `json:"preferred_times,omitempty"`
	AgeYears    *int       `json:"age_years,omitempty"`
}

var publicFields = []PublicField{FieldDisplayName, FieldPreferredFoot, FieldHeightCM, FieldShirtNumber,
	FieldFavouriteClub, FieldMotto, FieldPreferredTimes, FieldAge}

// Project — карточка игрока для уровня доступа (спека §3.3, §3.4; главная защита ПД). Белый список: каждое
// необязательное поле копируется, только если уровень его разрешает, — лишнее не «убирается», а не попадает.
//   - AccessOwn — ядро, всё заполненное и возраст всегда;
//   - AccessRelated — ядро, всё заполненное, возраст — только при ShowAge;
//   - AccessPublic — ядро и поля из public; возраст — только если age в public и ShowAge;
//   - AccessCore — только ядро (П10): ни необязательных полей, ни возраста, что бы ни было в public и ShowAge;
//   - AccessNone и неизвестный уровень — пустая карточка (вызывающий отвечает 404 и Project не зовёт).
//
// Дата рождения в карточку не попадает никогда: возраст приходит уже числом лет (ageYears; nil — неизвестен).
// Значения копируются — карточка не делит указатели и срезы с состоянием.
func Project(s State, nickname string, city *CityRef, ageYears *int, a Access, public []PublicField) Card {
	if a != AccessOwn && a != AccessRelated && a != AccessPublic && a != AccessCore {
		return Card{}
	}
	open := func(f PublicField) bool {
		return a == AccessOwn || a == AccessRelated || a == AccessPublic && slices.Contains(public, f)
	}
	c := Card{
		Nickname: nickname, Primary: clone(s.Primary), Secondary: clone(s.Secondary), Claimed: clone(s.Claimed),
		Effective: clone(EffectiveSkill(s)), City: clone(city),
	}
	if open(FieldDisplayName) {
		c.DisplayName = clone(s.DisplayName)
	}
	if open(FieldPreferredFoot) {
		c.Foot = clone(s.Foot)
	}
	if open(FieldHeightCM) {
		c.HeightCM = clone(s.HeightCM)
	}
	if open(FieldShirtNumber) {
		c.ShirtNumber = clone(s.ShirtNumber)
	}
	if open(FieldFavouriteClub) {
		c.Club = clone(s.Club)
	}
	if open(FieldMotto) {
		c.Motto = clone(s.Motto)
	}
	if open(FieldPreferredTimes) && len(s.Times) > 0 {
		c.Times = slices.Clone(s.Times)
	}
	if a == AccessOwn || s.ShowAge && open(FieldAge) {
		c.AgeYears = clone(ageYears)
	}
	return c
}

func clone[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// ValidPublicFields — набор публичных полей (спека §3.4): только из восьми известных, без повторов; пустой
// допустим (только ядро). Ошибка — *FieldError по public_fields: enum — чужое поле, format — повтор.
func ValidPublicFields(fs []PublicField) error {
	for i, f := range fs {
		switch {
		case !slices.Contains(publicFields, f):
			return &FieldError{"public_fields", RuleEnum}
		case slices.Contains(fs[:i], f):
			return &FieldError{"public_fields", RuleFormat}
		}
	}
	return nil
}
