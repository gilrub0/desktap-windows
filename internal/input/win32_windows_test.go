//go:build windows

package input

import (
	"testing"
	"unsafe"
)

func TestWin32InputStructSize(t *testing.T) {
	// On 64-bit Windows, sizeof(INPUT) MUST be 40 bytes for user32.SendInput to succeed.
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(rawMouseInput{}); got != 40 {
			t.Fatalf("sizeof(rawMouseInput) = %d, want 40", got)
		}
		if got := unsafe.Sizeof(rawKeybdInput{}); got != 40 {
			t.Fatalf("sizeof(rawKeybdInput) = %d, want 40", got)
		}
	}
}

func TestLookupKey(t *testing.T) {
	cases := []struct {
		name     string
		wantVK   uint16
		extended bool
	}{
		{"enter", 0x0D, false},
		{"ArrowUp", 0x26, true},
		{"VolumeUp", 0xAF, true},
		{"win", 0x5B, true},
		{"c", 'C', false},
		{"5", '5', false},
		{"f12", 0x7B, false},
	}
	for _, tc := range cases {
		spec, ok := LookupKey(tc.name)
		if !ok {
			t.Fatalf("LookupKey(%q) returned false", tc.name)
		}
		if spec.VK != tc.wantVK || spec.Extended != tc.extended {
			t.Fatalf("LookupKey(%q) = %+v, want VK=0x%X extended=%v", tc.name, spec, tc.wantVK, tc.extended)
		}
	}
}
