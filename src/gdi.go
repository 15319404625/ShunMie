package main

// Win32 / GDI 绑定与绘图基础：纯 syscall，不依赖 cgo / 运行库，WinPE / WinRE 也能跑。

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	shell32  = windows.NewLazySystemDLL("shell32.dll")
	comdlg32 = windows.NewLazySystemDLL("comdlg32.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	msimg32  = windows.NewLazySystemDLL("msimg32.dll")
	dwmapiDLL = windows.NewLazySystemDLL("dwmapi.dll")
)

var (
	pRegisterClassExW           = user32.NewProc("RegisterClassExW")
	pCreateWindowExW            = user32.NewProc("CreateWindowExW")
	pDefWindowProcW             = user32.NewProc("DefWindowProcW")
	pShowWindow                 = user32.NewProc("ShowWindow")
	pUpdateWindow               = user32.NewProc("UpdateWindow")
	pGetMessageW                = user32.NewProc("GetMessageW")
	pTranslateMessage           = user32.NewProc("TranslateMessage")
	pDispatchMessageW           = user32.NewProc("DispatchMessageW")
	pPostQuitMessage            = user32.NewProc("PostQuitMessage")
	pDestroyWindow              = user32.NewProc("DestroyWindow")
	pLoadCursorW                = user32.NewProc("LoadCursorW")
	pLoadIconW                  = user32.NewProc("LoadIconW")
	pSetCursor                  = user32.NewProc("SetCursor")
	pSetTimer                   = user32.NewProc("SetTimer")
	pKillTimer                  = user32.NewProc("KillTimer")
	pInvalidateRect             = user32.NewProc("InvalidateRect")
	pBeginPaint                 = user32.NewProc("BeginPaint")
	pEndPaint                   = user32.NewProc("EndPaint")
	pGetClientRect              = user32.NewProc("GetClientRect")
	pGetWindowRect              = user32.NewProc("GetWindowRect")
	pMoveWindow                 = user32.NewProc("MoveWindow")
	pSetWindowPos               = user32.NewProc("SetWindowPos")
	pAdjustWindowRectEx         = user32.NewProc("AdjustWindowRectEx")
	pAdjustWindowRectExForDpi   = user32.NewProc("AdjustWindowRectExForDpi")
	pMessageBoxW                = user32.NewProc("MessageBoxW")
	pGetCursorPos               = user32.NewProc("GetCursorPos")
	pScreenToClient             = user32.NewProc("ScreenToClient")
	pSetCapture                 = user32.NewProc("SetCapture")
	pReleaseCapture             = user32.NewProc("ReleaseCapture")
	pDragAcceptFiles            = shell32.NewProc("DragAcceptFiles")
	pDragQueryFileW             = shell32.NewProc("DragQueryFileW")
	pDragFinish                 = shell32.NewProc("DragFinish")
	pChangeWindowMessageFilterEx = user32.NewProc("ChangeWindowMessageFilterEx")
	pTrackMouseEvent            = user32.NewProc("TrackMouseEvent")
	pGetDpiForWindow            = user32.NewProc("GetDpiForWindow")
	pSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	pSystemParametersInfoW      = user32.NewProc("SystemParametersInfoW")
	pEnumFontFamiliesExW        = gdi32.NewProc("EnumFontFamiliesExW")
	pSendMessageW               = user32.NewProc("SendMessageW")
	pSetWindowTextW             = user32.NewProc("SetWindowTextW")
	pIsWindowVisible            = user32.NewProc("IsWindowVisible")
	pSetForegroundWindow        = user32.NewProc("SetForegroundWindow")
	pLoadImageW                 = user32.NewProc("LoadImageW")
	pGetSystemMetrics           = user32.NewProc("GetSystemMetrics")
	pMonitorFromWindow          = user32.NewProc("MonitorFromWindow")
	pGetMonitorInfoW            = user32.NewProc("GetMonitorInfoW")
	pOpenClipboard              = user32.NewProc("OpenClipboard")
	pEmptyClipboard             = user32.NewProc("EmptyClipboard")
	pSetClipboardData           = user32.NewProc("SetClipboardData")
	pCloseClipboard             = user32.NewProc("CloseClipboard")
	pGetDC                      = user32.NewProc("GetDC")
	pReleaseDC                  = user32.NewProc("ReleaseDC")
	pGetModuleHandleW           = kernel32.NewProc("GetModuleHandleW")

	pCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	pCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	pSelectObject           = gdi32.NewProc("SelectObject")
	pDeleteObject           = gdi32.NewProc("DeleteObject")
	pDeleteDC               = gdi32.NewProc("DeleteDC")
	pBitBlt                 = gdi32.NewProc("BitBlt")
	pSetBkMode              = gdi32.NewProc("SetBkMode")
	pSetTextColor           = gdi32.NewProc("SetTextColor")
	pCreateFontW            = gdi32.NewProc("CreateFontW")
	pCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	pCreatePen              = gdi32.NewProc("CreatePen")
	pGetStockObject         = gdi32.NewProc("GetStockObject")
	pRoundRect              = gdi32.NewProc("RoundRect")
	pRectangle              = gdi32.NewProc("Rectangle")
	pEllipse                = gdi32.NewProc("Ellipse")
	pPolygon                = gdi32.NewProc("Polygon")
	pPolyline               = gdi32.NewProc("Polyline")
	pMoveToEx               = gdi32.NewProc("MoveToEx")
	pLineTo                 = gdi32.NewProc("LineTo")
	pDrawTextW              = user32.NewProc("DrawTextW")
	pGetTextExtentPoint32W  = gdi32.NewProc("GetTextExtentPoint32W")
	pSetMapMode             = gdi32.NewProc("SetMapMode")
	pSetWindowExtEx         = gdi32.NewProc("SetWindowExtEx")
	pSetViewportExtEx       = gdi32.NewProc("SetViewportExtEx")
	pSaveDC                 = gdi32.NewProc("SaveDC")
	pRestoreDC              = gdi32.NewProc("RestoreDC")
	pCreateRoundRectRgn     = gdi32.NewProc("CreateRoundRectRgn")
	pSelectClipRgn          = gdi32.NewProc("SelectClipRgn")
	pSetTextAlign           = gdi32.NewProc("SetTextAlign")
	pCreatePenIndirect      = gdi32.NewProc("CreatePenIndirect")
	pCreateBrushIndirect    = gdi32.NewProc("CreateBrushIndirect")

	pGradientFill     = msimg32.NewProc("GradientFill")
	pDwmSetWindowAttribute = dwmapiDLL.NewProc("DwmSetWindowAttribute")

	pShellExecuteW         = shell32.NewProc("ShellExecuteW")
	pSHBrowseForFolderW    = shell32.NewProc("SHBrowseForFolderW")
	pSHGetPathFromIDListW  = shell32.NewProc("SHGetPathFromIDListW")
	pSHChangeNotify        = shell32.NewProc("SHChangeNotify")
	pCoTaskMemFree         = ole32.NewProc("CoTaskMemFree")
	pCoInitializeEx        = ole32.NewProc("CoInitializeEx")
	pCoCreateInstance      = ole32.NewProc("CoCreateInstance")
	pGetOpenFileNameW      = comdlg32.NewProc("GetOpenFileNameW")
	pCommDlgExtendedError  = comdlg32.NewProc("CommDlgExtendedError")
)

// ---- 基础结构 ----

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

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      winPoint
	private uint32
}

type winPoint struct{ x, y int32 }

type winRect struct{ left, top, right, bottom int32 }

func (r winRect) width() int32  { return r.right - r.left }
func (r winRect) height() int32 { return r.bottom - r.top }

type paintStruct struct {
	hdc         uintptr
	fErase      int32
	rcPaint     winRect
	fRestore    int32
	fIncUpdate  int32
	rgbReserved [32]byte
}

type sizeStruct struct{ cx, cy int32 }

type triVertex struct {
	x, y       uint32
	red, green uint16
	blue, alpha uint16
}

type gradRect struct{ upperLeft, lowerRight uint32 }

type logFontW struct {
	height         int32
	width          int32
	escapement     int32
	orientation    int32
	weight         int32
	italic         byte
	underline      byte
	strikeOut      byte
	charset        byte
	outPrecision   byte
	clipPrecision  byte
	quality        byte
	pitchAndFamily byte
	faceName       [32]uint16
}

type trackMouseEvent struct {
	cbSize    uint32
	dwFlags   uint32
	hwndTrack uintptr
	dwHover   uint32
}

type browseInfoW struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

const (
	wmDestroy  = 0x0002
	wmSize     = 0x0005
	wmPaint    = 0x000F
	wmClose    = 0x0010
	wmEraseBkgnd = 0x0014
	wmSetCursor = 0x0020
	wmTimer    = 0x0113
	wmMouseMove = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmDropFiles    = 0x0233
	wmMouseLeave   = 0x02A3
	wmDpiChanged   = 0x02E0
	wmCaptureChanged = 0x0215

	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000

	wsExAppWindow  = 0x00040000
	wsExAcceptFiles = 0x00000010
	wsExWindowEdge = 0x00000100

	swShowNormal = 1

	mbOK          = 0x0
	mbYesNo       = 0x4
	mbIconWarning = 0x30
	mbIconQuestion = 0x20
	mbIconError   = 0x10
	mbIconInfo    = 0x40
	mbDefButton2  = 0x100
	idYes         = 6
	idNo          = 7

	msgfltAllow = 1
	tmeLeave    = 2

	idcArrow = 32512
	idcHand  = 32649

	spiGetWorkArea = 0x0030

	transparentBk = 1
	psSolid       = 0
)

func rgb(r, g, b byte) uint32 {
	return uint32(r) | uint32(g)<<8 | uint32(b)<<16
}

func blend(c1, c2 uint32, t float64) uint32 {
	r1, g1, b1 := float64(c1&0xff), float64((c1>>8)&0xff), float64((c1>>16)&0xff)
	r2, g2, b2 := float64(c2&0xff), float64((c2>>8)&0xff), float64((c2>>16)&0xff)
	r := byte(r1 + (r2-r1)*t + 0.5)
	g := byte(g1 + (g2-g1)*t + 0.5)
	b := byte(b1 + (b2-b1)*t + 0.5)
	return rgb(r, g, b)
}

func utf16Ptr(s string) (*uint16, error) { return windows.UTF16PtrFromString(s) }

func mustUTF16(s string) *uint16 {
	p, _ := windows.UTF16PtrFromString(s)
	return p
}

func loWord(v uintptr) uint16 { return uint16(v & 0xffff) }
func hiWord(v uintptr) uint16 { return uint16((v >> 16) & 0xffff) }

func signedLoWord(v uintptr) int32  { return int32(int16(v & 0xffff)) }
func signedHiWord(v uintptr) int32  { return int32(int16((v >> 16) & 0xffff)) }

// ---- 绘图封装 ----

type gfx struct {
	hdc     uintptr
	brushes map[uint32]uintptr
	pens    map[penKey]uintptr
	nullBrush uintptr
	nullPen   uintptr
}

type penKey struct {
	color uint32
	width int32
}

func newGfx(hdc uintptr) *gfx {
	g := &gfx{hdc: hdc, brushes: map[uint32]uintptr{}, pens: map[penKey]uintptr{}}
	g.nullBrush, _, _ = pGetStockObject.Call(5 /*HOLLOW_BRUSH*/)
	g.nullPen, _, _ = pGetStockObject.Call(8 /*NULL_PEN*/)
	pSetBkMode.Call(hdc, transparentBk)
	return g
}

func (g *gfx) free() {
	for _, b := range g.brushes {
		pDeleteObject.Call(b)
	}
	for _, p := range g.pens {
		pDeleteObject.Call(p)
	}
}

func (g *gfx) brush(c uint32) uintptr {
	if b, ok := g.brushes[c]; ok {
		return b
	}
	b, _, _ := pCreateSolidBrush.Call(uintptr(c))
	g.brushes[c] = b
	return b
}

func (g *gfx) pen(c uint32, w int32) uintptr {
	k := penKey{c, w}
	if p, ok := g.pens[k]; ok {
		return p
	}
	p, _, _ := pCreatePen.Call(psSolid, uintptr(w), uintptr(c))
	g.pens[k] = p
	return p
}

func (g *gfx) fill(x, y, w, h int32, color uint32) {
	if w <= 0 || h <= 0 {
		return
	}
	old, _, _ := pSelectObject.Call(g.hdc, g.brush(color))
	pRectangle.Call(g.hdc, uintptr(x), uintptr(y), uintptr(x+w), uintptr(y+h))
	pSelectObject.Call(g.hdc, old)
}

func (g *gfx) roundRect(x, y, w, h, r int32, fill uint32, stroke uint32, sw int32) {
	if w <= 0 || h <= 0 {
		return
	}
	var oldB, oldP uintptr
	if fill != 0xffffffff {
		oldB, _, _ = pSelectObject.Call(g.hdc, g.brush(fill))
	} else {
		oldB, _, _ = pSelectObject.Call(g.hdc, g.nullBrush)
	}
	if stroke != 0xffffffff && sw > 0 {
		oldP, _, _ = pSelectObject.Call(g.hdc, g.pen(stroke, sw))
	} else {
		oldP, _, _ = pSelectObject.Call(g.hdc, g.nullPen)
	}
	pRoundRect.Call(g.hdc, uintptr(x), uintptr(y), uintptr(x+w), uintptr(y+h), uintptr(r*2), uintptr(r*2))
	pSelectObject.Call(g.hdc, oldB)
	pSelectObject.Call(g.hdc, oldP)
}

func (g *gfx) circle(cx, cy, r int32, fill uint32, stroke uint32, sw int32) {
	var oldB, oldP uintptr
	if fill != 0xffffffff {
		oldB, _, _ = pSelectObject.Call(g.hdc, g.brush(fill))
	} else {
		oldB, _, _ = pSelectObject.Call(g.hdc, g.nullBrush)
	}
	if stroke != 0xffffffff && sw > 0 {
		oldP, _, _ = pSelectObject.Call(g.hdc, g.pen(stroke, sw))
	} else {
		oldP, _, _ = pSelectObject.Call(g.hdc, g.nullPen)
	}
	pEllipse.Call(g.hdc, uintptr(cx-r), uintptr(cy-r), uintptr(cx+r), uintptr(cy+r))
	pSelectObject.Call(g.hdc, oldB)
	pSelectObject.Call(g.hdc, oldP)
}

func (g *gfx) polygon(pts []winPoint, fill uint32) {
	if len(pts) < 3 {
		return
	}
	old, _, _ := pSelectObject.Call(g.hdc, g.brush(fill))
	poly := make([]winPoint, len(pts))
	copy(poly, pts)
	pPolygon.Call(g.hdc, uintptr(unsafe.Pointer(&poly[0])), uintptr(len(poly)))
	pSelectObject.Call(g.hdc, old)
}

func (g *gfx) line(x1, y1, x2, y2 int32, color uint32, w int32) {
	old, _, _ := pSelectObject.Call(g.hdc, g.pen(color, w))
	pMoveToEx.Call(g.hdc, uintptr(x1), uintptr(y1), 0)
	pLineTo.Call(g.hdc, uintptr(x2), uintptr(y2))
	pSelectObject.Call(g.hdc, old)
}

// polyline 折线（用于勾选 / 箭头等图标）
func (g *gfx) polyline(pts []winPoint, color uint32, w int32) {
	old, _, _ := pSelectObject.Call(g.hdc, g.pen(color, w))
	poly := make([]winPoint, len(pts))
	copy(poly, pts)
	pPolyline.Call(g.hdc, uintptr(unsafe.Pointer(&poly[0])), uintptr(len(poly)))
	pSelectObject.Call(g.hdc, old)
}

// gradFill 在矩形内做水平或垂直线性渐变。
func (g *gfx) gradFill(x, y, w, h int32, c1, c2 uint32, vertical bool) {
	if w <= 0 || h <= 0 {
		return
	}
	v := [2]triVertex{}
	set := func(t *triVertex, px, py int32, c uint32) {
		t.x = uint32(px)
		t.y = uint32(py)
		t.red = uint16((c & 0xff) * 257)
		t.green = uint16(((c >> 8) & 0xff) * 257)
		t.blue = uint16(((c >> 16) & 0xff) * 257)
		t.alpha = 0xffff
	}
	if vertical {
		set(&v[0], x, y, c1)
		set(&v[1], x+w, y+h, c2)
	} else {
		set(&v[0], x, y, c1)
		set(&v[1], x+w, y+h, c2)
	}
	gr := [1]gradRect{{0, 1}}
	mode := uintptr(1) // GRADIENT_FILL_RECT_V
	if !vertical {
		mode = 0 // GRADIENT_FILL_RECT_H
	}
	pGradientFill.Call(g.hdc, uintptr(unsafe.Pointer(&v[0])), 2, uintptr(unsafe.Pointer(&gr[0])), 1, mode)
}

// gradRoundRect 圆角矩形渐变填充（裁剪区域 + 渐变）。
func (g *gfx) gradRoundRect(x, y, w, h, r int32, c1, c2 uint32, vertical bool) {
	if w <= 0 || h <= 0 {
		return
	}
	rgn, _, _ := pCreateRoundRectRgn.Call(uintptr(x), uintptr(y), uintptr(x+w+1), uintptr(y+h+1), uintptr(r*2), uintptr(r*2))
	saved, _, _ := pSaveDC.Call(g.hdc)
	pSelectClipRgn.Call(g.hdc, rgn)
	g.gradFill(x, y, w, h, c1, c2, vertical)
	pRestoreDC.Call(g.hdc, saved)
	pDeleteObject.Call(rgn)
}

func (g *gfx) measure(s string, font uintptr) (int32, int32) {
	u := windows.StringToUTF16(s)
	old, _, _ := pSelectObject.Call(g.hdc, font)
	var sz sizeStruct
	pGetTextExtentPoint32W.Call(g.hdc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&sz)))
	pSelectObject.Call(g.hdc, old)
	return sz.cx, sz.cy
}

// text 在矩形 (x,y,w,h) 内绘制文本；flags 使用 DT_* 常量。
func (g *gfx) text(s string, font uintptr, color uint32, x, y, w, h int32, flags uint32) {
	if s == "" {
		return
	}
	u := windows.StringToUTF16(s)
	old, _, _ := pSelectObject.Call(g.hdc, font)
	pSetTextColor.Call(g.hdc, uintptr(color))
	rc := winRect{x, y, x + w, y + h}
	pDrawTextW.Call(g.hdc, uintptr(unsafe.Pointer(&u[0])), uintptr(len(u)-1), uintptr(unsafe.Pointer(&rc)), uintptr(flags))
	pSelectObject.Call(g.hdc, old)
}

const (
	dtLeft       = 0x00000000
	dtCenter     = 0x00000001
	dtRight      = 0x00000002
	dtVCenter    = 0x00000004
	dtWordBreak  = 0x00000010
	dtSingleLine = 0x00000020
	dtNoClip     = 0x00000100
	dtEndEllipsis = 0x00008000
	dtNoPrefix   = 0x00000800
)

// 常用组合
const (
	txtLeftMid   = dtLeft | dtVCenter | dtSingleLine | dtNoPrefix
	txtCenterMid = dtCenter | dtVCenter | dtSingleLine | dtNoPrefix
	txtRightMid  = dtRight | dtVCenter | dtSingleLine | dtNoPrefix
	txtLeftTop   = dtLeft | dtSingleLine | dtNoPrefix
)