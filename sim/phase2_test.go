package sim_test

import (
	"math"
	"strings"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

const flat256x192Sketch = `
size 256x192
cell 16
biome temperate
heights
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
  1111111111111111
features
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
  ................
markers
  hq 0,0
`

func loadFlatTestWorld(t *testing.T, gd *data.GameData, disableCombat bool) *sim.World {
	t.Helper()
	sk, err := mapfmt.ParseSketch(strings.NewReader(flat256x192Sketch))
	if err != nil {
		t.Fatalf("ParseSketch: %v", err)
	}
	cfg := mapgen.DefaultRefineConfig("flat_test", 101)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	pkg, _, err := mapgen.Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine: %v", err)
	}
	pkg.Meta.HQs = nil
	pkg.Meta.Factories = nil
	pkg.Meta.Sectors = nil
	pkg.Meta.Obstacles = nil
	pkg.Meta.Trees = nil
	pkg.SectorGrid = nil
	ter := terrain.New(pkg, gd)
	return sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 101, PhysFactory: box2d.New, DisableCombat: disableCombat})
}

func TestPhase2TreesCrushingLaneOpeningAndShellRules(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w := loadFlatTestWorld(t, gd, false)
	defer w.Destroy()

	// Build a dense continuous forest barrier vertically from edge to edge (x=120..136, y=1..191)
	for x := 120.0; x <= 136.0; x += 3.2 {
		for y := 1.0; y <= 191.0; y += 3.2 {
			w.SpawnTree(vec.V2(x, y), 0.85, 11.0)
		}
	}

	ng := w.NavGrid()
	sx, sy := ng.WorldToCell(vec.V2(96, 96))
	gx, gy := ng.WorldToCell(vec.V2(160, 96))
	ciXS := terrain.ClassIndex(data.SizeXS)
	ciS := terrain.ClassIndex(data.SizeS)
	ciL := terrain.ClassIndex(data.SizeL)
	if !ng.SameComponent(ciXS, sx, sy, gx, gy) {
		t.Fatalf("expected XS foot robots to remain connected through dense forest")
	}
	if ng.SameComponent(ciS, sx, sy, gx, gy) {
		t.Fatalf("expected dense forest barrier to disconnect S-class vehicles before lane is crushed")
	}
	if !ng.SameComponent(ciL, sx, sy, gx, gy) {
		t.Fatalf("expected L-class heavy vehicle to remain connected through crushable forest")
	}

	// Verify CanopyOccluder is populated inside the forest
	midIdx := sy*w.Terrain().SurfCols + (sx+gx)/2
	if w.Terrain().CanopyOccluder[midIdx] <= 0 {
		t.Fatalf("expected CanopyOccluder > 0 inside forest belt")
	}

	// Drive an L-class Assault tank straight across the forest at y=96
	assault := w.SpawnUnit("heavy_tank", 0, vec.V2(102, 96), 0, false)
	w.Enqueue(sim.Command{
		Tick:    0,
		Player:  0,
		Kind:    sim.CmdMove,
		UnitIDs: []uint32{assault},
		Target:  vec.V2(164, 96),
	})

	reached := false
	sawFalling := false
	for i := 0; i < 420; i++ {
		w.Step()
		for _, u := range w.Units() {
			if u.ID == assault && u.Pos.X > 152 {
				reached = true
			}
			if u.PartKind == sim.PartTreeFallen && u.FallProgress > 0.1 {
				sawFalling = true
			}
		}
		if reached && sawFalling {
			break
		}
	}
	if !reached {
		t.Fatalf("expected L-class Assault tank to crush straight through forest to x>152")
	}
	if !sawFalling {
		t.Fatalf("expected crushed trees to transition into animated PartTreeFallen")
	}
	if !ng.SameComponent(ciS, sx, sy, gx, gy) {
		t.Fatalf("expected crushed lane through forest to connect S-class vehicles across the barrier")
	}
	if w.Terrain().CanopyOccluder[midIdx] != 0 {
		t.Fatalf("expected CanopyOccluder to clear to 0 along the crushed forest lane, got %.2f", w.Terrain().CanopyOccluder[midIdx])
	}

	// Shell cover check: fresh world with a single thick tree directly between shooter & target.
	// Low direct-fire light_tank hits the trunk; high-arc artillery clears the canopy!
	w2 := loadFlatTestWorld(t, gd, false)
	defer w2.Destroy()
	treeID := w2.SpawnTree(vec.V2(118, 96), 0.95, 11.0)
	_ = treeID
	shooter := w2.SpawnUnit("light_tank", 0, vec.V2(90, 96), 0, false)
	art := w2.SpawnUnit("artillery", 0, vec.V2(55, 96), 0, false)
	target := w2.SpawnUnit("heavy_tank", 1, vec.V2(146, 96), math.Pi, false)
	w2.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{shooter, art}})
	w2.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{target}})
	w2.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{target}, Value: float64(sim.HoldFire)})
	w2.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdAttack, UnitIDs: []uint32{art}, TargetUnitID: target})

	artFired := false
	for i := 0; i < 160; i++ {
		w2.Step()
		for _, sh := range w2.RecentShots() {
			if sh.ShooterID == art {
				artFired = true
			}
			if sh.ShooterID == shooter {
				t.Fatalf("expected light_tank direct-fire LOF to be blocked by intervening tree trunk")
			}
		}
		if artFired {
			break
		}
	}
	if !artFired {
		t.Fatalf("expected high-arc artillery to clear tree canopy and fire over forest")
	}
}

func TestPhase2RuinsCollapseToRubbleAndOpenNavAndVision(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w := loadFlatTestWorld(t, gd, false)
	defer w.Destroy()

	ruinPos := vec.V2(120, 96)
	w.SpawnStaticObstacle("ruin", ruinPos, 0, 5.0, 5.0, 7.5)

	cx, cy := w.NavGrid().WorldToCell(ruinPos)
	idx := cy*w.Terrain().SurfCols + cx
	baseH := w.Terrain().HeightAt(ruinPos.X, ruinPos.Y)
	if w.NavGrid().Passable(terrain.ClassIndex(data.SizeS), cx, cy) {
		t.Fatalf("expected standing ruin to block NavGrid cell")
	}
	if float64(w.Terrain().SolidOccluder[idx]) < baseH+5.0 {
		t.Fatalf("expected standing ruin to raise SolidOccluder above ground, got %.2f vs base %.2f", w.Terrain().SolidOccluder[idx], baseH)
	}
	prevSurfVer := w.Terrain().SurfaceVersion

	// Destroy the ruin (Stage 1 -> Stage 2 foundation -> cleared rubble) with heavy blasts
	w.Enqueue(sim.Command{Tick: 0, Player: -1, Kind: sim.CmdSandboxBlast, Target: ruinPos, Value: 3.0})
	w.Step()
	w.Enqueue(sim.Command{Tick: 1, Player: -1, Kind: sim.CmdSandboxBlast, Target: ruinPos, Value: 3.0})
	w.Step()
	w.Enqueue(sim.Command{Tick: 2, Player: -1, Kind: sim.CmdSandboxBlast, Target: ruinPos, Value: 3.0})
	w.Step()

	if w.Terrain().SurfaceVersion <= prevSurfVer {
		t.Fatalf("expected destroyed ruin to paint rubble and increment Terrain.SurfaceVersion")
	}
	if surf := w.Terrain().SurfaceAt(ruinPos.X, ruinPos.Y); surf.Name != "rubble" {
		t.Fatalf("expected terrain under collapsed ruin to become rubble, got %q", surf.Name)
	}
	if !w.NavGrid().Passable(terrain.ClassIndex(data.SizeS), cx, cy) {
		t.Fatalf("expected collapsed ruin cell to become passable in NavGrid")
	}
	if float64(w.Terrain().SolidOccluder[idx]) > baseH+0.5 {
		t.Fatalf("expected SolidOccluder to drop back to terrain height after ruin collapse, got %.2f vs %.2f", w.Terrain().SolidOccluder[idx], baseH)
	}
}

func TestPhase2FencesAndTankTrapsRules(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w := loadFlatTestWorld(t, gd, false)
	defer w.Destroy()

	// 1. Fence blocks S/M, does NOT block L, and direct-fire shells pass over it
	fencePos := vec.V2(120, 70)
	w.SpawnStaticObstacle("fence", fencePos, math.Pi*0.5, 4.5, 0.5, 1.2)
	fcx, fcy := w.NavGrid().WorldToCell(fencePos)
	if w.NavGrid().Passable(terrain.ClassIndex(data.SizeS), fcx, fcy) {
		t.Fatalf("expected fence to block S-class in NavGrid")
	}
	if !w.NavGrid().Passable(terrain.ClassIndex(data.SizeL), fcx, fcy) {
		t.Fatalf("expected fence to be passable/crushable for L-class in NavGrid")
	}

	// 2. Tank trap blocks ALL vehicle classes (S, M, L), allows XS robots, yet direct-fire shells fly cleanly over it!
	trapPos := vec.V2(120, 130)
	w.SpawnStaticObstacle("tank_trap", trapPos, 0, 1.3, 1.3, 1.4)
	tcx, tcy := w.NavGrid().WorldToCell(trapPos)
	for _, sc := range []data.SizeClass{data.SizeS, data.SizeM, data.SizeL} {
		ci := terrain.ClassIndex(sc)
		if w.NavGrid().Passable(ci, tcx, tcy) {
			t.Fatalf("expected tank_trap to block vehicle size class %s in NavGrid", sc)
		}
	}
	if !w.NavGrid().Passable(terrain.ClassIndex(data.SizeXS), tcx, tcy) {
		t.Fatalf("expected tank_trap to remain passable for XS foot robots in NavGrid")
	}

	// Direct-fire tanks on opposite sides of the tank trap should have clear LOF and damage each other
	blue := w.SpawnUnit("medium_tank", 0, vec.V2(96, 130), 0, false)
	red := w.SpawnUnit("medium_tank", 1, vec.V2(144, 130), math.Pi, false)
	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{blue}})
	w.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{red}})
	w.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{red}, Value: float64(sim.HoldFire)})

	redStartHP := gd.Units.Units["medium_tank"].HP
	damaged := false
	for i := 0; i < 120; i++ {
		w.Step()
		for _, u := range w.Units() {
			if u.ID == red && u.HP < redStartHP-1 {
				damaged = true
			}
		}
		if damaged {
			break
		}
	}
	if !damaged {
		t.Fatalf("expected direct-fire shells to pass cleanly over low tank_trap and hit enemy behind it")
	}
}

func TestPhase2NewArtilleryUnitsAndMLRSDeploySalvo(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	lraDef, ok := gd.Units.Units["long_range_artillery"]
	if !ok || lraDef.IsWheeled() || !lraDef.IsTracked() || !lraDef.FireWhenStopped {
		t.Fatalf("long_range_artillery spec invalid: %+v", lraDef)
	}
	mlrsDef, ok := gd.Units.Units["missile_launcher"]
	if !ok || mlrsDef.IsWheeled() || !mlrsDef.IsTracked() || !mlrsDef.FireWhenStopped || mlrsDef.Cost <= lraDef.Cost {
		t.Fatalf("missile_launcher must be tracked, fireWhenStopped, and pricier than LRA: mlrs=%+v lra=%.0f", mlrsDef, lraDef.Cost)
	}
	mlrsWep := gd.Weapons.Weapons[mlrsDef.Weapon]
	if mlrsWep.Salvo != 4 || mlrsWep.SetupSec < 2.0 || mlrsWep.Range < 220 || mlrsWep.MinRange > 40 {
		t.Fatalf("mlrs_rockets must have 4 rockets, >=2s setup, very long range, short minRange: %+v", mlrsWep)
	}
	howDef, ok := gd.Units.Units["howitzer_turret"]
	if !ok || !howDef.IsDefence || !howDef.Static {
		t.Fatalf("howitzer_turret must be a static defence: %+v", howDef)
	}

	// Test MLRS deploy delay + 4-rocket ripple salvo on a 256+ range map
	w, _, err := sim.BuildSandboxScene("ballistics", 202, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene(ballistics): %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	mlrs := w.SpawnUnit("missile_launcher", 0, vec.V2(42, 128), 0, false)
	target := w.SpawnUnit("heavy_tank", 1, vec.V2(242, 128), math.Pi, false) // 200u away!
	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{mlrs}})
	w.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{target}})
	w.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{target}, Value: float64(sim.HoldFire)})

	// For the first 2.4s (72 ticks), MLRS must still be deploying and NOT fire
	firedEarly := false
	for i := 0; i < 72; i++ {
		w.Step()
		for _, sh := range w.RecentShots() {
			if sh.ShooterID == mlrs {
				firedEarly = true
			}
		}
	}
	if firedEarly {
		t.Fatalf("expected MLRS to wait through its %.1fs deploy/setup delay before firing", mlrsWep.SetupSec)
	}

	// After 3.0s setup completes, MLRS must fire a full 4-rocket ripple salvo!
	seenShotTicks := make(map[int64]bool)
	rocketShots := 0
	sawRocketProj := false
	for i := 0; i < 120; i++ {
		w.Step()
		for _, sh := range w.RecentShots() {
			if sh.ShooterID == mlrs && !seenShotTicks[sh.Tick] {
				seenShotTicks[sh.Tick] = true
				rocketShots++
			}
		}
		for _, p := range w.Projectiles() {
			if p.Kind == "rocket" {
				sawRocketProj = true
			}
		}
	}
	if rocketShots != 4 {
		t.Fatalf("expected MLRS to fire exactly 4-rocket ripple salvo after setup, got %d shots", rocketShots)
	}
	if !sawRocketProj {
		t.Fatalf("expected in-flight projectiles with Kind='rocket'")
	}
}

func TestPhase2GroupSpeedMatchingAndAltFullSpeed(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	runTrial := func(fullSpeed bool) (buggyX, heavyX float64) {
		w := loadFlatTestWorld(t, gd, false)
		defer w.Destroy()
		// Paved road contrasts wheeled buggy highway speed (~14.7 u/s) against Assault tank (~9.5 u/s),
		// whereas off-road grass converges them by design.
		if roadID, ok := gd.Surfaces.SurfaceID("road"); ok {
			for i := range w.Terrain().Surfaces {
				w.Terrain().Surfaces[i] = roadID
			}
		}
		buggy := w.SpawnUnit("scout_buggy", 0, vec.V2(40, 90), 0, false)
		heavy := w.SpawnUnit("heavy_tank", 0, vec.V2(40, 102), 0, false)
		w.Enqueue(sim.Command{
			Tick:      0,
			Player:    0,
			Kind:      sim.CmdMove,
			UnitIDs:   []uint32{buggy, heavy},
			Target:    vec.V2(220, 96),
			FullSpeed: fullSpeed,
		})
		for i := 0; i < 150; i++ { // 5.0 s transit
			w.Step()
		}
		for _, u := range w.Units() {
			if u.ID == buggy {
				buggyX = u.Pos.X
			} else if u.ID == heavy {
				heavyX = u.Pos.X
			}
		}
		return buggyX, heavyX
	}

	bxMatch, hxMatch := runTrial(false)
	bxFull, hxFull := runTrial(true)

	gapMatch := bxMatch - hxMatch
	gapFull := bxFull - hxFull
	if math.Abs(gapMatch) > 10.0 {
		t.Fatalf("expected speed-matched buggy (x=%.1f) and heavy (x=%.1f) to stay cohesive (gap=%.1f)", bxMatch, hxMatch, gapMatch)
	}
	if gapFull < 18.0 {
		t.Fatalf("expected Alt+right-click FullSpeed buggy (x=%.1f) to outpace heavy (x=%.1f) by >=18u, got gap=%.1f", bxFull, hxFull, gapFull)
	}
}

func TestPhase2DominationStatusAndReset(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_tiny")
	if err != nil {
		t.Fatalf("ReadPackageFS(phase1_tiny): %v", err)
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 303, PhysFactory: box2d.New, DisableCombat: true})
	defer w.Destroy()

	// Capture every non-home flag for Blue (team 0)
	var caps []uint32
	for _, s := range w.SectorStates() {
		if s.HasFlag {
			caps = append(caps, w.SpawnUnit("light_tank", 0, s.FlagPos, 0, false))
		}
	}
	if len(caps) == 0 {
		t.Fatalf("expected phase1_tiny to have capturable flags")
	}

	// Step 4.5s (135 ticks): flags capture in 3.0s, then domination countdown becomes active!
	for i := 0; i < 135; i++ {
		w.Step()
	}
	dom := w.Domination()
	if !dom.Active || dom.Team != 0 || dom.RemainingSec <= 0 || dom.RemainingSec >= dom.TotalSec {
		t.Fatalf("expected active Blue domination countdown after holding all sectors, got %+v", dom)
	}

	// Send a Red unit onto a flag while moving Blue capturers away -> loses domination & resets!
	w.Enqueue(sim.Command{Tick: w.Tick(), Player: 0, Kind: sim.CmdMove, UnitIDs: caps, Target: vec.V2(18, 64)})
	for _, s := range w.SectorStates() {
		if s.HasFlag {
			w.SpawnUnit("light_tank", 1, s.FlagPos, 0, false)
			break
		}
	}
	for i := 0; i < 150; i++ {
		w.Step()
	}
	if dom2 := w.Domination(); dom2.Active {
		t.Fatalf("expected domination countdown to reset when a sector is lost, got %+v", dom2)
	}
}

func TestPhase2ObstacleScenesDeterministic(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	for _, scene := range []string{"trees", "ruins", "traps", "artillery"} {
		w1, _, err := sim.BuildSandboxScene(scene, 404, gd, box2d.New)
		if err != nil {
			t.Fatalf("BuildSandboxScene(%s): %v", scene, err)
		}
		w2, _, err := sim.BuildSandboxScene(scene, 404, gd, box2d.New)
		if err != nil {
			w1.Destroy()
			t.Fatalf("BuildSandboxScene(%s) #2: %v", scene, err)
		}
		for i := 0; i < 120; i++ {
			w1.Step()
			w2.Step()
		}
		h1, h2 := w1.StateHash(), w2.StateHash()
		w1.Destroy()
		w2.Destroy()
		if h1 != h2 {
			t.Fatalf("scene %q non-deterministic: %s != %s", scene, h1, h2)
		}
	}
}
