package mapgen

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type hiddenEnclave struct {
	Center        vec.Vec2
	ClearingR     float64
	WoodsOuterR   float64
	HasGravelRoad bool
	HasVehicle    bool
	HasArtifact   bool
	Buildings     []obb2D
}

// placeHiddenWoodlandEnclaves creates secluded 1-3 building forest sites tucked far off the
// primary road network:
//   - Balanced as either a Blue+Red matched pair (identical access style & reward tier) or a
//     genuinely contested central woodland cache so neither player gets a free unfair vehicle.
//   - ~60% connected by a winding gravel spur (XL-passable), ~40% completely off-road inside a
//     secret woodland clearing (robots/scouts slip through tree gaps; heavy tanks crush trees).
//   - Elevated chance of a hidden neutral capturable vehicle and/or an artifact POI spot.
func placeHiddenWoodlandEnclaves(
	zp *zonePartition,
	tf *terrainFields,
	rn *roadNetwork,
	sr *settlementResult,
	out *battleFloraResult,
	nextObsID *int,
	addCircle func(vec.Vec2, float64),
	tooCloseToAny func(vec.Vec2, float64, float64) bool,
	p GenerateParams,
	cfg RefineConfig,
	rng *splitMixRNG,
) []hiddenEnclave {
	if p.TreeAmount < 0.08 || p.CityAmount < 0.05 || len(sr.HQs) < 2 {
		return nil
	}
	W, H := p.Width, p.Height
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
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

	var hq0Pos, hq1Pos vec.Vec2
	for _, hq := range sr.HQs {
		if hq.Player == 0 {
			hq0Pos = hq.Pos
		} else if hq.Player == 1 {
			hq1Pos = hq.Pos
		}
	}
	hqVec := hq1Pos.Sub(hq0Pos)
	hqLenSq := math.Max(1.0, hqVec.LenSq())
	hqDist := math.Max(1.0, math.Sqrt(hqLenSq))
	projFrac := func(pt vec.Vec2) float64 {
		return pt.Sub(hq0Pos).Dot(hqVec) / hqLenSq
	}

	// Collect all existing buildings/HQs/factories so enclave buildings preserve >= minBuildingGap everywhere.
	var allBuildings []obb2D
	for _, comp := range sr.Compounds {
		allBuildings = append(allBuildings, comp.Buildings...)
	}

	distToAnyRoad := func(pt vec.Vec2) float64 {
		best := 1e18
		for _, sp := range rn.Splines {
			if len(sp.Points) < 2 {
				continue
			}
			// Sample every 4th vertex (~8u) for fast remote distance test.
			for i := 0; i < len(sp.Points); i += 4 {
				if d := pt.Dist(sp.Points[i]); d < best {
					best = d
				}
			}
		}
		return best
	}

	nearestRoadPoint := func(pt vec.Vec2) (vec.Vec2, float64) {
		bestPt := vec.Vec2{}
		bestD := 1e18
		for _, sp := range rn.Splines {
			for i := 0; i < len(sp.Points); i += 3 {
				if d := pt.Dist(sp.Points[i]); d < bestD {
					bestD = d
					bestPt = sp.Points[i]
				}
			}
		}
		return bestPt, bestD
	}

	// Verify a 22u clearing disc around pt is dry, non-cliff, off-road, and clear of hubs/protected zones.
	isValidEnclaveCenter := func(pt vec.Vec2, existing []hiddenEnclave) bool {
		if pt.X < 48 || pt.X > float64(W-48) || pt.Y < 48 || pt.Y > float64(H-48) {
			return false
		}
		for _, z := range zp.Zones {
			if pt.Dist(z.HubPos) < 82.0 {
				return false
			}
		}
		for _, prev := range existing {
			if pt.Dist(prev.Center) < 130.0 {
				return false
			}
		}
		if distToAnyRoad(pt) < 42.0 {
			return false
		}
		for _, pr := range sr.Protected {
			if pr.SignedDistPoint(pt) < 26.0 {
				return false
			}
		}
		cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
		if float64(tf.WaterDist[cy*sw+cx]) < 20.0 {
			return false
		}
		// Check 20u radius for dry, gentle ground (never perched on a cliff or submerged in a pond).
		for dy := -10; dy <= 10; dy += 2 {
			for dx := -10; dx <= 10; dx += 2 {
				if dx*dx+dy*dy > 100 {
					continue
				}
				nx, ny := clampInt(cx+dx, 0, sw-1), clampInt(cy+dy, 0, sh-1)
				s := tf.Surfaces[ny*sw+nx]
				if s == SurfWater || s == SurfLava || s == SurfRoad || s == SurfConcrete {
					return false
				}
				if cellMaxSlope(tf.Heights, W, H, nx*2, ny*2) > gentleSlope*1.25 {
					return false
				}
			}
		}
		return !tooCloseToAny(pt, 18.0, 8.0)
	}

	// Build a pool of remote off-road candidate spots across the map.
	type candSpot struct {
		pos  vec.Vec2
		d0   float64
		d1   float64
		proj float64
		riv0 bool
		riv1 bool
	}
	var cands []candSpot
	for tries := 0; tries < 360 && len(cands) < 120; tries++ {
		pt := vec.V2(rng.Range(52, float64(W-52)), rng.Range(52, float64(H-52)))
		if !isValidEnclaveCenter(pt, nil) {
			continue
		}
		cands = append(cands, candSpot{
			pos:  pt,
			d0:   pt.Dist(hq0Pos),
			d1:   pt.Dist(hq1Pos),
			proj: projFrac(pt),
			riv0: segmentCrossesRiver(hq0Pos, pt, zp.Skeleton.Rivers),
			riv1: segmentCrossesRiver(hq1Pos, pt, zp.Skeleton.Rivers),
		})
	}
	if len(cands) == 0 {
		return nil
	}

	// Determine enclave events by map area:
	//   small  (~0.25): ~55% chance of 1 contested-center clearing
	//   medium (~1.00): ~92% chance of 1 event (balanced pair OR contested center)
	//   large  (~2.25): 2 events (e.g. 1 balanced pair + 1 contested center)
	//   huge   (~3.00): 2-3 events
	areaFactor := float64(W*H) / (1024.0 * 1024.0)
	var eventModes []string // "pair" or "center"
	switch {
	case areaFactor < 0.50:
		if rng.Chance(0.55) {
			eventModes = append(eventModes, "center")
		}
	case areaFactor < 1.50:
		if rng.Chance(0.92) {
			if rng.Chance(0.60) {
				eventModes = append(eventModes, "pair")
			} else {
				eventModes = append(eventModes, "center")
			}
		}
	case areaFactor < 2.60:
		eventModes = append(eventModes, "pair", "center")
	default:
		eventModes = append(eventModes, "pair", "center")
		if rng.Chance(0.65) {
			eventModes = append(eventModes, "pair")
		}
	}
	if len(eventModes) == 0 {
		return nil
	}

	// Prepare coarse 4u gravel-spur routing cost grid lazily only if at least one enclave rolls a gravel road.
	const step = 4
	rw, rh := W/step, H/step
	var spurCost []float64
	ensureSpurCost := func() {
		if spurCost != nil {
			return
		}
		spurSeed := int64(rng.Uint64() & 0x7fffffff)
		spurCost = make([]float64, rw*rh)
		for ry := 0; ry < rh; ry++ {
			wy := clampInt(ry*step+2, 1, H-2)
			for rx := 0; rx < rw; rx++ {
				wx := clampInt(rx*step+2, 1, W-2)
				hv := float64(tf.Heights[wy*W+wx])
				sl := cellMaxSlope(tf.Heights, W, H, wx-1, wy-1)
				c := 1.0 + 0.35*(0.5+0.5*FBM2D(float64(wx)*0.011, float64(wy)*0.011, spurSeed, 2))
				if hv < waterLevel {
					c = 18.0 + (waterLevel-hv)*4.0
				} else {
					scx, scy := clampInt(wx/2, 0, sw-1), clampInt(wy/2, 0, sh-1)
					if wd := float64(tf.WaterDist[scy*sw+scx]); wd < 16.0 {
						t := 1.0 - wd/16.0
						c += 6.0 * t * t
					}
					if sl > gentleSlope {
						c += (sl - gentleSlope) * 8.0
					}
					if sl > maxSlope {
						c += 18.0 + (sl-maxSlope)*26.0
					}
					if rn.RoadMask[scy*sw+scx] > 0 {
						c = 0.65
					}
				}
				if rx < 4 || rx >= rw-4 || ry < 4 || ry >= rh-4 {
					c += 6.0
				}
				spurCost[ry*rw+rx] = c
			}
		}
	}

	nextArtIdx := 0
	for k := range sr.Spots {
		if len(k) >= 9 && k[:9] == "artifact_" {
			nextArtIdx++
		}
	}

	// Helper to materialize one secluded woodland enclave (1..3 buildings, optional gravel spur, vehicle, artifact).
	buildEnclave := func(center vec.Vec2, numBldgs int, hasGravel bool, vehType string, wantArtifact bool, enclaves []hiddenEnclave) (hiddenEnclave, bool) {
		clearingR := 18.0 + float64(numBldgs)*3.5
		enc := hiddenEnclave{
			Center:        center,
			ClearingR:     clearingR,
			WoodsOuterR:   clearingR + 36.0,
			HasGravelRoad: false,
		}

		// Softly flatten only the immediate small woodland clearing (preserving surrounding natural hills).
		hx := clampInt(int(center.X), 0, W-1)
		hy := clampInt(int(center.Y), 0, H-1)
		baseH := math.Max(waterLevel+1.3, float64(tf.Heights[hy*W+hx]))
		flattenCompoundYard(tf.Heights, W, H, center, clearingR, clearingR+14.0, baseH, waterLevel)

		// Optional winding gravel spur (~60%) branching cleanly from the nearest main road!
		var spurApproach vec.Vec2
		if hasGravel {
			if roadPt, d := nearestRoadPoint(center); d < 280.0 && d > 20.0 {
				ensureSpurCost()
				raw := routeRiverHarmoniousAStar(spurCost, rw, rh, step, center, roadPt, 0.18, zp.Skeleton.Rivers)
				if len(raw) >= 2 {
					simp := simplifyPolylineRDP(raw, 5.0)
					smooth := sampleCatmullRom(simp, 6)
					dense := resamplePolyline(smooth, 2.0)
					dense = straightenWaterCrossings(dense, tf.Heights, W, H, waterLevel, zp.Skeleton.Lakes, zp.Skeleton.Rivers)
					sp := roadSpline{
						EdgeIdx: -1,
						FromZ:   -1,
						ToZ:     -1,
						Tier:    2,
						Points:  dense,
					}
					gradeRoadSpline(tf.Heights, W, H, sp, waterLevel, gentleSlope)
					paintRoadSpline(tf.Surfaces, rn.RoadMask, sw, sh, sp, waterLevel, tf.Heights, W, p.RoadAmount, rng)
					rn.Splines = append(rn.Splines, sp)
					enc.HasGravelRoad = true
					if len(dense) >= 4 {
						spurApproach = dense[3].Sub(dense[0]).Norm()
					}
				}
			}
		}

		// Place 1-3 secluded industrial/research/office structures with XL-safe spacing (>= minBuildingGap).
		type eFootprint struct {
			variant int
			hw, hh  float64
			bH, rH  float64
		}
		ePool := []eFootprint{
			{0, 5.4, 4.2, 8.2, 6.0},  // Precast Concrete Research/Office Block
			{1, 6.4, 4.4, 7.8, 5.6},  // Secluded Industrial Hangar / Bunker
			{3, 4.8, 4.4, 11.4, 7.6}, // Concrete Observation / Research Tower
			{4, 5.8, 4.4, 8.6, 6.0},  // Abandoned Concrete Frame / Yard
			{5, 2.6, 2.2, 3.6, 2.6},  // Secluded Guard Booth / Relay Kiosk
			{6, 8.6, 3.6, 7.0, 5.2},  // Long Hidden Depot Warehouse
			{7, 6.4, 6.0, 8.8, 6.2},  // L-Shaped Secret Research Wing
			{8, 6.6, 6.6, 9.6, 6.6},  // Cross-Shaped (+) Hidden Command Facility
		}

		baseAng := rng.Range(0, math.Pi)
		if spurApproach.LenSq() > 0.25 {
			baseAng = math.Atan2(spurApproach.Y, spurApproach.X)
		}
		damagedProb := vec.Clamp(p.WreckAmount*1.15, 0.0, 0.90)
		foundShare := vec.Lerp(0.20, 0.40, p.WreckAmount)

		// Predefined symmetric clearing slots (32u pitch) flanking the central turning/cache yard
		// so all 1-3 buildings clear both the incoming gravel spur (+X axis) and minBuildingGap (14.5u).
		localOffsets := [4]vec.Vec2{
			vec.V2(-15.5, -15.5),
			vec.V2(-15.5, 15.5),
			vec.V2(12.5, -16.5),
			vec.V2(12.5, 16.5),
		}
		ca, sa := math.Cos(baseAng), math.Sin(baseAng)

		placed := 0
		for si := 0; si < len(localOffsets) && placed < numBldgs; si++ {
			lo := localOffsets[si]
			if numBldgs == 1 && si == 0 {
				lo = vec.V2(rng.Range(-3.0, 3.0), rng.Range(-3.0, 3.0))
			}
			pos := vec.V2(center.X+ca*lo.X-sa*lo.Y, center.Y+sa*lo.X+ca*lo.Y)
			fp := ePool[rng.Intn(len(ePool))]
			obsType := "building"
			h := fp.bH
			if p.WreckAmount > 0.02 && rng.Chance(damagedProb) {
				if rng.Chance(foundShare) {
					obsType = "foundation"
					h = 1.12
				} else {
					obsType = "ruin"
					h = fp.rH
				}
			}
			bAng := baseAng
			if rng.Chance(0.45) {
				bAng += math.Pi * 0.5
			}
			cand := obb2D{Center: pos, HalfW: fp.hw, HalfH: fp.hh, Angle: bAng}

			// Verify dry flat ground, off active road lane, and >= minBuildingGap from all buildings.
			ok := pos.X >= 22 && pos.X <= float64(W-22) && pos.Y >= 22 && pos.Y <= float64(H-22)
			for _, prev := range allBuildings {
				if obbEdgeGap(cand, prev) < minBuildingGap {
					ok = false
					break
				}
			}
			if ok {
				for _, pr := range sr.Protected {
					if obbEdgeGap(cand, pr) < 4.0 {
						ok = false
						break
					}
				}
			}
			if ok {
				br := cand.BoundingRadius() + 4.0
				x0 := clampInt(int(pos.X-br)/2, 0, sw-1)
				x1 := clampInt(int(pos.X+br)/2, 0, sw-1)
				y0 := clampInt(int(pos.Y-br)/2, 0, sh-1)
				y1 := clampInt(int(pos.Y+br)/2, 0, sh-1)
				for cy := y0; cy <= y1 && ok; cy++ {
					for cx := x0; cx <= x1; cx++ {
						idx := cy*sw + cx
						sd := cand.SignedDistPoint(vec.V2(float64(cx*2)+1, float64(cy*2)+1))
						if sd > 3.5 {
							continue
						}
						if tf.Surfaces[idx] == SurfWater || tf.Surfaces[idx] == SurfLava || rn.RoadMask[idx] == 2 {
							ok = false
							break
						}
						if sd <= 1.5 && cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > gentleSlope*1.30 {
							ok = false
							break
						}
					}
				}
			}
			if !ok {
				continue
			}

			paintBuildingFootprint(tf.Surfaces, tf.Heights, rn.RoadMask, sw, sh, W, cand, obsType, waterLevel, rng)
			allBuildings = append(allBuildings, cand)
			enc.Buildings = append(enc.Buildings, cand)
			spec := mapfmt.ObstacleSpec{
				ID:       *nextObsID,
				Type:     obsType,
				Variant:  fp.variant,
				Pos:      pos,
				Rotation: bAng,
				Scale:    math.Max(fp.hw, fp.hh),
				Height:   h * rng.Range(0.92, 1.08),
				Polygon:  cand.Poly(),
			}
			out.Obstacles = append(out.Obstacles, spec)
			sr.Obstacles = append(sr.Obstacles, spec) // so Stage 5A/5D bushes & vines colonize enclave structures too!
			addCircle(pos, cand.BoundingRadius())
			*nextObsID++
			placed++
		}
		if placed == 0 {
			return enc, false
		}

		// Place optional hidden neutral capturable vehicle cleanly beside the secluded buildings.
		if vehType != "" {
			for tries := 0; tries < 36; tries++ {
				r := rng.Range(6.0, clearingR-2.0)
				vp := center.Add(vec.FromAngle(rng.Range(0, 2*math.Pi)).Scale(r))
				if vp.X < 20 || vp.X > float64(W-20) || vp.Y < 20 || vp.Y > float64(H-20) {
					continue
				}
				cx, cy := clampInt(int(vp.X)/2, 0, sw-1), clampInt(int(vp.Y)/2, 0, sh-1)
				if tf.Surfaces[cy*sw+cx] == SurfWater || cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > gentleSlope {
					continue
				}
				clear := !tooCloseToAny(vp, 3.2, 3.8)
				for _, b := range enc.Buildings {
					if b.SignedDistPoint(vp) < 5.0 {
						clear = false
						break
					}
				}
				if !clear {
					continue
				}
				out.AbandonedVehicles = append(out.AbandonedVehicles, mapfmt.VehicleSpec{
					Type:  vehType,
					Pos:   vp,
					Angle: rng.Range(0, 2*math.Pi),
				})
				addCircle(vp, 4.5)
				sr.Protected = append(sr.Protected, obb2D{Center: vp, HalfW: 5.5, HalfH: 5.5, Angle: 0})
				enc.HasVehicle = true
				break
			}
		}

		// Place optional secluded Artifact POI spot right inside the hidden clearing.
		if wantArtifact {
			for tries := 0; tries < 28; tries++ {
				r := rng.Range(5.0, clearingR-2.0)
				ap := center.Add(vec.FromAngle(rng.Range(0, 2*math.Pi)).Scale(r))
				if ap.X < 20 || ap.X > float64(W-20) || ap.Y < 20 || ap.Y > float64(H-20) {
					continue
				}
				cx, cy := clampInt(int(ap.X)/2, 0, sw-1), clampInt(int(ap.Y)/2, 0, sh-1)
				if tf.Surfaces[cy*sw+cx] == SurfWater || cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > gentleSlope {
					continue
				}
				if tooCloseToAny(ap, 2.2, 3.0) {
					continue
				}
				sr.Spots[fmt.Sprintf("artifact_%d", nextArtIdx)] = ap
				nextArtIdx++
				sr.Protected = append(sr.Protected, obb2D{Center: ap, HalfW: 5.0, HalfH: 5.0, Angle: 0})
				enc.HasArtifact = true
				break
			}
		}

		_ = enclaves
		return enc, true
	}

	var enclaves []hiddenEnclave
	sideVehRoster := []string{"scout_buggy", "light_tank", "medium_tank", "artillery"}
	centerVehRoster := []string{"medium_tank", "artillery", "heavy_tank", "light_tank"}

	for _, mode := range eventModes {
		numBldgs := 1 + rng.Intn(3) // 1..3 secluded structures
		hasGravel := rng.Chance(0.60)
		wantArtifact := p.EconomyRichness >= 0.08 && rng.Chance(0.68)

		tryPair := func() bool {
			bestA, bestB := -1, -1
			bestCost := 1e18
			for i, a := range cands {
				if a.proj < 0.14 || a.proj > 0.46 || a.d0 >= a.d1*0.92 || !isValidEnclaveCenter(a.pos, enclaves) {
					continue
				}
				for j, b := range cands {
					if i == j || b.proj < 0.54 || b.proj > 0.86 || b.d1 >= b.d0*0.92 || !isValidEnclaveCenter(b.pos, enclaves) {
						continue
					}
					if a.pos.Dist(b.pos) < 160.0 {
						continue
					}
					ownDiff := math.Abs(a.d0 - b.d1)
					oppDiff := math.Abs(a.d1 - b.d0)
					depthDiff := math.Abs(a.proj - (1.0 - b.proj))
					rivPen := 0.0
					if a.riv0 != b.riv1 {
						rivPen = 240.0
					}
					cost := ownDiff*2.6 + oppDiff*1.2 + depthDiff*220.0 + rivPen + rng.Range(0, 25)
					if cost < bestCost {
						bestCost = cost
						bestA, bestB = i, j
					}
				}
			}
			if bestA < 0 || bestB < 0 {
				return false
			}
			vehType := ""
			if p.EconomyRichness >= 0.08 && rng.Chance(0.72) {
				vehType = sideVehRoster[rng.Intn(len(sideVehRoster))]
			}
			eA, ok := buildEnclave(cands[bestA].pos, numBldgs, hasGravel, vehType, wantArtifact, enclaves)
			if !ok {
				return false
			}
			enclaves = append(enclaves, eA)
			// Mirror identical gravel & reward tier on Red's matching remote woodland site.
			if eB, ok := buildEnclave(cands[bestB].pos, numBldgs, eA.HasGravelRoad, vehType, wantArtifact, enclaves); ok {
				enclaves = append(enclaves, eB)
			}
			return true
		}

		tryCenter := func() bool {
			bestC := -1
			bestScore := 1e18
			for i, c := range cands {
				if c.proj < 0.34 || c.proj > 0.66 || !isValidEnclaveCenter(c.pos, enclaves) {
					continue
				}
				maxD := math.Max(1.0, math.Max(c.d0, c.d1))
				relDiff := math.Abs(c.d0-c.d1) / maxD
				if relDiff > 0.14 || c.d0 > hqDist*0.86 || c.d1 > hqDist*0.86 || c.riv0 != c.riv1 {
					continue
				}
				sc := relDiff*400.0 + math.Abs(c.proj-0.5)*160.0 + rng.Range(0, 20)
				if sc < bestScore {
					bestScore = sc
					bestC = i
				}
			}
			if bestC < 0 {
				return false
			}
			vehType := ""
			if p.EconomyRichness >= 0.08 && rng.Chance(0.78) {
				vehType = centerVehRoster[rng.Intn(len(centerVehRoster))]
			}
			if eC, ok := buildEnclave(cands[bestC].pos, numBldgs, hasGravel, vehType, wantArtifact, enclaves); ok {
				enclaves = append(enclaves, eC)
				return true
			}
			return false
		}

		if mode == "pair" {
			if !tryPair() {
				tryCenter()
			}
		} else {
			if !tryCenter() {
				tryPair()
			}
		}
	}

	return enclaves
}
