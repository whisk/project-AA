package nav

import (
	"math"

	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// TrafficActor is a compact, allocation-free snapshot of one vehicle or dynamic pushable boulder
// participating in local traffic avoidance and bottleneck convoy spacing.
type TrafficActor struct {
	ID         uint32
	Pos        vec.Vec2
	Vel        vec.Vec2
	NextWP     vec.Vec2
	Radius     float64
	Mass       float64
	IsVehicle  bool
	IsBoulder  bool
	Stationary bool
	HasNextWP  bool
}

// SubjectState holds the steering subject's physical and terrain clearance parameters.
type SubjectState struct {
	ID               uint32
	ClassIdx         int
	Pos              vec.Vec2
	Angle            float64
	Radius           float64
	Mass             float64
	MaxSpeed         float64
	WadeDepth        float64
	MaxSlope         float64
	FinalApproaching bool
}

// ApplyTrafficPassing computes deterministic local right-hand oncoming passing, overtaking around
// slower/heavier vehicles, sidestep deflection around boulders & stationary allies, and clearance-aware
// personal-space separation + bottleneck convoy spacing.
func ApplyTrafficPassing(
	ter *terrain.Terrain,
	grid *terrain.NavGrid,
	subj SubjectState,
	wantDir vec.Vec2,
	wpDist float64,
	actors []TrafficActor,
) (vec.Vec2, float64) {
	if wpDist < 2.2 {
		return wantDir, 1.0
	}
	rightDir := wantDir.Perp()
	var deflect float64
	spdScale := 1.0

	maxSafeSlope := subj.MaxSlope * 0.85
	maxSafeDepth := subj.WadeDepth * 0.85
	ci := subj.ClassIdx

	spaceFactor := 1.0
	if grid != nil {
		ucx, ucy := grid.WorldToCell(subj.Pos)
		clr := float64(grid.Clearance[ci][ucy*grid.Cols+ucx])
		spaceFactor = vec.Clamp((clr-2.2)/3.2, 0.0, 1.0)
	}
	if subj.FinalApproaching {
		spaceFactor *= 0.35
	}

	flankSafe := func(side, dist float64) bool {
		probe := subj.Pos.Add(rightDir.Scale(side * dist))
		pcx, pcy := grid.WorldToCell(probe)
		if !grid.Passable(ci, pcx, pcy) {
			return false
		}
		if ter.SlopeAt(probe.X, probe.Y) > maxSafeSlope {
			return false
		}
		if maxSafeDepth > 0 && ter.WaterLevel-ter.HeightAt(probe.X, probe.Y) > maxSafeDepth {
			return false
		}
		return true
	}

	chooseFlank := func(lat float64, blockerID uint32) float64 {
		preferred := 1.0
		if lat > 0.15 {
			preferred = -1.0
		}
		probeDist := subj.Radius + 2.4
		scoreSide := func(side float64) (float64, bool) {
			if !flankSafe(side, probeDist) {
				return -1e9, false
			}
			probe := subj.Pos.Add(rightDir.Scale(side * probeDist))
			pcx, pcy := grid.WorldToCell(probe)
			clr := math.Min(12.0, float64(grid.Clearance[ci][pcy*grid.Cols+pcx]))
			score := clr
			if side == preferred {
				score += 1.6
			}
			for i := range actors {
				other := &actors[i]
				if other.ID == subj.ID || other.ID == blockerID || !other.IsVehicle {
					continue
				}
				minGap := subj.Radius + other.Radius + 1.3
				if probe.DistSq(other.Pos) < minGap*minGap {
					score -= 9.0
					break
				}
			}
			return score, true
		}

		sPref, okPref := scoreSide(preferred)
		sAlt, okAlt := scoreSide(-preferred)
		if !okPref && !okAlt {
			return 0
		}
		if okPref && (!okAlt || sPref >= sAlt) {
			return preferred
		}
		return -preferred
	}

	for i := range actors {
		o := &actors[i]
		if o.ID == subj.ID {
			continue
		}
		combR := subj.Radius + o.Radius
		lookDist := math.Max(8.5, combR*3.4)
		dx := o.Pos.X - subj.Pos.X
		if dx > lookDist || dx < -lookDist {
			continue
		}
		dy := o.Pos.Y - subj.Pos.Y
		if dy > lookDist || dy < -lookDist {
			continue
		}
		rel := vec.V2(dx, dy)
		dSq := dx*dx + dy*dy
		if dSq < 1e-4 || dSq > lookDist*lookDist {
			continue
		}
		ahead := rel.Dot(wantDir)
		if ahead <= -combR*0.85 || ahead > lookDist {
			continue
		}
		lat := rel.Dot(rightDir)
		corridorW := combR * 1.45
		sepDist := combR + 1.35
		if math.Abs(lat) > math.Max(corridorW, sepDist) {
			continue
		}

		d := math.Sqrt(dSq)
		prox := vec.Clamp(1.0-d/lookDist, 0, 1)

		// 0. Loose pushable boulder ahead
		if o.IsBoulder {
			if ci <= 1 && ahead > 0 && d < combR*2.8 && math.Abs(lat) <= corridorW {
				side := chooseFlank(lat, o.ID)
				if side != 0 {
					strength := (0.60 + 0.85*prox) * (1.0 - math.Abs(lat)/(corridorW*1.15))
					deflect += side * strength
				}
			}
			continue
		}

		// 1. Oncoming vehicle
		oncoming := o.Vel.Dot(wantDir) < -0.6
		if !oncoming && o.HasNextWP {
			oDir := o.NextWP.Sub(o.Pos)
			if oDir.LenSq() > 0.25 && oDir.Norm().Dot(wantDir) < -0.35 {
				oncoming = true
			}
		}
		if oncoming {
			if ahead <= -0.3 || math.Abs(lat) > corridorW {
				continue
			}
			side := 1.0
			if lat > 0.25 {
				side = -1.0
			}
			probe := subj.Pos.Add(rightDir.Scale(side * (subj.Radius + 2.6)))
			pcx, pcy := grid.WorldToCell(probe)
			if !grid.Passable(ci, pcx, pcy) {
				altProbe := subj.Pos.Add(rightDir.Scale(-side * (subj.Radius + 2.6)))
				acx, acy := grid.WorldToCell(altProbe)
				if grid.Passable(ci, acx, acy) {
					side = -side
				} else {
					side = 0
				}
			}
			strength := (0.65 + 0.85*prox) * (1.0 - math.Abs(lat)/(corridorW*1.15))
			deflect += side * strength
			continue
		}

		// 2. Stationary/parked/holding vehicle ahead
		if o.Stationary && ahead > 0 && d < combR*3.0 && math.Abs(lat) <= corridorW {
			side := chooseFlank(lat, o.ID)
			if side != 0 {
				strength := (0.55 + 0.75*prox) * (1.0 - math.Abs(lat)/(corridorW*1.1))
				deflect += side * strength
			}
			continue
		}

		// 3. Slower or heavier moving vehicle ahead
		oFwd := o.Vel.Dot(wantDir)
		if ahead > 0 && d < combR*2.6 && math.Abs(lat) <= corridorW && (oFwd < subj.MaxSpeed*0.72 || o.Mass > subj.Mass*1.5) {
			side := chooseFlank(lat, o.ID)
			if side != 0 {
				strength := (0.55 + 0.95*prox) * (1.0 - math.Abs(lat)/(corridorW*1.15))
				deflect += side * strength
			} else if spaceFactor < 0.45 && ahead > 0.25 && oFwd >= 0 {
				if spdScale > 0.30 {
					spdScale = 0.30
				}
			}
			continue
		}

		// 4. Personal-space separation & convoy following gap
		if !o.Stationary && d < sepDist+0.45 {
			if spaceFactor > 0.05 && d < sepDist {
				pushSide := -1.0
				if lat < -0.10 {
					pushSide = 1.0
				} else if math.Abs(lat) <= 0.10 && subj.ID < o.ID {
					pushSide = 1.0
				}
				if flankSafe(pushSide, subj.Radius+1.8) {
					overlap := vec.Clamp((sepDist-d)/1.35, 0, 1)
					deflect += pushSide * (0.28 + 0.44*overlap) * spaceFactor
				}
			}
			if ahead > 0.2 && ahead < combR+1.35 && math.Abs(lat) < combR*0.85 && oFwd > 0.5 && subj.MaxSpeed > 0.1 {
				gapRatio := vec.Clamp((ahead-combR)/1.35, 0, 1)
				floorRatio := 0.50
				if spaceFactor < 0.45 {
					floorRatio = 0.25
				}
				targetRatio := vec.Clamp((oFwd/subj.MaxSpeed)*(0.72+0.28*gapRatio), floorRatio, 1.0)
				if targetRatio < spdScale {
					spdScale = targetRatio
				}
			}
		}
	}

	if math.Abs(deflect) < 0.02 {
		return wantDir, spdScale
	}
	deflect = vec.Clamp(deflect, -1.25, 1.25)
	return wantDir.Add(rightDir.Scale(deflect)).Norm(), spdScale
}

// GuardCliffHeading prevents steering overshoot or passing deflection from aiming a vehicle
// straight across a cliff brink or into over-depth water.
func GuardCliffHeading(ter *terrain.Terrain, grid *terrain.NavGrid, subj SubjectState, heading float64) float64 {
	if grid == nil || ter == nil {
		return heading
	}
	maxSafeSlope := subj.MaxSlope * 0.90
	maxSafeDepth := subj.WadeDepth * 0.85
	probeDist := subj.Radius + 2.0
	isSafe := func(ang float64) bool {
		dir := vec.FromAngle(ang)
		p := subj.Pos.Add(dir.Scale(probeDist))
		if ter.SlopeAt(p.X, p.Y) > maxSafeSlope {
			return false
		}
		if maxSafeDepth > 0 {
			if ter.WaterLevel-ter.HeightAt(p.X, p.Y) > maxSafeDepth {
				return false
			}
			pFar := subj.Pos.Add(dir.Scale(probeDist + 1.8))
			if ter.WaterLevel-ter.HeightAt(pFar.X, pFar.Y) > subj.WadeDepth*1.15 {
				return false
			}
		}
		cx, cy := grid.WorldToCell(p)
		return grid.Passable(subj.ClassIdx, cx, cy)
	}
	if isSafe(heading) {
		return heading
	}
	offsets := [6]float64{0.42, -0.42, 0.85, -0.85, 1.30, -1.30}
	for _, off := range offsets {
		if isSafe(heading + off) {
			return heading + off
		}
	}
	return heading
}

// HighestClearanceNeighbor finds a nearby same-level passable cell with maximum clearance and
// gentle slope so a vehicle wedged on a steep rim or rock edge steps out cleanly.
func HighestClearanceNeighbor(ter *terrain.Terrain, grid *terrain.NavGrid, ci int, pos vec.Vec2, curZ float64, radiusCells int) (vec.Vec2, bool) {
	if grid == nil || ter == nil {
		return vec.Vec2{}, false
	}
	cx, cy := grid.WorldToCell(pos)
	bestScore := -1e9
	var bestPt vec.Vec2
	found := false
	for dy := -radiusCells; dy <= radiusCells; dy++ {
		ny := cy + dy
		if ny < 0 || ny >= grid.Rows {
			continue
		}
		for dx := -radiusCells; dx <= radiusCells; dx++ {
			nx := cx + dx
			if nx < 0 || nx >= grid.Cols || (dx == 0 && dy == 0) {
				continue
			}
			if !grid.Passable(ci, nx, ny) {
				continue
			}
			pt := grid.CellCenter(nx, ny)
			dz := ter.HeightAt(pt.X, pt.Y) - curZ
			if dz > 2.2 {
				continue
			}
			idx := ny*grid.Cols + nx
			clr := float64(grid.Clearance[ci][idx])
			sl := float64(grid.CellSlope[idx])
			score := math.Min(clr, 12.0) - sl*10.0 - pos.Dist(pt)*0.15
			if score > bestScore {
				bestScore = score
				bestPt = pt
				found = true
			}
		}
	}
	return bestPt, found
}

// NearestSameLevelPassable finds the closest passable cell whose elevation does not jump up a cliff.
func NearestSameLevelPassable(ter *terrain.Terrain, grid *terrain.NavGrid, ci int, pos vec.Vec2, curZ float64, maxR int) (vec.Vec2, bool) {
	if grid == nil || ter == nil {
		return vec.Vec2{}, false
	}
	cx, cy := grid.WorldToCell(pos)
	bestScore := 1e9
	var bestPt vec.Vec2
	found := false
	for r := 1; r <= maxR; r++ {
		for dy := -r; dy <= r; dy++ {
			ny := cy + dy
			if ny < 0 || ny >= grid.Rows {
				continue
			}
			for dx := -r; dx <= r; dx++ {
				if dx != -r && dx != r && dy != -r && dy != r {
					continue
				}
				nx := cx + dx
				if nx < 0 || nx >= grid.Cols || !grid.Passable(ci, nx, ny) {
					continue
				}
				pt := grid.CellCenter(nx, ny)
				dz := ter.HeightAt(pt.X, pt.Y) - curZ
				if dz > 1.6 {
					continue
				}
				score := pos.Dist(pt) + math.Max(0, dz)*2.5
				if score < bestScore {
					bestScore = score
					bestPt = pt
					found = true
				}
			}
		}
		if found && float64(r*terrain.NavCellSize) > bestScore {
			break
		}
	}
	return bestPt, found
}

// WrapAngle normalizes an angle in radians into [-pi, pi].
func WrapAngle(a float64) float64 {
	for a > math.Pi {
		a -= 2 * math.Pi
	}
	for a < -math.Pi {
		a += 2 * math.Pi
	}
	return a
}
