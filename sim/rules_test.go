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

func TestDefaultStarterCrewsByMapSize(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	checkMap := func(mapName string, wantGrunts, wantBuggies, wantLights int) {
		t.Helper()
		pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/"+mapName)
		if err != nil {
			t.Fatalf("ReadPackageFS(%s): %v", mapName, err)
		}
		ter := terrain.New(pkg, gd)
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 91, PhysFactory: box2d.New})
		defer w.Destroy()
		w.SpawnStarterSquads()

		for team := 0; team < 2; team++ {
			grunts, buggies, lights, others, turrets := 0, 0, 0, 0, 0
			var hqPos vec.Vec2
			var turPos vec.Vec2
			for _, u := range w.Units() {
				if u.Team != team || !u.Kind.IsAlive() {
					continue
				}
				if u.IsHQ {
					hqPos = u.Pos
				} else if u.TypeKey == "gun_turret" {
					if u.UnderConstruction {
						t.Fatalf("%s team %d starter HQ turret should start fully built", mapName, team)
					}
					turrets++
					turPos = u.Pos
				}
				if u.Kind != sim.EntityVehicle {
					continue
				}
				switch u.TypeKey {
				case "grunt_robot":
					grunts++
				case "scout_buggy":
					buggies++
				case "light_tank":
					lights++
				default:
					others++
				}
			}
			if grunts != wantGrunts || buggies != wantBuggies || lights != wantLights || others != 0 {
				t.Fatalf("%s team %d starter crew = (%d grunts, %d buggies, %d lights, %d others), want (%d, %d, %d, 0)",
					mapName, team, grunts, buggies, lights, others, wantGrunts, wantBuggies, wantLights)
			}
			if turrets != 1 || turPos.Dist(hqPos) > 26.0 {
				t.Fatalf("%s team %d expected 1 starter turret near HQ (got %d, dist=%.1f)", mapName, team, turrets, turPos.Dist(hqPos))
			}
		}
	}
	checkMap("phase1_tiny", 2, 1, 1)
	checkMap("phase1_main", 2, 1, 1)
	checkMap("phase1_huge", 2, 1, 1)
}

func TestBuggyMachinegunVsSoftAndArmoredTargets(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	// Build a clean flat open arena with combat enabled (no hills or obstacles blocking LOF).
	wBase, _, err := sim.BuildSandboxScene("factory", 101, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene: %v", err)
	}
	flatTer := wBase.Terrain()
	wBase.Destroy()

	// 1. Buggy vs enemy Buggy (soft) on flat open ground: rapid MG bullets should shred it quickly
	wSoft := sim.NewWorld(flatTer, gd, sim.WorldConfig{Seed: 101, PhysFactory: box2d.New})
	defer wSoft.Destroy()
	b0 := wSoft.SpawnUnit("scout_buggy", 0, vec.V2(50, 90), 0, false)
	b1 := wSoft.SpawnUnit("scout_buggy", 1, vec.V2(74, 90), 0, false)
	wSoft.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{b0}})
	wSoft.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{b1}})
	softKilled := false
	for tick := 0; tick < 120; tick++ {
		wSoft.Step()
		alive := false
		for _, u := range wSoft.Units() {
			if u.ID == b1 && u.Kind.IsAlive() {
				alive = true
			}
		}
		if !alive {
			softKilled = true
			break
		}
	}
	if !softKilled {
		t.Fatalf("expected scout_buggy MG to shred enemy soft-armored scout_buggy within 4s")
	}

	// 2. Buggy vs Assault Tank front (armored) on flat open ground: barely scratches HP
	wArm := sim.NewWorld(flatTer, gd, sim.WorldConfig{Seed: 102, PhysFactory: box2d.New})
	defer wArm.Destroy()
	b2 := wArm.SpawnUnit("scout_buggy", 0, vec.V2(50, 90), 0, false)
	tank := wArm.SpawnUnit("heavy_tank", 1, vec.V2(74, 90), 3.14159265, false)
	wArm.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{b2}})
	wArm.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tank}})
	for tick := 0; tick < 60; tick++ {
		wArm.Step()
	}
	for _, u := range wArm.Units() {
		if u.ID == tank {
			lost := u.MaxHP - u.HP
			if lost <= 0 || lost > 20.0 {
				t.Fatalf("buggy MG dealt %.1f dmg to Assault Tank front in 2s (expected tiny scratch 0 < dmg <= 20)", lost)
			}
		}
	}
}
