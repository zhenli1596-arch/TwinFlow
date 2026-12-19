//go:build flow

package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"twinhi.d/local/internal/monitor"
)

type panelSize = monitor.Size

func (m display) detectScreens() display { return m.withScreens(monitor.Active()) }

func panelPacket(p panelSize) frame {
	f := frame{panelInfo}
	le.PutUint16(f[1:], uint16(p.Width))
	le.PutUint16(f[3:], uint16(p.Height))
	return f
}

// A zero diagonal follows the monitor. A nonzero diagonal is in tenths of an
// inch and uses the desktop aspect ratio even if the reported size is wrong.
type calibration struct{ Local, Peer int }

func validDiagonal(v int) bool    { return v == 0 || v >= 40 && v <= 2000 }
func (c calibration) valid() bool { return validDiagonal(c.Local) && validDiagonal(c.Peer) }

func diagonalText(v int) string {
	if v == 0 {
		return ""
	}
	return strconv.FormatFloat(float64(v)/10, 'f', -1, 64)
}

func parseDiagonal(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	s = strings.ReplaceAll(s, ",", ".")
	for _, r := range s {
		if r != '.' && (r < '0' || r > '9') {
			return 0, false
		}
	}
	_, fraction, _ := strings.Cut(s, ".")
	n, err := strconv.ParseFloat(s, 64)
	if err != nil || len(fraction) > 1 || n < 4 || n > 200 {
		return 0, false
	}
	return int(math.Round(n * 10)), true
}

func parseCalibration(local, peer string) (calibration, bool) {
	x, ok := parseDiagonal(local)
	y, otherOK := parseDiagonal(peer)
	return calibration{x, y}, ok && otherOK
}

func (m display) size(inches int) panelSize {
	if inches == 0 {
		return m.panel
	}
	m = m.single()
	k := 25.4 * float64(inches) / math.Hypot(float64(m.w), float64(m.h))
	return panelSize{Width: int(math.Round(float64(m.w) * k)), Height: int(math.Round(float64(m.h) * k))}
}

func (a arrangement) physicalSizes() (panelSize, panelSize, bool) {
	if !a.calibratable {
		return panelSize{}, panelSize{}, false
	}
	l, r := a.here.size(a.sizes.Local), a.there.size(a.sizes.Peer)
	return l, r, l.Valid() && r.Valid()
}

// Keep Shift compatible with previous bonds. One shared unit is 1/96 inch
// for measured screens. Never mix physical units on one side with desktop
// units on the other, even when only one monitor reports its size.
type extent struct{ w, h int }

func panelUnits(p panelSize) extent {
	return extent{(p.Width*96 + 127) / 254, (p.Height*96 + 127) / 254}
}
func (m display) logicalSize() extent { return extent{m.logical(m.w), m.logical(m.h)} }
func (a arrangement) dimensions() (extent, extent) {
	if l, r, ok := a.physicalSizes(); ok {
		return a.here.scaledExtent(panelUnits(l)), a.there.scaledExtent(panelUnits(r))
	}
	return a.here.logicalSize(), a.there.logicalSize()
}

func (a arrangement) sizeCaption() string {
	if a.grouped() {
		return fmt.Sprintf("本机 %d 屏   ·   对方 %d 屏", len(a.here.monitors()), len(a.there.monitors()))
	}
	l, r, ok := a.physicalSizes()
	if !ok {
		return "尺寸不全，暂按桌面比例排列"
	}
	return fmt.Sprintf("本机 %s″   ·   对方 %s″", diagonalText(l.Inches10()), diagonalText(r.Inches10()))
}
