package sim

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// buildFacilityTestTerrain creates a clean flat 256x256 terrain with 4 sectors and multi-building
// complexes (Vehicle Factory, Power Station, Radar Complex, Repair Facility) for Milestone B tests.
func buildFacilityTestTerrain(t *testing.T, gd *data.GameData) *terrain.Terrain {
	t.Helper()
	const W, H = 256, 256
	sw, sh := W/2, H/2
	heights := make([]float32, W*H)
	for i := range heights {
		heights[i] = 10.0
	}
	surfaces := make([]uint8, sw*sh)
	sectorGrid := make([]int16, sw*sh)
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			if cx < sw/2 && cy < sh/2 {
				sectorGrid[cy*sw+cx] = 0 // Blue HQ
			} else if cx >= sw/2 && cy < sh/2 {
				sectorGrid[cy*sw+cx] = 1 // Blue-side facility sector
			} else if cx < sw/2 && cy >= sh/2 {
				sectorGrid[cy*sw+cx] = 2 // Plain flag sector
			} else {
				sectorGrid[cy*sw+cx] = 3 // Red HQ
			}
		}
	}
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "facility_test",
			Width:      W,
			Height:     H,
			MaxHeight:  40,
			WaterLevel: 2.0,
			Biome:      "abandoned_earth",
			Sectors: []mapfmt.SectorSpec{
				{ID: 0, Name: "Blue HQ", HomePlayer: 0, HasFlag: false, CenterPos: vec.V2(40, 40)},
				{ID: 1, Name: "North Plant", HomePlayer: -1, HasFlag: true, FlagPos: vec.V2(180, 30), CenterPos: vec.V2(180, 64)},
				{ID: 2, Name: "South Plain", HomePlayer: -1, HasFlag: true, FlagPos: vec.V2(64, 180), CenterPos: vec.V2(64, 180)},
				{ID: 3, Name: "Red HQ", HomePlayer: 1, HasFlag: false, CenterPos: vec.V2(210, 210)},
			},
			HQs: []mapfmt.HQSpec{
				{Player: 0, SectorID: 0, Pos: vec.V2(40, 40)},
				{Player: 1, SectorID: 3, Pos: vec.V2(210, 210)},
			},
			Facilities: []mapfmt.FacilitySpec{
				{
					ID:       1,
					Kind:     mapfmt.FacilityVehicleFactory,
					SectorID: 1,
					Modules: []mapfmt.FacilityModuleSpec{
						{TypeKey: "factory", Pos: vec.V2(150, 64), CanSpawnUnits: true, Weight: 1.0},
						{TypeKey: "factory", Pos: vec.V2(180, 64), CanSpawnUnits: true, Weight: 1.0},
						{TypeKey: "factory", Pos: vec.V2(210, 64), CanSpawnUnits: true, Weight: 1.0},
					},
				},
				{
					ID:          2,
					Kind:        mapfmt.FacilityPowerStation,
					SectorID:    1,
					PowerOutput: 18.0, // explicit map-defined power plant output!
					Standalone:  true,
					Modules: []mapfmt.FacilityModuleSpec{
						{TypeKey: "power_generator", Pos: vec.V2(150, 96), Weight: 1.0},
						{TypeKey: "power_cooling_tower", Pos: vec.V2(184, 96), Weight: 1.0},
					},
				},
			},
		},
		Heights:    heights,
		Surfaces:   surfaces,
		SectorGrid: sectorGrid,
	}
	return terrain.New(pkg, gd)
}

func TestFacilityComplexDegradationBayFailoverAndEngineerRebuild(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	ter := buildFacilityTestTerrain(t, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: 7})
	defer w.Destroy()

	// Give Sector 1 to Blue so Blue owns both the 3-hall Factory and 2-module Power Station.
	w.capture.SetOwner(1, 0)
	w.flipSectorFacilities(1, 0)

	// 1. Verify map-defined Power-Station-only economy: HQ base (10/s) + map-defined Power Plant (18.0/s) = 28.0/s.
	// Capturing plain Sector 2 must NOT add energy on Power-Station maps!
	incBeforePlain := w.playerPowerIncome(0)
	if math.Abs(incBeforePlain-28.0) > 0.01 {
		t.Fatalf("expected Blue power income = 28.0/s (HQ 10 + map Power 18.0), got %.2f", incBeforePlain)
	}
	w.capture.SetOwner(2, 0)
	incAfterPlain := w.playerPowerIncome(0)
	if math.Abs(incAfterPlain-incBeforePlain) > 1e-6 {
		t.Fatalf("plain flag sector should give 0 extra energy on Power-Station map: before=%.2f after=%.2f", incBeforePlain, incAfterPlain)
	}

	// 2. Verify collapsing 1 of 2 equal-weight Power Plant modules halves map PowerOutput (18 -> 9 -> total 19.0/s)
	// & leaves a repairable rubble shell.
	powFC := w.facilityByID[2]
	genMod := w.units[powFC.ModuleIDs[0]]
	genMod.HP = 0
	w.Step()
	if !genMod.Collapsed || genMod.PartKind != PartWreckHull {
		t.Fatalf("expected 0-HP power_generator to collapse into PartWreckHull rubble shell (collapsed=%v part=%v)", genMod.Collapsed, genMod.PartKind)
	}
	if incDropped := w.playerPowerIncome(0); math.Abs(incDropped-19.0) > 0.01 {
		t.Fatalf("expected power income to drop 28.0 -> 19.0 after 1/2 generator collapse, got %.2f", incDropped)
	}

	// 3. Verify unified 3-module Factory selection deduplication & proportional build speed degradation.
	facFC := w.facilityByID[1]
	if alive, total, eff := facFC.ModuleCounts(w); alive != 3 || total != 3 || math.Abs(eff-1.0) > 1e-6 {
		t.Fatalf("expected 3/3 factory efficiency 1.0, got %d/%d eff=%.3f", alive, total, eff)
	}
	// Passing ALL 3 sibling module IDs in CmdQueueUnit must queue exactly ONE unit (not 3)!
	w.Enqueue(Command{
		Kind:    CmdQueueUnit,
		Player:  0,
		UnitIDs: append([]uint32(nil), facFC.ModuleIDs...),
		Arg:     "scout_buggy",
	})
	w.Step()
	if len(facFC.BuildQueue) != 1 {
		t.Fatalf("expected deduplicated CmdQueueUnit across 3 sibling bays to queue 1 unit, got %d", len(facFC.BuildQueue))
	}
	fullDraw := facFC.BuildDrawRate
	if fullDraw <= 0 {
		t.Fatalf("expected positive factory buildDrawRate at 3/3 intact, got %.3f", fullDraw)
	}

	// Destroy bays 0 and 1 -> efficiency drops to 1/3 (~33%), build draw drops proportionally,
	// and completed unit rolls out seamlessly from surviving bay 2!
	w.units[facFC.ModuleIDs[0]].HP = 0
	w.units[facFC.ModuleIDs[1]].HP = 0
	w.Step()
	if alive, total, eff := facFC.ModuleCounts(w); alive != 1 || total != 3 || math.Abs(eff-1.0/3.0) > 0.01 {
		t.Fatalf("expected 1/3 factory eff=0.333, got %d/%d eff=%.3f", alive, total, eff)
	}
	w.Step()
	thirdDraw := facFC.BuildDrawRate
	if math.Abs(thirdDraw-fullDraw/3.0) > 0.15 {
		t.Fatalf("expected 1/3 surviving bay draw rate (~%.2f) to be ~1/3 of full draw (%.2f), got %.2f", fullDraw/3.0, fullDraw, thirdDraw)
	}

	// Run ticks until the scout_buggy finishes and verify it rolls out from bay 2 (the ONLY intact bay!).
	survivingBayPos := w.units[facFC.ModuleIDs[2]].Pos
	var spawnedOrigin vec.Vec2
	foundBuggy := false
	for tick := 0; tick < 2400 && !foundBuggy; tick++ {
		w.Step()
		for _, id := range w.order {
			u := w.units[id]
			if u.Kind == EntityVehicle && u.TypeKey == "scout_buggy" && u.Team == 0 {
				spawnedOrigin = u.rolloutOrigin
				foundBuggy = true
				break
			}
		}
	}
	if !foundBuggy {
		t.Fatalf("expected degraded 1/3 factory to still complete scout_buggy")
	}
	if spawnedOrigin.Dist(survivingBayPos) > 1.0 {
		t.Fatalf("expected unit to fail over and exit from surviving bay 2 %v, got rolloutOrigin %v", survivingBayPos, spawnedOrigin)
	}

	// 4. Verify offline-until-100% Engineer rebuild of collapsed power_generator!
	engID := w.SpawnUnit("engineer", 0, genMod.Pos.Add(vec.V2(0, 10.0)), 0, false)
	w.Enqueue(Command{
		Kind:         CmdRepair,
		Player:       0,
		UnitIDs:      []uint32{engID},
		TargetUnitID: genMod.ID,
		Target:       genMod.Pos,
	})
	sawMidOffline := false
	rebuilt := false
	for tick := 0; tick < 2100; tick++ {
		w.Step()
		if genMod.HP > genMod.MaxHP*0.30 && genMod.HP < genMod.MaxHP*0.95 {
			if !genMod.Collapsed {
				t.Fatalf("collapsed module came online prematurely at %.0f/%.0f HP (must stay offline until 100%%!)", genMod.HP, genMod.MaxHP)
			}
			if math.Abs(w.playerPowerIncome(0)-19.0) > 0.01 {
				t.Fatalf("power income rose before collapsed module reached 100%% HP: %.2f", w.playerPowerIncome(0))
			}
			sawMidOffline = true
		}
		if !genMod.Collapsed && genMod.HP >= genMod.MaxHP-0.1 {
			rebuilt = true
			break
		}
	}
	if !sawMidOffline || !rebuilt {
		t.Fatalf("expected Engineer to rebuild collapsed module while offline until 100%% (sawMid=%v rebuilt=%v hp=%.1f/%.1f collapsed=%v)",
			sawMidOffline, rebuilt, genMod.HP, genMod.MaxHP, genMod.Collapsed)
	}
	if incRestored := w.playerPowerIncome(0); math.Abs(incRestored-28.0) > 0.01 {
		t.Fatalf("expected power income restored to 28.0/s after 100%% rebuild, got %.2f", incRestored)
	}
}

func TestRadarSpottingAndFreeRepairFacilityBays(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	ter := buildFacilityTestTerrain(t, gd)
	w := NewWorld(ter, gd, WorldConfig{Seed: 19})
	defer w.Destroy()

	w.capture.SetOwner(1, 0)
	w.flipSectorFacilities(1, 0)

	// Spawn a single-building redesigned Radar Station (220u) and a single-building twin-lane Repair Facility (2 bays) in Sector 1.
	radarID := w.SpawnFacilityComplex(mapfmt.FacilitySpec{
		ID:         10,
		Kind:       mapfmt.FacilityRadar,
		SectorID:   1,
		Standalone: true,
		Modules: []mapfmt.FacilityModuleSpec{
			{TypeKey: "radar_array", Pos: vec.V2(120, 140), Weight: 1.0}, // 220u
		},
	}, true)
	repID := w.SpawnFacilityComplex(mapfmt.FacilitySpec{
		ID:       11,
		Kind:     mapfmt.FacilityRepair,
		SectorID: 1,
		Modules: []mapfmt.FacilityModuleSpec{
			{TypeKey: "repair_bay", Pos: vec.V2(80, 130), Weight: 1.0}, // 2 simultaneous slots
		},
	}, true)
	w.Step()

	// 1. Single-building Radar spots enemy at 100u away (inside 220u ring) and goes offline at 0 HP.
	radarFC := w.facilityByID[radarID]
	if rFull := radarFC.RadarRadius(w); math.Abs(rFull-220.0) > 0.1 {
		t.Fatalf("expected 1-building Radar Station radius 220u, got %.1f", rFull)
	}
	farPt := radarFC.Center(w).Add(vec.V2(0, 100))
	if !w.isSpottedByTeam(0, farPt) {
		t.Fatalf("expected Radar Station to spot point inside 220u ring")
	}
	w.units[radarFC.ModuleIDs[0]].HP = 0
	w.Step()
	if rOff := radarFC.RadarRadius(w); rOff > 0.01 {
		t.Fatalf("expected collapsed Radar Station radius 0u, got %.1f", rOff)
	}

	// 2. Single-building twin-lane Repair Facility heals TWO damaged units simultaneously at ~135 HP/s with 0 energy cost!
	repFC := w.facilityByID[repID]
	bay := w.units[repFC.ModuleIDs[0]]
	tankA := w.SpawnUnit("medium_tank", 0, bay.Pos.Add(vec.V2(0, 11.0)), 0, false)
	tankB := w.SpawnUnit("medium_tank", 0, bay.Pos.Add(vec.V2(0, -11.0)), 0, false)
	w.units[tankA].HP = 50
	w.units[tankB].HP = 50

	storedBefore := w.PlayerEconomy(0).Stored
	w.Step()
	if len(w.RepairLinks()) != 2 {
		t.Fatalf("expected 2 simultaneous repair links from single twin-lane Repair Facility, got %d", len(w.RepairLinks()))
	}
	// Step ~2 seconds (65 ticks): at 135 HP/s, both 320-HP tanks heal completely!
	for i := 0; i < 65; i++ {
		w.Step()
	}
	if w.units[tankA].HP < w.units[tankA].MaxHP-1.0 || w.units[tankB].HP < w.units[tankB].MaxHP-1.0 {
		t.Fatalf("expected twin-lane Repair Facility to heal both tanks in ~2s, got tankA=%.1f/%.1f tankB=%.1f/%.1f",
			w.units[tankA].HP, w.units[tankA].MaxHP, w.units[tankB].HP, w.units[tankB].MaxHP)
	}
	if w.PlayerEconomy(0).Stored < storedBefore {
		t.Fatalf("expected Repair Facility to be FREE (no energy spent), stored dropped %.1f -> %.1f",
			storedBefore, w.PlayerEconomy(0).Stored)
	}
	// Collapse Repair Facility -> 0 active repair slots!
	bay.HP = 0
	w.Step()
	w.units[tankA].HP = 50
	w.units[tankB].HP = 50
	w.Step()
	if len(w.RepairLinks()) != 0 {
		t.Fatalf("expected 0 repair links when Repair Facility is collapsed, got %d", len(w.RepairLinks()))
	}
}
