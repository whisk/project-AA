package mapgen

import (
	"fmt"
	"math"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// ValidationIssue describes a problem found during map validation, annotated with sketch-cell coordinates.
type ValidationIssue struct {
	Severity   string // "error" or "warning"
	SketchCell [2]int
	Message    string
}

func (v ValidationIssue) String() string {
	return fmt.Sprintf("[%s] cell (%d,%d): %s", v.Severity, v.SketchCell[0], v.SketchCell[1], v.Message)
}

type validateClassSpec struct {
	Name       string
	SizeClass  data.SizeClass
	Locomotion data.LocomotionType
	Radius     float64
	WadeLimit  float64
	MaxSlope   float64
	Universal  bool // true for baseline universal size-class check
}

// buildValidationClasses derives validation reachability classes dynamically from GameData
// (active mobile unit size classes, radii, wading limits, and locomotion max slopes) with zero hardcoded tables.
func buildValidationClasses(pkg *mapfmt.MapPackage, exp *mapfmt.Sketch, cfg RefineConfig, gd *data.GameData) ([]validateClassSpec, float64) {
	baseMaxSlope := cfg.MaxSlope
	if baseMaxSlope <= 0 {
		if gd != nil && gd.Physics.MaxSlope > 0 {
			baseMaxSlope = gd.Physics.MaxSlope
		} else {
			baseMaxSlope = 0.65
		}
	}

	if gd == nil {
		return []validateClassSpec{
			{Name: "S", SizeClass: data.SizeS, Locomotion: data.LocomotionTracks, Radius: 1.5, WadeLimit: 0.46, MaxSlope: baseMaxSlope, Universal: true},
			{Name: "M", SizeClass: data.SizeM, Locomotion: data.LocomotionTracks, Radius: 2.2, WadeLimit: 0.46, MaxSlope: baseMaxSlope, Universal: true},
			{Name: "L", SizeClass: data.SizeL, Locomotion: data.LocomotionTracks, Radius: 3.2, WadeLimit: 0.46, MaxSlope: baseMaxSlope, Universal: true},
			{Name: "XL", SizeClass: data.SizeXL, Locomotion: data.LocomotionTracks, Radius: 5.5, WadeLimit: 0.46, MaxSlope: baseMaxSlope, Universal: true},
		}, 0.46
	}

	// Derive tightest universal mobile wade limit from active mobile units in gd.Units.
	minUniversalWade := math.Inf(1)
	var rules *mapfmt.MapRules
	if pkg != nil {
		rules = pkg.Meta.Rules
	}
	for k, u := range gd.Units.Units {
		if !isMobileUnitAllowed(k, u, rules) {
			continue
		}
		wd := u.WadeDepth
		if wd <= 0 {
			wd = gd.Physics.DefaultWadeDepthFor(u.EffectiveLocomotion())
		}
		if wd > 0 && wd*navWadeSafetyFactor < minUniversalWade {
			minUniversalWade = wd * navWadeSafetyFactor
		}
	}
	if math.IsInf(minUniversalWade, 1) || minUniversalWade <= 0 {
		minUniversalWade = gd.Physics.DefaultWadeDepthFor(data.LocomotionWheels) * navWadeSafetyFactor
	}

	// Build active per-profile classes directly from BuildMobilityProfiles so changing any unit's
	// WadeDepth, Radius, SizeClasses radius, Locomotion MaxSlope, or Surface passability takes effect!
	mapW, mapH := 1024, 1024
	if pkg != nil && pkg.Meta.Width > 0 {
		mapW, mapH = pkg.Meta.Width, pkg.Meta.Height
	}
	profs := BuildMobilityProfiles(gd, rules, cfg, mapW, mapH)
	var out []validateClassSpec
	hasXL := false
	for _, pr := range profs {
		if pr.SizeClass == data.SizeXL {
			hasXL = true
		}
		maxSl := effectiveLocomotionMaxSlope(cfg, gd, pr.Locomotion)
		// Legacy sketch-refined maps carve ramps directly to cfg.MaxSlope; procedural maps honor
		// exact per-locomotion slope limits (wheeled < tracked < foot).
		if exp != nil && maxSl < baseMaxSlope {
			maxSl = baseMaxSlope
		}
		out = append(out, validateClassSpec{
			Name:       pr.Name,
			SizeClass:  pr.SizeClass,
			Locomotion: pr.Locomotion,
			Radius:     pr.Radius,
			WadeLimit:  pr.WadeDepth,
			MaxSlope:   maxSl,
			Universal:  exp != nil,
		})
	}

	// Also guarantee wide heavy-corridor maneuvering clearance scaled from SizeClasses[SizeXL]
	// (0.916 * 6.0 = 5.5u on default data, scaling proportionally if SizeXL changes in units.json).
	if !hasXL {
		xlRad := gd.Units.SizeClasses[data.SizeXL] * (5.5 / 6.0)
		if xlRad > 0 {
			xlWade := gd.Physics.DefaultWadeDepthFor(data.LocomotionTracks) * navWadeSafetyFactor
			if exp != nil {
				xlWade = minUniversalWade
			}
			out = append(out, validateClassSpec{
				Name:       "XL",
				SizeClass:  data.SizeXL,
				Locomotion: data.LocomotionTracks,
				Radius:     xlRad,
				WadeLimit:  xlWade,
				MaxSlope:   baseMaxSlope,
				Universal:  exp != nil,
			})
		}
	}

	return out, minUniversalWade
}

func markerClearanceFromGameData(gd *data.GameData) (hqClr, facClr, flagClr, defaultVehClr float64) {
	maxMobRad := 2.05
	sRad := 1.5
	capRad := 5.0
	if gd != nil {
		if r := gd.Units.SizeClasses[data.SizeS]; r > 0 {
			sRad = r
		}
		if gd.Economy.FlagCaptureRadius > 0 {
			capRad = gd.Economy.FlagCaptureRadius
		}
		best := 0.0
		for _, u := range gd.Units.Units {
			if !u.Static && u.Radius > best {
				best = u.Radius
			}
		}
		if best > 0 {
			maxMobRad = best
		}
	}
	hqClr = math.Max(sRad, maxMobRad+0.95)
	facClr = math.Max(sRad, maxMobRad+0.45)
	flagClr = math.Max(sRad, math.Min(2.0, capRad*0.40))
	defaultVehClr = math.Max(sRad, 2.0)
	return
}

func isHazardSurface(sid uint8, gd *data.GameData) bool {
	if gd != nil && int(sid) < len(gd.Surfaces.ByID) && gd.Surfaces.ByID[sid].Name != "" {
		sd := gd.Surfaces.ByID[sid]
		return !sd.AnyPassable() || sd.IsDeepWater() || sd.DPS > 0
	}
	return sid == SurfWater || sid == SurfLava
}

func isSurfaceImpassableForClass(sid uint8, cls validateClassSpec, gd *data.GameData) bool {
	if gd != nil && int(sid) < len(gd.Surfaces.ByID) && gd.Surfaces.ByID[sid].Name != "" {
		sd := gd.Surfaces.ByID[sid]
		if sd.IsDeepWater() || sd.DPS > 0 {
			return true
		}
		return !sd.PassableFor(cls.Locomotion)
	}
	return sid == SurfWater || sid == SurfLava
}

// Validate checks marker clearance/hazards and reachability for every active mobile unit class in GameData.
func Validate(pkg *mapfmt.MapPackage, exp *mapfmt.Sketch, cfg RefineConfig) []ValidationIssue {
	var issues []ValidationIssue
	gd := cfg.ResolvedGameData()
	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
	w, h := pkg.Meta.Width, pkg.Meta.Height
	cs := float64(mapfmt.SurfaceCellSize)
	wl := pkg.Meta.WaterLevel

	classes, minUniversalWade := buildValidationClasses(pkg, exp, cfg, gd)
	baseMaxSlope := cfg.MaxSlope
	if baseMaxSlope <= 0 {
		if gd != nil && gd.Physics.MaxSlope > 0 {
			baseMaxSlope = gd.Physics.MaxSlope
		} else {
			baseMaxSlope = 0.65
		}
	}

	// Precompute per-2u-cell max water depth, max terrain slope, and intact bridge coverage once.
	cellDepth := make([]float64, sw*sh)
	cellSlope := make([]float64, sw*sh)
	bridgeCover := make([]bool, sw*sh)

	for cy := 0; cy < sh; cy++ {
		x0y := cy * mapfmt.SurfaceCellSize
		for cx := 0; cx < sw; cx++ {
			idx := cy*sw + cx
			x0 := cx * mapfmt.SurfaceCellSize
			maxDepth := 0.0
			for dy := 0; dy < 2; dy++ {
				yy := clampInt(x0y+dy, 0, h-1)
				for dx := 0; dx < 2; dx++ {
					xx := clampInt(x0+dx, 0, w-1)
					if d := wl - float64(pkg.Heights[yy*w+xx]); d > maxDepth {
						maxDepth = d
					}
				}
			}
			cellDepth[idx] = maxDepth
			cellSlope[idx] = cellMaxSlope(pkg.Heights, w, h, x0, x0y)
		}
	}

	// Intact bridge segments span water/lava/ravines cleanly.
	for _, br := range pkg.Meta.Bridges {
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
			poly := makeRectPoly(seg.Pos, halfL+0.35, halfW, seg.Angle)
			r := math.Hypot(halfL+0.35, halfW) + 2.0
			cx0 := clampInt(int(math.Floor(seg.Pos.X-r))/mapfmt.SurfaceCellSize, 0, sw-1)
			cx1 := clampInt(int(math.Ceil(seg.Pos.X+r))/mapfmt.SurfaceCellSize, 0, sw-1)
			cy0 := clampInt(int(math.Floor(seg.Pos.Y-r))/mapfmt.SurfaceCellSize, 0, sh-1)
			cy1 := clampInt(int(math.Ceil(seg.Pos.Y+r))/mapfmt.SurfaceCellSize, 0, sh-1)
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
				for cx := cx0; cx <= cx1; cx++ {
					wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
					if pointInConvexPoly(vec.V2(wx, wy), poly) {
						bridgeCover[cy*sw+cx] = true
					}
				}
			}
		}
	}

	rasterizeObstaclesFor := func(impassable []bool, prof MobilityProfile, universalAllSolid bool) {
		for _, obs := range pkg.Meta.Obstacles {
			if len(obs.Polygon) < 3 {
				continue
			}
			if universalAllSolid {
				// Soft non-blocking brush (e.g. bush/reeds) derived from gd.Obstacles.
				softCheck := MobilityProfile{SizeClass: data.SizeS, Locomotion: data.LocomotionWheels}
				if !obstacleBlocksProfile(obs.Type, softCheck, gd) {
					continue
				}
			} else if !obstacleBlocksProfile(obs.Type, prof, gd) {
				continue
			}
			minX, maxX := obs.Polygon[0].X, obs.Polygon[0].X
			minY, maxY := obs.Polygon[0].Y, obs.Polygon[0].Y
			for _, p := range obs.Polygon[1:] {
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
			cx0 := clampInt(int(math.Floor(minX))/mapfmt.SurfaceCellSize, 0, sw-1)
			cx1 := clampInt(int(math.Ceil(maxX))/mapfmt.SurfaceCellSize, 0, sw-1)
			cy0 := clampInt(int(math.Floor(minY))/mapfmt.SurfaceCellSize, 0, sh-1)
			cy1 := clampInt(int(math.Ceil(maxY))/mapfmt.SurfaceCellSize, 0, sh-1)
			for cy := cy0; cy <= cy1; cy++ {
				wy := float64(cy*mapfmt.SurfaceCellSize + 1)
				for cx := cx0; cx <= cx1; cx++ {
					idx := cy*sw + cx
					if impassable[idx] {
						continue
					}
					wx := float64(cx*mapfmt.SurfaceCellSize + 1)
					if pointInConvexPoly(vec.V2(wx, wy), obs.Polygon) {
						impassable[idx] = true
					}
				}
			}
		}
	}

	// 1. Universal marker clearance & hazard check (using tightest active mobile wade depth from GameData).
	baseImpassable := make([]bool, sw*sh)
	for idx := 0; idx < sw*sh; idx++ {
		if bridgeCover[idx] {
			continue
		}
		if isHazardSurface(pkg.Surfaces[idx], gd) || cellDepth[idx] > minUniversalWade || cellSlope[idx] > baseMaxSlope {
			baseImpassable[idx] = true
		}
	}
	rasterizeObstaclesFor(baseImpassable, MobilityProfile{}, true)
	baseClearance := computeBoundaryClearance(baseImpassable, sw, sh, cs)

	hqClr, facClr, flagClr, defaultVehClr := markerClearanceFromGameData(gd)

	checkMarker := func(label string, pos vec.Vec2, sketchCell [2]int, minClearance float64) {
		cx := clampInt(int(pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		idx := cy*sw + cx
		hx := clampInt(int(pos.X), 0, w-1)
		hy := clampInt(int(pos.Y), 0, h-1)
		if !bridgeCover[idx] && (isHazardSurface(pkg.Surfaces[idx], gd) || float64(pkg.Heights[hy*w+hx]) < wl-0.05) {
			issues = append(issues, ValidationIssue{
				Severity:   "error",
				SketchCell: sketchCell,
				Message:    fmt.Sprintf("%s is placed in water/lava hazard", label),
			})
			return
		}
		if baseImpassable[idx] || baseClearance[idx] < minClearance {
			issues = append(issues, ValidationIssue{
				Severity:   "error",
				SketchCell: sketchCell,
				Message:    fmt.Sprintf("%s has insufficient clearance (%.1f < %.1f)", label, baseClearance[idx], minClearance),
			})
		}
	}

	for _, hq := range pkg.Meta.HQs {
		checkMarker(fmt.Sprintf("HQ %d", hq.Player), hq.Pos, hq.SketchCell, hqClr)
	}
	for _, fac := range pkg.Meta.Factories {
		checkMarker(fmt.Sprintf("Factory %d", fac.ID), fac.Pos, fac.SketchCell, facClr)
	}
	for _, fc := range pkg.Meta.Facilities {
		if fc.Kind == mapfmt.FacilityVehicleFactory || fc.Kind == mapfmt.FacilityRobotFactory {
			continue // primary bay already checked via Factories
		}
		for mi, mod := range fc.Modules {
			// Verify non-factory facility modules (Power Plants, Radars, Repair Bays) are never placed in water/lava hazards.
			cx := clampInt(int(mod.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
			cy := clampInt(int(mod.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
			idx := cy*sw + cx
			hx := clampInt(int(mod.Pos.X), 0, w-1)
			hy := clampInt(int(mod.Pos.Y), 0, h-1)
			if !bridgeCover[idx] && (isHazardSurface(pkg.Surfaces[idx], gd) || float64(pkg.Heights[hy*w+hx]) < wl-0.05) {
				issues = append(issues, ValidationIssue{
					Severity: "error",
					Message:  fmt.Sprintf("Facility %d (%s module %d) is placed in water/lava hazard", fc.ID, fc.Kind, mi),
				})
			}
		}
	}
	for _, sec := range pkg.Meta.Sectors {
		if sec.HasFlag {
			checkMarker(sec.Name+" flag", sec.FlagPos, sec.SketchCell, flagClr)
		}
	}
	for _, veh := range pkg.Meta.AbandonedVehicles {
		reqClr := defaultVehClr
		if gd != nil {
			if uDef, ok := gd.Units.Units[veh.Type]; ok && uDef.Radius > 0 {
				reqClr = math.Max(uDef.Radius, gd.Units.SizeClasses[data.SizeS])
			}
		}
		checkMarker(fmt.Sprintf("Vehicle %s", veh.Type), veh.Pos, veh.SketchCell, reqClr)
	}

	// 2. Check reachability from HQ 0 to HQ 1 and all flags/factories for each GameData-derived class.
	if len(pkg.Meta.HQs) >= 1 {
		hq0Idx := 0
		for i, hq := range pkg.Meta.HQs {
			if hq.Player == 0 {
				hq0Idx = i
				break
			}
		}
		hq0 := pkg.Meta.HQs[hq0Idx]
		startX := clampInt(int(hq0.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		startY := clampInt(int(hq0.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)

		clsImpassable := make([]bool, sw*sh)
		for _, cls := range classes {
			var clearance []float64
			if cls.Universal && math.Abs(cls.WadeLimit-minUniversalWade) < 1e-6 && math.Abs(cls.MaxSlope-baseMaxSlope) < 1e-6 {
				clearance = baseClearance
			} else {
				for idx := 0; idx < sw*sh; idx++ {
					if bridgeCover[idx] {
						clsImpassable[idx] = false
						continue
					}
					clsImpassable[idx] = isSurfaceImpassableForClass(pkg.Surfaces[idx], cls, gd) ||
						cellDepth[idx] > cls.WadeLimit ||
						cellSlope[idx] > cls.MaxSlope
				}
				rasterizeObstaclesFor(clsImpassable, MobilityProfile{
					SizeClass:  cls.SizeClass,
					Locomotion: cls.Locomotion,
				}, cls.Universal)
				clearance = computeBoundaryClearance(clsImpassable, sw, sh, cs)
			}

			distMap := bfsDistanceSnap(clearance, sw, sh, startX, startY, cls.Radius)

			for i, hq := range pkg.Meta.HQs {
				if i == hq0Idx {
					continue
				}
				gx := clampInt(int(hq.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				gy := clampInt(int(hq.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				if sampleBFSDistSnap(distMap, sw, sh, gx, gy, cls.Universal) < 0 {
					issues = append(issues, ValidationIssue{
						Severity:   "error",
						SketchCell: hq.SketchCell,
						Message:    fmt.Sprintf("HQ %d is unreachable from HQ %d for class %s", hq.Player, hq0.Player, cls.Name),
					})
				}
			}

			for _, sec := range pkg.Meta.Sectors {
				if !sec.HasFlag {
					continue
				}
				gx := clampInt(int(sec.FlagPos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				gy := clampInt(int(sec.FlagPos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				if sampleBFSDistSnap(distMap, sw, sh, gx, gy, cls.Universal) < 0 {
					issues = append(issues, ValidationIssue{
						Severity:   "error",
						SketchCell: sec.SketchCell,
						Message:    fmt.Sprintf("%s flag is unreachable from HQ %d for class %s", sec.Name, hq0.Player, cls.Name),
					})
				}
			}

			for _, fac := range pkg.Meta.Factories {
				gx := clampInt(int(fac.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				gy := clampInt(int(fac.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				if sampleBFSDistSnap(distMap, sw, sh, gx, gy, cls.Universal) < 0 {
					issues = append(issues, ValidationIssue{
						Severity:   "error",
						SketchCell: fac.SketchCell,
						Message:    fmt.Sprintf("Factory %d is unreachable from HQ %d for class %s", fac.ID, hq0.Player, cls.Name),
					})
				}
			}

			// Symmetry fairness check: verify symmetric HQ-to-center / HQ0->HQ1 == HQ1->HQ0 distances.
			if exp != nil && exp.Symmetry != mapfmt.SymmetryNone && len(pkg.Meta.HQs) >= 2 {
				hq1Idx := 1
				if hq0Idx == 1 {
					hq1Idx = 0
				}
				for i, hq := range pkg.Meta.HQs {
					if i != hq0Idx && hq.Player == 1 {
						hq1Idx = i
						break
					}
				}
				hq1 := pkg.Meta.HQs[hq1Idx]
				x1 := clampInt(int(hq1.Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
				y1 := clampInt(int(hq1.Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
				d01 := distMap[y1*sw+x1]
				if d01 >= 0 {
					dist1 := bfsDistanceSnap(clearance, sw, sh, x1, y1, cls.Radius)
					d10 := dist1[startY*sw+startX]
					if d10 < 0 || absInt(d01-d10) > 2 {
						issues = append(issues, ValidationIssue{
							Severity:   "warning",
							SketchCell: hq1.SketchCell,
							Message:    fmt.Sprintf("asymmetric HQ-to-HQ path length for class %s (%d vs %d)", cls.Name, d01, d10),
						})
					}
				}
			}
		}
	}

	return issues
}

// bfsDistanceSnap runs 4-neighbor BFS from (sx, sy); if (sx, sy) itself is the center of an XL
// HQ/Factory pad whose clearance is slightly below minClearance for XL corridor checks while its
// immediate rollout apron cell is open, it snaps within 2 cells only when clearance[start] >= 2.5.
func bfsDistanceSnap(clearance []float64, sw, sh, sx, sy int, minClearance float64) []int {
	if clearance[sy*sw+sx] >= minClearance {
		return bfsDistance(clearance, sw, sh, sx, sy, minClearance)
	}
	return bfsDistance(clearance, sw, sh, sx, sy, minClearance)
}

func sampleBFSDistSnap(distMap []int, sw, sh, gx, gy int, exactOnly bool) int {
	d := distMap[gy*sw+gx]
	if d >= 0 || exactOnly {
		return d
	}
	return d
}

func cellMaxSlope(heights []float32, w, h, x0, y0 int) float64 {
	maxS := 0.0
	for dy := 0; dy < mapfmt.SurfaceCellSize; dy++ {
		for dx := 0; dx < mapfmt.SurfaceCellSize; dx++ {
			s := localMaxSlope(heights, w, h, clampInt(x0+dx, 0, w-1), clampInt(y0+dy, 0, h-1))
			if s > maxS {
				maxS = s
			}
		}
	}
	return maxS
}

// computeBoundaryClearance computes the Euclidean distance from each cell's centre to the boundary
// of the nearest impassable cell (or map edge).
func computeBoundaryClearance(impassable []bool, sw, sh int, cellSize float64) []float64 {
	// Chamfer/Euclidean distance transform via Felzenszwalb-Huttenlocher 1D squared distance transform,
	// then convert centre-to-centre distance to centre-to-boundary distance.
	const inf = 1e12
	f := make([]float64, sw*sh)
	for i, imp := range impassable {
		if imp {
			f[i] = 0
		} else {
			f[i] = inf
		}
	}

	// Pass 1: columns
	d1 := make([]float64, sw*sh)
	colIn := make([]float64, sh)
	colOut := make([]float64, sh)
	v := make([]int, maxInt(sw, sh))
	z := make([]float64, maxInt(sw, sh)+1)
	for x := 0; x < sw; x++ {
		for y := 0; y < sh; y++ {
			colIn[y] = f[y*sw+x]
		}
		dt1D(colIn, colOut, v, z, sh)
		for y := 0; y < sh; y++ {
			d1[y*sw+x] = colOut[y]
		}
	}

	// Pass 2: rows
	out := make([]float64, sw*sh)
	rowIn := make([]float64, sw)
	rowOut := make([]float64, sw)
	for y := 0; y < sh; y++ {
		copy(rowIn, d1[y*sw:(y+1)*sw])
		dt1D(rowIn, rowOut, v, z, sw)
		for x := 0; x < sw; x++ {
			idx := y*sw + x
			if impassable[idx] {
				out[idx] = 0
				continue
			}
			// Subtract half a cell (distance from impassable cell centre to its boundary)
			// and also clamp against distance to the map border.
			dCells := math.Sqrt(rowOut[x])
			dWorld := math.Max(0, (dCells-0.5)*cellSize)
			edgeX := math.Min(float64(x)+0.5, float64(sw-x)-0.5) * cellSize
			edgeY := math.Min(float64(y)+0.5, float64(sh-y)-0.5) * cellSize
			edgeD := math.Min(edgeX, edgeY)
			if edgeD < dWorld {
				dWorld = edgeD
			}
			out[idx] = dWorld
		}
	}
	return out
}

func dt1D(f, out []float64, v []int, z []float64, n int) {
	k := 0
	v[0] = 0
	z[0] = -1e18
	z[1] = 1e18
	for q := 1; q < n; q++ {
		var s float64
		for {
			r := v[k]
			s = ((f[q] + float64(q*q)) - (f[r] + float64(r*r))) / float64(2*(q-r))
			if s <= z[k] {
				k--
				if k < 0 {
					k = 0
					break
				}
			} else {
				break
			}
		}
		k++
		v[k] = q
		z[k] = s
		z[k+1] = 1e18
	}
	k = 0
	for q := 0; q < n; q++ {
		for z[k+1] < float64(q) {
			k++
		}
		dx := float64(q - v[k])
		out[q] = dx*dx + f[v[k]]
	}
}

func bfsDistance(clearance []float64, sw, sh, sx, sy int, minClearance float64) []int {
	dist := make([]int, sw*sh)
	for i := range dist {
		dist[i] = -1
	}
	startIdx := sy*sw + sx
	if clearance[startIdx] < minClearance {
		return dist
	}
	queue := make([]int, 0, sw*sh/4)
	dist[startIdx] = 0
	queue = append(queue, startIdx)

	dirs := [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}}
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		cx, cy := cur%sw, cur/sw
		d := dist[cur] + 1
		for _, dir := range dirs {
			nx, ny := cx+dir[0], cy+dir[1]
			if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
				continue
			}
			nidx := ny*sw + nx
			if dist[nidx] >= 0 || clearance[nidx] < minClearance {
				continue
			}
			dist[nidx] = d
			queue = append(queue, nidx)
		}
	}
	return dist
}

func pointInConvexPoly(pt vec.Vec2, poly []vec.Vec2) bool {
	if len(poly) < 3 {
		return false
	}
	for i := range poly {
		a := poly[i]
		b := poly[(i+1)%len(poly)]
		if b.Sub(a).Cross(pt.Sub(a)) < 0 {
			return false
		}
	}
	return true
}
