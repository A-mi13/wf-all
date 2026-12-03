package players

import (
	"net/http"

	"wf/backend/internal/platform/httpx"
)

// Коды ошибок модуля для клиентов (спека players §6.4, §7.2): x-error-codes операций players в контрактах, тексты —
// errors.<код> в локалях фронтов (публичные — apps/web, админские — apps/admin). Каждая константа — хотя бы в одном
// списке (TestCodeConstantsListed). Сверку с контрактами держат:
//   - PublicCodes — TestPlayersPublicCodesDocumented (internal/httpapi/public): коды операций тега players публичного
//     контракта, в обе стороны;
//   - AdminCodes — TestPlayersAdminCodesDocumented (internal/httpapi/admin): коды players.* операций контракта admin,
//     в обе стороны.
//
// Общий validation.failed (400 схема, 422 правила полей, в том числе content — §3.7) — код платформы, не модуля.
const (
	// 404: карточки нет — нет игрока, скрыт, не публичен, несовершеннолетний, удалён, забанен (единый ответ); в
	// админке — и игрок без города, и чужой город модератора
	CodeNotFound          = "players.not_found"
	CodeConsentOutdated   = "players.consent_outdated"   // 422: включение без текущей версии текста согласия
	CodePublicNotAllowed  = "players.public_not_allowed" // 409: игрок не совершеннолетний — публичным быть не может
	CodePublicDisabled    = "players.public_disabled"    // 409: флаг players_public_profiles выключен — включить нельзя
	CodeProfileIncomplete = "players.profile_incomplete" // 409: профиль не заполнен (нет основной позиции)
	CodeSelfAction        = "players.self_action"        // 409: админка — очистка своей учётки игрока (связь U5)
)

// PublicCodes — коды операций players публичного контракта.
var PublicCodes = []string{CodeNotFound, CodeConsentOutdated, CodePublicNotAllowed, CodePublicDisabled,
	CodeProfileIncomplete}

// AdminCodes — коды операций players контракта admin.
var AdminCodes = []string{CodeNotFound, CodeSelfAction}

// Ошибки-значения сценариев (*httpx.Error по кодам выше): корень переводит в них сигнальные ошибки internal/app.
var (
	ErrNotFound          = httpx.NewError(http.StatusNotFound, CodeNotFound)
	ErrConsentOutdated   = httpx.NewError(http.StatusUnprocessableEntity, CodeConsentOutdated)
	ErrPublicNotAllowed  = httpx.NewError(http.StatusConflict, CodePublicNotAllowed)
	ErrPublicDisabled    = httpx.NewError(http.StatusConflict, CodePublicDisabled)
	ErrProfileIncomplete = httpx.NewError(http.StatusConflict, CodeProfileIncomplete)
	ErrSelfAction        = httpx.NewError(http.StatusConflict, CodeSelfAction) // админка (план players, Task 6)
)
