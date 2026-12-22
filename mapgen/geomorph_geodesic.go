package mapgen

import (
	"math"
	"sort"
	"sync"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

const gmNumMobilityProfiles = 3

const (
	gmMobTracked = 0
	gmMobWheeled = 1
	gmMobRobot   = 2
)

// gmMobilityProfile holds data-driven locomotion speeds and slope/wading limits for one unit class.
// Values are loaded directly from embedded data/files/surfaces.json and data/files/physics.json
// so future edits to surface speeds or per-class passability (e.g. wheeled=0 on marsh/swamp)
// take effect automatically across map generation and fairness auditing.
type gmMobilityProfile struct {
	Name           string
	Weight         float64
	SurfSpeed      [16]float64 // <= 0 means impassable for this locomotion class
	GentleMaxSlope float64
	MaxSlope       float64
	WadeDepth      float64
	WadeSpeed      float64
}

var (
	gmDataOnce sync.Once
	gmGameData *data.GameData
)

func loadEmbeddedGameData() *data.GameData {
	gmDataOnce.Do(func() {
		if gd, err := data.LoadEmbedded(); err == nil {
			gmGameData = gd
		}
	})
	return gmGameData
}

// loadGeomorphMobilityProfiles builds the 3 locomotion profiles (tracked, wheeled, robot)
// from data/files/surfaces.json + data/files/physics.json, honoring cfg overrides.
func loadGeomorphMobilityProfiles(cfg RefineConfig) [gmNumMobilityProfiles]gmMobilityProfile {
	gd := loadEmbeddedGameData()

	gentle := cfg.GentleMaxSlope
	trackMaxSl := cfg.MaxSlope
	wheelMaxSl := 0.55
	footMaxSl := 0.88
	if gd != nil {
		if gentle <= 0 {
			gentle = gd.Physics.GentleMaxSlope
		}
		trackMaxSl = gd.Physics.MaxSlopeFor(data.LocomotionTracks)
		wheelMaxSl = gd.Physics.MaxSlopeFor(data.LocomotionWheels)
		footMaxSl = gd.Physics.MaxSlopeFor(data.LocomotionFoot)
	}
	if gentle <= 0 {
		gentle = 0.30
	}
	if trackMaxSl <= gentle {
		trackMaxSl = 0.70
	}
	if wheelMaxSl <= gentle {
		wheelMaxSl = 0.55
	}
	if footMaxSl < trackMaxSl {
		footMaxSl = trackMaxSl * 1.25
	}

	// Derive live per-locomotion wading limits directly from units.json (*0.88 NavGrid safety factor)
	// so intermediate river reaches (0.5..1.3m) naturally model robots/tracked tanks wading where
	// wheeled buggies must use a shallow riffle or bridge!
	trackedWade := 0.92
	wheeledWade := 0.48
	robotWade := 0.75
	if gd != nil && len(gd.Units.Units) > 0 {
		minTrackedM, minWheeled, minRobot := 99.0, 99.0, 99.0
		for _, u := range gd.Units.Units {
			if u.Static || u.WadeDepth <= 0 {
				continue
			}
			eff := u.WadeDepth * 0.88
			if u.IsWheeled() {
				if eff < minWheeled {
					minWheeled = eff
				}
			} else if u.IsFoot() || u.Class == data.SizeXS {
				if eff < minRobot {
					minRobot = eff
				}
			} else if u.Class == data.SizeM {
				if eff < minTrackedM {
					minTrackedM = eff
				}
			}
		}
		if minTrackedM < 90.0 {
			trackedWade = minTrackedM
		}
		if minWheeled < 90.0 {
			wheeledWade = minWheeled
		}
		if minRobot < 90.0 {
			robotWade = minRobot
		}
	}

	profs := [gmNumMobilityProfiles]gmMobilityProfile{
		{
			Name:           "tracked",
			Weight:         0.50,
			GentleMaxSlope: gentle,
			MaxSlope:       trackMaxSl,
			WadeDepth:      trackedWade,
			WadeSpeed:      0.50,
		},
		{
			Name:           "wheeled",
			Weight:         0.30,
			GentleMaxSlope: gentle,
			MaxSlope:       wheelMaxSl,
			WadeDepth:      wheeledWade,
			WadeSpeed:      0.42,
		},
		{
			Name:           "robot",
			Weight:         0.20,
			GentleMaxSlope: gentle,
			MaxSlope:       footMaxSl,
			WadeDepth:      robotWade,
			WadeSpeed:      0.58,
		},
	}

	// Default fallback speeds if embedded data is ever unavailable.
	for p := 0; p < gmNumMobilityProfiles; p++ {
		for s := 0; s < 16; s++ {
			profs[p].SurfSpeed[s] = 0.76
		}
		profs[p].SurfSpeed[SurfWater] = 0
		profs[p].SurfSpeed[SurfLava] = 0.35
		profs[p].SurfSpeed[SurfRoad] = 0.95
		profs[p].SurfSpeed[SurfGravelRoad] = 0.88
		profs[p].SurfSpeed[SurfConcrete] = 0.95
		profs[p].SurfSpeed[SurfMarsh] = 0.36
		profs[p].SurfSpeed[SurfSwamp] = 0.28
		profs[p].SurfSpeed[SurfMud] = 0.45
		profs[p].SurfSpeed[SurfSand] = 0.58
		profs[p].SurfSpeed[SurfRubble] = 0.54
		profs[p].SurfSpeed[SurfScree] = 0.66
		profs[p].SurfSpeed[SurfForestFloor] = 0.72
	}
	profs[gmMobWheeled].SurfSpeed[SurfSwamp] = 0

	if gd != nil {
		for _, sd := range gd.Surfaces.Surfaces {
			if int(sd.ID) >= 16 {
				continue
			}
			profs[gmMobTracked].SurfSpeed[sd.ID] = math.Max(0, sd.SpeedFor(data.LocomotionTracks))
			profs[gmMobWheeled].SurfSpeed[sd.ID] = math.Max(0, sd.SpeedFor(data.LocomotionWheels))
			profs[gmMobRobot].SurfSpeed[sd.ID] = math.Max(0, sd.SpeedFor(data.LocomotionFoot))
		}
	}
	return profs
}

// gmBlendedSurfaceCost returns the data-driven combined locomotion traversal cost (1/speed)
// for a given surface ID, used by Stage 4 macro estimation before final surfaces are painted.
func gmBlendedSurfaceCost(profs [gmNumMobilityProfiles]gmMobilityProfile, surf uint8) float64 {
	if int(surf) >= 16 {
		return 1.0
	}
	wSum, cSum := 0.0, 0.0
	for i := range profs {
		sp := profs[i].SurfSpeed[surf]
		if sp > 0.05 {
			cSum += profs[i].Weight * (1.0 / sp)
			wSum += profs[i].Weight
		} else {
			// Blocked for this locomotion class -> heavy effective penalty in macro blended cost
			cSum += profs[i].Weight * 4.0
			wSum += profs[i].Weight
		}
	}
	if wSum <= 0 {
		return 1.0
	}
	return cSum / wSum
}

// gmGeodesicField stores 4u multi-class Dijkstra travel-time grids from HQ0 and HQ1
// over real terrain heights, data-driven surface speeds, hillslope slowdowns, wading fords,
// and intact 3D bridges.
type gmGeodesicField struct {
	RW, RH   int
	Step     int
	Profiles [gmNumMobilityProfiles]gmMobilityProfile
	D0       [gmNumMobilityProfiles][]float64
	D1       [gmNumMobilityProfiles][]float64
}

func computeMultiClassGeodesicField(
	heights []float32,
	surfaces []uint8,
	bridges []mapfmt.BridgeSpec,
	W, H int,
	waterLevel float64,
	hq0, hq1 vec.Vec2,
	cfg RefineConfig,
) *gmGeodesicField {
	const step = 4
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	rw, rh := W/step, H/step
	profs := loadGeomorphMobilityProfiles(cfg)

	gf := &gmGeodesicField{
		RW:       rw,
		RH:       rh,
		Step:     step,
		Profiles: profs,
	}

	// Pre-extract 4u base surface, water depth, and max slope once across all 3 profiles.
	total := rw * rh
	cellSurf := make([]uint8, total)
	cellDepth := make([]float32, total)
	cellSlope := make([]float32, total)
	for ry := 0; ry < rh; ry++ {
		cy := clampInt(ry*2, 0, sh-1)
		wy := clampInt(cy*2, 0, H-1)
		for rx := 0; rx < rw; rx++ {
			cx := clampInt(rx*2, 0, sw-1)
			wx := clampInt(cx*2, 0, W-1)
			idx := ry*rw + rx
			cellSurf[idx] = surfaces[cy*sw+cx]
			cellDepth[idx] = float32(waterLevel - float64(heights[wy*W+wx]))
			cellSlope[idx] = float32(cellMaxSlope(heights, W, H, wx, wy))
		}
	}

	// Precompute bridge cell overlay once (0 = no bridge, 1 = asphalt deck, 2 = country gravel deck).
	bridgeOverlay := make([]uint8, total)
	for _, br := range bridges {
		deckKind := uint8(1)
		if br.Style == "country" {
			deckKind = 2
		}
		for _, seg := range br.Segments {
			if seg.Destroyed {
				continue
			}
			halfW := seg.Width * 0.5
			if halfW <= 0 {
				halfW = br.Width * 0.5
			}
			if halfW <= 0 {
				halfW = 3.0
			}
			halfL := seg.Length * 0.5
			if halfL <= 0 {
				halfL = 4.5
			}
			poly := makeRectPoly(seg.Pos, halfL+1.0, halfW+1.0, seg.Angle)
			r := math.Hypot(halfL+1.0, halfW+1.0) + float64(step)
			rx0 := clampInt(int(math.Floor(seg.Pos.X-r))/step, 0, rw-1)
			rx1 := clampInt(int(math.Ceil(seg.Pos.X+r))/step, 0, rw-1)
			ry0 := clampInt(int(math.Floor(seg.Pos.Y-r))/step, 0, rh-1)
			ry1 := clampInt(int(math.Ceil(seg.Pos.Y+r))/step, 0, rh-1)
			for ry := ry0; ry <= ry1; ry++ {
				wy := float64(ry*step) + 2.0
				for rx := rx0; rx <= rx1; rx++ {
					wx := float64(rx*step) + 2.0
					if pointInConvexPoly(vec.V2(wx, wy), poly) {
						bridgeOverlay[ry*rw+rx] = deckKind
					}
				}
			}
		}
	}

	costGrid := make([]float64, total)
	for p := 0; p < gmNumMobilityProfiles; p++ {
		prof := profs[p]
		roadSp := prof.SurfSpeed[SurfRoad]
		if roadSp <= 0 {
			roadSp = 1.0
		}
		gravelSp := prof.SurfSpeed[SurfGravelRoad]
		if gravelSp <= 0 {
			gravelSp = 1.0
		}
		slopeSpan := math.Max(0.05, prof.MaxSlope-prof.GentleMaxSlope)

		for idx := 0; idx < total; idx++ {
			if bo := bridgeOverlay[idx]; bo != 0 {
				if bo == 2 {
					costGrid[idx] = 1.0 / gravelSp
				} else {
					costGrid[idx] = 1.0 / roadSp
				}
				continue
			}
			surf := cellSurf[idx]
			if surf == SurfLava {
				costGrid[idx] = 1e6
				continue
			}
			dep := float64(cellDepth[idx])
			if surf == SurfWater {
				if dep > prof.WadeDepth {
					costGrid[idx] = 1e6
					continue
				}
				effWade := prof.WadeSpeed * data.ShallowWaterSpeedScale(dep, prof.WadeDepth)
				if effWade <= 0.02 {
					costGrid[idx] = 1e6
				} else {
					costGrid[idx] = 1.0 / effWade
				}
				continue
			}
			if dep > 0.04 {
				if dep > prof.WadeDepth {
					costGrid[idx] = 1e6
					continue
				}
			}
			sl := float64(cellSlope[idx])
			if sl > prof.MaxSlope {
				costGrid[idx] = 1e6
				continue
			}
			var sp float64
			if int(surf) < 16 {
				sp = prof.SurfSpeed[surf]
			} else {
				sp = 0.76
			}
			if dep > 0.04 {
				sp *= data.ShallowWaterSpeedScale(dep, prof.WadeDepth)
			}
			if sp <= 0.01 {
				// Per-class impassable surface (e.g. wheeled units blocked from swamp)!
				costGrid[idx] = 1e6
				continue
			}
			c := 1.0 / sp
			// Passable hillslope slowdown matching sim/terrain/nav.go speed physics.
			if sl > prof.GentleMaxSlope {
				ratio := vec.Clamp((sl-prof.GentleMaxSlope)/slopeSpan, 0, 1)
				c *= 1.0 + 0.45*ratio*ratio
			}
			costGrid[idx] = c
		}

		gf.D0[p] = dijkstraRealGridSafe(costGrid, rw, rh, step, hq0)
		gf.D1[p] = dijkstraRealGridSafe(costGrid, rw, rh, step, hq1)
	}
	return gf
}

// dijkstraRealGridSafe wraps dijkstraRealGrid, snapping the start cell to the nearest passable
// cell within a small radius if quantized 4u sampling lands on an edge cliff/water cell.
func dijkstraRealGridSafe(costGrid []float64, rw, rh, step int, start vec.Vec2) []float64 {
	sx := clampInt(int(start.X)/step, 0, rw-1)
	sy := clampInt(int(start.Y)/step, 0, rh-1)
	if costGrid[sy*rw+sx] >= 1e5 {
		bestR2 := 1 << 30
		bx, by := sx, sy
		for rad := 1; rad <= 4; rad++ {
			found := false
			for dy := -rad; dy <= rad; dy++ {
				ny := sy + dy
				if ny < 0 || ny >= rh {
					continue
				}
				for dx := -rad; dx <= rad; dx++ {
					nx := sx + dx
					if nx < 0 || nx >= rw {
						continue
					}
					if costGrid[ny*rw+nx] < 1e5 {
						r2 := dx*dx + dy*dy
						if r2 < bestR2 {
							bestR2 = r2
							bx, by = nx, ny
							found = true
						}
					}
				}
			}
			if found {
				start = vec.V2(float64(bx*step)+2.0, float64(by*step)+2.0)
				break
			}
		}
	}
	return dijkstraRealGrid(costGrid, rw, rh, step, start)
}

func (gf *gmGeodesicField) sampleGrid(grid []float64, pt vec.Vec2) float64 {
	rx := clampInt(int(pt.X)/gf.Step, 0, gf.RW-1)
	ry := clampInt(int(pt.Y)/gf.Step, 0, gf.RH-1)
	v := grid[ry*gf.RW+rx]
	if v >= 1e5 {
		for dy := -1; dy <= 1; dy++ {
			ny := clampInt(ry+dy, 0, gf.RH-1)
			for dx := -1; dx <= 1; dx++ {
				nx := clampInt(rx+dx, 0, gf.RW-1)
				if cand := grid[ny*gf.RW+nx]; cand < v {
					v = cand
				}
			}
		}
	}
	return v
}

// SampleProfile returns the travel time for a specific locomotion profile (0=tracked, 1=wheeled, 2=robot)
// and player side (0=Blue HQ0, 1=Red HQ1).
func (gf *gmGeodesicField) SampleProfile(profIdx, side int, pt vec.Vec2) float64 {
	if profIdx < 0 || profIdx >= gmNumMobilityProfiles {
		profIdx = gmMobTracked
	}
	if side == 1 {
		return gf.sampleGrid(gf.D1[profIdx], pt)
	}
	return gf.sampleGrid(gf.D0[profIdx], pt)
}

// IsReachable reports whether pt is reachable by main tracked units (and wheeled units when
// wheeled can reach dry land) from both HQ0 and HQ1, matching Validate's universal reachability.
func (gf *gmGeodesicField) IsReachable(pt vec.Vec2) bool {
	if gf == nil {
		return true
	}
	t0 := gf.sampleGrid(gf.D0[gmMobTracked], pt)
	t1 := gf.sampleGrid(gf.D1[gmMobTracked], pt)
	if t0 >= 1e5 || t1 >= 1e5 {
		return false
	}
	w0 := gf.sampleGrid(gf.D0[gmMobWheeled], pt)
	w1 := gf.sampleGrid(gf.D1[gmMobWheeled], pt)
	return w0 < 1e5 && w1 < 1e5
}

// SamplePair computes the multi-class blended travel times (t0, t1) from HQ0 and HQ1.
// If tracked units cannot reach pt from either HQ, ok is false.
// If an auxiliary profile (e.g. wheeled on marsh/swamp) is blocked for BOTH sides, it is
// excluded from the blend; if blocked for ONLY ONE side, the blocked side receives an
// asymmetric mobility penalty reflecting that only the opponent can send that class there.
func (gf *gmGeodesicField) SamplePair(pt vec.Vec2) (float64, float64, bool) {
	tr0 := gf.sampleGrid(gf.D0[gmMobTracked], pt)
	tr1 := gf.sampleGrid(gf.D1[gmMobTracked], pt)
	if tr0 >= 1e5 || tr1 >= 1e5 {
		return 1e9, 1e9, false
	}

	var sum0, sum1, wSum float64
	for p := 0; p < gmNumMobilityProfiles; p++ {
		w := gf.Profiles[p].Weight
		v0 := gf.sampleGrid(gf.D0[p], pt)
		v1 := gf.sampleGrid(gf.D1[p], pt)
		ok0 := v0 < 1e5
		ok1 := v1 < 1e5
		if ok0 && ok1 {
			sum0 += w * v0
			sum1 += w * v1
			wSum += w
		} else if ok0 && !ok1 {
			// Side 0 can reach with this class, Side 1 cannot -> real asymmetric disadvantage!
			pen1 := math.Max(v0*1.85, tr1*1.60)
			sum0 += w * v0
			sum1 += w * pen1
			wSum += w
		} else if !ok0 && ok1 {
			pen0 := math.Max(v1*1.85, tr0*1.60)
			sum0 += w * pen0
			sum1 += w * v1
			wSum += w
		}
		// If neither side can reach with this profile (e.g. wheeled in deep marsh), skip cleanly.
	}
	if wSum <= 0 {
		return tr0, tr1, true
	}
	return sum0 / wSum, sum1 / wSum, true
}

// gmObjectiveTargets holds post-road geodesic equalization targets passed from Stage 7.5 into Stage 8.
type gmObjectiveTargets struct {
	// Preferred nudge direction for HQ0/HQ1 within their own dry terrace to equalize early expansion rings.
	HQ0PrefDir vec.Vec2
	HQ1PrefDir vec.Vec2
	HQ0Bias    float64 // >0 means pull HQ closer to early flags, <0 means push slightly back
	HQ1Bias    float64

	// Per-zone factory placement targets (indexed by zone ID).
	HasFactoryTarget []bool
	FactorySide      []int     // 0=Blue, 1=Red, 2=Contested
	FactoryTargetOwn []float64 // target travel time from own HQ (or midpoint for contested)
	FactoryTargetOpp []float64 // target travel time from opponent HQ

	// Per-zone flag placement targets (indexed by zone ID).
	HasFlagTarget []bool
	FlagSide      []int     // 0=Blue, 1=Red, 2=Contested
	FlagTargetT   []float64 // target arrival time from owning HQ (for contested: minimize |t0-t1|)
}

// gmZoneHasRoadNear checks whether a zone hub lies within rad world units of a constructed road.
func gmZoneHasRoadNear(rn *gmRoadNetwork, sw, sh int, hub vec.Vec2, rad float64) bool {
	if rn == nil || len(rn.RoadMask2u) == 0 || sw <= 0 || sh <= 0 {
		return false
	}
	rCells := int(math.Ceil(rad / 2.0))
	cx := clampInt(int(hub.X)/2, 0, sw-1)
	cy := clampInt(int(hub.Y)/2, 0, sh-1)
	for dy := -rCells; dy <= rCells; dy += 2 {
		ny := cy + dy
		if ny < 0 || ny >= sh {
			continue
		}
		row := ny * sw
		for dx := -rCells; dx <= rCells; dx += 2 {
			nx := cx + dx
			if nx < 0 || nx >= sw {
				continue
			}
			if rn.RoadMask2u[row+nx] != 0 {
				return true
			}
		}
	}
	return false
}

// desiredGeomorphFactoryCount computes the calibrated neutral factory count for a map.
func desiredGeomorphFactoryCount(numNeutral int, p GenerateParams) int {
	if numNeutral <= 0 {
		return 0
	}
	target := p.FactoryCount
	if target <= 0 {
		frac := vec.Lerp(0.18, 0.72, p.EconomyRichness)
		target = int(math.Round(float64(numNeutral) * frac))
		target = clampInt(target, 2, minInt(numNeutral, 10))
		if target > 2 && target%2 == 1 {
			if p.EconomyRichness >= 0.55 && target+1 <= numNeutral {
				target++
			} else {
				target--
			}
		}
	}
	return clampInt(target, 1, numNeutral)
}

// matchBalancedZonePairs finds the optimal disjoint matching of kPairs (blue, red) zone pairs
// minimizing BOTH own-HQ and cross-map relative travel-time deltas, with a gentle road-hub bonus.
func matchBalancedZonePairs(
	blueSide, redSide []int,
	t0, t1 []float64,
	roadConnected []bool,
	kPairs int,
) [][2]int {
	if kPairs <= 0 || len(blueSide) == 0 || len(redSide) == 0 {
		return nil
	}
	kPairs = minInt(kPairs, minInt(len(blueSide), len(redSide)))

	pairCost := func(bz, rz int) float64 {
		bOwn, bOpp := t0[bz], t1[bz]
		rOwn, rOpp := t1[rz], t0[rz]
		relOwn := math.Abs(bOwn-rOwn) / (0.5*(bOwn+rOwn) + 80.0)
		relOpp := math.Abs(bOpp-rOpp) / (0.5*(bOpp+rOpp) + 80.0)
		maxRel := math.Max(relOwn, relOpp)
		c := relOwn*3.6 + relOpp*2.4 + math.Max(0, maxRel-0.08)*4.0
		// Slight preference for accessible hubs rather than extreme corners, and road-connected hubs
		c += 0.00012 * (bOwn + rOwn)
		if roadConnected != nil {
			if !roadConnected[bz] {
				c += 0.045
			}
			if !roadConnected[rz] {
				c += 0.045
			}
		}
		return c
	}

	// For typical zone counts (<= 12 per side, kPairs <= 4), exact branch-and-bound finds the
	// global optimum in < 0.05 ms! Fall back to greedy if larger.
	if len(blueSide) <= 12 && len(redSide) <= 12 && kPairs <= 4 {
		bestCost := math.Inf(1)
		bestPairs := make([][2]int, 0, kPairs)
		curPairs := make([][2]int, 0, kPairs)
		usedR := make([]bool, len(redSide))

		var dfs func(biStart, picked int, accCost float64)
		dfs = func(biStart, picked int, accCost float64) {
			if accCost >= bestCost {
				return
			}
			if picked == kPairs {
				bestCost = accCost
				bestPairs = append(bestPairs[:0], curPairs...)
				return
			}
			remNeed := kPairs - picked
			if len(blueSide)-biStart < remNeed {
				return
			}
			for bi := biStart; bi <= len(blueSide)-remNeed; bi++ {
				bz := blueSide[bi]
				for ri, rz := range redSide {
					if usedR[ri] {
						continue
					}
					pc := pairCost(bz, rz)
					if accCost+pc >= bestCost {
						continue
					}
					usedR[ri] = true
					curPairs = append(curPairs, [2]int{bz, rz})
					dfs(bi+1, picked+1, accCost+pc)
					curPairs = curPairs[:len(curPairs)-1]
					usedR[ri] = false
				}
			}
		}
		dfs(0, 0, 0)
		if len(bestPairs) > 0 {
			return bestPairs
		}
	}

	// Greedy fallback for huge zone counts.
	usedB := make([]bool, len(blueSide))
	usedR := make([]bool, len(redSide))
	out := make([][2]int, 0, kPairs)
	for k := 0; k < kPairs; k++ {
		bestBI, bestRI := -1, -1
		bestC := math.Inf(1)
		for bi, bz := range blueSide {
			if usedB[bi] {
				continue
			}
			for ri, rz := range redSide {
				if usedR[ri] {
					continue
				}
				if c := pairCost(bz, rz); c < bestC {
					bestC = c
					bestBI, bestRI = bi, ri
				}
			}
		}
		if bestBI < 0 || bestRI < 0 {
			break
		}
		usedB[bestBI] = true
		usedR[bestRI] = true
		out = append(out, [2]int{blueSide[bestBI], redSide[bestRI]})
	}
	return out
}

// rebalancePostRoadObjectives evaluates the exact post-road multi-class geodesic field,
// optionally re-pairs neutral factories onto the highest-parity reachable zones, and computes
// continuous geodesic placement targets for HQs, Factories, and Flags in Stage 8.
func rebalancePostRoadObjectives(
	zl *gmZoneLayout,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	gf *gmGeodesicField,
	p GenerateParams,
	rng *splitMixRNG,
	reassignFactories bool,
) *gmObjectiveTargets {
	n := len(zl.Zones)
	tgt := &gmObjectiveTargets{
		HasFactoryTarget: make([]bool, n),
		FactorySide:      make([]int, n),
		FactoryTargetOwn: make([]float64, n),
		FactoryTargetOpp: make([]float64, n),
		HasFlagTarget:    make([]bool, n),
		FlagSide:         make([]int, n),
		FlagTargetT:      make([]float64, n),
	}
	if n < 3 || gf == nil {
		return tgt
	}

	t0 := make([]float64, n)
	t1 := make([]float64, n)
	reachable := make([]bool, n)
	roadConn := make([]bool, n)
	neutral := make([]int, 0, n)

	for zi, z := range zl.Zones {
		if z.HomePlayer >= 0 {
			continue
		}
		d0, d1, ok := gf.SamplePair(z.HubPos)
		t0[zi], t1[zi], reachable[zi] = d0, d1, ok
		roadConn[zi] = gmZoneHasRoadNear(rn, gt.SW, gt.SH, z.HubPos, 32.0)
		if ok {
			neutral = append(neutral, zi)
		}
	}
	if len(neutral) == 0 {
		return tgt
	}

	// Partition reachable neutral zones using the exact same 0.92 threshold as evaluateRealTerrainFairness.
	var blueSide, redSide, midSide []int
	for _, zi := range neutral {
		if t0[zi] < t1[zi]*0.92 {
			blueSide = append(blueSide, zi)
		} else if t1[zi] < t0[zi]*0.92 {
			redSide = append(redSide, zi)
		} else {
			midSide = append(midSide, zi)
		}
	}

	// Sort midSide by closeness to true 50/50 parity.
	sort.Slice(midSide, func(i, j int) bool {
		di := math.Abs(t0[midSide[i]]-t1[midSide[i]]) / (0.5*(t0[midSide[i]]+t1[midSide[i]]) + 80.0)
		dj := math.Abs(t0[midSide[j]]-t1[midSide[j]]) / (0.5*(t0[midSide[j]]+t1[midSide[j]]) + 80.0)
		return di < dj
	})

	// 1. Optional post-road multi-facility sector assignment via explicit probability tables!
	//
	// Table A — Factory Sector Co-Location Probabilities (every factory is 1 larger building):
	//   30% Factory only
	//   30% Factory + Local Power Supply (+6/s, 1 building)
	//   20% Factory + Repair Facility (2 simultaneous bays, 1 building)
	//   12% Factory + Local Power Supply (+6/s) + Repair Facility
	//    8% Factory + Radar Station (220u, 1 building)
	//
	// Table B — Non-Factory Sector Archetype Probabilities (Open/Elevated vs Town/Hub terrain):
	//   Standalone Radar Station (1 bldg):       36% open/elevated  |   8% town/hub
	//   Standalone Power Plant (2-3 bldgs):      18% open/elevated  |  12% town/hub
	//   Standalone Repair Facility (1 bldg):     10% open/elevated  |  14% town/hub
	//   Bonus Factory Hub (rolls Table A):        6% open/elevated  |  22% town/hub
	//   Local Power Supply + Repair Outpost:      6% open/elevated  |  12% town/hub
	//   Plain Flag Sector:                       24% open/elevated  |  32% town/hub
	//
	// PowerOutput is stamped directly onto each Power Supply / Standalone Power Plant in map.json
	// at generation time (not derived from map size at runtime).
	var matchedPairs [][2]int
	var contestedFacs []int
	if reassignFactories {
		target := desiredGeomorphFactoryCount(len(neutral), p)
		for i := range zl.Zones {
			zl.Zones[i].HasFactory = false
			zl.Zones[i].FactoryKind = ""
			zl.Zones[i].Facilities = nil
		}

		// Score terrain openness & elevation for every neutral sector so Standalone Radars strongly
		// favor open/elevated ground!
		neutralElevs := make([]float64, 0, len(neutral))
		zoneElev := make([]float64, n)
		for _, zi := range neutral {
			hx := clampInt(int(math.Round(zl.Zones[zi].HubPos.X)), 0, gt.W-1)
			hy := clampInt(int(math.Round(zl.Zones[zi].HubPos.Y)), 0, gt.H-1)
			h := float64(gt.Heights[hy*gt.W+hx])
			zoneElev[zi] = h
			neutralElevs = append(neutralElevs, h)
		}
		sort.Float64s(neutralElevs)
		medianElev := gt.WaterLevel + 4.0
		if len(neutralElevs) > 0 {
			medianElev = neutralElevs[len(neutralElevs)/2]
		}
		isOpenElevated := func(zi int) bool {
			return zl.Zones[zi].PlannedBuildings <= 1 || zoneElev[zi] >= medianElev+1.5
		}

		makeLocalPower := func() gmSectorFacilityPlan {
			return gmSectorFacilityPlan{
				Kind:        mapfmt.FacilityPowerStation,
				Standalone:  false,
				PowerOutput: 6.0,
				Modules:     1,
			}
		}
		rollStandalonePower := func() gmSectorFacilityPlan {
			// Standalone Power Plants have 2-3 buildings and generate substantially more energy
			// (explicit map-defined PowerOutput stamped into map.json).
			if rng.Float64() < 0.55 {
				return gmSectorFacilityPlan{
					Kind:        mapfmt.FacilityPowerStation,
					Standalone:  true,
					PowerOutput: 20.0,
					Modules:     3,
				}
			}
			return gmSectorFacilityPlan{
				Kind:        mapfmt.FacilityPowerStation,
				Standalone:  true,
				PowerOutput: 14.0,
				Modules:     2,
			}
		}
		makeRepair := func() gmSectorFacilityPlan {
			return gmSectorFacilityPlan{Kind: mapfmt.FacilityRepair, Modules: 1}
		}
		makeRadar := func(standalone bool) gmSectorFacilityPlan {
			return gmSectorFacilityPlan{Kind: mapfmt.FacilityRadar, Standalone: standalone, Modules: 1}
		}

		// Table A: roll co-located support facilities for a Factory sector.
		rollFactoryCombo := func(facKind string) []gmSectorFacilityPlan {
			base := []gmSectorFacilityPlan{{Kind: facKind, Modules: 1}}
			r := rng.Float64()
			switch {
			case r < 0.30:
				return base
			case r < 0.60:
				return append(base, makeLocalPower())
			case r < 0.80:
				return append(base, makeRepair())
			case r < 0.92:
				return append(base, makeLocalPower(), makeRepair())
			default:
				return append(base, makeRadar(false))
			}
		}

		// Table B: roll archetype for a non-factory sector based on open/elevated vs town/hub terrain.
		rollNonFactoryCombo := func(openTerrain bool, nextBonusRobot bool) (plans []gmSectorFacilityPlan, isFac bool, facShortKind string, standaloneRadar bool) {
			r := rng.Float64()
			if openTerrain {
				switch {
				case r < 0.36:
					return []gmSectorFacilityPlan{makeRadar(true)}, false, "", true
				case r < 0.54:
					return []gmSectorFacilityPlan{rollStandalonePower()}, false, "", false
				case r < 0.64:
					return []gmSectorFacilityPlan{makeRepair()}, false, "", false
				case r < 0.70:
					fk, sk := mapfmt.FacilityVehicleFactory, "vehicle"
					if nextBonusRobot {
						fk, sk = mapfmt.FacilityRobotFactory, "robot"
					}
					return rollFactoryCombo(fk), true, sk, false
				case r < 0.76:
					return []gmSectorFacilityPlan{makeLocalPower(), makeRepair()}, false, "", false
				default:
					return nil, false, "", false
				}
			}
			// Town / road-hub terrain weights
			switch {
			case r < 0.08:
				return []gmSectorFacilityPlan{makeRadar(true)}, false, "", true
			case r < 0.20:
				return []gmSectorFacilityPlan{rollStandalonePower()}, false, "", false
			case r < 0.34:
				return []gmSectorFacilityPlan{makeRepair()}, false, "", false
			case r < 0.56:
				fk, sk := mapfmt.FacilityVehicleFactory, "vehicle"
				if nextBonusRobot {
					fk, sk = mapfmt.FacilityRobotFactory, "robot"
				}
				return rollFactoryCombo(fk), true, sk, false
			case r < 0.68:
				return []gmSectorFacilityPlan{makeLocalPower(), makeRepair()}, false, "", false
			default:
				return nil, false, "", false
			}
		}

		clonePlans := func(src []gmSectorFacilityPlan) []gmSectorFacilityPlan {
			if len(src) == 0 {
				return nil
			}
			return append([]gmSectorFacilityPlan(nil), src...)
		}

		applyPlanToZone := func(zi int, plans []gmSectorFacilityPlan, isFac bool, facShortKind string, standaloneRadar bool) {
			zl.Zones[zi].Facilities = clonePlans(plans)
			if isFac {
				zl.Zones[zi].HasFactory = true
				zl.Zones[zi].FactoryKind = facShortKind
				if p.CityAmount >= 0.15 && zl.Zones[zi].PlannedBuildings < 2 {
					zl.Zones[zi].PlannedBuildings = 2
				}
			}
			if standaloneRadar {
				// Keep standalone open-terrain Radar Stations cleanly out in open ground.
				zl.Zones[zi].PlannedBuildings = 0
			}
		}

		usedZone := make([]bool, n)
		wantPairs := minInt(target/2, minInt(len(blueSide), len(redSide)))
		matchedPairs = matchBalancedZonePairs(blueSide, redSide, t0, t1, roadConn, wantPairs)

		placed := 0
		for k, pr := range matchedPairs {
			kind := "vehicle"
			fKind := mapfmt.FacilityVehicleFactory
			if k%2 == 1 {
				kind = "robot"
				fKind = mapfmt.FacilityRobotFactory
			} else if k == 0 && len(matchedPairs) == 1 && rng.Chance(0.35) {
				kind = "robot"
				fKind = mapfmt.FacilityRobotFactory
			}
			combo := rollFactoryCombo(fKind)
			bi, ri := pr[0], pr[1]
			applyPlanToZone(bi, combo, true, kind, false)
			applyPlanToZone(ri, combo, true, kind, false)
			usedZone[bi] = true
			usedZone[ri] = true
			placed += 2
		}

		// Fill remaining core factory slots strictly in contested central zones.
		for _, mi := range midSide {
			if placed >= target {
				break
			}
			kind := "vehicle"
			fKind := mapfmt.FacilityVehicleFactory
			if placed%2 == 1 {
				kind = "robot"
				fKind = mapfmt.FacilityRobotFactory
			}
			combo := rollFactoryCombo(fKind)
			applyPlanToZone(mi, combo, true, kind, false)
			usedZone[mi] = true
			contestedFacs = append(contestedFacs, mi)
			placed++
		}

		// Zero-factory guard: ensure at least 1-2 factories exist whenever neutral zones exist.
		if placed == 0 {
			byBal := append([]int(nil), neutral...)
			sort.Slice(byBal, func(i, j int) bool {
				return math.Abs(t0[byBal[i]]-t1[byBal[i]]) < math.Abs(t0[byBal[j]]-t1[byBal[j]])
			})
			cnt := minInt(len(byBal), 2)
			for i := 0; i < cnt; i++ {
				zi := byBal[i]
				applyPlanToZone(zi, rollFactoryCombo(mapfmt.FacilityVehicleFactory), true, "vehicle", false)
				usedZone[zi] = true
				contestedFacs = append(contestedFacs, zi)
			}
		}

		filterFree := func(in []int) []int {
			out := make([]int, 0, len(in))
			for _, zi := range in {
				if !usedZone[zi] {
					out = append(out, zi)
				}
			}
			return out
		}
		registerPairTargets := func(bi, ri int) {
			sharedOwn := 0.5 * (t0[bi] + t1[ri])
			sharedOpp := 0.5 * (t1[bi] + t0[ri])
			tgt.HasFactoryTarget[bi] = true
			tgt.FactorySide[bi] = 0
			tgt.FactoryTargetOwn[bi] = sharedOwn
			tgt.FactoryTargetOpp[bi] = sharedOpp
			tgt.HasFactoryTarget[ri] = true
			tgt.FactorySide[ri] = 1
			tgt.FactoryTargetOwn[ri] = sharedOwn
			tgt.FactoryTargetOpp[ri] = sharedOpp
		}
		registerContestedTarget := func(zi int) {
			midT := 0.5 * (t0[zi] + t1[zi])
			tgt.HasFactoryTarget[zi] = true
			tgt.FactorySide[zi] = 2
			tgt.FactoryTargetOwn[zi] = midT
			tgt.FactoryTargetOpp[zi] = midT
		}

		// 1B. Guarantee at least 1 Standalone Multi-Building Power Plant pair (or 1 contested central
		// Standalone Power Plant on compact maps) so Power-Station economy is always strongly anchored.
		bFree := filterFree(blueSide)
		rFree := filterFree(redSide)
		mFree := filterFree(midSide)
		if len(bFree) > 0 && len(rFree) > 0 {
			pPair := matchBalancedZonePairs(bFree, rFree, t0, t1, roadConn, 1)
			if len(pPair) == 1 {
				sp := []gmSectorFacilityPlan{rollStandalonePower()}
				bi, ri := pPair[0][0], pPair[0][1]
				applyPlanToZone(bi, sp, false, "", false)
				applyPlanToZone(ri, sp, false, "", false)
				usedZone[bi] = true
				usedZone[ri] = true
				registerPairTargets(bi, ri)
			}
		} else if len(mFree) > 0 {
			mi := mFree[0]
			applyPlanToZone(mi, []gmSectorFacilityPlan{rollStandalonePower()}, false, "", false)
			usedZone[mi] = true
			registerContestedTarget(mi)
		}

		// 1C. Roll remaining free mirrored pairs & contested neutral sectors from Table B!
		bFree = filterFree(blueSide)
		rFree = filterFree(redSide)
		bonusIdx := 0
		if kRem := minInt(len(bFree), len(rFree)); kRem > 0 {
			remPairs := matchBalancedZonePairs(bFree, rFree, t0, t1, roadConn, kRem)
			for _, pr := range remPairs {
				bi, ri := pr[0], pr[1]
				openPair := isOpenElevated(bi) || isOpenElevated(ri)
				plans, isFac, shortKind, isStandaloneRad := rollNonFactoryCombo(openPair, bonusIdx%2 == 1)
				if len(plans) > 0 {
					applyPlanToZone(bi, plans, isFac, shortKind, isStandaloneRad)
					applyPlanToZone(ri, plans, isFac, shortKind, isStandaloneRad)
					registerPairTargets(bi, ri)
					if isFac {
						matchedPairs = append(matchedPairs, pr)
						bonusIdx++
					}
				}
				usedZone[bi] = true
				usedZone[ri] = true
			}
		}
		for _, zi := range neutral {
			if usedZone[zi] {
				continue
			}
			plans, isFac, shortKind, isStandaloneRad := rollNonFactoryCombo(isOpenElevated(zi), bonusIdx%2 == 1)
			if len(plans) > 0 {
				applyPlanToZone(zi, plans, isFac, shortKind, isStandaloneRad)
				registerContestedTarget(zi)
				if isFac {
					contestedFacs = append(contestedFacs, zi)
					bonusIdx++
				}
			}
			usedZone[zi] = true
		}

		// 1D. Soft minimum guarantees on medium+ maps (>= 6 neutral sectors):
		// ensure at least 1 Standalone Radar (preferring highest/most open plain sector) and 1 Repair Facility exist.
		countKind := func(kind string) int {
			c := 0
			for _, zi := range neutral {
				for _, fp := range zl.Zones[zi].Facilities {
					if fp.Kind == kind {
						c++
					}
				}
			}
			return c
		}
		if len(neutral) >= 6 && countKind(mapfmt.FacilityRadar) == 0 {
			// Pass 1: promote the highest/most open plain sector to a Standalone Radar Station.
			bestZ := -1
			bestScore := -1e9
			for _, zi := range neutral {
				if len(zl.Zones[zi].Facilities) > 0 {
					continue
				}
				sc := zoneElev[zi]*2.0 - float64(zl.Zones[zi].PlannedBuildings)*4.0 - math.Abs(t0[zi]-t1[zi])*0.01
				if sc > bestScore {
					bestScore = sc
					bestZ = zi
				}
			}
			// Pass 2: if every sector already rolled a facility, convert the most open/elevated
			// non-factory, non-standalone-power sector into a Standalone Radar Station.
			if bestZ < 0 {
				for _, zi := range neutral {
					if zl.Zones[zi].HasFactory {
						continue
					}
					hasStandalonePow := false
					for _, fp := range zl.Zones[zi].Facilities {
						if fp.Kind == mapfmt.FacilityPowerStation && fp.Standalone {
							hasStandalonePow = true
							break
						}
					}
					if hasStandalonePow {
						continue
					}
					sc := zoneElev[zi]*2.0 - float64(zl.Zones[zi].PlannedBuildings)*4.0 - math.Abs(t0[zi]-t1[zi])*0.01
					if sc > bestScore {
						bestScore = sc
						bestZ = zi
					}
				}
			}
			if bestZ >= 0 {
				applyPlanToZone(bestZ, []gmSectorFacilityPlan{makeRadar(true)}, false, "", true)
				registerContestedTarget(bestZ)
			} else if len(neutral) > 0 {
				// Pass 3 (tiny/all-core fallback): co-locate a Radar on the most open neutral sector.
				bestZ = neutral[0]
				for _, zi := range neutral {
					if zoneElev[zi] > zoneElev[bestZ] {
						bestZ = zi
					}
				}
				zl.Zones[bestZ].Facilities = append(zl.Zones[bestZ].Facilities, makeRadar(false))
			}
		}
		if len(neutral) >= 6 && countKind(mapfmt.FacilityRepair) == 0 {
			// Attach a Repair Facility to the first factory sector pair (or a contested factory).
			if len(matchedPairs) > 0 {
				bi, ri := matchedPairs[0][0], matchedPairs[0][1]
				zl.Zones[bi].Facilities = append(zl.Zones[bi].Facilities, makeRepair())
				zl.Zones[ri].Facilities = append(zl.Zones[ri].Facilities, makeRepair())
			} else if len(contestedFacs) > 0 {
				zi := contestedFacs[0]
				zl.Zones[zi].Facilities = append(zl.Zones[zi].Facilities, makeRepair())
			}
		}
	} else {
		// Reconstruct current factory pairing for target equalization after HQs are seated.
		var curBlue, curRed []int
		for _, zi := range neutral {
			if !zl.Zones[zi].HasFactory {
				continue
			}
			if t0[zi] < t1[zi]*0.92 {
				curBlue = append(curBlue, zi)
			} else if t1[zi] < t0[zi]*0.92 {
				curRed = append(curRed, zi)
			} else {
				contestedFacs = append(contestedFacs, zi)
			}
		}
		matchedPairs = matchBalancedZonePairs(curBlue, curRed, t0, t1, nil, minInt(len(curBlue), len(curRed)))
	}

	// Set exact factory placement targets for every matched pair & contested factory!
	for _, pr := range matchedPairs {
		bi, ri := pr[0], pr[1]
		sharedOwn := 0.5 * (t0[bi] + t1[ri])
		sharedOpp := 0.5 * (t1[bi] + t0[ri])
		tgt.HasFactoryTarget[bi] = true
		tgt.FactorySide[bi] = 0
		tgt.FactoryTargetOwn[bi] = sharedOwn
		tgt.FactoryTargetOpp[bi] = sharedOpp

		tgt.HasFactoryTarget[ri] = true
		tgt.FactorySide[ri] = 1
		tgt.FactoryTargetOwn[ri] = sharedOwn
		tgt.FactoryTargetOpp[ri] = sharedOpp
	}
	for _, mi := range contestedFacs {
		midT := 0.5 * (t0[mi] + t1[mi])
		tgt.HasFactoryTarget[mi] = true
		tgt.FactorySide[mi] = 2
		tgt.FactoryTargetOwn[mi] = midT
		tgt.FactoryTargetOpp[mi] = midT
	}

	// 2. Compute HQ nudge directions + Flag arrival-time equalization targets!
	blueByT0 := append([]int(nil), neutral...)
	sort.Slice(blueByT0, func(i, j int) bool { return t0[blueByT0[i]] < t0[blueByT0[j]] })
	redByT1 := append([]int(nil), neutral...)
	sort.Slice(redByT1, func(i, j int) bool { return t1[redByT1[i]] < t1[redByT1[j]] })

	kEarly := minInt(3, len(neutral))
	if kEarly > 0 {
		var sumB, sumR float64
		var dirB, dirR vec.Vec2
		hq0Hub := zl.Zones[zl.HQ0].HubPos
		hq1Hub := zl.Zones[zl.HQ1].HubPos
		for i := 0; i < kEarly; i++ {
			sumB += t0[blueByT0[i]]
			sumR += t1[redByT1[i]]
			dirB = dirB.Add(zl.Zones[blueByT0[i]].HubPos.Sub(hq0Hub).Norm())
			dirR = dirR.Add(zl.Zones[redByT1[i]].HubPos.Sub(hq1Hub).Norm())
		}
		if dirB.LenSq() > 1e-4 {
			tgt.HQ0PrefDir = dirB.Norm()
		}
		if dirR.LenSq() > 1e-4 {
			tgt.HQ1PrefDir = dirR.Norm()
		}
		avgDiff := (sumB - sumR) / float64(kEarly)
		// If Blue's early ring is farther than Red's (avgDiff > 0), pull HQ0 slightly forward (+1)
		// and push HQ1 slightly back (-1), within each HQ's own dry terrace!
		if math.Abs(avgDiff) > 8.0 {
			tgt.HQ0Bias = vec.Clamp(avgDiff/36.0, -1.0, 1.0)
			tgt.HQ1Bias = -tgt.HQ0Bias
		}
	}

	// Pair the top kFlag nearest flags (k=min(5, len(neutral))) so early expansion & reach parity equalize!
	kFlag := minInt(5, len(neutral))
	for i := 0; i < kFlag; i++ {
		bz := blueByT0[i]
		rz := redByT1[i]
		sharedT := 0.5 * (t0[bz] + t1[rz])
		if bz == rz {
			tgt.HasFlagTarget[bz] = true
			tgt.FlagSide[bz] = 2
			tgt.FlagTargetT[bz] = sharedT
			continue
		}
		if !tgt.HasFlagTarget[bz] && t0[bz] <= t1[bz]*1.04 {
			tgt.HasFlagTarget[bz] = true
			tgt.FlagSide[bz] = 0
			tgt.FlagTargetT[bz] = sharedT
		}
		if !tgt.HasFlagTarget[rz] && t1[rz] <= t0[rz]*1.04 {
			tgt.HasFlagTarget[rz] = true
			tgt.FlagSide[rz] = 1
			tgt.FlagTargetT[rz] = sharedT
		}
	}

	// For any contested midline neutral zones not yet assigned a flag target, center them on t0==t1.
	for _, mi := range midSide {
		if !tgt.HasFlagTarget[mi] {
			tgt.HasFlagTarget[mi] = true
			tgt.FlagSide[mi] = 2
			tgt.FlagTargetT[mi] = 0.5 * (t0[mi] + t1[mi])
		}
	}

	return tgt
}
