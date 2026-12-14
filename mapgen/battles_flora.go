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
	HiddenEnclaves    int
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

	// 2B. High-Ground Tactical Overlook Outposts: radio mast + fighting position + optional rusty artillery/tank wreck.
	for _, ov := range tf.Overlooks {
		outDir := vec.FromAngle(ov.RampAngles[0] + math.Pi)
		perp := vec.V2(-outDir.Y, outDir.X)
		// Place a signature radio/radar mast near one rim of the hilltop crown (leaving center open for player artillery!).
		mastPos := ov.Center.Add(perp.Scale(ov.Radius * 0.56))
		if isDryFlat(mastPos, cfg.GentleMaxSlope*1.1) && !tooCloseToAny(mastPos, 2.2, 4.0) && !inProtected(mastPos, 6.0) {
			out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
				ID:       nextObsID,
				Type:     "radio_mast",
				Variant:  rng.Intn(2),
				Pos:      mastPos,
				Rotation: rng.Range(0, 2*math.Pi),
				Scale:    1.85,
				Height:   rng.Range(13.5, 16.0),
				Polygon:  makeRectPoly(mastPos, 1.85, 1.85, 0),
			})
			addCircle(mastPos, 2.2)
			nextObsID++
		}
		// Place weathered concrete highway barrier fighting position facing outward over the valley.
		barPos := ov.Center.Add(outDir.Scale(ov.Radius * 0.55))
		if isDryFlat(barPos, cfg.GentleMaxSlope*1.1) && !tooCloseToAny(barPos, 2.8, 3.5) && !inProtected(barPos, 6.0) {
			bAng := math.Atan2(outDir.Y, outDir.X) + math.Pi*0.5
			cand := obb2D{Center: barPos, HalfW: 3.0, HalfH: 0.9, Angle: bAng}
			out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
				ID:       nextObsID,
				Type:     "cargo_prop",
				Variant:  3, // concrete Jersey barriers
				Pos:      barPos,
				Rotation: bAng,
				Scale:    3.0,
				Height:   1.35,
				Polygon:  cand.Poly(),
			})
			addCircle(barPos, 3.0)
			nextObsID++
		}
		// Knocked-out rusted defender artillery or medium tank behind the overlook parapet.
		if p.WreckAmount >= 0.15 {
			wp := ov.Center.Add(outDir.Scale(ov.Radius * 0.22)).Add(perp.Scale(-ov.Radius * 0.35))
			if isDryFlat(wp, cfg.GentleMaxSlope*1.1) && !tooCloseToAny(wp, 2.6, 3.5) && !inProtected(wp, 6.0) {
				wType := "artillery"
				if rng.Chance(0.45) {
					wType = "medium_tank"
				}
				out.BattleWrecks = append(out.BattleWrecks, mapfmt.VehicleSpec{
					Type:  wType,
					Pos:   wp,
					Angle: math.Atan2(outDir.Y, outDir.X) + rng.Range(-0.4, 0.4),
				})
				addCircle(wp, 3.0)
			}
		}
	}

	// 2C. Roadside Checkpoint Micro-Details (tiny guard booth + concrete road barriers beside select highway approaches).
	if p.CityAmount >= 0.20 {
		maxCheckpoints := clampInt(int(math.Round(1.5+2.5*p.CityAmount)), 1, 4)
		placedCP := 0
		for _, sp := range rn.Splines {
			if sp.Tier != 1 || len(sp.Points) < 16 || placedCP >= maxCheckpoints {
				continue
			}
			if !rng.Chance(0.45) {
				continue
			}
			idx := clampInt(int(float64(len(sp.Points))*rng.Range(0.24, 0.34)), 5, len(sp.Points)-6)
			pt := sp.Points[idx]
			tan := sp.Points[idx+2].Sub(sp.Points[idx-2]).Norm()
			perp := vec.V2(-tan.Y, tan.X)
			side := 1.0
			if rng.Chance(0.5) {
				side = -1.0
			}
			cpPos := pt.Add(perp.Scale(side * 12.2))
			cx, cy := clampInt(int(cpPos.X)/2, 0, sw-1), clampInt(int(cpPos.Y)/2, 0, sh-1)
			if !isDryFlat(cpPos, cfg.GentleMaxSlope) || rn.RoadMask[cy*sw+cx] > 0 || inProtected(cpPos, 10.0) || tooCloseToAny(cpPos, 3.2, 14.8) {
				continue
			}
			bAng := math.Atan2(tan.Y, tan.X)
			obsType := "building"
			h := 3.5
			if p.WreckAmount >= 0.45 && rng.Chance(p.WreckAmount*0.75) {
				obsType = "ruin"
				h = 2.5
			}
			cand := obb2D{Center: cpPos, HalfW: 2.5, HalfH: 2.1, Angle: bAng}
			out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
				ID:       nextObsID,
				Type:     obsType,
				Variant:  5, // tiny Checkpoint Guard Booth
				Pos:      cpPos,
				Rotation: bAng,
				Scale:    2.5,
				Height:   h,
				Polygon:  cand.Poly(),
			})
			addCircle(cpPos, 3.2)
			nextObsID++

			// Companion concrete Jersey road barrier on the opposite roadside shoulder.
			barPos := pt.Add(perp.Scale(-side * 10.6))
			bcx, bcy := clampInt(int(barPos.X)/2, 0, sw-1), clampInt(int(barPos.Y)/2, 0, sh-1)
			if isDryFlat(barPos, cfg.GentleMaxSlope) && rn.RoadMask[bcy*sw+bcx] == 0 && !inProtected(barPos, 8.0) && !tooCloseToAny(barPos, 2.8, 4.0) {
				barCand := obb2D{Center: barPos, HalfW: 2.8, HalfH: 0.9, Angle: bAng}
				out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "cargo_prop",
					Variant:  3,
					Pos:      barPos,
					Rotation: bAng,
					Scale:    2.8,
					Height:   1.35,
					Polygon:  barCand.Poly(),
				})
				addCircle(barPos, 2.8)
				nextObsID++
			}
			placedCP++
		}
	}

	// 3. Tactically Sensible Historical Battlegrounds ("as if there were battles") controlled by WreckAmount (0..1):
	//    Anchored at past city/factory perimeter defenses, river crossings & wading fords,
	//    mountain pass chokepoints, and valley overlooks!
	if p.WreckAmount > 0.04 {
		type flashpoint struct {
			pos      vec.Vec2
			axis     vec.Vec2 // points from defender barricade TOWARD approaching attacker!
			priority float64
		}
		var sites []flashpoint
		mapCenter := vec.V2(float64(W)*0.5, float64(H)*0.5)

		// 3A. River bridgehead chokepoints (highest tactical priority).
		for _, br := range rn.Crossings {
			side := 1.0
			if rng.Chance(0.5) {
				side = -1.0
			}
			fp := br.Pos.Add(br.Tangent.Scale(side * (br.Length*0.5 + rng.Range(18.0, 30.0))))
			if isDryFlat(fp, cfg.GentleMaxSlope) && !inProtected(fp, 12.0) {
				sites = append(sites, flashpoint{pos: fp, axis: br.Tangent.Scale(-side), priority: 1.0})
			}
		}

		// 3B. Visible river wading ford chokepoints.
		for _, fd := range tf.Fords {
			side := 1.0
			if rng.Chance(0.5) {
				side = -1.0
			}
			fp := fd.Pos.Add(fd.Normal.Scale(side * (fd.HalfWidth + rng.Range(18.0, 28.0))))
			if isDryFlat(fp, cfg.GentleMaxSlope) && !inProtected(fp, 12.0) {
				sites = append(sites, flashpoint{pos: fp, axis: fd.Normal.Scale(-side), priority: 0.95})
			}
		}

		// 3C. Past defense perimeters right outside towns & factories (oriented toward map center / enemy approach!).
		for zi, comp := range sr.Compounds {
			if zp.Zones[zi].HomePlayer >= 0 {
				continue
			}
			outward := mapCenter.Sub(comp.Center)
			if outward.LenSq() < 10.0 {
				outward = vec.FromAngle(rng.Range(0, 2*math.Pi))
			} else {
				outward = outward.Norm().Rotate(rng.Range(-0.55, 0.55))
			}
			defR := math.Max(comp.PlazaHalfW, 24.0) + rng.Range(22.0, 38.0)
			fp := comp.Center.Add(outward.Scale(defR))
			if isDryFlat(fp, cfg.GentleMaxSlope) && !inProtected(fp, 14.0) {
				prio := 0.85
				if zp.Zones[zi].HasFactory || len(comp.Buildings) >= 3 {
					prio = 0.96
				}
				sites = append(sites, flashpoint{pos: fp, axis: outward, priority: prio})
			}
		}

		// 3D. Mountain pass & foothill road defiles (ambush chokepoints along roads near steep terrain).
		for _, sp := range rn.Splines {
			if len(sp.Points) < 12 {
				continue
			}
			for _, frac := range []float64{0.35, 0.52, 0.68} {
				midIdx := clampInt(int(float64(len(sp.Points)-1)*frac), 3, len(sp.Points)-4)
				pt := sp.Points[midIdx]
				tan := sp.Points[minInt(len(sp.Points)-1, midIdx+2)].Sub(sp.Points[maxInt(0, midIdx-2)]).Norm()
				perp := vec.V2(-tan.Y, tan.X)
				// Check if nearby flank has hilly/chokepoint terrain (slope > 0.26).
				nearHill := false
				for _, sgn := range [2]float64{-1, 1} {
					chk := pt.Add(perp.Scale(sgn * 22.0))
					cx, cy := clampInt(int(chk.X)/2, 0, sw-1), clampInt(int(chk.Y)/2, 0, sh-1)
					if cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > 0.26 || tf.Surfaces[cy*sw+cx] == SurfWater {
						nearHill = true
						break
					}
				}
				side := 1.0
				if rng.Chance(0.5) {
					side = -1.0
				}
				fp := pt.Add(perp.Scale(side * rng.Range(14.0, 26.0)))
				if isDryFlat(fp, cfg.GentleMaxSlope) && !inProtected(fp, 14.0) {
					prio := 0.55
					if nearHill {
						prio = 0.92 // true mountain/lake pass chokepoint ambush!
					}
					sites = append(sites, flashpoint{pos: fp, axis: tan, priority: prio})
				}
			}
		}

		// Sort by tactical priority (+ small deterministic jitter) so city defenses, crossings & passes win!
		for i := range sites {
			sites[i].priority += rng.Range(-0.18, 0.18)
		}
		for i := 0; i < len(sites); i++ {
			for j := i + 1; j < len(sites); j++ {
				if sites[j].priority > sites[i].priority {
					sites[i], sites[j] = sites[j], sites[i]
				}
			}
		}
		areaScale := math.Sqrt(float64(W*H) / (1024.0 * 1024.0))
		numSites := clampInt(int(math.Round((3.0+9.5*p.WreckAmount)*areaScale)), 2, minInt(len(sites), 22))
		wreckTypes := []string{"light_tank", "medium_tank", "heavy_tank", "scout_buggy", "artillery"}

		placedSites := make([]vec.Vec2, 0, numSites)
		for si := 0; si < len(sites) && len(placedSites) < numSites; si++ {
			fp := sites[si]
			tooCloseSite := false
			for _, prev := range placedSites {
				if fp.pos.Dist(prev) < 62.0 {
					tooCloseSite = true
					break
				}
			}
			if tooCloseSite {
				continue
			}
			placedSites = append(placedSites, fp.pos)
			perp := vec.V2(-fp.axis.Y, fp.axis.X)
			axisAng := math.Atan2(fp.axis.Y, fp.axis.X)

			// A) Decades-old grass-reclaimed artillery shell hollows (NO burned/scorched ground!).
			numCraters := 3 + int(math.Round(4.5*p.WreckAmount))
			for c := 0; c < numCraters; c++ {
				cp := fp.pos.Add(fp.axis.Scale(rng.Range(-18.0, 24.0))).Add(perp.Scale(rng.Range(-20.0, 20.0)))
				if !isDryFlat(cp, cfg.GentleMaxSlope) || inProtected(cp, 8.0) {
					continue
				}
				cx, cy := clampInt(int(cp.X)/2, 0, sw-1), clampInt(int(cp.Y)/2, 0, sh-1)
				if rn.RoadMask[cy*sw+cx] == 2 {
					continue
				}
				rad := rng.Range(3.2, 5.8)
				depth := rng.Range(0.20, 0.40)
				stampArtilleryCrater(tf.Heights, tf.Surfaces, W, H, sw, sh, cp, rad, depth, waterLevel, prof.BaseSurface)
			}

			// B) Past Defense Line: tank_trap row + breached concrete wall / Jersey barrier facing attackers.
			defLine := fp.pos.Add(fp.axis.Scale(rng.Range(-4.0, 4.0)))
			numTraps := 2 + rng.Intn(3)
			for t := 0; t < numTraps; t++ {
				lat := (float64(t) - float64(numTraps-1)*0.5) * 5.2
				tp := defLine.Add(perp.Scale(lat)).Add(fp.axis.Scale(rng.Range(-1.2, 1.2)))
				cx, cy := clampInt(int(tp.X)/2, 0, sw-1), clampInt(int(tp.Y)/2, 0, sh-1)
				if !isDryFlat(tp, cfg.GentleMaxSlope) || rn.RoadMask[cy*sw+cx] > 0 || inProtected(tp, 12.0) || tooCloseToAny(tp, 1.4, 3.5) {
					continue
				}
				tr := 1.25
				out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "tank_trap",
					Pos:      tp,
					Rotation: axisAng + rng.Range(-0.25, 0.25),
					Scale:    tr,
					Height:   1.4,
					Polygon:  makeRectPoly(tp, tr, tr, axisAng),
				})
				addCircle(tp, tr)
				nextObsID++
			}
			// Breached wall OR concrete Jersey barriers directly behind the tank traps.
			if rng.Chance(0.72) {
				wp := defLine.Add(fp.axis.Scale(-6.5)).Add(perp.Scale(rng.Range(-7.0, 7.0)))
				cx, cy := clampInt(int(wp.X)/2, 0, sw-1), clampInt(int(wp.Y)/2, 0, sh-1)
				if isDryFlat(wp, cfg.GentleMaxSlope) && rn.RoadMask[cy*sw+cx] == 0 && !inProtected(wp, 14.0) && !tooCloseToAny(wp, 4.5, 11.0) {
					wAng := axisAng + math.Pi*0.5 + rng.Range(-0.18, 0.18)
					if rng.Chance(0.55) {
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
					} else {
						cand := obb2D{Center: wp, HalfW: 3.0, HalfH: 0.9, Angle: wAng}
						out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
							ID:       nextObsID,
							Type:     "cargo_prop",
							Variant:  3, // concrete road barriers
							Pos:      wp,
							Rotation: wAng,
							Scale:    3.0,
							Height:   1.35,
							Polygon:  cand.Poly(),
						})
					}
					addCircle(wp, 4.4)
					nextObsID++
				}
			}

			// C) Sensible BattleWrecks: defender hull behind the barricade facing outward (+axis),
			//    attacker hulls knocked out 10..24u in front facing the barricade (-axis)!
			numWrecks := 2 + int(math.Round(3.0*p.WreckAmount*rng.Range(0.65, 1.25)))
			for wIdx := 0; wIdx < numWrecks; wIdx++ {
				isDefender := wIdx == 0
				var forwardDist float64
				var wAng float64
				if isDefender {
					forwardDist = rng.Range(-15.0, -5.0)
					wAng = axisAng + rng.Range(-0.45, 0.45) // facing outward toward attacker
				} else {
					forwardDist = rng.Range(8.0, 24.0)
					wAng = axisAng + math.Pi + rng.Range(-0.55, 0.55) // assaulted toward defense line
				}
				wp := defLine.Add(fp.axis.Scale(forwardDist)).Add(perp.Scale(rng.Range(-16.0, 16.0)))
				cx, cy := clampInt(int(wp.X)/2, 0, sw-1), clampInt(int(wp.Y)/2, 0, sh-1)
				if !isDryFlat(wp, cfg.GentleMaxSlope) || rn.RoadMask[cy*sw+cx] == 2 || inProtected(wp, 8.0) || tooCloseToAny(wp, 2.5, 3.8) {
					continue
				}
				wType := wreckTypes[rng.Intn(len(wreckTypes))]
				out.BattleWrecks = append(out.BattleWrecks, mapfmt.VehicleSpec{
					Type:  wType,
					Pos:   wp,
					Angle: wAng,
				})
				stampArtilleryCrater(tf.Heights, tf.Surfaces, W, H, sw, sh, wp, 2.8, 0.10, waterLevel, prof.BaseSurface)
				addCircle(wp, 3.0)
			}

			// D) Scattered loose pushable/destructible debris boulders around the fight.
			numDebris := 1 + rng.Intn(3)
			for d := 0; d < numDebris; d++ {
				bp := fp.pos.Add(vec.FromAngle(rng.Range(0, 2*math.Pi)).Scale(rng.Range(5.0, 22.0)))
				cx, cy := clampInt(int(bp.X)/2, 0, sw-1), clampInt(int(bp.Y)/2, 0, sh-1)
				if !isDryFlat(bp, cfg.GentleMaxSlope) || rn.RoadMask[cy*sw+cx] > 0 || inProtected(bp, 7.0) || tooCloseToAny(bp, 2.0, 3.0) {
					continue
				}
				r := rng.Range(1.4, 2.15)
				out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
					ID:       nextObsID,
					Type:     "boulder",
					Variant:  rng.Intn(6),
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

	// 3E. Breachable Tactical Shortcuts: old wartime tank-trap + concrete barricade lines across
	//     1-3 off-road flanking borders (XS robots pass freely; L/XL tanks & artillery can breach open!).
	{
		placedBarricades := 0
		maxBarricades := 2
		if W*H >= 1536*1536 {
			maxBarricades = 3
		}
		for _, e := range zp.Edges {
			if placedBarricades >= maxBarricades {
				break
			}
			if e.RoadTier != 0 || e.HasRiver || e.HasMountain || e.Length < 56.0 {
				continue
			}
			if !rng.Chance(0.45) {
				continue
			}
			mid := e.Mid
			cx, cy := clampInt(int(mid.X)/2, 0, sw-1), clampInt(int(mid.Y)/2, 0, sh-1)
			if !isDryFlat(mid, cfg.GentleMaxSlope) || rn.RoadMask[cy*sw+cx] > 0 || inProtected(mid, 16.0) || tooCloseToAny(mid, 6.0, 12.0) {
				continue
			}
			edgeDir := e.P1.Sub(e.P0).Norm()
			edgeAng := math.Atan2(edgeDir.Y, edgeDir.X)
			// Place 2-3 tank traps + 1 concrete barrier framing a narrow breachable flank shortcut.
			okCount := 0
			for k := -1; k <= 1; k++ {
				tp := mid.Add(edgeDir.Scale(float64(k) * 5.8))
				tcx, tcy := clampInt(int(tp.X)/2, 0, sw-1), clampInt(int(tp.Y)/2, 0, sh-1)
				if !isDryFlat(tp, cfg.GentleMaxSlope) || rn.RoadMask[tcy*sw+tcx] > 0 || inProtected(tp, 12.0) || tooCloseToAny(tp, 1.5, 3.0) {
					continue
				}
				if k == 0 {
					cand := obb2D{Center: tp, HalfW: 3.0, HalfH: 0.9, Angle: edgeAng}
					out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
						ID:       nextObsID,
						Type:     "cargo_prop",
						Variant:  3,
						Pos:      tp,
						Rotation: edgeAng,
						Scale:    3.0,
						Height:   1.35,
						Polygon:  cand.Poly(),
					})
					addCircle(tp, 3.0)
				} else {
					tr := 1.25
					out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
						ID:       nextObsID,
						Type:     "tank_trap",
						Pos:      tp,
						Rotation: edgeAng,
						Scale:    tr,
						Height:   1.4,
						Polygon:  makeRectPoly(tp, tr, tr, edgeAng),
					})
					addCircle(tp, tr)
				}
				nextObsID++
				okCount++
			}
			if okCount >= 2 {
				placedBarricades++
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
				Variant:  rng.Intn(6),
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

	// 4A-2. Natural Springhead Boulders & Mossy Stones framing the uphill rim of each creek spring.
	for _, sp := range tf.Springs {
		baseAng := math.Atan2(sp.UphillDir.Y, sp.UphillDir.X)
		rockCount := 4 + rng.Intn(3) // 4..6 rocks/boulders forming a rocky springhead crescent
		for k := 0; k < rockCount; k++ {
			// Fan rocks across the uphill ~200° arc behind the spring pool, keeping the brook outlet open.
			frac := 0.0
			if rockCount > 1 {
				frac = float64(k)/float64(rockCount-1) - 0.5
			}
			ang := baseAng + frac*math.Pi*1.12 + rng.Range(-0.18, 0.18)
			dist := sp.PoolRadius + rng.Range(1.6, 6.2)
			pt := sp.Pos.Add(vec.FromAngle(ang).Scale(dist))
			if pt.X < 14 || pt.X > float64(W-14) || pt.Y < 14 || pt.Y > float64(H-14) {
				continue
			}
			cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
			if rn.RoadMask[cy*sw+cx] > 0 || tf.Surfaces[cy*sw+cx] == SurfWater {
				continue
			}
			hv := float64(tf.Heights[clampInt(int(pt.Y), 0, H-1)*W+clampInt(int(pt.X), 0, W-1)])
			if hv < waterLevel+0.05 || inProtected(pt, 3.0) {
				continue
			}
			obsType := "boulder"
			r := rng.Range(1.45, 2.35)
			if k == rockCount/2 || rng.Chance(0.32) {
				obsType = "rock"
				r = rng.Range(2.4, 3.3)
			}
			if tooCloseToAny(pt, r, 1.2) {
				continue
			}
			out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
				ID:       nextObsID,
				Type:     obsType,
				Variant:  rng.Intn(6),
				Pos:      pt,
				Rotation: rng.Range(0, 2*math.Pi),
				Scale:    r,
				Height:   r * rng.Range(0.95, 1.30),
				Polygon:  makeIrregularRockPoly(pt, r, nextObsID),
			})
			addCircle(pt, r)
			nextObsID++
		}
	}

	// 4A2. Coastal Boulders & Shoreline Rocks on rocky lake beaches and rocky riverbanks.
	{
		var rockyShoreCells [][2]int
		for cy := 5; cy < sh-5; cy += 2 {
			row := cy * sw
			for cx := 5; cx < sw-5; cx += 2 {
				idx := row + cx
				if tf.Surfaces[idx] != SurfRock || rn.RoadMask[idx] > 0 {
					continue
				}
				wd := float64(tf.WaterDist[idx])
				if wd >= 2.0 && wd <= 9.5 {
					rockyShoreCells = append(rockyShoreCells, [2]int{cx, cy})
				}
			}
		}
		for i := len(rockyShoreCells) - 1; i > 0; i-- {
			j := rng.Intn(i + 1)
			rockyShoreCells[i], rockyShoreCells[j] = rockyShoreCells[j], rockyShoreCells[i]
		}
		maxShoreRocks := clampInt(len(rockyShoreCells)/10, 0, 56)
		placedShoreRocks := 0
		for _, cell := range rockyShoreCells {
			if placedShoreRocks >= maxShoreRocks {
				break
			}
			pt := vec.V2(float64(cell[0]*2)+rng.Range(0.2, 1.8), float64(cell[1]*2)+rng.Range(0.2, 1.8))
			if inProtected(pt, 5.0) {
				continue
			}
			nearFord := false
			for _, fd := range tf.Fords {
				if pt.Dist(fd.Pos) < fd.HalfWidth+16.0 {
					nearFord = true
					break
				}
			}
			if nearFord {
				continue
			}
			hv := float64(tf.Heights[clampInt(int(pt.Y), 0, H-1)*W+clampInt(int(pt.X), 0, W-1)])
			if hv < waterLevel+0.08 {
				continue
			}
			obsType := "boulder"
			r := rng.Range(1.25, 2.25)
			if rng.Chance(0.28) {
				obsType = "rock"
				r = rng.Range(2.1, 3.0)
			}
			if tooCloseToAny(pt, r, 5.5) {
				continue
			}
			out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
				ID:       nextObsID,
				Type:     obsType,
				Variant:  rng.Intn(6),
				Pos:      pt,
				Rotation: rng.Range(0, 2*math.Pi),
				Scale:    r,
				Height:   r * rng.Range(0.75, 1.15),
				Polygon:  makeIrregularRockPoly(pt, r, nextObsID),
			})
			addCircle(pt, r)
			nextObsID++
			placedShoreRocks++
		}
	}

	// 4B. Hidden Woodland Enclaves: balanced secluded 1-3 building forest sites far off main roads,
	// ~60% with a winding gravel spur and ~40% completely off-road in dense woods, with high chance
	// of a hidden neutral vehicle and/or artifact POI!
	enclaves := placeHiddenWoodlandEnclaves(zp, tf, rn, sr, out, &nextObsID, addCircle, tooCloseToAny, p, cfg, rng)
	out.HiddenEnclaves = len(enclaves)

	// 5. Reclaiming Vegetation (TreeAmount * BiomeProfile.TreeScale):
	//    A) Overgrowth spreading across ruins & crumbled walls!
	//    B) European countryside hedgerows along selected open H/V zone borders!
	//    C) Natural woodlands & riparian groves!
	effTrees := vec.Clamp(p.Vegetation*prof.TreeScale, 0, 1)
	if effTrees > 0.02 {
		treeBuckets := make(map[[2]int][]vec.Vec2, 1024)
		const tCell = 12.0
		canPlaceTree := func(pos vec.Vec2, minSpacing float64, allowNearRuin bool) bool {
			if pos.X < 10 || pos.X > float64(W-10) || pos.Y < 10 || pos.Y > float64(H-10) {
				return false
			}
			cx, cy := clampInt(int(pos.X)/2, 0, sw-1), clampInt(int(pos.Y)/2, 0, sh-1)
			s := tf.Surfaces[cy*sw+cx]
			if s == SurfWater || s == SurfLava || s == SurfRoad || s == SurfGravelRoad {
				return false
			}
			// Keep open sandy beach strands and stone waterline rims clear so beaches read cleanly.
			if (s == SurfSand || s == SurfRock) && tf.WaterDist[cy*sw+cx] < 8.5 {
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

		// 5A. Aggressive vegetation spreading across ruins, foundations, buildings, plazas & walls!
		overgrowthProb := vec.Clamp(prof.RuinOvergrowth*(0.45+0.95*effTrees), 0, 1)
		for _, obs := range sr.Obstacles {
			if obs.Type != "ruin" && obs.Type != "foundation" && obs.Type != "wall" && obs.Type != "building" {
				continue
			}
			if !rng.Chance(overgrowthProb) {
				continue
			}
			sprouts := 1 + int(math.Round(3.0*effTrees))
			if obs.Type == "building" {
				sprouts = maxInt(1, sprouts-1)
			}
			for s := 0; s < sprouts; s++ {
				ang := rng.Range(0, 2*math.Pi)
				// Hug close to the broken wall/corner (r + 1.3..3.4u) so trees visibly colonize the ruins
				// without closing the wide 14.5u vehicle street between adjacent buildings!
				dist := obs.Scale + rng.Range(1.3, 3.4)
				tp := obs.Pos.Add(vec.FromAngle(ang).Scale(dist))
				if !canPlaceTree(tp, 4.0, true) {
					continue
				}
				addTree(tp, rng.Range(0.55, 0.78), rng.Range(7.5, 11.5))
				// Reclaim a tuft of green grass on weathered concrete/asphalt/rubble directly under the tree!
				cx, cy := clampInt(int(tp.X)/2, 0, sw-1), clampInt(int(tp.Y)/2, 0, sh-1)
				if rn.RoadMask[cy*sw+cx] < 2 && (tf.Surfaces[cy*sw+cx] == SurfConcrete || tf.Surfaces[cy*sw+cx] == SurfRubble || tf.Surfaces[cy*sw+cx] == SurfRoad) {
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

		// 5C. Layered Woodlands & riparian groves driven by FBM patches scaled by FeatureScale & TreeAmount.
		// Deep forest cores grow tall mature canopy trees while forest edges taper naturally into
		// shorter young saplings and lush border scrub bushes!
		forestSeed := int64(rng.Uint64() & 0x7fffffff)
		forestFreq := 1.0 / vec.Lerp(54.0, 165.0, p.FeatureScale)
		thresh := vec.Lerp(0.46, -0.18, effTrees)
		spacing := vec.Lerp(11.0, 6.0, effTrees)
		areaFactor := float64(W*H) / (1024.0 * 1024.0)
		maxWoodlandTrees := clampInt(int(math.Round(vec.Lerp(120.0, 2200.0, effTrees)*areaFactor)), 30, 3200)

		type woodCand struct {
			pos    vec.Vec2
			excess float64 // >0.18 = mature woodland interior, <=0.18 = layered sapling edge
		}
		stride := spacing * 1.12
		var woodCands []woodCand
		var forestEdgeSpots []vec.Vec2
		for gy := stride; gy < float64(H)-stride; gy += stride {
			for gx := stride; gx < float64(W)-stride; gx += stride {
				px := gx + rng.Range(-0.42, 0.42)*stride
				py := gy + rng.Range(-0.42, 0.42)*stride
				cx, cy := clampInt(int(px)/2, 0, sw-1), clampInt(int(py)/2, 0, sh-1)
				s := tf.Surfaces[cy*sw+cx]
				if s == SurfWater || s == SurfRoad || s == SurfGravelRoad || s == SurfConcrete {
					continue
				}
				n := FBM2D(px*forestFreq, py*forestFreq, forestSeed, 3)
				// Boost tree growth along fertile riverbanks, tributary creeks & moist hollows.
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
					bonus += 0.06
				} else if s == SurfSwamp {
					// In deep swamps, cluster trees on raised mossy hummocks while leaving dark bog pools open.
					hummock := FBM2D(px*0.045, py*0.045, forestSeed+409, 2)
					if hummock < 0.08 {
						continue
					}
					bonus += 0.14
				}
				// Wrap every hidden woodland enclave in a genuine dense surrounding forest grove while
				// keeping its inner secret clearing open for its 1-3 buildings and parked cache vehicle!
				inEnclaveClearing := false
				for _, enc := range enclaves {
					ed := math.Hypot(px-enc.Center.X, py-enc.Center.Y)
					if ed < enc.ClearingR*0.85 {
						inEnclaveClearing = true
						break
					}
					if ed <= enc.WoodsOuterR {
						bonus += 0.65
					}
				}
				if inEnclaveClearing {
					continue
				}
				excess := (n + bonus) - thresh
				if excess < 0 {
					continue
				}
				pt := vec.V2(px, py)
				woodCands = append(woodCands, woodCand{pos: pt, excess: excess})
				if excess < 0.14 && rng.Chance(0.32) {
					forestEdgeSpots = append(forestEdgeSpots, pt)
				}
			}
		}
		for i := len(woodCands) - 1; i > 0; i-- {
			j := rng.Intn(i + 1)
			woodCands[i], woodCands[j] = woodCands[j], woodCands[i]
		}
		placedWood := 0
		for _, wc := range woodCands {
			if placedWood >= maxWoodlandTrees {
				break
			}
			if !canPlaceTree(wc.pos, spacing*0.86, false) {
				continue
			}
			// Layered forest canopy height: tall mature trees in core, young shorter saplings at edges!
			if wc.excess > 0.18 {
				addTree(wc.pos, rng.Range(0.66, 0.86), rng.Range(10.6, 13.4))
			} else {
				addTree(wc.pos, rng.Range(0.48, 0.64), rng.Range(7.1, 9.6))
			}
			placedWood++
		}

		// 5C2. Riparian gallery groves: waterside trees & saplings hugging unbridged creek bends,
		// mid-river eyots, and sheltered river/lake coves (strictly clear of roads, fords & hubs).
		nearFord := func(pt vec.Vec2, pad float64) bool {
			for _, fd := range tf.Fords {
				if pt.Dist(fd.Pos) < fd.HalfWidth+pad {
					return true
				}
			}
			return false
		}
		for _, ey := range tf.Eyots {
			for k := 0; k < 3; k++ {
				tp := ey.Center.Add(ey.Dir.Scale(rng.Range(-ey.Length*0.55, ey.Length*0.55)))
				if canPlaceTree(tp, 4.2, false) {
					addTree(tp, rng.Range(0.48, 0.66), rng.Range(7.2, 10.2))
				}
			}
		}
		for _, cr := range zp.Skeleton.Creeks {
			for i := 5; i+5 < len(cr.Points); i += 6 {
				if !rng.Chance(0.32 + 0.32*effTrees) {
					continue
				}
				tan := cr.Points[i+1].Sub(cr.Points[i-1]).Norm()
				perp := vec.V2(-tan.Y, tan.X)
				side := 1.0
				if rng.Chance(0.5) {
					side = -1.0
				}
				tp := cr.Points[i].Add(perp.Scale(side * (cr.HalfWidth + rng.Range(3.8, 7.8))))
				if !nearFord(tp, 14.0) && canPlaceTree(tp, 5.8, false) {
					addTree(tp, rng.Range(0.50, 0.68), rng.Range(7.4, 10.6))
				}
			}
		}

		// 5D. Wild Bushes ("bush", Variants 0..3): crushable by all vehicles (S..XL), provide
		// concealment for XS robots, and aggressively reclaim ruined cities, foundations, plazas,
		// road verges, rusty wrecks, and woodland fringes!
		bushBuckets := make(map[[2]int][]vec.Vec2, 1024)
		const bCell = 10.0
		canPlaceBush := func(pos vec.Vec2, minDist float64, allowInsideFoundation, allowRoadShoulder bool) bool {
			if pos.X < 10 || pos.X > float64(W-10) || pos.Y < 10 || pos.Y > float64(H-10) {
				return false
			}
			cx, cy := clampInt(int(pos.X)/2, 0, sw-1), clampInt(int(pos.Y)/2, 0, sh-1)
			s := tf.Surfaces[cy*sw+cx]
			if s == SurfWater || s == SurfLava {
				return false
			}
			if (s == SurfSand || s == SurfRock) && tf.WaterDist[cy*sw+cx] < 8.5 {
				return false
			}
			if rn.RoadMask[cy*sw+cx] == 2 {
				return false // never clutter the active road carriageway centerline
			}
			if !allowRoadShoulder && rn.RoadMask[cy*sw+cx] == 1 {
				return false
			}
			if cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > cfg.MaxSlope*0.95 {
				return false
			}
			if inProtected(pos, 2.2) {
				return false
			}
			if !allowInsideFoundation && tooCloseToAny(pos, 0.5, 0.3) {
				return false
			}
			bx, by := int(pos.X/bCell), int(pos.Y/bCell)
			md2 := minDist * minDist
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					for _, bp := range bushBuckets[[2]int{bx + dx, by + dy}] {
						if pos.DistSq(bp) < md2 {
							return false
						}
					}
				}
			}
			return true
		}
		addBush := func(pos vec.Vec2, r float64) {
			out.Obstacles = append(out.Obstacles, mapfmt.ObstacleSpec{
				ID:       nextObsID,
				Type:     "bush",
				Variant:  rng.Intn(4),
				Pos:      pos,
				Rotation: rng.Range(0, 2*math.Pi),
				Scale:    r,
				Height:   r * rng.Range(0.88, 1.22),
				Polygon:  makeIrregularRockPoly(pos, r, nextObsID),
			})
			nextObsID++
			k := [2]int{int(pos.X / bCell), int(pos.Y / bCell)}
			bushBuckets[k] = append(bushBuckets[k], pos)
			// Reclaim a green tuft under urban/plaza bushes (never overwriting active road lanes).
			cx, cy := clampInt(int(pos.X)/2, 0, sw-1), clampInt(int(pos.Y)/2, 0, sh-1)
			if rn.RoadMask[cy*sw+cx] < 2 && (tf.Surfaces[cy*sw+cx] == SurfConcrete || tf.Surfaces[cy*sw+cx] == SurfRubble || tf.Surfaces[cy*sw+cx] == SurfRoad) {
				tf.Surfaces[cy*sw+cx] = prof.BaseSurface
			}
		}

		// Bushes reclaiming foundations, ruins, buildings, and walls (aggressive post-collapse flora).
		for _, obs := range sr.Obstacles {
			switch obs.Type {
			case "foundation":
				cnt := 2 + int(math.Round(2.5*effTrees))
				for k := 0; k < cnt; k++ {
					ang := rng.Range(0, 2*math.Pi)
					dist := obs.Scale * rng.Range(0.25, 1.15)
					bp := obs.Pos.Add(vec.FromAngle(ang).Scale(dist))
					if canPlaceBush(bp, 2.8, true, false) {
						addBush(bp, rng.Range(1.35, 1.95))
					}
				}
			case "ruin", "building", "wall":
				cnt := 2 + int(math.Round(2.2*effTrees))
				if obs.Type == "building" {
					cnt = maxInt(1, cnt-1)
				}
				for k := 0; k < cnt; k++ {
					ang := rng.Range(0, 2*math.Pi)
					dist := obs.Scale + rng.Range(0.7, 2.6)
					bp := obs.Pos.Add(vec.FromAngle(ang).Scale(dist))
					if canPlaceBush(bp, 3.0, false, false) {
						addBush(bp, rng.Range(1.30, 2.00))
					}
				}
			}
		}

		// Bushes creeping into abandoned compound plazas & parking yards.
		for _, comp := range sr.Compounds {
			if comp.PlazaHalfW < 10.0 || comp.PlazaHalfH < 10.0 {
				continue
			}
			plazaBushes := clampInt(int(math.Round((4.0+8.0*effTrees)*(comp.PlazaHalfW/32.0))), 2, 16)
			for k := 0; k < plazaBushes; k++ {
				lx := rng.Range(-comp.PlazaHalfW*1.05, comp.PlazaHalfW*1.05)
				ly := rng.Range(-comp.PlazaHalfH*1.05, comp.PlazaHalfH*1.05)
				ca, sa := math.Cos(comp.Angle), math.Sin(comp.Angle)
				bp := vec.V2(comp.Center.X+ca*lx-sa*ly, comp.Center.Y+sa*lx+ca*ly)
				if canPlaceBush(bp, 3.8, false, false) {
					addBush(bp, rng.Range(1.25, 1.95))
				}
			}
		}

		// Bushes hugging decades-old rusty BattleWrecks.
		for _, bw := range out.BattleWrecks {
			for k := 0; k < 2; k++ {
				bp := bw.Pos.Add(vec.FromAngle(rng.Range(0, 2*math.Pi)).Scale(rng.Range(2.4, 4.4)))
				if canPlaceBush(bp, 2.6, false, true) {
					addBush(bp, rng.Range(1.25, 1.85))
				}
			}
		}

		// Bushes and riparian trees framing natural creek springheads (leaving downstream mouth clear).
		for _, sp := range tf.Springs {
			upAng := math.Atan2(sp.UphillDir.Y, sp.UphillDir.X)
			for k := 0; k < 7; k++ {
				ang := upAng + rng.Range(-2.15, 2.15)
				bp := sp.Pos.Add(vec.FromAngle(ang).Scale(sp.PoolRadius + rng.Range(2.4, 10.5)))
				if canPlaceBush(bp, 2.5, false, false) {
					addBush(bp, rng.Range(1.25, 2.05))
				}
			}
			spTrees := 0
			for tries := 0; tries < 18 && spTrees < 3; tries++ {
				ang := upAng + rng.Range(-1.85, 1.85)
				tp := sp.Pos.Add(vec.FromAngle(ang).Scale(sp.PoolRadius + rng.Range(5.5, 14.5)))
				if canPlaceTree(tp, 5.2, false) {
					addTree(tp, rng.Range(0.54, 0.72), rng.Range(8.2, 11.4))
					spTrees++
				}
			}
		}

		// Bushes framing hidden woodland enclave clearings & layered forest borders.
		for _, enc := range enclaves {
			for k := 0; k < 6; k++ {
				ang := rng.Range(0, 2*math.Pi)
				bp := enc.Center.Add(vec.FromAngle(ang).Scale(enc.ClearingR * rng.Range(0.55, 1.15)))
				if canPlaceBush(bp, 3.2, false, false) {
					addBush(bp, rng.Range(1.35, 2.05))
				}
			}
		}
		maxEdgeBushes := clampInt(int(math.Round(110.0*areaFactor)), 25, 240)
		edgePlaced := 0
		for _, ep := range forestEdgeSpots {
			if edgePlaced >= maxEdgeBushes {
				break
			}
			bp := ep.Add(vec.FromAngle(rng.Range(0, 2*math.Pi)).Scale(rng.Range(2.4, 5.2)))
			if canPlaceBush(bp, 4.2, false, false) {
				addBush(bp, rng.Range(1.35, 2.15))
				edgePlaced++
			}
		}

		// Bushes sprouting sporadically along highway & gravel road verges (outside active carriageway).
		for _, sp := range rn.Splines {
			stepIdx := 10
			if sp.Tier == 2 {
				stepIdx = 14 // keep gravel roads super crisp and legible
			}
			for i := 4; i+4 < len(sp.Points); i += stepIdx {
				if !rng.Chance(0.32 + 0.35*effTrees) {
					continue
				}
				tan := sp.Points[i+1].Sub(sp.Points[i-1]).Norm()
				perp := vec.V2(-tan.Y, tan.X)
				side := 1.0
				if rng.Chance(0.5) {
					side = -1.0
				}
				bp := sp.Points[i].Add(perp.Scale(side * rng.Range(6.8, 9.2)))
				if canPlaceBush(bp, 4.5, false, true) {
					addBush(bp, rng.Range(1.20, 1.75))
				}
			}
		}

		// Woodland understory & countryside meadow thickets (tactical infantry concealment).
		// Also line riparian creek bends, river eyots, and lake coves with lush waterside bushes!
		for _, ey := range tf.Eyots {
			for k := 0; k < 4; k++ {
				bp := ey.Center.Add(ey.Dir.Scale(rng.Range(-ey.Length*0.65, ey.Length*0.65)))
				if canPlaceBush(bp, 2.8, false, false) {
					addBush(bp, rng.Range(1.25, 1.90))
				}
			}
		}
		for _, cr := range zp.Skeleton.Creeks {
			for i := 4; i+4 < len(cr.Points); i += 4 {
				if !rng.Chance(0.36 + 0.30*effTrees) {
					continue
				}
				tan := cr.Points[i+1].Sub(cr.Points[i-1]).Norm()
				perp := vec.V2(-tan.Y, tan.X)
				side := 1.0
				if rng.Chance(0.5) {
					side = -1.0
				}
				bp := cr.Points[i].Add(perp.Scale(side * (cr.HalfWidth + rng.Range(2.4, 5.8))))
				if !nearFord(bp, 14.0) && canPlaceBush(bp, 3.6, false, false) {
					addBush(bp, rng.Range(1.30, 2.05))
				}
			}
		}
		for _, lk := range zp.Skeleton.Lakes {
			coveCount := 6 + int(math.Round(8.0*effTrees))
			for k := 0; k < coveCount; k++ {
				ang := rng.Range(0, 2*math.Pi)
				// Walk radially outward from lake center until just past dry shore.
				dir := vec.FromAngle(ang)
				r := math.Min(lk.RX, lk.RY) * 0.85
				for step := 0; step < 18; step++ {
					pt := lk.Center.Add(dir.Scale(r))
					if lakeNormalizedDist(pt, lk) >= 1.06 {
						cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
						if tf.Surfaces[cy*sw+cx] != SurfSand && canPlaceBush(pt, 4.2, false, false) {
							addBush(pt, rng.Range(1.35, 2.15))
						}
						break
					}
					r += 3.5
				}
			}
		}

		bushSeed := int64(rng.Uint64() & 0x7fffffff)
		bushFreq := 1.0 / vec.Lerp(42.0, 110.0, p.FeatureScale)
		areaScale := float64(W*H) / (1024.0 * 1024.0)
		maxFieldBushes := clampInt(int(math.Round((90.0+260.0*effTrees)*areaScale)), 25, 700)
		fieldPlaced := 0
		for tries := 0; tries < maxFieldBushes*8 && fieldPlaced < maxFieldBushes; tries++ {
			pt := vec.V2(rng.Range(16, float64(W-16)), rng.Range(16, float64(H-16)))
			cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
			s := tf.Surfaces[cy*sw+cx]
			if s == SurfWater || s == SurfRock || s == SurfSand || s == SurfRoad || s == SurfGravelRoad {
				continue
			}
			if s == SurfSwamp && FBM2D(pt.X*0.045, pt.Y*0.045, forestSeed+409, 2) < 0.04 {
				continue // keep dark standing swamp pools open
			}
			n := FBM2D(pt.X*bushFreq, pt.Y*bushFreq, bushSeed, 2)
			if n < vec.Lerp(0.32, -0.18, effTrees) {
				continue
			}
			if !canPlaceBush(pt, 5.2, false, false) {
				continue
			}
			addBush(pt, rng.Range(1.35, 2.15))
			fieldPlaced++
		}
	}

	return out
}

func stampArtilleryCrater(heights []float32, surfaces []uint8, W, H, sw, sh int, center vec.Vec2, rad, depth, waterLevel float64, baseSurf uint8) {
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

	// Decades-old battleground: grass has completely reclaimed old shell hollows (ZERO SurfScorched!),
	// leaving only weathered green earth and subtle broken rubble flecks on the rim.
	cx0 := clampInt(int(center.X-rad-2)/2, 0, sw-1)
	cx1 := clampInt(int(center.X+rad+2)/2, 0, sw-1)
	cy0 := clampInt(int(center.Y-rad-2)/2, 0, sh-1)
	cy1 := clampInt(int(center.Y+rad+2)/2, 0, sh-1)
	for cy := cy0; cy <= cy1; cy++ {
		wy := float64(cy*2) + 1.0
		for cx := cx0; cx <= cx1; cx++ {
			wx := float64(cx*2) + 1.0
			idx := cy*sw + cx
			if surfaces[idx] == SurfWater || surfaces[idx] == SurfRoad || surfaces[idx] == SurfGravelRoad {
				continue
			}
			d := math.Hypot(wx-center.X, wy-center.Y)
			if d <= rad*0.62 {
				surfaces[idx] = baseSurf
			} else if d <= rad*0.95 && ((cx*7+cy*13)&3) == 0 {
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
