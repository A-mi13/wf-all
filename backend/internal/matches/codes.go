package matches

import (
	"net/http"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/httpx"
)

// Коды ошибок модуля для клиентов (спека matches §6.3, §7; план matches 1, R4, R21): x-error-codes операций matches в
// контрактах, тексты — errors.<код> в локалях фронтов. Каждая константа — хотя бы в одном списке (TestCodeConstantsListed).
// Сверку с контрактами в обе стороны держат TestMatchesPublicCodesDocumented (internal/httpapi/public, PublicCodes) и
// TestMatchesAdminCodesDocumented (internal/httpapi/admin, AdminCodes).
//
// Общие validation.failed, feature.disabled (выключенный флаг, R5) и identity.restricted — не коды модуля. Поля Problem:
// free_windows — у pitch_busy (WithFreeWindows), limit — у limit_reached (WithLimit), available_at — у exit_limit и
// thresholds_too_soon (WithAvailableAt).
const (
	// 404: матча или вызова нет, это чужой черновик, team_only постороннему, чужой город модератора — один ответ
	CodeNotFound           = "matches.not_found"
	CodePlayerNotFound     = "matches.player_not_found"     // 404: ника нет или игрок недоступен (единый ответ)
	CodeForbiddenRole      = "matches.forbidden_role"       // 403: не ведущий
	CodeForbidden          = "matches.forbidden"            // 403: ведущий, но не этой стороны; не записан на матч (R6, R21)
	CodeNotOpen            = "matches.not_open"             // 409: статус матча действия не допускает
	CodeAgeNotAllowed      = "matches.age_not_allowed"      // 409: только самому игроку — порог на дату матча не пройден
	CodeSlotTaken          = "matches.slot_taken"           // 409: место занято или удержано, свободных нет
	CodeRejected           = "matches.rejected"             // 409: просьбу отклонили — только по приглашению
	CodeRemoved            = "matches.removed"              // 409: исключён ведущим — только по приглашению
	CodeExitLimit          = "matches.exit_limit"           // 409: три выхода из детских матчей за сутки (available_at)
	CodeOfferExpired       = "matches.offer_expired"        // 409: предложения места нет или срок вышел
	CodePitchBusy          = "matches.pitch_busy"           // 409: время поля занято (free_windows)
	CodePitchUnavailable   = "matches.pitch_unavailable"    // 409: поля нет, оно закрыто, чужое или другой страны
	CodeTeamUnavailable    = "matches.team_unavailable"     // 409: команда распущена или на паузе
	CodeLimitReached       = "matches.limit_reached"        // 409: исчерпан предел (limit — какой)
	CodeTooLate            = "matches.too_late"             // 409: срок действия вышел
	CodeVersionConflict    = "matches.version_conflict"     // 409: edit_version не совпала — перечитать
	CodeThresholdsTooSoon  = "matches.thresholds_too_soon"  // 409: пороги меняли меньше суток назад (available_at)
	CodeMinorLocked        = "matches.minor_locked"         // 409: детский матч с записанными не сделать взрослым
	CodeInviteClosed       = "matches.invite_closed"        // 409: приглашения нет, отозвано или уже отвечено
	CodeChallengeClosed    = "matches.challenge_closed"     // 409: вызов закрыт, просрочен или матч перенесли
	CodeOpponentNotAllowed = "matches.opponent_not_allowed" // 409: команда не может быть соперником
	CodeTryAgain           = "matches.try_again"            // 409: взаимная блокировка дважды подряд — ничего не записано

	// админка (§7)
	CodeSelfAction = "matches.self_action" // 409: матч своей связанной учётки игрока или её команд (U5, R21)
)

// PublicCodes — коды операций matches публичного контракта (спека §6.3, все этапы).
var PublicCodes = []string{CodeNotFound, CodePlayerNotFound, CodeForbiddenRole, CodeForbidden, CodeNotOpen,
	CodeAgeNotAllowed, CodeSlotTaken, CodeRejected, CodeRemoved, CodeExitLimit, CodeOfferExpired, CodePitchBusy,
	CodePitchUnavailable, CodeTeamUnavailable, CodeLimitReached, CodeTooLate, CodeVersionConflict, CodeThresholdsTooSoon,
	CodeMinorLocked, CodeInviteClosed, CodeChallengeClosed, CodeOpponentNotAllowed, CodeTryAgain}

// AdminCodes — коды операций matches контракта admin (§7, R21).
var AdminCodes = []string{CodeNotFound, CodeNotOpen, CodeVersionConflict, CodeSelfAction, CodeTryAgain}

// ErrRestricted — игрок в периоде удаления или с живым ограничением (R17): общий код identity.restricted
// (identity.CrossModuleCodes). Только самому игроку: ведущему, который одобряет просьбу или берёт из очереди, не отдаётся
// (спека §6.3). Остальные ошибки-значения добавляют сценарии.
var ErrRestricted = httpx.NewError(http.StatusForbidden, identity.CodeRestricted)
