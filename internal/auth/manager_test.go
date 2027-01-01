package auth

import (
	"errors"
	"testing"
	"time"

	"desktap/internal/config"
)

func TestPINFlowAndSingleUse(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	cfg := config.Default()
	mgr := NewManager(cfg, Callbacks{})
	mgr.SetClock(func() time.Time { return now })

	ch, err := mgr.RequestPIN("192.168.1.50", "iPhone")
	if err != nil {
		t.Fatalf("RequestPIN failed: %v", err)
	}
	if len(ch.PIN) != 6 {
		t.Fatalf("expected 6-digit PIN, got %q", ch.PIN)
	}

	// Wrong PIN fails and decrements attempts
	if _, err := mgr.VerifyPIN("192.168.1.50", ch.ID, "000000"); err == nil && ch.PIN != "000000" {
		t.Fatalf("expected wrong PIN to fail")
	}

	// Correct PIN succeeds and burns challenge
	sess, err := mgr.VerifyPIN("192.168.1.50", ch.ID, ch.PIN)
	if err != nil {
		t.Fatalf("VerifyPIN failed: %v", err)
	}
	if sess.Token == "" {
		t.Fatalf("expected non-empty session token")
	}

	// Reusing the same challenge/PIN must fail
	if _, err := mgr.VerifyPIN("192.168.1.50", ch.ID, ch.PIN); !errors.Is(err, ErrNoPendingPIN) {
		t.Fatalf("expected ErrNoPendingPIN on reuse, got %v", err)
	}

	// Validating token succeeds for same IP, fails for different IP
	if _, ok := mgr.ValidateToken(sess.Token, "192.168.1.50"); !ok {
		t.Fatalf("expected ValidateToken to succeed for matching IP")
	}
	if _, ok := mgr.ValidateToken(sess.Token, "192.168.1.99"); ok {
		t.Fatalf("expected ValidateToken to reject mismatched IP")
	}
}

func TestPINExpiryAndIdleTimeout(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	cfg := config.Default()
	cfg.PinTTLSeconds = 60
	cfg.IdleTimeoutMinutes = 10

	mgr := NewManager(cfg, Callbacks{})
	mgr.SetClock(func() time.Time { return now })

	ch, err := mgr.RequestPIN("192.168.1.10", "Pixel")
	if err != nil {
		t.Fatalf("RequestPIN failed: %v", err)
	}
	now = now.Add(61 * time.Second)
	if _, err := mgr.VerifyPIN("192.168.1.10", ch.ID, ch.PIN); !errors.Is(err, ErrPINExpired) {
		t.Fatalf("expected ErrPINExpired, got %v", err)
	}

	// New PIN & verify, then advance past idle timeout
	ch2, err := mgr.RequestPIN("192.168.1.10", "Pixel")
	if err != nil {
		t.Fatalf("RequestPIN 2 failed: %v", err)
	}
	sess, err := mgr.VerifyPIN("192.168.1.10", ch2.ID, ch2.PIN)
	if err != nil {
		t.Fatalf("VerifyPIN 2 failed: %v", err)
	}
	now = now.Add(11 * time.Minute)
	if _, ok := mgr.ValidateToken(sess.Token, "192.168.1.10"); ok {
		t.Fatalf("expected idle session to expire")
	}
}

func TestBruteForceLockoutAndBusyChallenge(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	cfg := config.Default()
	cfg.MaxPinAttempts = 3
	cfg.MaxIPFailures = 5
	cfg.LockoutMinutes = 5

	mgr := NewManager(cfg, Callbacks{})
	mgr.SetClock(func() time.Time { return now })

	ch, err := mgr.RequestPIN("192.168.1.20", "Phone A")
	if err != nil {
		t.Fatalf("RequestPIN failed: %v", err)
	}

	// Different device cannot spam popups while challenge is pending
	if _, err := mgr.RequestPIN("192.168.1.21", "Phone B"); !errors.Is(err, ErrChallengeBusy) {
		t.Fatalf("expected ErrChallengeBusy, got %v", err)
	}

	wrong := "999999"
	if ch.PIN == wrong {
		wrong = "111111"
	}
	// 3 wrong attempts destroy challenge
	for i := 0; i < 3; i++ {
		if _, err := mgr.VerifyPIN("192.168.1.20", ch.ID, wrong); !errors.Is(err, ErrInvalidPIN) {
			t.Fatalf("attempt %d: expected ErrInvalidPIN, got %v", i+1, err)
		}
	}
	if mgr.Pending() != nil {
		t.Fatalf("expected pending challenge cleared after 3 attempts")
	}

	// Request a second PIN after cooldown and fail 2 more times -> triggers 5-failure IP lockout
	now = now.Add(3 * time.Second)
	ch2, err := mgr.RequestPIN("192.168.1.20", "Phone A")
	if err != nil {
		t.Fatalf("RequestPIN 2 failed: %v", err)
	}
	wrong2 := "888888"
	if ch2.PIN == wrong2 {
		wrong2 = "222222"
	}
	_, err = mgr.VerifyPIN("192.168.1.20", ch2.ID, wrong2)
	if !errors.Is(err, ErrInvalidPIN) {
		t.Fatalf("4th failure: expected ErrInvalidPIN, got %v", err)
	}
	_, err = mgr.VerifyPIN("192.168.1.20", ch2.ID, wrong2)
	if !errors.Is(err, ErrLockedOut) {
		t.Fatalf("5th failure: expected ErrLockedOut, got %v", err)
	}

	// Locked-out IP cannot request a new PIN until lockout expires
	if _, err := mgr.RequestPIN("192.168.1.20", "Phone A"); !errors.Is(err, ErrLockedOut) {
		t.Fatalf("expected ErrLockedOut on request, got %v", err)
	}
}

func TestDenyAndDisconnect(t *testing.T) {
	mgr := NewManager(config.Default(), Callbacks{})
	ch, err := mgr.RequestPIN("127.0.0.1", "Test")
	if err != nil {
		t.Fatalf("RequestPIN failed: %v", err)
	}
	mgr.DenyPending()
	if _, err := mgr.VerifyPIN("127.0.0.1", ch.ID, ch.PIN); !errors.Is(err, ErrNoPendingPIN) {
		t.Fatalf("expected ErrNoPendingPIN after DenyPending, got %v", err)
	}
}
