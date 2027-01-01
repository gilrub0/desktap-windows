//go:build windows

package input

import (
	"math"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseEventMove       = 0x0001
	mouseEventLeftDown   = 0x0002
	mouseEventLeftUp     = 0x0004
	mouseEventRightDown  = 0x0008
	mouseEventRightUp    = 0x0010
	mouseEventMiddleDown = 0x0020
	mouseEventMiddleUp   = 0x0040
	mouseEventWheel      = 0x0800
	mouseEventHWheel     = 0x1000

	keyEventExtendedKey = 0x0001
	keyEventKeyUp       = 0x0002
	keyEventUnicode     = 0x0004

	mapVKToVSC = 0
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	procSendInput    = user32.NewProc("SendInput")
	procMapVirtualKey = user32.NewProc("MapVirtualKeyW")
)

type mouseInput struct {
	dx        int32
	dy        int32
	mouseData uint32
	dwFlags   uint32
	time      uint32
	extraInfo uintptr
}

type keybdInput struct {
	wVk       uint16
	wScan     uint16
	dwFlags   uint32
	time      uint32
	extraInfo uintptr
	_pad      [8]byte
}

type rawMouseInput struct {
	typ uint32
	mi  mouseInput
}

type rawKeybdInput struct {
	typ uint32
	ki  keybdInput
}

// Win32Controller injects mouse and keyboard input via user32.dll SendInput.
type Win32Controller struct {
	mu          sync.Mutex
	remX, remY  float64
	remSX, remSY float64
	heldButtons map[string]bool
	heldKeys    map[uint16]KeySpec
}

// NewWin32Controller returns a ready-to-use Windows input injector.
func NewWin32Controller() *Win32Controller {
	return &Win32Controller{
		heldButtons: make(map[string]bool),
		heldKeys:    make(map[uint16]KeySpec),
	}
}

func sendMouseInputs(inputs []rawMouseInput) {
	if len(inputs) == 0 {
		return
	}
	procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(rawMouseInput{}),
	)
}

func sendKeybdInputs(inputs []rawKeybdInput) {
	if len(inputs) == 0 {
		return
	}
	procSendInput.Call(
		uintptr(len(inputs)),
		uintptr(unsafe.Pointer(&inputs[0])),
		unsafe.Sizeof(rawKeybdInput{}),
	)
}

func makeVKEvent(spec KeySpec, keyUp bool) rawKeybdInput {
	scan, _, _ := procMapVirtualKey.Call(uintptr(spec.VK), uintptr(mapVKToVSC))
	flags := uint32(0)
	if spec.Extended {
		flags |= keyEventExtendedKey
	}
	if keyUp {
		flags |= keyEventKeyUp
	}
	return rawKeybdInput{
		typ: inputKeyboard,
		ki: keybdInput{
			wVk:     spec.VK,
			wScan:   uint16(scan),
			dwFlags: flags,
		},
	}
}

func (c *Win32Controller) MoveMouse(dx, dy float64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.remX += dx
	c.remY += dy
	ix := int32(math.Trunc(c.remX))
	iy := int32(math.Trunc(c.remY))
	if ix == 0 && iy == 0 {
		return
	}
	c.remX -= float64(ix)
	c.remY -= float64(iy)

	sendMouseInputs([]rawMouseInput{{
		typ: inputMouse,
		mi: mouseInput{
			dx:      ix,
			dy:      iy,
			dwFlags: mouseEventMove,
		},
	}})
}

func buttonFlags(button string, down bool) uint32 {
	switch strings.ToLower(button) {
	case "left":
		if down {
			return mouseEventLeftDown
		}
		return mouseEventLeftUp
	case "right":
		if down {
			return mouseEventRightDown
		}
		return mouseEventRightUp
	case "middle":
		if down {
			return mouseEventMiddleDown
		}
		return mouseEventMiddleUp
	default:
		return 0
	}
}

func (c *Win32Controller) MouseButton(button string, down bool) {
	btn := strings.ToLower(button)
	flag := buttonFlags(btn, down)
	if flag == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if down {
		c.heldButtons[btn] = true
	} else {
		delete(c.heldButtons, btn)
	}
	sendMouseInputs([]rawMouseInput{{
		typ: inputMouse,
		mi:  mouseInput{dwFlags: flag},
	}})
}

func (c *Win32Controller) Click(button string) {
	btn := strings.ToLower(button)
	downFlag := buttonFlags(btn, true)
	upFlag := buttonFlags(btn, false)
	if downFlag == 0 || upFlag == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.heldButtons, btn)
	sendMouseInputs([]rawMouseInput{
		{typ: inputMouse, mi: mouseInput{dwFlags: downFlag}},
		{typ: inputMouse, mi: mouseInput{dwFlags: upFlag}},
	})
}

func (c *Win32Controller) Scroll(dx, dy float64) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.remSX += dx
	c.remSY += dy
	ix := int32(math.Trunc(c.remSX))
	iy := int32(math.Trunc(c.remSY))
	if ix == 0 && iy == 0 {
		return
	}
	c.remSX -= float64(ix)
	c.remSY -= float64(iy)

	var batch []rawMouseInput
	if iy != 0 {
		batch = append(batch, rawMouseInput{
			typ: inputMouse,
			mi: mouseInput{
				mouseData: uint32(iy),
				dwFlags:   mouseEventWheel,
			},
		})
	}
	if ix != 0 {
		batch = append(batch, rawMouseInput{
			typ: inputMouse,
			mi: mouseInput{
				mouseData: uint32(ix),
				dwFlags:   mouseEventHWheel,
			},
		})
	}
	sendMouseInputs(batch)
}

func (c *Win32Controller) TypeText(text string) {
	if text == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	// If any non-shift modifier (Ctrl/Alt/Win) is actively held on the host and
	// a single character arrives, route it as a real virtual-key press so shortcuts work.
	hasShortcutMod := false
	for vk := range c.heldKeys {
		if vk == 0xA2 || vk == 0xA4 || vk == 0x5B {
			hasShortcutMod = true
			break
		}
	}
	if hasShortcutMod && len([]rune(text)) == 1 {
		if spec, ok := LookupKey(text); ok {
			sendKeybdInputs([]rawKeybdInput{
				makeVKEvent(spec, false),
				makeVKEvent(spec, true),
			})
			return
		}
	}

	var batch []rawKeybdInput
	flush := func() {
		if len(batch) > 0 {
			sendKeybdInputs(batch)
			batch = batch[:0]
		}
	}

	for _, r := range text {
		switch r {
		case '\r':
			continue
		case '\n':
			spec := KeySpec{VK: 0x0D}
			batch = append(batch, makeVKEvent(spec, false), makeVKEvent(spec, true))
		case '\t':
			spec := KeySpec{VK: 0x09}
			batch = append(batch, makeVKEvent(spec, false), makeVKEvent(spec, true))
		default:
			units := utf16.Encode([]rune{r})
			for _, u := range units {
				batch = append(batch,
					rawKeybdInput{
						typ: inputKeyboard,
						ki: keybdInput{
							wScan:   u,
							dwFlags: keyEventUnicode,
						},
					},
					rawKeybdInput{
						typ: inputKeyboard,
						ki: keybdInput{
							wScan:   u,
							dwFlags: keyEventUnicode | keyEventKeyUp,
						},
					},
				)
			}
		}
		if len(batch) >= 64 {
			flush()
		}
	}
	flush()
}

func (c *Win32Controller) SendKey(key string, down *bool) {
	spec, ok := LookupKey(key)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	if down == nil {
		sendKeybdInputs([]rawKeybdInput{
			makeVKEvent(spec, false),
			makeVKEvent(spec, true),
		})
		return
	}
	if *down {
		c.heldKeys[spec.VK] = spec
		sendKeybdInputs([]rawKeybdInput{makeVKEvent(spec, false)})
	} else {
		delete(c.heldKeys, spec.VK)
		sendKeybdInputs([]rawKeybdInput{makeVKEvent(spec, true)})
	}
}

func (c *Win32Controller) SendCombo(modifiers []string, key string) {
	keySpec, ok := LookupKey(key)
	if !ok {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	var modSpecs []KeySpec
	seen := make(map[uint16]bool)
	for _, m := range modifiers {
		if ms, exists := LookupKey(m); exists && !seen[ms.VK] {
			seen[ms.VK] = true
			modSpecs = append(modSpecs, ms)
		}
	}

	var batch []rawKeybdInput
	// Press modifiers not already held
	var tempPressed []KeySpec
	for _, ms := range modSpecs {
		if _, already := c.heldKeys[ms.VK]; !already {
			batch = append(batch, makeVKEvent(ms, false))
			tempPressed = append(tempPressed, ms)
		}
	}
	// Press & release target key
	batch = append(batch, makeVKEvent(keySpec, false), makeVKEvent(keySpec, true))
	// Release temporary modifiers in reverse order
	for i := len(tempPressed) - 1; i >= 0; i-- {
		batch = append(batch, makeVKEvent(tempPressed[i], true))
	}
	sendKeybdInputs(batch)
}

func (c *Win32Controller) ReleaseAll() {
	c.mu.Lock()
	defer c.mu.Unlock()

	var mouseBatch []rawMouseInput
	for btn := range c.heldButtons {
		if flag := buttonFlags(btn, false); flag != 0 {
			mouseBatch = append(mouseBatch, rawMouseInput{
				typ: inputMouse,
				mi:  mouseInput{dwFlags: flag},
			})
		}
		delete(c.heldButtons, btn)
	}
	sendMouseInputs(mouseBatch)

	var keyBatch []rawKeybdInput
	for vk, spec := range c.heldKeys {
		keyBatch = append(keyBatch, makeVKEvent(spec, true))
		delete(c.heldKeys, vk)
	}
	sendKeybdInputs(keyBatch)

	c.remX, c.remY = 0, 0
	c.remSX, c.remSY = 0, 0
}
