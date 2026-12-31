//go:build windows

package winplatform

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"
	"unsafe"

	"skyline-windows/internal/core"
)

const (
	inputMouse    = 0
	inputKeyboard = 1

	mouseeventfMove        = 0x0001
	mouseeventfLeftDown    = 0x0002
	mouseeventfLeftUp      = 0x0004
	mouseeventfRightDown   = 0x0008
	mouseeventfRightUp     = 0x0010
	mouseeventfWheel       = 0x0800
	mouseeventfHWheel      = 0x1000
	mouseeventfVirtualDesk = 0x4000
	mouseeventfAbsolute    = 0x8000

	keyeventfExtendedKey = 0x0001
	keyeventfKeyUp       = 0x0002
	keyeventfUnicode     = 0x0004

	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
)

type mouseInput struct {
	Dx          int32
	Dy          int32
	MouseData   uint32
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type keybdInput struct {
	WVk         uint16
	WScan       uint16
	DwFlags     uint32
	Time        uint32
	DwExtraInfo uintptr
}

type inputEvent struct {
	Type uint32
	_    uint32 // 64-bit alignment padding before union
	Data [32]byte
}

func makeMouseInput(mi mouseInput) inputEvent {
	var ev inputEvent
	ev.Type = inputMouse
	*(*mouseInput)(unsafe.Pointer(&ev.Data[0])) = mi
	return ev
}

func makeKeybdInput(ki keybdInput) inputEvent {
	var ev inputEvent
	ev.Type = inputKeyboard
	*(*keybdInput)(unsafe.Pointer(&ev.Data[0])) = ki
	return ev
}

func sendInputs(events []inputEvent) error {
	if len(events) == 0 {
		return nil
	}
	n, _, err := procSendInput.Call(
		uintptr(len(events)),
		uintptr(unsafe.Pointer(&events[0])),
		unsafe.Sizeof(events[0]),
	)
	if n == 0 {
		return fmt.Errorf("SendInput failed: %w", err)
	}
	return nil
}

func toAbsoluteCoords(x, y int) (int32, int32) {
	vx, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vy, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vw, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	vh, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
	w := int(int32(vw))
	h := int(int32(vh))
	if w <= 1 {
		w = 1920
	}
	if h <= 1 {
		h = 1080
	}
	nx := int32(((x - int(int32(vx))) * 65535) / (w - 1))
	ny := int32(((y - int(int32(vy))) * 65535) / (h - 1))
	return nx, ny
}

func clickAt(x, y int, count int, right bool) error {
	nx, ny := toAbsoluteCoords(x, y)
	downFlag := uint32(mouseeventfLeftDown)
	upFlag := uint32(mouseeventfLeftUp)
	if right {
		downFlag = mouseeventfRightDown
		upFlag = mouseeventfRightUp
	}
	move := makeMouseInput(mouseInput{
		Dx:      nx,
		Dy:      ny,
		DwFlags: mouseeventfMove | mouseeventfAbsolute | mouseeventfVirtualDesk,
	})
	if err := sendInputs([]inputEvent{move}); err != nil {
		return err
	}
	time.Sleep(25 * time.Millisecond)

	if count < 1 {
		count = 1
	}
	for i := 0; i < count; i++ {
		if err := sendInputs([]inputEvent{
			makeMouseInput(mouseInput{DwFlags: downFlag}),
			makeMouseInput(mouseInput{DwFlags: upFlag}),
		}); err != nil {
			return err
		}
		if i+1 < count {
			time.Sleep(60 * time.Millisecond)
		}
	}
	return nil
}

func dragBetween(x1, y1, x2, y2 int) error {
	nx1, ny1 := toAbsoluteCoords(x1, y1)
	if err := sendInputs([]inputEvent{
		makeMouseInput(mouseInput{Dx: nx1, Dy: ny1, DwFlags: mouseeventfMove | mouseeventfAbsolute | mouseeventfVirtualDesk}),
		makeMouseInput(mouseInput{DwFlags: mouseeventfLeftDown}),
	}); err != nil {
		return err
	}
	const steps = 12
	for i := 1; i <= steps; i++ {
		cx := x1 + (x2-x1)*i/steps
		cy := y1 + (y2-y1)*i/steps
		nx, ny := toAbsoluteCoords(cx, cy)
		_ = sendInputs([]inputEvent{
			makeMouseInput(mouseInput{Dx: nx, Dy: ny, DwFlags: mouseeventfMove | mouseeventfAbsolute | mouseeventfVirtualDesk}),
		})
		time.Sleep(15 * time.Millisecond)
	}
	return sendInputs([]inputEvent{makeMouseInput(mouseInput{DwFlags: mouseeventfLeftUp})})
}

func scrollAt(x, y int, dir string, pages float64) error {
	nx, ny := toAbsoluteCoords(x, y)
	_ = sendInputs([]inputEvent{
		makeMouseInput(mouseInput{Dx: nx, Dy: ny, DwFlags: mouseeventfMove | mouseeventfAbsolute | mouseeventfVirtualDesk}),
	})
	time.Sleep(20 * time.Millisecond)

	delta := int32(pages * 360)
	if delta < 120 {
		delta = 120
	}
	var flag uint32 = mouseeventfWheel
	switch dir {
	case "down":
		delta = -delta
	case "up":
	case "left":
		flag = mouseeventfHWheel
		delta = -delta
	case "right":
		flag = mouseeventfHWheel
	}
	return sendInputs([]inputEvent{
		makeMouseInput(mouseInput{MouseData: uint32(delta), DwFlags: flag}),
	})
}

func typeUnicode(text string) error {
	if text == "" {
		return nil
	}
	// For long texts, clipboard paste is vastly faster and avoids dropped keys.
	if len(text) > 80 {
		if err := writeClipboardText(text); err == nil {
			time.Sleep(30 * time.Millisecond)
			return sendKeyChord("ctrl+v")
		}
	}
	encoded := utf16.Encode([]rune(text))
	var batch []inputEvent
	for _, u := range encoded {
		if u == '\n' {
			batch = append(batch,
				makeKeybdInput(keybdInput{WVk: 0x0D}),
				makeKeybdInput(keybdInput{WVk: 0x0D, DwFlags: keyeventfKeyUp}),
			)
			continue
		}
		if u == '\t' {
			batch = append(batch,
				makeKeybdInput(keybdInput{WVk: 0x09}),
				makeKeybdInput(keybdInput{WVk: 0x09, DwFlags: keyeventfKeyUp}),
			)
			continue
		}
		batch = append(batch,
			makeKeybdInput(keybdInput{WScan: u, DwFlags: keyeventfUnicode}),
			makeKeybdInput(keybdInput{WScan: u, DwFlags: keyeventfUnicode | keyeventfKeyUp}),
		)
	}
	return sendInputs(batch)
}

var vkTable = map[string]uint16{
	"ctrl": 0x11, "alt": 0x12, "shift": 0x10, "win": 0x5B,
	"return": 0x0D, "enter": 0x0D, "tab": 0x09, "space": 0x20,
	"escape": 0x1B, "backspace": 0x08, "delete": 0x2E,
	"left": 0x25, "up": 0x26, "right": 0x27, "down": 0x28,
	"home": 0x24, "end": 0x23, "pageup": 0x21, "pagedown": 0x22,
	"plus": 0xBB, "equal": 0xBB, "minus": 0xBD, "comma": 0xBC,
	"period": 0xBE, "slash": 0xBF,
	"f1": 0x70, "f2": 0x71, "f3": 0x72, "f4": 0x73, "f5": 0x74, "f6": 0x75,
	"f7": 0x76, "f8": 0x77, "f9": 0x78, "f10": 0x79, "f11": 0x7A, "f12": 0x7B,
}

func resolveVK(name string) (uint16, bool) {
	lower := strings.ToLower(name)
	if vk, ok := vkTable[lower]; ok {
		return vk, true
	}
	if len(lower) == 1 {
		ch := lower[0]
		if ch >= 'a' && ch <= 'z' {
			return uint16('A' + (ch - 'a')), true
		}
		if ch >= '0' && ch <= '9' {
			return uint16(ch), true
		}
	}
	return 0, false
}

func isExtendedVK(vk uint16) bool {
	switch vk {
	case 0x21, 0x22, 0x23, 0x24, 0x25, 0x26, 0x27, 0x28, 0x2E, 0x5B:
		return true
	}
	return false
}

func sendKeyChord(chord string) error {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(chord)), "+")
	var vks []uint16
	for _, p := range parts {
		vk, ok := resolveVK(strings.TrimSpace(p))
		if !ok {
			return fmt.Errorf("unsupported key %q in chord %q", p, chord)
		}
		vks = append(vks, vk)
	}
	var events []inputEvent
	for _, vk := range vks {
		var flags uint32
		if isExtendedVK(vk) {
			flags = keyeventfExtendedKey
		}
		events = append(events, makeKeybdInput(keybdInput{WVk: vk, DwFlags: flags}))
	}
	for i := len(vks) - 1; i >= 0; i-- {
		flags := uint32(keyeventfKeyUp)
		if isExtendedVK(vks[i]) {
			flags |= keyeventfExtendedKey
		}
		events = append(events, makeKeybdInput(keybdInput{WVk: vks[i], DwFlags: flags}))
	}
	return sendInputs(events)
}

var appAliases = map[string]string{
	"notepad":          "notepad.exe",
	"calculator":       "calc.exe",
	"calc":             "calc.exe",
	"paint":            "mspaint.exe",
	"explorer":         "explorer.exe",
	"file explorer":    "explorer.exe",
	"edge":             "msedge.exe",
	"microsoft edge":   "msedge.exe",
	"chrome":           "chrome.exe",
	"google chrome":    "chrome.exe",
	"firefox":          "firefox.exe",
	"word":             "winword.exe",
	"microsoft word":   "winword.exe",
	"excel":            "excel.exe",
	"microsoft excel":  "excel.exe",
	"powerpoint":       "powerpnt.exe",
	"outlook":          "outlook.exe",
	"settings":         "ms-settings:",
	"windows settings": "ms-settings:",
	"task manager":     "taskmgr.exe",
	"snipping tool":    "snippingtool.exe",
	"vs code":          "code",
	"vscode":           "code",
	"powershell":       "powershell.exe",
	"command prompt":   "cmd.exe",
	"terminal":         "wt.exe",
}

func (p *WindowsPlatform) Perform(ctx context.Context, act core.Action, state core.ScreenState) core.ActionResult {
	switch act.Kind {
	case core.ActionOpen:
		target := strings.TrimSpace(act.Text)
		lower := strings.ToLower(target)
		// First check if an already-open window matches the requested app name.
		if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") && !strings.HasPrefix(lower, "ms-settings:") {
			for _, w := range p.listTopWindows() {
				appBase := strings.ToLower(strings.TrimSuffix(w.app, ".exe"))
				if appBase == lower || strings.Contains(strings.ToLower(w.title), lower) {
					focusWindow(w.hwnd)
					p.mu.Lock()
					p.lastTarget = w.hwnd
					p.mu.Unlock()
					time.Sleep(150 * time.Millisecond)
					return core.ActionResult{OK: true, Detail: "switched to " + w.title}
				}
			}
		}
		launch := target
		if mapped, ok := appAliases[lower]; ok {
			launch = mapped
		}
		if err := p.OpenPath(launch); err != nil {
			return core.ActionResult{OK: false, Detail: err.Error()}
		}
		time.Sleep(600 * time.Millisecond)
		return core.ActionResult{OK: true, Detail: "opened " + target}

	case core.ActionPress, core.ActionDouble, core.ActionMenu:
		el := state.ElementByID(act.TargetID)
		if el == nil || el.Frame.Empty() {
			return core.ActionResult{OK: false, Detail: fmt.Sprintf("element [%d] has no screen position", act.TargetID)}
		}
		focusWindow(state.WindowHWND)
		time.Sleep(80 * time.Millisecond)
		cnt := 1
		if act.Kind == core.ActionDouble {
			cnt = 2
		}
		if err := clickAt(el.Frame.MidX(), el.Frame.MidY(), cnt, act.Kind == core.ActionMenu); err != nil {
			return core.ActionResult{OK: false, Detail: err.Error()}
		}
		return core.ActionResult{OK: true}

	case core.ActionClick:
		if !state.HasWindow() || state.WindowFrame.Empty() {
			return core.ActionResult{OK: false, Detail: "no active window to click"}
		}
		focusWindow(state.WindowHWND)
		time.Sleep(80 * time.Millisecond)
		scaleX := 1.0
		scaleY := 1.0
		if state.ImageWidth > 0 && state.ImageHeight > 0 {
			scaleX = float64(state.WindowFrame.Width) / float64(state.ImageWidth)
			scaleY = float64(state.WindowFrame.Height) / float64(state.ImageHeight)
		}
		sx := state.WindowFrame.X + int(act.X*scaleX)
		sy := state.WindowFrame.Y + int(act.Y*scaleY)
		if err := clickAt(sx, sy, act.Count, false); err != nil {
			return core.ActionResult{OK: false, Detail: err.Error()}
		}
		return core.ActionResult{OK: true}

	case core.ActionDrag:
		from := state.ElementByID(act.TargetID)
		to := state.ElementByID(act.ToID)
		if from == nil || to == nil || from.Frame.Empty() || to.Frame.Empty() {
			return core.ActionResult{OK: false, Detail: "missing drag endpoints"}
		}
		focusWindow(state.WindowHWND)
		time.Sleep(80 * time.Millisecond)
		if err := dragBetween(from.Frame.MidX(), from.Frame.MidY(), to.Frame.MidX(), to.Frame.MidY()); err != nil {
			return core.ActionResult{OK: false, Detail: err.Error()}
		}
		return core.ActionResult{OK: true}

	case core.ActionType:
		focusWindow(state.WindowHWND)
		time.Sleep(80 * time.Millisecond)
		if act.HasTarget {
			el := state.ElementByID(act.TargetID)
			if el == nil || el.Frame.Empty() {
				return core.ActionResult{OK: false, Detail: fmt.Sprintf("element [%d] not found", act.TargetID)}
			}
			if err := clickAt(el.Frame.MidX(), el.Frame.MidY(), 1, false); err != nil {
				return core.ActionResult{OK: false, Detail: err.Error()}
			}
			time.Sleep(80 * time.Millisecond)
			// In single-line edit controls (or empty string clear), select all before replacing.
			if act.Text == "" || (el.Frame.Height > 0 && el.Frame.Height <= 56) {
				_ = sendKeyChord("ctrl+a")
				time.Sleep(40 * time.Millisecond)
				if act.Text == "" {
					_ = sendKeyChord("backspace")
					return core.ActionResult{OK: true, Detail: "cleared field"}
				}
			}
		}
		if err := typeUnicode(act.Text); err != nil {
			return core.ActionResult{OK: false, Detail: err.Error()}
		}
		return core.ActionResult{OK: true}

	case core.ActionKey:
		focusWindow(state.WindowHWND)
		time.Sleep(60 * time.Millisecond)
		if err := sendKeyChord(act.Text); err != nil {
			return core.ActionResult{OK: false, Detail: err.Error()}
		}
		return core.ActionResult{OK: true}

	case core.ActionScroll:
		focusWindow(state.WindowHWND)
		time.Sleep(60 * time.Millisecond)
		x, y := state.WindowFrame.MidX(), state.WindowFrame.MidY()
		if act.HasTarget {
			if el := state.ElementByID(act.TargetID); el != nil && !el.Frame.Empty() {
				x, y = el.Frame.MidX(), el.Frame.MidY()
			}
		}
		if err := scrollAt(x, y, act.Direction, act.Pages); err != nil {
			return core.ActionResult{OK: false, Detail: err.Error()}
		}
		return core.ActionResult{OK: true}
	}
	return core.ActionResult{OK: false, Detail: "unsupported action"}
}

// Highlight draws a visible golden amber frame around an element on the desktop for 2.2 seconds.
func (p *WindowsPlatform) Highlight(rect core.Rect, label string) {
	if rect.Empty() {
		return
	}
	go func() {
		dc, _, _ := procGetDC.Call(0)
		if dc == 0 {
			return
		}
		// Golden spice color (COLORREF is 0x00BBGGRR: #f7c566 -> 0x0066C5F7)
		brush, _, _ := procCreateSolidBrush.Call(0x0066C5F7)
		for i := 0; i < 4; i++ {
			r := winRect{
				Left:   int32(rect.X - i),
				Top:    int32(rect.Y - i),
				Right:  int32(rect.X + rect.Width + i),
				Bottom: int32(rect.Y + rect.Height + i),
			}
			procFrameRect.Call(dc, uintptr(unsafe.Pointer(&r)), brush)
		}
		procDeleteObject.Call(brush)
		procReleaseDC.Call(0, dc)
		time.Sleep(2200 * time.Millisecond)
		// Trigger desktop repaint to clear the highlight cleanly.
		procInvalidateRect.Call(0, 0, 1)
	}()
}
