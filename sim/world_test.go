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
	"github.com/whisk/project-aa/sim/phys/chipmunk"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

func TestWorldSandboxScenesAndDeterminism(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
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

	// 3. Water scene: over-depth tanks flood into submerged wrecks resting on the riverbed (no magic poof),
	//    while shallow-ford heavy tanks stay alive and wade across.
	wWater, _, err := sim.BuildSandboxScene("water", 42, gd, box2d.New)
	if err != nil {
		t.Fatalf("water: %v", err)
	}
	initLiving, _ := wWater.UnitCount()
	for i := 0; i < 420; i++ {
		wWater.Step()
	}
	afterLiving, afterWrecks := wWater.UnitCount()
	var submergedWrecks int
	for _, u := range wWater.Units() {
		if u.Wreck && !u.PartKind.IsRockPart() && u.Z < wWater.Terrain().WaterLevel-0.2 {
			submergedWrecks++
		}
	}
	wWater.Destroy()
	if afterLiving >= initLiving {
		t.Fatalf("expected over-depth tanks to drown in water (before=%d after=%d)", initLiving, afterLiving)
	}
	if afterWrecks == 0 || submergedWrecks == 0 {
		t.Fatalf("expected flooded tanks to rest as submerged wrecks on riverbed, got wrecks=%d submerged=%d", afterWrecks, submergedWrecks)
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
	gd, err := data.LoadFrozenFixture()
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
	var tank *sim.UnitSnapshot
	for i := range snaps {
		if snaps[i].ID == u {
			tank = &snaps[i]
			break
		}
	}
	if tank == nil || tank.Pos.X <= 1024.5 {
		t.Fatalf("expected tank %d to drive on 2048x2048 map, got %+v", u, tank)
	}
}

func TestWorldFrictionAndProgressiveBreakup(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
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
	gd, err := data.LoadFrozenFixture()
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
	gd, err := data.LoadFrozenFixture()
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

	for tick := 0; tick < 860; tick++ {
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
	gd, err := data.LoadFrozenFixture()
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

func TestWorldDestructibleRocksAndDynamicBoulders(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// Build a flat test map containing one large static rock outcrop
	const W, H = 200, 140
	surfCols := (W + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (H + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "rock_test",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: -2.0,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}
	for i := range pkg.Heights {
		pkg.Heights[i] = 8.0
	}
	rockPos := vec.V2(90, 70)
	poly := []vec.Vec2{
		rockPos.Add(vec.V2(4.2, 0.4)),
		rockPos.Add(vec.V2(2.4, -3.5)),
		rockPos.Add(vec.V2(-1.6, -3.9)),
		rockPos.Add(vec.V2(-4.1, -1.2)),
		rockPos.Add(vec.V2(-3.4, 2.8)),
		rockPos.Add(vec.V2(1.4, 3.6)),
	}
	pkg.Meta.Obstacles = []mapfmt.ObstacleSpec{
		{ID: 7, Type: "rock", Pos: rockPos, Scale: 4.2, Height: 4.8, Polygon: poly},
	}

	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{PhysFactory: box2d.New, Seed: 42})
	defer w.Destroy()

	// 1. Outcrop should be present as a static PartRockOutcrop and not counted as a living unit
	living, wrecks := w.UnitCount()
	if living != 0 || wrecks != 0 {
		t.Fatalf("expected map rock not counted in UnitCount, got living=%d wrecks=%d", living, wrecks)
	}
	var outcropID uint32
	for _, u := range w.Units() {
		if u.PartKind == sim.PartRockOutcrop {
			outcropID = u.ID
		}
	}
	if outcropID == 0 {
		t.Fatalf("expected static map rock to spawn as PartRockOutcrop")
	}

	// 2. Blast outcrop from the west until it shatters; verify all resulting boulders/shards splash east (+X)
	blastWest := vec.V2(rockPos.X-6.5, rockPos.Y)
	for i := 0; i < 4; i++ {
		w.Enqueue(sim.Command{Kind: sim.CmdSandboxBlast, Player: 0, Target: blastWest, Value: 1.5})
		w.Step()
	}
	w.Step() // one tick of free flight so Pos - PrevPos reflects velocity

	var boulders, shards, outcrops int
	for _, u := range w.Units() {
		switch u.PartKind {
		case sim.PartRockOutcrop:
			outcrops++
		case sim.PartBoulder:
			boulders++
			if u.Pos.X-u.PrevPos.X < -1e-4 {
				t.Fatalf("splashed PartBoulder flew toward western blast (dx=%.4f)", u.Pos.X-u.PrevPos.X)
			}
		case sim.PartRockShard:
			shards++
			if u.Pos.X-u.PrevPos.X < -1e-4 {
				t.Fatalf("splashed PartRockShard flew toward western blast (dx=%.4f)", u.Pos.X-u.PrevPos.X)
			}
		}
	}
	if outcrops != 0 {
		t.Fatalf("expected outcrop destroyed after heavy blasts, still have %d", outcrops)
	}
	if boulders < 2 || shards < 2 {
		t.Fatalf("expected >=2 dynamic PartBoulders and >=2 PartRockShards from outcrop breakup, got boulders=%d shards=%d", boulders, shards)
	}

	// 3. Dynamic boulder spawned via hotkey '4' (CmdSandboxSpawn "boulder") is pushable by a heavy tank
	bPos := vec.V2(140, 70)
	w.Enqueue(sim.Command{Kind: sim.CmdSandboxSpawn, Player: -1, Target: bPos, Arg: "boulder"})
	w.Step()
	var spawnedBoulder uint32
	for _, u := range w.Units() {
		if u.PartKind == sim.PartBoulder && u.Pos.Dist(bPos) < 2.0 {
			spawnedBoulder = u.ID
		}
	}
	if spawnedBoulder == 0 {
		t.Fatalf("expected CmdSandboxSpawn boulder to create a PartBoulder")
	}
	tankID := w.SpawnUnit("heavy_tank", 0, vec.V2(128, 70), 0, false)
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{tankID}, Target: vec.V2(165, 70)})
	for i := 0; i < 220; i++ {
		w.Step()
	}
	var movedDist float64
	for _, u := range w.Units() {
		if u.ID == spawnedBoulder {
			movedDist = u.Pos.Dist(bPos)
		}
	}
	if movedDist < 3.0 {
		t.Fatalf("expected heavy tank to push/sweep dynamic boulder >= 3u, got %.2f", movedDist)
	}

	// 4. Blast dynamic boulder until it breaks into persistent PartRockMedium chunks, then wait for Tier-3 shards to fade
	for i := 0; i < 6; i++ {
		var curBoulderPos vec.Vec2
		found := false
		for _, u := range w.Units() {
			if u.ID == spawnedBoulder {
				curBoulderPos = u.Pos
				found = true
				break
			}
		}
		if !found {
			break
		}
		w.Enqueue(sim.Command{Kind: sim.CmdSandboxBlast, Player: 0, Target: curBoulderPos.Add(vec.V2(-4.0, 0)), Value: 1.2})
		w.Step()
	}
	var medCount int
	for _, u := range w.Units() {
		if u.PartKind == sim.PartRockMedium {
			medCount++
		}
	}
	if medCount < 2 {
		t.Fatalf("expected dynamic boulder breakup to produce >=2 PartRockMedium chunks, got %d", medCount)
	}

	// Advance 550 ticks (~18.3s): all Tier-3 stone shards must fade away, while Tier-1/2 stone chunks persist
	for i := 0; i < 550; i++ {
		w.Step()
	}
	var remainPersistent, remainShards int
	for _, u := range w.Units() {
		if u.PartKind == sim.PartBoulder || u.PartKind == sim.PartRockMedium {
			remainPersistent++
		}
		if u.PartKind == sim.PartRockShard {
			remainShards++
		}
	}
	if remainShards != 0 {
		t.Fatalf("expected all Tier-3 stone shards to fade away after 18s, still have %d", remainShards)
	}
	if remainPersistent < 2 {
		t.Fatalf("expected persistent Tier-1/2 stone chunks to remain indefinitely, got %d", remainPersistent)
	}
}

func TestWorldWaterWadingFloodingPlungeAndBlasts(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// 1. In the built-in water scene:
	//    - North shallow ford (~0.95u): heavy tank (wade 1.45) crosses east safely; light tank (wade 0.75) floods & stalls
	//    - South cliff plunge: splashing into deep water emits InWater SplashOnly events and cushions landing
	w, _, err := sim.BuildSandboxScene("water", 77, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene(water): %v", err)
	}
	defer w.Destroy()

	sawPlungeSplash := false
	for tick := 0; tick < 1150; tick++ {
		w.Step()
		for _, b := range w.RecentBlasts() {
			if b.InWater && b.SplashOnly {
				sawPlungeSplash = true
			}
		}
	}
	if !sawPlungeSplash {
		t.Fatalf("expected cliff-plunging tanks/boulders to emit InWater SplashOnly splash events")
	}

	var fordHeavyCrossed, fordLightFlooded, underwaterBoulder bool
	var heavyDbg sim.UnitSnapshot
	wl := w.Terrain().WaterLevel
	for _, u := range w.Units() {
		if u.TypeKey == "heavy_tank" && u.Pos.Y < 32 {
			heavyDbg = u
			if !u.Wreck && u.Pos.X > 106 {
				fordHeavyCrossed = true
			}
		}
		if u.TypeKey == "light_tank" && u.Wreck && u.Pos.Y >= 36 && u.Pos.Y <= 48 && u.Z < wl-0.4 {
			fordLightFlooded = true
		}
		if u.PartKind == sim.PartBoulder && u.Z < wl-0.4 {
			underwaterBoulder = true
		}
	}
	if !fordHeavyCrossed {
		t.Fatalf("expected heavy tank (wadeDepth 1.45) to wade cleanly across ~0.95u shallow ford to east bank; got pos=(%.1f,%.1f) z=%.2f wreck=%v", heavyDbg.Pos.X, heavyDbg.Pos.Y, heavyDbg.Z, heavyDbg.Wreck)
	}
	if !fordLightFlooded {
		t.Fatalf("expected light tank (wadeDepth 0.75) to flood into an intact submerged wreck in ~0.95u ford")
	}
	if !underwaterBoulder {
		t.Fatalf("expected underwater boulders to rest physically on riverbed below WaterLevel")
	}

	// 2. Water blast emits InWater=true and imparts noticeably damped impulse compared to dry land
	w.ClearUnits()
	dryTank := w.SpawnUnit("light_tank", 0, vec.V2(22, 25), 0, false)
	wetTank := w.SpawnUnit("light_tank", 0, vec.V2(80, 25), 0, false)
	w.Explode(vec.V2(16, 25), 16.0, 140.0, 0.5, 20.0)
	w.Explode(vec.V2(74, 25), 16.0, 140.0, 0.5, 20.0)
	sawWaterBlast := false
	for _, b := range w.RecentBlasts() {
		if b.InWater && !b.SplashOnly {
			sawWaterBlast = true
		}
	}
	if !sawWaterBlast {
		t.Fatalf("expected Explode over water to emit BlastEvent with InWater=true")
	}
	for i := 0; i < 6; i++ {
		w.Step()
	}
	var dryDisp, wetDisp float64
	for _, u := range w.Units() {
		if u.ID == dryTank {
			dryDisp = u.Pos.X - 22.0
		}
		if u.ID == wetTank {
			wetDisp = u.Pos.X - 80.0
		}
	}
	if wetDisp >= dryDisp*0.82 {
		t.Fatalf("expected water explosion to damp knockback vs dry land (wetDisp=%.2f, dryDisp=%.2f)", wetDisp, dryDisp)
	}
}

func TestEntityKindClassification(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("push", 505, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene: %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	tankID := w.SpawnUnit("light_tank", 0, vec.V2(40, 64), 0, false)
	turretID := w.SpawnUnit("gun_turret", 0, vec.V2(55, 64), 0, false)
	wreckID := w.SpawnUnit("medium_tank", -1, vec.V2(70, 64), 0, true)
	boulderID := w.SpawnBoulder(vec.V2(85, 64), 2.0, 2.2)

	byID := make(map[uint32]sim.UnitSnapshot)
	for _, u := range w.Units() {
		byID[u.ID] = u
	}
	if got := byID[tankID].Kind; got != sim.EntityVehicle || !got.IsAlive() || !got.IsSelectable() {
		t.Fatalf("expected living tank Kind=EntityVehicle, got %v", got)
	}
	if got := byID[turretID].Kind; got != sim.EntityStructure || !got.IsAlive() || !got.IsSelectable() || got.IsVehicle() {
		t.Fatalf("expected static turret Kind=EntityStructure, got %v", got)
	}
	if got := byID[wreckID].Kind; got != sim.EntityWreck || got.IsAlive() {
		t.Fatalf("expected pre-placed wreck Kind=EntityWreck, got %v", got)
	}
	if got := byID[boulderID].Kind; got != sim.EntityObstacle || !got.IsObstacle() || got.IsAlive() {
		t.Fatalf("expected boulder Kind=EntityObstacle, got %v", got)
	}

	// Shatter tank through Tier 1 -> Tier 2 -> Tier 3 and verify EntityWreck vs EntityScrap
	for i := 0; i < 3; i++ {
		w.Explode(vec.V2(38, 64), 22.0, 180.0, 0.6, 200.0)
		w.Step()
	}
	sawWreck, sawScrap := false, false
	for _, u := range w.Units() {
		if u.BreakTier == 1 || u.BreakTier == 2 {
			if !u.PartKind.IsRockPart() && u.Kind == sim.EntityWreck {
				sawWreck = true
			}
		}
		if u.BreakTier == 3 {
			if u.Kind != sim.EntityScrap || !u.Kind.IsScrap() {
				t.Fatalf("expected Tier-3 piece Kind=EntityScrap, got %v", u.Kind)
			}
			sawScrap = true
		}
	}
	if !sawWreck || !sawScrap {
		t.Fatalf("expected both EntityWreck and EntityScrap after multi-stage blast, sawWreck=%v sawScrap=%v", sawWreck, sawScrap)
	}
}

func TestWorldGroupFormationRoutingHoldStopAndQueue(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// 1. Determinism of mixed-group ramp routing in -scene orders
	runOrders := func() (string, int) {
		w, _, err := sim.BuildSandboxScene("orders", 99, gd, box2d.New)
		if err != nil {
			t.Fatalf("BuildSandboxScene(orders): %v", err)
		}
		defer w.Destroy()

		var blueIDs []uint32
		for _, u := range w.Units() {
			if u.Kind.IsVehicle() && u.Team == 0 {
				blueIDs = append(blueIDs, u.ID)
			}
		}
		// Order entire mixed squad up the western ramp past blocking wrecks onto the plateau
		w.Enqueue(sim.Command{
			Kind:    sim.CmdMove,
			Player:  0,
			UnitIDs: blueIDs,
			Target:  vec.V2(38, 64),
		})
		for i := 0; i < 1080; i++ {
			w.Step()
		}
		reachedPlateau := 0
		for _, u := range w.Units() {
			if u.Kind.IsVehicle() && u.Team == 0 && u.Pos.X < 54 && u.Z > 10.0 {
				reachedPlateau++
			}
		}
		return w.StateHash(), reachedPlateau
	}

	h1, n1 := runOrders()
	h2, n2 := runOrders()
	if h1 != h2 {
		t.Fatalf("expected deterministic group routing in orders scene: %s != %s", h1, h2)
	}
	if n1 < 3 || n2 != n1 {
		t.Fatalf("expected >=3 surviving mixed-squad tanks to climb ramp onto plateau, got %d", n1)
	}

	// 2. Shift-queued multi-waypoint order + Hold Position + Stop
	w, _, err := sim.BuildSandboxScene("push", 123, gd, box2d.New)
	if err != nil {
		t.Fatalf("BuildSandboxScene(push): %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	uID := w.SpawnUnit("light_tank", 0, vec.V2(32, 64), 0, false)
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{uID}, Target: vec.V2(56, 64)})
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{uID}, Target: vec.V2(56, 86), Queue: true})
	for i := 0; i < 240; i++ {
		w.Step()
	}
	var got sim.UnitSnapshot
	for _, u := range w.Units() {
		if u.ID == uID {
			got = u
		}
	}
	if got.Pos.Dist(vec.V2(56, 86)) > 5.0 {
		t.Fatalf("expected unit to complete queued 2-leg order near (56,86), got (%.1f,%.1f)", got.Pos.X, got.Pos.Y)
	}

	// Hold position stops the unit (OrderNone) and switches MoveStance to MoveHold
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{uID}})
	w.Step()
	for _, u := range w.Units() {
		if u.ID == uID && (u.Order.Kind != sim.OrderNone || u.MoveStance != sim.MoveHold) {
			t.Fatalf("expected OrderNone + MoveHold after CmdHoldPosition, got order=%v stance=%v", u.Order.Kind, u.MoveStance)
		}
	}
	w.Enqueue(sim.Command{Kind: sim.CmdStop, Player: 0, UnitIDs: []uint32{uID}})
	w.Step()
	for _, u := range w.Units() {
		if u.ID == uID && u.Order.Kind != sim.OrderNone {
			t.Fatalf("expected OrderNone after CmdStop, got %v", u.Order.Kind)
		}
	}
}

// TestVehicleAccelerationByWeightClass verifies that vehicles ramp up at vehicle-appropriate
// acceleration rates (Light > Medium > Heavy) instead of snapping instantly to top speed,
// while still reaching their full rated cruise speed cleanly.
func TestVehicleAccelerationByWeightClass(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("push", 123, gd, box2d.New)
	if err != nil {
		t.Fatalf("build flat world: %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	lID := w.SpawnUnit("light_tank", 0, vec.V2(24, 38), 0, false)
	mID := w.SpawnUnit("medium_tank", 0, vec.V2(24, 64), 0, false)
	hID := w.SpawnUnit("heavy_tank", 0, vec.V2(24, 90), 0, false)
	w.SetUnitDrive(lID, gd.Units.Units["light_tank"].Speed, 0)
	w.SetUnitDrive(mID, gd.Units.Units["medium_tank"].Speed, 0)
	w.SetUnitDrive(hID, gd.Units.Units["heavy_tank"].Speed, 0)

	speedOf := func(id uint32) float64 {
		for _, u := range w.Units() {
			if u.ID == id {
				return u.Pos.Dist(u.PrevPos) * float64(gd.Physics.TickRate)
			}
		}
		return 0
	}

	// Step 15 ticks (0.50 s): Light should already be well ahead in speed; Heavy should still be ramping up (< 65% top speed)
	for i := 0; i < 15; i++ {
		w.Step()
	}
	lHalf, mHalf, hHalf := speedOf(lID), speedOf(mID), speedOf(hID)
	if !(lHalf > mHalf && mHalf > hHalf) {
		t.Fatalf("at 0.5s expected Light > Medium > Heavy speed, got L=%.2f M=%.2f H=%.2f", lHalf, mHalf, hHalf)
	}
	hMax := gd.Units.Units["heavy_tank"].Speed
	if hHalf >= hMax*0.65 {
		t.Fatalf("heavy_tank accelerated too instantaneously: %.2f / %.2f u/s at 0.5s", hHalf, hMax)
	}

	// Step another 75 ticks (total 3.0 s): all three classes must reach >= 95% of their ground-surface top speed
	for i := 0; i < 75; i++ {
		w.Step()
	}
	groundMult := gd.Surfaces.ByName["ground"].SpeedFor(data.LocomotionTracks)
	lFull, mFull, hFull := speedOf(lID), speedOf(mID), speedOf(hID)
	if lFull < gd.Units.Units["light_tank"].Speed*groundMult*0.95 ||
		mFull < gd.Units.Units["medium_tank"].Speed*groundMult*0.95 ||
		hFull < hMax*groundMult*0.95 {
		t.Fatalf("expected >=95%% ground top speed by 3.0s, got L=%.2f M=%.2f H=%.2f", lFull, mFull, hFull)
	}
	t.Logf("0.5s speeds: L=%.2f M=%.2f H=%.2f | 3.0s speeds: L=%.2f M=%.2f H=%.2f", lHalf, mHalf, hHalf, lFull, mFull, hFull)
}

// TestBoulderCrushStationaryVsFastRolling verifies that a Light tank bumping a stationary
// boulder is NOT crushed to death (>=98% HP), whereas a fast-moving/blasted boulder still
// deals real impact/crush damage.
func TestBoulderCrushStationaryVsFastRolling(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("push", 401, gd, box2d.New)
	if err != nil {
		t.Fatalf("build flat world: %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	// Part A: Light tank charges at full speed into a stationary loose boulder -> must NOT be crushed
	ltID := w.SpawnUnit("light_tank", 0, vec.V2(40, 64), 0, false)
	w.SpawnBoulder(vec.V2(56, 64), 2.1, 2.3)
	w.SetUnitDrive(ltID, gd.Units.Units["light_tank"].Speed, 0)
	for i := 0; i < 120; i++ {
		w.Step()
	}
	var ltAfter *sim.UnitSnapshot
	for _, u := range w.Units() {
		if u.ID == ltID {
			cp := u
			ltAfter = &cp
			break
		}
	}
	if ltAfter == nil || !ltAfter.Kind.IsVehicle() {
		t.Fatalf("light_tank was destroyed bumping a stationary boulder!")
	}
	if ltAfter.HP < ltAfter.MaxHP*0.98 {
		t.Fatalf("light_tank lost too much HP bumping stationary boulder: %.1f / %.1f", ltAfter.HP, ltAfter.MaxHP)
	}

	// Part B: Fast boulder hurled along the ground by an explosion into a parked light tank deals real crush damage
	w.ClearUnits()
	victimID := w.SpawnUnit("light_tank", 1, vec.V2(68, 64), math.Pi, false)
	w.SpawnBoulder(vec.V2(62, 64), 2.1, 2.3)
	// Detonate behind the boulder (at x=58.5, radius=8 -> outside victim at x=68) with zero upward lift
	w.Explode(vec.V2(58.5, 64), 8.0, 2200.0, 0.0, 5.0)
	for i := 0; i < 90; i++ {
		w.Step()
	}
	victimHP := 0.0
	victimMax := gd.Units.Units["light_tank"].HP
	for _, u := range w.Units() {
		if u.ID == victimID && u.Kind.IsVehicle() {
			victimHP = u.HP
		}
	}
	if victimHP >= victimMax-1.0 {
		t.Fatalf("expected fast hurled boulder to damage light_tank, still at %.1f / %.1f HP", victimHP, victimMax)
	}
}

// TestRepathStabilityNoOscillation verifies that ordered vehicles do not flash empty waypoints
// during in-flight repaths and do not rapidly oscillate routes every second.
func TestRepathStabilityNoOscillation(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("orders", 402, gd, box2d.New)
	if err != nil {
		t.Fatalf("build orders scene: %v", err)
	}
	defer w.Destroy()

	var blueIDs []uint32
	for _, u := range w.Units() {
		if u.Kind.IsVehicle() && u.Team == 0 {
			blueIDs = append(blueIDs, u.ID)
		}
	}
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: blueIDs, Target: vec.V2(28, 64)})

	seenPath := make(map[uint32]bool)
	prevFinalWP := make(map[uint32]vec.Vec2)
	prevFirstWP := make(map[uint32]vec.Vec2)
	emptyFlashes := 0
	routeFlips := make(map[uint32]int)

	for tick := 0; tick < 360; tick++ {
		w.Step()
		for _, u := range w.Units() {
			if !u.Kind.IsVehicle() || u.Team != 0 || u.Order.Kind != sim.OrderMove {
				continue
			}
			if len(u.Waypoints) == 0 {
				if seenPath[u.ID] {
					emptyFlashes++
				}
				continue
			}
			first := u.Waypoints[0]
			last := u.Waypoints[len(u.Waypoints)-1]
			if seenPath[u.ID] {
				// Count genuine mid-route switches where first waypoint jumped far laterally (not normal advance)
				if first.Dist(prevFirstWP[u.ID]) > 6.0 && last.Dist(prevFinalWP[u.ID]) < 4.0 {
					routeFlips[u.ID]++
				}
			}
			seenPath[u.ID] = true
			prevFirstWP[u.ID] = first
			prevFinalWP[u.ID] = last
		}
	}
	if emptyFlashes > 0 {
		t.Fatalf("detected %d 1-frame empty-waypoint flashes during active OrderMove", emptyFlashes)
	}
	for id, flips := range routeFlips {
		if flips > 4 {
			t.Errorf("unit %d oscillated routes %d times in 12s (expected <= 4)", id, flips)
		}
	}
}

// TestDynamicRockBreachRepathing verifies that blasting a blocking static rock wall updates
// NavGrid & HPA* live and allows vehicles to route straight through the newly opened breach.
func TestDynamicRockBreachRepathing(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	// Construct a narrow 128x128 canyon whose only passage (y=56..72) is sealed by 2 static rock outcrops
	const W, H = 128, 128
	surfCols, surfRows := W/mapfmt.SurfaceCellSize, H/mapfmt.SurfaceCellSize
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "breach_test",
			Width:      W,
			Height:     H,
			Biome:      "temperate",
			WaterLevel: gd.Physics.WaterLevel,
		},
		Heights:  make([]float32, W*H),
		Surfaces: make([]uint8, surfCols*surfRows),
	}
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			h := 4.8
			// North and South cliff walls across x=56..72 leaving a 16u gap at y=56..72
			if x >= 54 && x <= 74 && (y < 54 || y > 74) {
				wx := vec.Smoothstep(54, 58, float64(x)) * (1.0 - vec.Smoothstep(70, 74, float64(x)))
				wy := 1.0
				if y >= 50 && y < 54 {
					wy = 1.0 - vec.Smoothstep(50, 54, float64(y))
				} else if y > 74 && y <= 78 {
					wy = vec.Smoothstep(74, 78, float64(y))
				}
				h = vec.Lerp(4.8, 13.0, wx*wy)
			}
			pkg.Heights[y*W+x] = float32(h)
		}
	}
	// Seal the 16u gap with two large static rock outcrops
	for i, ry := range [2]float64{59, 69} {
		pos := vec.V2(64, ry)
		const sides = 7
		poly := make([]vec.Vec2, sides)
		r := 5.6
		for k := 0; k < sides; k++ {
			ang := float64(k) * (2 * math.Pi / float64(sides))
			poly[k] = pos.Add(vec.FromAngle(ang).Scale(r))
		}
		pkg.Meta.Obstacles = append(pkg.Meta.Obstacles, mapfmt.ObstacleSpec{
			ID: i + 1, Type: "rock", Pos: pos, Scale: r, Height: 4.5, Polygon: poly,
		})
	}

	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 403, PhysFactory: box2d.New})
	defer w.Destroy()

	nav := w.NavGrid()
	ax, ay := nav.WorldToCell(vec.V2(32, 64))
	bx, by := nav.WorldToCell(vec.V2(96, 64))
	if nav.SameComponent(1, ax, ay, bx, by) {
		t.Fatalf("expected rock wall to seal canyon before blasting")
	}

	// Blast the two blocking outcrops until shattered (updates NavGrid & HPA* locally)
	for i := 0; i < 8; i++ {
		w.Explode(vec.V2(64, 64), 14.0, 220.0, 0.5, 450.0)
		w.Step()
	}
	if !nav.SameComponent(1, ax, ay, bx, by) {
		t.Fatalf("expected canyon to become passable after blasting static rock outcrops")
	}

	// Order a medium tank from West to East through the newly opened breach
	mID := w.SpawnUnit("medium_tank", 0, vec.V2(32, 64), 0, false)
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{mID}, Target: vec.V2(96, 64)})
	for i := 0; i < 600; i++ {
		w.Step()
	}
	var finalPos vec.Vec2
	for _, u := range w.Units() {
		if u.ID == mID && u.Kind.IsVehicle() {
			finalPos = u.Pos
		}
	}
	if finalPos.Dist(vec.V2(96, 64)) > 8.0 {
		t.Fatalf("medium_tank failed to traverse blasted breach: pos=%v (want near 96,64)", finalPos)
	}
}

// TestUnreachableDestinationSettlesGracefully verifies that ordering a unit to an unreachable
// sheer cliff plateau moves it cleanly to the nearest reachable base point and settles with
// OrderNone and 100% health rather than thrashing indefinitely.
func TestUnreachableDestinationSettlesGracefully(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("cliff", 404, gd, box2d.New)
	if err != nil {
		t.Fatalf("build cliff scene: %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	// Low plain is on the East (x=96), sheer unreachable plateau is on the West (x=28)
	uID := w.SpawnUnit("light_tank", 0, vec.V2(96, 64), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{uID}, Target: vec.V2(28, 64)})

	settled := false
	for i := 0; i < 600; i++ {
		w.Step()
		for _, u := range w.Units() {
			if u.ID == uID && u.Order.Kind == sim.OrderNone {
				settled = true
				break
			}
		}
		if settled {
			break
		}
	}

	var end *sim.UnitSnapshot
	for _, u := range w.Units() {
		if u.ID == uID {
			cp := u
			end = &cp
			break
		}
	}
	if end == nil || !end.Kind.IsVehicle() {
		t.Fatalf("unit did not survive unreachable cliff order")
	}
	if !settled {
		t.Fatalf("unit never settled on unreachable cliff destination (pos=%v, order=%v)", end.Pos, end.Order.Kind)
	}
	if end.Pos.X >= 90.0 {
		t.Fatalf("expected unit to advance west toward cliff base before settling, stayed at x=%.1f", end.Pos.X)
	}
	if end.HP < end.MaxHP*0.99 {
		t.Fatalf("expected undamaged arrival at cliff base, got %.1f / %.1f HP", end.HP, end.MaxHP)
	}
}

// TestGroupMovementPersonalSpace verifies that a tightly grouped squad marching across open ground
// fans out slightly to maintain a clean hull-to-hull cushion instead of grinding side-by-side,
// while still arriving cleanly at the destination.
func TestGroupMovementPersonalSpace(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	w, _, err := sim.BuildSandboxScene("push", 314, gd, box2d.New)
	if err != nil {
		t.Fatalf("build flat world: %v", err)
	}
	defer w.Destroy()
	w.ClearUnits()

	// Spawn 6 medium tanks very tightly packed (only ~0.25u hull gap) on open flat terrain
	var ids []uint32
	for row := 0; row < 2; row++ {
		for col := 0; col < 3; col++ {
			pos := vec.V2(18.0+float64(row)*4.0, 58.0+float64(col)*4.0)
			ids = append(ids, w.SpawnUnit("medium_tank", 0, pos, 0, false))
		}
	}
	goal := vec.V2(106.0, 64.0)
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: ids, Target: goal})

	var gapSum float64
	var gapSamples int
	var touchingSamples int
	for tick := 0; tick < 520; tick++ {
		w.Step()
		// Measure open-ground cruising separation after initial 45-tick spread ramp-up
		if tick >= 45 && tick <= 220 {
			snaps := w.Units()
			for i := 0; i < len(snaps); i++ {
				if !snaps[i].Kind.IsVehicle() {
					continue
				}
				minGap := 1e9
				for j := 0; j < len(snaps); j++ {
					if i == j || !snaps[j].Kind.IsVehicle() {
						continue
					}
					g := snaps[i].Pos.Dist(snaps[j].Pos) - (snaps[i].Radius + snaps[j].Radius)
					if g < minGap {
						minGap = g
					}
				}
				if minGap < 1e8 {
					gapSum += minGap
					gapSamples++
					if minGap < 0.12 {
						touchingSamples++
					}
				}
			}
		}
	}

	avgGap := gapSum / float64(gapSamples)
	touchPct := 100.0 * float64(touchingSamples) / float64(gapSamples)
	t.Logf("Open-ground 6-tank cruise: avg nearest hull gap = %.2fu, touching samples = %.1f%%", avgGap, touchPct)
	if avgGap < 0.70 {
		t.Fatalf("expected >= 0.70u average hull gap during open-ground cruise, got %.2fu", avgGap)
	}
	if touchPct > 10.0 {
		t.Fatalf("expected <= 10%% touching samples during open-ground cruise, got %.1f%%", touchPct)
	}
	for _, u := range w.Units() {
		if u.Kind.IsVehicle() && u.Pos.Dist(goal) > 16.0 {
			t.Fatalf("unit %d did not reach goal near %v: pos=%v", u.ID, goal, u.Pos)
		}
	}
}

// BenchmarkWorldStep_50Units measures per-tick authoritative simulation cost (physics + HPA*
// steering + suspension) with 50 ordered vehicles maneuvering simultaneously on phase1_main.
func BenchmarkWorldStep_50Units(b *testing.B) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		b.Fatalf("load data: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		b.Fatalf("load phase1_main: %v", err)
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 777, PhysFactory: box2d.New})
	defer w.Destroy()

	keys := [3]string{"light_tank", "medium_tank", "heavy_tank"}
	var blueIDs, redIDs []uint32
	for i := 0; i < 25; i++ {
		bx := 100.0 + float64(i%5)*9.0
		by := 160.0 + float64(i/5)*9.0
		blueIDs = append(blueIDs, w.SpawnUnit(keys[i%3], 0, vec.V2(bx, by), 0, false))

		rx := 380.0 + float64(i%5)*9.0
		ry := 320.0 + float64(i/5)*9.0
		redIDs = append(redIDs, w.SpawnUnit(keys[i%3], 1, vec.V2(rx, ry), math.Pi, false))
	}
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: blueIDs, Target: vec.V2(380, 320)})
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 1, UnitIDs: redIDs, Target: vec.V2(120, 180)})
	for i := 0; i < 15; i++ {
		w.Step() // warm up initial HPA* paths
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.Step()
	}
}

// BenchmarkWorldStep_150Units50Wrecks measures per-tick simulation cost for the Phase 1
// acceptance target (150 living units + 50 wrecks on the 1024x1024 match map, budget < 5 ms/tick).
func BenchmarkWorldStep_150Units50Wrecks(b *testing.B) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		b.Fatalf("load data: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_huge")
	if err != nil {
		b.Fatalf("load phase1_huge: %v", err)
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 888, PhysFactory: box2d.New})
	defer w.Destroy()

	keys := [4]string{"light_tank", "medium_tank", "heavy_tank", "artillery"}
	var blueIDs, redIDs []uint32
	for i := 0; i < 75; i++ {
		bx := 130.0 + float64(i%10)*9.5
		by := 420.0 + float64(i/10)*9.5
		blueIDs = append(blueIDs, w.SpawnUnit(keys[i%4], 0, vec.V2(bx, by), 0, false))

		rx := 800.0 + float64(i%10)*9.5
		ry := 420.0 + float64(i/10)*9.5
		redIDs = append(redIDs, w.SpawnUnit(keys[i%4], 1, vec.V2(rx, ry), math.Pi, false))
	}
	for i := 0; i < 50; i++ {
		wx := 440.0 + float64(i%10)*15.0
		wy := 440.0 + float64(i/10)*15.0
		w.SpawnUnit(keys[i%3], -1, vec.V2(wx, wy), float64(i)*0.4, true)
	}

	w.Enqueue(sim.Command{Kind: sim.CmdAttackMove, Player: 0, UnitIDs: blueIDs, Target: vec.V2(860, 496)})
	w.Enqueue(sim.Command{Kind: sim.CmdAttackMove, Player: 1, UnitIDs: redIDs, Target: vec.V2(160, 496)})
	for i := 0; i < 20; i++ {
		w.Step()
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		w.Step()
	}
}

// TestTwoMediumTanksClearNarrowRockGapWithBoulder reproduces the narrow-rock-pass + loose-boulder
// scenario and verifies two medium tanks clear the bottleneck cleanly without pinching or stalling.
func TestTwoMediumTanksClearNarrowRockGapWithBoulder(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_tiny")
	if err != nil {
		t.Fatalf("load phase1_tiny: %v", err)
	}
	// Place two large static rock outcrops flanking a narrow pass along Y=64 (matching real rock-gap geometry)
	makeOctagon := func(cx, cy, r float64) []vec.Vec2 {
		pts := make([]vec.Vec2, 8)
		for i := 0; i < 8; i++ {
			a := float64(i) * (math.Pi / 4.0)
			pts[i] = vec.V2(cx+math.Cos(a)*r, cy+math.Sin(a)*r)
		}
		return pts
	}
	pkg.Meta.Obstacles = []mapfmt.ObstacleSpec{
		{ID: 1001, Type: "rock", Pos: vec.V2(64, 51), Scale: 6.5, Height: 6.0, Polygon: makeOctagon(64, 51, 6.5)},
		{ID: 1002, Type: "rock", Pos: vec.V2(64, 77), Scale: 6.5, Height: 6.0, Polygon: makeOctagon(64, 77, 6.5)},
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 55, PhysFactory: box2d.New, DisableCombat: true})
	defer w.Destroy()

	// Loose pushable boulder sitting right in the narrow rock pass
	w.SpawnBoulder(vec.V2(64, 64), 1.6, 2.2)

	id1 := w.SpawnUnit("medium_tank", 0, vec.V2(42, 61.5), 0, false)
	id2 := w.SpawnUnit("medium_tank", 0, vec.V2(42, 66.5), 0, false)

	goal := vec.V2(92, 64)
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{id1, id2}, Target: goal})

	stuckAnoms := 0
	for tick := 0; tick < 460; tick++ { // ~15.3s on 0.76x ground
		w.Step()
		for _, ev := range w.DrainEvents() {
			if ev.Kind == "unit_stuck" {
				stuckAnoms++
			}
		}
	}

	if stuckAnoms > 0 {
		t.Fatalf("expected 0 unit_stuck anomalies clearing boulder gap, got %d", stuckAnoms)
	}
	for _, u := range w.Units() {
		if u.ID == id1 || u.ID == id2 {
			if u.Pos.X < 78.0 {
				t.Fatalf("medium tank %d failed to clear narrow boulder gap: pos=(%.1f,%.1f)", u.ID, u.Pos.X, u.Pos.Y)
			}
		}
	}
}

// TestFillUnitsReusesBackingSlice verifies World.FillUnits matches World.Units without
// reallocating the caller's snapshot slice across steady-state frames.
func TestFillUnitsReusesBackingSlice(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		t.Fatalf("load phase1_main: %v", err)
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 9, PhysFactory: box2d.New})
	defer w.Destroy()
	w.SpawnStarterSquads()

	ref := w.Units()
	buf := w.FillUnits(nil)
	if len(buf) != len(ref) {
		t.Fatalf("FillUnits len %d != Units len %d", len(buf), len(ref))
	}
	origCap := cap(buf)
	origPtr := &buf[0]

	buf = w.FillUnits(buf[:0])
	if cap(buf) != origCap || &buf[0] != origPtr {
		t.Fatalf("expected FillUnits to reuse caller backing array without reallocating")
	}
}

// TestWorldStateHashSafeAfterDestroy ensures calling StateHash on a destroyed world
// (whose physics backend is nil) returns a hash safely instead of panicking.
func TestWorldStateHashSafeAfterDestroy(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_main")
	if err != nil {
		t.Fatalf("load phase1_main: %v", err)
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 10, PhysFactory: box2d.New})
	w.Step()
	w.Destroy()
	w.Destroy() // idempotent
	if h := w.StateHash(); h == "" {
		t.Fatalf("expected non-empty deterministic hash even after Destroy")
	}
}

// TestTankEscapesWedgedBoulderInRockPass reproduces the screenshot geometry where a tank is angled
// nose-first into a loose boulder wedged against the edge of a large static rock outcrop inside a
// two-rock pass, verifying light, battle, and assault tanks all maneuver out cleanly without stalling.
func TestTankEscapesWedgedBoulderInRockPass(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	makeOctagon := func(cx, cy, r float64) []vec.Vec2 {
		pts := make([]vec.Vec2, 8)
		for i := 0; i < 8; i++ {
			a := float64(i) * (math.Pi / 4.0)
			pts[i] = vec.V2(cx+math.Cos(a)*r, cy+math.Sin(a)*r)
		}
		return pts
	}

	for _, typeKey := range []string{"light_tank", "medium_tank", "heavy_tank"} {
		typeKey := typeKey
		t.Run(typeKey, func(t *testing.T) {
			pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_tiny")
			if err != nil {
				t.Fatalf("load phase1_tiny: %v", err)
			}
			// Two large static rock outcrops flanking a pass with a loose boulder wedged against the south rock
			pkg.Meta.Obstacles = []mapfmt.ObstacleSpec{
				{ID: 2001, Type: "rock", Pos: vec.V2(64, 51), Scale: 6.5, Height: 6.0, Polygon: makeOctagon(64, 51, 6.5)},
				{ID: 2002, Type: "rock", Pos: vec.V2(64, 78), Scale: 6.5, Height: 6.0, Polygon: makeOctagon(64, 78, 6.5)},
			}
			ter := terrain.New(pkg, gd)
			w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 77, PhysFactory: box2d.New, DisableCombat: true})
			defer w.Destroy()

			// Boulder wedged right beside the north rim of the bottom static outcrop
			w.SpawnBoulder(vec.V2(65.0, 69.2), 1.7, 2.2)

			// Tank starts angled SE (+0.85 rad) right against the boulder, ordered straight East
			tankID := w.SpawnUnit(typeKey, 0, vec.V2(62.4, 66.4), 0.85, false)
			w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{tankID}, Target: vec.V2(96, 66)})

			stuckAnoms := 0
			for tick := 0; tick < 390; tick++ { // 13s
				w.Step()
				for _, ev := range w.DrainEvents() {
					if ev.Kind == "unit_stuck" {
						stuckAnoms++
					}
				}
			}
			if stuckAnoms > 0 {
				t.Fatalf("%s emitted %d unit_stuck anomalies escaping wedged boulder", typeKey, stuckAnoms)
			}
			var finalPos vec.Vec2
			for _, u := range w.Units() {
				if u.ID == tankID {
					finalPos = u.Pos
				}
			}
			if finalPos.X < 88.0 {
				t.Fatalf("%s stayed stuck near wedged boulder: final pos=(%.1f,%.1f), want X >= 88", typeKey, finalPos.X, finalPos.Y)
			}
		})
	}
}

// TestBattleAndAssaultTanksSweepOrBreakRocksInsteadOfRollingForever verifies that Battle (medium)
// and Assault (heavy) tanks never roll loose boulders endlessly in front of them: in open ground
// rocks are swept cleanly to the side after a short push, and when pinned against static rocks
// they shatter into smaller debris chunks.
func TestBattleAndAssaultTanksSweepOrBreakRocksInsteadOfRollingForever(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("load data: %v", err)
	}
	makeOctagon := func(cx, cy, r float64) []vec.Vec2 {
		pts := make([]vec.Vec2, 8)
		for i := 0; i < 8; i++ {
			a := float64(i) * (math.Pi / 4.0)
			pts[i] = vec.V2(cx+math.Cos(a)*r, cy+math.Sin(a)*r)
		}
		return pts
	}

	// 1. Open-lane head-on push: neither Battle nor Assault tank may roll a boulder across the lane
	for _, typeKey := range []string{"medium_tank", "heavy_tank"} {
		typeKey := typeKey
		t.Run("OpenSweep_"+typeKey, func(t *testing.T) {
			pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_tiny")
			if err != nil {
				t.Fatalf("load phase1_tiny: %v", err)
			}
			pkg.Meta.Obstacles = nil
			ter := terrain.New(pkg, gd)
			w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 88, PhysFactory: box2d.New, DisableCombat: true})
			defer w.Destroy()

			boulderStart := vec.V2(48, 64)
			boulderID := w.SpawnBoulder(boulderStart, 1.9, 2.3)
			tankID := w.SpawnUnit(typeKey, 0, vec.V2(32, 64), 0, false)
			// Drive straight east using direct drive so even medium_tank hits the boulder head-on
			// (testing the physical glacis sweep directly, independent of pathfinding detour).
			spd := gd.Units.Units[typeKey].Speed
			for tick := 0; tick < 360; tick++ { // ~12s -> ~75-85u travel on 0.76x ground
				w.SetUnitDrive(tankID, spd, 0)
				w.Step()
			}

			var tankPos, bPos vec.Vec2
			boulderAlive := false
			smallerDebris := 0
			for _, u := range w.Units() {
				if u.ID == tankID {
					tankPos = u.Pos
				}
				if u.ID == boulderID {
					boulderAlive = true
					bPos = u.Pos
				}
				if u.PartKind == sim.PartRockMedium || u.PartKind == sim.PartRockShard {
					smallerDebris++
				}
			}
			if tankPos.X < 90.0 {
				t.Fatalf("%s did not clear lane past boulder: tankPos=(%.1f,%.1f)", typeKey, tankPos.X, tankPos.Y)
			}
			if boulderAlive {
				fwdRoll := bPos.X - boulderStart.X
				latSweep := math.Abs(bPos.Y - boulderStart.Y)
				t.Logf("%s swept boulder: fwdRoll=%.2fu latSweep=%.2fu (tankX=%.1f)", typeKey, fwdRoll, latSweep, tankPos.X)
				if fwdRoll > 16.0 {
					t.Fatalf("%s rolled boulder %.1fu straight ahead (pos=(%.1f,%.1f), lat=%.1f); expected sweep aside within <=16u",
						typeKey, fwdRoll, bPos.X, bPos.Y, latSweep)
				}
				if latSweep < 2.2 {
					t.Fatalf("%s did not sweep boulder to the side (lat=%.2fu, pos=(%.1f,%.1f))", typeKey, latSweep, bPos.X, bPos.Y)
				}
			} else if smallerDebris == 0 {
				t.Fatalf("%s removed boulder without spawning smaller rock debris", typeKey)
			}
		})
	}

	// 2. Pinned boulder trapped in a rock pocket: sustained ramming breaks it into smaller debris
	for _, typeKey := range []string{"medium_tank", "heavy_tank"} {
		typeKey := typeKey
		t.Run("PinnedBreak_"+typeKey, func(t *testing.T) {
			pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase1_tiny")
			if err != nil {
				t.Fatalf("load phase1_tiny: %v", err)
			}
			// Concave 3-rock pocket trapping the boulder so it cannot slide sideways
			pkg.Meta.Obstacles = []mapfmt.ObstacleSpec{
				{ID: 3001, Type: "rock", Pos: vec.V2(56, 64), Scale: 6.0, Height: 6.0, Polygon: makeOctagon(56, 64, 6.0)},
				{ID: 3002, Type: "rock", Pos: vec.V2(49, 57.5), Scale: 4.5, Height: 6.0, Polygon: makeOctagon(49, 57.5, 4.5)},
				{ID: 3003, Type: "rock", Pos: vec.V2(49, 70.5), Scale: 4.5, Height: 6.0, Polygon: makeOctagon(49, 70.5, 4.5)},
			}
			ter := terrain.New(pkg, gd)
			w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 89, PhysFactory: box2d.New, DisableCombat: true})
			defer w.Destroy()

			boulderID := w.SpawnBoulder(vec.V2(48.4, 64), 1.6, 2.0)
			tankID := w.SpawnUnit(typeKey, 0, vec.V2(43.2, 64), 0, false)
			spd := gd.Units.Units[typeKey].Speed

			shattered := false
			sawDebris := false
			for tick := 0; tick < 150; tick++ { // 5s
				w.SetUnitDrive(tankID, spd, 0)
				w.Step()
				foundBoulder := false
				for _, u := range w.Units() {
					if u.ID == boulderID {
						foundBoulder = true
					}
					if u.PartKind == sim.PartRockMedium || u.PartKind == sim.PartRockShard {
						sawDebris = true
					}
				}
				if !foundBoulder {
					shattered = true
					t.Logf("%s shattered pinned boulder into debris at tick %d (%.2fs)", typeKey, tick+1, float64(tick+1)/30.0)
					break
				}
			}
			if !shattered || !sawDebris {
				t.Fatalf("%s failed to break pinned boulder into smaller debris (shattered=%v sawDebris=%v)", typeKey, shattered, sawDebris)
			}
		})
	}
}
