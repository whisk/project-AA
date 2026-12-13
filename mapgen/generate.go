package mapgen

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"sync"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// GenerateParams configures direct continuous Graph-First procedural map generation.
// Start from DefaultGenerateParams(...) so 0.0 slider values (e.g. WaterAmount=0 or Humidity=0)
// are preserved verbatim as dry/sandy/flat settings rather than overwritten.
type GenerateParams struct {
	Preset string // "small", "medium", "large", "huge" (default "medium")
	Name   string // optional map name recorded in map.json
	Width  int    // optional override in world units (0 = from preset)
	Height int    // optional override in world units (0 = from preset)
	Biome  string // "abandoned_earth" (default), plus extensible future biome profiles
	Seed   int64  // deterministic master seed

	ZoneCount          int     // total zones 3..25 incl. 2 flagless HQ homes (0 = auto from preset)
	WaterAmount        float64 // 0..1 coverage of rivers/lakes (0 = completely dry)
	WaterStyle         string  // "auto", "rivers", "lakes", "mixed"
	MountainAmount     float64 // 0..1 coverage of hills/ridges/mountains
	MountainHeight     float64 // 0..1 vertical height & steepness (>=0.55 yields impassable rocky mountains)
	FeatureScale       float64 // 0..1 patch scale (0 = small scattered features, 1 = broad contiguous massifs/woods)
	TreeAmount         float64 // 0..1 woodlands, hedgerows, riparian groves & ruin overgrowth
	CityAmount         float64 // 0..1 building count & footprint of abandoned towns/compounds (independent of roads)
	RoadAmount         float64 // 0..1 road connectivity & paved quality (independent of cities)
	Humidity           float64 // 0..1 soil moisture (0 = sandy, 0.5 = green grass, 1 = marshes)
	WreckAmount        float64 // 0..1 historical battle scars (craters, tank traps, breached walls, BattleWrecks)
	EconomyRichness    float64 // 0..1 strategic richness scaling factories, claimable vehicles & artifact slots
	FactoryCount       int     // optional explicit neutral factory count (0 = auto from ZoneCount & EconomyRichness)
	CapturableVehicles int     // optional explicit neutral AbandonedVehicles (-1 = auto from size & EconomyRichness)
	ArtifactCount      int     // optional explicit artifact POI spot count (-1 = auto from size & EconomyRichness)
	CandidateBudget    int     // 0 = auto parallel tournament (5-15s M1 Pro budget); 1 = single fast candidate (tests)
}

type presetSpec struct {
	Width     int
	Height    int
	ZoneCount int
	FullK     int
	MacroN    int
}

var generatorPresets = map[string]presetSpec{
	"small": {
		Width:     512,
		Height:    512,
		ZoneCount: 6, // 2 HQ + 4 flag zones
		FullK:     6,
		MacroN:    24,
	},
	"medium": {
		Width:     1024,
		Height:    1024,
		ZoneCount: 11, // 2 HQ + 9 flag zones
		FullK:     6,
		MacroN:    28,
	},
	"large": {
		Width:     1536,
		Height:    1536,
		ZoneCount: 17, // 2 HQ + 15 flag zones
		FullK:     5,
		MacroN:    28,
	},
	"huge": {
		Width:     2048,
		Height:    1536,
		ZoneCount: 21, // 2 HQ + 19 flag zones
		FullK:     4,
		MacroN:    24,
	},
}

// DefaultGenerateParams returns balanced "Abandoned Earth" defaults for a given preset, biome, and seed,
// with all 0..1 generator sliders calibrated directly at the 0.50 midpoint.
func DefaultGenerateParams(preset, biome string, seed int64) GenerateParams {
	if preset == "" {
		preset = "medium"
	}
	if biome == "" {
		biome = "abandoned_earth"
	}
	return GenerateParams{
		Preset:             preset,
		Biome:              biome,
		Seed:               seed,
		WaterAmount:        0.50,
		WaterStyle:         "auto",
		MountainAmount:     0.50,
		MountainHeight:     0.50,
		FeatureScale:       0.50,
		TreeAmount:         0.50,
		CityAmount:         0.50,
		RoadAmount:         0.50,
		Humidity:           0.50,
		WreckAmount:        0.50,
		EconomyRichness:    0.50,
		CapturableVehicles: -1,
		ArtifactCount:      -1,
	}
}

func resolveGenerateParams(p GenerateParams) (GenerateParams, presetSpec, error) {
	if p.Preset == "" {
		p.Preset = "medium"
	}
	spec, ok := generatorPresets[p.Preset]
	if !ok {
		return p, spec, fmt.Errorf("unknown preset %q (want small, medium, large, or huge)", p.Preset)
	}
	if p.Width <= 0 {
		p.Width = spec.Width
	}
	if p.Height <= 0 {
		p.Height = spec.Height
	}
	if p.Width < 256 || p.Width > 2048 || p.Height < 256 || p.Height > 2048 {
		return p, spec, fmt.Errorf("map size %dx%d out of range [256..2048]", p.Width, p.Height)
	}
	if p.Width%2 != 0 || p.Height%2 != 0 {
		return p, spec, fmt.Errorf("map dimensions %dx%d must be even", p.Width, p.Height)
	}
	if p.Biome == "" {
		p.Biome = "abandoned_earth"
	}
	if p.WaterStyle == "" {
		p.WaterStyle = "auto"
	}
	switch p.WaterStyle {
	case "auto", "rivers", "lakes", "mixed":
	default:
		return p, spec, fmt.Errorf("unknown water style %q (want auto, rivers, lakes, or mixed)", p.WaterStyle)
	}

	// Clamp ZoneCount to [3..25] and sensible area ceiling so every zone fits compounds + XL roads cleanly.
	maxByArea := clampInt((p.Width*p.Height)/18000, 3, 25)
	if p.ZoneCount <= 0 {
		p.ZoneCount = minInt(spec.ZoneCount, maxByArea)
	} else {
		p.ZoneCount = clampInt(p.ZoneCount, 3, maxByArea)
	}

	p.WaterAmount = clampFloat(p.WaterAmount, 0, 1)
	p.MountainAmount = clampFloat(p.MountainAmount, 0, 1)
	p.MountainHeight = clampFloat(p.MountainHeight, 0, 1)
	p.FeatureScale = clampFloat(p.FeatureScale, 0, 1)
	p.TreeAmount = clampFloat(p.TreeAmount, 0, 1)
	p.CityAmount = clampFloat(p.CityAmount, 0, 1)
	p.RoadAmount = clampFloat(p.RoadAmount, 0, 1)
	p.Humidity = clampFloat(p.Humidity, 0, 1)
	p.WreckAmount = clampFloat(p.WreckAmount, 0, 1)
	p.EconomyRichness = clampFloat(p.EconomyRichness, 0, 1)
	if p.CapturableVehicles > 16 {
		p.CapturableVehicles = 16
	}
	if p.ArtifactCount > 12 {
		p.ArtifactCount = 12
	}
	if p.Name == "" {
		p.Name = fmt.Sprintf("%s_%s_%d", p.Preset, p.Biome, p.Seed)
	}
	return p, spec, nil
}

type macroCandidate struct {
	idx     int
	seed    int64
	zp      zonePartition
	gm      graphMetrics
	rngSeed uint64
}

type fullCandidateResult struct {
	idx            int
	pkg            *mapfmt.MapPackage
	issues         []ValidationIssue
	errCount       int
	fairness       realFairnessReport
	hiddenEnclaves int
	score          float64
}

type realFairnessReport struct {
	Score              float64
	FactoryParity      float64
	BlueFactories      int
	RedFactories       int
	ContestedFactories int
	HalfMismatch       int
	KindMismatch       int
	MaxFacRelDiff      float64
}

// GenerateMap runs the continuous Graph-First procedural pipeline with deterministic parallel
// candidate tournament selection and returns a validated full-resolution MapPackage.
func GenerateMap(rawParams GenerateParams, cfg RefineConfig) (*mapfmt.MapPackage, []ValidationIssue, error) {
	p, spec, err := resolveGenerateParams(rawParams)
	if err != nil {
		return nil, nil, err
	}
	if cfg.Name == "" {
		cfg.Name = p.Name
	}
	if cfg.Seed == 0 {
		cfg.Seed = p.Seed
	}
	if cfg.WaterLevel <= 0 {
		cfg.WaterLevel = 2.0
	}
	if cfg.BaseHeight <= 0 {
		cfg.BaseHeight = 4.0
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
		cfg.SectorIncome = 3.5
	}

	prof := resolveBiomeProfile(p.Biome)

	// Determine parallel tournament counts.
	macroN := spec.MacroN
	fullK := spec.FullK
	if p.CandidateBudget == 1 {
		macroN = 1
		fullK = 1
	} else if p.CandidateBudget > 1 {
		fullK = p.CandidateBudget
		macroN = maxInt(fullK*3, 12)
	}

	workers := runtime.GOMAXPROCS(0)
	if workers < 1 {
		workers = 1
	}

	// Tier 1: Fast parallel macro screening (Zone Partition + Graph Role Balance + Fairness).
	macros := make([]macroCandidate, macroN)
	runParallel(macroN, workers, func(i int) {
		cSeed := int64(hash2D(int64(i), 0x41a7d3, p.Seed))
		rng := newRNG(cSeed, 0x101)
		sk := buildMacroSkeleton(p, rng)
		zp := buildCadastralZones(p, sk, rng)
		gm := planZoneGraph(&zp, p, rng)
		macros[i] = macroCandidate{
			idx:     i,
			seed:    cSeed,
			zp:      zp,
			gm:      gm,
			rngSeed: rng.Uint64(),
		}
	})

	// Deterministically rank Tier-1 candidates by LayoutScore descending, tie-broken by idx.
	sort.Slice(macros, func(i, j int) bool {
		if math.Abs(macros[i].gm.LayoutScore-macros[j].gm.LayoutScore) > 1e-6 {
			return macros[i].gm.LayoutScore > macros[j].gm.LayoutScore
		}
		return macros[i].idx < macros[j].idx
	})

	// Tier 2: Synthesize the top fullK candidates at native 1u/2u resolution in parallel,
	// run full S..XL validation & real-terrain road travel-time fairness audit, and pick the best.
	if fullK > len(macros) {
		fullK = len(macros)
	}
	var best *fullCandidateResult

	evaluateBatch := func(batch []macroCandidate) {
		results := make([]fullCandidateResult, len(batch))
		runParallel(len(batch), minInt(workers, len(batch)), func(i int) {
			mc := batch[i]
			pkg, issues, encCnt := synthesizeCandidate(&mc, p, cfg, prof)
			errCnt := 0
			for _, iss := range issues {
				if iss.Severity == "error" {
					errCnt++
				}
			}
			realFair := evaluateRealTerrainFairness(pkg, cfg)
			score := 0.58*realFair.Score + 0.27*mc.gm.LayoutScore + 0.15*mc.gm.FairnessScore
			if errCnt > 0 {
				score -= 1000.0 * float64(errCnt)
			}
			// Factory balance is critical: reject candidates whose real-terrain factory halves
			// or factory types don't match between Blue and Red!
			if realFair.HalfMismatch > 0 {
				score -= 450.0 * float64(realFair.HalfMismatch)
			}
			if realFair.KindMismatch > 0 {
				score -= 220.0 * float64(realFair.KindMismatch)
			}
			results[i] = fullCandidateResult{
				idx:            mc.idx,
				pkg:            pkg,
				issues:         issues,
				errCount:       errCnt,
				fairness:       realFair,
				hiddenEnclaves: encCnt,
				score:          score,
			}
		})
		for i := range results {
			r := results[i]
			if best == nil || r.score > best.score+1e-6 || (math.Abs(r.score-best.score) <= 1e-6 && r.idx < best.idx) {
				cp := r
				best = &cp
			}
		}
	}

	evaluateBatch(macros[:fullK])
	// Fallback safety pass: if all top fullK candidates had a hard validation issue OR unbalanced
	// factory halves on the real terrain, evaluate an extra batch from the screened macro pool.
	if best != nil && (best.errCount > 0 || best.fairness.HalfMismatch > 0 || best.fairness.KindMismatch > 0) && fullK < len(macros) {
		extraEnd := minInt(len(macros), fullK+maxInt(6, fullK))
		evaluateBatch(macros[fullK:extraEnd])
	}

	if best == nil || best.pkg == nil {
		return nil, nil, fmt.Errorf("failed to synthesize any candidate map")
	}

	// Stamp canonical metadata and parameters.
	best.pkg.Meta.Name = p.Name
	best.pkg.Meta.Seed = p.Seed
	best.pkg.Meta.Biome = p.Biome
	best.pkg.Meta.GeneratorVersion = "0.3.1-graph-abandoned-earth"
	best.pkg.Meta.Parameters = map[string]any{
		"preset":             p.Preset,
		"biome":              p.Biome,
		"zoneCount":          len(best.pkg.Meta.Sectors),
		"waterAmount":        p.WaterAmount,
		"waterStyle":         p.WaterStyle,
		"mountainAmount":     p.MountainAmount,
		"mountainHeight":     p.MountainHeight,
		"featureScale":       p.FeatureScale,
		"treeAmount":         p.TreeAmount,
		"cityAmount":         p.CityAmount,
		"roadAmount":         p.RoadAmount,
		"humidity":           p.Humidity,
		"wreckAmount":        p.WreckAmount,
		"economyRichness":    p.EconomyRichness,
		"fairnessScore":      math.Round(best.fairness.Score*1000) / 1000,
		"factoryParity":      math.Round(best.fairness.FactoryParity*1000) / 1000,
		"blueFactories":      best.fairness.BlueFactories,
		"contestedFactories": best.fairness.ContestedFactories,
		"redFactories":       best.fairness.RedFactories,
		"hiddenEnclaves":     best.hiddenEnclaves,
		"abandonedVehicles":  len(best.pkg.Meta.AbandonedVehicles),
		"battleWrecks":       len(best.pkg.Meta.BattleWrecks),
	}

	return best.pkg, best.issues, nil
}

func synthesizeCandidate(mc *macroCandidate, p GenerateParams, cfg RefineConfig, prof BiomeProfile) (*mapfmt.MapPackage, []ValidationIssue, int) {
	// Deep-copy mutable slices of zonePartition so parallel evaluation never shares memory.
	zp := zonePartition{
		Zones:    append([]zoneNode(nil), mc.zp.Zones...),
		Edges:    append([]zoneEdge(nil), mc.zp.Edges...),
		Adj:      mc.zp.Adj,
		Skeleton: mc.zp.Skeleton,
	}
	rng := newRNG(mc.seed, mc.rngSeed^0x9f23b1)

	// Stage 3: Continuous European terrain, impassable mountains, rivers/lakes/fords & Humidity surfaces.
	tf := synthesizeTerrain(&zp, p, cfg, prof, rng)

	// Stage 4B: Spline road network routed around/over mountains & rivers, graded cleanly into heightmap.
	rn := buildRoadNetwork(&zp, tf, p, cfg, rng)

	// Stage 4A: Multi-building (1..8) zone compounds, HQs, Factories, Flags, and Artifact POI spots.
	sr := buildSettlements(&zp, mc.gm, tf, rn, p, cfg, rng)

	// Stage 5: Historical battlegrounds (WreckAmount), claimable vehicles & reclaiming vegetation.
	bf := populateBattlesAndFlora(&zp, mc.gm, tf, rn, sr, p, cfg, prof, rng)

	// Final height <-> water surface synchronization: guarantee SurfWater never appears on dry
	// land above waterLevel and submerged pixels are always marked SurfWater.
	syncWaterSurfaces(tf.Heights, tf.Surfaces, p.Width, p.Height, cfg.WaterLevel, prof)

	// Rasterize crisp hybrid H/V SectorGrid snapping gently to parallel rivers where appropriate.
	sectorGrid := rasterizeSectorGrid(&zp, p.Width, p.Height, tf.Heights, tf.Surfaces, cfg.MaxSlope)

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:              p.Name,
			Width:             p.Width,
			Height:            p.Height,
			MaxHeight:         cfg.MaxHeight,
			WaterLevel:        cfg.WaterLevel,
			Biome:             p.Biome,
			Seed:              p.Seed,
			GeneratorVersion:  "0.3.0-graph-abandoned-earth",
			Obstacles:         bf.Obstacles,
			Trees:             bf.Trees,
			Sectors:           sr.Sectors,
			HQs:               sr.HQs,
			Factories:         sr.Factories,
			AbandonedVehicles: bf.AbandonedVehicles,
			BattleWrecks:      bf.BattleWrecks,
			Spots:             sr.Spots,
		},
		Heights:    tf.Heights,
		Surfaces:   tf.Surfaces,
		SectorGrid: sectorGrid,
	}

	issues := Validate(pkg, nil, cfg)
	return pkg, issues, bf.HiddenEnclaves
}

// evaluateRealTerrainFairness runs fast 4u road-speed-weighted Dijkstra from HQ0 and HQ1
// over the actual synthesized heightmap, water, cliffs, roads, and obstacle footprints,
// auditing factory half-count/type parity and competitive travel-time expansion symmetry.
func evaluateRealTerrainFairness(pkg *mapfmt.MapPackage, cfg RefineConfig) realFairnessReport {
	if len(pkg.Meta.HQs) < 2 {
		return realFairnessReport{Score: 1.0, FactoryParity: 1.0}
	}
	var hq0, hq1 vec.Vec2
	for _, hq := range pkg.Meta.HQs {
		if hq.Player == 0 {
			hq0 = hq.Pos
		} else if hq.Player == 1 {
			hq1 = hq.Pos
		}
	}

	W, H := pkg.Meta.Width, pkg.Meta.Height
	sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
	const step = 4
	rw, rh := W/step, H/step
	costGrid := make([]float64, rw*rh)

	for ry := 0; ry < rh; ry++ {
		cy := clampInt(ry*2, 0, sh-1)
		for rx := 0; rx < rw; rx++ {
			cx := clampInt(rx*2, 0, sw-1)
			surf := pkg.Surfaces[cy*sw+cx]
			if surf == SurfWater || surf == SurfLava {
				costGrid[ry*rw+rx] = 1e6
				continue
			}
			if cellMaxSlope(pkg.Heights, W, H, cx*2, cy*2) > cfg.MaxSlope {
				costGrid[ry*rw+rx] = 1e6
				continue
			}
			switch surf {
			case SurfRoad:
				costGrid[ry*rw+rx] = 1.0 / 1.30
			case SurfDirtRoad:
				costGrid[ry*rw+rx] = 1.0 / 1.18
			case SurfConcrete:
				costGrid[ry*rw+rx] = 1.0 / 1.15
			case SurfMarsh:
				costGrid[ry*rw+rx] = 1.0 / 0.50
			case SurfSwamp:
				costGrid[ry*rw+rx] = 1.0 / 0.42
			case SurfMud:
				costGrid[ry*rw+rx] = 1.0 / 0.60
			case SurfSand:
				costGrid[ry*rw+rx] = 1.0 / 0.75
			case SurfRubble:
				costGrid[ry*rw+rx] = 1.0 / 0.70
			default:
				costGrid[ry*rw+rx] = 1.0
			}
		}
	}

	d0 := dijkstraRealGrid(costGrid, rw, rh, step, hq0)
	d1 := dijkstraRealGrid(costGrid, rw, rh, step, hq1)
	sampleD := func(grid []float64, pt vec.Vec2) float64 {
		rx := clampInt(int(pt.X)/step, 0, rw-1)
		ry := clampInt(int(pt.Y)/step, 0, rh-1)
		v := grid[ry*rw+rx]
		if v >= 1e5 {
			// Check 3x3 neighborhood if point landed on a quantized edge cell.
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					nx, ny := clampInt(rx+dx, 0, rw-1), clampInt(ry+dy, 0, rh-1)
					if grid[ny*rw+nx] < v {
						v = grid[ny*rw+nx]
					}
				}
			}
		}
		return v
	}

	const tau = 420.0
	var reach0, reach1 float64
	var fac0, fac1 []float64
	var flg0, flg1 []float64
	var rep realFairnessReport
	blueVeh, redVeh, blueRob, redRob := 0, 0, 0, 0

	for _, sec := range pkg.Meta.Sectors {
		if !sec.HasFlag {
			continue
		}
		t0 := sampleD(d0, sec.FlagPos)
		t1 := sampleD(d1, sec.FlagPos)
		if t0 >= 1e5 || t1 >= 1e5 {
			return realFairnessReport{Score: 0.0, HalfMismatch: 1}
		}
		val := 1.0
		if sec.HasFactory {
			val = 2.8
			ft0 := sampleD(d0, sec.FactoryPos)
			ft1 := sampleD(d1, sec.FactoryPos)
			if ft0 >= 1e5 {
				ft0 = t0
			}
			if ft1 >= 1e5 {
				ft1 = t1
			}
			fac0 = append(fac0, ft0)
			fac1 = append(fac1, ft1)
			if ft0 < ft1*0.92 {
				rep.BlueFactories++
				if sec.FactoryKind == "robot" {
					blueRob++
				} else {
					blueVeh++
				}
			} else if ft1 < ft0*0.92 {
				rep.RedFactories++
				if sec.FactoryKind == "robot" {
					redRob++
				} else {
					redVeh++
				}
			} else {
				rep.ContestedFactories++
			}
		}
		flg0 = append(flg0, t0)
		flg1 = append(flg1, t1)
		reach0 += val * math.Exp(-t0/tau)
		reach1 += val * math.Exp(-t1/tau)
	}

	rep.HalfMismatch = absInt(rep.BlueFactories - rep.RedFactories)
	rep.KindMismatch = absInt(blueVeh-redVeh) + absInt(blueRob-redRob)

	reachParity := 1.0 - math.Abs(reach0-reach1)/math.Max(1e-6, reach0+reach1)*2.4
	sort.Float64s(fac0)
	sort.Float64s(fac1)
	facParity := 1.0
	if len(fac0) > 0 && len(fac1) > 0 {
		var sd, sb float64
		for i := 0; i < len(fac0); i++ {
			diff := math.Abs(fac0[i] - fac1[i])
			base := 0.5*(fac0[i]+fac1[i]) + 80.0
			sd += diff
			sb += base
			if r := diff / base; r > rep.MaxFacRelDiff {
				rep.MaxFacRelDiff = r
			}
		}
		facParity = 1.0 - (sd/sb)*2.8 - math.Max(0, rep.MaxFacRelDiff-0.14)*1.6
	}
	rep.FactoryParity = vec.Clamp(facParity, 0, 1)

	sort.Float64s(flg0)
	sort.Float64s(flg1)
	flgParity := 1.0
	if len(flg0) > 0 {
		k := minInt(3, len(flg0))
		var sd, sb float64
		for i := 0; i < k; i++ {
			sd += math.Abs(flg0[i] - flg1[i])
			sb += 0.5*(flg0[i]+flg1[i]) + 80.0
		}
		flgParity = 1.0 - (sd/sb)*2.4
	}

	rep.Score = vec.Clamp(0.32*vec.Clamp(reachParity, 0, 1)+0.50*rep.FactoryParity+0.18*vec.Clamp(flgParity, 0, 1), 0, 1)
	return rep
}

func dijkstraRealGrid(costGrid []float64, rw, rh, step int, start vec.Vec2) []float64 {
	total := rw * rh
	dist := make([]float64, total)
	for i := range dist {
		dist[i] = 1e9
	}
	sx := clampInt(int(start.X)/step, 0, rw-1)
	sy := clampInt(int(start.Y)/step, 0, rh-1)
	sIdx := sy*rw + sx
	dist[sIdx] = 0

	var heap astarMinHeap
	heap.push(astarNode{state: int32(sIdx), g: 0, f: 0})

	dirs := [8][2]int{{1, 0}, {-1, 0}, {0, 1}, {0, -1}, {1, 1}, {1, -1}, {-1, 1}, {-1, -1}}
	dirStep := [8]float64{float64(step), float64(step), float64(step), float64(step), float64(step) * 1.41421356, float64(step) * 1.41421356, float64(step) * 1.41421356, float64(step) * 1.41421356}

	for len(heap) > 0 {
		cur := heap.pop()
		ci := int(cur.state)
		if cur.g > dist[ci]+1e-6 {
			continue
		}
		cx, cy := ci%rw, ci/rw
		for di, d := range dirs {
			nx, ny := cx+d[0], cy+d[1]
			if nx < 0 || nx >= rw || ny < 0 || ny >= rh {
				continue
			}
			ni := ny*rw + nx
			c := costGrid[ni]
			if c >= 1e5 {
				continue
			}
			nd := cur.g + dirStep[di]*c
			if nd < dist[ni] {
				dist[ni] = nd
				heap.push(astarNode{state: int32(ni), g: nd, f: nd})
			}
		}
	}
	return dist
}

func runParallel(n, workers int, fn func(i int)) {
	if n <= 1 || workers <= 1 {
		for i := 0; i < n; i++ {
			fn(i)
		}
		return
	}
	if workers > n {
		workers = n
	}
	jobs := make(chan int, n)
	for i := 0; i < n; i++ {
		jobs <- i
	}
	close(jobs)

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for idx := range jobs {
				fn(idx)
			}
		}()
	}
	wg.Wait()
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
