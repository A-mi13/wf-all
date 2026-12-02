package players_test

import (
	"strings"
	"testing"

	"wf/backend/internal/players"
)

// Значение API_PUBLIC_PROFILE_CONSENT стенда (render.yaml; страж — TestRenderYAMLPlayersEnv в platform/config).
const standConsent = "draft-1|https://example.com/legal/public-profile-consent"

// API_PUBLIC_PROFILE_CONSENT (план R7, спека §11.2): <версия>|<https-ссылка>; пусто — текста нет; иначе — отказ
// старта с именем ключа.
func TestParseConsent(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in   string
		want players.ConsentText
	}{
		{"", players.ConsentText{}},
		{"  ", players.ConsentText{}},
		{standConsent, players.ConsentText{Version: "draft-1", URL: "https://example.com/legal/public-profile-consent"}},
		{"2026-12-01|https://wf.example/legal/consent?v=2", players.ConsentText{Version: "2026-12-01",
			URL: "https://wf.example/legal/consent?v=2"}},
		{strings.Repeat("в", 32) + "|https://wf.example/c", players.ConsentText{Version: strings.Repeat("в", 32),
			URL: "https://wf.example/c"}},
	} {
		got, err := players.ParseConsent(c.in)
		if err != nil || got != c.want {
			t.Errorf("%q: %+v %v, ждали %+v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{
		"draft-1",                                // нет ссылки
		"|https://wf.example/c",                  // пустая версия
		strings.Repeat("v", 33) + "|https://x.y", // версия длиннее 32
		"draft 1|https://wf.example/c",           // пробел в версии
		"draft\x01|https://wf.example/c",         // управляющий символ
		"\xff|https://wf.example/c",              // не UTF-8
		"draft-1|http://wf.example/c",            // не https
		"draft-1|https:///c",                     // без хоста
		"draft-1|https://u:p@wf.example/c",       // учётные данные в ссылке
		"draft-1|/legal/c",                       // относительная
		"draft-1|",                               // пустая ссылка
	} {
		_, err := players.ParseConsent(bad)
		if err == nil || !strings.Contains(err.Error(), "API_PUBLIC_PROFILE_CONSENT") {
			t.Errorf("%q: err = %v — ждали отказ с именем ключа", bad, err)
		}
	}
}

// API_WEB_PUBLIC_ORIGIN (спека §11.2): схема (http/https) и хост с портом, без пути, query, фрагмента и хвостового
// «/»; пусто — share_url всегда null.
func TestParseWebOrigin(t *testing.T) {
	t.Parallel()
	for _, ok := range []string{"", "https://wf.example", "https://wf.example:8443", "http://localhost:3000"} {
		got, err := players.ParseWebOrigin(ok)
		if err != nil || got != ok {
			t.Errorf("%q: %q %v", ok, got, err)
		}
	}
	for _, bad := range []string{
		"https://x/p", "https://wf.example/", "https://wf.example?x=1", "https://wf.example#a", "wf.example",
		"ftp://wf.example", "https://", "https://u@wf.example", " https://wf.example", "https://wf.example/p/",
	} {
		_, err := players.ParseWebOrigin(bad)
		if err == nil || !strings.Contains(err.Error(), "API_WEB_PUBLIC_ORIGIN") {
			t.Errorf("%q: err = %v — ждали отказ с именем ключа", bad, err)
		}
	}
}
