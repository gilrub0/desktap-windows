package server

import (
	"context"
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

	"desktap/internal/audio"
	"desktap/internal/auth"
	"desktap/internal/config"
	"desktap/internal/input"
	"desktap/internal/netinfo"
	"desktap/internal/updater"
)

const AppVersion = "1.3.1"

// Options configures optional capabilities on DeskTap's HTTP/WebSocket Server.
type Options struct {
	Audio              audio.Engine
	CACertPEM          []byte
	OnMicChanged       func(live bool, vbInstalled bool)
	OnInstallVBCable   func() error
	Updater            *updater.Updater
	OnRestartForUpdate func(newVersion string)
	OnPowerAction      func(action string) error
}

// Server exposes DeskTap's embedded PWA, pairing REST endpoints, audio status, and input/mic WebSocket.
type Server struct {
	cfg                config.Config
	authMgr            *auth.Manager
	ctrl               input.Controller
	audioEng           audio.Engine
	caCertPEM          []byte
	onMicChanged       func(live bool, vbInstalled bool)
	onInstallVBCable   func() error
	updater            *updater.Updater
	onRestartForUpdate func(newVersion string)
	onPowerAction      func(action string) error
	webFS              fs.FS
	hostName           string
	mux                *http.ServeMux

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
func New(cfg config.Config, authMgr *auth.Manager, ctrl input.Controller, webFS fs.FS, opts ...Options) *Server {
	hostName, err := os.Hostname()
	if err != nil || hostName == "" {
		hostName = "Windows PC"
	}
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.Audio == nil {
		opt.Audio = audio.NewMockEngine(false)
	}
	s := &Server{
		cfg:                cfg,
		authMgr:            authMgr,
		ctrl:               ctrl,
		audioEng:           opt.Audio,
		caCertPEM:          opt.CACertPEM,
		onMicChanged:       opt.OnMicChanged,
		onInstallVBCable:   opt.OnInstallVBCable,
		updater:            opt.Updater,
		onRestartForUpdate: opt.OnRestartForUpdate,
		onPowerAction:      opt.OnPowerAction,
		webFS:              webFS,
		hostName:           hostName,
		mux:                http.NewServeMux(),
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

// KickActiveSession notifies and closes any active WebSocket client, stops mic audio, and releases held keys.
func (s *Server) KickActiveSession(reason string) {
	s.wsMu.Lock()
	cl := s.activeWS
	s.activeWS = nil
	s.wsMu.Unlock()

	if cl != nil {
		s.stopMic()
		_ = cl.sendJSON(map[string]any{"type": "revoked", "reason": reason})
		_ = cl.conn.Close()
		s.ctrl.ReleaseAll()
	}
}

// MuteMic immediately stops remote microphone playback and notifies the connected phone.
func (s *Server) MuteMic() {
	s.stopMic()
	s.BroadcastAudioStatus()
}

// BroadcastAudioStatus pushes refreshed audio/VB-CABLE readiness to the connected phone & PC tray.
func (s *Server) BroadcastAudioStatus() {
	st := s.audioEng.Status()
	if s.onMicChanged != nil {
		s.onMicChanged(st.MicActive, st.VBCableInstalled)
	}
	s.wsMu.Lock()
	cl := s.activeWS
	s.wsMu.Unlock()
	if cl != nil {
		_ = cl.sendJSON(map[string]any{"type": "audio_status", "audio": st})
	}
}

// NotifyPause informs the connected phone whether input is currently paused on the PC.
func (s *Server) NotifyPause(paused bool) {
	if paused {
		s.stopMic()
		s.ctrl.ReleaseAll()
	}
	s.wsMu.Lock()
	cl := s.activeWS
	s.wsMu.Unlock()
	if cl != nil {
		_ = cl.sendJSON(map[string]any{"type": "pause", "paused": paused})
		if paused {
			_ = cl.sendJSON(map[string]any{"type": "audio_status", "audio": s.audioEng.Status()})
		}
	}
}

func (s *Server) stopMic() {
	wasActive := s.audioEng.IsActive()
	s.audioEng.Stop()
	if wasActive && s.onMicChanged != nil {
		st := s.audioEng.Status()
		s.onMicChanged(false, st.VBCableInstalled)
	}
}

func (s *Server) registerRoutes() {
	s.mux.HandleFunc("/api/info", s.handleInfo)
	s.mux.HandleFunc("/api/ca.crt", s.handleCACert)
	s.mux.HandleFunc("/api/audio/status", s.handleAudioStatus)
	s.mux.HandleFunc("/api/audio/device", s.handleAudioDevice)
	s.mux.HandleFunc("/api/audio/install-vbcable", s.handleInstallVBCable)
	s.mux.HandleFunc("/api/update/check", s.handleUpdateCheck)
	s.mux.HandleFunc("/api/update/apply", s.handleUpdateApply)
	s.mux.HandleFunc("/api/system/power", s.handleSystemPower)
	s.mux.HandleFunc("/api/session/request", s.handleSessionRequest)
	s.mux.HandleFunc("/api/session/verify", s.handleSessionVerify)
	s.mux.HandleFunc("/api/session/logout", s.handleSessionLogout)
	s.mux.HandleFunc("/ws", s.handleWS)

	fileServer := http.FileServer(http.FS(s.webFS))
	s.mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
		"hasCACert":  len(s.caCertPEM) > 0,
		"audio":      s.audioEng.RefreshDevices(),
	})
}

func (s *Server) handleCACert(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if len(s.caCertPEM) == 0 {
		http.Error(w, "CA certificate unavailable", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="DeskTap-Root-CA.crt"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.caCertPEM)
}

func (s *Server) handleAudioStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st := s.audioEng.RefreshDevices()
	if s.onMicChanged != nil {
		s.onMicChanged(st.MicActive, st.VBCableInstalled)
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) requireAuthHeader(r *http.Request) bool {
	tok := strings.TrimPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ")
	if tok == "" {
		return false
	}
	clientIP := netinfo.ExtractClientIP(r.RemoteAddr)
	_, ok := s.authMgr.ValidateToken(tok, clientIP)
	return ok
}

func (s *Server) handleAudioDevice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireAuthHeader(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "authentication required"})
		return
	}
	var body struct {
		Device string `json:"device"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	if err := s.audioEng.SelectDevice(body.Device); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	st := s.audioEng.Status()
	s.BroadcastAudioStatus()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleInstallVBCable(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireAuthHeader(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "authentication required"})
		return
	}
	if s.onInstallVBCable == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "VB-CABLE installer unavailable on this host"})
		return
	}
	cur := s.audioEng.RefreshDevices()
	if cur.VBCableInstalled {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "audio": cur})
		return
	}
	if cur.VBCableInstalling {
		writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "installing": true, "audio": cur})
		return
	}

	s.audioEng.SetInstalling(true, "")
	s.BroadcastAudioStatus()

	go func() {
		err := s.onInstallVBCable()
		// Poll briefly for Windows to register the new audio endpoint
		for i := 0; i < 6; i++ {
			st := s.audioEng.RefreshDevices()
			if st.VBCableInstalled {
				break
			}
			time.Sleep(500 * time.Millisecond)
		}
		errMsg := ""
		if err != nil {
			errMsg = err.Error()
		}
		s.audioEng.SetInstalling(false, errMsg)
		s.audioEng.RefreshDevices()
		s.BroadcastAudioStatus()
	}()

	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "installing": true, "audio": s.audioEng.Status()})
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireAuthHeader(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "authentication required"})
		return
	}
	if s.updater == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "self-updater unavailable on this host"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := s.updater.Check(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleUpdateApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireAuthHeader(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "authentication required"})
		return
	}
	if s.updater == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "self-updater unavailable on this host"})
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	res, err := s.updater.DownloadAndApply(ctx)
	if err != nil {
		switch {
		case errors.Is(err, updater.ErrNoUpdateAvailable):
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":             true,
				"updated":        false,
				"currentVersion": res.CurrentVersion,
			})
		case errors.Is(err, updater.ErrUpdateInProgress):
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
		default:
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error()})
		}
		return
	}

	if s.onRestartForUpdate != nil {
		ver := res.LatestVersion
		time.AfterFunc(300*time.Millisecond, func() {
			s.onRestartForUpdate(ver)
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"updated":           true,
		"restartingVersion": res.LatestVersion,
	})
}

func (s *Server) handleSystemPower(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.requireAuthHeader(r) {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "authentication required"})
		return
	}
	if s.authMgr.IsPaused() {
		writeJSON(w, http.StatusConflict, map[string]any{"error": "remote input is paused on the PC"})
		return
	}
	if s.onPowerAction == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]any{"error": "power actions unavailable on this host"})
		return
	}
	var body struct {
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid request body"})
		return
	}
	action := strings.ToLower(strings.TrimSpace(body.Action))
	if action != "shutdown" && action != "restart" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "unsupported power action"})
		return
	}
	if err := s.onPowerAction(action); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "action": action})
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
	s.KickActiveSession("replaced")

	writeJSON(w, http.StatusOK, map[string]any{
		"token":    sess.Token,
		"hostName": s.hostName,
		"paused":   s.authMgr.IsPaused(),
		"audio":    s.audioEng.RefreshDevices(),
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
	ReadBufferSize:  16384,
	WriteBufferSize: 8192,
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return strings.EqualFold(u.Host, r.Host)
	},
}

type wsMessage struct {
	Type       string   `json:"type"`
	Token      string   `json:"token,omitempty"`
	DX         float64  `json:"dx,omitempty"`
	DY         float64  `json:"dy,omitempty"`
	Button     string   `json:"button,omitempty"`
	Down       *bool    `json:"down,omitempty"`
	Text       string   `json:"text,omitempty"`
	Key        string   `json:"key,omitempty"`
	Modifiers  []string `json:"modifiers,omitempty"`
	SampleRate int      `json:"sampleRate,omitempty"`
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(64 * 1024)
	defer conn.Close()

	clientIP := netinfo.ExtractClientIP(r.RemoteAddr)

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
		s.stopMic()
		_ = prev.sendJSON(map[string]any{"type": "revoked", "reason": "replaced"})
		_ = prev.conn.Close()
	}

	defer func() {
		s.wsMu.Lock()
		if s.activeWS == cl {
			s.activeWS = nil
		}
		s.wsMu.Unlock()
		s.stopMic()
		s.ctrl.ReleaseAll()
	}()

	_ = cl.sendJSON(map[string]any{
		"type":     "ready",
		"hostName": s.hostName,
		"paused":   s.authMgr.IsPaused(),
		"audio":    s.audioEng.RefreshDevices(),
	})

	for {
		_ = conn.SetReadDeadline(time.Now().Add(90 * time.Second))
		msgType, payload, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if !s.authMgr.TouchActivity(cl.token) {
			_ = cl.sendJSON(map[string]any{"type": "revoked", "reason": "expired"})
			return
		}

		if msgType == websocket.BinaryMessage {
			if !s.authMgr.IsPaused() && s.audioEng.IsActive() {
				_ = s.audioEng.WritePCM(payload)
			}
			continue
		}

		var msg wsMessage
		if err := json.Unmarshal(payload, &msg); err != nil {
			continue
		}
		if msg.Type == "ping" {
			_ = cl.sendJSON(map[string]any{"type": "pong"})
			continue
		}
		if msg.Type == "mic_stop" {
			s.stopMic()
			_ = cl.sendJSON(map[string]any{"type": "audio_status", "audio": s.audioEng.Status()})
			continue
		}
		if s.authMgr.IsPaused() {
			continue
		}
		if msg.Type == "mic_start" {
			sr := msg.SampleRate
			if sr <= 0 {
				sr = 48000
			}
			if err := s.audioEng.Start(sr); err != nil {
				_ = cl.sendJSON(map[string]any{"type": "mic_error", "error": err.Error(), "audio": s.audioEng.Status()})
			} else {
				st := s.audioEng.Status()
				if s.onMicChanged != nil {
					s.onMicChanged(true, st.VBCableInstalled)
				}
				_ = cl.sendJSON(map[string]any{"type": "audio_status", "audio": st})
			}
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
