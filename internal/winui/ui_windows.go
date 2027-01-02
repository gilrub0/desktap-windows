//go:build windows

package winui

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"time"
	"unsafe"

	qrcode "github.com/skip2/go-qrcode"

	"desktap/internal/auth"
	"desktap/internal/netinfo"
)

const (
	wmDestroy     = 0x0002
	wmPaint       = 0x000F
	wmClose       = 0x0010
	wmQuit        = 0x0012
	wmEraseBkgnd  = 0x0014
	wmCommand     = 0x0111
	wmTimer       = 0x0113
	wmLButtonUp   = 0x0202
	wmRButtonUp   = 0x0205
	wmLButtonDbl  = 0x0203
	wmApp         = 0x8000
	wmTrayIcon    = wmApp + 1
	wmUICallback  = wmApp + 2

	wsOverlapped   = 0x00000000
	wsPopup        = 0x80000000
	wsChild        = 0x40000000
	wsVisible      = 0x10000000
	wsCaption      = 0x00C00000
	wsSysMenu      = 0x00080000
	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExNoActivate = 0x08000000

	swHide           = 0
	swShow           = 5
	swShowNoActivate = 4
	swRestore        = 9

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	mfGrayed    = 0x00000001
	mfChecked   = 0x00000008

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020

	spiGetWorkArea = 0x0030
	biRGB          = 0
	dibRGBColors   = 0
	transparent    = 1
	dtCenter       = 0x00000001
	dtSingleLine   = 0x00000020
	dtVCenter      = 0x00000004
	dtLeft         = 0x00000000
	cfUnicodeText  = 13
	gmemMoveable   = 0x0002

	menuCopyURL        = 1001
	menuShowQR         = 1002
	menuDisconnect     = 1003
	menuPause          = 1004
	menuMuteMic        = 1008
	menuInstallVBCable = 1009
	menuCheckUpdates   = 1010
	menuInstall        = 1006
	menuUninstall      = 1007
	menuExit           = 1005

	btnPinDeny   = 2001
	btnQRCopy    = 2002
	btnQRNextIP  = 2003
	btnQRClose   = 2004

	timerPinTick = 3001
	timerCopyMsg = 3002

	hwndBroadcast = 0xFFFF
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	procGetModuleHandleW        = kernel32.NewProc("GetModuleHandleW")
	procCreateMutexW            = kernel32.NewProc("CreateMutexW")
	procGlobalAlloc             = kernel32.NewProc("GlobalAlloc")
	procGlobalLock              = kernel32.NewProc("GlobalLock")
	procGlobalUnlock            = kernel32.NewProc("GlobalUnlock")
	procSetProcessDpiAwareness  = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem         = user32.NewProc("GetDpiForSystem")
	procRegisterClassExW        = user32.NewProc("RegisterClassExW")
	procRegisterWindowMessageW  = user32.NewProc("RegisterWindowMessageW")
	procCreateWindowExW         = user32.NewProc("CreateWindowExW")
	procDefWindowProcW          = user32.NewProc("DefWindowProcW")
	procDestroyWindow           = user32.NewProc("DestroyWindow")
	procShowWindow              = user32.NewProc("ShowWindow")
	procSetForegroundWindow     = user32.NewProc("SetForegroundWindow")
	procInvalidateRect          = user32.NewProc("InvalidateRect")
	procUpdateWindow            = user32.NewProc("UpdateWindow")
	procGetMessageW             = user32.NewProc("GetMessageW")
	procTranslateMessage        = user32.NewProc("TranslateMessage")
	procDispatchMessageW        = user32.NewProc("DispatchMessageW")
	procPostMessageW            = user32.NewProc("PostMessageW")
	procPostQuitMessage         = user32.NewProc("PostQuitMessage")
	procCreatePopupMenu         = user32.NewProc("CreatePopupMenu")
	procAppendMenuW             = user32.NewProc("AppendMenuW")
	procTrackPopupMenu          = user32.NewProc("TrackPopupMenu")
	procDestroyMenu             = user32.NewProc("DestroyMenu")
	procGetCursorPos            = user32.NewProc("GetCursorPos")
	procSystemParametersInfoW   = user32.NewProc("SystemParametersInfoW")
	procBeginPaint              = user32.NewProc("BeginPaint")
	procEndPaint                = user32.NewProc("EndPaint")
	procFillRect                = user32.NewProc("FillRect")
	procDrawTextW               = user32.NewProc("DrawTextW")
	procSetTimer                = user32.NewProc("SetTimer")
	procKillTimer               = user32.NewProc("KillTimer")
	procCreateIconIndirect      = user32.NewProc("CreateIconIndirect")
	procDestroyIcon             = user32.NewProc("DestroyIcon")
	procOpenClipboard           = user32.NewProc("OpenClipboard")
	procEmptyClipboard          = user32.NewProc("EmptyClipboard")
	procSetClipboardData        = user32.NewProc("SetClipboardData")
	procCloseClipboard          = user32.NewProc("CloseClipboard")
	procSendMessageW            = user32.NewProc("SendMessageW")
	procSetWindowPos            = user32.NewProc("SetWindowPos")
	procGetClientRect           = user32.NewProc("GetClientRect")
	procCreateSolidBrush        = gdi32.NewProc("CreateSolidBrush")
	procCreateFontW             = gdi32.NewProc("CreateFontW")
	procSelectObject            = gdi32.NewProc("SelectObject")
	procDeleteObject            = gdi32.NewProc("DeleteObject")
	procSetTextColor            = gdi32.NewProc("SetTextColor")
	procSetBkMode               = gdi32.NewProc("SetBkMode")
	procCreateDIBSection        = gdi32.NewProc("CreateDIBSection")
	procCreateBitmap            = gdi32.NewProc("CreateBitmap")
	procRoundRect               = gdi32.NewProc("RoundRect")
	procCreatePen               = gdi32.NewProc("CreatePen")
	procShellNotifyIconW        = shell32.NewProc("Shell_NotifyIconW")
)

type point struct{ X, Y int32 }
type rect struct{ Left, Top, Right, Bottom int32 }

type wndClassExW struct {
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

type msgStruct struct {
	hWnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type paintStruct struct {
	hdc        uintptr
	fErase     int32
	rcPaint    rect
	fRestore   int32
	fIncUpdate int32
	rgbRes     [32]byte
}

type notifyIconDataW struct {
	cbSize            uint32
	hWnd              uintptr
	uID               uint32
	uFlags            uint32
	uCallbackMessage  uint32
	hIcon             uintptr
	szTip             [128]uint16
	dwState           uint32
	dwStateMask       uint32
	szInfo            [256]uint16
	uTimeoutOrVersion uint32
	szInfoTitle       [64]uint16
	dwInfoFlags       uint32
	guidItem          [16]byte
	hBalloonIcon      uintptr
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type iconInfo struct {
	fIcon    int32
	xHotspot uint32
	yHotspot uint32
	hbmMask  uintptr
	hbmColor uintptr
}

// Actions connects native Win32 UI commands back to DeskTap's auth & server layer.
type Actions struct {
	Port             int
	Version          string
	IsInstalled      bool
	VBCableInstalled bool
	OnDenyPIN        func()
	OnDisconnect     func()
	OnTogglePause    func() bool
	OnMuteMic        func()
	OnInstallVBCable func()
	OnCheckUpdates   func()
	OnInstall        func()
	OnUninstall      func()
	OnExit           func()
}

// App manages the Windows system tray icon, non-focus-stealing PIN popup, and QR code window.
type App struct {
	actions    Actions
	hInstance  uintptr
	hIcon      uintptr
	hIconLive  uintptr
	trayHwnd   uintptr
	pinHwnd    uintptr
	qrHwnd     uintptr
	dpi        int32
	msgShowQR  uint32

	mu               sync.Mutex
	queue            []func()
	activeSession    *auth.Session
	paused           bool
	micLive          bool
	vbCableInstalled bool
	currentPIN       *auth.PendingChallenge
	lanAddrs         []netinfo.InterfaceAddr
	selectedIPIdx    int
	qrBitmap         [][]bool
	copiedNotice     bool

	pinDenyRect  rect
	qrCopyRect   rect
	qrNextRect   rect
}

var (
	globalAppMu sync.Mutex
	globalApp   *App
)

// AcquireSingleInstance returns (handle, true) if this is the first DeskTap instance.
// If another instance is already running, it signals it to open the Connect QR window and returns (0, false).
func AcquireSingleInstance() (uintptr, bool) {
	name, _ := syscall.UTF16PtrFromString("Local\\DeskTap_SingleInstance_Mutex_v1")
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	const errorAlreadyExists = 183
	if err == syscall.Errno(errorAlreadyExists) {
		msgName, _ := syscall.UTF16PtrFromString("DeskTap_ShowQR_Broadcast_v1")
		msgID, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(msgName)))
		if msgID != 0 {
			procPostMessageW.Call(hwndBroadcast, msgID, 0, 0)
		}
		return 0, false
	}
	return h, true
}

// New creates a new native Windows UI App instance.
func New(actions Actions) *App {
	return &App{
		actions:          actions,
		dpi:              96,
		vbCableInstalled: actions.VBCableInstalled,
	}
}

func (a *App) scale(px int32) int32 {
	return (px * a.dpi) / 96
}

// Run starts the Win32 message loop on the calling goroutine (locks OS thread).
func (a *App) Run(showQROnStart bool) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Enable Per-Monitor V2 DPI awareness so PIN/QR cards look razor sharp
	const dpiContextPerMonitorAwareV2 = ^uintptr(3) // -4
	procSetProcessDpiAwareness.Call(dpiContextPerMonitorAwareV2)
	if d, _, _ := procGetDpiForSystem.Call(); d >= 96 {
		a.dpi = int32(d)
	}

	globalAppMu.Lock()
	globalApp = a
	globalAppMu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	a.hInstance = hInst
	a.hIcon = createDeskTapIcon(false)
	a.hIconLive = createDeskTapIcon(true)
	defer func() {
		if a.hIcon != 0 {
			procDestroyIcon.Call(a.hIcon)
		}
		if a.hIconLive != 0 {
			procDestroyIcon.Call(a.hIconLive)
		}
	}()

	msgName, _ := syscall.UTF16PtrFromString("DeskTap_ShowQR_Broadcast_v1")
	mid, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(msgName)))
	a.msgShowQR = uint32(mid)

	if err := a.registerClasses(); err != nil {
		return err
	}
	if err := a.createTrayWindow(); err != nil {
		return err
	}
	a.refreshLANAddrs()
	a.addTrayIcon()
	defer a.removeTrayIcon()

	if showQROnStart {
		a.showQRWindowOnUIThread()
	}

	var m msgStruct
	for {
		ret, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(ret) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return nil
}

// Dispatch posts a function to execute safely on the Win32 UI thread.
func (a *App) Dispatch(fn func()) {
	a.mu.Lock()
	a.queue = append(a.queue, fn)
	hwnd := a.trayHwnd
	a.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmUICallback, 0, 0)
	}
}

// ShowPIN displays the non-focus-stealing dynamic PIN popup on screen.
func (a *App) ShowPIN(ch auth.PendingChallenge) {
	a.Dispatch(func() {
		a.mu.Lock()
		cp := ch
		a.currentPIN = &cp
		a.mu.Unlock()
		a.showPINPopupOnUIThread()
	})
}

// HidePIN closes the dynamic PIN popup.
func (a *App) HidePIN() {
	a.Dispatch(func() {
		a.mu.Lock()
		a.currentPIN = nil
		a.mu.Unlock()
		if a.pinHwnd != 0 {
			procKillTimer.Call(a.pinHwnd, timerPinTick)
			procShowWindow.Call(a.pinHwnd, swHide)
		}
	})
}

// UpdateSession updates the tray tooltip and menu state when a phone connects or disconnects.
func (a *App) UpdateSession(sess *auth.Session) {
	a.Dispatch(func() {
		a.mu.Lock()
		if sess != nil {
			cp := *sess
			a.activeSession = &cp
		} else {
			a.activeSession = nil
		}
		a.mu.Unlock()
		a.updateTrayTooltip()
	})
}

// UpdatePaused reflects the paused state in the tray tooltip.
func (a *App) UpdatePaused(paused bool) {
	a.Dispatch(func() {
		a.mu.Lock()
		a.paused = paused
		a.mu.Unlock()
		a.updateTrayIconAndTooltip()
	})
}

// UpdateMicState updates the tray icon (red LIVE dot) and tooltip when phone mic audio streams.
func (a *App) UpdateMicState(live bool, vbInstalled bool) {
	a.Dispatch(func() {
		a.mu.Lock()
		a.micLive = live
		a.vbCableInstalled = vbInstalled
		a.mu.Unlock()
		a.updateTrayIconAndTooltip()
	})
}

// ShowQR opens or brings to front the Connect QR code window.
func (a *App) ShowQR() {
	a.Dispatch(func() {
		a.showQRWindowOnUIThread()
	})
}

// Quit exits the Win32 message loop cleanly.
func (a *App) Quit() {
	a.Dispatch(func() {
		if a.pinHwnd != 0 {
			procDestroyWindow.Call(a.pinHwnd)
			a.pinHwnd = 0
		}
		if a.qrHwnd != 0 {
			procDestroyWindow.Call(a.qrHwnd)
			a.qrHwnd = 0
		}
		if a.trayHwnd != 0 {
			procDestroyWindow.Call(a.trayHwnd)
			a.trayHwnd = 0
		}
		procPostQuitMessage.Call(0)
	})
}

func (a *App) registerClasses() error {
	register := func(name string, proc uintptr) error {
		clsName, _ := syscall.UTF16PtrFromString(name)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   proc,
			hInstance:     a.hInstance,
			hIcon:         a.hIcon,
			hIconSm:       a.hIcon,
			lpszClassName: clsName,
		}
		r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if r == 0 {
			return fmt.Errorf("RegisterClassExW(%s): %w", name, err)
		}
		return nil
	}
	if err := register("DeskTapTrayClass", syscall.NewCallback(trayWndProc)); err != nil {
		return err
	}
	if err := register("DeskTapPinClass", syscall.NewCallback(pinWndProc)); err != nil {
		return err
	}
	return register("DeskTapQRClass", syscall.NewCallback(qrWndProc))
}

func (a *App) createTrayWindow() error {
	cls, _ := syscall.UTF16PtrFromString("DeskTapTrayClass")
	title, _ := syscall.UTF16PtrFromString("DeskTap")
	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(title)),
		wsOverlapped,
		0, 0, 0, 0,
		0, 0, a.hInstance, 0,
	)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW(tray): %w", err)
	}
	a.trayHwnd = hwnd
	return nil
}

func (a *App) addTrayIcon() {
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = a.trayHwnd
	nid.uID = 1
	nid.uFlags = nifMessage | nifIcon | nifTip
	nid.uCallbackMessage = wmTrayIcon
	nid.hIcon = a.hIcon
	setUTF16Fixed(nid.szTip[:], a.buildTooltip())
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func (a *App) updateTrayTooltip() {
	a.updateTrayIconAndTooltip()
}

func (a *App) updateTrayIconAndTooltip() {
	if a.trayHwnd == 0 {
		return
	}
	a.mu.Lock()
	live := a.micLive
	a.mu.Unlock()

	icon := a.hIcon
	if live && a.hIconLive != 0 {
		icon = a.hIconLive
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = a.trayHwnd
	nid.uID = 1
	nid.uFlags = nifTip | nifIcon
	nid.hIcon = icon
	setUTF16Fixed(nid.szTip[:], a.buildTooltip())
	procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
}

func (a *App) removeTrayIcon() {
	if a.trayHwnd == 0 {
		return
	}
	var nid notifyIconDataW
	nid.cbSize = uint32(unsafe.Sizeof(nid))
	nid.hWnd = a.trayHwnd
	nid.uID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func (a *App) buildTooltip() string {
	a.mu.Lock()
	sess := a.activeSession
	paused := a.paused
	live := a.micLive
	a.mu.Unlock()

	if paused {
		return "DeskTap — Input Paused"
	}
	if sess != nil && live {
		return fmt.Sprintf("DeskTap — Mic LIVE (%s)", sess.DeviceName)
	}
	if sess != nil {
		return fmt.Sprintf("DeskTap — Connected: %s (%s)", sess.DeviceName, sess.ClientIP)
	}
	return fmt.Sprintf("DeskTap — Ready (%s)", a.currentURL())
}

func (a *App) refreshLANAddrs() {
	addrs := netinfo.ListLANIPv4()
	if len(addrs) == 0 {
		addrs = []netinfo.InterfaceAddr{{Name: "Localhost", IP: "127.0.0.1"}}
	}
	a.mu.Lock()
	a.lanAddrs = addrs
	if a.selectedIPIdx >= len(addrs) {
		a.selectedIPIdx = 0
	}
	a.mu.Unlock()
}

func (a *App) currentAddr() netinfo.InterfaceAddr {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.lanAddrs) == 0 {
		return netinfo.InterfaceAddr{Name: "Localhost", IP: "127.0.0.1"}
	}
	return a.lanAddrs[a.selectedIPIdx%len(a.lanAddrs)]
}

func (a *App) currentURL() string {
	addr := a.currentAddr()
	return fmt.Sprintf("https://%s:%d", addr.IP, a.actions.Port)
}

func (a *App) showTrayMenu() {
	a.refreshLANAddrs()
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	appendItem := func(flags uintptr, id uintptr, label string) {
		p, _ := syscall.UTF16PtrFromString(label)
		procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(p)))
	}

	urlStr := a.currentURL()
	appendItem(mfString, menuCopyURL, fmt.Sprintf("Copy URL: %s", urlStr))
	appendItem(mfString, menuShowQR, "Show Connect QR Code...")
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)

	a.mu.Lock()
	sess := a.activeSession
	paused := a.paused
	live := a.micLive
	vbReady := a.vbCableInstalled
	a.mu.Unlock()

	if sess != nil {
		appendItem(mfString|mfGrayed, 0, fmt.Sprintf("Connected: %s (%s)", sess.DeviceName, sess.ClientIP))
		if live {
			appendItem(mfString|mfGrayed, 0, "Microphone: LIVE")
			if a.actions.OnMuteMic != nil {
				appendItem(mfString, menuMuteMic, "Mute Remote Mic")
			}
		}
		appendItem(mfString, menuDisconnect, "Disconnect Active Session")
	} else {
		appendItem(mfString|mfGrayed, 0, "Status: Idle (Waiting for PIN)")
	}

	pauseFlags := uintptr(mfString)
	if paused {
		pauseFlags |= mfChecked
	}
	appendItem(pauseFlags, menuPause, "Pause Remote Input")
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	if vbReady {
		appendItem(mfString|mfGrayed, 0, "Phone Mic: Ready (VB-CABLE)")
	} else if a.actions.OnInstallVBCable != nil {
		appendItem(mfString, menuInstallVBCable, "Install Virtual Mic Driver (VB-CABLE)...")
	}
	if a.actions.OnCheckUpdates != nil {
		appendItem(mfString, menuCheckUpdates, "Check for Updates...")
	}
	if a.actions.IsInstalled {
		if a.actions.OnUninstall != nil {
			appendItem(mfString, menuUninstall, "Uninstall DeskTap...")
		}
	} else if a.actions.OnInstall != nil {
		appendItem(mfString, menuInstall, "Install Autostart Service...")
	}
	if a.actions.Version != "" {
		appendItem(mfString|mfGrayed, 0, fmt.Sprintf("Version: v%s", a.actions.Version))
	}
	appendItem(mfString, menuExit, "Exit DeskTap")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(a.trayHwnd)
	procTrackPopupMenu.Call(menu, tpmRightButton|tpmBottomAlign, uintptr(pt.X), uintptr(pt.Y), 0, a.trayHwnd, 0)
}

func (a *App) showPINPopupOnUIThread() {
	w := a.scale(340)
	h := a.scale(190)

	var wa rect
	procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	margin := a.scale(16)
	x := wa.Right - w - margin
	y := wa.Bottom - h - margin

	if a.pinHwnd == 0 {
		cls, _ := syscall.UTF16PtrFromString("DeskTapPinClass")
		title, _ := syscall.UTF16PtrFromString("DeskTap PIN")
		hwnd, _, _ := procCreateWindowExW.Call(
			wsExTopmost|wsExToolWindow|wsExNoActivate,
			uintptr(unsafe.Pointer(cls)),
			uintptr(unsafe.Pointer(title)),
			wsPopup,
			uintptr(x), uintptr(y), uintptr(w), uintptr(h),
			0, 0, a.hInstance, 0,
		)
		a.pinHwnd = hwnd
	} else {
		const swpNoActivate = 0x0010
		const hwndTopmost = ^uintptr(0)
		procSetWindowPos.Call(a.pinHwnd, hwndTopmost, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNoActivate)
	}

	if a.pinHwnd != 0 {
		procShowWindow.Call(a.pinHwnd, swShowNoActivate)
		procSetTimer.Call(a.pinHwnd, timerPinTick, 1000, 0)
		procInvalidateRect.Call(a.pinHwnd, 0, 1)
		procUpdateWindow.Call(a.pinHwnd)
	}
}

func (a *App) showQRWindowOnUIThread() {
	a.refreshLANAddrs()
	a.regenerateQRBitmap()

	w := a.scale(370)
	h := a.scale(485)

	var wa rect
	procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&wa)), 0)
	x := wa.Left + (wa.Right-wa.Left-w)/2
	y := wa.Top + (wa.Bottom-wa.Top-h)/2

	if a.qrHwnd == 0 {
		cls, _ := syscall.UTF16PtrFromString("DeskTapQRClass")
		title, _ := syscall.UTF16PtrFromString("Connect Phone — DeskTap")
		hwnd, _, _ := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(cls)),
			uintptr(unsafe.Pointer(title)),
			wsOverlapped|wsCaption|wsSysMenu,
			uintptr(x), uintptr(y), uintptr(w), uintptr(h),
			0, 0, a.hInstance, 0,
		)
		a.qrHwnd = hwnd
	}

	if a.qrHwnd != 0 {
		procShowWindow.Call(a.qrHwnd, swRestore)
		procShowWindow.Call(a.qrHwnd, swShow)
		procSetForegroundWindow.Call(a.qrHwnd)
		procInvalidateRect.Call(a.qrHwnd, 0, 1)
		procUpdateWindow.Call(a.qrHwnd)
	}
}

func (a *App) regenerateQRBitmap() {
	urlStr := a.currentURL()
	qr, err := qrcode.New(urlStr, qrcode.Medium)
	if err != nil {
		return
	}
	qr.DisableBorder = false
	a.mu.Lock()
	a.qrBitmap = qr.Bitmap()
	a.mu.Unlock()
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	globalAppMu.Lock()
	app := globalApp
	globalAppMu.Unlock()
	if app == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	}

	if app.msgShowQR != 0 && msg == app.msgShowQR {
		app.showQRWindowOnUIThread()
		return 0
	}

	switch msg {
	case wmUICallback:
		app.mu.Lock()
		pending := app.queue
		app.queue = nil
		app.mu.Unlock()
		for _, fn := range pending {
			fn()
		}
		return 0

	case wmTrayIcon:
		switch uint32(lParam) {
		case wmRButtonUp:
			app.showTrayMenu()
		case wmLButtonUp, wmLButtonDbl:
			app.showQRWindowOnUIThread()
		}
		return 0

	case wmCommand:
		cmdID := int(wParam & 0xFFFF)
		switch cmdID {
		case menuCopyURL:
			copyTextToClipboard(hwnd, app.currentURL())
		case menuShowQR:
			app.showQRWindowOnUIThread()
		case menuDisconnect:
			if app.actions.OnDisconnect != nil {
				go app.actions.OnDisconnect()
			}
		case menuPause:
			if app.actions.OnTogglePause != nil {
				go app.actions.OnTogglePause()
			}
		case menuMuteMic:
			if app.actions.OnMuteMic != nil {
				go app.actions.OnMuteMic()
			}
		case menuInstallVBCable:
			if app.actions.OnInstallVBCable != nil {
				go app.actions.OnInstallVBCable()
			}
		case menuCheckUpdates:
			if app.actions.OnCheckUpdates != nil {
				go app.actions.OnCheckUpdates()
			}
		case menuInstall:
			if app.actions.OnInstall != nil {
				go app.actions.OnInstall()
			}
		case menuUninstall:
			if app.actions.OnUninstall != nil {
				go app.actions.OnUninstall()
			}
		case menuExit:
			if app.actions.OnExit != nil {
				go app.actions.OnExit()
			} else {
				app.Quit()
			}
		}
		return 0

	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func pinWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	globalAppMu.Lock()
	app := globalApp
	globalAppMu.Unlock()
	if app == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	}

	switch msg {
	case wmEraseBkgnd:
		return 1

	case wmTimer:
		if wParam == timerPinTick {
			app.mu.Lock()
			ch := app.currentPIN
			app.mu.Unlock()
			if ch == nil || time.Until(ch.ExpiresAt) <= 0 {
				procKillTimer.Call(hwnd, timerPinTick)
				procShowWindow.Call(hwnd, swHide)
			} else {
				procInvalidateRect.Call(hwnd, 0, 0)
			}
		}
		return 0

	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		if ptInRect(x, y, app.pinDenyRect) {
			if app.actions.OnDenyPIN != nil {
				go app.actions.OnDenyPIN()
			}
			procKillTimer.Call(hwnd, timerPinTick)
			procShowWindow.Call(hwnd, swHide)
		}
		return 0

	case wmPaint:
		app.paintPINPopup(hwnd)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func qrWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	globalAppMu.Lock()
	app := globalApp
	globalAppMu.Unlock()
	if app == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return r
	}

	switch msg {
	case wmEraseBkgnd:
		return 1

	case wmClose:
		procShowWindow.Call(hwnd, swHide)
		return 0

	case wmTimer:
		if wParam == timerCopyMsg {
			procKillTimer.Call(hwnd, timerCopyMsg)
			app.mu.Lock()
			app.copiedNotice = false
			app.mu.Unlock()
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case wmLButtonUp:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		if ptInRect(x, y, app.qrCopyRect) {
			copyTextToClipboard(hwnd, app.currentURL())
			app.mu.Lock()
			app.copiedNotice = true
			app.mu.Unlock()
			procSetTimer.Call(hwnd, timerCopyMsg, 1800, 0)
			procInvalidateRect.Call(hwnd, 0, 0)
		} else if ptInRect(x, y, app.qrNextRect) {
			app.mu.Lock()
			if len(app.lanAddrs) > 1 {
				app.selectedIPIdx = (app.selectedIPIdx + 1) % len(app.lanAddrs)
			}
			app.mu.Unlock()
			app.regenerateQRBitmap()
			app.updateTrayTooltip()
			procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0

	case wmPaint:
		app.paintQRWindow(hwnd)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func (a *App) paintPINPopup(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))

	// Dark slate card background + cyan accent border
	fillSolid(hdc, rc, rgb(15, 23, 42))
	drawBorder(hdc, rc, rgb(56, 189, 248), a.scale(2))

	a.mu.Lock()
	ch := a.currentPIN
	a.mu.Unlock()
	if ch == nil {
		return
	}

	procSetBkMode.Call(hdc, transparent)

	pad := a.scale(16)
	drawLabel(hdc, rect{pad, a.scale(12), rc.Right - pad, a.scale(34)}, "DeskTap Pairing Request", a.scale(15), 700, rgb(56, 189, 248), dtLeft|dtSingleLine|dtVCenter)
	sub := fmt.Sprintf("%s  •  %s", ch.DeviceName, ch.ClientIP)
	drawLabel(hdc, rect{pad, a.scale(35), rc.Right - pad, a.scale(54)}, sub, a.scale(13), 400, rgb(203, 213, 225), dtLeft|dtSingleLine|dtVCenter)

	// Formatted 6-digit PIN pill
	pinBox := rect{pad, a.scale(62), rc.Right - pad, a.scale(124)}
	drawRoundBox(hdc, pinBox, a.scale(10), rgb(30, 41, 59), rgb(71, 85, 105))
	pinFormatted := ch.PIN
	if len(ch.PIN) == 6 {
		pinFormatted = ch.PIN[:3] + "   " + ch.PIN[3:]
	}
	drawLabel(hdc, pinBox, pinFormatted, a.scale(36), 700, rgb(248, 250, 252), dtCenter|dtSingleLine|dtVCenter)

	// Footer countdown + Deny button
	rem := int(time.Until(ch.ExpiresAt).Seconds())
	if rem < 0 {
		rem = 0
	}
	footer := fmt.Sprintf("Enter on phone · %ds left", rem)
	denyBtn := rect{rc.Right - pad - a.scale(84), a.scale(138), rc.Right - pad, a.scale(172)}
	a.pinDenyRect = denyBtn

	drawLabel(hdc, rect{pad, a.scale(138), denyBtn.Left - a.scale(8), a.scale(172)}, footer, a.scale(13), 400, rgb(148, 163, 184), dtLeft|dtSingleLine|dtVCenter)
	drawRoundBox(hdc, denyBtn, a.scale(8), rgb(153, 27, 27), rgb(220, 38, 38))
	drawLabel(hdc, denyBtn, "Deny", a.scale(14), 600, rgb(254, 242, 242), dtCenter|dtSingleLine|dtVCenter)
}

func (a *App) paintQRWindow(hwnd uintptr) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))

	var rc rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	fillSolid(hdc, rc, rgb(15, 23, 42))
	procSetBkMode.Call(hdc, transparent)

	pad := a.scale(20)
	drawLabel(hdc, rect{pad, a.scale(14), rc.Right - pad, a.scale(42)}, "Connect Your Phone to DeskTap", a.scale(18), 700, rgb(248, 250, 252), dtCenter|dtSingleLine|dtVCenter)
	drawLabel(hdc, rect{pad, a.scale(42), rc.Right - pad, a.scale(62)}, "Scan on the same Wi-Fi · HTTPS (accept local cert once)", a.scale(12), 400, rgb(148, 163, 184), dtCenter|dtSingleLine|dtVCenter)

	// Draw crisp QR bitmap on a bright white square
	a.mu.Lock()
	bitmap := a.qrBitmap
	copied := a.copiedNotice
	multiNet := len(a.lanAddrs) > 1
	a.mu.Unlock()

	qrSize := a.scale(236)
	qrLeft := (rc.Right - qrSize) / 2
	qrTop := a.scale(74)
	qrBox := rect{qrLeft, qrTop, qrLeft + qrSize, qrTop + qrSize}
	drawRoundBox(hdc, rect{qrBox.Left - a.scale(8), qrBox.Top - a.scale(8), qrBox.Right + a.scale(8), qrBox.Bottom + a.scale(8)}, a.scale(12), rgb(255, 255, 255), rgb(255, 255, 255))

	if len(bitmap) > 0 {
		n := int32(len(bitmap))
		cell := qrSize / n
		if cell < 1 {
			cell = 1
		}
		actual := cell * n
		offX := qrLeft + (qrSize-actual)/2
		offY := qrTop + (qrSize-actual)/2
		blackBrush, _, _ := procCreateSolidBrush.Call(rgb(15, 23, 42))
		for row := int32(0); row < n; row++ {
			for col := int32(0); col < n; col++ {
				if bitmap[row][col] {
					r := rect{
						Left:   offX + col*cell,
						Top:    offY + row*cell,
						Right:  offX + (col+1)*cell,
						Bottom: offY + (row+1)*cell,
					}
					procFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), blackBrush)
				}
			}
		}
		procDeleteObject.Call(blackBrush)
	}

	addr := a.currentAddr()
	urlStr := a.currentURL()
	drawLabel(hdc, rect{pad, qrBox.Bottom + a.scale(18), rc.Right - pad, qrBox.Bottom + a.scale(44)}, urlStr, a.scale(17), 700, rgb(56, 189, 248), dtCenter|dtSingleLine|dtVCenter)
	drawLabel(hdc, rect{pad, qrBox.Bottom + a.scale(44), rc.Right - pad, qrBox.Bottom + a.scale(64)}, fmt.Sprintf("Adapter: %s", addr.Name), a.scale(12), 400, rgb(148, 163, 184), dtCenter|dtSingleLine|dtVCenter)

	btnTop := qrBox.Bottom + a.scale(76)
	btnBottom := btnTop + a.scale(38)
	copyLabel := "Copy URL"
	if copied {
		copyLabel = "Copied!"
	}

	if multiNet {
		mid := rc.Right / 2
		gap := a.scale(8)
		a.qrCopyRect = rect{pad, btnTop, mid - gap/2, btnBottom}
		a.qrNextRect = rect{mid + gap/2, btnTop, rc.Right - pad, btnBottom}
		drawRoundBox(hdc, a.qrCopyRect, a.scale(8), rgb(2, 132, 199), rgb(56, 189, 248))
		drawLabel(hdc, a.qrCopyRect, copyLabel, a.scale(14), 600, rgb(248, 250, 252), dtCenter|dtSingleLine|dtVCenter)
		drawRoundBox(hdc, a.qrNextRect, a.scale(8), rgb(30, 41, 59), rgb(71, 85, 105))
		drawLabel(hdc, a.qrNextRect, "Switch Network", a.scale(14), 600, rgb(226, 232, 240), dtCenter|dtSingleLine|dtVCenter)
	} else {
		a.qrCopyRect = rect{pad + a.scale(40), btnTop, rc.Right - pad - a.scale(40), btnBottom}
		a.qrNextRect = rect{}
		drawRoundBox(hdc, a.qrCopyRect, a.scale(8), rgb(2, 132, 199), rgb(56, 189, 248))
		drawLabel(hdc, a.qrCopyRect, copyLabel, a.scale(14), 600, rgb(248, 250, 252), dtCenter|dtSingleLine|dtVCenter)
	}
}

func rgb(r, g, b byte) uintptr {
	return uintptr(r) | uintptr(g)<<8 | uintptr(b)<<16
}

func fillSolid(hdc uintptr, rc rect, color uintptr) {
	b, _, _ := procCreateSolidBrush.Call(color)
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&rc)), b)
	procDeleteObject.Call(b)
}

func drawBorder(hdc uintptr, rc rect, color uintptr, thickness int32) {
	b, _, _ := procCreateSolidBrush.Call(color)
	top := rect{rc.Left, rc.Top, rc.Right, rc.Top + thickness}
	bot := rect{rc.Left, rc.Bottom - thickness, rc.Right, rc.Bottom}
	left := rect{rc.Left, rc.Top, rc.Left + thickness, rc.Bottom}
	right := rect{rc.Right - thickness, rc.Top, rc.Right, rc.Bottom}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&top)), b)
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&bot)), b)
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&left)), b)
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&right)), b)
	procDeleteObject.Call(b)
}

func drawRoundBox(hdc uintptr, rc rect, radius int32, fillColor, borderColor uintptr) {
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

func drawLabel(hdc uintptr, rc rect, text string, height int32, weight int32, color uintptr, flags uintptr) {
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

func ptInRect(x, y int32, r rect) bool {
	return x >= r.Left && x <= r.Right && y >= r.Top && y <= r.Bottom
}

func setUTF16Fixed(dst []uint16, s string) {
	u, _ := syscall.UTF16FromString(s)
	if len(u) > len(dst) {
		u = u[:len(dst)]
		u[len(u)-1] = 0
	}
	copy(dst, u)
}

func copyTextToClipboard(hwnd uintptr, text string) {
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return
	}
	byteLen := uintptr(len(u16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(u16))
	copy(dst, u16)
	procGlobalUnlock.Call(hMem)

	ok, _, _ := procOpenClipboard.Call(hwnd)
	if ok == 0 {
		return
	}
	procEmptyClipboard.Call()
	procSetClipboardData.Call(cfUnicodeText, hMem)
	procCloseClipboard.Call()
}

// createDeskTapIcon draws a clean 32x32 ARGB DeskTap icon (optional bright red dot when phone mic is LIVE).
func createDeskTapIcon(micLive bool) uintptr {
	const size = 32
	var bih bitmapInfoHeader
	bih.biSize = uint32(unsafe.Sizeof(bih))
	bih.biWidth = size
	bih.biHeight = -size // top-down DIB
	bih.biPlanes = 1
	bih.biBitCount = 32
	bih.biCompression = biRGB

	var bits unsafe.Pointer
	hbmColor, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bih)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hbmColor == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(hbmColor)

	pixels := unsafe.Slice((*uint32)(bits), size*size)
	argb := func(a, r, g, b byte) uint32 {
		return uint32(a)<<24 | uint32(r)<<16 | uint32(g)<<8 | uint32(b)
	}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			// Rounded square background
			dx := 0
			dy := 0
			if x < 6 {
				dx = 6 - x
			} else if x > 25 {
				dx = x - 25
			}
			if y < 6 {
				dy = 6 - y
			} else if y > 25 {
				dy = y - 25
			}
			if dx*dx+dy*dy > 36 {
				pixels[y*size+x] = 0
				continue
			}
			// Outer cyan border
			if x == 1 || x == 30 || y == 1 || y == 30 {
				pixels[y*size+x] = argb(255, 56, 189, 248)
				continue
			}
			pixels[y*size+x] = argb(255, 15, 23, 42)
		}
	}

	// Trackpad rectangle (top) + two click buttons (bottom) in bright cyan
	for y := 6; y <= 18; y++ {
		for x := 6; x <= 25; x++ {
			if y == 6 || y == 18 || x == 6 || x == 25 {
				pixels[y*size+x] = argb(255, 56, 189, 248)
			} else {
				pixels[y*size+x] = argb(255, 30, 58, 95)
			}
		}
	}
	// Tap dot inside trackpad
	for y := 10; y <= 14; y++ {
		for x := 14; x <= 18; x++ {
			if (x-16)*(x-16)+(y-12)*(y-12) <= 5 {
				pixels[y*size+x] = argb(255, 248, 250, 252)
			}
		}
	}
	// Left & right buttons below trackpad
	for y := 21; y <= 25; y++ {
		for x := 6; x <= 14; x++ {
			pixels[y*size+x] = argb(255, 56, 189, 248)
		}
		for x := 17; x <= 25; x++ {
			pixels[y*size+x] = argb(255, 14, 165, 233)
		}
	}

	// Red recording/LIVE badge in top-right corner when phone mic is actively streaming
	if micLive {
		for y := 1; y <= 13; y++ {
			for x := 18; x <= 30; x++ {
				d2 := (x-24)*(x-24) + (y-7)*(y-7)
				if d2 <= 25 {
					pixels[y*size+x] = argb(255, 239, 68, 68)
				} else if d2 <= 36 {
					pixels[y*size+x] = argb(255, 255, 255, 255)
				}
			}
		}
	}

	hbmMask, _, _ := procCreateBitmap.Call(size, size, 1, 1, 0)
	if hbmMask == 0 {
		return 0
	}
	defer procDeleteObject.Call(hbmMask)

	ii := iconInfo{
		fIcon:    1,
		hbmMask:  hbmMask,
		hbmColor: hbmColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}
