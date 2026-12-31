//go:build windows

package wingui

import (
	"fmt"
	"sync"
	"syscall"
	"unsafe"
)

const (
	idSkillList  = 301
	idSkillName  = 302
	idSkillDesc  = 303
	idSkillBody  = 304
	idSkillSave  = 305
	idSkillClose = 306
)

type skillsDialog struct {
	app      *NativeApp
	hwnd     uintptr
	lstAll   uintptr
	edtName  uintptr
	edtDesc  uintptr
	edtBody  uintptr
	btnSave  uintptr
	btnClose uintptr
}

var skillsClassOnce sync.Once

func (a *NativeApp) openSkillsDialog() {
	if a.skillsWin != nil && a.skillsWin.hwnd != 0 {
		procShowWindow.Call(a.skillsWin.hwnd, swRestore)
		procSetForegroundWindow.Call(a.skillsWin.hwnd)
		return
	}
	d := &skillsDialog{app: a}
	a.skillsWin = d
	d.create()
}

func (d *skillsDialog) create() {
	hInst, _, _ := procGetModuleHandleW.Call(0)
	clsName := utf16Ptr("SkylineNativeSkillsWindow")
	hCur, _, _ := procLoadCursorW.Call(0, idcArrow)

	skillsClassOnce.Do(func() {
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

	s := func(px int) int { return dpiScale(px, d.app.dpi) }
	w, h := s(480), s(520)
	x, y := centerPosition(w, h)

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(utf16Ptr("Skyline Skills"))),
		(wsCaption|wsSysMenu|wsClipChildren)&^wsThickFrame,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		d.app.hwnd, 0, hInst, 0,
	)
	if hwnd == 0 {
		return
	}
	d.hwnd = hwnd
	enableDarkTitleBar(hwnd)

	f := d.app.fontBody
	fl := d.app.fontLabel
	pad := s(14)
	fullW := s(440)
	cy := s(12)

	createControl(0, "STATIC", "Installed Skills (built-in + custom .md):", wsChild|wsVisible|ssLeft, pad, cy, fullW, s(20), hwnd, 0, fl)
	cy += s(22)
	d.lstAll = createControl(wsExClientEdge, "LISTBOX", "", wsChild|wsVisible|wsVScroll|lbsNoIntegralHt, pad, cy, fullW, s(160), hwnd, idSkillList, f)
	cy += s(170)

	createControl(0, "STATIC", "Create a New Custom Skill:", wsChild|wsVisible|ssLeft, pad, cy, fullW, s(20), hwnd, 0, fl)
	cy += s(22)
	d.edtName = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esAutoHScroll, pad, cy, fullW, s(25), hwnd, idSkillName, f)
	setCueBanner(d.edtName, "Skill name (e.g. invoices)")
	cy += s(32)
	d.edtDesc = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esAutoHScroll, pad, cy, fullW, s(25), hwnd, idSkillDesc, f)
	setCueBanner(d.edtDesc, "Short description")
	cy += s(32)
	d.edtBody = createControl(wsExClientEdge, "EDIT", "", wsChild|wsVisible|wsTabStop|esLeft|esMultiline|esAutoVScroll|wsVScroll|esWantReturn, pad, cy, fullW, s(100), hwnd, idSkillBody, f)
	setCueBanner(d.edtBody, "Step-by-step instructions for Skyline…")
	cy += s(110)

	d.btnClose = createControl(0, "BUTTON", "Close", wsChild|wsVisible|wsTabStop|bsPushButton, pad+fullW-s(210), cy, s(86), s(30), hwnd, idSkillClose, f)
	d.btnSave = createControl(0, "BUTTON", "Save Skill", wsChild|wsVisible|wsTabStop|bsDefPushButton, pad+fullW-s(116), cy, s(116), s(30), hwnd, idSkillSave, f)

	d.reload()
	procShowWindow.Call(hwnd, swShow)
	procUpdateWindow.Call(hwnd)
}

func (d *skillsDialog) reload() {
	lbClear(d.lstAll)
	for _, sk := range d.app.Ctrl.Skills.All() {
		kind := "built-in"
		if !sk.BuiltIn {
			kind = "custom"
		}
		lbAdd(d.lstAll, fmt.Sprintf("%s (%s) — %s", sk.Name, kind, sk.Description))
	}
}

func (d *skillsDialog) wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	cur := d.app.skillsWin
	if cur == nil {
		ret, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
		return ret
	}
	switch msg {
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
		if code == 0 {
			switch id {
			case idSkillSave:
				_, err := cur.app.Ctrl.SaveCustomSkill(getText(cur.edtName), getText(cur.edtDesc), "", getText(cur.edtBody))
				if err != nil {
					procMessageBoxW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(err.Error()))), uintptr(unsafe.Pointer(utf16Ptr("Skyline Skills"))), mbOK)
					return 0
				}
				setText(cur.edtName, "")
				setText(cur.edtDesc, "")
				setText(cur.edtBody, "")
				cur.reload()
				cur.app.appendLog("Saved new custom skill.")
			case idSkillClose:
				procDestroyWindow.Call(hwnd)
			}
		}
		return 0
	case wmClose:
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
