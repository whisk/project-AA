package mapgen

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// ImportMode selects whether ImportHeightmap outputs a quantized editable sketch
// or preserves the original full-resolution heightmap as a base MapPackage.
type ImportMode string

const (
	ImportToSketch ImportMode = "sketch"
	ImportToBase   ImportMode = "base"
)

// ImportOptions configures heightmap import.
type ImportOptions struct {
	Mode           ImportMode    // "sketch" or "base" (default "sketch")
	Name           string        // map name (default "imported")
	Biome          string        // default "temperate"
	CellSize       int           // sketch cell size 8..64 (default 16)
	Levels         int           // quantization levels 2..10 for --to sketch (default 6)
	WaterThreshold float64       // normalized [0..1] height below which is water (default 0.12)
	MaxHeight      float64       // world max height (default 64.0)
	Source         string        // recorded in map.json
	License        string        // recorded in map.json
	Seed           int64         // deterministic seed for refiner/biome detail
	RefineConfig   *RefineConfig // optional refiner config override
}

// ImportHeightmap imports a grayscale heightmap image either as an editable quantized Sketch
// (--to sketch) or as a full-resolution base MapPackage (--to base) preserving the original heights.
func ImportHeightmap(img image.Image, opts ImportOptions) (*mapfmt.Sketch, *mapfmt.MapPackage, error) {
	if img == nil {
		return nil, nil, fmt.Errorf("nil image")
	}
	if opts.Mode == "" {
		opts.Mode = ImportToSketch
	}
	if opts.Mode != ImportToSketch && opts.Mode != ImportToBase {
		return nil, nil, fmt.Errorf("unknown import mode %q (want sketch or base)", opts.Mode)
	}
	if opts.Name == "" {
		opts.Name = "imported"
	}
	if opts.Biome == "" {
		opts.Biome = "temperate"
	}
	if opts.CellSize <= 0 {
		opts.CellSize = 16
	}
	if opts.CellSize < 8 || opts.CellSize > 64 {
		return nil, nil, fmt.Errorf("cell size %d out of range [8..64]", opts.CellSize)
	}
	if opts.Levels <= 0 {
		opts.Levels = 6
	}
	if opts.Levels < 2 {
		opts.Levels = 2
	} else if opts.Levels > 10 {
		opts.Levels = 10
	}
	if opts.WaterThreshold <= 0 {
		opts.WaterThreshold = 0.12
	}
	if opts.MaxHeight <= 0 {
		opts.MaxHeight = mapfmt.DefaultMaxHeight
	}
	if opts.Seed == 0 {
		opts.Seed = 1
	}

	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	if srcW <= 0 || srcH <= 0 {
		return nil, nil, fmt.Errorf("empty image %dx%d", srcW, srcH)
	}

	// Determine valid target map dimensions in [128..2048] divisible by CellSize.
	dstW := snapDimension(srcW, opts.CellSize)
	dstH := snapDimension(srcH, opts.CellSize)

	// Extract normalized [0..1] grayscale heights (exact copy when dimensions already match).
	normH := extractNormalizedHeights(img, dstW, dstH)

	cfg := DefaultRefineConfig(opts.Name, opts.Seed)
	if opts.RefineConfig != nil {
		cfg = *opts.RefineConfig
		if cfg.Name == "" {
			cfg.Name = opts.Name
		}
	}
	cfg.MaxHeight = opts.MaxHeight

	if opts.Mode == ImportToBase {
		pkg, err := buildBaseImportPackage(normH, dstW, dstH, opts, cfg)
		if err != nil {
			return nil, nil, err
		}
		sk, err := CoarsenMap(pkg, opts.CellSize)
		if err != nil {
			return nil, pkg, nil
		}
		return sk, pkg, nil
	}

	// --to sketch: quantize into 0..9 levels, water '~' below WaterThreshold, smooth slopes as ramps '/'.
	sk := quantizeHeightmapToSketch(normH, dstW, dstH, opts)
	pkg, _, err := Refine(sk, cfg)
	if err != nil {
		return sk, nil, fmt.Errorf("refine imported sketch: %w", err)
	}
	pkg.Meta.Source = opts.Source
	pkg.Meta.License = opts.License
	return sk, pkg, nil
}

func snapDimension(v, cellSize int) int {
	v = clampInt(v, 128, 2048)
	rem := v % cellSize
	if rem == 0 {
		return v
	}
	down := v - rem
	up := down + cellSize
	if down < 128 {
		return up
	}
	if up > 2048 {
		return down
	}
	if rem*2 >= cellSize {
		return up
	}
	return down
}

func extractNormalizedHeights(img image.Image, dstW, dstH int) []float64 {
	b := img.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	src := make([]float64, srcW*srcH)
	for y := 0; y < srcH; y++ {
		for x := 0; x < srcW; x++ {
			g16 := color.Gray16Model.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray16)
			src[y*srcW+x] = float64(g16.Y) / 65535.0
		}
	}
	if srcW == dstW && srcH == dstH {
		return src
	}
	dst := make([]float64, dstW*dstH)
	for y := 0; y < dstH; y++ {
		sy := (float64(y) + 0.5) * float64(srcH) / float64(dstH) - 0.5
		y0 := clampInt(int(math.Floor(sy)), 0, srcH-1)
		y1 := clampInt(y0+1, 0, srcH-1)
		ty := clampFloat(sy-float64(y0), 0, 1)
		for x := 0; x < dstW; x++ {
			sx := (float64(x) + 0.5) * float64(srcW) / float64(dstW) - 0.5
			x0 := clampInt(int(math.Floor(sx)), 0, srcW-1)
			x1 := clampInt(x0+1, 0, srcW-1)
			tx := clampFloat(sx-float64(x0), 0, 1)
			h00 := src[y0*srcW+x0]
			h10 := src[y0*srcW+x1]
			h01 := src[y1*srcW+x0]
			h11 := src[y1*srcW+x1]
			hx0 := h00 + (h10-h00)*tx
			hx1 := h01 + (h11-h01)*tx
			dst[y*dstW+x] = hx0 + (hx1-hx0)*ty
		}
	}
	return dst
}

func quantizeHeightmapToSketch(normH []float64, w, h int, opts ImportOptions) *mapfmt.Sketch {
	cs := opts.CellSize
	cols := w / cs
	rows := h / cs
	heights := make([]uint8, cols*rows)
	features := make([]byte, cols*rows)
	cellMean := make([]float64, cols*rows)

	maxLvl := opts.Levels - 1
	drySpan := math.Max(1e-4, 1.0-opts.WaterThreshold)

	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			sum := 0.0
			waterPix := 0
			count := cs * cs
			for dy := 0; dy < cs; dy++ {
				rowOff := (r*cs + dy) * w
				for dx := 0; dx < cs; dx++ {
					v := normH[rowOff+c*cs+dx]
					sum += v
					if v < opts.WaterThreshold {
						waterPix++
					}
				}
			}
			mean := sum / float64(count)
			idx := r*cols + c
			cellMean[idx] = mean
			if mean < opts.WaterThreshold || waterPix*2 > count {
				features[idx] = '~'
				heights[idx] = 0
				continue
			}
			features[idx] = '.'
			normDry := clampFloat((mean-opts.WaterThreshold)/drySpan, 0, 1)
			lvl := int(math.Round(normDry * float64(maxLvl)))
			heights[idx] = uint8(clampInt(lvl, 0, 9))
		}
	}

	// Detect smooth slopes vs sharp cliff drops between adjacent dry cells of different levels.
	// A smooth slope (e.g. cone or graded hillside) spreads height change steadily across the cell
	// boundary (low max-step / avg-step ratio), whereas a sharp cliff concentrates the drop into 1-2 pixels.
	isSmoothTransition := func(c0, r0, c1, r1 int) bool {
		x0, y0 := c0*cs+cs/2, r0*cs+cs/2
		x1, y1 := c1*cs+cs/2, r1*cs+cs/2
		steps := maxInt(absInt(x1-x0), absInt(y1-y0))
		if steps <= 0 {
			return false
		}
		dH := math.Abs(cellMean[r1*cols+c1] - cellMean[r0*cols+c0])
		if dH < 1e-4 {
			return true
		}
		avgStep := dH / float64(steps)
		dx := (x1 - x0) / steps
		dy := (y1 - y0) / steps
		perpX, perpY := -dy, dx

		// Sample 3 parallel scanlines centered on the shared edge and average their max 1-pixel step.
		maxStepSum := 0.0
		lines := 0
		for off := -cs / 4; off <= cs/4; off += maxInt(1, cs/4) {
			maxStep := 0.0
			prevX := clampInt(x0+perpX*off, 0, w-1)
			prevY := clampInt(y0+perpY*off, 0, h-1)
			prevV := normH[prevY*w+prevX]
			for s := 1; s <= steps; s++ {
				px := clampInt(x0+dx*s+perpX*off, 0, w-1)
				py := clampInt(y0+dy*s+perpY*off, 0, h-1)
				curV := normH[py*w+px]
				diff := math.Abs(curV - prevV)
				if diff > maxStep {
					maxStep = diff
				}
				prevV = curV
			}
			maxStepSum += maxStep
			lines++
		}
		meanMaxStep := maxStepSum / float64(maxInt(1, lines))
		ratio := meanMaxStep / math.Max(avgStep, 1e-6)
		// Smooth continuous slopes have ratio ~1.0..1.8; sharp cliffs have ratio >> 2.5.
		return ratio < 2.25
	}

	// Mark smooth level transitions as ramp '/' cells.
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			if features[idx] == '~' {
				continue
			}
			h0 := heights[idx]
			for _, d := range [2][2]int{{1, 0}, {0, 1}} {
				nc, nr := c+d[0], r+d[1]
				if nc >= cols || nr >= rows {
					continue
				}
				nIdx := nr*cols + nc
				if features[nIdx] == '~' || heights[nIdx] == h0 {
					continue
				}
				if isSmoothTransition(c, r, nc, nr) {
					// Mark the lower cell (or both if multi-step) as ramp '/'
					if heights[idx] < heights[nIdx] {
						features[idx] = '/'
					} else {
						features[nIdx] = '/'
					}
				}
			}
		}
	}

	return &mapfmt.Sketch{
		Width:    w,
		Height:   h,
		CellSize: cs,
		Biome:    opts.Biome,
		Symmetry: mapfmt.SymmetryNone,
		Cols:     cols,
		Rows:     rows,
		Heights:  heights,
		Features: features,
	}
}

func buildBaseImportPackage(normH []float64, w, h int, opts ImportOptions, cfg RefineConfig) (*mapfmt.MapPackage, error) {
	maxH := opts.MaxHeight
	waterLevel := opts.WaterThreshold * maxH

	// Preserve original full-resolution grayscale heightmap exactly!
	heightsF32 := make([]float32, w*h)
	isWater := make([]bool, w*h)
	for i, v := range normH {
		hv := v * maxH
		heightsF32[i] = float32(hv)
		if hv < waterLevel {
			isWater[i] = true
		}
	}

	// Compute simple Manhattan distance to water for sandy shore biome rule.
	waterDist := computeWaterManhattan(isWater, w, h, 5)

	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	surfaces := make([]uint8, sw*sh)
	baseSurf := biomeBaseSurface(opts.Biome)
	snowLine := maxH * 0.72

	for cy := 0; cy < sh; cy++ {
		wy := cy*mapfmt.SurfaceCellSize + 1
		for cx := 0; cx < sw; cx++ {
			wx := cx*mapfmt.SurfaceCellSize + 1
			pIdx := wy*w + wx
			sIdx := cy*sw + cx
			hVal := float64(heightsF32[pIdx])
			if hVal < waterLevel {
				surfaces[sIdx] = SurfWater
				continue
			}
			slope := localMaxSlope(heightsF32, w, h, wx, wy)
			if slope > cfg.GentleMaxSlope*1.35 {
				surfaces[sIdx] = SurfRock
				continue
			}
			if waterDist[pIdx] > 0 && waterDist[pIdx] <= 5 && hVal < waterLevel+3.0 &&
				(opts.Biome == "temperate" || opts.Biome == "zstyle" || opts.Biome == "desert") {
				surfaces[sIdx] = SurfSand
				continue
			}
			if hVal >= snowLine && (opts.Biome == "temperate" || opts.Biome == "zstyle") {
				surfaces[sIdx] = SurfSnow
				continue
			}
			surfaces[sIdx] = baseSurf
		}
	}

	// Auto-place 2 HQs and 4 neutral flags on valid flat dry locations so the base package is immediately playable.
	hqs, sectors := placeDefaultBaseSectors(heightsF32, surfaces, w, h, opts.CellSize, waterLevel, cfg)
	sectorGrid := buildNudgedVoronoi(sectors, heightsF32, surfaces, w, h, cfg)

	return &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:             opts.Name,
			Width:            w,
			Height:           h,
			MaxHeight:        maxH,
			WaterLevel:       waterLevel,
			Biome:            opts.Biome,
			Seed:             opts.Seed,
			GeneratorVersion: GeneratorVersion,
			Source:           opts.Source,
			License:          opts.License,
			Parameters: map[string]any{
				"cellSize":       opts.CellSize,
				"importMode":     string(ImportToBase),
				"waterThreshold": opts.WaterThreshold,
			},
			Obstacles: []mapfmt.ObstacleSpec{},
			Sectors:   sectors,
			HQs:       hqs,
			Factories: []mapfmt.FactorySpec{},
		},
		Heights:    heightsF32,
		Surfaces:   surfaces,
		SectorGrid: sectorGrid,
	}, nil
}

func computeWaterManhattan(isWater []bool, w, h, maxDist int) []int {
	dist := make([]int, w*h)
	for i, iw := range isWater {
		if iw {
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
	return dist
}

func placeDefaultBaseSectors(heights []float32, surfaces []uint8, w, h, cellSize int, waterLevel float64, cfg RefineConfig) ([]mapfmt.HQSpec, []mapfmt.SectorSpec) {
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	findBestDry := func(targetX, targetY float64, searchR float64) (vec.Vec2, bool) {
		bestPt := vec.V2(targetX, targetY)
		bestScore := 1e18
		found := false
		step := maxInt(4, cellSize/2)
		x0 := clampInt(int(targetX-searchR), 16, w-17)
		x1 := clampInt(int(targetX+searchR), 16, w-17)
		y0 := clampInt(int(targetY-searchR), 16, h-17)
		y1 := clampInt(int(targetY+searchR), 16, h-17)
		for y := y0; y <= y1; y += step {
			for x := x0; x <= x1; x += step {
				cx := clampInt(x/mapfmt.SurfaceCellSize, 0, sw-1)
				cy := clampInt(y/mapfmt.SurfaceCellSize, 0, sh-1)
				sf := surfaces[cy*sw+cx]
				if sf == SurfWater || sf == SurfLava || float64(heights[y*w+x]) < waterLevel+0.5 {
					continue
				}
				sl := localMaxSlope(heights, w, h, x, y)
				if sl > cfg.MaxSlope*0.8 {
					continue
				}
				d := math.Hypot(float64(x)-targetX, float64(y)-targetY)
				score := d + sl*40.0
				if score < bestScore {
					bestScore = score
					bestPt = vec.V2(float64(x)+0.5, float64(y)+0.5)
					found = true
				}
			}
		}
		return bestPt, found
	}

	var hqs []mapfmt.HQSpec
	var sectors []mapfmt.SectorSpec
	fw, fh := float64(w), float64(h)

	hqTargets := [2][2]float64{{fw * 0.18, fh * 0.50}, {fw * 0.82, fh * 0.50}}
	for p, t := range hqTargets {
		if pt, ok := findBestDry(t[0], t[1], fw*0.25); ok {
			sid := len(sectors)
			sc := [2]int{clampInt(int(pt.X)/cellSize, 0, w/cellSize-1), clampInt(int(pt.Y)/cellSize, 0, h/cellSize-1)}
			hqs = append(hqs, mapfmt.HQSpec{Player: p, SectorID: sid, Pos: pt, SketchCell: sc})
			sectors = append(sectors, mapfmt.SectorSpec{
				ID:         sid,
				Name:       fmt.Sprintf("Home %d", p+1),
				HomePlayer: p,
				HasFlag:    false,
				CenterPos:  pt,
				Income:     cfg.HomeSectorIncome,
				SketchCell: sc,
			})
		}
	}

	flagTargets := [4][2]float64{
		{fw * 0.36, fh * 0.25},
		{fw * 0.64, fh * 0.25},
		{fw * 0.36, fh * 0.75},
		{fw * 0.64, fh * 0.75},
	}
	flagIdx := 1
	for _, t := range flagTargets {
		if pt, ok := findBestDry(t[0], t[1], fw*0.20); ok {
			sid := len(sectors)
			sc := [2]int{clampInt(int(pt.X)/cellSize, 0, w/cellSize-1), clampInt(int(pt.Y)/cellSize, 0, h/cellSize-1)}
			sectors = append(sectors, mapfmt.SectorSpec{
				ID:         sid,
				Name:       fmt.Sprintf("Sector %d", flagIdx),
				HomePlayer: -1,
				HasFlag:    true,
				FlagPos:    pt,
				CenterPos:  pt,
				Income:     cfg.SectorIncome,
				SketchCell: sc,
			})
			flagIdx++
		}
	}
	return hqs, sectors
}

// CoarsenMap converts any MapPackage back into an editable full-size Sketch preserving
// quantized height levels, water/lava, roads, ramps, obstacle zones, and markers.
func CoarsenMap(pkg *mapfmt.MapPackage, cellSize int) (*mapfmt.Sketch, error) {
	if pkg == nil {
		return nil, fmt.Errorf("nil map package")
	}
	w, h := pkg.Meta.Width, pkg.Meta.Height
	if cellSize <= 0 {
		if cs, ok := paramInt(pkg.Meta.Parameters, "cellSize"); ok && cs >= 8 && cs <= 64 && w%cs == 0 && h%cs == 0 {
			cellSize = cs
		} else {
			cellSize = 16
			for _, cand := range []int{16, 32, 8, 24, 64} {
				if w%cand == 0 && h%cand == 0 {
					cellSize = cand
					break
				}
			}
		}
	}
	if cellSize < 8 || cellSize > 64 || w%cellSize != 0 || h%cellSize != 0 {
		return nil, fmt.Errorf("cell size %d invalid for map %dx%d", cellSize, w, h)
	}

	levelHeight := 6.0
	if lh, ok := paramFloat(pkg.Meta.Parameters, "levelHeight"); ok && lh > 0 {
		levelHeight = lh
	}
	baseHeight := 4.0
	if pkg.Meta.WaterLevel > 0 && pkg.Meta.WaterLevel != 2.0 {
		// Align base level gently if custom waterLevel was used.
		baseHeight = math.Max(2.0, pkg.Meta.WaterLevel+2.0)
	}

	cols := w / cellSize
	rows := h / cellSize
	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()

	heights := make([]uint8, cols*rows)
	features := make([]byte, cols*rows)
	for i := range features {
		features[i] = '.'
	}

	// 1. Sample inner core of each cell for height level, water/lava, road, and surface hints.
	surfPerCell := cellSize / mapfmt.SurfaceCellSize
	coreStart := cellSize / 4
	coreEnd := cellSize - cellSize/4
	if coreEnd <= coreStart {
		coreStart, coreEnd = 0, cellSize
	}

	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			var surfCounts [9]int
			totalSurf := 0
			for dy := 0; dy < surfPerCell; dy++ {
				sy := clampInt(r*surfPerCell+dy, 0, sh-1)
				for dx := 0; dx < surfPerCell; dx++ {
					sx := clampInt(c*surfPerCell+dx, 0, sw-1)
					sf := pkg.Surfaces[sy*sw+sx]
					if int(sf) < len(surfCounts) {
						surfCounts[sf]++
					}
					totalSurf++
				}
			}

			// Water or lava cell if >= 45% of cell surface is water/lava.
			if surfCounts[SurfLava]*100 >= totalSurf*45 {
				features[idx] = 'L'
				heights[idx] = 0
				continue
			}
			if surfCounts[SurfWater]*100 >= totalSurf*45 {
				features[idx] = '~'
				heights[idx] = 0
				continue
			}

			// Compute median dry height in the inner core to be immune to warped cliff borders.
			dryVals := make([]float64, 0, (coreEnd-coreStart)*(coreEnd-coreStart))
			for dy := coreStart; dy < coreEnd; dy++ {
				py := r*cellSize + dy
				for dx := coreStart; dx < coreEnd; dx++ {
					px := c*cellSize + dx
					hv := float64(pkg.Heights[py*w+px])
					if hv >= pkg.Meta.WaterLevel {
						dryVals = append(dryVals, hv)
					}
				}
			}
			var hMed float64
			if len(dryVals) > 0 {
				sort.Float64s(dryVals)
				hMed = dryVals[len(dryVals)/2]
			} else {
				hMed = float64(pkg.Heights[(r*cellSize+cellSize/2)*w+(c*cellSize+cellSize/2)])
			}
			lvl := int(math.Round((hMed - baseHeight) / levelHeight))
			heights[idx] = uint8(clampInt(lvl, 0, 9))

			// Road detection: >= 18% of cell surface is road.
			if surfCounts[SurfRoad]*100 >= totalSurf*18 {
				features[idx] = '='
				continue
			}

			// Surface hints (only where distinct from biome base surface).
			baseSurf := biomeBaseSurface(pkg.Meta.Biome)
			if surfCounts[SurfMud]*100 >= totalSurf*45 {
				features[idx] = 'm'
			} else if surfCounts[SurfSand]*100 >= totalSurf*45 && baseSurf != SurfSand && heights[idx] > 0 {
				features[idx] = 's'
			} else if surfCounts[SurfSnow]*100 >= totalSurf*45 && baseSurf != SurfSnow {
				features[idx] = 'n'
			}
		}
	}

	// 2. Bridges ('B' / 'D') from pkg.Meta.Bridges.
	for _, br := range pkg.Meta.Bridges {
		ch := byte('D')
		if br.Narrow {
			ch = 'B'
		}
		for _, seg := range br.Segments {
			c := clampInt(int(seg.Pos.X)/cellSize, 0, cols-1)
			r := clampInt(int(seg.Pos.Y)/cellSize, 0, rows-1)
			features[r*cols+c] = ch
		}
	}

	// 3. Detect ramps '/' where adjacent dry cells differ in level and the direct crossing is drivable (no cliff).
	const drivableSlope = 0.65
	isCrossingDrivable := func(c0, r0, c1, r1 int) bool {
		p0 := cellCenter(c0, r0, cellSize)
		p1 := cellCenter(c1, r1, cellSize)
		steps := cellSize
		for s := 1; s < steps; s++ {
			t := float64(s) / float64(steps)
			px := clampInt(int(p0.X+(p1.X-p0.X)*t), 0, w-1)
			py := clampInt(int(p0.Y+(p1.Y-p0.Y)*t), 0, h-1)
			if localMaxSlope(pkg.Heights, w, h, px, py) > drivableSlope {
				return false
			}
		}
		return true
	}
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			if features[idx] == '~' || features[idx] == 'L' || features[idx] == 'B' || features[idx] == 'D' {
				continue
			}
			for _, d := range [2][2]int{{1, 0}, {0, 1}} {
				nc, nr := c+d[0], r+d[1]
				if nc >= cols || nr >= rows {
					continue
				}
				nIdx := nr*cols + nc
				if features[nIdx] == '~' || features[nIdx] == 'L' || features[nIdx] == 'B' || features[nIdx] == 'D' {
					continue
				}
				if heights[idx] == heights[nIdx] {
					continue
				}
				if features[idx] == '=' || features[nIdx] == '=' {
					continue
				}
				if isCrossingDrivable(c, r, nc, nr) {
					if heights[idx] < heights[nIdx] {
						features[idx] = '/'
					} else {
						features[nIdx] = '/'
					}
				}
			}
		}
	}

	// 4. Obstacle & tree zones from Meta.Trees and Meta.Obstacles (only overwriting open/hint cells).
	treeCounts := make([]int, cols*rows)
	for _, tr := range pkg.Meta.Trees {
		c := clampInt(int(tr.Pos.X)/cellSize, 0, cols-1)
		r := clampInt(int(tr.Pos.Y)/cellSize, 0, rows-1)
		treeCounts[r*cols+c]++
	}
	for i, cnt := range treeCounts {
		if cnt > 0 && features[i] == '.' {
			features[i] = 'f'
		}
	}

	minPrimaryRockScale := float64(cellSize) * 0.19
	for _, obs := range pkg.Meta.Obstacles {
		c := clampInt(int(obs.Pos.X)/cellSize, 0, cols-1)
		r := clampInt(int(obs.Pos.Y)/cellSize, 0, rows-1)
		idx := r*cols + c
		if features[idx] != '.' && features[idx] != 'f' {
			continue
		}
		switch obs.Type {
		case "ruin":
			features[idx] = 'u'
		case "wall", "fence":
			features[idx] = 'w'
		case "tank_trap":
			features[idx] = 't'
		case "boulder":
			features[idx] = 'b'
		case "rock":
			if obs.Scale >= minPrimaryRockScale {
				features[idx] = 'r'
			}
		}
	}

	// 5. Markers: HQs, flags, factories, abandoned vehicles, spots.
	var markers []mapfmt.SketchMarker
	posToCell := func(pos vec.Vec2) (int, int) {
		return clampInt(int(pos.X)/cellSize, 0, cols-1), clampInt(int(pos.Y)/cellSize, 0, rows-1)
	}
	for _, hq := range pkg.Meta.HQs {
		c, r := posToCell(hq.Pos)
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: c, Row: r})
	}
	for _, sec := range pkg.Meta.Sectors {
		if sec.HasFlag {
			c, r := posToCell(sec.FlagPos)
			markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerFlag, Col: c, Row: r})
		}
	}
	for _, fac := range pkg.Meta.Factories {
		c, r := posToCell(fac.Pos)
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerFactory, Subtype: fac.Kind, Col: c, Row: r})
	}
	for _, veh := range pkg.Meta.AbandonedVehicles {
		c, r := posToCell(veh.Pos)
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerVehicle, Subtype: veh.Type, Col: c, Row: r})
	}
	if len(pkg.Meta.Spots) > 0 {
		spotNames := make([]string, 0, len(pkg.Meta.Spots))
		for k := range pkg.Meta.Spots {
			spotNames = append(spotNames, k)
		}
		sort.Strings(spotNames)
		for _, k := range spotNames {
			c, r := posToCell(pkg.Meta.Spots[k])
			markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerSpot, Subtype: k, Col: c, Row: r})
		}
	}

	biome := pkg.Meta.Biome
	if biome == "" {
		biome = "temperate"
	}

	return &mapfmt.Sketch{
		Width:       w,
		Height:      h,
		CellSize:    cellSize,
		Biome:       biome,
		Symmetry:    mapfmt.SymmetryNone,
		LevelHeight: levelHeight,
		Cols:        cols,
		Rows:        rows,
		Heights:     heights,
		Features:    features,
		Markers:     markers,
		Rules:       pkg.Meta.Rules,
	}, nil
}

func paramInt(params map[string]any, key string) (int, bool) {
	if params == nil {
		return 0, false
	}
	v, ok := params[key]
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case int:
		return t, true
	case int64:
		return int(t), true
	case float64:
		return int(math.Round(t)), true
	default:
		return 0, false
	}
}

func paramFloat(params map[string]any, key string) (float64, bool) {
	if params == nil {
		return 0, false
	}
	v, ok := params[key]
	if !ok {
		return 0, false
	}
	switch t := v.(type) {
	case float64:
		return t, true
	case float32:
		return float64(t), true
	case int:
		return float64(t), true
	default:
		return 0, false
	}
}
