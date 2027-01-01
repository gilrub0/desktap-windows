//go:build windows

package installer

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"desktap/internal/config"
)

const (
	TaskName         = "DeskTapHost"
	FirewallRuleName = "DeskTap LAN Host"

	mbOK           = 0x00000000
	mbYesNo        = 0x00000004
	mbYesNoCancel  = 0x00000003
	mbIconError    = 0x00000010
	mbIconQuestion = 0x00000020
	mbIconWarning  = 0x00000030
	mbIconInfo     = 0x00000040
	mbSetFg        = 0x00010000

	idYes    = 6
	idNo     = 7
	idCancel = 2

	tokenQuery              = 0x0008
	tokenElevationCls       = 20
	createNoWindow          = 0x08000000
	movefileDelayUntilReboot = 0x00000004
)

var (
	advapi32                = syscall.NewLazyDLL("advapi32.dll")
	shell32                 = syscall.NewLazyDLL("shell32.dll")
	user32                  = syscall.NewLazyDLL("user32.dll")
	kernel32Inst            = syscall.NewLazyDLL("kernel32.dll")
	procOpenProcessToken    = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation = advapi32.NewProc("GetTokenInformation")
	procShellExecuteW       = shell32.NewProc("ShellExecuteW")
	procMessageBoxW         = user32.NewProc("MessageBoxW")
	procMoveFileExW         = kernel32Inst.NewProc("MoveFileExW")
)

// Choice represents the user's answer to the first-run setup prompt.
type Choice int

const (
	ChoiceInstall Choice = iota
	ChoicePortable
	ChoiceCancel
)

// Options holds target installation details passed across UAC elevation.
type Options struct {
	Port           int
	TargetDir      string
	TargetUser     string
	NoLaunch       bool
	InstallVBCable bool
}

// DefaultOptions resolves the current user's AppData\Local\DeskTap and DOMAIN\User.
func DefaultOptions(port int) Options {
	if port <= 0 {
		port = config.Default().Port
	}
	user := os.Getenv("USERNAME")
	if domain := os.Getenv("USERDOMAIN"); domain != "" && user != "" {
		user = domain + `\` + user
	}
	return Options{
		Port:       port,
		TargetDir:  config.DataDir(),
		TargetUser: user,
	}
}

// InstalledExePath returns %LOCALAPPDATA%\DeskTap\desktap.exe (or inside targetDir if specified).
func InstalledExePath(targetDir string) string {
	if targetDir == "" {
		targetDir = config.DataDir()
	}
	return filepath.Join(targetDir, "desktap.exe")
}

// IsRunningFromInstallDir returns true if the current executable is running from %LOCALAPPDATA%\DeskTap\desktap.exe.
func IsRunningFromInstallDir() bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	exeClean, _ := filepath.EvalSymlinks(exe)
	if exeClean == "" {
		exeClean = exe
	}
	target := InstalledExePath("")
	targetClean, _ := filepath.EvalSymlinks(target)
	if targetClean == "" {
		targetClean = target
	}
	return strings.EqualFold(filepath.Clean(exeClean), filepath.Clean(targetClean))
}

// IsInstalled returns true if the installed DeskTap binary exists in %LOCALAPPDATA%\DeskTap.
func IsInstalled() bool {
	_, err := os.Stat(InstalledExePath(""))
	return err == nil
}

// IsElevated checks whether the current process has Administrator privileges.
func IsElevated() bool {
	hProc, err := syscall.GetCurrentProcess()
	if err != nil {
		return false
	}
	var token syscall.Token
	r, _, _ := procOpenProcessToken.Call(uintptr(hProc), tokenQuery, uintptr(unsafe.Pointer(&token)))
	if r == 0 {
		return false
	}
	defer token.Close()

	var elevation uint32
	var outLen uint32
	r, _, _ = procGetTokenInformation.Call(
		uintptr(token),
		tokenElevationCls,
		uintptr(unsafe.Pointer(&elevation)),
		unsafe.Sizeof(elevation),
		uintptr(unsafe.Pointer(&outLen)),
	)
	return r != 0 && elevation != 0
}

// PromptFirstRun is a fallback MessageBox prompt if the native setup dialog cannot open.
func PromptFirstRun() Choice {
	title := "DeskTap Setup"
	body := "Install DeskTap to start automatically with Windows? (Recommended)\n\n" +
		"• Yes — Install to AppData, enable elevated autostart at login (so it can control Admin windows), allow Private-LAN firewall access, and launch.\n" +
		"• No — Run once in portable mode without installing.\n" +
		"• Cancel — Exit."
	res := messageBox(title, body, mbYesNoCancel|mbIconQuestion|mbSetFg)
	switch res {
	case idYes:
		return ChoiceInstall
	case idNo:
		return ChoicePortable
	default:
		return ChoiceCancel
	}
}

// ConfirmUninstall asks the user to confirm removing DeskTap's autostart service, firewall rule, and installed binary.
func ConfirmUninstall() bool {
	title := "Uninstall DeskTap"
	body := "Remove DeskTap's Windows autostart task, Private-LAN firewall rule, and installed binary?\n\n" +
		"DeskTap will stop immediately."
	return messageBox(title, body, mbYesNo|mbIconWarning|mbSetFg) == idYes
}

// ConfirmUpdate asks the user whether to download, verify, and restart into a newly available release.
func ConfirmUpdate(currentVer, latestVer string) bool {
	title := "DeskTap Update Available"
	body := fmt.Sprintf(
		"DeskTap v%s is available on GitHub (current: v%s).\n\nDownload, verify SHA-256, and restart DeskTap now?",
		latestVer, currentVer,
	)
	return messageBox(title, body, mbYesNo|mbIconQuestion|mbSetFg) == idYes
}

// ShowInfo displays a native Windows info dialog.
func ShowInfo(title, body string) {
	messageBox(title, body, mbOK|mbIconInfo|mbSetFg)
}

// ShowError displays a native Windows error dialog.
func ShowError(title, body string) {
	messageBox(title, body, mbOK|mbIconError|mbSetFg)
}

func messageBox(title, body string, flags uint32) int {
	t, _ := syscall.UTF16PtrFromString(title)
	b, _ := syscall.UTF16PtrFromString(body)
	r, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(b)), uintptr(unsafe.Pointer(t)), uintptr(flags))
	return int(r)
}

// RelaunchElevated invokes the current executable with UAC ("runas") and the supplied arguments.
func RelaunchElevated(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verbPtr, _ := syscall.UTF16PtrFromString("runas")
	exePtr, _ := syscall.UTF16PtrFromString(exe)
	paramStr := joinWinArgs(args)
	paramPtr, _ := syscall.UTF16PtrFromString(paramStr)
	dirPtr, _ := syscall.UTF16PtrFromString(filepath.Dir(exe))

	r, _, err := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(exePtr)),
		uintptr(unsafe.Pointer(paramPtr)),
		uintptr(unsafe.Pointer(dirPtr)),
		1, // SW_SHOWNORMAL
	)
	if r <= 32 {
		return fmt.Errorf("elevation cancelled or failed (code %d): %w", r, err)
	}
	return nil
}

// BuildInstallArgs constructs the CLI flags passed when re-launching elevated for --install.
func BuildInstallArgs(opts Options) []string {
	args := []string{
		"--install",
		"--port", fmt.Sprintf("%d", opts.Port),
	}
	if opts.TargetDir != "" {
		args = append(args, "--target-dir", opts.TargetDir)
	}
	if opts.TargetUser != "" {
		args = append(args, "--target-user", opts.TargetUser)
	}
	if opts.NoLaunch {
		args = append(args, "--no-launch")
	}
	if opts.InstallVBCable {
		args = append(args, "--with-vbcable")
	}
	return args
}

// BuildUninstallArgs constructs the CLI flags passed when re-launching elevated for --uninstall.
func BuildUninstallArgs(targetDir string) []string {
	args := []string{"--uninstall"}
	if targetDir != "" {
		args = append(args, "--target-dir", targetDir)
	}
	return args
}

// Install installs DeskTap into TargetDir, registers the elevated logon task via schtasks.exe,
// configures the Private-LAN firewall rule via netsh.exe, optionally installs VB-CABLE,
// and launches DeskTap showing the Connect QR window.
func Install(opts Options) (elevatedRelaunch bool, err error) {
	if opts.Port <= 0 {
		opts.Port = config.Default().Port
	}
	if opts.TargetDir == "" {
		opts.TargetDir = config.DataDir()
	}
	if opts.TargetUser == "" {
		opts.TargetUser = DefaultOptions(opts.Port).TargetUser
	}

	if !IsElevated() {
		if err := RelaunchElevated(BuildInstallArgs(opts)); err != nil {
			return false, err
		}
		return true, nil
	}

	srcExe, err := os.Executable()
	if err != nil {
		return false, fmt.Errorf("locate executable: %w", err)
	}
	targetExe := InstalledExePath(opts.TargetDir)

	// Stop any other running DeskTap process before overwriting binary
	stopOtherInstances(os.Getpid())
	time.Sleep(350 * time.Millisecond)

	if err := os.MkdirAll(opts.TargetDir, 0o755); err != nil {
		return false, fmt.Errorf("create install directory: %w", err)
	}
	if !strings.EqualFold(filepath.Clean(srcExe), filepath.Clean(targetExe)) {
		if err := copyFile(srcExe, targetExe); err != nil {
			return false, fmt.Errorf("copy binary to %s: %w", targetExe, err)
		}
	}

	if err := registerScheduledTask(targetExe, opts.TargetDir, opts.TargetUser, opts.Port); err != nil {
		return false, err
	}

	if err := configureFirewallRule(targetExe, opts.Port); err != nil {
		return false, err
	}

	if opts.InstallVBCable {
		if vbErr := InstallVBCable(); vbErr != nil {
			ShowError("VB-Audio Virtual Cable", fmt.Sprintf("DeskTap was installed, but installing VB-CABLE failed:\n%v\n\nYou can install it later from DeskTap Settings or the System Tray menu.", vbErr))
		}
	}

	if !opts.NoLaunch {
		_, _ = runHidden("schtasks.exe", "/Run", "/TN", TaskName)
		time.Sleep(900 * time.Millisecond)
		cmd := exec.Command(targetExe, "--show-qr")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
		_ = cmd.Start()
	}

	return false, nil
}

// Uninstall stops DeskTap, removes the Scheduled Task and Windows Firewall rule, and deletes the installed binary.
func Uninstall(targetDir string) (elevatedRelaunch bool, err error) {
	if targetDir == "" {
		targetDir = config.DataDir()
	}
	if !IsElevated() {
		if err := RelaunchElevated(BuildUninstallArgs(targetDir)); err != nil {
			return false, err
		}
		return true, nil
	}

	targetExe := InstalledExePath(targetDir)
	stopOtherInstances(os.Getpid())
	time.Sleep(300 * time.Millisecond)

	_, _ = runHidden("schtasks.exe", "/Delete", "/TN", TaskName, "/F")
	_, _ = runHidden("netsh.exe", "advfirewall", "firewall", "delete", "rule", "name="+FirewallRuleName)

	// Delete the installed binary (or schedule clean removal on next reboot via standard Win32 MoveFileExW)
	srcExe, _ := os.Executable()
	if strings.EqualFold(filepath.Clean(srcExe), filepath.Clean(targetExe)) {
		scheduleDeleteOnReboot(targetExe)
	} else {
		_ = os.Remove(targetExe)
	}

	return false, nil
}

// BuildRelaunchArgs returns the direct CLI flags used when starting an updated DeskTap binary.
func BuildRelaunchArgs(port int, headless bool, isInstalledDir bool) []string {
	if port <= 0 {
		port = config.Default().Port
	}
	portStr := fmt.Sprintf("%d", port)
	switch {
	case headless:
		return []string{"--headless", "--port", portStr}
	case isInstalledDir:
		return []string{"--autostart", "--port", portStr}
	default:
		return []string{"--portable", "--port", portStr}
	}
}

// RelaunchUpdatedBinary launches the newly swapped DeskTap executable after an in-place update.
// When running from the installed directory, it prefers starting the Scheduled Task so HighestAvailable
// elevation is preserved without any UAC prompt, falling back to direct execution if the task is absent.
func RelaunchUpdatedBinary(port int, headless bool) error {
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("locate updated executable: %w", err)
	}
	if resolved, evalErr := filepath.EvalSymlinks(exe); evalErr == nil && resolved != "" {
		exe = resolved
	}

	inInstallDir := IsRunningFromInstallDir()
	if !headless && inInstallDir {
		if _, taskErr := runHidden("schtasks.exe", "/Run", "/TN", TaskName); taskErr == nil {
			return nil
		}
	}

	args := BuildRelaunchArgs(port, headless, inInstallDir)
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	return cmd.Start()
}

func stopOtherInstances(selfPID int) {
	_, _ = runHidden("taskkill.exe", "/F", "/FI", fmt.Sprintf("PID ne %d", selfPID), "/IM", "desktap.exe")
}

func registerScheduledTask(targetExe, targetDir, targetUser string, port int) error {
	xmlContent := buildTaskXML(targetExe, targetDir, targetUser, port)
	tmpFile, err := os.CreateTemp("", "desktap-task-*.xml")
	if err != nil {
		return fmt.Errorf("create task xml: %w", err)
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	// Windows Task Scheduler XML expects UTF-16 LE with BOM
	u16 := encodeUTF16LEWithBOM(xmlContent)
	if _, err := tmpFile.Write(u16); err != nil {
		tmpFile.Close()
		return fmt.Errorf("write task xml: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}

	out, err := runHidden("schtasks.exe", "/Create", "/TN", TaskName, "/XML", tmpPath, "/F")
	if err != nil {
		return fmt.Errorf("register scheduled task failed: %w\n%s", err, strings.TrimSpace(out))
	}
	return nil
}

func buildTaskXML(targetExe, targetDir, targetUser string, port int) string {
	esc := func(s string) string {
		var buf bytes.Buffer
		_ = xml.EscapeText(&buf, []byte(s))
		return buf.String()
	}
	userBlock := ""
	principalUser := ""
	if strings.TrimSpace(targetUser) != "" {
		userBlock = fmt.Sprintf("\n      <UserId>%s</UserId>", esc(targetUser))
		principalUser = fmt.Sprintf("\n      <UserId>%s</UserId>", esc(targetUser))
	}
	args := fmt.Sprintf("--autostart --port %d", port)
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>DeskTap elevated LAN keyboard, trackpad, and microphone host (starts automatically at Windows login).</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>%s
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">%s
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <WakeToRun>false</WakeToRun>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>3</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>%s</Command>
      <Arguments>%s</Arguments>
      <WorkingDirectory>%s</WorkingDirectory>
    </Exec>
  </Actions>
</Task>
`, userBlock, principalUser, esc(targetExe), esc(args), esc(targetDir))
}

func configureFirewallRule(targetExe string, port int) error {
	_, _ = runHidden("netsh.exe", "advfirewall", "firewall", "delete", "rule", "name="+FirewallRuleName)
	out, err := runHidden(
		"netsh.exe", "advfirewall", "firewall", "add", "rule",
		"name="+FirewallRuleName,
		"dir=in",
		"action=allow",
		"protocol=TCP",
		fmt.Sprintf("localport=%d", port),
		"program="+targetExe,
		"profile=private",
		"description=Allow phone devices on Private LAN networks to reach DeskTap.",
	)
	if err != nil {
		return fmt.Errorf("configure firewall rule failed: %w\n%s", err, strings.TrimSpace(out))
	}
	return nil
}

func runHidden(bin string, args ...string) (string, error) {
	cmd := exec.Command(bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

func encodeUTF16LEWithBOM(s string) []byte {
	u16 := utf16.Encode([]rune(s))
	out := make([]byte, 2+len(u16)*2)
	out[0] = 0xFF
	out[1] = 0xFE
	for i, v := range u16 {
		out[2+i*2] = byte(v)
		out[2+i*2+1] = byte(v >> 8)
	}
	return out
}

func scheduleDeleteOnReboot(targetExe string) {
	p, err := syscall.UTF16PtrFromString(targetExe)
	if err != nil {
		return
	}
	procMoveFileExW.Call(uintptr(unsafe.Pointer(p)), 0, movefileDelayUntilReboot)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func joinWinArgs(args []string) string {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = syscall.EscapeArg(a)
	}
	return strings.Join(quoted, " ")
}
