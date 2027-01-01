//go:build windows

package audio

import (
	"testing"
	"unsafe"
)

func TestWinMMStructSizes(t *testing.T) {
	if unsafe.Sizeof(uintptr(0)) == 8 {
		if got := unsafe.Sizeof(waveHdr{}); got != 48 {
			t.Fatalf("sizeof(waveHdr) = %d, want 48", got)
		}
		if got := unsafe.Sizeof(waveOutCapsW{}); got != 84 {
			t.Fatalf("sizeof(waveOutCapsW) = %d, want 84", got)
		}
	}
}

func TestVBCableDetectionHelper(t *testing.T) {
	if !IsVBCableInputName("CABLE Input (VB-Audio Virtual Cable)") {
		t.Fatalf("expected CABLE Input to match")
	}
	if IsVBCableInputName("Speakers (Realtek High Definition Audio)") {
		t.Fatalf("did not expect Realtek speakers to match VB-CABLE")
	}
	// Smoke-test real enumeration (should not panic on any Windows host)
	_ = ListOutputDevices()
}
