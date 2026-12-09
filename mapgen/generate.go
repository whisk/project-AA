package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
)

// GenerateParams configures procedural symmetric sketch and map generation.
type GenerateParams struct {
	Preset          string          // "small", "medium", "large", "huge" (default "medium")
	Name            string          // optional map name for GenerateMap
	Width           int             // optional override in world units (0 = from preset)
	Height          int             // optional override in world units (0 = from preset)
	CellSize        int             // optional override in world units (0 = from preset)
	Biome           string          // "temperate", "desert", "arctic", "volcanic", "zstyle"
	Symmetry        mapfmt.Symmetry // "mirror-x", "rot180", "mirror-y", "none"
	Seed            int64
	Terraces        int     // number of height levels 2..5 (default 4 -> heights 0..3 or 0..4)
	Roughness       float64 // 0..1 (default 0.5)
	WaterCoverage   float64 // 0..1 (default 0.14)
	ForestCoverage  float64 // 0..1 (default 0.20)
	ObstacleDensity float64 // 0..1 (default 0.55)
	SectorCount     int     // total sectors incl. 2 homes (0 = from preset)
	FactoryCount    int     // total neutral factories (0 = from preset)
	VehicleCount    int     // total abandoned vehicles (0 = from preset)
}

type presetSpec struct {
	Width        int
	Height       int
	CellSize     int
	SectorCount  int
	FactoryCount int
	VehicleCount int
	Terraces     int
}

var generatorPresets = map[string]presetSpec{
	"small": {
		Width:        512,
		Height:       512,
		CellSize:     16,
		SectorCount:  8, // 2 home + 6 neutral
		FactoryCount: 2,
		VehicleCount: 2,
		Terraces:     4,
	},
	"medium": {
		Width:        1024,
		Height:       1024,
		CellSize:     32,
		SectorCount:  12, // 2 home + 10 neutral
		FactoryCount: 4,
		VehicleCount: 4,
		Terraces:     4,
	},
	"large": {
		Width:        1536,
		Height:       1536,
		CellSize:     32,
		SectorCount:  18, // 2 home + 16 neutral
		FactoryCount: 6,
		VehicleCount: 6,
		Terraces:     5,
	},
	"huge": {
		Width:        2048,
		Height:       1536,
		CellSize:     32,
		SectorCount:  20, // 2 home + 18 neutral
		FactoryCount: 8,
		VehicleCount: 8,
		Terraces:     5,
	},
}

// DefaultGenerateParams returns sensible defaults for a given preset, biome, and seed.
func DefaultGenerateParams(preset, biome string, seed int64) GenerateParams {
	if preset == "" {
		preset = "medium"
	}
	if biome == "" {
		biome = "temperate"
	}
	return GenerateParams{
		Preset:          preset,
		Biome:           biome,
		Symmetry:        mapfmt.SymmetryMirrorX,
		Seed:            seed,
		Roughness:       0.50,
		WaterCoverage:   0.14,
		ForestCoverage:  0.20,
		ObstacleDensity: 0.55,
	}
}

func resolveGenerateParams(p GenerateParams) (GenerateParams, error) {
	if p.Preset == "" {
		p.Preset = "medium"
	}
	spec, ok := generatorPresets[p.Preset]
	if !ok {
		return p, fmt.Errorf("unknown preset %q (want small, medium, large, or huge)", p.Preset)
	}
	if p.Width <= 0 {
		p.Width = spec.Width
	}
	if p.Height <= 0 {
		p.Height = spec.Height
	}
	if p.CellSize <= 0 {
		p.CellSize = spec.CellSize
	}
	if p.Width < 128 || p.Width > 2048 || p.Height < 128 || p.Height > 2048 {
		return p, fmt.Errorf("map size %dx%d out of range [128..2048]", p.Width, p.Height)
	}
	if p.CellSize < 8 || p.CellSize > 64 || p.Width%p.CellSize != 0 || p.Height%p.CellSize != 0 {
		return p, fmt.Errorf("invalid cell size %d for %dx%d", p.CellSize, p.Width, p.Height)
	}
	if p.Biome == "" {
		p.Biome = "temperate"
	}
	if p.Symmetry == "" {
		p.Symmetry = mapfmt.SymmetryMirrorX
	}
	switch p.Symmetry {
	case mapfmt.SymmetryNone, mapfmt.SymmetryMirrorX, mapfmt.SymmetryMirrorY, mapfmt.SymmetryRot180:
	default:
		return p, fmt.Errorf("unknown symmetry %q", p.Symmetry)
	}
	if p.Terraces <= 0 {
		p.Terraces = spec.Terraces
	}
	if p.Terraces < 2 {
		p.Terraces = 2
	} else if p.Terraces > 6 {
		p.Terraces = 6
	}
	if p.SectorCount <= 0 {
		p.SectorCount = spec.SectorCount
	}
	if p.FactoryCount <= 0 {
		p.FactoryCount = spec.FactoryCount
	}
	if p.VehicleCount < 0 {
		p.VehicleCount = 0
	} else if p.VehicleCount == 0 {
		p.VehicleCount = spec.VehicleCount
	}
	if p.Roughness <= 0 {
		p.Roughness = 0.5
	}
	if p.WaterCoverage < 0 {
		p.WaterCoverage = 0
	} else if p.WaterCoverage > 0.35 {
		p.WaterCoverage = 0.35
	}
	if p.ForestCoverage < 0 {
		p.ForestCoverage = 0
	} else if p.ForestCoverage > 0.5 {
		p.ForestCoverage = 0.5
	}
	if p.ObstacleDensity < 0 {
		p.ObstacleDensity = 0
	} else if p.ObstacleDensity > 1.0 {
		p.ObstacleDensity = 1.0
	}
	if p.Name == "" {
		p.Name = fmt.Sprintf("%s_%s_%d", p.Preset, p.Biome, p.Seed)
	}
	return p, nil
}

// GenerateSketch creates a deterministic, symmetric, editable coarse Sketch for the given parameters.
func GenerateSketch(rawParams GenerateParams) (*mapfmt.Sketch, error) {
	p, err := resolveGenerateParams(rawParams)
	if err != nil {
		return nil, err
	}

	fullCols := p.Width / p.CellSize
	fullRows := p.Height / p.CellSize

	// Determine authored grid dimensions (half-width for mirror-x/rot180, half-height for mirror-y).
	cols, rows := fullCols, fullRows
	isHalfX := false
	isHalfY := false
	switch p.Symmetry {
	case mapfmt.SymmetryMirrorX, mapfmt.SymmetryRot180:
		if fullCols%2 != 0 {
			return nil, fmt.Errorf("symmetry %s requires even columns (got %d)", p.Symmetry, fullCols)
		}
		cols = fullCols / 2
		isHalfX = true
	case mapfmt.SymmetryMirrorY:
		if fullRows%2 != 0 {
			return nil, fmt.Errorf("symmetry %s requires even rows (got %d)", p.Symmetry, fullRows)
		}
		rows = fullRows / 2
		isHalfY = true
	}

	heights := make([]uint8, cols*rows)
	features := make([]byte, cols*rows)
	for i := range features {
		features[i] = '.'
	}

	// Deterministic local RNG backed by splitmix64.
	rngState := uint64(p.Seed)*0x9e3779b97f4a7c15 ^ 0x6a09e667f3bcc909
	nextRand := func() float64 {
		rngState += 0x9e3779b97f4a7c15
		z := rngState
		z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
		z = (z ^ (z >> 27)) * 0x94d049bb133111eb
		z = z ^ (z >> 31)
		return float64(z>>11) / float64(uint64(1)<<53)
	}
	randInt := func(n int) int {
		if n <= 1 {
			return 0
		}
		return int(nextRand() * float64(n))
	}

	// 1. Domain-warped fractal noise quantized into N terrace levels (0..Terraces-1).
	maxLvl := p.Terraces - 1
	scale := 1.0 / math.Max(10.0, float64(minInt(fullCols, fullRows))*0.42)
	warpScale := scale * 0.85
	warpStr := 2.4 + 2.2*p.Roughness
	seedOffX := (nextRand() - 0.5) * 200.0
	seedOffY := (nextRand() - 0.5) * 200.0

	rawField := make([]float64, cols*rows)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			fx, fy := float64(c)+seedOffX, float64(r)+seedOffY
			wx := FBM2D(fx*warpScale, fy*warpScale, p.Seed+101, 3) * warpStr
			wy := FBM2D(fx*warpScale+41.3, fy*warpScale-29.1, p.Seed+211, 3) * warpStr
			n := FBM2D((fx+wx)*scale, (fy+wy)*scale, p.Seed+307, 4)
			// Gently elevate outer backline for defensible HQ ridges, keep center varied
			u := float64(c) / float64(maxInt(1, cols-1))
			v := float64(r) / float64(maxInt(1, rows-1))
			var backBias float64
			if isHalfX {
				backBias = (1.0 - u) * 0.22
			} else if isHalfY {
				backBias = (1.0 - v) * 0.22
			}
			val := 0.5 + 0.55*n + backBias - 0.08
			rawField[r*cols+c] = clampFloat(val, 0, 1)
		}
	}

	// Quantize into integer levels 0..maxLvl.
	for i, val := range rawField {
		lvl := int(math.Floor(val * float64(p.Terraces)))
		if lvl > maxLvl {
			lvl = maxLvl
		}
		if lvl < 0 {
			lvl = 0
		}
		heights[i] = uint8(lvl)
	}

	// Smooth isolated 1-cell noise spikes/pits with two majority-filter passes so plateaus are chunky.
	for pass := 0; pass < 2; pass++ {
		tmp := make([]uint8, len(heights))
		copy(tmp, heights)
		for r := 1; r < rows-1; r++ {
			for c := 1; c < cols-1; c++ {
				h0 := heights[r*cols+c]
				var nb [4]uint8
				nb[0] = heights[r*cols+c-1]
				nb[1] = heights[r*cols+c+1]
				nb[2] = heights[(r-1)*cols+c]
				nb[3] = heights[(r+1)*cols+c]
				diff := 0
				for _, v := range nb {
					if v != h0 {
						diff++
					}
				}
				if diff >= 3 {
					// Pick median of neighbors
					sortUint8(nb[:])
					tmp[r*cols+c] = nb[1]
				}
			}
		}
		copy(heights, tmp)
	}

	// For rot180 symmetry, make the center seam column vertically symmetric so no cliff wall splits the seam.
	if p.Symmetry == mapfmt.SymmetryRot180 && cols >= 2 {
		for r := 0; r < rows/2; r++ {
			mr := rows - 1 - r
			avg := uint8((int(heights[r*cols+cols-1]) + int(heights[mr*cols+cols-1])) / 2)
			heights[r*cols+cols-1] = avg
			heights[mr*cols+cols-1] = avg
		}
	}

	// Enforce max adjacent height step <= 2 everywhere so cliffs remain clean and rampable.
	for pass := 0; pass < 3; pass++ {
		changed := false
		for r := 0; r < rows; r++ {
			for c := 0; c < cols; c++ {
				h0 := int(heights[r*cols+c])
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nc, nr := c+d[0], r+d[1]
					if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
						continue
					}
					hn := int(heights[nr*cols+nc])
					if h0-hn > 2 {
						heights[r*cols+c] = uint8(hn + 2)
						changed = true
					}
				}
			}
		}
		if !changed {
			break
		}
	}

	// 2. Water / rivers / lakes (with guaranteed dry crossings carved later along backbone routes).
	hazardChar := byte('~')
	if p.Biome == "volcanic" && nextRand() < 0.65 {
		hazardChar = 'L'
	}
	if p.WaterCoverage > 0.01 {
		waterFreq := scale * 1.15
		waterThresh := 0.5 - p.WaterCoverage*1.45
		maxWaterCells := int(float64(cols*rows) * math.Min(0.22, p.WaterCoverage*1.35+0.04))
		waterCount := 0
		for r := 2; r < rows-2; r++ {
			for c := 2; c < cols-1; c++ {
				if waterCount >= maxWaterCells || heights[r*cols+c] > 1 {
					continue
				}
				wn := FBM2D((float64(c)+seedOffX*0.7)*waterFreq, (float64(r)+seedOffY*0.7)*waterFreq, p.Seed+509, 3)
				if wn < waterThresh && rawField[r*cols+c] < 0.34 {
					features[r*cols+c] = hazardChar
					heights[r*cols+c] = 0
					waterCount++
				}
			}
		}
		// Add a sculpted river/lake feature near the center band if water coverage is modest and few water cells appeared.
		if waterCount < cols*rows/40 && p.WaterCoverage >= 0.08 {
			lakeC := clampInt(cols-3-randInt(maxInt(1, cols/4)), 3, cols-2)
			lakeR := clampInt(rows/4+randInt(maxInt(1, rows/2)), 4, rows-5)
			rad := 1
			if cols >= 20 {
				rad = 2
			}
			for dr := -rad; dr <= rad; dr++ {
				for dc := -rad; dc <= rad; dc++ {
					if dc*dc+dr*dr <= rad*rad+1 {
						nc, nr := lakeC+dc, lakeR+dr
						if nc >= 2 && nc < cols-1 && nr >= 2 && nr < rows-2 {
							features[nr*cols+nc] = hazardChar
							heights[nr*cols+nc] = 0
						}
					}
				}
			}
		}
	}

	// 3. Place HQs, Neutral Flags, Factories, and Abandoned Vehicles.
	var markers []mapfmt.SketchMarker
	var hqCells [][2]int
	var flagCells [][2]int
	var facCells [][2]int
	var vehCells [][2]int

	padRadius := 1
	if p.CellSize <= 16 {
		padRadius = 1
	}

	flattenArea := func(cx, cy, rad int, targetH uint8) {
		for dr := -rad; dr <= rad; dr++ {
			for dc := -rad; dc <= rad; dc++ {
				nc, nr := cx+dc, cy+dr
				if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
					continue
				}
				heights[nr*cols+nc] = targetH
				if features[nr*cols+nc] == '~' || features[nr*cols+nc] == 'L' {
					features[nr*cols+nc] = '.'
				}
			}
		}
		// Clear hazards in an extra ring around markers on small-cell maps so water banks never pinch XL units.
		if p.CellSize <= 16 {
			for dr := -(rad + 1); dr <= rad+1; dr++ {
				for dc := -(rad + 1); dc <= rad+1; dc++ {
					nc, nr := cx+dc, cy+dr
					if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
						continue
					}
					if features[nr*cols+nc] == '~' || features[nr*cols+nc] == 'L' {
						features[nr*cols+nc] = '.'
					}
				}
			}
		}
	}

	margin := 2
	if p.CellSize <= 16 {
		margin = 3
	}

	// Place HQ(s) on elevated defensible plateau(s).
	if isHalfX {
		hqC := clampInt(margin+randInt(maxInt(1, cols/5)), margin, maxInt(margin, cols/3))
		var hqR int
		if p.Symmetry == mapfmt.SymmetryRot180 {
			hqR = clampInt(margin+1+randInt(maxInt(1, rows/4)), margin+1, rows/2-2)
		} else {
			hqR = clampInt(rows/2-rows/8+randInt(maxInt(1, rows/4)), margin+1, rows-margin-2)
		}
		hqH := maxUint8(2, heights[hqR*cols+hqC])
		if int(hqH) > maxLvl {
			hqH = uint8(maxLvl)
		}
		flattenArea(hqC, hqR, padRadius+1, hqH)
		hqCells = append(hqCells, [2]int{hqC, hqR})
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: hqC, Row: hqR})
	} else if isHalfY {
		hqC := clampInt(cols/2-cols/8+randInt(maxInt(1, cols/4)), margin+1, cols-margin-2)
		hqR := clampInt(margin+randInt(maxInt(1, rows/5)), margin, maxInt(margin, rows/3))
		hqH := maxUint8(2, heights[hqR*cols+hqC])
		if int(hqH) > maxLvl {
			hqH = uint8(maxLvl)
		}
		flattenArea(hqC, hqR, padRadius+1, hqH)
		hqCells = append(hqCells, [2]int{hqC, hqR})
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: hqC, Row: hqR})
	} else {
		// SymmetryNone: two HQs on left and right sides.
		hq0C := clampInt(margin+randInt(maxInt(1, cols/8)), margin, cols/4)
		hq0R := clampInt(rows/2-rows/6+randInt(maxInt(1, rows/3)), margin+1, rows-margin-2)
		hq1C := cols - 1 - hq0C
		hq1R := rows - 1 - hq0R
		h0 := maxUint8(2, heights[hq0R*cols+hq0C])
		if int(h0) > maxLvl {
			h0 = uint8(maxLvl)
		}
		flattenArea(hq0C, hq0R, padRadius+1, h0)
		flattenArea(hq1C, hq1R, padRadius+1, h0)
		hqCells = append(hqCells, [2]int{hq0C, hq0R}, [2]int{hq1C, hq1R})
		markers = append(markers,
			mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: hq0C, Row: hq0R},
			mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: hq1C, Row: hq1R},
		)
	}

	// Target neutral flag count in the authored grid.
	neutralTotal := maxInt(2, p.SectorCount-2)
	flagsToPlace := neutralTotal
	if isHalfX || isHalfY {
		flagsToPlace = maxInt(2, neutralTotal/2)
	}

	seamMargin := 2
	if p.CellSize <= 16 {
		seamMargin = 4
	}
	maxFlagC := cols - margin - 1
	maxFlagR := rows - margin - 1
	if isHalfX {
		maxFlagC = cols - seamMargin
	}
	if isHalfY {
		maxFlagR = rows - seamMargin
	}
	if maxFlagC < margin {
		maxFlagC = margin
	}
	if maxFlagR < margin {
		maxFlagR = margin
	}

	// Build candidate list of dry cells for flags, pick well-spaced positions using greedy farthest-point sampling.
	areaPerSector := float64(cols*rows) / float64(flagsToPlace+len(hqCells))
	minFlagDist := math.Max(4.2, math.Sqrt(areaPerSector)*0.62)

	var allAnchors [][2]int
	allAnchors = append(allAnchors, hqCells...)

	for attempt := 0; attempt < flagsToPlace; attempt++ {
		bestC, bestR := -1, -1
		bestScore := -1.0
		// Sample deterministic candidates and pick the best well-spaced dry cell.
		for trial := 0; trial < 90; trial++ {
			c := margin + randInt(maxInt(1, maxFlagC-margin+1))
			r := margin + randInt(maxInt(1, maxFlagR-margin+1))
			if features[r*cols+c] == '~' || features[r*cols+c] == 'L' {
				continue
			}
			// Avoid adjacent water if possible
			nearWater := false
			for dr := -1; dr <= 1; dr++ {
				for dc := -1; dc <= 1; dc++ {
					nc, nr := c+dc, r+dr
					if nc >= 0 && nc < cols && nr >= 0 && nr < rows {
						f := features[nr*cols+nc]
						if f == '~' || f == 'L' {
							nearWater = true
						}
					}
				}
			}
			minD := 1e9
			for _, a := range allAnchors {
				d := math.Hypot(float64(c-a[0]), float64(r-a[1]))
				if d < minD {
					minD = d
				}
			}
			score := minD
			if nearWater {
				score -= 2.5
			}
			// Small noise tie-breaker for organic layouts
			score += nextRand() * 1.2
			if score > bestScore {
				bestScore = score
				bestC, bestR = c, r
			}
		}
		if bestC < 0 {
			// Fallback: scan any dry cell
			for r := margin; r <= maxFlagR && bestC < 0; r++ {
				for c := margin; c <= maxFlagC && bestC < 0; c++ {
					if features[r*cols+c] != '~' && features[r*cols+c] != 'L' {
						bestC, bestR = c, r
					}
				}
			}
		}
		if bestC < 0 {
			break
		}
		_ = minFlagDist
		hLvl := heights[bestR*cols+bestC]
		flattenArea(bestC, bestR, padRadius, hLvl)
		flagCells = append(flagCells, [2]int{bestC, bestR})
		allAnchors = append(allAnchors, [2]int{bestC, bestR})
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerFlag, Col: bestC, Row: bestR})
	}

	// Place Factories paired with distinct well-distributed flag sectors.
	facToPlace := p.FactoryCount
	if isHalfX || isHalfY {
		facToPlace = maxInt(1, p.FactoryCount/2)
	}
	if facToPlace > len(flagCells) {
		facToPlace = len(flagCells)
	}
	// Rank flags by distance from HQ (prefer mid-field & flank flags for factories, spread out).
	usedFlags := make([]bool, len(flagCells))
	facOffset := 2
	if p.CellSize >= 24 {
		facOffset = 2
	}
	for fi := 0; fi < facToPlace; fi++ {
		bestIdx := -1
		bestSpread := -1.0
		for i, fl := range flagCells {
			if usedFlags[i] {
				continue
			}
			// Distance from HQ + distance from already-picked factory flags
			dHQ := math.Hypot(float64(fl[0]-hqCells[0][0]), float64(fl[1]-hqCells[0][1]))
			minFacD := 1e9
			for _, fc := range facCells {
				d := math.Hypot(float64(fl[0]-fc[0]), float64(fl[1]-fc[1]))
				if d < minFacD {
					minFacD = d
				}
			}
			if len(facCells) == 0 {
				minFacD = dHQ
			}
			score := minFacD + 0.35*dHQ + nextRand()*0.5
			if score > bestSpread {
				bestSpread = score
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			break
		}
		usedFlags[bestIdx] = true
		fl := flagCells[bestIdx]
		// Pick a nearby cell on the same plateau that is closer to `fl` than to any other anchor.
		dirs := [8][2]int{
			{facOffset, 0}, {-facOffset, 0}, {0, facOffset}, {0, -facOffset},
			{1, 1}, {1, -1}, {-1, 1}, {-1, -1},
		}
		chosenC, chosenR := -1, -1
		for _, d := range dirs {
			nc, nr := fl[0]+d[0], fl[1]+d[1]
			if nc < margin || nc > maxFlagC || nr < margin || nr > maxFlagR {
				continue
			}
			// Verify closer to fl than any other HQ or flag
			dSelf := math.Hypot(float64(nc-fl[0]), float64(nr-fl[1]))
			closest := true
			for _, a := range allAnchors {
				if a == fl {
					continue
				}
				if math.Hypot(float64(nc-a[0]), float64(nr-a[1])) <= dSelf+0.8 {
					closest = false
					break
				}
			}
			if !closest {
				continue
			}
			chosenC, chosenR = nc, nr
			break
		}
		if chosenC >= 0 {
			flattenArea(chosenC, chosenR, padRadius, heights[fl[1]*cols+fl[0]])
			facCells = append(facCells, [2]int{chosenC, chosenR})
			markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerFactory, Col: chosenC, Row: chosenR})
		}
	}

	// Place Abandoned Vehicles using valid live unit keys.
	vehTypes := []string{"scout_buggy", "light_tank", "medium_tank", "artillery", "heavy_tank"}
	vehToPlace := p.VehicleCount
	if isHalfX || isHalfY {
		vehToPlace = p.VehicleCount / 2
		if p.VehicleCount > 0 && vehToPlace == 0 {
			vehToPlace = 1
		}
	}
	for vi := 0; vi < vehToPlace; vi++ {
		bestC, bestR := -1, -1
		bestScore := -1.0
		for trial := 0; trial < 80; trial++ {
			// Favor mid-field and flank contested cells
			c := margin + randInt(maxInt(1, maxFlagC-margin+1))
			r := margin + randInt(maxInt(1, maxFlagR-margin+1))
			if features[r*cols+c] == '~' || features[r*cols+c] == 'L' {
				continue
			}
			// Stay well away from HQ, flags, factories, and other vehicles
			tooClose := false
			minD := 1e9
			for _, m := range markers {
				d := math.Hypot(float64(c-m.Col), float64(r-m.Row))
				if d < 3.5 {
					tooClose = true
					break
				}
				if d < minD {
					minD = d
				}
			}
			if tooClose {
				continue
			}
			// Prefer forward half (closer to contested front)
			frontBonus := 0.0
			if isHalfX {
				frontBonus = float64(c) / float64(cols) * 4.0
			} else if isHalfY {
				frontBonus = float64(r) / float64(rows) * 4.0
			}
			score := minD + frontBonus + nextRand()*1.5
			if score > bestScore {
				bestScore = score
				bestC, bestR = c, r
			}
		}
		if bestC >= 0 {
			flattenArea(bestC, bestR, padRadius, heights[bestR*cols+bestC])
			vehCells = append(vehCells, [2]int{bestC, bestR})
			vType := vehTypes[(vi+randInt(len(vehTypes)-1))%len(vehTypes)]
			markers = append(markers, mapfmt.SketchMarker{
				Kind:    mapfmt.MarkerVehicle,
				Subtype: vType,
				Col:     bestC,
				Row:     bestR,
			})
		}
	}

	// 4. Guaranteed Backbone Connectivity: Road network '=' + Ramps '/' + Dry Seam Crossings!
	// Build list of all waypoints to connect: HQs, flags, factories, vehicles, plus 2-3 seam crossings!
	var waypoints [][2]int
	waypoints = append(waypoints, hqCells...)
	waypoints = append(waypoints, flagCells...)
	waypoints = append(waypoints, facCells...)
	waypoints = append(waypoints, vehCells...)

	var seamCrossings [][2]int
	if isHalfX {
		// Pick 2 (small/medium) or 3 (large/huge) dry crossing points along the symmetry seam col = cols-1.
		var crossRows []int
		if p.Symmetry == mapfmt.SymmetryRot180 {
			// Pair crossings symmetrically around rows/2 and include center!
			crossRows = []int{rows / 2, clampInt(rows/4, margin+1, rows/2-2), clampInt(rows-1-rows/4, rows/2+2, rows-margin-2)}
		} else {
			if rows >= 40 {
				crossRows = []int{rows / 4, rows / 2, (3 * rows) / 4}
			} else {
				crossRows = []int{rows / 3, (2 * rows) / 3}
			}
		}
		for _, cr := range crossRows {
			cr = clampInt(cr, margin+1, rows-margin-2)
			hCross := heights[cr*cols+(cols-1)]
			if p.Symmetry == mapfmt.SymmetryRot180 {
				mr := rows - 1 - cr
				hCross = minUint8(hCross, heights[mr*cols+(cols-1)])
				flattenArea(cols-1, mr, 1, hCross)
			}
			flattenArea(cols-1, cr, 1, hCross)
			seamCrossings = append(seamCrossings, [2]int{cols - 1, cr})
			waypoints = append(waypoints, [2]int{cols - 1, cr})
		}
	} else if isHalfY {
		crossCols := []int{cols / 3, (2 * cols) / 3}
		for _, cc := range crossCols {
			cc = clampInt(cc, margin+1, cols-margin-2)
			hCross := heights[(rows-1)*cols+cc]
			flattenArea(cc, rows-1, 1, hCross)
			seamCrossings = append(seamCrossings, [2]int{cc, rows - 1})
			waypoints = append(waypoints, [2]int{cc, rows - 1})
		}
	}

	// Re-assert flat 3x3 pads around all markers so seam crossings never carve a cliff edge into a marker pad.
	for _, m := range markers {
		flattenArea(m.Col, m.Row, padRadius, heights[m.Row*cols+m.Col])
	}

	// Track backbone cells so obstacle placement never encroaches on roads, ramps, or XL lanes.
	backboneMask := make([]bool, cols*rows)
	isMarkerCell := make([]bool, cols*rows)
	isMarkerPad := make([]bool, cols*rows)
	for _, m := range markers {
		isMarkerCell[m.Row*cols+m.Col] = true
		backboneMask[m.Row*cols+m.Col] = true
		for dr := -1; dr <= 1; dr++ {
			for dc := -1; dc <= 1; dc++ {
				nc, nr := m.Col+dc, m.Row+dr
				if nc >= 0 && nc < cols && nr >= 0 && nr < rows {
					isMarkerPad[nr*cols+nc] = true
				}
			}
		}
	}

	// Build Minimum Spanning Tree over waypoints, plus 2 extra tactical loop edges for flanking routes!
	type graphEdge struct {
		a, b   int
		isRoad bool
	}
	var edges []graphEdge
	if len(waypoints) >= 2 {
		inTree := make([]bool, len(waypoints))
		inTree[0] = true
		for step := 1; step < len(waypoints); step++ {
			bestA, bestB := -1, -1
			bestD := 1e9
			for i := 0; i < len(waypoints); i++ {
				if !inTree[i] {
					continue
				}
				for j := 0; j < len(waypoints); j++ {
					if inTree[j] {
						continue
					}
					d := math.Hypot(float64(waypoints[i][0]-waypoints[j][0]), float64(waypoints[i][1]-waypoints[j][1]))
					if d < bestD {
						bestD = d
						bestA, bestB = i, j
					}
				}
			}
			if bestB < 0 {
				break
			}
			inTree[bestB] = true
			// Roads connect HQs, flags, factories, and seam crossings; vehicles connect via off-road trails/ramps.
			isVeh := bestB >= len(hqCells)+len(flagCells)+len(facCells) && bestB < len(hqCells)+len(flagCells)+len(facCells)+len(vehCells)
			edges = append(edges, graphEdge{a: bestA, b: bestB, isRoad: !isVeh})
		}
		// Add 2 extra loop edges between top/bottom flags or seam crossings for rich flanking play.
		if len(flagCells) >= 3 {
			// Connect outermost flags (lowest row and highest row) via a flanking road/ramp route.
			topIdx, botIdx := 0, 0
			for i := 1; i < len(flagCells); i++ {
				if flagCells[i][1] < flagCells[topIdx][1] {
					topIdx = i
				}
				if flagCells[i][1] > flagCells[botIdx][1] {
					botIdx = i
				}
			}
			if topIdx != botIdx {
				edges = append(edges, graphEdge{
					a:      len(hqCells) + topIdx,
					b:      len(hqCells) + botIdx,
					isRoad: false,
				})
			}
		}
	}

	// Route each edge with 4-connected A*, carving dry land fords and smooth 1-level-step ramps/roads.
	for _, e := range edges {
		path := routeSketchPath(heights, features, backboneMask, cols, rows, waypoints[e.a], waypoints[e.b], margin, isHalfX)
		carveBackbonePath(heights, features, backboneMask, isMarkerCell, isMarkerPad, cols, rows, path, e.isRoad, p.CellSize <= 16)
	}

	// Keep seam crossings strictly symmetric for rot180 after path carving!
	if p.Symmetry == mapfmt.SymmetryRot180 && cols >= 2 {
		for r := 0; r < rows/2; r++ {
			mr := rows - 1 - r
			if heights[r*cols+cols-1] != heights[mr*cols+cols-1] {
				hMin := minUint8(heights[r*cols+cols-1], heights[mr*cols+cols-1])
				heights[r*cols+cols-1] = hMin
				heights[mr*cols+cols-1] = hMin
			}
		}
	}

	// Build expanded keep-out mask around markers, roads, ramps, and backbone corridors so
	// obstacles/water never pinch mandatory XL routes.
	keepOut := make([]bool, cols*rows)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			f := features[idx]
			if backboneMask[idx] || f == '=' || f == '/' || isMarkerCell[idx] {
				rad := 1
				if isMarkerCell[idx] && p.CellSize <= 16 {
					rad = 2
				}
				for dr := -rad; dr <= rad; dr++ {
					for dc := -rad; dc <= rad; dc++ {
						nc, nr := c+dc, r+dr
						if nc >= 0 && nc < cols && nr >= 0 && nr < rows {
							keepOut[nr*cols+nc] = true
						}
					}
				}
			}
		}
	}

	// 5. Populate Obstacle Zones (f, u, w, t, r, b), Hills (h), and Surface Hints (m, s, n).
	// Helper to check if a cell is safe for an obstacle zone (dry, open, flat interior, not keepOut, not map edge).
	canPlaceZone := func(c, r int) bool {
		if c < 1 || c >= cols-1 || r < 1 || r >= rows-1 {
			return false
		}
		if isHalfX && c >= cols-1 {
			return false
		}
		if isHalfY && r >= rows-1 {
			return false
		}
		idx := r*cols + c
		if keepOut[idx] || features[idx] != '.' {
			return false
		}
		return true
	}

	isFlatInterior := func(c, r int) bool {
		h0 := heights[r*cols+c]
		for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
			nc, nr := c+d[0], r+d[1]
			if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
				return false
			}
			if heights[nr*cols+nc] != h0 || features[nr*cols+nc] == '~' || features[nr*cols+nc] == 'L' {
				return false
			}
		}
		return true
	}

	// 5a. Ruins ('u'): 1-3 compact clusters of 2-3 cells near mid-map / contested zones.
	ruinZones := clampInt(int(math.Round(float64(cols*rows)/350.0*p.ObstacleDensity))+1, 1, 4)
	for rz := 0; rz < ruinZones; rz++ {
		for trial := 0; trial < 50; trial++ {
			c := 2 + randInt(maxInt(1, cols-4))
			r := 2 + randInt(maxInt(1, rows-4))
			if !canPlaceZone(c, r) || !isFlatInterior(c, r) {
				continue
			}
			features[r*cols+c] = 'u'
			// Grow to 2-3 adjacent flat cells
			grown := 1
			for _, d := range [4][2]int{{1, 0}, {0, 1}, {-1, 0}, {0, -1}} {
				if grown >= 3 {
					break
				}
				nc, nr := c+d[0], r+d[1]
				if canPlaceZone(nc, nr) && isFlatInterior(nc, nr) && heights[nr*cols+nc] == heights[r*cols+c] {
					features[nr*cols+nc] = 'u'
					grown++
				}
			}
			break
		}
	}

	// 5b. Defensive Walls ('w'): short 2-3 cell lines flanking approaches near HQ/factories.
	wallZones := clampInt(int(math.Round(float64(cols*rows)/380.0*p.ObstacleDensity))+1, 1, 4)
	for wz := 0; wz < wallZones; wz++ {
		for trial := 0; trial < 50; trial++ {
			c := 2 + randInt(maxInt(1, cols-4))
			r := 2 + randInt(maxInt(1, rows-4))
			if !canPlaceZone(c, r) || !isFlatInterior(c, r) {
				continue
			}
			// Pick horizontal or vertical line of 2 cells
			dc, dr := 0, 1
			if nextRand() < 0.5 {
				dc, dr = 1, 0
			}
			if canPlaceZone(c+dc, r+dr) && isFlatInterior(c+dc, r+dr) && heights[(r+dr)*cols+(c+dc)] == heights[r*cols+c] {
				features[r*cols+c] = 'w'
				features[(r+dr)*cols+(c+dc)] = 'w'
				break
			}
		}
	}

	// 5c. Tank Traps ('t'): short 1-2 cell anti-tank lines near flanks/chokepoints (strictly off keepOut roads!).
	trapZones := clampInt(int(math.Round(float64(cols*rows)/360.0*p.ObstacleDensity))+1, 1, 4)
	for tz := 0; tz < trapZones; tz++ {
		for trial := 0; trial < 50; trial++ {
			c := 2 + randInt(maxInt(1, cols-4))
			r := 2 + randInt(maxInt(1, rows-4))
			if !canPlaceZone(c, r) || !isFlatInterior(c, r) {
				continue
			}
			features[r*cols+c] = 't'
			if nextRand() < 0.6 {
				dc, dr := 0, 1
				if nextRand() < 0.5 {
					dc, dr = 1, 0
				}
				if canPlaceZone(c+dc, r+dr) && isFlatInterior(c+dc, r+dr) && heights[(r+dr)*cols+(c+dc)] == heights[r*cols+c] {
					features[(r+dr)*cols+(c+dc)] = 't'
				}
			}
			break
		}
	}

	// 5d. Forests ('f') from moisture FBM noise, Rock formations ('r'), Boulders ('b'), Hills ('h'), and Surface Hints.
	forestFreq := scale * 1.4
	forestThresh := 0.55 - p.ForestCoverage*1.85
	if p.Biome == "desert" || p.Biome == "volcanic" {
		forestThresh += 0.25
	}
	for r := 1; r < rows-1; r++ {
		for c := 1; c < cols-1; c++ {
			if !canPlaceZone(c, r) {
				continue
			}
			idx := r*cols + c
			mn := FBM2D((float64(c)+seedOffX*1.3)*forestFreq, (float64(r)+seedOffY*1.3)*forestFreq, p.Seed+701, 3)
			if mn > forestThresh && p.ForestCoverage > 0.01 {
				features[idx] = 'f'
				continue
			}

			roll := nextRand()
			if isFlatInterior(c, r) && roll < 0.032*p.ObstacleDensity {
				features[idx] = 'r'
				continue
			}
			if isFlatInterior(c, r) && roll < 0.048*p.ObstacleDensity {
				features[idx] = 'b'
				continue
			}

			// Rolling hills on higher plateaus
			hn := FBM2D(float64(c)*scale*1.8, float64(r)*scale*1.8, p.Seed+811, 2)
			if hn > 0.25 && heights[idx] >= 1 {
				features[idx] = 'h'
				continue
			}

			// Biome-appropriate surface hints (mud near low wet ground, sand patches, snow peaks)
			if p.Biome == "temperate" || p.Biome == "zstyle" {
				if heights[idx] == 0 && mn > 0.15 {
					features[idx] = 'm'
				} else if int(heights[idx]) >= maxLvl && maxLvl >= 3 && hn > 0.1 {
					features[idx] = 'n'
				}
			} else if p.Biome == "arctic" {
				if heights[idx] == 0 && mn > 0.3 {
					features[idx] = 'm'
				}
			} else if p.Biome == "desert" {
				if heights[idx] == 0 && mn < -0.25 {
					features[idx] = 's'
				}
			}
		}
	}

	// Guarantee at least a few forest cells on temperate/arctic/zstyle maps if ForestCoverage > 0.
	if p.ForestCoverage > 0.05 && p.Biome != "volcanic" {
		fCount := 0
		for _, f := range features {
			if f == 'f' {
				fCount++
			}
		}
		if fCount < 4 {
			for r := 2; r < rows-2 && fCount < 6; r++ {
				for c := 2; c < cols-2 && fCount < 6; c++ {
					if canPlaceZone(c, r) {
						features[r*cols+c] = 'f'
						fCount++
					}
				}
			}
		}
	}

	// Deterministic marker ordering
	sort.Slice(markers, func(i, j int) bool {
		if markers[i].Kind != markers[j].Kind {
			return markers[i].Kind < markers[j].Kind
		}
		if markers[i].Col != markers[j].Col {
			return markers[i].Col < markers[j].Col
		}
		return markers[i].Row < markers[j].Row
	})

	return &mapfmt.Sketch{
		Width:    p.Width,
		Height:   p.Height,
		CellSize: p.CellSize,
		Biome:    p.Biome,
		Symmetry: p.Symmetry,
		Cols:     cols,
		Rows:     rows,
		Heights:  heights,
		Features: features,
		Markers:  markers,
		Rules: &mapfmt.MapRules{
			WinConditions: []mapfmt.WinConditionSpec{
				{Mode: mapfmt.WinHQDestroy},
				{Mode: mapfmt.WinDomination, HoldSec: 60},
			},
		},
	}, nil
}

// GenerateMap generates a procedural symmetric sketch and refines it into a validated MapPackage.
func GenerateMap(params GenerateParams, cfg RefineConfig) (*mapfmt.Sketch, *mapfmt.MapPackage, []ValidationIssue, error) {
	resolved, err := resolveGenerateParams(params)
	if err != nil {
		return nil, nil, nil, err
	}
	sk, err := GenerateSketch(resolved)
	if err != nil {
		return nil, nil, nil, err
	}
	if cfg.Name == "" {
		cfg.Name = resolved.Name
	}
	if cfg.Seed == 0 {
		cfg.Seed = resolved.Seed
	}
	pkg, issues, err := Refine(sk, cfg)
	if err != nil {
		return sk, nil, nil, err
	}
	if pkg.Meta.Parameters == nil {
		pkg.Meta.Parameters = map[string]any{}
	}
	pkg.Meta.Parameters["preset"] = resolved.Preset
	pkg.Meta.Parameters["terraces"] = resolved.Terraces
	return sk, pkg, issues, nil
}

// routeSketchPath finds a low-cost 4-connected path between start and goal on the sketch grid,
// preferring flat dry ground and existing roads while avoiding edges and water.
func routeSketchPath(heights []uint8, features []byte, backbone []bool, cols, rows int, start, goal [2]int, margin int, avoidSeamRun bool) [][2]int {
	n := cols * rows
	dist := make([]float64, n)
	prev := make([]int, n)
	for i := range dist {
		dist[i] = math.Inf(1)
		prev[i] = -1
	}
	sIdx := start[1]*cols + start[0]
	gIdx := goal[1]*cols + goal[0]
	dist[sIdx] = 0

	pq := make(typedMinHeap, 0, n/4)
	pq.push(dijkNode{idx: sIdx, dist: 0})

	dirs := [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}}
	for len(pq) > 0 {
		cur := pq.pop()
		if cur.idx == gIdx {
			break
		}
		cx, cy := cur.idx%cols, cur.idx/cols
		h0 := int(heights[cur.idx])
		curG := dist[cur.idx]
		if cur.dist > curG+float64(absInt(cx-goal[0])+absInt(cy-goal[1]))+1e-6 {
			continue
		}
		for _, d := range dirs {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= cols || ny < 0 || ny >= rows {
				continue
			}
			nIdx := ny*cols + nx
			step := 1.0
			if backbone[nIdx] {
				step = 0.55
			}
			f := features[nIdx]
			if f == '~' || f == 'L' {
				step += 36.0
			}
			dh := absInt(int(heights[nIdx]) - h0)
			if dh == 1 {
				step += 3.5
			} else if dh >= 2 {
				step += 12.0 * float64(dh)
			}
			// Discourage running parallel along the mirror seam except when actually crossing at goal/start.
			if avoidSeamRun && nx == cols-1 && nIdx != gIdx && nIdx != sIdx {
				step += 6.0
			}
			// Keep routes away from outer map border so XL units have full edge clearance.
			if nx < 1 || ny < 1 || ny >= rows-1 {
				step += 40.0
			} else if margin >= 3 && (nx < 2 || ny < 2 || ny >= rows-2) {
				step += 8.0
			}
			ng := curG + step
			if ng < dist[nIdx] {
				dist[nIdx] = ng
				prev[nIdx] = cur.idx
				heur := float64(absInt(nx-goal[0])+absInt(ny-goal[1])) * 0.85
				pq.push(dijkNode{idx: nIdx, dist: ng + heur})
			}
		}
	}

	if prev[gIdx] < 0 && sIdx != gIdx {
		return [][2]int{start, goal}
	}
	var rev [][2]int
	for cur := gIdx; cur >= 0; cur = prev[cur] {
		rev = append(rev, [2]int{cur % cols, cur / cols})
		if cur == sIdx {
			break
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// carveBackbonePath turns a routed sketch path into a guaranteed XL-drivable corridor:
// clears any water along the ford, steps multi-level height jumps down to <= 1 level per cell,
// marks roads '=' or ramps '/', and widens narrow crossings on small (cell 16) maps.
func carveBackbonePath(heights []uint8, features []byte, backbone, isMarker, isMarkerPad []bool, cols, rows int, path [][2]int, isRoad bool, widenForSmallCell bool) {
	if len(path) == 0 {
		return
	}

	// 1. Clear water/lava along path cells and ensure every land ford is at least 2 cells wide
	// (so water domain-warping can never pinch a causeway shut at any cell size).
	for i, cell := range path {
		c, r := cell[0], cell[1]
		idx := r*cols + c
		backbone[idx] = true
		wasHazard := features[idx] == '~' || features[idx] == 'L'
		if wasHazard {
			features[idx] = '.'
			heights[idx] = 0
		}
		var perp [2]int
		if i+1 < len(path) {
			dc := path[i+1][0] - c
			dr := path[i+1][1] - r
			perp = [2]int{-dr, dc}
		} else if i > 0 {
			dc := c - path[i-1][0]
			dr := r - path[i-1][1]
			perp = [2]int{-dr, dc}
		}
		// Check if water borders this path cell on either perpendicular side.
		leftHaz, rightHaz := false, false
		if perp[0] != 0 || perp[1] != 0 {
			lc, lr := c+perp[0], r+perp[1]
			if lc >= 0 && lc < cols && lr >= 0 && lr < rows {
				lf := features[lr*cols+lc]
				leftHaz = lf == '~' || lf == 'L'
			}
			rc, rr := c-perp[0], r-perp[1]
			if rc >= 0 && rc < cols && rr >= 0 && rr < rows {
				rf := features[rr*cols+rc]
				rightHaz = rf == '~' || rf == 'L'
			}
		}
		// Widen laterally whenever we carved through water, are pinched by water on both sides, or on small (16u) cells.
		if (wasHazard || (leftHaz && rightHaz) || widenForSmallCell) && (perp[0] != 0 || perp[1] != 0) {
			for _, sign := range []int{1, -1} {
				nc, nr := c+perp[0]*sign, r+perp[1]*sign
				if nc >= 1 && nc < cols && nr >= 1 && nr < rows-1 {
					nIdx := nr*cols + nc
					backbone[nIdx] = true
					if features[nIdx] == '~' || features[nIdx] == 'L' {
						features[nIdx] = '.'
						if !isMarkerPad[nIdx] {
							heights[nIdx] = heights[idx]
						}
					}
					if !wasHazard {
						break
					}
				}
			}
		}
	}

	// 2. Smooth any multi-level (>1) jumps along the path so every ramp climbs 1 level at a time.
	for pass := 0; pass < 3; pass++ {
		for i := 1; i < len(path)-1; i++ {
			p0, p1, p2 := path[i-1], path[i], path[i+1]
			idx0 := p0[1]*cols + p0[0]
			idx1 := p1[1]*cols + p1[0]
			idx2 := p2[1]*cols + p2[0]
			if isMarkerPad[idx1] {
				continue
			}
			h0, h1, h2 := int(heights[idx0]), int(heights[idx1]), int(heights[idx2])
			if absInt(h1-h0) > 1 || absInt(h1-h2) > 1 {
				heights[idx1] = uint8((h0 + h2) / 2)
			}
		}
	}

	// 3. Paint roads '=' and ramps '/' along every height transition on the path.
	for i, cell := range path {
		c, r := cell[0], cell[1]
		idx := r*cols + c
		h0 := heights[idx]

		// Check if adjacent path step changes height.
		changesH := false
		if i > 0 && heights[path[i-1][1]*cols+path[i-1][0]] != h0 {
			changesH = true
		}
		if i+1 < len(path) && heights[path[i+1][1]*cols+path[i+1][0]] != h0 {
			changesH = true
		}

		if isRoad && !isMarker[idx] {
			features[idx] = '='
		} else if changesH && !isMarker[idx] && features[idx] != '=' {
			features[idx] = '/'
		}

		// On small cells (16u), also ensure lateral neighbor on height transitions matches or acts as ramp
		// (without carving into any marker's 3x3 flat pad).
		if widenForSmallCell {
			var perp [2]int
			if i+1 < len(path) {
				perp = [2]int{-(path[i+1][1] - r), path[i+1][0] - c}
			} else if i > 0 {
				perp = [2]int{-(r - path[i-1][1]), c - path[i-1][0]}
			}
			if perp[0] != 0 || perp[1] != 0 {
				nc, nr := c+perp[0], r+perp[1]
				if nc >= 1 && nc < cols && nr >= 1 && nr < rows-1 {
					nIdx := nr*cols + nc
					if !isMarkerPad[nIdx] {
						heights[nIdx] = h0
						if changesH && features[nIdx] != '=' {
							features[nIdx] = '/'
						}
					} else if changesH && !isMarker[nIdx] && features[nIdx] != '=' {
						features[nIdx] = '/'
					}
				}
			}
		}
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func minUint8(a, b uint8) uint8 {
	if a < b {
		return a
	}
	return b
}

func maxUint8(a, b uint8) uint8 {
	if a > b {
		return a
	}
	return b
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func sortUint8(s []uint8) {
	for i := 1; i < len(s); i++ {
		v := s[i]
		j := i - 1
		for j >= 0 && s[j] > v {
			s[j+1] = s[j]
			j--
		}
		s[j+1] = v
	}
}
