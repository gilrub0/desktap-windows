package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultRepo    = "gilrub0/desktap-windows"
	DefaultAPIBase = "https://api.github.com"
	ExeAssetName   = "desktap.exe"
	SumsAssetName  = "SHA256SUMS.txt"

	maxChecksumBytes = 1 << 20   // 1 MiB
	maxBinaryBytes   = 128 << 20 // 128 MiB
)

var (
	ErrUpdateInProgress  = errors.New("an update is already in progress")
	ErrNoUpdateAvailable = errors.New("already running the latest version")
)

// Config configures the GitHub Release updater.
type Config struct {
	CurrentVersion string
	Repo           string
	APIBase        string
	HTTPClient     *http.Client
	ExecutablePath func() (string, error)
}

// CheckResult describes the latest GitHub Release relative to CurrentVersion.
type CheckResult struct {
	CurrentVersion  string `json:"currentVersion"`
	LatestVersion   string `json:"latestVersion"`
	TagName         string `json:"tagName"`
	UpdateAvailable bool   `json:"updateAvailable"`
	ReleaseURL      string `json:"releaseUrl"`
	ReleaseNotes    string `json:"releaseNotes"`
	AssetURL        string `json:"-"`
	ChecksumsURL    string `json:"-"`
}

// Updater checks GitHub Releases and applies verified binary updates in place.
type Updater struct {
	cfg      Config
	mu       sync.Mutex
	applying bool
	applied  bool
}

// New returns an Updater initialized with safe defaults.
func New(cfg Config) *Updater {
	if strings.TrimSpace(cfg.Repo) == "" {
		cfg.Repo = DefaultRepo
	}
	if strings.TrimSpace(cfg.APIBase) == "" {
		cfg.APIBase = DefaultAPIBase
	}
	cfg.APIBase = strings.TrimRight(cfg.APIBase, "/")
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 2 * time.Minute}
	}
	if cfg.ExecutablePath == nil {
		cfg.ExecutablePath = os.Executable
	}
	cfg.CurrentVersion = normalizeVersion(cfg.CurrentVersion)
	return &Updater{cfg: cfg}
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return v
}

// CompareVersions compares two semver-like strings (with optional leading 'v' and '-prerelease').
// Returns -1 if a < b, 0 if a == b, and +1 if a > b.
func CompareVersions(a, b string) int {
	aCore, aPre := splitVersion(a)
	bCore, bPre := splitVersion(b)

	maxLen := len(aCore)
	if len(bCore) > maxLen {
		maxLen = len(bCore)
	}
	for i := 0; i < maxLen; i++ {
		var av, bv int
		if i < len(aCore) {
			av = aCore[i]
		}
		if i < len(bCore) {
			bv = bCore[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}

	switch {
	case aPre == "" && bPre == "":
		return 0
	case aPre != "" && bPre == "":
		return -1
	case aPre == "" && bPre != "":
		return 1
	default:
		if aPre < bPre {
			return -1
		}
		if aPre > bPre {
			return 1
		}
		return 0
	}
}

func splitVersion(raw string) ([]int, string) {
	s := normalizeVersion(raw)
	if plus := strings.IndexByte(s, '+'); plus >= 0 {
		s = s[:plus]
	}
	var pre string
	if dash := strings.IndexByte(s, '-'); dash >= 0 {
		pre = s[dash+1:]
		s = s[:dash]
	}
	if s == "" {
		return []int{0}, pre
	}
	parts := strings.Split(s, ".")
	nums := make([]int, len(parts))
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err == nil {
			nums[i] = n
		}
	}
	return nums, pre
}

// ParseSHA256Sums extracts the lowercase 64-character hex SHA-256 digest for filename from SHA256SUMS.txt content.
func ParseSHA256Sums(content, filename string) (string, bool) {
	wantName := strings.ToLower(strings.TrimSpace(filename))
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(fields[0])
		if len(hash) != 64 {
			continue
		}
		if _, err := hex.DecodeString(hash); err != nil {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = filepath.Base(strings.ReplaceAll(name, `\`, `/`))
		if strings.ToLower(name) == wantName {
			return hash, true
		}
	}
	return "", false
}

// CleanupOldExecutable removes leftover .old / .old.<timestamp> binaries from a previous in-place update.
func CleanupOldExecutable(exePath string) {
	if strings.TrimSpace(exePath) == "" {
		var err error
		exePath, err = os.Executable()
		if err != nil || exePath == "" {
			return
		}
	}
	_ = os.Remove(exePath + ".old")
	if matches, err := filepath.Glob(exePath + ".old.*"); err == nil {
		for _, m := range matches {
			_ = os.Remove(m)
		}
	}
}

type githubRelease struct {
	TagName string `json:"tag_name"`
	HTMLURL string `json:"html_url"`
	Body    string `json:"body"`
	Assets  []struct {
		Name               string `json:"name"`
		BrowserDownloadURL string `json:"browser_download_url"`
	} `json:"assets"`
}

func (u *Updater) userAgent() string {
	ver := u.cfg.CurrentVersion
	if ver == "" {
		ver = "0.0.0"
	}
	return "DeskTap-Updater/" + ver
}

// Check queries GitHub's latest release endpoint and compares it against CurrentVersion.
func (u *Updater) Check(ctx context.Context) (CheckResult, error) {
	url := fmt.Sprintf("%s/repos/%s/releases/latest", u.cfg.APIBase, u.cfg.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return CheckResult{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", u.userAgent())

	resp, err := u.cfg.HTTPClient.Do(req)
	if err != nil {
		return CheckResult{}, fmt.Errorf("contact GitHub Releases: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return CheckResult{}, fmt.Errorf("GitHub Releases returned HTTP %d", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return CheckResult{}, fmt.Errorf("decode GitHub release: %w", err)
	}
	latest := normalizeVersion(rel.TagName)
	if latest == "" {
		return CheckResult{}, errors.New("GitHub release missing tag_name")
	}

	var exeURL, sumsURL string
	for _, a := range rel.Assets {
		switch {
		case strings.EqualFold(a.Name, ExeAssetName):
			exeURL = a.BrowserDownloadURL
		case strings.EqualFold(a.Name, SumsAssetName):
			sumsURL = a.BrowserDownloadURL
		}
	}

	avail := CompareVersions(latest, u.cfg.CurrentVersion) > 0
	if avail && exeURL == "" {
		return CheckResult{}, fmt.Errorf("release %s does not contain %s", rel.TagName, ExeAssetName)
	}

	return CheckResult{
		CurrentVersion:  u.cfg.CurrentVersion,
		LatestVersion:   latest,
		TagName:         rel.TagName,
		UpdateAvailable: avail,
		ReleaseURL:      rel.HTMLURL,
		ReleaseNotes:    rel.Body,
		AssetURL:        exeURL,
		ChecksumsURL:    sumsURL,
	}, nil
}

// DownloadAndApply checks for a newer release, verifies SHA-256 and PE header, and swaps the binary in place.
func (u *Updater) DownloadAndApply(ctx context.Context) (CheckResult, error) {
	u.mu.Lock()
	if u.applying || u.applied {
		u.mu.Unlock()
		return CheckResult{}, ErrUpdateInProgress
	}
	u.applying = true
	u.mu.Unlock()
	defer func() {
		u.mu.Lock()
		u.applying = false
		u.mu.Unlock()
	}()

	res, err := u.Check(ctx)
	if err != nil {
		return CheckResult{}, err
	}
	if !res.UpdateAvailable {
		return res, ErrNoUpdateAvailable
	}

	exePath, err := u.cfg.ExecutablePath()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return res, fmt.Errorf("resolve executable path: %w", err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(exePath); evalErr == nil && resolved != "" {
		exePath = resolved
	}

	if strings.TrimSpace(res.ChecksumsURL) == "" {
		return res, fmt.Errorf("release %s is missing %s for SHA-256 verification", res.TagName, SumsAssetName)
	}
	sumsText, err := u.fetchText(ctx, res.ChecksumsURL, maxChecksumBytes)
	if err != nil {
		return res, fmt.Errorf("download %s: %w", SumsAssetName, err)
	}
	wantSHA256, ok := ParseSHA256Sums(sumsText, ExeAssetName)
	if !ok {
		return res, fmt.Errorf("%s did not contain a valid SHA-256 entry for %s", SumsAssetName, ExeAssetName)
	}

	newPath := exePath + ".new"
	_ = os.Remove(newPath)
	gotSHA256, err := u.downloadBinary(ctx, res.AssetURL, newPath)
	if err != nil {
		_ = os.Remove(newPath)
		return res, err
	}
	if !strings.EqualFold(gotSHA256, wantSHA256) {
		_ = os.Remove(newPath)
		return res, fmt.Errorf("SHA-256 mismatch for %s: expected %s, got %s", ExeAssetName, wantSHA256, gotSHA256)
	}

	if err := swapExecutableFiles(exePath, newPath, os.Remove, os.Rename); err != nil {
		_ = os.Remove(newPath)
		return res, fmt.Errorf("replace executable: %w", err)
	}
	u.mu.Lock()
	u.applied = true
	u.mu.Unlock()
	return res, nil
}

func (u *Updater) fetchText(ctx context.Context, url string, maxBytes int64) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", u.userAgent())
	resp, err := u.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (u *Updater) downloadBinary(ctx context.Context, url, destPath string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", u.userAgent())
	resp, err := u.cfg.HTTPClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download %s: %w", ExeAssetName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download %s returned HTTP %d", ExeAssetName, resp.StatusCode)
	}

	out, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return "", err
	}

	hasher := sha256.New()
	header := make([]byte, 2)
	nHead, headErr := io.ReadFull(resp.Body, header)
	if headErr != nil || nHead < 2 || header[0] != 'M' || header[1] != 'Z' {
		out.Close()
		return "", errors.New("downloaded file is not a valid Windows executable (missing MZ header)")
	}
	if _, err := out.Write(header); err != nil {
		out.Close()
		return "", err
	}
	_, _ = hasher.Write(header)

	if _, err := io.Copy(io.MultiWriter(out, hasher), io.LimitReader(resp.Body, maxBinaryBytes)); err != nil {
		out.Close()
		return "", fmt.Errorf("stream %s: %w", ExeAssetName, err)
	}
	if err := out.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

func swapExecutableFiles(exePath, newPath string, removeFn func(string) error, renameFn func(string, string) error) error {
	oldPath := exePath + ".old"
	if _, err := os.Stat(oldPath); err == nil {
		if rmErr := removeFn(oldPath); rmErr != nil {
			oldPath = fmt.Sprintf("%s.old.%d", exePath, time.Now().UnixNano())
		}
	}

	if err := renameFn(exePath, oldPath); err != nil {
		return err
	}
	if err := renameFn(newPath, exePath); err != nil {
		_ = renameFn(oldPath, exePath)
		return err
	}
	return nil
}
