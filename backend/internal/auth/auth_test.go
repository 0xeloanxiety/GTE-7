package auth

import (
	"errors"
	"testing"
	"time"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if hash == "correct-horse-battery" {
		t.Fatal("password hash must not equal plaintext password")
	}

	if err := VerifyPassword(hash, "correct-horse-battery"); err != nil {
		t.Fatalf("expected valid password to pass, got: %v", err)
	}
	if err := VerifyPassword(hash, "wrong-password"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got: %v", err)
	}
}

func TestAccountAndGuestTokensSeparationAndExpiry(t *testing.T) {
	svc, err := NewService("account-secret-123", "guest-secret-456", time.Hour)
	if err != nil {
		t.Fatalf("NewService failed: %v", err)
	}

	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	svc.nowFn = func() time.Time { return now }

	acctTok, err := svc.SignAccountToken("acc-1", "Alice")
	if err != nil {
		t.Fatalf("SignAccountToken failed: %v", err)
	}
	guestTok, err := svc.SignGuestToken("guest-1", "k7m4xp", "GuestBob")
	if err != nil {
		t.Fatalf("SignGuestToken failed: %v", err)
	}

	acctClaims, err := svc.VerifyAccountToken(acctTok)
	if err != nil || acctClaims.AccountID != "acc-1" || acctClaims.Username != "Alice" {
		t.Fatalf("unexpected account claims: %+v err=%v", acctClaims, err)
	}
	guestClaims, err := svc.VerifyGuestToken(guestTok)
	if err != nil || guestClaims.GuestID != "guest-1" || guestClaims.RoomCode != "K7M4XP" || guestClaims.DisplayName != "GuestBob" {
		t.Fatalf("unexpected guest claims: %+v err=%v", guestClaims, err)
	}

	// Cross-type tokens must fail even if both secrets match.
	if _, err := svc.VerifyAccountToken(guestTok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected guest token rejected as account token, got: %v", err)
	}
	if _, err := svc.VerifyGuestToken(acctTok); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected account token rejected as guest token, got: %v", err)
	}

	sameSecretSvc, err := NewService("shared-secret", "shared-secret", time.Hour)
	if err != nil {
		t.Fatalf("NewService same secret failed: %v", err)
	}
	sameSecretSvc.nowFn = func() time.Time { return now }
	sharedGuest, err := sameSecretSvc.SignGuestToken("g-2", "ABCDEF", "Temp")
	if err != nil {
		t.Fatalf("SignGuestToken shared secret failed: %v", err)
	}
	if _, err := sameSecretSvc.VerifyAccountToken(sharedGuest); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expected typ claim guard to block cross-use with shared secret, got: %v", err)
	}

	// Expiry check.
	svc.nowFn = func() time.Time { return now.Add(2 * time.Hour) }
	if _, err := svc.VerifyAccountToken(acctTok); !errors.Is(err, ErrExpiredToken) {
		t.Fatalf("expected ErrExpiredToken, got: %v", err)
	}

	id, err := NewID()
	if err != nil || len(id) != 36 {
		t.Fatalf("expected 36-char UUID v4, got %q err=%v", id, err)
	}
}
