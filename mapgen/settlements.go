package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

const (
	// minBuildingGap guarantees even XL units (radius 5.5u, diameter 11u + 2u raster slack)
	// can maneuver smoothly around every single building in a multi-building zone compound.
	minBuildingGap = 14.5
)

type compoundSite struct {
	ZoneID      int
	Center      vec.Vec2
	Angle       float64
	PlazaHalfW  float64
	PlazaHalfH  float64
	Buildings   []obb2D // all buildings/ruins/HQ/factory OBBs in this compound
	ApronCenter vec.Vec2
	ApronRadius float64
}

type settlementResult struct {
	HQs         []mapfmt.HQSpec
	Factories   []mapfmt.FactorySpec
	Sectors     []mapfmt.SectorSpec
	Obstacles   []mapfmt.ObstacleSpec
	Spots       map[string]vec.Vec2
	Compounds   []compoundSite
	NextObsID   int
	Protected   []obb2D // keep clear of battle wrecks & trees (aprons, flags, HQ pads)
}

// buildSettlements constructs unified multi-building (1..8) compounds around concrete plazas
// and crossroads in every zone, places HQs, Factories, Flags, and Artifact POI slots, and
// guarantees XL-safe maneuvering spacing (>= 14.5u) between all building footprints.
func buildSettlements(zp *zonePartition, gm graphMetrics, tf *terrainFields, rn *roadNetwork, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) *settlementResult {
	W, H := p.Width, p.Height
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	waterLevel := cfg.WaterLevel
	if waterLevel <= 0 {
		waterLevel = 2.0
	}

	res := &settlementResult{
		Spots:     make(map[string]vec.Vec2),
		NextObsID: 1,
	}

	var allBuildings []obb2D
	nextFactoryID := 1

	// Helper: check if an OBB is dry, flat, inside map & zone, clear of active road carriageways,
	// and maintains >= minBuildingGap to every already-placed building/HQ/factory.
	canPlaceBuilding := func(cand obb2D, z *zoneNode, requireInZone bool) bool {
		br := cand.BoundingRadius()
		if cand.Center.X-br < 16 || cand.Center.X+br > float64(W-16) ||
			cand.Center.Y-br < 16 || cand.Center.Y+br > float64(H-16) {
			return false
		}
		if requireInZone && !pointInPoly(cand.Center, z.Poly) {
			return false
		}
		for _, prev := range allBuildings {
			if obbEdgeGap(cand, prev) < minBuildingGap {
				return false
			}
		}
		// Keep clear of protected factory/HQ rollout aprons and flags.
		for _, prot := range res.Protected {
			if obbEdgeGap(cand, prot) < 3.0 {
				return false
			}
		}
		// Sample footprint + 6.5u safety skirt for water, cliff slope, and active road carriageway (RoadMask==2).
		checkR := br + 6.5
		cx0 := clampInt(int(cand.Center.X-checkR)/2, 0, sw-1)
		cx1 := clampInt(int(cand.Center.X+checkR)/2, 0, sw-1)
		cy0 := clampInt(int(cand.Center.Y-checkR)/2, 0, sh-1)
		cy1 := clampInt(int(cand.Center.Y+checkR)/2, 0, sh-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2) + 1.0
			for cx := cx0; cx <= cx1; cx++ {
				wx := float64(cx*2) + 1.0
				sd := cand.SignedDistPoint(vec.V2(wx, wy))
				if sd > 6.0 {
					continue
				}
				idx := cy*sw + cx
				if tf.Surfaces[idx] == SurfWater || tf.Surfaces[idx] == SurfLava {
					return false
				}
				if !requireInZone && sd <= 6.0 && rn.RoadMask[idx] > 0 {
					return false // outlying ruins stay completely off roads and road shoulders
				}
				if sd <= 4.5 && rn.RoadMask[idx] == 2 {
					return false // never obstruct active road lanes
				}
				if sd <= 2.0 && cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > cfg.GentleMaxSlope*1.15 {
					return false
				}
			}
		}
		return true
	}

	// Build one multi-building compound per zone.
	for zi := range zp.Zones {
		z := &zp.Zones[zi]
		hub := z.HubPos

		// Orient compound along the primary incoming road angle if one connects here, else zone angle.
		ang := z.CompoundAngle
		for _, sp := range rn.Splines {
			if sp.FromZ == zi || sp.ToZ == zi {
				var p0, p1 vec.Vec2
				if sp.FromZ == zi && len(sp.Points) >= 3 {
					p0, p1 = sp.Points[0], sp.Points[minInt(len(sp.Points)-1, 6)]
				} else if sp.ToZ == zi && len(sp.Points) >= 3 {
					p0, p1 = sp.Points[len(sp.Points)-1], sp.Points[maxInt(0, len(sp.Points)-7)]
				}
				if p0.Dist(p1) > 4.0 {
					d := p1.Sub(p0)
					ang = math.Atan2(d.Y, d.X)
					break
				}
			}
		}
		z.CompoundAngle = ang

		// Decide target total buildings in this zone scaled by CityAmount and zone space.
		// Zones naturally vary across empty countryside (0 buildings, no plaza), small 1-2 building
		// outposts, and full multi-building towns/industrial complexes (keeping max count ~8 at 0.50).
		zoneScale := vec.Clamp(math.Sqrt(z.Area)/220.0, 0.72, 1.25)
		maxTown := clampInt(int(math.Round(vec.Lerp(2.0, 14.0, p.CityAmount)*zoneScale)), 2, 14)
		var targetTotal int
		if z.HomePlayer >= 0 {
			// HQ + modest 0..2 support buildings at 0.50 (up to 5 at 1.0).
			extra := clampInt(int(math.Round(vec.Lerp(0.0, 5.0, p.CityAmount)*rng.Range(0.20, 0.90)*zoneScale)), 0, 5)
			targetTotal = 1 + extra
		} else if z.HasFactory {
			// Factory complex: ranges from compact 1-3 building depot to full multi-building industrial plant.
			if p.CityAmount < 0.08 {
				targetTotal = 1
			} else if rng.Chance(vec.Lerp(0.72, 0.18, p.CityAmount)) {
				targetTotal = 2 + rng.Intn(2) // factory + 1..2 nearby buildings
			} else {
				targetTotal = clampInt(int(math.Round(vec.Lerp(3.0, float64(maxTown), rng.Range(0.30, 1.0)))), 3, maxTown)
			}
		} else {
			// Non-factory neutral zones: mix of open rural countryside (0 buildings), 1-2 building outposts,
			// and occasional full abandoned towns up to maxTown.
			emptyProb := vec.Clamp(vec.Lerp(0.85, 0.06, p.CityAmount), 0.05, 0.92)
			outpostProb := vec.Clamp(vec.Lerp(0.12, 0.28, p.CityAmount), 0.10, 0.34)
			roll := rng.Float64()
			switch {
			case p.CityAmount < 0.05 || roll < emptyProb:
				targetTotal = 0 // open countryside zone — no city, no concrete plaza!
			case roll < emptyProb+outpostProb:
				targetTotal = 1 + rng.Intn(2) // small 1-2 building outpost/depot
			default:
				targetTotal = clampInt(int(math.Round(vec.Lerp(3.0, float64(maxTown), rng.Range(0.25, 1.0)))), 3, maxTown)
			}
		}

		// Flatten and pave compound yard only when this zone actually has buildings/HQ/factory.
		var plazaHW, plazaHH float64
		if targetTotal > 0 {
			hx := clampInt(int(hub.X), 0, W-1)
			hy := clampInt(int(hub.Y), 0, H-1)
			hubH := math.Max(waterLevel+1.4, float64(tf.Heights[hy*W+hx]))
			if targetTotal <= 2 {
				plazaHW = vec.Lerp(14.0, 20.0, float64(targetTotal-1))
				plazaHH = vec.Lerp(12.0, 18.0, float64(targetTotal-1))
			} else {
				citySpanFrac := vec.Clamp(float64(targetTotal-2)/10.0, 0, 1)
				plazaHW = vec.Lerp(22.0, 46.0, citySpanFrac)
				plazaHH = vec.Lerp(20.0, 40.0, citySpanFrac)
			}
			flatR := math.Hypot(plazaHW, plazaHH) + 10.0
			flattenCompoundYard(tf.Heights, W, H, hub, flatR, flatR+22.0, hubH, waterLevel)

			// Lone 1-2 building rural outposts sometimes sit directly on grass without a paved plaza.
			if targetTotal >= 3 || z.HomePlayer >= 0 || z.HasFactory || rng.Chance(0.55) {
				paintCompoundPlaza(tf.Surfaces, tf.Heights, rn.RoadMask, W, H, hub, plazaHW, plazaHH, ang, waterLevel, p.CityAmount, p.WreckAmount, p.Vegetation, rng)
			} else {
				plazaHW, plazaHH = 0, 0
			}
		}

		site := compoundSite{
			ZoneID:     zi,
			Center:     hub,
			Angle:      ang,
			PlazaHalfW: plazaHW,
			PlazaHalfH: plazaHH,
		}

		// 1. Place primary functional structure (HQ or Factory) with guaranteed wide rollout apron!
		placedInZone := 0
		mapCenter := vec.V2(float64(W)*0.5, float64(H)*0.5)
		dirCenter := mapCenter.Sub(hub)
		if dirCenter.LenSq() < 1e-4 {
			dirCenter = vec.V2(1, 0)
		} else {
			dirCenter = dirCenter.Norm()
		}

		if z.HomePlayer >= 0 {
			// Place HQ slightly back from hub center so its front rollout apron opens onto the plaza/road.
			hqPos := findStructurePad(hub, dirCenter.Scale(-1), 0, 18, z, tf, rn, allBuildings, res.Protected, W, H, cfg, rng)
			hqOBB := obb2D{Center: hqPos, HalfW: 8.5, HalfH: 8.5, Angle: ang}
			apronPos := hqPos.Add(dirCenter.Scale(14.0))
			apronOBB := obb2D{Center: apronPos, HalfW: 11.0, HalfH: 11.0, Angle: ang}

			allBuildings = append(allBuildings, hqOBB)
			site.Buildings = append(site.Buildings, hqOBB)
			site.ApronCenter = apronPos
			site.ApronRadius = 13.0
			res.Protected = append(res.Protected, hqOBB, apronOBB)

			res.HQs = append(res.HQs, mapfmt.HQSpec{
				Player:   z.HomePlayer,
				SectorID: zi,
				Pos:      hqPos,
			})
			placedInZone++
		} else if z.HasFactory {
			// Place Factory along the plaza rim with clear 22u rollout apron toward the plaza/road.
			facPos := findStructurePad(hub, dirCenter.Scale(-1), 8, 28, z, tf, rn, allBuildings, res.Protected, W, H, cfg, rng)
			facOBB := obb2D{Center: facPos, HalfW: 8.0, HalfH: 8.0, Angle: ang}
			apronDir := hub.Sub(facPos)
			if apronDir.LenSq() < 1.0 {
				apronDir = dirCenter
			} else {
				apronDir = apronDir.Norm()
			}
			apronPos := facPos.Add(apronDir.Scale(14.0))
			apronOBB := obb2D{Center: apronPos, HalfW: 11.0, HalfH: 11.0, Angle: ang}

			allBuildings = append(allBuildings, facOBB)
			site.Buildings = append(site.Buildings, facOBB)
			site.ApronCenter = apronPos
			site.ApronRadius = 13.0
			res.Protected = append(res.Protected, facOBB, apronOBB)
			z.FactoryPos = facPos

			res.Factories = append(res.Factories, mapfmt.FactorySpec{
				ID:       nextFactoryID,
				Kind:     z.FactoryKind,
				SectorID: zi,
				Pos:      facPos,
			})
			nextFactoryID++
			placedInZone++
		}

		// 2. Place varied non-residential industrial/commercial/office structures on a structured urban
		// grid centered on the zone hub (pitch 30.5u guarantees >= 14.5u XL-safe avenues between every
		// adjacent building pair, including long warehouses and L/cross complexes).
		// Each archetype (Variant 0..8) exists in 3 matched stages:
		//   "building" (intact abandoned) -> "ruin" (half-collapsed) -> "foundation" (slab/fundament).
		// Higher WreckAmount progressively shifts buildings into ruins and bare foundations.
		type bFootprint struct {
			variant int
			hw, hh  float64
			bHeight float64
			rHeight float64
			fHeight float64
		}
		footprints := []bFootprint{
			{0, 6.2, 4.6, 9.4, 6.8, 1.15},  // 0: Precast Concrete Office Block
			{1, 7.3, 4.9, 8.6, 6.2, 1.10},  // 1: Wide-Span Industrial Hangar
			{2, 6.9, 5.0, 9.0, 6.5, 1.15},  // 2: Sawtooth Factory Plant
			{3, 5.4, 4.7, 13.6, 9.0, 1.20}, // 3: Tall Commercial / Research Office Slab
			{4, 6.5, 4.8, 9.6, 6.6, 1.05},  // 4: Construction Yard / Concrete Gantry Frame
			{5, 2.6, 2.2, 3.6, 2.6, 0.75},  // 5: Tiny Checkpoint / Guard Booth / Utility Kiosk
			{6, 9.8, 3.8, 7.4, 5.4, 1.05},  // 6: Long Logistics Warehouse / Freight Hall
			{7, 7.0, 6.6, 9.6, 6.8, 1.15},  // 7: L-Shaped Industrial Wing / Admin Complex
			{8, 7.2, 7.2, 10.4, 7.2, 1.15}, // 8: Cross-Shaped (+) Research / Command Facility
		}

		cAng, sAng := math.Cos(ang), math.Sin(ang)
		ux, uy := cAng, sAng
		vx, vy := -sAng, cAng

		// Collect all incoming road leg directions at this zone hub so buildings line up
		// cleanly along real street frontages instead of fighting diagonal roads on a single grid.
		var roadDirs []vec.Vec2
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
			if dir.LenSq() > 4.0 {
				roadDirs = append(roadDirs, dir.Norm())
			}
		}

		// Build ordered street-frontage + central courtyard parcel slots:
		//   role 0 = road-entry gatehouse/frontage, role 1 = street frontage, role 2 = courtyard wing.
		const pitch = 30.5
		type parcelSlot struct {
			pos     vec.Vec2
			faceAng float64
			role    int
			prio    float64
		}
		var slots []parcelSlot
		// A) Street-frontage parcels flanking both sides of each incoming road leg.
		for ri, rd := range roadDirs {
			rAng := math.Atan2(rd.Y, rd.X)
			rPerp := vec.V2(-rd.Y, rd.X)
			for _, side := range [2]float64{-1, 1} {
				// First frontage block right outside the junction apron (22..26u along road, 18.5u off centerline).
				p1 := hub.Add(rd.Scale(23.5 + rng.Range(-1.5, 1.5))).Add(rPerp.Scale(side * (18.5 + rng.Range(-1.0, 1.5))))
				role := 1
				if ri == 0 && side > 0 && (z.HasFactory || z.HomePlayer >= 0) {
					role = 0 // gatehouse / checkpoint booth at main compound entrance
				}
				slots = append(slots, parcelSlot{
					pos:     p1,
					faceAng: rAng,
					role:    role,
					prio:    18.0 + rng.Range(-4.0, 4.0),
				})
				// Second frontage block further along the street for multi-building towns.
				if targetTotal >= 5 {
					p2 := hub.Add(rd.Scale(49.0 + rng.Range(-2.0, 2.0))).Add(rPerp.Scale(side * (19.0 + rng.Range(-1.0, 1.5))))
					slots = append(slots, parcelSlot{
						pos:     p2,
						faceAng: rAng,
						role:    1,
						prio:    44.0 + rng.Range(-5.0, 5.0),
					})
				}
			}
		}
		// B) Structured courtyard grid slots around the central plaza with consistent inward-facing axes.
		maxRing := 2
		if targetTotal >= 8 {
			maxRing = 3
		}
		for gy := -maxRing; gy <= maxRing; gy++ {
			for gx := -maxRing; gx <= maxRing; gx++ {
				lx := (float64(gx) + 0.5) * pitch
				ly := (float64(gy) + 0.5) * pitch
				d := math.Hypot(lx, ly)
				if d > float64(maxRing)*pitch*1.12 {
					continue
				}
				// Orient courtyard flanks cleanly facing the central plaza rather than random 90-deg flips.
				cFace := ang
				if math.Abs(lx) > math.Abs(ly) {
					cFace = ang + math.Pi*0.5
				}
				slots = append(slots, parcelSlot{
					pos:     vec.V2(hub.X+ux*lx+vx*ly, hub.Y+uy*lx+vy*ly),
					faceAng: cFace,
					role:    2,
					prio:    d + 6.0 + rng.Range(-6.0, 6.0),
				})
			}
		}
		sort.Slice(slots, func(i, j int) bool { return slots[i].prio < slots[j].prio })

		// WreckAmount governs structural degradation across the 3 stages:
		//   0.00 -> 100% building, 0% ruin, 0% foundation
		//   0.50 -> ~40% building, ~40% ruin, ~20% foundation
		//   1.00 ->  ~8% building, ~52% ruin, ~40% foundation
		damagedProb := vec.Clamp(p.WreckAmount*1.20, 0.0, 0.92)
		foundationShare := vec.Lerp(0.22, 0.44, p.WreckAmount)

		for _, sl := range slots {
			if placedInZone >= targetTotal {
				break
			}
			// Match architectural archetypes sensibly to slot roles:
			//   - Role 0 (compound entrance): compact guard booth / office kiosk
			//   - Role 1 (street frontage): warehouses, office slabs, hangars, sawtooth plants parallel to road
			//   - Role 2 (courtyard corners): hangars, L-wings, cross facilities, construction yards
			var fp bFootprint
			switch sl.role {
			case 0:
				fp = footprints[5] // Checkpoint / Guard Booth right beside compound road entry
			case 1:
				if z.HasFactory || z.HomePlayer >= 0 {
					pool := [8]int{6, 6, 1, 2, 0, 4, 1, 6}
					fp = footprints[pool[rng.Intn(len(pool))]]
				} else {
					pool := [8]int{0, 3, 6, 1, 2, 0, 3, 5}
					fp = footprints[pool[rng.Intn(len(pool))]]
				}
			default:
				if z.HasFactory || z.HomePlayer >= 0 {
					indPool := [10]int{1, 2, 4, 6, 7, 7, 8, 1, 2, 4}
					fp = footprints[indPool[rng.Intn(len(indPool))]]
				} else {
					fp = footprints[rng.Intn(len(footprints))]
				}
			}

			obsType := "building"
			bHeight := fp.bHeight
			if p.WreckAmount > 0.02 && rng.Chance(damagedProb) {
				if rng.Chance(foundationShare) {
					obsType = "foundation"
					bHeight = fp.fHeight
				} else {
					obsType = "ruin"
					bHeight = fp.rHeight
				}
			}

			// Keep crisp block alignment with only minimal ruin settling jitter.
			pos := sl.pos.Add(vec.V2(rng.Range(-1.2, 1.2), rng.Range(-1.2, 1.2)))
			bAng := sl.faceAng
			if obsType == "ruin" && rng.Chance(0.14) {
				bAng += rng.Range(-0.06, 0.06)
			}

			hw := fp.hw * rng.Range(0.94, 1.05)
			hh := fp.hh * rng.Range(0.94, 1.05)
			cand := obb2D{Center: pos, HalfW: hw, HalfH: hh, Angle: bAng}
			if !canPlaceBuilding(cand, z, true) {
				continue
			}

			paintBuildingFootprint(tf.Surfaces, tf.Heights, rn.RoadMask, sw, sh, W, cand, obsType, waterLevel, rng)
			if plazaHW > 0 {
				paintBuildingServiceApron(tf.Surfaces, tf.Heights, rn.RoadMask, sw, sh, W, pos, hub, waterLevel)
			}

			allBuildings = append(allBuildings, cand)
			site.Buildings = append(site.Buildings, cand)
			res.Obstacles = append(res.Obstacles, mapfmt.ObstacleSpec{
				ID:       res.NextObsID,
				Type:     obsType,
				Variant:  fp.variant,
				Pos:      pos,
				Rotation: bAng,
				Scale:    math.Max(hw, hh),
				Height:   bHeight * rng.Range(0.92, 1.10),
				Polygon:  cand.Poly(),
			})
			res.NextObsID++
			placedInZone++
		}

		// 3. Place sector Flag for all non-HQ zones BEFORE perimeter walls/fences so walls never crowd the flag.
		hasFlag := z.HomePlayer < 0
		if hasFlag {
			flagPos := pickSectorFlagPos(site, z, tf, rn, allBuildings, res.Protected, W, H, cfg, rng)
			z.FlagPos = flagPos
			res.Protected = append(res.Protected, obb2D{Center: flagPos, HalfW: 9.0, HalfH: 9.0, Angle: 0})
			// Ensure a dry flat capture pad under the flag.
			fx := clampInt(int(flagPos.X), 0, W-1)
			fy := clampInt(int(flagPos.Y), 0, H-1)
			fh := math.Max(waterLevel+1.2, float64(tf.Heights[fy*W+fx]))
			flattenPadSmooth(tf.Heights, W, H, flagPos, 7.0, 15.0, fh)
			paintFlagSpur(tf.Surfaces, tf.Heights, sw, sh, W, flagPos, hub, waterLevel)
		} else {
			z.FlagPos = z.HubPos
		}

		// 4. Place subtle broken perimeter fence / wall segments and signature industrial props
		// (explosive fuel tanks, shipping containers, rusted cargo trucks, radio masts) along yard edges.
		if p.CityAmount >= 0.20 && len(site.Buildings) >= 2 {
			placeCompoundWallsAndFences(site, z, tf, rn, allBuildings, res, W, H, cfg, p.CityAmount, rng)
		}
		if len(site.Buildings) >= 1 && (z.HasFactory || z.HomePlayer >= 0 || len(site.Buildings) >= 3) {
			placeCompoundLandmarks(site, z, tf, rn, allBuildings, res, W, H, cfg, rng)
		}

		z.BuildingCount = placedInZone
		res.Compounds = append(res.Compounds, site)

		income := cfg.SectorIncome
		if z.HomePlayer >= 0 {
			income = cfg.HomeSectorIncome
		}
		res.Sectors = append(res.Sectors, mapfmt.SectorSpec{
			ID:          zi,
			Name:        z.Name,
			HomePlayer:  z.HomePlayer,
			HasFlag:     hasFlag,
			FlagPos:     z.FlagPos,
			CenterPos:   z.Center,
			HasFactory:  z.HasFactory,
			FactoryKind: z.FactoryKind,
			FactoryPos:  z.FactoryPos,
			Income:      income,
		})
	}

	// 5. Place extensible Artifact POI slots (Meta.Spots["artifact_0"], ...) in ruined plazas/courtyards.
	for i, zid := range gm.ArtifactZones {
		if zid < 0 || zid >= len(res.Compounds) {
			continue
		}
		site := res.Compounds[zid]
		z := &zp.Zones[zid]
		pt := pickClearSpotNear(site.Center, 10, 42, z, tf, rn, allBuildings, res.Protected, W, H, cfg, rng)
		res.Spots[fmt.Sprintf("artifact_%d", i)] = pt
		res.Protected = append(res.Protected, obb2D{Center: pt, HalfW: 5.5, HalfH: 5.5, Angle: 0})
	}

	// Canonicalize HQ slice order by Player index (0 = Blue, 1 = Red) regardless of zone indices.
	sort.Slice(res.HQs, func(i, j int) bool {
		return res.HQs[i].Player < res.HQs[j].Player
	})

	return res
}

func flattenCompoundYard(heights []float32, W, H int, center vec.Vec2, innerR, outerR, targetH, waterLevel float64) {
	x0 := clampInt(int(math.Floor(center.X-outerR)), 0, W-1)
	x1 := clampInt(int(math.Ceil(center.X+outerR)), 0, W-1)
	y0 := clampInt(int(math.Floor(center.Y-outerR)), 0, H-1)
	y1 := clampInt(int(math.Ceil(center.Y+outerR)), 0, H-1)
	for y := y0; y <= y1; y++ {
		dy := float64(y) - center.Y
		rowOff := y * W
		for x := x0; x <= x1; x++ {
			dx := float64(x) - center.X
			d := math.Hypot(dx, dy)
			if d >= outerR {
				continue
			}
			cur := float64(heights[rowOff+x])
			// Smoothly taper flattening to 0 near natural waterlines so towns never lift submerged
			// lake/river beds or create abrupt shoreline cliff steps!
			dryWeight := vec.Smoothstep(waterLevel+0.05, waterLevel+1.8, cur)
			if dryWeight <= 0 {
				continue
			}
			w := (1.0 - vec.Smoothstep(innerR, outerR, d)) * dryWeight
			heights[rowOff+x] = float32(vec.Lerp(cur, targetH, w))
		}
	}
}

// paintCompoundPlaza paints a weathered concrete plaza, asphalt industrial/parking yard,
// or mixed concrete+asphalt compound yard, broken up by aggressive reclaiming grass seams.
func paintCompoundPlaza(surfaces []uint8, heights []float32, roadMask []uint8, W, H int, center vec.Vec2, hw, hh, ang, waterLevel, cityAmt, wreckAmt, treeAmt float64, rng *splitMixRNG) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	padR := math.Hypot(hw, hh) + 8.0
	cx0 := clampInt(int(center.X-padR)/2, 0, sw-1)
	cx1 := clampInt(int(center.X+padR)/2, 0, sw-1)
	cy0 := clampInt(int(center.Y-padR)/2, 0, sh-1)
	cy1 := clampInt(int(center.Y+padR)/2, 0, sh-1)
	c, s := math.Cos(-ang), math.Sin(-ang)
	nSeed := int64(rng.Uint64() & 0x7fffffff)

	// Pick plaza surfacing style: 0 = concrete (~45%), 1 = asphalt (~35%), 2 = mixed asphalt apron + concrete core (~20%).
	rStyle := rng.Float64()
	plazaStyle := 0
	if rStyle >= 0.45 && rStyle < 0.80 {
		plazaStyle = 1
	} else if rStyle >= 0.80 {
		plazaStyle = 2
	}

	rubbleThresh := vec.Lerp(0.88, 0.14, wreckAmt)
	// Aggressive grass/moss reclamation creeping across cracked slabs after decades of abandonment.
	grassThresh := vec.Lerp(0.42, 0.08, vec.Clamp(0.35+0.65*treeAmt, 0, 1))

	for cy := cy0; cy <= cy1; cy++ {
		wy := float64(cy*2) + 1.0
		for cx := cx0; cx <= cx1; cx++ {
			wx := float64(cx*2) + 1.0
			idx := cy*sw + cx
			if surfaces[idx] == SurfWater || roadMask[idx] == 2 {
				continue
			}
			if float64(heights[clampInt(int(wy), 0, H-1)*W+clampInt(int(wx), 0, W-1)]) < waterLevel+0.25 {
				continue
			}
			rx := wx - center.X
			ry := wy - center.Y
			lx := rx*c - ry*s
			ly := rx*s + ry*c
			edge := math.Max(math.Abs(lx)/math.Max(1, hw), math.Abs(ly)/math.Max(1, hh))
			noise := 0.18 * FBM2D(wx*0.08, wy*0.08, nSeed, 2)
			if edge+noise < 0.88 {
				// Decades-old grass & moss bursting through cracks (stronger toward plaza outer rim).
				grassNoise := FBM2D(wx*0.11+31.7, wy*0.11-19.3, nSeed+173, 2) + (edge-0.45)*0.45
				if grassNoise > grassThresh {
					surfaces[idx] = SurfGround
					continue
				}
				if wreckAmt > 0.08 && FBM2D(wx*0.14+17, wy*0.14-9, nSeed+53, 2) > rubbleThresh {
					surfaces[idx] = SurfRubble
					continue
				}
				switch plazaStyle {
				case 1:
					surfaces[idx] = SurfRoad // dark weathered asphalt yard
				case 2:
					if edge < 0.54 {
						surfaces[idx] = SurfConcrete
					} else {
						surfaces[idx] = SurfRoad
					}
				default:
					surfaces[idx] = SurfConcrete
				}
			} else if edge+noise < 1.04 && cityAmt >= 0.25 && roadMask[idx] == 0 {
				if FBM2D(wx*0.12, wy*0.12, nSeed+101, 2) > 0.22 {
					surfaces[idx] = SurfRubble
				}
			}
		}
	}
}

func paintBuildingFootprint(surfaces []uint8, heights []float32, roadMask []uint8, sw, sh, W int, b obb2D, obsType string, waterLevel float64, rng *splitMixRNG) {
	r := b.BoundingRadius() + 5.0
	cx0 := clampInt(int(b.Center.X-r)/2, 0, sw-1)
	cx1 := clampInt(int(b.Center.X+r)/2, 0, sw-1)
	cy0 := clampInt(int(b.Center.Y-r)/2, 0, sh-1)
	cy1 := clampInt(int(b.Center.Y+r)/2, 0, sh-1)
	H := len(heights) / W
	nSeed := int64(rng.Uint64() & 0x7fffffff)
	for cy := cy0; cy <= cy1; cy++ {
		wy := float64(cy*2) + 1.0
		for cx := cx0; cx <= cx1; cx++ {
			wx := float64(cx*2) + 1.0
			idx := cy*sw + cx
			if surfaces[idx] == SurfWater || surfaces[idx] == SurfRoad || roadMask[idx] == 2 {
				continue
			}
			if float64(heights[clampInt(int(wy), 0, H-1)*W+clampInt(int(wx), 0, W-1)]) < waterLevel+0.25 {
				continue
			}
			sd := b.SignedDistPoint(vec.V2(wx, wy))
			if sd <= 1.2 {
				switch obsType {
				case "ruin":
					surfaces[idx] = SurfRubble
				case "foundation":
					if FBM2D(wx*0.18, wy*0.18, nSeed, 2) > 0.15 {
						surfaces[idx] = SurfGround
					} else {
						surfaces[idx] = SurfConcrete
					}
				default:
					surfaces[idx] = SurfConcrete
				}
			} else if sd <= 3.6 {
				if obsType == "ruin" {
					if FBM2D(wx*0.16, wy*0.16, nSeed+17, 2) > 0.25 {
						surfaces[idx] = SurfGround
					} else {
						surfaces[idx] = SurfRubble
					}
				} else if obsType == "building" && (surfaces[idx] == SurfGround || surfaces[idx] == SurfSand) {
					surfaces[idx] = SurfConcrete
				}
			}
		}
	}
}

func findStructurePad(hub, prefDir vec.Vec2, minR, maxR float64, z *zoneNode, tf *terrainFields, rn *roadNetwork, existing, protected []obb2D, W, H int, cfg RefineConfig, rng *splitMixRNG) vec.Vec2 {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	best := hub
	bestScore := -1e18
	for tries := 0; tries < 36; tries++ {
		var pt vec.Vec2
		if tries == 0 && minR == 0 {
			pt = hub
		} else {
			r := rng.Range(minR, maxR)
			ang := math.Atan2(prefDir.Y, prefDir.X) + rng.Range(-1.1, 1.1)
			pt = hub.Add(vec.FromAngle(ang).Scale(r))
		}
		if pt.X < 28 || pt.X > float64(W-28) || pt.Y < 28 || pt.Y > float64(H-28) {
			continue
		}
		if !pointInPoly(pt, z.Poly) {
			continue
		}
		cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
		if tf.Surfaces[cy*sw+cx] == SurfWater {
			continue
		}
		// Check 10u pad for dry flat terrain & no active road obstruction.
		bad := false
		for dy := -5; dy <= 5 && !bad; dy++ {
			for dx := -5; dx <= 5; dx++ {
				nx, ny := clampInt(cx+dx, 0, sw-1), clampInt(cy+dy, 0, sh-1)
				if tf.Surfaces[ny*sw+nx] == SurfWater || cellMaxSlope(tf.Heights, W, H, nx*2, ny*2) > cfg.GentleMaxSlope*1.15 {
					bad = true
					break
				}
			}
		}
		if bad {
			continue
		}
		cand := obb2D{Center: pt, HalfW: 8.5, HalfH: 8.5, Angle: 0}
		ok := true
		for _, prev := range existing {
			if obbEdgeGap(cand, prev) < minBuildingGap {
				ok = false
				break
			}
		}
		for _, pr := range protected {
			if obbEdgeGap(cand, pr) < 4.0 {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		score := -pt.Dist(hub) * 0.5
		if rn.RoadMask[cy*sw+cx] == 2 {
			score -= 80.0 // prefer sitting right alongside the road rather than squarely in the lane
		} else if rn.RoadMask[cy*sw+cx] == 1 {
			score += 18.0 // right beside the road is ideal!
		}
		if score > bestScore {
			bestScore = score
			best = pt
		}
	}
	return best
}

func placeCompoundWallsAndFences(site compoundSite, z *zoneNode, tf *terrainFields, rn *roadNetwork, allBuildings []obb2D, res *settlementResult, W, H int, cfg RefineConfig, cityAmt float64, rng *splitMixRNG) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	maxWalls := clampInt(int(math.Round(1.0+cityAmt*3.0)), 1, 4)
	placed := 0
	for tries := 0; tries < maxWalls*8 && placed < maxWalls; tries++ {
		anchor := site.Buildings[rng.Intn(len(site.Buildings))]
		// Place a destructible wall or fence segment roughly parallel to the compound rim.
		ang := site.Angle
		if rng.Chance(0.5) {
			ang += math.Pi * 0.5
		}
		offsetDir := vec.FromAngle(rng.Range(0, 2*math.Pi))
		pos := anchor.Center.Add(offsetDir.Scale(anchor.BoundingRadius() + rng.Range(15.5, 22.0)))
		obsType := "fence"
		hw, hh, h := 4.4, 0.7, 1.3
		if rng.Chance(0.42) {
			obsType = "wall"
			hw, hh, h = 4.6, 1.1, 4.4
		}
		cand := obb2D{Center: pos, HalfW: hw, HalfH: hh, Angle: ang}
		if pos.X < 18 || pos.X > float64(W-18) || pos.Y < 18 || pos.Y > float64(H-18) {
			continue
		}
		if !pointInPoly(pos, z.Poly) {
			continue
		}
		ok := true
		for _, b := range allBuildings {
			if obbEdgeGap(cand, b) < 13.5 {
				ok = false
				break
			}
		}
		for _, pr := range res.Protected {
			if obbEdgeGap(cand, pr) < 6.0 {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		cx, cy := clampInt(int(pos.X)/2, 0, sw-1), clampInt(int(pos.Y)/2, 0, sh-1)
		if tf.Surfaces[cy*sw+cx] == SurfWater || rn.RoadMask[cy*sw+cx] > 0 || cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > cfg.GentleMaxSlope {
			continue
		}
		res.Obstacles = append(res.Obstacles, mapfmt.ObstacleSpec{
			ID:       res.NextObsID,
			Type:     obsType,
			Pos:      pos,
			Rotation: ang,
			Scale:    hw,
			Height:   h,
			Polygon:  cand.Poly(),
		})
		res.NextObsID++
		placed++
	}
}

// placeCompoundLandmarks adds destructible industrial storytelling landmarks (explosive fuel silos,
// shipping containers, rusted flatbed cargo trucks, and radio/radar masts) neatly around yards
// while keeping >= 13.5u XL maneuvering aisles clear of buildings, flags, aprons, and roads.
func placeCompoundLandmarks(site compoundSite, z *zoneNode, tf *terrainFields, rn *roadNetwork, allBuildings []obb2D, res *settlementResult, W, H int, cfg RefineConfig, rng *splitMixRNG) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize

	trySpot := func(hw, hh float64) (vec.Vec2, float64, bool) {
		for tries := 0; tries < 22; tries++ {
			anchor := site.Buildings[rng.Intn(len(site.Buildings))]
			ang := site.Angle
			if rng.Chance(0.5) {
				ang += math.Pi * 0.5
			}
			dir := vec.FromAngle(rng.Range(0, 2*math.Pi))
			pos := anchor.Center.Add(dir.Scale(anchor.BoundingRadius() + rng.Range(14.0, 22.0)))
			if pos.X < 20 || pos.X > float64(W-20) || pos.Y < 20 || pos.Y > float64(H-20) {
				continue
			}
			if !pointInPoly(pos, z.Poly) {
				continue
			}
			cand := obb2D{Center: pos, HalfW: hw, HalfH: hh, Angle: ang}
			ok := true
			for _, b := range allBuildings {
				if obbEdgeGap(cand, b) < 13.5 {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			for _, pr := range res.Protected {
				if obbEdgeGap(cand, pr) < 7.0 {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			for _, prev := range res.Obstacles {
				if pos.Dist(prev.Pos) < prev.Scale+math.Max(hw, hh)+4.5 {
					ok = false
					break
				}
			}
			if !ok {
				continue
			}
			cx, cy := clampInt(int(pos.X)/2, 0, sw-1), clampInt(int(pos.Y)/2, 0, sh-1)
			if tf.Surfaces[cy*sw+cx] == SurfWater || rn.RoadMask[cy*sw+cx] > 0 || cellMaxSlope(tf.Heights, W, H, cx*2, cy*2) > cfg.GentleMaxSlope {
				continue
			}
			return pos, ang, true
		}
		return vec.Vec2{}, 0, false
	}

	// 1. Explosive fuel silos in factory & industrial complexes (1-2 tanks, great chain-reaction hazard!).
	if z.HasFactory || (len(site.Buildings) >= 4 && rng.Chance(0.55)) {
		cnt := 1
		if z.HasFactory && rng.Chance(0.55) {
			cnt = 2
		}
		for i := 0; i < cnt; i++ {
			if pos, ang, ok := trySpot(2.6, 2.6); ok {
				r := rng.Range(2.3, 2.8)
				res.Obstacles = append(res.Obstacles, mapfmt.ObstacleSpec{
					ID:       res.NextObsID,
					Type:     "fuel_tank",
					Variant:  rng.Intn(2),
					Pos:      pos,
					Rotation: ang,
					Scale:    r,
					Height:   rng.Range(5.2, 6.4),
					Polygon:  makeRectPoly(pos, r, r, ang),
				})
				res.NextObsID++
			}
		}
	}

	// 2. Signature vertical radio / radar communications mast on select towns & HQ hubs.
	if (z.HomePlayer >= 0 && rng.Chance(0.65)) || (len(site.Buildings) >= 3 && rng.Chance(0.40)) {
		if pos, ang, ok := trySpot(2.0, 2.0); ok {
			r := 1.85
			res.Obstacles = append(res.Obstacles, mapfmt.ObstacleSpec{
				ID:       res.NextObsID,
				Type:     "radio_mast",
				Variant:  rng.Intn(2),
				Pos:      pos,
				Rotation: ang,
				Scale:    r,
				Height:   rng.Range(13.0, 16.0),
				Polygon:  makeRectPoly(pos, r, r, ang),
			})
			res.NextObsID++
		}
	}

	// 3. Industrial yard cargo micro-props (shipping containers & rusted flatbed cargo trucks).
	numProps := 1
	if z.HasFactory || len(site.Buildings) >= 4 {
		numProps = 1 + rng.Intn(2)
	}
	for i := 0; i < numProps; i++ {
		variant := rng.Intn(3) // 0=container, 1=stacked containers, 2=rusted cargo truck
		hw, hh, h := 3.2, 1.5, 2.5
		if variant == 1 {
			h = 4.4
		} else if variant == 2 {
			hw, hh, h = 3.4, 1.6, 2.7
		}
		if pos, ang, ok := trySpot(hw, hh); ok {
			cand := obb2D{Center: pos, HalfW: hw, HalfH: hh, Angle: ang}
			res.Obstacles = append(res.Obstacles, mapfmt.ObstacleSpec{
				ID:       res.NextObsID,
				Type:     "cargo_prop",
				Variant:  variant,
				Pos:      pos,
				Rotation: ang,
				Scale:    math.Max(hw, hh),
				Height:   h,
				Polygon:  cand.Poly(),
			})
			res.NextObsID++
		}
	}
}

func pickSectorFlagPos(site compoundSite, z *zoneNode, tf *terrainFields, rn *roadNetwork, allBuildings, protected []obb2D, W, H int, cfg RefineConfig, rng *splitMixRNG) vec.Vec2 {
	// Usually near the buildings/plaza (10..30u), occasionally at an adjacent tactical spot (28..52u)
	// matching "Flag is located near those buildings, but not necessary."
	minR, maxR := 8.0, 30.0
	if !z.HasFactory && rng.Chance(0.28) {
		minR, maxR = 26.0, 52.0
	}
	return pickClearSpotNear(site.Center, minR, maxR, z, tf, rn, allBuildings, protected, W, H, cfg, rng)
}

func pickClearSpotNear(center vec.Vec2, minR, maxR float64, z *zoneNode, tf *terrainFields, rn *roadNetwork, allBuildings, protected []obb2D, W, H int, cfg RefineConfig, rng *splitMixRNG) vec.Vec2 {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	best := center
	bestScore := -1e18

	for tries := 0; tries < 64; tries++ {
		var pt vec.Vec2
		if tries == 0 && minR <= 10 {
			pt = center
		} else {
			r := rng.Range(minR, maxR)
			theta := rng.Range(0, 2*math.Pi)
			pt = center.Add(vec.FromAngle(theta).Scale(r))
		}
		if pt.X < 24 || pt.X > float64(W-24) || pt.Y < 24 || pt.Y > float64(H-24) {
			continue
		}
		if !pointInPoly(pt, z.Poly) {
			continue
		}
		cx, cy := clampInt(int(pt.X)/2, 0, sw-1), clampInt(int(pt.Y)/2, 0, sh-1)
		if tf.Surfaces[cy*sw+cx] == SurfWater {
			continue
		}
		// Require clean flat dry 8u radius around the flag/spot.
		bad := false
		for dy := -4; dy <= 4 && !bad; dy++ {
			for dx := -4; dx <= 4; dx++ {
				nx, ny := clampInt(cx+dx, 0, sw-1), clampInt(cy+dy, 0, sh-1)
				if tf.Surfaces[ny*sw+nx] == SurfWater || cellMaxSlope(tf.Heights, W, H, nx*2, ny*2) > cfg.GentleMaxSlope*1.2 {
					bad = true
					break
				}
			}
		}
		if bad {
			continue
		}
		cand := obb2D{Center: pt, HalfW: 6.5, HalfH: 6.5, Angle: 0}
		ok := true
		for _, b := range allBuildings {
			if obbEdgeGap(cand, b) < 5.0 {
				ok = false
				break
			}
		}
		for _, pr := range protected {
			if obbEdgeGap(cand, pr) < 4.0 {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		score := -math.Abs(pt.Dist(center)-0.5*(minR+maxR)) * 0.5
		if tf.Surfaces[cy*sw+cx] == SurfConcrete || tf.Surfaces[cy*sw+cx] == SurfRoad {
			score += 18.0
		}
		// Keep flags cleanly off active paved road lanes, away from waterlines, and well clear of river crossings!
		if rn != nil {
			if rn.RoadMask[cy*sw+cx] == 2 {
				score -= 140.0
			} else if rn.RoadMask[cy*sw+cx] == 1 {
				score -= 25.0
			}
			for _, br := range rn.Crossings {
				need := br.Length*0.5 + 34.0
				if d := pt.Dist(br.Pos); d < need {
					score -= (need - d) * 8.0
				}
			}
		}
		if wd := float64(tf.WaterDist[cy*sw+cx]); wd < 24.0 {
			score -= (24.0 - wd) * 6.0
		}
		if score > bestScore {
			bestScore = score
			best = pt
		}
	}
	return best
}

func paintFlagSpur(surfaces []uint8, heights []float32, sw, sh, W int, flagPos, hub vec.Vec2, waterLevel float64) {
	d := flagPos.Dist(hub)
	if d < 8.0 || d > 75.0 {
		return
	}
	H := len(heights) / W
	steps := int(math.Ceil(d / 2.0))
	for i := 0; i <= steps; i++ {
		pt := flagPos.Lerp(hub, float64(i)/float64(steps))
		cx := clampInt(int(pt.X)/2, 0, sw-1)
		cy := clampInt(int(pt.Y)/2, 0, sh-1)
		for oy := -1; oy <= 1; oy++ {
			for ox := -1; ox <= 1; ox++ {
				nx, ny := clampInt(cx+ox, 0, sw-1), clampInt(cy+oy, 0, sh-1)
				idx := ny*sw + nx
				if surfaces[idx] == SurfWater || surfaces[idx] == SurfRoad || surfaces[idx] == SurfConcrete {
					continue
				}
				if float64(heights[clampInt(ny*2+1, 0, H-1)*W+clampInt(nx*2+1, 0, W-1)]) >= waterLevel+0.2 {
					surfaces[idx] = SurfGravelRoad
				}
			}
		}
	}
}

// paintBuildingServiceApron connects each placed compound structure back toward the central
// plaza/road shoulder with a tidy paved concrete service lane so buildings never float isolated on grass.
func paintBuildingServiceApron(surfaces []uint8, heights []float32, roadMask []uint8, sw, sh, W int, bPos, hub vec.Vec2, waterLevel float64) {
	d := bPos.Dist(hub)
	if d < 10.0 || d > 68.0 {
		return
	}
	H := len(heights) / W
	steps := int(math.Ceil(d / 2.0))
	for i := 0; i <= steps; i++ {
		pt := bPos.Lerp(hub, float64(i)/float64(steps))
		cx := clampInt(int(pt.X)/2, 0, sw-1)
		cy := clampInt(int(pt.Y)/2, 0, sh-1)
		idxCenter := cy*sw + cx
		// Stop cleanly once the service lane meets the main road carriageway or paved plaza.
		if i > 2 && (roadMask[idxCenter] == 2 || surfaces[idxCenter] == SurfRoad || surfaces[idxCenter] == SurfConcrete) {
			break
		}
		for oy := -1; oy <= 1; oy++ {
			for ox := -1; ox <= 1; ox++ {
				nx, ny := clampInt(cx+ox, 0, sw-1), clampInt(cy+oy, 0, sh-1)
				idx := ny*sw + nx
				if surfaces[idx] == SurfWater || surfaces[idx] == SurfLava || surfaces[idx] == SurfRoad || roadMask[idx] == 2 {
					continue
				}
				if float64(heights[clampInt(ny*2+1, 0, H-1)*W+clampInt(nx*2+1, 0, W-1)]) >= waterLevel+0.25 {
					surfaces[idx] = SurfConcrete
				}
			}
		}
	}
}
