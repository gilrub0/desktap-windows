package server

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"desktap/internal/auth"
	"desktap/internal/config"
	"desktap/internal/input"
	"desktap/internal/netinfo"
)

const AppVersion = "1.0.0"

// Server exposes DeskTap's embedded PWA, pairing REST endpoints, and input WebSocket.
type Server struct {
	cfg      config.Config
	authMgr  *auth.Manager
	ctrl     input.Controller
	webFS    fs.FS
	hostName string
	mux      *http.ServeMux

	wsMu     sync.Mutex
	activeWS *wsClient
}

type wsClient struct {
	conn  *websocket.Conn
	token string
	write sync.Mutex
}

func (c *wsClient) sendJSON(v any) error {
	c.write.Lock()
	defer c.write.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
	return c.conn.WriteJSON(v)
}

// New constructs a DeskTap HTTP/WebSocket Server.
func New(cfg config.Config, authMgr *auth.Manager, ctrl input.Controller, webFS fs.FS) *Server {
	hostName, err := os.Hostname()
	if err != nil || hostName == "" {
		hostName = "Windows PC"
	}
	s := &Server{
		cfg:      cfg,
		authMgr:  authMgr,
		ctrl:     ctrl,
		webFS:    webFS,
		hostName: hostName,
		mux:      http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

// Handler returns the root HTTP handler wrapped with LAN-only enforcement and security headers.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.LANOnly {
			ipStr := netinfo.ExtractClientIP(r.RemoteAddr)
			ip := net.ParseIP(ipStr)
			if !netinfo.IsPrivateOrLoopback(ip) {
				http.Error(w, "Forbidden: LAN access only", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		s.mux.ServeHTTP(w, r)
	})
}

// KickActiveSession notifies and closes any active WebSocket client and releases held keys.
func (s *Server) KickActiveSession(reason string) {
	s.wsMu.Lock()
	cl := s.activeWS
	s.activeWS = nil
	s.wsMu.Unlock()

	if cl != nil {
		_ = cl.sendJSON(map[string]any{"type": "revoked", "reason": reason})
		_ = cl.conn.Close()
		s.ctrl.ReleaseAll()
	}
}

// NotifyPause informs the connected phone whether input is currently paused on the PC.
func (s *Server) NotifyPause(paused bool) {
	if paused {
		s.ctrl.ReleaseAll()
	}
	s.wsMu.Lock()
	cl := s.activeWS
	s.wsMu.Unlock()
	if cl != nil {
		_ = cl.sendJSON(map[string]any{"type": "pause", "paused": paused})
	}
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/api/info", s.handleInfo)
	s.mux.HandleFunc("/api/session/request", s.handleSessionRequest)
	s.mux.HandleFunc("/api/session/verify", s.handleSessionVerify)
	s.mux.HandleFunc("/api/session/logout", s.handleSessionLogout)
	s.mux.HandleFunc("/ws", s.handleWS)

	fileServer := http.FileServer(http.FS(s.webFS))
	s.mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent stale mobile browser caches during updates
		if r.URL.Path == "/" || strings.HasSuffix(r.URL.Path, ".html") || strings.HasSuffix(r.URL.Path, ".js") || strings.HasSuffix(r.URL.Path, ".css") {
			w.Header().Set("Cache-Control", "no-cache")
		}
		fileServer.ServeHTTP(w, r)
	}))
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess := s.authMgr.ActiveSession()
	writeJSON(w, http.StatusOK, map[string]any{
		"app":        "DeskTap",
		"version":    AppVersion,
		"hostName":   s.hostName,
		"hasSession": sess != nil,
		"paused":     s.authMgr.IsPaused(),
		"pinTTL":     s.cfg.PinTTLSeconds,
	})
}

func (s *Server) handleSessionRequest(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		DeviceName string `json:"deviceName"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	if strings.TrimSpace(body.DeviceName) == "" {
		body.DeviceName = guessDeviceFromUA(r.UserAgent())
	}

	clientIP := netinfo.ExtractClientIP(r.RemoteAddr)
	ch, err := s.authMgr.RequestPIN(clientIP, body.DeviceName)
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challengeId": ch.ID,
		"expiresIn":   int(time.Until(ch.ExpiresAt).Seconds()),
		"maxAttempts": ch.MaxAttempts,
		"hostName":    s.hostName,
	})
}

func (s *Server) handleSessionVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		ChallengeID string `json:"challengeId"`
		PIN         string `json:"pin"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	clientIP := netinfo.ExtractClientIP(r.RemoteAddr)
	sess, err := s.authMgr.VerifyPIN(clientIP, body.ChallengeID, body.PIN)
	if err != nil {
		s.writeAuthError(w, err)
		return
	}
	// Disconnect any prior WS client cleanly when a new session takes over
	s.KickActiveSession("replaced")

	writeJSON(w, http.StatusOK, map[string]any{
		"token":    sess.Token,
		"hostName": s.hostName,
		"paused":   s.authMgr.IsPaused(),
	})
}

func (s *Server) handleSessionLogout(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body)
	if s.authMgr.Logout(body.Token) {
		s.KickActiveSession("logout")
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) writeAuthError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	resp := map[string]any{"error": err.Error()}
	var pe *auth.PINError
	if errors.As(err, &pe) {
		switch {
		case errors.Is(pe.Err, auth.ErrLockedOut), errors.Is(pe.Err, auth.ErrCooldown):
			status = http.StatusTooManyRequests
		case errors.Is(pe.Err, auth.ErrChallengeBusy):
			status = http.StatusConflict
		case errors.Is(pe.Err, auth.ErrInvalidPIN):
			status = http.StatusUnauthorized
		case errors.Is(pe.Err, auth.ErrPINExpired), errors.Is(pe.Err, auth.ErrNoPendingPIN):
			status = http.StatusGone
		}
		if pe.RemainingAttempts > 0 {
			resp["remainingAttempts"] = pe.RemainingAttempts
		}
		if pe.RetryAfterSeconds > 0 {
			resp["retryAfter"] = pe.RetryAfterSeconds
		}
	}
	writeJSON(w, status, resp)
}

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true // non-browser native/test clients
		}
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	},
}

type wsMessage struct {
	Type      string   `json:"type"`
	Token     string   `json:"token,omitempty"`
	DX        float64  `json:"dx,omitempty"`
	DY        float64  `json:"dy,omitempty"`
	Button    string   `json:"button,omitempty"`
	Down      *bool    `json:"down,omitempty"`
	Text      string   `json:"text,omitempty"`
	Key       string   `json:"key,omitempty"`
	Modifiers []string `json:"modifiers,omitempty"`
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(16 * 1024)
	defer conn.Close()

	clientIP := netinfo.ExtractClientIP(r.RemoteAddr)

	// Require auth frame within 3 seconds (keeps token out of URLs)
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var authMsg wsMessage
	if err := conn.ReadJSON(&authMsg); err != nil || authMsg.Type != "auth" {
		_ = conn.WriteJSON(map[string]any{"type": "error", "error": "authentication required"})
		return
	}
	sess, ok := s.authMgr.ValidateToken(authMsg.Token, clientIP)
	if !ok {
		_ = conn.WriteJSON(map[string]any{"type": "revoked", "reason": "invalid_token"})
		return
	}

	cl := &wsClient{conn: conn, token: sess.Token}

	s.wsMu.Lock()
	prev := s.activeWS
	s.activeWS = cl
	s.wsMu.Unlock()
	if prev != nil {
		_ = prev.sendJSON(map[string]any{"type": "revoked", "reason": "replaced"})
		_ = prev.conn.Close()
	}

	defer func() {
		s.wsMu.Lock()
		if s.activeWS == cl {
			s.activeWS = nil
		}
		s.wsMu.Unlock()
		s.ctrl.ReleaseAll()
	}()

	_ = cl.sendJSON(map[string]any{
		"type":     "ready",
		"hostName": s.hostName,
		"paused":   s.authMgr.IsPaused(),
	})

	for {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		var msg wsMessage
		if err := conn.ReadJSON(&msg); err != nil {
			return
		}
		if !s.authMgr.TouchActivity(cl.token) {
			_ = cl.sendJSON(map[string]any{"type": "revoked", "reason": "expired"})
			return
		}
		if msg.Type == "ping" {
			_ = cl.sendJSON(map[string]any{"type": "pong"})
			continue
		}
		if s.authMgr.IsPaused() {
			continue
		}
		s.dispatchInput(msg)
	}
}

func (s *Server) dispatchInput(msg wsMessage) {
	switch msg.Type {
	case "move":
		s.ctrl.MoveMouse(msg.DX, msg.DY)
	case "click":
		s.ctrl.Click(msg.Button)
	case "btn":
		if msg.Down != nil {
			s.ctrl.MouseButton(msg.Button, *msg.Down)
		}
	case "scroll":
		s.ctrl.Scroll(msg.DX, msg.DY)
	case "text":
		if len(msg.Text) <= 4096 {
			s.ctrl.TypeText(msg.Text)
		}
	case "key":
		s.ctrl.SendKey(msg.Key, msg.Down)
	case "combo":
		s.ctrl.SendCombo(msg.Modifiers, msg.Key)
	case "release_all":
		s.ctrl.ReleaseAll()
	}
}

func guessDeviceFromUA(ua string) string {
	lower := strings.ToLower(ua)
	switch {
	case strings.Contains(lower, "iphone"):
		return "iPhone"
	case strings.Contains(lower, "ipad"):
		return "iPad"
	case strings.Contains(lower, "pixel"):
		return "Pixel Phone"
	case strings.Contains(lower, "samsung") || strings.Contains(lower, "sm-"):
		return "Samsung Phone"
	case strings.Contains(lower, "android"):
		return "Android Phone"
	case strings.Contains(lower, "macintosh"):
		return "Mac Browser"
	case strings.Contains(lower, "windows"):
		return "Windows Browser"
	default:
		return "Phone Browser"
	}
}
