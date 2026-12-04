package sim_test

import (
	"strings"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/mapgen"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/phys/chipmunk"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestWorldSandboxScenesAndDeterminism(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// 1. Determinism check across two identical runs of cliff + blast
	for _, scene := range []string{"push", "blast", "cliff", "wrecks", "water"} {
		w1, _, err := sim.BuildSandboxScene(scene, 42, gd, box2d.New)
		if err != nil {
			t.Fatalf("BuildSandboxScene(%s): %v", scene, err)
		}
		w2, _, err := sim.BuildSandboxScene(scene, 42, gd, box2d.New)
		if err != nil {
			t.Fatalf("BuildSandboxScene(%s) #2: %v", scene, err)
		}
		for i := 0; i < 180; i++ {
			w1.Step()
			w2.Step()
		}
		h1, h2 := w1.StateHash(), w2.StateHash()
		w1.Destroy()
		w2.Destroy()
		if h1 != h2 {
			t.Fatalf("scene %s non-deterministic: %s != %s", scene, h1, h2)
		}
	}

	// 2. Cliff scene: falling tank must take landing damage (HP < MaxHP or wrecked)
	wCliff, _, err := sim.BuildSandboxScene("cliff", 42, gd, box2d.New)
	if err != nil {
		t.Fatalf("cliff: %v", err)
	}
	for i := 0; i < 180; i++ {
		wCliff.Step()
	}
	tookFallDamage := false
	for _, u := range wCliff.Units() {
		if u.Wreck || u.HP < u.MaxHP {
			tookFallDamage = true
			break
		}
	}
	wCliff.Destroy()
	if !tookFallDamage {
		t.Fatalf("expected at least one cliff-falling tank to take landing damage")
	}

	// 3. Water scene: tanks driving into water must sink and disappear after ~3s
	wWater, _, err := sim.BuildSandboxScene("water", 42, gd, box2d.New)
	if err != nil {
		t.Fatalf("water: %v", err)
	}
	initLiving, _ := wWater.UnitCount()
	for i := 0; i < 300; i++ {
		wWater.Step()
	}
	afterLiving, afterWrecks := wWater.UnitCount()
	wWater.Destroy()
	if afterLiving >= initLiving {
		t.Fatalf("expected tanks driving into water to sink (before=%d after=%d)", initLiving, afterLiving)
	}
	if afterWrecks != 0 {
		t.Fatalf("sunk tanks must vanish without leaving wrecks, got %d wrecks", afterWrecks)
	}

	// 4. Chipmunk backend also runs cleanly via WorldConfig
	wChip, _, err := sim.BuildSandboxScene("blast", 42, gd, chipmunk.New)
	if err != nil {
		t.Fatalf("chipmunk blast: %v", err)
	}
	for i := 0; i < 120; i++ {
		wChip.Step()
	}
	if wChip.BackendName() != "chipmunk" {
		t.Fatalf("expected chipmunk backend, got %q", wChip.BackendName())
	}
	wChip.Destroy()
}

func TestWorldLarge2048MapSupport(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	// Quick 2048x2048 sketch with 64-unit cells (32x32 grid) verifies PLAN.md variable sizes acceptance
	var b strings.Builder
	b.WriteString("size 2048x2048\ncell 64\nbiome temperate\nheights\n")
	for r := 0; r < 32; r++ {
		b.WriteString("  " + strings.Repeat("1", 32) + "\n")
	}
	b.WriteString("features\n")
	for r := 0; r < 32; r++ {
		b.WriteString("  " + strings.Repeat(".", 32) + "\n")
	}
	b.WriteString("markers\n  hq 2,16\n  hq 29,16\n")

	sk, err := mapfmt.ParseSketch(strings.NewReader(b.String()))
	if err != nil {
		t.Fatalf("ParseSketch 2048: %v", err)
	}
	cfg := mapgen.DefaultRefineConfig("test_2048", 7)
	cfg.LevelHeight = gd.Physics.HeightLevelUnits
	cfg.WaterLevel = gd.Physics.WaterLevel
	cfg.GentleMaxSlope = gd.Physics.GentleMaxSlope
	cfg.MaxSlope = gd.Physics.MaxSlope
	pkg, _, err := mapgen.Refine(sk, cfg)
	if err != nil {
		t.Fatalf("Refine 2048: %v", err)
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7})
	defer w.Destroy()

	u := w.SpawnUnit("heavy_tank", 0, vec.V2(1024, 1024), 0, false)
	w.SetUnitDrive(u, 4.0, 0)
	for i := 0; i < 30; i++ {
		w.Step()
	}
	snaps := w.Units()
	if len(snaps) != 1 || snaps[0].Pos.X <= 1024.5 {
		t.Fatalf("expected tank to drive on 2048x2048 map, got %+v", snaps)
	}
}

func TestWorldFrictionAndProgressiveBreakup(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("push", 101, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene: %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	// 1. Coulomb friction test: a medium tank kicked by a non-lethal blast must stop within ~1.2 s
	mid := w.SpawnUnit("medium_tank", 0, vec.V2(64, 64), 0, false)
	snaps := w.Units()
	if len(snaps) != 1 || snaps[0].Parts != sim.MaskAllTankParts {
		t.Fatalf("expected intact 5-part tank, got parts=%v", snaps[0].Parts)
	}
	// Non-lethal blast slightly west of tank -> shoves east
	w.Explode(vec.V2(56, 64), 16.0, 220.0, 0.2, 40.0)
	for i := 0; i < 45; i++ { // 1.5 seconds
		w.Step()
	}
	posAt15 := w.Units()[0].Pos
	for i := 0; i < 30; i++ { // another 1.0 second
		w.Step()
	}
	posAt25 := w.Units()[0].Pos
	drift := posAt25.Dist(posAt15)
	if drift > 0.15 {
		t.Fatalf("expected Coulomb ground friction to bring tank to a stop, still drifted %.2f u", drift)
	}
	_ = mid

	// 2. Progressive 3-tier breakup test on a light tank
	w.ClearUnits()
	w.SpawnUnit("light_tank", 0, vec.V2(64, 64), 0, false)

	// Blast 1: destroy living tank -> Tier 1 (wreck hull + detached turret/parts, persistent!)
	w.Explode(vec.V2(61, 64), 16.0, 180.0, 0.7, 150.0)
	for i := 0; i < 20; i++ {
		w.Step()
	}
	var tier1Count int
	var tier1Pos vec.Vec2
	for _, u := range w.Units() {
		if u.BreakTier == 1 {
			tier1Count++
			if u.PartKind == sim.PartWreckHull {
				tier1Pos = u.Pos
			}
		}
	}
	if tier1Count < 2 {
		t.Fatalf("expected Tier-1 wreck hull + detached turret/parts after fatal blast, got %d Tier-1 pieces", tier1Count)
	}

	// Verify Tier-1 pieces persist (do NOT disappear after 20 seconds!)
	for i := 0; i < 600; i++ {
		w.Step()
	}
	stillTier1 := 0
	for _, u := range w.Units() {
		if u.BreakTier == 1 {
			stillTier1++
			if u.PartKind == sim.PartWreckHull {
				tier1Pos = u.Pos
			}
		}
	}
	if stillTier1 < 2 {
		t.Fatalf("Tier-1 wreck parts must persist until blasted apart, got %d remaining", stillTier1)
	}

	// Blast 2: shatter Tier-1 wreck hull -> Tier 2 medium chunks
	w.Explode(tier1Pos, 14.0, 140.0, 0.6, 180.0)
	for i := 0; i < 15; i++ {
		w.Step()
	}
	var tier2Count int
	var tier2Pos vec.Vec2
	for _, u := range w.Units() {
		if u.BreakTier == 2 {
			tier2Count++
			tier2Pos = u.Pos
		}
	}
	if tier2Count < 2 {
		t.Fatalf("expected Tier-2 medium chunks after blasting Tier-1 wreck, got %d", tier2Count)
	}

	// Blast 3: shatter Tier-2 medium chunks -> Tier 3 small scrap shards
	w.Explode(tier2Pos, 16.0, 140.0, 0.6, 180.0)
	for i := 0; i < 10; i++ {
		w.Step()
	}
	tier3Before := 0
	for _, u := range w.Units() {
		if u.BreakTier == 3 {
			tier3Before++
		}
	}
	if tier3Before == 0 {
		t.Fatalf("expected Tier-3 small scrap shards after blasting Tier-2 chunks")
	}

	// Wait 20 seconds: ONLY Tier-3 small scrap shards must gradually disappear!
	for i := 0; i < 600; i++ {
		w.Step()
	}
	tier3After := 0
	for _, u := range w.Units() {
		if u.BreakTier == 3 {
			tier3After++
		}
	}
	if tier3After != 0 {
		t.Fatalf("expected Tier-3 scrap shards to gradually disappear after 20s, got %d remaining", tier3After)
	}
}

func TestWorldDirectionalRollingAndSuspensionBounce(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("push", 202, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene: %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	// Tank A faces East (0 rad); blast is directly behind (West) -> pushes inline along tracks!
	w.SpawnUnit("medium_tank", 0, vec.V2(40, 64), 0, false)
	w.Explode(vec.V2(32, 64), 16.0, 240.0, 0.05, 20.0)

	// Tank B faces North (-pi/2 rad); blast is directly to its West -> pushes broadside across tracks!
	w.SpawnUnit("medium_tank", 0, vec.V2(90, 64), -1.5707963, false)
	w.Explode(vec.V2(82, 64), 16.0, 240.0, 0.05, 20.0)

	sawNegSusp, sawPosSusp := false, false
	for i := 0; i < 90; i++ { // 3.0 seconds
		w.Step()
		for _, u := range w.Units() {
			if u.SuspZ < -0.05 {
				sawNegSusp = true
			}
			if u.SuspZ > 0.03 {
				sawPosSusp = true
			}
		}
	}

	if !sawNegSusp || !sawPosSusp {
		t.Fatalf("expected suspension to compress (< -0.05) and rebound (> 0.03), sawNeg=%v sawPos=%v", sawNegSusp, sawPosSusp)
	}

	snaps := w.Units()
	if len(snaps) != 2 {
		t.Fatalf("expected 2 tanks, got %d", len(snaps))
	}
	distInline := snaps[0].Pos.X - 40.0
	distBroadside := snaps[1].Pos.X - 90.0
	if distInline <= distBroadside*1.8 {
		t.Fatalf("expected tank pushed inline along tracks (%.2fu) to roll noticeably farther than broadside (%.2fu)", distInline, distBroadside)
	}
	if snaps[0].SuspZ > 0.02 || snaps[0].SuspZ < -0.02 {
		t.Fatalf("expected suspension to damp cleanly back near rest after 3s, got SuspZ=%.4f", snaps[0].SuspZ)
	}
}

func TestWorldTerrainBobbingStiffnessBrakeAndObstacleBump(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("suspension", 303, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene(suspension): %v", err)
	}
	defer w.Destroy()

	// Sample suspension bobbing across road (x=22..52), rubble (x=98..140), hard brake (t=210..235),
	// and rock obstacle bump (x > 148).
	var lightRoadPeak, lightRubblePeak, heavyRubblePeak float64
	var sawBrakeNoseDive, sawRockBumpJolt bool

	for tick := 0; tick < 640; tick++ {
		w.Step()
		for _, u := range w.Units() {
			bob := u.SuspensionInstability()
			if u.TypeKey == "light_tank" {
				if u.Pos.X >= 24 && u.Pos.X <= 50 && bob > lightRoadPeak {
					lightRoadPeak = bob
				}
				if u.Pos.X >= 100 && u.Pos.X <= 142 && bob > lightRubblePeak {
					lightRubblePeak = bob
				}
				if tick >= 176 && tick <= 200 && u.SuspPitch < -0.04 {
					sawBrakeNoseDive = true
				}
				if u.Pos.X >= 145 && (u.SuspPitch < -0.06 || u.SuspZ < -0.03) {
					sawRockBumpJolt = true
				}
			}
			if u.TypeKey == "heavy_tank" {
				if u.Pos.X >= 100 && u.Pos.X <= 142 && bob > heavyRubblePeak {
					heavyRubblePeak = bob
				}
			}
		}
	}

	if lightRubblePeak <= lightRoadPeak*2.0 {
		t.Fatalf("expected rougher rubble (peak=%.4f) to bob much more than smooth road (peak=%.4f)", lightRubblePeak, lightRoadPeak)
	}
	if heavyRubblePeak >= lightRubblePeak*0.7 {
		t.Fatalf("expected stiffer heavy tank (peak=%.4f) to bob noticeably less on rubble than light tank (peak=%.4f)", heavyRubblePeak, lightRubblePeak)
	}
	if !sawBrakeNoseDive {
		t.Fatalf("expected sudden hard brake at t=210 to trigger visible nose-dive suspension pitch")
	}
	if !sawRockBumpJolt {
		t.Fatalf("expected bumping into rock boulder at east end to trigger suspension jolt")
	}
}

func TestWorldExternalBlastDebrisNeverFliesTowardEpicenter(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("push", 404, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene: %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	// Place a tank at (64, 64) and detonate an external explosion 4.5u to its WEST (59.5, 64).
	// Every single detached Tier-1, Tier-2, and Tier-3 piece must splash EASTWARD (+X), NEVER west!
	w.SpawnUnit("light_tank", 0, vec.V2(64, 64), 0, false)
	blast1 := vec.V2(59.5, 64)
	w.Explode(blast1, 18.0, 220.0, 0.7, 180.0)
	for i := 0; i < 4; i++ {
		w.Step()
	}
	snaps1 := w.Units()
	if len(snaps1) < 2 {
		t.Fatalf("expected Tier-1 breakup pieces, got %d", len(snaps1))
	}
	var hullX, turretX float64
	for _, u := range snaps1 {
		dx := u.Pos.X - u.PrevPos.X
		if dx < -1e-4 || u.Pos.X < 63.8 {
			t.Fatalf("Tier-1 piece kind=%d moved toward blast center (dx=%.4f, pos=%.2f)", u.PartKind, dx, u.Pos.X)
		}
		if u.PartKind == sim.PartWreckHull {
			hullX = u.Pos.X
		}
		if u.PartKind == sim.PartTurret {
			turretX = u.Pos.X
		}
	}
	// Lighter turret should splash faster/farther than heavy wreck hull
	if turretX <= hullX {
		t.Fatalf("expected lighter turret (x=%.2f) to splash farther away from blast than wreck hull (x=%.2f)", turretX, hullX)
	}

	// Now blast the Tier-1 wreck hull from 3.5u WEST to shatter it into Tier-2 & Tier-3 pieces:
	// every single newly spawned chunk & scrap shard must ALSO splash EASTWARD (+X)!
	blast2 := vec.V2(hullX-3.5, 64)
	w.Explode(blast2, 16.0, 180.0, 0.65, 220.0)
	for i := 0; i < 4; i++ {
		w.Step()
	}
	tier2Or3 := 0
	for _, u := range w.Units() {
		if u.BreakTier >= 2 {
			tier2Or3++
			dx := u.Pos.X - u.PrevPos.X
			if dx < -1e-4 || u.Pos.X < blast2.X+1.5 {
				t.Fatalf("Tier-%d piece kind=%d flew toward explosion center (dx=%.4f, pos=%.2f, blast=%.2f)", u.BreakTier, u.PartKind, dx, u.Pos.X, blast2.X)
			}
		}
	}
	if tier2Or3 < 3 {
		t.Fatalf("expected >=3 Tier-2/3 pieces from wreck blast, got %d", tier2Or3)
	}
}
