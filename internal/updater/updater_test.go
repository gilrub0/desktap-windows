package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.1.1", "1.1.2", -1},
		{"1.1.2", "1.1.1", 1},
		{"v1.1.1", "1.1.1", 0},
		{"V1.2.0", "v1.2.0", 0},
		{"v1.10.0", "v1.2.0", 1},
		{"1.2", "1.2.0", 0},
		{"1.2.0-rc1", "1.2.0", -1},
		{"1.2.0", "1.2.0-beta.1", 1},
		{"1.2.0-alpha", "1.2.0-beta", -1},
	}
	for _, tc := range cases {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseSHA256Sums(t *testing.T) {
	wantHash := "aa45ea2607d8167d305f0f10b8357bacdfc511432705533867e6c09a353cd722"
	sums := fmt.Sprintf("# comment\n%s  desktap.exe\n0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef *other.exe\n", wantHash)

	got, ok := ParseSHA256Sums(sums, "desktap.exe")
	if !ok || got != wantHash {
		t.Fatalf("ParseSHA256Sums standard = (%q, %v), want (%q, true)", got, ok, wantHash)
	}

	got2, ok2 := ParseSHA256Sums(strings.ToUpper(wantHash)+" *DeskTap.exe\r\n", "desktap.exe")
	if !ok2 || got2 != wantHash {
		t.Fatalf("ParseSHA256Sums star/case = (%q, %v), want (%q, true)", got2, ok2, wantHash)
	}

	if _, ok3 := ParseSHA256Sums("short  desktap.exe", "desktap.exe"); ok3 {
		t.Fatalf("expected invalid hash length to return false")
	}
}

func TestCheckLatestRelease(t *testing.T) {
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/gilrub0/desktap-windows/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name": "v1.2.0",
			"html_url": "https://github.com/gilrub0/desktap-windows/releases/tag/v1.2.0",
			"body":     "Bug fixes",
			"assets": []map[string]any{
				{"name": "desktap.exe", "browser_download_url": ts.URL + "/dl/desktap.exe"},
				{"name": "SHA256SUMS.txt", "browser_download_url": ts.URL + "/dl/SHA256SUMS.txt"},
			},
		})
	}))
	defer ts.Close()

	upd := New(Config{
		CurrentVersion: "1.1.1",
		APIBase:        ts.URL,
	})
	res, err := upd.Check(context.Background())
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !res.UpdateAvailable || res.LatestVersion != "1.2.0" || res.TagName != "v1.2.0" {
		t.Fatalf("unexpected CheckResult: %+v", res)
	}

	updSame := New(Config{
		CurrentVersion: "1.2.0",
		APIBase:        ts.URL,
	})
	resSame, err := updSame.Check(context.Background())
	if err != nil {
		t.Fatalf("Check (up-to-date) failed: %v", err)
	}
	if resSame.UpdateAvailable {
		t.Fatalf("expected UpdateAvailable=false when versions match, got %+v", resSame)
	}
}

func TestDownloadAndApplySuccessAndCleanup(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "desktap.exe")
	if err := os.WriteFile(exePath, []byte("MZ-old-binary"), 0o755); err != nil {
		t.Fatalf("write initial exe: %v", err)
	}
	// Also plant a leftover .old.12345 to verify CleanupOldExecutable cleans timestamped fallbacks
	if err := os.WriteFile(exePath+".old.12345", []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale old: %v", err)
	}

	newPayload := []byte("MZ-new-verified-windows-binary-v1.2.0")
	newSum := sha256Hex(newPayload)

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/gilrub0/desktap-windows/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.2.0",
				"html_url": "https://github.com/gilrub0/desktap-windows/releases/tag/v1.2.0",
				"assets": []map[string]any{
					{"name": "desktap.exe", "browser_download_url": ts.URL + "/dl/desktap.exe"},
					{"name": "SHA256SUMS.txt", "browser_download_url": ts.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  desktap.exe\n", newSum)
		case "/dl/desktap.exe":
			_, _ = w.Write(newPayload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	upd := New(Config{
		CurrentVersion: "1.1.1",
		APIBase:        ts.URL,
		ExecutablePath: func() (string, error) { return exePath, nil },
	})
	res, err := upd.DownloadAndApply(context.Background())
	if err != nil {
		t.Fatalf("DownloadAndApply failed: %v", err)
	}
	if res.LatestVersion != "1.2.0" {
		t.Fatalf("LatestVersion = %q, want 1.2.0", res.LatestVersion)
	}

	gotBytes, err := os.ReadFile(exePath)
	if err != nil || string(gotBytes) != string(newPayload) {
		t.Fatalf("updated exe = %q (err=%v), want %q", string(gotBytes), err, string(newPayload))
	}
	oldBytes, err := os.ReadFile(exePath + ".old")
	if err != nil || string(oldBytes) != "MZ-old-binary" {
		t.Fatalf("backup .old = %q (err=%v), want MZ-old-binary", string(oldBytes), err)
	}

	CleanupOldExecutable(exePath)
	if _, err := os.Stat(exePath + ".old"); !os.IsNotExist(err) {
		t.Fatalf("expected .old to be cleaned up, stat err=%v", err)
	}
	if _, err := os.Stat(exePath + ".old.12345"); !os.IsNotExist(err) {
		t.Fatalf("expected .old.12345 to be cleaned up, stat err=%v", err)
	}
}

func TestDownloadAndApplyRejectsBadHashAndNonPE(t *testing.T) {
	for _, tc := range []struct {
		name        string
		payload     []byte
		sum         string
		includeSums bool
	}{
		{
			name:        "bad-sha256",
			payload:     []byte("MZ-tampered-payload"),
			sum:         "0000000000000000000000000000000000000000000000000000000000000000",
			includeSums: true,
		},
		{
			name:        "missing-mz-header",
			payload:     []byte("<html>not an exe</html>"),
			sum:         sha256Hex([]byte("<html>not an exe</html>")),
			includeSums: true,
		},
		{
			name:        "missing-checksums-asset",
			payload:     []byte("MZ-unverified-binary"),
			includeSums: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			exePath := filepath.Join(dir, "desktap.exe")
			if err := os.WriteFile(exePath, []byte("MZ-original"), 0o755); err != nil {
				t.Fatalf("write exe: %v", err)
			}

			var ts *httptest.Server
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/repos/gilrub0/desktap-windows/releases/latest":
					assets := []map[string]any{
						{"name": "desktap.exe", "browser_download_url": ts.URL + "/dl/desktap.exe"},
					}
					if tc.includeSums {
						assets = append(assets, map[string]any{
							"name":                 "SHA256SUMS.txt",
							"browser_download_url": ts.URL + "/dl/SHA256SUMS.txt",
						})
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"tag_name": "v1.2.0",
						"assets":   assets,
					})
				case "/dl/SHA256SUMS.txt":
					_, _ = fmt.Fprintf(w, "%s  desktap.exe\n", tc.sum)
				case "/dl/desktap.exe":
					_, _ = w.Write(tc.payload)
				}
			}))
			defer ts.Close()

			upd := New(Config{
				CurrentVersion: "1.1.1",
				APIBase:        ts.URL,
				ExecutablePath: func() (string, error) { return exePath, nil },
			})
			if _, err := upd.DownloadAndApply(context.Background()); err == nil {
				t.Fatalf("expected DownloadAndApply to fail for %s", tc.name)
			}
			got, _ := os.ReadFile(exePath)
			if string(got) != "MZ-original" {
				t.Fatalf("original exe was modified on failed update: %q", string(got))
			}
			if _, err := os.Stat(exePath + ".new"); !os.IsNotExist(err) {
				t.Fatalf("expected temporary .new file to be deleted on failure")
			}
		})
	}
}

func TestDownloadAndApplyLatchesAfterSuccess(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "desktap.exe")
	if err := os.WriteFile(exePath, []byte("MZ-old"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload := []byte("MZ-new")
	sum := sha256Hex(payload)

	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/gilrub0/desktap-windows/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.2.0",
				"assets": []map[string]any{
					{"name": "desktap.exe", "browser_download_url": ts.URL + "/dl/desktap.exe"},
					{"name": "SHA256SUMS.txt", "browser_download_url": ts.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  desktap.exe\n", sum)
		case "/dl/desktap.exe":
			_, _ = w.Write(payload)
		}
	}))
	defer ts.Close()

	upd := New(Config{
		CurrentVersion: "1.1.1",
		APIBase:        ts.URL,
		ExecutablePath: func() (string, error) { return exePath, nil },
	})
	if _, err := upd.DownloadAndApply(context.Background()); err != nil {
		t.Fatalf("first DownloadAndApply failed: %v", err)
	}
	if _, err := upd.DownloadAndApply(context.Background()); !errors.Is(err, ErrUpdateInProgress) {
		t.Fatalf("expected ErrUpdateInProgress after swap succeeded, got %v", err)
	}
}

func TestSwapFallbackAndRollback(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "desktap.exe")
	newPath := exePath + ".new"
	if err := os.WriteFile(exePath, []byte("MZ-current"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newPath, []byte("MZ-next"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Simulate second rename failing after first rename succeeded -> must roll back
	calls := 0
	err := swapExecutableFiles(exePath, newPath, os.Remove, func(oldpath, newpath string) error {
		calls++
		if calls == 2 {
			return errors.New("simulated second rename failure")
		}
		return os.Rename(oldpath, newpath)
	})
	if err == nil {
		t.Fatalf("expected error when second rename fails")
	}
	got, readErr := os.ReadFile(exePath)
	if readErr != nil || string(got) != "MZ-current" {
		t.Fatalf("expected rollback to restore MZ-current, got %q (err=%v)", string(got), readErr)
	}

	// Simulate stale .old locked (remove fails) -> must fall back to .old.<timestamp>
	if err := os.WriteFile(exePath+".old", []byte("locked"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = swapExecutableFiles(exePath, newPath, func(string) error {
		return errors.New("sharing violation on .old")
	}, os.Rename)
	if err != nil {
		t.Fatalf("expected fallback rename to succeed when .old is locked: %v", err)
	}
	gotAfter, _ := os.ReadFile(exePath)
	if string(gotAfter) != "MZ-next" {
		t.Fatalf("expected MZ-next after fallback swap, got %q", string(gotAfter))
	}
}

func TestConcurrentApplyReturnsInProgress(t *testing.T) {
	dir := t.TempDir()
	exePath := filepath.Join(dir, "desktap.exe")
	_ = os.WriteFile(exePath, []byte("MZ-old"), 0o755)

	started := make(chan struct{})
	release := make(chan struct{})
	payload := []byte("MZ-new-payload")
	sum := sha256Hex(payload)

	var once sync.Once
	var ts *httptest.Server
	ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/gilrub0/desktap-windows/releases/latest":
			once.Do(func() { close(started) })
			<-release
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v1.2.0",
				"assets": []map[string]any{
					{"name": "desktap.exe", "browser_download_url": ts.URL + "/dl/desktap.exe"},
					{"name": "SHA256SUMS.txt", "browser_download_url": ts.URL + "/dl/SHA256SUMS.txt"},
				},
			})
		case "/dl/SHA256SUMS.txt":
			_, _ = fmt.Fprintf(w, "%s  desktap.exe\n", sum)
		case "/dl/desktap.exe":
			_, _ = w.Write(payload)
		}
	}))
	defer ts.Close()

	upd := New(Config{
		CurrentVersion: "1.1.1",
		APIBase:        ts.URL,
		ExecutablePath: func() (string, error) { return exePath, nil },
	})

	errCh := make(chan error, 1)
	go func() {
		_, err := upd.DownloadAndApply(context.Background())
		errCh <- err
	}()

	<-started
	if _, err2 := upd.DownloadAndApply(context.Background()); !errors.Is(err2, ErrUpdateInProgress) {
		close(release)
		t.Fatalf("expected ErrUpdateInProgress on concurrent call, got %v", err2)
	}
	close(release)
	if err1 := <-errCh; err1 != nil {
		t.Fatalf("first DownloadAndApply failed: %v", err1)
	}
}
