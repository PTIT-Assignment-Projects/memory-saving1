package auth

import (
	"strings"
	"testing"
)

func TestHashAndVerifyPassword(t *testing.T) {
	encoded, err := HashPassword("s3cret-passphrase")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$") {
		t.Fatalf("unexpected hash prefix: %q", encoded)
	}
	ok, err := VerifyPassword(encoded, "s3cret-passphrase")
	if err != nil || !ok {
		t.Fatalf("VerifyPassword correct = %v, %v", ok, err)
	}
	ok, err = VerifyPassword(encoded, "wrong-passphrase")
	if err != nil {
		t.Fatalf("VerifyPassword wrong: %v", err)
	}
	if ok {
		t.Fatal("VerifyPassword accepted wrong password")
	}
}

func TestHashPasswordRejectsShort(t *testing.T) {
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("expected error for short password")
	}
}

func TestVerifyPasswordMalformed(t *testing.T) {
	for _, in := range []string{"", "plain", "$argon2id$v=19$m=1,t=1,p=1$bad$bad", "$bcrypt$..."} {
		if ok, err := VerifyPassword(in, "whatever"); ok || err == nil {
			t.Fatalf("VerifyPassword(%q) = %v, %v; want false + error", in, ok, err)
		}
	}
}

func TestNewSessionToken(t *testing.T) {
	token, hash := NewSessionToken()
	if len(token) < 40 {
		t.Fatalf("token too short: %d", len(token))
	}
	if hash != HashToken(token) {
		t.Fatal("hash does not match token")
	}
	if len(hash) != 64 {
		t.Fatalf("hash length = %d, want 64", len(hash))
	}
	token2, _ := NewSessionToken()
	if token == token2 {
		t.Fatal("tokens must be unique")
	}
}
