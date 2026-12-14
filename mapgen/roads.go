package mapgen

import (
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type roadSpline struct {
	EdgeIdx int
	FromZ   int
	ToZ     int
	Tier    int // 1 = paved road, 2 = dirt_road
	Points  []vec.Vec2
}

type bridgeCrossing struct {
	Pos     vec.Vec2
	Tangent vec.Vec2
	Length  float64
	Width   float64
	Tier    int
}

type roadNetwork struct {
	Splines   []roadSpline
	Crossings []bridgeCrossing
	RoadMask  []uint8 // 2u grid: 0=none, 1=shoulder(keep trees/obstacles clear), 2=active carriageway
}

// buildRoadNetwork routes every selected zone road edge via slope- & water-aware A*,
// smooths it with Catmull-Rom splines, grades the 1u heightmap (carving smooth mountain passes
// and raising dry causeway bridges over rivers), and paints road / dirt_road surfaces.
func buildRoadNetwork(zp *zonePartition, tf *terrainFields, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) *roadNetwork {
	W, H := p.Width, p.Height
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	const step = 4 // 4u routing grid
	rw, rh := W/step, H/step

	waterLevel := cfg.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}
	gentleSlope := cfg.GentleMaxSlope
	if gentleSlope <= 0 {
		gentleSlope = 0.30
	}
	maxSlope := cfg.MaxSlope
	if maxSlope <= 0 {
		maxSlope = 0.65
	}

	// Precompute routing traversal cost per 4u cell:
	// - highwayCost: noise-free straight engineering cost for Tier 1 asphalt highways (avoids lakes & tall massifs).
	// - cellCost: subtle organic terrain preference for Tier 2 wiggly gravel roads.
	roadNoiseSeed := int64(rng.Uint64() & 0x7fffffff)
	cellCost := make([]float64, rw*rh)
	highwayCost := make([]float64, rw*rh)
	for ry := 0; ry < rh; ry++ {
		wy := clampInt(ry*step+2, 1, H-2)
		for rx := 0; rx < rw; rx++ {
			wx := clampInt(rx*step+2, 1, W-2)
			hv := float64(tf.Heights[wy*W+wx])
			slope := cellMaxSlope(tf.Heights, W, H, wx-1, wy-1)
			hc := 1.0
			c := 1.0 + 0.30*(0.5+0.5*FBM2D(float64(wx)*0.009, float64(wy)*0.009, roadNoiseSeed, 2))
			if hv < waterLevel {
				// Strongly discourage riding along water; lakes are strictly off-limits to road routing.
				inLake := false
				pt := vec.V2(float64(wx), float64(wy))
				for _, lk := range zp.Skeleton.Lakes {
					if lakeNormalizedDist(pt, lk) < 1.26 {
						inLake = true
						break
					}
				}
				if inLake {
					c = 320.0
					hc = 360.0
				} else if hv >= waterLevel-0.58 {
					// Shallow fordable creek: gravel roads can splash through naturally; highways still prefer avoiding tangents.
					c = 4.2 + (waterLevel-hv)*4.0
					hc = 11.0 + (waterLevel-hv)*6.0
				} else {
					// Deep river channel: high crossing penalty so A* routes cleanly around meander loops
					// instead of building two bridges across the same bend!
					depth := waterLevel - hv
					c = 24.0 + depth*7.5
					hc = 26.0 + depth*8.5
				}
			} else {
				pt := vec.V2(float64(wx), float64(wy))
				nearLake := false
				for _, lk := range zp.Skeleton.Lakes {
					if lakeNormalizedDist(pt, lk) < 1.24 {
						nearLake = true
						break
					}
				}
				if nearLake {
					c += 260.0
					hc += 300.0
				}
				scx, scy := clampInt(wx/2, 0, sw-1), clampInt(wy/2, 0, sh-1)
				// Strong riverbank & lakeshore setback so roads never hug waterlines in parallel
				// or pinch a river bend, entering the bank only when making a single perpendicular crossing.
				wd := float64(tf.WaterDist[scy*sw+scx])
				if wd < 26.0 {
					t := 1.0 - wd/26.0
					c += 8.5 * t * t
					hc += 9.5 * t * t
				}
				if slope > gentleSlope {
					c += (slope - gentleSlope) * 7.0
					hc += (slope - gentleSlope) * 3.5
				}
				if slope > maxSlope {
					// Strongly route around impassable mountain walls, preferring natural passes/saddles.
					c += 10.0 + (slope-maxSlope)*22.0
					hc += 14.0 + (slope-maxSlope)*28.0
				}
				if hv > tf.BaseH+10.0 {
					c += (hv - (tf.BaseH + 10.0)) * 0.45
					hc += (hv - (tf.BaseH + 10.0)) * 0.70
				}
				// Slight preference away from deep marshes & swamps.
				if s := tf.Surfaces[scy*sw+scx]; s == SurfMarsh || s == SurfSwamp {
					c += 0.65
					hc += 0.45
				}
			}
			// Keep roads comfortably away from hard map edges.
			if rx < 5 || rx >= rw-5 || ry < 5 || ry >= rh-5 {
				c += 4.5
				hc += 5.5
			}
			cellCost[ry*rw+rx] = c
			highwayCost[ry*rw+rx] = hc
		}
	}

	rn := &roadNetwork{
		RoadMask: make([]uint8, sw*sh),
	}

	// Pass 1: Tier 1 asphalt highways — crisp straight point-to-point corridors (at most 1 clean
	// survey bend if a lake, mountain core, or river meander loop blocks the direct chord; zero arbitrary wiggle!).
	for ei, e := range zp.Edges {
		if e.RoadTier != 1 {
			continue
		}
		pA := zp.Zones[e.A].HubPos
		pB := zp.Zones[e.B].HubPos
		dense := routeStraightHighway(pA, pB, highwayCost, rw, rh, step, tf, zp.Skeleton.Lakes, zp.Skeleton.Rivers, waterLevel, maxSlope)
		dense = straightenWaterCrossings(dense, tf.Heights, W, H, waterLevel, zp.Skeleton.Lakes, zp.Skeleton.Rivers)

		// Let Tier 2 gravel roads naturally merge into existing Tier 1 highways at clean junctions.
		for _, pt := range dense {
			rx := clampInt(int(pt.X)/step, 0, rw-1)
			ry := clampInt(int(pt.Y)/step, 0, rh-1)
			if cellCost[ry*rw+rx] > 0.65 {
				cellCost[ry*rw+rx] = 0.62
			}
		}

		rn.Splines = append(rn.Splines, roadSpline{
			EdgeIdx: ei,
			FromZ:   e.A,
			ToZ:     e.B,
			Tier:    1,
			Points:  dense,
		})
	}

	// Pass 2: Tier 2 gravel country roads — organic terrain-following wiggly curves with single-bridge river harmony!
	for ei, e := range zp.Edges {
		if e.RoadTier != 2 {
			continue
		}
		pA := zp.Zones[e.A].HubPos
		pB := zp.Zones[e.B].HubPos
		rawPts := routeRiverHarmoniousAStar(cellCost, rw, rh, step, pA, pB, 0.20, zp.Skeleton.Rivers)
		if len(rawPts) < 2 {
			rawPts = []vec.Vec2{pA, pB}
		}
		rawMaxPerRv, rawDeep := countRoadRiverCrossings(rawPts, zp.Skeleton.Rivers, tf.Heights, W, H, waterLevel)
		simp := simplifyPolylineRDP(rawPts, 5.5)
		smooth := sampleCatmullRom(simp, 6)
		dense := resamplePolyline(smooth, 2.0)
		// If aggressive simplification re-introduced a double river crossing, bank graze, or lake clip, keep tighter fidelity!
		if mpr, dc := countRoadRiverCrossings(dense, zp.Skeleton.Rivers, tf.Heights, W, H, waterLevel); mpr > rawMaxPerRv || dc > rawDeep || !roadRiverHarmonyOK(dense, zp.Skeleton.Rivers) || polylineHitsAnyLake(dense, zp.Skeleton.Lakes) {
			simp = simplifyPolylineRDP(rawPts, 2.2)
			smooth = sampleCatmullRom(simp, 4)
			dense = resamplePolyline(smooth, 2.0)
			if !roadRiverHarmonyOK(dense, zp.Skeleton.Rivers) {
				dense = resamplePolyline(rawPts, 2.0)
			}
		}
		dense = straightenWaterCrossings(dense, tf.Heights, W, H, waterLevel, zp.Skeleton.Lakes, zp.Skeleton.Rivers)

		for _, pt := range dense {
			rx := clampInt(int(pt.X)/step, 0, rw-1)
			ry := clampInt(int(pt.Y)/step, 0, rh-1)
			if cellCost[ry*rw+rx] > 0.72 {
				cellCost[ry*rw+rx] = 0.70
			}
		}

		rn.Splines = append(rn.Splines, roadSpline{
			EdgeIdx: ei,
			FromZ:   e.A,
			ToZ:     e.B,
			Tier:    2,
			Points:  dense,
		})
	}

	// Grade the 1u heightmap smoothly along every spline (Tier 1 arterials first, then Tier 2 lanes)
	// and detect river bridge crossings.
	for _, sp := range rn.Splines {
		crossings := gradeRoadSpline(tf.Heights, W, H, sp, waterLevel, gentleSlope)
		rn.Crossings = append(rn.Crossings, crossings...)
	}

	// Re-synchronize water cells where causeway bridges lifted the terrain dry above waterLevel,
	// and paint paved road / dirt_road + update RoadMask.
	for cy := 0; cy < sh; cy++ {
		wy := cy*2 + 1
		for cx := 0; cx < sw; cx++ {
			wx := cx*2 + 1
			idx := cy*sw + cx
			hv := float64(tf.Heights[wy*W+wx])
			if tf.Surfaces[idx] == SurfWater && hv >= waterLevel+0.05 {
				tf.Surfaces[idx] = SurfGround
			}
		}
	}

	// Paint Tier 2 dirt roads first, then Tier 1 paved roads on top so arterials stay continuous at junctions.
	for passTier := 2; passTier >= 1; passTier-- {
		for _, sp := range rn.Splines {
			if sp.Tier != passTier {
				continue
			}
			paintRoadSpline(tf.Surfaces, rn.RoadMask, sw, sh, sp, waterLevel, tf.Heights, W, p.RoadAmount, rng)
		}
	}

	// Paint flared asphalt/gravel junction aprons and subtle drivable roundabout centers at 3+ road hubs.
	paintFlaredRoadJunctions(zp, tf, rn, W, H, waterLevel)

	// Paint visible sandy/gravel wading ramps and short approach tracks on non-bridged river fords.
	paintVisibleFords(tf, rn, W, H, waterLevel)

	return rn
}

// paintFlaredRoadJunctions smooths sharp angular intersections at zone hubs by painting flared
// turning aprons and occasional flat concrete roundabout discs at major 3+ highway crossroads.
func paintFlaredRoadJunctions(zp *zonePartition, tf *terrainFields, rn *roadNetwork, W, H int, waterLevel float64) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	for zi := range zp.Zones {
		hub := zp.Zones[zi].HubPos
		tier1Deg, tier2Deg := 0, 0
		var dirs []vec.Vec2
		for _, sp := range rn.Splines {
			if len(sp.Points) < 4 {
				continue
			}
			var dir vec.Vec2
			if sp.FromZ == zi {
				dir = sp.Points[minInt(len(sp.Points)-1, 6)].Sub(sp.Points[0])
			} else if sp.ToZ == zi {
				dir = sp.Points[maxInt(0, len(sp.Points)-7)].Sub(sp.Points[len(sp.Points)-1])
			} else {
				continue
			}
			if dir.LenSq() < 1.0 {
				continue
			}
			dirs = append(dirs, dir.Norm())
			if sp.Tier == 1 {
				tier1Deg++
			} else {
				tier2Deg++
			}
		}
		if tier1Deg+tier2Deg < 2 {
			continue
		}

		apronSurf := SurfGravelRoad
		apronR := 8.5
		if tier1Deg >= 1 {
			apronSurf = SurfRoad
			apronR = 10.5
			if tier1Deg >= 3 {
				apronR = 13.5 // wide engineered highway junction / roundabout apron
			}
		}

		// Paint rounded junction apron disc + subtle flared turning wedges along incoming legs.
		maxR := apronR + 8.0
		cx0 := clampInt(int(hub.X-maxR)/2, 0, sw-1)
		cx1 := clampInt(int(hub.X+maxR)/2, 0, sw-1)
		cy0 := clampInt(int(hub.Y-maxR)/2, 0, sh-1)
		cy1 := clampInt(int(hub.Y+maxR)/2, 0, sh-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2) + 1.0
			for cx := cx0; cx <= cx1; cx++ {
				wx := float64(cx*2) + 1.0
				idx := cy*sw + cx
				if tf.Surfaces[idx] == SurfWater || tf.Surfaces[idx] == SurfLava {
					continue
				}
				hv := float64(tf.Heights[clampInt(int(wy), 0, H-1)*W+clampInt(int(wx), 0, W-1)])
				if hv < waterLevel+0.15 {
					continue
				}
				rel := vec.V2(wx-hub.X, wy-hub.Y)
				d := rel.Len()
				paint := false
				if d <= apronR {
					paint = true
				} else if d <= maxR && len(dirs) >= 2 {
					// Flare turning radius gently between incoming road vectors.
					u := rel.Scale(1.0 / d)
					bestDot := -1.0
					for _, dr := range dirs {
						if dp := u.Dot(dr); dp > bestDot {
							bestDot = dp
						}
					}
					if bestDot > 0.72 && d <= apronR+6.5*(bestDot-0.72)/0.28 {
						paint = true
					}
				}
				if paint {
					if rn.RoadMask[idx] < 2 {
						rn.RoadMask[idx] = 2
					}
					if tier1Deg >= 3 && d <= 4.6 {
						tf.Surfaces[idx] = SurfConcrete // drivable concrete roundabout hub island
					} else if tf.Surfaces[idx] != SurfRoad || apronSurf == SurfRoad {
						tf.Surfaces[idx] = apronSurf
					}
				}
			}
		}
	}
}

// routeStraightHighway constructs a clean engineering-grade straight asphalt highway between pA and pB.
// If the direct straight chord is clear of lakes, tall mountain cores, and double/grazing river crossings,
// it returns an exact straight line. Otherwise it first tries a clean 1-bend survey detour around the
// obstruction (e.g., swinging around a river meander so only ONE perpendicular bridge is built), and falls
// back to A* if needed, always preserving single-bridge river discipline and lake avoidance.
func routeStraightHighway(
	pA, pB vec.Vec2,
	highwayCost []float64,
	rw, rh, step int,
	tf *terrainFields,
	lakes []lakeSpec,
	rivers []riverSpec,
	waterLevel, maxSlope float64,
) []vec.Vec2 {
	W := rw * step
	H := rh * step
	if isDirectHighwayClear(pA, pB, tf, W, H, lakes, rivers, waterLevel, maxSlope) {
		return resamplePolyline([]vec.Vec2{pA, pB}, 2.0)
	}

	// Fast civil-engineering 1-bend survey search: try clean 2-leg filleted routes offset around
	// river meander loops, lakes, or ridge tips so highways stay crisp and build at most 1 bridge per river!
	if detour, ok := findSingleBendHighway(pA, pB, tf, W, H, lakes, rivers, waterLevel, maxSlope); ok {
		return detour
	}

	raw := routeRiverHarmoniousAStar(highwayCost, rw, rh, step, pA, pB, 0.95, rivers)
	if len(raw) < 2 {
		return resamplePolyline([]vec.Vec2{pA, pB}, 2.0)
	}
	rawMaxPerRv, rawDeep := countRoadRiverCrossings(raw, rivers, tf.Heights, W, H, waterLevel)

	// Aggressive RDP simplification keeps only genuine macro survey bends around lakes/mountains/meanders,
	// while verifying the simplified chords NEVER cut across any lake basin, graze a bank, or add extra river crossings!
	polylineInvalid := func(pts []vec.Vec2) bool {
		if polylineHitsAnyLake(pts, lakes) {
			return true
		}
		if !roadRiverHarmonyOK(pts, rivers) {
			return true
		}
		mpr, dc := countRoadRiverCrossings(pts, rivers, tf.Heights, W, H, waterLevel)
		if mpr > maxInt(1, rawMaxPerRv) || dc > rawDeep {
			return true
		}
		return false
	}

	simp := simplifyPolylineRDP(raw, 22.0)
	if len(simp) > 4 {
		bestI := 1
		bestD := -1.0
		for i := 1; i < len(simp)-1; i++ {
			d, _ := distPointToSeg(simp[i], pA, pB)
			if d > bestD {
				bestD = d
				bestI = i
			}
		}
		capped := []vec.Vec2{pA, simp[bestI], pB}
		if !polylineInvalid(capped) {
			simp = capped
		}
	}
	for _, eps := range []float64{12.0, 6.0, 3.0} {
		if !polylineInvalid(simp) {
			break
		}
		simp = simplifyPolylineRDP(raw, eps)
	}
	filleted := filletPolylineCorners(simp, 18.0)
	if polylineInvalid(filleted) {
		filleted = filletPolylineCorners(simp, 8.0)
		if polylineInvalid(filleted) {
			filleted = simp
		}
	}
	return resamplePolyline(filleted, 2.0)
}

type riverHarmonyReport struct {
	RiverIdx int
	CrossPts []vec.Vec2
	Entries  int
	TooLong  bool
	Violated bool
}

// analyzeRiverHarmony checks a road polyline against one river for unnatural double crossings,
// embankment bank-grazing (pinching a river bend without crossing), or longitudinal overlap.
func analyzeRiverHarmony(pts []vec.Vec2, rv riverSpec, rvIdx int) riverHarmonyReport {
	rep := riverHarmonyReport{RiverIdx: rvIdx}
	if len(pts) < 2 || len(rv.Points) < 2 {
		return rep
	}
	dense := resamplePolyline(pts, 3.0)
	if len(dense) < 2 {
		return rep
	}
	// 1. Exact centerline crossings between road segments and rv.Points (deduped within 10u).
	for i := 0; i+1 < len(dense); i++ {
		a, b := dense[i], dense[i+1]
		for j := 0; j+1 < len(rv.Points); j++ {
			if hit, pt := segIntersectPoint(a, b, rv.Points[j], rv.Points[j+1]); hit {
				if len(rep.CrossPts) == 0 || pt.Dist(rep.CrossPts[len(rep.CrossPts)-1]) > 10.0 {
					rep.CrossPts = append(rep.CrossPts, pt)
				}
			}
		}
	}

	// 2. Hysteresis channel/embankment entry tracker: catches bank-grazing and bend pinches
	// even when the road centerline stays slightly outside the river centerline.
	totalLen := float64(len(dense)-1) * 3.0
	inChannel := false
	curRunLen := 0.0
	curMaxAllowed := 0.0
	for i, pt := range dense {
		arcPos := float64(i) * 3.0
		nearHubEnd := arcPos < 10.0 || totalLen-arcPos < 10.0
		d, localHW, _, _ := distPointToRiver(pt, rv)
		enterThresh := localHW + 8.5
		exitThresh := localHW + 15.0
		// Scales automatically with river width (works equally well on 20u small rivers & 110u huge rivers!).
		allowed := (2.0*(localHW+9.5))*1.46 + 14.0
		if !inChannel {
			if !nearHubEnd && d <= enterThresh {
				inChannel = true
				rep.Entries++
				curRunLen = 3.0
				curMaxAllowed = allowed
			}
		} else {
			if d <= exitThresh {
				curRunLen += 3.0
				if allowed > curMaxAllowed {
					curMaxAllowed = allowed
				}
			} else {
				if curRunLen > curMaxAllowed {
					rep.TooLong = true
				}
				inChannel = false
			}
		}
	}
	if inChannel && curRunLen > curMaxAllowed {
		rep.TooLong = true
	}

	if len(rep.CrossPts) >= 2 || rep.Entries >= 2 || (rep.Entries >= 1 && len(rep.CrossPts) == 0) || rep.TooLong {
		rep.Violated = true
	}
	return rep
}

func firstRiverHarmonyViolation(pts []vec.Vec2, rivers []riverSpec) (riverHarmonyReport, bool) {
	for ri, rv := range rivers {
		rep := analyzeRiverHarmony(pts, rv, ri)
		if rep.Violated {
			return rep, true
		}
	}
	return riverHarmonyReport{}, false
}

func roadRiverHarmonyOK(pts []vec.Vec2, rivers []riverSpec) bool {
	_, bad := firstRiverHarmonyViolation(pts, rivers)
	return !bad
}

func segIntersectPoint(a, b, c, d vec.Vec2) (bool, vec.Vec2) {
	r := b.Sub(a)
	s := d.Sub(c)
	rxs := r.X*s.Y - r.Y*s.X
	if math.Abs(rxs) < 1e-9 {
		return false, vec.Vec2{}
	}
	ca := c.Sub(a)
	t := (ca.X*s.Y - ca.Y*s.X) / rxs
	u := (ca.X*r.Y - ca.Y*r.X) / rxs
	if t >= 0.0 && t <= 1.0 && u >= 0.0 && u <= 1.0 {
		return true, a.Add(r.Scale(t))
	}
	return false, vec.Vec2{}
}

func polylineHitsAnyLake(pts []vec.Vec2, lakes []lakeSpec) bool {
	if len(lakes) == 0 {
		return false
	}
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		steps := maxInt(4, int(math.Ceil(a.Dist(b)/4.0)))
		for k := 1; k < steps; k++ {
			pt := a.Lerp(b, float64(k)/float64(steps))
			for _, lk := range lakes {
				if lakeNormalizedDist(pt, lk) < 1.18 {
					return true
				}
			}
		}
	}
	return false
}

// routeRiverHarmoniousAStar routes via A* and, if the resulting path crosses any river more than once
// or grazes a meander bend, applies a targeted single-crossing river-gate penalty and re-routes cleanly.
func routeRiverHarmoniousAStar(
	baseCost []float64,
	rw, rh, step int,
	pA, pB vec.Vec2,
	turnPenalty float64,
	rivers []riverSpec,
) []vec.Vec2 {
	raw := routeRoadAStar(baseCost, rw, rh, step, pA, pB, turnPenalty)
	if len(rivers) == 0 || len(raw) < 2 {
		return raw
	}
	rep, bad := firstRiverHarmonyViolation(raw, rivers)
	if !bad {
		return raw
	}

	modCost := append([]float64(nil), baseCost...)
	midAB := pA.Lerp(pB, 0.5)
	for round := 0; round < 2 && bad; round++ {
		rv := rivers[rep.RiverIdx]
		needSingleCross := len(rep.CrossPts)%2 == 1
		var gatePt vec.Vec2
		gateR := rv.HalfWidth + 24.0
		if needSingleCross {
			if len(rep.CrossPts) > 0 {
				gatePt = rep.CrossPts[0]
				bestD := gatePt.Dist(midAB)
				for _, cp := range rep.CrossPts[1:] {
					if d := cp.Dist(midAB); d < bestD {
						bestD = d
						gatePt = cp
					}
				}
			} else {
				_, _, gatePt, _ = distPointToRiver(midAB, rv)
			}
			_, localHW, _, _ := distPointToRiver(gatePt, rv)
			gateR = localHW + 24.0
		}

		for ry := 0; ry < rh; ry++ {
			wy := float64(ry*step) + float64(step)*0.5
			row := ry * rw
			for rx := 0; rx < rw; rx++ {
				pt := vec.V2(float64(rx*step)+float64(step)*0.5, wy)
				if pt.Dist(pA) < 16.0 || pt.Dist(pB) < 16.0 {
					continue
				}
				if needSingleCross && pt.Dist(gatePt) <= gateR {
					continue
				}
				d, localHW, _, _ := distPointToRiver(pt, rv)
				if d <= localHW+18.0 {
					modCost[row+rx] += 550.0
				}
			}
		}

		cand := routeRoadAStar(modCost, rw, rh, step, pA, pB, turnPenalty)
		if len(cand) >= 2 {
			raw = cand
		}
		rep, bad = firstRiverHarmonyViolation(raw, rivers)
	}
	return raw
}

// countRoadRiverCrossings counts:
// 1. maxPerRiver: maximum number of distinct crossings across any single river in `rivers`,
// 2. deepWaterCrossings: total distinct deep-water spans (hv < waterLevel-0.50) along `pts`.
func countRoadRiverCrossings(pts []vec.Vec2, rivers []riverSpec, heights []float32, W, H int, waterLevel float64) (int, int) {
	if len(pts) < 2 {
		return 0, 0
	}
	dense := resamplePolyline(pts, 4.0)

	// Count distinct crossings per river centerline (using a generous channel corridor with hysteresis
	// so even a road grazing a bank and re-entering counts cleanly as 2 crossings if separated by dry land).
	maxPerRiver := 0
	for _, rv := range rivers {
		if len(rv.Points) < 2 {
			continue
		}
		inRiver := false
		count := 0
		for _, pt := range dense {
			d, segIdx, segT, _ := nearestRiverInfo(pt, rv)
			hw := riverHalfWidthAt(rv, segIdx, segT)
			if !inRiver {
				if d <= hw+6.0 {
					inRiver = true
					count++
				}
			} else if d >= hw+16.0 {
				inRiver = false
			}
		}
		if count > maxPerRiver {
			maxPerRiver = count
		}
	}

	// Count distinct deep-water crossings on the actual heightmap (merging tiny <12u dry gaps).
	deepCrossings := 0
	inWet := false
	spanDeep := false
	dryGap := 0
	for _, pt := range dense {
		ix := clampInt(int(math.Round(pt.X)), 0, W-1)
		iy := clampInt(int(math.Round(pt.Y)), 0, H-1)
		hv := float64(heights[iy*W+ix])
		if hv < waterLevel+0.05 {
			if !inWet {
				inWet = true
				spanDeep = false
			}
			dryGap = 0
			if hv < waterLevel-0.50 {
				spanDeep = true
			}
		} else if inWet {
			dryGap++
			if dryGap >= 3 { // >= 12u dry separation between distinct bridges
				if spanDeep {
					deepCrossings++
				}
				inWet = false
				spanDeep = false
			}
		}
	}
	if inWet && spanDeep {
		deepCrossings++
	}
	return maxPerRiver, deepCrossings
}

// evaluateHighwayPolyline scores a candidate highway polyline (checking lakes, steep mountains,
// double river crossings, grazing/oblique water spans, and length).
func evaluateHighwayPolyline(
	pts []vec.Vec2,
	tf *terrainFields,
	W, H int,
	lakes []lakeSpec,
	rivers []riverSpec,
	waterLevel, maxSlope float64,
) (ok bool, maxPerRiver int, deepCross int, maxWetRun float64, totalLen float64) {
	if !roadRiverHarmonyOK(pts, rivers) {
		return false, 0, 0, 0, 0
	}
	dense := resamplePolyline(pts, 4.0)
	if len(dense) < 2 {
		return false, 0, 0, 0, 0
	}
	curWet := 0.0
	curSpanAllowedWet := 42.0
	steepCount := 0
	for i := 0; i < len(dense); i++ {
		pt := dense[i]
		if i > 0 {
			totalLen += pt.Dist(dense[i-1])
		}
		if pt.X < 18 || pt.X > float64(W-19) || pt.Y < 18 || pt.Y > float64(H-19) {
			return false, 0, 0, 0, totalLen
		}
		for _, lk := range lakes {
			if lakeNormalizedDist(pt, lk) < 1.24 {
				return false, 0, 0, 0, totalLen
			}
		}
		ix := clampInt(int(math.Round(pt.X)), 1, W-2)
		iy := clampInt(int(math.Round(pt.Y)), 1, H-2)
		hv := float64(tf.Heights[iy*W+ix])
		if hv < waterLevel {
			curWet += 4.0
			if curWet > maxWetRun {
				maxWetRun = curWet
			}
			// Scale max continuous water span dynamically to the crossed river's actual width so wide
			// huge-map rivers (up to ~120u across) allow clean perpendicular bridges while longitudinal grazing is still rejected!
			for _, rv := range rivers {
				if len(rv.Points) < 2 {
					continue
				}
				d, segIdx, segT, _ := nearestRiverInfo(pt, rv)
				hw := riverHalfWidthAt(rv, segIdx, segT)
				if d <= hw+10.0 {
					if lim := hw*2.0*1.48 + 16.0; lim > curSpanAllowedWet {
						curSpanAllowedWet = lim
					}
				}
			}
			if curWet > curSpanAllowedWet {
				return false, 0, 0, maxWetRun, totalLen
			}
		} else {
			curWet = 0
			curSpanAllowedWet = 42.0
		}
		if hv > tf.BaseH+13.5 {
			return false, 0, 0, maxWetRun, totalLen
		}
		if cellMaxSlope(tf.Heights, W, H, ix-1, iy-1) > maxSlope*1.15 {
			steepCount++
			if steepCount > 4 {
				return false, 0, 0, maxWetRun, totalLen
			}
		}
	}

	// Reject shallow/grazing crossing angles (< ~35 deg against a river centerline).
	for i := 1; i+1 < len(dense); i++ {
		pt := dense[i]
		ix := clampInt(int(math.Round(pt.X)), 0, W-1)
		iy := clampInt(int(math.Round(pt.Y)), 0, H-1)
		if float64(tf.Heights[iy*W+ix]) >= waterLevel-0.45 {
			continue
		}
		roadDir := dense[i+1].Sub(dense[i-1]).Norm()
		for _, rv := range rivers {
			if len(rv.Points) < 3 {
				continue
			}
			d, segIdx, segT, rvTan := nearestRiverInfo(pt, rv)
			if d < riverHalfWidthAt(rv, segIdx, segT)+6.0 {
				if math.Abs(roadDir.Dot(rvTan)) > 0.80 {
					return false, 0, 0, maxWetRun, totalLen
				}
			}
		}
	}

	maxPerRiver, deepCross = countRoadRiverCrossings(dense, rivers, tf.Heights, W, H, waterLevel)
	if maxPerRiver >= 2 {
		return false, maxPerRiver, deepCross, maxWetRun, totalLen
	}
	return true, maxPerRiver, deepCross, maxWetRun, totalLen
}

// findSingleBendHighway searches clean 1-bend filleted highway alignments (pA -> mid -> pB)
// that skirt around a protruding river meander loop, lake, or ridge with at most ONE bridge per river.
func findSingleBendHighway(
	pA, pB vec.Vec2,
	tf *terrainFields,
	W, H int,
	lakes []lakeSpec,
	rivers []riverSpec,
	waterLevel, maxSlope float64,
) ([]vec.Vec2, bool) {
	chord := pB.Sub(pA)
	dist := chord.Len()
	if dist < 40.0 {
		return nil, false
	}
	dir := chord.Scale(1.0 / dist)
	perp := vec.V2(-dir.Y, dir.X)

	bestScore := 1e18
	var bestPts []vec.Vec2
	tSamples := []float64{0.35, 0.50, 0.65}
	mapScale := math.Max(1.0, float64(minInt(W, H))/1024.0)
	baseOffsets := []float64{32, -32, 60, -60, 92, -92, 128, -128, 168, -168}
	for _, ts := range tSamples {
		base := pA.Lerp(pB, ts)
		for _, rawOff := range baseOffsets {
			off := rawOff * mapScale
			mid := base.Add(perp.Scale(off))
			if mid.X < 24 || mid.X > float64(W-25) || mid.Y < 24 || mid.Y > float64(H-25) {
				continue
			}
			cand := filletPolylineCorners([]vec.Vec2{pA, mid, pB}, 20.0)
			ok, _, deepCross, _, totalLen := evaluateHighwayPolyline(cand, tf, W, H, lakes, rivers, waterLevel, maxSlope)
			if !ok {
				continue
			}
			// Prefer fewer bridges strongly, then shortest clean alignment.
			score := totalLen + float64(deepCross)*95.0
			if score < bestScore {
				bestScore = score
				bestPts = cand
			}
		}
	}
	if len(bestPts) == 0 {
		return nil, false
	}
	return resamplePolyline(bestPts, 2.0), true
}

func isDirectHighwayClear(pA, pB vec.Vec2, tf *terrainFields, W, H int, lakes []lakeSpec, rivers []riverSpec, waterLevel, maxSlope float64) bool {
	ok, _, _, _, _ := evaluateHighwayPolyline([]vec.Vec2{pA, pB}, tf, W, H, lakes, rivers, waterLevel, maxSlope)
	return ok
}

// filletPolylineCorners rounds only the immediate corner vertices of a piecewise-straight highway
// (radius ~18u) while keeping every long tangent leg 100% straight.
func filletPolylineCorners(pts []vec.Vec2, radius float64) []vec.Vec2 {
	if len(pts) <= 2 {
		return pts
	}
	out := make([]vec.Vec2, 0, len(pts)*4)
	out = append(out, pts[0])
	for i := 1; i < len(pts)-1; i++ {
		prev, cur, next := pts[i-1], pts[i], pts[i+1]
		l1 := cur.Dist(prev)
		l2 := cur.Dist(next)
		r := math.Min(radius, math.Min(l1, l2)*0.32)
		if r < 4.0 {
			out = append(out, cur)
			continue
		}
		pStart := cur.Add(prev.Sub(cur).Norm().Scale(r))
		pEnd := cur.Add(next.Sub(cur).Norm().Scale(r))
		const arcSteps = 5
		for k := 0; k <= arcSteps; k++ {
			t := float64(k) / float64(arcSteps)
			// Quadratic Bezier fillet tangent to both straight legs.
			omt := 1.0 - t
			q := pStart.Scale(omt * omt).Add(cur.Scale(2 * omt * t)).Add(pEnd.Scale(t * t))
			out = append(out, q)
		}
	}
	out = append(out, pts[len(pts)-1])
	return out
}

func routeRoadAStar(cellCost []float64, rw, rh, step int, start, goal vec.Vec2, turnPenalty float64) []vec.Vec2 {
	sx := clampInt(int(start.X)/step, 0, rw-1)
	sy := clampInt(int(start.Y)/step, 0, rh-1)
	gx := clampInt(int(goal.X)/step, 0, rw-1)
	gy := clampInt(int(goal.Y)/step, 0, rh-1)

	total := rw * rh
	gScore := make([]float64, total)
	parent := make([]int32, total)
	closed := make([]bool, total)
	for i := range gScore {
		gScore[i] = 1e18
		parent[i] = -1
	}

	startIdx := sy*rw + sx
	goalIdx := gy*rw + gx
	gScore[startIdx] = 0

	var heap astarMinHeap
	heap.push(astarNode{
		state: int32(startIdx),
		g:     0,
		f:     math.Hypot(float64(gx-sx), float64(gy-sy)),
	})

	dirs := [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}}
	dirLen := [8]float64{1, 1, 1, 1, 1.41421356, 1.41421356, 1.41421356, 1.41421356}

	found := false
	for len(heap) > 0 {
		cur := heap.pop()
		ci := int(cur.state)
		if closed[ci] {
			continue
		}
		if ci == goalIdx {
			found = true
			break
		}
		closed[ci] = true
		cx, cy := ci%rw, ci/rw

		var prevDX, prevDY int
		if pIdx := int(parent[ci]); pIdx >= 0 {
			prevDX = cx - (pIdx % rw)
			prevDY = cy - (pIdx / rw)
		}

		for di, d := range dirs {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= rw || ny < 0 || ny >= rh {
				continue
			}
			ni := ny*rw + nx
			if closed[ni] {
				continue
			}
			// Turn penalty makes roads sweep cleanly (higher for highways, gentle for gravel roads).
			turnPen := 0.0
			if (prevDX != 0 || prevDY != 0) && (d[0] != prevDX || d[1] != prevDY) {
				turnPen = turnPenalty
			}
			ng := cur.g + dirLen[di]*cellCost[ni] + turnPen
			if ng < gScore[ni] {
				gScore[ni] = ng
				parent[ni] = int32(ci)
				h := math.Hypot(float64(gx-nx), float64(gy-ny)) * 0.62
				heap.push(astarNode{state: int32(ni), g: ng, f: ng + h})
			}
		}
	}

	if !found {
		return []vec.Vec2{start, goal}
	}

	var rev []vec.Vec2
	for cur := goalIdx; cur >= 0; cur = int(parent[cur]) {
		cx, cy := cur%rw, cur/rw
		rev = append(rev, vec.V2(float64(cx*step)+float64(step)*0.5, float64(cy*step)+float64(step)*0.5))
		if cur == startIdx {
			break
		}
	}
	out := make([]vec.Vec2, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	out[0] = start
	out[len(out)-1] = goal
	return out
}

func simplifyPolylineRDP(pts []vec.Vec2, eps float64) []vec.Vec2 {
	if len(pts) <= 2 {
		return pts
	}
	a, b := pts[0], pts[len(pts)-1]
	maxD := -1.0
	split := 0
	for i := 1; i < len(pts)-1; i++ {
		d, _ := distPointToSeg(pts[i], a, b)
		if d > maxD {
			maxD = d
			split = i
		}
	}
	if maxD > eps {
		left := simplifyPolylineRDP(pts[:split+1], eps)
		right := simplifyPolylineRDP(pts[split:], eps)
		out := make([]vec.Vec2, 0, len(left)+len(right)-1)
		out = append(out, left[:len(left)-1]...)
		out = append(out, right...)
		return out
	}
	return []vec.Vec2{a, b}
}

func resamplePolyline(pts []vec.Vec2, spacing float64) []vec.Vec2 {
	if len(pts) < 2 {
		return pts
	}
	out := make([]vec.Vec2, 0, len(pts)*2)
	out = append(out, pts[0])
	accum := 0.0
	for i := 0; i+1 < len(pts); i++ {
		a, b := pts[i], pts[i+1]
		segL := a.Dist(b)
		if segL < 1e-6 {
			continue
		}
		dir := b.Sub(a).Scale(1.0 / segL)
		pos := spacing - accum
		for pos <= segL {
			out = append(out, a.Add(dir.Scale(pos)))
			pos += spacing
		}
		accum = segL - (pos - spacing)
	}
	if out[len(out)-1].Dist(pts[len(pts)-1]) > 0.5 {
		out = append(out, pts[len(pts)-1])
	}
	return out
}

// straightenWaterCrossings replaces every contiguous span of a road spline that crosses water
// (plus a dry approach margin on both banks) with a clean straight chord so crossings have zero S-bends,
// while ensuring the chord never clips a lake or breaks single-crossing river harmony.
func straightenWaterCrossings(pts []vec.Vec2, heights []float32, W, H int, waterLevel float64, lakes []lakeSpec, rivers []riverSpec) []vec.Vec2 {
	n := len(pts)
	if n < 4 {
		return pts
	}
	wet := make([]bool, n)
	for i, pt := range pts {
		x := clampInt(int(math.Round(pt.X)), 0, W-1)
		y := clampInt(int(math.Round(pt.Y)), 0, H-1)
		if float64(heights[y*W+x]) < waterLevel+0.25 {
			wet[i] = true
		}
	}

	out := append([]vec.Vec2(nil), pts...)
	const approachSamples = 8 // ~16u straight dry approach on each bank
	i := 0
	for i < n {
		if !wet[i] {
			i++
			continue
		}
		j := i
		for j < n && wet[j] {
			j++
		}
		// Merge nearby wet pockets separated by a tiny dry islet (<= 6 samples) into one clean crossing.
		for j < n {
			nextWet := -1
			for k := j; k < minInt(n, j+8); k++ {
				if wet[k] {
					nextWet = k
					break
				}
			}
			if nextWet < 0 {
				break
			}
			j = nextWet
			for j < n && wet[j] {
				j++
			}
		}

		a := maxInt(0, i-approachSamples)
		b := minInt(n-1, j-1+approachSamples)
		pA, pB := out[a], out[b]
		span := b - a
		if span >= 2 && !polylineHitsAnyLake([]vec.Vec2{pA, pB}, lakes) {
			backup := append([]vec.Vec2(nil), out[a:b+1]...)
			for k := a + 1; k < b; k++ {
				t := float64(k-a) / float64(span)
				out[k] = pA.Lerp(pB, t)
			}
			if len(rivers) > 0 && !roadRiverHarmonyOK(out[a:b+1], rivers) {
				copy(out[a:b+1], backup)
			}
		}
		i = b + 1
	}
	return resamplePolyline(out, 2.0)
}

// gradeRoadSpline computes a slope-limited elevation profile along a road spline (automatically
// forming dry causeway bridges over water and graded passes through hills/mountains) and smoothly
// blends it into the 1u heightmap.
func gradeRoadSpline(heights []float32, W, H int, sp roadSpline, waterLevel, gentleSlope float64) []bridgeCrossing {
	n := len(sp.Points)
	if n < 2 {
		return nil
	}
	prof := make([]float64, n)
	overWater := make([]bool, n)
	rawH := make([]float64, n)
	wetSpan := make([]bool, n)

	minRoadH := waterLevel + 1.05
	for i, pt := range sp.Points {
		x := clampInt(int(math.Round(pt.X)), 0, W-1)
		y := clampInt(int(math.Round(pt.Y)), 0, H-1)
		hv := float64(heights[y*W+x])
		rawH[i] = hv
		if hv < waterLevel+0.15 {
			wetSpan[i] = true
		}
	}

	// Tier-1 asphalt highways always get dry causeways ("dams" until 3D bridges are added).
	// Tier-2 gravel country roads crossing shallow fordable creeks (max depth <= 0.58u)
	// dip through as continuous wet splash fords instead of building earthen dams across brooks!
	isSplashFord := make([]bool, n)
	for i := 0; i < n; {
		if !wetSpan[i] {
			i++
			continue
		}
		j := i
		maxDepth := 0.0
		for j < n && wetSpan[j] {
			if d := waterLevel - rawH[j]; d > maxDepth {
				maxDepth = d
			}
			j++
		}
		if sp.Tier == 2 && maxDepth <= 0.58 {
			for k := i; k < j; k++ {
				isSplashFord[k] = true
			}
		} else {
			for k := i; k < j; k++ {
				overWater[k] = true
			}
		}
		i = j
	}

	for i := 0; i < n; i++ {
		if overWater[i] {
			prof[i] = minRoadH
		} else if isSplashFord[i] {
			// Keep shallow brook bed intact so water flows continuously across the gravel ford.
			prof[i] = math.Min(rawH[i], waterLevel-0.24)
		} else {
			prof[i] = math.Max(rawH[i], waterLevel+0.35)
		}
	}

	// Detect contiguous bridge spans over water.
	var crossings []bridgeCrossing
	inBridge := false
	bStart := 0
	for i := 0; i <= n; i++ {
		wNow := i < n && overWater[i]
		if wNow && !inBridge {
			inBridge = true
			bStart = i
		} else if !wNow && inBridge {
			inBridge = false
			bEnd := i - 1
			spanLen := sp.Points[bStart].Dist(sp.Points[bEnd])
			if spanLen >= 4.0 {
				midIdx := (bStart + bEnd) / 2
				tan := sp.Points[minInt(n-1, bEnd+1)].Sub(sp.Points[maxInt(0, bStart-1)]).Norm()
				width := 18.0
				if sp.Tier == 2 {
					width = 16.4
				}
				crossings = append(crossings, bridgeCrossing{
					Pos:     sp.Points[midIdx],
					Tangent: tan,
					Length:  spanLen,
					Width:   width,
					Tier:    sp.Tier,
				})
				// Give bridges a slight clean crown above water.
				bridgeDeckH := waterLevel + 1.45
				for k := maxInt(0, bStart-3); k <= minInt(n-1, bEnd+3); k++ {
					if prof[k] < bridgeDeckH {
						prof[k] = bridgeDeckH
					}
				}
			}
		}
	}

	// Gaussian longitudinal smoothing so roads don't roller-coaster over micro-bumps.
	tmp := make([]float64, n)
	for pass := 0; pass < 6; pass++ {
		copy(tmp, prof)
		for i := 1; i < n-1; i++ {
			avg := 0.25*prof[i-1] + 0.50*prof[i] + 0.25*prof[i+1]
			if overWater[i] && avg < minRoadH {
				avg = minRoadH
			}
			tmp[i] = avg
		}
		copy(prof, tmp)
	}

	// Strictly enforce longitudinal slope <= gentleSlope * 0.75 (forward + backward relaxation passes)
	// so even steep mountain passes get cleanly graded navigable ramps!
	maxGrade := gentleSlope * 0.75
	for iter := 0; iter < 12; iter++ {
		changed := false
		for i := 1; i < n; i++ {
			ds := sp.Points[i].Dist(sp.Points[i-1])
			lim := ds * maxGrade
			if prof[i] > prof[i-1]+lim {
				prof[i] = prof[i-1] + lim
				changed = true
			} else if prof[i] < prof[i-1]-lim {
				if !overWater[i-1] {
					prof[i-1] = prof[i] + lim
				} else {
					prof[i] = prof[i-1] - lim
				}
				changed = true
			}
		}
		for i := n - 2; i >= 0; i-- {
			ds := sp.Points[i].Dist(sp.Points[i+1])
			lim := ds * maxGrade
			if prof[i] > prof[i+1]+lim {
				prof[i] = prof[i+1] + lim
				changed = true
			} else if prof[i] < prof[i+1]-lim {
				if !overWater[i+1] {
					prof[i+1] = prof[i] + lim
				} else {
					prof[i] = prof[i+1] - lim
				}
				changed = true
			}
		}
		for i := range prof {
			if overWater[i] && prof[i] < minRoadH {
				prof[i] = minRoadH
			}
		}
		if !changed {
			break
		}
	}

	// Stamp graded road corridor into the 1u heightmap.
	// Inner flat carriageway is wide enough for XL vehicles (radius 5.5u + 2u raster slack -> >= 8.2u halfW).
	// Outer shoulder smoothly blends embankments/cuts into hillsides, mountains, and riverbanks.
	innerW := 9.0
	outerW := 24.0
	if sp.Tier == 2 {
		innerW = 8.2
		outerW = 20.0
	}

	for i := 0; i+1 < n; i++ {
		a, b := sp.Points[i], sp.Points[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			continue
		}
		invL2 := 1.0 / l2
		isBridgeSeg := overWater[i] || overWater[i+1]
		isFordSeg := isSplashFord[i] || isSplashFord[i+1]
		if isFordSeg && !isBridgeSeg {
			// Leave the shallow creek bed untouched so water flows continuously across the splash ford!
			continue
		}
		curOuter := outerW
		if isBridgeSeg {
			// Smooth causeway embankment slopes down gently into the river without creating cliff edges.
			curOuter = innerW + 8.5
		}

		x0 := clampInt(int(math.Floor(math.Min(a.X, b.X)-curOuter-1)), 0, W-1)
		x1 := clampInt(int(math.Ceil(math.Max(a.X, b.X)+curOuter+1)), 0, W-1)
		y0 := clampInt(int(math.Floor(math.Min(a.Y, b.Y)-curOuter-1)), 0, H-1)
		y1 := clampInt(int(math.Ceil(math.Max(a.Y, b.Y)+curOuter+1)), 0, H-1)

		for y := y0; y <= y1; y++ {
			fy := float64(y)
			rowOff := y * W
			for x := x0; x <= x1; x++ {
				fx := float64(x)
				t := vec.Clamp(((fx-a.X)*ab.X+(fy-a.Y)*ab.Y)*invL2, 0, 1)
				px := a.X + ab.X*t
				py := a.Y + ab.Y*t
				d := math.Hypot(fx-px, fy-py)
				if d >= curOuter {
					continue
				}
				th := vec.Lerp(prof[i], prof[i+1], t)
				curH := float64(heights[rowOff+x])
				// On causeway bridges, never pull underwater river floor down; only lift the causeway deck.
				if isBridgeSeg && d > innerW && curH < waterLevel {
					w := 1.0 - vec.Smoothstep(innerW, curOuter, d)
					nh := vec.Lerp(curH, th, w)
					if nh > curH {
						heights[rowOff+x] = float32(nh)
					}
					continue
				}
				// On non-bridge land road segments, taper grading smoothly to 0 near waterlines so
				// roads running near a river or lake can never pinch or overlap the water channel!
				w := 1.0 - vec.Smoothstep(innerW, curOuter, d)
				if !isBridgeSeg {
					dryWeight := vec.Smoothstep(waterLevel+0.05, waterLevel+1.6, curH)
					w *= dryWeight
				}
				if w > 0 {
					heights[rowOff+x] = float32(vec.Lerp(curH, th, w))
				}
			}
		}
	}

	return crossings
}

func paintRoadSpline(surfaces []uint8, roadMask []uint8, sw, sh int, sp roadSpline, waterLevel float64, heights []float32, W int, roadAmount float64, rng *splitMixRNG) {
	surfID := SurfRoad
	paintHalfW := 5.6 // ~11.2u straight asphalt highway
	clearHalfW := 9.4 // shoulder kept free of buildings/trees
	if sp.Tier == 2 {
		surfID = SurfGravelRoad
		paintHalfW = 4.8 // ~9.6u high-contrast pale crushed-limestone gravel road (clearly readable in vegetation!)
		clearHalfW = 9.0
	}
	_ = roadAmount
	_ = rng

	for i := 0; i+1 < len(sp.Points); i++ {
		a, b := sp.Points[i], sp.Points[i+1]
		ab := b.Sub(a)
		l2 := ab.LenSq()
		if l2 < 1e-6 {
			continue
		}
		invL2 := 1.0 / l2
		cx0 := clampInt(int(math.Floor(math.Min(a.X, b.X)-clearHalfW))/2, 0, sw-1)
		cx1 := clampInt(int(math.Ceil(math.Max(a.X, b.X)+clearHalfW))/2, 0, sw-1)
		cy0 := clampInt(int(math.Floor(math.Min(a.Y, b.Y)-clearHalfW))/2, 0, sh-1)
		cy1 := clampInt(int(math.Ceil(math.Max(a.Y, b.Y)+clearHalfW))/2, 0, sh-1)

		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2) + 1.0
			for cx := cx0; cx <= cx1; cx++ {
				wx := float64(cx*2) + 1.0
				t := vec.Clamp(((wx-a.X)*ab.X+(wy-a.Y)*ab.Y)*invL2, 0, 1)
				px := a.X + ab.X*t
				py := a.Y + ab.Y*t
				d := math.Hypot(wx-px, wy-py)
				if d > clearHalfW {
					continue
				}
				idx := cy*sw + cx
				if roadMask[idx] < 1 {
					roadMask[idx] = 1
				}
				if d <= paintHalfW {
					hv := float64(heights[clampInt(int(wy), 0, len(heights)/W-1)*W+clampInt(int(wx), 0, W-1)])
					if hv >= waterLevel-0.05 {
						roadMask[idx] = 2
						if surfaces[idx] != SurfRoad || surfID == SurfRoad {
							surfaces[idx] = surfID
						}
					}
				}
			}
		}
	}
}
