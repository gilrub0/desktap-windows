//go:build windows

package installer

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestBuildInstallArgsAndTaskXML(t *testing.T) {
	opts := Options{
		Port:           8765,
		TargetDir:      `C:\Users\Test User\AppData\Local\DeskTap`,
		TargetUser:     `PC\Test User`,
		NoLaunch:       true,
		InstallVBCable: true,
	}
	args := BuildInstallArgs(opts)
	joined := joinWinArgs(args)
	for _, want := range []string{"--install", "--port 8765", "--no-launch", "--with-vbcable"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected %q in joined args: %s", want, joined)
		}
	}
	if !strings.Contains(joined, `"C:\Users\Test User\AppData\Local\DeskTap"`) {
		t.Fatalf("expected quoted TargetDir in args: %s", joined)
	}

	taskXML := buildTaskXML(`C:\Users\A&B\DeskTap\desktap.exe`, `C:\Users\A&B\DeskTap`, `PC\A&B`, 8765)
	if !strings.Contains(taskXML, `A&amp;B`) {
		t.Fatalf("expected XML-escaped ampersand in task XML")
	}
	if !strings.Contains(taskXML, `<RunLevel>HighestAvailable</RunLevel>`) {
		t.Fatalf("expected HighestAvailable RunLevel in task XML")
	}
	if !strings.Contains(taskXML, `<Arguments>--autostart --port 8765</Arguments>`) {
		t.Fatalf("expected --autostart --port 8765 in task XML")
	}
	// Verify the XML parses cleanly (replace UTF-16 header with UTF-8 for in-memory Go xml.Unmarshal)
	var parsed any
	utf8XML := strings.Replace(taskXML, `encoding="UTF-16"`, `encoding="UTF-8"`, 1)
	if err := xml.Unmarshal([]byte(utf8XML), &parsed); err != nil {
		t.Fatalf("generated task XML is invalid: %v", err)
	}
}

func TestEncodeUTF16LEWithBOM(t *testing.T) {
	got := encodeUTF16LEWithBOM("hi")
	want := []byte{0xFF, 0xFE, 'h', 0x00, 'i', 0x00}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("byte[%d] = 0x%X, want 0x%X", i, got[i], want[i])
		}
	}
}

func TestBuildRelaunchArgs(t *testing.T) {
	if got := strings.Join(BuildRelaunchArgs(8765, true, false), " "); got != "--headless --port 8765" {
		t.Fatalf("headless args = %q", got)
	}
	if got := strings.Join(BuildRelaunchArgs(8765, false, true), " "); got != "--autostart --port 8765" {
		t.Fatalf("installed fallback args = %q", got)
	}
	if got := strings.Join(BuildRelaunchArgs(8765, false, false), " "); got != "--portable --port 8765" {
		t.Fatalf("portable args = %q", got)
	}
}
