package audio

import (
	"errors"
	"strings"
	"sync"
)

var (
	ErrNoVirtualMic = errors.New("VB-Audio Virtual Cable is not installed")
	ErrNotStarted   = errors.New("microphone stream is not active")
)

// Device describes a Windows audio playback endpoint (such as VB-CABLE Input).
type Device struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	IsVBCable bool   `json:"isVBCable"`
}

// Status summarizes microphone passthrough readiness and live streaming state.
type Status struct {
	VBCableInstalled  bool     `json:"vbcableInstalled"`
	VBCableInstalling bool     `json:"vbcableInstalling"`
	VBCableDevice     string   `json:"vbcableDevice,omitempty"`
	SelectedDevice    string   `json:"selectedDevice,omitempty"`
	Devices           []Device `json:"devices"`
	MicActive         bool     `json:"micActive"`
	LastError         string   `json:"lastError,omitempty"`
}

// Engine defines the audio playback interface for streaming phone mic PCM to Windows.
type Engine interface {
	Status() Status
	RefreshDevices() Status
	SetInstalling(installing bool, lastErr string)
	SelectDevice(name string) error
	Start(sampleRate int) error
	WritePCM(pcm []byte) error
	Stop()
	IsActive() bool
}

// IsVBCableInputName returns true if a Windows playback device name matches VB-Audio Virtual Cable Input.
func IsVBCableInputName(name string) bool {
	lower := strings.ToLower(name)
	return strings.Contains(lower, "cable input") || strings.Contains(lower, "vb-audio virtual cable")
}

// MockEngine records audio stream operations during automated tests.
type MockEngine struct {
	mu          sync.Mutex
	vbInstalled bool
	installing  bool
	lastErr     string
	selected    string
	active      bool
	SampleRate  int
	BytesWritten int
	StopCount   int
}

func NewMockEngine(vbInstalled bool) *MockEngine {
	sel := ""
	if vbInstalled {
		sel = "CABLE Input (VB-Audio Virtual Cable)"
	}
	return &MockEngine{
		vbInstalled: vbInstalled,
		selected:    sel,
	}
}

func (m *MockEngine) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	var devs []Device
	vbDev := ""
	if m.vbInstalled {
		vbDev = "CABLE Input (VB-Audio Virtual Cable)"
		devs = append(devs, Device{ID: 0, Name: vbDev, IsVBCable: true})
	}
	return Status{
		VBCableInstalled:  m.vbInstalled,
		VBCableInstalling: m.installing,
		VBCableDevice:     vbDev,
		SelectedDevice:    m.selected,
		Devices:           devs,
		MicActive:         m.active,
		LastError:         m.lastErr,
	}
}

func (m *MockEngine) RefreshDevices() Status { return m.Status() }

func (m *MockEngine) SetInstalling(installing bool, lastErr string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.installing = installing
	m.lastErr = lastErr
}

func (m *MockEngine) SelectDevice(name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.selected = name
	return nil
}

func (m *MockEngine) Start(sampleRate int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.vbInstalled && m.selected == "" {
		return ErrNoVirtualMic
	}
	m.SampleRate = sampleRate
	m.active = true
	return nil
}

func (m *MockEngine) WritePCM(pcm []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.active {
		return ErrNotStarted
	}
	m.BytesWritten += len(pcm)
	return nil
}

func (m *MockEngine) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active {
		m.active = false
		m.StopCount++
	}
}

func (m *MockEngine) IsActive() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}
