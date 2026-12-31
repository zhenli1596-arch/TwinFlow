//go:build flow

package main

// The window and the offline layout preview share this drawing model.
// All coordinates are DIPs. Windows draws text and input controls natively.
import (
	"fmt"
	"math"
)

const (
	panelWidth  = 600
	panelHeight = 666
	primaryID   = 101 + iota
	manualID
	scanID
	chooseID
	clipID
	forgetID
	leftID
	rightID
	topID
	bottomID
	sizeID
	autoSizeID
	cancelSizeID
	saveSizeID
	nicID
	wakeID
	gameID
	gameListID
)

// Leave a margin above the taskbar on compact, high-scaling displays.
func fitDPI(dpi, w, h int) int {
	return max(72, min(dpi, (w-12)*96/panelWidth, (h-12)*96/panelHeight))
}

type area struct{ X, Y, W, H int }
type caption struct {
	area
	Text         string
	Size, Weight int
	Color        uint32
	Center       bool
}
type action struct {
	area
	ID      int
	Title   string
	Enabled bool
}
type appearance struct {
	bg, card, edge, ink, sub, accent, button, buttonText, soft, hover, green, success, muted uint32
}

func colors(dark bool) appearance {
	if dark {
		return appearance{0x202027, 0x2d2d36, 0x41414a, 0xf8f8ff, 0xb9b9c9, 0xb9aeff, 0xb9aeff, 0x17132d, 0x403859, 0x383842, 0x65dabb, 0x193f38, 0x777787}
	}
	return appearance{0xf4f5fa, 0xffffff, 0xdfe1eb, 0x191b2b, 0x606377, 0x5944c7, 0x654fd2, 0xffffff, 0xeeeaff, 0xf4f3fb, 0x08795a, 0xe2f6ef, 0x989bab}
}

type panelState struct {
	Crossing                                                             pauseMode
	Adapter                                                              string
	PhysicalOnly                                                         bool
	AllowWake, PeerLocked, LockInput, LockDeclined                       bool
	GameMode                                                             bool
	Plan                                                                 arrangement
	Calibrating, InvalidSize                                             bool
	Side                                                                 edgeSide
	Peer                                                                 platform
	MyIP                                                                 string
	Receiving, Listener                                                  bool
	Clip                                                                 clipView
	Dark, Connected, Scanning, Waiting, Manual, Trusted, Paused, Blocked bool
	Name, IP, Pin, Status                                                string
	Count                                                                int
}
type scene struct {
	W, H                  int
	Ratio                 float64
	Pixels                []uint32
	Words                 []caption
	Buttons               []action
	adapterWord, clipWord int
}

func newScene(w, h, dpi int, base uint32) *scene {
	return new(scene).reset(w, h, dpi, base)
}

// Rendering runs on the same thread as input. Reuse the panel's backing
// storage when only its contents change (e.g. dragging a monitor).
func (c *scene) reset(w, h, dpi int, base uint32) *scene {
	w = (w*dpi + 48) / 96
	h = (h*dpi + 48) / 96
	c.W, c.H, c.Ratio = w, h, float64(dpi)/96
	c.adapterWord, c.clipWord = -1, -1
	c.Words, c.Buttons = c.Words[:0], c.Buttons[:0]
	if len(c.Pixels) != w*h {
		c.Pixels = make([]uint32, w*h)
	}
	for i := range c.Pixels {
		c.Pixels[i] = base
	}
	return c
}
func mix(a, b uint32, t float64) uint32 {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	var v uint32
	for i := 0; i <= 16; i += 8 {
		x, y := float64(a>>i&255), float64(b>>i&255)
		v |= uint32(x+(y-x)*t+.5) << i
	}
	return v
}
func (c *scene) box(x, y, w, h, r float64, color uint32) {
	c.surface(x, y, w, h, r, color, nil)
}
func (c *scene) surface(x, y, w, h, r float64, solid uint32, shade func(float64, float64) uint32) {
	s := c.Ratio
	x0, x1 := max(0, int(x*s)), min(c.W, int(math.Ceil((x+w)*s)))
	if x0 >= x1 {
		return
	}
	for j := max(0, int(y*s)); j < min(c.H, int(math.Ceil((y+h)*s))); j++ {
		v := (float64(j)+.5)/s - y
		dy := max(0, r-min(v, h-v))
		if shade == nil && dy == 0 {
			row := c.Pixels[j*c.W+x0 : j*c.W+x1]
			for i := range row {
				row[i] = solid
			}
			continue
		}
		for i := x0; i < x1; i++ {
			u := (float64(i)+.5)/s - x
			dx := max(0, r-min(u, w-u))
			alpha := 1.
			if dx > 0 && dy > 0 {
				alpha = .5 + (r-math.Sqrt(dx*dx+dy*dy))*s
			}
			k := i + j*c.W
			color := solid
			if shade != nil {
				color = shade(u/w, v/h)
			}
			c.Pixels[k] = mix(c.Pixels[k], color, alpha)
		}
	}
}
func (c *scene) line(x, y, xx, yy, width float64, color uint32) {
	dx, dy := xx-x, yy-y
	n := int(math.Hypot(dx, dy)*c.Ratio*1.6) + 1
	for i := 0; i <= n; i++ {
		t := float64(i) / float64(n)
		c.box(x+dx*t-width/2, y+dy*t-width/2, width, width, width/2, color)
	}
}
func (c *scene) text(x, y, w, h int, t string, size, weight int, col uint32, center bool) {
	c.Words = append(c.Words, caption{area{x, y, w, h}, t, size, weight, col, center})
}
func (c *scene) action(id, x, y, w, h int, title string, enabled bool) {
	c.Buttons = append(c.Buttons, action{area{x, y, w, h}, id, title, enabled})
}

var panelDiagram = tile{37, 84, 248, 137}
var sizeFields = [2]area{{339, 119, 82, 30}, {474, 119, 82, 30}}

func (c *scene) calibrationControls(v panelState, p appearance) {
	title := "校准尺寸（英寸）"
	if v.Plan.grouped() {
		title = "校准主屏（英寸）"
	}
	c.text(302, 82, 160, 26, title, 15, 600, p.ink, false)
	c.action(autoSizeID, 473, 82, 83, 26, "恢复自动", true)
	for i, r := range sizeFields {
		c.text(r.X-36, r.Y, 36, r.H, []string{"本机", "对方"}[i], 13, 500, p.ink, false)
		c.box(float64(r.X), float64(r.Y), float64(r.W), float64(r.H), 5, p.edge)
		c.box(float64(r.X+1), float64(r.Y+1), float64(r.W-2), float64(r.H-2), 4, p.card)
	}
	auto := func(m display) string {
		if !m.panel.Valid() {
			return "未知"
		}
		return diagonalText(m.panel.Inches10()) + "″"
	}
	note := "留空自动   ·   本机 " + auto(v.Plan.here) + "   对方 " + auto(v.Plan.there)
	if v.InvalidSize {
		note = "请输入 4 到 200 的数字，最多一位小数"
	}
	c.text(303, 154, 263, 22, note, 12, 400, p.sub, false)
	c.action(cancelSizeID, 380, 184, 80, 33, "取消", true)
	c.action(saveSizeID, 470, 184, 86, 33, "保存", !v.InvalidSize)
}

func layout(v panelState, dpi int) *scene {
	return new(scene).layout(v, dpi)
}
func (c *scene) layout(v panelState, dpi int) *scene {
	p := colors(v.Dark)
	c.reset(panelWidth, panelHeight, dpi, p.bg)
	c.text(26, 17, 245, 38, "跨屏键鼠", 26, 650, p.ink, false)
	c.text(288, 18, 123, 36, "仅用实体网卡", 14, 500, p.ink, true)
	c.action(nicID, 410, 18, 52, 36, "仅用实体网卡", !v.Receiving && !v.Calibrating && !v.Waiting && v.Pin == "")
	status := "未连接"
	fg, bg := p.sub, p.card
	switch {
	case v.Connected && v.Crossing == pausedGame:
		status = "游戏中"
		fg, bg = p.accent, p.soft
	case v.Connected && v.PeerLocked:
		status = "对方锁屏"
		fg, bg = p.accent, p.soft
	case v.Connected:
		status = "已连接"
		fg, bg = p.green, p.success
	case v.Pin != "":
		status = "待确认"
		fg, bg = p.accent, p.soft
	case v.Waiting:
		status = "连接中"
		fg, bg = p.accent, p.soft
	case v.Paused && v.Trusted:
		status = "已暂停"
	case v.Scanning:
		status = "搜索中"
		fg, bg = p.accent, p.soft
	}
	c.box(484, 23, 89, 27, 13.5, bg)
	c.box(499, 33, 7, 7, 3.5, fg)
	c.text(514, 23, 55, 27, status, 13, 500, fg, false)
	card := func(y, h float64) {
		c.box(24, y+1, 552, h, 10, mix(p.bg, p.edge, .36))
		c.box(24, y, 552, h, 10, p.edge)
		c.box(25, y+1, 550, h-2, 9, p.card)
	}
	card(70, 165)
	c.surface(25, 71, 550, 163, 9, 0, func(u, v float64) uint32 {
		return mix(p.card, p.soft, (1-v)*(.25+.65*math.Abs(u*2-1)))
	})
	plan := v.Plan
	editable := v.Connected && !v.PeerLocked && !v.Receiving && plan.ready()
	if !plan.ready() {
		screen := newDisplay(1920, 1080, 96, 1000, 0)
		plan = arrangement{screen, screen, alignment{side: v.Side}, false}
		if !plan.side.valid() {
			plan.side = leftEdge
		}
	}
	g := plan.diagram(panelDiagram)
	screenTile := func(r tile, peer bool, number int) {
		bg, fg, title := p.button, p.buttonText, "本机"
		if peer {
			bg, fg, title = p.soft, p.accent, "对方"
		}
		if plan.grouped() {
			title += fmt.Sprint(number)
			if r.w < 48 {
				title = fmt.Sprint(number)
			}
		}
		c.box(r.x, r.y, r.w, r.h, 5, p.edge)
		if r.w > 2 && r.h > 2 {
			c.box(r.x+1, r.y+1, r.w-2, r.h-2, 4, bg)
		}
		if r.w >= 18 && r.h >= 19 {
			c.text(int(r.x), int(r.y+r.h/2)-10, int(r.w), 20, title, 13, 600, fg, true)
		}
	}
	parts, lines := g.parts(plan)
	for _, r := range parts {
		screenTile(r.tile, r.peer, r.number)
	}
	if v.Plan.ready() {
		for _, l := range lines {
			c.line(l.from.x, l.from.y, l.to.x, l.to.y, 4, p.green)
		}
	}
	if v.Calibrating {
		c.calibrationControls(v, p)
	} else {
		c.text(302, 89, 144, 26, "排列屏幕", 16, 600, p.ink, false)
		if v.Plan.calibratable && v.Plan.ready() {
			c.action(sizeID, 472, 87, 85, 29, "校准尺寸", editable)
		}
		for idx, title := range []string{"左", "右", "上", "下"} {
			c.action(leftID+idx, 302+idx*65, 126, 57, 35, title, v.Connected && !v.PeerLocked && !v.Receiving)
		}
		hintLayout := "连接后可调整，两端同步保存"
		if editable {
			hintLayout = "拖动排列，绿线处可以穿屏"
			if v.Plan.calibratable {
				hintLayout = v.Plan.sizeCaption()
			}
		} else if v.PeerLocked {
			hintLayout = "对方解锁后可调整"
		} else if v.Receiving {
			hintLayout = "控制结束后可调整"
		} else if v.Connected {
			hintLayout = "两端更新到 0.8 后可拖动排列"
		}
		c.text(303, 168, 268, 21, hintLayout, 12, 400, p.sub, false)
		tip := "按钮设置对方相对本机的方向"
		if v.Plan.ready() {
			tip = "两端更新到 0.9 后可按实际尺寸排列"
			if v.Plan.calibratable {
				tip = "拖动排列，绿线处穿屏，点方向居中"
			}
		}
		if plan.grouped() {
			tip = "按系统排列整组拖动，绿线处穿屏"
		}
		if v.Connected && v.Crossing != crossingEnabled {
			tip = "暂停期间仍可调整排列"
		}
		if v.PeerLocked {
			tip = "解锁前，键鼠留在本机"
			if v.LockInput {
				tip = "Mac 允许锁屏控制，剪贴板已暂停"
			}
		}
		c.text(303, 189, 268, 21, tip, 12, 400, p.sub, false)
	}
	subhead := "附近的电脑"
	if v.Trusted {
		subhead = "已配对的电脑"
	}
	if v.Manual {
		subhead = "手动连接"
	}
	if v.Pin != "" {
		subhead = "请在两台电脑上核对数字"
	}
	if v.Connected && v.Adapter != "" {
		c.adapterWord = len(c.Words)
		c.text(184, 246, 390, 35, "本机网卡   "+v.Adapter, 13, 400, p.sub, false)
	}
	c.text(26, 246, 320, 35, subhead, 15, 600, p.ink, false)
	if !v.Connected && !v.Waiting && !v.Blocked {
		if !v.Manual && !v.Trusted {
			c.action(scanID, 390, 249, 82, 28, "重新搜索", !v.Scanning)
		}
		title := "手动输入 IP"
		if v.Manual {
			title = "返回搜索"
		}
		if !v.Listener {
			c.action(manualID, 477, 249, 97, 28, title, true)
		}
	}
	card(286, 80)
	if v.Pin != "" {
		c.text(44, 294, 244, 36, v.Pin[:4]+"  "+v.Pin[4:], 25, 600, p.accent, false)
		c.text(44, 329, 268, 23, v.Name, 13, 400, p.sub, false)
		c.action(manualID, 343, 308, 88, 36, "拒绝", true)
		c.action(primaryID, 441, 308, 114, 36, "数字一致", true)
	} else {
		if v.Manual {
			c.text(44, 308, 83, 36, "对方 IPv4", 14, 500, p.ink, false)
			c.box(126, 308, 287, 36, 5, p.edge)
			c.box(127, 309, 285, 34, 4, p.card)
			c.box(127, 342, 285, 2, 1, p.accent)
		} else {
			c.box(43, 306, 40, 40, 9, p.soft)
			c.box(52, 316, 22, 15, 3, p.accent)
			c.box(54, 318, 18, 11, 1, p.soft)
			c.box(62, 330, 2, 5, 0, p.accent)
			c.box(57, 334, 12, 2, 1, p.accent)
			name, addr := v.Name, v.IP
			if name == "" {
				name = "等待对方电脑"
				addr = "请在对方打开 TwinFlow 共享"
				if v.Scanning {
					name = "正在搜索附近的电脑…"
					addr = "请将两台电脑连接到同一局域网"
				}
			}
			c.text(97, 302, 280, 25, name, 16, 600, p.ink, false)
			c.text(97, 328, 300, 24, addr, 13, 400, p.sub, false)
			if v.Count > 1 && !v.Waiting && !v.Trusted {
				c.action(chooseID, 350, 309, 72, 34, fmt.Sprintf("%d 台  ▾", v.Count), true)
			}
		}
		primary := "配对"
		if v.Trusted {
			primary = "连接"
		}
		if v.Waiting {
			primary = "取消"
		}
		if v.Connected {
			primary = "断开连接"
		}
		c.action(primaryID, 441, 308, 114, 36, primary, !v.Blocked && (v.Manual || v.Waiting || v.Connected || v.IP != ""))
	}
	hint := v.Status
	if v.Connected && v.Crossing == pausedGame {
		hint = "游戏模式已生效。穿屏和唤醒已暂停，切出游戏后自动恢复。"
	} else if v.Connected && v.PeerLocked {
		hint = "向相接边缘继续推鼠标可点亮对方屏幕。解锁后恢复共享。"
		if v.LockInput && v.LockDeclined && v.Crossing == crossingEnabled {
			hint = "Mac 未接受控制。请确认屏幕已亮、允许键鼠控制，再从屏幕内推向边缘。"
		} else if v.LockInput && v.Crossing == crossingEnabled {
			hint = "向相接边缘继续推鼠标可控制 Mac 锁屏。按 F12 返回。"
		} else if v.LockInput {
			hint = "Mac 已锁屏。恢复穿屏后可控制锁屏界面。"
		} else if v.Crossing != crossingEnabled {
			hint = "对方已锁屏。恢复穿屏后可请求亮屏。"
		}
	} else if v.Connected && v.Crossing == pausedHere {
		hint = "本机已暂停穿屏，右键托盘图标可恢复。剪贴板不受影响。"
	} else if v.Connected && v.Crossing == pausedThere {
		hint = "对方已暂停穿屏，请在对方电脑恢复。剪贴板不受影响。"
	}
	if hint == "" {
		hint = "首次连接需在两端确认，之后打开应用即可自动重连。"
	}
	c.text(28, 370, 547, 30, hint, 13, 400, p.sub, false)
	card(410, 186)
	c.box(54, 431, 17, 20, 3, p.sub)
	c.box(56, 433, 13, 16, 2, p.card)
	c.box(58, 428, 9, 5, 2, p.sub)
	c.box(60, 438, 14, 16, 2, p.sub)
	c.box(62, 440, 10, 12, 1, p.card)
	c.text(96, 417, 300, 25, "双向剪贴板", 15, 550, p.ink, false)
	c.clipWord = len(c.Words)
	c.text(96, 441, 365, 22, v.Clip.message(), 12, 400, p.sub, false)
	choice := "关"
	if v.Clip == clipWaiting {
		choice = "…"
	}
	if v.Clip.checked() {
		choice = "开"
	}
	c.text(474, 427, 27, 28, choice, 13, 400, p.sub, true)
	c.action(clipID, 505, 423, 52, 36, "双向剪贴板", v.Connected && v.Clip.clickable())
	c.box(44, 472, 512, 1, 0, p.edge)
	c.box(50, 492, 26, 18, 3, p.sub)
	c.box(52, 494, 22, 14, 2, p.card)
	c.box(62, 509, 2, 5, 0, p.sub)
	c.box(56, 513, 14, 2, 1, p.sub)
	c.text(96, 479, 350, 25, "允许对方唤醒本机", 15, 550, p.ink, false)
	note := "锁屏后，对方推向相接边缘可点亮屏幕。电脑仍会正常睡眠。"
	if !v.Trusted {
		note = "配对后可允许对方在锁屏时点亮本机屏幕"
	}
	c.text(96, 503, 370, 22, note, 12, 400, p.sub, false)
	wake := "关"
	if v.AllowWake {
		wake = "开"
	}
	c.text(474, 489, 27, 28, wake, 13, 400, p.sub, true)
	c.action(wakeID, 505, 485, 52, 36, "允许对方唤醒本机", v.Trusted && !v.Blocked && v.Pin == "")
	c.box(44, 534, 512, 1, 0, p.edge)
	c.box(49, 556, 28, 18, 8, p.sub)
	c.box(51, 558, 24, 14, 6, p.card)
	c.box(54, 564, 8, 2, 1, p.sub)
	c.box(57, 561, 2, 8, 1, p.sub)
	c.box(66, 565, 3, 3, 1.5, p.sub)
	c.box(70, 561, 3, 3, 1.5, p.sub)
	c.text(96, 541, 246, 25, "游戏模式", 15, 550, p.ink, false)
	c.text(96, 565, 264, 22, "全屏游戏时暂停穿屏和唤醒，切出自动恢复", 12, 400, p.sub, false)
	c.action(gameListID, 363, 548, 99, 34, "指定游戏…", !v.Receiving && v.Pin == "")
	game := "关"
	if v.GameMode {
		game = "开"
	}
	c.text(474, 551, 27, 28, game, 13, 400, p.sub, true)
	c.action(gameID, 505, 547, 52, 36, "游戏模式", v.Pin == "")
	c.box(26, 616, 40, 24, 5, p.edge)
	c.box(27, 617, 38, 22, 4, p.card)
	c.text(26, 616, 40, 24, "F12", 12, 600, p.ink, true)
	c.text(75, 614, 135, 28, "立即返回本机", 13, 400, p.sub, false)
	c.text(211, 614, 170, 28, "关闭窗口后在托盘运行", 12, 400, p.sub, true)
	if v.Trusted || v.Blocked {
		c.action(forgetID, 470, 612, 106, 32, "取消配对", !v.Waiting)
	} else {
		c.text(385, 614, 188, 28, "本机  "+v.MyIP, 12, 400, p.sub, false)
	}
	return c
}
func button(v panelState, a action, dpi int, hot, down, focus bool) *scene {
	p := colors(v.Dark)
	base := p.card
	if a.Y < 280 || a.Y > 596 {
		base = p.bg
	}
	c := newScene(a.W, a.H, dpi, base)
	w, h := float64(a.W), float64(a.H)
	if a.ID == clipID || a.ID == nicID || a.ID == wakeID || a.ID == gameID {
		checked := v.Clip.checked()
		if a.ID == nicID {
			checked = v.PhysicalOnly
		} else if a.ID == wakeID {
			checked = v.AllowWake
		} else if a.ID == gameID {
			checked = v.GameMode
		}
		color := p.sub
		if checked {
			color = p.button
		}
		if !a.Enabled {
			color = p.muted
		}
		c.box(5, 7, 42, 22, 11, color)
		x := 31.
		if !checked {
			c.box(6.5, 8.5, 39, 19, 9.5, p.hover)
			x = 9
		}
		dot := p.buttonText
		if !checked {
			dot = color
		}
		if hot {
			x -= 1
			c.box(x, 11, 14, 14, 7, dot)
		} else {
			c.box(x, 12, 12, 12, 6, dot)
		}
	} else {
		col := p.accent
		bg := base
		if a.ID >= leftID && a.ID <= bottomID {
			dir := v.Side
			if !dir.valid() {
				dir = leftEdge
			}
			bg = p.hover
			if a.ID-leftID+1 == int(dir) {
				bg = p.soft
				col = p.accent
				if v.Connected {
					bg = p.button
					col = p.buttonText
				}
			} else if !a.Enabled {
				col = p.muted
			} else if hot || down {
				bg = p.edge
			}
		} else if a.ID == primaryID || a.ID == saveSizeID {
			bg = p.button
			col = p.buttonText
			if !a.Enabled {
				bg = p.edge
				col = p.sub
			} else if down {
				bg = mix(bg, p.ink, .22)
			} else if hot {
				bg = mix(bg, p.card, .12)
			}
		} else {
			if !a.Enabled {
				col = p.muted
			} else if down {
				bg = p.soft
			} else if hot {
				bg = mix(p.edge, base, .45)
			}
		}
		c.box(0, 0, w, h, 5, bg)
		size := 13
		if a.ID == primaryID || (a.ID >= leftID && a.ID <= bottomID) {
			size = 14
		}
		c.text(0, 0, a.W, a.H, a.Title, size, 500, col, true)
	}
	if focus {
		for _, y := range []float64{1, h - 2} {
			c.box(3, y, w-6, 1, 0, p.ink)
		}
		for _, x := range []float64{1, w - 2} {
			c.box(x, 3, 1, h-6, 0, p.ink)
		}
	}
	return c
}
