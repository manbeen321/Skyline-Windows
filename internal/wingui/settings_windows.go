//go:build windows

package wingui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"skyline-windows/internal/ai"
	"skyline-windows/internal/config"
)

const (
	idSetProvider    = 201
	idSetAPIKey      = 202
	idSetShowKey     = 203
	idSetDetectBtn   = 204
	idSetSearch      = 205
	idSetFAll        = 206
	idSetFGemini     = 207
	idSetFLive       = 208
	idSetFFlash      = 209
	idSetFPro        = 210
	idSetModelList   = 211
	idSetModelID     = 212
	idSetTestBtn     = 213
	idSetPrefs       = 214
	idSetExcluded    = 215
	idSetDoubleEsc   = 216
	idSetAutoShot    = 217
	idSetSave        = 218
	idSetErase       = 219
	idSetClose       = 220
	idSetStatusLbl   = 221
	idSetTestLbl     = 222
	idSetKeyHintLbl  = 223

	timerAutoDetect = 10
)

type settingsDialog struct {
	app  *NativeApp
	hwnd uintptr

	cmbProvider  uintptr
	lblKeyHint   uintptr
	edtAPIKey    uintptr
	chkShowKey   uintptr
	btnDetect    uintptr
	lblDetectSt  uintptr
	edtSearch    uintptr
	btnFAll      uintptr
	btnFGemini   uintptr
	btnFLive     uintptr
	btnFFlash    uintptr
	btnFPro      uintptr
	lstModels    uintptr
	edtModelID   uintptr
	btnTest      uintptr
	lblTestSt    uintptr
	edtPrefs     uintptr
	edtExcluded  uintptr
	chkDoubleEsc uintptr
	chkAutoShot  uintptr
	btnSave      uintptr
	btnErase     uintptr
	btnClose     uintptr

	activeFilter string
	loadingUI    bool

	mu             sync.Mutex
	detectSeq      int
	allModels      []ai.ModelInfo
	filteredModels []ai.ModelInfo
	detectErr      string
	testResult     string
	// Track per-provider draft values while switching dropdown
	geminiModelDraft string
	orModelDraft     string
	geminiKeyDraft   string
	orKeyDraft       string
}

var settingsClassOnce sync.Once

func (a *NativeApp) openSettingsDialog() {
	if a.settingsWin != nil && a.settingsWin.hwnd != 0 {
		procShowWindow.Call(a.settingsWin.hwnd, swRestore)
		procSetForegroundWindow.Call(a.settingsWin.hwnd)
		return
	}
	cfg := a.Ctrl.Store.Get()
	d := &settingsDialog{
		app:              a,
		activeFilter:     "all",
		geminiModelDraft: cfg.GeminiModel,
		orModelDraft:     cfg.OpenRouterModel,
	}
	a.settingsWin = d
	d.create()
}

func (d *settingsDialog) currentProvider() string {
	if cbCurSel(d.cmbProvider) == 1 {
		return config.ProviderOpenRouter
	}
	return config.ProviderGemini
}

func (d *settingsDialog) create() {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName := utf16Ptr("SkylineNativeSettingsWindow")
	hCur, _, _ := procLoadCursorW.Call(0, idcArrow)

	settingsClassOnce.Do(func() {
		wndProc := syscall.NewCallback(d.wndProc)
		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			Style:         0x0003,
			LpfnWndProc:   wndProc,
			HInstance:     hInst,
			HIcon:         d.app.hIcon,
			HIconSm:       d.app.hIcon,
			HCursor:       hCur,
			HbrBackground: d.app.brBg,
			LpszClassName: clsName,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
	// Re-registering class is harmless; ensure current instance receives callbacks via app.settingsWin.
	s := func(px int) int { return dpiScale(px, d.app.dpi) }
	w, h := s(540), s(700)
	x, y := centerPosition(w, h)

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(utf16Ptr("Skyline Settings — API Key & Auto-Detected Models"))),
		(wsCaption|wsSysMenu|wsMinimizeBox|wsClipChildren)&^wsThickFrame,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		d.app.hwnd, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}
	d.hwnd = hwnd
	enableDarkTitleBar(hwnd)
	d.buildControls()
	d.loadFromStore()

	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)

	// Automatically detect models right away if user already has a saved key.
	d.triggerDetect(true)
}

func (d *settingsDialog) buildControls() {
	s := func(px int) int { return dpiScale(px, d.app.dpi) }
	f := d.app.fontBody
	fl := d.app.fontLabel
	fm := d.app.fontMono

	pad := s(14)
	fullW := s(500)
	y := s(12)

	// Provider
	createControl(0, "STATIC", "AI Provider:", wsChild|wsVisible|ssLeft, pad, y, s(120), s(20), d.hwnd, 0, fl)
	d.cmbProvider = createControl(0, "COMBOBOX", "", wsChild|wsVisible|wsTabStop|cbsDropDownList|cbsHasStrings, pad+s(110), y-s(3), fullW-s(110), s(120), d.hwnd, idSetProvider, f)
	cbAdd(d.cmbProvider, "Google AI (Gemini) — Vision + Voice")
	cbAdd(d.cmbProvider, "OpenRouter — GLM / Multi-Model")
	y += s(32)

	// API Key
	d.lblKeyHint = createControl(0, "STATIC", "API Key (paste to auto-detect models):", wsChild|wsVisible|ssLeft|ssNoPrefix, pad, y, fullW, s(20), d.hwnd, idSetKeyHintLbl, fl)
	y += s(22)
	d.edtAPIKey = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esAutoHScroll|esPassword, pad, y, fullW-s(170), s(26), d.hwnd, idSetAPIKey, f)
	setCueBanner(d.edtAPIKey, "Paste AIza... or sk-or-... key here")
	d.chkShowKey = createControl(0, "BUTTON", "Show", wsChild|wsVisible|wsTabStop|bsAutoCheckBox, pad+fullW-s(164), y+s(2), s(58), s(22), d.hwnd, idSetShowKey, fl)
	d.btnDetect = createControl(0, "BUTTON", "Detect Models", wsChild|wsVisible|wsTabStop|bsPushButton, pad+fullW-s(102), y-s(1), s(102), s(28), d.hwnd, idSetDetectBtn, fl)
	y += s(34)

	// Model Detection Status
	d.lblDetectSt = createControl(0, "STATIC", "Enter or paste your API key above to auto-detect all models.", wsChild|wsVisible|ssLeft|ssNoPrefix|ssEndEllipsis, pad, y, fullW, s(20), d.hwnd, idSetStatusLbl, fl)
	y += s(22)

	// Search + Quick Filter buttons
	d.edtSearch = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esAutoHScroll, pad, y, s(235), s(25), d.hwnd, idSetSearch, f)
	setCueBanner(d.edtSearch, "Filter… (gemini 4, live, flash, pro)")
	fx := pad + s(243)
	fw := s(48)
	d.btnFAll = createControl(0, "BUTTON", "All", wsChild|wsVisible|wsTabStop|bsPushButton, fx, y, fw, s(25), d.hwnd, idSetFAll, fl)
	d.btnFGemini = createControl(0, "BUTTON", "Gemini", wsChild|wsVisible|wsTabStop|bsPushButton, fx+s(52), y, s(56), s(25), d.hwnd, idSetFGemini, fl)
	d.btnFLive = createControl(0, "BUTTON", "Live", wsChild|wsVisible|wsTabStop|bsPushButton, fx+s(112), y, s(46), s(25), d.hwnd, idSetFLive, fl)
	d.btnFFlash = createControl(0, "BUTTON", "Flash", wsChild|wsVisible|wsTabStop|bsPushButton, fx+s(162), y, s(48), s(25), d.hwnd, idSetFFlash, fl)
	d.btnFPro = createControl(0, "BUTTON", "Pro", wsChild|wsVisible|wsTabStop|bsPushButton, fx+s(214), y, s(43), s(25), d.hwnd, idSetFPro, fl)
	y += s(32)

	// Scrollable Native Model Picker ListBox
	d.lstModels = createControl(wsExClientEdge, "LISTBOX", "", wsChild|wsVisible|wsTabStop|wsVScroll|lbsNotify|lbsNoIntegralHt, pad, y, fullW, s(175), d.hwnd, idSetModelList, fm)
	y += s(182)

	// Selected Model ID + Test Connection
	createControl(0, "STATIC", "Selected Model ID:", wsChild|wsVisible|ssLeft, pad, y+s(4), s(122), s(20), d.hwnd, 0, fl)
	d.edtModelID = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esAutoHScroll, pad+s(126), y, fullW-s(244), s(26), d.hwnd, idSetModelID, fm)
	d.btnTest = createControl(0, "BUTTON", "Test Connection", wsChild|wsVisible|wsTabStop|bsPushButton, pad+fullW-s(112), y-s(1), s(112), s(28), d.hwnd, idSetTestBtn, fl)
	y += s(32)

	d.lblTestSt = createControl(0, "STATIC", "", wsChild|wsVisible|ssLeft|ssNoPrefix|ssEndEllipsis, pad, y, fullW, s(20), d.hwnd, idSetTestLbl, fl)
	y += s(24)

	// Preferences
	createControl(0, "STATIC", "How I like things (custom instructions):", wsChild|wsVisible|ssLeft, pad, y, fullW, s(18), d.hwnd, 0, fl)
	y += s(20)
	d.edtPrefs = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esMultiline|esAutoVScroll|wsVScroll, pad, y, fullW, s(46), d.hwnd, idSetPrefs, f)
	y += s(54)

	// Off-limits apps
	createControl(0, "STATIC", "Off-limits apps (comma-separated, never touched):", wsChild|wsVisible|ssLeft, pad, y, fullW, s(18), d.hwnd, 0, fl)
	y += s(20)
	d.edtExcluded = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esAutoHScroll, pad, y, fullW, s(25), d.hwnd, idSetExcluded, f)
	setCueBanner(d.edtExcluded, "e.g. Slack, Banking, KeePass")
	y += s(32)

	// Safety checkboxes
	d.chkDoubleEsc = createControl(0, "BUTTON", "Enable double-Esc emergency stop anywhere on Windows", wsChild|wsVisible|wsTabStop|bsAutoCheckBox, pad, y, fullW, s(22), d.hwnd, idSetDoubleEsc, f)
	y += s(25)
	d.chkAutoShot = createControl(0, "BUTTON", "Attach window screenshot on step 1 (password fields masked black)", wsChild|wsVisible|wsTabStop|bsAutoCheckBox, pad, y, fullW, s(22), d.hwnd, idSetAutoShot, f)
	y += s(34)

	// Action buttons
	d.btnErase = createControl(0, "BUTTON", "Delete All Data", wsChild|wsVisible|wsTabStop|bsPushButton, pad, y, s(120), s(32), d.hwnd, idSetErase, f)
	d.btnClose = createControl(0, "BUTTON", "Cancel", wsChild|wsVisible|wsTabStop|bsPushButton, pad+fullW-s(204), y, s(86), s(32), d.hwnd, idSetClose, f)
	d.btnSave = createControl(0, "BUTTON", "Save Settings", wsChild|wsVisible|wsTabStop|bsDefPushButton, pad+fullW-s(110), y, s(110), s(32), d.hwnd, idSetSave, f)
}

func (d *settingsDialog) loadFromStore() {
	d.loadingUI = true
	defer func() { d.loadingUI = false }()

	cfg := d.app.Ctrl.Store.Get()
	if cfg.Provider == config.ProviderOpenRouter {
		cbSetSel(d.cmbProvider, 1)
	} else {
		cbSetSel(d.cmbProvider, 0)
	}
	d.geminiModelDraft = cfg.GeminiModel
	d.orModelDraft = cfg.OpenRouterModel
	setText(d.edtPrefs, cfg.Preferences)
	setText(d.edtExcluded, strings.Join(cfg.ExcludedApps, ", "))
	setChecked(d.chkDoubleEsc, cfg.DoubleEscStop)
	setChecked(d.chkAutoShot, cfg.AutoScreenshot)
	d.refreshProviderFields()
}

func (d *settingsDialog) refreshProviderFields() {
	d.loadingUI = true
	defer func() { d.loadingUI = false }()

	pub := d.app.Ctrl.Store.Public()
	if d.currentProvider() == config.ProviderOpenRouter {
		hint := "OpenRouter API Key (not saved yet) — paste to auto-detect models:"
		if pub.HasOpenRouterKey {
			hint = fmt.Sprintf("OpenRouter API Key (saved: %s) — leave blank to keep:", pub.OpenRouterKeyHint)
		}
		setText(d.lblKeyHint, hint)
		setText(d.edtAPIKey, d.orKeyDraft)
		setText(d.edtModelID, d.orModelDraft)
	} else {
		hint := "Google AI Studio API Key (not saved yet) — paste to auto-detect models:"
		if pub.HasGeminiKey {
			hint = fmt.Sprintf("Google AI Studio API Key (saved: %s) — leave blank to keep:", pub.GeminiKeyHint)
		}
		setText(d.lblKeyHint, hint)
		setText(d.edtAPIKey, d.geminiKeyDraft)
		setText(d.edtModelID, d.geminiModelDraft)
	}
	setText(d.lblTestSt, "")
}

func (d *settingsDialog) saveCurrentProviderDrafts() {
	if d.currentProvider() == config.ProviderOpenRouter {
		d.orKeyDraft = strings.TrimSpace(getText(d.edtAPIKey))
		d.orModelDraft = strings.TrimSpace(getText(d.edtModelID))
	} else {
		d.geminiKeyDraft = strings.TrimSpace(getText(d.edtAPIKey))
		d.geminiModelDraft = strings.TrimSpace(getText(d.edtModelID))
	}
}

func (d *settingsDialog) triggerDetect(silentIfNoKey bool) {
	provider := d.currentProvider()
	typedKey := strings.TrimSpace(getText(d.edtAPIKey))
	pub := d.app.Ctrl.Store.Public()
	hasSaved := (provider == config.ProviderGemini && pub.HasGeminiKey) ||
		(provider == config.ProviderOpenRouter && pub.HasOpenRouterKey)

	if typedKey == "" && !hasSaved {
		if !silentIfNoKey {
			setText(d.lblDetectSt, "Enter or paste an API key above to auto-detect models.")
		}
		d.mu.Lock()
		d.allModels = nil
		d.mu.Unlock()
		d.renderModelList()
		return
	}

	d.mu.Lock()
	d.detectSeq++
	seq := d.detectSeq
	d.mu.Unlock()

	provName := "Google AI"
	if provider == config.ProviderOpenRouter {
		provName = "OpenRouter"
	}
	setText(d.lblDetectSt, "Auto-detecting "+provName+" models from your API key…")

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		models, err := d.app.Ctrl.DetectModels(ctx, provider, typedKey)
		d.mu.Lock()
		if seq != d.detectSeq {
			d.mu.Unlock()
			return
		}
		if err != nil {
			d.allModels = nil
			d.detectErr = err.Error()
		} else {
			d.allModels = models
			d.detectErr = ""
		}
		d.mu.Unlock()
		if d.hwnd != 0 {
			procPostMessageW.Call(d.hwnd, wmAppModels, 0, 0)
		}
	}()
}

func formatCtxShort(n int) string {
	if n <= 0 {
		return ""
	}
	if n >= 1000000 {
		if n%1000000 == 0 {
			return fmt.Sprintf("%dM ctx", n/1000000)
		}
		return fmt.Sprintf("%.1fM ctx", float64(n)/1000000.0)
	}
	if n >= 1000 {
		return fmt.Sprintf("%dK ctx", n/1000)
	}
	return fmt.Sprintf("%d ctx", n)
}

func (d *settingsDialog) renderModelList() {
	d.mu.Lock()
	all := append([]ai.ModelInfo(nil), d.allModels...)
	errStr := d.detectErr
	d.mu.Unlock()

	lbClear(d.lstModels)

	if errStr != "" {
		setText(d.lblDetectSt, "✗ "+errStr)
		lbAdd(d.lstModels, "Could not load models: "+errStr)
		d.mu.Lock()
		d.filteredModels = nil
		d.mu.Unlock()
		return
	}
	if len(all) == 0 {
		lbAdd(d.lstModels, "(Paste your API key above to auto-detect & scroll all available models)")
		d.mu.Lock()
		d.filteredModels = nil
		d.mu.Unlock()
		return
	}

	q := strings.ToLower(strings.TrimSpace(getText(d.edtSearch)))
	words := strings.Fields(q)
	selectedID := strings.TrimSpace(getText(d.edtModelID))

	var filtered []ai.ModelInfo
	selIdx := -1
	for _, m := range all {
		hay := strings.ToLower(m.ID + " " + m.DisplayName + " " + m.Description)
		switch d.activeFilter {
		case "live":
			if !m.IsLive && !strings.Contains(hay, "live") {
				continue
			}
		case "gemini":
			if !strings.Contains(hay, "gemini") {
				continue
			}
		case "flash":
			if !strings.Contains(hay, "flash") {
				continue
			}
		case "pro":
			if !strings.Contains(hay, "pro") {
				continue
			}
		}
		ok := true
		for _, w := range words {
			if !strings.Contains(hay, w) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		filtered = append(filtered, m)
		tag := ""
		if m.IsLive {
			tag = "[LIVE] "
		}
		ctx := formatCtxShort(m.InputLimit)
		if ctx != "" {
			ctx = " (" + ctx + ")"
		}
		line := fmt.Sprintf("%s%s  —  %s%s", tag, m.DisplayName, m.ID, ctx)
		lbAdd(d.lstModels, line)
		if m.ID == selectedID {
			selIdx = len(filtered) - 1
		}
	}

	d.mu.Lock()
	d.filteredModels = filtered
	d.mu.Unlock()

	setText(d.lblDetectSt, fmt.Sprintf("✓ Auto-detected %d models (showing %d) — scroll & click to select", len(all), len(filtered)))
	if selIdx >= 0 {
		lbSetSel(d.lstModels, selIdx)
	}
}

func (d *settingsDialog) runTestConnection() {
	provider := d.currentProvider()
	key := strings.TrimSpace(getText(d.edtAPIKey))
	model := strings.TrimSpace(getText(d.edtModelID))
	setText(d.lblTestSt, "Testing connection…")

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		msg, err := d.app.Ctrl.TestKey(ctx, provider, key, model)
		res := "✓ " + msg
		if err != nil {
			res = "✗ " + err.Error()
		}
		d.mu.Lock()
		d.testResult = res
		d.mu.Unlock()
		if d.hwnd != 0 {
			procPostMessageW.Call(d.hwnd, wmAppTest, 0, 0)
		}
	}()
}

func (d *settingsDialog) saveSettings() {
	d.saveCurrentProviderDrafts()
	cfg := d.app.Ctrl.Store.Get()
	cfg.Provider = d.currentProvider()
	if d.geminiModelDraft != "" {
		cfg.GeminiModel = d.geminiModelDraft
	}
	if d.orModelDraft != "" {
		cfg.OpenRouterModel = d.orModelDraft
	}
	if d.geminiKeyDraft != "" {
		cfg.GeminiAPIKey = d.geminiKeyDraft
	}
	if d.orKeyDraft != "" {
		cfg.OpenRouterAPIKey = d.orKeyDraft
	}
	cfg.Preferences = getText(d.edtPrefs)
	var ex []string
	for _, p := range strings.Split(getText(d.edtExcluded), ",") {
		p = strings.TrimSpace(p)
		if p != "" {
			ex = append(ex, p)
		}
	}
	cfg.ExcludedApps = ex
	cfg.DoubleEscStop = isChecked(d.chkDoubleEsc)
	cfg.AutoScreenshot = isChecked(d.chkAutoShot)

	if err := d.app.Ctrl.Store.Save(cfg); err != nil {
		procMessageBoxW.Call(d.hwnd, uintptr(unsafe.Pointer(utf16Ptr("Failed to save settings: "+err.Error()))), uintptr(unsafe.Pointer(utf16Ptr("Skyline"))), mbOK)
		return
	}
	d.app.appendLog("Settings saved (" + d.app.providerSummary() + ").")
	d.app.invalidateBanner()
	procDestroyWindow.Call(d.hwnd)
}

func (d *settingsDialog) wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	// Always route through the active settingsDialog instance.
	cur := d.app.settingsWin
	if cur == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}

	switch msg {
	case wmTimer:
		if wParam == timerAutoDetect {
			procKillTimer.Call(hwnd, timerAutoDetect)
			cur.triggerDetect(false)
		}
		return 0

	case wmAppModels:
		cur.renderModelList()
		return 0

	case wmAppTest:
		cur.mu.Lock()
		res := cur.testResult
		cur.mu.Unlock()
		setText(cur.lblTestSt, res)
		return 0

	case wmCtlColorStatic, wmCtlColorBtn:
		procSetTextColor.Call(wParam, colCream)
		procSetBkColor.Call(wParam, colBgDark)
		return cur.app.brBg

	case wmCtlColorEdit, wmCtlColorList:
		procSetTextColor.Call(wParam, colCream)
		procSetBkColor.Call(wParam, colBgSurface)
		return cur.app.brSurface

	case wmCommand:
		id := uint32(wParam & 0xFFFF)
		code := uint32((wParam >> 16) & 0xFFFF)

		if id == idSetProvider && code == cbnSelChange {
			// Save opposite provider's draft before switching display
			cur.refreshProviderFields()
			cur.triggerDetect(true)
			return 0
		}
		if id == idSetAPIKey && code == enChange && !cur.loadingUI {
			cur.saveCurrentProviderDrafts()
			typed := strings.TrimSpace(getText(cur.edtAPIKey))
			if len(typed) >= 12 {
				procSetTimer.Call(hwnd, timerAutoDetect, 600, 0)
			}
			return 0
		}
		if id == idSetSearch && code == enChange {
			cur.renderModelList()
			return 0
		}
		if id == idSetModelID && code == enChange && !cur.loadingUI {
			cur.saveCurrentProviderDrafts()
			return 0
		}
		if id == idSetModelList && code == lbnSelChange {
			idx := lbCurSel(cur.lstModels)
			cur.mu.Lock()
			var picked *ai.ModelInfo
			if idx >= 0 && idx < len(cur.filteredModels) {
				m := cur.filteredModels[idx]
				picked = &m
			}
			cur.mu.Unlock()
			if picked != nil {
				setText(cur.edtModelID, picked.ID)
				cur.saveCurrentProviderDrafts()
			}
			return 0
		}
		if code == 0 {
			switch id {
			case idSetShowKey:
				if isChecked(cur.chkShowKey) {
					procSendMessageW.Call(cur.edtAPIKey, emSetPasswordCh, 0, 0)
				} else {
					procSendMessageW.Call(cur.edtAPIKey, emSetPasswordCh, uintptr('•'), 0)
				}
				procInvalidateRect.Call(cur.edtAPIKey, 0, 1)
			case idSetDetectBtn:
				cur.triggerDetect(false)
			case idSetFAll:
				cur.activeFilter = "all"
				cur.renderModelList()
			case idSetFGemini:
				cur.activeFilter = "gemini"
				cur.renderModelList()
			case idSetFLive:
				cur.activeFilter = "live"
				cur.renderModelList()
			case idSetFFlash:
				cur.activeFilter = "flash"
				cur.renderModelList()
			case idSetFPro:
				cur.activeFilter = "pro"
				cur.renderModelList()
			case idSetTestBtn:
				cur.runTestConnection()
			case idSetSave:
				cur.saveSettings()
			case idSetClose:
				procDestroyWindow.Call(hwnd)
			case idSetErase:
				ans, _, _ := procMessageBoxW.Call(hwnd,
					uintptr(unsafe.Pointer(utf16Ptr("Delete all Skyline settings and encrypted API keys from this PC?"))),
					uintptr(unsafe.Pointer(utf16Ptr("Delete All Skyline Data"))),
					mbYesNo|mbIconQ)
				if ans == idYes {
					_ = cur.app.Ctrl.Store.EraseAll()
					cur.geminiKeyDraft = ""
					cur.orKeyDraft = ""
					cur.loadFromStore()
					cur.app.appendLog("Deleted all Skyline local settings & keys.")
					cur.app.invalidateBanner()
				}
			}
		}
		return 0

	case wmClose:
		procKillTimer.Call(hwnd, timerAutoDetect)
		procDestroyWindow.Call(hwnd)
		return 0

	case wmDestroy:
		if cur.hwnd == hwnd {
			cur.hwnd = 0
		}
		return 0
	}
	ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return ret
}
