package teams

import (
	"net/http"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/httpx"
)

// Коды ошибок модуля для клиентов (спека teams §6.4, §7.2; план teams 1, R6, R19): x-error-codes операций teams в
// контрактах, тексты — errors.<код> в локалях фронтов (публичные — apps/web, админские — apps/admin). Каждая
// константа — хотя бы в одном списке (TestCodeConstantsListed). Сверку с контрактами держат:
//   - PublicCodes — TestTeamsPublicCodesDocumented (internal/httpapi/public): коды операций тега teams публичного
//     контракта, в обе стороны;
//   - AdminCodes — TestTeamsAdminCodesDocumented (internal/httpapi/admin): коды teams.* операций контракта admin, в обе
//     стороны.
//
// Общий validation.failed и identity.restricted (санкция captain, identity.CrossModuleCodes) — не коды модуля.
// Причины join_ineligible — поле reasons Problem (WithReasons), сроки cooldown и too_soon — available_at (WithAvailableAt).
const (
	// 404: команды нет или она не видна, обращение чужое или не найдено (единый ответ); в админке — и команда чужого
	// города модератора
	CodeNotFound = "teams.not_found"
	// 403: роль в команде не та (не капитан, не вице, не член) или нет живого допуска в текущем городе (R19)
	CodeForbiddenRole          = "teams.forbidden_role"
	CodeVersionConflict        = "teams.version_conflict"          // 409: версия команды не совпала — перечитать
	CodeCaptainElsewhereInCity = "teams.captain_elsewhere_in_city" // 409: уже капитан неархивной команды города
	CodeNameTaken              = "teams.name_taken"                // 409: название занято в городе (по NFKC-ключу)
	CodeRenameTooSoon          = "teams.rename_too_soon"           // 409: переименование раньше 90 дней (available_at)
	CodeRosterLimitInvalid     = "teams.roster_limit_invalid"      // 409: лимит вне формата или ниже числа активных
	CodeRosterFull             = "teams.roster_full"               // 409: состав полон (единственный код полного состава)
	CodeJoinIneligible         = "teams.join_ineligible"           // 409: вступить нельзя (reasons — TeamJoinIneligibility)
	CodeAlreadyMember          = "teams.already_member"            // 409: игрок уже в составе
	CodeInviteInvalid          = "teams.invite_invalid"            // 404: код ссылки недействителен (единый ответ)
	CodePlayerNotFound         = "teams.player_not_found"          // 404: ника нет или игрок недоступен (единый ответ)
	CodeInviteCooldown         = "teams.invite_cooldown"           // 409: приглашение отклонено < 7 дней (available_at)
	CodeRequestCooldown        = "teams.request_cooldown"          // 409: заявка отклонена < 7 дней (available_at)
	CodeRequestClosed          = "teams.request_closed"            // 409: обращение уже закрыто (Б-04)
	CodeCaptainCannotLeave     = "teams.captain_cannot_leave"      // 409: капитан не выходит — передача или роспуск
	CodeTeamNotActive          = "teams.team_not_active"           // 409: команда на паузе или распущена
	CodeThresholdsTooSoon      = "teams.thresholds_too_soon"       // 409: пороги менялись < суток назад (available_at)
	CodeShirtNumberTaken       = "teams.shirt_number_taken"        // 409: номер занят в составе
	CodeFeatureDisabled        = "teams.feature_disabled"          // 409: флаг teams выключен в городе (R7)
	CodeConsentOutdated        = "teams.consent_outdated"          // 422: версия текста согласия капитана устарела (R6)
	CodeHandoverIneligible     = "teams.handover_ineligible"       // 409: заявку «принимает команду» подать нельзя (часть 2)
	CodeTransferExists         = "teams.transfer_exists"           // 409: открытая передача уже есть (часть 2)
	CodeTransferClosed         = "teams.transfer_closed"           // 409: передача закрыта (часть 2)
	CodeClaimNotAllowed        = "teams.claim_not_allowed"         // 409: нет основания «капитан пропал» (часть 2)
	CodeClaimExists            = "teams.claim_exists"              // 409: открытый запрос уже есть (часть 2)
	CodeCityChangeNeedsChoices = "teams.city_change_needs_choices" // 409: не на все команды ответ при смене города
	CodeChoiceUnavailable      = "teams.choice_unavailable"        // 409: transfer_to_vice недоступен (часть 2)

	// админка (§7.2)
	CodeSelfAction = "teams.self_action" // 409: действие над командой своей связанной учётки игрока (U5, R17)
)

// PublicCodes — коды операций teams публичного контракта (спека §6.4, обе части, и consent_outdated — R6).
var PublicCodes = []string{CodeNotFound, CodeForbiddenRole, CodeVersionConflict, CodeCaptainElsewhereInCity,
	CodeNameTaken, CodeRenameTooSoon, CodeRosterLimitInvalid, CodeRosterFull, CodeJoinIneligible, CodeAlreadyMember,
	CodeInviteInvalid, CodePlayerNotFound, CodeInviteCooldown, CodeRequestCooldown, CodeRequestClosed,
	CodeCaptainCannotLeave, CodeTeamNotActive, CodeThresholdsTooSoon, CodeShirtNumberTaken, CodeFeatureDisabled,
	CodeConsentOutdated, CodeHandoverIneligible, CodeTransferExists, CodeTransferClosed, CodeClaimNotAllowed,
	CodeClaimExists, CodeCityChangeNeedsChoices, CodeChoiceUnavailable}

// AdminCodes — коды операций teams контракта admin (§7.2; часть 2 — решения по запросам «капитан пропал»).
var AdminCodes = []string{CodeNotFound, CodeVersionConflict, CodeSelfAction, CodeNameTaken, CodeRequestClosed,
	CodeTransferExists}

// ErrRestricted — санкция captain (спека §3.1, R19): общий код identity.restricted (identity.CrossModuleCodes; готовой
// ошибки-значения у identity нет). Остальные ошибки-значения добавляют сценарии (Task 5–10).
var ErrRestricted = httpx.NewError(http.StatusForbidden, identity.CodeRestricted)
