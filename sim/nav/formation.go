package nav

import (
	"math"

	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// FormationMember describes one unit's anchor position and footprint for formation slot computation.
type FormationMember struct {
	Anchor vec.Vec2
	Radius float64
}

// ComputeFormationOffsets calculates class-ordered rank/column formation offsets facing from
// the group's centroid toward dest (row 0 at front +fwd, trailing rows behind -fwd).
func ComputeFormationOffsets(members []FormationMember, dest vec.Vec2) []vec.Vec2 {
	n := len(members)
	out := make([]vec.Vec2, n)
	if n <= 1 {
		return out
	}

	var centroid vec.Vec2
	maxR := 1.5
	for _, m := range members {
		centroid = centroid.Add(m.Anchor)
		if m.Radius > maxR {
			maxR = m.Radius
		}
	}
	centroid = centroid.Scale(1.0 / float64(n))

	travel := dest.Sub(centroid)
	var fwd vec.Vec2
	if travel.LenSq() > 1e-4 {
		fwd = travel.Norm()
	} else {
		fwd = vec.V2(1, 0)
	}
	right := fwd.Perp()

	cols := int(math.Ceil(math.Sqrt(float64(n))))
	if cols < 1 {
		cols = 1
	}
	spacing := math.Max(4.8, maxR*2.35)
	rows := (n + cols - 1) / cols
	for i := 0; i < n; i++ {
		r := i / cols
		c := i % cols
		along := (float64(rows-1)*0.5 - float64(r)) * spacing
		across := (float64(c) - float64(cols-1)*0.5) * spacing
		out[i] = fwd.Scale(along).Add(right.Scale(across))
	}
	return out
}

// SnapFormationSlot snaps desired into the same connected passability component as start for class ci.
func SnapFormationSlot(grid *terrain.NavGrid, ci int, start, desired vec.Vec2) vec.Vec2 {
	if grid == nil {
		return desired
	}
	sx, sy, okS := grid.NearestPassable(ci, start, 16)
	if !okS {
		return desired
	}
	comp := grid.ComponentAt(ci, sx, sy)
	gx, gy, okG := grid.NearestInComponent(ci, desired, comp, 24)
	if !okG {
		return desired
	}
	return grid.CellCenter(gx, gy)
}

// OffsetGroupWaypoints applies lateral formation offset off to intermediate waypoints where passable,
// finishing at finalSlot and trimming any leading waypoints already behind unitPos.
func OffsetGroupWaypoints(grid *terrain.NavGrid, ci int, unitPos, finalSlot, off vec.Vec2, sharedWPs []vec.Vec2) []vec.Vec2 {
	wps := make([]vec.Vec2, 0, len(sharedWPs))
	for k, wp := range sharedWPs {
		if k == len(sharedWPs)-1 {
			wps = append(wps, finalSlot)
			continue
		}
		if grid != nil {
			shifted := wp.Add(off.Scale(0.85))
			cx, cy := grid.WorldToCell(shifted)
			if grid.Passable(ci, cx, cy) {
				wps = append(wps, shifted)
				continue
			}
			shiftedHalf := wp.Add(off.Scale(0.45))
			hcx, hcy := grid.WorldToCell(shiftedHalf)
			if grid.Passable(ci, hcx, hcy) {
				wps = append(wps, shiftedHalf)
				continue
			}
		}
		wps = append(wps, wp)
	}
	return TrimPassedLeadingWaypoints(unitPos, wps)
}

// TrimPassedLeadingWaypoints drops leading waypoints already behind pos relative to the next leg.
func TrimPassedLeadingWaypoints(pos vec.Vec2, wps []vec.Vec2) []vec.Vec2 {
	for len(wps) > 1 {
		seg := wps[1].Sub(wps[0])
		if seg.LenSq() < 1e-4 {
			wps = wps[1:]
			continue
		}
		if pos.Sub(wps[0]).Dot(seg) > 0 && pos.Dist(wps[0]) < 5.0 {
			wps = wps[1:]
			continue
		}
		break
	}
	return wps
}

// ShouldAcceptRepath implements bounded route-hysteresis so minor traffic/cost wobbles do not
// flip left/right routes while genuine shortcuts and blocked corridors still update promptly.
func ShouldAcceptRepath(grid *terrain.NavGrid, ci int, pos vec.Vec2, oldWPs, newWPs []vec.Vec2, forced bool) bool {
	if forced || len(oldWPs) == 0 || len(newWPs) == 0 {
		return true
	}
	if !HasPassableSegment(grid, ci, pos, oldWPs[0]) {
		return true
	}
	oldLen := PolylineLength(pos, oldWPs)
	newLen := PolylineLength(pos, newWPs)
	minSaving := vec.Clamp(oldLen*0.12, 8.0, 24.0)
	return newLen+minSaving < oldLen
}

// PolylineLength computes total Euclidean travel distance from start through wps.
func PolylineLength(start vec.Vec2, wps []vec.Vec2) float64 {
	total := 0.0
	prev := start
	for _, wp := range wps {
		total += prev.Dist(wp)
		prev = wp
	}
	return total
}

// PointToSegmentDist returns the perpendicular distance from p to segment a->b.
func PointToSegmentDist(p, a, b vec.Vec2) float64 {
	ab := b.Sub(a)
	lenSq := ab.LenSq()
	if lenSq < 1e-6 {
		return p.Dist(a)
	}
	t := vec.Clamp(p.Sub(a).Dot(ab)/lenSq, 0.0, 1.0)
	return p.Dist(a.Add(ab.Scale(t)))
}

// HasPassableSegment checks hard static/water passability along segment a->b for class ci.
func HasPassableSegment(grid *terrain.NavGrid, ci int, a, b vec.Vec2) bool {
	if grid == nil {
		return true
	}
	dist := a.Dist(b)
	if dist < 1.0 {
		return true
	}
	steps := int(math.Ceil(dist / 1.5))
	for i := 1; i < steps; i++ {
		p := a.Lerp(b, float64(i)/float64(steps))
		cx, cy := grid.WorldToCell(p)
		if !grid.Passable(ci, cx, cy) {
			return false
		}
	}
	return true
}
