package mapgen

import (
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// gmFacilityModuleTemplate defines one sub-building slot inside a multi-building facility complex.
type gmFacilityModuleTemplate struct {
	TypeKey       string
	HalfW, HalfH  float64
	CanSpawnUnits bool
	Weight        float64
	NeedApron     bool
}

// gmFacilityRecipe returns the building module template(s) for a planned sector facility at +33%
// linear footprint scale. Factories, local Power Supplies, Radars, and Repair Facilities are 1
// larger building; Standalone Power Plants use 2-3 buildings (Turbines + Cooling Towers).
func gmFacilityRecipe(fp gmSectorFacilityPlan) []gmFacilityModuleTemplate {
	switch fp.Kind {
	case mapfmt.FacilityVehicleFactory:
		return []gmFacilityModuleTemplate{
			{TypeKey: "factory", HalfW: 7.2, HalfH: 6.2, CanSpawnUnits: true, Weight: 1.0, NeedApron: true},
		}
	case mapfmt.FacilityRobotFactory:
		return []gmFacilityModuleTemplate{
			{TypeKey: "robot_factory", HalfW: 5.8, HalfH: 5.4, CanSpawnUnits: true, Weight: 1.0, NeedApron: true},
		}
	case mapfmt.FacilityPowerStation:
		if !fp.Standalone || fp.Modules <= 1 {
			return []gmFacilityModuleTemplate{
				{TypeKey: "power_generator", HalfW: 8.0, HalfH: 6.6, Weight: 1.0},
			}
		}
		out := []gmFacilityModuleTemplate{
			{TypeKey: "power_generator", HalfW: 8.0, HalfH: 6.6, Weight: 1.0},
			{TypeKey: "power_cooling_tower", HalfW: 7.3, HalfH: 7.3, Weight: 1.0},
		}
		if fp.Modules >= 3 {
			out = append(out, gmFacilityModuleTemplate{TypeKey: "power_generator", HalfW: 8.0, HalfH: 6.6, Weight: 1.0})
		}
		return out
	case mapfmt.FacilityRadar:
		return []gmFacilityModuleTemplate{
			{TypeKey: "radar_array", HalfW: 6.5, HalfH: 6.5, Weight: 1.0},
		}
	case mapfmt.FacilityRepair:
		return []gmFacilityModuleTemplate{
			{TypeKey: "repair_bay", HalfW: 7.5, HalfH: 7.1, Weight: 1.0, NeedApron: true},
		}
	default:
		return nil
	}
}

// gmPlaceSectorFacility seats one planned facility (1 building, or 2-3 buildings for a Standalone
// Power Plant) anchored either directly at anchorPos (isPrimary == true) or at the cleanest nearby
// pad around anchorPos (isPrimary == false) while enforcing full >= 14.5u XL vehicle clearance
// between EVERY pair of buildings in the sector.
func gmPlaceSectorFacility(
	facID int,
	fp gmSectorFacilityPlan,
	anchorPos vec.Vec2,
	isPrimary bool,
	apronDir vec.Vec2,
	plan *gmDistrictPlan,
	z gmZone,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	gf *gmGeodesicField,
	cfg RefineConfig,
	p GenerateParams,
	canPlaceBox func(gmBox2D, bool, float64) bool,
	paintBuildingPad func(gmBox2D, string),
	rng *splitMixRNG,
) mapfmt.FacilitySpec {
	recipe := gmFacilityRecipe(fp)
	spec := mapfmt.FacilitySpec{
		ID:          facID,
		Kind:        fp.Kind,
		SectorID:    z.ID,
		PowerOutput: fp.PowerOutput,
		Standalone:  fp.Standalone,
	}
	if len(recipe) == 0 {
		return spec
	}

	u := vec.V2(math.Cos(plan.AxisAngle), math.Sin(plan.AxisAngle))
	v := vec.V2(-math.Sin(plan.AxisAngle), math.Cos(plan.AxisAngle))
	var placedBoxes []gmBox2D

	commitModule := func(tpl gmFacilityModuleTemplate, pos vec.Vec2) {
		// Structures spawn at Angle: 0 in sim/structures.go; match exact axis-aligned box for XL clearance!
		box := gmBox2D{Center: pos, HalfW: tpl.HalfW + 0.5, HalfH: tpl.HalfH + 0.5, Angle: 0}
		paintBuildingPad(box, "building")
		st.BuildingBoxes = append(st.BuildingBoxes, box)
		st.Protected = append(st.Protected, box)
		if tpl.NeedApron {
			ad := apronDir
			if ad.LenSq() < 0.1 {
				ad = vec.V2(1, 0)
			}
			apronBox := gmBox2D{Center: pos.Add(ad.Scale(15.5)), HalfW: 10.5, HalfH: 10.5, Angle: 0}
			st.Protected = append(st.Protected, apronBox)
		}
		plan.ZoneBuildings = append(plan.ZoneBuildings, box)
		placedBoxes = append(placedBoxes, box)
		spec.Modules = append(spec.Modules, mapfmt.FacilityModuleSpec{
			TypeKey:       tpl.TypeKey,
			Pos:           pos,
			Angle:         0,
			CanSpawnUnits: tpl.CanSpawnUnits,
			Weight:        tpl.Weight,
		})
	}

	// Spacing tuned for +33% linear footprints (HalfW 6.5..8.0) + >=14.5u XL clearance => >=34u centers!
	findYardSpot := func(origin vec.Vec2, tpl gmFacilityModuleTemplate, maxR float64) (vec.Vec2, bool) {
		orthOffsets := []vec.Vec2{
			u.Scale(36.0), u.Scale(-36.0), v.Scale(36.0), v.Scale(-36.0),
			u.Scale(42.0), u.Scale(-42.0), v.Scale(42.0), v.Scale(-42.0),
			u.Scale(34.0).Add(v.Scale(34.0)), u.Scale(-34.0).Add(v.Scale(34.0)),
			u.Scale(34.0).Add(v.Scale(-34.0)), u.Scale(-34.0).Add(v.Scale(-34.0)),
		}
		startOff := rng.Intn(len(orthOffsets))
		for k := 0; k < len(orthOffsets); k++ {
			pt := origin.Add(orthOffsets[(startOff+k)%len(orthOffsets)])
			if len(z.Poly) >= 3 && !gmPointInPoly(pt, z.Poly) {
				continue
			}
			cand := gmBox2D{Center: pt, HalfW: tpl.HalfW + 0.5, HalfH: tpl.HalfH + 0.5, Angle: 0}
			if !canPlaceBox(cand, false, 14.5) {
				continue
			}
			if gf != nil && !gf.IsReachable(pt) {
				continue
			}
			return pt, true
		}
		for r := 35.0; r <= maxR; r += 6.0 {
			for k := 0; k < 16; k++ {
				ang := plan.AxisAngle + float64(k)*(2.0*math.Pi/16.0)
				pt := origin.Add(vec.V2(math.Cos(ang)*r, math.Sin(ang)*r))
				if len(z.Poly) >= 3 && !gmPointInPoly(pt, z.Poly) {
					continue
				}
				cand := gmBox2D{Center: pt, HalfW: tpl.HalfW + 0.5, HalfH: tpl.HalfH + 0.5, Angle: 0}
				if !canPlaceBox(cand, false, 14.5) {
					continue
				}
				if gf != nil && !gf.IsReachable(pt) {
					continue
				}
				return pt, true
			}
		}
		return vec.Vec2{}, false
	}

	// Module 0: anchored directly on anchorPos if primary, else placed on a nearby cleared yard pad
	// (falling back to a wider sector-hub search on tight alpine terraces so paired power/support never drops).
	basePos := anchorPos
	if isPrimary {
		commitModule(recipe[0], anchorPos)
	} else {
		pt, ok := findYardSpot(anchorPos, recipe[0], 88.0)
		if !ok {
			pt, ok = findYardSpot(z.HubPos, recipe[0], 104.0)
		}
		if !ok {
			return spec
		}
		basePos = pt
		commitModule(recipe[0], pt)
	}

	// Sibling modules 1..N-1 (used for Standalone Multi-Building Power Plants):
	for mi := 1; mi < len(recipe); mi++ {
		if pt, ok := findYardSpot(basePos, recipe[mi], 66.0); ok {
			commitModule(recipe[mi], pt)
		}
	}

	// Unite sibling modules (or link co-located facilities to the primary yard) with paved aprons.
	if len(placedBoxes) > 1 {
		for i := 1; i < len(placedBoxes); i++ {
			gmPaintFrontageConnector(gt, rn, placedBoxes[i], placedBoxes[0].Center, "building", p.Vegetation)
		}
	} else if !isPrimary && len(placedBoxes) == 1 && !(fp.Kind == mapfmt.FacilityRadar && fp.Standalone) {
		gmPaintFrontageConnector(gt, rn, placedBoxes[0], anchorPos, "building", p.Vegetation)
	}
	return spec
}

// gmDistrictKind classifies a zone's urban role for cohesive street-grid, frontage, plaza,
// and industrial-cluster composition.
type gmDistrictKind int

const (
	gmDistrictWilderness gmDistrictKind = iota
	gmDistrictOutpost                   // 1-2 building roadside depot / checkpoint
	gmDistrictTown                      // 3+ building commercial / civic abandoned district
	gmDistrictFactory                   // multi-building industrial plant centered on a capturable Factory
	gmDistrictHQ                        // fortified HQ command complex
)

// gmStreetRay describes an actual arterial/gravel road leg or candidate local town street
// radiating from or passing through a settlement hub.
type gmStreetRay struct {
	Origin     vec.Vec2   // anchor inside/near the district
	Dir        vec.Vec2   // unit direction along the street
	Angle      float64    // atan2(Dir.Y, Dir.X)
	HalfW      float64    // half carriageway width
	Tier       int        // 1 = paved arterial/town street, 2 = gravel
	IsLocal    bool       // true for Stage-8 local town streets / factory service spurs
	VirtualIdx int        // index into gmDistrictPlan.VirtualStreets, or -1 for existing arterial roads
	Points     []vec.Vec2 // sampled centerline points starting at Origin
}

// gmVirtualStreet is a validated local street corridor planned before building placement and
// committed, trimmed to the farthest fronting building, graded, and painted only if actually used.
type gmVirtualStreet struct {
	Start       vec.Vec2
	Dir         vec.Vec2
	ValidLen    float64
	HalfW       float64
	Surface     uint8
	MaskCode    uint8
	ZoneID      int
	MustKeep    bool    // true for offset Factory/HQ service connectors
	UsedCount   int     // number of placed buildings fronting this corridor
	MaxUsedDist float64 // farthest along-street coordinate used by a placed building
}

func (vs gmVirtualStreet) overlapsBox(box gmBox2D, pad float64) bool {
	if vs.ValidLen < 1.0 {
		return false
	}
	end := vs.Start.Add(vs.Dir.Scale(vs.ValidLen))
	mid := vs.Start.Lerp(end, 0.5)
	corridor := gmBox2D{
		Center: mid,
		HalfW:  vs.ValidLen*0.5 + 1.0,
		HalfH:  vs.HalfW + pad,
		Angle:  math.Atan2(vs.Dir.Y, vs.Dir.X),
	}
	return corridor.overlaps(box, 0.0)
}

// gmDistrictPlan holds the analyzed street frame, virtual local streets, and placed footprints for one zone.
type gmDistrictPlan struct {
	ZoneID         int
	Kind           gmDistrictKind
	Hub            vec.Vec2
	AxisAngle      float64
	HasRoundabout  bool
	Roundabout     gmRoundabout
	Streets        []gmStreetRay
	VirtualStreets []gmVirtualStreet
	PlazaCenter    vec.Vec2
	PlazaRadius    float64
	FactoryPos     vec.Vec2
	HQPos          vec.Vec2
	ApronDir       vec.Vec2
	ZoneBuildings  []gmBox2D
}

// gmParcelSlot is one street-aligned or courtyard-aligned candidate building lot.
type gmParcelSlot struct {
	Pos         vec.Vec2
	FaceAngle   float64  // facade angle strictly parallel to fronting street or block axis
	FrontAnchor vec.Vec2 // nearest point on fronting street / plaza edge for sidewalk connection
	HasFront    bool
	VirtualIdx  int     // index into plan.VirtualStreets if fronting a virtual local street, else -1
	AlongDist   float64 // distance along that virtual street (used to trim dead-end stubs!)
	Role        int     // 0=gatehouse, 1=primary street frontage, 2=local street / roundabout, 3=factory wing / courtyard
	Prio        float64 // lower sorts first
}

// gmAnalyzeZoneStreets extracts actual road legs meeting or passing through a zone's hub and
// derives a clean 4-fold orthogonal district axis so towns, roundabouts, factories, and outposts
// always align coherently to the real road geometry.
func gmAnalyzeZoneStreets(
	zi int,
	z gmZone,
	rn *gmRoadNetwork,
	crByZone map[int]gmCrossroad,
	rbByZone map[int]gmRoundabout,
	rng *splitMixRNG,
) gmDistrictPlan {
	plan := gmDistrictPlan{
		ZoneID: zi,
		Hub:    z.HubPos,
	}
	if rb, ok := rbByZone[zi]; ok {
		plan.HasRoundabout = true
		plan.Roundabout = rb
	}

	// Scan all existing Stage-7 road polylines for legs approaching or traversing z.HubPos.
	for _, rp := range rn.Roads {
		if len(rp.Points) < 2 {
			continue
		}
		bestIdx := -1
		bestD := 44.0
		for i, pt := range rp.Points {
			if d := pt.Dist(z.HubPos); d < bestD {
				bestD = d
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			continue
		}
		extractRay := func(step int) {
			pts := make([]vec.Vec2, 0, 28)
			pts = append(pts, rp.Points[bestIdx])
			acc := 0.0
			for idx := bestIdx + step; idx >= 0 && idx < len(rp.Points); idx += step {
				seg := rp.Points[idx].Dist(rp.Points[idx-step])
				acc += seg
				pts = append(pts, rp.Points[idx])
				if acc >= 108.0 {
					break
				}
			}
			if len(pts) < 3 || acc < 22.0 {
				return
			}
			probe := pts[len(pts)-1]
			pAcc := 0.0
			for k := 1; k < len(pts); k++ {
				pAcc += pts[k].Dist(pts[k-1])
				if pAcc >= 24.0 {
					probe = pts[k]
					break
				}
			}
			d := probe.Sub(pts[0])
			if d.LenSq() < 16.0 {
				return
			}
			dir := d.Norm()
			ang := math.Atan2(dir.Y, dir.X)
			// Deduplicate nearly-collinear rays within 28 degrees (preferring paved Tier 1).
			cosDup := math.Cos(28.0 * math.Pi / 180.0)
			for i := range plan.Streets {
				if plan.Streets[i].Dir.Dot(dir) >= cosDup {
					if rp.Tier < plan.Streets[i].Tier {
						plan.Streets[i] = gmStreetRay{
							Origin:     pts[0],
							Dir:        dir,
							Angle:      ang,
							HalfW:      rp.HalfW,
							Tier:       rp.Tier,
							VirtualIdx: -1,
							Points:     pts,
						}
					}
					return
				}
			}
			plan.Streets = append(plan.Streets, gmStreetRay{
				Origin:     pts[0],
				Dir:        dir,
				Angle:      ang,
				HalfW:      rp.HalfW,
				Tier:       rp.Tier,
				VirtualIdx: -1,
				Points:     pts,
			})
		}
		extractRay(1)
		extractRay(-1)
	}

	// Determine canonical 4-fold orthogonal district axis from crossroads or actual road rays.
	if cr, ok := crByZone[zi]; ok {
		plan.AxisAngle = cr.AxisAngle
	} else if len(plan.Streets) > 0 {
		var sx, sy float64
		for _, sr := range plan.Streets {
			w := 1.0
			if sr.Tier <= 1 {
				w = 1.8
			}
			sx += w * math.Cos(4.0*sr.Angle)
			sy += w * math.Sin(4.0*sr.Angle)
		}
		if sx*sx+sy*sy > 1e-6 {
			ax := 0.25 * math.Atan2(sy, sx)
			if math.Abs(ax) < 11.0*math.Pi/180.0 {
				ax = 0.0
			}
			plan.AxisAngle = ax
		}
	} else {
		plan.AxisAngle = rng.Range(-0.28, 0.28)
	}

	return plan
}

// gmValidateVirtualStreet verifies and clips a proposed local town street corridor onto dry,
// gentle, bridge-free terrain inside the zone without painting or modifying terrain yet.
func gmValidateVirtualStreet(
	start, end vec.Vec2,
	halfW float64,
	surface uint8,
	maskCode uint8,
	z gmZone,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	cfg RefineConfig,
	minLen float64,
	allowClipEnd bool,
	mustKeep bool,
) (gmVirtualStreet, gmStreetRay, bool) {
	delta := end.Sub(start)
	fullLen := delta.Len()
	if fullLen < minLen {
		return gmVirtualStreet{}, gmStreetRay{}, false
	}
	dir := delta.Scale(1.0 / fullLen)
	perp := vec.V2(-dir.Y, dir.X)

	const step = 4.0
	nSteps := int(math.Floor(fullLen / step))
	validLen := 0.0
	startZ := gt.sampleHeight1u(start.X, start.Y)
	maxSl := cfg.MaxSlope * 0.54
	if maxSl < 0.24 {
		maxSl = 0.24
	}

	for s := 1; s <= nSteps; s++ {
		dist := float64(s) * step
		pt := start.Add(dir.Scale(dist))
		if !gmInsideMap(pt, gt.W, gt.H, 28.0) {
			break
		}
		if len(z.Poly) >= 3 && !gmPointInPoly(pt, z.Poly) {
			break
		}
		ok := true
		for _, lat := range [3]float64{-halfW - 2.0, 0.0, halfW + 2.0} {
			sp := pt.Add(perp.Scale(lat))
			if !gmInsideMap(sp, gt.W, gt.H, 24.0) {
				ok = false
				break
			}
			cx := clampInt(int(sp.X)/2, 0, gt.SW-1)
			cy := clampInt(int(sp.Y)/2, 0, gt.SH-1)
			idx := cy*gt.SW + cx
			if gt.Surfaces[idx] == SurfWater || gt.Surfaces[idx] == SurfLava ||
				gt.LakeMask2u[idx] > 0 || gt.WaterDist[idx] < 10.0 || rn.BridgeMask2u[idx] {
				ok = false
				break
			}
			if gt.sampleHeight1u(sp.X, sp.Y) < gt.WaterLevel+0.35 {
				ok = false
				break
			}
			if gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(sp.X), int(sp.Y), 2) > maxSl {
				ok = false
				break
			}
		}
		if !ok {
			break
		}
		if dist > 12.0 {
			probe := gmBox2D{Center: pt, HalfW: halfW + 1.0, HalfH: halfW + 1.0}
			hit := false
			for _, bb := range st.BuildingBoxes {
				if probe.overlaps(bb, 2.0) {
					hit = true
					break
				}
			}
			if !hit {
				for _, rb := range rn.Roundabouts {
					if pt.Dist(rb.Center) < rb.OuterR+halfW+2.0 {
						hit = true
						break
					}
				}
			}
			if hit {
				break
			}
		}
		curZ := gt.sampleHeight1u(pt.X, pt.Y)
		if math.Abs(curZ-startZ) > dist*0.088+0.65 {
			break
		}
		validLen = dist
	}

	if !allowClipEnd && validLen < fullLen-step {
		return gmVirtualStreet{}, gmStreetRay{}, false
	}
	if validLen < minLen {
		return gmVirtualStreet{}, gmStreetRay{}, false
	}

	finalEnd := start.Add(dir.Scale(validLen))
	pts := gmResamplePolyline([]vec.Vec2{start, finalEnd}, 4.0)
	if len(pts) < 3 {
		return gmVirtualStreet{}, gmStreetRay{}, false
	}

	tier := 1
	if surface == SurfGravelRoad {
		tier = 2
	}
	vs := gmVirtualStreet{
		Start:    start,
		Dir:      dir,
		ValidLen: validLen,
		HalfW:    halfW,
		Surface:  surface,
		MaskCode: maskCode,
		ZoneID:   z.ID,
		MustKeep: mustKeep,
	}
	sr := gmStreetRay{
		Origin:  start,
		Dir:     dir,
		Angle:   math.Atan2(dir.Y, dir.X),
		HalfW:   halfW,
		Tier:    tier,
		IsLocal: true,
		Points:  pts,
	}
	return vs, sr, true
}

// gmPlanVirtualLocalStreets proposes validated local town avenues, perpendicular block cross-streets,
// and offset Factory/HQ service connectors. Streets are only committed & painted AFTER buildings are
// placed, trimmed to the farthest used frontage so zero bare dead-end stubs ever poke into meadow.
func gmPlanVirtualLocalStreets(
	plan *gmDistrictPlan,
	z gmZone,
	targetBuildings int,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	p GenerateParams,
	cfg RefineConfig,
	rng *splitMixRNG,
) {
	u := vec.V2(math.Cos(plan.AxisAngle), math.Sin(plan.AxisAngle))
	v := vec.V2(-math.Sin(plan.AxisAngle), math.Cos(plan.AxisAngle))

	addVirtual := func(vs gmVirtualStreet, sr gmStreetRay) {
		vIdx := len(plan.VirtualStreets)
		sr.VirtualIdx = vIdx
		plan.VirtualStreets = append(plan.VirtualStreets, vs)
		plan.Streets = append(plan.Streets, sr)
	}

	// Choose paved asphalt vs. gravel service lanes cleanly from RoadAmount so low-road maps
	// stay decoupled from CityAmount.
	streetSurf := uint8(SurfRoad)
	streetMask := uint8(1)
	streetHalfW := 4.8
	if p.RoadAmount < 0.25 {
		streetSurf = SurfGravelRoad
		streetMask = 2
		streetHalfW = 4.4
	}

	// 1. Offset Factory or HQ service connector: only build a service lane if the structure's
	//    front yard edge is genuinely separated (>= 22u) from the nearest existing road!
	if (plan.Kind == gmDistrictFactory || plan.Kind == gmDistrictHQ) && plan.ApronDir.LenSq() > 0.1 && p.RoadAmount >= 0.05 {
		anchor := plan.FactoryPos
		if plan.Kind == gmDistrictHQ {
			anchor = plan.HQPos
		}
		yardEdge := anchor.Add(plan.ApronDir.Scale(17.0))
		target, hasRoad := gmNearestRoadPoint(rn, yardEdge, 92.0)
		if !hasRoad && yardEdge.Dist(plan.Hub) <= 84.0 {
			target = plan.Hub
			hasRoad = true
		}
		if hasRoad && yardEdge.Dist(target) >= 22.0 {
			if plan.HasRoundabout && target.Dist(plan.Roundabout.Center) < plan.Roundabout.OuterR+2.0 {
				outDir := yardEdge.Sub(plan.Roundabout.Center)
				if outDir.LenSq() > 1.0 {
					target = plan.Roundabout.Center.Add(outDir.Norm().Scale(plan.Roundabout.OuterR - 1.5))
				}
			}
			connW := streetHalfW + 0.4
			if vs, sr, ok := gmValidateVirtualStreet(yardEdge, target, connW, streetSurf, streetMask, z, gt, rn, st, cfg, 20.0, false, true); ok {
				addVirtual(vs, sr)
			}
		}
	}

	// Only multi-building towns and factory complexes propose internal block streets.
	if p.RoadAmount < 0.05 || (plan.Kind != gmDistrictTown && plan.Kind != gmDistrictFactory) {
		return
	}
	if targetBuildings < 3 && plan.Kind != gmDistrictFactory {
		return
	}

	hasRayNear := func(dir vec.Vec2, angleDeg float64) bool {
		cosThresh := math.Cos(angleDeg * math.Pi / 180.0)
		for _, sr := range plan.Streets {
			if sr.Origin.Dist(plan.Hub) < 28.0 && sr.Dir.Dot(dir) >= cosThresh {
				return true
			}
		}
		return false
	}

	// 2. Non-roundabout town/factory center: propose 1-2 missing orthogonal crossroad arms.
	if !plan.HasRoundabout {
		cardinals := [4]vec.Vec2{u, u.Scale(-1), v, v.Scale(-1)}
		startIdx := rng.Intn(4)
		wantArms := 1
		if targetBuildings >= 4 || plan.Kind == gmDistrictFactory {
			wantArms = 2
		}
		addedArms := 0
		for k := 0; k < 4 && addedArms < wantArms; k++ {
			cDir := cardinals[(startIdx+k)%4]
			if hasRayNear(cDir, 34.0) {
				continue
			}
			armLen := vec.Lerp(48.0, 70.0, vec.Clamp(float64(targetBuildings-2)/5.0, 0, 1))
			if plan.Kind == gmDistrictFactory {
				toFac := plan.FactoryPos.Sub(plan.Hub)
				if toFac.LenSq() > 16.0 && toFac.Norm().Dot(cDir) < -0.5 && addedArms == 0 {
					continue
				}
			}
			if vs, sr, ok := gmValidateVirtualStreet(plan.Hub, plan.Hub.Add(cDir.Scale(armLen)), streetHalfW, streetSurf, streetMask, z, gt, rn, st, cfg, 28.0, true, false); ok {
				addVirtual(vs, sr)
				addedArms++
			}
		}

		// 3. Larger towns (>= 5 buildings) & large factory districts: propose 1-2 perpendicular block
		//    cross-streets branching cleanly at 90 degrees off a main arterial street ~38u out from hub.
		if targetBuildings >= 5 || (plan.Kind == gmDistrictFactory && targetBuildings >= 4) {
			maxCross := 1
			if targetBuildings >= 7 {
				maxCross = 2
			}
			addedCross := 0
			baseRays := append([]gmStreetRay(nil), plan.Streets...)
			for _, sr := range baseRays {
				if addedCross >= maxCross {
					break
				}
				if sr.IsLocal || sr.Origin.Dist(plan.Hub) > 22.0 {
					continue // branch cross-streets off guaranteed arterial roads so they never float if a virtual arm is dropped!
				}
				anchor, dirAt, ok := gmSampleRayAtDist(sr, 38.0)
				if !ok {
					continue
				}
				perp := vec.V2(-dirAt.Y, dirAt.X)
				sideOrder := [2]float64{1, -1}
				if rng.Float64() < 0.5 {
					sideOrder = [2]float64{-1, 1}
				}
				for _, sgn := range sideOrder {
					if addedCross >= maxCross {
						break
					}
					cDir := perp.Scale(sgn)
					crossLen := rng.Range(40.0, 54.0)
					if vs, csr, okC := gmValidateVirtualStreet(anchor, anchor.Add(cDir.Scale(crossLen)), streetHalfW*0.92, streetSurf, streetMask, z, gt, rn, st, cfg, 26.0, true, false); okC {
						addVirtual(vs, csr)
						addedCross++
					}
				}
			}
		}
	} else if targetBuildings >= 4 {
		// Roundabout town: propose 1 tangential service street off an incoming arterial ~44u out.
		baseRays := append([]gmStreetRay(nil), plan.Streets...)
		for _, sr := range baseRays {
			if sr.IsLocal {
				continue
			}
			anchor, dirAt, ok := gmSampleRayAtDist(sr, plan.Roundabout.OuterR+22.0)
			if !ok {
				continue
			}
			perp := vec.V2(-dirAt.Y, dirAt.X)
			sgn := 1.0
			if rng.Float64() < 0.5 {
				sgn = -1.0
			}
			if vs, csr, okC := gmValidateVirtualStreet(anchor, anchor.Add(perp.Scale(sgn*44.0)), streetHalfW*0.92, streetSurf, streetMask, z, gt, rn, st, cfg, 26.0, true, false); okC {
				addVirtual(vs, csr)
				break
			}
		}
	}
}

// gmCommitUsedLocalStreets grades and paints ONLY virtual local streets that actually serve placed
// buildings (or offset Factory/HQ connectors), trimming every street neatly past its farthest building
// so zero empty dead-end asphalt stubs ever protrude into open countryside.
func gmCommitUsedLocalStreets(plan *gmDistrictPlan, gt *gmTerrain, rn *gmRoadNetwork, st *gmSettlements) {
	for i := range plan.VirtualStreets {
		vs := plan.VirtualStreets[i]
		if !vs.MustKeep && vs.UsedCount == 0 {
			continue
		}
		finalLen := vs.ValidLen
		if !vs.MustKeep {
			// End neatly ~6u past the farthest fronting building's edge (minimum 20u so T-junctions look crisp).
			finalLen = vec.Clamp(vs.MaxUsedDist, 20.0, vs.ValidLen)
		}
		if finalLen < 16.0 {
			continue
		}
		end := vs.Start.Add(vs.Dir.Scale(finalLen))
		pts := gmResamplePolyline([]vec.Vec2{vs.Start, end}, 4.0)
		if len(pts) < 3 {
			continue
		}
		tier := 1
		maxGrade, maxCut, maxFill := 0.095, 3.0, 1.15
		classID := "town_street"
		if vs.Surface == SurfGravelRoad {
			tier = 2
			maxGrade, maxCut, maxFill = 0.13, 2.4, 1.0
			classID = "gravel"
		}
		roadIdx := len(rn.Roads)
		rn.Roads = append(rn.Roads, gmRoadPath{
			Tier:          tier,
			ClassID:       classID,
			MaskCode:      vs.MaskCode,
			Points:        pts,
			HalfW:         vs.HalfW,
			MaxGrade:      maxGrade,
			MaxCutDepth:   maxCut,
			MaxFillHeight: maxFill,
			Surface:       vs.Surface,
			FromZone:      vs.ZoneID,
			ToZone:        vs.ZoneID,
			IsSpur:        true,
		})
		rn.gradeAndPaintLocalStreet(gt, roadIdx)
		st.LocalStreets++
	}
}

// gmSampleRayAtDist returns the interpolated point and unit tangent at arc-length dist along sr.
func gmSampleRayAtDist(sr gmStreetRay, dist float64) (vec.Vec2, vec.Vec2, bool) {
	if len(sr.Points) < 2 {
		return vec.Vec2{}, vec.Vec2{}, false
	}
	acc := 0.0
	for i := 1; i < len(sr.Points); i++ {
		a, b := sr.Points[i-1], sr.Points[i]
		seg := a.Dist(b)
		if seg < 1e-4 {
			continue
		}
		if acc+seg >= dist {
			t := (dist - acc) / seg
			return a.Lerp(b, t), b.Sub(a).Scale(1.0 / seg), true
		}
		acc += seg
	}
	return vec.Vec2{}, vec.Vec2{}, false
}

// gmPaintDistrictPlazaAndYard paints cohesive oriented concrete/weathered-asphalt civic plazas,
// industrial factory yards, and outpost turnaround pads (never floating raw blobs disconnected
// from the actual structures).
func gmPaintDistrictPlazaAndYard(
	plan *gmDistrictPlan,
	targetBuildings int,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	p GenerateParams,
	rng *splitMixRNG,
) {
	switch plan.Kind {
	case gmDistrictFactory:
		yardCenter := plan.FactoryPos.Add(plan.ApronDir.Scale(9.0))
		plan.PlazaCenter = yardCenter
		plan.PlazaRadius = 24.0
		gmPaintOrientedYard(gt, rn, yardCenter, 24.0, 21.0, plan.AxisAngle, SurfConcrete, p.Vegetation, p.WreckAmount, rng)
		if !plan.HasRoundabout && plan.Hub.Dist(yardCenter) > 14.0 && plan.Hub.Dist(yardCenter) < 62.0 {
			gmPaintOrientedYard(gt, rn, plan.Hub, 16.0, 16.0, plan.AxisAngle, SurfConcrete, p.Vegetation, p.WreckAmount, rng)
		}

	case gmDistrictTown:
		if plan.HasRoundabout {
			plan.PlazaCenter = plan.Hub
			plan.PlazaRadius = plan.Roundabout.OuterR + 4.0
			return
		}
		plazaHW := vec.Lerp(16.0, 21.0, vec.Clamp(float64(targetBuildings-3)/5.0, 0, 1))
		plazaHH := plazaHW * rng.Range(0.86, 1.04)
		plan.PlazaCenter = plan.Hub
		plan.PlazaRadius = math.Max(plazaHW, plazaHH)
		gmPaintOrientedYard(gt, rn, plan.Hub, plazaHW, plazaHH, plan.AxisAngle, SurfConcrete, p.Vegetation, p.WreckAmount, rng)

	case gmDistrictOutpost:
		if !plan.HasRoundabout && (len(plan.Streets) > 0 || rng.Float64() < 0.65) {
			surf := uint8(SurfConcrete)
			if len(plan.Streets) > 0 && plan.Streets[0].Tier >= 2 && rng.Float64() < 0.55 {
				surf = SurfGravelRoad
			}
			plan.PlazaCenter = plan.Hub
			plan.PlazaRadius = 13.0
			gmPaintOrientedYard(gt, rn, plan.Hub, 13.0, 11.0, plan.AxisAngle, surf, p.Vegetation, p.WreckAmount, rng)
		}
	}
}

// gmPaintOrientedYard paints a gently flattened, chamfered rectangular concrete/asphalt yard
// with coherent low-frequency edge weathering (zero salt-and-pepper rubble speckles!).
func gmPaintOrientedYard(
	gt *gmTerrain,
	rn *gmRoadNetwork,
	center vec.Vec2,
	hw, hh, angle float64,
	surf uint8,
	vegetation, wreckAmount float64,
	rng *splitMixRNG,
) {
	maxR := math.Hypot(hw, hh)
	// Flatten gently only across non-road interior yard cells so yards never step or pinch adjacent graded roads!
	targetH := math.Max(gt.WaterLevel+0.38, gt.sampleHeight1u(center.X, center.Y))
	innerR := math.Max(hw, hh) * 0.52
	outerR := maxR + 8.0
	fx0 := clampInt(int(center.X-outerR), 0, gt.W-1)
	fx1 := clampInt(int(center.X+outerR), 0, gt.W-1)
	fy0 := clampInt(int(center.Y-outerR), 0, gt.H-1)
	fy1 := clampInt(int(center.Y+outerR), 0, gt.H-1)
	for fy := fy0; fy <= fy1; fy++ {
		sy := clampInt(fy/2, 0, gt.SH-1)
		row := fy * gt.W
		for fx := fx0; fx <= fx1; fx++ {
			sx := clampInt(fx/2, 0, gt.SW-1)
			sIdx := sy*gt.SW + sx
			if rn.RoadMask2u[sIdx] != 0 || rn.BridgeMask2u[sIdx] || gt.WaterDist[sIdx] < 6.0 {
				continue
			}
			cur := float64(gt.Heights[row+fx])
			if cur < gt.WaterLevel-0.10 {
				continue
			}
			d := math.Hypot(float64(fx)-center.X, float64(fy)-center.Y)
			if d >= outerR {
				continue
			}
			w := 1.0 - vec.Smoothstep(innerR, outerR, d)
			// Clamp height adjustment to <= 1.2m so hillside yards never carve cliff ledges next to roads!
			delta := vec.Clamp(targetH-cur, -1.2, 1.2)
			gt.Heights[row+fx] = float32(cur + delta*w*0.72)
		}
	}

	c, s := math.Cos(-angle), math.Sin(-angle)
	cx0 := clampInt(int(center.X-maxR-4)/2, 0, gt.SW-1)
	cx1 := clampInt(int(center.X+maxR+4)/2, 0, gt.SW-1)
	cy0 := clampInt(int(center.Y-maxR-4)/2, 0, gt.SH-1)
	cy1 := clampInt(int(center.Y+maxR+4)/2, 0, gt.SH-1)
	edgeReclaim := vec.Lerp(0.06, 0.24, vegetation)
	rubbleThresh := vec.Lerp(1.05, 0.54, vec.Clamp((wreckAmount-0.30)/0.70, 0, 1))

	for cy := cy0; cy <= cy1; cy++ {
		wy := float64(cy*2) + 1.0
		for cx := cx0; cx <= cx1; cx++ {
			idx := cy*gt.SW + cx
			if gt.Surfaces[idx] == SurfWater || gt.LakeMask2u[idx] > 0 || gt.WaterDist[idx] < 5.0 ||
				rn.BridgeMask2u[idx] || rn.RoadMask2u[idx] == 1 || rn.RoadMask2u[idx] == 3 {
				continue
			}
			wx := float64(cx*2) + 1.0
			if gt.sampleHeight1u(wx, wy) < gt.WaterLevel+0.20 {
				continue
			}
			dx := wx - center.X
			dy := wy - center.Y
			lx := math.Abs(dx*c - dy*s)
			ly := math.Abs(dx*s + dy*c)
			if lx > hw || ly > hh {
				continue
			}
			if lx/hw+ly/hh > 1.84 {
				continue
			}
			// Smooth coherent value-noise edge weathering (clumped grass intrusion along outer rim only).
			edge := math.Max(lx/hw, ly/hh)
			if edge > 0.80 {
				n := 0.5 + 0.5*ValueNoise2D(wx*0.14, wy*0.14, 0x77b1)
				if n < edgeReclaim*(edge-0.74)/0.26 {
					continue
				}
			}
			// Coherent weathered rubble patches only at elevated WreckAmount (never single-pixel speckles!).
			if wreckAmount > 0.35 && (0.5+0.5*ValueNoise2D(wx*0.09, wy*0.09, 0x91e3)) > rubbleThresh {
				gt.Surfaces[idx] = SurfRubble
				continue
			}
			gt.Surfaces[idx] = surf
		}
	}
}

// gmPaintFrontageConnector paints a crisp concrete sidewalk & loading apron directly from a
// placed building's footprint toward its fronting street or plaza, eliminating floating buildings.
func gmPaintFrontageConnector(
	gt *gmTerrain,
	rn *gmRoadNetwork,
	box gmBox2D,
	anchor vec.Vec2,
	obsType string,
	vegetation float64,
) {
	delta := anchor.Sub(box.Center)
	dist := delta.Len()
	if dist < 2.0 || dist > 38.0 {
		return
	}
	dir := delta.Scale(1.0 / dist)
	perp := vec.V2(-dir.Y, dir.X)
	halfW := vec.Clamp(math.Min(box.HalfW, box.HalfH)*0.78, 3.0, 5.2)
	surf := uint8(SurfConcrete)
	if obsType == "foundation" {
		surf = SurfRubble
	}

	steps := int(math.Ceil(dist / 2.0))
	for s := 0; s <= steps; s++ {
		t := float64(s) / float64(maxInt(1, steps))
		pt := box.Center.Lerp(anchor, t)
		for lat := -halfW; lat <= halfW; lat += 1.8 {
			sp := pt.Add(perp.Scale(lat))
			cx := clampInt(int(sp.X)/2, 0, gt.SW-1)
			cy := clampInt(int(sp.Y)/2, 0, gt.SH-1)
			idx := cy*gt.SW + cx
			if gt.Surfaces[idx] == SurfWater || gt.LakeMask2u[idx] > 0 || gt.WaterDist[idx] < 4.5 ||
				rn.BridgeMask2u[idx] || rn.RoadMask2u[idx] == 1 || rn.RoadMask2u[idx] == 3 {
				continue
			}
			if gt.sampleHeight1u(sp.X, sp.Y) < gt.WaterLevel+0.18 {
				continue
			}
			if obsType == "ruin" && (0.5+0.5*ValueNoise2D(sp.X*0.18, sp.Y*0.18, 0x3a19)) > 0.62 {
				gt.Surfaces[idx] = SurfRubble
			} else {
				gt.Surfaces[idx] = surf
			}
		}
	}
}

// gmBuildDistrictParcels constructs ordered street-frontage, roundabout-ring, factory-wing, and
// courtyard parcel slots tailored to the district's archetype and actual street geometry.
func gmBuildDistrictParcels(
	plan *gmDistrictPlan,
	z gmZone,
	targetBuildings int,
	rng *splitMixRNG,
) []gmParcelSlot {
	var slots []gmParcelSlot
	u := vec.V2(math.Cos(plan.AxisAngle), math.Sin(plan.AxisAngle))
	v := vec.V2(-math.Sin(plan.AxisAngle), math.Cos(plan.AxisAngle))

	// A. Factory-cluster intentional wings flanking the Factory (strictly sides & rear, never the rollout apron!).
	if plan.Kind == gmDistrictFactory {
		facFwd := plan.ApronDir
		if facFwd.LenSq() < 0.1 {
			facFwd = u
		}
		fAxis := u
		if math.Abs(facFwd.Dot(v)) > math.Abs(facFwd.Dot(u)) {
			fAxis = v
		}
		if fAxis.Dot(facFwd) < 0 {
			fAxis = fAxis.Scale(-1)
		}
		fRight := vec.V2(-fAxis.Y, fAxis.X)
		fAng := math.Atan2(fAxis.Y, fAxis.X)
		yardAnchor := plan.FactoryPos.Add(fAxis.Scale(10.0))

		wingOffsets := []struct {
			fwd, right float64
			angOff     float64
			prio       float64
		}{
			{4.0, 29.0, 0.0, 10.0},
			{4.0, -29.0, 0.0, 11.0},
			{-27.0, 14.0, math.Pi * 0.5, 16.0},
			{-27.0, -14.0, math.Pi * 0.5, 17.0},
			{31.0, 28.0, 0.0, 22.0},
			{31.0, -28.0, 0.0, 23.0},
			{-27.0, 40.0, 0.0, 30.0},
			{-27.0, -40.0, 0.0, 31.0},
		}
		for _, wo := range wingOffsets {
			pt := plan.FactoryPos.Add(fAxis.Scale(wo.fwd)).Add(fRight.Scale(wo.right))
			if !gmPointInPoly(pt, z.Poly) {
				continue
			}
			slots = append(slots, gmParcelSlot{
				Pos:         pt,
				FaceAngle:   fAng + wo.angOff,
				FrontAnchor: yardAnchor,
				HasFront:    true,
				VirtualIdx:  -1,
				Role:        3,
				Prio:        wo.prio + rng.Range(-2.0, 2.0),
			})
		}
	}

	// B. Street-frontage parcels lining BOTH sides of every arterial leg AND virtual local town street!
	gatehouseSeeded := false
	for si, sr := range plan.Streets {
		startDist := 21.0
		if plan.HasRoundabout && sr.Origin.Dist(plan.Roundabout.Center) < 12.0 {
			startDist = plan.Roundabout.OuterR + 15.0
		} else if sr.IsLocal {
			startDist = 17.0
		}

		maxDist := 54.0
		if targetBuildings >= 5 {
			maxDist = 84.0
		}
		if plan.Kind == gmDistrictOutpost {
			maxDist = 34.0
		}

		// Pitch 28.5u along the street guarantees >= 14.5u XL alleys between neighboring storefronts!
		for d := startDist; d <= maxDist; d += 28.5 {
			roadPt, rDir, ok := gmSampleRayAtDist(sr, d)
			if !ok {
				break
			}
			rPerp := vec.V2(-rDir.Y, rDir.X)
			rAng := math.Atan2(rDir.Y, rDir.X)
			setback := sr.HalfW + 10.5
			for _, sgn := range [2]float64{1.0, -1.0} {
				pt := roadPt.Add(rPerp.Scale(sgn * setback))
				if !gmPointInPoly(pt, z.Poly) {
					continue
				}
				if plan.HasRoundabout && pt.Dist(plan.Roundabout.Center) < plan.Roundabout.OuterR+12.0 {
					continue
				}
				role := 1
				if sr.IsLocal {
					role = 2
				}
				if !gatehouseSeeded && si == 0 && d < startDist+5.0 && sgn > 0 &&
					(plan.Kind == gmDistrictFactory || plan.Kind == gmDistrictHQ) {
					role = 0
					gatehouseSeeded = true
				}
				prio := d*0.72 + float64(si)*2.5 + rng.Range(-2.5, 2.5)
				if role == 0 {
					prio = 8.0
				} else if sr.IsLocal {
					prio += 5.5
				}
				slots = append(slots, gmParcelSlot{
					Pos:         pt,
					FaceAngle:   rAng,
					FrontAnchor: roadPt.Add(rPerp.Scale(sgn * (sr.HalfW + 1.0))),
					HasFront:    true,
					VirtualIdx:  sr.VirtualIdx,
					AlongDist:   d,
					Role:        role,
					Prio:        prio,
				})
			}
		}
	}

	// C. Roundabout perimeter framing: tangential landmark blocks hugging the roundabout ring!
	if plan.HasRoundabout && targetBuildings >= 2 {
		ringR := plan.Roundabout.OuterR + 17.5
		for k := 0; k < 8; k++ {
			theta := plan.AxisAngle + (float64(k)+0.5)*(2.0*math.Pi/8.0)
			radial := vec.V2(math.Cos(theta), math.Sin(theta))
			pt := plan.Roundabout.Center.Add(radial.Scale(ringR))
			if !gmPointInPoly(pt, z.Poly) {
				continue
			}
			curbPt := plan.Roundabout.Center.Add(radial.Scale(plan.Roundabout.OuterR + 1.0))
			slots = append(slots, gmParcelSlot{
				Pos:         pt,
				FaceAngle:   theta + math.Pi*0.5,
				FrontAnchor: curbPt,
				HasFront:    true,
				VirtualIdx:  -1,
				Role:        2,
				Prio:        22.0 + rng.Range(-3.0, 3.0),
			})
		}
	}

	// C2. Monumental Landmark Parcels (Role 4): wide-setback anchor lots sized for 24-30u
	// mega-warehouses, heavy foundries, twin-tower research complexes, and civic courtyard blocks!
	if (plan.Kind == gmDistrictTown && targetBuildings >= 3) || (plan.Kind == gmDistrictFactory && targetBuildings >= 2) {
		for si, sr := range plan.Streets {
			if si >= 2 {
				break
			}
			d := 34.0
			if plan.HasRoundabout && sr.Origin.Dist(plan.Roundabout.Center) < 12.0 {
				d = plan.Roundabout.OuterR + 28.0
			}
			roadPt, rDir, ok := gmSampleRayAtDist(sr, d)
			if !ok {
				continue
			}
			rPerp := vec.V2(-rDir.Y, rDir.X)
			rAng := math.Atan2(rDir.Y, rDir.X)
			setback := sr.HalfW + 17.5
			for _, sgn := range [2]float64{1.0, -1.0} {
				pt := roadPt.Add(rPerp.Scale(sgn * setback))
				if !gmPointInPoly(pt, z.Poly) {
					continue
				}
				if plan.HasRoundabout && pt.Dist(plan.Roundabout.Center) < plan.Roundabout.OuterR+19.0 {
					continue
				}
				slots = append(slots, gmParcelSlot{
					Pos:         pt,
					FaceAngle:   rAng,
					FrontAnchor: roadPt.Add(rPerp.Scale(sgn * (sr.HalfW + 1.0))),
					HasFront:    true,
					VirtualIdx:  sr.VirtualIdx,
					AlongDist:   d,
					Role:        4,
					Prio:        14.0 + float64(si)*4.0 + rng.Range(-2.0, 2.0),
				})
			}
		}
		// Also offer 2 outer-quadrant monumental block anchors for roadless or roundabout cities.
		for _, off := range [2]vec.Vec2{u.Scale(36.0).Add(v.Scale(36.0)), u.Scale(-36.0).Add(v.Scale(-36.0))} {
			pt := plan.Hub.Add(off)
			if !gmPointInPoly(pt, z.Poly) {
				continue
			}
			if plan.HasRoundabout && pt.Dist(plan.Roundabout.Center) < plan.Roundabout.OuterR+20.0 {
				continue
			}
			slots = append(slots, gmParcelSlot{
				Pos:         pt,
				FaceAngle:   plan.AxisAngle,
				FrontAnchor: plan.Hub,
				HasFront:    true,
				VirtualIdx:  -1,
				Role:        4,
				Prio:        20.0 + rng.Range(-2.0, 2.0),
			})
		}
	}

	// D. Structured inner-block courtyard slots aligned strictly to AxisAngle (inward-facing, zero random flips).
	baseOrigin := plan.Hub
	if plan.Kind == gmDistrictHQ {
		baseOrigin = plan.HQPos.Lerp(plan.Hub, 0.35)
	}
	const pitch = 30.5
	maxRing := 2
	if targetBuildings >= 6 {
		maxRing = 3
	}
	for gy := -maxRing; gy <= maxRing; gy++ {
		for gx := -maxRing; gx <= maxRing; gx++ {
			if gx == 0 && gy == 0 {
				continue
			}
			ox := (float64(gx) + 0.5*gmSignNZ(gx)) * pitch * 0.74
			oy := (float64(gy) + 0.5*gmSignNZ(gy)) * pitch * 0.74
			pt := baseOrigin.Add(u.Scale(ox)).Add(v.Scale(oy))
			if plan.HasRoundabout && pt.Dist(plan.Roundabout.Center) < plan.Roundabout.OuterR+12.0 {
				continue
			}
			if !gmPointInPoly(pt, z.Poly) {
				continue
			}
			bAng := plan.AxisAngle
			if math.Abs(ox) > math.Abs(oy) {
				bAng += math.Pi * 0.5
			}
			slots = append(slots, gmParcelSlot{
				Pos:         pt,
				FaceAngle:   bAng,
				FrontAnchor: baseOrigin,
				HasFront:    pt.Dist(baseOrigin) <= 38.0,
				VirtualIdx:  -1,
				Role:        3,
				Prio:        pt.Dist(baseOrigin) + 18.0 + rng.Range(-4.0, 4.0),
			})
		}
	}

	sort.Slice(slots, func(i, j int) bool { return slots[i].Prio < slots[j].Prio })
	return slots
}

// gmPickDistrictArchetype selects a building footprint archetype matching both the district's
// urban role (Factory / Commercial Town / HQ / Outpost) and the parcel's street role.
func gmPickDistrictArchetype(kind gmDistrictKind, role int, placed int, rng *splitMixRNG) gmFootprintSpec {
	if role == 0 {
		return gmBuildingFootprints[5] // Guard Booth / Checkpoint Kiosk at yard entrance
	}
	if role == 4 {
		// Large Monumental Landmark buildings (24-30u footprints): industrial halls for factories,
		// twin-tower/civic/distribution landmarks for commercial towns!
		if kind == gmDistrictFactory {
			pool := [4]int{9, 10, 10, 9}
			return gmBuildingFootprints[pool[rng.Intn(len(pool))]]
		}
		pool := [4]int{9, 10, 11, 12}
		return gmBuildingFootprints[pool[rng.Intn(len(pool))]]
	}
	switch kind {
	case gmDistrictFactory:
		if role == 1 {
			pool := [8]int{6, 6, 1, 2, 1, 4, 2, 0}
			return gmBuildingFootprints[pool[rng.Intn(len(pool))]]
		}
		pool := [10]int{1, 2, 6, 4, 7, 1, 2, 6, 7, 4}
		return gmBuildingFootprints[pool[rng.Intn(len(pool))]]

	case gmDistrictHQ:
		if placed == 0 {
			pool := [4]int{0, 8, 1, 6}
			return gmBuildingFootprints[pool[rng.Intn(len(pool))]]
		}
		pool := [6]int{0, 1, 6, 7, 8, 4}
		return gmBuildingFootprints[pool[rng.Intn(len(pool))]]

	case gmDistrictTown:
		if role == 1 {
			pool := [9]int{0, 3, 0, 3, 7, 8, 6, 1, 0}
			return gmBuildingFootprints[pool[rng.Intn(len(pool))]]
		}
		if role == 2 {
			pool := [8]int{0, 3, 6, 1, 2, 7, 8, 5}
			return gmBuildingFootprints[pool[rng.Intn(len(pool))]]
		}
		pool := [8]int{7, 8, 1, 2, 4, 0, 3, 6}
		return gmBuildingFootprints[pool[rng.Intn(len(pool))]]

	default: // gmDistrictOutpost
		if placed == 0 {
			pool := [5]int{1, 6, 0, 4, 2}
			return gmBuildingFootprints[pool[rng.Intn(len(pool))]]
		}
		pool := [4]int{5, 0, 1, 6}
		return gmBuildingFootprints[pool[rng.Intn(len(pool))]]
	}
}

// gmPlaceDistrictPropsAndPerimeter populates intentional industrial/urban storytelling props
// (explosive fuel_tank silos, radio_mast towers, cargo_prop containers/trucks, and breached
// perimeter fence/wall accents) while strictly preserving >= 13.5u XL maneuvering lanes,
// clear roads/bridges, and open HQ/Factory/Flag aprons.
func gmPlaceDistrictPropsAndPerimeter(
	plan *gmDistrictPlan,
	z gmZone,
	gt *gmTerrain,
	rn *gmRoadNetwork,
	st *gmSettlements,
	p GenerateParams,
	cfg RefineConfig,
	rng *splitMixRNG,
) {
	if len(plan.ZoneBuildings) == 0 {
		return
	}

	canPlaceProp := func(cand gmBox2D, minBldGap, minProtGap float64) bool {
		r := cand.radius()
		if !gmInsideMap(cand.Center, gt.W, gt.H, r+16.0) {
			return false
		}
		if len(z.Poly) >= 3 && !gmPointInPoly(cand.Center, z.Poly) {
			return false
		}
		for _, bb := range st.BuildingBoxes {
			if cand.overlaps(bb, minBldGap) {
				return false
			}
		}
		for _, prot := range st.Protected {
			if cand.overlaps(prot, minProtGap) {
				return false
			}
		}
		for _, pb := range st.PropBoxes {
			if cand.overlaps(pb, 4.5) {
				return false
			}
		}
		poly := cand.poly()
		pts := [5]vec.Vec2{cand.Center, poly[0], poly[1], poly[2], poly[3]}
		for _, pt := range pts {
			cx := clampInt(int(pt.X)/2, 0, gt.SW-1)
			cy := clampInt(int(pt.Y)/2, 0, gt.SH-1)
			idx := cy*gt.SW + cx
			if gt.Surfaces[idx] == SurfWater || gt.Surfaces[idx] == SurfLava ||
				gt.LakeMask2u[idx] > 0 || gt.WaterDist[idx] < 6.0 ||
				rn.BridgeMask2u[idx] || rn.RoadMask2u[idx] != 0 {
				return false
			}
			if gt.sampleHeight1u(pt.X, pt.Y) < gt.WaterLevel+0.28 {
				return false
			}
			if gmCellMaxSlope1u(gt.Heights, gt.W, gt.H, int(pt.X), int(pt.Y), 2) > cfg.MaxSlope*0.62 {
				return false
			}
		}
		return true
	}

	tryYardSpot := func(hw, hh float64, minBldGap, minProtGap float64) (gmBox2D, bool) {
		for tries := 0; tries < 24; tries++ {
			anchor := plan.ZoneBuildings[rng.Intn(len(plan.ZoneBuildings))]
			ang := plan.AxisAngle
			if rng.Float64() < 0.5 {
				ang += math.Pi * 0.5
			}
			dir := vec.FromAngle(rng.Range(0, 2.0*math.Pi))
			dist := anchor.radius() + math.Max(hw, hh) + minBldGap + rng.Range(0.8, 7.5)
			cand := gmBox2D{
				Center: anchor.Center.Add(dir.Scale(dist)),
				HalfW:  hw,
				HalfH:  hh,
				Angle:  ang,
			}
			if canPlaceProp(cand, minBldGap, minProtGap) {
				return cand, true
			}
		}
		return gmBox2D{}, false
	}

	addProp := func(obsType string, variant int, box gmBox2D, height float64) {
		st.PropBoxes = append(st.PropBoxes, box)
		st.Obstacles = append(st.Obstacles, mapfmt.ObstacleSpec{
			ID:       st.NextObsID,
			Type:     obsType,
			Variant:  variant,
			Pos:      box.Center,
			Rotation: box.Angle,
			Scale:    math.Max(box.HalfW, box.HalfH),
			Height:   height,
			Polygon:  box.poly(),
		})
		st.NextObsID++
	}

	// 1. Explosive fuel silos (fuel_tank) in factory plants & industrial yards.
	wantFuel := 0
	if plan.Kind == gmDistrictFactory {
		wantFuel = 1
		if rng.Float64() < 0.60 {
			wantFuel = 2
		}
	} else if plan.Kind == gmDistrictTown && len(plan.ZoneBuildings) >= 4 && rng.Float64() < 0.45 {
		wantFuel = 1
	} else if plan.Kind == gmDistrictOutpost && rng.Float64() < 0.25 {
		wantFuel = 1
	}
	for i := 0; i < wantFuel; i++ {
		r := rng.Range(2.3, 2.75)
		if box, ok := tryYardSpot(r, r, 13.5, 9.0); ok {
			addProp("fuel_tank", rng.Intn(2), box, rng.Range(5.2, 6.4))
		}
	}

	// 2. Signature vertical radio / radar communications mast on HQs, towns, and large factory hubs.
	wantMast := (plan.Kind == gmDistrictHQ && rng.Float64() < 0.68) ||
		((plan.Kind == gmDistrictTown || plan.Kind == gmDistrictFactory) && len(plan.ZoneBuildings) >= 3 && rng.Float64() < 0.46)
	if wantMast {
		if box, ok := tryYardSpot(1.9, 1.9, 13.5, 9.5); ok {
			addProp("radio_mast", rng.Intn(2), box, rng.Range(13.2, 16.0))
		}
	}

	// 3. Aligned industrial yard cargo props (shipping containers, stacked containers, rusted cargo trucks).
	wantCargo := 1
	if plan.Kind == gmDistrictFactory || (plan.Kind == gmDistrictTown && len(plan.ZoneBuildings) >= 4) {
		wantCargo = 1 + rng.Intn(2)
	}
	for i := 0; i < wantCargo; i++ {
		variant := rng.Intn(3)
		if p.WreckAmount <= 0.05 && variant == 2 {
			variant = 0
		}
		hw, hh, h := 3.2, 1.5, 2.5
		if variant == 1 {
			h = 4.4
		} else if variant == 2 {
			hw, hh, h = 3.4, 1.6, 2.7
		}
		if box, ok := tryYardSpot(hw, hh, 13.5, 8.5); ok {
			addProp("cargo_prop", variant, box, h)
		}
	}

	// 4. Subtle broken perimeter fence / concrete wall segments framing the outer district rim.
	if p.CityAmount >= 0.18 && len(plan.ZoneBuildings) >= 2 &&
		(plan.Kind == gmDistrictFactory || plan.Kind == gmDistrictTown || plan.Kind == gmDistrictHQ) {
		maxPerim := clampInt(int(math.Round(1.5+p.CityAmount*2.5)), 2, 4)
		var centroid vec.Vec2
		for _, b := range plan.ZoneBuildings {
			centroid = centroid.Add(b.Center)
		}
		centroid = centroid.Scale(1.0 / float64(len(plan.ZoneBuildings)))

		placedPerim := 0
		for tries := 0; tries < maxPerim*9 && placedPerim < maxPerim; tries++ {
			anchor := plan.ZoneBuildings[rng.Intn(len(plan.ZoneBuildings))]
			outDir := anchor.Center.Sub(centroid)
			if outDir.LenSq() < 16.0 {
				outDir = vec.FromAngle(rng.Range(0, 2.0*math.Pi))
			} else {
				outDir = outDir.Norm()
			}
			outAng := math.Atan2(outDir.Y, outDir.X)
			rel := outAng - plan.AxisAngle
			k := math.Round(rel / (math.Pi * 0.5))
			snappedOut := plan.AxisAngle + k*(math.Pi*0.5)
			wallAng := snappedOut + math.Pi*0.5
			stepDir := vec.V2(math.Cos(snappedOut), math.Sin(snappedOut))

			obsType := "fence"
			hw, hh, h := 4.4, 0.7, 1.3
			wallChance := 0.35
			if plan.Kind == gmDistrictHQ || plan.Kind == gmDistrictFactory {
				wallChance = 0.52
			}
			if rng.Float64() < wallChance {
				obsType = "wall"
				hw, hh, h = 4.6, 1.1, 4.4
			}
			cand := gmBox2D{
				Center: anchor.Center.Add(stepDir.Scale(anchor.radius() + rng.Range(15.0, 20.5))),
				HalfW:  hw,
				HalfH:  hh,
				Angle:  wallAng,
			}
			minProt := 8.0
			if plan.Kind == gmDistrictHQ {
				minProt = 11.0
			}
			if canPlaceProp(cand, 13.5, minProt) {
				addProp(obsType, 0, cand, h)
				placedPerim++
			}
		}
	}
}
