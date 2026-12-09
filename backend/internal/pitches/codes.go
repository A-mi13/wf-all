package pitches

import (
	"net/http"

	"wf/backend/internal/identity"
	"wf/backend/internal/platform/httpx"
)

// Коды ошибок модуля для клиентов (спека pitches §6.4, решение плана R10 — admin): x-error-codes операций pitches в
// контрактах, тексты — errors.<код> в локалях фронтов (публичные — apps/web, админские — apps/admin). Каждая
// константа — хотя бы в одном списке (TestCodeConstantsListed). Сверку с контрактами держат:
//   - PublicCodes — TestPitchesPublicCodesDocumented (internal/httpapi/public): коды операций тега pitches
//     публичного контракта, в обе стороны;
//   - AdminCodes — TestPitchesAdminCodesDocumented (internal/httpapi/admin): коды pitches.* операций контракта admin,
//     в обе стороны.
//
// Общий validation.failed (400 схема, 422 правила полей §3.3) и identity.restricted (санкция captain,
// identity.CrossModuleCodes) — не коды модуля.
const (
	// 404: поля нет или оно не видно (спека §3.6 — тот же ответ); в админке — и поле чужого города модератора
	CodeNotFound = "pitches.not_found"
	// 404 у списков города и «рядом», 422 у createPitch: города нет или его страна выключена
	CodeCityNotFound      = "pitches.city_not_found"
	CodeNotCaptain        = "pitches.not_captain"         // 403: нет живого допуска капитана в городе поля
	CodeTooFarFromCity    = "pitches.too_far_from_city"   // 422: точка дальше 75 км от центра города
	CodeDistrictNotFound  = "pitches.district_not_found"  // 422: района нет в городе или он в архиве
	CodeTooManyPending    = "pitches.too_many_pending"    // 409: у автора уже 5 полей на проверке
	CodeNotPending        = "pitches.not_pending"         // 409: правка автора — поле уже не на проверке
	CodeNotPublished      = "pitches.not_published"       // 409: предложение или фото — поле не опубликовано (R18)
	CodeEditPendingExists = "pitches.edit_pending_exists" // 409: своё открытое предложение к полю уже есть
	CodeNothingToChange   = "pitches.nothing_to_change"   // 422: все присланные значения совпали с текущими
	CodeProposalNotFound  = "pitches.proposal_not_found"  // 404: предложения нет (или оно чужое)
	CodeProposalClosed    = "pitches.proposal_closed"     // 409: предложение уже решено, отозвано или закрыто
	CodePhotoLimit        = "pitches.photo_limit"         // 409: у поля уже 3 живых фото
	CodePhotoNotFound     = "pitches.photo_not_found"     // 404: фото нет у этого поля (или оно чужое)

	// админка (R10)
	CodeVersionConflict   = "pitches.version_conflict"   // 409: версия поля в решении не совпала — перечитать
	CodeInvalidTransition = "pitches.invalid_transition" // 409: решение не к этому статусу поля
	CodeSelfAction        = "pitches.self_action"        // 409: решение о своём поле или предложении (связь U5)
	CodeConfirmMismatch   = "pitches.confirm_mismatch"   // 422: подтверждение слияния не совпало с названием
	CodeMergeInvalid      = "pitches.merge_invalid"      // 422: слить нельзя (то же поле, другой город, статус)
)

// PublicCodes — коды операций pitches публичного контракта (спека §6.4).
var PublicCodes = []string{CodeNotFound, CodeCityNotFound, CodeNotCaptain, CodeTooFarFromCity, CodeDistrictNotFound,
	CodeTooManyPending, CodeNotPending, CodeNotPublished, CodeEditPendingExists, CodeNothingToChange,
	CodeProposalNotFound, CodeProposalClosed, CodePhotoLimit, CodePhotoNotFound}

// AdminCodes — коды операций pitches контракта admin (R10).
var AdminCodes = []string{CodeNotFound, CodeProposalNotFound, CodePhotoNotFound, CodeVersionConflict,
	CodeInvalidTransition, CodeProposalClosed, CodeSelfAction, CodeConfirmMismatch, CodeMergeInvalid,
	CodeDistrictNotFound, CodeTooFarFromCity, CodeNothingToChange}

// Ошибки-значения сценариев (*httpx.Error по кодам выше): корень переводит в них сигнальные ошибки internal/app.
var (
	ErrNotFound = httpx.NewError(http.StatusNotFound, CodeNotFound)
	// ErrCityNotFound — город пути или query списка (404); ErrCityNotFoundBody — город в теле createPitch (422)
	ErrCityNotFound      = httpx.NewError(http.StatusNotFound, CodeCityNotFound)
	ErrCityNotFoundBody  = httpx.NewError(http.StatusUnprocessableEntity, CodeCityNotFound)
	ErrNotCaptain        = httpx.NewError(http.StatusForbidden, CodeNotCaptain)
	ErrTooFarFromCity    = httpx.NewError(http.StatusUnprocessableEntity, CodeTooFarFromCity)
	ErrDistrictNotFound  = httpx.NewError(http.StatusUnprocessableEntity, CodeDistrictNotFound)
	ErrTooManyPending    = httpx.NewError(http.StatusConflict, CodeTooManyPending)
	ErrNotPending        = httpx.NewError(http.StatusConflict, CodeNotPending)
	ErrNotPublished      = httpx.NewError(http.StatusConflict, CodeNotPublished)
	ErrEditPendingExists = httpx.NewError(http.StatusConflict, CodeEditPendingExists)
	ErrNothingToChange   = httpx.NewError(http.StatusUnprocessableEntity, CodeNothingToChange)
	ErrProposalNotFound  = httpx.NewError(http.StatusNotFound, CodeProposalNotFound)
	ErrProposalClosed    = httpx.NewError(http.StatusConflict, CodeProposalClosed)
	ErrPhotoLimit        = httpx.NewError(http.StatusConflict, CodePhotoLimit)
	ErrPhotoNotFound     = httpx.NewError(http.StatusNotFound, CodePhotoNotFound)
	ErrVersionConflict   = httpx.NewError(http.StatusConflict, CodeVersionConflict)
	ErrInvalidTransition = httpx.NewError(http.StatusConflict, CodeInvalidTransition)
	ErrSelfAction        = httpx.NewError(http.StatusConflict, CodeSelfAction)
	ErrConfirmMismatch   = httpx.NewError(http.StatusUnprocessableEntity, CodeConfirmMismatch)
	ErrMergeInvalid      = httpx.NewError(http.StatusUnprocessableEntity, CodeMergeInvalid)
	// ErrRestricted — санкция captain (спека §3.1): общий код identity.restricted (identity.CrossModuleCodes; готовой
	// ошибки-значения у identity нет)
	ErrRestricted = httpx.NewError(http.StatusForbidden, identity.CodeRestricted)
)
