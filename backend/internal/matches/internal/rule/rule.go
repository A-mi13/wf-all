// Package rule — словарь и числа модуля matches: перечисления базы и контракта, сроки, лимиты и размеры (спека
// docs/superpowers/specs/2026-12-28-matches-design.md §11). Лист: импортирует только стандартную библиотеку. Числа
// живут только здесь; те, что повторяет CHECK или триггер базы, сверяет rule_test.go.
package rule

import "time"

// Type — вид матча (enum match_type).
type Type string

const (
	TypeFriendly Type = "friendly" // две команды друг против друга
	TypePickup   Type = "pickup"   // открытый сбор: соперника нет
	TypeTraining Type = "training" // тренировка своей команды
)

// Types — все виды в порядке базы.
var Types = []Type{TypeFriendly, TypePickup, TypeTraining}

// Visibility — кому виден матч и как войти (enum match_visibility, §3.3).
type Visibility string

const (
	VisibilityTeamOnly   Visibility = "team_only"
	VisibilityInviteOnly Visibility = "invite_only"
	VisibilityPublic     Visibility = "public"
)

// Visibilities — в порядке базы.
var Visibilities = []Visibility{VisibilityTeamOnly, VisibilityInviteOnly, VisibilityPublic}

// Status — статус матча (enum match_status, §4.1).
type Status string

const (
	StatusDraft          Status = "draft"
	StatusScheduled      Status = "scheduled"
	StatusConfirmed      Status = "confirmed"
	StatusLive           Status = "live"
	StatusAwaitingReport Status = "awaiting_report"
	StatusCompleted      Status = "completed"
	StatusCancelled      Status = "cancelled"
	StatusExpired        Status = "expired"
)

// Statuses — в порядке базы.
var Statuses = []Status{StatusDraft, StatusScheduled, StatusConfirmed, StatusLive, StatusAwaitingReport, StatusCompleted,
	StatusCancelled, StatusExpired}

// Side — сторона (enum match_side): хозяева и гости; в открытом сборе — просто две половины.
type Side string

const (
	SideHome Side = "home"
	SideAway Side = "away"
)

// Sides — в порядке базы.
var Sides = []Side{SideHome, SideAway}

// Format — формат игры (enum match_format).
type Format string

const (
	Format5x5   Format = "5x5"
	Format6x6   Format = "6x6"
	Format7x7   Format = "7x7"
	Format8x8   Format = "8x8"
	Format9x9   Format = "9x9"
	Format11x11 Format = "11x11"
)

// Formats — в порядке базы.
var Formats = []Format{Format5x5, Format6x6, Format7x7, Format8x8, Format9x9, Format11x11}

// Position — позиция места (enum player_position); PositionAny — любая.
type Position string

const (
	PositionGK  Position = "GK"
	PositionDEF Position = "DEF"
	PositionMID Position = "MID"
	PositionFWD Position = "FWD"
	PositionAny Position = "ANY"
)

// Positions — в порядке базы.
var Positions = []Position{PositionGK, PositionDEF, PositionMID, PositionFWD, PositionAny}

// Skill — ступень уровня (enum skill_level): порядок списка — от слабого к сильному, так же сравнивает база.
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

// Skills — по возрастанию.
var Skills = []Skill{SkillNovice, SkillNovicePlus, SkillAmateur, SkillAmateurPlus, SkillExperienced, SkillExperiencedPlus,
	SkillSemiPro}

// ParticipantState — состояние человека в матче (enum match_participant_state, §4.2).
type ParticipantState string

const (
	StateInvited   ParticipantState = "invited"
	StateRequested ParticipantState = "requested"
	StateWaitlist  ParticipantState = "waitlist"
	StateOffered   ParticipantState = "offered"
	StateConfirmed ParticipantState = "confirmed"
	StateLeft      ParticipantState = "left"
	StateDeclined  ParticipantState = "declined"
	StateRejected  ParticipantState = "rejected"
	StateRemoved   ParticipantState = "removed"
	StateClosed    ParticipantState = "closed"
)

// ParticipantStates — в порядке базы; LiveStates — живые (ended_at пуст).
var (
	ParticipantStates = []ParticipantState{StateInvited, StateRequested, StateWaitlist, StateOffered, StateConfirmed, StateLeft,
		StateDeclined, StateRejected, StateRemoved, StateClosed}
	LiveStates = []ParticipantState{StateInvited, StateRequested, StateWaitlist, StateOffered, StateConfirmed}
)

// Live — состояние живое: человек ещё участвует, просится, ждёт или приглашён.
func (s ParticipantState) Live() bool {
	switch s {
	case StateInvited, StateRequested, StateWaitlist, StateOffered, StateConfirmed:
		return true
	}
	return false
}

// SeatState — место (§5.2): свободно — без игрока; удержано — игрок и срок; занято — только игрок.
type SeatState string

const (
	SeatFree  SeatState = "free"
	SeatHeld  SeatState = "held"
	SeatTaken SeatState = "taken"
)

// SeatStates — все состояния места.
var SeatStates = []SeatState{SeatFree, SeatHeld, SeatTaken}

// Daypart — часть дня по поясу матча (§3.8); каждая внутри одной даты.
type Daypart string

const (
	DaypartEarly   Daypart = "early"   // 00–06
	DaypartMorning Daypart = "morning" // 06–12
	DaypartDay     Daypart = "day"     // 12–17
	DaypartEvening Daypart = "evening" // 17–22
	DaypartNight   Daypart = "night"   // 22–24
)

// Dayparts — по порядку суток: так сортирует лента (R8).
var Dayparts = []Daypart{DaypartEarly, DaypartMorning, DaypartDay, DaypartEvening, DaypartNight}

// CancelCode — причина отмены (§3.9).
type CancelCode string

const (
	// ведущий; not_enough_players — ещё и система в T−2 ч
	CancelWeather          CancelCode = "weather"
	CancelPitchProblem     CancelCode = "pitch_problem"
	CancelNotEnoughPlayers CancelCode = "not_enough_players"
	CancelChangedPlans     CancelCode = "changed_plans"
	CancelOther            CancelCode = "other"
	// модератор
	CancelFake      CancelCode = "fake"
	CancelNoBooking CancelCode = "no_booking"
	CancelUnsafe    CancelCode = "unsafe"
	CancelRules     CancelCode = "rules"
	// система
	CancelPitchGone     CancelCode = "pitch_gone"
	CancelOrganizerGone CancelCode = "organizer_gone"
)

// CancelCodes — все причины.
var CancelCodes = []CancelCode{CancelWeather, CancelPitchProblem, CancelNotEnoughPlayers, CancelChangedPlans, CancelOther,
	CancelFake, CancelNoBooking, CancelUnsafe, CancelRules, CancelPitchGone, CancelOrganizerGone}

// CancelSource — кто отменил; в паспорт команды идут только отмены капитана.
type CancelSource string

const (
	SourceCaptain   CancelSource = "captain"
	SourceModerator CancelSource = "moderator"
	SourceSystem    CancelSource = "system"
)

// CancelSources — все источники.
var CancelSources = []CancelSource{SourceCaptain, SourceModerator, SourceSystem}

// EndCode — почему закончилось участие (§4.2, R32). У rejected кода нет: отказ по возрасту и обычный выглядят одинаково.
type EndCode string

const (
	EndSelf           EndCode = "self"       // left, declined
	EndReschedule     EndCode = "reschedule" // left
	EndTeamLeft       EndCode = "team_left"
	EndAccountGone    EndCode = "account_gone"
	EndOpponentLeft   EndCode = "opponent_left"
	EndInviteRevoked  EndCode = "invite_revoked" // ведущий отозвал приглашение: войти снова можно
	EndNoPlace        EndCode = "no_place"       // removed
	EndRules          EndCode = "rules"
	EndDuplicate      EndCode = "duplicate"
	EndOther          EndCode = "other"           // removed; left — создатель черновика вне порога (R33)
	EndMatchCancelled EndCode = "match_cancelled" // closed
	EndMatchStarted   EndCode = "match_started"
)

// EndCodes — все причины.
var EndCodes = []EndCode{EndSelf, EndReschedule, EndTeamLeft, EndAccountGone, EndOpponentLeft, EndInviteRevoked, EndNoPlace,
	EndRules, EndDuplicate, EndOther, EndMatchCancelled, EndMatchStarted}

// EntrySource — каким действием человек последний раз вошёл в живое состояние (match_participants.source). Одобрение
// просьбы и принятие предложения его не меняют; повторный вход — меняет. Создатель, записанный при создании, — join.
type EntrySource string

const (
	EntryJoin    EntrySource = "join"    // сам занял место
	EntryRequest EntrySource = "request" // попросился
	EntryQueue   EntrySource = "queue"   // встал в очередь
	EntryInvite  EntrySource = "invite"  // приглашение по нику или «позвать состав»
	EntryLeader  EntrySource = "leader"  // добавил ведущий
)

// EntrySources — все действия.
var EntrySources = []EntrySource{EntryJoin, EntryRequest, EntryQueue, EntryInvite, EntryLeader}

// ChallengeCloseCode — почему закрыт вызов соперника (§3.10).
type ChallengeCloseCode string

const (
	ChallengeMatched        ChallengeCloseCode = "matched" // соперник найден — этим вызовом или другим
	ChallengeDeclined       ChallengeCloseCode = "declined"
	ChallengeExpired        ChallengeCloseCode = "expired"
	ChallengeWithdrawn      ChallengeCloseCode = "withdrawn"
	ChallengeMatchCancelled ChallengeCloseCode = "match_cancelled"
	ChallengeMatchChanged   ChallengeCloseCode = "match_changed" // перенесён или стал детским
)

// ChallengeCloseCodes — все причины.
var ChallengeCloseCodes = []ChallengeCloseCode{ChallengeMatched, ChallengeDeclined, ChallengeExpired, ChallengeWithdrawn,
	ChallengeMatchCancelled, ChallengeMatchChanged}

// RosterChange — поле change события matches.roster_changed (§9, R24).
type RosterChange string

const (
	ChangeJoined            RosterChange = "joined"
	ChangeLeft              RosterChange = "left"
	ChangePromoted          RosterChange = "promoted" // из запаса в поле
	ChangeAdded             RosterChange = "added"    // ведущим из очереди
	ChangeOfferExpired      RosterChange = "offer_expired"
	ChangeRescheduleDropped RosterChange = "reschedule_dropped"
	ChangeTeamLeft          RosterChange = "team_left"
	ChangeAccountGone       RosterChange = "account_gone"
)

// RosterChanges — все значения.
var RosterChanges = []RosterChange{ChangeJoined, ChangeLeft, ChangePromoted, ChangeAdded, ChangeOfferExpired,
	ChangeRescheduleDropped, ChangeTeamLeft, ChangeAccountGone}

// JoinBlock — почему нельзя войти; пустое — можно.
type JoinBlock string

const (
	BlockNotOpen       JoinBlock = "not_open"
	BlockRestricted    JoinBlock = "restricted"
	BlockAgeNotAllowed JoinBlock = "age_not_allowed"
	BlockRemoved       JoinBlock = "removed"
	BlockRejected      JoinBlock = "rejected"
	BlockExitLimit     JoinBlock = "exit_limit"
)

// JoinBlocks — в порядке проверки (§3.3): наружу уходит первая причина списка.
var JoinBlocks = []JoinBlock{BlockNotOpen, BlockRestricted, BlockAgeNotAllowed, BlockRemoved, BlockRejected, BlockExitLimit}

// Policy — вход правила «подлежит ли матч проверке минимума» (Р4).
type Policy struct {
	Type       Type
	Visibility Visibility
	Lead       time.Duration // за сколько до старта опубликован или перенесён
	Moved      bool          // Lead — перенос, а не публикация
}

// Сроки до старта и после конца (§3.2, §3.5, §3.6, §4.3).
const (
	MinDuration = 30 * time.Minute
	MaxDuration = 8 * time.Hour
	Horizon     = 60 * 24 * time.Hour // дальше матч не ставится

	PublishLead      = time.Hour     // публикация — не позже
	WarnFirstLead    = 8 * time.Hour // ступень 1
	WarnSecondLead   = 3 * time.Hour // ступень 2
	QueueOpenLead    = 3 * time.Hour // с этого момента «кто первый нажал»
	DecisionLead     = 2 * time.Hour // решение по минимуму
	SystemCancelLead = time.Hour     // позже система не отменяет: на игру уже едут

	// Р4: опубликован меньше чем за QuorumPublishLead или перенесён меньше чем за QuorumMoveLead — проверки минимума нет
	QuorumPublishLead = 3 * time.Hour
	QuorumMoveLead    = 4 * time.Hour

	OfferLong     = 2 * time.Hour    // срок предложения, когда до старта больше OfferLongLead
	OfferShort    = 30 * time.Minute // и когда меньше
	OfferLongLead = 24 * time.Hour

	RescheduleUrgentLead = 24 * time.Hour // перенос срочный: прежний или новый старт ближе (§9)

	ExpireAfter  = 72 * time.Hour     // конец + столько без протокола — expired
	DraftTTL     = 7 * 24 * time.Hour // черновик живёт после назначенного времени
	CardsTTL     = 7 * 24 * time.Hour // связь карточек после конца матча (Р29)
	ChallengeTTL = 48 * time.Hour     // адресный вызов (Р11)
)

// Время суток по поясу матча — от начала местных суток. Ночь — [NightFrom, NightTo) через полночь: срок предложения
// продлевается до NightTo, предупреждение переносится на NightWarnAt накануне.
const (
	NightFrom   = 22 * time.Hour
	NightTo     = 9 * time.Hour
	NightWarnAt = 21 * time.Hour

	EarlyStartBefore = 10 * time.Hour // ранний старт: о срочном переносе ребёнка будят до конца тишины (§9)

	// границы частей дня (§3.8)
	MorningFrom = 6 * time.Hour
	DayFrom     = 12 * time.Hour
	EveningFrom = 17 * time.Hour
	LateFrom    = 22 * time.Hour
)

// Лимиты (Р25, Р30, R12, §3.3).
const (
	TeamUpcomingLimit    = 10 // будущих матчей у команды
	CreatorUpcomingLimit = 10 // и у создателя
	TeamDayLimit         = 2  // матчей команды на день игры
	TeamDraftLimit       = 10
	MinorExitLimit       = 3              // выходов из детских матчей за местные сутки
	ThresholdsEvery      = 24 * time.Hour // смена порогов — на команду
)

// Поле и лента.
const (
	PitchGap     = 10 * time.Minute // люди расходятся после свистка; в базе — триггер matches_set_slot
	FeedCacheTTL = time.Minute
	FeedMaxDays  = 31
)

// Размеры; повторены в CHECK таблицы matches.
const (
	MaxBench   = 5 // запас на сторону
	MinPlayers = 2 // наименьший минимум, который может поставить ведущий
	// отрезок вратаря по очереди (§3.12)
	GKMinutesMin   = 5
	GKMinutesMax   = 30
	GKGoalsMin     = 1
	GKGoalsMax     = 5
	DescriptionMax = 500
	CancelNoteMax  = 200
	RentMaxMinor   = 1_000_000_000_000 // 10¹² минорных единиц
)

// FieldPlayers — игроков в поле на сторону; неизвестный формат — 0.
func FieldPlayers(f Format) int {
	switch f {
	case Format5x5:
		return 5
	case Format6x6:
		return 6
	case Format7x7:
		return 7
	case Format8x8:
		return 8
	case Format9x9:
		return 9
	case Format11x11:
		return 11
	}
	return 0
}

// DefaultMinimum — минимум людей на обе стороны вместе, если ведущий своего не задал (Р3); неизвестный формат — 0.
func DefaultMinimum(f Format) int {
	switch f {
	case Format5x5:
		return 8
	case Format6x6, Format7x7:
		return 10
	case Format8x8:
		return 12
	case Format9x9:
		return 14
	case Format11x11:
		return 20
	}
	return 0
}

// FormatFits — сколько человек вмещает матч: обе стороны, поле и запас bench на сторону. Это и capacity, и верхняя
// граница минимума; неизвестный формат — 0.
func FormatFits(f Format, bench int) int {
	field := FieldPlayers(f)
	if field == 0 {
		return 0
	}
	return 2 * (field + bench)
}
