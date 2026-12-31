//go:build windows

package winplatform

import (
	"math"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	procRegisterClassExW   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW    = user32.NewProc("CreateWindowExW")
	procDefWindowProcW     = user32.NewProc("DefWindowProcW")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procRegisterHotKey     = user32.NewProc("RegisterHotKey")
	procUnregisterHotKey   = user32.NewProc("UnregisterHotKey")
	procCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	procAppendMenuW        = user32.NewProc("AppendMenuW")
	procTrackPopupMenu     = user32.NewProc("TrackPopupMenu")
	procDestroyMenu        = user32.NewProc("DestroyMenu")
	procGetCursorPos       = user32.NewProc("GetCursorPos")
	procCreateIconIndirect = user32.NewProc("CreateIconIndirect")
	procDestroyIcon        = user32.NewProc("DestroyIcon")
	procCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	procCreateBitmap       = gdi32.NewProc("CreateBitmap")
	procGetModuleHandleW   = kernel32.NewProc("GetModuleHandleW")
	procShellNotifyIconW   = shell32.NewProc("Shell_NotifyIconW")
)

const (
	wmDestroy    = 0x0002
	wmCommand    = 0x0111
	wmHotkey     = 0x0312
	wmAppTray    = 0x8001
	wmLButtonUp  = 0x0202
	wmRButtonUp  = 0x0205
	wmLButtonDbl = 0x0203

	nimAdd    = 0x00000000
	nimDelete = 0x00000002
	nifMsg    = 0x00000001
	nifIcon   = 0x00000002
	nifTip    = 0x00000004

	mfString    = 0x00000000
	mfSeparator = 0x00000800
	tpmBottom   = 0x0020
	tpmLeft     = 0x0000

	cmdOpen  = 1001
	cmdVoice = 1002
	cmdStop  = 1003
	cmdQuit  = 1004
)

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
	Pt      pointStruct
}

type pointStruct struct {
	X int32
	Y int32
}

type notifyIconDataW struct {
	CbSize           uint32
	Hwnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         [16]byte
	HBalloonIcon     uintptr
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

// StartTrayAndHotkeys creates a native Windows system tray icon with Dune sun artwork,
// context menu, and global hotkey listener on a dedicated locked OS thread.
func (p *WindowsPlatform) StartTrayAndHotkeys(hotkey string, onOpen, onVoice, onStop, onQuit func()) {
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hInst, _, _ := procGetModuleHandleW.Call(0)
		clsName, _ := syscall.UTF16PtrFromString("SkylineWinTrayClass")
		winTitle, _ := syscall.UTF16PtrFromString("Skyline Tray")

		var trayHWND uintptr
		var hIcon uintptr

		wndProc := syscall.NewCallback(func(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
			switch msg {
			case wmHotkey:
				if onVoice != nil {
					go onVoice()
				}
				return 0
			case wmAppTray:
				switch uint32(lParam & 0xFFFF) {
				case wmLButtonUp, wmLButtonDbl:
					if onOpen != nil {
						go onOpen()
					}
				case wmRButtonUp:
					showTrayMenu(hwnd)
				}
				return 0
			case wmCommand:
				switch uint32(wParam & 0xFFFF) {
				case cmdOpen:
					if onOpen != nil {
						go onOpen()
					}
				case cmdVoice:
					if onVoice != nil {
						go onVoice()
					}
				case cmdStop:
					if onStop != nil {
						go onStop()
					}
				case cmdQuit:
					removeTrayIcon(hwnd)
					procUnregisterHotKey.Call(hwnd, 1)
					if hIcon != 0 {
						procDestroyIcon.Call(hIcon)
					}
					procPostQuitMessage.Call(0)
					if onQuit != nil {
						go onQuit()
					}
				}
				return 0
			case wmDestroy:
				removeTrayIcon(hwnd)
				procPostQuitMessage.Call(0)
				return 0
			}
			ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
			return ret
		})

		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			LpfnWndProc:   wndProc,
			HInstance:     hInst,
			LpszClassName: clsName,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

		trayHWND, _, _ = procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(clsName)),
			uintptr(unsafe.Pointer(winTitle)),
			0, 0, 0, 0, 0,
			0, 0, hInst, 0,
		)
		if trayHWND == 0 {
			return
		}

		hIcon = CreateDuneSunIcon()
		addTrayIcon(trayHWND, hIcon, "Skyline — Windows Voice & AI Agent ("+hotkey+")")

		mods, vk := parseWindowsHotkey(hotkey)
		// MOD_NOREPEAT = 0x4000
		ok, _, _ := procRegisterHotKey.Call(trayHWND, 1, uintptr(mods|0x4000), uintptr(vk))
		if ok == 0 {
			// Fallback to Alt+Shift+Space if primary shortcut is taken
			procRegisterHotKey.Call(trayHWND, 1, uintptr(0x0001|0x0004|0x4000), 0x20)
		}

		var m msgStruct
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		}
	}()
}

// WatchDoubleEsc monitors rapid Escape-Escape presses as an instant emergency stop kill switch.
func (p *WindowsPlatform) WatchDoubleEsc(enabled func() bool, onStop func()) {
	go func() {
		const vkEscape = 0x1B
		wasDown := false
		var lastTap time.Time
		ticker := time.NewTicker(30 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-p.stopTracking:
				return
			case <-ticker.C:
				if enabled != nil && !enabled() {
					wasDown = false
					continue
				}
				state, _, _ := procGetAsyncKeyState.Call(vkEscape)
				isDown := (uint16(state) & 0x8000) != 0
				if isDown && !wasDown {
					now := time.Now()
					if !lastTap.IsZero() && now.Sub(lastTap) <= 450*time.Millisecond {
						lastTap = time.Time{}
						if onStop != nil {
							go onStop()
						}
					} else {
						lastTap = now
					}
				}
				wasDown = isDown
			}
		}
	}()
}

func addTrayIcon(hwnd, hIcon uintptr, tip string) {
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	nid.UFlags = nifMsg | nifIcon | nifTip
	nid.UCallbackMessage = wmAppTray
	nid.HIcon = hIcon
	u16, _ := syscall.UTF16FromString(tip)
	copy(nid.SzTip[:], u16)
	procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
}

func removeTrayIcon(hwnd uintptr) {
	var nid notifyIconDataW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.Hwnd = hwnd
	nid.UID = 1
	procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
}

func showTrayMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	appendMenuItem(menu, cmdOpen, "Show Skyline Window")
	appendMenuItem(menu, cmdVoice, "Start / Stop Voice Command")
	appendMenuItem(menu, cmdStop, "Emergency Stop Task (Esc Esc)")
	procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	appendMenuItem(menu, cmdQuit, "Quit Skyline")

	var pt pointStruct
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	procTrackPopupMenu.Call(menu, tpmBottom|tpmLeft, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
}

func appendMenuItem(menu uintptr, id uintptr, label string) {
	p, _ := syscall.UTF16PtrFromString(label)
	procAppendMenuW.Call(menu, mfString, id, uintptr(unsafe.Pointer(p)))
}

func parseWindowsHotkey(hotkey string) (uint32, uint32) {
	const (
		modAlt   = 0x0001
		modCtrl  = 0x0002
		modShift = 0x0004
		modWin   = 0x0008
	)
	var mods uint32
	var vk uint32 = 0x20 // VK_SPACE
	for _, part := range strings.Split(strings.ToLower(hotkey), "+") {
		switch strings.TrimSpace(part) {
		case "ctrl", "control":
			mods |= modCtrl
		case "alt":
			mods |= modAlt
		case "shift":
			mods |= modShift
		case "win", "super":
			mods |= modWin
		case "space":
			vk = 0x20
		default:
			if k, ok := resolveVK(part); ok {
				vk = uint32(k)
			}
		}
	}
	if mods == 0 {
		mods = modCtrl | modShift
	}
	return mods, vk
}

// CreateDuneSunIcon draws Skyline's 32x32 golden sun over desert dusk into a Win32 HICON in memory.
func CreateDuneSunIcon() uintptr {
	const size = 32
	bih := bitmapInfoHeader{
		BiSize:        uint32(unsafe.Sizeof(bitmapInfoHeader{})),
		BiWidth:       size,
		BiHeight:      -size,
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: 0,
	}
	var bits unsafe.Pointer
	hColor, _, _ := procCreateDIBSection.Call(0, uintptr(unsafe.Pointer(&bih)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hColor == 0 || bits == nil {
		return 0
	}
	pix := unsafe.Slice((*byte)(bits), size*size*4)

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) - 15.5
			dy := float64(y) - 15.5
			dist := math.Hypot(dx, dy)
			idx := (y*size + x) * 4
			if dist > 15.2 {
				continue
			}
			t := float64(y) / float64(size)
			r := byte(20 + 185*t)
			g := byte(34 + 100*t)
			b := byte(47 + 45*(1-t))

			sunDist := math.Hypot(float64(x)-16.0, float64(y)-13.5)
			if sunDist < 7.5 {
				r, g, b = 253, 243, 214
			} else if sunDist < 11.0 {
				blend := 1.0 - (sunDist-7.5)/3.5
				r = byte(float64(r)*(1-blend) + 247*blend)
				g = byte(float64(g)*(1-blend) + 197*blend)
				b = byte(float64(b)*(1-blend) + 102*blend)
			}
			duneY := 21.5 + 2.2*math.Sin(float64(x)*0.22)
			if float64(y) > duneY {
				r, g, b = 42, 18, 8
			}
			pix[idx+0] = b
			pix[idx+1] = g
			pix[idx+2] = r
			pix[idx+3] = 255
		}
	}

	hMask, _, _ := procCreateBitmap.Call(size, size, 1, 1, 0)
	info := iconInfo{
		FIcon:    1,
		HbmMask:  hMask,
		HbmColor: hColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&info)))
	procDeleteObject.Call(hColor)
	if hMask != 0 {
		procDeleteObject.Call(hMask)
	}
	return hIcon
}
