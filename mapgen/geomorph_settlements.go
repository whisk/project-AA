package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmFootprintSpec defines one of the 9 non-residential commercial/industrial archetypes matching models/building.go.
type gmFootprintSpec struct {
	variant int
	hw, hh  float64
	bHeight float64
	rHeight float64
	fHeight float64
}

var gmBuildingFootprints = []gmFootprintSpec{
	{0, 6.2, 4.6, 9.4, 6.8, 1.15},      // 0: Precast Concrete Office Block
	{1, 7.3, 4.9, 8.6, 6.2, 1.10},      // 1: Wide-Span Industrial Hangar
	{2, 6.9, 5.0, 9.0, 6.5, 1.15},      // 2: Sawtooth Factory Plant
	{3, 5.4, 4.7, 13.6, 9.0, 1.20},     // 3: Tall Commercial / Research Office Slab
	{4, 6.5, 4.8, 9.6, 6.6, 1.05},      // 4: Construction Yard / Concrete Gantry Frame
	{5, 2.6, 2.2, 3.6, 2.6, 0.75},      // 5: Guard Booth / Utility Kiosk
	{6, 9.8, 3.8, 7.4, 5.4, 1.05},      // 6: Long Logistics Warehouse / Freight Hall
	{7, 7.0, 6.6, 9.6, 6.8, 1.15},      // 7: L-Shaped Industrial Wing / Admin Complex
	{8, 7.2, 7.2, 10.4, 7.2, 1.15},     // 8: Cross-Shaped (+) Research / Command Facility
	{9, 14.0, 8.0, 11.5, 8.2, 1.35},    // 9: Mega Logistics Distribution Hall (28u x 16u landmark)
	{10, 15.0, 9.5, 14.5, 9.8, 1.45},   // 10: Heavy Industrial Foundry / Steelworks (30u x 19u landmark)
	{11, 12.0, 11.0, 19.0, 12.6, 1.50}, // 11: Twin-Tower Commercial / Research Complex (24u x 22u high-rise)
	{12, 13.0, 12.0, 13.5, 9.2, 1.40},  // 12: Courtyard Civic / Administrative Block (26u x 24u U-shape)
}

// gmBox2D is an oriented 2D footprint box used for strict XL clearance checking in "geomorph".
type gmBox2D struct {
	Center vec.Vec2
	HalfW  float64
	HalfH  float64
	Angle  float64
}

func (b gmBox2D) radius() float64 {
	return math.Hypot(b.HalfW, b.HalfH)
}

func (b gmBox2D) poly() []vec.Vec2 {
	return makeRectPoly(b.Center, b.HalfW, b.HalfH, b.Angle)
}

func (b gmBox2D) overlaps(other gmBox2D, pad float64) bool {
	if b.Center.DistSq(other.Center) > (b.radius()+other.radius()+pad)*(b.radius()+other.radius()+pad) {
		return false
	}
	// SAT check on the 4 axes of b and other.
	checkAxes := func(axBox gmBox2D) bool {
		c, s := math.Cos(axBox.Angle), math.Sin(axBox.Angle)
		axes := [2]vec.Vec2{{X: c, Y: s}, {X: -s, Y: c}}
		for _, ax := range axes {
			proj := func(box gmBox2D) float64 {
				bc, bs := math.Cos(box.Angle), math.Sin(box.Angle)
				u := vec.V2(bc, bs)
				v := vec.V2(-bs, bc)
				return math.Abs(u.Dot(ax))*box.HalfW + math.Abs(v.Dot(ax))*box.HalfH
			}
			dist := math.Abs(other.Center.Sub(b.Center).Dot(ax))
			if dist > proj(b)+proj(other)+pad {
				return false
			}
		}
		return true
	}
	return checkAxes(b) && checkAxes(other)
}

// gmEnclave records one terrain-adaptive hidden/secluded compound (1-3 abandoned buildings).
type gmEnclave struct {
	Center     vec.Vec2
	ZoneID     int
	RoadAccess string // "none" (~50%), "gravel" (~30%), "asphalt" (~20%)
	OnIsland   bool
}

// gmSettlements holds all placed HQs, factories, sector flags, buildings/ruins/foundations,
// protected aprons, secluded enclaves, and metadata-only artifact spots for Stage 8.
type gmSettlements struct {
	HQs            []mapfmt.HQSpec
	Factories      []mapfmt.FactorySpec
	Facilities     []mapfmt.FacilitySpec
	Sectors        []mapfmt.SectorSpec
	Obstacles      []mapfmt.ObstacleSpec
	Spots          map[string]vec.Vec2
	Protected      []gmBox2D
	BuildingBoxes  []gmBox2D
	PropBoxes      []gmBox2D
	Enclaves       []gmEnclave
	GeodesicField  *gmGeodesicField // exact post-HQ, post-road multi-class geodesic field reused by Stage 9
	NextObsID      int
	BuildingsCount int
	RuinsCount     int
	FoundCount     int
	LocalStreets   int
	EnclaveNone    int
	EnclaveGravel  int
	EnclaveAsphalt int
}

// buildGeomorphSettlements executes Stage 8 of the standalone "geomorph" generator:
//   - Places opposing HQs first (nudged gently along their own dry terraces to balance early expansion rings),
//     then recomputes the exact post-HQ, post-road multi-class geodesic field and re-pairs factories/flags
//   - Places paired neutral factories (each framed by 2-5 adjacent industrial buildings),
//     concrete/weathered-asphalt plazas aligned to orthogonal town crossroads, and geodesic-balanced sector flags
//   - Calibrates building degradation exactly to WreckAmount (0.0 -> 100% intact, 0.5 -> ~25% ruined,
//     1.0 -> 100% non-factory buildings collapsed to ruins/foundations)
//   - Enforces >= 14.5u XL vehicle clearance between every building pair and clear of roundabouts/bridges
//   - Places terrain-adaptive secluded hidden spots (woods, rocks, deserts, playable river islands) with
//     the 50% no-road / 30% gravel spur / 20% asphalt spur distribution and boosted powerup/artifact priority.
func buildGeomorphSettlements(gh *geomorphHydro, zl *gmZoneLayout, gt *gmTerrain, rn *gmRoadNetwork, initGF *gmGeodesicField, initTargets *gmObjectiveTargets, p GenerateParams, cfg RefineConfig, rng *splitMixRNG) *gmSettlements {
	st := &gmSettlements{
		Sectors:   make([]mapfmt.SectorSpec, len(zl.Zones)),
		Spots:     make(map[string]vec.Vec2),
		NextObsID: 1,
	}

	// Build quick lookup for roundabouts & crossroad axes by zone.
	rbByZone := make(map[int]gmRoundabout)
	for _, rb := range rn.Roundabouts {
		rbByZone[rb.ZoneID] = rb
		// Protect the entire roundabout carriageway from buildings!
		st.Protected = append(st.Protected, gmBox2D{
			Center: rb.Center,
			HalfW:  rb.OuterR + 4.0,
			HalfH:  rb.OuterR + 4.0,
			Angle:  0,
		})
	}
	crByZone := make(map[int]gmCrossroad)
	for _, cr := range rn.Crossroads {
		crByZone[cr.ZoneID] = cr
	}

	// Protect every bridge abutment and deck corridor from buildings and flags.
	for _, br := range rn.Bridges {
		mid := br.StartPos.Lerp(br.EndPos, 0.5)
		span := br.StartPos.Sub(br.EndPos)
		ang := math.Atan2(span.Y, span.X)
		st.Protected = append(st.Protected, gmBox2D{
			Center: mid,
			HalfW:  span.Len()*0.5 + 16.0,
			HalfH:  br.Width*0.5 + 10.0,
			Angle:  ang,
		})
	}

	mapCenter := vec.V2(float64(gt.W)*0.5, float64(gt.H)*0.5)
	nextFacID := 1

	// Helper: verifies a building/structure box sits on dry gentle ground, inside the map,
	// clear of bridges/roundabouts/water/roads, and >= 14.5u clear of existing structures.
	canPlaceBox := func(box gmBox2D, allowOnRoad bool, minSpacing float64) bool {
		r := box.radius()
		if box.Center.X < r+16 || box.Center.X > float64(gt.W)-r-16 ||
			box.Center.Y < r+16 || box.Center.Y > float64(gt.H)-r-16 {
			return false
		}
		for _, prot := range st.Protected {
			if box.overlaps(prot, 3.0) {
				return false
			}
		}
		for _, eb := range st.BuildingBoxes {
			if box.overlaps(eb, minSpacing) {
				return false
			}
		}
		// Sample center + 4 corners + 4 mid-edges for water, bridge, road, and cliff slope.
		poly := box.poly()
		pts := make([]vec.Vec2, 0, 9)
		pts = append(pts, box.Center)
		for i := 0; i < 4; i++ {
			pts = append(pts, poly[i], poly[i].Lerp(poly[(i+1)%4], 0.5))
		}
		hMin, hMax := 1e9, -1e9
		for _, pt := range pts {
			sx := clampInt(int(pt.X)/2, 0, gt.SW-1)
			sy := clampInt(int(pt.Y)/2, 0, gt.SH-1)
			idx := sy*gt.SW + sx
			if rn.BridgeMask2u[idx] {
				return false
			}
			surf := gt.Surfaces[idx]
			if surf == SurfWater || surf == SurfLava {
				return false
			}
			if !allowOnRoad && (rn.RoadMask2u[idx] == 1 || rn.RoadMask2u[idx] == 2 || rn.RoadMask2u[idx] == 3) {
				return false
			}
			h := gt.sampleHeight1u(pt.X, pt.Y)
			if h < gt.WaterLevel+0.22 {
				return false
			}
			if h < hMin {
				hMin = h
			}
			if h > hMax {
				hMax = h
			}
			if gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(pt.X), int(pt.Y), 2) > cfg.MaxSlope*0.72 {
				return false
			}
		}
		// Avoid extreme drop across a single building footprint.
		return hMax-hMin <= 2.4
	}

	// Helper: stamps a gentle level foundation pad & weathered concrete/asphalt apron under a structure.
	paintBuildingPad := func(box gmBox2D, obsType string) {
		targetH := math.Max(gt.WaterLevel+0.35, gt.sampleHeight1u(box.Center.X, box.Center.Y))
		r := box.radius() + 6.0
		x0 := clampInt(int(box.Center.X-r), 0, gt.W-1)
		x1 := clampInt(int(box.Center.X+r), 0, gt.W-1)
		y0 := clampInt(int(box.Center.Y-r), 0, gt.H-1)
		y1 := clampInt(int(box.Center.Y+r), 0, gt.H-1)
		c, s := math.Cos(-box.Angle), math.Sin(-box.Angle)
		for y := y0; y <= y1; y++ {
			row := y * gt.W
			for x := x0; x <= x1; x++ {
				dx := float64(x) - box.Center.X
				dy := float64(y) - box.Center.Y
				lx := math.Abs(dx*c - dy*s)
				ly := math.Abs(dx*s + dy*c)
				if lx > box.HalfW+5.5 || ly > box.HalfH+5.5 {
					continue
				}
				cur := float64(gt.Heights[row+x])
				if cur < gt.WaterLevel-0.15 {
					continue
				}
				wx := 1.0 - vec.Smoothstep(box.HalfW+0.5, box.HalfW+5.5, lx)
				wy := 1.0 - vec.Smoothstep(box.HalfH+0.5, box.HalfH+5.5, ly)
				w := wx * wy
				if w > 0.01 {
					gt.Heights[row+x] = float32(vec.Lerp(cur, targetH, w*0.88))
				}
			}
		}
		// Paint concrete/rubble apron on 2u surfaces.
		cx0 := clampInt(x0/2, 0, gt.SW-1)
		cx1 := clampInt(x1/2, 0, gt.SW-1)
		cy0 := clampInt(y0/2, 0, gt.SH-1)
		cy1 := clampInt(y1/2, 0, gt.SH-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*2) + 1.0
			for cx := cx0; cx <= cx1; cx++ {
				wx := float64(cx*2) + 1.0
				idx := cy*gt.SW + cx
				if gt.Surfaces[idx] == SurfWater || rn.BridgeMask2u[idx] || rn.RoadMask2u[idx] == 1 {
					continue
				}
				dx := wx - box.Center.X
				dy := wy - box.Center.Y
				lx := math.Abs(dx*c - dy*s)
				ly := math.Abs(dx*s + dy*c)
				if lx <= box.HalfW+2.2 && ly <= box.HalfH+2.2 {
					if obsType == "foundation" || (obsType == "ruin" && (cx+cy)%3 == 0) {
						gt.Surfaces[idx] = SurfRubble
					} else {
						gt.Surfaces[idx] = SurfConcrete
					}
				}
			}
		}
	}

	// Exact WreckAmount building degradation classifier:
	//   WreckAmount <= 0.02 -> 100% intact "building"
	//   WreckAmount == 0.50 -> ~24% ruined/foundation, ~76% intact "building"
	//   WreckAmount >= 0.95 -> 100% non-factory buildings collapsed to "ruin" / "foundation"!
	pickBuildingStage := func() string {
		if p.WreckAmount <= 0.02 {
			return "building"
		}
		if p.WreckAmount >= 0.95 {
			if rng.Float64() < 0.36 {
				return "foundation"
			}
			return "ruin"
		}
		// Smooth curve passing through ~0.24 at WreckAmount=0.50 and approaching 1.0 at 0.95.
		ruinProb := 0.24 * math.Pow(p.WreckAmount/0.50, 1.45)
		if p.WreckAmount > 0.50 {
			t := (p.WreckAmount - 0.50) / 0.45
			ruinProb = vec.Lerp(0.24, 1.0, t*t*(3.0-2.0*t))
		}
		if rng.Float64() >= ruinProb {
			return "building"
		}
		foundShare := vec.Lerp(0.18, 0.38, p.WreckAmount)
		if rng.Float64() < foundShare {
			return "foundation"
		}
		return "ruin"
	}

	// --- 1A. Seat HQs FIRST on their dry terraces, gently biased to equalize early expansion rings ---
	var hq0Pos, hq1Pos vec.Vec2
	hq0Pos = zl.Zones[zl.HQ0].HubPos
	hq1Pos = zl.Zones[zl.HQ1].HubPos
	plans := make([]gmDistrictPlan, len(zl.Zones))
	for zi, z := range zl.Zones {
		if z.HomePlayer < 0 {
			continue
		}
		hub := z.HubPos
		plan := gmAnalyzeZoneStreets(zi, z, rn, crByZone, rbByZone, rng)
		plan.Kind = gmDistrictHQ
		axisAng := plan.AxisAngle
		hasRoundabout := plan.HasRoundabout
		dirCenter := mapCenter.Sub(hub)
		if dirCenter.LenSq() < 1.0 {
			dirCenter = vec.V2(1, 0)
		} else {
			dirCenter = dirCenter.Norm()
		}
		prefDir := dirCenter.Scale(-1)
		bias := 0.0
		if initTargets != nil {
			if z.HomePlayer == 0 && initTargets.HQ0PrefDir.LenSq() > 1e-4 {
				prefDir = initTargets.HQ0PrefDir
				bias = initTargets.HQ0Bias
			} else if z.HomePlayer == 1 && initTargets.HQ1PrefDir.LenSq() > 1e-4 {
				prefDir = initTargets.HQ1PrefDir
				bias = initTargets.HQ1Bias
			}
		}
		minR := 4.0
		if hasRoundabout {
			minR = 30.0
		}
		hqPos := gmFindHQPadNear(hub, prefDir, bias, minR, 36.0, z.Poly, gt, rn, st, cfg, 9.6, initGF)
		hqBox := gmBox2D{Center: hqPos, HalfW: 9.2, HalfH: 9.2, Angle: 0}
		apronDir := hub.Sub(hqPos)
		if apronDir.LenSq() < 1.0 {
			apronDir = dirCenter
		} else {
			apronDir = apronDir.Norm()
		}
		apronBox := gmBox2D{Center: hqPos.Add(apronDir.Scale(17.5)), HalfW: 12.5, HalfH: 12.5, Angle: axisAng}
		if !hasRoundabout {
			yardCenter := hqPos.Add(apronDir.Scale(8.5))
			gmPaintOrientedYard(gt, rn, yardCenter, 26.0, 23.0, axisAng, SurfConcrete, p.Vegetation, p.WreckAmount, rng)
		}
		paintBuildingPad(hqBox, "building")
		st.BuildingBoxes = append(st.BuildingBoxes, hqBox)
		st.Protected = append(st.Protected, hqBox, apronBox)
		st.HQs = append(st.HQs, mapfmt.HQSpec{
			Player:   z.HomePlayer,
			SectorID: zi,
			Pos:      hqPos,
		})
		plan.HQPos = hqPos
		plan.ApronDir = apronDir
		plan.ZoneBuildings = append(plan.ZoneBuildings, hqBox)
		plans[zi] = plan
		if z.HomePlayer == 0 {
			hq0Pos = hqPos
		} else if z.HomePlayer == 1 {
			hq1Pos = hqPos
		}
	}

	// Recompute exact multi-class geodesic field from the FINAL HQ positions over exact roads & 3D bridges,
	// and re-pair neutral factories + compute exact Factory/Flag arrival-time targets!
	exactGF := computeMultiClassGeodesicField(
		gt.Heights, gt.Surfaces, rn.Bridges, gt.W, gt.H, gt.WaterLevel, hq0Pos, hq1Pos, cfg,
	)
	exactTargets := rebalancePostRoadObjectives(zl, gt, rn, exactGF, p, rng, true)
	st.GeodesicField = exactGF

	// --- 1B. Place Factories, Cohesive District Street Grids, Plazas, Buildings, Flags & Urban Props ---
	for zi, z := range zl.Zones {
		hub := z.HubPos
		targetBuildings := z.PlannedBuildings

		var plan gmDistrictPlan
		if z.HomePlayer >= 0 {
			plan = plans[zi]
		} else {
			plan = gmAnalyzeZoneStreets(zi, z, rn, crByZone, rbByZone, rng)
			isStandaloneOpenRadar := len(z.Facilities) == 1 && z.Facilities[0].Kind == mapfmt.FacilityRadar && z.Facilities[0].Standalone
			switch {
			case isStandaloneOpenRadar:
				plan.Kind = gmDistrictWilderness
			case z.HasFactory || len(z.Facilities) > 0:
				plan.Kind = gmDistrictFactory
			case targetBuildings >= 3:
				plan.Kind = gmDistrictTown
			case targetBuildings >= 1:
				plan.Kind = gmDistrictOutpost
			default:
				plan.Kind = gmDistrictWilderness
			}
		}
		axisAng := plan.AxisAngle
		hasRoundabout := plan.HasRoundabout
		dirCenter := mapCenter.Sub(hub)
		if dirCenter.LenSq() < 1.0 {
			dirCenter = vec.V2(1, 0)
		} else {
			dirCenter = dirCenter.Norm()
		}

		// Seat all planned facilities in this sector (1-building Factories, Radars, Repair Facilities,
		// local Power Supplies, or 2-3 building Standalone Power Plants; sectors can hold combos like
		// Factory + Power, Factory + Repair, or Factory + Power + Repair while maintaining >= 14.5u clearance).
		var facPos vec.Vec2
		facPlans := z.Facilities
		if len(facPlans) == 0 && z.HasFactory {
			fk := mapfmt.FacilityVehicleFactory
			if z.FactoryKind == "robot" {
				fk = mapfmt.FacilityRobotFactory
			}
			facPlans = []gmSectorFacilityPlan{{Kind: fk, Modules: 1}}
		}
		if z.HomePlayer < 0 && len(facPlans) > 0 {
			minR := 10.0
			if hasRoundabout {
				minR = 34.0
			}
			if exactTargets != nil && exactTargets.HasFactoryTarget[zi] {
				facPos = gmFindBalancedFactoryPadNear(
					hub, minR, 56.0, z.Poly, gt, rn, st, cfg, 9.2,
					exactGF, exactTargets.FactorySide[zi], exactTargets.FactoryTargetOwn[zi], exactTargets.FactoryTargetOpp[zi],
				)
			} else {
				facPos = gmFindDryPadNear(hub, dirCenter.Scale(-1), minR, 46.0, z.Poly, gt, rn, st, cfg, 9.2, rng)
			}
			apronDir := hub.Sub(facPos)
			if apronDir.LenSq() < 1.0 {
				apronDir = dirCenter
			} else {
				apronDir = apronDir.Norm()
			}
			plan.FactoryPos = facPos
			plan.ApronDir = apronDir

			for fi, fp := range facPlans {
				fcSpec := gmPlaceSectorFacility(
					nextFacID, fp, facPos, fi == 0, apronDir, &plan, z, gt, rn, st, exactGF, cfg, p,
					canPlaceBox, paintBuildingPad, rng,
				)
				if len(fcSpec.Modules) == 0 {
					continue
				}
				nextFacID++
				st.Facilities = append(st.Facilities, fcSpec)
				if fp.Kind == mapfmt.FacilityVehicleFactory || fp.Kind == mapfmt.FacilityRobotFactory {
					shortKind := "vehicle"
					if fp.Kind == mapfmt.FacilityRobotFactory {
						shortKind = "robot"
					}
					st.Factories = append(st.Factories, mapfmt.FactorySpec{
						ID:       fcSpec.ID,
						Kind:     shortKind,
						SectorID: zi,
						Pos:      fcSpec.Modules[0].Pos,
					})
				}
			}
		}

		// Plan virtual local town streets & dress district plaza/yard BEFORE placing buildings, then
		// commit/trim/grade ONLY the local streets that actually serve placed buildings (zero bare stubs!).
		if plan.Kind != gmDistrictWilderness {
			gmPlanVirtualLocalStreets(&plan, z, targetBuildings, gt, rn, st, p, cfg, rng)
			gmPaintDistrictPlazaAndYard(&plan, targetBuildings, gt, rn, p, rng)
		}

		// Place cohesive, street-aligned commercial/industrial buildings on frontage & block parcels
		// (guaranteed >= 14.5u XL maneuvering clearance between every adjacent structure pair!).
		type pendingBld struct {
			box         gmBox2D
			obsType     string
			variant     int
			height      float64
			frontAnchor vec.Vec2
			hasFront    bool
		}
		var acceptedBlds []pendingBld
		if targetBuildings > 0 {
			slots := gmBuildDistrictParcels(&plan, z, targetBuildings, rng)
			placed := 0
			largePlaced := 0
			maxLarge := 1
			if targetBuildings >= 5 {
				maxLarge = 2
			}
			for _, sl := range slots {
				if placed >= targetBuildings {
					break
				}
				role := sl.Role
				if role == 4 && largePlaced >= maxLarge {
					continue
				}
				fp := gmPickDistrictArchetype(plan.Kind, role, placed, rng)
				hw := fp.hw * rng.Range(0.95, 1.04)
				hh := fp.hh * rng.Range(0.95, 1.04)
				obsType := pickBuildingStage()
				bAng := sl.FaceAngle
				if obsType == "ruin" && rng.Float64() < 0.14 {
					bAng += rng.Range(-0.05, 0.05) // subtle structural settling on collapsed ruins only
				}
				cand := gmBox2D{
					Center: sl.Pos.Add(vec.V2(rng.Range(-0.9, 0.9), rng.Range(-0.9, 0.9))),
					HalfW:  hw,
					HalfH:  hh,
					Angle:  bAng,
				}
				// Ensure the building stays clear of all planned virtual local street corridors too.
				checkCand := func(box gmBox2D) bool {
					for vi := range plan.VirtualStreets {
						if plan.VirtualStreets[vi].overlapsBox(box, 2.0) {
							return false
						}
					}
					return canPlaceBox(box, false, 14.5)
				}
				if !checkCand(cand) {
					if role == 4 {
						// Fallback to a standard commercial/industrial building if the lot is too tight for 24-30u!
						fp = gmPickDistrictArchetype(plan.Kind, 1, placed, rng)
						hw = fp.hw * rng.Range(0.95, 1.04)
						hh = fp.hh * rng.Range(0.95, 1.04)
						cand.HalfW = hw
						cand.HalfH = hh
						if !checkCand(cand) {
							continue
						}
						role = 1
					} else {
						continue
					}
				}
				if role == 4 {
					largePlaced++
				}
				bHeight := fp.bHeight
				switch obsType {
				case "ruin":
					bHeight = fp.rHeight
					st.RuinsCount++
				case "foundation":
					bHeight = fp.fHeight
					st.FoundCount++
				default:
					st.BuildingsCount++
				}
				// Track virtual local street usage so each used street trims cleanly past its last building!
				if sl.VirtualIdx >= 0 && sl.VirtualIdx < len(plan.VirtualStreets) {
					vs := &plan.VirtualStreets[sl.VirtualIdx]
					vs.UsedCount++
					reach := sl.AlongDist + math.Max(hw, hh)*0.55 + 4.0
					if reach > vs.MaxUsedDist {
						vs.MaxUsedDist = reach
					}
				}
				st.BuildingBoxes = append(st.BuildingBoxes, cand)
				plan.ZoneBuildings = append(plan.ZoneBuildings, cand)
				acceptedBlds = append(acceptedBlds, pendingBld{
					box:         cand,
					obsType:     obsType,
					variant:     fp.variant,
					height:      bHeight * rng.Range(0.92, 1.08),
					frontAnchor: sl.FrontAnchor,
					hasFront:    sl.HasFront,
				})
				placed++
			}
		}

		// Commit, trim, grade & paint ONLY used virtual local streets BEFORE stamping building pads
		// so every building foundation & sidewalk matches the final graded street elevation!
		if plan.Kind != gmDistrictWilderness {
			gmCommitUsedLocalStreets(&plan, gt, rn, st)
		}
		for _, pb := range acceptedBlds {
			paintBuildingPad(pb.box, pb.obsType)
			if pb.hasFront {
				gmPaintFrontageConnector(gt, rn, pb.box, pb.frontAnchor, pb.obsType, p.Vegetation)
			}
			st.Obstacles = append(st.Obstacles, mapfmt.ObstacleSpec{
				ID:       st.NextObsID,
				Type:     pb.obsType,
				Variant:  pb.variant,
				Pos:      pb.box.Center,
				Rotation: pb.box.Angle,
				Scale:    math.Max(pb.box.HalfW, pb.box.HalfH),
				Height:   pb.height,
				Polygon:  pb.box.poly(),
			})
			st.NextObsID++
		}

		// 1C. Place sector Flag for all non-HQ zones with clear capture pad & geodesic arrival-time equalization.
		// In sectors with a Factory (or primary facility), anchor the flag close to the factory yard
		// (~15..42u from facPos), progressively falling back to wider rings / hub so a flag NEVER
		// lands inside a building or facility!
		hasFlag := z.HomePlayer < 0
		flagPos := hub
		if hasFlag {
			hasTarget := exactTargets != nil && exactTargets.HasFlagTarget[zi]
			fSide, fTargetT := 0, 0.0
			if hasTarget {
				fSide = exactTargets.FlagSide[zi]
				fTargetT = exactTargets.FlagTargetT[zi]
			}
			flagPlaced := false
			if facPos.X != 0 || facPos.Y != 0 {
				fDir := dirCenter
				if plan.ApronDir.LenSq() > 0.1 {
					fDir = plan.ApronDir
				}
				if pt, ok := gmFindBalancedFlagPadNear(facPos, fDir, 15.0, 42.0, z.Poly, gt, rn, st, cfg, 5.0, exactGF, hasTarget, fSide, fTargetT); ok {
					flagPos = pt
					flagPlaced = true
				} else if pt, ok := gmFindBalancedFlagPadNear(facPos, fDir, 42.0, 74.0, z.Poly, gt, rn, st, cfg, 5.0, exactGF, hasTarget, fSide, fTargetT); ok {
					flagPos = pt
					flagPlaced = true
				}
			}
			if !flagPlaced {
				minR := 8.0
				if hasRoundabout {
					minR = 29.0
				}
				if pt, ok := gmFindBalancedFlagPadNear(hub, dirCenter, minR, 76.0, z.Poly, gt, rn, st, cfg, 5.0, exactGF, hasTarget, fSide, fTargetT); ok {
					flagPos = pt
					flagPlaced = true
				} else if pt, ok := gmFindBalancedFlagPadNear(hub, dirCenter, 8.0, 110.0, z.Poly, gt, rn, st, cfg, 3.0, exactGF, false, 0, 0); ok {
					flagPos = pt
					flagPlaced = true
				} else {
					// Last-resort dry pad strictly outside every building/facility footprint.
					flagPos = gmFindDryPadNear(hub, dirCenter, 12.0, 110.0, z.Poly, gt, rn, st, cfg, 3.0, rng)
				}
			}
			st.Protected = append(st.Protected, gmBox2D{
				Center: flagPos,
				HalfW:  8.0,
				HalfH:  8.0,
				Angle:  0,
			})
			gmFlattenTerracePad(gt.Heights, gt.W, gt.H, flagPos, 6.5, 13.0, gt.WaterLevel+0.35, gt.WaterLevel)
			// In built-up towns/factories, seat the flag cleanly on a modest concrete plinth linked to the plaza/factory.
			if plan.Kind == gmDistrictTown || plan.Kind == gmDistrictFactory {
				gmPaintOrientedYard(gt, rn, flagPos, 5.5, 5.5, axisAng, SurfConcrete, p.Vegetation, p.WreckAmount, rng)
				linkTarget := plan.PlazaCenter
				hasLink := plan.PlazaRadius > 0 && flagPos.Dist(plan.PlazaCenter) <= 34.0
				if (facPos.X != 0 || facPos.Y != 0) && flagPos.Dist(facPos) <= 44.0 {
					linkTarget = facPos
					hasLink = true
				}
				if hasLink {
					gmPaintFrontageConnector(gt, rn, gmBox2D{Center: flagPos, HalfW: 3.5, HalfH: 3.5, Angle: axisAng}, linkTarget, "building", p.Vegetation)
				}
			}
		}

		// 1D. Place intentional industrial/urban storytelling props (explosive fuel_tank silos,
		// radio_mast towers, cargo_prop containers/trucks, and breached perimeter fence/wall rims)
		// AFTER flags and buildings so nothing ever crowds flags, roads, aprons, or XL alleys.
		if plan.Kind != gmDistrictWilderness {
			gmPlaceDistrictPropsAndPerimeter(&plan, z, gt, rn, st, p, cfg, rng)
		}

		income := cfg.SectorIncome
		if z.HomePlayer >= 0 {
			income = cfg.HomeSectorIncome
		}
		st.Sectors[zi] = mapfmt.SectorSpec{
			ID:          zi,
			Name:        z.Name,
			HomePlayer:  z.HomePlayer,
			HasFlag:     hasFlag,
			FlagPos:     flagPos,
			CenterPos:   z.HubPos,
			HasFactory:  z.HasFactory,
			FactoryKind: z.FactoryKind,
			FactoryPos:  facPos,
			Income:      income,
		}
	}

	// --- 2. Terrain-Adaptive Secluded / Hidden Enclaves (50% no road, 30% gravel spur, 20% asphalt spur) ---
	st.placeHiddenEnclaves(gh, zl, gt, rn, p, cfg, canPlaceBox, paintBuildingPad, pickBuildingStage, rng)

	// --- 3. Metadata-Only Artifact Spots (from ResolvePowerupSplit, prioritizing hidden enclaves!) ---
	_, targetArtifacts := ResolvePowerupSplit(p)
	if targetArtifacts > 0 {
		st.placeArtifactSpots(zl, gt, rn, targetArtifacts, cfg, rng)
	}

	// Always order HQs deterministically by Player [0, 1].
	sort.Slice(st.HQs, func(i, j int) bool { return st.HQs[i].Player < st.HQs[j].Player })

	return st
}

// placeHiddenEnclaves places 1-2 balanced pairs (or 1 central/island enclave on small maps) of
// secluded 1-3 building compounds away from arterial hubs, adapting naturally to forest, rock,
// desert, or playable river-trunk islands, with the exact 50/30/20 road-access mix!
func (st *gmSettlements) placeHiddenEnclaves(
	gh *geomorphHydro,
	zl *gmZoneLayout,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	p GenerateParams,
	cfg RefineConfig,
	canPlaceBox func(gmBox2D, bool, float64) bool,
	paintBuildingPad func(gmBox2D, string),
	pickBuildingStage func() string,
	rng *splitMixRNG,
) {
	if p.CityAmount < 0.08 && p.PowerupCount == 0 {
		return
	}
	W, H := float64(gt.W), float64(gt.H)
	wantPairs := 1
	if gt.W*gt.H >= 1536*1536 {
		wantPairs = 2
	}

	// Helper: roll the 50% no road / 30% gravel spur / 20% asphalt spur distribution.
	rollAccess := func() string {
		r := rng.Float64()
		if r < 0.50 {
			return "none"
		}
		if r < 0.80 {
			return "gravel"
		}
		return "asphalt"
	}

	// Helper: stamps 1-3 aligned abandoned structures around a compact weathered courtyard pad
	// with an optional small outpost landmark (radio mast / cargo container / fuel tank) and spur road.
	spawnEnclave := func(center vec.Vec2, access string, onIsland bool) bool {
		// Find owning zone.
		zID := gmFindZoneAt(zl, center)
		nBld := 1 + rng.Intn(3) // 1-3 buildings
		ang := rng.Range(0, math.Pi)
		u := vec.V2(math.Cos(ang), math.Sin(ang))
		v := vec.V2(-math.Sin(ang), math.Cos(ang))
		// Tidy L-courtyard offsets centered around a shared loading yard (guarantees >= 14.5u XL gaps).
		offsets := [3]vec.Vec2{
			u.Scale(-11.0).Add(v.Scale(-9.0)),
			u.Scale(17.5).Add(v.Scale(-9.0)),
			u.Scale(-11.0).Add(v.Scale(18.5)),
		}
		rotOff := [3]float64{0.0, 0.0, math.Pi * 0.5}
		placed := 0
		var encBoxes []gmBox2D
		for i := 0; i < nBld; i++ {
			choices := []int{0, 1, 4, 5, 6}
			fp := gmBuildingFootprints[choices[rng.Intn(len(choices))]]
			cand := gmBox2D{
				Center: center.Add(offsets[i]),
				HalfW:  fp.hw * 0.92,
				HalfH:  fp.hh * 0.92,
				Angle:  ang + rotOff[i],
			}
			if !canPlaceBox(cand, false, 14.5) {
				continue
			}
			obsType := pickBuildingStage()
			bHeight := fp.bHeight
			switch obsType {
			case "ruin":
				bHeight = fp.rHeight
				st.RuinsCount++
			case "foundation":
				bHeight = fp.fHeight
				st.FoundCount++
			default:
				st.BuildingsCount++
			}
			paintBuildingPad(cand, obsType)
			st.BuildingBoxes = append(st.BuildingBoxes, cand)
			encBoxes = append(encBoxes, cand)
			st.Obstacles = append(st.Obstacles, mapfmt.ObstacleSpec{
				ID:       st.NextObsID,
				Type:     obsType,
				Variant:  fp.variant,
				Pos:      cand.Center,
				Rotation: cand.Angle,
				Scale:    math.Max(cand.HalfW, cand.HalfH),
				Height:   bHeight,
				Polygon:  cand.poly(),
			})
			st.NextObsID++
			placed++
		}
		if placed == 0 {
			return false
		}
		// Dress a compact weathered courtyard pad uniting the enclave structures.
		yardSurf := uint8(SurfConcrete)
		if access == "gravel" || (access == "none" && rng.Float64() < 0.45) {
			yardSurf = SurfGravelRoad
		}
		gmPaintOrientedYard(gt, rn, center, 13.0, 11.5, ang, yardSurf, p.Vegetation, p.WreckAmount, rng)
		for _, eb := range encBoxes {
			gmPaintFrontageConnector(gt, rn, eb, center, "building", p.Vegetation)
		}
		// Optional small enclave storytelling landmark (radio mast, container, or fuel silo).
		if rng.Float64() < 0.70 {
			propCand := gmBox2D{
				Center: center.Add(u.Scale(14.0)).Add(v.Scale(15.0)),
				HalfW:  2.4,
				HalfH:  2.4,
				Angle:  ang,
			}
			if canPlaceBox(propCand, false, 12.0) {
				pType, pVar, pH := "cargo_prop", 0, 2.5
				switch rng.Intn(3) {
				case 0:
					pType, pVar, pH = "radio_mast", rng.Intn(2), rng.Range(13.0, 15.2)
				case 1:
					pType, pVar, pH = "fuel_tank", rng.Intn(2), rng.Range(5.2, 6.2)
				default:
					pType, pVar, pH = "cargo_prop", rng.Intn(2), 2.5
					propCand.HalfW, propCand.HalfH = 3.1, 1.5
				}
				st.PropBoxes = append(st.PropBoxes, propCand)
				st.Obstacles = append(st.Obstacles, mapfmt.ObstacleSpec{
					ID:       st.NextObsID,
					Type:     pType,
					Variant:  pVar,
					Pos:      propCand.Center,
					Rotation: propCand.Angle,
					Scale:    math.Max(propCand.HalfW, propCand.HalfH),
					Height:   pH,
					Polygon:  propCand.poly(),
				})
				st.NextObsID++
			}
		}

		// Optional gravel (30%) or asphalt (20%) service spur routed & graded through the unified
		// earthwork solver so spurs never paint ungraded strips across hillside cuts or highway embankments.
		if (access == "gravel" || access == "asphalt") && !onIsland {
			if targetPt, ok := gmNearestRoadPoint(rn, center, 260.0); ok {
				surf := uint8(SurfGravelRoad)
				halfW := 4.8
				maskVal := uint8(2)
				maxG, maxC, maxF := 0.17, 4.2, 1.4
				filletR, filletSteps, simpEps := 10.0, 4, 5.0
				spurCI := 1
				if access == "asphalt" {
					surf = SurfRoad
					halfW = 6.2
					maskVal = 1
					maxG, maxC, maxF = 0.11, 8.0, 2.2
					filletR, filletSteps, simpEps = 14.0, 4, 6.5
					spurCI = 0
				}
				var pts []vec.Vec2
				if rn.astarEnv != nil && len(rn.astarEnv.classes) > 0 {
					if spurCI >= len(rn.astarEnv.classes) {
						spurCI = len(rn.astarEnv.classes) - 1
					}
					if routed, _, okR := rn.astarEnv.route(center, targetPt, spurCI); okR && len(routed) >= 2 {
						pts = gmResamplePolyline(gmFilletPolyline(gmSimplifyRoadDry(routed, gt, simpEps), filletR, filletSteps), 4.0)
					}
				}
				if len(pts) < 2 && gmChordMostlyDry(center, targetPt, gt) {
					pts = gmResamplePolyline([]vec.Vec2{center, targetPt}, 4.0)
				}
				// Verify the spur stays strictly dry (no water/bridge crossings) and has a gradable elevation drop.
				spurOK := len(pts) >= 2
				polyLen := 0.0
				for i := 0; i < len(pts) && spurOK; i++ {
					if i > 0 {
						polyLen += pts[i].Dist(pts[i-1])
					}
					sx := clampInt(int(pts[i].X)/2, 0, gt.SW-1)
					sy := clampInt(int(pts[i].Y)/2, 0, gt.SH-1)
					if gt.LakeMask2u[sy*gt.SW+sx] > 0 || rn.BridgeMask2u[sy*gt.SW+sx] || gt.sampleHeight1u(pts[i].X, pts[i].Y) < gt.WaterLevel+0.15 {
						spurOK = false
					}
				}
				centerZ := gt.sampleHeight1u(center.X, center.Y)
				targetZ := gt.sampleHeight1u(targetPt.X, targetPt.Y)
				if spurOK && polyLen > 1.0 && math.Abs(centerZ-targetZ) > polyLen*(maxG*1.45)+1.8 {
					spurOK = false
				}
				if spurOK {
					spurIdx := len(rn.Roads)
					rn.Roads = append(rn.Roads, gmRoadPath{
						Tier:          int(maskVal),
						ClassID:       access,
						MaskCode:      maskVal,
						Points:        pts,
						HalfW:         halfW,
						MaxGrade:      maxG,
						MaxCutDepth:   maxC,
						MaxFillHeight: maxF,
						Surface:       surf,
						IsSpur:        true,
					})
					rn.gradeAndPaintSpur(gt, spurIdx, centerZ)
				} else {
					access = "none"
				}
			} else {
				access = "none"
			}
		}

		st.Enclaves = append(st.Enclaves, gmEnclave{
			Center:     center,
			ZoneID:     zID,
			RoadAccess: access,
			OnIsland:   onIsland,
		})
		switch access {
		case "none":
			st.EnclaveNone++
		case "gravel":
			st.EnclaveGravel++
		case "asphalt":
			st.EnclaveAsphalt++
		}
		return true
	}

	// First: if a large playable river-trunk island exists, seed a secluded outpost on it!
	for _, isl := range gh.Islands {
		if isl.Playable && isl.HalfLen >= 42.0 && rng.Float64() < 0.75 {
			spawnEnclave(isl.Center, "none", true)
			break
		}
	}

	// Find candidate secluded pockets away from hubs & roads across opposing flank halves.
	hq0 := zl.Zones[zl.HQ0].HubPos
	hq1 := zl.Zones[zl.HQ1].HubPos
	axis := hq1.Sub(hq0)
	if axis.LenSq() < 1.0 {
		axis = vec.V2(1, 0)
	} else {
		axis = axis.Norm()
	}
	midAxis := hq0.Lerp(hq1, 0.5)

	isSecludedDry := func(pt vec.Vec2) bool {
		if pt.X < 64 || pt.X > W-64 || pt.Y < 64 || pt.Y > H-64 {
			return false
		}
		sx := clampInt(int(pt.X)/2, 0, gt.SW-1)
		sy := clampInt(int(pt.Y)/2, 0, gt.SH-1)
		idx := sy*gt.SW + sx
		if gt.Surfaces[idx] == SurfWater || gt.WaterDist[idx] < 14.0 || rn.RoadMask2u[idx] != 0 {
			return false
		}
		if gt.sampleHeight1u(pt.X, pt.Y) < gt.WaterLevel+0.28 {
			return false
		}
		if gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(pt.X), int(pt.Y), 5) > cfg.MaxSlope*0.60 {
			return false
		}
		for _, z := range zl.Zones {
			if pt.Dist(z.HubPos) < 88.0 {
				return false
			}
		}
		for _, enc := range st.Enclaves {
			if pt.Dist(enc.Center) < 120.0 {
				return false
			}
		}
		return true
	}

	for pair := 0; pair < wantPairs; pair++ {
		access := rollAccess() // Matched pair shares identical road-access class for fairness!
		var pA, pB vec.Vec2
		foundA, foundB := false, false
		for tries := 0; tries < 90 && !foundA; tries++ {
			cand := vec.V2(rng.Range(68, W-68), rng.Range(68, H-68))
			if cand.Sub(midAxis).Dot(axis) > -20.0 {
				continue
			}
			if isSecludedDry(cand) {
				pA = cand
				foundA = true
			}
		}
		if !foundA {
			continue
		}
		// Search opposite half near the mirrored counterpart for competitive fairness.
		mirror := vec.V2(W-pA.X, H-pA.Y)
		for tries := 0; tries < 90 && !foundB; tries++ {
			rad := 25.0 + float64(tries)*2.4
			ang := rng.Range(0, 2*math.Pi)
			cand := mirror.Add(vec.V2(math.Cos(ang)*rad, math.Sin(ang)*rad))
			if cand.Sub(midAxis).Dot(axis) < 20.0 {
				continue
			}
			if isSecludedDry(cand) {
				pB = cand
				foundB = true
			}
		}
		if foundA && foundB {
			spawnEnclave(pA, access, false)
			spawnEnclave(pB, access, false)
		}
	}
}

// placeArtifactSpots places metadata-only Spots["artifact_N"] markers, prioritizing hidden enclaves
// first and filling remaining quota with quiet scenic terrace/overlook spots.
func (st *gmSettlements) placeArtifactSpots(zl *gmZoneLayout, gt *gmTerrain, rn *gmRoadNetwork, target int, cfg RefineConfig, rng *splitMixRNG) {
	placed := 0
	addSpot := func(pos vec.Vec2) {
		placed++
		st.Spots[fmt.Sprintf("artifact_%d", placed)] = pos
		st.Protected = append(st.Protected, gmBox2D{Center: pos, HalfW: 5.0, HalfH: 5.0})
	}

	// 1. Seed artifacts inside secluded/hidden enclaves first!
	for _, enc := range st.Enclaves {
		if placed >= target {
			break
		}
		spot := gmFindDryPadNear(enc.Center, vec.V2(1, 0), 8.0, 28.0, nil, gt, rn, st, cfg, 4.5, rng)
		addSpot(spot)
	}

	// 2. Fill remaining quota across quiet non-HQ zones.
	for tries := 0; tries < 120 && placed < target; tries++ {
		zi := rng.Intn(len(zl.Zones))
		z := zl.Zones[zi]
		if z.HomePlayer >= 0 {
			continue
		}
		pt := z.HubPos.Add(vec.V2(rng.Range(-95, 95), rng.Range(-95, 95)))
		if !gmInsideMap(pt, gt.W, gt.H, 42.0) || !gmPointInPoly(pt, z.Poly) {
			continue
		}
		if !gmIsSpotDryAndClear(pt, gt, rn, st, cfg, 5.0) {
			continue
		}
		tooClose := false
		for _, existing := range st.Spots {
			if existing.Dist(pt) < 85.0 {
				tooClose = true
				break
			}
		}
		if tooClose {
			continue
		}
		addSpot(pt)
	}
}

// --- Settlement Helpers ---

func gmFindDryPadNear(center, prefDir vec.Vec2, minR, maxR float64, poly []vec.Vec2, gt *gmTerrain, rn *gmRoadNetwork, st *gmSettlements, cfg RefineConfig, clearance float64, rng *splitMixRNG) vec.Vec2 {
	baseAng := math.Atan2(prefDir.Y, prefDir.X)
	for r := minR; r <= maxR; r += 4.5 {
		for k := 0; k < 16; k++ {
			ang := baseAng + float64(k)*(2.0*math.Pi/16.0)
			if k%2 == 1 {
				ang = baseAng - float64((k+1)/2)*(2.0*math.Pi/16.0)
			}
			pt := center.Add(vec.V2(math.Cos(ang)*r, math.Sin(ang)*r))
			if len(poly) >= 3 && !gmPointInPoly(pt, poly) {
				continue
			}
			if gmIsSpotDryAndClear(pt, gt, rn, st, cfg, clearance) {
				return pt
			}
		}
	}
	return center
}

// gmFindHQPadNear picks a dry reachable HQ pad on the HQ's terrace, nudged gently along prefDir*bias
// so Blue and Red early expansion rings start evenly balanced without leaving the natural terrace.
func gmFindHQPadNear(center, prefDir vec.Vec2, bias, minR, maxR float64, poly []vec.Vec2, gt *gmTerrain, rn *gmRoadNetwork, st *gmSettlements, cfg RefineConfig, clearance float64, gf *gmGeodesicField) vec.Vec2 {
	bestPt := center
	bestScore := math.Inf(1)
	found := false
	wantProj := bias * 24.0 // positive pulls toward early ring, negative pulls gently back

	for r := minR; r <= maxR; r += 5.0 {
		for k := 0; k < 16; k++ {
			ang := float64(k) * (2.0 * math.Pi / 16.0)
			pt := center.Add(vec.V2(math.Cos(ang)*r, math.Sin(ang)*r))
			if len(poly) >= 3 && !gmPointInPoly(pt, poly) {
				continue
			}
			if !gmIsSpotDryAndClear(pt, gt, rn, st, cfg, clearance) {
				continue
			}
			if gf != nil && !gf.IsReachable(pt) {
				continue
			}
			proj := pt.Sub(center).Dot(prefDir)
			sc := math.Abs(proj-wantProj) + 0.18*r
			if !found || sc < bestScore {
				bestScore = sc
				bestPt = pt
				found = true
			}
		}
	}
	if found {
		return bestPt
	}
	return gmFindDryPadNear(center, prefDir.Scale(-1), minR, maxR+10.0, poly, gt, rn, st, cfg, clearance, nil)
}

// gmFindBalancedFactoryPadNear selects a valid dry reachable factory pad inside poly whose exact
// post-road multi-class geodesic travel times (t0, t1) best match the paired target arrival times.
func gmFindBalancedFactoryPadNear(
	center vec.Vec2,
	minR, maxR float64,
	poly []vec.Vec2,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	cfg RefineConfig,
	clearance float64,
	gf *gmGeodesicField,
	side int,
	targetOwn, targetOpp float64,
) vec.Vec2 {
	bestPt := center
	bestScore := math.Inf(1)
	found := false

	for r := minR; r <= maxR; r += 5.5 {
		for k := 0; k < 16; k++ {
			ang := float64(k) * (2.0 * math.Pi / 16.0)
			pt := center.Add(vec.V2(math.Cos(ang)*r, math.Sin(ang)*r))
			if len(poly) >= 3 && !gmPointInPoly(pt, poly) {
				continue
			}
			if !gmIsSpotDryAndClear(pt, gt, rn, st, cfg, clearance) {
				continue
			}
			t0, t1, ok := gf.SamplePair(pt)
			if !ok {
				continue
			}
			var sc float64
			switch side {
			case 0: // Blue half factory
				sc = 2.4*math.Abs(t0-targetOwn) + 0.85*math.Abs(t1-targetOpp) + 0.14*r
				if t0 >= t1*0.92 {
					sc += 260.0 // preserve strict Blue half classification!
				}
			case 1: // Red half factory
				sc = 2.4*math.Abs(t1-targetOwn) + 0.85*math.Abs(t0-targetOpp) + 0.14*r
				if t1 >= t0*0.92 {
					sc += 260.0 // preserve strict Red half classification!
				}
			default: // Contested central factory
				sc = 3.0*math.Abs(t0-t1) + 0.12*r
				if t0 < t1*0.92 || t1 < t0*0.92 {
					sc += 180.0
				}
			}
			if !found || sc < bestScore {
				bestScore = sc
				bestPt = pt
				found = true
			}
		}
	}
	if found {
		return bestPt
	}
	return gmFindDryPadNear(center, vec.V2(1, 0), minR, maxR, poly, gt, rn, st, cfg, clearance, nil)
}

// gmFindBalancedFlagPadNear selects a valid dry reachable capture-flag pad inside poly whose exact
// post-road multi-class geodesic travel time best matches targetT (when targeted), while naturally
// staying near the town/crossroads hub and strictly rejecting unreachable cliff pockets.
func gmFindBalancedFlagPadNear(
	center, prefDir vec.Vec2,
	minR, maxR float64,
	poly []vec.Vec2,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	cfg RefineConfig,
	clearance float64,
	gf *gmGeodesicField,
	hasTarget bool,
	side int,
	targetT float64,
) (vec.Vec2, bool) {
	bestPt := center
	bestScore := math.Inf(1)
	found := false

	for r := minR; r <= maxR; r += 5.0 {
		for k := 0; k < 24; k++ {
			ang := float64(k) * (2.0 * math.Pi / 24.0)
			pt := center.Add(vec.V2(math.Cos(ang)*r, math.Sin(ang)*r))
			if len(poly) >= 3 && !gmPointInPoly(pt, poly) {
				continue
			}
			if !gmIsSpotDryAndClear(pt, gt, rn, st, cfg, clearance) {
				continue
			}
			t0, t1, ok := gf.SamplePair(pt)
			if !ok {
				continue
			}
			var sc float64
			if hasTarget {
				switch side {
				case 0:
					sc = 2.6*math.Abs(t0-targetT) + 0.35*r
				case 1:
					sc = 2.6*math.Abs(t1-targetT) + 0.35*r
				default:
					sc = 2.6*math.Abs(t0-t1) + 0.35*r
				}
			} else {
				// Non-targeted zone: prefer close to anchor and gently aligned with prefDir.
				sc = r - 0.15*pt.Sub(center).Dot(prefDir)
			}
			// Keep flags off active paved street carriageways so they sit cleanly on plazas/sidewalks!
			fcx := clampInt(int(pt.X)/2, 0, gt.SW-1)
			fcy := clampInt(int(pt.Y)/2, 0, gt.SH-1)
			if rn.RoadMask2u[fcy*gt.SW+fcx] == 1 {
				sc += 48.0
			}
			if !found || sc < bestScore {
				bestScore = sc
				bestPt = pt
				found = true
			}
		}
	}
	return bestPt, found
}

func gmIsSpotDryAndClear(pt vec.Vec2, gt *gmTerrain, rn *gmRoadNetwork, st *gmSettlements, cfg RefineConfig, clearance float64) bool {
	if !gmInsideMap(pt, gt.W, gt.H, clearance+14.0) {
		return false
	}
	probe := gmBox2D{Center: pt, HalfW: clearance, HalfH: clearance}
	for _, prot := range st.Protected {
		if probe.overlaps(prot, 2.5) {
			return false
		}
	}
	for _, b := range st.BuildingBoxes {
		if probe.overlaps(b, 6.0) {
			return false
		}
	}
	// Check 9 points across clearance disc.
	for dy := -1; dy <= 1; dy++ {
		for dx := -1; dx <= 1; dx++ {
			px := pt.X + float64(dx)*clearance*0.75
			py := pt.Y + float64(dy)*clearance*0.75
			sx := clampInt(int(px)/2, 0, gt.SW-1)
			sy := clampInt(int(py)/2, 0, gt.SH-1)
			idx := sy*gt.SW + sx
			if gt.Surfaces[idx] == SurfWater || gt.Surfaces[idx] == SurfLava || rn.BridgeMask2u[idx] {
				return false
			}
			if gt.sampleHeight1u(px, py) < gt.WaterLevel+0.22 {
				return false
			}
			if gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(px), int(py), 2) > cfg.MaxSlope*0.72 {
				return false
			}
		}
	}
	return true
}

func gmNearestRoadPoint(rn *gmRoadNetwork, pt vec.Vec2, maxDist float64) (vec.Vec2, bool) {
	bestD := maxDist
	var bestPt vec.Vec2
	found := false
	for _, rp := range rn.Roads {
		if rp.IsSpur {
			continue
		}
		for i := 0; i < len(rp.Points); i += 2 {
			if d := pt.Dist(rp.Points[i]); d < bestD {
				bestD = d
				bestPt = rp.Points[i]
				found = true
			}
		}
	}
	return bestPt, found
}

func gmFindZoneAt(zl *gmZoneLayout, pt vec.Vec2) int {
	for i, z := range zl.Zones {
		if gmPointInPoly(pt, z.Poly) {
			return i
		}
	}
	bestI := 0
	bestD := math.Inf(1)
	for i, z := range zl.Zones {
		if d := pt.DistSq(z.HubPos); d < bestD {
			bestD = d
			bestI = i
		}
	}
	return bestI
}

func gmSignNZ(v int) float64 {
	if v < 0 {
		return -1
	}
	return 1
}

// gmPointInPoly runs an even-odd ray-cast test for any simple 2D polygon.
func gmPointInPoly(p vec.Vec2, poly []vec.Vec2) bool {
	n := len(poly)
	if n < 3 {
		return false
	}
	inside := false
	j := n - 1
	for i := 0; i < n; i++ {
		pi, pj := poly[i], poly[j]
		if ((pi.Y > p.Y) != (pj.Y > p.Y)) &&
			(p.X < (pj.X-pi.X)*(p.Y-pi.Y)/(pj.Y-pi.Y+1e-12)+pi.X) {
			inside = !inside
		}
		j = i
	}
	return inside
}
