//go:build windows

package wingui

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"skyline-windows/internal/config"
	"skyline-windows/internal/core"
	"skyline-windows/internal/winplatform"
)

const (
	idMainRun      = 1 // IDOK -> Enter triggers Run via IsDialogMessageW!
	idMainMic      = 101
	idMainStop     = 102
	idMainSettings = 103
	idMainSkills   = 104
	idMainCmd      = 105
	idMainLog      = 106
	idMainTasks    = 107
	idMainPromptQ  = 108
	idMainAskEdit  = 109
	idMainYes      = 110
	idMainNo       = 111
	idMainUsage    = 112

	timerDesert = 1
)

// NativeApp runs Skyline's 100% native Win32 desktop GUI (zero Chrome, zero Edge, zero HTTP server).
type NativeApp struct {
	Ctrl *Controller

	hwnd        uintptr
	hIcon       uintptr
	brBg        uintptr
	brSurface   uintptr
	brPrompt    uintptr
	fontTitle   uintptr
	fontLabel   uintptr
	fontStatus  uintptr
	fontBody    uintptr
	fontMono    uintptr
	dpi         int
	desert      *desertRenderer
	statusText  string
	isRecording bool

	// Main controls
	btnSettings uintptr
	btnSkills   uintptr
	btnStop     uintptr
	lblUsage    uintptr
	lblPromptQ  uintptr
	edtAskAns   uintptr
	btnYes      uintptr
	btnNo       uintptr
	lstTasks    uintptr
	edtLog      uintptr
	btnMic      uintptr
	edtCmd      uintptr
	btnRun      uintptr

	promptVisible bool
	promptIsAsk   bool
	tasksVisible  bool

	settingsWin *settingsDialog
	skillsWin   *skillsDialog

	evMu    sync.Mutex
	evQueue []core.AgentEvent
}

func RunNativeApp(ctrl *Controller) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	app := &NativeApp{
		Ctrl:       ctrl,
		desert:     newDesertRenderer(),
		statusText: "Say or type what you need on Windows.",
	}
	ctrl.SetEventHandler(app.enqueueEvent)

	if !app.createMainWindow() {
		return
	}

	// Start system tray + global hotkey + double-Esc emergency stop
	cfg := ctrl.Store.Get()
	ctrl.Platform.WatchDoubleEsc(
		func() bool { return ctrl.Store.Get().DoubleEscStop },
		func() {
			ctrl.StopActiveRun()
			ctrl.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Emergency stopped (Esc Esc)"})
		},
	)
	ctrl.Platform.StartTrayAndHotkeys(
		cfg.Hotkey,
		func() { app.ShowAndFocus() },
		func() {
			app.ShowAndFocus()
			ctrl.ToggleVoice()
		},
		func() {
			ctrl.StopActiveRun()
			ctrl.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Stopped"})
		},
		func() { app.Quit() },
	)

	// Prompt user to add API key on first launch if none is saved yet.
	if (cfg.Provider == config.ProviderGemini && cfg.GeminiAPIKey == "") ||
		(cfg.Provider == config.ProviderOpenRouter && cfg.OpenRouterAPIKey == "") {
		app.appendLog("Welcome to Skyline for Windows! Click 'Settings' to paste your Google AI (Gemini) or OpenRouter API key.")
	} else {
		app.appendLog("Skyline ready. Type a request below, click 'Mic', or press " + cfg.Hotkey + " to speak.")
	}

	var m msgStruct
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		// Route dialog keyboard navigation (Enter -> Run / Tab between controls) for whichever window is active.
		if app.settingsWin != nil && app.settingsWin.hwnd != 0 {
			if ok, _, _ := procIsDialogMessageW.Call(app.settingsWin.hwnd, uintptr(unsafe.Pointer(&m))); ok != 0 {
				continue
			}
		}
		if app.skillsWin != nil && app.skillsWin.hwnd != 0 {
			if ok, _, _ := procIsDialogMessageW.Call(app.skillsWin.hwnd, uintptr(unsafe.Pointer(&m))); ok != 0 {
				continue
			}
		}
		if ok, _, _ := procIsDialogMessageW.Call(app.hwnd, uintptr(unsafe.Pointer(&m))); ok != 0 {
			continue
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (a *NativeApp) ShowAndFocus() {
	if a.hwnd != 0 {
		procPostMessageW.Call(a.hwnd, wmAppShow, 0, 0)
	}
}

func (a *NativeApp) Quit() {
	if a.hwnd != 0 {
		procPostMessageW.Call(a.hwnd, wmClose, 0, 0)
	}
}

func (a *NativeApp) enqueueEvent(ev core.AgentEvent) {
	a.evMu.Lock()
	a.evQueue = append(a.evQueue, ev)
	a.evMu.Unlock()
	if a.hwnd != 0 {
		procPostMessageW.Call(a.hwnd, wmAppEvent, 0, 0)
	}
}

func (a *NativeApp) providerSummary() string {
	cfg := a.Ctrl.Store.Get()
	if cfg.Provider == config.ProviderOpenRouter {
		return "OpenRouter · " + cfg.OpenRouterModel
	}
	return "Google AI · " + cfg.GeminiModel
}

func (a *NativeApp) createMainWindow() bool {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName := utf16Ptr("SkylineNativeMainWindow")
	a.hIcon = winplatform.CreateDuneSunIcon()
	a.brBg, _, _ = procCreateSolidBrush.Call(colBgDark)
	a.brSurface, _, _ = procCreateSolidBrush.Call(colBgSurface)
	a.brPrompt, _, _ = procCreateSolidBrush.Call(colBgPrompt)

	hCur, _, _ := procLoadCursorW.Call(0, idcArrow)
	wndProc := syscall.NewCallback(a.mainWndProc)
	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		Style:         0x0003, // CS_HREDRAW | CS_VREDRAW
		LpfnWndProc:   wndProc,
		HInstance:     hInst,
		HIcon:         a.hIcon,
		HIconSm:       a.hIcon,
		HCursor:       hCur,
		HbrBackground: a.brBg,
		LpszClassName: clsName,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	w, h := 540, 680
	x, y := centerPosition(w, h)
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(utf16Ptr("Skyline — Windows AI Agent"))),
		wsOverlappedWindow|wsClipChildren,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return false
	}
	a.hwnd = hwnd
	enableDarkTitleBar(hwnd)
	a.dpi = windowDPI(hwnd)
	a.initFonts()
	a.buildControls()
	a.layout()

	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)
	procSetTimer.Call(hwnd, timerDesert, 40, 0) // 25fps smooth desert animation
	procSetFocus.Call(a.edtCmd)
	return true
}

func (a *NativeApp) initFonts() {
	s := func(px int) int { return dpiScale(px, a.dpi) }
	a.fontTitle = createFont("Segoe UI", s(18), 700)
	a.fontLabel = createFont("Segoe UI", s(12), 600)
	a.fontStatus = createFont("Segoe UI", s(15), 500)
	a.fontBody = createFont("Segoe UI", s(14), 400)
	a.fontMono = createFont("Consolas", s(13), 400)
}

func (a *NativeApp) buildControls() {
	f := a.fontBody
	a.btnSettings = createControl(0, "BUTTON", "Settings / API Key", wsChild|wsVisible|wsTabStop|bsPushButton, 0, 0, 10, 10, a.hwnd, idMainSettings, f)
	a.btnSkills = createControl(0, "BUTTON", "Skills", wsChild|wsVisible|wsTabStop|bsPushButton, 0, 0, 10, 10, a.hwnd, idMainSkills, f)
	a.btnStop = createControl(0, "BUTTON", "Stop (Esc Esc)", wsChild|wsVisible|wsTabStop|bsPushButton, 0, 0, 10, 10, a.hwnd, idMainStop, f)
	enableControl(a.btnStop, false)

	a.lblUsage = createControl(0, "STATIC", "", wsChild|wsVisible|ssLeft|ssNoPrefix|ssEndEllipsis, 0, 0, 10, 10, a.hwnd, idMainUsage, a.fontLabel)

	// Confirmation / Ask bar (hidden until needed)
	a.lblPromptQ = createControl(0, "STATIC", "", wsChild|ssLeft|ssNoPrefix, 0, 0, 10, 10, a.hwnd, idMainPromptQ, a.fontStatus)
	a.edtAskAns = createControl(wsExClientEdge, "EDIT", "", wsChild|wsTabStop|esLeft|esAutoHScroll, 0, 0, 10, 10, a.hwnd, idMainAskEdit, f)
	setCueBanner(a.edtAskAns, "Type your answer…")
	a.btnYes = createControl(0, "BUTTON", "Yes, Allow", wsChild|wsTabStop|bsPushButton, 0, 0, 10, 10, a.hwnd, idMainYes, f)
	a.btnNo = createControl(0, "BUTTON", "No, Cancel", wsChild|wsTabStop|bsPushButton, 0, 0, 10, 10, a.hwnd, idMainNo, f)

	// Task Checklist (hidden until multi-step tasks exist)
	a.lstTasks = createControl(wsExClientEdge, "LISTBOX", "", wsChild|wsVScroll|lbsNoIntegralHt, 0, 0, 10, 10, a.hwnd, idMainTasks, f)

	// Activity Log
	a.edtLog = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsVScroll|esMultiline|esReadOnly|esAutoVScroll, 0, 0, 10, 10, a.hwnd, idMainLog, a.fontMono)

	// Bottom Command Dock
	a.btnMic = createControl(0, "BUTTON", "Mic", wsChild|wsVisible|wsTabStop|bsPushButton, 0, 0, 10, 10, a.hwnd, idMainMic, f)
	a.edtCmd = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esAutoHScroll, 0, 0, 10, 10, a.hwnd, idMainCmd, f)
	setCueBanner(a.edtCmd, "Tell Skyline what to do on Windows…")
	a.btnRun = createControl(0, "BUTTON", "Run", wsChild|wsVisible|wsTabStop|bsDefPushButton, 0, 0, 10, 10, a.hwnd, idMainRun, f)
}

func (a *NativeApp) bannerHeight() int {
	return dpiScale(128, a.dpi)
}

func (a *NativeApp) layout() {
	if a.hwnd == 0 {
		return
	}
	var rc rect
	procGetClientRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc)))
	w := int(rc.Right - rc.Left)
	h := int(rc.Bottom - rc.Top)
	if w < 100 || h < 200 {
		return
	}

	s := func(px int) int { return dpiScale(px, a.dpi) }
	pad := s(12)
	y := a.bannerHeight() + s(10)

	// Toolbar row
	btnH := s(30)
	moveControl(a.btnSettings, pad, y, s(132), btnH)
	moveControl(a.btnSkills, pad+s(140), y, s(68), btnH)
	moveControl(a.btnStop, pad+s(216), y, s(112), btnH)
	moveControl(a.lblUsage, pad+s(336), y+s(7), w-pad*2-s(336), s(20))
	y += btnH + s(10)

	// Confirmation / Ask bar if visible
	if a.promptVisible {
		qH := s(38)
		moveControl(a.lblPromptQ, pad, y, w-pad*2, qH)
		y += qH + s(6)
		if a.promptIsAsk {
			moveControl(a.edtAskAns, pad, y, w-pad*2, s(28))
			y += s(34)
		}
		moveControl(a.btnYes, pad, y, s(115), btnH)
		moveControl(a.btnNo, pad+s(123), y, s(105), btnH)
		y += btnH + s(10)
	}
	showControl(a.lblPromptQ, a.promptVisible)
	showControl(a.edtAskAns, a.promptVisible && a.promptIsAsk)
	showControl(a.btnYes, a.promptVisible)
	showControl(a.btnNo, a.promptVisible)

	// Bottom dock reserved height
	dockH := s(34)
	dockY := h - pad - dockH
	micW := s(74)
	runW := s(72)
	moveControl(a.btnMic, pad, dockY, micW, dockH)
	moveControl(a.edtCmd, pad+micW+s(8), dockY+s(2), w-pad*2-micW-runW-s(16), dockH-s(4))
	moveControl(a.btnRun, w-pad-runW, dockY, runW, dockH)

	availH := dockY - s(10) - y
	if availH < s(60) {
		availH = s(60)
	}

	if a.tasksVisible {
		taskH := s(95)
		if taskH > availH/2 {
			taskH = availH / 2
		}
		moveControl(a.lstTasks, pad, y, w-pad*2, taskH)
		showControl(a.lstTasks, true)
		y += taskH + s(8)
		availH = dockY - s(10) - y
	} else {
		showControl(a.lstTasks, false)
	}

	moveControl(a.edtLog, pad, y, w-pad*2, availH)
}

func (a *NativeApp) appendLog(line string) {
	appendEditText(a.edtLog, line)
}

func (a *NativeApp) drainEvents() {
	a.evMu.Lock()
	items := a.evQueue
	a.evQueue = nil
	a.evMu.Unlock()

	for _, ev := range items {
		switch ev.Type {
		case "mood":
			a.desert.setMood(ev.Mood)
			if ev.Text != "" {
				a.statusText = ev.Text
			}
			busy := ev.Mood == core.MoodThinking || ev.Mood == core.MoodActing || ev.Mood == core.MoodAsking
			enableControl(a.btnStop, busy)
			if ev.Mood == core.MoodListening {
				a.isRecording = true
				setText(a.btnMic, "Stop Mic")
			} else if a.isRecording {
				a.isRecording = false
				setText(a.btnMic, "Mic")
			}
			a.invalidateBanner()

		case "audio_level":
			if ev.AudioLevel > a.desert.audioLevel {
				a.desert.audioLevel = ev.AudioLevel
			}

		case "status":
			if ev.Text != "" {
				a.statusText = ev.Text
				a.invalidateBanner()
			}

		case "transcript":
			a.appendLog("[Voice] " + ev.Text)

		case "log":
			a.appendLog(ev.Text)

		case "tasks":
			lbClear(a.lstTasks)
			for _, t := range ev.Tasks {
				mark := "[ ]"
				if t.Done {
					mark = "[✓]"
				} else if t.Left {
					mark = "[!]"
				}
				line := fmt.Sprintf("%s %d. %s", mark, t.Index, t.Text)
				if t.Result != "" {
					line += " — " + t.Result
				}
				lbAdd(a.lstTasks, line)
			}
			wasVis := a.tasksVisible
			a.tasksVisible = len(ev.Tasks) > 0
			if wasVis != a.tasksVisible {
				a.layout()
			}

		case "confirm", "ask":
			a.desert.setMood(core.MoodAsking)
			a.statusText = ev.Text
			a.promptVisible = true
			a.promptIsAsk = ev.Type == "ask"
			if a.promptIsAsk {
				setText(a.lblPromptQ, "Skyline asks: "+ev.Text)
				setText(a.btnYes, "Send Answer")
				setText(a.edtAskAns, "")
			} else {
				setText(a.lblPromptQ, "Safety check: "+ev.Text)
				setText(a.btnYes, "Yes, Allow")
			}
			a.layout()
			a.invalidateBanner()
			a.ShowAndFocus()
			if a.promptIsAsk {
				procSetFocus.Call(a.edtAskAns)
			}

		case "done":
			a.promptVisible = false
			a.layout()
			a.appendLog("✓ " + ev.Text)
			enableControl(a.btnStop, false)

		case "error":
			a.promptVisible = false
			a.layout()
			a.appendLog("✗ " + ev.Text)
			enableControl(a.btnStop, false)

		case "usage":
			if ev.Tokens > 0 {
				s := fmt.Sprintf("%d tok", ev.Tokens)
				if ev.CostUSD > 0 {
					s += fmt.Sprintf(" · $%.4f", ev.CostUSD)
				}
				setText(a.lblUsage, s)
			}
		}
	}
}

func (a *NativeApp) invalidateBanner() {
	if a.hwnd == 0 {
		return
	}
	var rc rect
	procGetClientRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc)))
	rc.Bottom = int32(a.bannerHeight())
	procInvalidateRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc)), 0)
}

func (a *NativeApp) handleRunCommand() {
	req := strings.TrimSpace(getText(a.edtCmd))
	if req == "" {
		return
	}
	setText(a.edtCmd, "")
	a.appendLog("You: " + req)
	if err := a.Ctrl.StartRequest(req); err != nil {
		// Error already emitted to log and banner
		return
	}
}

func (a *NativeApp) mainWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmTimer:
		if wParam == timerDesert {
			a.desert.step()
			a.invalidateBanner()
		}
		return 0

	case wmAppEvent:
		a.drainEvents()
		return 0

	case wmAppShow:
		iconic, _, _ := procIsIconic.Call(hwnd)
		if iconic != 0 {
			procShowWindow.Call(hwnd, swRestore)
		} else {
			procShowWindow.Call(hwnd, swShow)
		}
		procSetForegroundWindow.Call(hwnd)
		return 0

	case wmSize:
		a.layout()
		return 0

	case wmEraseBkgnd:
		var rc rect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		rc.Top = int32(a.bannerHeight())
		procFillRect.Call(wParam, uintptr(unsafe.Pointer(&rc)), a.brBg)
		return 1

	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		var rc rect
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		w := int(rc.Right - rc.Left)
		bh := a.bannerHeight()
		a.desert.paintBanner(hdc, w, bh, a.fontTitle, a.fontLabel, a.fontStatus, a.providerSummary(), a.statusText)
		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0

	case wmCtlColorStatic:
		procSetTextColor.Call(wParam, colCream)
		if lParam == a.lblPromptQ {
			procSetBkColor.Call(wParam, colBgPrompt)
			return a.brPrompt
		}
		procSetBkColor.Call(wParam, colBgDark)
		return a.brBg

	case wmCtlColorEdit, wmCtlColorList:
		procSetTextColor.Call(wParam, colCream)
		procSetBkColor.Call(wParam, colBgSurface)
		return a.brSurface

	case wmCommand:
		id := uint32(wParam & 0xFFFF)
		code := uint32((wParam >> 16) & 0xFFFF)
		if code == 0 { // BN_CLICKED or IDOK
			switch id {
			case idMainRun:
				if a.promptVisible && a.promptIsAsk {
					ans := getText(a.edtAskAns)
					a.promptVisible = false
					a.layout()
					a.Ctrl.ReplyPrompt(true, ans)
				} else {
					a.handleRunCommand()
				}
			case idMainMic:
				a.Ctrl.ToggleVoice()
			case idMainStop:
				a.Ctrl.StopActiveRun()
				a.Ctrl.Emit(core.AgentEvent{Type: "mood", Mood: core.MoodStopped, Text: "Stopped"})
			case idMainYes:
				ans := getText(a.edtAskAns)
				a.promptVisible = false
				a.layout()
				a.Ctrl.ReplyPrompt(true, ans)
			case idMainNo:
				a.promptVisible = false
				a.layout()
				a.Ctrl.ReplyPrompt(false, "")
			case idMainSettings:
				a.openSettingsDialog()
			case idMainSkills:
				a.openSkillsDialog()
			}
		}
		return 0

	case wmClose:
		a.Ctrl.StopActiveRun()
		procKillTimer.Call(hwnd, timerDesert)
		procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}
