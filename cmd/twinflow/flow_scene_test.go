//go:build flow

package main

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReusedPanel(t *testing.T) {
	var panel scene
	for _, dpi := range []int{96, 144, 192, 120} {
		for _, v := range []panelState{
			{Connected: true, Trusted: true, Adapter: "Wi-Fi", Plan: previewGroups(), Clip: clipActive},
			{Connected: true, Name: "Studio", Adapter: "Wired", Plan: previewArrangement(), Clip: clipReceiving + 31, Dark: true},
			{Manual: true, Paused: true},
			{Scanning: true},
		} {
			fresh := layout(v, dpi)
			panel.layout(v, dpi)
			if !slices.Equal(panel.Pixels, fresh.Pixels) || !slices.Equal(panel.Words, fresh.Words) || !slices.Equal(panel.Buttons, fresh.Buttons) ||
				panel.clipWord != fresh.clipWord || panel.adapterWord != fresh.adapterWord {
				t.Fatal("stale panel data", dpi)
			}
			if panel.clipWord < 0 || panel.Words[panel.clipWord].Text != v.Clip.message() ||
				(v.Connected && (panel.adapterWord < 0 || panel.Words[panel.adapterWord].Text != "本机网卡   "+v.Adapter)) || (!v.Connected && panel.adapterWord != -1) {
				t.Fatal("wrong dynamic label", dpi)
			}
		}
	}
}

func TestPanel(t *testing.T) {
	views := map[string]panelState{
		"lock-input": {PhysicalOnly: true, LockInput: true, PeerLocked: true, Adapter: "有线 · 以太网 · 对方已锁屏", Plan: previewGroups(), Side: leftEdge, Peer: macOS, Name: "Studio", Connected: true, Trusted: true, Clip: clipLocked},
		"game":       {PhysicalOnly: true, GameMode: true, Crossing: pausedGame, Adapter: "Wi-Fi", Plan: previewGroups(), Side: rightEdge, Peer: macOS, Name: "Studio", Connected: true, Trusted: true, Clip: clipActive},
		"locked":     {PhysicalOnly: true, AllowWake: true, PeerLocked: true, Adapter: "有线 · 以太网 · 对方已锁屏", Plan: previewGroups(), Side: rightEdge, Peer: macOS, Name: "Studio", Connected: true, Trusted: true, Clip: clipLocked},
		"groups":     {PhysicalOnly: true, Adapter: "有线 · 以太网", Plan: previewGroups(), Side: rightEdge, Peer: macOS, Name: "Studio", Connected: true, Trusted: true, Clip: clipActive},
		"nearby":     {Name: "MacBook Pro", MyIP: "192.168.1.21", IP: "192.168.1.26", Count: 1},
		"pair":       {Name: "MacBook Pro", Pin: "87251694", Waiting: true, Status: "数字一致再确认。确认后，两台电脑可以互相控制键盘和鼠标。"},
		"dark":       {PhysicalOnly: true, Adapter: "有线 · 以太网", Dark: true, Side: leftEdge, Plan: previewArrangement().reverse(), Peer: macOS, Name: "Studio", IP: "192.168.1.26", Connected: true, Trusted: true, Clip: clipActive, Status: "向左移出相邻边缘可控制对方，移回或按 F12 返回。"},
		"size":       {Plan: previewArrangement().reverse(), Side: leftEdge, Calibrating: true, Peer: macOS, Name: "Studio", Connected: true, Trusted: true, Clip: clipActive},
		"manual":     {Manual: true, Paused: true, Status: "请输入对方电脑显示的局域网 IPv4。"},
		"search":     {Scanning: true},
	}
	for name, v := range views {
		for _, dpi := range []int{96, 120, 144, 192} {
			c := layout(v, dpi)
			ids := map[int]bool{}
			for _, a := range c.Buttons {
				if ids[a.ID] || a.X < 0 || a.Y < 0 || a.X+a.W > panelWidth || a.Y+a.H > panelHeight {
					t.Fatal(name, dpi, a)
				}
				ids[a.ID] = true
				for _, other := range c.Buttons {
					if a.ID != other.ID && a.X < other.X+other.W && a.X+a.W > other.X && a.Y < other.Y+other.H && a.Y+a.H > other.Y {
						t.Fatal("overlap", name, a, other)
					}
				}
				child := button(v, a, dpi, false, false, false)
				x, y := (a.X*dpi+48)/96, (a.Y*dpi+48)/96
				for j := 0; j < child.H; j++ {
					copy(c.Pixels[(y+j)*c.W+x:], child.Pixels[j*child.W:(j+1)*child.W])
				}
				for _, word := range child.Words {
					word.X += a.X
					word.Y += a.Y
					c.Words = append(c.Words, word)
				}
			}
			if !ids[primaryID] || !ids[clipID] || !ids[nicID] || !ids[wakeID] || !ids[gameID] || !ids[gameListID] || ids[forgetID] != v.Trusted {
				t.Fatal(name, "missing control")
			}
			if root := os.Getenv("TWINFLOW_PREVIEW_DIR"); root != "" && dpi == 192 {
				bg := image.NewRGBA(image.Rect(0, 0, c.W, c.H))
				for i, col := range c.Pixels {
					bg.SetRGBA(i%c.W, i/c.W, color.RGBA{byte(col >> 16), byte(col >> 8), byte(col), 255})
				}
				file, e := os.Create(filepath.Join(root, name+".png"))
				if e != nil {
					t.Fatal(e)
				}
				if e = png.Encode(file, bg); e != nil {
					t.Fatal(e)
				}
				file.Close()
				raw, _ := json.Marshal(c.Words)
				if e = os.WriteFile(filepath.Join(root, name+".json"), raw, 0600); e != nil {
					t.Fatal(e)
				}
			}
		}
	}
}

func TestSmallDisplay(t *testing.T) {
	for _, v := range [][3]int{{192, 1920, 936}, {144, 1366, 670}, {120, 1024, 660}, {96, 800, 517}} {
		d := fitDPI(v[0], v[1], v[2])
		if d > v[0] || panelWidth*d/96 > v[1] || panelHeight*d/96 > v[2] {
			t.Fatal(v, d)
		}
	}
}
