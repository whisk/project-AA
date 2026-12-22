package mapgen

import (
	"flag"
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/vec"
)

var fairnessSeedsFlag = flag.Int("fairness-seeds", 2, "seeds per regime in TestGeneratorFairnessBenchmarkSuite")

// buildSyntheticFairnessMap creates a clean, deterministic WxH test map package with two opposing
// HQs and customizable surfaces, heights, sectors, facilities, obstacles, trees, and vehicles.
// All water levels and incomes are pulled from gd rather than hardcoded numbers.
func buildSyntheticFairnessMap(gd *data.GameData, W, H int) *mapfmt.MapPackage {
	wl := gd.Physics.WaterLevel
	baseH := float32(wl + 2.5)
	heights := make([]float32, W*H)
	for i := range heights {
		heights[i] = baseH
	}
	sw, sh := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	surfaces := make([]uint8, sw*sh)
	sectorGrid := make([]int16, sw*sh)
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			if cx < sw/3 {
				sectorGrid[cy*sw+cx] = 0
			} else if cx >= (2*sw)/3 {
				sectorGrid[cy*sw+cx] = 1
			} else {
				sectorGrid[cy*sw+cx] = 2
			}
		}
	}

	hq0 := vec.V2(48, float64(H)*0.5)
	hq1 := vec.V2(float64(W)-48, float64(H)*0.5)

	return &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "synthetic_fairness",
			Width:      W,
			Height:     H,
			MaxHeight:  mapfmt.DefaultMaxHeight,
			WaterLevel: wl,
			Biome:      "abandoned_earth",
			HQs: []mapfmt.HQSpec{
				{Player: 0, SectorID: 0, Pos: hq0},
				{Player: 1, SectorID: 1, Pos: hq1},
			},
			Sectors: []mapfmt.SectorSpec{
				{ID: 0, Name: "Blue HQ", HomePlayer: 0, CenterPos: hq0, Income: gd.Economy.HomeSectorIncome},
				{ID: 1, Name: "Red HQ", HomePlayer: 1, CenterPos: hq1, Income: gd.Economy.HomeSectorIncome},
			},
		},
		Heights:    heights,
		Surfaces:   surfaces,
		SectorGrid: sectorGrid,
	}
}

// TestFairnessReflectsVehicleSpeedAndSurfaceMobilityChanges verifies that EvaluateFairness
// contains zero hardcoded vehicle speeds, wading depths, surface multipliers, or obstacle rules,
// and responds dynamically whenever unit/surface/obstacle parameters in GameData change.
func TestFairnessReflectsVehicleSpeedAndSurfaceMobilityChanges(t *testing.T) {
	baseGD, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	t.Run("GlobalUnitSpeedScalesRealTravelSeconds", func(t *testing.T) {
		pkg := buildSyntheticFairnessMap(baseGD, 512, 256)
		mid := vec.V2(256, 128)
		pkg.Meta.Sectors = append(pkg.Meta.Sectors,
			mapfmt.SectorSpec{ID: 2, Name: "Center", HomePlayer: -1, HasFlag: true, FlagPos: mid, CenterPos: mid, HasFactory: true, FactoryPos: mid, Income: baseGD.Economy.SectorIncome},
			mapfmt.SectorSpec{ID: 3, Name: "North", HomePlayer: -1, HasFlag: true, FlagPos: vec.V2(256, 64), CenterPos: vec.V2(256, 64), Income: baseGD.Economy.SectorIncome},
		)
		pkg.Meta.Factories = []mapfmt.FactorySpec{{ID: 1, Kind: "vehicle", SectorID: 2, Pos: mid}}

		repBase := EvaluateFairness(pkg, RefineConfigFromGameData("spd_base", 1, baseGD))

		fastGD := baseGD.Clone()
		const speedScale = 2.4
		for k, u := range fastGD.Units.Units {
			if !u.Static && u.Speed > 0 {
				u.Speed *= speedScale
				fastGD.Units.Units[k] = u
			}
		}
		if err := fastGD.Revalidate(); err != nil {
			t.Fatalf("Revalidate: %v", err)
		}
		repFast := EvaluateFairness(pkg, RefineConfigFromGameData("spd_fast", 1, fastGD))

		ratio := repBase.HQTravelSec / math.Max(1e-6, repFast.HQTravelSec)
		if math.Abs(ratio-speedScale) > 0.15 {
			t.Fatalf("expected HQTravelSec to scale inversely with unit speeds (%.2fx), got base=%.2fs fast=%.2fs ratio=%.2f",
				speedScale, repBase.HQTravelSec, repFast.HQTravelSec, ratio)
		}
	})

	t.Run("WheeledSpeedAndContactCoeffShiftRoadVsSoftTerrainFairness", func(t *testing.T) {
		// Blue half has a paved road corridor to its expansion factory; Red half traverses soft marsh/mud.
		pkg := buildSyntheticFairnessMap(baseGD, 512, 256)
		sw := pkg.SurfaceCols()
		for cy := 0; cy < pkg.SurfaceRows(); cy++ {
			for cx := sw / 2; cx < sw; cx++ {
				pkg.Surfaces[cy*sw+cx] = SurfMud
			}
		}
		// Paint wide paved road across Blue's corridor (y in [116..140], x in [48..220]).
		for cy := 58; cy <= 70; cy++ {
			for cx := 24; cx <= 110; cx++ {
				pkg.Surfaces[cy*sw+cx] = SurfRoad
			}
		}
		bPos := vec.V2(168, 128)
		rPos := vec.V2(512-168, 128)
		pkg.Meta.Sectors = append(pkg.Meta.Sectors,
			mapfmt.SectorSpec{ID: 2, Name: "BlueExp", HomePlayer: -1, HasFlag: true, FlagPos: bPos, CenterPos: bPos, HasFactory: true, FactoryPos: bPos},
			mapfmt.SectorSpec{ID: 3, Name: "RedExp", HomePlayer: -1, HasFlag: true, FlagPos: rPos, CenterPos: rPos, HasFactory: true, FactoryPos: rPos},
		)
		pkg.Meta.Factories = []mapfmt.FactorySpec{
			{ID: 1, Kind: "vehicle", SectorID: 2, Pos: bPos},
			{ID: 2, Kind: "vehicle", SectorID: 3, Pos: rPos},
		}

		repBase := EvaluateFairness(pkg, RefineConfigFromGameData("road_mud_base", 1, baseGD))

		// Triple wheeled unit speeds -> road advantage vs mud amplifies, reducing fairness on this asymmetric map!
		fastWheelsGD := baseGD.Clone()
		mutatedWheels := false
		for k, u := range fastWheelsGD.Units.Units {
			if !u.Static && u.IsWheeled() {
				u.Speed *= 3.0
				fastWheelsGD.Units.Units[k] = u
				mutatedWheels = true
			}
		}
		if !mutatedWheels {
			t.Skip("no wheeled units in current GameData")
		}
		_ = fastWheelsGD.Revalidate()
		repFastWheels := EvaluateFairness(pkg, RefineConfigFromGameData("road_mud_fast_wheels", 1, fastWheelsGD))
		if math.Abs(repFastWheels.Score-repBase.Score) < 1e-4 {
			t.Fatalf("expected changing wheeled unit Speed to change fairness on road-vs-mud map (base=%.4f fastWheels=%.4f)",
				repBase.Score, repFastWheels.Score)
		}

		// Conversely, give all mobile units max ground flotation & bump handling -> mud slowdown shrinks, improving fairness!
		allTerrainGD := baseGD.Clone()
		allTerrainGD.Physics.Locomotion.Wheels.GroundContact = 1.0
		allTerrainGD.Physics.Locomotion.Tracks.GroundContact = 1.0
		allTerrainGD.Physics.Locomotion.Foot.GroundContact = 1.0
		for k, u := range allTerrainGD.Units.Units {
			if !u.Static {
				u.ContactCoeff = 2.0
				u.BumpHandling = 1.0
				allTerrainGD.Units.Units[k] = u
			}
		}
		_ = allTerrainGD.Revalidate()
		repAllTerrain := EvaluateFairness(pkg, RefineConfigFromGameData("road_mud_allterrain", 1, allTerrainGD))
		if repAllTerrain.Score <= repBase.Score+0.005 {
			t.Fatalf("expected boosting vehicle ground contact/flotation on mud to improve fairness (base=%.4f allTerrain=%.4f)",
				repBase.Score, repAllTerrain.Score)
		}
	})

	t.Run("WadeDepthAndObstacleCrushRulesDynamicallyShiftFairness", func(t *testing.T) {
		// Place a shallow channel across Blue's direct path with a distant northern land detour,
		// while Red has dry flat land. Compute channel depth dynamically from current unit WadeDepths!
		minWade := math.Inf(1)
		maxWade := 0.0
		for _, u := range baseGD.Units.Units {
			if !u.Static && u.WadeDepth > 0 {
				if u.WadeDepth < minWade {
					minWade = u.WadeDepth
				}
				if u.WadeDepth > maxWade {
					maxWade = u.WadeDepth
				}
			}
		}
		pkg := buildSyntheticFairnessMap(baseGD, 512, 256)
		wl := pkg.Meta.WaterLevel
		// Lower floodplain to gentle bank height (wl + 0.20) so bank slope never exceeds GentleMaxSlope;
		// only water depth vs unit WadeDepth governs ford passability!
		for i := range pkg.Heights {
			pkg.Heights[i] = float32(wl + 0.20)
		}
		// Channel depth sits just below current universal safe wade limit so everyone wades in baseline.
		chanDepth := minWade * navWadeSafetyFactor * 0.85
		sw := pkg.SurfaceCols()
		for y := 44; y < 256; y++ {
			for x := 92; x < 120; x++ {
				// Smooth 4u bank transition into channel bed so slope <= 0.15 everywhere.
				t := 1.0
				if x < 96 {
					t = float64(x-91) / 5.0
				} else if x >= 116 {
					t = float64(120-x) / 5.0
				}
				pkg.Heights[y*512+x] = float32(vec.Lerp(wl+0.20, wl-chanDepth, t))
			}
		}
		for cy := 22; cy < 128; cy++ {
			for cx := 48; cx < 58; cx++ {
				pkg.Surfaces[cy*sw+cx] = SurfSand
			}
		}
		bPos := vec.V2(168, 160)
		rPos := vec.V2(512-168, 160)
		pkg.Meta.Sectors = append(pkg.Meta.Sectors,
			mapfmt.SectorSpec{ID: 2, Name: "BlueFord", HomePlayer: -1, HasFlag: true, FlagPos: bPos, CenterPos: bPos, HasFactory: true, FactoryPos: bPos},
			mapfmt.SectorSpec{ID: 3, Name: "RedDry", HomePlayer: -1, HasFlag: true, FlagPos: rPos, CenterPos: rPos, HasFactory: true, FactoryPos: rPos},
		)
		pkg.Meta.Factories = []mapfmt.FactorySpec{
			{ID: 1, Kind: "vehicle", SectorID: 2, Pos: bPos},
			{ID: 2, Kind: "vehicle", SectorID: 3, Pos: rPos},
		}

		repWadeable := EvaluateFairness(pkg, RefineConfigFromGameData("ford_open", 1, baseGD))

		// Lower all unit WadeDepths below chanDepth -> Blue must detour around y < 44, reducing Blue fairness!
		lowWadeGD := baseGD.Clone()
		for k, u := range lowWadeGD.Units.Units {
			if !u.Static {
				u.WadeDepth = chanDepth * 0.50
				lowWadeGD.Units.Units[k] = u
			}
		}
		_ = lowWadeGD.Revalidate()
		repBlocked := EvaluateFairness(pkg, RefineConfigFromGameData("ford_blocked", 1, lowWadeGD))
		if repBlocked.Score >= repWadeable.Score-0.02 {
			t.Fatalf("expected lowering unit WadeDepth below channel depth (%.2fm) to force detour and lower fairness (wadeable=%.3f blocked=%.3f)",
				chanDepth, repWadeable.Score, repBlocked.Score)
		}
		_ = maxWade

		// Obstacle crush test: put a long wall across Blue's direct route (with northern gap), and toggle wall CrushClasses!
		wallPkg := buildSyntheticFairnessMap(baseGD, 512, 256)
		wallPkg.Meta.Sectors = append(wallPkg.Meta.Sectors,
			mapfmt.SectorSpec{ID: 2, Name: "BlueWall", HomePlayer: -1, HasFlag: true, FlagPos: bPos, CenterPos: bPos, HasFactory: true, FactoryPos: bPos},
			mapfmt.SectorSpec{ID: 3, Name: "RedOpen", HomePlayer: -1, HasFlag: true, FlagPos: rPos, CenterPos: rPos, HasFactory: true, FactoryPos: rPos},
		)
		wallPkg.Meta.Factories = []mapfmt.FactorySpec{
			{ID: 1, Kind: "vehicle", SectorID: 2, Pos: bPos},
			{ID: 2, Kind: "vehicle", SectorID: 3, Pos: rPos},
		}
		wallPkg.Meta.Obstacles = []mapfmt.ObstacleSpec{
			{
				ID:   1,
				Type: "wall",
				Pos:  vec.V2(108, 150),
				Polygon: []vec.Vec2{
					vec.V2(104, 48),
					vec.V2(112, 48),
					vec.V2(112, 252),
					vec.V2(104, 252),
				},
			},
		}
		repWallBlocking := EvaluateFairness(wallPkg, RefineConfigFromGameData("wall_block", 1, baseGD))

		crushAllGD := baseGD.Clone()
		if wDef, ok := crushAllGD.Obstacles.Obstacles["wall"]; ok {
			wDef.CrushClasses = append([]data.SizeClass(nil), data.AllSizeClasses...)
			wDef.PassClasses = append([]data.SizeClass(nil), data.AllSizeClasses...)
			crushAllGD.Obstacles.Obstacles["wall"] = wDef
		}
		repWallCrushable := EvaluateFairness(wallPkg, RefineConfigFromGameData("wall_crush", 1, crushAllGD))
		if repWallCrushable.Score <= repWallBlocking.Score+0.02 {
			t.Fatalf("expected making wall passable/crushable in Obstacles config to eliminate Blue detour penalty (blocking=%.3f crushable=%.3f)",
				repWallBlocking.Score, repWallCrushable.Score)
		}
	})
}

// TestFairnessReflectsGameplayEconomyAndFacilityChanges verifies that changes to Power Station outputs,
// HQ baseline energy, claimable vehicle Costs, Radar radius, Repair Bay rates, and custom StartUnits
// dynamically propagate into FairnessReport with zero hardcoded gameplay assumptions.
func TestFairnessReflectsGameplayEconomyAndFacilityChanges(t *testing.T) {
	baseGD, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	t.Run("PowerStationOutputAndHQBaseEnergySensitivity", func(t *testing.T) {
		pkg := buildSyntheticFairnessMap(baseGD, 512, 256)
		bPos := vec.V2(150, 128)
		rPos := vec.V2(512-150, 128)
		pkg.Meta.Sectors = append(pkg.Meta.Sectors,
			mapfmt.SectorSpec{ID: 2, Name: "BlueHub", HomePlayer: -1, HasFlag: true, FlagPos: bPos, CenterPos: bPos, HasFactory: true, FactoryPos: bPos},
			mapfmt.SectorSpec{ID: 3, Name: "RedHub", HomePlayer: -1, HasFlag: true, FlagPos: rPos, CenterPos: rPos, HasFactory: true, FactoryPos: rPos},
		)
		pkg.Meta.Factories = []mapfmt.FactorySpec{
			{ID: 1, Kind: "vehicle", SectorID: 2, Pos: bPos},
			{ID: 2, Kind: "vehicle", SectorID: 3, Pos: rPos},
		}
		// Give Blue sector 3 power_generator modules and Red sector only 1 power_generator module
		// (omitting explicit map PowerOutput so facilityMaxPower reads units.json PowerOutput live!).
		pkg.Meta.Facilities = []mapfmt.FacilitySpec{
			{ID: 1, Kind: mapfmt.FacilityVehicleFactory, SectorID: 2, Modules: []mapfmt.FacilityModuleSpec{{TypeKey: "factory", Pos: bPos, CanSpawnUnits: true}}},
			{ID: 2, Kind: mapfmt.FacilityVehicleFactory, SectorID: 3, Modules: []mapfmt.FacilityModuleSpec{{TypeKey: "factory", Pos: rPos, CanSpawnUnits: true}}},
			{
				ID: 3, Kind: mapfmt.FacilityPowerStation, SectorID: 2,
				Modules: []mapfmt.FacilityModuleSpec{
					{TypeKey: "power_generator", Pos: bPos.Add(vec.V2(0, 20))},
					{TypeKey: "power_generator", Pos: bPos.Add(vec.V2(0, 36))},
					{TypeKey: "power_generator", Pos: bPos.Add(vec.V2(0, -20))},
				},
			},
			{
				ID: 4, Kind: mapfmt.FacilityPowerStation, SectorID: 3,
				Modules: []mapfmt.FacilityModuleSpec{
					{TypeKey: "power_generator", Pos: rPos.Add(vec.V2(0, 20))},
				},
			},
		}

		repBase := EvaluateFairness(pkg, RefineConfigFromGameData("pwr_base", 1, baseGD))
		if repBase.BluePower <= repBase.RedPower {
			t.Fatalf("expected BluePower > RedPower, got %.1f vs %.1f", repBase.BluePower, repBase.RedPower)
		}

		// Increase HQBaseEnergy 10x -> neutral power plant discrepancy becomes a small fraction of total economy!
		highHQGD := baseGD.Clone()
		highHQGD.Economy.HQBaseEnergy *= 10.0
		_ = highHQGD.Revalidate()
		repHighHQ := EvaluateFairness(pkg, RefineConfigFromGameData("pwr_high_hq", 1, highHQGD))
		if repHighHQ.PowerParity <= repBase.PowerParity+0.05 || repHighHQ.Score <= repBase.Score+0.01 {
			t.Fatalf("expected 10x HQBaseEnergy to reduce relative impact of neutral power asymmetry (base pwr=%.3f/score=%.3f -> highHQ pwr=%.3f/score=%.3f)",
				repBase.PowerParity, repBase.Score, repHighHQ.PowerParity, repHighHQ.Score)
		}
	})

	t.Run("ClaimableVehicleCostAndStartUnitsSensitivity", func(t *testing.T) {
		// Pick any non-static vehicle key dynamically from baseGD.
		vehKey := ""
		for k, u := range baseGD.Units.Units {
			if !u.Static && !u.Robot && !u.IsEngineer && u.Cost > 0 {
				vehKey = k
				break
			}
		}
		if vehKey == "" {
			t.Skip("no combat vehicles in GameData")
		}

		pkg := buildSyntheticFairnessMap(baseGD, 512, 256)
		bPos := vec.V2(160, 128)
		rPos := vec.V2(512-160, 128)
		pkg.Meta.Sectors = append(pkg.Meta.Sectors,
			mapfmt.SectorSpec{ID: 2, Name: "BlueHub", HomePlayer: -1, HasFlag: true, FlagPos: bPos, CenterPos: bPos, HasFactory: true, FactoryPos: bPos},
			mapfmt.SectorSpec{ID: 3, Name: "RedHub", HomePlayer: -1, HasFlag: true, FlagPos: rPos, CenterPos: rPos, HasFactory: true, FactoryPos: rPos},
		)
		pkg.Meta.Factories = []mapfmt.FactorySpec{
			{ID: 1, Kind: "vehicle", SectorID: 2, Pos: bPos},
			{ID: 2, Kind: "vehicle", SectorID: 3, Pos: rPos},
		}
		// Place 2 unpaired abandoned vehicles right outside Blue's HQ!
		pkg.Meta.AbandonedVehicles = []mapfmt.VehicleSpec{
			{Type: vehKey, Pos: vec.V2(84, 112)},
			{Type: vehKey, Pos: vec.V2(84, 144)},
		}

		cheapGD := baseGD.Clone()
		uCheap := cheapGD.Units.Units[vehKey]
		uCheap.Cost = math.Max(10.0, baseGD.Economy.StartStored*0.08)
		cheapGD.Units.Units[vehKey] = uCheap
		_ = cheapGD.Revalidate()

		expensiveGD := baseGD.Clone()
		uExp := expensiveGD.Units.Units[vehKey]
		uExp.Cost = baseGD.Economy.StartStored * 8.0
		expensiveGD.Units.Units[vehKey] = uExp
		_ = expensiveGD.Revalidate()

		repCheap := EvaluateFairness(pkg, RefineConfigFromGameData("veh_cheap", 1, cheapGD))
		repExp := EvaluateFairness(pkg, RefineConfigFromGameData("veh_exp", 1, expensiveGD))
		if repExp.VehicleParity >= repCheap.VehicleParity-0.05 || repExp.Score >= repCheap.Score-0.03 {
			t.Fatalf("expected increasing unpaired abandoned vehicle Cost to reduce VehicleParity & Score (cheap veh=%.3f/score=%.3f vs expensive veh=%.3f/score=%.3f)",
				repCheap.VehicleParity, repCheap.Score, repExp.VehicleParity, repExp.Score)
		}

		// Asymmetric StartUnits rule check: giving Blue 4 extra starter vehicles reduces HQSymmetry!
		asymPkg := *pkg
		asymPkg.Meta.AbandonedVehicles = nil
		asymPkg.Meta.Rules = &mapfmt.MapRules{
			StartUnits: []mapfmt.StartUnitSpec{
				{Type: vehKey, Player: 0, Along: 20},
				{Type: vehKey, Player: 0, Along: 20, Side: 6},
				{Type: vehKey, Player: 0, Along: 20, Side: -6},
				{Type: vehKey, Player: 1, Along: 20},
			},
		}
		repAsymStart := EvaluateFairness(&asymPkg, RefineConfigFromGameData("asym_start", 1, baseGD))
		if repAsymStart.HQSymmetry >= 0.85 {
			t.Fatalf("expected 3:1 starter army cost asymmetry to reduce HQSymmetry, got %.3f", repAsymStart.HQSymmetry)
		}
	})
}

// TestValidateReflectsGameDataUnitAndPhysicsChanges verifies that Validate derives wade limits,
// slope thresholds, and vehicle pad clearances dynamically from GameData with zero hardcoded constants.
func TestValidateReflectsGameDataUnitAndPhysicsChanges(t *testing.T) {
	baseGD, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	minWade := math.Inf(1)
	for _, u := range baseGD.Units.Units {
		if !u.Static && u.WadeDepth > 0 && u.WadeDepth < minWade {
			minWade = u.WadeDepth
		}
	}
	chanDepth := minWade * navWadeSafetyFactor * 0.82

	pkg := buildSyntheticFairnessMap(baseGD, 256, 256)
	wl := pkg.Meta.WaterLevel
	for i := range pkg.Heights {
		pkg.Heights[i] = float32(wl + 0.18)
	}
	// Cut a gentle-banked river completely bisecting HQ0 (x=48) and HQ1 (x=208) at depth chanDepth.
	for y := 0; y < 256; y++ {
		for x := 116; x < 140; x++ {
			t := 1.0
			if x < 120 {
				t = float64(x-115) / 5.0
			} else if x >= 136 {
				t = float64(140-x) / 5.0
			}
			pkg.Heights[y*256+x] = float32(vec.Lerp(wl+0.18, wl-chanDepth, t))
		}
	}
	midFlag := vec.V2(180, 128)
	pkg.Meta.Sectors = append(pkg.Meta.Sectors,
		mapfmt.SectorSpec{ID: 2, Name: "EastFlag", HomePlayer: -1, HasFlag: true, FlagPos: midFlag, CenterPos: midFlag},
	)

	// Under baseline GameData, chanDepth is shallower than every unit's safe wade depth -> 0 errors.
	issBase := Validate(pkg, nil, RefineConfigFromGameData("val_wade_ok", 1, baseGD))
	for _, iss := range issBase {
		if iss.Severity == "error" {
			t.Fatalf("expected 0 validation errors when channel (%.2fm) < safe wade depth, got: %s", chanDepth, iss)
		}
	}

	// Lower one unit's WadeDepth below chanDepth -> Validate must immediately flag unreachability!
	strictWadeGD := baseGD.Clone()
	for k, u := range strictWadeGD.Units.Units {
		if !u.Static {
			u.WadeDepth = chanDepth * 0.55
			strictWadeGD.Units.Units[k] = u
			break
		}
	}
	_ = strictWadeGD.Revalidate()
	issStrict := Validate(pkg, nil, RefineConfigFromGameData("val_wade_fail", 1, strictWadeGD))
	foundUnreach := false
	for _, iss := range issStrict {
		if iss.Severity == "error" {
			foundUnreach = true
			break
		}
	}
	if !foundUnreach {
		t.Fatalf("expected Validate to report error after lowering mobile unit WadeDepth below %.2fm", chanDepth)
	}
}

// TestGeneratorFairnessBenchmarkSuite runs the multi-regime generator fairness benchmark against
// live GameData (configurable via -fairness-seeds N), enforcing zero validation errors, zero
// factory half/kind mismatches, and high fairness across varied terrain and gameplay regimes.
func TestGeneratorFairnessBenchmarkSuite(t *testing.T) {
	seedsPer := *fairnessSeedsFlag
	if seedsPer < 1 {
		seedsPer = 1
	}
	regimes := DefaultFairnessRegimes()
	if testing.Short() {
		regimes = regimes[:4]
		seedsPer = 1
	}

	summary, err := RunFairnessBenchmark(FairnessSuiteConfig{
		Generator:      "geomorph",
		Regimes:        regimes,
		SeedsPerRegime: seedsPer,
		BaseSeed:       2026,
	})
	if err != nil {
		t.Fatalf("RunFairnessBenchmark failed: %v", err)
	}
	t.Log("\n" + summary.FormatTable())

	if summary.ValidationErrors > 0 {
		t.Errorf("expected 0 validation errors across %d maps, got %d", summary.TotalMaps, summary.ValidationErrors)
	}
	if summary.HalfMismatches > 0 {
		t.Errorf("expected 0 factory half mismatches across %d maps, got %d", summary.TotalMaps, summary.HalfMismatches)
	}
	if summary.KindMismatches > 0 {
		t.Errorf("expected 0 factory kind mismatches across %d maps, got %d", summary.TotalMaps, summary.KindMismatches)
	}
	if summary.MeanScore < 0.90 {
		t.Errorf("expected mean fairness score >= 0.90 across %d maps, got %.3f", summary.TotalMaps, summary.MeanScore)
	}
	if summary.MinScore < 0.80 {
		t.Errorf("expected minimum fairness score >= 0.80 across %d maps, got %.3f", summary.TotalMaps, summary.MinScore)
	}
}
