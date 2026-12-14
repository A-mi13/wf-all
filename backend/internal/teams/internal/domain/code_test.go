package domain

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"regexp"
	"strings"
	"testing"
)

var codeForm = regexp.MustCompile(`^[A-Za-z0-9_-]{22}$`)

type failReader struct{}

func (failReader) Read([]byte) (int, error) { return 0, errors.New("нет энтропии") }

func TestInviteCode(t *testing.T) {
	a, err := NewInviteCode(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b, err := NewInviteCode(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if !codeForm.MatchString(a) || !codeForm.MatchString(b) {
		t.Fatalf("коды %q, %q — не 22 знака base64url", a, b)
	}
	if a == b {
		t.Fatalf("два кода совпали: %q", a)
	}
	// 16 байт 0x00…0x0f — base64url без '='
	seq := make([]byte, 16)
	for i := range seq {
		seq[i] = byte(i)
	}
	if got, err := NewInviteCode(bytes.NewReader(seq)); err != nil || got != "AAECAwQFBgcICQoLDA0ODw" {
		t.Fatalf("NewInviteCode(0..15) = %q, %v", got, err)
	}
	if _, err := NewInviteCode(bytes.NewReader(seq[:10])); err == nil {
		t.Fatal("NewInviteCode из 10 байт — без ошибки")
	}
	if _, err := NewInviteCode(failReader{}); err == nil {
		t.Fatal("NewInviteCode при ошибке источника — без ошибки")
	}

	h, ok := InviteCodeHash(a)
	sum := sha256.Sum256([]byte(a))
	if !ok || len(h) != 32 || !bytes.Equal(h, sum[:]) {
		t.Fatalf("InviteCodeHash(%q) = %x, %v; want sha256 строки кода", a, h, ok)
	}

	good := "AAECAwQFBgcICQoLDA0ODw"
	bad := []string{
		"",
		good[:21],
		good + "A",
		"+" + good[1:],
		"/" + good[1:],
		good[:21] + "=",
		good[:10] + "\n" + good[11:],
		good[:10] + " " + good[11:],
		good[:21] + "x", // лишние биты в последнем знаке — не каноническая форма 16 байт
		strings.Repeat("я", 11),
	}
	for _, c := range bad {
		if h, ok := InviteCodeHash(c); ok || h != nil {
			t.Errorf("InviteCodeHash(%q) = %x, %v; want nil, false", c, h, ok)
		}
	}
}
