package nav

import (
	"math"

	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// TrafficActor is a compact, allocation-free snapshot of one vehicle, dynamic boulder/rock, or
// blocking wreck participating in local traffic avoidance and bottleneck convoy spacing.
type TrafficActor struct {
	ID         uint32
	Team       int
	Pos        vec.Vec2
	Vel        vec.Vec2
	NextWP     vec.Vec2
	Radius     float64
	Mass       float64
	IsVehicle  bool
	IsBoulder  bool
	IsWreck    bool
	Stationary bool
	HasNextWP  bool
}

// SubjectState holds the steering subject's physical and terrain clearance parameters.
type SubjectState struct {
	ID               uint32
	Team             int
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
	subjOnRoad := false
	curMoveCost := 1.0
	if grid != nil {
		ucx, ucy := grid.WorldToCell(subj.Pos)
		clr := float64(grid.Clearance[ci][ucy*grid.Cols+ucx])
		spaceFactor = vec.Clamp((clr-2.2)/3.2, 0.0, 1.0)
		subjOnRoad = grid.IsFastRoadCell(ucx, ucy)
		curMoveCost = grid.MoveCost(ci, ucx, ucy)
	}
	if subj.FinalApproaching {
		spaceFactor *= 0.35
	}

	pointSafe := func(probe vec.Vec2) bool {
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
		if ter.SurfaceAt(probe.X, probe.Y).DPS > 0 && ter.SurfaceAt(subj.Pos.X, subj.Pos.Y).DPS <= 0 {
			return false
		}
		return true
	}

	flankSafe := func(side, dist float64) bool {
		probe := subj.Pos.Add(rightDir.Scale(side * dist))
		return pointSafe(probe)
	}

	chooseFlank := func(lat float64, blockerID uint32) float64 {
		preferred := 0.0
		if lat > 0.08 {
			preferred = -1.0
		} else if lat < -0.08 {
			preferred = 1.0
		}
		latDist := subj.Radius + 1.65
		wideDist := subj.Radius + 2.35
		scoreSide := func(side float64) (float64, bool) {
			probeLat := subj.Pos.Add(rightDir.Scale(side * latDist))
			probeFwd := subj.Pos.Add(wantDir.Scale(subj.Radius + 1.35)).Add(rightDir.Scale(side * latDist))
			okLat := pointSafe(probeLat)
			okFwd := pointSafe(probeFwd)
			if !okLat && !okFwd {
				return -1e9, false
			}
			probe := probeFwd
			if !okFwd {
				probe = probeLat
			}
			pcx, pcy := grid.WorldToCell(probe)
			pidx := pcy*grid.Cols + pcx
			clr := math.Min(12.0, float64(grid.Clearance[ci][pidx]))
			if okLat && okFwd {
				lcx, lcy := grid.WorldToCell(probeLat)
				lclr := math.Min(12.0, float64(grid.Clearance[ci][lcy*grid.Cols+lcx]))
				if lclr < clr {
					clr = lclr
				}
				clr += 1.0 // both lateral and forward-angled pass are clear
			}
			if pointSafe(subj.Pos.Add(rightDir.Scale(side * wideDist))) {
				clr += 0.8
			}
			score := clr - float64(grid.WreckCost[pidx])*0.06
			probeCost := grid.MoveCost(ci, pcx, pcy)
			if okLat {
				lcx, lcy := grid.WorldToCell(probeLat)
				if lc := grid.MoveCost(ci, lcx, lcy); lc > probeCost {
					probeCost = lc
				}
				if subjOnRoad && (!grid.IsFastRoadCell(pcx, pcy) || !grid.IsFastRoadCell(lcx, lcy)) {
					score -= 2.5
				}
			} else if subjOnRoad && !grid.IsFastRoadCell(pcx, pcy) {
				score -= 2.5
			}
			if probeCost > curMoveCost {
				score -= (probeCost - curMoveCost) * 3.0
			}
			if preferred != 0 && side == preferred {
				score += 2.2
			}
			for i := range actors {
				other := &actors[i]
				if other.ID == subj.ID || other.ID == blockerID {
					continue
				}
				if !other.IsVehicle && !other.IsBoulder && !other.IsWreck {
					continue
				}
				minGap := subj.Radius + other.Radius + 1.1
				if probe.DistSq(other.Pos) < minGap*minGap {
					if other.IsBoulder || other.IsWreck {
						score -= 11.0
					} else {
						score -= 9.0
					}
					break
				}
			}
			return score, true
		}

		sRight, okRight := scoreSide(1.0)
		sLeft, okLeft := scoreSide(-1.0)
		if !okRight && !okLeft {
			return 0
		}
		if okRight && (!okLeft || sRight >= sLeft) {
			return 1.0
		}
		return -1.0
	}

	maxDeflect := 1.25
	for i := range actors {
		o := &actors[i]
		if o.ID == subj.ID {
			continue
		}
		// Never politely steer around a much lighter enemy unit that we can physically overrun/crush!
		if o.IsVehicle && subj.Team >= 0 && o.Team >= 0 && o.Team != subj.Team && subj.Mass >= o.Mass*4.0 {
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

		// 0. Loose boulder, medium stone chunk, or blocking wreck ahead:
		//    - S/M avoid boulders, stone chunks, and wrecks whenever a clear flank exists.
		//    - L/XL also steer around dead tank wrecks when an open flank exists (if pinched
		//      in a narrow choke, chooseFlank returns 0 and heavies push through).
		if o.IsBoulder || o.IsWreck {
			shouldAvoid := o.IsWreck || !terrain.CanCrushWrecks(ci)
			if shouldAvoid && ahead > -combR*0.25 && d < combR*2.9 && math.Abs(lat) <= corridorW {
				side := chooseFlank(lat, o.ID)
				if side != 0 {
					strength := (0.65 + 0.95*prox) * (1.0 - math.Abs(lat)/(corridorW*1.15))
					if d < combR+0.95 {
						// Very close / grazing contact: peel briskly away from the obstacle corner
						strength += 0.45
						maxDeflect = 1.55
					}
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
		if ahead > 0 && d < combR*2.6 && math.Abs(lat) <= corridorW && (oFwd < subj.MaxSpeed*0.72 || (o.Mass > subj.Mass*1.5 && oFwd < subj.MaxSpeed*0.85)) {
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
					pushScale := spaceFactor
					if subjOnRoad && grid != nil {
						probe := subj.Pos.Add(rightDir.Scale(pushSide * (subj.Radius + 1.8)))
						pcx, pcy := grid.WorldToCell(probe)
						if !grid.IsFastRoadCell(pcx, pcy) {
							if d >= combR+0.35 {
								pushScale = 0
							} else {
								pushScale *= 0.25
							}
						}
					}
					deflect += pushSide * (0.28 + 0.44*overlap) * pushScale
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
	deflect = vec.Clamp(deflect, -maxDeflect, maxDeflect)
	return wantDir.Add(rightDir.Scale(deflect)).Norm(), spdScale
}

// GuardCliffHeading prevents steering overshoot or passing deflection from aiming a vehicle
// straight across a cliff brink or into over-depth water, while preferring candidate headings
// that steer away from close boulders/wrecks rather than blindly swiveling into them.
func GuardCliffHeading(ter *terrain.Terrain, grid *terrain.NavGrid, subj SubjectState, heading float64, actors []TrafficActor) float64 {
	if grid == nil || ter == nil {
		return heading
	}
	maxSafeSlope := subj.MaxSlope * 0.90
	maxSafeDepth := subj.WadeDepth * 0.85
	probeDist := subj.Radius + 2.0
	isSafe := func(ang float64) (bool, float64) {
		dir := vec.FromAngle(ang)
		p := subj.Pos.Add(dir.Scale(probeDist))
		if ter.SlopeAt(p.X, p.Y) > maxSafeSlope {
			return false, -1e9
		}
		if maxSafeDepth > 0 {
			if ter.WaterLevel-ter.HeightAt(p.X, p.Y) > maxSafeDepth {
				return false, -1e9
			}
			pFar := subj.Pos.Add(dir.Scale(probeDist + 1.8))
			if ter.WaterLevel-ter.HeightAt(pFar.X, pFar.Y) > subj.WadeDepth*1.15 {
				return false, -1e9
			}
		}
		cx, cy := grid.WorldToCell(p)
		if !grid.Passable(subj.ClassIdx, cx, cy) {
			return false, -1e9
		}
		if ter.SurfaceAt(p.X, p.Y).DPS > 0 && ter.SurfaceAt(subj.Pos.X, subj.Pos.Y).DPS <= 0 {
			return false, -1e9
		}
		idx := cy*grid.Cols + cx
		score := math.Min(12.0, float64(grid.Clearance[subj.ClassIdx][idx])) - float64(grid.WreckCost[idx])*0.08
		if !terrain.CanCrushWrecks(subj.ClassIdx) {
			pNear := subj.Pos.Add(dir.Scale(subj.Radius + 1.25))
			for i := range actors {
				o := &actors[i]
				if o.ID == subj.ID || (!o.IsBoulder && !o.IsWreck) {
					continue
				}
				minGap := subj.Radius + o.Radius + 0.55
				if pNear.DistSq(o.Pos) < minGap*minGap || p.DistSq(o.Pos) < (subj.Radius+o.Radius+0.25)*(subj.Radius+o.Radius+0.25) {
					score -= 18.0
					break
				}
			}
		}
		return true, score
	}
	if ok, _ := isSafe(heading); ok {
		return heading
	}
	mags := [3]float64{0.42, 0.85, 1.30}
	for _, m := range mags {
		okP, scP := isSafe(heading + m)
		okN, scN := isSafe(heading - m)
		if okP && okN {
			if scN > scP {
				return heading - m
			}
			return heading + m
		}
		if okP {
			return heading + m
		}
		if okN {
			return heading - m
		}
	}
	return heading
}

// HighestClearanceNeighbor finds a nearby same-level passable cell with maximum clearance,
// gentle slope, and low dynamic wreck/idle-unit cost so a vehicle wedged on a steep rim or
// rock/boulder edge steps out cleanly toward open ground.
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
			score := math.Min(clr, 12.0) - sl*10.0 - pos.Dist(pt)*0.15 -
				float64(grid.WreckCost[idx])*0.18 - float64(grid.IdleUnitCost[idx])*0.12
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
				idx := ny*grid.Cols + nx
				score := pos.Dist(pt) + math.Max(0, dz)*2.5 + float64(grid.WreckCost[idx])*0.03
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
