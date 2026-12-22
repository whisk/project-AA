package mapgen

import (
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/whisk/project-aa/data"
)

// FairnessRegime defines one procedural generator parameter regime for multi-seed fairness benchmarking.
type FairnessRegime struct {
	Name      string
	Preset    string
	Configure func(p *GenerateParams)
}

// DefaultFairnessRegimes returns a comprehensive set of 12 diverse terrain, hydrology, road,
// urban, arid/wetland, economy, and powerup regimes for auditing generator fairness.
func DefaultFairnessRegimes() []FairnessRegime {
	return []FairnessRegime{
		{
			Name:   "baseline_med",
			Preset: "medium",
		},
		{
			Name:   "baseline_small",
			Preset: "small",
		},
		{
			Name:   "baseline_large",
			Preset: "large",
		},
		{
			Name:   "wet_rivers",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.WaterAmount = 0.82
				p.WaterStyle = "rivers"
				p.Humidity = 0.72
			},
		},
		{
			Name:   "coastal_estuary",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.WaterAmount = 0.78
				p.WaterStyle = "estuary"
				p.Humidity = 0.68
			},
		},
		{
			Name:   "contour_lakes",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.WaterAmount = 0.75
				p.WaterStyle = "lakes"
			},
		},
		{
			Name:   "alpine_mountains",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.MountainAmount = 0.85
				p.MountainHeight = 0.88
				p.RockAmount = 0.75
				p.Erosion = 0.45
			},
		},
		{
			Name:   "low_road_wilderness",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.RoadAmount = 0.12
				p.CityAmount = 0.15
				p.Vegetation = 0.85
				p.WaterAmount = 0.65
			},
		},
		{
			Name:   "dense_urban_grid",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.CityAmount = 0.88
				p.RoadAmount = 0.85
				p.ZoneCount = 14
			},
		},
		{
			Name:   "arid_karst_desert",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.Humidity = 0.08
				p.WaterAmount = 0.18
				p.RockAmount = 0.82
				p.MountainAmount = 0.65
			},
		},
		{
			Name:   "rich_econ_powerups",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.EconomyRichness = 0.90
				p.PowerupCount = 8
				p.ZoneCount = 15
			},
		},
		{
			Name:   "war_torn_ruined_bridges",
			Preset: "medium",
			Configure: func(p *GenerateParams) {
				p.WreckAmount = 1.0
				p.WaterAmount = 0.70
				p.RoadAmount = 0.60
			},
		},
	}
}

// FairnessSuiteConfig configures a parallel multi-seed, multi-regime fairness benchmark run.
// All unit speeds, wading depths, slopes, surface speeds, obstacle rules, and economy values
// are read dynamically from GameData (defaulting to data.LoadEmbedded() when nil).
type FairnessSuiteConfig struct {
	Generator       string
	PresetOverride  string // optional: override regime Preset when non-empty
	Regimes         []FairnessRegime
	SeedsPerRegime  int
	BaseSeed        int64
	CandidateBudget int
	Workers         int
	GameData        *data.GameData
	Fairness        *FairnessConfig
}

// FairnessMapResult records the audit outcome of a single generated map in a benchmark suite.
type FairnessMapResult struct {
	Regime         string         `json:"regime"`
	Preset         string         `json:"preset"`
	Seed           int64          `json:"seed"`
	Width          int            `json:"width"`
	Height         int            `json:"height"`
	GenMS          float64        `json:"genMs"`
	ValidationErrs int            `json:"validationErrors"`
	ValidationWarn int            `json:"validationWarnings"`
	Sectors        int            `json:"sectors"`
	Factories      int            `json:"factories"`
	Facilities     int            `json:"facilities"`
	Vehicles       int            `json:"abandonedVehicles"`
	Bridges        int            `json:"bridges"`
	Report         FairnessReport `json:"fairness"`
}

// FairnessRegimeSummary aggregates fairness statistics across all seeds in one regime.
type FairnessRegimeSummary struct {
	Regime             string  `json:"regime"`
	Preset             string  `json:"preset"`
	Count              int     `json:"count"`
	MeanScore          float64 `json:"meanScore"`
	P10Score           float64 `json:"p10Score"`
	P50Score           float64 `json:"p50Score"`
	MinScore           float64 `json:"minScore"`
	MeanFactoryParity  float64 `json:"meanFactoryParity"`
	MeanPowerParity    float64 `json:"meanPowerParity"`
	MeanReachParity    float64 `json:"meanReachParity"`
	MeanFlagParity     float64 `json:"meanFlagParity"`
	MeanSupportParity  float64 `json:"meanSupportParity"`
	MeanVehicleParity  float64 `json:"meanVehicleParity"`
	ValidationErrors   int     `json:"validationErrors"`
	HalfMismatches     int     `json:"halfMismatches"`
	KindMismatches     int     `json:"kindMismatches"`
	MeanGenMS          float64 `json:"meanGenMs"`
}

// FairnessBenchmarkSummary holds the full statistical report of RunFairnessBenchmark.
type FairnessBenchmarkSummary struct {
	Generator          string                  `json:"generator"`
	TotalMaps          int                     `json:"totalMaps"`
	WallSec            float64                 `json:"wallSec"`
	MeanScore          float64                 `json:"meanScore"`
	P10Score           float64                 `json:"p10Score"`
	P50Score           float64                 `json:"p50Score"`
	P90Score           float64                 `json:"p90Score"`
	MinScore           float64                 `json:"minScore"`
	MaxScore           float64                 `json:"maxScore"`
	PctGe85            float64                 `json:"pctGe85"`
	PctGe90            float64                 `json:"pctGe90"`
	PctGe95            float64                 `json:"pctGe95"`
	MeanFactoryParity  float64                 `json:"meanFactoryParity"`
	MeanPowerParity    float64                 `json:"meanPowerParity"`
	MeanReachParity    float64                 `json:"meanReachParity"`
	MeanFlagParity     float64                 `json:"meanFlagParity"`
	MeanSupportParity  float64                 `json:"meanSupportParity"`
	MeanVehicleParity  float64                 `json:"meanVehicleParity"`
	MeanHQSymmetry     float64                 `json:"meanHqSymmetry"`
	MeanHQTravelSec    float64                 `json:"meanHqTravelSec"`
	MeanMaxFacRelDiff  float64                 `json:"meanMaxFacRelDiff"`
	ValidationErrors   int                     `json:"validationErrors"`
	HalfMismatches     int                     `json:"halfMismatches"`
	KindMismatches     int                     `json:"kindMismatches"`
	Regimes            []FairnessRegimeSummary `json:"regimes"`
	WorstMaps          []FairnessMapResult     `json:"worstMaps"`
	Results            []FairnessMapResult     `json:"results"`
}

// RunFairnessBenchmark generates and audits maps across all configured regimes and seeds using
// live GameData parameters (zero hardcoded unit/gameplay assumptions).
func RunFairnessBenchmark(sc FairnessSuiteConfig) (FairnessBenchmarkSummary, error) {
	tStart := time.Now()
	gen := sc.Generator
	if gen == "" {
		gen = "geomorph"
	}
	regimes := sc.Regimes
	if len(regimes) == 0 {
		regimes = DefaultFairnessRegimes()
	}
	seedsPer := sc.SeedsPerRegime
	if seedsPer <= 0 {
		seedsPer = 4
	}
	baseSeed := sc.BaseSeed
	if baseSeed == 0 {
		baseSeed = 1000
	}
	gd := sc.GameData
	if gd == nil {
		gd = defaultEmbeddedGameData()
	}

	type jobSpec struct {
		regIdx int
		seed   int64
	}
	var jobs []jobSpec
	for ri := range regimes {
		for s := 0; s < seedsPer; s++ {
			seed := baseSeed + int64(ri)*1009 + int64(s)*37
			jobs = append(jobs, jobSpec{regIdx: ri, seed: seed})
		}
	}

	total := len(jobs)
	workers := sc.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 {
		workers = 1
	}
	if workers > total {
		workers = total
	}

	results := make([]FairnessMapResult, total)
	errs := make([]error, total)

	// Note: GenerateMap itself uses internal goroutines for Tier1/Tier2 candidates; cap outer
	// concurrency modestly when CandidateBudget != 1 so workers cooperate smoothly without oversubscribing.
	outerWorkers := workers
	if sc.CandidateBudget != 1 && outerWorkers > 4 {
		outerWorkers = 4
	}

	runParallel(total, outerWorkers, func(idx int) {
		jb := jobs[idx]
		reg := regimes[jb.regIdx]
		preset := reg.Preset
		if sc.PresetOverride != "" {
			preset = sc.PresetOverride
		}
		if preset == "" {
			preset = "medium"
		}
		name := fmt.Sprintf("%s_%d", reg.Name, jb.seed)
		p := DefaultGenerateParams(preset, "abandoned_earth", jb.seed)
		p.Name = name
		p.Generator = gen
		if reg.Configure != nil {
			reg.Configure(&p)
		}
		if sc.CandidateBudget > 0 {
			p.CandidateBudget = sc.CandidateBudget
		}

		cfg := RefineConfigFromGameData(name, jb.seed, gd)
		if sc.Fairness != nil {
			fc := sc.Fairness.withDefaults()
			cfg.Fairness = &fc
		}

		t0 := time.Now()
		pkg, issues, err := GenerateMap(p, cfg)
		if err != nil {
			errs[idx] = fmt.Errorf("%s (seed %d): %w", reg.Name, jb.seed, err)
			return
		}
		genMS := float64(time.Since(t0).Microseconds()) / 1000.0

		valErr, valWarn := 0, 0
		for _, iss := range issues {
			if iss.Severity == "error" {
				valErr++
			} else {
				valWarn++
			}
		}
		rep := EvaluateFairness(pkg, cfg)

		results[idx] = FairnessMapResult{
			Regime:         reg.Name,
			Preset:         preset,
			Seed:           jb.seed,
			Width:          pkg.Meta.Width,
			Height:         pkg.Meta.Height,
			GenMS:          round2(genMS),
			ValidationErrs: valErr,
			ValidationWarn: valWarn,
			Sectors:        len(pkg.Meta.Sectors),
			Factories:      len(pkg.Meta.Factories),
			Facilities:     len(pkg.Meta.ResolvedFacilities()),
			Vehicles:       len(pkg.Meta.AbandonedVehicles),
			Bridges:        len(pkg.Meta.Bridges),
			Report:         rep,
		}
	})

	for _, err := range errs {
		if err != nil {
			return FairnessBenchmarkSummary{}, err
		}
	}

	sum := FairnessBenchmarkSummary{
		Generator: gen,
		TotalMaps: total,
		WallSec:   round2(time.Since(tStart).Seconds()),
		Results:   results,
	}
	if total == 0 {
		return sum, nil
	}

	allScores := make([]float64, 0, total)
	byReg := make([][]FairnessMapResult, len(regimes))
	var ge85, ge90, ge95 int

	for i, r := range results {
		ri := jobs[i].regIdx
		byReg[ri] = append(byReg[ri], r)
		scVal := r.Report.Score
		allScores = append(allScores, scVal)
		if scVal >= 0.85 {
			ge85++
		}
		if scVal >= 0.90 {
			ge90++
		}
		if scVal >= 0.95 {
			ge95++
		}
		sum.MeanScore += scVal
		sum.MeanFactoryParity += r.Report.FactoryParity
		sum.MeanPowerParity += r.Report.PowerParity
		sum.MeanReachParity += r.Report.ReachParity
		sum.MeanFlagParity += r.Report.FlagParity
		sum.MeanSupportParity += r.Report.SupportParity
		sum.MeanVehicleParity += r.Report.VehicleParity
		sum.MeanHQSymmetry += r.Report.HQSymmetry
		sum.MeanHQTravelSec += r.Report.HQTravelSec
		sum.MeanMaxFacRelDiff += r.Report.MaxFacRelDiff
		sum.ValidationErrors += r.ValidationErrs
		if r.Report.HalfMismatch > 0 {
			sum.HalfMismatches++
		}
		if r.Report.KindMismatch > 0 {
			sum.KindMismatches++
		}
	}

	fn := float64(total)
	sort.Float64s(allScores)
	sum.MeanScore = round3(sum.MeanScore / fn)
	sum.P10Score = round3(quantileSorted(allScores, 0.10))
	sum.P50Score = round3(quantileSorted(allScores, 0.50))
	sum.P90Score = round3(quantileSorted(allScores, 0.90))
	sum.MinScore = round3(allScores[0])
	sum.MaxScore = round3(allScores[len(allScores)-1])
	sum.PctGe85 = round2(100.0 * float64(ge85) / fn)
	sum.PctGe90 = round2(100.0 * float64(ge90) / fn)
	sum.PctGe95 = round2(100.0 * float64(ge95) / fn)
	sum.MeanFactoryParity = round3(sum.MeanFactoryParity / fn)
	sum.MeanPowerParity = round3(sum.MeanPowerParity / fn)
	sum.MeanReachParity = round3(sum.MeanReachParity / fn)
	sum.MeanFlagParity = round3(sum.MeanFlagParity / fn)
	sum.MeanSupportParity = round3(sum.MeanSupportParity / fn)
	sum.MeanVehicleParity = round3(sum.MeanVehicleParity / fn)
	sum.MeanHQSymmetry = round3(sum.MeanHQSymmetry / fn)
	sum.MeanHQTravelSec = round2(sum.MeanHQTravelSec / fn)
	sum.MeanMaxFacRelDiff = round3(sum.MeanMaxFacRelDiff / fn)

	for ri, reg := range regimes {
		list := byReg[ri]
		if len(list) == 0 {
			continue
		}
		rs := FairnessRegimeSummary{
			Regime: reg.Name,
			Preset: list[0].Preset,
			Count:  len(list),
		}
		scores := make([]float64, 0, len(list))
		for _, r := range list {
			scores = append(scores, r.Report.Score)
			rs.MeanScore += r.Report.Score
			rs.MeanFactoryParity += r.Report.FactoryParity
			rs.MeanPowerParity += r.Report.PowerParity
			rs.MeanReachParity += r.Report.ReachParity
			rs.MeanFlagParity += r.Report.FlagParity
			rs.MeanSupportParity += r.Report.SupportParity
			rs.MeanVehicleParity += r.Report.VehicleParity
			rs.MeanGenMS += r.GenMS
			rs.ValidationErrors += r.ValidationErrs
			if r.Report.HalfMismatch > 0 {
				rs.HalfMismatches++
			}
			if r.Report.KindMismatch > 0 {
				rs.KindMismatches++
			}
		}
		sort.Float64s(scores)
		rn := float64(len(list))
		rs.MeanScore = round3(rs.MeanScore / rn)
		rs.P10Score = round3(quantileSorted(scores, 0.10))
		rs.P50Score = round3(quantileSorted(scores, 0.50))
		rs.MinScore = round3(scores[0])
		rs.MeanFactoryParity = round3(rs.MeanFactoryParity / rn)
		rs.MeanPowerParity = round3(rs.MeanPowerParity / rn)
		rs.MeanReachParity = round3(rs.MeanReachParity / rn)
		rs.MeanFlagParity = round3(rs.MeanFlagParity / rn)
		rs.MeanSupportParity = round3(rs.MeanSupportParity / rn)
		rs.MeanVehicleParity = round3(rs.MeanVehicleParity / rn)
		rs.MeanGenMS = round2(rs.MeanGenMS / rn)
		sum.Regimes = append(sum.Regimes, rs)
	}

	sortedWorst := append([]FairnessMapResult(nil), results...)
	sort.Slice(sortedWorst, func(i, j int) bool {
		if math.Abs(sortedWorst[i].Report.Score-sortedWorst[j].Report.Score) > 1e-6 {
			return sortedWorst[i].Report.Score < sortedWorst[j].Report.Score
		}
		return sortedWorst[i].Seed < sortedWorst[j].Seed
	})
	kWorst := minInt(5, len(sortedWorst))
	sum.WorstMaps = sortedWorst[:kWorst]

	return sum, nil
}

func quantileSorted(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	pos := vecClamp01(q) * float64(len(sorted)-1)
	lo := int(math.Floor(pos))
	hi := minInt(len(sorted)-1, lo+1)
	frac := pos - float64(lo)
	return sorted[lo]*(1.0-frac) + sorted[hi]*frac
}

func vecClamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

// FormatTable renders a comprehensive human-readable multi-regime fairness summary table.
func (s FairnessBenchmarkSummary) FormatTable() string {
	var b strings.Builder
	fmt.Fprintf(&b, "Fairness Benchmark: generator=%s maps=%d wall=%.2fs\n", s.Generator, s.TotalMaps, s.WallSec)
	fmt.Fprintf(&b, "  Overall Score: mean=%.3f  p10=%.3f  p50=%.3f  p90=%.3f  min=%.3f  max=%.3f\n",
		s.MeanScore, s.P10Score, s.P50Score, s.P90Score, s.MinScore, s.MaxScore)
	fmt.Fprintf(&b, "  Thresholds:    >=0.85: %5.1f%%   >=0.90: %5.1f%%   >=0.95: %5.1f%%\n",
		s.PctGe85, s.PctGe90, s.PctGe95)
	fmt.Fprintf(&b, "  Sub-Parities:  factory=%.3f  power=%.3f  reach=%.3f  flag=%.3f  support=%.3f  vehicles=%.3f  hqSym=%.3f\n",
		s.MeanFactoryParity, s.MeanPowerParity, s.MeanReachParity, s.MeanFlagParity, s.MeanSupportParity, s.MeanVehicleParity, s.MeanHQSymmetry)
	fmt.Fprintf(&b, "  Invariants:    valErrors=%d  halfMismatches=%d  kindMismatches=%d  meanMaxFacDiff=%.1f%%  meanHQTravel=%.1fs\n\n",
		s.ValidationErrors, s.HalfMismatches, s.KindMismatches, s.MeanMaxFacRelDiff*100.0, s.MeanHQTravelSec)

	fmt.Fprintf(&b, "%-24s | %-6s | %4s | %6s | %6s | %6s | %6s | %6s | %6s | %6s | %4s | %7s\n",
		"Regime", "Preset", "Maps", "Mean", "P50", "Min", "Fac", "Power", "Flag", "Veh", "Errs", "AvgMS")
	fmt.Fprintf(&b, "%s\n", strings.Repeat("-", 116))
	for _, r := range s.Regimes {
		errs := r.ValidationErrors + r.HalfMismatches + r.KindMismatches
		fmt.Fprintf(&b, "%-24s | %-6s | %4d | %6.3f | %6.3f | %6.3f | %6.3f | %6.3f | %6.3f | %6.3f | %4d | %6.0fms\n",
			r.Regime, r.Preset, r.Count, r.MeanScore, r.P50Score, r.MinScore,
			r.MeanFactoryParity, r.MeanPowerParity, r.MeanFlagParity, r.MeanVehicleParity,
			errs, r.MeanGenMS)
	}
	if len(s.WorstMaps) > 0 {
		fmt.Fprintf(&b, "\nLowest-scoring maps:\n")
		for _, w := range s.WorstMaps {
			fmt.Fprintf(&b, "  %-24s seed=%-8d score=%.3f (fac=%.3f [B:%d C:%d R:%d] pwr=%.3f [B:%.0f C:%.0f R:%.0f] flg=%.3f veh=%.3f errs=%d)\n",
				w.Regime, w.Seed, w.Report.Score,
				w.Report.FactoryParity, w.Report.BlueFactories, w.Report.ContestedFactories, w.Report.RedFactories,
				w.Report.PowerParity, w.Report.BluePower, w.Report.ContestedPower, w.Report.RedPower,
				w.Report.FlagParity, w.Report.VehicleParity, w.ValidationErrs)
		}
	}
	return b.String()
}
