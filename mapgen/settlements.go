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

		// Decide target total buildings in this zone's urban compound scaled by CityAmount and zone space.
		// Buildings stay concentrated in the zone center or nearby via structured street blocks.
		zoneScale := vec.Clamp(math.Sqrt(z.Area)/220.0, 0.65, 1.35)
		var targetTotal int
		if z.HomePlayer >= 0 {
			// HQ + 2..7 nearby support buildings/ruins
			targetTotal = 1 + clampInt(int(math.Round(vec.Lerp(1.0, 7.0, p.CityAmount)*zoneScale)), 1, 7)
		} else if z.HasFactory {
			// Factory + 2..11 closely grouped compound buildings/ruins (future multi-building factory complex!)
			base := vec.Lerp(2.0, 12.0, p.CityAmount) * zoneScale
			targetTotal = clampInt(int(math.Round(base+rng.Range(-0.8, 0.9))), 2, 12)
		} else {
			// Non-factory European town / village around zone center: 1..14 varied buildings scaled by CityAmount
			base := vec.Lerp(1.5, 13.5, p.CityAmount) * zoneScale
			targetTotal = clampInt(int(math.Round(base+rng.Range(-0.9, 1.0))), 1, 14)
		}

		// Flatten compound yard smoothly to local hub elevation so the town sits on level ground.
		hx := clampInt(int(hub.X), 0, W-1)
		hy := clampInt(int(hub.Y), 0, H-1)
		hubH := math.Max(waterLevel+1.4, float64(tf.Heights[hy*W+hx]))
		citySpanFrac := vec.Clamp(float64(targetTotal)/12.0, 0, 1)
		plazaHW := vec.Lerp(18.0, 48.0, citySpanFrac)
		plazaHH := vec.Lerp(16.0, 42.0, citySpanFrac)
		flatR := math.Hypot(plazaHW, plazaHH) + 12.0
		flattenCompoundYard(tf.Heights, W, H, hub, flatR, flatR+24.0, hubH, waterLevel)

		// Paint weathered European concrete plaza around the compound center (more rubble wear at high WreckAmount).
		paintConcretePlaza(tf.Surfaces, tf.Heights, rn.RoadMask, W, H, hub, plazaHW, plazaHH, ang, waterLevel, p.CityAmount, p.WreckAmount, rng)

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

		// 2. Place varied-footprint buildings & ruins on a structured European street-block grid
		// centered on the zone hub/crossroads (pitch 28u guarantees >= 14.5u XL-safe avenues between
		// every adjacent pair of buildings while packing rich cohesive towns near the zone center!).
		// Higher WreckAmount progressively turns intact abandoned "building"s into shattered "ruin"s.
		type bFootprint struct {
			hw, hh  float64
			bHeight float64
			rHeight float64
		}
		footprints := []bFootprint{
			{6.0, 4.4, 9.2, 7.2},  // European townhouse / block
			{7.2, 4.6, 10.0, 7.6}, // long industrial hall / warehouse
			{5.2, 4.8, 8.6, 6.8},  // square manor / substation
			{4.6, 3.8, 7.8, 6.2},  // corner cottage / annex
			{6.4, 5.0, 9.6, 7.4},  // civic building / depot
		}

		cAng, sAng := math.Cos(ang), math.Sin(ang)
		ux, uy := cAng, sAng
		vx, vy := -sAng, cAng

		// Build structured urban parcel slots centered around the crossroad (half-integer offsets
		// leave a wide >= 20u central crossroad/plaza along lx=0 and ly=0 for roads & aprons!).
		const pitch = 28.0
		type parcelSlot struct {
			lx, ly float64
			dist   float64
		}
		var slots []parcelSlot
		maxRing := 2
		if targetTotal >= 8 {
			maxRing = 3
		}
		for gy := -maxRing; gy <= maxRing; gy++ {
			for gx := -maxRing; gx <= maxRing; gx++ {
				// Half-pitch offset so buildings flank the central crossroad rather than blocking (0,0).
				lx := (float64(gx) + 0.5) * pitch
				ly := (float64(gy) + 0.5) * pitch
				d := math.Hypot(lx, ly)
				if d > float64(maxRing)*pitch*1.12 {
					continue
				}
				slots = append(slots, parcelSlot{
					lx:   lx,
					ly:   ly,
					dist: d + rng.Range(-9.0, 9.0), // organic town silhouette growth around center
				})
			}
		}
		sort.Slice(slots, func(i, j int) bool { return slots[i].dist < slots[j].dist })

		// WreckAmount directly governs how many buildings have been turned into ruins:
		// 0.0 -> 0% ruins (all intact abandoned buildings), 0.60 -> ~57% ruins, 1.0 -> ~95% ruins.
		ruinProb := vec.Clamp(p.WreckAmount*0.95, 0.0, 0.95)

		for _, sl := range slots {
			if placedInZone >= targetTotal {
				break
			}
			fp := footprints[rng.Intn(len(footprints))]
			isRuin := rng.Chance(ruinProb)
			obsType := "building"
			bHeight := fp.bHeight
			if isRuin {
				obsType = "ruin"
				bHeight = fp.rHeight
			}

			// Subtle European street setback variation while keeping crisp urban alignment.
			jx := rng.Range(-2.0, 2.0)
			jy := rng.Range(-2.0, 2.0)
			lx := sl.lx + jx
			ly := sl.ly + jy
			pos := vec.V2(hub.X+ux*lx+vx*ly, hub.Y+uy*lx+vy*ly)

			bAng := ang
			if rng.Chance(0.5) {
				bAng += math.Pi * 0.5
			}
			if isRuin && rng.Chance(0.22) {
				bAng += rng.Range(-0.10, 0.10)
			}

			hw := fp.hw * rng.Range(0.90, 1.06)
			hh := fp.hh * rng.Range(0.90, 1.06)
			cand := obb2D{Center: pos, HalfW: hw, HalfH: hh, Angle: bAng}
			if !canPlaceBuilding(cand, z, true) {
				continue
			}

			paintBuildingFootprint(tf.Surfaces, tf.Heights, rn.RoadMask, sw, sh, W, cand, isRuin, waterLevel)

			allBuildings = append(allBuildings, cand)
			site.Buildings = append(site.Buildings, cand)
			res.Obstacles = append(res.Obstacles, mapfmt.ObstacleSpec{
				ID:       res.NextObsID,
				Type:     obsType,
				Pos:      pos,
				Rotation: bAng,
				Scale:    math.Max(hw, hh),
				Height:   bHeight * rng.Range(0.90, 1.12),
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

		// 4. Place subtle broken perimeter fence / wall segments along outer compound yard edges
		// (only where they keep >= 14.5u clearance to roads, flags & buildings so units never get boxed in).
		if p.CityAmount >= 0.20 && len(site.Buildings) >= 2 {
			placeCompoundWallsAndFences(site, z, tf, rn, allBuildings, res, W, H, cfg, p.CityAmount, rng)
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

func paintConcretePlaza(surfaces []uint8, heights []float32, roadMask []uint8, W, H int, center vec.Vec2, hw, hh, ang, waterLevel, cityAmt, wreckAmt float64, rng *splitMixRNG) {
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	padR := math.Hypot(hw, hh) + 8.0
	cx0 := clampInt(int(center.X-padR)/2, 0, sw-1)
	cx1 := clampInt(int(center.X+padR)/2, 0, sw-1)
	cy0 := clampInt(int(center.Y-padR)/2, 0, sh-1)
	cy1 := clampInt(int(center.Y+padR)/2, 0, sh-1)
	c, s := math.Cos(-ang), math.Sin(-ang)
	nSeed := int64(rng.Uint64() & 0x7fffffff)
	// Higher WreckAmount turns more of the concrete plaza into cracked rubble.
	rubbleThresh := vec.Lerp(0.85, 0.05, wreckAmt)

	for cy := cy0; cy <= cy1; cy++ {
		wy := float64(cy*2) + 1.0
		for cx := cx0; cx <= cx1; cx++ {
			wx := float64(cx*2) + 1.0
			idx := cy*sw + cx
			if surfaces[idx] == SurfWater || surfaces[idx] == SurfRoad {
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
				if wreckAmt > 0.08 && FBM2D(wx*0.14+17, wy*0.14-9, nSeed+53, 2) > rubbleThresh {
					surfaces[idx] = SurfRubble
				} else {
					surfaces[idx] = SurfConcrete
				}
			} else if edge+noise < 1.05 && cityAmt >= 0.25 && roadMask[idx] == 0 {
				if FBM2D(wx*0.12, wy*0.12, nSeed+101, 2) > 0.15 {
					surfaces[idx] = SurfRubble
				}
			}
		}
	}
}

func paintBuildingFootprint(surfaces []uint8, heights []float32, roadMask []uint8, sw, sh, W int, b obb2D, isRuin bool, waterLevel float64) {
	r := b.BoundingRadius() + 5.0
	cx0 := clampInt(int(b.Center.X-r)/2, 0, sw-1)
	cx1 := clampInt(int(b.Center.X+r)/2, 0, sw-1)
	cy0 := clampInt(int(b.Center.Y-r)/2, 0, sh-1)
	cy1 := clampInt(int(b.Center.Y+r)/2, 0, sh-1)
	H := len(heights) / W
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
				if isRuin {
					surfaces[idx] = SurfRubble
				} else {
					surfaces[idx] = SurfConcrete
				}
			} else if sd <= 3.6 {
				if isRuin {
					surfaces[idx] = SurfRubble
				} else if surfaces[idx] == SurfGround || surfaces[idx] == SurfSand {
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
		if tf.Surfaces[cy*sw+cx] == SurfConcrete {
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
					surfaces[idx] = SurfDirtRoad
				}
			}
		}
	}
}
