//go:build flow

package main

import (
	"math"
	"testing"
)

func TestSettingsOverview(t *testing.T) {
	for _, a := range []arrangement{previewArrangement(), previewGroups()} {
		for _, side := range []edgeSide{leftEdge, rightEdge, topEdge, bottomEdge} {
			a.side = side
			for _, shift := range []int{-150, 0, 260} {
				a.shift = shift
				original, joins := a.diagram(tile{16, 14, 448, 200}).parts(a)
				thumb, lines := a.overview(332, 114).parts(a)
				if len(thumb) != len(original) || len(lines) != len(joins) || len(lines) == 0 {
					t.Fatal("missing display or seam", side, shift)
				}
				k := thumb[0].w / original[0].w
				dx, dy := thumb[0].x-k*original[0].x, thumb[0].y-k*original[0].y
				check := func(x, y, u, v float64) {
					t.Helper()
					if u < -1e-6 || v < -1e-6 || u > 332.000001 || v > 114.000001 ||
						math.Abs(u-(k*x+dx)) > 1e-6 || math.Abs(v-(k*y+dy)) > 1e-6 {
						t.Fatal("distorted overview", side, shift, u, v)
					}
				}
				for i, r := range thumb {
					q := original[i]
					check(q.x, q.y, r.x, r.y)
					check(q.x+q.w, q.y+q.h, r.x+r.w, r.y+r.h)
				}
				for i, l := range lines {
					q := joins[i]
					check(q.from.x, q.from.y, l.from.x, l.from.y)
					check(q.to.x, q.to.y, l.to.x, l.to.y)
				}
			}
		}
	}
}
