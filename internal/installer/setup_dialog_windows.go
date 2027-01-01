//go:build windows

package installer

import (
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

const (
	wmDestroy    = 0x0002
	wmPaint      = 0x000F
	wmClose      = 0x0010
	wmEraseBkgnd = 0x0014
	wmLButtonUp  = 0x0202

	wsOverlapped = 0x00000000
	wsCaption    = 0x00C00000
	wsSysMenu    = 0x00080000
	wsVisible    = 0x10000000

	swShow         = 5
	spiGetWorkArea = 0x0030
	transparent    = 1
	dtLeft         = 0x00000000
	dtCenter       = 0x00000001
	dtVCenter      = 0x00000004
	dtWordBreak    = 0x00000010
	dtSingleLine   = 0x00000020
)

var (
	gdi32                      = syscall.NewLazyDLL("gdi32.dll")
	kernel32Setup              = syscall.NewLazyDLL("kernel32.dll")
	procGetModuleHandleW       = kernel32Setup.NewProc("GetModuleHandleW")
	procSetProcessDpiAwareness = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem        = user32.NewProc("GetDpiForSystem")
	procRegisterClassExW       = user32.NewProc("RegisterClassExW")
	procCreateWindowExW        = user32.NewProc("CreateWindowExW")
	procDefWindowProcW         = user32.NewProc("DefWindowProcW")
	procDestroyWindow          = user32.NewProc("DestroyWindow")
	procShowWindow             = user32.NewProc("ShowWindow")
	procSetForegroundWindow    = user32.NewProc("SetForegroundWindow")
	procInvalidateRect         = user32.NewProc("InvalidateRect")
	procGetMessageW            = user32.NewProc("GetMessageW")
	procTranslateMessage       = user32.NewProc("TranslateMessage")
	procDispatchMessageW       = user32.NewProc("DispatchMessageW")
	procPostQuitMessage        = user32.NewProc("PostQuitMessage")
	procSystemParametersInfoW  = user32.NewProc("SystemParametersInfoW")
	procBeginPaint             = user32.NewProc("BeginPaint")
	procEndPaint               = user32.NewProc("EndPaint")
	procFillRect               = user32.NewProc("FillRect")
	procDrawTextW              = user32.NewProc("DrawTextW")
	procGetClientRect          = user32.NewProc("GetClientRect")
	procCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	procCreateFontW            = gdi32.NewProc("CreateFontW")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procSetTextColor           = gdi32.NewProc("SetTextColor")
	procSetBkMode              = gdi32.NewProc("SetBkMode")
	procRoundRect              = gdi32.NewProc("RoundRect")
	procCreatePen              = gdi32.NewProc("CreatePen")
)

type setupPoint struct{ X, Y int32 }
type setupRect struct{ Left, Top, Right, Bottom int32 }

type setupWndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type setupMsg struct {
	hWnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      setupPoint
}

type setupPaintStruct struct {
	hdc        uintptr
	fErase     int32
	rcPaint    setupRect
	fRestore   int32
	fIncUpdate int32
	rgbRes     [32]byte
}

// SetupResult captures the user's choice from the native first-run Setup dialog.
type SetupResult struct {
	Choice         Choice
	InstallVBCable bool
}

type setupDialogState struct {
	dpi              int32
	vbAlreadyPresent bool
	installVBCable   bool
	result           Choice

	checkRect    setupRect
	installRect  setupRect
	portableRect setupRect
	cancelRect   setupRect
}

var (
	setupMu    sync.Mutex
	activeDlg  *setupDialogState
	setupClassOnce sync.Once
)

// PromptSetupDialog displays a native Windows setup dialog with a preselected checkbox
// to install VB-Audio Virtual Cable for phone microphone passthrough.
func PromptSetupDialog(vbCableAlreadyInstalled bool) SetupResult {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	const dpiContextPerMonitorAwareV2 = ^uintptr(3)
	procSetProcessDpiAwareness.Call(dpiContextPerMonitorAwareV2)
	dpi := int32(96)
	if d, _, _ := procGetDpiForSystem.Call(); d >= 96 {
		dpi = int32(d)
	}

	st := &setupDialogState{
		dpi:              dpi,
		vbAlreadyPresent: vbCableAlreadyInstalled,
		installVBCable:   !vbCableAlreadyInstalled, // Preselected by default when not yet installed!
		result:           ChoiceCancel,
	}

	setupMu.Lock()
	activeDlg = st
	setupMu.Unlock()
	defer func() {
		setupMu.Lock()
		activeDlg = nil
		setupMu.Unlock()
	}()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName, _ := syscall.UTF16PtrFromString("DeskTapSetupDialogClass")
	setupClassOnce.Do(func() {
		wc := setupWndClassExW{
			cbSize:        uint32(unsafe.Sizeof(setupWndClassExW{})),
			lpfnWndProc:   syscall.NewCallback(setupWndProc),
			hInstance:     hInst,
			lpszClassName: clsName,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	scale := func(px int32) int32 { return (px * dpi) / 96 }
	w := scale(470)
	h := scale(335)

	var wa setupRect
	procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	x := wa.Left + (wa.Right-wa.Left-w)/2
	y := wa.Top + (wa.Bottom-wa.Top-h)/2

	title, _ := syscall.UTF16PtrFromString("DeskTap Setup")
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(title)),
		wsOverlapped|wsCaption|wsSysMenu|wsVisible,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		// Fallback to basic MessageBox if window creation fails
		c := PromptFirstRun()
		return SetupResult{Choice: c, InstallVBCable: !vbCableAlreadyInstalled}
	}

	procShowWindow.Call(hwnd, swShow)
	procSetForegroundWindow.Call(hwnd)

	var m setupMsg
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	return SetupResult{
		Choice:         st.result,
		InstallVBCable: st.installVBCable && !st.vbAlreadyPresent,
	}
}

func setupWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	setupMu.Lock()
	st := activeDlg
	setupMu.Unlock()
	if st == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	}

	switch msg {
	case wmEraseBkgnd:
		return 1

	case wmClose:
		st.result = ChoiceCancel
		procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0

	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		if inSetupRect(x, y, st.checkRect) && !st.vbAlreadyPresent {
			st.installVBCable = !st.installVBCable
			procInvalidateRect.Call(hwnd, 0, 0)
		} else if inSetupRect(x, y, st.installRect) {
			st.result = ChoiceInstall
			procDestroyWindow.Call(hwnd)
		} else if inSetupRect(x, y, st.portableRect) {
			st.result = ChoicePortable
			procDestroyWindow.Call(hwnd)
		} else if inSetupRect(x, y, st.cancelRect) {
			st.result = ChoiceCancel
			procDestroyWindow.Call(hwnd)
		}
		return 0

	case wmPaint:
		paintSetupDialog(hwnd, st)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func paintSetupDialog(hwnd uintptr, st *setupDialogState) {
	var ps setupPaintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc setupRect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	scale := func(px int32) int32 { return (px * st.dpi) / 96 }
	pad := scale(22)

	setupFillSolid(hdc, rc, setupRGB(15, 23, 42))
	procSetBkMode.Call(hdc, transparent)

	setupDrawLabel(hdc, setupRect{pad, scale(18), rc.Right - pad, scale(48)}, "Install DeskTap", scale(21), 700, setupRGB(248, 250, 252), dtLeft|dtSingleLine|dtVCenter)
	setupDrawLabel(
		hdc,
		setupRect{pad, scale(52), rc.Right - pad, scale(122)},
		"DeskTap installs to AppData, registers elevated autostart at Windows login (so it can control Admin windows), and adds a Private-LAN firewall rule.",
		scale(14), 400, setupRGB(203, 213, 225), dtLeft|dtWordBreak,
	)

	// Optional VB-CABLE checkbox card
	card := setupRect{pad, scale(128), rc.Right - pad, scale(210)}
	st.checkRect = card
	setupDrawRoundBox(hdc, card, scale(10), setupRGB(30, 41, 59), setupRGB(56, 189, 248))

	boxSize := scale(20)
	cb := setupRect{card.Left + scale(14), card.Top + scale(16), card.Left + scale(14) + boxSize, card.Top + scale(16) + boxSize}
	checked := st.vbAlreadyPresent || st.installVBCable
	if checked {
		setupDrawRoundBox(hdc, cb, scale(4), setupRGB(2, 132, 199), setupRGB(56, 189, 248))
		setupDrawLabel(hdc, cb, "✓", scale(15), 700, setupRGB(255, 255, 255), dtCenter|dtSingleLine|dtVCenter)
	} else {
		setupDrawRoundBox(hdc, cb, scale(4), setupRGB(15, 23, 42), setupRGB(148, 163, 184))
	}

	titleTxt := "Install VB-Audio Virtual Cable (Phone Microphone)"
	subTxt := "Preselected · Required to use your phone as a Windows mic. You can also install this later from Settings."
	if st.vbAlreadyPresent {
		titleTxt = "VB-Audio Virtual Cable already installed"
		subTxt = "Phone microphone passthrough is ready to use immediately."
	}
	textLeft := cb.Right + scale(12)
	setupDrawLabel(hdc, setupRect{textLeft, card.Top + scale(10), card.Right - scale(12), card.Top + scale(34)}, titleTxt, scale(14), 600, setupRGB(248, 250, 252), dtLeft|dtSingleLine|dtVCenter)
	setupDrawLabel(hdc, setupRect{textLeft, card.Top + scale(36), card.Right - scale(12), card.Bottom - scale(8)}, subTxt, scale(12), 400, setupRGB(148, 163, 184), dtLeft|dtWordBreak)

	// Action buttons row
	btnH := scale(40)
	btnY := rc.Bottom - pad - btnH
	cancelW := scale(84)
	portableW := scale(124)
	gap := scale(10)

	st.cancelRect = setupRect{rc.Right - pad - cancelW, btnY, rc.Right - pad, btnY + btnH}
	st.portableRect = setupRect{st.cancelRect.Left - gap - portableW, btnY, st.cancelRect.Left - gap, btnY + btnH}
	st.installRect = setupRect{pad, btnY, st.portableRect.Left - gap, btnY + btnH}

	setupDrawRoundBox(hdc, st.installRect, scale(8), setupRGB(2, 132, 199), setupRGB(56, 189, 248))
	setupDrawLabel(hdc, st.installRect, "Install DeskTap", scale(14), 700, setupRGB(255, 255, 255), dtCenter|dtSingleLine|dtVCenter)

	setupDrawRoundBox(hdc, st.portableRect, scale(8), setupRGB(30, 41, 59), setupRGB(71, 85, 105))
	setupDrawLabel(hdc, st.portableRect, "Run Portable", scale(13), 600, setupRGB(226, 232, 240), dtCenter|dtSingleLine|dtVCenter)

	setupDrawRoundBox(hdc, st.cancelRect, scale(8), setupRGB(30, 41, 59), setupRGB(71, 85, 105))
	setupDrawLabel(hdc, st.cancelRect, "Cancel", scale(13), 600, setupRGB(148, 163, 184), dtCenter|dtSingleLine|dtVCenter)
}

func inSetupRect(x, y int32, r setupRect) bool {
	return x >= r.Left && x <= r.Right && y >= r.Top && y <= r.Bottom
}

func setupRGB(r, g, b byte) uintptr {
	return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16
}

func setupFillSolid(hdc uintptr, rc setupRect, color uintptr) {
	b, _, _ := procCreateSolidBrush.Call(color)
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), b)
	procDeleteObject.Call(b)
}

func setupDrawRoundBox(hdc uintptr, rc setupRect, radius int32, fillColor, borderColor uintptr) {
	brush, _, _ := procCreateSolidBrush.Call(fillColor)
	pen, _, _ := procCreatePen.Call(0, 1, borderColor)
	oldBrush, _, _ := procSelectObject.Call(hdc, brush)
	oldPen, _, _ := procSelectObject.Call(hdc, pen)
	procRoundRect.Call(hdc, uintptr(rc.Left), uintptr(rc.Top), uintptr(rc.Right), uintptr(rc.Bottom), uintptr(radius), uintptr(radius))
	procSelectObject.Call(hdc, oldBrush)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(brush)
	procDeleteObject.Call(pen)
}

func setupDrawLabel(hdc uintptr, rc setupRect, text string, height int32, weight int32, color uintptr, flags uintptr) {
	face, _ := syscall.UTF16PtrFromString("Segoe UI")
	font, _, _ := procCreateFontW.Call(
		uintptr(-height), 0, 0, 0, uintptr(weight),
		0, 0, 0, 1, 0, 0, 5, 0,
		uintptr(unsafe.Pointer(face)),
	)
	oldFont, _, _ := procSelectObject.Call(hdc, font)
	procSetTextColor.Call(hdc, color)
	u16, _ := syscall.UTF16FromString(text)
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(len(u16)-1), uintptr(unsafe.Pointer(&rc)), flags)
	procSelectObject.Call(hdc, oldFont)
	procDeleteObject.Call(font)
}
