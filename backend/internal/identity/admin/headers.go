package admin

import (
	"wf/backend/internal/platform/emailaddr"
	"wf/backend/internal/platform/pdheader"
)

// Заголовки ПД админки identity (контракт admin §7.1, план I-1 R19): причина доступа X-WF-Access-Reason и почта поиска
// X-WF-Lookup-Email — разбор общего пакета platform/pdheader (план players R2: перенос без изменения поведения).
// Битая кодировка — 400 validation.failed по полю заголовка; значение после декодирования вне правил — 422.

const (
	fieldLookupEmail = "header.X-WF-Lookup-Email"
	maxLookupEmail   = 254 // байт (как emailaddr)
)

// decodeAccessReason — причина доступа к ПД (pdheader.AccessReason): 3–200 символов без крайних пробелов, без
// управляющих и невидимых. Причина уходит только в audit_log.reason (R10), не в логи.
func decodeAccessReason(raw string) (string, error) { return pdheader.AccessReason(raw) }

// decodeLookupEmail — почта поиска в канонической форме emailaddr.Normalize: управляющие и невидимые символы —
// 422 format (Normalize срезал бы крайний перевод строки и принял адрес), длиннее 254 байт — 422 maxLength, не адрес —
// 422 format (такой почты нет ни у одного игрока, а не 404).
func decodeLookupEmail(raw string) (string, error) {
	s, err := pdheader.Lookup(raw, fieldLookupEmail, maxLookupEmail, pdheader.Bytes)
	if err != nil {
		return "", err
	}
	email, ok := emailaddr.Normalize(s)
	if !ok {
		return "", pdheader.Invalid(fieldLookupEmail, "format")
	}
	return email, nil
}
