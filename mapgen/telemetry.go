package mapgen

import (
	"fmt"
	"math"
	"sort"

	"github.com/whisk/project-aa/mapfmt"
)

// MapgenTelemetry is the structured performance, fairness, landscape, and feature telemetry payload
// attached to every procedurally generated map (both "geomorph" and "classic") inside
// pkg.Meta.Parameters["mapgenTelemetry"] and exported to telemetry.MapSummary.Mapgen.
type MapgenTelemetry struct {
	Generator string              `json:"generator"`
	Version   string              `json:"version"`
	Preset    string              `json:"preset"`
	Width     int                 `json:"width"`
	Height    int                 `json:"height"`
	Seed      int64               `json:"seed"`
	Timings   MapgenTimings       `json:"timingsMs"`
	Fairness  MapgenFairnessStats `json:"fairness"`
	Landscape MapgenLandscape     `json:"landscape"`
	Features  MapgenFeatureCounts `json:"features"`
}

// MapgenTimings tracks per-tier and winning-candidate stage wall-clock timings in milliseconds.
type MapgenTimings struct {
	TotalMS         float64 `json:"totalMs"`
	Tier1MS         float64 `json:"tier1Ms"`
	Tier2MS         float64 `json:"tier2Ms"`
	HydroMS         float64 `json:"hydroMs,omitempty"`
	ZonesMS         float64 `json:"zonesMs,omitempty"`
	TerrainMS       float64 `json:"terrainMs,omitempty"`
	RoadsBridgesMS  float64 `json:"roadsBridgesMs,omitempty"`
	SettlementsMS   float64 `json:"settlementsMs,omitempty"`
	EcologyMS       float64 `json:"ecologyMs,omitempty"`
	ValidationMS    float64 `json:"validationMs,omitempty"`
	MacroCandidates int     `json:"macroCandidates"`
	FullCandidates  int     `json:"fullCandidates"`
	WinnerIndex     int     `json:"winnerIndex"`
	ValidationErrs  int     `json:"validationErrors"`
}

// MapgenFairnessStats captures tournament balance & real-terrain data-driven gameplay parity.
type MapgenFairnessStats struct {
	Score              float64 `json:"score"`
	FactoryParity      float64 `json:"factoryParity"`
	PowerParity        float64 `json:"powerParity"`
	ReachParity        float64 `json:"reachParity"`
	FlagParity         float64 `json:"flagParity"`
	SupportParity      float64 `json:"supportParity"`
	VehicleParity      float64 `json:"vehicleParity"`
	HQSymmetry         float64 `json:"hqSymmetry"`
	BlueFactories      int     `json:"blueFactories"`
	ContestedFactories int     `json:"contestedFactories"`
	RedFactories       int     `json:"redFactories"`
	HalfMismatch       int     `json:"halfMismatch"`
	KindMismatch       int     `json:"kindMismatch"`
	MaxFacRelDiff      float64 `json:"maxFacRelDiff"`
	BluePower          float64 `json:"bluePower"`
	ContestedPower     float64 `json:"contestedPower"`
	RedPower           float64 `json:"redPower"`
	HQTravelSec        float64 `json:"hqTravelSec"`
}

// MapgenLandscape summarizes elevation quantiles, impassable cliff fraction, and 2u surface percentages.
type MapgenLandscape struct {
	ElevMin        float64            `json:"elevMin"`
	ElevP50        float64            `json:"elevP50"`
	ElevP90        float64            `json:"elevP90"`
	ElevP99        float64            `json:"elevP99"`
	ElevMax        float64            `json:"elevMax"`
	WaterPct       float64            `json:"waterPct"`
	ImpassablePct  float64            `json:"impassableSlopePct"`
	SurfacePct     map[string]float64 `json:"surfacePct"`
}

// MapgenFeatureCounts summarizes hydrology, bridges, intersections, buildings, enclaves, and flora.
type MapgenFeatureCounts struct {
	Zones               int            `json:"zones"`
	Factories           int            `json:"factories"`
	Rivers              int            `json:"rivers,omitempty"`
	Lakes               int            `json:"lakes,omitempty"`
	PlayableIslands     int            `json:"playableIslands,omitempty"`
	Eyots               int            `json:"eyots,omitempty"`
	Oxbows              int            `json:"oxbows,omitempty"`
	Fords               int            `json:"fords,omitempty"`
	BridgesTotal        int            `json:"bridgesTotal"`
	BridgesIntact       int            `json:"bridgesIntact"`
	BridgesRuined       int            `json:"bridgesRuined"`
	Roundabouts         int            `json:"roundabouts,omitempty"`
	BuildingsIntact     int            `json:"buildingsIntact"`
	BuildingsRuined     int            `json:"buildingsRuined"`
	Foundations         int            `json:"foundations"`
	HiddenEnclaves      int            `json:"hiddenEnclaves"`
	EnclavesNoRoad      int            `json:"enclavesNoRoad,omitempty"`
	EnclavesGravelSpur  int            `json:"enclavesGravelSpur,omitempty"`
	EnclavesAsphaltSpur int            `json:"enclavesAsphaltSpur,omitempty"`
	TreesTotal          int            `json:"treesTotal"`
	TreeSpecies         map[string]int `json:"treeSpecies,omitempty"`
	Bushes              int            `json:"bushes"`
	Reeds               int            `json:"reeds"`
	Rocks               int            `json:"rocks"`
	BattleWrecks        int            `json:"battleWrecks"`
	WreckZones          int            `json:"wreckZones,omitempty"`
	AbandonedVehicles   int            `json:"abandonedVehicles"`
	ArtifactSpots       int            `json:"artifactSpots"`
}

var telemetrySurfaceNames = map[uint8]string{
	SurfGround:      "ground",
	SurfRoad:        "road",
	SurfMud:         "mud",
	SurfSand:        "sand",
	SurfSnow:        "snow",
	SurfRock:        "rock",
	SurfRubble:      "rubble",
	SurfWater:       "deep_water",
	SurfLava:        "lava",
	SurfGravelRoad:  "gravel_road",
	SurfMarsh:       "marsh",
	SurfConcrete:    "concrete",
	SurfScorched:    "scorched",
	SurfSwamp:       "swamp",
	SurfScree:       "scree",
	SurfForestFloor: "forest_floor",
}

// ComputeMapgenTelemetry computes landscape & feature statistics directly from pkg plus timing/fairness
// metadata so both "geomorph" and "classic" emit consistent, comparable MapgenTelemetry records.
func ComputeMapgenTelemetry(
	pkg *mapfmt.MapPackage,
	p GenerateParams,
	cfg RefineConfig,
	timings MapgenTimings,
	fair realFairnessReport,
	extra *MapgenFeatureCounts,
) MapgenTelemetry {
	t := MapgenTelemetry{
		Generator: p.Generator,
		Version:   pkg.Meta.GeneratorVersion,
		Preset:    p.Preset,
		Width:     pkg.Meta.Width,
		Height:    pkg.Meta.Height,
		Seed:      pkg.Meta.Seed,
		Timings:   timings,
		Fairness: MapgenFairnessStats{
			Score:              round3(fair.Score),
			FactoryParity:      round3(fair.FactoryParity),
			PowerParity:        round3(fair.PowerParity),
			ReachParity:        round3(fair.ReachParity),
			FlagParity:         round3(fair.FlagParity),
			SupportParity:      round3(fair.SupportParity),
			VehicleParity:      round3(fair.VehicleParity),
			HQSymmetry:         round3(fair.HQSymmetry),
			BlueFactories:      fair.BlueFactories,
			ContestedFactories: fair.ContestedFactories,
			RedFactories:       fair.RedFactories,
			HalfMismatch:       fair.HalfMismatch,
			KindMismatch:       fair.KindMismatch,
			MaxFacRelDiff:      round3(fair.MaxFacRelDiff),
			BluePower:          round2(fair.BluePower),
			ContestedPower:     round2(fair.ContestedPower),
			RedPower:           round2(fair.RedPower),
			HQTravelSec:        round2(fair.HQTravelSec),
		},
		Landscape: computeLandscapeStats(pkg, cfg),
		Features:  computePackageFeatureCounts(pkg, extra),
	}
	return t
}

func computeLandscapeStats(pkg *mapfmt.MapPackage, cfg RefineConfig) MapgenLandscape {
	ls := MapgenLandscape{
		SurfacePct: make(map[string]float64),
	}
	if len(pkg.Surfaces) > 0 {
		counts := make(map[uint8]int)
		for _, s := range pkg.Surfaces {
			counts[s]++
		}
		tot := float64(len(pkg.Surfaces))
		for id, c := range counts {
			name, ok := telemetrySurfaceNames[id]
			if !ok {
				name = fmt.Sprintf("surf_%d", id)
			}
			pct := round2(100.0 * float64(c) / tot)
			ls.SurfacePct[name] = pct
			if id == SurfWater {
				ls.WaterPct = pct
			}
		}
	}

	// Subsample heightmap (stride 4) for fast O(W*H/16) water-relative quantiles + impassable slope %!
	W, H := pkg.Meta.Width, pkg.Meta.Height
	wl := pkg.Meta.WaterLevel
	if len(pkg.Heights) == W*H && W > 2 && H > 2 && len(pkg.Surfaces) > 0 {
		sw, sh := pkg.SurfaceCols(), pkg.SurfaceRows()
		subCells := 0
		for cy := 0; cy < sh; cy++ {
			wy0, wy1 := cy*2, minInt(H-1, cy*2+1)
			for cx := 0; cx < sw; cx++ {
				wx0, wx1 := cx*2, minInt(W-1, cx*2+1)
				hAvg := 0.25 * (float64(pkg.Heights[wy0*W+wx0]) + float64(pkg.Heights[wy0*W+wx1]) +
					float64(pkg.Heights[wy1*W+wx0]) + float64(pkg.Heights[wy1*W+wx1]))
				if hAvg < wl {
					subCells++
				}
			}
		}
		ls.WaterPct = round2(100.0 * float64(subCells) / float64(len(pkg.Surfaces)))
	}
	if len(pkg.Heights) == W*H && W > 2 && H > 2 {
		samples := make([]float64, 0, (W/4)*(H/4))
		impCells := 0
		totalCells := 0
		for y := 2; y < H-2; y += 4 {
			row := y * W
			for x := 2; x < W-2; x += 4 {
				h := float64(pkg.Heights[row+x]) - wl
				samples = append(samples, h)
				gx := 0.5 * float64(pkg.Heights[row+x+1]-pkg.Heights[row+x-1])
				gy := 0.5 * float64(pkg.Heights[row+W+x]-pkg.Heights[row-W+x])
				if math.Hypot(gx, gy) > cfg.MaxSlope {
					impCells++
				}
				totalCells++
			}
		}
		if len(samples) > 0 {
			sort.Float64s(samples)
			n := len(samples)
			ls.ElevMin = round2(samples[0])
			ls.ElevP50 = round2(samples[n/2])
			ls.ElevP90 = round2(samples[minInt(n-1, (n*90)/100)])
			ls.ElevP99 = round2(samples[minInt(n-1, (n*99)/100)])
			ls.ElevMax = round2(samples[n-1])
		}
		if totalCells > 0 {
			ls.ImpassablePct = round2(100.0 * float64(impCells) / float64(totalCells))
		}
	}
	return ls
}

func computePackageFeatureCounts(pkg *mapfmt.MapPackage, extra *MapgenFeatureCounts) MapgenFeatureCounts {
	var fc MapgenFeatureCounts
	if extra != nil {
		fc = *extra
	}
	fc.Zones = len(pkg.Meta.Sectors)
	fc.Factories = len(pkg.Meta.Factories)
	fc.BridgesTotal = len(pkg.Meta.Bridges)
	fc.BridgesIntact = 0
	fc.BridgesRuined = 0
	for _, br := range pkg.Meta.Bridges {
		ruined := false
		for _, seg := range br.Segments {
			if seg.Destroyed {
				ruined = true
				break
			}
		}
		if ruined {
			fc.BridgesRuined++
		} else {
			fc.BridgesIntact++
		}
	}

	fc.BuildingsIntact = 0
	fc.BuildingsRuined = 0
	fc.Foundations = 0
	fc.Bushes = 0
	fc.Reeds = 0
	fc.Rocks = 0
	for _, obs := range pkg.Meta.Obstacles {
		switch obs.Type {
		case "building":
			fc.BuildingsIntact++
		case "ruin":
			fc.BuildingsRuined++
		case "foundation":
			fc.Foundations++
		case "bush":
			fc.Bushes++
		case "reeds":
			fc.Reeds++
		case "rock", "boulder":
			fc.Rocks++
		}
	}

	fc.TreesTotal = len(pkg.Meta.Trees)
	if fc.TreeSpecies == nil && len(pkg.Meta.Trees) > 0 {
		fc.TreeSpecies = make(map[string]int)
		for _, tr := range pkg.Meta.Trees {
			sp := tr.Species
			if sp == "" {
				sp = "auto"
			}
			fc.TreeSpecies[sp]++
		}
	}
	fc.BattleWrecks = len(pkg.Meta.BattleWrecks)
	fc.AbandonedVehicles = len(pkg.Meta.AbandonedVehicles)
	fc.ArtifactSpots = 0
	for k := range pkg.Meta.Spots {
		if len(k) >= 9 && k[:9] == "artifact_" {
			fc.ArtifactSpots++
		}
	}
	return fc
}

// FormatSummaryLine renders a concise one-line diagnostic summary for startup logs & CLI output.
func (t MapgenTelemetry) FormatSummaryLine() string {
	return fmt.Sprintf(
		"mapgen[%s] %.0fms (T1:%.0fms/%d T2:%.0fms/%d) fairness=%.3f (fac=%.3f pwr=%.3f flg=%.3f veh=%.3f) fac=[B:%d C:%d R:%d] pwr=[B:%.0f C:%.0f R:%.0f] water=%.1f%% cliff=%.1f%% scree=%.1f%% forest=%.1f%% bridges=%d(%d ruined) bld=%d/%d/%d trees=%d bushes=%d reeds=%d rocks=%d wrecks=%d enclaves=%d",
		t.Generator,
		t.Timings.TotalMS, t.Timings.Tier1MS, t.Timings.MacroCandidates, t.Timings.Tier2MS, t.Timings.FullCandidates,
		t.Fairness.Score, t.Fairness.FactoryParity, t.Fairness.PowerParity, t.Fairness.FlagParity, t.Fairness.VehicleParity,
		t.Fairness.BlueFactories, t.Fairness.ContestedFactories, t.Fairness.RedFactories,
		t.Fairness.BluePower, t.Fairness.ContestedPower, t.Fairness.RedPower,
		t.Landscape.WaterPct, t.Landscape.ImpassablePct,
		t.Landscape.SurfacePct["scree"], t.Landscape.SurfacePct["forest_floor"],
		t.Features.BridgesTotal, t.Features.BridgesRuined,
		t.Features.BuildingsIntact, t.Features.BuildingsRuined, t.Features.Foundations,
		t.Features.TreesTotal, t.Features.Bushes, t.Features.Reeds, t.Features.Rocks,
		t.Features.BattleWrecks, t.Features.HiddenEnclaves,
	)
}

func round2(v float64) float64 { return math.Round(v*100.0) / 100.0 }
func round3(v float64) float64 { return math.Round(v*1000.0) / 1000.0 }
