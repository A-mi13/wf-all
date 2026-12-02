package players

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Ключи окружения api (спека §11.2): config хранит их строками (платформа не импортирует модули), разбор — здесь, его
// зовёт cmd/api до подключения к базе (как API_LEGAL_DOCUMENTS → identity.ParseLegalDocuments).
const (
	EnvConsent   = "API_PUBLIC_PROFILE_CONSENT"
	EnvWebOrigin = "API_WEB_PUBLIC_ORIGIN"
)

// consentVersionMax — предел версии текста согласия (consent_version контракта, CHECK журнала согласий 0029).
const consentVersionMax = 32

// ParseConsent — API_PUBLIC_PROFILE_CONSENT = <версия>|<ссылка> (план R7). Пусто (или одни пробелы) — текста нет:
// ConsentText{}, включить показ всем нельзя (consent_outdated). Версия — 1–32 символа UTF-8 без пробельных и
// управляющих; ссылка — абсолютная https с хостом, без логина (как у документов identity). Иначе — ошибка с именем
// ключа: отказ старта.
func ParseConsent(s string) (ConsentText, error) {
	if strings.TrimSpace(s) == "" {
		return ConsentText{}, nil
	}
	version, link, ok := strings.Cut(s, "|")
	if !ok {
		return ConsentText{}, fmt.Errorf("%s: нужно <версия>|<ссылка>", EnvConsent)
	}
	if !validConsentVersion(version) {
		return ConsentText{}, fmt.Errorf("%s: версия %q — 1–%d символов без пробелов и управляющих", EnvConsent,
			version, consentVersionMax)
	}
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return ConsentText{}, fmt.Errorf("%s: ссылка %q не https с хостом", EnvConsent, link)
	}
	return ConsentText{Version: version, URL: link}, nil
}

func validConsentVersion(v string) bool {
	if v == "" || !utf8.ValidString(v) || utf8.RuneCountInString(v) > consentVersionMax {
		return false
	}
	return !strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

// errOrigin — значение API_WEB_PUBLIC_ORIGIN не origin.
var errOrigin = errors.New("нужно <схема>://<хост>[:порт] без пути, запроса, фрагмента и «/» в конце")

// ParseWebOrigin — API_WEB_PUBLIC_ORIGIN: origin веба для share_url (схема http или https, хост, порт); пусто —
// share_url всегда null. Путь (и «/» в конце), запрос, фрагмент, логин — ошибка с именем ключа: отказ старта.
// Возвращает значение как есть.
func ParseWebOrigin(s string) (string, error) {
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.Opaque != "" ||
		u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(s, "#") {
		return "", fmt.Errorf("%s: %q — %w", EnvWebOrigin, s, errOrigin)
	}
	return s, nil
}
