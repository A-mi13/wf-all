package teams

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// EnvConsent — ключ окружения api с текстом согласия на показ ника капитана (R6): config хранит его строкой
// (платформа не импортирует модули), разбор — здесь, его зовёт cmd/api до подключения к базе (Task 9).
const EnvConsent = "API_TEAMS_CAPTAIN_CONSENT"

// consentVersionMax — предел версии текста (TeamCaptainVisibility.text_version, CHECK team_captain_consents 0032).
const consentVersionMax = 64

// ParseConsent — API_TEAMS_CAPTAIN_CONSENT = <версия>|<ссылка> (R6, как players.ParseConsent). Пусто (или одни
// пробелы) — текста нет: ConsentText{}, все капитаны скрыты, выбор не спрашивается. Версия — 1–64 символа UTF-8 без
// пробельных и управляющих; ссылка — абсолютная https с хостом, без логина. Иначе — ошибка с именем ключа: отказ
// старта.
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
