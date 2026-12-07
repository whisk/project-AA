package mapgen

import (
	"container/heap"
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// GeneratorVersion is recorded in map.json.
const GeneratorVersion = "0.1.0-phase1"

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

// DefaultRefineConfig returns standard Phase 1 refiner parameters.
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

// Refine converts a coarse Sketch into a detailed MapPackage (Phase 1 steps 1-4, 8-9 plus rock formations).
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

	// Step 1: Upsample heights with symmetric domain warping so cliff borders curve naturally.
	rawH := make([]float64, w*h)
	isWaterPix := make([]bool, w*h)
	hillMaskRaw := make([]float64, w*h)

	warpAmp := cs * 0.34
	warpFreq := 1.0 / (cs * 1.35)

	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			fx, fy := float64(x)+0.5, float64(y)+0.5
			sx, sy := canonicalCoords(fx, fy, w, h, exp.Symmetry)
			// Dampen warp smoothly near map borders, marker pads, and ramp centres.
			damp := borderDamp(fx, fy, w, h, cs*0.65)
			damp *= markerFlattenFactor(fx, fy, markerCenters, cs*0.75)
			damp *= 0.15 + 0.85*markerFlattenFactor(fx, fy, rampCenters, cs*0.90)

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
			idx := y*w + x

			if feat == '~' {
				isWaterPix[idx] = true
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
		for x := 0; x < w; x++ {
			idx := y*w + x
			if isWaterPix[idx] {
				continue
			}
			fx, fy := float64(x)+0.5, float64(y)+0.5
			sx, sy := canonicalCoords(fx, fy, w, h, exp.Symmetry)
			// Keep marker pads and ramp openings calm so bases sit flat and ramp mouths stay clean.
			padFactor := markerFlattenFactor(fx, fy, markerCenters, cs*0.65)
			padFactor *= markerFlattenFactor(fx, fy, rampCenters, cs*0.85)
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

	// Step 4: Carve water basins cleanly below WaterLevel with gently sloping banks.
	applyWater(isWaterPix, heights, w, h, cfg.WaterLevel)

	// Flatten marker pads so HQs, factories, and flags rest on level ground.
	for _, mc := range markerCenters {
		flattenPad(heights, w, h, mc.X, mc.Y, 6.5, 10.0)
	}

	// Clamp to [0, MaxHeight] and convert to float32.
	heightsF32 := make([]float32, w*h)
	for i, v := range heights {
		heightsF32[i] = float32(vec.Clamp(v, 0, cfg.MaxHeight))
	}

	// Build 2-unit surface grid (Phase 1: ground/base, rock on steep/cliff, water).
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	baseSurf := biomeBaseSurface(exp.Biome)
	surfaces := make([]uint8, sw*sh)
	for cy := 0; cy < sh; cy++ {
		wy := cy*mapfmt.SurfaceCellSize + 1
		for cx := 0; cx < sw; cx++ {
			wx := cx*mapfmt.SurfaceCellSize + 1
			hVal := float64(heightsF32[wy*w+wx])
			if hVal < cfg.WaterLevel || isWaterPix[wy*w+wx] {
				surfaces[cy*sw+cx] = SurfWater
				continue
			}
			slope := localMaxSlope(heightsF32, w, h, wx, wy)
			if slope > cfg.GentleMaxSlope*1.35 {
				surfaces[cy*sw+cx] = SurfRock
			} else {
				surfaces[cy*sw+cx] = baseSurf
			}
		}
	}

	// Phase 1 obstacles: rock formations on 'r' cells plus scattered natural stones.
	obstacles := generateRockFormations(exp, heightsF32, cfg, markerCenters, rampCenters)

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
						if nf != '~' && nf != 'L' && exp.HeightAt(nc, nr) != h0 {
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
	cs := float64(exp.CellSize)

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
				if nf == '~' || nf == 'L' {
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
						if nf == '~' || nf == 'L' {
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
					center: cPos.Add(vec.V2(0, 0)),
					dir:    dir,
					deltaH: 1.0,
				})
				_ = cs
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

	// Split interior pixels (r < 1.0) into Red/Black sets for pure Dirichlet harmonic SOR,
	// and collect rim pixels (r in [0.82, 1.15]) for a short post-solve C1 feathering pass.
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

func applyWater(isWater []bool, heights []float64, w, h int, waterLevel float64) {
	// Distance transform (Manhattan up to 4 units) from water pixels for smooth shoreline banks.
	const bankDist = 4
	dist := make([]int, w*h)
	for i := range dist {
		if isWater[i] {
			dist[i] = 0
		} else {
			dist[i] = bankDist + 1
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

func generateRockFormations(exp *mapfmt.Sketch, heights []float32, cfg RefineConfig, markers, ramps []vec.Vec2) []mapfmt.ObstacleSpec {
	var out []mapfmt.ObstacleSpec
	nextID := 1
	cs := float64(exp.CellSize)
	w, h := exp.Width, exp.Height

	tooCloseToReserved := func(pt vec.Vec2, minMarker, minRamp float64) bool {
		for _, m := range markers {
			if pt.Dist(m) < minMarker {
				return true
			}
		}
		for _, rp := range ramps {
			if pt.Dist(rp) < minRamp {
				return true
			}
		}
		return false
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
		if polygonSignedArea(poly) < 0 {
			for i, j := 0, len(poly)-1; i < j; i, j = i+1, j-1 {
				poly[i], poly[j] = poly[j], poly[i]
			}
		}
		spec := mapfmt.ObstacleSpec{
			ID:       nextID,
			Type:     "rock",
			Pos:      center,
			Rotation: rot,
			Scale:    radius,
			Height:   height,
			Polygon:  poly,
		}
		nextID++
		return spec
	}

	// 1. Primary rock formation clusters on 'r' cells (main outcrop + 1-2 smaller satellite stones).
	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			if exp.FeatureAt(c, r) != 'r' {
				continue
			}
			center := cellCenter(c, r, exp.CellSize)
			if tooCloseToReserved(center, cs*0.75, cs*0.65) {
				continue
			}
			cc, cr := canonicalCell(c, r, exp.Cols, exp.Rows, exp.Symmetry)
			baseRadius := cs * (0.24 + 0.11*(0.5+0.5*hashFloat(int64(cc), int64(cr), cfg.Seed+701)))
			baseHeight := cfg.RockHeight * (0.80 + 0.35*(0.5+0.5*hashFloat(int64(cc), int64(cr), cfg.Seed+727)))
			out = append(out, makeRock(center, baseRadius, baseHeight, c, r, 0))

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
				if tooCloseToReserved(satPos, cs*0.65, cs*0.60) {
					continue
				}
				satRad := 1.4 + 1.2*(0.5+0.5*hashFloat(int64(cc*7+s), int64(cr*11+s), cfg.Seed+751))
				satH := 2.4 + 2.2*(0.5+0.5*hashFloat(int64(cc*13+s), int64(cr*17+s), cfg.Seed+757))
				out = append(out, makeRock(satPos, satRad, satH, c, r, s))
			}
		}
	}

	// 2. Scatter smaller natural random stones across open dry ground (symmetric if sketch is symmetric),
	// keeping well clear of markers, ramps, cliffs, and map edges so they never pinch movement routes.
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
				ix, iy := clampInt(int(pt.X), 0, w-1), clampInt(int(pt.Y), 0, h-1)
				if float64(heights[iy*w+ix]) < cfg.WaterLevel+0.8 {
					continue
				}
				// Skip steep cliffs so stones sit cleanly on plateaus/plains/hills
				if localMaxSlope(heights, w, h, ix, iy) > cfg.GentleMaxSlope*1.3 {
					continue
				}
				// Keep scattered stones spaced wider than XL unit diameter (11.0) so they never pinch lanes
				overlap := false
				for _, prev := range out {
					if pt.Dist(prev.Pos) < prev.Scale+13.0 {
						overlap = true
						break
					}
				}
				if overlap {
					continue
				}
				rad := 1.4 + 1.5*(0.5+0.5*hashFloat(int64(cc*37+s), int64(cr*41+s), cfg.Seed+827))
				rh := 2.0 + 2.6*(0.5+0.5*hashFloat(int64(cc*43+s), int64(cr*47+s), cfg.Seed+829))
				out = append(out, makeRock(pt, rad, rh, c, r, 10+s))
			}
		}
	}

	return out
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

	var abandoned []mapfmt.VehicleSpec
	for _, m := range vehMarkers {
		pos := cellCenter(m.Col, m.Row, exp.CellSize)
		abandoned = append(abandoned, mapfmt.VehicleSpec{
			Type:       m.Subtype,
			Pos:        pos,
			Angle:      0,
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

type dijkHeap []dijkNode

func (h dijkHeap) Len() int { return len(h) }
func (h dijkHeap) Less(i, j int) bool {
	if h[i].dist != h[j].dist {
		return h[i].dist < h[j].dist
	}
	if h[i].sectorID != h[j].sectorID {
		return h[i].sectorID < h[j].sectorID
	}
	return h[i].idx < h[j].idx
}
func (h dijkHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *dijkHeap) Push(x any)   { *h = append(*h, x.(dijkNode)) }
func (h *dijkHeap) Pop() any {
	old := *h
	n := len(old)
	item := old[n-1]
	*h = old[:n-1]
	return item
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

	pq := &dijkHeap{}
	heap.Init(pq)
	for _, s := range sectors {
		cx := clampInt(int(s.CenterPos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(s.CenterPos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		idx := cy*sw + cx
		dist[idx] = 0
		grid[idx] = int16(s.ID)
		heap.Push(pq, dijkNode{idx: idx, sectorID: int16(s.ID), dist: 0})
	}

	dirs := [8][2]int{
		{-1, 0}, {1, 0}, {0, -1}, {0, 1},
		{-1, -1}, {1, -1}, {-1, 1}, {1, 1},
	}
	dirLen := [8]float64{1, 1, 1, 1, math.Sqrt2, math.Sqrt2, math.Sqrt2, math.Sqrt2}

	for pq.Len() > 0 {
		cur := heap.Pop(pq).(dijkNode)
		if cur.dist > dist[cur.idx] {
			continue
		}
		cx, cy := cur.idx%sw, cur.idx/sw
		for k, d := range dirs {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= sw || ny < 0 || ny >= sh {
				continue
			}
			nidx := ny*sw + nx
			step := dirLen[k] * 0.5 * (cellCost[cur.idx] + cellCost[nidx])
			nd := cur.dist + step
			if nd < dist[nidx] || (nd == dist[nidx] && cur.sectorID < grid[nidx]) {
				dist[nidx] = nd
				grid[nidx] = cur.sectorID
				heap.Push(pq, dijkNode{idx: nidx, sectorID: cur.sectorID, dist: nd})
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
		for x := 0; x < w; x++ {
			sum := 0.0
			for dx := -radius; dx <= radius; dx++ {
				sx := clampInt(x+dx, 0, w-1)
				sum += src[row+sx]
			}
			tmp[row+x] = sum * inv
		}
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			sum := 0.0
			for dy := -radius; dy <= radius; dy++ {
				sy := clampInt(y+dy, 0, h-1)
				sum += tmp[sy*w+x]
			}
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

func markerFlattenFactor(x, y float64, markers []vec.Vec2, radius float64) float64 {
	f := 1.0
	for _, m := range markers {
		d := math.Hypot(x-m.X, y-m.Y)
		if d < radius {
			t := vec.Smoothstep(radius*0.45, radius, d)
			if t < f {
				f = t
			}
		}
	}
	return f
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
