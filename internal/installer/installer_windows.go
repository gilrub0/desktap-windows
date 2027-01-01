//go:build windows

package installer

import (
	"bytes"
	"encoding/base64"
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

	mbOK          = 0x00000000
	mbYesNo       = 0x00000004
	mbYesNoCancel = 0x00000003
	mbIconError   = 0x00000010
	mbIconQuestion = 0x00000020
	mbIconWarning = 0x00000030
	mbIconInfo    = 0x00000040
	mbSetFg       = 0x00010000

	idYes    = 6
	idNo     = 7
	idCancel = 2

	tokenQuery        = 0x0008
	tokenElevationCls = 20
	createNoWindow    = 0x08000000
)

var (
	advapi32                = syscall.NewLazyDLL("advapi32.dll")
	shell32                 = syscall.NewLazyDLL("shell32.dll")
	user32                  = syscall.NewLazyDLL("user32.dll")
	procOpenProcessToken    = advapi32.NewProc("OpenProcessToken")
	procGetTokenInformation = advapi32.NewProc("GetTokenInformation")
	procShellExecuteW       = shell32.NewProc("ShellExecuteW")
	procMessageBoxW         = user32.NewProc("MessageBoxW")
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

// PromptFirstRun asks a user who double-clicked a standalone desktap.exe whether to install or run portably.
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

// Install installs DeskTap into TargetDir, registers the elevated logon task, configures
// the Private-LAN firewall rule, and launches DeskTap showing the Connect QR window.
// If not elevated, it triggers UAC elevation and returns (true, nil).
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

	// Register elevated Scheduled Task + Private-LAN Windows Firewall rule via hidden PowerShell
	psScript := buildInstallPowerShell(targetExe, opts.TargetDir, opts.TargetUser, opts.Port, !opts.NoLaunch)
	if out, err := runHiddenPowerShell(psScript); err != nil {
		return false, fmt.Errorf("service registration failed: %w\n%s", err, strings.TrimSpace(out))
	}

	if opts.InstallVBCable {
		if vbErr := InstallVBCable(); vbErr != nil {
			ShowError("VB-Audio Virtual Cable", fmt.Sprintf("DeskTap was installed, but installing VB-CABLE failed:\n%v\n\nYou can install it later from DeskTap Settings or the System Tray menu.", vbErr))
		}
	}

	if !opts.NoLaunch {
		// Give the Scheduled Task instance a moment to initialize its tray window, then pop open QR
		time.Sleep(900 * time.Millisecond)
		cmd := exec.Command(targetExe, "--show-qr")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
		_ = cmd.Start()
	}

	return false, nil
}

// Uninstall stops DeskTap, removes the Scheduled Task and Windows Firewall rule, and deletes the installed binary.
// If not elevated, it triggers UAC elevation and returns (true, nil).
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

	psScript := buildUninstallPowerShell()
	if out, err := runHiddenPowerShell(psScript); err != nil {
		return false, fmt.Errorf("uninstall failed: %w\n%s", err, strings.TrimSpace(out))
	}

	// Delete the installed binary (use delayed self-delete if we are running from it)
	srcExe, _ := os.Executable()
	if strings.EqualFold(filepath.Clean(srcExe), filepath.Clean(targetExe)) {
		scheduleSelfDelete(targetExe)
	} else {
		_ = os.Remove(targetExe)
	}

	return false, nil
}

func stopOtherInstances(selfPID int) {
	script := fmt.Sprintf(
		`Get-Process -Name 'desktap' -ErrorAction SilentlyContinue | Where-Object { $_.Id -ne %d } | Stop-Process -Force -ErrorAction SilentlyContinue`,
		selfPID,
	)
	_, _ = runHiddenPowerShell(script)
}

func buildInstallPowerShell(targetExe, targetDir, targetUser string, port int, startTask bool) string {
	esc := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
	startLine := ""
	if startTask {
		startLine = fmt.Sprintf("Start-ScheduledTask -TaskName '%s'\n", esc(TaskName))
	}
	userExpr := fmt.Sprintf("'%s'", esc(targetUser))
	if strings.TrimSpace(targetUser) == "" {
		userExpr = "[System.Security.Principal.WindowsIdentity]::GetCurrent().Name"
	}

	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$targetExe = '%s'
$targetDir = '%s'
$taskName = '%s'
$fwName = '%s'
$port = %d
$user = %s

$action = New-ScheduledTaskAction -Execute $targetExe -Argument "--autostart --port $port" -WorkingDirectory $targetDir
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $user
$principal = New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Highest
$settings = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit ([TimeSpan]::Zero) -MultipleInstances IgnoreNew -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)

if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) {
  Unregister-ScheduledTask -TaskName $taskName -Confirm:$false
}
Register-ScheduledTask -TaskName $taskName -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Description 'DeskTap elevated LAN keyboard & trackpad host (starts automatically at Windows login).' | Out-Null

Get-NetFirewallRule -DisplayName $fwName -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
New-NetFirewallRule -DisplayName $fwName -Direction Inbound -Action Allow -Protocol TCP -LocalPort $port -Program $targetExe -Profile Private -Description 'Allow phone devices on Private LAN networks to reach DeskTap.' | Out-Null
%s`, esc(targetExe), esc(targetDir), esc(TaskName), esc(FirewallRuleName), port, userExpr, startLine)
}

func buildUninstallPowerShell() string {
	esc := func(s string) string { return strings.ReplaceAll(s, "'", "''") }
	return fmt.Sprintf(`$ErrorActionPreference = 'Stop'
$taskName = '%s'
$fwName = '%s'
if (Get-ScheduledTask -TaskName $taskName -ErrorAction SilentlyContinue) {
  Unregister-ScheduledTask -TaskName $taskName -Confirm:$false
}
Get-NetFirewallRule -DisplayName $fwName -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
`, esc(TaskName), esc(FirewallRuleName))
}

func runHiddenPowerShell(script string) (string, error) {
	encoded := encodeUTF16LEBase64(script)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", encoded)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

func encodeUTF16LEBase64(s string) string {
	u16 := utf16.Encode([]rune(s))
	raw := make([]byte, len(u16)*2)
	for i, v := range u16 {
		raw[i*2] = byte(v)
		raw[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

func scheduleSelfDelete(targetExe string) {
	escaped := strings.ReplaceAll(targetExe, `"`, `""`)
	cmdLine := fmt.Sprintf(`timeout /t 2 /nobreak >nul & del /f /q "%s"`, escaped)
	cmd := exec.Command("cmd.exe", "/C", cmdLine)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	_ = cmd.Start()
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
