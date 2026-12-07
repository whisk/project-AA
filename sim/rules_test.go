package sim_test

import (
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestMapRulesAsymmetricSpawnsAbandonedClaimAndWinModes(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadFrozenFixture: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_tiny")
	if err != nil {
		t.Fatalf("ReadPackageFS: %v", err)
	}

	// 1. Asymmetric StartUnits + AbandonedVehicles claim + Survive win condition
	startStored := 650.0
	enableEsc := true
	cpMeta := pkg.Meta
	cpMeta.AbandonedVehicles = []mapfmt.VehicleSpec{
		{Type: "medium_tank", Pos: vec.V2(42, 42)},
	}
	cpMeta.Rules = &mapfmt.MapRules{
		StartStored:      &startStored,
		AllowedUnits:     []string{"light_tank", "medium_tank"},
		EnableEscalation: &enableEsc,
		UnlockOverrides:  map[string]float64{"medium_tank": 30.0},
		StartUnits: []mapfmt.StartUnitSpec{
			{Player: 0, Type: "light_tank", Pos: vec.V2(40, 42), UsePos: true},
			{Player: 1, Type: "heavy_tank", Along: 18, Side: 0},
			{Player: 1, Type: "heavy_tank", Along: 18, Side: 8},
		},
		WinConditions: []mapfmt.WinConditionSpec{
			{Mode: mapfmt.WinSurvive, DefenderPlayer: 0, HoldSec: 2.0},
		},
	}
	customPkg := &mapfmt.MapPackage{
		Meta:       cpMeta,
		Heights:    pkg.Heights,
		Surfaces:   pkg.Surfaces,
		SectorGrid: pkg.SectorGrid,
	}
	ter := terrain.New(customPkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 55, PhysFactory: box2d.New, DisableCombat: true})
	defer w.Destroy()
	w.SpawnStarterSquads()

	if ec := w.PlayerEconomy(0); ec.Stored != 650 {
		t.Fatalf("expected map-overridden startStored=650, got %.1f", ec.Stored)
	}
	if roster := w.BuildableUnits(); len(roster) != 2 {
		t.Fatalf("expected 2 map-whitelisted buildable units, got %v", roster)
	}
	if ok, rem, _ := w.CanBuildUnit(0, "medium_tank"); ok || rem < 29 {
		t.Fatalf("expected medium_tank locked via map UnlockOverrides, got ok=%v rem=%.1f", ok, rem)
	}

	// Step 1 tick -> Blue light_tank at (40,42) claims neutral medium_tank at (42,42)!
	w.Step()
	blueVehicles := 0
	redVehicles := 0
	for _, u := range w.Units() {
		if u.Kind == sim.EntityVehicle {
			switch u.Team {
			case 0:
				blueVehicles++
			case 1:
				redVehicles++
			}
		}
	}
	if blueVehicles != 2 || redVehicles != 2 {
		t.Fatalf("expected asymmetric spawn + claimed vehicle -> Blue=2 Red=2, got Blue=%d Red=%d", blueVehicles, redVehicles)
	}

	// Step past 2.0s (60 ticks) -> Blue defender wins via WinSurvive
	for i := 0; i < 65 && w.Winner() < 0; i++ {
		w.Step()
	}
	if w.Winner() != 0 {
		t.Fatalf("expected defender player 0 to win via survive rule, got winner=%d", w.Winner())
	}

	// 2. SectorHold win condition
	cpMeta2 := pkg.Meta
	cpMeta2.Rules = &mapfmt.MapRules{
		NoDefaultSquad: true,
		WinConditions: []mapfmt.WinConditionSpec{
			{Mode: mapfmt.WinSectorHold, TargetSectors: 1, HoldSec: 1.0},
		},
	}
	ter2 := terrain.New(&mapfmt.MapPackage{
		Meta:       cpMeta2,
		Heights:    pkg.Heights,
		Surfaces:   pkg.Surfaces,
		SectorGrid: pkg.SectorGrid,
	}, gd)
	w2 := sim.NewWorld(ter2, gd, sim.WorldConfig{Seed: 56, PhysFactory: box2d.New})
	defer w2.Destroy()
	w2.SpawnStarterSquads()
	for i := 0; i < 35 && w2.Winner() < 0; i++ {
		w2.Step()
	}
	if w2.Winner() != 0 {
		t.Fatalf("expected player 0 to win 1-sector hold after 1.0s, got winner=%d", w2.Winner())
	}
}

func TestFactoryRolloutSceneOpensBayDoorAndSpawnsUnits(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadFrozenFixture: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("factory", 77, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene(factory): %v", err)
	}
	defer w.Destroy()

	sawDoorOpen := false
	sawRollout := false
	for i := 0; i < 120; i++ {
		w.Step()
		for _, u := range w.Units() {
			if u.Kind == sim.EntityStructure && u.DoorOpen > 0.5 {
				sawDoorOpen = true
			}
			if u.Kind == sim.EntityVehicle && u.RolloutProgress < 0.95 {
				sawRollout = true
			}
		}
	}
	if !sawDoorOpen || !sawRollout {
		t.Fatalf("expected factory rollout scene to open bay doors (%v) and roll out vehicles (%v)", sawDoorOpen, sawRollout)
	}
}
