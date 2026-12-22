package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmSectorFacilityPlan describes one planned facility inside a sector.
// Factories, Radars, Repair Facilities, and local Power Supplies are 1 building;
// Standalone Power Plants have 2-3 buildings and a higher explicit map-defined PowerOutput.
type gmSectorFacilityPlan struct {
	Kind        string  // mapfmt.FacilityVehicleFactory, FacilityRobotFactory, FacilityPowerStation, FacilityRadar, FacilityRepair
	Standalone  bool    // true for dedicated standalone Power Plants or standalone open-terrain Radar Stations
	PowerOutput float64 // explicit map-defined energy/s written directly into map.json
	Modules     int     // 1 for single-building facilities; 2-3 for Standalone Power Plants
}

// gmZone describes one geography-first territory sector in the standalone "geomorph" generator.
type gmZone struct {
	ID               int
	Name             string
	Poly             []vec.Vec2 // CCW convex/quasi-convex sector polygon
	Centroid         vec.Vec2
	HubPos           vec.Vec2 // naturally flat dry terrace hub (clear of rivers, lakes & brooks)
	HomePlayer       int      // -1 neutral, 0 Blue HQ, 1 Red HQ
	HasFactory       bool
	FactoryKind      string                 // "vehicle" | "robot"
	Facilities       []gmSectorFacilityPlan // 0..3 distinct facilities seated inside this sector
	HasFlag          bool
	IsIsland         bool
	PlannedBuildings int     // continuous settlement size decided pre-roads (0=wilderness, 1-2=outpost, 3-5=mid town, 6-8=large town)
	Demand           float64 // continuous road traffic/economic demand weight (>= 0)
}

// gmRoadEdge connects two neighboring zones in the strategic road graph.
type gmRoadEdge struct {
	A, B  int
	Tier  int // 1 = arterial asphalt highway, 2 = gravel_road country track
	Cost  float64
	InMST bool
}

// gmZoneLayout holds the Geography-First sector partition, paired HQ/factory assignments, and road graph.
type gmZoneLayout struct {
	Zones      []gmZone
	Edges      []gmRoadEdge
	Adj        [][]int
	HQ0, HQ1   int
	MacroScore float64
}

// buildGeomorphZones partitions the converged 4u landscape into ZoneCount geography-aligned sectors,
// seats hubs on naturally flat fluvial terraces, assigns opposing HQs & strictly half-/kind-balanced
// neutral factories, and builds a planar MST + RoadAmount loop graph.
func buildGeomorphZones(gh *geomorphHydro, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) *gmZoneLayout {
	W, H := float64(gh.W), float64(gh.H)
	nZones := clampInt(p.ZoneCount, 3, 25)

	// 1. Build 4u playable-land weight grid (excludes deep open estuary bay water so every zone has dry land!)
	landW := make([]float64, gh.CW*gh.CH)
	for i := 0; i < len(landW); i++ {
		if gh.EstuaryMask[i] > 0.52 {
			landW[i] = 0.0
		} else if gh.LakeOwner[i] > 0 {
			landW[i] = 0.12
		} else if gh.Elev[i] < gh.WaterLevel-0.25 {
			landW[i] = 0.15
		} else {
			landW[i] = 1.0
		}
	}

	// 2. Recursive H/V + river-aware BSP split producing clean staggered polygons (~80%+ H/V borders)
	root := []vec.Vec2{
		{X: 0, Y: 0},
		{X: W, Y: 0},
		{X: W, Y: H},
		{X: 0, Y: H},
	}
	var prevCutsX, prevCutsY []float64
	polys := splitGeomorphPolyBSP(root, nZones, gh, landW, &prevCutsX, &prevCutsY, rng)

	// Subtle convexity-preserving interior vertex bevels (~20% of shared non-border corners) so borders stay clean
	zones := make([]gmZone, len(polys))
	for i, poly := range polys {
		c := gmPolyCentroid(poly)
		hub := findNaturalTerraceHub(poly, c, gh, cfg, rng)
		zones[i] = gmZone{
			ID:         i,
			Name:       fmt.Sprintf("Sector %c", 'A'+(i%26)),
			Poly:       poly,
			Centroid:   c,
			HubPos:     hub,
			HomePlayer: -1,
			HasFlag:    true,
		}
	}

	// 3. Build zone adjacency graph from shared polygon boundary proximity
	adj := make([][]int, len(zones))
	isAdj := make([][]bool, len(zones))
	for i := range zones {
		isAdj[i] = make([]bool, len(zones))
	}
	for i := 0; i < len(zones); i++ {
		for j := i + 1; j < len(zones); j++ {
			if gmPolysTouch(zones[i].Poly, zones[j].Poly, 4.0) {
				adj[i] = append(adj[i], j)
				adj[j] = append(adj[j], i)
				isAdj[i][j] = true
				isAdj[j][i] = true
			}
		}
	}
	// Guarantee connected adjacency graph even if floating tolerances missed a corner
	for i := range zones {
		if len(adj[i]) == 0 && len(zones) > 1 {
			bestJ := (i + 1) % len(zones)
			bestD := math.Inf(1)
			for j := range zones {
				if j != i {
					if d := zones[i].HubPos.Dist(zones[j].HubPos); d < bestD {
						bestD = d
						bestJ = j
					}
				}
			}
			adj[i] = append(adj[i], bestJ)
			adj[bestJ] = append(adj[bestJ], i)
		}
	}

	// 4. Build 4u data-driven Stage-4 traversal cost grid (cliffs, hillslopes, wetlands, brooks, rivers, lakes/estuaries)
	//    in real seconds per world unit, and select opposing peripheral HQ zones by geodesic fairness!
	cost4u := buildGeomorphStage4CostGrid(gh, p, cfg)
	hq0, hq1, geoGrid0, geoGrid1 := selectGeomorphHQs(zones, gh, cost4u, p, cfg, rng)
	zones[hq0].HomePlayer = 0
	zones[hq0].HasFlag = false
	zones[hq0].Name = "Blue HQ"
	zones[hq1].HomePlayer = 1
	zones[hq1].HasFlag = false
	zones[hq1].Name = "Red HQ"

	// Sample exact 4u Stage-4 geodesic travel times (in seconds) from HQ0 & HQ1 to every zone hub.
	gDist0 := make([]float64, len(zones))
	gDist1 := make([]float64, len(zones))
	for zi, z := range zones {
		gDist0[zi] = gmSampleGrid4u(geoGrid0, gh.CW, gh.CH, z.HubPos)
		gDist1[zi] = gmSampleGrid4u(geoGrid1, gh.CW, gh.CH, z.HubPos)
	}

	gd := cfg.ResolvedGameData()
	hqSec := gDist0[hq1]
	if hqSec >= 1e5 {
		hqSec = zones[hq0].HubPos.Dist(zones[hq1].HubPos) / 9.0
	} else if gDist1[hq0] < 1e5 {
		hqSec = 0.5 * (hqSec + gDist1[hq0])
	}
	_, tBase, tau := characteristicTimescales(gd, hqSec)

	// 5. Assign strictly geodesic-matched factories and continuous settlement/demand weights BEFORE Stage 7 roads!
	placedFacs, halfMis := assignGeomorphFactories(zones, hq0, hq1, gDist0, gDist1, p, cfg, tBase, rng)
	assignGeomorphZoneDemands(zones, p, rng)

	// 6. Build strategic road graph (retained for zone connectivity metadata).
	edges := buildGeomorphRoadGraph(zones, adj, hq0, hq1, gh, p, rng)

	// 7. Compute Tier-1 macro score directly from exact Stage-4 geodesic fairness (in real seconds)!
	hqDist := zones[hq0].HubPos.Dist(zones[hq1].HubPos)
	facRelVal := 2.5
	if gd != nil {
		hqBase := math.Max(4.0, gd.Economy.EffectiveHQBaseEnergy())
		facRelVal = math.Max(1.4, factoryProductionFlowValue(mapfmt.FacilityVehicleFactory, gd, nil)/(0.5*hqBase))
	}
	var fac0, fac1, flg0, flg1 []float64
	var reach0, reach1 float64
	unreachCnt := 0
	sideRatio := cfg.ResolvedFairnessConfig().SideOwnershipRatio
	blueZones, redZones := 0, 0
	for zi, z := range zones {
		if zi == hq0 || zi == hq1 {
			continue
		}
		d0 := gDist0[zi]
		d1 := gDist1[zi]
		if d0 >= 1e5 || d1 >= 1e5 {
			unreachCnt++
			continue
		}
		if d0 < d1*sideRatio {
			blueZones++
		} else if d1 < d0*sideRatio {
			redZones++
		}
		flg0 = append(flg0, d0)
		flg1 = append(flg1, d1)
		val := 1.0
		if z.HasFactory {
			val = facRelVal
			fac0 = append(fac0, d0)
			fac1 = append(fac1, d1)
		}
		reach0 += val * math.Exp(-d0/tau)
		reach1 += val * math.Exp(-d1/tau)
	}
	reachParity := vec.Clamp(1.0-math.Abs(reach0-reach1)/math.Max(1e-6, reach0+reach1)*2.4, 0, 1)
	sort.Float64s(fac0)
	sort.Float64s(fac1)
	facParity := 0.0
	if len(fac0) > 0 {
		facParity, _ = sortedCurveParity(fac0, fac1, tBase, 2.8, 0.12, 1.8)
	}
	sort.Float64s(flg0)
	sort.Float64s(flg1)
	flgParity := 1.0
	if len(flg0) > 0 {
		k := minInt(3, len(flg0))
		earlyP, _ := sortedCurveParity(flg0[:k], flg1[:k], tBase, 2.4, 0.16, 1.1)
		fullP, _ := sortedCurveParity(flg0, flg1, tBase, 2.1, 0.18, 0.9)
		flgParity = 0.62*earlyP + 0.38*fullP
	}

	diag := math.Hypot(W, H)
	hqSepScore := vec.Clamp((hqDist/diag-0.42)/0.38, 0, 1)
	elevDiff := math.Abs(gmSampleElev4u(gh, zones[hq0].HubPos) - gmSampleElev4u(gh, zones[hq1].HubPos))
	elevBal := 1.0 - vec.Clamp(elevDiff/10.0, 0, 1)
	dryHubs := 0
	for _, z := range zones {
		if gmSampleElev4u(gh, z.HubPos) > gh.WaterLevel+0.25 {
			dryHubs++
		}
	}
	hubScore := float64(dryHubs) / float64(maxInt(1, len(zones)))
	zoneHalfPen := 0.16 * float64(absInt(blueZones-redZones))
	macroScore := 0.40*facParity + 0.22*reachParity + 0.22*flgParity + 0.07*hqSepScore + 0.04*elevBal + 0.05*hubScore - zoneHalfPen
	if unreachCnt > 0 {
		macroScore -= 0.45 * float64(unreachCnt)
	}
	if halfMis > 0 {
		macroScore -= 0.50 * float64(halfMis)
	}
	if len(zones) >= 4 && placedFacs < 2 {
		macroScore -= 0.80
	}

	return &gmZoneLayout{
		Zones:      zones,
		Edges:      edges,
		Adj:        adj,
		HQ0:        hq0,
		HQ1:        hq1,
		MacroScore: macroScore,
	}
}

func splitGeomorphPolyBSP(
	poly []vec.Vec2,
	k int,
	gh *geomorphHydro,
	landW []float64,
	prevCutsX, prevCutsY *[]float64,
	rng *splitMixRNG,
) [][]vec.Vec2 {
	if k <= 1 {
		return [][]vec.Vec2{poly}
	}
	minX, minY, maxX, maxY := gmPolyBBox(poly)
	bw, bh := maxX-minX, maxY-minY
	if bw < 24 || bh < 24 {
		return [][]vec.Vec2{poly}
	}

	k1 := k / 2
	k2 := k - k1
	if k >= 3 && rng.Chance(0.35) && k1 > 1 {
		k1--
		k2++
	}
	targetFrac := float64(k1) / float64(k)

	// Choose split axis preferring longer dimension (with organic tie-breaking)
	vert := bw > bh*1.08
	if math.Abs(bw-bh) <= math.Max(bw, bh)*0.12 {
		vert = rng.Chance(0.5)
	}

	// Find coordinate along chosen axis that divides playable land area by targetFrac,
	// nudging onto any nearby trunk river centerline and staggering away from prior collinear cuts!
	const bins = 24
	binW := make([]float64, bins)
	totalW := 0.0
	gx0 := clampInt(int(minX/gmCellSize), 0, gh.CW-1)
	gx1 := clampInt(int(maxX/gmCellSize), 0, gh.CW-1)
	gy0 := clampInt(int(minY/gmCellSize), 0, gh.CH-1)
	gy1 := clampInt(int(maxY/gmCellSize), 0, gh.CH-1)
	for gy := gy0; gy <= gy1; gy++ {
		wy := (float64(gy) + 0.5) * gmCellSize
		for gx := gx0; gx <= gx1; gx++ {
			wx := (float64(gx) + 0.5) * gmCellSize
			if !pointInConvexPoly(vec.V2(wx, wy), poly) {
				continue
			}
			w := landW[gy*gh.CW+gx]
			var u float64
			if vert {
				u = (wx - minX) / math.Max(1, bw)
			} else {
				u = (wy - minY) / math.Max(1, bh)
			}
			bi := clampInt(int(u*float64(bins)), 0, bins-1)
			binW[bi] += w
			totalW += w
		}
	}

	splitFrac := targetFrac
	if totalW > 1.0 {
		want := totalW * targetFrac
		acc := 0.0
		for bi := 0; bi < bins; bi++ {
			if acc+binW[bi] >= want {
				rem := want - acc
				inBin := 0.5
				if binW[bi] > 1e-6 {
					inBin = vec.Clamp(rem/binW[bi], 0, 1)
				}
				splitFrac = (float64(bi) + inBin) / float64(bins)
				break
			}
			acc += binW[bi]
		}
	}
	splitFrac = vec.Clamp(splitFrac, 0.30, 0.70)

	var coord float64
	if vert {
		coord = minX + bw*splitFrac
		// Stagger away from prior X cuts proportionally to avoid ugly 4-way '+' checkerboard crosses without distorting small zones!
		stagger := math.Min(28.0, bw*0.15)
		for _, pc := range *prevCutsX {
			if math.Abs(coord-pc) < stagger {
				if coord >= pc {
					coord = math.Min(maxX-bw*0.28, pc+stagger*1.12)
				} else {
					coord = math.Max(minX+bw*0.28, pc-stagger*1.12)
				}
			}
		}
		// Gently snap onto a nearby trunk river if one runs vertically near coord!
		coord = snapCutToTrunkRiver(coord, true, minY, maxY, gh, bw*0.10)
		*prevCutsX = append(*prevCutsX, coord)
	} else {
		coord = minY + bh*splitFrac
		stagger := math.Min(28.0, bh*0.15)
		for _, pc := range *prevCutsY {
			if math.Abs(coord-pc) < stagger {
				if coord >= pc {
					coord = math.Min(maxY-bh*0.28, pc+stagger*1.12)
				} else {
					coord = math.Max(minY+bh*0.28, pc-stagger*1.12)
				}
			}
		}
		coord = snapCutToTrunkRiver(coord, false, minX, maxX, gh, bh*0.10)
		*prevCutsY = append(*prevCutsY, coord)
	}

	// Keep ~82% strictly crisp H/V; occasionally apply a gentle subtle diagonal angle (~8-15 deg) for variety
	var pA, pB vec.Vec2
	tilt := 0.0
	if rng.Chance(0.18) {
		tilt = rng.Range(-0.14, 0.14)
	}
	if vert {
		pA = vec.V2(coord-bh*0.5*tilt, minY-10)
		pB = vec.V2(coord+bh*0.5*tilt, maxY+10)
	} else {
		pA = vec.V2(minX-10, coord-bw*0.5*tilt)
		pB = vec.V2(maxX+10, coord+bw*0.5*tilt)
	}

	left := clipConvexPolyHalfPlane(poly, pA, pB, true)
	right := clipConvexPolyHalfPlane(poly, pA, pB, false)
	if len(left) < 3 || len(right) < 3 {
		// Safe axis-aligned fallback
		if vert {
			pA, pB = vec.V2(coord, minY-10), vec.V2(coord, maxY+10)
		} else {
			pA, pB = vec.V2(minX-10, coord), vec.V2(maxX+10, coord)
		}
		left = clipConvexPolyHalfPlane(poly, pA, pB, true)
		right = clipConvexPolyHalfPlane(poly, pA, pB, false)
		if len(left) < 3 || len(right) < 3 {
			return [][]vec.Vec2{poly}
		}
	}

	out := splitGeomorphPolyBSP(left, k1, gh, landW, prevCutsX, prevCutsY, rng)
	out = append(out, splitGeomorphPolyBSP(right, k2, gh, landW, prevCutsX, prevCutsY, rng)...)
	return out
}

func snapCutToTrunkRiver(coord float64, vert bool, spanMin, spanMax float64, gh *geomorphHydro, maxShift float64) float64 {
	if len(gh.Rivers) == 0 || maxShift < 8.0 {
		return coord
	}
	var sum float64
	var cnt int
	for _, rp := range gh.Rivers[0].Points {
		if vert {
			if rp.Y >= spanMin && rp.Y <= spanMax && math.Abs(rp.X-coord) <= maxShift {
				sum += rp.X
				cnt++
			}
		} else {
			if rp.X >= spanMin && rp.X <= spanMax && math.Abs(rp.Y-coord) <= maxShift {
				sum += rp.Y
				cnt++
			}
		}
	}
	if cnt >= 4 {
		return sum / float64(cnt)
	}
	return coord
}

// findNaturalTerraceHub picks the best naturally flat, dry fluvial terrace or gentle bench inside poly.
func findNaturalTerraceHub(poly []vec.Vec2, centroid vec.Vec2, gh *geomorphHydro, cfg RefineConfig, rng *splitMixRNG) vec.Vec2 {
	minX, minY, maxX, maxY := gmPolyBBox(poly)
	margin := 38.0
	gx0 := clampInt(int(math.Max(margin, minX+18.0)/gmCellSize), 3, gh.CW-4)
	gx1 := clampInt(int(math.Min(float64(gh.W)-margin, maxX-18.0)/gmCellSize), 3, gh.CW-4)
	gy0 := clampInt(int(math.Max(margin, minY+18.0)/gmCellSize), 3, gh.CH-4)
	gy1 := clampInt(int(math.Min(float64(gh.H)-margin, maxY-18.0)/gmCellSize), 3, gh.CH-4)

	bestPos := centroid
	bestScore := -1e9
	diag := math.Max(40.0, math.Hypot(maxX-minX, maxY-minY))
	gentle := cfg.GentleMaxSlope
	if gentle <= 0 {
		gentle = 0.30
	}

	step := 2
	if (gx1-gx0)*(gy1-gy0) > 2500 {
		step = 3
	}
	for gy := gy0; gy <= gy1; gy += step {
		wy := (float64(gy) + 0.5) * gmCellSize
		for gx := gx0; gx <= gx1; gx += step {
			wx := (float64(gx) + 0.5) * gmCellSize
			pt := vec.V2(wx, wy)
			if !pointInConvexPoly(pt, poly) {
				continue
			}
			idx := gy*gh.CW + gx
			if gh.EstuaryMask[idx] > 0.08 || gh.LakeOwner[idx] > 0 || gh.Elev[idx] < gh.WaterLevel+0.28 {
				continue
			}
			// Must keep clear of all river channels, springheads, contour lakes, oxbows, and playable-island rings.
			nearLake := false
			for dy := -4; dy <= 4 && !nearLake; dy++ {
				ny := clampInt(gy+dy, 0, gh.CH-1)
				for dx := -4; dx <= 4; dx++ {
					nx := clampInt(gx+dx, 0, gh.CW-1)
					if gh.LakeOwner[ny*gh.CW+nx] > 0 || gh.EstuaryMask[ny*gh.CW+nx] > 0.20 {
						nearLake = true
						break
					}
				}
			}
			if nearLake {
				continue
			}
			riverClear := true
			for _, rv := range gh.Rivers {
				for k := 0; k < len(rv.Points); k += 2 {
					clr := rv.HalfWidths[k] + 26.0
					if pt.DistSq(rv.Points[k]) < clr*clr {
						riverClear = false
						break
					}
				}
				if riverClear && rv.HasSpring && len(rv.HalfWidths) > 0 {
					sClr := rv.HalfWidths[0]*1.8 + 26.0
					if pt.DistSq(rv.SpringPos) < sClr*sClr {
						riverClear = false
					}
				}
				if !riverClear {
					break
				}
			}
			if !riverClear {
				continue
			}
			for _, lk := range gh.Lakes {
				if pt.Dist(lk.Center) < lk.Radius+22.0 {
					riverClear = false
					break
				}
			}
			if !riverClear {
				continue
			}
			for _, ox := range gh.Oxbows {
				if pt.Dist(ox.Center) < ox.ArcR+ox.TubeHalf+16.0 {
					riverClear = false
					break
				}
			}
			if !riverClear {
				continue
			}
			for _, isl := range gh.Islands {
				if isl.Playable && !isl.IsDelta {
					chanW := math.Max(14.0, isl.HalfWidth*0.58)
					ringR := math.Max(isl.HalfLen+chanW*1.65, isl.HalfWidth+chanW*1.55) + 14.0
					if pt.Dist(isl.Center) < ringR {
						riverClear = false
						break
					}
				}
			}
			if !riverClear {
				continue
			}

			// Local 4u slope estimate
			sl := gmSlope4u(gh, gx, gy)
			if sl > gentle*1.15 {
				continue
			}
			centDist := pt.Dist(centroid) / diag
			// Strongly prefer naturally flat terraces (low slope, moderate elevation, centered in sector)
			score := (1.0 - sl/math.Max(0.1, gentle)) * 3.0
			score -= centDist * 3.0
			score -= gh.Uplift[idx] * 1.4
			// Slight bonus for sitting near a gentle fluvial valley terrace (sediment > 0.1)
			score += math.Min(0.6, gh.Sediment[idx]*0.5)
			score += rng.Range(-0.12, 0.12)
			if score > bestScore {
				bestScore = score
				bestPos = pt
			}
		}
	}

	// Relaxed dry-land fallback: NEVER return an underwater lake/estuary centroid if any dry ground
	// exists inside poly!
	if bestScore <= -1e8 {
		for gy := gy0; gy <= gy1; gy += 2 {
			wy := (float64(gy) + 0.5) * gmCellSize
			for gx := gx0; gx <= gx1; gx += 2 {
				wx := (float64(gx) + 0.5) * gmCellSize
				pt := vec.V2(wx, wy)
				if !pointInConvexPoly(pt, poly) {
					continue
				}
				idx := gy*gh.CW + gx
				if gh.EstuaryMask[idx] > 0.18 || gh.LakeOwner[idx] > 0 || gh.ChannelDepth[idx] > 0.10 || gh.Elev[idx] < gh.WaterLevel+0.15 {
					continue
				}
				sl := gmSlope4u(gh, gx, gy)
				sc := -sl*2.5 - (pt.Dist(centroid)/diag)*1.5 + math.Min(1.0, gh.Elev[idx]-gh.WaterLevel)*0.4
				if sc > bestScore {
					bestScore = sc
					bestPos = pt
				}
			}
		}
	}
	bestPos.X = vec.Clamp(bestPos.X, 46, float64(gh.W-46))
	bestPos.Y = vec.Clamp(bestPos.Y, 46, float64(gh.H-46))
	return bestPos
}

// reconcileGeomorphZoneHubsWithTerrain validates every zone's HubPos against the finalized 1u
// carved heightmap & 2u surfaces immediately after Stage 5B/6 so Stage 7 roads and Stage 8
// towns/flags share ONE guaranteed-dry source of truth (zero drowned hubs or bridges to lakes!).
func reconcileGeomorphZoneHubsWithTerrain(zl *gmZoneLayout, gt *gmTerrain, cfg RefineConfig) {
	if zl == nil || gt == nil {
		return
	}
	wl := gt.WaterLevel
	sw, sh := gt.SW, gt.SH
	maxSl := math.Max(0.35, cfg.MaxSlope)

	isDryHub := func(pt vec.Vec2, minWaterDist float64) bool {
		if !gmInsideMap(pt, gt.W, gt.H, 24.0) {
			return false
		}
		cx := clampInt(int(pt.X)/2, 0, sw-1)
		cy := clampInt(int(pt.Y)/2, 0, sh-1)
		idx := cy*sw + cx
		if gt.Surfaces[idx] == SurfWater || gt.Surfaces[idx] == SurfLava || gt.LakeMask2u[idx] > 0 {
			return false
		}
		if float64(gt.WaterDist[idx]) < minWaterDist {
			return false
		}
		if gt.sampleHeight1u(pt.X, pt.Y) < wl+0.25 {
			return false
		}
		return gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(pt.X), int(pt.Y), 3) <= maxSl*0.85
	}

	for zi := range zl.Zones {
		z := &zl.Zones[zi]
		if isDryHub(z.HubPos, 8.0) {
			continue
		}
		minX, minY, maxX, maxY := gmPolyBBox(z.Poly)
		cx0 := clampInt(int(math.Max(28.0, minX+8.0))/2, 1, sw-2)
		cx1 := clampInt(int(math.Min(float64(gt.W)-28.0, maxX-8.0))/2, 1, sw-2)
		cy0 := clampInt(int(math.Max(28.0, minY+8.0))/2, 1, sh-2)
		cy1 := clampInt(int(math.Min(float64(gt.H)-28.0, maxY-8.0))/2, 1, sh-2)

		// Pass 1: clean dry interior spot with generous shoreline clearance; Pass 2: any dry passable spot.
		bestPos := z.HubPos
		found := false
		for pass := 0; pass < 2 && !found; pass++ {
			minWD := 10.0
			minRelH := 0.30
			slLim := maxSl * 0.80
			if pass == 1 {
				minWD = 3.0
				minRelH = 0.15
				slLim = maxSl
			}
			bestScore := -1e9
			for cy := cy0; cy <= cy1; cy += 2 {
				wy := float64(cy*2) + 1.0
				for cx := cx0; cx <= cx1; cx += 2 {
					wx := float64(cx*2) + 1.0
					pt := vec.V2(wx, wy)
					if !pointInConvexPoly(pt, z.Poly) {
						continue
					}
					idx := cy*sw + cx
					if gt.Surfaces[idx] == SurfWater || gt.Surfaces[idx] == SurfLava || gt.LakeMask2u[idx] > 0 {
						continue
					}
					wd := float64(gt.WaterDist[idx])
					if wd < minWD {
						continue
					}
					h := gt.sampleHeight1u(wx, wy)
					if h < wl+minRelH {
						continue
					}
					sl := gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(wx), int(wy), 3)
					if sl > slLim {
						continue
					}
					sc := math.Min(wd, 28.0)*0.35 - sl*4.0 - pt.Dist(z.HubPos)*0.025
					if gt.Surfaces[idx] == SurfSwamp || gt.Surfaces[idx] == SurfMarsh {
						sc -= 3.5
					}
					if sc > bestScore {
						bestScore = sc
						bestPos = pt
						found = true
					}
				}
			}
		}
		if found {
			z.HubPos = bestPos
		}
	}
}

// buildGeomorphStage4CostGrid constructs a fast 4u traversal-slowness grid (in seconds per world unit)
// directly from Stage 3 hydrology/elevation and live GameData unit/surface/slope mobility profiles.
func buildGeomorphStage4CostGrid(gh *geomorphHydro, p GenerateParams, cfg RefineConfig) []float64 {
	gd := cfg.ResolvedGameData()
	profs := BuildMobilityProfiles(gd, nil, cfg, gh.W, gh.H)
	groundSlow := gmBlendedSurfaceSlownessSec(profs, SurfGround)
	if groundSlow <= 0 {
		groundSlow = 0.11
	}
	marshSlow := gmBlendedSurfaceSlownessSec(profs, SurfMarsh)
	swampSlow := gmBlendedSurfaceSlownessSec(profs, SurfSwamp)
	sandSlow := gmBlendedSurfaceSlownessSec(profs, SurfSand)
	rockSlow := gmBlendedSurfaceSlownessSec(profs, SurfRock)

	gentle := effectiveGentleSlope(cfg, gd)
	maxSl := cfg.MaxSlope
	if gd != nil {
		maxSl = effectiveLocomotionMaxSlope(cfg, gd, data.LocomotionTracks)
	}
	if maxSl <= gentle+0.02 {
		maxSl = 0.65
	}
	slopeSpan := math.Max(0.05, maxSl-gentle)

	minWade, maxWade := 0.48, 0.92
	if len(profs) > 0 {
		minWade = math.Inf(1)
		maxWade = 0.0
		for _, pr := range profs {
			if pr.WadeDepth < minWade {
				minWade = pr.WadeDepth
			}
			if pr.WadeDepth > maxWade {
				maxWade = pr.WadeDepth
			}
		}
	}

	total := gh.CW * gh.CH

	riverCrossMult := 6.5
	if p.RoadAmount < 0.15 {
		riverCrossMult = 18.0
	}

	cost := make([]float64, total)
	for gy := 0; gy < gh.CH; gy++ {
		for gx := 0; gx < gh.CW; gx++ {
			idx := gy*gh.CW + gx
			if gh.EstuaryMask[idx] > 0.48 || gh.LakeOwner[idx] > 0 {
				cost[idx] = 1e6
				continue
			}
			h := gh.Elev[idx]
			if dep := float64(gh.ChannelDepth[idx]); dep > 0 {
				if dep <= minWade+0.04 {
					cost[idx] = groundSlow / 0.58 // universally fordable shallow river riffle
				} else if dep <= maxWade {
					cost[idx] = groundSlow * 2.6 // intermediate reach: tracked/robots wade, wheeled detour/bridge
				} else {
					cost[idx] = groundSlow * riverCrossMult // deep river channel requiring bridge/ford
				}
				continue
			}
			if h < gh.WaterLevel-minWade {
				cost[idx] = 1e6
				continue
			}
			sl := gmSlope4u(gh, gx, gy)
			if sl > maxSl*0.96 {
				cost[idx] = 1e6
				continue
			}
			c := groundSlow
			if sl > gentle {
				ratio := vec.Clamp((sl-gentle)/slopeSpan, 0, 1)
				c *= 1.0 + 0.45*ratio*ratio
			}
			// Wetland/swamp slowdown estimated from topographic wetness + Humidity using GameData speeds!
			twi := vec.Clamp((math.Log(1.0+gh.FlowArea[idx])/(sl+0.12))/14.0, 0, 1)
			wetness := twi * (0.45 + 0.85*p.Humidity)
			if h < gh.WaterLevel+2.2 && wetness > 0.50 && p.Humidity > 0.25 {
				t := vec.Clamp((wetness-0.50)/0.36, 0, 1)
				if wetness > 0.76 && p.Humidity > 0.45 {
					c *= vec.Lerp(marshSlow/groundSlow, swampSlow/groundSlow, vec.Clamp((wetness-0.76)/0.24, 0, 1))
				} else {
					c *= vec.Lerp(1.0, marshSlow/groundSlow, t)
				}
			} else if p.Humidity < 0.25 {
				c *= vec.Lerp(1.0, sandSlow/groundSlow, (0.25-p.Humidity)/0.25)
			}
			if gh.Uplift[idx] > 0.48 {
				c *= vec.Lerp(1.0, rockSlow/groundSlow, vec.Clamp((gh.Uplift[idx]-0.48)/0.45, 0, 1))
			}
			cost[idx] = c
		}
	}
	return cost
}

func gmSampleGrid4u(grid []float64, cw, ch int, pt vec.Vec2) float64 {
	if len(grid) == 0 {
		return 1e9
	}
	gx := clampInt(int(pt.X/gmCellSize), 0, cw-1)
	gy := clampInt(int(pt.Y/gmCellSize), 0, ch-1)
	v := grid[gy*cw+gx]
	if v >= 1e5 {
		for dy := -1; dy <= 1; dy++ {
			ny := clampInt(gy+dy, 0, ch-1)
			for dx := -1; dx <= 1; dx++ {
				nx := clampInt(gx+dx, 0, cw-1)
				if c := grid[ny*cw+nx]; c < v {
					v = c
				}
			}
		}
	}
	return v
}

func selectGeomorphHQs(zones []gmZone, gh *geomorphHydro, cost4u []float64, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) (int, int, []float64, []float64) {
	if len(zones) < 2 {
		return 0, 0, nil, nil
	}
	W, H := float64(gh.W), float64(gh.H)
	diag := math.Hypot(W, H)
	cx, cy := W*0.5, H*0.5
	tiltPerp := vec.V2(-gh.TiltDir.Y, gh.TiltDir.X)

	// Rank dry peripheral zones as candidate HQ sites so Dijkstra only runs from the ~8 best candidates!
	type hqCand struct {
		id    int
		score float64
		elev  float64
	}
	cands := make([]hqCand, 0, len(zones))
	for i, z := range zones {
		hi := gmSampleElev4u(gh, z.HubPos)
		if hi < gh.WaterLevel+0.28 {
			continue
		}
		periph := z.HubPos.Dist(vec.V2(cx, cy)) / (diag * 0.5)
		sc := periph*2.2 - math.Max(0, hi-gh.WaterLevel-10.0)*0.08 + rng.Range(-0.08, 0.08)
		cands = append(cands, hqCand{id: i, score: sc, elev: hi})
	}
	if len(cands) < 2 {
		for i, z := range zones {
			cands = append(cands, hqCand{id: i, elev: gmSampleElev4u(gh, z.HubPos)})
		}
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].score > cands[j].score })
	maxCands := 8
	if gh.W*gh.H >= 2048*1536 {
		maxCands = 6
	}
	if len(cands) > maxCands {
		cands = cands[:maxCands]
	}

	// Run 4u Dijkstra once per candidate HQ hub (~1.5 ms each) to get true Stage-4 geodesic distances!
	candGrids := make([][]float64, len(cands))
	candHubDists := make([][]float64, len(cands))
	for ci, c := range cands {
		grid := dijkstraRealGridSafe(cost4u, gh.CW, gh.CH, int(gmCellSize), zones[c.id].HubPos)
		candGrids[ci] = grid
		hd := make([]float64, len(zones))
		for zi, z := range zones {
			hd[zi] = gmSampleGrid4u(grid, gh.CW, gh.CH, z.HubPos)
		}
		candHubDists[ci] = hd
	}

	gd := cfg.ResolvedGameData()
	sideRatio := cfg.ResolvedFairnessConfig().SideOwnershipRatio
	bestCI, bestCJ := 0, minInt(1, len(cands)-1)
	bestScore := -1e9
	wantFacs := desiredGeomorphFactoryCount(maxInt(0, len(zones)-2), p)

	for ci := 0; ci < len(cands); ci++ {
		i := cands[ci].id
		hi := cands[ci].elev
		d0 := candHubDists[ci]
		for cj := ci + 1; cj < len(cands); cj++ {
			j := cands[cj].id
			hj := cands[cj].elev
			d1 := candHubDists[cj]

			euclidD := zones[i].HubPos.Dist(zones[j].HubPos)
			if euclidD < diag*0.38 {
				continue
			}
			// Reject HQ pairs that cannot reach each other on Stage-4 terrain.
			if d0[j] >= 1e5 || d1[i] >= 1e5 {
				continue
			}
			_, tBase, tau := characteristicTimescales(gd, 0.5*(d0[j]+d1[i]))

			mid := zones[i].HubPos.Lerp(zones[j].HubPos, 0.5)
			midOff := mid.Dist(vec.V2(cx, cy)) / (diag * 0.5)
			elevBal := 1.0 - vec.Clamp(math.Abs(hi-hj)/10.0, 0, 1)
			axis := zones[j].HubPos.Sub(zones[i].HubPos).Norm()
			crossBonus := math.Abs(axis.Dot(tiltPerp)) * 0.35
			if gh.WaterStyle == "estuary" {
				crossBonus *= 2.4
			}

			var blueSide, redSide, midSide []int
			var flg0, flg1 []float64
			var reach0, reach1 float64
			unreach := 0
			for k := 0; k < len(zones); k++ {
				if k == i || k == j {
					continue
				}
				dk0, dk1 := d0[k], d1[k]
				if dk0 >= 1e5 || dk1 >= 1e5 {
					unreach++
					continue
				}
				flg0 = append(flg0, dk0)
				flg1 = append(flg1, dk1)
				reach0 += math.Exp(-dk0 / tau)
				reach1 += math.Exp(-dk1 / tau)
				if dk0 < dk1*sideRatio {
					blueSide = append(blueSide, k)
				} else if dk1 < dk0*sideRatio {
					redSide = append(redSide, k)
				} else {
					midSide = append(midSide, k)
				}
			}

			reachParity := vec.Clamp(1.0-math.Abs(reach0-reach1)/math.Max(1e-6, reach0+reach1)*2.4, 0, 1)
			sort.Float64s(flg0)
			sort.Float64s(flg1)
			flgParity := 1.0
			if len(flg0) > 0 {
				m := minInt(3, len(flg0))
				earlyP, _ := sortedCurveParity(flg0[:m], flg1[:m], tBase, 2.4, 0.16, 1.1)
				fullP, _ := sortedCurveParity(flg0, flg1, tBase, 2.1, 0.18, 0.9)
				flgParity = 0.62*earlyP + 0.38*fullP
			}

			// Evaluate exact factory pairing symmetry achievable for this HQ pair!
			pairs := matchBalancedZonePairs(blueSide, redSide, d0, d1, nil, minInt(wantFacs/2, minInt(len(blueSide), len(redSide))), tBase)
			facParity := 0.0
			var fac0, fac1 []float64
			for _, pr := range pairs {
				fac0 = append(fac0, d0[pr[0]], d0[pr[1]])
				fac1 = append(fac1, d1[pr[0]], d1[pr[1]])
			}
			for _, mi := range midSide {
				if len(fac0) >= wantFacs {
					break
				}
				fac0 = append(fac0, d0[mi])
				fac1 = append(fac1, d1[mi])
			}
			if len(fac0) > 0 {
				facParity, _ = sortedCurveParity(fac0, fac1, tBase, 2.8, 0.12, 1.8)
			}

			unreachFrac := float64(unreach) / float64(maxInt(1, len(zones)-2))
			halfCountDiff := float64(absInt(len(blueSide) - len(redSide)))
			sc := 2.6*facParity + 1.8*reachParity + 1.7*flgParity +
				1.3*(euclidD/diag) + 0.55*elevBal - 0.65*midOff + crossBonus -
				0.52*halfCountDiff - 4.5*unreachFrac + rng.Range(-0.04, 0.04)
			if len(pairs) == 0 && len(midSide) == 0 {
				sc -= 3.0
			}
			if sc > bestScore {
				bestScore = sc
				bestCI, bestCJ = ci, cj
			}
		}
	}

	bestA, bestB := cands[bestCI].id, cands[bestCJ].id
	gridA, gridB := candGrids[bestCI], candGrids[bestCJ]
	// Deterministic orientation: Blue (HQ0) prefers West/North-West side
	if zones[bestA].HubPos.X+zones[bestA].HubPos.Y*0.35 > zones[bestB].HubPos.X+zones[bestB].HubPos.Y*0.35 {
		bestA, bestB = bestB, bestA
		gridA, gridB = gridB, gridA
	}
	return bestA, bestB, gridA, gridB
}

func gmZoneGraphDijkstra(n int, edges []gmRoadEdge, start int) []float64 {
	dist := make([]float64, n)
	used := make([]bool, n)
	for i := range dist {
		dist[i] = 1e9
	}
	if start < 0 || start >= n {
		return dist
	}
	dist[start] = 0
	adj := make([][]gmRoadEdge, n)
	for _, e := range edges {
		adj[e.A] = append(adj[e.A], e)
		adj[e.B] = append(adj[e.B], gmRoadEdge{A: e.B, B: e.A, Cost: e.Cost, Tier: e.Tier, InMST: e.InMST})
	}
	for step := 0; step < n; step++ {
		u := -1
		best := 1e9
		for i := 0; i < n; i++ {
			if !used[i] && dist[i] < best {
				best = dist[i]
				u = i
			}
		}
		if u < 0 {
			break
		}
		used[u] = true
		for _, e := range adj[u] {
			w := e.Cost
			if e.Tier == 1 {
				w *= 0.85
			}
			if nd := dist[u] + w; nd < dist[e.B] {
				dist[e.B] = nd
			}
		}
	}
	return dist
}

func assignGeomorphFactories(zones []gmZone, hq0, hq1 int, gDist0, gDist1 []float64, p GenerateParams, cfg RefineConfig, tBase float64, rng *splitMixRNG) (int, int) {
	neutral := make([]int, 0, len(zones))
	for i := range zones {
		if i != hq0 && i != hq1 {
			neutral = append(neutral, i)
		}
	}
	if len(neutral) == 0 {
		return 0, 0
	}
	target := desiredGeomorphFactoryCount(len(neutral), p)
	sideRatio := cfg.ResolvedFairnessConfig().SideOwnershipRatio

	var blueSide, redSide, midSide []int
	for _, zi := range neutral {
		d0 := gDist0[zi]
		d1 := gDist1[zi]
		if d0 >= 1e5 || d1 >= 1e5 {
			continue
		}
		if d0 < d1*sideRatio {
			blueSide = append(blueSide, zi)
		} else if d1 < d0*sideRatio {
			redSide = append(redSide, zi)
		} else {
			midSide = append(midSide, zi)
		}
	}
	sort.Slice(midSide, func(i, j int) bool {
		di := math.Abs(gDist0[midSide[i]] - gDist1[midSide[i]])
		dj := math.Abs(gDist0[midSide[j]] - gDist1[midSide[j]])
		return di < dj
	})

	pairs := matchBalancedZonePairs(blueSide, redSide, gDist0, gDist1, nil, minInt(target/2, minInt(len(blueSide), len(redSide))), tBase)
	placed := 0
	blueCnt, redCnt := 0, 0
	for k, pr := range pairs {
		kind := "vehicle"
		if k%2 == 1 {
			kind = "robot"
		} else if k == 0 && len(pairs) == 1 && rng.Chance(0.35) {
			kind = "robot"
		}
		bi, ri := pr[0], pr[1]
		zones[bi].HasFactory = true
		zones[bi].FactoryKind = kind
		zones[ri].HasFactory = true
		zones[ri].FactoryKind = kind
		blueCnt++
		redCnt++
		placed += 2
	}
	// If odd target or unpaired slots remain, place them strictly in contested central zones!
	for k := 0; k < len(midSide) && placed < target; k++ {
		mi := midSide[k]
		kind := "vehicle"
		if placed%2 == 1 {
			kind = "robot"
		}
		zones[mi].HasFactory = true
		zones[mi].FactoryKind = kind
		placed++
	}
	// Zero-factory guard: ensure at least 2 factories when neutral zones exist!
	if placed == 0 && len(neutral) > 0 {
		byBal := append([]int(nil), neutral...)
		sort.Slice(byBal, func(i, j int) bool {
			di := math.Abs(gDist0[byBal[i]] - gDist1[byBal[i]])
			dj := math.Abs(gDist0[byBal[j]] - gDist1[byBal[j]])
			return di < dj
		})
		cnt := minInt(len(byBal), 2)
		for i := 0; i < cnt; i++ {
			zi := byBal[i]
			zones[zi].HasFactory = true
			zones[zi].FactoryKind = "vehicle"
			if gDist0[zi] < gDist1[zi]*0.92 {
				blueCnt++
			} else if gDist1[zi] < gDist0[zi]*0.92 {
				redCnt++
			}
			placed++
		}
	}
	return placed, absInt(blueCnt - redCnt)
}

func buildGeomorphRoadGraph(zones []gmZone, adj [][]int, hq0, hq1 int, gh *geomorphHydro, p GenerateParams, rng *splitMixRNG) []gmRoadEdge {
	n := len(zones)
	if n < 2 {
		return nil
	}
	var all []gmRoadEdge
	for i := 0; i < n; i++ {
		for _, j := range adj[i] {
			if j <= i {
				continue
			}
			a, b := zones[i].HubPos, zones[j].HubPos
			dist := a.Dist(b)
			// Penalize edges that cross mountains or wide rivers so MST follows valleys & natural passes
			cost := dist
			samples := 8
			for s := 1; s < samples; s++ {
				pt := a.Lerp(b, float64(s)/float64(samples))
				gx := clampInt(int(pt.X/gmCellSize), 0, gh.CW-1)
				gy := clampInt(int(pt.Y/gmCellSize), 0, gh.CH-1)
				idx := gy*gh.CW + gx
				if gh.EstuaryMask[idx] > 0.26 || gh.LakeOwner[idx] > 0 {
					cost += dist * 1.45
				}
				if gh.ChannelMask[idx] > 0 {
					cost += 85.0
				}
				if gh.Uplift[idx] > 0.45 {
					cost += 45.0 * gh.Uplift[idx]
				}
			}
			all = append(all, gmRoadEdge{A: i, B: j, Cost: cost})
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Cost < all[j].Cost })

	// Kruskal MST guarantees every zone is reachable by road
	parent := make([]int, n)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(x int) int {
		if parent[x] != x {
			parent[x] = find(parent[x])
		}
		return parent[x]
	}

	var chosen []gmRoadEdge
	var extras []gmRoadEdge
	for _, e := range all {
		ra, rb := find(e.A), find(e.B)
		if ra != rb {
			parent[ra] = rb
			e.InMST = true
			chosen = append(chosen, e)
		} else {
			extras = append(extras, e)
		}
	}

	// Add RoadAmount loop edges (creating rich strategic flanking corridors & balanced dual river crossings!)
	maxExtra := int(math.Round(float64(len(extras)) * vec.Lerp(0.18, 0.78, p.RoadAmount)))
	if maxExtra < 2 && len(extras) >= 2 && p.RoadAmount >= 0.20 {
		maxExtra = 2
	}
	addedExtra := 0
	for i := 0; i < len(extras) && addedExtra < maxExtra; i++ {
		// Reject edges that cross an already chosen edge cleanly
		e := extras[i]
		crosses := false
		for _, prev := range chosen {
			if prev.A == e.A || prev.A == e.B || prev.B == e.A || prev.B == e.B {
				continue
			}
			if segmentsProperlyIntersect(zones[e.A].HubPos, zones[e.B].HubPos, zones[prev.A].HubPos, zones[prev.B].HubPos) {
				crosses = true
				break
			}
		}
		if !crosses {
			chosen = append(chosen, e)
			addedExtra++
		}
	}

	// Classify Tier 1 (paved arterial asphalt highway) vs Tier 2 (gravel_road country track)
	// HQ & Factory links and main MST trunk strongly prefer Tier 1; outer/extra flanks scale with RoadAmount.
	pavedProb := vec.Lerp(0.18, 0.92, p.RoadAmount)
	for i := range chosen {
		e := &chosen[i]
		impA := e.A == hq0 || e.A == hq1 || zones[e.A].HasFactory
		impB := e.B == hq0 || e.B == hq1 || zones[e.B].HasFactory
		if p.RoadAmount <= 0.08 {
			e.Tier = 2
		} else if e.InMST && (impA || impB) && p.RoadAmount >= 0.25 {
			e.Tier = 1
		} else if rng.Chance(pavedProb) {
			e.Tier = 1
		} else {
			e.Tier = 2
		}
	}
	return chosen
}

// --- Geometry & 4u terrain helpers local to geomorph_zones ---

func gmSampleElev4u(gh *geomorphHydro, p vec.Vec2) float64 {
	gx := clampInt(int(p.X/gmCellSize), 0, gh.CW-1)
	gy := clampInt(int(p.Y/gmCellSize), 0, gh.CH-1)
	return gh.Elev[gy*gh.CW+gx]
}

func gmSlope4u(gh *geomorphHydro, gx, gy int) float64 {
	x0, x1 := maxInt(0, gx-1), minInt(gh.CW-1, gx+1)
	y0, y1 := maxInt(0, gy-1), minInt(gh.CH-1, gy+1)
	dx := float64(maxInt(1, x1-x0)) * gmCellSize
	dy := float64(maxInt(1, y1-y0)) * gmCellSize
	gxV := (gh.Elev[gy*gh.CW+x1] - gh.Elev[gy*gh.CW+x0]) / dx
	gyV := (gh.Elev[y1*gh.CW+gx] - gh.Elev[y0*gh.CW+gx]) / dy
	return math.Hypot(gxV, gyV)
}

func gmPolyBBox(poly []vec.Vec2) (minX, minY, maxX, maxY float64) {
	if len(poly) == 0 {
		return 0, 0, 0, 0
	}
	minX, maxX = poly[0].X, poly[0].X
	minY, maxY = poly[0].Y, poly[0].Y
	for _, p := range poly[1:] {
		if p.X < minX {
			minX = p.X
		}
		if p.X > maxX {
			maxX = p.X
		}
		if p.Y < minY {
			minY = p.Y
		}
		if p.Y > maxY {
			maxY = p.Y
		}
	}
	return minX, minY, maxX, maxY
}

func gmPolyCentroid(poly []vec.Vec2) vec.Vec2 {
	if len(poly) == 0 {
		return vec.Vec2{}
	}
	var sx, sy float64
	for _, p := range poly {
		sx += p.X
		sy += p.Y
	}
	inv := 1.0 / float64(len(poly))
	return vec.V2(sx*inv, sy*inv)
}

func gmPolysTouch(a, b []vec.Vec2, tol float64) bool {
	ax0, ay0, ax1, ay1 := gmPolyBBox(a)
	bx0, by0, bx1, by1 := gmPolyBBox(b)
	if ax1+tol < bx0 || bx1+tol < ax0 || ay1+tol < by0 || by1+tol < ay0 {
		return false
	}
	tolSq := tol * tol
	shared := 0
	for i := 0; i < len(a); i++ {
		p0, p1 := a[i], a[(i+1)%len(a)]
		mid := p0.Lerp(p1, 0.5)
		for j := 0; j < len(b); j++ {
			q0, q1 := b[j], b[(j+1)%len(b)]
			if gmPointSegDistSq(mid, q0, q1) <= tolSq {
				shared++
				if shared >= 1 && p0.Dist(p1) > 8.0 {
					return true
				}
			}
		}
	}
	return false
}

func gmPointSegDistSq(p, a, b vec.Vec2) float64 {
	ab := b.Sub(a)
	l2 := ab.LenSq()
	if l2 < 1e-8 {
		return p.DistSq(a)
	}
	t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
	return p.DistSq(a.Add(ab.Scale(t)))
}

func clipConvexPolyHalfPlane(poly []vec.Vec2, a, b vec.Vec2, keepLeft bool) []vec.Vec2 {
	if len(poly) == 0 {
		return nil
	}
	ab := b.Sub(a)
	side := func(p vec.Vec2) float64 {
		c := ab.X*(p.Y-a.Y) - ab.Y*(p.X-a.X)
		if keepLeft {
			return c
		}
		return -c
	}
	var out []vec.Vec2
	n := len(poly)
	for i := 0; i < n; i++ {
		cur := poly[i]
		nxt := poly[(i+1)%n]
		sc, sn := side(cur), side(nxt)
		if sc >= -1e-6 {
			out = append(out, cur)
		}
		if (sc > 1e-6 && sn < -1e-6) || (sc < -1e-6 && sn > 1e-6) {
			t := sc / (sc - sn)
			out = append(out, cur.Lerp(nxt, t))
		}
	}
	return out
}

func segmentsProperlyIntersect(a, b, c, d vec.Vec2) bool {
	cross := func(p, q, r vec.Vec2) float64 {
		return (q.X-p.X)*(r.Y-p.Y) - (q.Y-p.Y)*(r.X-p.X)
	}
	d1 := cross(c, d, a)
	d2 := cross(c, d, b)
	d3 := cross(a, b, c)
	d4 := cross(a, b, d)
	return ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0))
}

// assignGeomorphZoneDemands decides each zone's continuous settlement size (PlannedBuildings) and
// continuous road-traffic economic Demand BEFORE Stage 7 road planning, so roads only connect real
// destinations (small/mid/large towns, factories, HQs) while wilderness sectors stay authentically
// roadless unless a regional through-corridor happens to pass through.
func assignGeomorphZoneDemands(zones []gmZone, p GenerateParams, rng *splitMixRNG) {
	for i := range zones {
		z := &zones[i]
		if z.HomePlayer >= 0 {
			z.PlannedBuildings = int(math.Round(vec.Lerp(0.0, 4.0, p.CityAmount)))
			z.Demand = 1.20
			continue
		}
		if z.HasFactory {
			if p.CityAmount <= 0.04 {
				z.PlannedBuildings = 1
			} else {
				z.PlannedBuildings = clampInt(int(math.Round(vec.Lerp(2.0, 6.5, p.CityAmount))), 2, 7)
			}
			z.Demand = 0.92 + 0.025*float64(minInt(z.PlannedBuildings, 6))
			continue
		}
		if p.CityAmount <= 0.04 {
			z.PlannedBuildings = 0
			z.Demand = 0.0
			continue
		}
		roll := rng.Float64()
		emptyProb := vec.Clamp(0.46-0.42*p.CityAmount, 0.05, 0.72)
		outpostProb := emptyProb + 0.30
		if roll < emptyProb {
			// Open wilderness/rural sector: no settlement, zero autonomous road demand
			z.PlannedBuildings = 0
			z.Demand = 0.0
		} else if roll < outpostProb {
			// Small 1-2 building outpost/depot: low-to-moderate road demand
			z.PlannedBuildings = 1 + rng.Intn(2)
			z.Demand = 0.24 + 0.09*float64(z.PlannedBuildings) + rng.Range(-0.04, 0.06)
		} else {
			// Mid-to-large commercial/industrial town (3-10 buildings): continuous demand scaling
			// decoupled from RoadAmount so high CityAmount never inflates low-RoadAmount highways!
			maxB := clampInt(int(math.Round(vec.Lerp(3.0, 10.0, p.CityAmount))), 3, 10)
			minB := minInt(4, maxB)
			z.PlannedBuildings = minB + rng.Intn(maxB-minB+1)
			z.Demand = 0.44 + 0.052*float64(minInt(z.PlannedBuildings, 8)) + rng.Range(-0.05, 0.06)
		}
	}
}
