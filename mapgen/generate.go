package mapgen

import (
	"flag"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

// GenerateParams configures direct continuous procedural map generation for both
// "geomorph" (FastScape geomorphology) and "classic" (Graph-First) generators.
// Start from DefaultGenerateParams(...) so 0.0 slider values (e.g. WaterAmount=0 or Humidity=0)
// are preserved verbatim as dry/sandy/flat settings rather than overwritten.
type GenerateParams struct {
	Generator string // "geomorph" | "classic"
	Preset    string // "small", "medium", "large", "huge" (default "medium")
	Name      string // optional map name recorded in map.json
	Width     int    // optional override in world units (0 = from preset)
	Height    int    // optional override in world units (0 = from preset)
	Biome     string // "abandoned_earth" (default), plus extensible future biome profiles
	Seed      int64  // deterministic master seed

	ZoneCount       int     // total zones 3..25 incl. 2 flagless HQ homes (0 = auto from preset)
	WaterAmount     float64 // 0..1 coverage of rivers/lakes/estuaries (0 = completely dry)
	WaterStyle      string  // "auto", "rivers", "lakes", "mixed", "estuary"
	MountainAmount  float64 // 0..1 horizontal footprint of hills/ridges/mountains
	MountainHeight  float64 // 0..1 vertical height & steepness (>=0.55 yields impassable rocky mountains)
	Erosion         float64 // 0..1 morphological dissection & floodplain width (geomorph)
	RockAmount      float64 // 0..1 rockiness (0.50 = normal temperate ~3-6%, 0.85-1.0 = rugged karst/rocky)
	FeatureScale    float64 // 0..1 patch scale (0 = small scattered features, 1 = broad contiguous massifs/woods)
	Vegetation      float64 // 0..1 unified flora (trees, forest_floor, bushes, reeds, hedgerows, overgrowth)
	CityAmount      float64 // 0..1 building count & footprint of abandoned towns/compounds (independent of roads)
	RoadAmount      float64 // 0..1 road connectivity & paved quality (independent of cities)
	Humidity        float64 // 0..1 soil moisture (0 = arid desert sand/scree/rock, 0.5 = green grass, 1 = marshes/swamps)
	WreckAmount     float64 // 0..1 battle remnants (0 = intact, 0.5 = normal, 1 = every zone + all buildings/bridges ruined)
	EconomyRichness float64 // 0..1 strategic richness scaling neutral factories & auto PowerupCount
	FactoryCount    int     // optional explicit neutral factory count (0 = auto from ZoneCount & EconomyRichness)
	PowerupCount    int     // optional explicit total powerups (-1 = auto, 0 = none, 1..28 = ~60% paired vehicles + ~40% artifacts)
	CandidateBudget int     // 0 = auto parallel tournament (5-15s M1 Pro budget); 1 = single fast candidate (tests)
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
		Generator:       "geomorph",
		Preset:          preset,
		Biome:           biome,
		Seed:            seed,
		WaterAmount:     0.50,
		WaterStyle:      "auto",
		MountainAmount:  0.50,
		MountainHeight:  0.50,
		Erosion:         0.50,
		RockAmount:      0.50,
		FeatureScale:    0.50,
		Vegetation:      0.50,
		CityAmount:      0.50,
		RoadAmount:      0.50,
		Humidity:        0.50,
		WreckAmount:     0.50,
		EconomyRichness: 0.50,
		PowerupCount:    -1,
	}
}

// BindFlags registers all GenerateParams fields onto fs with strict 1:1 PascalCase <-> kebab-case
// naming prefixed by prefix ("" for cmd/mapgen, "map-" for cmd/rts).
func (p *GenerateParams) BindFlags(fs *flag.FlagSet, prefix string) {
	f := func(name string) string { return prefix + name }
	fs.StringVar(&p.Generator, f("generator"), p.Generator, "procedural generator: geomorph | classic")
	fs.StringVar(&p.Preset, f("preset"), p.Preset, "map preset: small (512x512) | medium (1024x1024) | large (1536x1536) | huge (2048x1536)")
	fs.StringVar(&p.Name, f("name"), p.Name, "optional map name recorded in map.json")
	fs.IntVar(&p.Width, f("width"), p.Width, "optional world-unit map width override (even 256..2048, 0 = preset)")
	fs.IntVar(&p.Height, f("height"), p.Height, "optional world-unit map height override (even 256..2048, 0 = preset)")
	fs.StringVar(&p.Biome, f("biome"), p.Biome, "map biome: abandoned_earth (default), temperate, desert, arctic, volcanic")
	fs.Int64Var(&p.Seed, f("seed"), p.Seed, "deterministic map generation RNG seed")
	fs.IntVar(&p.ZoneCount, f("zone-count"), p.ZoneCount, "total zone count 3..25 incl. 2 HQ homes (0 = preset default)")
	fs.Float64Var(&p.WaterAmount, f("water-amount"), p.WaterAmount, "water coverage 0..1 (0 = completely dry)")
	fs.StringVar(&p.WaterStyle, f("water-style"), p.WaterStyle, "water style: auto | rivers | lakes | mixed | estuary")
	fs.Float64Var(&p.MountainAmount, f("mountain-amount"), p.MountainAmount, "horizontal mountain/hill footprint 0..1")
	fs.Float64Var(&p.MountainHeight, f("mountain-height"), p.MountainHeight, "mountain vertical height & impassability 0..1")
	fs.Float64Var(&p.Erosion, f("erosion"), p.Erosion, "fluvial erosion dissection & floodplain width 0..1 (geomorph)")
	fs.Float64Var(&p.RockAmount, f("rock-amount"), p.RockAmount, "rockiness & boulder density 0..1 (0.50 = normal temperate)")
	fs.Float64Var(&p.FeatureScale, f("feature-scale"), p.FeatureScale, "spatial wavelength of landscape & forest patches 0..1")
	fs.Float64Var(&p.Vegetation, f("vegetation"), p.Vegetation, "unified flora density 0..1 (trees, bushes, reeds, overgrowth)")
	fs.Float64Var(&p.CityAmount, f("city-amount"), p.CityAmount, "abandoned town & industrial building density 0..1")
	fs.Float64Var(&p.RoadAmount, f("road-amount"), p.RoadAmount, "road network loop density & paved ratio 0..1")
	fs.Float64Var(&p.Humidity, f("humidity"), p.Humidity, "soil humidity 0..1 (0 = arid desert, 0.5 = green grass, 1 = marsh/swamp)")
	fs.Float64Var(&p.WreckAmount, f("wreck-amount"), p.WreckAmount, "battle devastation 0..1 (0 = intact, 0.5 = normal, 1 = all ruined)")
	fs.Float64Var(&p.EconomyRichness, f("economy-richness"), p.EconomyRichness, "strategic richness 0..1 (scales factories & auto powerups)")
	fs.IntVar(&p.FactoryCount, f("factory-count"), p.FactoryCount, "explicit neutral factory count override (0 = auto)")
	fs.IntVar(&p.PowerupCount, f("powerup-count"), p.PowerupCount, "total powerups override (-1 = auto, 0 = none, 1..28)")
	fs.IntVar(&p.CandidateBudget, f("candidate-budget"), p.CandidateBudget, "parallel tournament candidate budget (0 = auto, 1 = single fast)")
}

// CanonicalSpec formats a deterministic single-token replay spec `random:preset:biome:generator[?k=v&...]`
// encoding any non-default parameter overrides using canonical kebab-case keys.
func (p GenerateParams) CanonicalSpec() string {
	gen := p.Generator
	if gen == "" {
		gen = "geomorph"
	}
	preset := p.Preset
	if preset == "" {
		preset = "medium"
	}
	biome := p.Biome
	if biome == "" {
		biome = "abandoned_earth"
	}
	base := fmt.Sprintf("random:%s:%s:%s", preset, biome, gen)
	var kv []string
	addF := func(k string, v, def float64) {
		if math.Abs(v-def) > 1e-4 {
			kv = append(kv, fmt.Sprintf("%s=%s", k, strconv.FormatFloat(v, 'f', -1, 64)))
		}
	}
	addI := func(k string, v, def int) {
		if v != def {
			kv = append(kv, fmt.Sprintf("%s=%d", k, v))
		}
	}
	if p.Width > 0 {
		kv = append(kv, fmt.Sprintf("width=%d", p.Width))
	}
	if p.Height > 0 {
		kv = append(kv, fmt.Sprintf("height=%d", p.Height))
	}
	addI("zone-count", p.ZoneCount, 0)
	addF("water-amount", p.WaterAmount, 0.50)
	if p.WaterStyle != "" && p.WaterStyle != "auto" {
		kv = append(kv, "water-style="+p.WaterStyle)
	}
	addF("mountain-amount", p.MountainAmount, 0.50)
	addF("mountain-height", p.MountainHeight, 0.50)
	addF("erosion", p.Erosion, 0.50)
	addF("rock-amount", p.RockAmount, 0.50)
	addF("feature-scale", p.FeatureScale, 0.50)
	addF("vegetation", p.Vegetation, 0.50)
	addF("city-amount", p.CityAmount, 0.50)
	addF("road-amount", p.RoadAmount, 0.50)
	addF("humidity", p.Humidity, 0.50)
	addF("wreck-amount", p.WreckAmount, 0.50)
	addF("economy-richness", p.EconomyRichness, 0.50)
	addI("factory-count", p.FactoryCount, 0)
	addI("powerup-count", p.PowerupCount, -1)
	addI("candidate-budget", p.CandidateBudget, 0)
	if len(kv) == 0 {
		return base
	}
	return base + "?" + strings.Join(kv, "&")
}

// ApplySpecQuery parses canonical kebab-case query parameters (`?water-amount=0.7&erosion=0.65`)
// into p. Used by ./rts for inline random:... specs and deterministic -replay reproduction.
func (p *GenerateParams) ApplySpecQuery(query string) error {
	if strings.TrimSpace(query) == "" {
		return nil
	}
	for _, pair := range strings.Split(query, "&") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		eq := strings.IndexByte(pair, '=')
		if eq <= 0 {
			return fmt.Errorf("invalid random map query token %q", pair)
		}
		k := strings.ToLower(strings.TrimSpace(pair[:eq]))
		v := strings.TrimSpace(pair[eq+1:])
		parseF := func(dst *float64) error {
			f, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return fmt.Errorf("invalid %s=%q: %w", k, v, err)
			}
			*dst = f
			return nil
		}
		parseI := func(dst *int) error {
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("invalid %s=%q: %w", k, v, err)
			}
			*dst = n
			return nil
		}
		var err error
		switch k {
		case "generator":
			p.Generator = strings.ToLower(v)
		case "preset":
			p.Preset = strings.ToLower(v)
		case "biome":
			p.Biome = strings.ToLower(v)
		case "width":
			err = parseI(&p.Width)
		case "height":
			err = parseI(&p.Height)
		case "zone-count":
			err = parseI(&p.ZoneCount)
		case "water-amount":
			err = parseF(&p.WaterAmount)
		case "water-style":
			p.WaterStyle = strings.ToLower(v)
		case "mountain-amount":
			err = parseF(&p.MountainAmount)
		case "mountain-height":
			err = parseF(&p.MountainHeight)
		case "erosion":
			err = parseF(&p.Erosion)
		case "rock-amount":
			err = parseF(&p.RockAmount)
		case "feature-scale":
			err = parseF(&p.FeatureScale)
		case "vegetation":
			err = parseF(&p.Vegetation)
		case "city-amount":
			err = parseF(&p.CityAmount)
		case "road-amount":
			err = parseF(&p.RoadAmount)
		case "humidity":
			err = parseF(&p.Humidity)
		case "wreck-amount":
			err = parseF(&p.WreckAmount)
		case "economy-richness":
			err = parseF(&p.EconomyRichness)
		case "factory-count":
			err = parseI(&p.FactoryCount)
		case "powerup-count":
			err = parseI(&p.PowerupCount)
		case "candidate-budget":
			err = parseI(&p.CandidateBudget)
		default:
			return fmt.Errorf("unknown random map query parameter %q", k)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ResolvePowerupSplit splits PowerupCount (-1 = auto from map area/ZoneCount & EconomyRichness,
// 0 = none, 1..28 = explicit total) into ~60% capturable neutral vehicles (always rounded to even
// pairs for half-map symmetry when >= 2) and ~40% artifact POI spots.
func ResolvePowerupSplit(p GenerateParams) (vehicles, artifacts int) {
	total := p.PowerupCount
	if total == 0 {
		return 0, 0
	}
	if total < 0 {
		areaFactor := float64(p.Width*p.Height) / (1024.0 * 1024.0)
		baseVeh := (2.0 + 3.0*math.Sqrt(areaFactor)) * vec.Lerp(0.35, 1.65, p.EconomyRichness)
		baseArt := 0.0
		if p.EconomyRichness >= 0.15 {
			baseArt = (1.0 + float64(p.ZoneCount)*0.16) * vec.Lerp(0.4, 1.5, p.EconomyRichness)
		}
		total = clampInt(int(math.Round(baseVeh+baseArt)), 0, 28)
		if total == 0 {
			return 0, 0
		}
	} else {
		total = clampInt(total, 0, 28)
	}
	if total == 1 {
		return 0, 1
	}
	veh := int(math.Round(float64(total) * 0.60))
	if veh >= 2 && veh%2 == 1 {
		if veh+1 <= total {
			veh++
		} else {
			veh--
		}
	} else if veh == 1 && total >= 2 {
		veh = 2
	}
	veh = clampInt(veh, 0, minInt(16, total))
	art := clampInt(total-veh, 0, 12)
	return veh, art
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
	if p.Generator == "" {
		p.Generator = "geomorph"
	}
	switch strings.ToLower(strings.TrimSpace(p.Generator)) {
	case "classic", "geomorph":
		p.Generator = strings.ToLower(strings.TrimSpace(p.Generator))
	default:
		return p, spec, fmt.Errorf("unknown generator %q (want geomorph or classic)", p.Generator)
	}
	if p.Biome == "" {
		p.Biome = "abandoned_earth"
	}
	if p.WaterStyle == "" {
		p.WaterStyle = "auto"
	}
	switch p.WaterStyle {
	case "auto", "rivers", "lakes", "mixed", "estuary":
	default:
		return p, spec, fmt.Errorf("unknown water style %q (want auto, rivers, lakes, mixed, or estuary)", p.WaterStyle)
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
	p.Erosion = clampFloat(p.Erosion, 0, 1)
	p.RockAmount = clampFloat(p.RockAmount, 0, 1)
	p.FeatureScale = clampFloat(p.FeatureScale, 0, 1)
	p.Vegetation = clampFloat(p.Vegetation, 0, 1)
	p.CityAmount = clampFloat(p.CityAmount, 0, 1)
	p.RoadAmount = clampFloat(p.RoadAmount, 0, 1)
	p.Humidity = clampFloat(p.Humidity, 0, 1)
	p.WreckAmount = clampFloat(p.WreckAmount, 0, 1)
	p.EconomyRichness = clampFloat(p.EconomyRichness, 0, 1)
	if p.PowerupCount > 28 {
		p.PowerupCount = 28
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

	// Dispatch between the two completely independent generators ("geomorph" default vs "classic" frozen).
	if p.Generator == "geomorph" {
		return generateGeomorphMap(p, spec, cfg)
	}

	tStart := time.Now()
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
	t1Start := time.Now()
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
	tier1MS := float64(time.Since(t1Start).Microseconds()) / 1000.0

	// Deterministically rank Tier-1 candidates by LayoutScore descending, tie-broken by idx.
	sort.Slice(macros, func(i, j int) bool {
		if math.Abs(macros[i].gm.LayoutScore-macros[j].gm.LayoutScore) > 1e-6 {
			return macros[i].gm.LayoutScore > macros[j].gm.LayoutScore
		}
		return macros[i].idx < macros[j].idx
	})

	// Tier 2: Synthesize the top fullK candidates at native 1u/2u resolution in parallel,
	// run full S..XL validation & real-terrain road travel-time fairness audit, and pick the best.
	t2Start := time.Now()
	if fullK > len(macros) {
		fullK = len(macros)
	}
	var best *fullCandidateResult
	totalFullEvaluated := 0

	evaluateBatch := func(batch []macroCandidate) {
		totalFullEvaluated += len(batch)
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
	tier2MS := float64(time.Since(t2Start).Microseconds()) / 1000.0
	totalMS := float64(time.Since(tStart).Microseconds()) / 1000.0

	if best == nil || best.pkg == nil {
		return nil, nil, fmt.Errorf("failed to synthesize any candidate map")
	}

	// Stamp canonical metadata and parameters.
	best.pkg.Meta.Name = p.Name
	best.pkg.Meta.Seed = p.Seed
	best.pkg.Meta.Biome = p.Biome
	best.pkg.Meta.GeneratorVersion = "0.3.1-graph-abandoned-earth"
	classicTimings := MapgenTimings{
		TotalMS:         round2(totalMS),
		Tier1MS:         round2(tier1MS),
		Tier2MS:         round2(tier2MS),
		MacroCandidates: macroN,
		FullCandidates:  totalFullEvaluated,
		WinnerIndex:     best.idx,
		ValidationErrs:  best.errCount,
	}
	classicExtra := &MapgenFeatureCounts{
		HiddenEnclaves: best.hiddenEnclaves,
	}
	classicTele := ComputeMapgenTelemetry(best.pkg, p, cfg, classicTimings, best.fairness, classicExtra)
	best.pkg.Meta.Parameters = map[string]any{
		"generator":          p.Generator,
		"preset":             p.Preset,
		"biome":              p.Biome,
		"zoneCount":          len(best.pkg.Meta.Sectors),
		"waterAmount":        p.WaterAmount,
		"waterStyle":         p.WaterStyle,
		"mountainAmount":     p.MountainAmount,
		"mountainHeight":     p.MountainHeight,
		"erosion":            p.Erosion,
		"rockAmount":         p.RockAmount,
		"featureScale":       p.FeatureScale,
		"vegetation":         p.Vegetation,
		"cityAmount":         p.CityAmount,
		"roadAmount":         p.RoadAmount,
		"humidity":           p.Humidity,
		"wreckAmount":        p.WreckAmount,
		"economyRichness":    p.EconomyRichness,
		"powerupCount":       p.PowerupCount,
		"fairnessScore":      math.Round(best.fairness.Score*1000) / 1000,
		"factoryParity":      math.Round(best.fairness.FactoryParity*1000) / 1000,
		"blueFactories":      best.fairness.BlueFactories,
		"contestedFactories": best.fairness.ContestedFactories,
		"redFactories":       best.fairness.RedFactories,
		"hiddenEnclaves":     best.hiddenEnclaves,
		"abandonedVehicles":  len(best.pkg.Meta.AbandonedVehicles),
		"battleWrecks":       len(best.pkg.Meta.BattleWrecks),
		"mapgenTelemetry":    classicTele,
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

	wl := pkg.Meta.WaterLevel
	for ry := 0; ry < rh; ry++ {
		cy := clampInt(ry*2, 0, sh-1)
		for rx := 0; rx < rw; rx++ {
			cx := clampInt(rx*2, 0, sw-1)
			surf := pkg.Surfaces[cy*sw+cx]
			if surf == SurfLava {
				costGrid[ry*rw+rx] = 1e6
				continue
			}
			if surf == SurfWater {
				h := float64(pkg.Heights[clampInt(cy*2, 0, H-1)*W+clampInt(cx*2, 0, W-1)])
				if wl-h > 0.46 {
					costGrid[ry*rw+rx] = 1e6
					continue
				}
				// Shallow universal wading ford (slowed to wading speed)
				costGrid[ry*rw+rx] = 1.0 / 0.55
				continue
			}
			if cellMaxSlope(pkg.Heights, W, H, cx*2, cy*2) > cfg.MaxSlope {
				costGrid[ry*rw+rx] = 1e6
				continue
			}
			switch surf {
			case SurfRoad:
				costGrid[ry*rw+rx] = 1.0 / 1.30
			case SurfGravelRoad:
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
			case SurfScree:
				costGrid[ry*rw+rx] = 1.0 / 0.80
			case SurfForestFloor:
				costGrid[ry*rw+rx] = 1.0 / 0.90
			default:
				costGrid[ry*rw+rx] = 1.0
			}
		}
	}

	// Intact 3D bridge segments span water/ravines at road speed!
	for _, br := range pkg.Meta.Bridges {
		segCost := 1.0 / 1.30
		if br.Style == "country" {
			segCost = 1.0 / 1.18
		}
		for _, seg := range br.Segments {
			if seg.Destroyed {
				continue
			}
			halfW := seg.Width * 0.5
			if halfW <= 0 {
				halfW = br.Width * 0.5
			}
			halfL := seg.Length * 0.5
			if halfL <= 0 {
				halfL = 4.5
			}
			poly := makeRectPoly(seg.Pos, halfL+1.0, halfW+1.0, seg.Angle)
			r := math.Hypot(halfL+1.0, halfW+1.0) + float64(step)
			rx0 := clampInt(int(math.Floor(seg.Pos.X-r))/step, 0, rw-1)
			rx1 := clampInt(int(math.Ceil(seg.Pos.X+r))/step, 0, rw-1)
			ry0 := clampInt(int(math.Floor(seg.Pos.Y-r))/step, 0, rh-1)
			ry1 := clampInt(int(math.Ceil(seg.Pos.Y+r))/step, 0, rh-1)
			for ry := ry0; ry <= ry1; ry++ {
				wy := float64(ry*step) + 2.0
				for rx := rx0; rx <= rx1; rx++ {
					wx := float64(rx*step) + 2.0
					if pointInConvexPoly(vec.V2(wx, wy), poly) {
						costGrid[ry*rw+rx] = segCost
					}
				}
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
