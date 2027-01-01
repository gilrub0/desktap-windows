//go:build windows

package installer

import (
	"strings"
	"testing"
)

func TestBuildInstallArgsAndPowerShell(t *testing.T) {
	opts := Options{
		Port:       8765,
		TargetDir:  `C:\Users\Test User\AppData\Local\DeskTap`,
		TargetUser: `PC\Test User`,
		NoLaunch:   true,
	}
	args := BuildInstallArgs(opts)
	joined := joinWinArgs(args)
	if !strings.Contains(joined, "--install") || !strings.Contains(joined, "--port 8765") || !strings.Contains(joined, "--no-launch") {
		t.Fatalf("unexpected joined args: %s", joined)
	}
	if !strings.Contains(joined, `"C:\Users\Test User\AppData\Local\DeskTap"`) {
		t.Fatalf("expected quoted TargetDir in args: %s", joined)
	}

	ps := buildInstallPowerShell(`C:\Users\O'Brien\DeskTap\desktap.exe`, `C:\Users\O'Brien\DeskTap`, `PC\O'Brien`, 8765, true)
	if !strings.Contains(ps, `O''Brien`) {
		t.Fatalf("expected single quotes escaped in PowerShell script")
	}
	if !strings.Contains(ps, `--autostart --port $port`) {
		t.Fatalf("expected --autostart flag in scheduled task argument")
	}
	if !strings.Contains(ps, `-Profile Private`) {
		t.Fatalf("expected Private firewall profile")
	}
}

func TestEncodeUTF16LEBase64(t *testing.T) {
	// "hi" in UTF-16LE is 0x68 0x00 0x69 0x00 -> base64 "aABpAA=="
	got := encodeUTF16LEBase64("hi")
	if got != "aABpAA==" {
		t.Fatalf("encodeUTF16LEBase64(\"hi\") = %q, want \"aABpAA==\"", got)
	}
}
