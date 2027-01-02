package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"desktap/internal/audio"
	"desktap/internal/auth"
	"desktap/internal/config"
	"desktap/internal/input"
	"desktap/internal/updater"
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
	mockAudio := audio.NewMockEngine(true)
	srv := New(cfg, mgr, mock, web.FS(), Options{
		Audio:     mockAudio,
		CACertPEM: []byte("-----BEGIN CERTIFICATE-----\nTEST\n-----END CERTIFICATE-----\n"),
	})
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

	// 7. Test Mic streaming: mic_start + binary PCM frame + mic_stop
	if err := conn.WriteJSON(map[string]any{"type": "mic_start", "sampleRate": 48000}); err != nil {
		t.Fatalf("mic_start failed: %v", err)
	}
	var audioResp map[string]any
	if err := conn.ReadJSON(&audioResp); err != nil || audioResp["type"] != "audio_status" {
		t.Fatalf("expected audio_status after mic_start, got %v err=%v", audioResp, err)
	}
	pcmFrame := make([]byte, 1920)
	if err := conn.WriteMessage(websocket.BinaryMessage, pcmFrame); err != nil {
		t.Fatalf("binary PCM write failed: %v", err)
	}
	if err := conn.WriteJSON(map[string]any{"type": "mic_stop"}); err != nil {
		t.Fatalf("mic_stop failed: %v", err)
	}
	if err := conn.ReadJSON(&audioResp); err != nil || audioResp["type"] != "audio_status" {
		t.Fatalf("expected audio_status after mic_stop, got %v err=%v", audioResp, err)
	}
	if mockAudio.SampleRate != 48000 || mockAudio.BytesWritten != 1920 || mockAudio.StopCount < 1 {
		t.Fatalf("unexpected mockAudio state: sr=%d bytes=%d stops=%d", mockAudio.SampleRate, mockAudio.BytesWritten, mockAudio.StopCount)
	}

	// 8. Verify /api/ca.crt download
	caResp, err := http.Get(ts.URL + "/api/ca.crt")
	if err != nil || caResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/ca.crt failed: err=%v status=%v", err, caResp)
	}
	caResp.Body.Close()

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

func TestUpdateEndpointsAuthCheckAndApply(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "desktap.exe")
	if err := os.WriteFile(exePath, []byte("MZ-old"), 0o755); err != nil {
		t.Fatalf("write temp exe: %v", err)
	}

	newPayload := []byte("MZ-new")
	sum := sha256.Sum256(newPayload)
	sumHex := hex.EncodeToString(sum[:])

	var blockDownload sync.Mutex
	var gh *httptest.Server
	gh = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/gilrub0/desktap-windows/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.2.0",
				"html_url": "https://github.com/gilrub0/desktap-windows/releases/tag/v1.2.0",
				"body":     "New updater release",
				"assets": []map[string]any{
					{"name": "desktap.exe", "browser_download_url": gh.URL + "/dl/desktap.exe"},
					{"name": "SHA256SUMS.txt", "browser_download_url": gh.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  desktap.exe\n", sumHex)
		case "/dl/desktap.exe":
			blockDownload.Lock()
			defer blockDownload.Unlock()
			_, _ = w.Write(newPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()

	cfg := config.Default()
	pinReady := make(chan string, 1)
	mgr := auth.NewManager(cfg, auth.Callbacks{
		OnPINRequested: func(ch auth.PendingChallenge) {
			pinReady <- ch.PIN
		},
	})
	upd := updater.New(updater.Config{
		CurrentVersion: "1.1.1",
		APIBase:        gh.URL,
		ExecutablePath: func() (string, error) { return exePath, nil },
	})
	restartCh := make(chan string, 1)
	srv := New(cfg, mgr, &input.MockController{}, web.FS(), Options{
		Updater: upd,
		OnRestartForUpdate: func(newVersion string) {
			restartCh <- newVersion
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Method & Auth guards
	getResp, err := http.Get(ts.URL + "/api/update/check")
	if err != nil {
		t.Fatal(err)
	}
	getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/update/check status = %d, want 405", getResp.StatusCode)
	}

	for _, ep := range []string{"/api/update/check", "/api/update/apply"} {
		unauthResp, err := http.Post(ts.URL+ep, "application/json", nil)
		if err != nil {
			t.Fatal(err)
		}
		unauthResp.Body.Close()
		if unauthResp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("unauthenticated POST %s status = %d, want 401", ep, unauthResp.StatusCode)
		}
	}

	// 2. Pair a phone session to obtain a valid Bearer token
	reqResp, err := http.Post(ts.URL+"/api/session/request", "application/json", bytes.NewBufferString(`{"deviceName":"Test Phone"}`))
	if err != nil {
		t.Fatal(err)
	}
	var reqData struct {
		ChallengeID string `json:"challengeId"`
	}
	_ = json.NewDecoder(reqResp.Body).Decode(&reqData)
	reqResp.Body.Close()

	pin := <-pinReady
	verBody, _ := json.Marshal(map[string]string{"challengeId": reqData.ChallengeID, "pin": pin})
	verResp, err := http.Post(ts.URL+"/api/session/verify", "application/json", bytes.NewReader(verBody))
	if err != nil {
		t.Fatal(err)
	}
	var verData struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(verResp.Body).Decode(&verData)
	verResp.Body.Close()

	doAuthPost := func(path string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodPost, ts.URL+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+verData.Token)
		return http.DefaultClient.Do(req)
	}

	// 3. Authenticated check
	chkResp, err := doAuthPost("/api/update/check")
	if err != nil {
		t.Fatal(err)
	}
	if chkResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/update/check status = %d, want 200", chkResp.StatusCode)
	}
	var chkResult updater.CheckResult
	if err := json.NewDecoder(chkResp.Body).Decode(&chkResult); err != nil {
		t.Fatal(err)
	}
	chkResp.Body.Close()
	if !chkResult.UpdateAvailable || chkResult.LatestVersion != "1.2.0" {
		t.Fatalf("unexpected check result: %+v", chkResult)
	}

	// 4. Authenticated apply + concurrent 409 check
	blockDownload.Lock()
	applyDone := make(chan *http.Response, 1)
	go func() {
		r, _ := doAuthPost("/api/update/apply")
		applyDone <- r
	}()

	// Wait briefly until first apply enters download, then verify second apply gets 409
	time.Sleep(40 * time.Millisecond)
	dupResp, err := doAuthPost("/api/update/apply")
	if err != nil {
		blockDownload.Unlock()
		t.Fatal(err)
	}
	dupResp.Body.Close()
	if dupResp.StatusCode != http.StatusConflict {
		blockDownload.Unlock()
		t.Fatalf("concurrent POST /api/update/apply status = %d, want 409", dupResp.StatusCode)
	}
	blockDownload.Unlock()

	appResp := <-applyDone
	if appResp == nil || appResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/update/apply failed: %v", appResp)
	}
	var appData struct {
		OK                bool   `json:"ok"`
		Updated           bool   `json:"updated"`
		RestartingVersion string `json:"restartingVersion"`
	}
	_ = json.NewDecoder(appResp.Body).Decode(&appData)
	appResp.Body.Close()
	if !appData.OK || !appData.Updated || appData.RestartingVersion != "1.2.0" {
		t.Fatalf("unexpected apply response: %+v", appData)
	}

	gotBytes, err := os.ReadFile(exePath)
	if err != nil || string(gotBytes) != "MZ-new" {
		t.Fatalf("expected exePath updated to MZ-new, got %q (err=%v)", string(gotBytes), err)
	}

	select {
	case v := <-restartCh:
		if v != "1.2.0" {
			t.Fatalf("restart callback version = %q, want 1.2.0", v)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatalf("timed out waiting for OnRestartForUpdate callback")
	}
}

func TestSystemPowerEndpoint(t *testing.T) {
	cfg := config.Default()
	pinReady := make(chan string, 1)
	mgr := auth.NewManager(cfg, auth.Callbacks{
		OnPINRequested: func(ch auth.PendingChallenge) {
			pinReady <- ch.PIN
		},
	})
	var gotActions []string
	srv := New(cfg, mgr, &input.MockController{}, web.FS(), Options{
		OnPowerAction: func(action string) error {
			gotActions = append(gotActions, action)
			return nil
		},
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthenticated request rejected
	resp, err := http.Post(ts.URL+"/api/system/power", "application/json", bytes.NewBufferString(`{"action":"shutdown"}`))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated status = %d, want 401", resp.StatusCode)
	}

	// GET rejected
	getResp, err := http.Get(ts.URL + "/api/system/power")
	if err != nil {
		t.Fatal(err)
	}
	getResp.Body.Close()
	if getResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET status = %d, want 405", getResp.StatusCode)
	}

	// Pair session
	reqResp, err := http.Post(ts.URL+"/api/session/request", "application/json", bytes.NewBufferString(`{"deviceName":"Test Phone"}`))
	if err != nil {
		t.Fatal(err)
	}
	var reqData struct {
		ChallengeID string `json:"challengeId"`
	}
	_ = json.NewDecoder(reqResp.Body).Decode(&reqData)
	reqResp.Body.Close()

	pin := <-pinReady
	verBody, _ := json.Marshal(map[string]string{"challengeId": reqData.ChallengeID, "pin": pin})
	verResp, err := http.Post(ts.URL+"/api/session/verify", "application/json", bytes.NewReader(verBody))
	if err != nil {
		t.Fatal(err)
	}
	var verData struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(verResp.Body).Decode(&verData)
	verResp.Body.Close()

	doPower := func(payload string) int {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/system/power", bytes.NewBufferString(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+verData.Token)
		req.Header.Set("Content-Type", "application/json")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
		return r.StatusCode
	}

	// Invalid action rejected
	if code := doPower(`{"action":"format"}`); code != http.StatusBadRequest {
		t.Fatalf("invalid action status = %d, want 400", code)
	}

	// Paused PC rejects power action
	mgr.SetPaused(true)
	if code := doPower(`{"action":"shutdown"}`); code != http.StatusConflict {
		t.Fatalf("paused status = %d, want 409", code)
	}
	mgr.SetPaused(false)

	// Valid shutdown & restart
	if code := doPower(`{"action":"shutdown"}`); code != http.StatusOK {
		t.Fatalf("shutdown status = %d, want 200", code)
	}
	if code := doPower(`{"action":"restart"}`); code != http.StatusOK {
		t.Fatalf("restart status = %d, want 200", code)
	}
	if len(gotActions) != 2 || gotActions[0] != "shutdown" || gotActions[1] != "restart" {
		t.Fatalf("gotActions = %v, want [shutdown restart]", gotActions)
	}
}

