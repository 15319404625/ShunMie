package main

// 主界面：纯 Win32 + GDI 自绘（无第三方库、无 cgo、无运行库依赖）。

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const (
	logicalW = 760
	logicalH = 560
	winTitle = "瞬灭"
	className = "ShunMieMainWnd"
	timerID  = 1
)

type rect struct{ x, y, w, h int32 }

func (r rect) has(px, py int32) bool {
	return px >= r.x && px < r.x+r.w && py >= r.y && py < r.y+r.h
}

type btnKind int

const (
	bkPrimary btnKind = iota
	bkSecondary
	bkDangerOutline
	bkDangerSolid
	bkToggle
	bkLink
)

type btn struct {
	id       string
	r        rect
	kind     btnKind
	label    string
	on       bool
	disabled bool
}

type appState int

const (
	stIdle appState = iota
	stDeleting
	stDone
	stInstall
	stInstalled
)

type fkey struct {
	size   int32
	weight int32
}

type App struct {
	hwnd  uintptr
	hinst uintptr

	state appState
	dpi   int32
	scale float64

	memDC     uintptr
	memBmp    uintptr
	memOldBmp uintptr
	memW      int32
	memH   int32
	winW   int32
	winH   int32

	face  string
	fonts map[fkey]uintptr
	anim  int64
	g     *gfx // 绘制期间有效

	eng    *Engine
	opts   DelOptions
	view   StatView
	result StatView
	report string
	rejects []string
	names  []string

	hover   string
	pressed string

	timerOn    bool
	flash      string
	flashUntil time.Time

	installDir   string
	optMenu      bool
	optStart     bool
	optUninstall bool
	installErr   string
}

var theApp *App

var wndProcCallback = windows.NewCallback(wndProc)

func wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	if theApp != nil {
		return theApp.handle(hwnd, msg, wparam, lparam)
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

const settingsRev = 3 // 3 = 1.3.0 史诗级默认（旧版设置作废，首次启动全部最强档）

func epicDefaults() DelOptions {
	return DelOptions{Power: true, Shred: true, SuperShred: true, Vanish: true}
}

func loadSettings() DelOptions {
	o := epicDefaults()
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\ShunMie`, registry.QUERY_VALUE)
	if err != nil {
		return o
	}
	defer k.Close()
	rev, _, err := k.GetIntegerValue("Rev")
	if err != nil || int(rev) < settingsRev {
		return o // 旧版保存的设置不沿用：史诗级默认全开
	}
	if v, _, err := k.GetIntegerValue("Power"); err == nil {
		o.Power = v != 0
	}
	if v, _, err := k.GetIntegerValue("Shred"); err == nil {
		o.Shred = v != 0
	}
	if v, _, err := k.GetIntegerValue("Vanish"); err == nil {
		o.Vanish = v != 0
	}
	if v, _, err := k.GetIntegerValue("SuperShred"); err == nil {
		o.SuperShred = v != 0
	}
	if o.SuperShred {
		o.Shred = true
	}
	return o
}

func saveSettings(o DelOptions) {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, `Software\ShunMie`, registry.SET_VALUE)
	if err != nil {
		return
	}
	defer k.Close()
	k.SetDWordValue("Rev", settingsRev)
	k.SetDWordValue("Power", boolDword(o.Power))
	k.SetDWordValue("Shred", boolDword(o.Shred || o.SuperShred))
	k.SetDWordValue("SuperShred", boolDword(o.SuperShred))
	k.SetDWordValue("Vanish", boolDword(o.Vanish))
}

func boolDword(b bool) uint32 {
	if b {
		return 1
	}
	return 0
}

func guiRun(targets []string) {
	runtime.LockOSThread()
	a := &App{
		state: stIdle,
		fonts: map[fkey]uintptr{},
		opts:  loadSettings(),
	}
	// 命令行开关覆盖已保存的设置
	if cli.powerSet {
		a.opts.Power = cli.power
	}
	if cli.superSet {
		a.opts.SuperShred = cli.superShred
		if cli.superShred {
			a.opts.Shred = true
		}
	}
	if cli.shredSet {
		a.opts.Shred = cli.shred
		if !cli.superSet {
			a.opts.SuperShred = false
		}
		if !cli.shred && !cli.superShred {
			a.opts.SuperShred = false
		}
	}
	if cli.vanishSet {
		a.opts.Vanish = cli.vanish
	}
	a.opts.Threads = cli.threads
	a.optMenu = !cli.noMenus
	a.optStart = !cli.noShortcut
	a.optUninstall = true
	a.installDir = defaultInstallDir(cli.dir)
	if cli.mode == "install" {
		a.state = stInstall
	}
	theApp = a
	a.createWindow()
	if a.state != stInstall && len(targets) > 0 {
		a.startDeletion(targets)
	}
	var m winMsg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	theApp = nil
}

func (a *App) createWindow() {
	a.hinst, _, _ = pGetModuleHandleW.Call(0)
	// 默认 96DPI 下的窗口尺寸；创建后再按实际 DPI 调整
	style := uint32(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox)
	exStyle := uint32(wsExAppWindow | wsExAcceptFiles)
	var wr winRect
	wr.left, wr.top, wr.right, wr.bottom = 0, 0, logicalW, logicalH
	if pAdjustWindowRectExForDpi.Find() == nil {
		pAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&wr)), uintptr(style), 0, uintptr(exStyle), 96)
	} else {
		pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&wr)), uintptr(style), 0, uintptr(exStyle))
	}
	winW, winH := wr.width(), wr.height()

	var work winRect
	pSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0)
	x := work.left + (work.width()-winW)/2
	y := work.top + (work.height()-winH)/2
	if y < work.top {
		y = work.top
	}

	cursor, _, _ := pLoadCursorW.Call(0, idcArrow)
	var icon uintptr
	if h, _, _ := pLoadIconW.Call(a.hinst, 1); h != 0 {
		icon = h
	}
	cls := mustUTF16(className)
	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		style:         0x0003, // CS_HREDRAW | CS_VREDRAW
		lpfnWndProc:   wndProcCallback,
		hInstance:     a.hinst,
		hIcon:         icon,
		hCursor:       cursor,
		hbrBackground: 0,
		lpszClassName: cls,
		hIconSm:       icon,
	}
	pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	a.hwnd, _, _ = pCreateWindowExW.Call(
		uintptr(exStyle), uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(mustUTF16(winTitle))),
		uintptr(style), uintptr(x), uintptr(y), uintptr(winW), uintptr(winH),
		0, 0, a.hinst, 0)

	// 需要高 DPI 才能拿到准确 dpi，拿到后重算窗口外框尺寸并居中
	a.dpi = 96
	if pGetDpiForWindow.Find() == nil {
		if d, _, _ := pGetDpiForWindow.Call(a.hwnd); d > 0 {
			a.dpi = int32(d)
		}
	}
	a.scale = float64(a.dpi) / 96.0
	a.applyDPISize(true)

	applyDarkChrome(a.hwnd, a.dpi)

	pDragAcceptFiles.Call(a.hwnd, 1)
	// 提权后仍允许从普通权限的资源管理器拖放
	for _, m := range []uintptr{wmDropFiles, 0x004A, 0x0049} {
		pChangeWindowMessageFilterEx.Call(a.hwnd, m, msgfltAllow, 0)
	}
	pShowWindow.Call(a.hwnd, swShowNormal)
	pUpdateWindow.Call(a.hwnd)
	pSetForegroundWindow.Call(a.hwnd)
}

func (a *App) applyDPISize(center bool) {
	cw := int32(float64(logicalW)*a.scale + 0.5)
	ch := int32(float64(logicalH)*a.scale + 0.5)
	style := uint32(wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox)
	exStyle := uint32(wsExAppWindow | wsExAcceptFiles)
	var wr winRect
	wr.right, wr.bottom = cw, ch
	if pAdjustWindowRectExForDpi.Find() == nil {
		pAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&wr)), uintptr(style), 0, uintptr(exStyle), uintptr(a.dpi))
	} else {
		pAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&wr)), uintptr(style), 0, uintptr(exStyle))
	}
	winW, winH := wr.width(), wr.height()
	a.winW, a.winH = winW, winH
	var x, y int32
	if center {
		var work winRect
		pSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0)
		x = work.left + (work.width()-winW)/2
		y = work.top + (work.height()-winH)/2
	} else {
		var cur winRect
		pGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&cur)))
		x, y = cur.left, cur.top
	}
	pSetWindowPos.Call(a.hwnd, 0, uintptr(x), uintptr(y), uintptr(winW), uintptr(winH), 0x0004|0x0010 /*NOZORDER|NOACTIVATE*/)
	a.dropBackBuffer()
}

func applyDarkChrome(hwnd uintptr, dpi int32) {
	if pDwmSetWindowAttribute.Find() != nil {
		return
	}
	one := int32(1)
	pDwmSetWindowAttribute.Call(hwnd, 20, uintptr(unsafe.Pointer(&one)), 4) // DWMWA_USE_IMMERSIVE_DARK_MODE
	pDwmSetWindowAttribute.Call(hwnd, 19, uintptr(unsafe.Pointer(&one)), 4) // Win10 1809-1909 旧值
	round := int32(2)                                                       // DWMWA_WINDOW_CORNER_PREFERENCE = ROUND
	pDwmSetWindowAttribute.Call(hwnd, 33, uintptr(unsafe.Pointer(&round)), 4)
	caption := uint32(0x00211710) // #101721 (BGR)
	pDwmSetWindowAttribute.Call(hwnd, 35, uintptr(unsafe.Pointer(&caption)), 4)
	border := uint32(0x00383024)
	pDwmSetWindowAttribute.Call(hwnd, 34, uintptr(unsafe.Pointer(&border)), 4)
	textc := uint32(0x00F2F0EC)
	pDwmSetWindowAttribute.Call(hwnd, 36, uintptr(unsafe.Pointer(&textc)), 4)
}

func (a *App) dropBackBuffer() {
	if a.memDC != 0 && a.memOldBmp != 0 {
		pSelectObject.Call(a.memDC, a.memOldBmp)
		a.memOldBmp = 0
	}
	if a.memBmp != 0 {
		pDeleteObject.Call(a.memBmp)
		a.memBmp = 0
	}
	if a.memDC != 0 {
		pDeleteDC.Call(a.memDC)
		a.memDC = 0
	}
	a.memW, a.memH = 0, 0
}

func (a *App) invalidate() {
	if a.hwnd != 0 {
		pInvalidateRect.Call(a.hwnd, 0, 0)
	}
}

func (a *App) ensureTimer() {
	if !a.timerOn && a.hwnd != 0 {
		pSetTimer.Call(a.hwnd, timerID, 33, 0)
		a.timerOn = true
	}
}

func (a *App) stopTimer() {
	if a.timerOn && a.hwnd != 0 {
		pKillTimer.Call(a.hwnd, timerID)
		a.timerOn = false
	}
}

func (a *App) toLogical(px, py int32) (int32, int32) {
	if a.memW <= 0 || a.memH <= 0 {
		return px, py
	}
	return int32(float64(px)*logicalW/float64(a.memW) + 0.5), int32(float64(py)*logicalH/float64(a.memH) + 0.5)
}

func (a *App) cursorLogical() (int32, int32, bool) {
	var pt winPoint
	if r, _, _ := pGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return 0, 0, false
	}
	pScreenToClient.Call(a.hwnd, uintptr(unsafe.Pointer(&pt)))
	lx, ly := a.toLogical(pt.x, pt.y)
	return lx, ly, true
}

// ---------- 窗口消息 ----------

func (a *App) handle(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := pBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			a.paintWindow(hdc)
			pEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		return 0
	case wmSize:
		a.invalidate()
		return 0
	case wmTimer:
		a.onTimer()
		return 0
	case wmMouseMove:
		lx, ly := a.toLogical(signedLoWord(lparam), signedHiWord(lparam))
		id := a.hit(lx, ly)
		if id != a.hover {
			a.hover = id
			a.invalidate()
		}
		// 请求鼠标离开通知
		tme := trackMouseEvent{cbSize: uint32(unsafe.Sizeof(trackMouseEvent{})), dwFlags: tmeLeave, hwndTrack: hwnd}
		pTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
		return 0
	case wmMouseLeave:
		if a.hover != "" {
			a.hover = ""
			a.invalidate()
		}
		return 0
	case wmSetCursor:
		if loWord(lparam) == 1 { // HTCLIENT
			if lx, ly, ok := a.cursorLogical(); ok && a.hit(lx, ly) != "" {
				if cur, _, _ := pLoadCursorW.Call(0, idcHand); cur != 0 {
					pSetCursor.Call(cur)
					return 1
				}
			}
		}
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	case wmLButtonDown:
		lx, ly := a.toLogical(signedLoWord(lparam), signedHiWord(lparam))
		if id := a.hit(lx, ly); id != "" {
			a.pressed = id
			pSetCapture.Call(hwnd)
			a.invalidate()
		}
		return 0
	case wmLButtonUp:
		lx, ly := a.toLogical(signedLoWord(lparam), signedHiWord(lparam))
		id := a.hit(lx, ly)
		pressed := a.pressed
		a.pressed = ""
		if pressed != "" {
			pReleaseCapture.Call()
		}
		if pressed != "" && pressed == id {
			a.onClick(pressed)
		}
		a.invalidate()
		return 0
	case wmCaptureChanged:
		a.pressed = ""
		a.invalidate()
		return 0
	case wmDropFiles:
		a.onDrop(wparam)
		return 0
	case wmDpiChanged:
		if d := int32(loWord(wparam)); d > 0 {
			a.dpi = d
			a.scale = float64(a.dpi) / 96.0
		}
		rc := (*winRect)(unsafe.Pointer(lparam))
		if rc != nil && rc.width() > 100 && rc.height() > 100 {
			pSetWindowPos.Call(hwnd, 0, uintptr(rc.left), uintptr(rc.top), uintptr(rc.width()), uintptr(rc.height()), 0x0004|0x0010)
			a.winW, a.winH = rc.width(), rc.height()
		}
		a.dropBackBuffer()
		a.invalidate()
		return 0
	case wmClose:
		// 不弹确认框：直接中止、还原改名、关闭窗口
		if a.state == stDeleting && a.eng != nil && !a.view.Done {
			a.cancelAndWait(4 * time.Second)
		}
		pDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		a.stopTimer()
		a.dropBackBuffer()
		a.cancelAndWait(2 * time.Second)
		pPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func (a *App) onTimer() {
	a.anim++
	needInvalidate := true
	if a.state == stDeleting && a.eng != nil {
		a.view = a.eng.Snapshot()
		if a.view.Done {
			a.finishRun()
		}
	} else if a.flash != "" && time.Now().After(a.flashUntil) {
		a.flash = ""
	}
	// 空闲/完成态没有动画时不必持续重绘
	if a.state != stDeleting && a.flash == "" {
		a.stopTimer()
		needInvalidate = false
	}
	if needInvalidate {
		a.invalidate()
	}
}

func (a *App) onDrop(hdrop uintptr) {
	if a.state == stDeleting {
		return
	}
	if a.state == stInstall || a.state == stInstalled {
		return
	}
	n, _, _ := pDragQueryFileW.Call(hdrop, 0xFFFFFFFF, 0, 0)
	var paths []string
	buf := make([]uint16, 32768)
	for i := uintptr(0); i < n; i++ {
		l, _, _ := pDragQueryFileW.Call(hdrop, i, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if l > 0 {
			paths = append(paths, windows.UTF16ToString(buf[:l]))
		}
	}
	pDragFinish.Call(hdrop)
	if len(paths) > 0 {
		a.startDeletion(paths)
	}
}

// startDeletion 校验目标、剔除受保护路径，然后启动引擎。
func (a *App) startDeletion(raw []string) {
	if a.eng != nil && !a.view.Done {
		return
	}
	var ok []string
	var rejects []string
	seen := map[string]bool{}
	for _, r := range raw {
		p := normalizeTarget(r)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		if reason := protectedReason(p); reason != "" {
			rejects = append(rejects, p+"\n    "+reason)
			continue
		}
		if _, err := os.Lstat(p); err != nil {
			rejects = append(rejects, p+"\n    路径不存在或无法访问")
			continue
		}
		ok = append(ok, p)
	}
	if len(rejects) > 0 {
		msg := "以下目标不存在或无法访问，已跳过：\n\n" + strings.Join(rejects, "\n")
		if len(rejects) > 6 {
			msg = "以下目标不存在或无法访问，已跳过：\n\n" + strings.Join(rejects[:6], "\n") + fmt.Sprintf("\n…… 另有 %d 项", len(rejects)-6)
		}
		pMessageBoxW.Call(a.hwnd, uintptr(unsafe.Pointer(mustUTF16(msg))),
			uintptr(unsafe.Pointer(mustUTF16("瞬灭 · 已跳过无效的目标"))), mbOK|mbIconWarning)
	}
	a.rejects = rejects
	if len(ok) == 0 {
		a.invalidate()
		return
	}
	// 防误触确认：列出即将删除的目标，默认按钮为「否」，必须点「是」才开始删除/粉碎
	{
		var sb strings.Builder
		fmt.Fprintf(&sb, "确定要删除以下 %d 个项目吗？\n\n", len(ok))
		show := len(ok)
		if show > 8 {
			show = 8
		}
		for i := 0; i < show; i++ {
			sb.WriteString("  " + shortPath(ok[i], 62) + "\n")
		}
		if len(ok) > show {
			fmt.Fprintf(&sb, "  …… 另有 %d 项\n", len(ok)-show)
		}
		sb.WriteString("\n点「是」立即开始删除，点「否」取消。")
		r, _, _ := pMessageBoxW.Call(a.hwnd,
			uintptr(unsafe.Pointer(mustUTF16(sb.String()))),
			uintptr(unsafe.Pointer(mustUTF16(appName+" · 确认删除"))),
			mbYesNo|mbIconQuestion|mbDefButton2)
		if r != idYes {
			a.flash = "已取消，未删除任何内容"
			a.invalidate()
			return
		}
	}
	a.names = nil
	for _, p := range ok {
		a.names = append(a.names, baseOf(p))
	}
	a.flash = ""
	a.view = StatView{Targets: len(ok), TargetsLeft: len(ok)}
	a.result = StatView{}
	a.report = ""
	opts := a.opts
	opts.Threads = cli.threads
	if opts.Threads == 0 {
		if v := envStr("SHUNMIE_THREADS"); v != "" {
			var n int
			if _, err := fmt.Sscanf(v, "%d", &n); err == nil && n > 0 {
				opts.Threads = n
			}
		}
	}
	a.eng = NewEngine()
	a.eng.Start(ok, opts)
	a.state = stDeleting
	a.ensureTimer()
	a.invalidate()
}

// cancelAndWait 请求中止并等待引擎收尾（还原改名、关闭句柄），避免退出时留下 .~sm_ 临时名。
func (a *App) cancelAndWait(maxWait time.Duration) {
	if a.eng == nil || a.view.Done {
		return
	}
	a.eng.Cancel()
	select {
	case <-a.eng.DoneCh():
	case <-time.After(maxWait):
	}
	a.view = a.eng.Snapshot()
}

func (a *App) finishRun() {
	a.result = a.view
	a.report = buildReport(a.result, a.rejects)
	a.state = stDone
	a.flash = ""
	if a.state != stDeleting {
		a.stopTimer()
	}
	a.invalidate()
}

func (a *App) startFlash(msg string, d time.Duration) {
	a.flash = msg
	a.flashUntil = time.Now().Add(d)
	a.ensureTimer()
}

func (a *App) onClick(id string) {
	btns := a.buttons()
	var target *btn
	for i := range btns {
		if btns[i].id == id {
			target = &btns[i]
			break
		}
	}
	if target == nil || target.disabled {
		return
	}
	switch id {
	case "pickFiles":
		if paths := pickFiles(a.hwnd); len(paths) > 0 {
			a.startDeletion(paths)
		}
	case "pickFolder":
		if dir := pickFolder(a.hwnd, "选择要删除的文件夹"); dir != "" {
			a.startDeletion([]string{dir})
		}
	case "tPower":
		a.opts.Power = !a.opts.Power
		saveSettings(a.opts)
	case "tShred":
		a.opts.Shred = !a.opts.Shred
		if !a.opts.Shred {
			a.opts.SuperShred = false
		}
		saveSettings(a.opts)
	case "tSuper":
		a.opts.SuperShred = !a.opts.SuperShred
		if a.opts.SuperShred {
			a.opts.Shred = true
		}
		saveSettings(a.opts)
	case "tVanish":
		a.opts.Vanish = !a.opts.Vanish
		saveSettings(a.opts)
	case "cancel":
		if a.eng != nil {
			a.eng.Cancel()
		}
	case "force":
		os.Exit(4)
	case "again":
		a.state = stIdle
		a.eng = nil
		a.view = StatView{}
		a.result = StatView{}
		a.report = ""
		a.names = nil
		a.flash = ""
		a.stopTimer()
	case "copy":
		a.copyReport()
	case "openInstall":
		a.state = stInstall
		a.installErr = ""
	case "iMenu":
		a.optMenu = !a.optMenu
	case "iStart":
		a.optStart = !a.optStart
	case "iUninstall":
		a.optUninstall = !a.optUninstall
	case "iBrowse":
		if dir := pickFolder(a.hwnd, "选择安装目录"); dir != "" {
			a.installDir = dir
		}
	case "iInstall":
		a.doInstall()
	case "iCancel":
		if cli.mode == "install" {
			pDestroyWindow.Call(a.hwnd)
		} else {
			a.state = stIdle
		}
	case "openDir":
		pShellExecuteW.Call(a.hwnd, uintptr(unsafe.Pointer(mustUTF16("open"))), uintptr(unsafe.Pointer(mustUTF16(a.installDir))), 0, 0, 1)
	case "close":
		pDestroyWindow.Call(a.hwnd)
	}
	a.invalidate()
}

func (a *App) copyReport() {
	txt := a.report
	if txt == "" {
		txt = "瞬灭：暂无删除记录。"
	}
	if setClipboardText(a.hwnd, txt) {
		a.startFlash("已复制", 1500*time.Millisecond)
	}
}

// ---------- 热区 ----------

func (a *App) hit(lx, ly int32) string {
	for _, b := range a.buttons() {
		if b.disabled {
			continue
		}
		if b.r.has(lx, ly) {
			return b.id
		}
	}
	return ""
}

func (a *App) buttons() []btn {
	switch a.state {
	case stIdle:
		return []btn{
			{id: "pickFiles", r: rect{202, 312, 170, 44}, kind: bkPrimary, label: "选择文件…"},
			{id: "pickFolder", r: rect{388, 312, 170, 44}, kind: bkSecondary, label: "选择文件夹…"},
			{id: "tPower", r: rect{28, 420, 140, 34}, kind: bkToggle, label: "强力模式", on: a.opts.Power},
			{id: "tShred", r: rect{176, 420, 132, 34}, kind: bkToggle, label: "粉碎覆写", on: a.opts.Shred || a.opts.SuperShred},
			{id: "tSuper", r: rect{318, 420, 140, 34}, kind: bkToggle, label: "超级粉碎", on: a.opts.SuperShred},
			{id: "tVanish", r: rect{468, 420, 132, 34}, kind: bkToggle, label: "立即隐藏", on: a.opts.Vanish},
			{id: "openInstall", r: rect{560, 500, 172, 44}, kind: bkLink, label: "安装到系统（右键菜单）"},
		}
	case stDeleting:
		if a.view.Canceled {
			return []btn{{id: "force", r: rect{600, 506, 132, 42}, kind: bkDangerSolid, label: "强制退出"}}
		}
		return []btn{{id: "cancel", r: rect{600, 506, 132, 42}, kind: bkDangerOutline, label: "取消删除"}}
	case stDone:
		copyLabel := "复制报告"
		if a.flash != "" {
			copyLabel = "已复制"
		}
		return []btn{
			{id: "copy", r: rect{432, 506, 128, 42}, kind: bkSecondary, label: copyLabel},
			{id: "again", r: rect{572, 506, 160, 42}, kind: bkPrimary, label: "再删一批"},
		}
	case stInstall:
		return []btn{
			{id: "iBrowse", r: rect{608, 206, 104, 40}, kind: bkSecondary, label: "浏览…"},
			{id: "iMenu", r: rect{44, 328, 660, 36}, kind: bkToggle, label: "添加右键菜单「瞬灭删除」（文件与文件夹）", on: a.optMenu},
			{id: "iStart", r: rect{44, 376, 660, 36}, kind: bkToggle, label: "创建开始菜单快捷方式", on: a.optStart},
			{id: "iUninstall", r: rect{44, 424, 660, 36}, kind: bkToggle, label: "写入系统「应用和功能」卸载列表", on: a.optUninstall},
			{id: "iCancel", r: rect{432, 506, 128, 42}, kind: bkSecondary, label: "取消"},
			{id: "iInstall", r: rect{572, 506, 160, 42}, kind: bkPrimary, label: "立即安装"},
		}
	case stInstalled:
		return []btn{
			{id: "openDir", r: rect{432, 506, 128, 42}, kind: bkSecondary, label: "打开目录"},
			{id: "close", r: rect{572, 506, 160, 42}, kind: bkPrimary, label: "完成"},
		}
	}
	return nil
}

// ---------- 字体 ----------

func (a *App) font(size, weight int32) uintptr {
	if a.face == "" {
		a.face = detectUIFace()
	}
	k := fkey{size, weight}
	if f, ok := a.fonts[k]; ok {
		return f
	}
	face := mustUTF16(a.face)
	f, _, _ := pCreateFontW.Call(
		uintptr(-size), 0, 0, 0, uintptr(weight),
		0, 0, 0, // italic, underline, strikeout
		1,       // DEFAULT_CHARSET
		0, 0, 5, // OUT_DEFAULT_PRECIS, CLIP_DEFAULT_PRECIS, CLEARTYPE_QUALITY
		0, uintptr(unsafe.Pointer(face)))
	a.fonts[k] = f
	return f
}

func detectUIFace() string {
	cands := []string{"Microsoft YaHei UI", "Microsoft YaHei", "微软雅黑", "SimHei", "黑体", "SimSun", "宋体"}
	for _, c := range cands {
		if fontFamilyExists(c) {
			return c
		}
	}
	return "Segoe UI"
}

var enumFontFound int32

func enumFontCb(lf *logFontW, tm uintptr, typ uint32, lparam uintptr) uintptr {
	enumFontFound++
	return 0
}

var enumFontCallback = windows.NewCallback(enumFontCb)

func fontFamilyExists(face string) bool {
	enumFontFound = 0
	hdc, _, _ := pGetDC.Call(0)
	if hdc == 0 {
		return false
	}
	defer pReleaseDC.Call(0, hdc)
	lf := logFontW{}
	lf.charset = 1
	copy(lf.faceName[:31], windows.StringToUTF16(face))
	pEnumFontFamiliesExW.Call(hdc, uintptr(unsafe.Pointer(&lf)), enumFontCallback, 0, 0)
	return enumFontFound > 0
}

// ---------- 报告 ----------

func buildReport(sv StatView, rejects []string) string {
	var b strings.Builder
	status := "完成"
	if sv.Canceled {
		status = "已中止"
	} else if sv.Failed > 0 || len(rejects) > 0 {
		status = "部分完成"
	}
	items := sv.Files + sv.Dirs
	sec := sv.Elapsed.Seconds()
	rate := int64(0)
	if sec > 0 {
		rate = int64(float64(items) / sec)
	}
	fmt.Fprintf(&b, "瞬灭删除 · 删除报告\n")
	fmt.Fprintf(&b, "时间: %s\n", time.Now().Format("2006-01-02 15:04:05"))
	fmt.Fprintf(&b, "状态: %s\n", status)
	fmt.Fprintf(&b, "目标: %d 个（剩余 %d 个）\n", sv.Targets, sv.TargetsLeft)
	fmt.Fprintf(&b, "已删除: 文件 %s 个，文件夹 %s 个，共 %s 项\n", fmtCount(sv.Files), fmtCount(sv.Dirs), fmtCount(items))
	fmt.Fprintf(&b, "释放空间: %s\n", fmtBytes(sv.Bytes))
	fmt.Fprintf(&b, "用时: %s（平均 %s 项/秒）\n", fmtDur(sv.Elapsed), fmtCount(rate))
	if sv.Shredded > 0 {
		fmt.Fprintf(&b, "粉碎覆写: %s 个文件（共 %s，%s）\n", fmtCount(sv.Shredded), fmtBytes(sv.ShredBytes), shredShort(sv.Super))
	}
	if sv.Killed > 0 {
		fmt.Fprintf(&b, "结束占用进程: %s 个\n", fmtCount(sv.Killed))
	}
	if sv.Reboot > 0 {
		fmt.Fprintf(&b, "安排重启后删除: %s 项\n", fmtCount(sv.Reboot))
	}
	fmt.Fprintf(&b, "失败: %s 项\n", fmtCount(sv.Failed))
	if len(sv.Fails) > 0 {
		b.WriteString("失败明细:\n")
		for _, f := range sv.Fails {
			fmt.Fprintf(&b, "  - %s\n      %s\n", f.Path, f.Reason)
		}
	}
	if len(rejects) > 0 {
		fmt.Fprintf(&b, "已跳过（受保护/无效）: %d 个\n", len(rejects))
		for _, r := range rejects {
			fmt.Fprintf(&b, "  - %s\n", strings.ReplaceAll(r, "\n", " "))
		}
	}
	return b.String()
}

// setClipboardText 把文本写入剪贴板。
func setClipboardText(hwnd uintptr, text string) bool {
	if r, _, _ := pOpenClipboard.Call(hwnd); r == 0 {
		return false
	}
	defer pCloseClipboard.Call()
	pEmptyClipboard.Call()
	u, _ := windows.UTF16FromString(text)
	size := uintptr(len(u) * 2)
	procGlobalAlloc := kernel32.NewProc("GlobalAlloc")
	procGlobalLock := kernel32.NewProc("GlobalLock")
	procGlobalUnlock := kernel32.NewProc("GlobalUnlock")
	hmem, _, _ := procGlobalAlloc.Call(0x0002 /*GMEM_MOVEABLE*/, size)
	if hmem == 0 {
		return false
	}
	ptr, _, _ := procGlobalLock.Call(hmem)
	if ptr == 0 {
		return false
	}
	dst := unsafe.Slice((*byte)(unsafe.Pointer(ptr)), int(size))
	src := unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), int(size))
	copy(dst, src)
	procGlobalUnlock.Call(hmem)
	r, _, _ := pSetClipboardData.Call(13 /*CF_UNICODETEXT*/, hmem)
	return r != 0
}

var _ = syscall.Errno(0)