//go:build windows

package wingui

import (
	"syscall"
	"unsafe"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")

	procGetModuleHandleW     = kernel32.NewProc("GetModuleHandleW")
	procRegisterClassExW     = user32.NewProc("RegisterClassExW")
	procCreateWindowExW      = user32.NewProc("CreateWindowExW")
	procDestroyWindow        = user32.NewProc("DestroyWindow")
	procShowWindow           = user32.NewProc("ShowWindow")
	procUpdateWindow         = user32.NewProc("UpdateWindow")
	procMoveWindow           = user32.NewProc("MoveWindow")
	procGetClientRect        = user32.NewProc("GetClientRect")
	procGetWindowRect        = user32.NewProc("GetWindowRect")
	procSetForegroundWindow  = user32.NewProc("SetForegroundWindow")
	procIsIconic             = user32.NewProc("IsIconic")
	procEnableWindow         = user32.NewProc("EnableWindow")
	procSetFocus             = user32.NewProc("SetFocus")
	procGetMessageW          = user32.NewProc("GetMessageW")
	procIsDialogMessageW     = user32.NewProc("IsDialogMessageW")
	procTranslateMessage     = user32.NewProc("TranslateMessage")
	procDispatchMessageW     = user32.NewProc("DispatchMessageW")
	procDefWindowProcW       = user32.NewProc("DefWindowProcW")
	procPostQuitMessage      = user32.NewProc("PostQuitMessage")
	procPostMessageW         = user32.NewProc("PostMessageW")
	procSendMessageW         = user32.NewProc("SendMessageW")
	procSetTimer             = user32.NewProc("SetTimer")
	procKillTimer            = user32.NewProc("KillTimer")
	procBeginPaint           = user32.NewProc("BeginPaint")
	procEndPaint             = user32.NewProc("EndPaint")
	procInvalidateRect       = user32.NewProc("InvalidateRect")
	procLoadCursorW          = user32.NewProc("LoadCursorW")
	procGetSystemMetrics     = user32.NewProc("GetSystemMetrics")
	procGetDpiForWindow      = user32.NewProc("GetDpiForWindow")
	procSetWindowTextW       = user32.NewProc("SetWindowTextW")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW       = user32.NewProc("GetWindowTextW")
	procMessageBoxW          = user32.NewProc("MessageBoxW")
	procDrawTextW            = user32.NewProc("DrawTextW")
	procFillRect             = user32.NewProc("FillRect")

	procCreateFontW          = gdi32.NewProc("CreateFontW")
	procCreateSolidBrush     = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject         = gdi32.NewProc("DeleteObject")
	procSelectObject         = gdi32.NewProc("SelectObject")
	procSetTextColor         = gdi32.NewProc("SetTextColor")
	procSetBkColor           = gdi32.NewProc("SetBkColor")
	procSetBkMode            = gdi32.NewProc("SetBkMode")
	procCreateCompatibleDC   = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC             = gdi32.NewProc("DeleteDC")
	procCreateDIBSection     = gdi32.NewProc("CreateDIBSection")
	procBitBlt               = gdi32.NewProc("BitBlt")

	procDwmSetWindowAttribute = dwmapi.NewProc("DwmSetWindowAttribute")
)

// Win32 Window & Control constants
const (
	wsOverlappedWindow = 0x00CF0000
	wsPopup            = 0x80000000
	wsCaption          = 0x00C00000
	wsSysMenu          = 0x00080000
	wsThickFrame       = 0x00040000
	wsMinimizeBox      = 0x00020000
	wsChild            = 0x40000000
	wsVisible          = 0x10000000
	wsTabStop          = 0x00010000
	wsBorder           = 0x00800000
	wsVScroll          = 0x00200000
	wsClipChildren     = 0x02000000

	wsExClientEdge = 0x00000200

	bsPushButton    = 0x00000000
	bsDefPushButton = 0x00000001
	bsAutoCheckBox  = 0x00000003

	esLeft        = 0x0000
	esMultiline   = 0x0004
	esPassword    = 0x0020
	esAutoVScroll = 0x0040
	esAutoHScroll = 0x0080
	esReadOnly    = 0x0800
	esWantReturn  = 0x1000

	lbsNotify       = 0x0001
	lbsNoIntegralHt = 0x0100

	cbsDropDownList = 0x0003
	cbsHasStrings   = 0x0200

	ssLeft         = 0x0000
	ssNoPrefix     = 0x0080
	ssEndEllipsis  = 0x4000

	wmCreate         = 0x0001
	wmDestroy        = 0x0002
	wmSize           = 0x0005
	wmPaint          = 0x000F
	wmClose          = 0x0010
	wmEraseBkgnd     = 0x0014
	wmSetFont        = 0x0030
	wmCommand        = 0x0111
	wmTimer          = 0x0113
	wmCtlColorEdit   = 0x0133
	wmCtlColorList   = 0x0134
	wmCtlColorBtn    = 0x0135
	wmCtlColorStatic = 0x0138

	wmAppEvent  = 0x8010
	wmAppShow   = 0x8011
	wmAppModels = 0x8012
	wmAppTest   = 0x8013

	emSetSel         = 0x00B1
	emReplaceSel     = 0x00C2
	emSetPasswordCh  = 0x00CC
	emSetCueBanner   = 0x1501
	enChange         = 0x0300

	lbAddString    = 0x0180
	lbResetContent = 0x0184
	lbSetCurSel    = 0x0186
	lbGetCurSel    = 0x0188
	lbnSelChange   = 1

	cbAddString   = 0x0143
	cbGetCurSel   = 0x0147
	cbSetCurSel   = 0x014E
	cbnSelChange  = 1

	bmGetCheck = 0x00F0
	bmSetCheck = 0x00F1
	bstChecked = 1

	swHide    = 0
	swShow    = 5
	swRestore = 9

	idcArrow = 32512

	mbOK      = 0x00000000
	mbYesNo   = 0x00000004
	mbIconQ   = 0x00000020
	idYes     = 6
)

// COLORREF helper (0x00BBGGRR)
func rgbRef(r, g, b byte) uintptr {
	return uintptr(uint32(r) | uint32(g)<<8 | uint32(b)<<16)
}

var (
	colBgDark    = rgbRef(22, 11, 7)    // #160b07 deep Dune night
	colBgSurface = rgbRef(36, 19, 11)   // #24130b warm dark sand
	colBgPrompt  = rgbRef(25, 42, 56)   // #192a38 dusk confirm panel
	colCream     = rgbRef(253, 243, 214) // #fdf3d6
	colGold      = rgbRef(243, 213, 148) // #f3d594
	colTick      = rgbRef(247, 197, 102) // #f7c566
	colHaze      = rgbRef(191, 168, 138) // #bfa88a
)

type rect struct {
	Left, Top, Right, Bottom int32
}

type point struct {
	X, Y int32
}

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type msgStruct struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type paintStruct struct {
	Hdc        uintptr
	FErase     int32
	RcPaint    rect
	FRestore   int32
	FIncUpdate int32
	RgbReserve [32]byte
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

func utf16Ptr(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(s)
	return p
}

func enableDarkTitleBar(hwnd uintptr) {
	if procDwmSetWindowAttribute.Find() != nil || hwnd == 0 {
		return
	}
	var dark int32 = 1
	// Attribute 20 (Windows 10 20H1+ & Win 11), fallback 19 (Windows 10 1903/1909)
	r, _, _ := procDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4)
	if r != 0 {
		procDwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&dark)), 4)
	}
}

func windowDPI(hwnd uintptr) int {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		d, _, _ := procGetDpiForWindow.Call(hwnd)
		if d >= 72 && d <= 480 {
			return int(d)
		}
	}
	return 96
}

func dpiScale(px, dpi int) int {
	return (px*dpi + 48) / 96
}

func createFont(face string, heightPx int, weight int) uintptr {
	f := utf16Ptr(face)
	h, _, _ := procCreateFontW.Call(
		uintptr(int32(-heightPx)),
		0, 0, 0,
		uintptr(weight),
		0, 0, 0,
		1, // DEFAULT_CHARSET
		0, 0,
		5, // CLEARTYPE_QUALITY
		0,
		uintptr(unsafe.Pointer(f)),
	)
	return h
}

func createControl(exStyle uint32, cls, text string, style uint32, x, y, w, h int, parent uintptr, id uintptr, font uintptr) uintptr {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(utf16Ptr(cls))),
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(style),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		parent, id, hInst, 0,
	)
	if hwnd != 0 && font != 0 {
		procSendMessageW.Call(hwnd, wmSetFont, font, 1)
	}
	return hwnd
}

func setCueBanner(editHWND uintptr, placeholder string) {
	if editHWND == 0 {
		return
	}
	p := utf16Ptr(placeholder)
	procSendMessageW.Call(editHWND, emSetCueBanner, 1, uintptr(unsafe.Pointer(p)))
}

func setText(hwnd uintptr, s string) {
	if hwnd != 0 {
		procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(s))))
	}
}

func getText(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 || n > 65536 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func appendEditText(hwnd uintptr, line string) {
	if hwnd == 0 {
		return
	}
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if length > 28000 {
		setText(hwnd, "")
		length = 0
	}
	procSendMessageW.Call(hwnd, emSetSel, length, length)
	p := utf16Ptr(line + "\r\n")
	procSendMessageW.Call(hwnd, emReplaceSel, 0, uintptr(unsafe.Pointer(p)))
}

func moveControl(hwnd uintptr, x, y, w, h int) {
	if hwnd != 0 {
		procMoveWindow.Call(hwnd, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 1)
	}
}

func showControl(hwnd uintptr, visible bool) {
	if hwnd == 0 {
		return
	}
	if visible {
		procShowWindow.Call(hwnd, swShow)
	} else {
		procShowWindow.Call(hwnd, swHide)
	}
}

func enableControl(hwnd uintptr, enabled bool) {
	if hwnd == 0 {
		return
	}
	var v uintptr
	if enabled {
		v = 1
	}
	procEnableWindow.Call(hwnd, v)
}

func lbClear(hwnd uintptr) {
	procSendMessageW.Call(hwnd, lbResetContent, 0, 0)
}

func lbAdd(hwnd uintptr, text string) {
	p := utf16Ptr(text)
	procSendMessageW.Call(hwnd, lbAddString, 0, uintptr(unsafe.Pointer(p)))
}

func lbCurSel(hwnd uintptr) int {
	r, _, _ := procSendMessageW.Call(hwnd, lbGetCurSel, 0, 0)
	return int(int32(r))
}

func lbSetSel(hwnd uintptr, idx int) {
	procSendMessageW.Call(hwnd, lbSetCurSel, uintptr(idx), 0)
}

func cbAdd(hwnd uintptr, text string) {
	p := utf16Ptr(text)
	procSendMessageW.Call(hwnd, cbAddString, 0, uintptr(unsafe.Pointer(p)))
}

func cbCurSel(hwnd uintptr) int {
	r, _, _ := procSendMessageW.Call(hwnd, cbGetCurSel, 0, 0)
	return int(int32(r))
}

func cbSetSel(hwnd uintptr, idx int) {
	procSendMessageW.Call(hwnd, cbSetCurSel, uintptr(idx), 0)
}

func isChecked(hwnd uintptr) bool {
	r, _, _ := procSendMessageW.Call(hwnd, bmGetCheck, 0, 0)
	return r == bstChecked
}

func setChecked(hwnd uintptr, on bool) {
	var v uintptr
	if on {
		v = bstChecked
	}
	procSendMessageW.Call(hwnd, bmSetCheck, v, 0)
}

func centerPosition(w, h int) (int, int) {
	sw, _, _ := procGetSystemMetrics.Call(0) // SM_CXSCREEN
	sh, _, _ := procGetSystemMetrics.Call(1) // SM_CYSCREEN
	x := (int(sw) - w) / 2
	y := (int(sh) - h) / 2
	if x < 20 {
		x = 20
	}
	if y < 20 {
		y = 20
	}
	return x, y
}
