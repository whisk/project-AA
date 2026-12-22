package mapgen

import (
	"fmt"
	"math"
	"sort"
	"sync"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// GeneratorVersion is recorded in map.json.
const GeneratorVersion = "0.2.0-phase2"

// Surface IDs matching data/files/surfaces.json.
const (
	SurfGround   uint8 = 0
	SurfRoad     uint8 = 1
	SurfMud      uint8 = 2
	SurfSand     uint8 = 3
	SurfSnow     uint8 = 4
	SurfRock     uint8 = 5
	SurfRubble   uint8 = 6
	SurfWater    uint8 = 7
	SurfLava     uint8 = 8
	SurfGravelRoad uint8 = 9
	SurfMarsh    uint8 = 10
	SurfConcrete uint8 = 11
	SurfScorched    uint8 = 12
	SurfSwamp       uint8 = 13
	SurfScree       uint8 = 14
	SurfForestFloor uint8 = 15
)

// RefineConfig configures map generation, sketch refinement, validation, and fairness evaluation.
// When GameData is nil, DefaultRefineConfig and ResolvedGameData automatically use data.LoadEmbedded();
// callers and tests can attach a custom or mutated *data.GameData to re-evaluate or generate maps
// under any unit, surface, physics, obstacle, or economy configuration with zero global state lock-in.
type RefineConfig struct {
	Name             string
	Seed             int64
	LevelHeight      float64 // derived from GameData.Physics.HeightLevelUnits
	BaseHeight       float64 // height of level 0 above zero (2 * WaterLevel by default)
	WaterLevel       float64 // derived from GameData.Physics.WaterLevel
	MaxHeight        float64 // default mapfmt.DefaultMaxHeight (64.0)
	GentleMaxSlope   float64 // derived from GameData.Physics.GentleMaxSlope
	MaxSlope         float64 // derived from GameData.Physics.MaxSlope
	HomeSectorIncome float64 // derived from GameData.Economy.HomeSectorIncome
	SectorIncome     float64 // derived from GameData.Economy.SectorIncome
	RockHeight       float64 // derived from GameData.Obstacles["rock"].Height

	GameData *data.GameData  // optional live/custom GameData (nil => embedded GameData)
	Fairness *FairnessConfig // optional fairness scoring configuration (nil => DefaultFairnessConfig)
}

var (
	defaultGDOnce sync.Once
	defaultGD     *data.GameData
)

func defaultEmbeddedGameData() *data.GameData {
	defaultGDOnce.Do(func() {
		if gd, err := data.LoadEmbedded(); err == nil {
			defaultGD = gd
		}
	})
	return defaultGD
}

// ResolvedGameData returns cfg.GameData if explicitly provided, otherwise the embedded GameData.
func (cfg RefineConfig) ResolvedGameData() *data.GameData {
	if cfg.GameData != nil {
		return cfg.GameData
	}
	return defaultEmbeddedGameData()
}

// ResolvedFairnessConfig returns cfg.Fairness sanitized with defaults, or DefaultFairnessConfig().
func (cfg RefineConfig) ResolvedFairnessConfig() FairnessConfig {
	if cfg.Fairness != nil {
		return cfg.Fairness.withDefaults()
	}
	return DefaultFairnessConfig()
}

// RefineConfigFromGameData constructs a RefineConfig whose physics, slope, water, obstacle, and
// economy parameters are derived directly from gd (falling back to embedded GameData when gd is nil).
func RefineConfigFromGameData(name string, seed int64, gd *data.GameData) RefineConfig {
	if gd == nil {
		gd = defaultEmbeddedGameData()
	}
	cfg := RefineConfig{
		Name:      name,
		Seed:      seed,
		MaxHeight: mapfmt.DefaultMaxHeight,
		GameData:  gd,
	}
	if gd != nil {
		cfg.LevelHeight = gd.Physics.HeightLevelUnits
		cfg.WaterLevel = gd.Physics.WaterLevel
		cfg.BaseHeight = gd.Physics.WaterLevel * 2.0
		cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
		cfg.MaxSlope = gd.Physics.MaxSlope
		cfg.HomeSectorIncome = gd.Economy.HomeSectorIncome
		cfg.SectorIncome = gd.Economy.SectorIncome
		if rock, ok := gd.Obstacles.Obstacles["rock"]; ok && rock.Height > 0 {
			cfg.RockHeight = rock.Height
		}
	}
	if cfg.LevelHeight <= 0 {
		cfg.LevelHeight = 6.0
	}
	if cfg.WaterLevel <= 0 {
		cfg.WaterLevel = 2.0
	}
	if cfg.BaseHeight <= 0 {
		cfg.BaseHeight = cfg.WaterLevel * 2.0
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
		cfg.SectorIncome = 3.5
	}
	if cfg.RockHeight <= 0 {
		cfg.RockHeight = 8.0
	}
	return cfg
}

// DefaultRefineConfig returns standard refiner parameters populated directly from embedded GameData.
func DefaultRefineConfig(name string, seed int64) RefineConfig {
	return RefineConfigFromGameData(name, seed, nil)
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
	gd := cfg.ResolvedGameData()
	if cfg.LevelHeight <= 0 {
		if gd != nil && gd.Physics.HeightLevelUnits > 0 {
			cfg.LevelHeight = gd.Physics.HeightLevelUnits
		} else {
			cfg.LevelHeight = 6.0
		}
	}
	if exp.LevelHeight > 0 {
		cfg.LevelHeight = exp.LevelHeight
	}
	if cfg.WaterLevel <= 0 {
		if gd != nil && gd.Physics.WaterLevel > 0 {
			cfg.WaterLevel = gd.Physics.WaterLevel
		} else {
			cfg.WaterLevel = 2.0
		}
	}
	if cfg.BaseHeight <= 0 {
		cfg.BaseHeight = cfg.WaterLevel * 2.0
	}
	if cfg.MaxHeight <= 0 {
		cfg.MaxHeight = mapfmt.DefaultMaxHeight
	}
	if cfg.GentleMaxSlope <= 0 {
		if gd != nil && gd.Physics.GentleMaxSlope > 0 {
			cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
		} else {
			cfg.GentleMaxSlope = 0.30
		}
	}
	if cfg.MaxSlope <= 0 {
		if gd != nil && gd.Physics.MaxSlope > 0 {
			cfg.MaxSlope = gd.Physics.MaxSlope
		} else {
			cfg.MaxSlope = 0.65
		}
	}
	if cfg.HomeSectorIncome <= 0 {
		if gd != nil && gd.Economy.HomeSectorIncome > 0 {
			cfg.HomeSectorIncome = gd.Economy.HomeSectorIncome
		} else {
			cfg.HomeSectorIncome = 8.0
		}
	}
	if cfg.SectorIncome <= 0 {
		if gd != nil && gd.Economy.SectorIncome > 0 {
			cfg.SectorIncome = gd.Economy.SectorIncome
		} else {
			cfg.SectorIncome = 3.5
		}
	}
	if cfg.RockHeight <= 0 {
		if gd != nil {
			if rock, ok := gd.Obstacles.Obstacles["rock"]; ok && rock.Height > 0 {
				cfg.RockHeight = rock.Height
			}
		}
		if cfg.RockHeight <= 0 {
			cfg.RockHeight = 8.0
		}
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
	for r := 0; r < exp.Rows; r++ {
		for c := 0; c < exp.Cols; c++ {
			f := exp.FeatureAt(c, r)
			if f == 'B' || f == 'D' {
				rampCenters = append(rampCenters, cellCenter(c, r, exp.CellSize))
			}
		}
	}

	// Precompute spatial flattening fields around markers and ramps via bounding boxes
	// (mathematically identical to per-pixel loops, but O(M*R^2) instead of O(W*H*M)).
	markerWarpField := buildFlattenField(w, h, markerCenters, cs*0.75)
	rampWarpField := buildFlattenField(w, h, rampCenters, cs*0.90)
	markerBumpField := buildFlattenField(w, h, markerCenters, cs*0.65)
	rampBumpField := buildFlattenField(w, h, rampCenters, cs*0.85)

	// Step 1: Upsample heights with multi-octave symmetric domain warping so plateaus, ridges,
	// and shorelines curve organically instead of following boxy grid lines.
	rawH := make([]float64, w*h)
	isWaterPix := make([]bool, w*h)
	isLavaPix := make([]bool, w*h)
	hillMaskRaw := make([]float64, w*h)
	warpedFeat := make([]byte, w*h)

	warpT := vec.Clamp((cs-16.0)/16.0, 0, 1)
	macroWarpAmp := cs * vec.Lerp(0.22, 0.28, warpT)
	macroWarpFreq := 1.0 / (cs * 2.25)
	detailWarpAmp := cs * vec.Lerp(0.10, 0.14, warpT)
	detailWarpFreq := 1.0 / (cs * 0.90)
	maxWarpLen := cs * vec.Lerp(0.34, 0.42, warpT)

	hasHybridBox := exp.Symmetry == mapfmt.SymmetryHybrid && exp.CenterBox[2] > exp.CenterBox[0] && exp.CenterBox[3] > exp.CenterBox[1]
	hx0W := float64(exp.CenterBox[0]) * cs
	hy0W := float64(exp.CenterBox[1]) * cs
	hx1W := float64(exp.CenterBox[2]) * cs
	hy1W := float64(exp.CenterBox[3]) * cs

	for y := 0; y < h; y++ {
		fy := float64(y) + 0.5
		rowOff := y * w
		for x := 0; x < w; x++ {
			fx := float64(x) + 0.5
			idx := rowOff + x
			effSym := exp.Symmetry
			if hasHybridBox && (fx < hx0W || fx > hx1W || fy < hy0W || fy > hy1W) {
				effSym = mapfmt.SymmetryRot180
			}
			// Dampen warp smoothly near map borders, hybrid central frame, marker pads, and ramp centres.
			damp := borderDamp(fx, fy, w, h, cs*0.65)
			if hasHybridBox {
				// Dampen warp right along the 4 edges of CenterBox so border cliffs/moats align cleanly with ∂CenterBox
				// and the outer rot180 warp field transitions without a discontinuity into the asymmetric center.
				inX := fx >= hx0W-cs*0.65 && fx <= hx1W+cs*0.65
				inY := fy >= hy0W-cs*0.65 && fy <= hy1W+cs*0.65
				if inX && inY {
					dEdge := math.Min(
						math.Min(math.Abs(fx-hx0W), math.Abs(fx-hx1W)),
						math.Min(math.Abs(fy-hy0W), math.Abs(fy-hy1W)),
					)
					if (fx >= hx0W && fx <= hx1W) || (fy >= hy0W && fy <= hy1W) {
						damp *= vec.Smoothstep(0, cs*0.65, dEdge)
					}
				}
			}
			damp *= markerWarpField[idx]
			damp *= 0.15 + 0.85*rampWarpField[idx]

			// Evaluate warp smoothly with exact symmetry (for Rot180, an odd vector field
			// 0.5*(w(x,y) - w(W-x,H-y)) is C-infinity smooth across x=W/2 AND bit-exact rot180).
			var dx, dy float64
			if effSym == mapfmt.SymmetryRot180 {
				rawWarp := func(px, py float64) (float64, float64) {
					dxM := FBM2D(px*macroWarpFreq, py*macroWarpFreq, cfg.Seed+17, 3) * macroWarpAmp
					dyM := FBM2D(px*macroWarpFreq+31.7, py*macroWarpFreq-19.3, cfg.Seed+53, 3) * macroWarpAmp
					dxD := FBM2D((px+dxM*0.5)*detailWarpFreq+13.1, (py+dyM*0.5)*detailWarpFreq-7.9, cfg.Seed+89, 2) * detailWarpAmp
					dyD := FBM2D((px+dxM*0.5)*detailWarpFreq-23.4, (py+dyM*0.5)*detailWarpFreq+17.2, cfg.Seed+131, 2) * detailWarpAmp
					return dxM + dxD, dyM + dyD
				}
				rx1, ry1 := rawWarp(fx, fy)
				rx2, ry2 := rawWarp(float64(w)-fx, float64(h)-fy)
				dx = 0.5 * (rx1 - rx2) * damp
				dy = 0.5 * (ry1 - ry2) * damp
			} else {
				sx, sy := canonicalCoords(fx, fy, w, h, effSym)
				dxMacro := FBM2D(sx*macroWarpFreq, sy*macroWarpFreq, cfg.Seed+17, 3) * macroWarpAmp
				dyMacro := FBM2D(sx*macroWarpFreq+31.7, sy*macroWarpFreq-19.3, cfg.Seed+53, 3) * macroWarpAmp
				dxDetail := FBM2D((sx+dxMacro*0.5)*detailWarpFreq+13.1, (sy+dyMacro*0.5)*detailWarpFreq-7.9, cfg.Seed+89, 2) * detailWarpAmp
				dyDetail := FBM2D((sx+dxMacro*0.5)*detailWarpFreq-23.4, (sy+dyMacro*0.5)*detailWarpFreq+17.2, cfg.Seed+131, 2) * detailWarpAmp

				dx = (dxMacro + dxDetail) * damp
				dy = (dyMacro + dyDetail) * damp
				// Flip warp vector components for mirrored halves so geometry stays strictly symmetric.
				dx, dy = reflectWarp(dx, dy, fx, fy, w, h, effSym)
			}
			if wLen := math.Hypot(dx, dy); wLen > maxWarpLen {
				scale := maxWarpLen / wLen
				dx *= scale
				dy *= scale
			}

			wx := vec.Clamp(fx+dx, 0, float64(w)-0.001)
			wy := vec.Clamp(fy+dy, 0, float64(h)-0.001)

			// Bilinear-weighted contour sampling across the 4 surrounding sketch cell centers:
			// eliminates 90-degree Lego cell corners and turns staircases into smooth flowing curves,
			// while preserving crisp cliff levels without phantom intermediate shelves.
			gx := wx/cs - 0.5
			gy := wy/cs - 0.5
			c0 := int(math.Floor(gx))
			r0 := int(math.Floor(gy))
			tx := gx - float64(c0)
			ty := gy - float64(r0)
			cc0 := clampInt(c0, 0, exp.Cols-1)
			cc1 := clampInt(c0+1, 0, exp.Cols-1)
			rr0 := clampInt(r0, 0, exp.Rows-1)
			rr1 := clampInt(r0+1, 0, exp.Rows-1)

			wts := [4]float64{
				(1.0 - tx) * (1.0 - ty),
				tx * (1.0 - ty),
				(1.0 - tx) * ty,
				tx * ty,
			}
			corners := [4][2]int{
				{cc0, rr0}, {cc1, rr0}, {cc0, rr1}, {cc1, rr1},
			}

			var waterW, lavaW, hillW float64
			var dryLvls [4]uint8
			var dryWts [4]float64
			dryN := 0

			var hintChars [4]byte
			var hintWts [4]float64
			hintN := 0

			for k := 0; k < 4; k++ {
				wk := wts[k]
				f := exp.FeatureAt(corners[k][0], corners[k][1])
				switch f {
				case '~', 'B', 'D':
					waterW += wk
				case 'L':
					lavaW += wk
				default:
					if f == 'h' {
						hillW += wk
					}
					lvl := exp.HeightAt(corners[k][0], corners[k][1])
					found := false
					for j := 0; j < dryN; j++ {
						if dryLvls[j] == lvl {
							dryWts[j] += wk
							found = true
							break
						}
					}
					if !found {
						dryLvls[dryN] = lvl
						dryWts[dryN] = wk
						dryN++
					}
					if f == 'm' || f == 'M' || f == 's' || f == 'n' || f == 'c' || f == 'x' {
						hf := false
						for j := 0; j < hintN; j++ {
							if hintChars[j] == f {
								hintWts[j] += wk
								hf = true
								break
							}
						}
						if !hf {
							hintChars[hintN] = f
							hintWts[hintN] = wk
							hintN++
						}
					}
				}
			}

			if lavaW >= 0.50 {
				isLavaPix[idx] = true
				rawH[idx] = 0.4
				warpedFeat[idx] = 'L'
			} else if waterW >= 0.50 {
				isWaterPix[idx] = true
				rawH[idx] = 0.4
				warpedFeat[idx] = '~'
			} else {
				bestLvl := uint8(0)
				bestW := -1.0
				for j := 0; j < dryN; j++ {
					if dryWts[j] > bestW+1e-9 || (math.Abs(dryWts[j]-bestW) <= 1e-9 && dryLvls[j] > bestLvl) {
						bestW = dryWts[j]
						bestLvl = dryLvls[j]
					}
				}
				rawH[idx] = cfg.BaseHeight + float64(bestLvl)*cfg.LevelHeight

				bestHint := byte('.')
				bestHW := 0.45
				for j := 0; j < hintN; j++ {
					if hintWts[j] > bestHW+1e-9 || (math.Abs(hintWts[j]-bestHW) <= 1e-9 && hintChars[j] > bestHint) {
						bestHW = hintWts[j]
						bestHint = hintChars[j]
					}
				}
				warpedFeat[idx] = bestHint
			}
			hillMaskRaw[idx] = hillW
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

	// Step 3: Add deterministic multi-scale rolling hills, macro-undulation, shallow dells,
	// and organic bumps BEFORE solving ramps so the harmonic ramp solver seamlessly interpolates
	// undulating plateau rims with zero kinks.
	macroUndulFreq := 1.0 / (cs * 2.85)
	swellFreq := 1.0 / (cs * 1.50)
	bumpFreq := 1.0 / (cs * 0.75)
	hillFreq := 1.0 / (cs * 1.15)
	minDryHeight := cfg.WaterLevel + 0.65
	for y := 0; y < h; y++ {
		fy := float64(y) + 0.5
		rowOff := y * w
		for x := 0; x < w; x++ {
			idx := rowOff + x
			if isWaterPix[idx] || isLavaPix[idx] {
				continue
			}
			fx := float64(x) + 0.5
			// Keep marker pads and ramp openings calm so bases sit flat and ramp mouths stay clean.
			padFactor := markerBumpField[idx] * rampBumpField[idx]
			// Broad macro-undulation + medium swells + fine organic surface variation
			macro := symFBM2D(fx, fy, macroUndulFreq, -11.3, 23.7, cfg.Seed+197, 3, w, h, exp.Symmetry) * 1.25
			swell := symFBM2D(fx, fy, swellFreq, 19.1, -14.3, cfg.Seed+233, 3, w, h, exp.Symmetry) * 0.68
			bump := symFBM2D(fx, fy, bumpFreq, 0, 0, cfg.Seed+211, 2, w, h, exp.Symmetry) * 0.30
			n := vec.Clamp(macro+swell+bump, -1.65, 1.85) * padFactor
			if hw := hillWeight[idx]; hw > 0.001 {
				// Smooth rolling hill / foothill knoll relief in 'h' regions
				hill := symFBM2D(fx, fy, hillFreq, 7.1, 13.9, cfg.Seed+307, 3, w, h, exp.Symmetry) * 2.45
				n += hill * hw * padFactor
			}
			nh := heights[idx] + n
			if nh < minDryHeight && heights[idx] >= minDryHeight {
				nh = minDryHeight
			}
			heights[idx] = nh
		}
	}

	// Step 2b: Carve/relax smooth harmonic elliptic ramps across every cliff crossing marked with '/', '=', or 'd'.
	applyRamps(exp, rampAnchors, heights, cfg)

	// Step 4: Carve water and lava basins cleanly below WaterLevel with gently sloping banks.
	hasWater, hasLava := false, false
	isHazardPix := make([]bool, w*h)
	for i := range isHazardPix {
		if isWaterPix[i] {
			isHazardPix[i] = true
			hasWater = true
		} else if isLavaPix[i] {
			isHazardPix[i] = true
			hasLava = true
		}
	}
	var waterDist, lavaDist []int
	if hasWater || hasLava {
		applyWater(isHazardPix, heights, w, h, cfg.WaterLevel)
		if hasWater {
			waterDist = computeMaskManhattan(isWaterPix, w, h, 8)
		}
		if hasLava {
			lavaDist = computeMaskManhattan(isLavaPix, w, h, 9)
		}
	}

	// Step 5: Smooth Chaikin-curved paved road ('=') & dirt track ('d') networks with gentle graded beds.
	roadSegs := collectSmoothRoadSegments(exp, '=', 0)
	dirtRoadSegs := collectSmoothRoadSegments(exp, 'd', '=')
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	roadSurfMask := make([]bool, sw*sh)
	dirtRoadSurfMask := make([]bool, sw*sh)
	if len(roadSegs) > 0 {
		applyRoadBedAndMask(roadSegs, heights, isHazardPix, roadSurfMask, w, h, sw, sh, 3.05, 5.2, cfg)
	}
	if len(dirtRoadSegs) > 0 {
		applyRoadBedAndMask(dirtRoadSegs, heights, isHazardPix, dirtRoadSurfMask, w, h, sw, sh, 2.05, 3.6, cfg)
	}

	// Flatten marker pads so HQs, factories, flags, and abandoned vehicles rest on level ground.
	for _, m := range exp.Markers {
		mc := cellCenter(m.Col, m.Row, exp.CellSize)
		switch m.Kind {
		case mapfmt.MarkerHQ:
			flattenPad(heights, w, h, mc.X, mc.Y, 8.5, 13.0)
		case mapfmt.MarkerFactory:
			flattenPad(heights, w, h, mc.X, mc.Y, 7.0, 10.5)
		default:
			flattenPad(heights, w, h, mc.X, mc.Y, 6.5, 10.0)
		}
	}

	// Clamp to [0, MaxHeight] and convert to float32.
	heightsF32 := make([]float32, w*h)
	for i, v := range heights {
		heightsF32[i] = float32(vec.Clamp(v, 0, cfg.MaxHeight))
	}

	// Step 6: Build 2-unit surface grid (water, lava, paved & dirt roads, cliff rock,
	// sketch hints m/s/n/M/c/x, organic sandy/marsh shores, scorched lava margins, biome rules).
	baseSurf := biomeBaseSurface(exp.Biome)
	surfaces := make([]uint8, sw*sh)
	snowLine := cfg.BaseHeight + 3.6*cfg.LevelHeight
	snowNoiseFreq := 1.0 / (cs * 1.4)
	shoreNoiseFreq := 1.0 / (cs * 1.15)
	ashNoiseFreq := 1.0 / (cs * 0.90)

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
			if dirtRoadSurfMask[sIdx] && slope <= cfg.MaxSlope {
				surfaces[sIdx] = SurfGravelRoad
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
			case 'M':
				surfaces[sIdx] = SurfMarsh
				continue
			case 's':
				surfaces[sIdx] = SurfSand
				continue
			case 'n':
				surfaces[sIdx] = SurfSnow
				continue
			case 'c':
				surfaces[sIdx] = SurfConcrete
				continue
			case 'x':
				surfaces[sIdx] = SurfScorched
				continue
			}

			// Volcanic / lava margin: charred scorched-earth rim around lava fissures and pools.
			if lavaDist != nil && lavaDist[pIdx] > 0 && lavaDist[pIdx] <= 8 {
				ashN := symFBM2D(fx, fy, ashNoiseFreq, 5.7, -11.3, cfg.Seed+641, 2, w, h, exp.Symmetry) * 2.4
				if float64(lavaDist[pIdx]) <= 5.2+ashN {
					surfaces[sIdx] = SurfScorched
					continue
				}
			}

			// Organic shoreline fringes: natural sand beaches alternating with boggy marsh/mud wetlands.
			if waterDist != nil && waterDist[pIdx] > 0 && waterDist[pIdx] <= 7 && hVal < cfg.WaterLevel+3.2 && slope <= cfg.GentleMaxSlope {
				if exp.Biome == "temperate" || exp.Biome == "zstyle" {
					shN := symFBM2D(fx, fy, shoreNoiseFreq, -9.3, 14.7, cfg.Seed+613, 2, w, h, exp.Symmetry)
					if shN > 0.14 && hVal < cfg.WaterLevel+2.6 {
						surfaces[sIdx] = SurfMarsh
						continue
					}
					if shN > 0.02 && waterDist[pIdx] <= 3 && hVal < cfg.WaterLevel+2.4 {
						surfaces[sIdx] = SurfMud
						continue
					}
					if waterDist[pIdx] <= 5 {
						surfaces[sIdx] = SurfSand
						continue
					}
				} else if exp.Biome == "desert" {
					shN := symFBM2D(fx, fy, shoreNoiseFreq, -9.3, 14.7, cfg.Seed+613, 2, w, h, exp.Symmetry)
					if shN > 0.24 && waterDist[pIdx] <= 4 && hVal < cfg.WaterLevel+2.5 {
						surfaces[sIdx] = SurfMarsh
						continue
					}
					if waterDist[pIdx] <= 5 {
						surfaces[sIdx] = SurfSand
						continue
					}
				}
			}

			if (exp.Biome == "temperate" || exp.Biome == "zstyle") && hVal >= snowLine-1.5 {
				sn := symFBM2D(fx, fy, snowNoiseFreq, 0, 0, cfg.Seed+419, 2, w, h, exp.Symmetry) * 1.4
				if hVal+sn >= snowLine {
					surfaces[sIdx] = SurfSnow
					continue
				}
			}

			surfaces[sIdx] = baseSurf
		}
	}

	// Step 6b: Paint clean poured concrete aprons under every HQ (radius ~12u) and Factory (radius ~9u).
	paintBaseConcretePads(exp, heightsF32, surfaces, w, h, sw, sh, cfg)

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

	// Step 8: Build HQs, factories, flags, abandoned vehicles, and Planar Seam Graph sector borders.
	hqs, factories, sectors, abandoned, spots := buildMarkersAndSectors(exp, cfg)
	var centerSurfBox [4]int
	if hasHybridBox {
		sScale := exp.CellSize / mapfmt.SurfaceCellSize
		centerSurfBox = [4]int{
			exp.CenterBox[0] * sScale,
			exp.CenterBox[1] * sScale,
			exp.CenterBox[2] * sScale,
			exp.CenterBox[3] * sScale,
		}
	}
	sectorGrid := buildSectorBordersWithCenterBox(sectors, factories, heightsF32, surfaces, w, h, exp.Symmetry, centerSurfBox, cfg)

	// Expose real riverbed terrain on shallow wading reaches (<= MaxWadeDepth), keeping SurfWater ("deep_water") only in deep channels/lakes.
	fordMask := make([]bool, len(surfaces))
	for i := range fordMask {
		fordMask[i] = roadSurfMask[i] || dirtRoadSurfMask[i]
	}
	exposeShallowRiverbedSurfaces(heightsF32, surfaces, w, h, cfg.WaterLevel, exp.Biome, fordMask, cfg.ResolvedGameData())

	// Attach factories to their containing sector.
	for i := range factories {
		cx := clampInt(int(factories[i].Pos.X)/mapfmt.SurfaceCellSize, 0, sw-1)
		cy := clampInt(int(factories[i].Pos.Y)/mapfmt.SurfaceCellSize, 0, sh-1)
		sid := int(sectorGrid[cy*sw+cx])
		factories[i].SectorID = sid
		if sid >= 0 && sid < len(sectors) {
			sectors[sid].HasFactory = true
			sectors[sid].FactoryKind = factories[i].Kind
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
			// Road '=' or dirt track 'd' crossing between different height levels acts as a graded ramp.
			if f == '=' || f == 'd' {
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

func computeMaskManhattan(mask []bool, w, h, maxDist int) []int {
	dist := make([]int, w*h)
	for i, m := range mask {
		if m {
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

func applyWater(isWater []bool, heights []float64, w, h int, waterLevel float64) []int {
	// Distance transform (Manhattan) from water/lava pixels for smooth shoreline banks,
	// plus interior depth transform so deeper lake/river centers slope organically downward.
	const maxDist = 6
	const bankDist = 4
	dist := computeMaskManhattan(isWater, w, h, maxDist)

	// Interior distance from dry land for organic basin bathymetry.
	isDry := make([]bool, len(isWater))
	for i, iw := range isWater {
		isDry[i] = !iw
	}
	inDist := computeMaskManhattan(isDry, w, h, 8)

	for i, d := range dist {
		if d == 0 {
			depthT := vec.Clamp(float64(inDist[i])/6.0, 0, 1)
			target := waterLevel - vec.Lerp(0.85, 1.75, depthT)
			if heights[i] > target {
				heights[i] = target
			}
		} else if d <= bankDist {
			t := float64(d) / float64(bankDist)
			bankCap := vec.Lerp(waterLevel-0.55, heights[i], vec.Smoothstep(0, 1, t))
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

// collectSmoothRoadSegments traces connected polylines through cells of targetChar
// (optionally linking into orthogonally adjacent connectToChar junctions) and applies
// symmetric Chaikin corner-cutting subdivision so highways and dirt tracks sweep gracefully
// instead of stair-stepping on grid L-bends.
func collectSmoothRoadSegments(exp *mapfmt.Sketch, targetChar byte, connectToChar byte) []roadSegment {
	cols, rows := exp.Cols, exp.Rows
	n := cols * rows
	isTarget := make([]bool, n)
	hasAny := false
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			if exp.FeatureAt(c, r) == targetChar {
				isTarget[r*cols+c] = true
				hasAny = true
			}
		}
	}
	if !hasAny {
		return nil
	}

	// Build undirected graph over road cells (+ adjacent connectToChar junction anchors).
	adj := make([][]int, n)
	addEdge := func(u, v int) {
		for _, prev := range adj[u] {
			if prev == v {
				return
			}
		}
		adj[u] = append(adj[u], v)
		adj[v] = append(adj[v], u)
	}

	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			u := r*cols + c
			if !isTarget[u] {
				continue
			}
			// Cardinal neighbors (targetChar or connectToChar junction).
			for _, d := range [4][2]int{{1, 0}, {0, 1}, {-1, 0}, {0, -1}} {
				nc, nr := c+d[0], r+d[1]
				if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
					continue
				}
				v := nr*cols + nc
				if isTarget[v] {
					if u < v {
						addEdge(u, v)
					}
				} else if nf := exp.FeatureAt(nc, nr); nf == 'B' || nf == 'D' {
					addEdge(u, v)
				} else if connectToChar != 0 && exp.FeatureAt(nc, nr) == connectToChar {
					// Skip interior ladder rungs when a dirt track runs parallel beside a paved highway.
					p1c, p1r := c-d[1], r+d[0]
					p2c, p2r := c+d[1], r-d[0]
					p1Par := p1c >= 0 && p1c < cols && p1r >= 0 && p1r < rows && isTarget[p1r*cols+p1c] && exp.FeatureAt(nc-d[1], nr+d[0]) == connectToChar
					p2Par := p2c >= 0 && p2c < cols && p2r >= 0 && p2r < rows && isTarget[p2r*cols+p2c] && exp.FeatureAt(nc+d[1], nr-d[0]) == connectToChar
					if !(p1Par && p2Par) {
						addEdge(u, v)
					}
				}
			}
			// Diagonal neighbors only when neither shared cardinal neighbor is a target road cell.
			for _, d := range [2][2]int{{1, 1}, {-1, 1}} {
				nc, nr := c+d[0], r+d[1]
				if nc < 0 || nc >= cols || nr < 0 || nr >= rows {
					continue
				}
				v := nr*cols + nc
				if !isTarget[v] {
					continue
				}
				if isTarget[r*cols+nc] || isTarget[nr*cols+c] {
					continue
				}
				addEdge(u, v)
			}
		}
	}

	type edgeID struct{ u, v int }
	makeEdgeID := func(u, v int) edgeID {
		if u > v {
			u, v = v, u
		}
		return edgeID{u: u, v: v}
	}
	visitedEdge := make(map[edgeID]bool)
	var segs []roadSegment

	nodePos := func(idx int) vec.Vec2 {
		return cellCenter(idx%cols, idx/cols, exp.CellSize)
	}

	// Emit isolated single-cell road pads.
	for idx := 0; idx < n; idx++ {
		if isTarget[idx] && len(adj[idx]) == 0 {
			p := nodePos(idx)
			segs = append(segs, roadSegment{a: p, b: p})
		}
	}

	// 1. Trace every maximal open chain starting at a node with degree != 2.
	for start := 0; start < n; start++ {
		deg := len(adj[start])
		if deg == 0 || deg == 2 {
			continue
		}
		for _, nxt := range adj[start] {
			eid := makeEdgeID(start, nxt)
			if visitedEdge[eid] {
				continue
			}
			pts := []vec.Vec2{nodePos(start)}
			prev, cur := start, nxt
			for {
				visitedEdge[makeEdgeID(prev, cur)] = true
				pts = append(pts, nodePos(cur))
				if len(adj[cur]) != 2 || cur == start {
					break
				}
				nextNode := adj[cur][0]
				if nextNode == prev {
					nextNode = adj[cur][1]
				}
				if visitedEdge[makeEdgeID(cur, nextNode)] {
					break
				}
				prev, cur = cur, nextNode
			}
			smooth := chaikinOpen(pts, 2)
			for i := 0; i+1 < len(smooth); i++ {
				segs = append(segs, roadSegment{a: smooth[i], b: smooth[i+1]})
			}
		}
	}

	// 2. Trace any remaining pure degree-2 closed cycles.
	for start := 0; start < n; start++ {
		if len(adj[start]) != 2 {
			continue
		}
		for _, nxt := range adj[start] {
			eid := makeEdgeID(start, nxt)
			if visitedEdge[eid] {
				continue
			}
			var pts []vec.Vec2
			prev, cur := start, nxt
			pts = append(pts, nodePos(start))
			for {
				visitedEdge[makeEdgeID(prev, cur)] = true
				if cur == start {
					break
				}
				pts = append(pts, nodePos(cur))
				nextNode := adj[cur][0]
				if nextNode == prev {
					nextNode = adj[cur][1]
				}
				prev, cur = cur, nextNode
			}
			smooth := chaikinClosed(pts, 2)
			for i := 0; i < len(smooth); i++ {
				segs = append(segs, roadSegment{a: smooth[i], b: smooth[(i+1)%len(smooth)]})
			}
		}
	}

	return segs
}

// chaikinOpen performs reflection- and reversal-invariant Chaikin corner-cutting on an open polyline,
// keeping endpoints pinned so road junctions and dead ends meet cleanly.
func chaikinOpen(pts []vec.Vec2, passes int) []vec.Vec2 {
	if len(pts) < 3 {
		return pts
	}
	cur := pts
	for p := 0; p < passes; p++ {
		m := len(cur)
		next := make([]vec.Vec2, 0, m*2)
		next = append(next, cur[0])
		for i := 0; i < m-1; i++ {
			a, b := cur[i], cur[i+1]
			if i > 0 {
				next = append(next, a.Lerp(b, 0.25))
			}
			if i < m-2 {
				next = append(next, a.Lerp(b, 0.75))
			}
		}
		next = append(next, cur[m-1])
		cur = next
	}
	return cur
}

// chaikinClosed performs periodic Chaikin corner-cutting on a closed polyline loop.
func chaikinClosed(pts []vec.Vec2, passes int) []vec.Vec2 {
	if len(pts) < 3 {
		return pts
	}
	cur := pts
	for p := 0; p < passes; p++ {
		m := len(cur)
		next := make([]vec.Vec2, 0, m*2)
		for i := 0; i < m; i++ {
			a, b := cur[i], cur[(i+1)%m]
			next = append(next, a.Lerp(b, 0.25), a.Lerp(b, 0.75))
		}
		cur = next
	}
	return cur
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
func applyRoadBedAndMask(segs []roadSegment, heights []float64, isHazard []bool, roadSurfMask []bool, w, h, sw, sh int, roadHalfW, bedHalfW float64, cfg RefineConfig) {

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

// paintBaseConcretePads pours clean slightly chamfered/rounded concrete aprons under every HQ
// (~13u radius) and Factory (~10u radius) so military bases feel engineered and distinct.
func paintBaseConcretePads(exp *mapfmt.Sketch, heights []float32, surfaces []uint8, w, h, sw, sh int, cfg RefineConfig) {
	for _, m := range exp.Markers {
		pos := cellCenter(m.Col, m.Row, exp.CellSize)
		switch m.Kind {
		case mapfmt.MarkerHQ:
			paintRoundedRectSurface(surfaces, heights, w, h, sw, sh, pos, 13.5, 13.5, 3.5, 0, SurfConcrete, cfg, false)
		case mapfmt.MarkerFactory:
			paintRoundedRectSurface(surfaces, heights, w, h, sw, sh, pos, 10.0, 10.0, 2.6, 0, SurfConcrete, cfg, false)
		}
	}
}

// paintRoundedRectSurface paints an oriented rounded-rectangle pad onto the 2-unit surface grid,
// skipping water/lava hazards, cliffs, and optionally preserving existing roads.
func paintRoundedRectSurface(surfaces []uint8, heights []float32, w, h, sw, sh int, center vec.Vec2, halfW, halfH, cornerR, angle float64, surfID uint8, cfg RefineConfig, preserveRoads bool) {
	rBound := math.Hypot(halfW, halfH) + 2.0
	cx0 := clampInt(int(math.Floor(center.X-rBound))/mapfmt.SurfaceCellSize, 0, sw-1)
	cx1 := clampInt(int(math.Ceil(center.X+rBound))/mapfmt.SurfaceCellSize, 0, sw-1)
	cy0 := clampInt(int(math.Floor(center.Y-rBound))/mapfmt.SurfaceCellSize, 0, sh-1)
	cy1 := clampInt(int(math.Ceil(center.Y+rBound))/mapfmt.SurfaceCellSize, 0, sh-1)
	cosA, sinA := math.Cos(-angle), math.Sin(-angle)
	innerW := math.Max(0, halfW-cornerR)
	innerH := math.Max(0, halfH-cornerR)
	for cy := cy0; cy <= cy1; cy++ {
		wy := float64(cy*mapfmt.SurfaceCellSize) + 1.0
		dy := wy - center.Y
		for cx := cx0; cx <= cx1; cx++ {
			sIdx := cy*sw + cx
			sf := surfaces[sIdx]
			if sf == SurfWater || sf == SurfLava || sf == SurfRock {
				continue
			}
			if preserveRoads && (sf == SurfRoad || sf == SurfGravelRoad) {
				continue
			}
			wx := float64(cx*mapfmt.SurfaceCellSize) + 1.0
			dx := wx - center.X
			lx := dx*cosA - dy*sinA
			ly := dx*sinA + dy*cosA
			qx := math.Max(math.Abs(lx)-innerW, 0)
			qy := math.Max(math.Abs(ly)-innerH, 0)
			if math.Hypot(qx, qy) > cornerR {
				continue
			}
			ix := clampInt(int(wx), 0, w-1)
			iy := clampInt(int(wy), 0, h-1)
			if localMaxSlope(heights, w, h, ix, iy) > cfg.MaxSlope*0.85 {
				continue
			}
			surfaces[sIdx] = surfID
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
				pStart = vec.V2(float64(minC)*cs-5.0, midY)
				pEnd = vec.V2(float64(maxC+1)*cs+5.0, midY)
				angle = 0
			} else {
				midX := (float64(minC+maxC)*0.5 + 0.5) * cs
				pStart = vec.V2(midX, float64(minR)*cs-5.0)
				pEnd = vec.V2(midX, float64(maxR+1)*cs+5.0)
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
			sf := surfaces[cy*sw+cx]
			if sf == SurfRoad || sf == SurfGravelRoad {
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
				if sf == SurfWater || sf == SurfLava || sf == SurfRoad || sf == SurfGravelRoad || sf == SurfRock {
					continue
				}
				if pointInConvexPoly(vec.V2(float64(cx*mapfmt.SurfaceCellSize)+1.0, wy), poly) {
					surfaces[sIdx] = SurfRubble
				}
			}
		}
	}

	paintTownPlaza := func(comp [][2]int, zoneAngle float64) {
		padHalf := cs * 0.44
		padCorner := cs * 0.14
		compSet := make(map[[2]int]bool, len(comp))
		for _, cell := range comp {
			compSet[cell] = true
		}
		paintOne := func(center vec.Vec2, ang float64) {
			paintRoundedRectSurface(surfaces, heights, w, h, sw, sh, center, padHalf, padHalf, padCorner, ang, SurfConcrete, cfg, true)
			if exp.Symmetry != mapfmt.SymmetryNone {
				mPos := mirrorPoint(center, w, h, exp.Symmetry)
				mAng := mirrorAngle(ang, exp.Symmetry)
				paintRoundedRectSurface(surfaces, heights, w, h, sw, sh, mPos, padHalf, padHalf, padCorner, mAng, SurfConcrete, cfg, true)
			}
		}
		for _, cell := range comp {
			cc := cellCenter(cell[0], cell[1], exp.CellSize)
			paintOne(cc, zoneAngle)
			// Bridge adjacent ruin cells seamlessly into a continuous town plaza.
			for _, d := range [2][2]int{{1, 0}, {0, 1}} {
				nb := [2]int{cell[0] + d[0], cell[1] + d[1]}
				if compSet[nb] {
					mid := cc.Lerp(cellCenter(nb[0], nb[1], exp.CellSize), 0.5)
					paintOne(mid, zoneAngle)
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
			paintTownPlaza(comp, zoneAngle)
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
			Kind:       m.Subtype,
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

// symFBM2D evaluates FBM2D with exact continuous symmetry across the entire map.
// Unlike folding x > W/2 to (W-x, H-y) — which introduces a vertical jump seam along x = W/2
// under SymmetryRot180 — averaging f(x,y) and f(W-x,H-y) is C-infinity smooth everywhere
// and bit-exact under 180-degree rotation.
func symFBM2D(fx, fy, freq, offX, offY float64, seed int64, octaves, w, h int, sym mapfmt.Symmetry) float64 {
	if sym == mapfmt.SymmetryRot180 {
		fw, fh := float64(w), float64(h)
		v1 := FBM2D(fx*freq+offX, fy*freq+offY, seed, octaves)
		v2 := FBM2D((fw-fx)*freq+offX, (fh-fy)*freq+offY, seed, octaves)
		return 0.5 * (v1 + v2)
	}
	sx, sy := canonicalCoords(fx, fy, w, h, sym)
	return FBM2D(sx*freq+offX, sy*freq+offY, seed, octaves)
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
