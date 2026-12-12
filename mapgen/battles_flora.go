package mapgen

import (
	"math"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

type battleFloraResult struct {
	Obstacles         []mapfmt.ObstacleSpec
	Trees             []mapfmt.TreeSpec
	AbandonedVehicles []mapfmt.VehicleSpec
	BattleWrecks      []mapfmt.VehicleSpec
}

// populateBattlesAndFlora stamps destructible bridge parapets, historical battleground scars
// (craters, tank traps, breached walls, boulder debris, burned-out BattleWrecks), claimable
// AbandonedVehicles, rocky outcrops, European hedgerows, woodlands, and ruin-colonizing vegetation.
func populateBattlesAndFlora(
	zp *zonePartition,
	gm graphMetrics,
	tf *terrainFields,
	rn *roadNetwork,
	sr *settlementResult,
	p GenerateParams,
	cfg RefineConfig,
	prof BiomeProfile,
	rng *splitMixRNG,
) *battleFloraResult {
	W, H := p.Width, p.Height
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	waterLevel := cfg.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}

	out := &battleFloraResult{
		Obstacles: append([]mapfmt.ObstacleSpec(nil), sr.Obstacles...),
	}
	nextObsID := sr.NextObsID
	nextTreeID := 1

	// Spatial lookup for fast overlap checks against buildings, obstacles, and trees.
	type circleEntry struct {
		pos vec.Vec2
		r   float64
	}
	const bucketSize = 32.0
	obsBuckets := make(map[[2]int][]circleEntry, 512)
	addCircle := func(pos vec.Vec2, r float64) {
		k := [2]int{int(pos.X / bucketSize), int(pos.Y / bucketSize)}
		obsBuckets[k] = append(obsBuckets[k], circleEntry{pos: pos, r: r})
	}
	tooCloseToAny := func(pos vec.Vec2, r, pad float64) bool {
		bx, by := int(pos.X/bucketSize), int(pos.Y/bucketSize)
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				for _, e := range obsBuckets[[2]int{bx + dx, by + dy}] {
					need := r + e.r + pad
					if pos.DistSq(e.pos) < need*need {
						return true
					}
				}
			}
		}
		return false
	}

	// Register existing buildings, HQs, factories, and obstacles.
	for _, comp := range sr.Compounds {
		for _, b := range comp.Buildings {
			addCircle(b.Center, b.BoundingRadius())
		}
	}
	for _, obs := range out.Obstacles {
		addCircle(obs.Pos, math.Max(1.5, obs.Scale))
	}

	inProtected := func(pos vec.Vec2, pad float64) bool {
		for _, pr := range sr.Protected {
			if pr.SignedDistPoint(pos) < pad {
				return true
			}
		}
		return false
	}

	isDryFlat := func(pos vec.Vec2, maxS float64) bool {
		if pos.X < 14 || pos.X > float64(W-14) || pos.Y < 14 || pos.Y > float64(H-14) {
			return false
		}
		cx, cy := clampInt(int(pos.X)/2, 0, sw-1), clampInt(int(pos.Y)/2, 0, sh-1)
		s := tf.Surfaces[cy*sw+cx]
		if s == SurfWater || s == SurfLava {
			return false
		}
		return cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) <= maxS
	}

	// 1. Keep causeway river crossings clean and unobstructed (no stray bridge parapet fences across diagonal road curbs).

	// 2. Claimable intact neutral AbandonedVehicles (balanced across gm.VehicleZones).
	vehRoster := []string{"scout_buggy", "light_tank", "medium_tank", "artillery", "heavy_tank"}
	for idx, zid := range gm.VehicleZones {
		if zid < 0 || zid >= len(sr.Compounds) {
			continue
		}
		comp := sr.Compounds[zid]
		z := &zp.Zones[zid]
		// Center/contested zones can hold heavier armor; outer zones lean light/medium.
		d0, d1 := gm.DistHQ0[zid], gm.DistHQ1[zid]
		contested := 1.0 - math.Abs(d0-d1)/math.Max(1, d0+d1)
		var vType string
		switch {
		case contested > 0.80 && rng.Chance(0.55):
			vType = vehRoster[2+rng.Intn(3)] // medium_tank, artillery, heavy_tank
		case idx < 2:
			vType = vehRoster[rng.Intn(2)] // early reachable scout_buggy or light_tank
		default:
			vType = vehRoster[rng.Intn(4)]
		}

		// Place cleanly near compound yard or road shoulder, never colliding with buildings or obstacles.
		var placedPos vec.Vec2
		placed := false
		for tries := 0; tries < 40; tries++ {
			r := rng.Range(14.0, 56.0)
			pt := comp.Center.Add(vec.FromAngle(rng.Range(0, 2*math.Pi)).Scale(r))
			if !pointInPoly(pt, z.Poly) || !isDryFlat(pt, cfg.GentleMaxSlope) {
				continue
			}
			if inProtected(pt, 4.5) || tooCloseToAny(pt, 3.2, 4.0) {
				continue
			}
			placedPos = pt
			placed = true
			break
		}
		if placed {
			out.AbandonedVehicles = append(out.AbandonedVehicles, mapfmt.VehicleSpec{
				Type:  vType,
				Pos:   placedPos,
				Angle: rng.Range(0, 2*math.Pi),
			})
			addCircle(placedPos, 4.5)
			sr.Protected = append(sr.Protected, obb2D{Center: placedPos, HalfW: 5.5, HalfH: 5.5, Angle: 0})
		}
	}

	// 3. Historical Battlegrounds ("as if there were battles") controlled by WreckAmount (0..1).
	if p.WreckAmount > 0.04 {
		type flashpoint struct {
			pos  vec.Vec2
			axis vec.Vec2 // historic direction of assault/defense
		}
		var sites []flashpoint

		// Candidate flashpoints: bridgeheads, road midpoints between zones, and town approaches.
		for _, br := range rn.Crossings {
			// Place engagement just outside bridge abutment.
			side := 1.0
			if rng.Chance(0.5) {
				side = -1.0
			}
			fp := br.Pos.Add(br.Tangent.Scale(side * (br.Length*0.5 + rng.Range(16.0, 32.0))))
			if isDryFlat(fp, cfg.GentleMaxSlope) {
				sites = append(sites, flashpoint{pos: fp, axis: br.Tangent.Scale(side)})
			}
		}
		for _, sp := range rn.Splines {
			if len(sp.Points) < 8 {
				continue
			}
			for _, frac := range []float64{0.34, 0.66} {
				midIdx := clampInt(int(float64(len(sp.Points)-1)*frac), 2, len(sp.Points)-3)
				pt := sp.Points[midIdx]
				tan := sp.Points[minInt(len(sp.Points)-1, midIdx+2)].Sub(sp.Points[maxInt(0, midIdx-2)]).Norm()
				perp := vec.V2(-tan.Y, tan.X)
				side := 1.0
				if rng.Chance(0.5) {
					side = -1.0
				}
				fp := pt.Add(perp.Scale(side * rng.Range(14.0, 30.0)))
				if isDryFlat(fp, cfg.GentleMaxSlope) && !inProtected(fp, 14.0) {
					sites = append(sites, flashpoint{pos: fp, axis: tan})
				}
			}
		}
		// Also add open-field engagement sites near contested mid-map zones.
		for zi, comp := range sr.Compounds {
			if zp.Zones[zi].HomePlayer >= 0 {
				continue
			}
			if rng.Chance(0.75) {
				dir := vec.FromAngle(rng.Range(0, 2*math.Pi))
				fp := comp.Center.Add(dir.Scale(rng.Range(40.0, 74.0)))
				if isDryFlat(fp, cfg.GentleMaxSlope) && !inProtected(fp, 16.0) {
					sites = append(sites, flashpoint{pos: fp, axis: dir})
				}
			}
		}

		// Shuffle candidate flashpoints deterministically and cap by map area * WreckAmount.
		for i := len(sites) - 1; i > 0; i-- {
			j := rng.Intn(i + 1)
			sites[i], sites[j] = sites[j], sites[i]
		}
		areaScale := math.Sqrt(float64(W*H) / (1024.0 * 1024.0))
		numSites := clampInt(int(math.Round((3.0+9.0*p.WreckAmount)*areaScale)), 2, minInt(len(sites), 22))
		wreckTypes := []string{"light_tank", "medium_tank", "heavy_tank", "scout_buggy", "artillery"}

		for si := 0; si < numSites; si++ {
			fp := sites[si]
			perp := vec.V2(-fp.axis.Y, fp.axis.X)
			axisAng := math.Atan2(fp.axis.Y, fp.axis.X)

			// A) Artillery craters: scorched + rubble splats & subtle shell depressions (never cliffs or water).
			numCraters := 3 + int(math.Round(5.5*p.WreckAmount))
			for c := 0; c < numCraters; c++ {
				cp := fp.pos.Add(fp.axis.Scale(rng.Range(-22.0, 22.0))).Add(perp.Scale(rng.Range(-22.0, 22.0)))
				if !isDryFlat(cp, cfg.GentleMaxSlope) || inProtected(cp, 8.0) {
					continue
				}
				cx, cy := clampInt(int(cp.X)/2, 0, sw-1), clampInt(int(cp.Y)/2, 0, sh-1)
				if rn.RoadMask[cy*sw+cx] == 2 {
					continue
				}
				rad := rng.Range(3.2, 6.2)
				depth := rng.Range(0.22, 0.48)
				stampArtilleryCrater(tf.Heights, tf.Surfaces, W, H, sw, sh, cp, rad, depth, waterLevel)
			}

			// B) Defensive tank_trap row + breached wall segment on one flank (strictly off active roads!).
			defLine := fp.pos.Add(fp.axis.Scale(rng.Range(6.0, 14.0)))
			numTraps := 2 + rng.Intn(3)
			for t := 0; t < numTraps; t++ {
				lat := (float64(t) - float64(numTraps-1)*0.5) * 5.2
				tp := defLine.Add(perp.Scale(lat)).Add(fp.axis.Scale(rng.Range(-1.4, 1.4)))
				cx, cy := clampInt(int(tp.X)/2, 0, sw-1), clampInt(int(tp.Y)/2, 0, sh-1)
				if !isDryFlat(tp, cfg.GentleMaxSlope) || rn.RoadMask[cy*sw+cx] > 0 || inProtected(tp, 12.0) || tooCloseToAny(tp, 1.4, 3.5) {
					continue
				}
				tr := 1.25
				out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "tank_trap",
					Pos:      tp,
					Rotation: axisAng + rng.Range(-0.3, 0.3),
					Scale:    tr,
					Height:   1.4,
					Polygon:  makeRectPoly(tp, tr, tr, axisAng),
				})
				addCircle(tp, tr)
				nextObsID++
			}
			// Optional breached wall bunker behind the tank traps.
			if rng.Chance(0.60) {
				wp := defLine.Add(fp.axis.Scale(7.5)).Add(perp.Scale(rng.Range(-8.0, 8.0)))
				cx, cy := clampInt(int(wp.X)/2, 0, sw-1), clampInt(int(wp.Y)/2, 0, sh-1)
				if isDryFlat(wp, cfg.GentleMaxSlope) && rn.RoadMask[cy*sw+cx] == 0 && !inProtected(wp, 14.0) && !tooCloseToAny(wp, 4.5, 11.0) {
					wAng := axisAng + math.Pi*0.5 + rng.Range(-0.2, 0.2)
					cand := obb2D{Center: wp, HalfW: 4.2, HalfH: 1.0, Angle: wAng}
					out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
						ID:       nextObsID,
						Type:     "wall",
						Pos:      wp,
						Rotation: wAng,
						Scale:    4.2,
						Height:   4.2,
						Polygon:  cand.Poly(),
					})
					addCircle(wp, 4.4)
					nextObsID++
				}
			}

			// C) Burned-out destructible BattleWrecks oriented along the assault vector!
			numWrecks := 2 + int(math.Round(3.2*p.WreckAmount*rng.Range(0.6, 1.25)))
			for wIdx := 0; wIdx < numWrecks; wIdx++ {
				wp := fp.pos.Add(fp.axis.Scale(rng.Range(-18.0, 14.0))).Add(perp.Scale(rng.Range(-18.0, 18.0)))
				cx, cy := clampInt(int(wp.X)/2, 0, sw-1), clampInt(int(wp.Y)/2, 0, sh-1)
				if !isDryFlat(wp, cfg.GentleMaxSlope) || rn.RoadMask[cy*sw+cx] == 2 || inProtected(wp, 8.0) || tooCloseToAny(wp, 2.5, 3.8) {
					continue
				}
				wType := wreckTypes[rng.Intn(len(wreckTypes))]
				wAng := axisAng + rng.Range(-0.75, 0.75)
				if rng.Chance(0.35) {
					wAng += math.Pi // opposing destroyed defender hull
				}
				out.BattleWrecks = append(out.BattleWrecks, mapfmt.VehicleSpec{
					Type:  wType,
					Pos:   wp,
					Angle: wAng,
				})
				// Scorch & rubble directly underneath the burned hull.
				stampArtilleryCrater(tf.Heights, tf.Surfaces, W, H, sw, sh, wp, 3.0, 0.12, waterLevel)
				addCircle(wp, 3.0)
			}

			// D) Scattered loose pushable/destructible debris boulders around the fight.
			numDebris := 1 + rng.Intn(3)
			for d := 0; d < numDebris; d++ {
				bp := fp.pos.Add(vec.FromAngle(rng.Range(0, 2*math.Pi)).Scale(rng.Range(5.0, 24.0)))
				cx, cy := clampInt(int(bp.X)/2, 0, sw-1), clampInt(int(bp.Y)/2, 0, sh-1)
				if !isDryFlat(bp, cfg.GentleMaxSlope) || rn.RoadMask[cy*sw+cx] > 0 || inProtected(bp, 7.0) || tooCloseToAny(bp, 2.0, 3.0) {
					continue
				}
				r := rng.Range(1.4, 2.15)
				out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "boulder",
					Pos:      bp,
					Rotation: rng.Range(0, 2*math.Pi),
					Scale:    r,
					Height:   r * 1.1,
					Polygon:  makeIrregularRockPoly(bp, r, nextObsID),
				})
				addCircle(bp, r)
				nextObsID++
			}
		}
	}

	// 4. Destructible rock outcrops & boulders along mountain foothills (scaled by MountainAmount).
	if p.MountainAmount > 0.15 {
		areaScale := float64(W*H) / (1024.0 * 1024.0)
		targetRocks := clampInt(int(math.Round(18.0*p.MountainAmount*areaScale)), 4, 80)
		placedRocks := 0
		for tries := 0; tries < targetRocks*14 && placedRocks < targetRocks; tries++ {
			pt := vec.V2(rng.Range(24, float64(W-24)), rng.Range(24, float64(H-24)))
			cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
			if tf.Surfaces[cy*sw+cx] == SurfWater || rn.RoadMask[cy*sw+cx] > 0 || inProtected(pt, 10.0) {
				continue
			}
			slope := cellMaxSlope(tf.Heights, W, H, cx*2, cy*2)
			hv := float64(tf.Heights[clampInt(int(pt.Y), 0, H-1)*W+clampInt(int(pt.X), 0, W-1)])
			// Cluster rocks naturally near rocky slopes, foothills, and cliff bases.
			if slope < 0.14 && hv < tf.BaseH+3.5 && tf.Surfaces[cy*sw+cx] != SurfRock {
				continue
			}
			if slope > cfg.MaxSlope*1.35 {
				continue
			}
			isBoulder := rng.Chance(0.55)
			r := rng.Range(2.8, 4.6)
			obsType := "rock"
			if isBoulder {
				r = rng.Range(1.5, 2.25)
				obsType = "boulder"
			}
			if tooCloseToAny(pt, r, 6.0) {
				continue
			}
			out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
				ID:       nextObsID,
				Type:     obsType,
				Pos:      pt,
				Rotation: rng.Range(0, 2*math.Pi),
				Scale:    r,
				Height:   r * rng.Range(1.05, 1.45),
				Polygon:  makeIrregularRockPoly(pt, r, nextObsID),
			})
			addCircle(pt, r)
			nextObsID++
			placedRocks++
		}
	}

	// 5. Reclaiming Vegetation (TreeAmount * BiomeProfile.TreeScale):
	//    A) Overgrowth spreading across ruins & crumbled walls!
	//    B) European countryside hedgerows along selected open H/V zone borders!
	//    C) Natural woodlands & riparian groves!
	effTrees := vec.Clamp(p.TreeAmount*prof.TreeScale, 0, 1)
	if effTrees > 0.02 {
		treeBuckets := make(map[[2]int][]vec.Vec2, 1024)
		const tCell = 12.0
		canPlaceTree := func(pos vec.Vec2, minSpacing float64, allowNearRuin bool) bool {
			if pos.X < 10 || pos.X > float64(W-10) || pos.Y < 10 || pos.Y > float64(H-10) {
				return false
			}
			cx, cy := clampInt(int(pos.X)/2, 0, sw-1), clampInt(int(pos.Y)/2, 0, sh-1)
			s := tf.Surfaces[cy*sw+cx]
			if s == SurfWater || s == SurfLava || s == SurfRoad || s == SurfDirtRoad {
				return false
			}
			if rn.RoadMask[cy*sw+cx] > 0 {
				return false // never obstruct roads or road shoulders
			}
			if s == SurfConcrete && !allowNearRuin {
				return false
			}
			if cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > cfg.MaxSlope*0.85 {
				return false
			}
			if inProtected(pos, 3.2) {
				return false
			}
			// Must not collide with buildings or narrow inter-building aisles if allowNearRuin is false;
			// when hugging a ruin, allow growing right beside the ruined wall (margin 1.2u) while
			// never sitting inside the building polygon or blocking a narrow street center!
			pad := 3.0
			if allowNearRuin {
				pad = 1.15
			}
			if tooCloseToAny(pos, 0.8, pad) {
				return false
			}
			bx, by := int(pos.X/tCell), int(pos.Y/tCell)
			ms2 := minSpacing * minSpacing
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					for _, tp := range treeBuckets[[2]int{bx + dx, by + dy}] {
						if pos.DistSq(tp) < ms2 {
							return false
						}
					}
				}
			}
			return true
		}
		addTree := func(pos vec.Vec2, trunkR, canopyH float64) {
			out.Trees = append(out.Trees, mapfmt.TreeSpec{
				ID:           nextTreeID,
				Pos:          pos,
				TrunkRadius:  trunkR,
				CanopyHeight: canopyH,
			})
			nextTreeID++
			k := [2]int{int(pos.X / tCell), int(pos.Y / tCell)}
			treeBuckets[k] = append(treeBuckets[k], pos)
		}

		// 5A. Vegetation spreading across ruins & crumbled walls ("vegetation can spread across ruins")
		overgrowthProb := vec.Clamp(prof.RuinOvergrowth*(0.35+0.95*effTrees), 0, 1)
		for _, obs := range sr.Obstacles {
			if obs.Type != "ruin" && obs.Type != "wall" && obs.Type != "building" {
				continue
			}
			if !rng.Chance(overgrowthProb) {
				continue
			}
			sprouts := 1 + int(math.Round(2.5*effTrees))
			if obs.Type == "building" {
				sprouts = maxInt(1, sprouts-1)
			}
			for s := 0; s < sprouts; s++ {
				ang := rng.Range(0, 2*math.Pi)
				// Hug close to the broken wall/corner (r + 1.4..3.2u) so trees visibly colonize the ruins
				// without closing the wide 14.5u vehicle street between adjacent buildings!
				dist := obs.Scale + rng.Range(1.4, 3.2)
				tp := obs.Pos.Add(vec.FromAngle(ang).Scale(dist))
				if !canPlaceTree(tp, 4.2, true) {
					continue
				}
				addTree(tp, rng.Range(0.55, 0.78), rng.Range(7.5, 11.5))
				// Reclaim a tiny tuft of green grass on weathered concrete/rubble directly under the tree!
				cx, cy := clampInt(int(tp.X)/2, 0, sw-1), clampInt(int(tp.Y)/2, 0, sh-1)
				if tf.Surfaces[cy*sw+cx] == SurfConcrete || tf.Surfaces[cy*sw+cx] == SurfRubble {
					tf.Surfaces[cy*sw+cx] = prof.BaseSurface
				}
			}
		}

		// 5B. European field hedgerows along select open H/V zone borders (with wide vehicle gates).
		if prof.HedgerowChance > 0 && effTrees >= 0.15 {
			for _, e := range zp.Edges {
				if !e.Hedgerow || !rng.Chance(prof.HedgerowChance*vec.Clamp(effTrees*1.6, 0.25, 1.0)) {
					continue
				}
				steps := int(e.Length / 7.5)
				if steps < 4 {
					continue
				}
				// Leave natural ~35% wide open farm gates so hedgerows frame sectors without walling them off.
				gateCenter := rng.Range(0.28, 0.72)
				for i := 2; i < steps-2; i++ {
					t := float64(i) / float64(steps)
					if math.Abs(t-gateCenter) < 0.16 {
						continue
					}
					basePt := e.P0.Lerp(e.P1, t)
					jitter := vec.V2(rng.Range(-3.2, 3.2), rng.Range(-3.2, 3.2))
					tp := basePt.Add(jitter)
					if canPlaceTree(tp, 5.2, false) {
						addTree(tp, rng.Range(0.55, 0.75), rng.Range(8.0, 11.0))
					}
				}
			}
		}

		// 5C. Woodlands & riparian groves driven by FBM patches scaled by FeatureScale & TreeAmount.
		forestSeed := int64(rng.Uint64() & 0x7fffffff)
		forestFreq := 1.0 / vec.Lerp(54.0, 165.0, p.FeatureScale)
		// Coverage threshold calibrated so TreeAmount=0.35 gives pleasing European woods, 0.85 dense forests.
		thresh := vec.Lerp(0.52, -0.34, effTrees)
		spacing := vec.Lerp(9.2, 5.4, effTrees)
		maxTrees := clampInt(int(float64(W*H)/(spacing*spacing)*effTrees*0.42), 30, 3200)

		// Stratified grid-jittered Poisson sampling across the map (super fast & uniform, zero clumping artifacts).
		stride := spacing * 1.08
		for gy := stride; gy < float64(H)-stride && len(out.Trees) < maxTrees; gy += stride {
			for gx := stride; gx < float64(W)-stride && len(out.Trees) < maxTrees; gx += stride {
				px := gx + rng.Range(-0.42, 0.42)*stride
				py := gy + rng.Range(-0.42, 0.42)*stride
				cx, cy := clampInt(int(px)/2, 0, sw-1), clampInt(int(py)/2, 0, sh-1)
				s := tf.Surfaces[cy*sw+cx]
				if s == SurfWater || s == SurfRoad || s == SurfDirtRoad || s == SurfConcrete {
					continue
				}
				n := FBM2D(px*forestFreq, py*forestFreq, forestSeed, 3)
				// Boost tree growth along fertile riverbanks & moist hollows; suppress on barren sand/rock.
				bonus := 0.0
				wd := float64(tf.WaterDist[cy*sw+cx])
				if wd > 4.0 && wd < 26.0 {
					bonus += 0.16
				}
				if s == SurfSand {
					bonus -= 0.34
				} else if s == SurfRock {
					bonus -= 0.45
				} else if s == SurfMarsh {
					bonus += 0.08
				}
				if n+bonus < thresh {
					continue
				}
				pt := vec.V2(px, py)
				if !canPlaceTree(pt, spacing*0.86, false) {
					continue
				}
				addTree(pt, rng.Range(0.58, 0.82), rng.Range(8.5, 13.0))
			}
		}
	}

	return out
}

func stampArtilleryCrater(heights []float32, surfaces []uint8, W, H, sw, sh int, center vec.Vec2, rad, depth, waterLevel float64) {
	// Subtle height depression clamped strictly above waterLevel + 0.45 so craters never turn into puddles or cliffs.
	x0 := clampInt(int(center.X-rad-2), 0, W-1)
	x1 := clampInt(int(center.X+rad+2), 0, W-1)
	y0 := clampInt(int(center.Y-rad-2), 0, H-1)
	y1 := clampInt(int(center.Y+rad+2), 0, H-1)
	for y := y0; y <= y1; y++ {
		dy := float64(y) - center.Y
		rowOff := y * W
		for x := x0; x <= x1; x++ {
			dx := float64(x) - center.X
			d := math.Hypot(dx, dy)
			if d >= rad+1.5 {
				continue
			}
			cur := float64(heights[rowOff+x])
			if cur < waterLevel+0.55 {
				continue
			}
			u := d / rad
			var delta float64
			if u < 1.0 {
				delta = -depth * (1.0 - u*u)
			} else {
				// Subtle raised ejecta rim
				t := (u - 1.0) / 0.25
				if t < 1.0 {
					delta = depth * 0.18 * (1.0 - t)
				}
			}
			nh := math.Max(waterLevel+0.45, cur+delta)
			heights[rowOff+x] = float32(nh)
		}
	}

	// Paint scorched inner pit + rubble rim on the 2u surface grid.
	cx0 := clampInt(int(center.X-rad-2)/2, 0, sw-1)
	cx1 := clampInt(int(center.X+rad+2)/2, 0, sw-1)
	cy0 := clampInt(int(center.Y-rad-2)/2, 0, sh-1)
	cy1 := clampInt(int(center.Y+rad+2)/2, 0, sh-1)
	for cy := cy0; cy <= cy1; cy++ {
		wy := float64(cy*2) + 1.0
		for cx := cx0; cx <= cx1; cx++ {
			wx := float64(cx*2) + 1.0
			idx := cy*sw + cx
			if surfaces[idx] == SurfWater || surfaces[idx] == SurfRoad {
				continue
			}
			d := math.Hypot(wx-center.X, wy-center.Y)
			if d <= rad*0.58 {
				surfaces[idx] = SurfScorched
			} else if d <= rad*1.05 {
				surfaces[idx] = SurfRubble
			}
		}
	}
}

func makeIrregularRockPoly(center vec.Vec2, rad float64, seed int) []vec.Vec2 {
	const sides = 7
	poly := make([]vec.Vec2, sides)
	rng := newRNG(int64(seed), 0x51a7b3)
	baseAng := rng.Range(0, 2*math.Pi)
	for i := 0; i < sides; i++ {
		a := baseAng + float64(i)*2*math.Pi/sides
		r := rad * rng.Range(0.76, 1.10)
		poly[i] = vec.V2(center.X+math.Cos(a)*r, center.Y+math.Sin(a)*r)
	}
	return poly
}
