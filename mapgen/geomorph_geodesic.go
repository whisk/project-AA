package mapgen

import (
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmBlendedSurfaceSlownessSec returns the data-driven blended traversal slowness (seconds per
// world unit, i.e. 1 / speed_u_per_sec) across active mobility profiles for surface surf.
func gmBlendedSurfaceSlownessSec(profs []MobilityProfile, surf uint8) float64 {
	if len(profs) == 0 {
		return 0.11
	}
	baseSlow := 0.11
	{
		var ws, cs float64
		for _, pr := range profs {
			if pr.BaseSpeedUS > 0 {
				cs += pr.BlendWeight * (1.0 / pr.BaseSpeedUS)
				ws += pr.BlendWeight
			}
		}
		if ws > 0 {
			baseSlow = cs / ws
		}
	}

	var wSum, cSum float64
	for _, pr := range profs {
		w := pr.BlendWeight
		var sp float64
		if int(surf) < len(pr.SurfSpeedUS) {
			sp = pr.SurfSpeedUS[surf]
		}
		if sp > 0.05 {
			cSum += w * (1.0 / sp)
			wSum += w
		} else {
			// Blocked for this locomotion/size profile -> heavy detour slowness in Stage-4 macro estimate.
			cSum += w * (baseSlow * 4.2)
			wSum += w
		}
	}
	if wSum <= 0 {
		return baseSlow
	}
	return cSum / wSum
}

// gmGeodesicField stores 4u multi-profile Dijkstra travel-time grids (in REAL SECONDS) from HQ0 and HQ1
// over actual terrain heights, data-driven unit speeds & surface multipliers, hillslope slowdowns,
// shallow wading fords, intact 3D bridges, and (on finalized packages) 2u obstacle/tree clearances.
type gmGeodesicField struct {
	RW, RH      int
	Step        int
	Profiles    []MobilityProfile
	D0          [][]float64
	D1          [][]float64
	SideRatio   float64
	TBaseSec    float64
	HorizonSec  float64
	MeanSpeedUS float64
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
	return computeGeodesicFieldFull(heights, surfaces, bridges, nil, nil, nil, W, H, waterLevel, hq0, hq1, cfg)
}

func computeGeodesicFieldForPackage(
	pkg *mapfmt.MapPackage,
	hq0, hq1 vec.Vec2,
	cfg RefineConfig,
) *gmGeodesicField {
	return computeGeodesicFieldFull(
		pkg.Heights,
		pkg.Surfaces,
		pkg.Meta.Bridges,
		pkg.Meta.Obstacles,
		pkg.Meta.Trees,
		pkg.Meta.Rules,
		pkg.Meta.Width,
		pkg.Meta.Height,
		pkg.Meta.WaterLevel,
		hq0,
		hq1,
		cfg,
	)
}

func computeGeodesicFieldFull(
	heights []float32,
	surfaces []uint8,
	bridges []mapfmt.BridgeSpec,
	obstacles []mapfmt.ObstacleSpec,
	trees []mapfmt.TreeSpec,
	rules *mapfmt.MapRules,
	W, H int,
	waterLevel float64,
	hq0, hq1 vec.Vec2,
	cfg RefineConfig,
) *gmGeodesicField {
	const step = 4
	gd := cfg.ResolvedGameData()
	fcfg := cfg.ResolvedFairnessConfig()
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	rw, rh := W/step, H/step
	profs := BuildMobilityProfiles(gd, rules, cfg, W, H)

	meanSpd := 9.0
	if len(profs) > 0 {
		var ws, invSum float64
		for _, pr := range profs {
			rdSpd := pr.BaseSpeedUS * 0.85
			if int(SurfGround) < len(pr.SurfSpeedUS) && pr.SurfSpeedUS[SurfGround] > 0 {
				rdSpd = pr.SurfSpeedUS[SurfGround]
			}
			if int(SurfRoad) < len(pr.SurfSpeedUS) && pr.SurfSpeedUS[SurfRoad] > 0 {
				rdSpd = 0.55*rdSpd + 0.45*pr.SurfSpeedUS[SurfRoad]
			}
			if rdSpd > 0 {
				invSum += pr.BlendWeight / rdSpd
				ws += pr.BlendWeight
			}
		}
		if ws > 0 && invSum > 0 {
			meanSpd = ws / invSum
		}
	}

	gf := &gmGeodesicField{
		RW:          rw,
		RH:          rh,
		Step:        step,
		Profiles:    profs,
		D0:          make([][]float64, len(profs)),
		D1:          make([][]float64, len(profs)),
		SideRatio:   fcfg.SideOwnershipRatio,
		MeanSpeedUS: meanSpd,
	}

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

	// Precompute 3D intact bridge deck overlay once (0 = no bridge, 1 = highway road deck, 2 = country gravel deck).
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

	hasObs := len(obstacles) > 0 || len(trees) > 0
	costGrid := make([]float64, total)

	for pIdx, prof := range profs {
		var obsClr2u []float64
		if hasObs {
			obsClr2u = buildObstacleClearance2u(sw, sh, obstacles, trees, prof, gd)
		}

		roadSpd := prof.BaseSpeedUS * 0.95
		if int(SurfRoad) < len(prof.SurfSpeedUS) && prof.SurfSpeedUS[SurfRoad] > 0 {
			roadSpd = prof.SurfSpeedUS[SurfRoad]
		}
		gravelSpd := prof.BaseSpeedUS * 0.88
		if int(SurfGravelRoad) < len(prof.SurfSpeedUS) && prof.SurfSpeedUS[SurfGravelRoad] > 0 {
			gravelSpd = prof.SurfSpeedUS[SurfGravelRoad]
		}
		slopeSpan := math.Max(0.05, prof.MaxSlope-prof.GentleMaxSlope)

		for ry := 0; ry < rh; ry++ {
			cy0 := clampInt(ry*2, 0, sh-1)
			cy1 := clampInt(ry*2+1, 0, sh-1)
			for rx := 0; rx < rw; rx++ {
				idx := ry*rw + rx
				if bo := bridgeOverlay[idx]; bo != 0 {
					if bo == 2 {
						costGrid[idx] = 1.0 / math.Max(0.1, gravelSpd)
					} else {
						costGrid[idx] = 1.0 / math.Max(0.1, roadSpd)
					}
					continue
				}

				squeezeMult := 1.0
				if obsClr2u != nil {
					cx0 := clampInt(rx*2, 0, sw-1)
					cx1 := clampInt(rx*2+1, 0, sw-1)
					maxSubClr := math.Max(
						math.Max(obsClr2u[cy0*sw+cx0], obsClr2u[cy0*sw+cx1]),
						math.Max(obsClr2u[cy1*sw+cx0], obsClr2u[cy1*sw+cx1]),
					)
					if maxSubClr < prof.Radius-0.15 {
						costGrid[idx] = 1e6
						continue
					}
					if maxSubClr < prof.Radius+1.25 {
						squeeze := (prof.Radius + 1.25 - maxSubClr) / 1.40
						squeezeMult = 1.0 + 0.55*squeeze*squeeze
					}
				}

				dep := float64(cellDepth[idx])
				if dep > prof.WadeDepth {
					costGrid[idx] = 1e6
					continue
				}
				sl := float64(cellSlope[idx])
				if sl > prof.MaxSlope {
					costGrid[idx] = 1e6
					continue
				}

				surf := cellSurf[idx]
				var spdUS float64
				if surf == SurfWater {
					// Submerged shallow reach (dep <= prof.WadeDepth): traverse over riverbed terrain.
					spdUS = prof.RiverbedSpdUS
				} else if int(surf) < len(prof.SurfSpeedUS) {
					spdUS = prof.SurfSpeedUS[surf]
				} else {
					spdUS = prof.BaseSpeedUS * 0.75
				}
				if dep > 0.04 {
					spdUS *= data.ShallowWaterSpeedScale(dep, prof.WadeDepth)
				}
				if spdUS <= 0.05 {
					costGrid[idx] = 1e6
					continue
				}

				c := (1.0 / spdUS) * squeezeMult
				if sl > prof.GentleMaxSlope {
					ratio := vec.Clamp((sl-prof.GentleMaxSlope)/slopeSpan, 0, 1)
					c *= 1.0 + 0.45*ratio*ratio
				}
				costGrid[idx] = c
			}
		}

		gf.D0[pIdx] = dijkstraRealGridSafe(costGrid, rw, rh, step, hq0)
		gf.D1[pIdx] = dijkstraRealGridSafe(costGrid, rw, rh, step, hq1)
	}

	hqT01, ok01 := gf.SampleDirectedSec(0, hq1, false)
	hqT10, ok10 := gf.SampleDirectedSec(1, hq0, false)
	hqSec := math.Hypot(float64(W), float64(H)) / math.Max(1.0, meanSpd)
	if ok01 && ok10 {
		hqSec = 0.5 * (hqT01 + hqT10)
	}
	_, gf.TBaseSec, gf.HorizonSec = characteristicTimescales(gd, hqSec)
	return gf
}

// dijkstraRealGridSafe wraps dijkstraRealGrid, snapping the start cell to the nearest passable
// cell within a small radius if quantized 4u sampling lands on an edge building/cliff/water cell.
func dijkstraRealGridSafe(costGrid []float64, rw, rh, step int, start vec.Vec2) []float64 {
	sx := clampInt(int(start.X)/step, 0, rw-1)
	sy := clampInt(int(start.Y)/step, 0, rh-1)
	if costGrid[sy*rw+sx] >= 1e5 {
		bestR2 := 1 << 30
		bx, by := sx, sy
		for rad := 1; rad <= 5; rad++ {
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
	if len(grid) == 0 {
		return 1e9
	}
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

// ProfileIndexForLocomotion returns the highest-weight profile index matching loc, or -1 if absent.
func (gf *gmGeodesicField) ProfileIndexForLocomotion(loc data.LocomotionType) int {
	bestIdx := -1
	bestW := -1.0
	for i, pr := range gf.Profiles {
		if pr.Locomotion == loc && pr.BlendWeight > bestW {
			bestW = pr.BlendWeight
			bestIdx = i
		}
	}
	return bestIdx
}

// SampleLocomotionSec returns the weighted travel time in seconds for locomotion type loc and player side (0 or 1).
func (gf *gmGeodesicField) SampleLocomotionSec(loc data.LocomotionType, side int, pt vec.Vec2) float64 {
	var sum, wSum float64
	for i, pr := range gf.Profiles {
		if pr.Locomotion != loc {
			continue
		}
		var v float64
		if side == 1 {
			v = gf.sampleGrid(gf.D1[i], pt)
		} else {
			v = gf.sampleGrid(gf.D0[i], pt)
		}
		if v < 1e5 {
			w := math.Max(1e-3, pr.BlendWeight)
			sum += w * v
			wSum += w
		}
	}
	if wSum <= 0 {
		return 1e9
	}
	return sum / wSum
}

// FastestEarlySpeedUS returns the fastest road cruise speed (u/s) among active early-expansion profiles.
func (gf *gmGeodesicField) FastestEarlySpeedUS() float64 {
	best := 10.0
	if gf == nil {
		return best
	}
	found := false
	for _, pr := range gf.Profiles {
		if pr.EarlyWeight <= 0 && len(gf.Profiles) > 1 {
			continue
		}
		sp := pr.BaseSpeedUS
		if int(SurfRoad) < len(pr.SurfSpeedUS) && pr.SurfSpeedUS[SurfRoad] > sp {
			sp = pr.SurfSpeedUS[SurfRoad]
		}
		if !found || sp > best {
			best = sp
			found = true
		}
	}
	return best
}

// IsReachable reports whether pt is reachable from both HQ0 and HQ1 by every active locomotion type
// present in GameData, guaranteeing HQs, Factories, and Flags never land on isolated islands or swamps.
func (gf *gmGeodesicField) IsReachable(pt vec.Vec2) bool {
	if gf == nil || len(gf.Profiles) == 0 {
		return true
	}
	for _, loc := range data.AllMobileLocomotions {
		hasLoc := false
		locReach := false
		for i, pr := range gf.Profiles {
			if pr.Locomotion != loc {
				continue
			}
			hasLoc = true
			if gf.sampleGrid(gf.D0[i], pt) < 1e5 && gf.sampleGrid(gf.D1[i], pt) < 1e5 {
				locReach = true
				break
			}
		}
		if hasLoc && !locReach {
			return false
		}
	}
	return true
}

func (gf *gmGeodesicField) coreReferenceTimes(pt vec.Vec2) (ref0, ref1 float64, ok bool) {
	if gf == nil || len(gf.Profiles) == 0 {
		return 0, 0, false
	}
	// Require at least one tracked combat profile (or highest-combat-weight profile if no tracked units exist)
	// to reach pt from both sides.
	hasTracked := false
	var tSum0, tSum1, tW float64
	bestFallbackIdx := 0
	for i, pr := range gf.Profiles {
		if pr.CombatWeight > gf.Profiles[bestFallbackIdx].CombatWeight {
			bestFallbackIdx = i
		}
		if pr.Locomotion == data.LocomotionTracks {
			hasTracked = true
			v0 := gf.sampleGrid(gf.D0[i], pt)
			v1 := gf.sampleGrid(gf.D1[i], pt)
			if v0 < 1e5 && v1 < 1e5 {
				w := math.Max(1e-3, pr.CombatWeight)
				tSum0 += w * v0
				tSum1 += w * v1
				tW += w
			}
		}
	}
	if hasTracked {
		if tW <= 0 {
			return 1e9, 1e9, false
		}
		return tSum0 / tW, tSum1 / tW, true
	}
	v0 := gf.sampleGrid(gf.D0[bestFallbackIdx], pt)
	v1 := gf.sampleGrid(gf.D1[bestFallbackIdx], pt)
	if v0 >= 1e5 || v1 >= 1e5 {
		return 1e9, 1e9, false
	}
	return v0, v1, true
}

// SampleDirectedSec returns the weighted travel time in seconds from side (0=Blue HQ0, 1=Red HQ1) to pt.
func (gf *gmGeodesicField) SampleDirectedSec(side int, pt vec.Vec2, early bool) (float64, bool) {
	if gf == nil || len(gf.Profiles) == 0 {
		return 0, false
	}
	var sum, wSum float64
	for i, pr := range gf.Profiles {
		w := pr.BlendWeight
		if early {
			w = pr.EarlyWeight
		}
		var v float64
		if side == 1 {
			v = gf.sampleGrid(gf.D1[i], pt)
		} else {
			v = gf.sampleGrid(gf.D0[i], pt)
		}
		if v < 1e5 {
			sum += w * v
			wSum += w
		}
	}
	if wSum <= 0 {
		return 1e9, false
	}
	return sum / wSum, true
}

func (gf *gmGeodesicField) samplePairWeighted(pt vec.Vec2, mode int) (float64, float64, bool) {
	ref0, ref1, ok := gf.coreReferenceTimes(pt)
	if !ok {
		return 1e9, 1e9, false
	}

	var sum0, sum1, wSum float64
	for i, pr := range gf.Profiles {
		w := pr.BlendWeight
		switch mode {
		case 1:
			w = pr.EarlyWeight
		case 2:
			w = pr.CombatWeight
		}
		if w <= 0 {
			continue
		}
		v0 := gf.sampleGrid(gf.D0[i], pt)
		v1 := gf.sampleGrid(gf.D1[i], pt)
		ok0 := v0 < 1e5
		ok1 := v1 < 1e5
		if ok0 && ok1 {
			sum0 += w * v0
			sum1 += w * v1
			wSum += w
		} else if ok0 && !ok1 {
			// Side 0 can deploy this mobility class to pt while Side 1 is blocked -> asymmetric penalty on Side 1!
			pen1 := math.Max(v0*1.85, ref1*1.60)
			sum0 += w * v0
			sum1 += w * pen1
			wSum += w
		} else if !ok0 && ok1 {
			pen0 := math.Max(v1*1.85, ref0*1.60)
			sum0 += w * pen0
			sum1 += w * v1
			wSum += w
		}
		// If neither side can reach pt with this profile (e.g. wheeled inside symmetric marsh), skip cleanly.
	}
	if wSum <= 0 {
		return ref0, ref1, true
	}
	return sum0 / wSum, sum1 / wSum, true
}

// SamplePair returns blended travel times (t0, t1) in seconds from HQ0 and HQ1.
func (gf *gmGeodesicField) SamplePair(pt vec.Vec2) (float64, float64, bool) {
	return gf.samplePairWeighted(pt, 0)
}

// SamplePairEarlySec returns early-expansion weighted travel times (t0, t1) in seconds.
func (gf *gmGeodesicField) SamplePairEarlySec(pt vec.Vec2) (float64, float64, bool) {
	return gf.samplePairWeighted(pt, 1)
}

// SamplePairCombatSec returns sustained-combat weighted travel times (t0, t1) in seconds.
func (gf *gmGeodesicField) SamplePairCombatSec(pt vec.Vec2) (float64, float64, bool) {
	return gf.samplePairWeighted(pt, 2)
}

// gmObjectiveTargets holds post-road geodesic equalization targets and explicit matched sector
// pairings passed from Stage 7.5 into Stage 8 for joint (Blue, Red) pad co-optimization.
type gmObjectiveTargets struct {
	// Preferred nudge direction for HQ0/HQ1 within their own dry terrace to equalize early expansion rings.
	HQ0PrefDir vec.Vec2
	HQ1PrefDir vec.Vec2
	HQ0Bias    float64 // >0 means pull HQ closer to early flags, <0 means push slightly back
	HQ1Bias    float64

	// Per-zone factory/facility placement targets (indexed by zone ID).
	HasFactoryTarget []bool
	FactorySide      []int     // 0=Blue, 1=Red, 2=Contested
	FactoryTargetOwn []float64 // target travel time (seconds) from own HQ (or midpoint for contested)
	FactoryTargetOpp []float64 // target travel time (seconds) from opponent HQ

	// Per-zone flag placement targets (indexed by zone ID).
	HasFlagTarget []bool
	FlagSide      []int     // 0=Blue, 1=Red, 2=Contested
	FlagTargetT   []float64 // target arrival time (seconds) from owning HQ (for contested: minimize |t0-t1|)

	// Explicit matched zone pairs for joint Stage-8 facility & flag co-optimization!
	FacilityPairs    [][2]int // all matched (BlueZone, RedZone) sectors holding factories/power/support
	ContestedFacs    []int    // central contested sectors holding facilities
	AllFlagPairs     [][2]int // optimal disjoint matching across ALL (blueSide, redSide) neutral zones
	MidlineFlagZones []int    // central contested zones + any excess unmatched side zones (seek |e0-e1| -> 0)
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
// minimizing BOTH own-HQ and cross-map relative travel-time deltas (normalized by GameData-derived tBaseSec).
func matchBalancedZonePairs(
	blueSide, redSide []int,
	t0, t1 []float64,
	roadConnected []bool,
	kPairs int,
	tBaseSec float64,
) [][2]int {
	if kPairs <= 0 || len(blueSide) == 0 || len(redSide) == 0 {
		return nil
	}
	if tBaseSec <= 0 {
		tBaseSec = 18.0
	}
	kPairs = minInt(kPairs, minInt(len(blueSide), len(redSide)))

	pairCost := func(bz, rz int) float64 {
		bOwn, bOpp := t0[bz], t1[bz]
		rOwn, rOpp := t1[rz], t0[rz]
		relOwn := math.Abs(bOwn-rOwn) / (0.5*(bOwn+rOwn) + tBaseSec)
		relOpp := math.Abs(bOpp-rOpp) / (0.5*(bOpp+rOpp) + tBaseSec)
		maxRel := math.Max(relOwn, relOpp)
		c := relOwn*3.6 + relOpp*2.4 + math.Max(0, maxRel-0.08)*4.0
		// Slight preference for accessible hubs rather than extreme corners, and road-connected hubs.
		c += 0.010 * ((bOwn + rOwn) / (4.0 * tBaseSec))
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

// rebalancePostRoadObjectives evaluates the exact post-road multi-class geodesic field (in seconds),
// pairs neutral factories/power/support facilities symmetrically across matched zones, and computes
// continuous geodesic placement targets for HQs, Factories, and Flags in Stage 8.
func rebalancePostRoadObjectives(
	zl *gmZoneLayout,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	gf *gmGeodesicField,
	p GenerateParams,
	cfg RefineConfig,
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

	gd := cfg.ResolvedGameData()
	sideRatio := gf.SideRatio
	if sideRatio <= 0 || sideRatio >= 1.0 {
		sideRatio = cfg.ResolvedFairnessConfig().SideOwnershipRatio
	}
	tBase := gf.TBaseSec
	if tBase <= 0 {
		tBase = 18.0
	}

	// Sample BOTH Early-expansion times (flag/power capture) AND Combat-reinforcement times (factory/support)
	// so Stage 7.5/8 optimizes the exact same physical timescales that EvaluateFairness scores!
	e0 := make([]float64, n)
	e1 := make([]float64, n)
	c0 := make([]float64, n)
	c1 := make([]float64, n)
	t0 := make([]float64, n) // effective activation blend: 0.55*early + 0.45*combat
	t1 := make([]float64, n)
	reachable := make([]bool, n)
	roadConn := make([]bool, n)
	neutral := make([]int, 0, n)

	for zi, z := range zl.Zones {
		if z.HomePlayer >= 0 {
			continue
		}
		de0, de1, okE := gf.SamplePairEarlySec(z.HubPos)
		dc0, dc1, okC := gf.SamplePairCombatSec(z.HubPos)
		ok := okE && okC
		if !ok {
			de0, de1, ok = gf.SamplePair(z.HubPos)
			dc0, dc1 = de0, de1
		}
		e0[zi], e1[zi] = de0, de1
		c0[zi], c1[zi] = dc0, dc1
		t0[zi] = 0.55*de0 + 0.45*dc0
		t1[zi] = 0.55*de1 + 0.45*dc1
		reachable[zi] = ok
		roadConn[zi] = gmZoneHasRoadNear(rn, gt.SW, gt.SH, z.HubPos, 32.0)
		if ok {
			neutral = append(neutral, zi)
		}
	}
	if len(neutral) == 0 {
		return tgt
	}

	// Partition reachable neutral zones using the configured SideOwnershipRatio on effective activation time.
	var blueSide, redSide, midSide []int
	isMidZone := make([]bool, n)
	for _, zi := range neutral {
		if t0[zi] < t1[zi]*sideRatio {
			blueSide = append(blueSide, zi)
		} else if t1[zi] < t0[zi]*sideRatio {
			redSide = append(redSide, zi)
		} else {
			midSide = append(midSide, zi)
			isMidZone[zi] = true
		}
	}

	midRelAsym := func(zi int) float64 {
		re := math.Abs(e0[zi]-e1[zi]) / (0.5*(e0[zi]+e1[zi]) + tBase)
		rt := math.Abs(t0[zi]-t1[zi]) / (0.5*(t0[zi]+t1[zi]) + tBase)
		return math.Max(re, rt)
	}

	// Sort midSide by closeness to true 50/50 parity.
	sort.Slice(midSide, func(i, j int) bool {
		return midRelAsym(midSide[i]) < midRelAsym(midSide[j])
	})

	// Derive Power Station energy outputs from GameData structure definitions (power_generator / power_cooling_tower).
	genOut := 6.0
	towerOut := 8.0
	if gd != nil {
		if gDef, ok := gd.Units.Units["power_generator"]; ok && gDef.PowerOutput > 0 {
			genOut = gDef.PowerOutput
		}
		if tDef, ok := gd.Units.Units["power_cooling_tower"]; ok && tDef.PowerOutput > 0 {
			towerOut = tDef.PowerOutput
		}
	}

	var matchedPairs [][2]int
	var allFacilityPairs [][2]int
	var contestedFacs []int
	var allContestedFacilities []int
	addFacilityPair := func(bi, ri int) {
		for _, ex := range allFacilityPairs {
			if (ex[0] == bi && ex[1] == ri) || (ex[0] == ri && ex[1] == bi) {
				return
			}
		}
		allFacilityPairs = append(allFacilityPairs, [2]int{bi, ri})
	}
	addContestedFacility := func(zi int) {
		for _, ex := range allContestedFacilities {
			if ex == zi {
				return
			}
		}
		allContestedFacilities = append(allContestedFacilities, zi)
	}

	if reassignFactories {
		target := desiredGeomorphFactoryCount(len(neutral), p)
		for i := range zl.Zones {
			zl.Zones[i].HasFactory = false
			zl.Zones[i].FactoryKind = ""
			zl.Zones[i].Facilities = nil
		}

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
				PowerOutput: genOut,
				Modules:     1,
			}
		}
		rollStandalonePower := func() gmSectorFacilityPlan {
			if rng.Float64() < 0.55 {
				return gmSectorFacilityPlan{
					Kind:        mapfmt.FacilityPowerStation,
					Standalone:  true,
					PowerOutput: 2.0*genOut + towerOut,
					Modules:     3,
				}
			}
			return gmSectorFacilityPlan{
				Kind:        mapfmt.FacilityPowerStation,
				Standalone:  true,
				PowerOutput: genOut + towerOut,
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
		// allowHighSwing is true for paired side rolls or strictly symmetric dead-center midline sectors
		// so a borderline midline sector never flips a +20/s Standalone Power Plant or Bonus Factory onto one side!
		rollNonFactoryCombo := func(openTerrain, nextBonusRobot, allowHighSwing bool) (plans []gmSectorFacilityPlan, isFac bool, facShortKind string, standaloneRadar bool) {
			r := rng.Float64()
			if openTerrain {
				switch {
				case r < 0.36:
					return []gmSectorFacilityPlan{makeRadar(true)}, false, "", true
				case r < 0.54 && allowHighSwing:
					return []gmSectorFacilityPlan{rollStandalonePower()}, false, "", false
				case r < 0.64:
					return []gmSectorFacilityPlan{makeRepair()}, false, "", false
				case r < 0.70 && allowHighSwing:
					fk, sk := mapfmt.FacilityVehicleFactory, "vehicle"
					if nextBonusRobot {
						fk, sk = mapfmt.FacilityRobotFactory, "robot"
					}
					return rollFactoryCombo(fk), true, sk, false
				case r < 0.76 && allowHighSwing:
					return []gmSectorFacilityPlan{makeLocalPower(), makeRepair()}, false, "", false
				default:
					return nil, false, "", false
				}
			}
			switch {
			case r < 0.08:
				return []gmSectorFacilityPlan{makeRadar(true)}, false, "", true
			case r < 0.20 && allowHighSwing:
				return []gmSectorFacilityPlan{rollStandalonePower()}, false, "", false
			case r < 0.34:
				return []gmSectorFacilityPlan{makeRepair()}, false, "", false
			case r < 0.56 && allowHighSwing:
				fk, sk := mapfmt.FacilityVehicleFactory, "vehicle"
				if nextBonusRobot {
					fk, sk = mapfmt.FacilityRobotFactory, "robot"
				}
				return rollFactoryCombo(fk), true, sk, false
			case r < 0.68 && allowHighSwing:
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
				zl.Zones[zi].PlannedBuildings = 0
			}
		}

		usedZone := make([]bool, n)
		wantPairs := minInt(target/2, minInt(len(blueSide), len(redSide)))
		matchedPairs = matchBalancedZonePairs(blueSide, redSide, t0, t1, roadConn, wantPairs, tBase)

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
			addFacilityPair(bi, ri)
			placed += 2
		}

		// Fill remaining core factory slots strictly in dead-center contested zones (avoiding borderline flip risk).
		for _, mi := range midSide {
			if placed >= target {
				break
			}
			if placed >= 2 && midRelAsym(mi) > 0.045 {
				continue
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
			addContestedFacility(mi)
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
				addContestedFacility(zi)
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
			addFacilityPair(bi, ri)
		}
		registerContestedTarget := func(zi int) {
			midT := 0.5 * (t0[zi] + t1[zi])
			tgt.HasFactoryTarget[zi] = true
			tgt.FactorySide[zi] = 2
			tgt.FactoryTargetOwn[zi] = midT
			tgt.FactoryTargetOpp[zi] = midT
			addContestedFacility(zi)
		}

		// 1B. Guarantee at least 1 Standalone Multi-Building Power Plant pair (or 1 strictly central
		// Standalone Power Plant on compact maps) so Power-Station economy is always anchored symmetrically.
		bFree := filterFree(blueSide)
		rFree := filterFree(redSide)
		mFree := filterFree(midSide)
		if len(bFree) > 0 && len(rFree) > 0 {
			pPair := matchBalancedZonePairs(bFree, rFree, e0, e1, roadConn, 1, tBase)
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

		// 1C. Roll remaining free mirrored pairs & genuinely central midline sectors from Table B!
		bFree = filterFree(blueSide)
		rFree = filterFree(redSide)
		bonusIdx := 0
		var plainBalancedPairs [][2]int
		if kRem := minInt(len(bFree), len(rFree)); kRem > 0 {
			remPairs := matchBalancedZonePairs(bFree, rFree, t0, t1, roadConn, kRem, tBase)
			for _, pr := range remPairs {
				bi, ri := pr[0], pr[1]
				openPair := isOpenElevated(bi) || isOpenElevated(ri)
				plans, isFac, shortKind, isStandaloneRad := rollNonFactoryCombo(openPair, bonusIdx%2 == 1, true)
				if len(plans) > 0 {
					applyPlanToZone(bi, plans, isFac, shortKind, isStandaloneRad)
					applyPlanToZone(ri, plans, isFac, shortKind, isStandaloneRad)
					registerPairTargets(bi, ri)
					if isFac {
						matchedPairs = append(matchedPairs, pr)
						bonusIdx++
					}
				} else {
					plainBalancedPairs = append(plainBalancedPairs, pr)
				}
				usedZone[bi] = true
				usedZone[ri] = true
			}
		}
		for _, zi := range midSide {
			if usedZone[zi] {
				continue
			}
			allowHighSwing := midRelAsym(zi) <= 0.035
			plans, isFac, shortKind, isStandaloneRad := rollNonFactoryCombo(isOpenElevated(zi), bonusIdx%2 == 1, allowHighSwing)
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
		// ensure at least 1 Standalone Radar (paired across balanced highs, or dead-center midline!) and 1 Repair Facility.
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
			placedRadar := false
			// Pass 1: if a plain matched (Blue, Red) open/elevated pair exists, promote the pair to paired Standalone Radars!
			if len(plainBalancedPairs) > 0 {
				bestP := 0
				bestPS := -1e9
				for pi, pr := range plainBalancedPairs {
					sc := (zoneElev[pr[0]]+zoneElev[pr[1]]) - float64(zl.Zones[pr[0]].PlannedBuildings+zl.Zones[pr[1]].PlannedBuildings)*3.0
					if sc > bestPS {
						bestPS = sc
						bestP = pi
					}
				}
				bi, ri := plainBalancedPairs[bestP][0], plainBalancedPairs[bestP][1]
				applyPlanToZone(bi, []gmSectorFacilityPlan{makeRadar(true)}, false, "", true)
				applyPlanToZone(ri, []gmSectorFacilityPlan{makeRadar(true)}, false, "", true)
				registerPairTargets(bi, ri)
				placedRadar = true
			}
			if !placedRadar {
				// Pass 2: promote the most symmetric plain CONTESTED midline sector.
				bestMid := -1
				bestScore := -1e9
				for _, zi := range midSide {
					if len(zl.Zones[zi].Facilities) > 0 {
						continue
					}
					sc := zoneElev[zi]*1.5 - float64(zl.Zones[zi].PlannedBuildings)*4.0 - midRelAsym(zi)*80.0
					if sc > bestScore {
						bestScore = sc
						bestMid = zi
					}
				}
				if bestMid >= 0 {
					applyPlanToZone(bestMid, []gmSectorFacilityPlan{makeRadar(true)}, false, "", true)
					registerContestedTarget(bestMid)
					placedRadar = true
				}
			}
			if !placedRadar {
				// Pass 3: attach paired Radars to the first matched factory pair, or co-locate on a contested central sector.
				if len(matchedPairs) > 0 {
					bi, ri := matchedPairs[0][0], matchedPairs[0][1]
					zl.Zones[bi].Facilities = append(zl.Zones[bi].Facilities, makeRadar(false))
					zl.Zones[ri].Facilities = append(zl.Zones[ri].Facilities, makeRadar(false))
				} else if len(midSide) > 0 {
					zl.Zones[midSide[0]].Facilities = append(zl.Zones[midSide[0]].Facilities, makeRadar(false))
				}
			}
		}
		if len(neutral) >= 6 && countKind(mapfmt.FacilityRepair) == 0 {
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
		var curBlue, curRed []int
		for _, zi := range neutral {
			if !zl.Zones[zi].HasFactory && len(zl.Zones[zi].Facilities) == 0 {
				continue
			}
			if t0[zi] < t1[zi]*sideRatio {
				curBlue = append(curBlue, zi)
			} else if t1[zi] < t0[zi]*sideRatio {
				curRed = append(curRed, zi)
			} else {
				contestedFacs = append(contestedFacs, zi)
				addContestedFacility(zi)
			}
		}
		matchedPairs = matchBalancedZonePairs(curBlue, curRed, t0, t1, nil, minInt(len(curBlue), len(curRed)), tBase)
		for _, pr := range matchedPairs {
			addFacilityPair(pr[0], pr[1])
		}
	}

	tgt.FacilityPairs = allFacilityPairs
	tgt.ContestedFacs = allContestedFacilities

	// Set exact placement targets (in seconds) for every matched facility pair & contested facility!
	for _, pr := range allFacilityPairs {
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
	for _, mi := range allContestedFacilities {
		midT := 0.5 * (t0[mi] + t1[mi])
		tgt.HasFactoryTarget[mi] = true
		tgt.FactorySide[mi] = 2
		tgt.FactoryTargetOwn[mi] = midT
		tgt.FactoryTargetOpp[mi] = midT
	}

	// 2. Compute HQ nudge directions + FULL-MAP Flag pairing targets using early-expansion arrival times (e0, e1)!
	blueByE0 := append([]int(nil), neutral...)
	sort.Slice(blueByE0, func(i, j int) bool { return e0[blueByE0[i]] < e0[blueByE0[j]] })
	redByE1 := append([]int(nil), neutral...)
	sort.Slice(redByE1, func(i, j int) bool { return e1[redByE1[i]] < e1[redByE1[j]] })

	kEarly := minInt(3, len(neutral))
	if kEarly > 0 {
		var sumB, sumR float64
		var dirB, dirR vec.Vec2
		hq0Hub := zl.Zones[zl.HQ0].HubPos
		hq1Hub := zl.Zones[zl.HQ1].HubPos
		for i := 0; i < kEarly; i++ {
			sumB += e0[blueByE0[i]]
			sumR += e1[redByE1[i]]
			dirB = dirB.Add(zl.Zones[blueByE0[i]].HubPos.Sub(hq0Hub).Norm())
			dirR = dirR.Add(zl.Zones[redByE1[i]].HubPos.Sub(hq1Hub).Norm())
		}
		if dirB.LenSq() > 1e-4 {
			tgt.HQ0PrefDir = dirB.Norm()
		}
		if dirR.LenSq() > 1e-4 {
			tgt.HQ1PrefDir = dirR.Norm()
		}
		avgDiffSec := (sumB - sumR) / float64(kEarly)
		equivShiftUnits := avgDiffSec * math.Max(1.0, gf.MeanSpeedUS) * 0.5
		if math.Abs(equivShiftUnits) > 2.5 {
			tgt.HQ0Bias = vec.Clamp(equivShiftUnits/28.0, -1.0, 1.0)
			tgt.HQ1Bias = -tgt.HQ0Bias
		}
	}

	// Build complete disjoint flag pairings across ALL neutral zones:
	//   1) First preserve every FacilityPairs pairing so paired Factories/Power Plants also pair their sector flags!
	//   2) Then optimally pair ALL remaining (blueSide, redSide) zones on early arrival times (e0, e1)!
	//   3) Any remaining neutral zone (contested midline + excess unmatched side zone) targets |e0 - e1| -> 0!
	pairedFlagZone := make([]bool, n)
	for _, pr := range allFacilityPairs {
		bi, ri := pr[0], pr[1]
		pairedFlagZone[bi] = true
		pairedFlagZone[ri] = true
		tgt.AllFlagPairs = append(tgt.AllFlagPairs, pr)
		sharedE := 0.5 * (e0[bi] + e1[ri])
		tgt.HasFlagTarget[bi] = true
		tgt.FlagSide[bi] = 0
		tgt.FlagTargetT[bi] = sharedE
		tgt.HasFlagTarget[ri] = true
		tgt.FlagSide[ri] = 1
		tgt.FlagTargetT[ri] = sharedE
	}
	var remBlueFlg, remRedFlg []int
	for _, bi := range blueSide {
		if !pairedFlagZone[bi] {
			remBlueFlg = append(remBlueFlg, bi)
		}
	}
	for _, ri := range redSide {
		if !pairedFlagZone[ri] {
			remRedFlg = append(remRedFlg, ri)
		}
	}
	if kFlgRem := minInt(len(remBlueFlg), len(remRedFlg)); kFlgRem > 0 {
		extraPairs := matchBalancedZonePairs(remBlueFlg, remRedFlg, e0, e1, roadConn, kFlgRem, tBase)
		for _, pr := range extraPairs {
			bi, ri := pr[0], pr[1]
			pairedFlagZone[bi] = true
			pairedFlagZone[ri] = true
			tgt.AllFlagPairs = append(tgt.AllFlagPairs, pr)
			sharedE := 0.5 * (e0[bi] + e1[ri])
			tgt.HasFlagTarget[bi] = true
			tgt.FlagSide[bi] = 0
			tgt.FlagTargetT[bi] = sharedE
			tgt.HasFlagTarget[ri] = true
			tgt.FlagSide[ri] = 1
			tgt.FlagTargetT[ri] = sharedE
		}
	}
	for _, zi := range neutral {
		if !pairedFlagZone[zi] {
			tgt.MidlineFlagZones = append(tgt.MidlineFlagZones, zi)
			tgt.HasFlagTarget[zi] = true
			tgt.FlagSide[zi] = 2
			tgt.FlagTargetT[zi] = 0.5 * (e0[zi] + e1[zi])
		}
	}
	_ = isMidZone
	return tgt
}
