package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"desktap/internal/config"
)

var (
	ErrLockedOut        = errors.New("too many failed attempts; temporarily locked out")
	ErrChallengeBusy    = errors.New("another device is currently requesting pairing on the PC")
	ErrCooldown         = errors.New("please wait a moment before requesting another PIN")
	ErrNoPendingPIN     = errors.New("no active PIN request; please request a new PIN")
	ErrPINExpired       = errors.New("PIN has expired; please request a new PIN")
	ErrInvalidPIN       = errors.New("incorrect PIN")
	ErrChallengeInvalid = errors.New("PIN challenge mismatch; please request a new PIN")
)

// PINError carries structured metadata for HTTP API error responses.
type PINError struct {
	Err               error
	RemainingAttempts int
	RetryAfterSeconds int
}

func (e *PINError) Error() string { return e.Err.Error() }
func (e *PINError) Unwrap() error { return e.Err }

// PendingChallenge represents an active one-time 6-digit PIN awaiting verification.
type PendingChallenge struct {
	ID          string
	PIN         string
	ClientIP    string
	DeviceName  string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	Attempts    int
	MaxAttempts int
}

// Session represents an authenticated controller session.
type Session struct {
	Token      string
	ClientIP   string
	DeviceName string
	CreatedAt  time.Time
	LastActive time.Time
}

// Callbacks receives lifecycle notifications for native UI and WebSocket cleanup.
type Callbacks struct {
	OnPINRequested   func(ch PendingChallenge)
	OnPINClosed      func(reason string)
	OnSessionChanged func(active *Session)
	OnPauseChanged   func(paused bool)
}

// Manager handles dynamic PIN challenges, rate limits, IP lockouts, and active sessions.
type Manager struct {
	mu           sync.Mutex
	cfg          config.Config
	cb           Callbacks
	now          func() time.Time
	pending      *PendingChallenge
	active       *Session
	paused       bool
	failuresByIP map[string][]time.Time
	lockoutByIP  map[string]time.Time
	lastReqByIP  map[string]time.Time
}

// NewManager creates a new auth Manager using cfg and callbacks.
func NewManager(cfg config.Config, cb Callbacks) *Manager {
	return &Manager{
		cfg:          cfg,
		cb:           cb,
		now:          time.Now,
		failuresByIP: make(map[string][]time.Time),
		lockoutByIP:  make(map[string]time.Time),
		lastReqByIP:  make(map[string]time.Time),
	}
}

// SetClock overrides the time source (used in unit tests).
func (m *Manager) SetClock(fn func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.now = fn
}

// RequestPIN generates a fresh one-time 6-digit PIN and notifies the PC UI to display it.
func (m *Manager) RequestPIN(clientIP, deviceName string) (PendingChallenge, error) {
	m.mu.Lock()
	now := m.now()

	if until, ok := m.lockoutByIP[clientIP]; ok {
		if now.Before(until) {
			secs := int(until.Sub(now).Seconds()) + 1
			m.mu.Unlock()
			return PendingChallenge{}, &PINError{Err: ErrLockedOut, RetryAfterSeconds: secs}
		}
		delete(m.lockoutByIP, clientIP)
	}

	// Expire stale pending challenge if needed
	if m.pending != nil && !now.Before(m.pending.ExpiresAt) {
		m.pending = nil
	}

	// Prevent popup spam from a different device while one is already on-screen
	if m.pending != nil && m.pending.ClientIP != clientIP {
		secs := int(m.pending.ExpiresAt.Sub(now).Seconds()) + 1
		m.mu.Unlock()
		return PendingChallenge{}, &PINError{Err: ErrChallengeBusy, RetryAfterSeconds: secs}
	}

	// Short 2-second cooldown for the same IP re-requesting a PIN
	if last, ok := m.lastReqByIP[clientIP]; ok && now.Sub(last) < 2*time.Second {
		m.mu.Unlock()
		return PendingChallenge{}, &PINError{Err: ErrCooldown, RetryAfterSeconds: 2}
	}

	pin, err := generateNumericPIN(6)
	if err != nil {
		m.mu.Unlock()
		return PendingChallenge{}, err
	}
	id, err := randomHex(16)
	if err != nil {
		m.mu.Unlock()
		return PendingChallenge{}, err
	}

	cleanDevice := sanitizeDeviceName(deviceName)
	ch := PendingChallenge{
		ID:          id,
		PIN:         pin,
		ClientIP:    clientIP,
		DeviceName:  cleanDevice,
		CreatedAt:   now,
		ExpiresAt:   now.Add(time.Duration(m.cfg.PinTTLSeconds) * time.Second),
		Attempts:    0,
		MaxAttempts: m.cfg.MaxPinAttempts,
	}
	m.pending = &ch
	m.lastReqByIP[clientIP] = now
	onReq := m.cb.OnPINRequested
	m.mu.Unlock()

	if onReq != nil {
		go onReq(ch)
	}
	return ch, nil
}

// VerifyPIN validates a submitted PIN against the active challenge and issues a session token.
func (m *Manager) VerifyPIN(clientIP, challengeID, rawPIN string) (Session, error) {
	m.mu.Lock()
	now := m.now()

	if until, ok := m.lockoutByIP[clientIP]; ok {
		if now.Before(until) {
			secs := int(until.Sub(now).Seconds()) + 1
			m.mu.Unlock()
			return Session{}, &PINError{Err: ErrLockedOut, RetryAfterSeconds: secs}
		}
		delete(m.lockoutByIP, clientIP)
	}

	if m.pending == nil {
		m.mu.Unlock()
		return Session{}, &PINError{Err: ErrNoPendingPIN}
	}

	if !now.Before(m.pending.ExpiresAt) {
		m.pending = nil
		onClosed := m.cb.OnPINClosed
		m.mu.Unlock()
		if onClosed != nil {
			go onClosed("expired")
		}
		return Session{}, &PINError{Err: ErrPINExpired}
	}

	if m.pending.ID != challengeID || m.pending.ClientIP != clientIP {
		m.mu.Unlock()
		return Session{}, &PINError{Err: ErrChallengeInvalid}
	}

	pin := strings.ReplaceAll(strings.TrimSpace(rawPIN), " ", "")
	matched := len(pin) == len(m.pending.PIN) &&
		subtle.ConstantTimeCompare([]byte(pin), []byte(m.pending.PIN)) == 1

	if !matched {
		m.pending.Attempts++
		remaining := m.pending.MaxAttempts - m.pending.Attempts
		lockedSecs := m.recordFailureLocked(clientIP, now)
		var closeReason string
		if remaining <= 0 || lockedSecs > 0 {
			m.pending = nil
			closeReason = "max_attempts"
		}
		onClosed := m.cb.OnPINClosed
		m.mu.Unlock()

		if closeReason != "" && onClosed != nil {
			go onClosed(closeReason)
		}
		if lockedSecs > 0 {
			return Session{}, &PINError{Err: ErrLockedOut, RetryAfterSeconds: lockedSecs}
		}
		return Session{}, &PINError{Err: ErrInvalidPIN, RemainingAttempts: max(0, remaining)}
	}

	// Success: burn challenge immediately and create session
	deviceName := m.pending.DeviceName
	m.pending = nil
	delete(m.failuresByIP, clientIP)

	token, err := randomHex(32)
	if err != nil {
		m.mu.Unlock()
		return Session{}, err
	}
	sess := Session{
		Token:      token,
		ClientIP:   clientIP,
		DeviceName: deviceName,
		CreatedAt:  now,
		LastActive: now,
	}
	m.active = &sess

	onClosed := m.cb.OnPINClosed
	onChanged := m.cb.OnSessionChanged
	sessCopy := sess
	m.mu.Unlock()

	if onClosed != nil {
		go onClosed("approved")
	}
	if onChanged != nil {
		go onChanged(&sessCopy)
	}
	return sess, nil
}

func (m *Manager) recordFailureLocked(clientIP string, now time.Time) int {
	window := time.Duration(m.cfg.LockoutMinutes) * time.Minute
	cutoff := now.Add(-window)
	prev := m.failuresByIP[clientIP]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now)
	m.failuresByIP[clientIP] = kept
	if len(kept) >= m.cfg.MaxIPFailures {
		until := now.Add(window)
		m.lockoutByIP[clientIP] = until
		delete(m.failuresByIP, clientIP)
		return int(window.Seconds())
	}
	return 0
}

// ValidateToken verifies that token matches the current active session from clientIP.
func (m *Manager) ValidateToken(token, clientIP string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil || token == "" {
		return nil, false
	}
	now := m.now()
	idleLimit := time.Duration(m.cfg.IdleTimeoutMinutes) * time.Minute
	if now.Sub(m.active.LastActive) > idleLimit {
		m.active = nil
		if m.cb.OnSessionChanged != nil {
			go m.cb.OnSessionChanged(nil)
		}
		return nil, false
	}
	if m.active.ClientIP != clientIP {
		return nil, false
	}
	if subtle.ConstantTimeCompare([]byte(token), []byte(m.active.Token)) != 1 {
		return nil, false
	}
	m.active.LastActive = now
	cp := *m.active
	return &cp, true
}

// TouchActivity refreshes the session's LastActive timestamp if still active.
func (m *Manager) TouchActivity(token string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil || subtle.ConstantTimeCompare([]byte(token), []byte(m.active.Token)) != 1 {
		return false
	}
	now := m.now()
	if now.Sub(m.active.LastActive) > time.Duration(m.cfg.IdleTimeoutMinutes)*time.Minute {
		m.active = nil
		if m.cb.OnSessionChanged != nil {
			go m.cb.OnSessionChanged(nil)
		}
		return false
	}
	m.active.LastActive = now
	return true
}

// DenyPending immediately cancels any pending PIN challenge (e.g. PC user clicked Deny).
func (m *Manager) DenyPending() {
	m.mu.Lock()
	had := m.pending != nil
	m.pending = nil
	onClosed := m.cb.OnPINClosed
	m.mu.Unlock()
	if had && onClosed != nil {
		go onClosed("denied")
	}
}

// DisconnectAll revokes the active session immediately.
func (m *Manager) DisconnectAll() {
	m.mu.Lock()
	had := m.active != nil
	m.active = nil
	onChanged := m.cb.OnSessionChanged
	m.mu.Unlock()
	if had && onChanged != nil {
		go onChanged(nil)
	}
}

// Logout revokes the active session if token matches.
func (m *Manager) Logout(token string) bool {
	m.mu.Lock()
	if m.active == nil || subtle.ConstantTimeCompare([]byte(token), []byte(m.active.Token)) != 1 {
		m.mu.Unlock()
		return false
	}
	m.active = nil
	onChanged := m.cb.OnSessionChanged
	m.mu.Unlock()
	if onChanged != nil {
		go onChanged(nil)
	}
	return true
}

// SetPaused toggles whether remote input injection is temporarily paused.
func (m *Manager) SetPaused(paused bool) {
	m.mu.Lock()
	changed := m.paused != paused
	m.paused = paused
	onPause := m.cb.OnPauseChanged
	m.mu.Unlock()
	if changed && onPause != nil {
		go onPause(paused)
	}
}

// IsPaused returns true if remote input is currently paused from the PC tray.
func (m *Manager) IsPaused() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.paused
}

// ActiveSession returns a snapshot of the active session or nil.
func (m *Manager) ActiveSession() *Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active == nil {
		return nil
	}
	cp := *m.active
	return &cp
}

// Pending returns a snapshot of the pending PIN challenge or nil.
func (m *Manager) Pending() *PendingChallenge {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pending == nil {
		return nil
	}
	cp := *m.pending
	return &cp
}

// TickExpiration checks and expires any overdue pending PIN or idle session.
func (m *Manager) TickExpiration() {
	m.mu.Lock()
	now := m.now()
	var pinExpired bool
	var sessExpired bool
	if m.pending != nil && !now.Before(m.pending.ExpiresAt) {
		m.pending = nil
		pinExpired = true
	}
	if m.active != nil && now.Sub(m.active.LastActive) > time.Duration(m.cfg.IdleTimeoutMinutes)*time.Minute {
		m.active = nil
		sessExpired = true
	}
	onClosed := m.cb.OnPINClosed
	onChanged := m.cb.OnSessionChanged
	m.mu.Unlock()

	if pinExpired && onClosed != nil {
		go onClosed("expired")
	}
	if sessExpired && onChanged != nil {
		go onChanged(nil)
	}
}

// StartReaper periodically checks for expired PINs and idle sessions until stop closes.
func (m *Manager) StartReaper(stop <-chan struct{}) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			m.TickExpiration()
		}
	}
}

func generateNumericPIN(digits int) (string, error) {
	maxVal := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	n, err := rand.Int(rand.Reader, maxVal)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%0*d", digits, n.Int64()), nil
}

func randomHex(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func sanitizeDeviceName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "Phone Browser"
	}
	if len(s) > 48 {
		s = s[:48]
	}
	// Strip control chars
	var b strings.Builder
	for _, r := range s {
		if r >= 32 && r != 127 {
			b.WriteRune(r)
		}
	}
	res := strings.TrimSpace(b.String())
	if res == "" {
		return "Phone Browser"
	}
	return res
}
