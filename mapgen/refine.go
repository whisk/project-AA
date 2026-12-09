package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// GeneratorVersion is recorded in map.json.
const GeneratorVersion = "0.2.0-phase2"

// Surface IDs matching data/files/surfaces.json.
const (
	SurfGround uint8 = 0
	SurfRoad   uint8 = 1
	SurfMud    uint8 = 2
	SurfSand   uint8 = 3
	SurfSnow   uint8 = 4
	SurfRock   uint8 = 5
	SurfRubble uint8 = 6
	SurfWater  uint8 = 7
	SurfLava   uint8 = 8
)

// RefineConfig configures the sketch-to-map refiner.
type RefineConfig struct {
	Name             string
	Seed             int64
	LevelHeight      float64 // default 6.0
	BaseHeight       float64 // height of level 0 above zero (default 4.0)
	WaterLevel       float64 // default 2.0
	MaxHeight        float64 // default 64.0
	GentleMaxSlope   float64 // default 0.30
	MaxSlope         float64 // default 0.65
	HomeSectorIncome float64 // default 8.0
	SectorIncome     float64 // default 4.0
	RockHeight       float64 // default 8.0
}

// DefaultRefineConfig returns standard refiner parameters.
func DefaultRefineConfig(name string, seed int64) RefineConfig {
	return RefineConfig{
		Name:             name,
		Seed:             seed,
		LevelHeight:      6.0,
		BaseHeight:       4.0,
		WaterLevel:       2.0,
		MaxHeight:        mapfmt.DefaultMaxHeight,
		GentleMaxSlope:   0.30,
		MaxSlope:         0.65,
		HomeSectorIncome: 8.0,
		SectorIncome:     4.0,
		RockHeight:       8.0,
	}
}

// Refine converts a coarse Sketch into a detailed MapPackage.
func Refine(sketch *mapfmt.Sketch, cfg RefineConfig) (*mapfmt.MapPackage, []ValidationIssue, error) {
	if sketch == nil {
		return nil, nil, fmt.Errorf("nil sketch")
	}
	exp, err := sketch.Expand()
	if err != nil {
		return nil, nil, fmt.Errorf("expand sketch: %w", err)
	}
	if cfg.LevelHeight <= 0 {
		cfg.LevelHeight = 6.0
	}
	if exp.LevelHeight > 0 {
		cfg.LevelHeight = exp.LevelHeight
	}
	if cfg.BaseHeight <= 0 {
		cfg.BaseHeight = 4.0
	}
	if cfg.WaterLevel <= 0 {
		cfg.WaterLevel = 2.0
	}
	if cfg.MaxHeight <= 0 {
		cfg.MaxHeight = mapfmt.DefaultMaxHeight
	}
	if cfg.GentleMaxSlope <= 0 {
		cfg.GentleMaxSlope = 0.30
	}
	if cfg.MaxSlope <= 0 {
		cfg.MaxSlope = 0.65
	}
	if cfg.HomeSectorIncome <= 0 {
		cfg.HomeSectorIncome = 8.0
	}
	if cfg.SectorIncome <= 0 {
		cfg.SectorIncome = 4.0
	}
	if cfg.RockHeight <= 0 {
		cfg.RockHeight = 8.0
	}

	w, h := exp.Width, exp.Height
	cs := float64(exp.CellSize)

	// Identify ramp cells ('/' or '=' adjacent to a different non-water height level).
	rampMask := buildRampCells(exp)

	// Identify ramp edge midpoints (exact cliff crossings) and marker centres so warp fades
	// smoothly at ramps/markers while keeping cliff lines organic everywhere else.
	markerCenters := make([]vec.Vec2, 0, len(exp.Markers))
	for _, m := range exp.Markers {
		markerCenters = append(markerCenters, cellCenter(m.Col, m.Row, exp.CellSize))
	}
	rampAnchors := collectRampAnchors(exp, rampMask)
	rampCenters := make([]vec.Vec2, 0, len(rampAnchors))
	for _, ra := range rampAnchors {
		rampCenters = append(rampCenters, ra.center)
	}

	// Precompute spatial flattening fields around markers and ramps via bounding boxes
	// (mathematically identical to per-pixel loops, but O(M*R^2) instead of O(W*H*M)).
	markerWarpField := buildFlattenField(w, h, markerCenters, cs*0.75)
	rampWarpField := buildFlattenField(w, h, rampCenters, cs*0.90)
	markerBumpField := buildFlattenField(w, h, markerCenters, cs*0.65)
	rampBumpField := buildFlattenField(w, h, rampCenters, cs*0.85)

	// Step 1: Upsample heights with symmetric domain warping so cliff borders curve naturally.
	rawH := make([]float64, w*h)
	isWaterPix := make([]bool, w*h)
	isLavaPix := make([]bool, w*h)
	hillMaskRaw := make([]float64, w*h)
	warpedFeat := make([]byte, w*h)

	warpAmp := cs * 0.34
	warpFreq := 1.0 / (cs * 1.35)

	for y := 0; y < h; y++ {
		fy := float64(y) + 0.5
		rowOff := y * w
		for x := 0; x < w; x++ {
			fx := float64(x) + 0.5
			idx := rowOff + x
			sx, sy := canonicalCoords(fx, fy, w, h, exp.Symmetry)
			// Dampen warp smoothly near map borders, marker pads, and ramp centres.
			damp := borderDamp(fx, fy, w, h, cs*0.65)
			damp *= markerWarpField[idx]
			damp *= 0.15 + 0.85*rampWarpField[idx]

			dx := FBM2D(sx*warpFreq, sy*warpFreq, cfg.Seed+17, 3) * warpAmp * damp
			dy := FBM2D(sx*warpFreq+31.7, sy*warpFreq-19.3, cfg.Seed+53, 3) * warpAmp * damp
			// Flip warp vector components for mirrored halves so geometry stays strictly symmetric.
			dx, dy = reflectWarp(dx, dy, fx, fy, w, h, exp.Symmetry)

			wx := vec.Clamp(fx+dx, 0, float64(w)-0.001)
			wy := vec.Clamp(fy+dy, 0, float64(h)-0.001)

			c := clampInt(int(wx)/exp.CellSize, 0, exp.Cols-1)
			r := clampInt(int(wy)/exp.CellSize, 0, exp.Rows-1)

			feat := exp.FeatureAt(c, r)
			lvl := exp.HeightAt(c, r)
			warpedFeat[idx] = feat

			if feat == '~' || feat == 'B' || feat == 'D' {
				isWaterPix[idx] = true
				rawH[idx] = 0.4
			} else if feat == 'L' {
				isLavaPix[idx] = true
				rawH[idx] = 0.4
			} else {
				rawH[idx] = cfg.BaseHeight + float64(lvl)*cfg.LevelHeight
			}
			if feat == 'h' {
				hillMaskRaw[idx] = 1.0
			}
		}
	}

	// Step 2a: Narrow blur across cliff borders (radius ~1.5-2.0 units)
	// so every non-ramp level change produces a smooth curved cliff-class slope (> maxSlope).
	heights := make([]float64, w*h)
	tmp := make([]float64, w*h)
	boxBlurSeparable(rawH, tmp, heights, w, h, 2)
	// Second tight pass (radius 1) removes any grid micro-facets while keeping peak slope > 1.5.
	boxBlurSeparable(heights, tmp, heights, w, h, 1)

	// Smooth hillMask so 'h' regions blend into flat ground as gentle rolling hills/dells
	// rather than creating sharp steps at sketch-cell boundaries.
	hillWeight := make([]float64, w*h)
	boxBlurSeparable(hillMaskRaw, tmp, hillWeight, w, h, 6)

	// Step 3: Add deterministic rolling hills, shallow dells, and organic bumps BEFORE solving ramps,
	// so the harmonic ramp solver seamlessly interpolates the undulating plateau rims with zero kinks.
	swellFreq := 1.0 / (cs * 2.1)
	bumpFreq := 1.0 / (cs * 0.85)
	hillFreq := 1.0 / (cs * 1.15)
	for y := 0; y < h; y++ {
		fy := float64(y) + 0.5
		rowOff := y * w
		for x := 0; x < w; x++ {
			idx := rowOff + x
			if isWaterPix[idx] || isLavaPix[idx] {
				continue
			}
			fx := float64(x) + 0.5
			sx, sy := canonicalCoords(fx, fy, w, h, exp.Symmetry)
			// Keep marker pads and ramp openings calm so bases sit flat and ramp mouths stay clean.
			padFactor := markerBumpField[idx] * rampBumpField[idx]
			// Broad swells & shallow dells plus medium bumps across all land
			swell := FBM2D(sx*swellFreq-11.3, sy*swellFreq+23.7, cfg.Seed+197, 3) * 1.15
			bump := FBM2D(sx*bumpFreq, sy*bumpFreq, cfg.Seed+211, 3) * 0.55
			n := (swell + bump) * padFactor
			if hw := hillWeight[idx]; hw > 0.001 {
				// Smooth rolling hill / dell relief in 'h' regions
				hill := FBM2D(sx*hillFreq+7.1, sy*hillFreq+13.9, cfg.Seed+307, 3) * 2.5
				n += hill * hw * padFactor
			}
			heights[idx] += n
		}
	}

	// Step 2b: Carve/relax smooth harmonic elliptic ramps across every cliff crossing marked with '/' or '='.
	applyRamps(exp, rampAnchors, heights, cfg)

	// Step 4: Carve water and lava basins cleanly below WaterLevel with gently sloping banks.
	hasHazard := false
	isHazardPix := make([]bool, w*h)
	for i := range isHazardPix {
		if isWaterPix[i] || isLavaPix[i] {
			isHazardPix[i] = true
			hasHazard = true
		}
	}
	var waterDist []int
	if hasHazard {
		waterDist = applyWater(isHazardPix, heights, w, h, cfg.WaterLevel)
	}

	// Step 5: Smooth road network ribbons & gentle flattened road bed for '=' cells.
	roadSegs := collectRoadSegments(exp)
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	roadSurfMask := make([]bool, sw*sh)
	if len(roadSegs) > 0 {
		applyRoadBedAndMask(roadSegs, heights, isHazardPix, roadSurfMask, w, h, sw, sh, cfg)
	}

	// Flatten marker pads so HQs, factories, flags, and abandoned vehicles rest on level ground.
	for _, mc := range markerCenters {
		flattenPad(heights, w, h, mc.X, mc.Y, 6.5, 10.0)
	}

	// Clamp to [0, MaxHeight] and convert to float32.
	heightsF32 := make([]float32, w*h)
	for i, v := range heights {
		heightsF32[i] = float32(vec.Clamp(v, 0, cfg.MaxHeight))
	}

	// Step 6: Build 2-unit surface grid (water, lava, roads, cliff rock, sketch hints m/s/n, biome rules).
	baseSurf := biomeBaseSurface(exp.Biome)
	surfaces := make([]uint8, sw*sh)
	snowLine := cfg.BaseHeight + 3.6*cfg.LevelHeight
	snowNoiseFreq := 1.0 / (cs * 1.4)

	for cy := 0; cy < sh; cy++ {
		wy := cy*mapfmt.SurfaceCellSize + 1
		fy := float64(wy) + 0.5
		for cx := 0; cx < sw; cx++ {
			wx := cx*mapfmt.SurfaceCellSize + 1
			fx := float64(wx) + 0.5
			pIdx := wy*w + wx
			sIdx := cy*sw + cx

			if isLavaPix[pIdx] {
				surfaces[sIdx] = SurfLava
				continue
			}
			hVal := float64(heightsF32[pIdx])
			if hVal < cfg.WaterLevel || isWaterPix[pIdx] {
				surfaces[sIdx] = SurfWater
				continue
			}

			slope := localMaxSlope(heightsF32, w, h, wx, wy)
			if roadSurfMask[sIdx] && slope <= cfg.MaxSlope {
				surfaces[sIdx] = SurfRoad
				continue
			}
			if slope > cfg.GentleMaxSlope*1.35 {
				surfaces[sIdx] = SurfRock
				continue
			}

			// Explicit surface hints from warped sketch cells.
			switch warpedFeat[pIdx] {
			case 'm':
				surfaces[sIdx] = SurfMud
				continue
			case 's':
				surfaces[sIdx] = SurfSand
				continue
			case 'n':
				surfaces[sIdx] = SurfSnow
				continue
			}

			// Biome rules: sandy shores near water, snow caps at high elevations.
			if waterDist != nil && waterDist[pIdx] > 0 && waterDist[pIdx] <= 5 && hVal < cfg.WaterLevel+3.0 && slope <= cfg.GentleMaxSlope {
				if exp.Biome == "temperate" || exp.Biome == "zstyle" || exp.Biome == "desert" {
					surfaces[sIdx] = SurfSand
					continue
				}
			}
			if (exp.Biome == "temperate" || exp.Biome == "zstyle") && hVal >= snowLine-1.5 {
				sx, sy := canonicalCoords(fx, fy, w, h, exp.Symmetry)
				sn := FBM2D(sx*snowNoiseFreq, sy*snowNoiseFreq, cfg.Seed+419, 2) * 1.4
				if hVal+sn >= snowLine {
					surfaces[sIdx] = SurfSnow
					continue
				}
			}

			surfaces[sIdx] = baseSurf
		}
	}

	// Step 7: Generate bridges (if 'B'/'D' cells exist), obstacles (rocks, boulders, ruins, walls/fences, tank traps), and forest trees.
	bridges := generateBridges(exp)
	nextObsID := 1
	obstacles := generateRockFormations(exp, heightsF32, surfaces, cfg, markerCenters, rampCenters, &nextObsID)
	obstacles = append(obstacles, generateBoulders(exp, heightsF32, surfaces, cfg, markerCenters, rampCenters, obstacles, &nextObsID)...)
	obstacles = append(obstacles, generateRuins(exp, heightsF32, surfaces, cfg, markerCenters, rampCenters, obstacles, &nextObsID)...)
	obstacles = append(obstacles, generateWallsAndFences(exp, heightsF32, surfaces, cfg, markerCenters, rampCenters, obstacles, &nextObsID)...)
	obstacles = append(obstacles, generateTankTraps(exp, heightsF32, surfaces, cfg, markerCenters, rampCenters, obstacles, &nextObsID)...)
	trees := generateForestTrees(exp, heightsF32, surfaces, cfg, markerCenters, rampCenters, obstacles)

	if exp.Rules != nil {
		if exp.Rules.HomeSectorIncome != nil && *exp.Rules.HomeSectorIncome > 0 {
			cfg.HomeSectorIncome = *exp.Rules.HomeSectorIncome
		}
		if exp.Rules.SectorIncome != nil && *exp.Rules.SectorIncome > 0 {
			cfg.SectorIncome = *exp.Rules.SectorIncome
		}
	}

	// Step 8: Build HQs, factories, flags, abandoned vehicles, and Voronoi sectors nudged toward cliffs and water.
	hqs, factories, sectors, abandoned, spots := buildMarkersAndSectors(exp, cfg)
	sectorGrid := buildNudgedVoronoi(sectors, heightsF32, surfaces, w, h, cfg)

	// Attach factories to their containing sector.
	for i := range factories {
		cx := clampInt(int(factories[i].Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(factories[i].Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		sid := int(sectorGrid[cy*sw+cx])
		factories[i].SectorID = sid
		if sid >= 0 && sid < len(sectors) {
			sectors[sid].HasFactory = true
			sectors[sid].FactoryPos = factories[i].Pos
		}
	}

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:             cfg.Name,
			Width:            w,
			Height:           h,
			MaxHeight:        cfg.MaxHeight,
			WaterLevel:       cfg.WaterLevel,
			Biome:            exp.Biome,
			Seed:             cfg.Seed,
			GeneratorVersion: GeneratorVersion,
			Parameters: map[string]any{
				"cellSize":    exp.CellSize,
				"symmetry":    string(exp.Symmetry),
				"levelHeight": cfg.LevelHeight,
			},
			Obstacles:         obstacles,
			Trees:             trees,
			Bridges:           bridges,
			Sectors:           sectors,
			HQs:               hqs,
			Factories:         factories,
			AbandonedVehicles: abandoned,
			Spots:             spots,
			Rules:             exp.Rules,
		},
		Heights:    heightsF32,
		Surfaces:   surfaces,
		SectorGrid: sectorGrid,
	}

	// Step 9: Validation
	issues := Validate(pkg, exp, cfg)
	return pkg, issues, nil
}

func buildFlattenField(w, h int, centers []vec.Vec2, radius float64) []float64 {
	field := make([]float64, w*h)
	for i := range field {
		field[i] = 1.0
	}
	if len(centers) == 0 || radius <= 0 {
		return field
	}
	rInt := int(math.Ceil(radius)) + 1
	rInner := radius * 0.45
	for _, m := range centers {
		minX := clampInt(int(m.X)-rInt, 0, w-1)
		maxX := clampInt(int(m.X)+rInt, 0, w-1)
		minY := clampInt(int(m.Y)-rInt, 0, h-1)
		maxY := clampInt(int(m.Y)+rInt, 0, h-1)
		for y := minY; y <= maxY; y++ {
			dy := float64(y) + 0.5 - m.Y
			rowOff := y * w
			for x := minX; x <= maxX; x++ {
				dx := float64(x) + 0.5 - m.X
				d := math.Hypot(dx, dy)
				if d < radius {
					t := vec.Smoothstep(rInner, radius, d)
					if t < field[rowOff+x] {
						field[rowOff+x] = t
					}
				}
			}
		}
	}
	return field
}

func buildRampCells(exp *mapfmt.Sketch) []bool {
	mask := make([]bool, exp.Cols*exp.Rows)
	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			f := exp.FeatureAt(c, r)
			if f == '/' {
				mask[r*exp.Cols+c] = true
				continue
			}
			// Road '=' crossing between different height levels acts as a paved ramp.
			if f == '=' {
				h0 := exp.HeightAt(c, r)
				dirs := [4][2]int{{-1, 0}, {1, 0}, {0, -1}, {0, 1}}
				for _, d := range dirs {
					nc, nr := c+d[0], r+d[1]
					if nc >= 0 && nc < exp.Cols && nr >= 0 && nr < exp.Rows {
						nf := exp.FeatureAt(nc, nr)
						if nf != '~' && nf != 'L' && nf != 'B' && nf != 'D' && exp.HeightAt(nc, nr) != h0 {
							mask[r*exp.Cols+c] = true
							break
						}
					}
				}
			}
		}
	}
	return mask
}

type rampAnchor struct {
	center vec.Vec2
	dir    vec.Vec2 // unit vector perpendicular to the cliff edge (low -> high)
	deltaH float64
}

// collectRampAnchors locates every cliff-crossing cell edge adjacent to a ramp cell ('/' or '='),
// returning anchors centred directly on the level boundary so ramps never overhang asymmetrically.
func collectRampAnchors(exp *mapfmt.Sketch, rampMask []bool) []rampAnchor {
	type edgeKey struct {
		x2, y2 int // doubled cell coords of edge midpoint
	}
	seen := make(map[edgeKey]bool)
	var anchors []rampAnchor

	dirs := [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}
	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if !rampMask[r*exp.Cols+c] {
				continue
			}
			h0 := int(exp.HeightAt(c, r))
			cPos := cellCenter(c, r, exp.CellSize)
			foundEdge := false

			for _, d := range dirs {
				nc, nr := c+d[0], r+d[1]
				if nc < 0 || nc >= exp.Cols || nr < 0 || nr >= exp.Rows {
					continue
				}
				nf := exp.FeatureAt(nc, nr)
				if nf == '~' || nf == 'L' || nf == 'B' || nf == 'D' {
					continue
				}
				h1 := int(exp.HeightAt(nc, nr))
				if h1 == h0 {
					continue
				}
				foundEdge = true
				ek := edgeKey{x2: c + nc, y2: r + nr}
				if seen[ek] {
					continue
				}
				seen[ek] = true

				nPos := cellCenter(nc, nr, exp.CellSize)
				mid := cPos.Add(nPos).Scale(0.5)
				dir := nPos.Sub(cPos).Norm()
				if h1 < h0 {
					dir = dir.Neg()
				}
				lvlDiff := math.Abs(float64(h1 - h0))
				anchors = append(anchors, rampAnchor{
					center: mid,
					dir:    dir,
					deltaH: lvlDiff,
				})
			}

			// If a ramp cell sits inside a multi-cell '//' run without a direct level-step edge of its own,
			// include its cell centre as a gentle bridge domain along the nearest height gradient.
			if !foundEdge {
				gx, gy := 0.0, 0.0
				for dr := -2; dr <= 2; dr++ {
					for dc := -2; dc <= 2; dc++ {
						nc, nr := c+dc, r+dr
						if nc < 0 || nc >= exp.Cols || nr < 0 || nr >= exp.Rows {
							continue
						}
						nf := exp.FeatureAt(nc, nr)
						if nf == '~' || nf == 'L' || nf == 'B' || nf == 'D' {
							continue
						}
						dh := float64(int(exp.HeightAt(nc, nr)) - h0)
						gx += float64(dc) * dh
						gy += float64(dr) * dh
					}
				}
				dir := vec.V2(gx, gy)
				if dir.LenSq() < 1e-6 {
					dir = vec.V2(1, 0)
				} else {
					dir = dir.Norm()
				}
				anchors = append(anchors, rampAnchor{
					center: cPos,
					dir:    dir,
					deltaH: 1.0,
				})
			}
		}
	}
	return anchors
}

// applyRamps solves Laplace's equation (harmonic relaxation) inside elliptic openings centred directly
// on each cliff crossing. Because the ellipse boundary sits on the upper plateau for along > 0, on the
// lower plain for along < 0, and meets the cliff only at the two side cheeks, the cliff transition
// fans smoothly open into a gentle pass with zero protruding side walls.
func applyRamps(exp *mapfmt.Sketch, anchors []rampAnchor, heights []float64, cfg RefineConfig) {
	if len(anchors) == 0 {
		return
	}
	w, h := exp.Width, exp.Height
	cs := float64(exp.CellSize)

	isInterior := make([]bool, w*h)
	rimFeather := make([]float64, w*h)
	var redPixels, blackPixels, rimPixels []int

	for _, ra := range anchors {
		deltaUnits := ra.deltaH * cfg.LevelHeight
		halfLen := math.Max(cs*0.95, (deltaUnits/0.25)*0.64)
		halfWidth := math.Max(cs*0.80, 14.0)
		perp := ra.dir.Perp()

		bound := int(math.Ceil(math.Max(halfLen, halfWidth)*1.20)) + 2
		minX := clampInt(int(ra.center.X)-bound, 1, w-2)
		maxX := clampInt(int(ra.center.X)+bound, 1, w-2)
		minY := clampInt(int(ra.center.Y)-bound, 1, h-2)
		maxY := clampInt(int(ra.center.Y)+bound, 1, h-2)

		for y := minY; y <= maxY; y++ {
			for x := minX; x <= maxX; x++ {
				rel := vec.V2(float64(x)+0.5-ra.center.X, float64(y)+0.5-ra.center.Y)
				r := math.Hypot(rel.Dot(ra.dir)/halfLen, rel.Dot(perp)/halfWidth)
				idx := y*w + x
				if r < 1.0 && !isInterior[idx] {
					isInterior[idx] = true
					if (x+y)&1 == 0 {
						redPixels = append(redPixels, idx)
					} else {
						blackPixels = append(blackPixels, idx)
					}
				}
				if r >= 0.80 && r < 1.16 {
					fw := 1.0 - math.Abs(r-0.98)/0.18
					if fw > rimFeather[idx] {
						if rimFeather[idx] == 0 {
							rimPixels = append(rimPixels, idx)
						}
						rimFeather[idx] = fw
					}
				}
			}
		}
	}

	if len(redPixels)+len(blackPixels) == 0 {
		return
	}

	maxRadius := cs
	for _, ra := range anchors {
		r := math.Max(cs*0.95, (ra.deltaH*cfg.LevelHeight/0.25)*0.64)
		if r > maxRadius {
			maxRadius = r
		}
	}
	iters := clampInt(int(maxRadius*7), 180, 450)
	const omega = 1.65

	relaxSet := func(set []int) {
		for _, idx := range set {
			card := heights[idx-1] + heights[idx+1] + heights[idx-w] + heights[idx+w]
			diag := heights[idx-w-1] + heights[idx-w+1] + heights[idx+w-1] + heights[idx+w+1]
			avg := (4.0*card + diag) / 20.0
			heights[idx] += omega * (avg - heights[idx])
		}
	}

	for it := 0; it < iters; it++ {
		relaxSet(redPixels)
		relaxSet(blackPixels)
	}

	// Post-solve C1 feathering across the ellipse rim so the join with plateau/cliff is seamless.
	tmp := make([]float64, len(rimPixels))
	for pass := 0; pass < 6; pass++ {
		for i, idx := range rimPixels {
			card := heights[idx-1] + heights[idx+1] + heights[idx-w] + heights[idx+w]
			diag := heights[idx-w-1] + heights[idx-w+1] + heights[idx+w-1] + heights[idx+w+1]
			avg := (4.0*card + diag) / 20.0
			tmp[i] = vec.Lerp(heights[idx], avg, 0.65*rimFeather[idx])
		}
		for i, idx := range rimPixels {
			heights[idx] = tmp[i]
		}
	}
}

func applyWater(isWater []bool, heights []float64, w, h int, waterLevel float64) []int {
	// Distance transform (Manhattan up to 6 units) from water/lava pixels for smooth shoreline banks and sand shores.
	const maxDist = 6
	const bankDist = 4
	dist := make([]int, w*h)
	for i := range dist {
		if isWater[i] {
			dist[i] = 0
		} else {
			dist[i] = maxDist + 1
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			i := y*w + x
			if x > 0 && dist[i-1]+1 < dist[i] {
				dist[i] = dist[i-1] + 1
			}
			if y > 0 && dist[i-w]+1 < dist[i] {
				dist[i] = dist[i-w] + 1
			}
		}
	}
	for y := h - 1; y >= 0; y-- {
		for x := w - 1; x >= 0; x-- {
			i := y*w + x
			if x+1 < w && dist[i+1]+1 < dist[i] {
				dist[i] = dist[i+1] + 1
			}
			if y+1 < h && dist[i+w]+1 < dist[i] {
				dist[i] = dist[i+w] + 1
			}
		}
	}

	for i, d := range dist {
		if d == 0 {
			if heights[i] > waterLevel-1.2 {
				heights[i] = waterLevel - 1.2
			}
		} else if d <= bankDist {
			t := float64(d) / float64(bankDist)
			bankCap := vec.Lerp(waterLevel-0.6, heights[i], vec.Smoothstep(0, 1, t))
			if heights[i] > bankCap {
				heights[i] = bankCap
			}
		}
	}
	return dist
}

type roadSegment struct {
	a, b vec.Vec2
}

// collectRoadSegments connects adjacent '=' cells into smooth road centerline segments.
func collectRoadSegments(exp *mapfmt.Sketch) []roadSegment {
	var segs []roadSegment
	isRoad := func(c, r int) bool {
		if c < 0 || c >= exp.Cols || r < 0 || r >= exp.Rows {
			return false
		}
		f := exp.FeatureAt(c, r)
		return f == '='
	}

	// Build smooth rounded corner connections: if a road cell has 2+ neighbors, connect each neighbor's
	// edge midpoint to the cell center (and add subtle corner chamfering via quadratic midpoint smoothing).
	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if !isRoad(c, r) {
				continue
			}
			p0 := cellCenter(c, r, exp.CellSize)
			var cardNeighbors []vec.Vec2
			for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
				if isRoad(c+d[0], r+d[1]) {
					cardNeighbors = append(cardNeighbors, cellCenter(c+d[0], r+d[1], exp.CellSize))
				}
			}
			if len(cardNeighbors) == 2 {
				// Check if it's a 90-degree bend; if so, smooth the corner with a 3-segment arc!
				m0 := p0.Add(cardNeighbors[0]).Scale(0.5)
				m1 := p0.Add(cardNeighbors[1]).Scale(0.5)
				d0 := cardNeighbors[0].Sub(p0)
				d1 := cardNeighbors[1].Sub(p0)
				if math.Abs(d0.Cross(d1)) > 1.0 {
					q1 := quadBezier(m0, p0, m1, 0.33)
					q2 := quadBezier(m0, p0, m1, 0.67)
					segs = append(segs,
						roadSegment{a: m0, b: q1},
						roadSegment{a: q1, b: q2},
						roadSegment{a: q2, b: m1},
					)
				} else {
					segs = append(segs, roadSegment{a: m0, b: m1})
				}
			} else if len(cardNeighbors) > 0 {
				for _, pn := range cardNeighbors {
					mid := p0.Add(pn).Scale(0.5)
					segs = append(segs, roadSegment{a: p0, b: mid})
				}
			} else {
				// Isolated road cell or diagonal-only connection
				foundDiag := false
				for _, d := range [4][2]int{{1, 1}, {1, -1}, {-1, 1}, {-1, -1}} {
					if isRoad(c+d[0], r+d[1]) {
						pn := cellCenter(c+d[0], r+d[1], exp.CellSize)
						mid := p0.Add(pn).Scale(0.5)
						segs = append(segs, roadSegment{a: p0, b: mid})
						foundDiag = true
					}
				}
				if !foundDiag {
					segs = append(segs, roadSegment{a: p0, b: p0})
				}
			}
		}
	}
	return segs
}

func quadBezier(p0, p1, p2 vec.Vec2, t float64) vec.Vec2 {
	u := 1.0 - t
	return p0.Scale(u * u).Add(p1.Scale(2 * u * t)).Add(p2.Scale(t * t))
}

func distToSegment(p, a, b vec.Vec2) float64 {
	ab := b.Sub(a)
	l2 := ab.LenSq()
	if l2 < 1e-9 {
		return p.Dist(a)
	}
	t := vec.Clamp(p.Sub(a).Dot(ab)/l2, 0, 1)
	proj := a.Add(ab.Scale(t))
	return p.Dist(proj)
}

// applyRoadBedAndMask paints roadSurfMask along road segments and applies gentle bed flattening
// along the road corridor so roads feel graded without disturbing nearby cliffs or ramps.
func applyRoadBedAndMask(segs []roadSegment, heights []float64, isHazard []bool, roadSurfMask []bool, w, h, sw, sh int, cfg RefineConfig) {
	const roadHalfW = 3.6
	const bedHalfW = 5.5

	// 1. Mark 2-unit surface cells along road segments.
	for _, seg := range segs {
		minX := math.Min(seg.a.X, seg.b.X) - roadHalfW - 2
		maxX := math.Max(seg.a.X, seg.b.X) + roadHalfW + 2
		minY := math.Min(seg.a.Y, seg.b.Y) - roadHalfW - 2
		maxY := math.Max(seg.a.Y, seg.b.Y) + roadHalfW + 2
		cx0 := clampInt(int(math.Floor(minX))/mapfmt.SurfaceCellSize, 0, sw-1)
		cx1 := clampInt(int(math.Ceil(maxX))/mapfmt.SurfaceCellSize, 0, sw-1)
		cy0 := clampInt(int(math.Floor(minY))/mapfmt.SurfaceCellSize, 0, sh-1)
		cy1 := clampInt(int(math.Ceil(maxY))/mapfmt.SurfaceCellSize, 0, sh-1)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
			for cx := cx0; cx <= cx1; cx++ {
				if roadSurfMask[cy*sw+cx] {
					continue
				}
				wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
				if distToSegment(vec.V2(wx, wy), seg.a, seg.b) <= roadHalfW {
					roadSurfMask[cy*sw+cx] = true
				}
			}
		}
	}

	// 2. Collect 1-unit height pixels on the road bed for gentle cross-slope smoothing.
	bedWeight := make([]float64, w*h)
	var bedPixels []int
	for _, seg := range segs {
		minX := clampInt(int(math.Floor(math.Min(seg.a.X, seg.b.X)-bedHalfW))-1, 2, w-3)
		maxX := clampInt(int(math.Ceil(math.Max(seg.a.X, seg.b.X)+bedHalfW))+1, 2, w-3)
		minY := clampInt(int(math.Floor(math.Min(seg.a.Y, seg.b.Y)-bedHalfW))-1, 2, h-3)
		maxY := clampInt(int(math.Ceil(math.Max(seg.a.Y, seg.b.Y)+bedHalfW))+1, 2, h-3)
		for y := minY; y <= maxY; y++ {
			fy := float64(y) + 0.5
			for x := minX; x <= maxX; x++ {
				idx := y*w + x
				if isHazard[idx] {
					continue
				}
				d := distToSegment(vec.V2(float64(x)+0.5, fy), seg.a, seg.b)
				if d < bedHalfW {
					wt := 1.0 - vec.Smoothstep(roadHalfW*0.7, bedHalfW, d)
					if wt > bedWeight[idx] {
						if bedWeight[idx] == 0 {
							bedPixels = append(bedPixels, idx)
						}
						bedWeight[idx] = wt
					}
				}
			}
		}
	}

	if len(bedPixels) == 0 {
		return
	}
	// Edge-preserving gentle smoothing pass along the road bed (never pulls across cliff steps).
	tmp := make([]float64, len(bedPixels))
	maxDiff := cfg.LevelHeight * 0.42
	for pass := 0; pass < 3; pass++ {
		for i, idx := range bedPixels {
			h0 := heights[idx]
			sum := h0 * 2.0
			wSum := 2.0
			for _, off := range [8]int{-1, 1, -w, w, -w - 1, -w + 1, w - 1, w + 1} {
				nIdx := idx + off
				if isHazard[nIdx] {
					continue
				}
				hn := heights[nIdx]
				if math.Abs(hn-h0) <= maxDiff {
					sum += hn
					wSum += 1.0
				}
			}
			avg := sum / wSum
			tmp[i] = vec.Lerp(h0, avg, 0.55*bedWeight[idx])
		}
		for i, idx := range bedPixels {
			heights[idx] = tmp[i]
		}
	}
}

func flattenPad(heights []float64, w, h int, cx, cy, innerR, outerR float64) {
	ix := clampInt(int(math.Round(cx)), 0, w-1)
	iy := clampInt(int(math.Round(cy)), 0, h-1)
	targetH := heights[iy*w+ix]
	r := int(math.Ceil(outerR)) + 1
	minX := clampInt(ix-r, 0, w-1)
	maxX := clampInt(ix+r, 0, w-1)
	minY := clampInt(iy-r, 0, h-1)
	maxY := clampInt(iy+r, 0, h-1)
	for y := minY; y <= maxY; y++ {
		for x := minX; x <= maxX; x++ {
			d := math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy)
			if d >= outerR {
				continue
			}
			t := 1.0 - vec.Smoothstep(innerR, outerR, d)
			idx := y*w + x
			heights[idx] = vec.Lerp(heights[idx], targetH, t)
		}
	}
}

// generateBridges turns connected 'B' (narrow) and 'D' (wide) sketch cells into destructible BridgeSpecs.
func generateBridges(exp *mapfmt.Sketch) []mapfmt.BridgeSpec {
	visited := make([]bool, exp.Cols*exp.Rows)
	var bridges []mapfmt.BridgeSpec
	nextBridgeID := 1
	nextSegID := 1

	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			f := exp.FeatureAt(c, r)
			if (f != 'B' && f != 'D') || visited[r*exp.Cols+c] {
				continue
			}
			// BFS connected component of same bridge char
			narrow := f == 'B'
			width := 14.0
			if narrow {
				width = 6.0
			}
			comp := floodFeatureComponent(exp, c, r, f, visited)
			if len(comp) == 0 {
				continue
			}
			// Determine bridge orientation (horizontal vs vertical span)
			minC, maxC, minR, maxR := comp[0][0], comp[0][0], comp[0][1], comp[0][1]
			for _, cell := range comp[1:] {
				if cell[0] < minC {
					minC = cell[0]
				}
				if cell[0] > maxC {
					maxC = cell[0]
				}
				if cell[1] < minR {
					minR = cell[1]
				}
				if cell[1] > maxR {
					maxR = cell[1]
				}
			}
			horizontal := (maxC - minC) >= (maxR - minR)
			if maxC == minC && maxR == minR {
				// Single cell: check whether dry land is left/right or top/bottom
				leftDry := exp.FeatureAt(minC-1, minR) != '~' && exp.FeatureAt(minC-1, minR) != 'L'
				rightDry := exp.FeatureAt(minC+1, minR) != '~' && exp.FeatureAt(minC+1, minR) != 'L'
				horizontal = leftDry || rightDry
			}
			cs := float64(exp.CellSize)
			var pStart, pEnd vec.Vec2
			var angle float64
			if horizontal {
				midY := (float64(minR+maxR)*0.5 + 0.5) * cs
				pStart = vec.V2(float64(minC)*cs-2.0, midY)
				pEnd = vec.V2(float64(maxC+1)*cs+2.0, midY)
				angle = 0
			} else {
				midX := (float64(minC+maxC)*0.5 + 0.5) * cs
				pStart = vec.V2(midX, float64(minR)*cs-2.0)
				pEnd = vec.V2(midX, float64(maxR+1)*cs+2.0)
				angle = math.Pi * 0.5
			}
			span := pStart.Dist(pEnd)
			segCount := maxInt(2, int(math.Round(span/8.0)))
			segs := make([]mapfmt.BridgeSegmentSpec, 0, segCount)
			for i := 0; i < segCount; i++ {
				t := (float64(i) + 0.5) / float64(segCount)
				pos := pStart.Lerp(pEnd, t)
				segs = append(segs, mapfmt.BridgeSegmentSpec{
					ID:    nextSegID,
					Pos:   pos,
					Angle: angle,
					Width: width,
				})
				nextSegID++
			}
			bridges = append(bridges, mapfmt.BridgeSpec{
				ID:       nextBridgeID,
				Narrow:   narrow,
				Width:    width,
				Segments: segs,
			})
			nextBridgeID++
		}
	}
	return bridges
}

// spatialObstacleIndex accelerates obstacle overlap checks during refinement.
type spatialObstacleIndex struct {
	cellSize float64
	buckets  map[[2]int][]mapfmt.ObstacleSpec
}

func newSpatialObstacleIndex(cellSize float64, initial []mapfmt.ObstacleSpec) *spatialObstacleIndex {
	idx := &spatialObstacleIndex{
		cellSize: cellSize,
		buckets:  make(map[[2]int][]mapfmt.ObstacleSpec),
	}
	for _, o := range initial {
		idx.add(o)
	}
	return idx
}

func (s *spatialObstacleIndex) add(o mapfmt.ObstacleSpec) {
	gx := int(math.Floor(o.Pos.X / s.cellSize))
	gy := int(math.Floor(o.Pos.Y / s.cellSize))
	key := [2]int{gx, gy}
	s.buckets[key] = append(s.buckets[key], o)
}

func (s *spatialObstacleIndex) tooClose(pt vec.Vec2, selfRadius, extraGap float64) bool {
	searchR := selfRadius + extraGap + 18.0
	span := int(math.Ceil(searchR/s.cellSize)) + 1
	gx := int(math.Floor(pt.X / s.cellSize))
	gy := int(math.Floor(pt.Y / s.cellSize))
	for dy := -span; dy <= span; dy++ {
		for dx := -span; dx <= span; dx++ {
			for _, prev := range s.buckets[[2]int{gx + dx, gy + dy}] {
				if pt.Dist(prev.Pos) < prev.Scale+selfRadius+extraGap {
					return true
				}
			}
		}
	}
	return false
}

func isNearRoadSurface(surfaces []uint8, sw, sh int, pt vec.Vec2, radius float64) bool {
	cx0 := clampInt(int(math.Floor(pt.X-radius))/mapfmt.SurfaceCellSize, 0, sw-1)
	cx1 := clampInt(int(math.Ceil(pt.X+radius))/mapfmt.SurfaceCellSize, 0, sw-1)
	cy0 := clampInt(int(math.Floor(pt.Y-radius))/mapfmt.SurfaceCellSize, 0, sh-1)
	cy1 := clampInt(int(math.Ceil(pt.Y+radius))/mapfmt.SurfaceCellSize, 0, sh-1)
	for cy := cy0; cy <= cy1; cy++ {
		for cx := cx0; cx <= cx1; cx++ {
			if surfaces[cy*sw+cx] == SurfRoad {
				return true
			}
		}
	}
	return false
}

func isNearHazardSurface(surfaces []uint8, sw, sh int, pt vec.Vec2, radius float64) bool {
	cx0 := clampInt(int(math.Floor(pt.X-radius))/mapfmt.SurfaceCellSize, 0, sw-1)
	cx1 := clampInt(int(math.Ceil(pt.X+radius))/mapfmt.SurfaceCellSize, 0, sw-1)
	cy0 := clampInt(int(math.Floor(pt.Y-radius))/mapfmt.SurfaceCellSize, 0, sh-1)
	cy1 := clampInt(int(math.Ceil(pt.Y+radius))/mapfmt.SurfaceCellSize, 0, sh-1)
	for cy := cy0; cy <= cy1; cy++ {
		for cx := cx0; cx <= cx1; cx++ {
			sf := surfaces[cy*sw+cx]
			if sf == SurfWater || sf == SurfLava {
				return true
			}
		}
	}
	return false
}

func tooCloseToPoints(pt vec.Vec2, pts []vec.Vec2, minDist float64) bool {
	minDistSq := minDist * minDist
	for _, p := range pts {
		if pt.DistSq(p) < minDistSq {
			return true
		}
	}
	return false
}

func distToSymmetrySeam(pt vec.Vec2, w, h int, sym mapfmt.Symmetry) float64 {
	switch sym {
	case mapfmt.SymmetryMirrorX, mapfmt.SymmetryRot180:
		return math.Abs(pt.X - float64(w)*0.5)
	case mapfmt.SymmetryMirrorY:
		return math.Abs(pt.Y - float64(h)*0.5)
	default:
		return 1e9
	}
}

func inCanonicalHalf(c, r, cols, rows int, sym mapfmt.Symmetry) bool {
	switch sym {
	case mapfmt.SymmetryMirrorX, mapfmt.SymmetryRot180:
		return c < cols/2
	case mapfmt.SymmetryMirrorY:
		return r < rows/2
	default:
		return true
	}
}

func mirrorPoint(pt vec.Vec2, w, h int, sym mapfmt.Symmetry) vec.Vec2 {
	switch sym {
	case mapfmt.SymmetryMirrorX:
		return vec.V2(float64(w)-pt.X, pt.Y)
	case mapfmt.SymmetryMirrorY:
		return vec.V2(pt.X, float64(h)-pt.Y)
	case mapfmt.SymmetryRot180:
		return vec.V2(float64(w)-pt.X, float64(h)-pt.Y)
	default:
		return pt
	}
}

func mirrorAngle(ang float64, sym mapfmt.Symmetry) float64 {
	switch sym {
	case mapfmt.SymmetryMirrorX:
		return math.Pi - ang
	case mapfmt.SymmetryMirrorY:
		return -ang
	case mapfmt.SymmetryRot180:
		return ang + math.Pi
	default:
		return ang
	}
}

func mirrorObstacleSpec(o mapfmt.ObstacleSpec, w, h int, sym mapfmt.Symmetry, newID int) mapfmt.ObstacleSpec {
	m := o
	m.ID = newID
	m.Pos = mirrorPoint(o.Pos, w, h, sym)
	m.Rotation = mirrorAngle(o.Rotation, sym)
	m.Polygon = make([]vec.Vec2, len(o.Polygon))
	for i, p := range o.Polygon {
		m.Polygon[i] = mirrorPoint(p, w, h, sym)
	}
	ensurePositiveWinding(m.Polygon)
	return m
}

func ensurePositiveWinding(poly []vec.Vec2) {
	if polygonSignedArea(poly) < 0 {
		for i, j := 0, len(poly)-1; i < j; i, j = i+1, j-1 {
			poly[i], poly[j] = poly[j], poly[i]
		}
	}
}

func makeRectPoly(center vec.Vec2, halfW, halfH, angle float64) []vec.Vec2 {
	ux, uy := math.Cos(angle), math.Sin(angle)
	vx, vy := -uy, ux
	corners := []vec.Vec2{
		center.Add(vec.V2(-ux*halfW-vx*halfH, -uy*halfW-vy*halfH)),
		center.Add(vec.V2(ux*halfW-vx*halfH, uy*halfW-vy*halfH)),
		center.Add(vec.V2(ux*halfW+vx*halfH, uy*halfW+vy*halfH)),
		center.Add(vec.V2(-ux*halfW+vx*halfH, -uy*halfW+vy*halfH)),
	}
	ensurePositiveWinding(corners)
	return corners
}

func generateRockFormations(exp *mapfmt.Sketch, heights []float32, surfaces []uint8, cfg RefineConfig, markers, ramps []vec.Vec2, nextID *int) []mapfmt.ObstacleSpec {
	var out []mapfmt.ObstacleSpec
	cs := float64(exp.CellSize)
	w, h := exp.Width, exp.Height
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	spatial := newSpatialObstacleIndex(24.0, nil)

	tooCloseToReserved := func(pt vec.Vec2, minMarker, minRamp float64) bool {
		return tooCloseToPoints(pt, markers, minMarker) || tooCloseToPoints(pt, ramps, minRamp)
	}

	makeRock := func(center vec.Vec2, radius, height float64, c, r, sub int) mapfmt.ObstacleSpec {
		cc, cr := canonicalCell(c, r, exp.Cols, exp.Rows, exp.Symmetry)
		numVerts := 6 + (int(hash2D(int64(cc*7+sub), int64(cr*11+sub), cfg.Seed+703)) % 3) // 6..8 verts
		rot := math.Pi * hashFloat(int64(cc*5+sub), int64(cr*13+sub), cfg.Seed+709)
		poly := make([]vec.Vec2, numVerts)
		for i := 0; i < numVerts; i++ {
			ang := rot + float64(i)*(2*math.Pi/float64(numVerts))
			radJitter := 0.74 + 0.38*(0.5+0.5*hashFloat(int64(cc*13+i*3+sub), int64(cr*17+i*5+sub), cfg.Seed+719))
			pt := vec.FromAngle(ang).Scale(radius * radJitter)
			pt = reflectLocalVec(pt, c, r, exp.Cols, exp.Rows, exp.Symmetry)
			poly[i] = center.Add(pt)
		}
		ensurePositiveWinding(poly)
		spec := mapfmt.ObstacleSpec{
			ID:       *nextID,
			Type:     "rock",
			Pos:      center,
			Rotation: rot,
			Scale:    radius,
			Height:   height,
			Polygon:  poly,
		}
		*nextID++
		return spec
	}

	// 1. Primary rock formation clusters on 'r' cells (main outcrop + 1-2 smaller satellite stones).
	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if exp.FeatureAt(c, r) != 'r' {
				continue
			}
			center := cellCenter(c, r, exp.CellSize)
			if tooCloseToReserved(center, cs*0.75, cs*0.65) || isNearRoadSurface(surfaces, sw, sh, center, 5.5) {
				continue
			}
			cc, cr := canonicalCell(c, r, exp.Cols, exp.Rows, exp.Symmetry)
			baseRadius := cs * (0.24 + 0.11*(0.5+0.5*hashFloat(int64(cc), int64(cr), cfg.Seed+701)))
			baseHeight := cfg.RockHeight * (0.80 + 0.35*(0.5+0.5*hashFloat(int64(cc), int64(cr), cfg.Seed+727)))
			rock := makeRock(center, baseRadius, baseHeight, c, r, 0)
			out = append(out, rock)
			spatial.add(rock)

			// Add 1-2 smaller flanking stones around the outcrop
			satCount := 1 + (int(hash2D(int64(cc), int64(cr), cfg.Seed+733)) % 2)
			for s := 1; s <= satCount; s++ {
				ang := math.Pi * hashFloat(int64(cc*3+s), int64(cr*5+s), cfg.Seed+739)
				dist := baseRadius * (1.15 + 0.45*(0.5+0.5*hashFloat(int64(cc+s), int64(cr-s), cfg.Seed+743)))
				off := reflectLocalVec(vec.FromAngle(ang).Scale(dist), c, r, exp.Cols, exp.Rows, exp.Symmetry)
				satPos := center.Add(off)
				if satPos.X < 6 || satPos.X > float64(w-6) || satPos.Y < 6 || satPos.Y > float64(h-6) {
					continue
				}
				if float64(heights[int(satPos.Y)*w+int(satPos.X)]) < cfg.WaterLevel+0.4 {
					continue
				}
				if tooCloseToReserved(satPos, cs*0.65, cs*0.60) || isNearRoadSurface(surfaces, sw, sh, satPos, 5.5) {
					continue
				}
				satRad := 1.4 + 1.2*(0.5+0.5*hashFloat(int64(cc*7+s), int64(cr*11+s), cfg.Seed+751))
				satH := 2.4 + 2.2*(0.5+0.5*hashFloat(int64(cc*13+s), int64(cr*17+s), cfg.Seed+757))
				sat := makeRock(satPos, satRad, satH, c, r, s)
				out = append(out, sat)
				spatial.add(sat)
			}
		}
	}

	// 2. Scatter smaller natural random stones across open dry ground (symmetric if sketch is symmetric),
	// keeping well clear of markers, ramps, roads, cliffs, and map edges so they never pinch movement routes.
	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			feat := exp.FeatureAt(c, r)
			if feat != '.' && feat != 'h' {
				continue
			}
			cc, cr := canonicalCell(c, r, exp.Cols, exp.Rows, exp.Symmetry)
			// ~32% of open cells get 1-2 scattered stones
			roll := 0.5 + 0.5*hashFloat(int64(cc), int64(cr), cfg.Seed+809)
			if roll > 0.34 {
				continue
			}
			count := 1
			if roll < 0.12 {
				count = 2
			}
			base := cellCenter(c, r, exp.CellSize)
			for s := 0; s < count; s++ {
				ox := hashFloat(int64(cc*19+s), int64(cr*23+s), cfg.Seed+811) * cs * 0.34
				oy := hashFloat(int64(cc*29+s), int64(cr*31+s), cfg.Seed+821) * cs * 0.34
				off := reflectLocalVec(vec.V2(ox, oy), c, r, exp.Cols, exp.Rows, exp.Symmetry)
				pt := base.Add(off)
				if pt.X < 10 || pt.X > float64(w-10) || pt.Y < 10 || pt.Y > float64(h-10) {
					continue
				}
				if tooCloseToReserved(pt, cs*1.05, cs*0.95) {
					continue
				}
				if isNearRoadSurface(surfaces, sw, sh, pt, 7.5) {
					continue
				}
				ix, iy := clampInt(int(pt.X), 0, w-1), clampInt(int(pt.Y), 0, h-1)
				if float64(heights[iy*w+ix]) < cfg.WaterLevel+0.8 {
					continue
				}
				if localMaxSlope(heights, w, h, ix, iy) > cfg.GentleMaxSlope*1.3 {
					continue
				}
				// Keep scattered stones spaced wider than XL unit diameter (11.0) so they never pinch lanes.
				if spatial.tooClose(pt, 0, 13.0) {
					continue
				}
				rad := 1.4 + 1.5*(0.5+0.5*hashFloat(int64(cc*37+s), int64(cr*41+s), cfg.Seed+827))
				rh := 2.0 + 2.6*(0.5+0.5*hashFloat(int64(cc*43+s), int64(cr*47+s), cfg.Seed+829))
				stone := makeRock(pt, rad, rh, c, r, 10+s)
				out = append(out, stone)
				spatial.add(stone)
			}
		}
	}

	return out
}

// generateBoulders places pushable dynamic boulders on 'b' cells.
func generateBoulders(exp *mapfmt.Sketch, heights []float32, surfaces []uint8, cfg RefineConfig, markers, ramps []vec.Vec2, existing []mapfmt.ObstacleSpec, nextID *int) []mapfmt.ObstacleSpec {
	w, h := exp.Width, exp.Height
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	cs := float64(exp.CellSize)
	spatial := newSpatialObstacleIndex(24.0, existing)
	var out []mapfmt.ObstacleSpec

	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if exp.FeatureAt(c, r) != 'b' || !inCanonicalHalf(c, r, exp.Cols, exp.Rows, exp.Symmetry) {
				continue
			}
			center := cellCenter(c, r, exp.CellSize)
			count := 1 + (int(hash2D(int64(c), int64(r), cfg.Seed+911)) % 2)
			for i := 0; i < count; i++ {
				ox := hashFloat(int64(c*13+i), int64(r*17+i), cfg.Seed+919) * cs * 0.28
				oy := hashFloat(int64(c*23+i), int64(r*29+i), cfg.Seed+929) * cs * 0.28
				pt := center.Add(vec.V2(ox, oy))
				rad := 2.0 + 0.8*(0.5+0.5*hashFloat(int64(c*31+i), int64(r*37+i), cfg.Seed+937))
				if pt.X < 10 || pt.X > float64(w-10) || pt.Y < 10 || pt.Y > float64(h-10) {
					continue
				}
				if distToSymmetrySeam(pt, w, h, exp.Symmetry) < rad+7.0 {
					continue
				}
				if tooCloseToPoints(pt, markers, cs*0.85) || tooCloseToPoints(pt, ramps, cs*0.85) {
					continue
				}
				if isNearRoadSurface(surfaces, sw, sh, pt, rad+6.0) || isNearHazardSurface(surfaces, sw, sh, pt, rad+3.0) {
					continue
				}
				if localMaxSlope(heights, w, h, clampInt(int(pt.X), 0, w-1), clampInt(int(pt.Y), 0, h-1)) > cfg.GentleMaxSlope*1.4 {
					continue
				}
				if spatial.tooClose(pt, rad, 12.0) {
					continue
				}
				rot := math.Pi * hashFloat(int64(c*41+i), int64(r*43+i), cfg.Seed+941)
				const numV = 7
				poly := make([]vec.Vec2, numV)
				for k := 0; k < numV; k++ {
					ang := rot + float64(k)*(2*math.Pi/numV)
					jr := 0.86 + 0.22*(0.5+0.5*hashFloat(int64(c*7+k), int64(r*11+i), cfg.Seed+947))
					poly[k] = pt.Add(vec.FromAngle(ang).Scale(rad * jr))
				}
				ensurePositiveWinding(poly)
				bh := 3.5 + 1.0*(0.5+0.5*hashFloat(int64(c*53+i), int64(r*59+i), cfg.Seed+953))
				spec := mapfmt.ObstacleSpec{
					ID:       *nextID,
					Type:     "boulder",
					Pos:      pt,
					Rotation: rot,
					Scale:    rad,
					Height:   bh,
					Polygon:  poly,
				}
				*nextID++
				out = append(out, spec)
				spatial.add(spec)
				if exp.Symmetry != mapfmt.SymmetryNone {
					ms := mirrorObstacleSpec(spec, w, h, exp.Symmetry, *nextID)
					*nextID++
					out = append(out, ms)
					spatial.add(ms)
				}
			}
		}
	}
	return out
}

// floodFeatureComponent returns all 4-connected cells of feature char `feat` inside the canonical half.
func floodFeatureComponent(exp *mapfmt.Sketch, startC, startR int, feat byte, visited []bool) [][2]int {
	var comp [][2]int
	queue := [][2]int{{startC, startR}}
	visited[startR*exp.Cols+startC] = true
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		comp = append(comp, cur)
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nc, nr := cur[0]+d[0], cur[1]+d[1]
			if nc < 0 || nc >= exp.Cols || nr < 0 || nr >= exp.Rows {
				continue
			}
			idx := nr*exp.Cols + nc
			if visited[idx] || exp.FeatureAt(nc, nr) != feat {
				continue
			}
			visited[idx] = true
			queue = append(queue, [2]int{nc, nr})
		}
	}
	return comp
}

func floodCanonicalComponent(exp *mapfmt.Sketch, startC, startR int, feat byte, visited []bool) [][2]int {
	var comp [][2]int
	queue := [][2]int{{startC, startR}}
	visited[startR*exp.Cols+startC] = true
	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		comp = append(comp, cur)
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nc, nr := cur[0]+d[0], cur[1]+d[1]
			if nc < 0 || nc >= exp.Cols || nr < 0 || nr >= exp.Rows {
				continue
			}
			if !inCanonicalHalf(nc, nr, exp.Cols, exp.Rows, exp.Symmetry) {
				continue
			}
			idx := nr*exp.Cols + nc
			if visited[idx] || exp.FeatureAt(nc, nr) != feat {
				continue
			}
			visited[idx] = true
			queue = append(queue, [2]int{nc, nr})
		}
	}
	return comp
}

// principalAxis returns the unit direction along the longest spread of a cell component.
func principalAxis(comp [][2]int, cellSize int, seed int64) (vec.Vec2, vec.Vec2) {
	var mean vec.Vec2
	for _, cell := range comp {
		mean = mean.Add(cellCenter(cell[0], cell[1], cellSize))
	}
	mean = mean.Scale(1.0 / float64(len(comp)))
	if len(comp) == 1 {
		ang := math.Pi * 0.25 * float64(int(hash2D(int64(comp[0][0]), int64(comp[0][1]), seed))%4)
		return mean, vec.FromAngle(ang)
	}
	var sxx, syy, sxy float64
	for _, cell := range comp {
		d := cellCenter(cell[0], cell[1], cellSize).Sub(mean)
		sxx += d.X * d.X
		syy += d.Y * d.Y
		sxy += d.X * d.Y
	}
	ang := 0.5 * math.Atan2(2*sxy, sxx-syy)
	return mean, vec.FromAngle(ang)
}

// generateRuins places clusters of 2-4 rectangular ruin buildings per 'u' zone with passable alleys,
// cleared away from HQs/flags/factories/roads/ramps, and paints subtle rubble aprons beneath them.
func generateRuins(exp *mapfmt.Sketch, heights []float32, surfaces []uint8, cfg RefineConfig, markers, ramps []vec.Vec2, existing []mapfmt.ObstacleSpec, nextID *int) []mapfmt.ObstacleSpec {
	w, h := exp.Width, exp.Height
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	cs := float64(exp.CellSize)
	visited := make([]bool, exp.Cols*exp.Rows)
	spatial := newSpatialObstacleIndex(24.0, existing)
	var out []mapfmt.ObstacleSpec

	paintRubble := func(center vec.Vec2, halfW, halfH, ang float64) {
		r := math.Hypot(halfW, halfH) + 2.5
		cx0 := clampInt(int(math.Floor(center.X-r))/mapfmt.SurfaceCellSize, 0, sw-1)
		cx1 := clampInt(int(math.Ceil(center.X+r))/mapfmt.SurfaceCellSize, 0, sw-1)
		cy0 := clampInt(int(math.Floor(center.Y-r))/mapfmt.SurfaceCellSize, 0, sh-1)
		cy1 := clampInt(int(math.Ceil(center.Y+r))/mapfmt.SurfaceCellSize, 0, sh-1)
		poly := makeRectPoly(center, halfW+1.8, halfH+1.8, ang)
		for cy := cy0; cy <= cy1; cy++ {
			wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
			for cx := cx0; cx <= cx1; cx++ {
				sIdx := cy*sw + cx
				sf := surfaces[sIdx]
				if sf == SurfWater || sf == SurfLava || sf == SurfRoad || sf == SurfRock {
					continue
				}
				if pointInConvexPoly(vec.V2(float64(cx*mapfmt.SurfaceCellSize)+1.0, wy), poly) {
					surfaces[sIdx] = SurfRubble
				}
			}
		}
	}

	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if exp.FeatureAt(c, r) != 'u' || visited[r*exp.Cols+c] || !inCanonicalHalf(c, r, exp.Cols, exp.Rows, exp.Symmetry) {
				continue
			}
			comp := floodCanonicalComponent(exp, c, r, 'u', visited)
			anchor := comp[0]
			// Town street orientation shared by the whole ruin cluster
			zoneAngle := hashFloat(int64(anchor[0]*7), int64(anchor[1]*11), cfg.Seed+1103) * math.Pi * 0.5
			targetCount := clampInt(len(comp)*2+1, 2, 10)
			if len(comp) == 1 {
				targetCount = 2 + (int(hash2D(int64(anchor[0]), int64(anchor[1]), cfg.Seed+1109)) % 2) // 2..3
			} else if len(comp) == 2 {
				targetCount = 3 + (int(hash2D(int64(anchor[0]), int64(anchor[1]), cfg.Seed+1109)) % 2) // 3..4
			}

			placed := 0
			attempts := targetCount * 10
			for a := 0; a < attempts && placed < targetCount; a++ {
				cell := comp[a%len(comp)]
				cc := cellCenter(cell[0], cell[1], exp.CellSize)
				ox := hashFloat(int64(cell[0]*17+a*3), int64(cell[1]*19+a*5), cfg.Seed+1117) * cs * 0.38
				oy := hashFloat(int64(cell[0]*23+a*7), int64(cell[1]*29+a*11), cfg.Seed+1123) * cs * 0.38
				pt := cc.Add(vec.V2(ox, oy))

				halfW := 2.8 + 1.8*(0.5+0.5*hashFloat(int64(cell[0]*31+a), int64(cell[1]*37+a), cfg.Seed+1129)) // 5.6..9.2 wide
				halfH := 2.2 + 1.3*(0.5+0.5*hashFloat(int64(cell[0]*41+a), int64(cell[1]*43+a), cfg.Seed+1151)) // 4.4..7.0 deep
				if a%2 == 1 {
					halfW, halfH = halfH, halfW
				}
				rad := math.Hypot(halfW, halfH)
				ang := zoneAngle + hashFloat(int64(a*13+cell[0]), int64(a*17+cell[1]), cfg.Seed+1153)*0.12

				if pt.X < rad+10 || pt.X > float64(w)-rad-10 || pt.Y < rad+10 || pt.Y > float64(h)-rad-10 {
					continue
				}
				if distToSymmetrySeam(pt, w, h, exp.Symmetry) < rad+7.0 {
					continue
				}
				if tooCloseToPoints(pt, markers, rad+14.0) || tooCloseToPoints(pt, ramps, rad+14.0) {
					continue
				}
				if isNearRoadSurface(surfaces, sw, sh, pt, rad+5.5) || isNearHazardSurface(surfaces, sw, sh, pt, rad+3.5) {
					continue
				}
				if localMaxSlope(heights, w, h, clampInt(int(pt.X), 0, w-1), clampInt(int(pt.Y), 0, h-1)) > cfg.GentleMaxSlope*1.15 {
					continue
				}
				// Passable alleys (>= 6.0u edge-to-edge gap between buildings/obstacles).
				if spatial.tooClose(pt, rad, 6.2) {
					continue
				}

				ruinH := 6.5 + 2.0*(0.5+0.5*hashFloat(int64(cell[0]*47+a), int64(cell[1]*53+a), cfg.Seed+1163))
				spec := mapfmt.ObstacleSpec{
					ID:       *nextID,
					Type:     "ruin",
					Pos:      pt,
					Rotation: ang,
					Scale:    rad,
					Height:   ruinH,
					Polygon:  makeRectPoly(pt, halfW, halfH, ang),
				}
				*nextID++
				out = append(out, spec)
				spatial.add(spec)
				paintRubble(pt, halfW, halfH, ang)
				placed++

				if exp.Symmetry != mapfmt.SymmetryNone {
					ms := mirrorObstacleSpec(spec, w, h, exp.Symmetry, *nextID)
					*nextID++
					out = append(out, ms)
					spatial.add(ms)
					paintRubble(ms.Pos, halfW, halfH, ms.Rotation)
				}
			}
		}
	}
	return out
}

// generateWallsAndFences places chains of short rectangular wall segments (and occasional fences)
// along 'w' zones while leaving navigable gaps.
func generateWallsAndFences(exp *mapfmt.Sketch, heights []float32, surfaces []uint8, cfg RefineConfig, markers, ramps []vec.Vec2, existing []mapfmt.ObstacleSpec, nextID *int) []mapfmt.ObstacleSpec {
	w, h := exp.Width, exp.Height
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	visited := make([]bool, exp.Cols*exp.Rows)
	spatial := newSpatialObstacleIndex(24.0, existing)
	var out []mapfmt.ObstacleSpec

	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if exp.FeatureAt(c, r) != 'w' || visited[r*exp.Cols+c] || !inCanonicalHalf(c, r, exp.Cols, exp.Rows, exp.Symmetry) {
				continue
			}
			comp := floodCanonicalComponent(exp, c, r, 'w', visited)
			mean, axis := principalAxis(comp, exp.CellSize, cfg.Seed+1301)
			ang := math.Atan2(axis.Y, axis.X)

			// Project cells along axis to determine span.
			minT, maxT := 1e9, -1e9
			cs := float64(exp.CellSize)
			for _, cell := range comp {
				p := cellCenter(cell[0], cell[1], exp.CellSize).Sub(mean)
				t := p.Dot(axis)
				if t-cs*0.42 < minT {
					minT = t - cs*0.42
				}
				if t+cs*0.42 > maxT {
					maxT = t + cs*0.42
				}
			}
			span := maxT - minT
			if span < 8.0 {
				minT = -4.5
				maxT = 4.5
				span = 9.0
			}

			// Walk along the span placing 8..10u wall segments with a periodic navigable gap (~13u).
			const segStep = 10.2
			totalSlots := maxInt(1, int(math.Floor(span/segStep)))
			segCounter := 0
			for s := 0; s < totalSlots; s++ {
				// Leave a navigable XL gap every 3rd slot on longer wall runs.
				if totalSlots >= 3 && s%3 == 2 {
					continue
				}
				t := minT + (float64(s)+0.5)*(span/float64(totalSlots))
				pt := mean.Add(axis.Scale(t))

				// Occasional fence on isolated 1-cell edges or end segments of a wall run.
				isFence := false
				roll := 0.5 + 0.5*hashFloat(int64(comp[0][0]*13+s), int64(comp[0][1]*17+s), cfg.Seed+1307)
				if (totalSlots == 1 && roll < 0.35) || (totalSlots >= 3 && (s == 0 || s == totalSlots-1) && roll < 0.30) {
					isFence = true
				}

				halfLen := 4.0 + 1.0*(0.5+0.5*hashFloat(int64(comp[0][0]*19+s), int64(comp[0][1]*23+s), cfg.Seed+1319)) // 8..10u
				halfThick := 0.80                                                                                       // 1.6u wide
				obsType := "wall"
				obsH := 4.5
				if isFence {
					obsType = "fence"
					obsH = 1.2
					halfLen = 3.8 + 0.7*(0.5+0.5*hashFloat(int64(comp[0][0]*29+s), int64(comp[0][1]*31+s), cfg.Seed+1321))
					halfThick = 0.50
				}
				rad := math.Hypot(halfLen, halfThick)

				if pt.X < rad+8 || pt.X > float64(w)-rad-8 || pt.Y < rad+8 || pt.Y > float64(h)-rad-8 {
					continue
				}
				if distToSymmetrySeam(pt, w, h, exp.Symmetry) < rad+7.0 {
					continue
				}
				if tooCloseToPoints(pt, markers, rad+14.0) || tooCloseToPoints(pt, ramps, rad+14.0) {
					continue
				}
				if isNearRoadSurface(surfaces, sw, sh, pt, rad+6.5) || isNearHazardSurface(surfaces, sw, sh, pt, rad+3.0) {
					continue
				}
				if localMaxSlope(heights, w, h, clampInt(int(pt.X), 0, w-1), clampInt(int(pt.Y), 0, h-1)) > cfg.GentleMaxSlope*1.25 {
					continue
				}
				if spatial.tooClose(pt, rad, 1.0) {
					continue
				}

				spec := mapfmt.ObstacleSpec{
					ID:       *nextID,
					Type:     obsType,
					Pos:      pt,
					Rotation: ang,
					Scale:    rad,
					Height:   obsH,
					Polygon:  makeRectPoly(pt, halfLen, halfThick, ang),
				}
				*nextID++
				out = append(out, spec)
				spatial.add(spec)
				segCounter++

				if exp.Symmetry != mapfmt.SymmetryNone {
					ms := mirrorObstacleSpec(spec, w, h, exp.Symmetry, *nextID)
					*nextID++
					out = append(out, ms)
					spatial.add(ms)
				}
			}
			_ = segCounter
		}
	}
	return out
}

// generateTankTraps places neat rows of anti-tank obstacles ('t') along each zone's long axis,
// keeping roads, ramps, markers, and mandatory XL bypass gaps open.
func generateTankTraps(exp *mapfmt.Sketch, heights []float32, surfaces []uint8, cfg RefineConfig, markers, ramps []vec.Vec2, existing []mapfmt.ObstacleSpec, nextID *int) []mapfmt.ObstacleSpec {
	w, h := exp.Width, exp.Height
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	cs := float64(exp.CellSize)
	visited := make([]bool, exp.Cols*exp.Rows)
	spatial := newSpatialObstacleIndex(24.0, existing)
	var out []mapfmt.ObstacleSpec

	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if exp.FeatureAt(c, r) != 't' || visited[r*exp.Cols+c] || !inCanonicalHalf(c, r, exp.Cols, exp.Rows, exp.Symmetry) {
				continue
			}
			comp := floodCanonicalComponent(exp, c, r, 't', visited)
			mean, axis := principalAxis(comp, exp.CellSize, cfg.Seed+1511)
			ang := math.Atan2(axis.Y, axis.X)

			minT, maxT := 1e9, -1e9
			for _, cell := range comp {
				p := cellCenter(cell[0], cell[1], exp.CellSize).Sub(mean)
				t := p.Dot(axis)
				if t-cs*0.36 < minT {
					minT = t - cs*0.36
				}
				if t+cs*0.36 > maxT {
					maxT = t + cs*0.36
				}
			}
			const spacing = 3.2
			const halfExt = 1.2
			span := maxT - minT
			count := clampInt(int(math.Floor(span/spacing))+1, 2, 16)

			// Place traps in clusters of up to 4 traps separated by ~13u XL bypass gaps so
			// tank-trap lines create tactical defenses without sealing off mandatory XL routes.
			runLen := 0
			skipUntil := -1e9
			for i := 0; i < count; i++ {
				t := minT + float64(i)*spacing
				if t < skipUntil {
					continue
				}
				if runLen >= 4 {
					runLen = 0
					skipUntil = t + 13.5
					continue
				}
				pt := mean.Add(axis.Scale(t))
				rad := halfExt * math.Sqrt2

				if pt.X < 10 || pt.X > float64(w-10) || pt.Y < 10 || pt.Y > float64(h-10) {
					continue
				}
				if distToSymmetrySeam(pt, w, h, exp.Symmetry) < rad+7.5 {
					continue
				}
				if tooCloseToPoints(pt, markers, rad+14.0) || tooCloseToPoints(pt, ramps, rad+14.0) {
					continue
				}
				if isNearRoadSurface(surfaces, sw, sh, pt, rad+7.5) || isNearHazardSurface(surfaces, sw, sh, pt, rad+3.0) {
					continue
				}
				if localMaxSlope(heights, w, h, clampInt(int(pt.X), 0, w-1), clampInt(int(pt.Y), 0, h-1)) > cfg.GentleMaxSlope*1.3 {
					continue
				}
				if spatial.tooClose(pt, halfExt, 0.5) {
					continue
				}

				spec := mapfmt.ObstacleSpec{
					ID:       *nextID,
					Type:     "tank_trap",
					Pos:      pt,
					Rotation: ang + math.Pi*0.25,
					Scale:    rad,
					Height:   1.4,
					Polygon:  makeRectPoly(pt, halfExt, halfExt, ang+math.Pi*0.25),
				}
				*nextID++
				out = append(out, spec)
				spatial.add(spec)
				runLen++

				if exp.Symmetry != mapfmt.SymmetryNone {
					ms := mirrorObstacleSpec(spec, w, h, exp.Symmetry, *nextID)
					*nextID++
					out = append(out, ms)
					spatial.add(ms)
				}
			}
		}
	}
	return out
}

// generateForestTrees populates Meta.Trees inside 'f' cells via deterministic symmetric Poisson-disk sampling,
// leaving organic clearings/paths and keeping tree counts performance-friendly (~250-900 on 1536x1536).
func generateForestTrees(exp *mapfmt.Sketch, heights []float32, surfaces []uint8, cfg RefineConfig, markers, ramps []vec.Vec2, obstacles []mapfmt.ObstacleSpec) []mapfmt.TreeSpec {
	w, h := exp.Width, exp.Height
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	cs := float64(exp.CellSize)

	// Collect canonical forest cells.
	var forestCells [][2]int
	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if exp.FeatureAt(c, r) == 'f' && inCanonicalHalf(c, r, exp.Cols, exp.Rows, exp.Symmetry) {
				forestCells = append(forestCells, [2]int{c, r})
			}
		}
	}
	if len(forestCells) == 0 {
		return nil
	}

	// Adapt Poisson spacing to total forest area so small scenes have dense groves
	// while large 1536x1536 / 2048x2048 maps stay cleanly in the ~250..850 tree sweet spot.
	symFactor := 1.0
	if exp.Symmetry != mapfmt.SymmetryNone {
		symFactor = 2.0
	}
	totalForestArea := float64(len(forestCells)) * cs * cs * symFactor
	spacing := 5.5
	if totalForestArea > 12000 {
		// Target ~650-800 trees max on big maps after clearings (~25% area skipped).
		spacing = math.Sqrt((totalForestArea * 0.72) / 760.0)
		spacing = vec.Clamp(spacing, 6.2, 24.0)
	}

	// Build spatial hash grid for fast Poisson minimum-distance checks.
	gridCell := spacing
	treeBuckets := make(map[[2]int][]vec.Vec2, len(forestCells)*2)
	tooCloseToTree := func(pt vec.Vec2) bool {
		gx := int(math.Floor(pt.X / gridCell))
		gy := int(math.Floor(pt.Y / gridCell))
		minSq := spacing * spacing
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				for _, prev := range treeBuckets[[2]int{gx + dx, gy + dy}] {
					if pt.DistSq(prev) < minSq {
						return true
					}
				}
			}
		}
		return false
	}
	addTreePoint := func(pt vec.Vec2) {
		gx := int(math.Floor(pt.X / gridCell))
		gy := int(math.Floor(pt.Y / gridCell))
		treeBuckets[[2]int{gx, gy}] = append(treeBuckets[[2]int{gx, gy}], pt)
	}

	obsIndex := newSpatialObstacleIndex(24.0, obstacles)
	clearingFreq := 1.0 / (cs * 1.45)

	// Determine how many jittered dart-throwing samples per forest cell to reach good Poisson coverage.
	samplesPerCell := clampInt(int(math.Ceil((cs*cs)/(spacing*spacing)*2.4)), 4, 32)
	var trees []mapfmt.TreeSpec
	nextTreeID := 1
	maxTrees := 900

	for _, cell := range forestCells {
		if len(trees) >= maxTrees {
			break
		}
		c, r := cell[0], cell[1]
		x0 := float64(c * exp.CellSize)
		y0 := float64(r * exp.CellSize)

		for s := 0; s < samplesPerCell; s++ {
			if len(trees) >= maxTrees {
				break
			}
			ux := 0.5 + 0.5*hashFloat(int64(c*97+s*13), int64(r*89+s*17), cfg.Seed+1709)
			uy := 0.5 + 0.5*hashFloat(int64(c*83+s*19), int64(r*79+s*23), cfg.Seed+1721)
			pt := vec.V2(x0+ux*cs, y0+uy*cs)

			if pt.X < 6 || pt.X > float64(w-6) || pt.Y < 6 || pt.Y > float64(h-6) {
				continue
			}
			if exp.Symmetry != mapfmt.SymmetryNone && distToSymmetrySeam(pt, w, h, exp.Symmetry) < spacing*0.55 {
				continue
			}
			// Organic clearings & forest paths (only on larger forests so tiny sandbox groves stay solid).
			if totalForestArea > 20000 {
				sx, sy := canonicalCoords(pt.X, pt.Y, w, h, exp.Symmetry)
				if FBM2D(sx*clearingFreq+11.7, sy*clearingFreq-7.3, cfg.Seed+1733, 2) > 0.36 {
					continue
				}
			}
			// Skip water, lava, roads, steep cliffs, markers, ramps, and static obstacles.
			if isNearHazardSurface(surfaces, sw, sh, pt, 3.0) || isNearRoadSurface(surfaces, sw, sh, pt, 5.5) {
				continue
			}
			ix, iy := clampInt(int(pt.X), 0, w-1), clampInt(int(pt.Y), 0, h-1)
			if float64(heights[iy*w+ix]) < cfg.WaterLevel+0.8 {
				continue
			}
			if localMaxSlope(heights, w, h, ix, iy) > cfg.GentleMaxSlope*1.25 {
				continue
			}
			if tooCloseToPoints(pt, markers, 15.0) || tooCloseToPoints(pt, ramps, 14.0) {
				continue
			}
			if obsIndex.tooClose(pt, 1.0, 2.5) {
				continue
			}
			if tooCloseToTree(pt) {
				continue
			}

			trunkR := 0.45 + 0.45*(0.5+0.5*hashFloat(int64(c*59+s), int64(r*61+s), cfg.Seed+1741))
			canopyH := 7.0 + 6.5*(0.5+0.5*hashFloat(int64(c*67+s), int64(r*71+s), cfg.Seed+1747))
			trees = append(trees, mapfmt.TreeSpec{
				ID:           nextTreeID,
				Pos:          pt,
				TrunkRadius:  trunkR,
				CanopyHeight: canopyH,
			})
			nextTreeID++
			addTreePoint(pt)

			if exp.Symmetry != mapfmt.SymmetryNone {
				mpt := mirrorPoint(pt, w, h, exp.Symmetry)
				trees = append(trees, mapfmt.TreeSpec{
					ID:           nextTreeID,
					Pos:          mpt,
					TrunkRadius:  trunkR,
					CanopyHeight: canopyH,
				})
				nextTreeID++
				addTreePoint(mpt)
			}
		}
	}
	return trees
}

func buildMarkersAndSectors(exp *mapfmt.Sketch, cfg RefineConfig) ([]mapfmt.HQSpec, []mapfmt.FactorySpec, []mapfmt.SectorSpec, []mapfmt.VehicleSpec, map[string]vec.Vec2) {
	var hqMarkers []mapfmt.SketchMarker
	var flagMarkers []mapfmt.SketchMarker
	var facMarkers []mapfmt.SketchMarker
	var vehMarkers []mapfmt.SketchMarker
	spots := make(map[string]vec.Vec2)

	for _, m := range exp.Markers {
		switch m.Kind {
		case mapfmt.MarkerHQ:
			hqMarkers = append(hqMarkers, m)
		case mapfmt.MarkerFlag:
			flagMarkers = append(flagMarkers, m)
		case mapfmt.MarkerFactory:
			facMarkers = append(facMarkers, m)
		case mapfmt.MarkerVehicle:
			vehMarkers = append(vehMarkers, m)
		case mapfmt.MarkerSpot:
			spots[m.Subtype] = cellCenter(m.Col, m.Row, exp.CellSize)
		}
	}

	sortMarkers := func(ms []mapfmt.SketchMarker) {
		sort.Slice(ms, func(i, j int) bool {
			if ms[i].Col != ms[j].Col {
				return ms[i].Col < ms[j].Col
			}
			return ms[i].Row < ms[j].Row
		})
	}
	sortMarkers(hqMarkers)
	sortMarkers(flagMarkers)
	sortMarkers(facMarkers)
	sortMarkers(vehMarkers)

	var hqs []mapfmt.HQSpec
	var sectors []mapfmt.SectorSpec

	for p, m := range hqMarkers {
		pos := cellCenter(m.Col, m.Row, exp.CellSize)
		sid := len(sectors)
		hqs = append(hqs, mapfmt.HQSpec{
			Player:     p,
			SectorID:   sid,
			Pos:        pos,
			SketchCell: [2]int{m.Col, m.Row},
		})
		sectors = append(sectors, mapfmt.SectorSpec{
			ID:         sid,
			Name:       fmt.Sprintf("Home %d", p+1),
			HomePlayer: p,
			HasFlag:    false,
			CenterPos:  pos,
			Income:     cfg.HomeSectorIncome,
			SketchCell: [2]int{m.Col, m.Row},
		})
	}

	for i, m := range flagMarkers {
		pos := cellCenter(m.Col, m.Row, exp.CellSize)
		sid := len(sectors)
		sectors = append(sectors, mapfmt.SectorSpec{
			ID:         sid,
			Name:       fmt.Sprintf("Sector %d", i+1),
			HomePlayer: -1,
			HasFlag:    true,
			FlagPos:    pos,
			CenterPos:  pos,
			Income:     cfg.SectorIncome,
			SketchCell: [2]int{m.Col, m.Row},
		})
	}

	var factories []mapfmt.FactorySpec
	for i, m := range facMarkers {
		pos := cellCenter(m.Col, m.Row, exp.CellSize)
		factories = append(factories, mapfmt.FactorySpec{
			ID:         i + 1,
			SectorID:   -1, // filled after Voronoi
			Pos:        pos,
			SketchCell: [2]int{m.Col, m.Row},
		})
	}

	mapCenter := vec.V2(float64(exp.Width)*0.5, float64(exp.Height)*0.5)
	var abandoned []mapfmt.VehicleSpec
	for _, m := range vehMarkers {
		pos := cellCenter(m.Col, m.Row, exp.CellSize)
		// Face symmetrically toward the map centre with small deterministic jitter.
		cc, cr := canonicalCell(m.Col, m.Row, exp.Cols, exp.Rows, exp.Symmetry)
		baseAng := math.Atan2(mapCenter.Y-pos.Y, mapCenter.X-pos.X)
		jitter := hashFloat(int64(cc*11), int64(cr*13), cfg.Seed+1907) * 0.45
		if !inCanonicalHalf(m.Col, m.Row, exp.Cols, exp.Rows, exp.Symmetry) && (exp.Symmetry == mapfmt.SymmetryMirrorX || exp.Symmetry == mapfmt.SymmetryMirrorY) {
			jitter = -jitter
		}
		abandoned = append(abandoned, mapfmt.VehicleSpec{
			Type:       m.Subtype,
			Pos:        pos,
			Angle:      baseAng + jitter,
			SketchCell: [2]int{m.Col, m.Row},
		})
	}

	if len(spots) == 0 {
		spots = nil
	}
	return hqs, factories, sectors, abandoned, spots
}

type dijkNode struct {
	idx      int
	sectorID int16
	dist     float64
}

// typedMinHeap avoids interface boxing allocations in buildNudgedVoronoi.
type typedMinHeap []dijkNode

func (h *typedMinHeap) less(i, j int) bool {
	a, b := (*h)[i], (*h)[j]
	if a.dist != b.dist {
		return a.dist < b.dist
	}
	if a.sectorID != b.sectorID {
		return a.sectorID < b.sectorID
	}
	return a.idx < b.idx
}

func (h *typedMinHeap) push(n dijkNode) {
	*h = append(*h, n)
	i := len(*h) - 1
	for i > 0 {
		p := (i - 1) >> 1
		if !h.less(i, p) {
			break
		}
		(*h)[i], (*h)[p] = (*h)[p], (*h)[i]
		i = p
	}
}

func (h *typedMinHeap) pop() dijkNode {
	s := *h
	top := s[0]
	last := len(s) - 1
	s[0] = s[last]
	*h = s[:last]
	n := len(*h)
	i := 0
	for {
		l := 2*i + 1
		if l >= n {
			break
		}
		smallest := l
		if r := l + 1; r < n && h.less(r, l) {
			smallest = r
		}
		if !h.less(smallest, i) {
			break
		}
		(*h)[i], (*h)[smallest] = (*h)[smallest], (*h)[i]
		i = smallest
	}
	return top
}

// buildNudgedVoronoi computes sector ownership on the 2-unit grid using multi-source Dijkstra
// with high traversal cost across cliffs and water so borders naturally align to terrain breaks.
func buildNudgedVoronoi(sectors []mapfmt.SectorSpec, heights []float32, surfaces []uint8, w, h int, cfg RefineConfig) []int16 {
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	grid := make([]int16, sw*sh)
	if len(sectors) == 0 {
		return grid
	}
	dist := make([]float64, sw*sh)
	for i := range dist {
		dist[i] = math.Inf(1)
		grid[i] = -1
	}

	// Precompute cell traversal penalty: cliffs and water strongly resist border crossing.
	cellCost := make([]float64, sw*sh)
	for cy := 0; cy < sh; cy++ {
		wy := cy*mapfmt.SurfaceCellSize + 1
		for cx := 0; cx < sw; cx++ {
			wx := cx*mapfmt.SurfaceCellSize + 1
			idx := cy*sw + cx
			if surfaces[idx] == SurfWater || surfaces[idx] == SurfLava {
				cellCost[idx] = 6.0
				continue
			}
			slope := localMaxSlope(heights, w, h, wx, wy)
			if slope > cfg.MaxSlope {
				cellCost[idx] = 8.0
			} else if slope > cfg.GentleMaxSlope {
				cellCost[idx] = 1.8
			} else {
				cellCost[idx] = 1.0
			}
		}
	}

	pq := make(typedMinHeap, 0, sw*sh/4)
	for _, s := range sectors {
		cx := clampInt(int(s.CenterPos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(s.CenterPos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		idx := cy*sw + cx
		dist[idx] = 0
		grid[idx] = int16(s.ID)
		pq.push(dijkNode{idx: idx, sectorID: int16(s.ID), dist: 0})
	}

	dirs := [8][2]int{
		{-1, 0}, {1, 0}, {0, -1}, {0, 1},
		{-1, -1}, {1, -1}, {-1, 1}, {1, 1},
	}
	dirLen := [8]float64{1, 1, 1, 1, math.Sqrt2, math.Sqrt2, math.Sqrt2, math.Sqrt2}

	for len(pq) > 0 {
		cur := pq.pop()
		if cur.dist > dist[cur.idx] {
			continue
		}
		cx, cy := cur.idx%sw, cur.idx/sw
		curCost := cellCost[cur.idx]
		for k, d := range dirs {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
				continue
			}
			nidx := ny*sw + nx
			step := dirLen[k] * 0.5 * (curCost + cellCost[nidx])
			nd := cur.dist + step
			if nd < dist[nidx] || (nd == dist[nidx] && cur.sectorID < grid[nidx]) {
				dist[nidx] = nd
				grid[nidx] = cur.sectorID
				pq.push(dijkNode{idx: nidx, sectorID: cur.sectorID, dist: nd})
			}
		}
	}

	for i := range grid {
		if grid[i] < 0 {
			grid[i] = 0
		}
	}
	return grid
}

func boxBlurSeparable(src, tmp, dst []float64, w, h, radius int) {
	if radius <= 0 {
		copy(dst, src)
		return
	}
	inv := 1.0 / float64(2*radius+1)
	for y := 0; y < h; y++ {
		row := y * w
		sum := src[row] * float64(radius+1)
		for dx := 1; dx <= radius; dx++ {
			sum += src[row+clampInt(dx, 0, w-1)]
		}
		tmp[row] = sum * inv
		for x := 1; x < w; x++ {
			sum += src[row+clampInt(x+radius, 0, w-1)] - src[row+clampInt(x-radius-1, 0, w-1)]
			tmp[row+x] = sum * inv
		}
	}
	for x := 0; x < w; x++ {
		sum := tmp[x] * float64(radius+1)
		for dy := 1; dy <= radius; dy++ {
			sum += tmp[clampInt(dy, 0, h-1)*w+x]
		}
		dst[x] = sum * inv
		for y := 1; y < h; y++ {
			sum += tmp[clampInt(y+radius, 0, h-1)*w+x] - tmp[clampInt(y-radius-1, 0, h-1)*w+x]
			dst[y*w+x] = sum * inv
		}
	}
}

func localMaxSlope(heights []float32, w, h, x, y int) float64 {
	x0 := clampInt(x-1, 0, w-1)
	x1 := clampInt(x+1, 0, w-1)
	y0 := clampInt(y-1, 0, h-1)
	y1 := clampInt(y+1, 0, h-1)
	gx := float64(heights[y*w+x1]-heights[y*w+x0]) / float64(maxInt(1, x1-x0))
	gy := float64(heights[y1*w+x]-heights[y0*w+x]) / float64(maxInt(1, y1-y0))
	return math.Hypot(gx, gy)
}

func canonicalCoords(x, y float64, w, h int, sym mapfmt.Symmetry) (float64, float64) {
	fw, fh := float64(w), float64(h)
	switch sym {
	case mapfmt.SymmetryMirrorX:
		if x > fw*0.5 {
			x = fw - x
		}
	case mapfmt.SymmetryMirrorY:
		if y > fh*0.5 {
			y = fh - y
		}
	case mapfmt.SymmetryRot180:
		if x > fw*0.5 {
			x = fw - x
			y = fh - y
		}
	}
	return x, y
}

func reflectWarp(dx, dy, x, y float64, w, h int, sym mapfmt.Symmetry) (float64, float64) {
	fw, fh := float64(w), float64(h)
	switch sym {
	case mapfmt.SymmetryMirrorX:
		if x > fw*0.5 {
			dx = -dx
		}
	case mapfmt.SymmetryMirrorY:
		if y > fh*0.5 {
			dy = -dy
		}
	case mapfmt.SymmetryRot180:
		if x > fw*0.5 {
			dx = -dx
			dy = -dy
		}
	}
	return dx, dy
}

func canonicalCell(c, r, cols, rows int, sym mapfmt.Symmetry) (int, int) {
	switch sym {
	case mapfmt.SymmetryMirrorX:
		if c >= cols/2 {
			c = cols - 1 - c
		}
	case mapfmt.SymmetryMirrorY:
		if r >= rows/2 {
			r = rows - 1 - r
		}
	case mapfmt.SymmetryRot180:
		if c >= cols/2 {
			c = cols - 1 - c
			r = rows - 1 - r
		}
	}
	return c, r
}

func reflectLocalVec(v vec.Vec2, c, r, cols, rows int, sym mapfmt.Symmetry) vec.Vec2 {
	switch sym {
	case mapfmt.SymmetryMirrorX:
		if c >= cols/2 {
			v.X = -v.X
		}
	case mapfmt.SymmetryMirrorY:
		if r >= rows/2 {
			v.Y = -v.Y
		}
	case mapfmt.SymmetryRot180:
		if c >= cols/2 {
			v.X = -v.X
			v.Y = -v.Y
		}
	}
	return v
}

func borderDamp(x, y float64, w, h int, margin float64) float64 {
	d := math.Min(math.Min(x, float64(w)-x), math.Min(y, float64(h)-y))
	return vec.Smoothstep(0, margin, d)
}

func cellCenter(col, row, cellSize int) vec.Vec2 {
	return vec.V2((float64(col)+0.5)*float64(cellSize), (float64(row)+0.5)*float64(cellSize))
}

func biomeBaseSurface(biome string) uint8 {
	switch biome {
	case "desert":
		return SurfSand
	case "arctic":
		return SurfSnow
	case "volcanic":
		return SurfRock
	default:
		return SurfGround
	}
}

func polygonSignedArea(pts []vec.Vec2) float64 {
	if len(pts) < 3 {
		return 0
	}
	area := 0.0
	for i := range pts {
		j := (i + 1) % len(pts)
		area += pts[i].X*pts[j].Y - pts[j].X*pts[i].Y
	}
	return 0.5 * area
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
