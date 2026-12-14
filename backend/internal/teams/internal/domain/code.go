package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
)

// Код ссылки-приглашения (Р29, спека §3.4): 16 случайных байт (128 бит), base64url без '=' — 22 знака.
const (
	inviteCodeBytes = 16
	inviteCodeLen   = 22
)

var inviteEncoding = base64.RawURLEncoding.Strict()

// NewInviteCode — новый код ссылки из r (в проде — crypto/rand.Reader): 16 байт → base64url без '=' (22 знака).
// Источник отдал меньше 16 байт или ошибку — ошибка.
func NewInviteCode(r io.Reader) (string, error) {
	var b [inviteCodeBytes]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", fmt.Errorf("teams: код ссылки: %w", err)
	}
	return inviteEncoding.EncodeToString(b[:]), nil
}

// InviteCodeHash — SHA-256 строки кода (так ищет team_invite_links.code_hash, 32 байта). false — не каноническая форма
// кода: не 22 знака, знак вне алфавита base64url ('+', '/', '=', пробел, перевод строки) или ненулевые лишние биты
// последнего знака. Неверная форма и «нет такого кода» для клиента одинаковы — 404 teams.invite_invalid.
func InviteCodeHash(code string) ([]byte, bool) {
	// Декодер отвергает знаки вне алфавита; переводы строк он пропускает, но тогда знаков данных меньше 22 и 16 байт
	// не выходит.
	if len(code) != inviteCodeLen {
		return nil, false
	}
	if b, err := inviteEncoding.DecodeString(code); err != nil || len(b) != inviteCodeBytes {
		return nil, false
	}
	sum := sha256.Sum256([]byte(code))
	return sum[:], true
}
