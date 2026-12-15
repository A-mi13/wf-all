package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestRunFailsWithoutConfig(t *testing.T) {
	t.Parallel()
	err := run(context.Background(), nil, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "API_") {
		t.Fatalf("err = %v", err)
	}
}

// Висячая запятая в списке сетей даёт пустой элемент — отказ старта до подключения к базе
// (адрес базы недостижим: иначе ошибка была бы о подключении).
func TestRunRejectsEmptyNetElement(t *testing.T) {
	t.Parallel()
	env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
		"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed, "API_TRUSTED_PROXIES=10.0.0.0/8,"}
	env = append(env, identityEnv...)
	err := run(context.Background(), env, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "TrustedProxies") {
		t.Fatalf("err = %v", err)
	}
}

// Заголовок CDN без прокси хостинга — отказ старта до подключения к базе: API_CLIENT_IP_HEADER
// доходит до peer.Config.
func TestRunRejectsClientIPHeaderWithoutProxies(t *testing.T) {
	t.Parallel()
	env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
		"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed, "API_CLIENT_IP_HEADER=CF-Connecting-IP"}
	env = append(env, identityEnv...)
	err := run(context.Background(), env, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "CF-Connecting-IP") {
		t.Fatalf("err = %v", err)
	}
}

// Битые сиды JWT — отказ старта до подключения к базе.
func TestRunRejectsBadJWTSeeds(t *testing.T) {
	t.Parallel()
	env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
		"API_JWT_SEEDS=short", "API_HUMANCHECK_KEYS=" + testSeed}
	env = append(env, identityEnv...)
	if err := run(context.Background(), env, io.Discard); err == nil || !strings.Contains(err.Error(), "token:") {
		t.Fatalf("err = %v", err)
	}
}

// identityEnv — обязательные ключи identity (план I-2, Task 4) и кольцо кодов ссылок teams (план teams 1, Task 9): без
// них run падает на конфиге раньше проверяемого.
var identityEnv = []string{"API_IDENTITY_SECRET_KEYS=" + testSeed, "API_IDENTITY_DEVICE_KEYS=" + testSeed,
	"API_IDENTITY_TOTP_ISSUER=WF test", "API_LEGAL_DOCUMENTS=terms=0.1.0|https://example.com/terms,privacy=0.1.0|https://example.com/privacy",
	"API_TEAMS_INVITE_KEYS=" + testSeed}

// testSeed — валидный сид: 32 нулевых байта в base64 (только для тестов).
const testSeed = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="

// Битые ключи PoW (не base64 или короче 32 байт) — отказ старта до подключения к базе.
func TestRunRejectsBadHumancheckKeys(t *testing.T) {
	t.Parallel()
	for _, k := range []string{"не-base64", "c2hvcnQ="} {
		env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
			"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + k}
		env = append(env, identityEnv...)
		if err := run(context.Background(), env, io.Discard); err == nil || !strings.Contains(err.Error(), "humancheck") {
			t.Errorf("%q: err = %v", k, err)
		}
	}
}

// identityEnvWith — identityEnv с заменой одного ключа.
func identityEnvWith(key, value string) []string {
	out := make([]string, 0, len(identityEnv))
	for _, kv := range identityEnv {
		if strings.HasPrefix(kv, key+"=") {
			kv = key + "=" + value
		}
		out = append(out, kv)
	}
	return out
}

// Битое кольцо identity (не base64; пустые элементы списка) — отказ старта до подключения к базе (план I-2, Task 8).
func TestRunRejectsBadIdentityRings(t *testing.T) {
	t.Parallel()
	for _, key := range []string{"API_IDENTITY_SECRET_KEYS", "API_IDENTITY_DEVICE_KEYS"} {
		for _, v := range []string{"abc", ","} {
			env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
				"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed}
			env = append(env, identityEnvWith(key, v)...)
			if err := run(context.Background(), env, io.Discard); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("%s=%q: err = %v", key, v, err)
			}
		}
	}
}

// Негодный API_LEGAL_DOCUMENTS — отказ старта до подключения к базе.
func TestRunRejectsBadLegalDocuments(t *testing.T) {
	t.Parallel()
	env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
		"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed}
	env = append(env, identityEnvWith("API_LEGAL_DOCUMENTS", "terms=1.0.0|http://example.com/terms")...)
	if err := run(context.Background(), env, io.Discard); err == nil || !strings.Contains(err.Error(), "API_LEGAL_DOCUMENTS") {
		t.Fatalf("err = %v", err)
	}
}

// Негодные ключи players (API_PUBLIC_PROFILE_CONSENT, API_WEB_PUBLIC_ORIGIN) — отказ старта до подключения к базе с
// именем ключа (спека players §11.2, план R7).
func TestRunRejectsBadPlayersConfig(t *testing.T) {
	t.Parallel()
	for key, v := range map[string]string{
		"API_PUBLIC_PROFILE_CONSENT": "draft-1|http://example.com/consent",
		"API_WEB_PUBLIC_ORIGIN":      "https://x/p",
	} {
		env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
			"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed, key + "=" + v}
		env = append(env, identityEnv...)
		if err := run(context.Background(), env, io.Discard); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("%s=%q: err = %v", key, v, err)
		}
	}
}

// Негодные ключи teams (спека teams §11.1a, R6, R18) — отказ старта до подключения к базе с именем ключа: кольцо кодов
// ссылок не base64 или из пустых элементов (teams.New без годного кольца паникует — до него не доходит), текст согласия
// капитана не «<версия>|<https-ссылка>».
func TestRunRejectsBadTeamsConfig(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ key, value string }{
		{"API_TEAMS_INVITE_KEYS", "abc"},
		{"API_TEAMS_INVITE_KEYS", ","},
		{"API_TEAMS_CAPTAIN_CONSENT", "draft-1|http://example.com/captain"},
		{"API_TEAMS_CAPTAIN_CONSENT", "draft-1"},
	} {
		env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
			"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed}
		env = append(env, identityEnvWith(c.key, c.value)...)
		if c.key != "API_TEAMS_INVITE_KEYS" {
			env = append(env, c.key+"="+c.value)
		}
		if err := run(context.Background(), env, io.Discard); err == nil || !strings.Contains(err.Error(), c.key) {
			t.Errorf("%s=%q: err = %v", c.key, c.value, err)
		}
	}
}

// Файла базы города по IP нет — отказ старта до подключения к базе.
func TestRunRejectsMissingIPGeoDB(t *testing.T) {
	t.Parallel()
	env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
		"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed, "API_IPGEO_DB=nope/missing.mmdb"}
	env = append(env, identityEnv...)
	if err := run(context.Background(), env, io.Discard); err == nil || !strings.Contains(err.Error(), "ipgeo") {
		t.Fatalf("err = %v", err)
	}
}

// Битый API_WELLKNOWN_ANDROID (отпечаток не SHA-256) — ошибка старта до подключения к базе, не паника.
func TestRunRejectsBadWellKnownAndroid(t *testing.T) {
	t.Parallel()
	env := []string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
		"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed, "API_WELLKNOWN_ANDROID=app.wf=AA:BB"}
	env = append(env, identityEnv...)
	if err := run(context.Background(), env, io.Discard); err == nil || !strings.Contains(err.Error(), "API_WELLKNOWN_ANDROID") {
		t.Fatalf("err = %v", err)
	}
}

// R15, спека media §6.3: в прод-образе (WF_BUILD_KIND=prod) API_BLOB_BACKEND=fs не стартует — отказ до базы с именем
// ключа; без признака те же ключи принимаются (ошибка — уже о базе). Без API_BLOB_BACKEND — отказ с именем ключа.
func TestRunRejectsFSInProdImage(t *testing.T) {
	t.Parallel()
	fsEnv := append([]string{"API_HTTP_ADDR=127.0.0.1:0", "API_DATABASE_URL=postgres://a@127.0.0.1:1/wf?connect_timeout=1",
		"API_JWT_SEEDS=" + testSeed, "API_HUMANCHECK_KEYS=" + testSeed, "API_BLOB_BACKEND=fs",
		"API_BLOB_FS_ROOT=" + t.TempDir(), "API_BLOB_FS_BASE_URL=http://127.0.0.1:8080", "API_BLOB_DEV_SIGN_KEY=" + testSeed},
		identityEnv...)
	err := run(context.Background(), append([]string{"WF_BUILD_KIND=prod"}, fsEnv...), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "API_BLOB_BACKEND=fs") {
		t.Fatalf("fs в прод-образе: err = %v", err)
	}
	err = run(context.Background(), without(fsEnv, "API_BLOB_BACKEND"), io.Discard)
	if err == nil || !strings.Contains(err.Error(), "API_BLOB_BACKEND") {
		t.Fatalf("без API_BLOB_BACKEND: err = %v", err)
	}
	err = run(context.Background(), fsEnv, io.Discard)
	if err == nil || strings.Contains(err.Error(), "BLOB") || !strings.Contains(err.Error(), "127.0.0.1") {
		t.Fatalf("fs вне прод-образа: err = %v, ждали ошибку подключения к базе", err)
	}
}
