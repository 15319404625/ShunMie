package main

// 界面绘制：全部坐标基于 760×560 的逻辑画布，靠映射模式自动适配任意 DPI。

import (
	"fmt"
	"unsafe"
)

var (
	colBgTop      = rgb(11, 16, 29)
	colBgBot      = rgb(18, 26, 46)
	colCard       = rgb(24, 33, 55)
	colInset      = rgb(15, 21, 37)
	colBorder     = rgb(40, 53, 84)
	colBorderSoft = rgb(31, 42, 68)
	colText       = rgb(240, 244, 252)
	colSub        = rgb(150, 165, 192)
	colDim        = rgb(108, 122, 150)
	colAccent     = rgb(59, 130, 246)
	colAccent2    = rgb(34, 211, 238)
	colAccentText = rgb(147, 197, 253)
	colGreen      = rgb(52, 211, 153)
	colRed        = rgb(248, 113, 113)
	colAmber      = rgb(251, 191, 36)
	colWhite      = rgb(255, 255, 255)
	colNone       = uint32(0xffffffff)
)

func (a *App) paintWindow(targetHDC uintptr) {
	var rc winRect
	pGetClientRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc)))
	w, h := rc.width(), rc.height()
	if w <= 0 || h <= 0 {
		return
	}
	if a.memDC == 0 || a.memW != w || a.memH != h {
		a.dropBackBuffer()
		a.memDC, _, _ = pCreateCompatibleDC.Call(targetHDC)
		a.memBmp, _, _ = pCreateCompatibleBitmap.Call(targetHDC, uintptr(w), uintptr(h))
		a.memOldBmp, _, _ = pSelectObject.Call(a.memDC, a.memBmp)
		a.memW, a.memH = w, h
	}
	a.paint(a.memDC)
	pBitBlt.Call(targetHDC, 0, 0, uintptr(w), uintptr(h), a.memDC, 0, 0, 0x00CC0020)
}

func (a *App) paint(hdc uintptr) {
	g := newGfx(hdc)
	defer g.free()
	pSetMapMode.Call(hdc, 8) // MM_ANISOTROPIC
	pSetWindowExtEx.Call(hdc, logicalW, logicalH, 0)
	pSetViewportExtEx.Call(hdc, uintptr(a.memW), uintptr(a.memH), 0)
	a.g = g

	g.gradFill(0, 0, logicalW, logicalH, colBgTop, colBgBot, true)
	a.paintGlow()
	a.paintHeader()
	switch a.state {
	case stIdle:
		a.paintIdle()
	case stDeleting:
		a.paintDeleting()
	case stDone:
		a.paintDone()
	case stInstall:
		a.paintInstall()
	case stInstalled:
		a.paintInstalled()
	}
	a.paintFooter()
	a.paintButtons()
	a.g = nil
}

func (a *App) paintGlow() {
	g := a.g
	for i := 0; i < 16; i++ {
		r := int32(360 - i*19)
		t := 0.015 + float64(i)*0.0105
		g.circle(700, -30, r, blend(colBgTop, rgb(37, 99, 235), t), colNone, 0)
	}
}

var boltPts = [][2]float32{
	{0.585, 0.085}, {0.275, 0.570}, {0.470, 0.570}, {0.395, 0.925}, {0.740, 0.420}, {0.535, 0.420},
}

func (a *App) drawBolt(g *gfx, x, y, size int32) {
	pts := make([]winPoint, len(boltPts))
	for i, p := range boltPts {
		pts[i] = winPoint{x + int32(p[0]*float32(size)), y + int32(p[1]*float32(size))}
	}
	g.polygon(pts, colWhite)
}

func (a *App) paintHeader() {
	g := a.g
	g.gradRoundRect(28, 20, 42, 42, 11, rgb(59, 130, 246), rgb(16, 190, 226), false)
	a.drawBolt(g, 28, 20, 42)
	g.text("瞬灭", a.font(26, 700), colText, 82, 13, 200, 34, txtLeftMid)
	g.text("极速 · 强力 · 彻底的文件删除器", a.font(13, 400), colSub, 84, 46, 340, 18, txtLeftMid)

	admin := isElevated()
	label := "管理员"
	bg, bd, fg, dot := rgb(26, 44, 78), rgb(45, 74, 128), colAccentText, colAccent2
	if !admin {
		label = "标准权限"
		bg, bd, fg, dot = rgb(64, 48, 18), rgb(110, 82, 28), rgb(253, 224, 132), colAmber
	}
	f := a.font(12, 500)
	tw, _ := g.measure(label, f)
	bw := tw + 38
	bx := int32(732) - bw
	g.roundRect(bx, 27, bw, 26, 13, bg, bd, 1)
	g.circle(bx+15, 40, 3, dot, colNone, 0)
	g.text(label, f, fg, bx+24, 27, tw+4, 26, txtLeftMid)
	g.text("v"+appVersion, a.font(11, 400), rgb(84, 96, 122), 600, 56, 132, 18, txtRightMid)
	g.fill(0, 84, logicalW, 1, colBorderSoft)
	// 标题下方的品牌渐变短线
	g.gradRoundRect(28, 82, 64, 3, 1, colAccent, colAccent2, false)
}

func (a *App) paintFooter() {
	g := a.g
	g.fill(0, 494, logicalW, 1, colBorderSoft)
	hint := "瞬灭 · 史诗粉碎引擎 · 原生 NT 内核极速删除"
	color := colDim
	switch a.state {
	case stIdle:
		switch a.hover {
		case "tPower":
			hint, color = "强力模式：夺取所有权 · 结束占用进程 · 安排重启后删除", colSub
		case "tShred":
			hint, color = "快速粉碎：删除前用强随机数据覆写整个文件一遍（64KB→8MB 自适应块，不等落盘，速度优先）", colSub
		case "tSuper":
			hint, color = "史诗粉碎（默认开）：0x00→0xFF→随机→0x00→随机 五遍 + 写穿透直写落盘 + 随机改名 + 清除备用数据流；≥8MB 文件 8 路分片并行", colSub
		case "tVanish":
			hint, color = "立即隐藏：先把目标文件夹改名，瞬间从原位置消失；取消或失败时自动还原", colSub
		case "pickFiles":
			hint, color = "选择任意多个文件，一次合并处理", colSub
		case "pickFolder":
			hint, color = "选择要整个删除的文件夹", colSub
		case "openInstall":
			hint, color = "复制到 Program Files，添加右键菜单、开始菜单与卸载入口", colSub
		}
	case stDeleting:
		if a.view.Canceled {
			hint, color = "正在停止并释放资源… 长时间无响应可点「强制退出」", colAmber
		} else {
			hint = "正在全速删除… 可随时取消"
		}
	case stDone:
		hint = "删除结果可点「复制报告」保存 · 「再删一批」可继续拖入新目标"
	case stInstall:
		hint = "安装需要管理员权限 · 单文件原生程序，不依赖 .NET / 运行库"
	case stInstalled:
		hint = "现在可以在任意文件或文件夹上点右键 → 瞬灭删除"
	}
	g.text(hint, a.font(12, 400), color, 28, 496, 560, 48, txtLeftMid)
}

func (a *App) dashedRoundRect(x, y, w, h, r int32, color uint32) {
	saved, _, _ := pSaveDC.Call(a.g.hdc)
	pen, _, _ := pCreatePen.Call(1 /*PS_DASH*/, 1, uintptr(color))
	old, _, _ := pSelectObject.Call(a.g.hdc, pen)
	oldB, _, _ := pSelectObject.Call(a.g.hdc, a.g.nullBrush)
	pRoundRect.Call(a.g.hdc, uintptr(x), uintptr(y), uintptr(x+w), uintptr(y+h), uintptr(r*2), uintptr(r*2))
	pSelectObject.Call(a.g.hdc, oldB)
	pSelectObject.Call(a.g.hdc, old)
	pDeleteObject.Call(pen)
	pRestoreDC.Call(a.g.hdc, saved)
}

func (a *App) paintButtons() {
	g := a.g
	fBtn := a.font(15, 600)
	for _, b := range a.buttons() {
		hov := a.hover == b.id && !b.disabled
		press := a.pressed == b.id && hov
		dy := int32(0)
		if press {
			dy = 1
		}
		switch b.kind {
		case bkPrimary:
			c1, c2 := rgb(59, 130, 246), rgb(37, 99, 235)
			if hov {
				c1, c2 = rgb(96, 165, 250), rgb(59, 130, 246)
			}
			if press {
				c1, c2 = rgb(37, 99, 235), rgb(29, 78, 216)
			}
			g.gradRoundRect(b.r.x, b.r.y+dy, b.r.w, b.r.h, 12, c1, c2, false)
			g.text(b.label, fBtn, colWhite, b.r.x, b.r.y+dy, b.r.w, b.r.h, txtCenterMid)
		case bkSecondary:
			fill, bd, fg := rgb(27, 37, 62), rgb(52, 68, 105), rgb(223, 231, 246)
			if hov {
				fill, bd, fg = rgb(34, 46, 76), rgb(70, 92, 140), colWhite
			}
			if press {
				fill = rgb(24, 33, 55)
			}
			g.roundRect(b.r.x, b.r.y+dy, b.r.w, b.r.h, 12, fill, bd, 1)
			g.text(b.label, fBtn, fg, b.r.x, b.r.y+dy, b.r.w, b.r.h, txtCenterMid)
		case bkDangerOutline:
			fill, bd, fg := rgb(34, 25, 36), rgb(120, 52, 62), rgb(252, 165, 165)
			if hov {
				fill, bd, fg = rgb(56, 30, 38), rgb(220, 80, 90), rgb(254, 202, 202)
			}
			g.roundRect(b.r.x, b.r.y+dy, b.r.w, b.r.h, 12, fill, bd, 1)
			g.text(b.label, a.font(15, 600), fg, b.r.x, b.r.y+dy, b.r.w, b.r.h, txtCenterMid)
		case bkDangerSolid:
			fill := rgb(185, 28, 28)
			if hov {
				fill = rgb(220, 38, 38)
			}
			g.roundRect(b.r.x, b.r.y+dy, b.r.w, b.r.h, 12, fill, 0xffffffff, 0)
			g.text(b.label, fBtn, colWhite, b.r.x, b.r.y+dy, b.r.w, b.r.h, txtCenterMid)
		case bkLink:
			fg := colAccentText
			if hov {
				fg = rgb(191, 219, 254)
			}
			g.text(b.label, a.font(13, 500), fg, b.r.x, b.r.y, b.r.w, b.r.h, txtRightMid)
		case bkToggle:
			sw, sh := int32(40), int32(22)
			sx := b.r.x
			sy := b.r.y + (b.r.h-sh)/2
			if b.on {
				c1, c2 := rgb(59, 130, 246), rgb(34, 211, 238)
				if hov {
					c1, c2 = rgb(96, 165, 250), rgb(103, 232, 249)
				}
				g.gradRoundRect(sx, sy, sw, sh, 11, c1, c2, false)
				g.circle(sx+sw-11, sy+11, 8, colWhite, colNone, 0)
			} else {
				track := rgb(38, 50, 78)
				bd := rgb(56, 72, 108)
				knob := rgb(150, 164, 190)
				if hov {
					track, bd, knob = rgb(46, 60, 92), rgb(74, 94, 138), rgb(190, 202, 222)
				}
				g.roundRect(sx, sy, sw, sh, 11, track, bd, 1)
				g.circle(sx+11, sy+11, 8, knob, colNone, 0)
			}
			fg := colText
			if !b.on {
				fg = colSub
			}
			if hov {
				fg = colWhite
			}
			g.text(b.label, a.font(13, 500), fg, sx+sw+10, b.r.y, b.r.w-sw-10, b.r.h, txtLeftMid)
		}
	}
}

// ---------- 各状态页面 ----------

func (a *App) paintIdle() {
	g := a.g
	g.roundRect(28, 100, 704, 300, 18, colInset, colBorder, 1)
	a.dashedRoundRect(36, 108, 688, 284, 14, rgb(48, 66, 104))

	// 图标：落入托盘的箭头
	g.circle(380, 172, 34, rgb(22, 35, 66), rgb(40, 68, 122), 1)
	g.line(380, 153, 380, 177, colAccent2, 4)
	g.polygon([]winPoint{{392, 175}, {368, 175}, {380, 190}}, colAccent2)
	g.polyline([]winPoint{{351, 180}, {351, 196}, {409, 196}, {409, 180}}, rgb(96, 165, 250), 4)

	g.text("把文件或文件夹拖到这里", a.font(22, 700), colText, 28, 218, 704, 34, txtCenterMid)
	g.text("或右键任意项目 → 瞬灭删除 · 支持一次框选多个", a.font(13, 400), colSub, 28, 254, 704, 24, txtCenterMid)

	// 分隔小字
	g.text("拖入 → 确认「是」→ 立即史诗粉碎 · 随时可取消", a.font(11, 400), rgb(96, 110, 138), 28, 366, 704, 18, txtCenterMid)
}

func (a *App) paintDeleting() {
	g := a.g
	sv := a.view
	items := sv.Files + sv.Dirs
	sec := sv.Elapsed.Seconds()
	rate := int64(0)
	byteRate := 0.0
	if sec > 0 {
		rate = int64(float64(items) / sec)
		byteRate = float64(sv.Bytes) / sec
	}

	// 状态行
	fSt := a.font(14, 600)
	sx := int32(46)
	if sv.Canceled {
		g.circle(34, 112, 4, colAmber, colNone, 0)
		g.text("正在中止…", fSt, colAmber, 46, 100, 140, 24, txtLeftMid)
		w, _ := g.measure("正在中止…", fSt)
		sx = 46 + w + 10
	} else {
		g.circle(34, 112, 4, colAccent2, colNone, 0)
		g.text("正在删除", fSt, colAccent2, 46, 100, 140, 24, txtLeftMid)
		w, _ := g.measure("正在删除", fSt)
		sx = 46 + w + 10
	}
	threads := sv.Threads
	if threads <= 0 {
		threads = 1
	}
	sub := fmt.Sprintf("共 %d 个目标 · 剩余 %d 个 · %d 线程并行", sv.Targets, maxInt(0, sv.TargetsLeft), threads)
	g.text(sub, a.font(12, 400), colSub, sx, 100, 560-sx, 24, txtLeftMid)

	if len(a.names) > 0 {
		nm := a.names[0]
		if len(a.names) > 1 {
			nm = fmt.Sprintf("%s 等 %d 项", a.names[0], len(a.names))
		}
		g.text(shortPath(nm, 52), a.font(12, 400), colDim, 28, 122, 704, 20, txtLeftMid)
	}

	// 大数字
	g.text("已删除项目", a.font(12, 400), colSub, 30, 148, 300, 20, txtLeftMid)
	g.text(fmtCount(items), a.font(46, 700), colText, 28, 168, 390, 62, txtLeftMid)
	g.text("已释放空间", a.font(12, 400), colSub, 380, 148, 352, 20, txtRightMid)
	g.text(fmtBytes(sv.Bytes), a.font(46, 700), colText, 360, 168, 372, 62, txtRightMid)

	// 进度条
	pct := 0.0
	if sv.Done {
		pct = 1
	} else {
		d := float64(sv.DoneOps) + 1
		pct = d / (d + float64(sv.PendingOps) + 0.75)
		if pct > 0.985 {
			pct = 0.985
		}
		if pct < 0.015 {
			pct = 0.015
		}
	}
	bx, by, bw, bh := int32(28), int32(244), int32(704), int32(8)
	g.roundRect(bx, by, bw, bh, 4, rgb(27, 38, 64), colNone, 0)
	fw := int32(float64(bw) * pct)
	if fw < 10 {
		fw = 10
	}
	if fw > bw {
		fw = bw
	}
	fillCol := colAccent2
	if sv.Canceled {
		fillCol = colAmber
	}
	g.gradRoundRect(bx, by, fw, bh, 4, colAccent, fillCol, false)

	g.text(fmt.Sprintf("队列 %s 项", fmtCount(sv.PendingOps)), a.font(11, 400), colDim, 28, 258, 240, 18, txtLeftMid)
	g.text(fmt.Sprintf("%d%%", int(pct*100)), a.font(11, 400), colDim, 560, 258, 172, 18, txtRightMid)

	// 四张指标卡
	cardY := int32(288)
	type cardData struct{ caption, value, sub string }
	cards := []cardData{
		{"已删文件", fmtCount(sv.Files), "个"},
		{"已删文件夹", fmtCount(sv.Dirs), "个"},
		{"实时速度", fmtCount(rate), "项/秒 · " + fmtSpeedBytes(byteRate)},
		{"已用时间", fmtClock(sv.Elapsed), "平均 " + fmtCount(rate) + " 项/秒"},
	}
	for i, c := range cards {
		x := int32(28) + int32(i)*179
		g.roundRect(x, cardY, 167, 94, 14, colCard, colBorderSoft, 1)
		g.text(c.caption, a.font(12, 400), colSub, x+16, cardY+12, 140, 18, txtLeftMid)
		g.text(c.value, a.font(24, 700), colText, x+16, cardY+32, 142, 34, txtLeftMid)
		g.text(c.sub, a.font(11, 400), colDim, x+16, cardY+66, 144, 16, txtLeftMid)
	}

	// 汇总行
	sx = 28
	y0 := int32(396)
	fCap := a.font(13, 600)
	put := func(text string, color uint32) {
		g.text(text, fCap, color, sx, y0, 260, 22, txtLeftMid)
		w, _ := g.measure(text, fCap)
		sx += w + 22
	}
	if sv.Failed > 0 {
		put(fmt.Sprintf("失败 %s 项", fmtCount(sv.Failed)), colRed)
	}
	if sv.Reboot > 0 {
		put(fmt.Sprintf("重启后删除 %s 项", fmtCount(sv.Reboot)), colAmber)
	}
	if sv.Killed > 0 {
		put(fmt.Sprintf("已结束占用进程 %s 个", fmtCount(sv.Killed)), colAccentText)
	}
	if sv.Shredded > 0 {
		put(fmt.Sprintf("%s %s 个文件 · %s", shredShort(sv.Super), fmtCount(sv.Shredded), fmtBytes(sv.ShredBytes)), colSub)
	}
	if sx == 28 {
		msg := "一切顺利：目前没有删不掉的项"
		if sv.Canceled {
			msg = "删除已中止：未删除的内容保持原样"
		}
		g.text(msg, a.font(12, 400), colDim, 28, y0, 600, 22, txtLeftMid)
	}

	// 失败项预览（最多 3 行）
	if len(sv.Fails) > 0 {
		rows := len(sv.Fails)
		if rows > 3 {
			rows = 3
		}
		for i := 0; i < rows; i++ {
			f := sv.Fails[i]
			ry := int32(424) + int32(i)*24
			g.text(shortPath(f.Path, 58), a.font(12, 400), colSub, 28, ry, 440, 22, txtLeftMid)
			g.text(f.Reason, a.font(11, 400), rgb(196, 122, 130), 468, ry, 264, 22, txtRightMid)
		}
		if sv.Failed > 3 {
			g.text(fmt.Sprintf("…… 另有 %s 项失败，完成后可在报告里查看", fmtCount(sv.Failed-3)), a.font(11, 400), colDim, 28, 470, 600, 20, txtLeftMid)
		}
	}
}

func (a *App) paintDone() {
	g := a.g
	sv := a.result
	items := sv.Files + sv.Dirs
	sec := sv.Elapsed.Seconds()
	rate := int64(0)
	if sec > 0 {
		rate = int64(float64(items) / sec)
	}
	title := "删除完成"
	accent := colGreen
	iconKind := 0
	if sv.Canceled {
		title, accent, iconKind = "已中止", colSub, 2
	} else if sv.Failed > 0 || len(a.rejects) > 0 {
		title, accent, iconKind = "部分完成", colAmber, 1
	}
	g.circle(62, 130, 30, blend(colBgTop, accent, 0.16), accent, 2)
	switch iconKind {
	case 0:
		g.polyline([]winPoint{{49, 131}, {58, 141}, {76, 119}}, accent, 4)
	case 1:
		g.text("!", a.font(30, 700), accent, 34, 105, 56, 50, txtCenterMid)
	case 2:
		g.fill(50, 128, 24, 4, accent)
	}
	g.text(title, a.font(26, 700), colText, 106, 100, 400, 38, txtLeftMid)
	g.text(fmt.Sprintf("共 %d 个目标 · 用时 %s", sv.Targets, fmtDur(sv.Elapsed)), a.font(13, 400), colSub, 108, 138, 560, 22, txtLeftMid)

	// 汇总卡
	g.roundRect(28, 180, 704, 104, 16, colCard, colBorder, 1)
	g.text("已删除", a.font(12, 400), colSub, 52, 192, 200, 18, txtLeftMid)
	num := fmtCount(items)
	fBig := a.font(34, 700)
	g.text(num, fBig, colText, 50, 210, 360, 46, txtLeftMid)
	nw, _ := g.measure(num, fBig)
	g.text(" 项", a.font(14, 400), colSub, 52+nw+2, 228, 80, 24, txtLeftMid)
	g.text("释放空间", a.font(12, 400), colSub, 452, 192, 256, 18, txtRightMid)
	g.text(fmtBytes(sv.Bytes), fBig, colText, 420, 210, 288, 46, txtRightMid)

	detail := fmt.Sprintf("平均 %s 项/秒 · 文件 %s · 文件夹 %s", fmtCount(rate), fmtCount(sv.Files), fmtCount(sv.Dirs))
	g.text(detail, a.font(12, 400), colDim, 52, 258, 420, 18, txtLeftMid)
	right := fmt.Sprintf("失败 %s · 重启后删除 %s · 结束进程 %s · 粉碎 %s", fmtCount(sv.Failed), fmtCount(sv.Reboot), fmtCount(sv.Killed), fmtCount(sv.Shredded))
	g.text(right, a.font(12, 400), colDim, 300, 258, 408, 18, txtRightMid)

	// 失败 / 结果明细卡
	g.roundRect(28, 296, 704, 182, 16, rgb(15, 21, 37), colBorderSoft, 1)
	if len(sv.Fails) > 0 {
		g.circle(50, 320, 4, colRed, colNone, 0)
		g.text(fmt.Sprintf("未能删除的项目（%s 项）", fmtCount(sv.Failed)), a.font(13, 600), colText, 62, 308, 520, 24, txtLeftMid)
		rows := len(sv.Fails)
		maxRows := 4
		overflow := false
		if rows > maxRows {
			rows = maxRows - 1
			overflow = true
		}
		for i := 0; i < rows; i++ {
			f := sv.Fails[i]
			ry := int32(338) + int32(i)*30
			g.text(shortPath(f.Path, 56), a.font(12, 400), colText, 50, ry, 440, 26, txtLeftMid)
			g.text(f.Reason, a.font(11, 400), rgb(236, 148, 152), 490, ry, 222, 26, txtRightMid)
		}
		if overflow {
			ry := int32(338) + int32(rows)*30
			g.text(fmt.Sprintf("…… 另有 %s 项失败，点「复制报告」查看全部明细", fmtCount(sv.Failed-int64(rows))), a.font(11, 400), colDim, 50, ry, 600, 26, txtLeftMid)
		}
	} else if sv.Canceled {
		g.text("删除已中止，未删除的文件保持原样。", a.font(15, 500), colSub, 28, 340, 704, 30, txtCenterMid)
		g.text("需要继续清理时，点「再删一批」重新拖入目标。", a.font(12, 400), colDim, 28, 378, 704, 24, txtCenterMid)
	} else if len(a.rejects) > 0 {
		g.text("有效目标已全部删除，另有无效路径被跳过。", a.font(15, 500), colAmber, 28, 340, 704, 30, txtCenterMid)
		g.text("不存在的路径未执行删除，可在「复制报告」中查看列表。", a.font(12, 400), colDim, 28, 378, 704, 24, txtCenterMid)
	} else {
		g.circle(380, 352, 20, blend(rgb(15, 21, 37), colGreen, 0.18), colGreen, 1)
		g.polyline([]winPoint{{371, 353}, {377, 359}, {390, 344}}, colGreen, 3)
		g.text("所有目标已彻底删除", a.font(16, 600), colGreen, 28, 382, 704, 28, txtCenterMid)
		g.text("整棵目录树已连根清除，0 残留", a.font(12, 400), colDim, 28, 412, 704, 22, txtCenterMid)
	}
}

func (a *App) paintInstall() {
	g := a.g
	g.text("安装到系统", a.font(22, 700), colText, 28, 100, 400, 32, txtLeftMid)
	g.text("复制到本机并添加右键菜单「瞬灭删除」、开始菜单与卸载入口，卸载时全部清理。", a.font(13, 400), colSub, 28, 134, 704, 22, txtLeftMid)

	g.roundRect(28, 168, 704, 124, 16, colCard, colBorder, 1)
	g.text("安装位置", a.font(12, 400), colSub, 48, 180, 200, 20, txtLeftMid)
	g.roundRect(48, 206, 552, 40, 10, colInset, colBorder, 1)
	g.text(shortPath(a.installDir, 70), a.font(13, 400), colText, 62, 206, 524, 40, txtLeftMid|dtEndEllipsis)
	g.text("需要管理员权限 · 单文件原生程序，不依赖 .NET / 运行库，WinPE / WinRE 亦可使用。", a.font(12, 400), colDim, 48, 256, 660, 22, txtLeftMid)

	g.roundRect(28, 304, 704, 178, 16, colCard, colBorder, 1)
	g.text("安装选项", a.font(12, 400), colSub, 48, 312, 200, 18, txtLeftMid)
}

func (a *App) paintInstalled() {
	g := a.g
	g.circle(62, 130, 30, blend(colBgTop, colGreen, 0.16), colGreen, 2)
	g.polyline([]winPoint{{49, 131}, {58, 141}, {76, 119}}, colGreen, 4)
	g.text("安装完成", a.font(26, 700), colText, 106, 100, 400, 38, txtLeftMid)
	g.text("已安装到 "+shortPath(a.installDir, 52), a.font(13, 400), colSub, 108, 138, 600, 22, txtLeftMid)

	g.roundRect(28, 180, 704, 190, 16, colCard, colBorder, 1)
	rows := []string{
		"右键菜单：已添加（文件 / 文件夹）",
		"开始菜单快捷方式：已创建",
		"卸载入口：设置 → 应用 → 瞬灭删除",
	}
	for i, r := range rows {
		y := int32(200) + int32(i)*46
		g.circle(58, y+12, 10, blend(colCard, colGreen, 0.2), colGreen, 1)
		g.polyline([]winPoint{{53, y+12}, {57, y+16}, {64, y+8}}, colGreen, 2)
		g.text(r, a.font(14, 500), colText, 82, y, 620, 24, txtLeftMid)
	}
	g.text("现在可以在任意文件或文件夹上点右键 → 瞬灭删除；支持一次框选多个目标。", a.font(12, 400), colSub, 40, 392, 680, 22, txtLeftMid)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}