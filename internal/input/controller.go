package input

import (
	"strings"
	"sync"
)

// Controller defines the input injection operations supported by the DeskTap host.
type Controller interface {
	MoveMouse(dx, dy float64)
	MouseButton(button string, down bool)
	Click(button string)
	Scroll(dx, dy float64)
	TypeText(text string)
	SendKey(key string, down *bool)
	SendCombo(modifiers []string, key string)
	ReleaseAll()
}

// KeySpec describes a named virtual key and whether it requires KEYEVENTF_EXTENDEDKEY.
type KeySpec struct {
	VK       uint16
	Extended bool
}

// NamedKeys maps logical web/protocol key names (lowercase) to Windows Virtual-Key codes.
var NamedKeys = map[string]KeySpec{
	// Navigation & Editing
	"enter":     {VK: 0x0D},
	"return":    {VK: 0x0D},
	"backspace": {VK: 0x08},
	"bksp":      {VK: 0x08},
	"tab":       {VK: 0x09},
	"escape":    {VK: 0x1B},
	"esc":       {VK: 0x1B},
	"space":     {VK: 0x20},
	"delete":    {VK: 0x2E, Extended: true},
	"del":       {VK: 0x2E, Extended: true},
	"insert":    {VK: 0x2D, Extended: true},
	"ins":       {VK: 0x2D, Extended: true},
	"home":      {VK: 0x24, Extended: true},
	"end":       {VK: 0x23, Extended: true},
	"pageup":    {VK: 0x21, Extended: true},
	"pgup":      {VK: 0x21, Extended: true},
	"pagedown":  {VK: 0x22, Extended: true},
	"pgdn":      {VK: 0x22, Extended: true},
	"arrowup":   {VK: 0x26, Extended: true},
	"up":        {VK: 0x26, Extended: true},
	"arrowdown": {VK: 0x28, Extended: true},
	"down":      {VK: 0x28, Extended: true},
	"arrowleft": {VK: 0x25, Extended: true},
	"left":      {VK: 0x25, Extended: true},
	"arrowright": {VK: 0x27, Extended: true},
	"right":     {VK: 0x27, Extended: true},
	"capslock":  {VK: 0x14},
	"printscreen": {VK: 0x2C, Extended: true},
	"prtsc":     {VK: 0x2C, Extended: true},

	// Modifiers
	"ctrl":    {VK: 0xA2}, // VK_LCONTROL
	"control": {VK: 0xA2},
	"alt":     {VK: 0xA4}, // VK_LMENU
	"shift":   {VK: 0xA0}, // VK_LSHIFT
	"win":     {VK: 0x5B, Extended: true}, // VK_LWIN
	"meta":    {VK: 0x5B, Extended: true},

	// Function Keys
	"f1":  {VK: 0x70},
	"f2":  {VK: 0x71},
	"f3":  {VK: 0x72},
	"f4":  {VK: 0x73},
	"f5":  {VK: 0x74},
	"f6":  {VK: 0x75},
	"f7":  {VK: 0x76},
	"f8":  {VK: 0x77},
	"f9":  {VK: 0x78},
	"f10": {VK: 0x79},
	"f11": {VK: 0x7A},
	"f12": {VK: 0x7B},

	// Media & Volume
	"volumemute":     {VK: 0xAD, Extended: true},
	"volumedown":     {VK: 0xAE, Extended: true},
	"volumeup":       {VK: 0xAF, Extended: true},
	"mediaplaypause": {VK: 0xB3, Extended: true},
	"medianext":      {VK: 0xB0, Extended: true},
	"mediaprev":      {VK: 0xB1, Extended: true},
	"mediastop":      {VK: 0xB2, Extended: true},

	// Common punctuation keys for combos
	"minus":        {VK: 0xBD},
	"equal":        {VK: 0xBB},
	"plus":         {VK: 0xBB},
	"bracketleft":  {VK: 0xDB},
	"bracketright": {VK: 0xDD},
	"slash":        {VK: 0xBF},
	"backslash":    {VK: 0xDC},
	"semicolon":    {VK: 0xBA},
	"quote":        {VK: 0xDE},
	"comma":        {VK: 0xBC},
	"period":       {VK: 0xBE},
	"backquote":    {VK: 0xC0},
}

// LookupKey resolves a key name or single alphanumeric character to a Windows KeySpec.
func LookupKey(name string) (KeySpec, bool) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if spec, ok := NamedKeys[lower]; ok {
		return spec, true
	}
	if len(lower) == 1 {
		ch := lower[0]
		if ch >= 'a' && ch <= 'z' {
			return KeySpec{VK: uint16('A' + (ch - 'a'))}, true
		}
		if ch >= '0' && ch <= '9' {
			return KeySpec{VK: uint16(ch)}, true
		}
		switch ch {
		case '-':
			return KeySpec{VK: 0xBD}, true
		case '=', '+':
			return KeySpec{VK: 0xBB}, true
		case '[':
			return KeySpec{VK: 0xDB}, true
		case ']':
			return KeySpec{VK: 0xDD}, true
		case '/':
			return KeySpec{VK: 0xBF}, true
		case '\\':
			return KeySpec{VK: 0xDC}, true
		case ';':
			return KeySpec{VK: 0xBA}, true
		case '\'':
			return KeySpec{VK: 0xDE}, true
		case ',':
			return KeySpec{VK: 0xBC}, true
		case '.':
			return KeySpec{VK: 0xBE}, true
		case '`':
			return KeySpec{VK: 0xC0}, true
		}
	}
	return KeySpec{}, false
}

// RecordedEvent is captured by MockController during unit/integration tests.
type RecordedEvent struct {
	Kind      string
	DX, DY    float64
	Button    string
	Down      *bool
	Text      string
	Key       string
	Modifiers []string
}

// MockController records input calls without touching the OS desktop.
type MockController struct {
	mu     sync.Mutex
	Events []RecordedEvent
}

func (m *MockController) record(ev RecordedEvent) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Events = append(m.Events, ev)
}

func (m *MockController) Snapshot() []RecordedEvent {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]RecordedEvent, len(m.Events))
	copy(out, m.Events)
	return out
}

func (m *MockController) MoveMouse(dx, dy float64) {
	m.record(RecordedEvent{Kind: "move", DX: dx, DY: dy})
}

func (m *MockController) MouseButton(button string, down bool) {
	d := down
	m.record(RecordedEvent{Kind: "button", Button: button, Down: &d})
}

func (m *MockController) Click(button string) {
	m.record(RecordedEvent{Kind: "click", Button: button})
}

func (m *MockController) Scroll(dx, dy float64) {
	m.record(RecordedEvent{Kind: "scroll", DX: dx, DY: dy})
}

func (m *MockController) TypeText(text string) {
	m.record(RecordedEvent{Kind: "text", Text: text})
}

func (m *MockController) SendKey(key string, down *bool) {
	var d *bool
	if down != nil {
		v := *down
		d = &v
	}
	m.record(RecordedEvent{Kind: "key", Key: key, Down: d})
}

func (m *MockController) SendCombo(modifiers []string, key string) {
	mods := make([]string, len(modifiers))
	copy(mods, modifiers)
	m.record(RecordedEvent{Kind: "combo", Modifiers: mods, Key: key})
}

func (m *MockController) ReleaseAll() {
	m.record(RecordedEvent{Kind: "release_all"})
}
