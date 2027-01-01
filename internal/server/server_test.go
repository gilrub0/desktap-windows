package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"desktap/internal/auth"
	"desktap/internal/config"
	"desktap/internal/input"
	"desktap/web"
)

func TestFullPairingAndWebSocketDispatch(t *testing.T) {
	cfg := config.Default()
	var capturedPIN string
	pinReady := make(chan string, 1)

	mgr := auth.NewManager(cfg, auth.Callbacks{
		OnPINRequested: func(ch auth.PendingChallenge) {
			pinReady <- ch.PIN
		},
	})
	mock := &input.MockController{}
	srv := New(cfg, mgr, mock, web.FS())
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Check /api/info
	resp, err := http.Get(ts.URL + "/api/info")
	if err != nil {
		t.Fatalf("GET /api/info failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/info status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	// 2. Request dynamic PIN
	reqResp, err := http.Post(ts.URL+"/api/session/request", "application/json", bytes.NewBufferString(`{"deviceName":"Test Phone"}`))
	if err != nil {
		t.Fatalf("POST /api/session/request failed: %v", err)
	}
	defer reqResp.Body.Close()
	if reqResp.StatusCode != http.StatusOK {
		t.Fatalf("request PIN status = %d", reqResp.StatusCode)
	}
	var reqBody struct {
		ChallengeID string `json:"challengeId"`
	}
	if err := json.NewDecoder(reqResp.Body).Decode(&reqBody); err != nil {
		t.Fatalf("decode request body: %v", err)
	}

	select {
	case capturedPIN = <-pinReady:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for OnPINRequested callback")
	}

	// 3. Verify PIN
	verPayload, _ := json.Marshal(map[string]string{
		"challengeId": reqBody.ChallengeID,
		"pin":         capturedPIN,
	})
	verResp, err := http.Post(ts.URL+"/api/session/verify", "application/json", bytes.NewReader(verPayload))
	if err != nil {
		t.Fatalf("POST /api/session/verify failed: %v", err)
	}
	defer verResp.Body.Close()
	if verResp.StatusCode != http.StatusOK {
		t.Fatalf("verify PIN status = %d", verResp.StatusCode)
	}
	var verBody struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(verResp.Body).Decode(&verBody); err != nil {
		t.Fatalf("decode verify body: %v", err)
	}

	// 4. CSWSH check: foreign Origin must be rejected
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"
	badHeader := http.Header{"Origin": []string{"http://evil.example"}}
	if _, resp, err := websocket.DefaultDialer.Dial(wsURL, badHeader); err == nil {
		t.Fatalf("expected foreign Origin to be rejected")
	} else if resp != nil && resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign origin, got %d", resp.StatusCode)
	}

	// 5. Connect WebSocket with valid Origin & authenticate via first frame
	goodHeader := http.Header{"Origin": []string{ts.URL}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, goodHeader)
	if err != nil {
		t.Fatalf("WS dial failed: %v", err)
	}
	if err := conn.WriteJSON(map[string]any{"type": "auth", "token": verBody.Token}); err != nil {
		t.Fatalf("WS auth write failed: %v", err)
	}
	var ready map[string]any
	if err := conn.ReadJSON(&ready); err != nil {
		t.Fatalf("WS read ready failed: %v", err)
	}
	if ready["type"] != "ready" {
		t.Fatalf("expected ready message, got %+v", ready)
	}

	// 6. Send trackpad & keyboard commands
	cmds := []map[string]any{
		{"type": "move", "dx": 12.5, "dy": -4.0},
		{"type": "click", "button": "left"},
		{"type": "scroll", "dx": 0, "dy": 120},
		{"type": "text", "text": "hello DeskTap!"},
		{"type": "combo", "modifiers": []string{"ctrl"}, "key": "c"},
	}
	for _, c := range cmds {
		if err := conn.WriteJSON(c); err != nil {
			t.Fatalf("WS write cmd %v failed: %v", c, err)
		}
	}

	// Sync with ping/pong to guarantee all prior messages were processed
	if err := conn.WriteJSON(map[string]any{"type": "ping"}); err != nil {
		t.Fatalf("WS ping failed: %v", err)
	}
	var pong map[string]any
	if err := conn.ReadJSON(&pong); err != nil || pong["type"] != "pong" {
		t.Fatalf("expected pong, got %v err=%v", pong, err)
	}

	// Close WS and verify ReleaseAll is invoked automatically
	_ = conn.Close()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		evs := mock.Snapshot()
		if len(evs) >= 6 && evs[len(evs)-1].Kind == "release_all" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	evs := mock.Snapshot()
	if len(evs) < 6 {
		t.Fatalf("expected at least 6 recorded events including release_all, got %d: %+v", len(evs), evs)
	}
	if evs[0].Kind != "move" || evs[0].DX != 12.5 {
		t.Fatalf("unexpected event 0: %+v", evs[0])
	}
	if evs[3].Kind != "text" || evs[3].Text != "hello DeskTap!" {
		t.Fatalf("unexpected event 3: %+v", evs[3])
	}
	if evs[4].Kind != "combo" || evs[4].Key != "c" {
		t.Fatalf("unexpected event 4: %+v", evs[4])
	}
	if evs[len(evs)-1].Kind != "release_all" {
		t.Fatalf("expected final event to be release_all, got %+v", evs[len(evs)-1])
	}
}

func TestLANOnlyMiddlewareRejectsPublicIP(t *testing.T) {
	cfg := config.Default()
	cfg.LANOnly = true
	srv := New(cfg, auth.NewManager(cfg, auth.Callbacks{}), &input.MockController{}, web.FS())

	req := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	req.RemoteAddr = "8.8.8.8:54321"
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for public IP, got %d", rec.Code)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/info", nil)
	req2.RemoteAddr = "192.168.1.44:54321"
	rec2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for LAN IP, got %d", rec2.Code)
	}
}
