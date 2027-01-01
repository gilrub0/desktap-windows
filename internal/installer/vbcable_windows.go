//go:build windows

package installer

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var vbCableZipRe = regexp.MustCompile(`https://download\.vb-audio\.com/Download_CABLE/VBCABLE_Driver_Pack\d+\.zip`)

var fallbackVBCableURLs = []string{
	"https://download.vb-audio.com/Download_CABLE/VBCABLE_Driver_Pack46.zip",
	"https://download.vb-audio.com/Download_CABLE/VBCABLE_Driver_Pack45.zip",
}

// InstallVBCable downloads and installs the official VB-Audio Virtual Cable driver
// so Windows exposes a real virtual microphone endpoint for DeskTap.
// Must be invoked from an elevated process (or use InstallVBCableElevated).
func InstallVBCable() error {
	if !IsElevated() {
		return RelaunchElevated([]string{"--install-vbcable"})
	}

	tmpDir, err := os.MkdirTemp("", "desktap-vbcable-*")
	if err != nil {
		return fmt.Errorf("create temp folder: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	zipPath := filepath.Join(tmpDir, "vbcable.zip")
	if err := downloadVBCableZip(zipPath); err != nil {
		return err
	}

	extractDir := filepath.Join(tmpDir, "pack")
	if err := unzipFile(zipPath, extractDir); err != nil {
		return fmt.Errorf("extract VB-CABLE package: %w", err)
	}

	setupExe := findSetupExe(extractDir)
	if setupExe == "" {
		return fmt.Errorf("VBCABLE_Setup_x64.exe not found inside downloaded package")
	}

	// Try unattended switch (-i -h) first; if it fails, run the standard installer GUI
	cmd := exec.Command(setupExe, "-i", "-h")
	cmd.Dir = filepath.Dir(setupExe)
	if err := cmd.Run(); err != nil {
		cmdUI := exec.Command(setupExe)
		cmdUI.Dir = filepath.Dir(setupExe)
		if err2 := cmdUI.Run(); err2 != nil {
			return fmt.Errorf("VB-CABLE installer exited with error: %w", err2)
		}
	}
	return nil
}

// InstallVBCableElevated installs VB-CABLE directly if elevated, or triggers UAC elevation.
func InstallVBCableElevated() (elevatedRelaunch bool, err error) {
	if !IsElevated() {
		if err := RelaunchElevated([]string{"--install-vbcable"}); err != nil {
			return false, err
		}
		return true, nil
	}
	return false, InstallVBCable()
}

func downloadVBCableZip(destPath string) error {
	client := &http.Client{Timeout: 60 * time.Second}

	candidates := make([]string, 0, 4)
	// Try discovering the latest download URL from VB-Audio's official page first
	if resp, err := client.Get("https://vb-audio.com/Cable/"); err == nil {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		resp.Body.Close()
		if match := vbCableZipRe.FindString(string(body)); match != "" {
			candidates = append(candidates, match)
		}
	}
	for _, fb := range fallbackVBCableURLs {
		dup := false
		for _, c := range candidates {
			if c == fb {
				dup = true
				break
			}
		}
		if !dup {
			candidates = append(candidates, fb)
		}
	}

	var lastErr error
	for _, dlURL := range candidates {
		req, err := http.NewRequest(http.MethodGet, dlURL, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", "DeskTap-Installer/1.1")
		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP %d downloading %s", resp.StatusCode, dlURL)
			continue
		}
		out, err := os.Create(destPath)
		if err != nil {
			resp.Body.Close()
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(resp.Body, 64*1024*1024))
		resp.Body.Close()
		closeErr := out.Close()
		if copyErr != nil || closeErr != nil || written < 100*1024 {
			lastErr = fmt.Errorf("incomplete download from %s", dlURL)
			continue
		}
		return nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("could not download VB-Audio Virtual Cable")
	}
	return fmt.Errorf("download VB-CABLE failed: %w", lastErr)
}

func unzipFile(zipPath, destDir string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	cleanDest := filepath.Clean(destDir) + string(os.PathSeparator)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return err
	}

	for _, f := range r.File {
		target := filepath.Join(destDir, f.Name)
		if !strings.HasPrefix(filepath.Clean(target)+string(os.PathSeparator), cleanDest) && filepath.Clean(target) != filepath.Clean(destDir) {
			continue // Prevent zip slip
		}
		if f.FileInfo().IsDir() {
			_ = os.MkdirAll(target, 0o755)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, io.LimitReader(in, 64*1024*1024))
		in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	return nil
}

func findSetupExe(root string) string {
	var fallback string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		name := strings.ToLower(d.Name())
		if name == "vbcable_setup_x64.exe" {
			fallback = path
			return filepath.SkipAll
		}
		if name == "vbcable_setup.exe" && fallback == "" {
			fallback = path
		}
		return nil
	})
	return fallback
}
