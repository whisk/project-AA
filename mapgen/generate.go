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
	Symmetry        mapfmt.Symmetry // "rot180", "hybrid", "mirror-x", "mirror-y", "none"
	CenterFraction  float64         // for SymmetryHybrid: central asymmetric prize box span 0.10..0.50 (0 = auto)
	CenterZones     int             // for SymmetryHybrid: distinct central asymmetric zone count 1..50% (0 = auto)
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
		Symmetry:        mapfmt.SymmetryRot180,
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
		p.Symmetry = mapfmt.SymmetryRot180
	}
	switch p.Symmetry {
	case mapfmt.SymmetryNone, mapfmt.SymmetryMirrorX, mapfmt.SymmetryMirrorY, mapfmt.SymmetryRot180, mapfmt.SymmetryHybrid:
	case "rot180-center", "combined":
		p.Symmetry = mapfmt.SymmetryHybrid
	default:
		return p, fmt.Errorf("unknown symmetry %q", p.Symmetry)
	}
	if p.CenterFraction < 0 {
		p.CenterFraction = 0
	} else if p.CenterFraction > 0 {
		p.CenterFraction = clampFloat(p.CenterFraction, 0.10, 0.50)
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

// GenerateSketch creates a deterministic, territories-first (Z-inspired) editable coarse Sketch.
func GenerateSketch(rawParams GenerateParams) (*mapfmt.Sketch, error) {
	p, err := resolveGenerateParams(rawParams)
	if err != nil {
		return nil, err
	}
	return generateZStyleSketch(p)
}

func generateLegacyOrganicSketchUnused(p GenerateParams) (*mapfmt.Sketch, error) {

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

	// 1. Sculpted organic symmetric topography + multi-octave domain-warped fractal noise
	// quantized into N terrace levels (0..Terraces-1). Avoids axis-aligned boxy plateaus.
	maxLvl := p.Terraces - 1
	scale := 1.0 / math.Max(10.0, float64(minInt(fullCols, fullRows))*0.44)
	warpScale := scale * 0.78
	warpStr := 2.8 + 2.4*p.Roughness
	seedOffX := (nextRand() - 0.5) * 200.0
	seedOffY := (nextRand() - 0.5) * 200.0
	archetype := randInt(3) // 0=crescent ridges & valley, 1=twin overlook mesas & basin, 2=amphitheater & curving pass
	curveSign := 1.0
	if nextRand() < 0.5 {
		curveSign = -1.0
	}
	phaseShift := (nextRand() - 0.5) * 1.4

	rawField := make([]float64, cols*rows)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			fx, fy := float64(c)+seedOffX, float64(r)+seedOffY
			wx := FBM2D(fx*warpScale, fy*warpScale, p.Seed+101, 3) * warpStr
			wy := FBM2D(fx*warpScale+41.3, fy*warpScale-29.1, p.Seed+211, 3) * warpStr
			n := FBM2D((fx+wx)*scale, (fy+wy)*scale, p.Seed+307, 4)

			// Normalized warped coordinates (u: 0=backline -> 1=seam, v: 0=top -> 1=bottom).
			var u, v float64
			if isHalfY {
				u = clampFloat((float64(r)+wy*0.65)/float64(maxInt(1, rows-1)), 0, 1)
				v = clampFloat((float64(c)+wx*0.65)/float64(maxInt(1, cols-1)), 0, 1)
			} else {
				u = clampFloat((float64(c)+wx*0.65)/float64(maxInt(1, cols-1)), 0, 1)
				v = clampFloat((float64(r)+wy*0.65)/float64(maxInt(1, rows-1)), 0, 1)
			}

			// Sculpted curved macro-landform bias (crescent ridges, rounded overlooks, sweeping valleys).
			var macro float64
			switch archetype {
			case 0:
				// Crescent ridges framing a sweeping central valley + elevated curved HQ bastion.
				hqDist := math.Hypot((u-0.14)*1.35, (v-0.50)*1.05)
				hqRidge := math.Max(0, 1.0-hqDist/0.52) * 0.28
				// Curved north & south crescent overlooks bending toward mid-field
				arcV := 0.50 + curveSign*0.09*math.Sin(u*math.Pi+phaseShift)
				flankDist := math.Abs(v - arcV)
				crescent := smoothstep01(0.18, 0.44, flankDist) * (0.28 - 0.14*math.Pow(u-0.58, 2))
				// Sweeping central saddle dip near the front
				valleyDip := math.Exp(-math.Pow((u-0.78)/0.24, 2)-math.Pow((v-arcV)/0.28, 2)) * 0.24
				macro = hqRidge + crescent - valleyDip
			case 1:
				// Twin elevated elliptical overlook mesas + winding lowland basin.
				hqDist := math.Hypot((u-0.16)*1.4, (v-0.50)*1.1)
				hqRidge := math.Max(0, 1.0-hqDist/0.48) * 0.26
				mesa1 := math.Exp(-math.Pow((u-0.56)/0.24, 2)-math.Pow((v-0.22)/0.19, 2)) * 0.34
				mesa2 := math.Exp(-math.Pow((u-0.52)/0.24, 2)-math.Pow((v-0.78)/0.19, 2)) * 0.32
				basinCenter := 0.50 + 0.14*math.Sin(v*math.Pi*2.0+phaseShift)
				basinDip := math.Exp(-math.Pow((u-0.84)/0.22, 2)) * (0.22 + 0.08*math.Cos((v-basinCenter)*math.Pi))
				macro = hqRidge + mesa1 + mesa2 - basinDip
			default:
				// Terraced amphitheater highlands curving down into a central tactical bowl & knoll.
				radial := math.Hypot((u-0.82)*0.95, (v-0.50)*1.25)
				amph := smoothstep01(0.28, 0.85, radial) * 0.30
				knoll := math.Exp(-math.Pow((u-0.70)/0.18, 2)-math.Pow((v-(0.50+curveSign*0.16))/0.18, 2)) * 0.24
				saddle := math.Exp(-math.Pow((u-0.46)/0.22, 2)-math.Pow((v-0.50)/0.24, 2)) * 0.14
				macro = amph + knoll - saddle
			}

			val := 0.36 + 0.44*n + macro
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

	// 2. Winding rivers / lava fissures and organic curved lake chains
	// (with guaranteed wide dry crossings & land bridges preserved across the valley).
	hazardChar := byte('~')
	if p.Biome == "volcanic" {
		hazardChar = 'L'
	}
	if p.WaterCoverage > 0.01 {
		carveOrganicWater(heights, features, rawField, cols, rows, p, hazardChar, isHalfX, isHalfY, nextRand, randInt)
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
	seamMargin := 2
	if p.CellSize <= 16 {
		seamMargin = 4
	}
	edgeDepth := maxInt(1, minInt(2, cols/8))
	if isHalfY {
		edgeDepth = maxInt(1, minInt(2, rows/8))
	}

	// Place HQ(s) randomly along the full map edge on elevated defensible plateau(s).
	// For mirror-x: anywhere along the west edge (top, bottom, 43%, etc.); mirrored to east.
	// For mirror-y: anywhere along the north edge (west, east, 43%, etc.); mirrored to south.
	// For rot180: anywhere along the west, north-west, or south-west map edge (covering all
	// 360° perimeter positions uniformly); rotated 180° to the exact opposite edge.
	if isHalfX {
		var hqC, hqR int
		if p.Symmetry == mapfmt.SymmetryRot180 {
			westMinR := margin
			westMaxR := maxInt(westMinR, rows-1-margin)
			westLen := westMaxR - westMinR + 1

			nsMinC := margin + 1
			nsMaxC := cols - 1 - maxInt(seamMargin, padRadius+1)
			nsLen := 0
			if nsMaxC >= nsMinC {
				nsLen = nsMaxC - nsMinC + 1
			}
			totalPerim := westLen + 2*nsLen
			pick := randInt(maxInt(1, totalPerim))
			switch {
			case pick < westLen:
				hqC = clampInt(margin+randInt(edgeDepth), margin, maxInt(margin, cols-1-seamMargin))
				hqR = westMinR + pick
			case pick < westLen+nsLen:
				hqC = nsMinC + (pick - westLen)
				hqR = clampInt(margin+randInt(edgeDepth), margin, maxInt(margin, rows/3))
			default:
				hqC = nsMinC + (pick - westLen - nsLen)
				hqR = clampInt(rows-1-margin-randInt(edgeDepth), maxInt(margin, (2*rows)/3), rows-1-margin)
			}
		} else {
			// mirror-x: anywhere vertically along the west edge.
			minR := margin
			maxR := maxInt(minR, rows-1-margin)
			hqC = clampInt(margin+randInt(edgeDepth), margin, maxInt(margin, cols/3))
			hqR = minR + randInt(maxR-minR+1)
		}
		hqH := maxUint8(2, heights[hqR*cols+hqC])
		if int(hqH) > maxLvl {
			hqH = uint8(maxLvl)
		}
		flattenArea(hqC, hqR, padRadius+1, hqH)
		hqCells = append(hqCells, [2]int{hqC, hqR})
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: hqC, Row: hqR})
	} else if isHalfY {
		// mirror-y: anywhere horizontally along the north edge.
		minC := margin
		maxC := maxInt(minC, cols-1-margin)
		hqC := minC + randInt(maxC-minC+1)
		hqR := clampInt(margin+randInt(edgeDepth), margin, maxInt(margin, rows/3))
		hqH := maxUint8(2, heights[hqR*cols+hqC])
		if int(hqH) > maxLvl {
			hqH = uint8(maxLvl)
		}
		flattenArea(hqC, hqR, padRadius+1, hqH)
		hqCells = append(hqCells, [2]int{hqC, hqR})
		markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerHQ, Col: hqC, Row: hqR})
	} else {
		// SymmetryNone: HQ 0 anywhere along west or north edge, HQ 1 at opposite edge.
		westLen := maxInt(1, (rows-1-margin)-margin+1)
		northLen := maxInt(1, (cols-1-margin)-(margin+1)+1)
		pick := randInt(westLen + northLen)
		var hq0C, hq0R int
		if pick < westLen {
			hq0C = clampInt(margin+randInt(edgeDepth), margin, cols/4)
			hq0R = margin + pick
		} else {
			hq0C = margin + 1 + (pick - westLen)
			hq0R = clampInt(margin+randInt(edgeDepth), margin, rows/4)
		}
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

	// Subdivide the authored map into structured rectilinear territory slots (regular grid when
	// totalSlots factors cleanly, e.g. 2x2, 2x3, 3x3, 2x5, or balanced BSP for prime counts)
	// so sectors form clean Z-style blocks while preserving organic terrain and random edge HQs.
	totalSlots := len(hqCells) + flagsToPlace
	slots := buildTerritorySlots(cols, rows, margin, maxFlagC, margin, maxFlagR, totalSlots, nextRand)
	slotClaimed := make([]bool, len(slots))
	for _, hq := range hqCells {
		bestSlot := -1
		bestDist := 1e18
		for si, sl := range slots {
			if slotClaimed[si] {
				continue
			}
			mc := 0.5 * float64(sl[0]+sl[1])
			mr := 0.5 * float64(sl[2]+sl[3])
			d := math.Hypot(float64(hq[0])-mc, float64(hq[1])-mr)
			if d < bestDist {
				bestDist = d
				bestSlot = si
			}
		}
		if bestSlot >= 0 {
			slotClaimed[bestSlot] = true
		}
	}

	twinSketchAnchor := func(c, r int) (int, int, bool) {
		switch p.Symmetry {
		case mapfmt.SymmetryMirrorX:
			return fullCols - 1 - c, r, true
		case mapfmt.SymmetryMirrorY:
			return c, fullRows - 1 - r, true
		case mapfmt.SymmetryRot180:
			return fullCols - 1 - c, fullRows - 1 - r, true
		default:
			return 0, 0, false
		}
	}

	minAnchorDist := func(c, r int, anchors [][2]int) float64 {
		minD := 1e9
		for _, a := range anchors {
			if d := math.Hypot(float64(c-a[0]), float64(r-a[1])); d < minD {
				minD = d
			}
			if tc, tr, ok := twinSketchAnchor(a[0], a[1]); ok {
				if d := math.Hypot(float64(c-tc), float64(r-tr)); d < minD {
					minD = d
				}
			}
		}
		// Also check distance to this candidate's own symmetric twin across the seam.
		if tc, tr, ok := twinSketchAnchor(c, r); ok {
			if d := math.Hypot(float64(c-tc), float64(r-tr)); d < minD {
				minD = d
			}
		}
		return minD
	}

	var allAnchors [][2]int
	allAnchors = append(allAnchors, hqCells...)

	// Collect unclaimed territory slots in deterministic order.
	var openSlots [][4]int
	for si, sl := range slots {
		if !slotClaimed[si] {
			openSlots = append(openSlots, sl)
		}
	}

	areaPerSector := float64(cols*rows) / float64(maxInt(1, totalSlots))
	idealMinSep := math.Max(3.6, math.Sqrt(areaPerSector)*0.52)

	for attempt := 0; attempt < flagsToPlace; attempt++ {
		bestC, bestR := -1, -1
		bestScore := -1e9

		var c0, c1, r0, r1 int
		var midC, midR float64
		hasSlot := attempt < len(openSlots)
		if hasSlot {
			sl := openSlots[attempt]
			c0, c1, r0, r1 = sl[0], sl[1], sl[2], sl[3]
			midC = 0.5 * float64(c0+c1)
			midR = 0.5 * float64(r0+r1)
		} else {
			c0, c1, r0, r1 = margin, maxFlagC, margin, maxFlagR
			midC = 0.5 * float64(c0+c1)
			midR = 0.5 * float64(r0+r1)
		}

		scoreCandidate := func(c, r int) float64 {
			if features[r*cols+c] == '~' || features[r*cols+c] == 'L' {
				return -1e9
			}
			nearWater := false
			sameLevel := 0
			h0 := heights[r*cols+c]
			for dr := -1; dr <= 1; dr++ {
				for dc := -1; dc <= 1; dc++ {
					nc, nr := c+dc, r+dr
					if nc >= 0 && nc < cols && nr >= 0 && nr < rows {
						f := features[nr*cols+nc]
						if f == '~' || f == 'L' {
							nearWater = true
						}
						if heights[nr*cols+nc] == h0 {
							sameLevel++
						}
					}
				}
			}
			minD := minAnchorDist(c, r, allAnchors)
			if minD < 2.8 {
				return -1e9
			}
			score := math.Min(minD, idealMinSep*1.35)
			if minD < idealMinSep {
				score -= (idealMinSep - minD) * 2.2
			}
			if hasSlot {
				// Keep each flag well-centered inside its territory slot so borders align cleanly.
				score -= 0.55 * math.Hypot(float64(c)-midC, float64(r)-midR)
			}
			if nearWater {
				score -= 3.2
			}
			// Prefer flat plateau/valley interiors away from sheer cliff brinks.
			score += float64(sameLevel) * 0.22
			if attempt < 2 && maxLvl >= 2 && h0 >= 2 {
				score += 1.4
			}
			score += nextRand() * 0.45
			return score
		}

		for r := r0; r <= r1; r++ {
			for c := c0; c <= c1; c++ {
				if sc := scoreCandidate(c, r); sc > bestScore {
					bestScore = sc
					bestC, bestR = c, r
				}
			}
		}
		// Fallback 1: slightly expanded neighborhood if slot was mostly lake/river.
		if bestC < 0 {
			ec0 := maxInt(margin, c0-3)
			ec1 := minInt(maxFlagC, c1+3)
			er0 := maxInt(margin, r0-3)
			er1 := minInt(maxFlagR, r1+3)
			for r := er0; r <= er1; r++ {
				for c := ec0; c <= ec1; c++ {
					if sc := scoreCandidate(c, r); sc > bestScore {
						bestScore = sc
						bestC, bestR = c, r
					}
				}
			}
		}
		// Fallback 2: any dry cell across the authored half.
		if bestC < 0 {
			for r := margin; r <= maxFlagR; r++ {
				for c := margin; c <= maxFlagC; c++ {
					if features[r*cols+c] != '~' && features[r*cols+c] != 'L' {
						d := minAnchorDist(c, r, allAnchors)
						if d > bestScore {
							bestScore = d
							bestC, bestR = c, r
						}
					}
				}
			}
		}
		if bestC < 0 {
			break
		}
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
			facSubtype := ""
			// Split sector factories into Robot & Vehicle plants (at least 1 Robot Factory when 2+ per side)
			if facToPlace >= 2 && fi%2 == 1 {
				facSubtype = "robot"
			}
			markers = append(markers, mapfmt.SketchMarker{Kind: mapfmt.MarkerFactory, Subtype: facSubtype, Col: chosenC, Row: chosenR})
		}
	}

	// Place Abandoned Vehicles using varied valid live unit keys in exposed tactical clearings.
	vehTypes := []string{"scout_buggy", "light_tank", "medium_tank", "artillery"}
	if p.Preset == "large" || p.Preset == "huge" {
		vehTypes = append(vehTypes, "heavy_tank")
	}
	vehStartIdx := randInt(len(vehTypes))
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
			vType := vehTypes[(vehStartIdx+vi)%len(vehTypes)]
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

	// Ensure no 3-level vertical cliff (e.g. 3 -> 0 from water/marker flattening) borders any dry cell or marker pad.
	isMarkerPadInit := make([]bool, cols*rows)
	for _, m := range markers {
		for dr := -padRadius; dr <= padRadius; dr++ {
			for dc := -padRadius; dc <= padRadius; dc++ {
				nc, nr := m.Col+dc, m.Row+dr
				if nc >= 0 && nc < cols && nr >= 0 && nr < rows {
					isMarkerPadInit[nr*cols+nc] = true
				}
			}
		}
	}
	for pass := 0; pass < 3; pass++ {
		changed := false
		for r := 0; r < rows; r++ {
			for c := 0; c < cols; c++ {
				idx := r*cols + c
				if features[idx] == '~' || features[idx] == 'L' || isMarkerPadInit[idx] {
					continue
				}
				h0 := int(heights[idx])
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					nc, nr := c+d[0], r+d[1]
					if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
						continue
					}
					nIdx := nr*cols + nc
					if features[nIdx] == '~' || features[nIdx] == 'L' {
						continue
					}
					hn := int(heights[nIdx])
					if hn-h0 > 2 {
						heights[idx] = uint8(hn - 2)
						h0 = hn - 2
						changed = true
					} else if h0-hn > 2 {
						heights[idx] = uint8(hn + 2)
						h0 = hn + 2
						changed = true
					}
				}
			}
		}
		if !changed {
			break
		}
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

	// Build a two-tier road network:
	// Tier 1 (Primary paved highway '='): MST over HQs, factories, central/factory flags, and main seam crossing(s).
	// Tier 2 (Secondary dirt tracks 'd'): Connects outer flank/overlook flags, abandoned vehicle clearings,
	// secondary seam crossings, and flanking bypass loops onto the main network!
	type graphEdge struct {
		a, b     int
		roadChar byte // '=', 'd', or 0
	}
	hqEnd := len(hqCells)
	flagEnd := hqEnd + len(flagCells)
	facEnd := flagEnd + len(facCells)
	vehEnd := facEnd + len(vehCells)

	isPrimaryWP := make([]bool, len(waypoints))
	for i := 0; i < hqEnd; i++ {
		isPrimaryWP[i] = true
	}
	for i := flagEnd; i < facEnd; i++ {
		isPrimaryWP[i] = true
	}
	// Primary seam crossing is the middle one (most central lane).
	if len(seamCrossings) > 0 {
		isPrimaryWP[vehEnd+len(seamCrossings)/2] = true
	}
	// Mark central & factory-adjacent flags as primary paved highway hubs;
	// outer flank & high-overlook flags become secondary dirt-track spurs.
	for i, fl := range flagCells {
		wpIdx := hqEnd + i
		nearFac := false
		for _, fc := range facCells {
			if math.Hypot(float64(fl[0]-fc[0]), float64(fl[1]-fc[1])) <= 3.5 {
				nearFac = true
				break
			}
		}
		var latNorm float64
		if isHalfY {
			latNorm = math.Abs(float64(fl[0])/float64(maxInt(1, cols-1)) - 0.5)
		} else {
			latNorm = math.Abs(float64(fl[1])/float64(maxInt(1, rows-1)) - 0.5)
		}
		if nearFac || (latNorm <= 0.24 && (maxLvl < 2 || int(heights[fl[1]*cols+fl[0]]) < maxLvl)) {
			isPrimaryWP[wpIdx] = true
		}
	}

	var edges []graphEdge
	if len(waypoints) >= 2 {
		inTree := make([]bool, len(waypoints))
		inTree[0] = true

		// Stage 1: Connect all primary waypoints with paved highway '=' MST.
		for {
			bestA, bestB := -1, -1
			bestD := 1e9
			for i := 0; i < len(waypoints); i++ {
				if !inTree[i] {
					continue
				}
				for j := 0; j < len(waypoints); j++ {
					if inTree[j] || !isPrimaryWP[j] {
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
			edges = append(edges, graphEdge{a: bestA, b: bestB, roadChar: '='})
		}

		// Stage 2: Connect all remaining secondary waypoints (outer flanks, overlooks, vehicles, extra crossings) with dirt tracks 'd'.
		for {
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
			edges = append(edges, graphEdge{a: bestA, b: bestB, roadChar: 'd'})
		}

		// Stage 3: Add local flanking dirt-track loop edges between neighboring flags (never a giant
		// full-map top-to-bottom slash) and to the secondary seam crossing.
		if len(flagCells) >= 2 {
			hasEdge := func(u, v int) bool {
				for _, e := range edges {
					if (e.a == u && e.b == v) || (e.a == v && e.b == u) {
						return true
					}
				}
				return false
			}
			bestU, bestV := -1, -1
			bestLoopD := 1e9
			maxLoopSpan := float64(maxInt(cols, rows)) * 0.48
			for i := 0; i < len(flagCells); i++ {
				for j := i + 1; j < len(flagCells); j++ {
					u, v := hqEnd+i, hqEnd+j
					if hasEdge(u, v) {
						continue
					}
					d := math.Hypot(float64(flagCells[i][0]-flagCells[j][0]), float64(flagCells[i][1]-flagCells[j][1]))
					if d >= 3.5 && d <= maxLoopSpan && d < bestLoopD {
						bestLoopD = d
						bestU, bestV = u, v
					}
				}
			}
			if bestU >= 0 {
				edges = append(edges, graphEdge{
					a:        bestU,
					b:        bestV,
					roadChar: 'd',
				})
			}
			if len(seamCrossings) >= 2 {
				// Connect secondary crossing to its nearest flag rather than stretching across the map.
				secWP := vehEnd
				nearestFlag := hqEnd
				nearestD := 1e9
				for i, fl := range flagCells {
					d := math.Hypot(float64(fl[0]-waypoints[secWP][0]), float64(fl[1]-waypoints[secWP][1]))
					if d < nearestD {
						nearestD = d
						nearestFlag = hqEnd + i
					}
				}
				if !hasEdge(nearestFlag, secWP) {
					edges = append(edges, graphEdge{
						a:        nearestFlag,
						b:        secWP,
						roadChar: 'd',
					})
				}
			}
		}
	}

	// Carve paved highway backbone FIRST so '=' always takes precedence over 'd' at junctions.
	for _, e := range edges {
		if e.roadChar != '=' {
			continue
		}
		path := routeSketchPath(heights, features, backboneMask, cols, rows, waypoints[e.a], waypoints[e.b], margin, isHalfX)
		carveBackbonePath(heights, features, backboneMask, isMarkerCell, isMarkerPad, cols, rows, path, '=', p.CellSize <= 16)
	}
	for _, e := range edges {
		if e.roadChar == '=' {
			continue
		}
		path := routeSketchPath(heights, features, backboneMask, cols, rows, waypoints[e.a], waypoints[e.b], margin, isHalfX)
		carveBackbonePath(heights, features, backboneMask, isMarkerCell, isMarkerPad, cols, rows, path, e.roadChar, p.CellSize <= 16)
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

	// Build expanded keep-out mask around markers, roads, dirt tracks, ramps, and backbone corridors so
	// obstacles/water never pinch mandatory XL routes.
	keepOut := make([]bool, cols*rows)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			idx := r*cols + c
			f := features[idx]
			if backboneMask[idx] || f == '=' || f == 'd' || f == '/' || isMarkerCell[idx] {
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

	// 5. Populate Tactical Landmarks (u+c towns, w/t fortifications), Cohesive Forest Belts (f),
	// Organic Shore Wetlands (M/s/m) & Scorched Lava Margins (x), Rock/Boulders (r/b), and Hills (h).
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

	// 5a. Natural riverbank / lake shore wetlands (s, M, m) & volcanic scorched lava rims (x).
	for r := 1; r < rows-1; r++ {
		for c := 1; c < cols-1; c++ {
			idx := r*cols + c
			if features[idx] != '.' || isMarkerCell[idx] {
				continue
			}
			nearWater, nearLava := false, false
			for dr := -1; dr <= 1; dr++ {
				for dc := -1; dc <= 1; dc++ {
					nc, nr := c+dc, r+dr
					if nc >= 0 && nc < cols && nr >= 0 && nr < rows {
						nf := features[nr*cols+nc]
						if nf == '~' {
							nearWater = true
						} else if nf == 'L' {
							nearLava = true
						}
					}
				}
			}
			if nearLava {
				features[idx] = 'x'
				continue
			}
			if nearWater && heights[idx] <= 1 {
				shN := FBM2D((float64(c)+seedOffX)*scale*1.9, (float64(r)+seedOffY)*scale*1.9, p.Seed+631, 2)
				switch p.Biome {
				case "temperate", "zstyle":
					if shN > 0.12 {
						features[idx] = 'M'
					} else if shN < -0.18 {
						features[idx] = 's'
					} else {
						features[idx] = 'm'
					}
				case "desert":
					if shN > 0.25 {
						features[idx] = 'M'
					} else {
						features[idx] = 's'
					}
				case "arctic":
					if shN > 0.35 {
						features[idx] = 'm'
					}
				}
			}
		}
	}

	// 5b. Curated Mid-Map Ruined Town / Crossroads Clusters ('u' + concrete plaza 'c')
	// with purposeful nearby wall ('w') & tank-trap ('t') flanking cover.
	ruinZones := clampInt(int(math.Round(float64(cols*rows)/320.0*p.ObstacleDensity))+1, 1, 3)
	var townCenters [][2]int
	for rz := 0; rz < ruinZones; rz++ {
		bestC, bestR := -1, -1
		bestScore := -1e9
		for trial := 0; trial < 70; trial++ {
			c := 2 + randInt(maxInt(1, cols-4))
			r := 2 + randInt(maxInt(1, rows-4))
			if !canPlaceZone(c, r) || !isFlatInterior(c, r) {
				continue
			}
			// Prefer contested mid-map cells near a road ('=') junction for authentic crossroads towns.
			nearRoad := false
			for dr := -2; dr <= 2 && !nearRoad; dr++ {
				for dc := -2; dc <= 2 && !nearRoad; dc++ {
					nc, nr := c+dc, r+dr
					if nc >= 0 && nc < cols && nr >= 0 && nr < rows && features[nr*cols+nc] == '=' {
						nearRoad = true
					}
				}
			}
			var midBonus float64
			if isHalfX {
				midBonus = float64(c) / float64(cols) * 4.0
			} else if isHalfY {
				midBonus = float64(r) / float64(rows) * 4.0
			}
			spread := 6.0
			for _, tc := range townCenters {
				d := math.Hypot(float64(c-tc[0]), float64(r-tc[1]))
				if d < spread {
					spread = d
				}
			}
			score := spread + midBonus + nextRand()*1.5
			if nearRoad {
				score += 3.5
			}
			if score > bestScore {
				bestScore = score
				bestC, bestR = c, r
			}
		}
		if bestC < 0 {
			continue
		}
		features[bestR*cols+bestC] = 'u'
		townCenters = append(townCenters, [2]int{bestC, bestR})
		grown := 1
		for _, d := range [4][2]int{{1, 0}, {0, 1}, {-1, 0}, {0, -1}} {
			if grown >= 3 {
				break
			}
			nc, nr := bestC+d[0], bestR+d[1]
			if canPlaceZone(nc, nr) && isFlatInterior(nc, nr) && heights[nr*cols+nc] == heights[bestR*cols+bestC] {
				features[nr*cols+nc] = 'u'
				grown++
			}
		}
		// Add an adjacent concrete courtyard apron ('c') if an open flat cell touches the town.
		for _, d := range [4][2]int{{1, 1}, {-1, 1}, {1, -1}, {-1, -1}} {
			nc, nr := bestC+d[0], bestR+d[1]
			if canPlaceZone(nc, nr) && isFlatInterior(nc, nr) && heights[nr*cols+nc] == heights[bestR*cols+bestC] {
				features[nr*cols+nc] = 'c'
				break
			}
		}
	}

	// 5c. Chokepoint Defensive Walls ('w'): short 2-cell lines guarding town flanks & valley approaches.
	wallZones := clampInt(int(math.Round(float64(cols*rows)/360.0*p.ObstacleDensity))+1, 1, 4)
	for wz := 0; wz < wallZones; wz++ {
		placed := false
		// Try near town flanks first on the first wall placement.
		if wz < len(townCenters) {
			tc := townCenters[wz]
			for trial := 0; trial < 24 && !placed; trial++ {
				c := clampInt(tc[0]-3+randInt(7), 2, cols-3)
				r := clampInt(tc[1]-3+randInt(7), 2, rows-3)
				if !canPlaceZone(c, r) || !isFlatInterior(c, r) {
					continue
				}
				dc, dr := 0, 1
				if nextRand() < 0.5 {
					dc, dr = 1, 0
				}
				if canPlaceZone(c+dc, r+dr) && isFlatInterior(c+dc, r+dr) && heights[(r+dr)*cols+(c+dc)] == heights[r*cols+c] {
					features[r*cols+c] = 'w'
					features[(r+dr)*cols+(c+dc)] = 'w'
					placed = true
				}
			}
		}
		for trial := 0; trial < 50 && !placed; trial++ {
			c := 2 + randInt(maxInt(1, cols-4))
			r := 2 + randInt(maxInt(1, rows-4))
			if !canPlaceZone(c, r) || !isFlatInterior(c, r) {
				continue
			}
			dc, dr := 0, 1
			if nextRand() < 0.5 {
				dc, dr = 1, 0
			}
			if canPlaceZone(c+dc, r+dr) && isFlatInterior(c+dc, r+dr) && heights[(r+dr)*cols+(c+dc)] == heights[r*cols+c] {
				features[r*cols+c] = 'w'
				features[(r+dr)*cols+(c+dc)] = 'w'
				placed = true
			}
		}
	}

	// 5d. Anti-Tank Traps ('t'): short 1-2 cell lines guarding flanks & valley passes (strictly off keepOut roads!).
	trapZones := clampInt(int(math.Round(float64(cols*rows)/350.0*p.ObstacleDensity))+1, 1, 4)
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

	// 5e. Cohesive Curved Forest Belts ('f') hugging ridges and flanks (L/XL crushable shortcut corridors).
	forestMask := make([]bool, cols*rows)
	if p.ForestCoverage > 0.01 && p.Biome != "volcanic" {
		forestFreq := scale * 1.15
		forestThresh := 0.52 - p.ForestCoverage*1.85
		if p.Biome == "desert" {
			forestThresh += 0.34 // sparse oasis/ridge scrub only
		}
		for r := 1; r < rows-1; r++ {
			for c := 1; c < cols-1; c++ {
				if !canPlaceZone(c, r) {
					continue
				}
				idx := r*cols + c
				// Warp forest noise gently so belts sweep along curving ridges rather than forming blobs.
				fwx := FBM2D(float64(c)*scale*0.9, float64(r)*scale*0.9, p.Seed+683, 2) * 2.2
				fwy := FBM2D(float64(c)*scale*0.9+19.3, float64(r)*scale*0.9-11.7, p.Seed+691, 2) * 2.2
				mn := FBM2D((float64(c)+fwx+seedOffX*1.1)*forestFreq, (float64(r)+fwy+seedOffY*1.1)*forestFreq, p.Seed+701, 3)
				// Bias slightly toward flank & mid-ridge shoulders
				flankBias := 0.0
				if !isHalfY {
					lat := math.Abs(float64(r)/float64(maxInt(1, rows-1)) - 0.5)
					flankBias = (lat - 0.15) * 0.22
				}
				if mn+flankBias > forestThresh {
					forestMask[idx] = true
				}
			}
		}
		// One morphological cohesion pass: remove isolated 1-cell confetti, fill 3-neighbor pockets.
		smoothed := make([]bool, cols*rows)
		for r := 1; r < rows-1; r++ {
			for c := 1; c < cols-1; c++ {
				idx := r*cols + c
				if !canPlaceZone(c, r) {
					continue
				}
				nb := 0
				for _, d := range [4][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}} {
					if forestMask[(r+d[1])*cols+(c+d[0])] {
						nb++
					}
				}
				if forestMask[idx] {
					smoothed[idx] = nb >= 1
				} else {
					smoothed[idx] = nb >= 3
				}
			}
		}
		for i, isF := range smoothed {
			if isF {
				features[i] = 'f'
			}
		}
	}

	// 5f. Rock formations ('r'), Boulders ('b'), Hills ('h'), and Biome Surface Hints (m, M, s, n, x).
	for r := 1; r < rows-1; r++ {
		for c := 1; c < cols-1; c++ {
			if !canPlaceZone(c, r) {
				continue
			}
			idx := r*cols + c
			rockChance := 0.032 * p.ObstacleDensity
			boulderChance := 0.048 * p.ObstacleDensity
			if p.Biome == "desert" || p.Biome == "volcanic" {
				rockChance *= 1.45
				boulderChance *= 1.35
			}
			roll := nextRand()
			if isFlatInterior(c, r) && roll < rockChance {
				features[idx] = 'r'
				continue
			}
			if isFlatInterior(c, r) && roll < boulderChance {
				features[idx] = 'b'
				continue
			}

			// Rolling hills on higher plateaus & ridge shoulders
			hn := FBM2D(float64(c)*scale*1.7, float64(r)*scale*1.7, p.Seed+811, 2)
			if hn > 0.22 && heights[idx] >= 1 {
				features[idx] = 'h'
				continue
			}

			// Biome personality surface accents
			mn := FBM2D((float64(c)+seedOffX)*scale*1.3, (float64(r)+seedOffY)*scale*1.3, p.Seed+701, 3)
			switch p.Biome {
			case "temperate", "zstyle":
				if heights[idx] == 0 && mn > 0.20 {
					features[idx] = 'M'
				} else if heights[idx] == 0 && mn > 0.06 {
					features[idx] = 'm'
				} else if int(heights[idx]) >= maxLvl && maxLvl >= 3 && hn > 0.08 {
					features[idx] = 'n'
				}
			case "arctic":
				if heights[idx] == 0 && mn > 0.34 {
					features[idx] = 'm'
				}
			case "desert":
				if heights[idx] == 0 && mn < -0.22 {
					features[idx] = 's'
				}
			case "volcanic":
				if heights[idx] <= 1 && mn > 0.18 {
					features[idx] = 'x'
				}
			}
		}
	}

	// Guarantee at least a compact forest grove on temperate/arctic/zstyle maps if ForestCoverage > 0.
	if p.ForestCoverage > 0.05 && p.Biome != "volcanic" && p.Biome != "desert" {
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
	if resolved.Symmetry == mapfmt.SymmetryHybrid && resolved.CenterFraction > 0 {
		pkg.Meta.Parameters["centerFraction"] = resolved.CenterFraction
	}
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
			f := features[nIdx]
			if f == '=' || f == 'd' {
				step = 0.16
			} else {
				if backbone[nIdx] {
					step = 0.85
				}
				// Repel parallel 1-cell double-road ladders: prefer merging onto an existing road at a single T-junction.
				if nIdx != gIdx {
					for _, nd := range dirs {
						ax, ay := nx+nd[0], ny+nd[1]
						if (ax == cx && ay == cy) || ax < 0 || ax >= cols || ay < 0 || ay >= rows {
							continue
						}
						af := features[ay*cols+ax]
						if af == '=' || af == 'd' {
							step += 3.4
							break
						}
					}
				}
			}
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
// marks paved roads '=', dirt tracks 'd', or ramps '/', and widens narrow crossings on small (cell 16) maps.
func carveBackbonePath(heights []uint8, features []byte, backbone, isMarker, isMarkerPad []bool, cols, rows int, path [][2]int, roadChar byte, widenForSmallCell bool) {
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

		if roadChar == '=' {
			features[idx] = '='
		} else if roadChar == 'd' && features[idx] != '=' {
			features[idx] = 'd'
		} else if changesH && !isMarker[idx] && features[idx] != '=' && features[idx] != 'd' {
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
						if changesH && features[nIdx] != '=' && features[nIdx] != 'd' {
							features[nIdx] = '/'
						}
					} else if changesH && !isMarker[nIdx] && features[nIdx] != '=' && features[nIdx] != 'd' {
						features[nIdx] = '/'
					}
				}
			}
		}
	}
}

// carveOrganicWater carves either a meandering sinusoidal river (or lava fissure) with guaranteed
// wide dry land bridges, or a chain of organic curved bean-shaped valley lakes.
func carveOrganicWater(heights []uint8, features []byte, rawField []float64, cols, rows int, p GenerateParams, hazardChar byte, isHalfX, isHalfY bool, nextRand func() float64, randInt func(int) int) {
	maxCells := int(float64(cols*rows) * math.Min(0.20, p.WaterCoverage*1.30+0.03))
	if maxCells < 4 {
		return
	}
	waterCount := 0
	paintHazard := func(c, r int) {
		if c < 2 || c >= cols-1 || r < 2 || r >= rows-2 {
			return
		}
		if isHalfX && c >= cols-1 {
			return
		}
		if isHalfY && r >= rows-1 {
			return
		}
		idx := r*cols + c
		if features[idx] == hazardChar {
			return
		}
		// Keep rivers and lakes inside lowland/midland valleys (never sheer 3-level highland cliffs).
		if heights[idx] >= 2 {
			return
		}
		if waterCount >= maxCells {
			return
		}
		features[idx] = hazardChar
		heights[idx] = 0
		waterCount++
	}

	useMeanderingRiver := nextRand() < 0.62
	if p.Biome == "desert" {
		// Desert favors organic oasis lake pockets over long continuous rivers.
		useMeanderingRiver = nextRand() < 0.25
	}

	if useMeanderingRiver && !isHalfY && cols >= 10 && rows >= 14 {
		// Meandering sinusoidal river / lava fissure curving gracefully across the valley
		// (with a gentle diagonal drift so mirrored halves form organic V/S-shaped river valleys
		// rather than two straight parallel trenches), interrupted by 2-3 guaranteed wide dry crossings.
		startC := float64(cols) * (0.48 + 0.36*nextRand())
		endC := float64(cols) * (0.48 + 0.36*nextRand())
		if math.Abs(endC-startC) < float64(cols)*0.14 {
			if startC > float64(cols)*0.66 {
				endC = float64(cols) * 0.46
			} else {
				endC = float64(cols) * 0.84
			}
		}
		amp1 := math.Max(1.8, float64(cols)*0.16)
		amp2 := math.Max(0.8, float64(cols)*0.07)
		phase1 := nextRand() * math.Pi * 2.0
		phase2 := nextRand() * math.Pi * 2.0
		freq1 := (1.5 + nextRand()*1.0) * math.Pi / float64(rows)
		freq2 := (3.0 + nextRand()*1.2) * math.Pi / float64(rows)

		// Reserve 2 (small/medium) or 3 (large/huge) wide dry crossing bands along the river.
		var crossings []float64
		if rows >= 38 {
			crossings = []float64{float64(rows) * 0.24, float64(rows) * 0.50, float64(rows) * 0.76}
		} else {
			crossings = []float64{float64(rows) * 0.32, float64(rows) * 0.68}
		}
		crossHalf := 2.4
		if p.CellSize <= 16 {
			crossHalf = 3.0
		}

		// Optional lake cove bulge along one river bend.
		coveR := float64(rows) * (0.20 + 0.60*nextRand())
		for _, cr := range crossings {
			if math.Abs(coveR-cr) < crossHalf+2.5 {
				coveR = float64(rows) * 0.50
				if rows >= 38 {
					coveR = float64(rows) * 0.37
				}
			}
		}

		prevMidC := -1
		for r := 2; r < rows-2; r++ {
			fr := float64(r)
			inCrossing := false
			for _, cr := range crossings {
				if math.Abs(fr-cr) <= crossHalf {
					inCrossing = true
					break
				}
			}
			if inCrossing {
				prevMidC = -1
				continue
			}
			tRow := fr / float64(maxInt(1, rows-1))
			baseC := startC + (endC-startC)*tRow
			centerC := baseC + amp1*math.Sin(fr*freq1+phase1) + amp2*math.Sin(fr*freq2+phase2)
			halfW := 0.90 + 0.40*math.Sin(fr*freq2*0.7+phase1)
			if cols >= 20 {
				halfW += 0.30
			}
			// Widen gracefully into an organic cove around coveR
			if dCove := math.Abs(fr - coveR); dCove < 3.5 {
				halfW += (1.0 - dCove/3.5) * 1.15
			}
			c0 := int(math.Floor(centerC - halfW))
			c1 := int(math.Ceil(centerC + halfW))
			midC := int(math.Round(centerC))
			for c := c0; c <= c1; c++ {
				if math.Abs(float64(c)-centerC) <= halfW {
					// Stay out of elevated HQ backline
					if c >= maxInt(3, cols/3) {
						paintHazard(c, r)
					}
				}
			}
			// Ensure 4-connected flow across diagonal river bends so bilinear shores stay continuous (no pinched beads).
			if prevMidC >= 0 && prevMidC != midC {
				stepDir := 1
				if midC < prevMidC {
					stepDir = -1
				}
				for c := prevMidC; c != midC; c += stepDir {
					if c >= maxInt(3, cols/3) {
						paintHazard(c, r)
					}
				}
			}
			prevMidC = midC
		}
	} else {
		// Chain of 2-3 organic curved bean/crescent lakes nestled in valley lows.
		lakeCount := 2
		if cols*rows >= 700 {
			lakeCount = 3
		}
		for li := 0; li < lakeCount && waterCount < maxCells; li++ {
			// Spread lakes vertically (or horizontally for mirror-y) in the forward/mid valley.
			var centerC, centerR float64
			if isHalfY {
				centerC = float64(cols) * (float64(li)+0.5) / float64(lakeCount)
				centerR = float64(rows) * (0.50 + 0.28*nextRand())
			} else {
				centerC = float64(cols) * (0.48 + 0.34*nextRand())
				centerR = float64(rows) * ((float64(li)+0.5)/float64(lakeCount) + (nextRand()-0.5)*0.12)
			}
			// Nudge slightly toward lowest nearby rawField cell so lakes sit in natural valleys.
			bestC, bestR := int(centerC), int(centerR)
			bestVal := 1e9
			for dr := -2; dr <= 2; dr++ {
				for dc := -2; dc <= 2; dc++ {
					nc := clampInt(int(centerC)+dc, maxInt(3, cols/3), cols-3)
					nr := clampInt(int(centerR)+dr, 3, rows-4)
					if rawField[nr*cols+nc] < bestVal {
						bestVal = rawField[nr*cols+nc]
						bestC, bestR = nc, nr
					}
				}
			}
			// Paint a curved bean/crescent lake using rotated & bent elliptical coordinates.
			ang := nextRand() * math.Pi
			cosA, sinA := math.Cos(ang), math.Sin(ang)
			radA := 1.6 + 1.0*nextRand()
			radB := 1.1 + 0.6*nextRand()
			if cols >= 20 {
				radA += 1.0
				radB += 0.5
			}
			bend := (nextRand() - 0.5) * 0.45
			bound := int(math.Ceil(math.Max(radA, radB))) + 2
			for dr := -bound; dr <= bound; dr++ {
				for dc := -bound; dc <= bound; dc++ {
					lx := float64(dc)*cosA - float64(dr)*sinA
					ly := float64(dc)*sinA + float64(dr)*cosA
					ly -= bend * (lx * lx / math.Max(1.0, radA))
					if (lx*lx)/(radA*radA)+(ly*ly)/(radB*radB) <= 1.0 {
						paintHazard(bestC+dc, bestR+dr)
					}
				}
			}
		}
	}

	// Ensure at least a modest curved pond exists when WaterCoverage >= 0.08.
	if waterCount < 4 && p.WaterCoverage >= 0.08 {
		lakeC := clampInt(cols-3-randInt(maxInt(1, cols/4)), 3, cols-2)
		lakeR := clampInt(rows/3+randInt(maxInt(1, rows/3)), 4, rows-5)
		for dr := -1; dr <= 1; dr++ {
			for dc := -1; dc <= 1; dc++ {
				if dc*dc+dr*dr <= 1 || (dc == 1 && dr == 1) {
					paintHazard(lakeC+dc, lakeR+dr)
				}
			}
		}
	}
}

// buildTerritorySlots subdivides the usable authored area [c0..c1]x[r0..r1] (inside full half-grid
// cols x rows) into totalSlots clean axis-aligned rectangular territory slots.
func buildTerritorySlots(cols, rows, c0, c1, r0, r1, totalSlots int, nextRand func() float64) [][4]int {
	if totalSlots <= 1 || c1 <= c0 || r1 <= r0 {
		return [][4]int{{c0, maxInt(c0, c1), r0, maxInt(r0, r1)}}
	}

	// Prefer a regular gridCols x gridRows lattice whenever totalSlots factors with a sensible aspect ratio.
	bestGC, bestGR := 0, 0
	bestRatioScore := 1e9
	for gc := 1; gc <= totalSlots; gc++ {
		if totalSlots%gc != 0 {
			continue
		}
		gr := totalSlots / gc
		cellW := float64(cols) / float64(gc)
		cellH := float64(rows) / float64(gr)
		ratio := cellW / math.Max(1e-3, cellH)
		if ratio < 0.36 || ratio > 2.8 {
			continue
		}
		sc := math.Abs(math.Log(ratio))
		if sc < bestRatioScore {
			bestRatioScore = sc
			bestGC, bestGR = gc, gr
		}
	}

	clampSlot := func(x0, x1, y0, y1 float64) [4]int {
		sc0 := clampInt(int(math.Round(x0)), c0, c1)
		sc1 := clampInt(int(math.Round(x1))-1, sc0, c1)
		sr0 := clampInt(int(math.Round(y0)), r0, r1)
		sr1 := clampInt(int(math.Round(y1))-1, sr0, r1)
		return [4]int{sc0, sc1, sr0, sr1}
	}

	if bestGC > 0 && bestGR > 0 {
		uW := float64(c1 - c0 + 1)
		uH := float64(r1 - r0 + 1)
		xLines := make([]float64, bestGC+1)
		yLines := make([]float64, bestGR+1)
		for i := 0; i <= bestGC; i++ {
			xLines[i] = float64(c0) + uW*float64(i)/float64(bestGC)
			if i > 0 && i < bestGC && uW/float64(bestGC) >= 5.0 {
				xLines[i] += (nextRand() - 0.5) * 1.2
			}
		}
		for j := 0; j <= bestGR; j++ {
			yLines[j] = float64(r0) + uH*float64(j)/float64(bestGR)
			if j > 0 && j < bestGR && uH/float64(bestGR) >= 5.0 {
				yLines[j] += (nextRand() - 0.5) * 1.2
			}
		}
		out := make([][4]int, 0, totalSlots)
		for j := 0; j < bestGR; j++ {
			for i := 0; i < bestGC; i++ {
				out = append(out, clampSlot(xLines[i], xLines[i+1], yLines[j], yLines[j+1]))
			}
		}
		return out
	}

	// Balanced rectilinear BSP fallback for prime/irregular slot counts.
	type bspNode struct {
		x0, x1, y0, y1 float64
		count          int
	}
	queue := []bspNode{{float64(c0), float64(c1 + 1), float64(r0), float64(r1 + 1), totalSlots}}
	var out [][4]int
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		if cur.count <= 1 {
			out = append(out, clampSlot(cur.x0, cur.x1, cur.y0, cur.y1))
			continue
		}
		k1 := cur.count / 2
		k2 := cur.count - k1
		frac := float64(k1) / float64(cur.count)
		wSpan := cur.x1 - cur.x0
		hSpan := cur.y1 - cur.y0
		if wSpan >= hSpan {
			xm := cur.x0 + wSpan*frac
			queue = append(queue,
				bspNode{cur.x0, xm, cur.y0, cur.y1, k1},
				bspNode{xm, cur.x1, cur.y0, cur.y1, k2},
			)
		} else {
			ym := cur.y0 + hSpan*frac
			queue = append(queue,
				bspNode{cur.x0, cur.x1, cur.y0, ym, k1},
				bspNode{cur.x0, cur.x1, ym, cur.y1, k2},
			)
		}
	}
	return out
}

func smoothstep01(edge0, edge1, x float64) float64 {
	if edge1 <= edge0 {
		if x < edge0 {
			return 0
		}
		return 1
	}
	t := clampFloat((x-edge0)/(edge1-edge0), 0, 1)
	return t * t * (3 - 2*t)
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
