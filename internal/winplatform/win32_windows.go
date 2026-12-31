//go:build windows

package winplatform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"skyline-windows/internal/core"
)

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")
	shcore   = syscall.NewLazyDLL("shcore.dll")
	winmm    = syscall.NewLazyDLL("winmm.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procSetProcessDpiAwareness        = shcore.NewProc("SetProcessDpiAwareness")

	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procAttachThreadInput        = user32.NewProc("AttachThreadInput")
	procShowWindow               = user32.NewProc("ShowWindow")
	procIsIconic                 = user32.NewProc("IsIconic")
	procIsWindow                 = user32.NewProc("IsWindow")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procGetWindowRect            = user32.NewProc("GetWindowRect")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procEnumWindows              = user32.NewProc("EnumWindows")
	procEnumChildWindows         = user32.NewProc("EnumChildWindows")
	procGetSystemMetrics         = user32.NewProc("GetSystemMetrics")
	procSendInput                = user32.NewProc("SendInput")
	procGetAsyncKeyState         = user32.NewProc("GetAsyncKeyState")
	procOpenClipboard            = user32.NewProc("OpenClipboard")
	procCloseClipboard           = user32.NewProc("CloseClipboard")
	procEmptyClipboard           = user32.NewProc("EmptyClipboard")
	procGetClipboardData         = user32.NewProc("GetClipboardData")
	procSetClipboardData         = user32.NewProc("SetClipboardData")
	procGetDC                    = user32.NewProc("GetDC")
	procReleaseDC                = user32.NewProc("ReleaseDC")
	procPrintWindow              = user32.NewProc("PrintWindow")
	procDrawFocusRect            = user32.NewProc("DrawFocusRect")
	procFrameRect                = user32.NewProc("FrameRect")
	procInvalidateRect           = user32.NewProc("InvalidateRect")

	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procGetDIBits              = gdi32.NewProc("GetDIBits")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")

	procOpenProcess               = kernel32.NewProc("OpenProcess")
	procCloseHandle               = kernel32.NewProc("CloseHandle")
	procQueryFullProcessImageName = kernel32.NewProc("QueryFullProcessImageNameW")
	procGlobalAlloc               = kernel32.NewProc("GlobalAlloc")
	procGlobalLock                = kernel32.NewProc("GlobalLock")
	procGlobalUnlock              = kernel32.NewProc("GlobalUnlock")
	procLstrlenW                  = kernel32.NewProc("lstrlenW")
	procRtlMoveMemory             = kernel32.NewProc("RtlMoveMemory")
	procGetDiskFreeSpaceExW       = kernel32.NewProc("GetDiskFreeSpaceExW")

	procShellExecuteW = shell32.NewProc("ShellExecuteW")
)

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

// WindowsPlatform is the real Windows 10 x64 Platform implementation.
type WindowsPlatform struct {
	mu           sync.RWMutex
	lastTarget   uintptr
	ownPID       uint32
	revision     int
	uia          *uiaWorker
	recorder     *winMMRecorder
	stopTracking chan struct{}
}

func NewPlatform() Platform {
	return &WindowsPlatform{
		ownPID:       uint32(os.Getpid()),
		recorder:     newWinMMRecorder(),
		stopTracking: make(chan struct{}),
	}
}

func (p *WindowsPlatform) Init() {
	initDPIAwareness()
	p.uia = startUIAWorker()
	go p.trackForegroundLoop()
}

func (p *WindowsPlatform) Shutdown() {
	select {
	case <-p.stopTracking:
	default:
		close(p.stopTracking)
	}
	if p.uia != nil {
		p.uia.Close()
	}
	if p.recorder != nil && p.recorder.IsRecording() {
		_, _ = p.recorder.Stop()
	}
}

func (p *WindowsPlatform) Recorder() AudioRecorder {
	return p.recorder
}

func initDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (DPI_AWARENESS_CONTEXT)-4
	const perMonitorV2 = ^uintptr(3)
	if procSetProcessDpiAwarenessContext.Find() == nil {
		r, _, _ := procSetProcessDpiAwarenessContext.Call(perMonitorV2)
		if r != 0 {
			return
		}
	}
	if procSetProcessDpiAwareness.Find() == nil {
		_, _, _ = procSetProcessDpiAwareness.Call(2) // PROCESS_PER_MONITOR_DPI_AWARE
		return
	}
	if procSetProcessDPIAware.Find() == nil {
		_, _, _ = procSetProcessDPIAware.Call()
	}
}

func (p *WindowsPlatform) isSkylineWindow(hwnd uintptr) bool {
	if hwnd == 0 {
		return true
	}
	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	if pid == p.ownPID {
		return true
	}
	title := strings.ToLower(getWindowText(hwnd))
	if strings.Contains(title, "skyline —") || title == "skyline" {
		return true
	}
	return false
}

func (p *WindowsPlatform) trackForegroundLoop() {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopTracking:
			return
		case <-ticker.C:
			hwnd, _, _ := procGetForegroundWindow.Call()
			if hwnd != 0 && !p.isSkylineWindow(hwnd) && getWindowText(hwnd) != "" {
				p.mu.Lock()
				p.lastTarget = hwnd
				p.mu.Unlock()
			}
		}
	}
}

func (p *WindowsPlatform) targetWindow() uintptr {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg != 0 && !p.isSkylineWindow(fg) && getWindowText(fg) != "" {
		p.mu.Lock()
		p.lastTarget = fg
		p.mu.Unlock()
		return fg
	}
	p.mu.RLock()
	last := p.lastTarget
	p.mu.RUnlock()
	if last != 0 {
		valid, _, _ := procIsWindow.Call(last)
		vis, _, _ := procIsWindowVisible.Call(last)
		if valid != 0 && vis != 0 && !p.isSkylineWindow(last) {
			return last
		}
	}
	// Fallback: pick top-most visible non-Skyline normal window.
	wins := p.listTopWindows()
	if len(wins) > 0 {
		return wins[0].hwnd
	}
	return 0
}

type windowEntry struct {
	hwnd  uintptr
	pid   uint32
	app   string
	title string
}

func (p *WindowsPlatform) listTopWindows() []windowEntry {
	var out []windowEntry
	cb := syscall.NewCallback(func(hwnd uintptr, lparam uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 || p.isSkylineWindow(hwnd) {
			return 1
		}
		title := getWindowText(hwnd)
		if title == "" {
			return 1
		}
		var r winRect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
		if r.Right-r.Left < 100 || r.Bottom-r.Top < 60 {
			return 1
		}
		var pid uint32
		procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
		app := getProcessName(pid)
		if strings.EqualFold(app, "TextInputHost.exe") || strings.EqualFold(app, "ApplicationFrameHost.exe") && title == "Program Manager" {
			return 1
		}
		out = append(out, windowEntry{hwnd: hwnd, pid: pid, app: app, title: title})
		return 1
	})
	procEnumWindows.Call(cb, 0)
	return out
}

func (p *WindowsPlatform) OpenApps() []string {
	wins := p.listTopWindows()
	seen := map[string]bool{}
	var apps []string
	for _, w := range wins {
		name := strings.TrimSuffix(w.app, ".exe")
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		apps = append(apps, name)
		if len(apps) >= 12 {
			break
		}
	}
	return apps
}

func (p *WindowsPlatform) Read(ctx context.Context, withImage bool) (core.ScreenState, error) {
	hwnd := p.targetWindow()
	p.mu.Lock()
	p.revision++
	rev := p.revision
	p.mu.Unlock()

	if hwnd == 0 {
		return core.ScreenState{Revision: rev, CapturedAt: time.Now()}, nil
	}

	var pid uint32
	procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	appPath := getProcessPath(pid)
	appName := filepath.Base(appPath)
	if appName == "." || appName == "" {
		appName = getProcessName(pid)
	}
	title := getWindowText(hwnd)
	var wr winRect
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr)))
	frame := core.Rect{
		X:      int(wr.Left),
		Y:      int(wr.Top),
		Width:  int(wr.Right - wr.Left),
		Height: int(wr.Bottom - wr.Top),
	}

	elements, address := p.readElements(ctx, hwnd, frame)

	state := core.ScreenState{
		AppName:     appName,
		ExePath:     appPath,
		PID:         pid,
		WindowHWND:  hwnd,
		WindowTitle: title,
		Address:     address,
		WindowFrame: frame,
		Elements:    elements,
		Revision:    rev,
		CapturedAt:  time.Now(),
	}

	if withImage {
		var maskRects []core.Rect
		for _, el := range elements {
			if el.IsSecure && !el.Frame.Empty() {
				maskRects = append(maskRects, el.Frame)
			}
		}
		if jpg, w, h, err := captureWindowJPEG(hwnd, frame, maskRects); err == nil {
			state.JPEG = jpg
			state.ImageWidth = w
			state.ImageHeight = h
		}
	}
	return state, nil
}

func getWindowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 || n > 2048 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func getClassName(hwnd uintptr) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

func getProcessPath(pid uint32) string {
	const processQueryLimitedInfo = 0x1000
	h, _, _ := procOpenProcess.Call(processQueryLimitedInfo, 0, uintptr(pid))
	if h == 0 {
		return ""
	}
	defer procCloseHandle.Call(h)
	buf := make([]uint16, 512)
	size := uint32(len(buf))
	r, _, _ := procQueryFullProcessImageName.Call(h, 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:size])
}

func getProcessName(pid uint32) string {
	p := getProcessPath(pid)
	if p == "" {
		return ""
	}
	return filepath.Base(p)
}

// OpenPath opens a file, folder, URL, or Windows app via ShellExecuteW.
func (p *WindowsPlatform) OpenPath(target string) error {
	verb, _ := syscall.UTF16PtrFromString("open")
	file, _ := syscall.UTF16PtrFromString(target)
	r, _, _ := procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verb)),
		uintptr(unsafe.Pointer(file)),
		0, 0, 5, // SW_SHOW
	)
	if r <= 32 {
		return fmt.Errorf("Windows could not open %q (code %d)", target, r)
	}
	return nil
}

// ReadClipboard reads Unicode text from the Windows clipboard.
func (p *WindowsPlatform) ReadClipboard() (string, error) {
	const cfUnicodeText = 13
	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return "", fmt.Errorf("could not open clipboard")
	}
	defer procCloseClipboard.Call()
	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", nil
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return "", nil
	}
	defer procGlobalUnlock.Call(h)
	nChars, _, _ := procLstrlenW.Call(ptr)
	if nChars == 0 {
		return "", nil
	}
	if nChars > 65536 {
		nChars = 65536
	}
	buf := make([]uint16, nChars)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), ptr, nChars*2)
	return syscall.UTF16ToString(buf), nil
}

func writeClipboardText(text string) error {
	const (
		cfUnicodeText = 13
		gmemMoveable  = 0x0002
	)
	u16, err := syscall.UTF16FromString(text)
	if err != nil {
		return err
	}
	byteLen := uintptr(len(u16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, byteLen)
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed")
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return fmt.Errorf("GlobalLock failed")
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&u16[0])), byteLen)
	procGlobalUnlock.Call(hMem)

	r, _, _ := procOpenClipboard.Call(0)
	if r == 0 {
		return fmt.Errorf("OpenClipboard failed")
	}
	defer procCloseClipboard.Call()
	procEmptyClipboard.Call()
	res, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem)
	if res == 0 {
		return fmt.Errorf("SetClipboardData failed")
	}
	return nil
}

// PasteText writes text to clipboard and presses Ctrl+V on the target window.
func (p *WindowsPlatform) PasteText(text string) error {
	if err := writeClipboardText(text); err != nil {
		return err
	}
	if hwnd := p.targetWindow(); hwnd != 0 {
		focusWindow(hwnd)
	}
	time.Sleep(60 * time.Millisecond)
	return sendKeyChord("ctrl+v")
}

// SetVolume adjusts Windows 10 master volume using media key steps or PowerShell CoreAudio.
func (p *WindowsPlatform) SetVolume(level int, mute *bool) (string, error) {
	if mute != nil {
		// Toggle or enforce mute via Windows Audio Endpoint COM in PowerShell
		script := `$obj = New-Object -ComObject WScript.Shell; $obj.SendKeys([char]173)`
		cmd := exec.Command("powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-Command", script)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		if err := cmd.Run(); err != nil {
			return "", err
		}
		if *mute {
			return "toggled mute on Windows audio", nil
		}
		return "toggled unmute on Windows audio", nil
	}
	// Reset to 0 using 50 volume-down ticks, then raise to target% (each Windows step = 2%).
	steps := level / 2
	script := fmt.Sprintf(`$w = New-Object -ComObject WScript.Shell; for($i=0;$i -lt 50;$i++){$w.SendKeys([char]174)}; for($i=0;$i -lt %d;$i++){$w.SendKeys([char]175)}`, steps)
	cmd := exec.Command("powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return fmt.Sprintf("set volume to approximately %d%%", level), nil
}

// SystemSummary reports free disk space on C:, OS, CPU count, and local time.
func (p *WindowsPlatform) SystemSummary() string {
	var freeAvail, totalBytes, totalFree uint64
	drive, _ := syscall.UTF16PtrFromString(`C:\`)
	r, _, _ := procGetDiskFreeSpaceExW.Call(
		uintptr(unsafe.Pointer(drive)),
		uintptr(unsafe.Pointer(&freeAvail)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	diskLine := "C: drive info unavailable"
	if r != 0 {
		const gb = 1024.0 * 1024.0 * 1024.0
		diskLine = fmt.Sprintf("C: drive: %.1f GB free of %.1f GB total", float64(freeAvail)/gb, float64(totalBytes)/gb)
	}
	return fmt.Sprintf("Windows (%s/%s), CPUs: %d\n%s\nLocal time: %s",
		runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), diskLine, time.Now().Format("Mon Jan 2 2006 3:04 PM"))
}

func focusWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if iconic != 0 {
		procShowWindow.Call(hwnd, 9) // SW_RESTORE
	}
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == hwnd {
		return
	}
	var dummy uint32
	fgTid, _, _ := procGetWindowThreadProcessId.Call(fg, uintptr(unsafe.Pointer(&dummy)))
	tgtTid, _, _ := procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&dummy)))
	if fgTid != 0 && tgtTid != 0 && fgTid != tgtTid {
		procAttachThreadInput.Call(fgTid, tgtTid, 1)
		procBringWindowToTop.Call(hwnd)
		procSetForegroundWindow.Call(hwnd)
		procAttachThreadInput.Call(fgTid, tgtTid, 0)
		return
	}
	procBringWindowToTop.Call(hwnd)
	procSetForegroundWindow.Call(hwnd)
}
