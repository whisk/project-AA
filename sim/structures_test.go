package sim_test

import (
	"math"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// newSectorTestTerrain builds a flat 256x128 3-sector map:
//   - Sector 0 (x < 80): Blue home sector with HQ at (32, 64)
//   - Sector 1 (80 <= x < 176): Neutral capturable sector with Flag at (128, 64) and Factory at (128, 40)
//   - Sector 2 (x >= 176): Red home sector with HQ at (224, 64)
func newSectorTestTerrain(gd *data.GameData) *terrain.Terrain {
	const W, H = 256, 128
	sw := W / mapfmt.SurfaceCellSize
	sh := H / mapfmt.SurfaceCellSize
	wl := gd.Physics.WaterLevel
	if wl <= 0 {
		wl = 2.0
	}
	baseH := wl + 2.5

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "test_sectors",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: wl,
			Sectors: []mapfmt.SectorSpec{
				{ID: 0, Name: "blue_home", HomePlayer: 0, HasFlag: false, CenterPos: vec.V2(40, 64), Income: gd.Economy.HomeSectorIncome},
				{ID: 1, Name: "mid_fac", HomePlayer: -1, HasFlag: true, FlagPos: vec.V2(128, 64), CenterPos: vec.V2(128, 64), HasFactory: true, FactoryPos: vec.V2(128, 40), Income: gd.Economy.SectorIncome},
				{ID: 2, Name: "red_home", HomePlayer: 1, HasFlag: false, CenterPos: vec.V2(216, 64), Income: gd.Economy.HomeSectorIncome},
			},
			HQs: []mapfmt.HQSpec{
				{Player: 0, SectorID: 0, Pos: vec.V2(32, 64)},
				{Player: 1, SectorID: 2, Pos: vec.V2(224, 64)},
			},
			Factories: []mapfmt.FactorySpec{
				{ID: 1, SectorID: 1, Pos: vec.V2(128, 40)},
			},
		},
		Heights:    make([]float32, W*H),
		Surfaces:   make([]uint8, sw*sh),
		SectorGrid: make([]int16, sw*sh),
	}
	for i := range pkg.Heights {
		pkg.Heights[i] = float32(baseH)
	}
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			wx := cx * mapfmt.SurfaceCellSize
			sid := int16(1)
			if wx < 80 {
				sid = 0
			} else if wx >= 176 {
				sid = 2
			}
			pkg.SectorGrid[cy*sw+cx] = sid
		}
	}
	return terrain.New(pkg, gd)
}

func findStructureByType(w *sim.World, typeKey string, sectorID int) *sim.UnitSnapshot {
	for _, u := range w.Units() {
		if u.Kind == sim.EntityStructure && u.TypeKey == typeKey && (sectorID < 0 || u.SectorID == sectorID) {
			cp := u
			return &cp
		}
	}
	return nil
}

func TestSectorCaptureFlipsFactoryClearsQueueKeepsTurretOwner(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	ter := newSectorTestTerrain(gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 501, PhysFactory: box2d.New, DisableCombat: true})
	defer w.Destroy()

	// Initial state: sector 1 neutral, factory neutral, blue income = homeSectorIncome (8/s)
	if w.SectorOwner(1) != -1 {
		t.Fatalf("expected sector 1 neutral initially, got %d", w.SectorOwner(1))
	}
	fac := findStructureByType(w, "factory", 1)
	if fac == nil || fac.Team != -1 || !fac.Indestructible {
		t.Fatalf("expected neutral indestructible factory in sector 1, got %+v", fac)
	}
	econ0 := w.PlayerEconomy(0)
	if math.Abs(econ0.IncomeRate-gd.Economy.HomeSectorIncome) > 1e-6 {
		t.Fatalf("expected initial blue income %.1f, got %.1f", gd.Economy.HomeSectorIncome, econ0.IncomeRate)
	}

	// Blue tank captures sector 1 in 3.0s (90 ticks)
	blueCap := w.SpawnUnit("light_tank", 0, vec.V2(128, 66), 0, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{blueCap}})
	for i := 0; i < 95; i++ {
		w.Step()
	}
	if w.SectorOwner(1) != 0 {
		t.Fatalf("expected blue to capture sector 1, owner=%d", w.SectorOwner(1))
	}
	fac = findStructureByType(w, "factory", 1)
	if fac == nil || fac.Team != 0 {
		t.Fatalf("expected factory in sector 1 to flip to blue, got %+v", fac)
	}
	wantInc := gd.Economy.HomeSectorIncome + gd.Economy.SectorIncome
	if got := w.PlayerEconomy(0).IncomeRate; math.Abs(got-wantInc) > 1e-6 {
		t.Fatalf("expected blue income %.1f after capture, got %.1f", wantInc, got)
	}

	// Blue queues 2 medium tanks at the captured factory and places a gun turret in sector 1
	w.Enqueue(sim.Command{Kind: sim.CmdQueueUnit, Player: 0, UnitIDs: []uint32{fac.ID}, Arg: "medium_tank"})
	w.Enqueue(sim.Command{Kind: sim.CmdQueueUnit, Player: 0, UnitIDs: []uint32{fac.ID}, Arg: "medium_tank"})
	w.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(104, 92)})
	w.Step()
	fac = findStructureByType(w, "factory", 1)
	if len(fac.BuildQueue) != 2 {
		t.Fatalf("expected 2 queued units in captured factory, got %v", fac.BuildQueue)
	}
	turret := findStructureByType(w, "gun_turret", -1)
	if turret == nil || turret.Team != 0 {
		t.Fatalf("expected blue gun_turret placed in sector 1, got %+v", turret)
	}

	// Move Blue tank away, place Red tank on flag -> direct Blue->Red flip in 3s clears factory queue,
	// flips factory to Red, but keeps Blue's turret owned by Blue!
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{blueCap}, Target: vec.V2(40, 64)})
	redCap := w.SpawnUnit("light_tank", 1, vec.V2(128, 62), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{redCap}})
	for i := 0; i < 150; i++ {
		w.Step()
	}
	if w.SectorOwner(1) != 1 {
		t.Fatalf("expected red to flip sector 1 directly from blue, owner=%d", w.SectorOwner(1))
	}
	fac = findStructureByType(w, "factory", 1)
	if fac.Team != 1 || len(fac.BuildQueue) != 0 {
		t.Fatalf("expected factory to flip to red with cleared queue, got team=%d queue=%v", fac.Team, fac.BuildQueue)
	}
	turret = findStructureByType(w, "gun_turret", -1)
	if turret == nil || turret.Team != 0 {
		t.Fatalf("turret must keep its original owner (0) after sector flips, got %+v", turret)
	}
}

func TestFactoryProductionFlowSlowdownRepeatRallyAndDeterminism(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	ter := newSectorTestTerrain(gd)

	runOnce := func() string {
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 502, PhysFactory: box2d.New, DisableCombat: true})
		defer w.Destroy()

		hq := findStructureByType(w, "hq", 0)
		if hq == nil {
			t.Fatalf("missing blue HQ")
		}
		rally := vec.V2(68, 64)
		w.Enqueue(sim.Command{Kind: sim.CmdSetRally, Player: 0, UnitIDs: []uint32{hq.ID}, Target: rally})
		w.Enqueue(sim.Command{Kind: sim.CmdQueueUnit, Player: 0, UnitIDs: []uint32{hq.ID}, Arg: "light_tank"})
		w.Enqueue(sim.Command{Kind: sim.CmdQueueUnit, Player: 0, UnitIDs: []uint32{hq.ID}, Arg: "medium_tank"})
		w.Enqueue(sim.Command{Kind: sim.CmdDequeueUnit, Player: 0, UnitIDs: []uint32{hq.ID}, Value: 1}) // remove medium_tank
		w.Enqueue(sim.Command{Kind: sim.CmdToggleRepeat, Player: 0, UnitIDs: []uint32{hq.ID}})
		w.Step()

		hq = findStructureByType(w, "hq", 0)
		if len(hq.BuildQueue) != 1 || hq.BuildQueue[0] != "light_tank" || !hq.RepeatQueue {
			t.Fatalf("unexpected HQ queue state after dequeue+repeat: queue=%v repeat=%v", hq.BuildQueue, hq.RepeatQueue)
		}

		// Light tank costs 60 / 6s = 10/s. With 300 stored + 8/s income, completes in ~6s (180 ticks) at 100% eff.
		// Run 260 ticks so first tank spawns and drives toward rally, and repeat loop keeps light_tank queued.
		for i := 0; i < 260; i++ {
			w.Step()
		}
		var produced []sim.UnitSnapshot
		for _, u := range w.Units() {
			if u.Kind == sim.EntityVehicle && u.Team == 0 && u.TypeKey == "light_tank" {
				produced = append(produced, u)
			}
		}
		if len(produced) < 1 {
			t.Fatalf("expected HQ to produce at least 1 light_tank in 260 ticks")
		}
		if produced[0].Pos.Dist(rally) > 18.0 {
			t.Fatalf("expected produced tank to march toward rally %v, pos=%v", rally, produced[0].Pos)
		}
		hq = findStructureByType(w, "hq", 0)
		if len(hq.BuildQueue) != 1 || hq.BuildQueue[0] != "light_tank" {
			t.Fatalf("expected repeat queue to keep light_tank active, got %v", hq.BuildQueue)
		}

		// Now start 3 turrets simultaneously in home sector (3 x 200/15 = 40/s + HQ 10/s = 50/s >> 8/s income)
		// to drain stored buffer and verify proportional slowdown (efficiency < 1.0, stored >= 0).
		w.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(24, 24)})
		w.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(44, 24)})
		w.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(64, 24)})
		sawSlowdown := false
		for i := 0; i < 260; i++ {
			w.Step()
			ec := w.PlayerEconomy(0)
			if ec.Stored < -1e-6 {
				t.Fatalf("stored resources went negative: %.4f", ec.Stored)
			}
			if ec.Efficiency < 0.95 && ec.DemandRate > ec.IncomeRate {
				sawSlowdown = true
			}
		}
		if !sawSlowdown {
			ec := w.PlayerEconomy(0)
			t.Fatalf("expected proportional flow slowdown under heavy demand, end econ=%+v", ec)
		}
		return w.StateHash()
	}

	h1 := runOnce()
	h2 := runOnce()
	if h1 != h2 {
		t.Fatalf("economy/factory determinism mismatch: %s != %s", h1, h2)
	}
}

func TestTurretPlacementValidationConstructionAndFiring(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	ter := newSectorTestTerrain(gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 503, PhysFactory: box2d.New})
	defer w.Destroy()

	// 1. Validation rules
	if ok, _ := w.CanPlaceDefence(0, "gun_turret", vec.V2(128, 90)); ok {
		t.Fatalf("must reject turret placement in unowned neutral sector")
	}
	if ok, _ := w.CanPlaceDefence(0, "gun_turret", vec.V2(200, 90)); ok {
		t.Fatalf("must reject turret placement in enemy sector")
	}
	if ok, _ := w.CanPlaceDefence(0, "gun_turret", vec.V2(32, 64)); ok {
		t.Fatalf("must reject turret placement overlapping own HQ")
	}
	if ok, reason := w.CanPlaceDefence(0, "gun_turret", vec.V2(64, 64)); !ok {
		t.Fatalf("expected valid home-sector placement at (64,64), rejected: %s", reason)
	}

	// Place 3 turrets in home sector; 4th must be rejected (MaxDefencesPerSector == 3)
	w.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(64, 64)})
	w.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(20, 24)})
	w.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(40, 24)})
	w.Step()
	if ok, _ := w.CanPlaceDefence(0, "gun_turret", vec.V2(60, 24)); ok {
		t.Fatalf("must reject 4th turret in same sector (max %d)", gd.Economy.MaxDefencesPerSector)
	}

	// Clean world with 1 turret and 1 stationary light tank at 74u (inside turret's 88u range, outside light tank's 60u range)
	w2 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 504, PhysFactory: box2d.New})
	defer w2.Destroy()
	w2.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(64, 64)})
	target := w2.SpawnUnit("light_tank", 1, vec.V2(138, 64), math.Pi, false) // 74u away (> 60u light range, < 88u turret range)
	w2.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{target}})
	w2.Step()

	tur := findStructureByType(w2, "gun_turret", -1)
	if tur == nil || !tur.UnderConstruction {
		t.Fatalf("expected newly placed turret to start under construction, got %+v", tur)
	}
	if tur.HP > tur.MaxHP*0.15 {
		t.Fatalf("expected newly placed turret to start near 10%% HP, got %.1f/%.1f", tur.HP, tur.MaxHP)
	}

	// While under construction, turret MUST NOT fire; once complete, it MUST fire and damage the enemy!
	firedAfterComplete := false
	completed := false
	for tick := 0; tick < 560; tick++ {
		w2.Step()
		curTur := findStructureByType(w2, "gun_turret", -1)
		if curTur == nil {
			t.Fatalf("turret vanished at tick %d", tick)
		}
		if !curTur.UnderConstruction {
			completed = true
		}
		for _, sh := range w2.RecentShots() {
			if sh.ShooterID == curTur.ID && sh.Tick == w2.Tick()-1 {
				if curTur.UnderConstruction {
					t.Fatalf("turret fired while still under construction at tick %d (prog=%.2f)", tick, curTur.BuildProgress)
				}
				firedAfterComplete = true
			}
		}
	}
	if !completed {
		t.Fatalf("expected turret to finish construction within 560 ticks")
	}
	if !firedAfterComplete {
		t.Fatalf("expected completed turret to fire at enemy target in range")
	}
}

func TestHQDestructionTriggersWinCondition(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	ter := newSectorTestTerrain(gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 505, PhysFactory: box2d.New})
	defer w.Destroy()

	if w.Winner() != -1 {
		t.Fatalf("expected ongoing match (-1), got %d", w.Winner())
	}
	redHQ := findStructureByType(w, "hq", 2)
	if redHQ == nil {
		t.Fatalf("missing red HQ")
	}
	// Blast Red HQ until destroyed
	for i := 0; i < 40 && w.Winner() < 0; i++ {
		w.Explode(redHQ.Pos, 10, 200, 0.5, 250)
		w.Step()
	}
	if w.Winner() != 0 {
		t.Fatalf("expected Blue (0) to win after Red HQ destruction, got winner=%d", w.Winner())
	}

	// Verify Blue HQ destruction gives Red (1) the win
	w2 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 506, PhysFactory: box2d.New})
	defer w2.Destroy()
	blueHQ := findStructureByType(w2, "hq", 0)
	for i := 0; i < 40 && w2.Winner() < 0; i++ {
		w2.Explode(blueHQ.Pos, 10, 200, 0.5, 250)
		w2.Step()
	}
	if w2.Winner() != 1 {
		t.Fatalf("expected Red (1) to win after Blue HQ destruction, got winner=%d", w2.Winner())
	}
}

func TestUnderConstructionTurretDestroyedByHeavyTank(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	ter := newSectorTestTerrain(gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 507, PhysFactory: box2d.New})
	defer w.Destroy()

	// Blue starts building a gun_turret in home sector; let it reach ~40% build (6 seconds)
	w.Enqueue(sim.Command{Kind: sim.CmdBuildDefence, Player: 0, Arg: "gun_turret", Target: vec.V2(64, 64)})
	for i := 0; i < 180; i++ {
		w.Step()
	}
	tur := findStructureByType(w, "gun_turret", -1)
	if tur == nil || !tur.UnderConstruction {
		t.Fatalf("expected gun_turret still under construction at 6s, got %+v", tur)
	}

	// Single Red heavy tank fires at the mid-construction turret -> must stall construction & destroy it
	hv := w.SpawnUnit("heavy_tank", 1, vec.V2(104, 64), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdAttack, Player: 1, UnitIDs: []uint32{hv}, TargetUnitID: tur.ID, Target: tur.Pos})
	for i := 0; i < 360; i++ {
		w.Step()
		if findStructureByType(w, "gun_turret", -1) == nil {
			break
		}
	}
	if rem := findStructureByType(w, "gun_turret", -1); rem != nil {
		t.Fatalf("expected single heavy tank to destroy under-construction turret, still alive hp=%.1f/%.1f prog=%.2f",
			rem.HP, rem.MaxHP, rem.BuildProgress)
	}
}
