//go:build windows

package audio

import (
	"fmt"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	waveFormatPCM  = 1
	whdrDone       = 0x00000001
	whdrPrepared   = 0x00000002
	mmSysErrNoErr  = 0
	heapZeroMemory = 0x00000008

	numRingSlots  = 16
	maxSlotBytes  = 16384 // Supports up to ~170ms single PCM chunk at 48kHz mono 16-bit
)

var (
	winmm                      = syscall.NewLazyDLL("winmm.dll")
	kernel32                   = syscall.NewLazyDLL("kernel32.dll")
	procWaveOutGetNumDevs      = winmm.NewProc("waveOutGetNumDevs")
	procWaveOutGetDevCapsW     = winmm.NewProc("waveOutGetDevCapsW")
	procWaveOutOpen            = winmm.NewProc("waveOutOpen")
	procWaveOutPrepareHeader   = winmm.NewProc("waveOutPrepareHeader")
	procWaveOutUnprepareHeader = winmm.NewProc("waveOutUnprepareHeader")
	procWaveOutWrite           = winmm.NewProc("waveOutWrite")
	procWaveOutReset           = winmm.NewProc("waveOutReset")
	procWaveOutClose           = winmm.NewProc("waveOutClose")
	procGetProcessHeap         = kernel32.NewProc("GetProcessHeap")
	procHeapAlloc              = kernel32.NewProc("HeapAlloc")
	procHeapFree               = kernel32.NewProc("HeapFree")
)

type waveFormatEx struct {
	wFormatTag      uint16
	nChannels       uint16
	nSamplesPerSec  uint32
	nAvgBytesPerSec uint32
	nBlockAlign     uint16
	wBitsPerSample  uint16
	cbSize          uint16
}

type waveHdr struct {
	lpData          uintptr
	dwBufferLength  uint32
	dwBytesRecorded uint32
	dwUser          uintptr
	dwFlags         uint32
	dwLoops         uint32
	lpNext          uintptr
	reserved        uintptr
}

type waveOutCapsW struct {
	wMid           uint16
	wPid           uint16
	vDriverVersion uint32
	szPname        [32]uint16
	dwFormats      uint32
	wChannels      uint16
	wReserved1     uint16
	dwSupport      uint32
}

type unmanagedSlot struct {
	hdrPtr uintptr // *waveHdr in process heap (never moved by Go GC)
	bufPtr uintptr // byte buffer in process heap (never moved by Go GC)
	inUse  bool
}

// WinMMController streams live mono 16-bit PCM audio from DeskTap into a Windows playback
// device (preferring VB-Audio Virtual Cable Input so Windows sees a live microphone).
type WinMMController struct {
	mu          sync.Mutex
	devices     []Device
	vbInstalled bool
	vbDevice    string
	installing  bool
	lastErr     string
	selectedID  int
	selected    string

	hWaveOut   uintptr
	heap       uintptr
	slots      []unmanagedSlot
	sampleRate int
	active     bool
}

// NewWinMMController constructs a Windows audio controller and enumerates output devices.
func NewWinMMController() *WinMMController {
	c := &WinMMController{selectedID: -1}
	c.RefreshDevices()
	return c
}

// ListOutputDevices enumerates all Windows waveform audio playback endpoints.
func ListOutputDevices() []Device {
	count, _, _ := procWaveOutGetNumDevs.Call()
	n := int(count)
	devs := make([]Device, 0, n)
	for i := 0; i < n; i++ {
		var caps waveOutCapsW
		r, _, _ := procWaveOutGetDevCapsW.Call(uintptr(i), uintptr(unsafe.Pointer(&caps)), unsafe.Sizeof(caps))
		if r != mmSysErrNoErr {
			continue
		}
		name := syscall.UTF16ToString(caps.szPname[:])
		if name == "" {
			continue
		}
		devs = append(devs, Device{
			ID:        i,
			Name:      name,
			IsVBCable: IsVBCableInputName(name),
		})
	}
	return devs
}

func (c *WinMMController) RefreshDevices() Status {
	devs := ListOutputDevices()
	c.mu.Lock()
	defer c.mu.Unlock()

	c.devices = devs
	c.vbInstalled = false
	c.vbDevice = ""
	vbID := -1
	for _, d := range devs {
		if d.IsVBCable {
			c.vbInstalled = true
			c.vbDevice = d.Name
			vbID = d.ID
			break
		}
	}

	// Keep existing selection if still valid; otherwise auto-select VB-CABLE Input
	stillValid := false
	if c.selected != "" {
		for _, d := range devs {
			if strings.EqualFold(d.Name, c.selected) {
				c.selectedID = d.ID
				c.selected = d.Name
				stillValid = true
				break
			}
		}
	}
	if !stillValid {
		if vbID >= 0 {
			c.selectedID = vbID
			c.selected = c.vbDevice
		} else {
			c.selectedID = -1
			c.selected = ""
		}
	}
	return c.statusLocked()
}

func (c *WinMMController) Status() Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.statusLocked()
}

func (c *WinMMController) statusLocked() Status {
	devsCopy := make([]Device, len(c.devices))
	copy(devsCopy, c.devices)
	return Status{
		VBCableInstalled:  c.vbInstalled,
		VBCableInstalling: c.installing,
		VBCableDevice:     c.vbDevice,
		SelectedDevice:    c.selected,
		Devices:           devsCopy,
		MicActive:         c.active,
		LastError:         c.lastErr,
	}
}

func (c *WinMMController) SetInstalling(installing bool, lastErr string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.installing = installing
	c.lastErr = lastErr
}

func (c *WinMMController) SelectDevice(name string) error {
	c.RefreshDevices()
	c.mu.Lock()
	defer c.mu.Unlock()

	for _, d := range c.devices {
		if strings.EqualFold(d.Name, name) {
			changed := c.selectedID != d.ID
			c.selectedID = d.ID
			c.selected = d.Name
			if changed && c.active {
				sr := c.sampleRate
				c.stopLocked()
				return c.startLocked(sr)
			}
			return nil
		}
	}
	return fmt.Errorf("audio output device not found: %s", name)
}

func (c *WinMMController) Start(sampleRate int) error {
	c.RefreshDevices()
	c.mu.Lock()
	defer c.mu.Unlock()

	if !c.vbInstalled {
		return ErrNoVirtualMic
	}
	if sampleRate < 8000 || sampleRate > 96000 {
		sampleRate = 48000
	}
	if c.active && c.sampleRate == sampleRate {
		return nil
	}
	c.stopLocked()
	return c.startLocked(sampleRate)
}

func (c *WinMMController) startLocked(sampleRate int) error {
	if c.selectedID < 0 {
		return ErrNoVirtualMic
	}
	wfx := waveFormatEx{
		wFormatTag:      waveFormatPCM,
		nChannels:       1,
		nSamplesPerSec:  uint32(sampleRate),
		wBitsPerSample:  16,
		nBlockAlign:     2,
		nAvgBytesPerSec: uint32(sampleRate) * 2,
		cbSize:          0,
	}
	var hwo uintptr
	r, _, _ := procWaveOutOpen.Call(
		uintptr(unsafe.Pointer(&hwo)),
		uintptr(c.selectedID),
		uintptr(unsafe.Pointer(&wfx)),
		0, 0, 0,
	)
	if r != mmSysErrNoErr {
		return fmt.Errorf("waveOutOpen failed (code %d)", r)
	}

	heap, _, _ := procGetProcessHeap.Call()
	slots := make([]unmanagedSlot, numRingSlots)
	hdrSize := unsafe.Sizeof(waveHdr{})
	for i := range slots {
		hp, _, _ := procHeapAlloc.Call(heap, heapZeroMemory, hdrSize)
		bp, _, _ := procHeapAlloc.Call(heap, heapZeroMemory, maxSlotBytes)
		if hp == 0 || bp == 0 {
			for j := 0; j <= i; j++ {
				if slots[j].hdrPtr != 0 {
					procHeapFree.Call(heap, 0, slots[j].hdrPtr)
				}
				if slots[j].bufPtr != 0 {
					procHeapFree.Call(heap, 0, slots[j].bufPtr)
				}
			}
			procWaveOutClose.Call(hwo)
			return fmt.Errorf("failed to allocate unmanaged audio buffers")
		}
		slots[i] = unmanagedSlot{hdrPtr: hp, bufPtr: bp}
	}

	c.hWaveOut = hwo
	c.heap = heap
	c.slots = slots
	c.sampleRate = sampleRate
	c.active = true
	c.lastErr = ""
	return nil
}

func (c *WinMMController) WritePCM(pcm []byte) error {
	if len(pcm) == 0 {
		return nil
	}
	// Ensure even byte length (16-bit samples)
	if len(pcm)%2 != 0 {
		pcm = pcm[:len(pcm)-1]
	}
	if len(pcm) == 0 {
		return nil
	}
	if len(pcm) > maxSlotBytes {
		pcm = pcm[:maxSlotBytes]
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.hWaveOut == 0 {
		return ErrNotStarted
	}

	// Reclaim finished buffers and find an available slot
	slotIdx := -1
	for i := range c.slots {
		s := &c.slots[i]
		hdr := (*waveHdr)(unsafe.Pointer(s.hdrPtr))
		if s.inUse && (hdr.dwFlags&whdrDone) != 0 {
			procWaveOutUnprepareHeader.Call(c.hWaveOut, s.hdrPtr, unsafe.Sizeof(waveHdr{}))
			s.inUse = false
		}
		if !s.inUse && slotIdx == -1 {
			slotIdx = i
		}
	}
	if slotIdx == -1 {
		// Ring buffer saturated (Wi-Fi burst) — drop excess frame rather than adding latency
		return nil
	}

	s := &c.slots[slotIdx]
	dst := unsafe.Slice((*byte)(unsafe.Pointer(s.bufPtr)), len(pcm))
	copy(dst, pcm)

	hdr := (*waveHdr)(unsafe.Pointer(s.hdrPtr))
	*hdr = waveHdr{
		lpData:         s.bufPtr,
		dwBufferLength: uint32(len(pcm)),
	}

	r, _, _ := procWaveOutPrepareHeader.Call(c.hWaveOut, s.hdrPtr, unsafe.Sizeof(waveHdr{}))
	if r != mmSysErrNoErr {
		return fmt.Errorf("waveOutPrepareHeader failed (code %d)", r)
	}
	r, _, _ = procWaveOutWrite.Call(c.hWaveOut, s.hdrPtr, unsafe.Sizeof(waveHdr{}))
	if r != mmSysErrNoErr {
		procWaveOutUnprepareHeader.Call(c.hWaveOut, s.hdrPtr, unsafe.Sizeof(waveHdr{}))
		return fmt.Errorf("waveOutWrite failed (code %d)", r)
	}
	s.inUse = true
	return nil
}

func (c *WinMMController) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.stopLocked()
}

func (c *WinMMController) stopLocked() {
	if c.hWaveOut != 0 {
		procWaveOutReset.Call(c.hWaveOut)
		for i := range c.slots {
			s := &c.slots[i]
			hdr := (*waveHdr)(unsafe.Pointer(s.hdrPtr))
			if s.inUse || (hdr.dwFlags&whdrPrepared) != 0 {
				procWaveOutUnprepareHeader.Call(c.hWaveOut, s.hdrPtr, unsafe.Sizeof(waveHdr{}))
			}
			if s.hdrPtr != 0 {
				procHeapFree.Call(c.heap, 0, s.hdrPtr)
			}
			if s.bufPtr != 0 {
				procHeapFree.Call(c.heap, 0, s.bufPtr)
			}
		}
		procWaveOutClose.Call(c.hWaveOut)
	}
	c.hWaveOut = 0
	c.slots = nil
	c.active = false
}

func (c *WinMMController) IsActive() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active
}
