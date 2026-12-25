package auth

import (
	"testing"
	"time"
)

func TestSignAndVerifySignedCookie(t *testing.T) {
	secret := "test-secret-key"
	token := "abc123token"

	signed := signToken(token, secret)
	got, ok := verifySignedCookie(signed, secret)
	if !ok || got != token {
		t.Fatalf("verifySignedCookie() = (%q, %v), want (%q, true)", got, ok, token)
	}

	if _, ok := verifySignedCookie(signed, "wrong-secret"); ok {
		t.Error("expected wrong secret to fail verification")
	}
	if _, ok := verifySignedCookie(signed+"tampered", secret); ok {
		t.Error("expected tampered cookie to fail verification")
	}
	if _, ok := verifySignedCookie("malformed-no-dot", secret); ok {
		t.Error("expected malformed cookie to fail verification")
	}
}

func TestRateLimiter(t *testing.T) {
	rl := NewRateLimiter(3, time.Minute)
	key := "127.0.0.1"

	if rl.IsBlocked(key) {
		t.Fatal("should not be blocked initially")
	}
	rl.RecordFailure(key)
	rl.RecordFailure(key)
	if rl.IsBlocked(key) {
		t.Fatal("should not be blocked before reaching maxFailures")
	}
	rl.RecordFailure(key)
	if !rl.IsBlocked(key) {
		t.Fatal("should be blocked after reaching maxFailures")
	}
	rl.Reset(key)
	if rl.IsBlocked(key) {
		t.Fatal("should not be blocked after Reset")
	}
}
