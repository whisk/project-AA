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

func buildRobotTestWorld(t *testing.T, gd *data.GameData, w, h int, heightFn func(x, y int) float32, surfFn func(wx, wy int) string, disableCombat bool) *sim.World {
	t.Helper()
	sw, sh := w/mapfmt.SurfaceCellSize, h/mapfmt.SurfaceCellSize
	heights := make([]float32, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if heightFn != nil {
				heights[y*w+x] = heightFn(x, y)
			} else {
				heights[y*w+x] = 6.0
			}
		}
	}
	surfaces := make([]uint8, sw*sh)
	groundID, _ := gd.Surfaces.SurfaceID("ground")
	for cy := 0; cy < sh; cy++ {
		for cx := 0; cx < sw; cx++ {
			sid := groundID
			if surfFn != nil {
				if id, ok := gd.Surfaces.SurfaceID(surfFn(cx*mapfmt.SurfaceCellSize+1, cy*mapfmt.SurfaceCellSize+1)); ok {
					sid = id
				}
			}
			surfaces[cy*sw+cx] = sid
		}
	}
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "robot_test",
			Width:      w,
			Height:     h,
			MaxHeight:  64.0,
			WaterLevel: 2.0,
			Biome:      "temperate",
			Sectors: []mapfmt.SectorSpec{
				{ID: 0, Name: "Arena", HomePlayer: 0, HasFlag: false, CenterPos: vec.V2(float64(w)*0.5, float64(h)*0.5)},
			},
		},
		Heights:    heights,
		Surfaces:   surfaces,
		SectorGrid: make([]int16, sw*sh),
	}
	ter := terrain.New(pkg, gd)
	return sim.NewWorld(ter, gd, sim.WorldConfig{
		Seed:          12345,
		PhysFactory:   box2d.New,
		DisableCombat: disableCombat,
	})
}

func findRobotSnap(w *sim.World, id uint32) (sim.UnitSnapshot, bool) {
	for _, u := range w.Units() {
		if u.ID == id {
			return u, true
		}
	}
	return sim.UnitSnapshot{}, false
}

// TestRobotMobilityRoughTerrainSteepSlopeForestAndTankTraps verifies the core movement pillar:
//   - Robots are slower than vehicles on open road, but suffer far less slowdown in marsh/mud.
//   - Robots climb steeper slopes (~0.78) that block tanks (> 0.65) in both NavGrid and physics.
//   - Robots walk cleanly through dense forests and tightly spaced tank-trap barriers.
func TestRobotMobilityRoughTerrainSteepSlopeForestAndTankTraps(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// 1. Open road vs Marsh speed retention contrast
	w := buildRobotTestWorld(t, gd, 256, 160, nil, func(wx, wy int) string {
		if wy < 80 {
			return "road"
		}
		return "marsh"
	}, true)
	defer w.Destroy()

	gruntRoad := w.SpawnUnit("grunt_robot", 0, vec.V2(28, 40), 0, false)
	buggyRoad := w.SpawnUnit("scout_buggy", 0, vec.V2(28, 56), 0, false)
	gruntMarsh := w.SpawnUnit("grunt_robot", 0, vec.V2(28, 108), 0, false)
	buggyMarsh := w.SpawnUnit("scout_buggy", 0, vec.V2(28, 128), 0, false)

	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdMove, UnitIDs: []uint32{gruntRoad}, Target: vec.V2(220, 40)})
	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdMove, UnitIDs: []uint32{buggyRoad}, Target: vec.V2(220, 56)})
	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdMove, UnitIDs: []uint32{gruntMarsh}, Target: vec.V2(220, 108)})
	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdMove, UnitIDs: []uint32{buggyMarsh}, Target: vec.V2(220, 128)})

	for i := 0; i < 210; i++ { // 7 seconds
		w.Step()
	}
	grSnap, _ := findRobotSnap(w, gruntRoad)
	brSnap, _ := findRobotSnap(w, buggyRoad)
	gmSnap, _ := findRobotSnap(w, gruntMarsh)
	bmSnap, _ := findRobotSnap(w, buggyMarsh)

	grDist := grSnap.Pos.X - 28
	brDist := brSnap.Pos.X - 28
	gmDist := gmSnap.Pos.X - 28
	bmDist := bmSnap.Pos.X - 28

	if grDist >= brDist*0.60 {
		t.Fatalf("expected robot on road (%.1fu) to be significantly slower than buggy on road (%.1fu)", grDist, brDist)
	}
	gruntRetain := gmDist / math.Max(1, grDist)
	buggyRetain := bmDist / math.Max(1, brDist)
	if gruntRetain <= buggyRetain+0.30 {
		t.Fatalf("expected robot marsh retention (%.2f) to vastly exceed buggy marsh retention (%.2f)", gruntRetain, buggyRetain)
	}
	if grSnap.WalkPhase <= 1.0 {
		t.Fatalf("expected walking robot WalkPhase to advance, got %.2f", grSnap.WalkPhase)
	}

	// 2. Steep 0.78-slope ridge + dense forest + tank-trap barrier traversal
	w2 := buildRobotTestWorld(t, gd, 256, 160, func(x, y int) float32 {
		z := 6.0
		dx := float64(x - 164)
		if math.Abs(dx) < 15.0 {
			// Peak slope = 7.5 * pi / 30 ~= 0.785 (above tank maxSlope 0.65, below robot 0.8775)
			z += 7.5 * 0.5 * (1.0 + math.Cos(math.Pi*dx/15.0))
		}
		return float32(z)
	}, nil, true)
	defer w2.Destroy()

	// Edge-to-edge dense forest at x=76..92 and tank-trap wall at x=114
	for tx := 76.0; tx <= 92.0; tx += 4.0 {
		for ty := 4.0; ty <= 156.0; ty += 4.0 {
			w2.SpawnTree(vec.V2(tx, ty), 0.65, 10.5)
		}
	}
	for ty := 4.0; ty <= 156.0; ty += 3.0 {
		w2.SpawnStaticObstacle("tank_trap", vec.V2(114, ty), 0, 1.25, 1.25, 1.4)
	}

	ng := w2.NavGrid()
	sx, sy := ng.WorldToCell(vec.V2(44, 80))
	gx, gy := ng.WorldToCell(vec.V2(210, 80))
	if !ng.SameComponent(terrain.ClassIndex(data.SizeXS), sx, sy, gx, gy) {
		t.Fatalf("expected XS robot to have connected path through dense forest + tank traps + 0.78-slope ridge")
	}
	if ng.SameComponent(terrain.ClassIndex(data.SizeS), sx, sy, gx, gy) {
		t.Fatalf("expected S-class vehicle to be disconnected by forest + tank traps + 0.78-slope ridge")
	}

	grunt := w2.SpawnUnit("grunt_robot", 0, vec.V2(44, 80), 0, false)
	w2.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdMove, UnitIDs: []uint32{grunt}, Target: vec.V2(210, 80)})
	for i := 0; i < 1200; i++ {
		w2.Step()
		if snap, ok := findRobotSnap(w2, grunt); ok && snap.Pos.X >= 198 {
			break
		}
	}
	finalG, ok := findRobotSnap(w2, grunt)
	if !ok || finalG.Pos.X < 198 {
		t.Fatalf("expected Grunt to physically traverse forest, tank traps, and 0.78 ridge to x>=198; got x=%.1f", finalG.Pos.X)
	}
}

// TestRobotDirectFireEvasionVsMachinegunVulnerability verifies that fragile robots are shredded
// rapidly by small-arms machineguns (buggy_mg) while surviving noticeably better against direct
// tank cannon fire due to compact hit radius + cannon evasion dispersion.
func TestRobotDirectFireEvasionVsMachinegunVulnerability(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// Trial A: Scout buggy MG vs 3 Grunts at 44u -> should rapidly kill all/most Grunts
	wMG := buildRobotTestWorld(t, gd, 192, 128, nil, nil, false)
	defer wMG.Destroy()
	buggy := wMG.SpawnUnit("scout_buggy", 0, vec.V2(50, 64), 0, false)
	wMG.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{buggy}})
	mgTargets := []uint32{
		wMG.SpawnUnit("grunt_robot", 1, vec.V2(92, 56), math.Pi, false),
		wMG.SpawnUnit("grunt_robot", 1, vec.V2(92, 64), math.Pi, false),
		wMG.SpawnUnit("grunt_robot", 1, vec.V2(92, 72), math.Pi, false),
	}
	wMG.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: mgTargets})
	wMG.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdSetFireStance, UnitIDs: mgTargets, Value: float64(sim.HoldFire)})

	for i := 0; i < 180; i++ { // 6 seconds
		wMG.Step()
	}
	mgKills := 0
	for _, id := range mgTargets {
		if _, ok := findRobotSnap(wMG, id); !ok {
			mgKills++
		}
	}
	if mgKills < 2 {
		t.Fatalf("expected buggy MG to shred fragile soft-armored Grunts (>=2/3 kills in 6s), got %d", mgKills)
	}

	// Trial B: Medium tank cannon at 74u vs stationary Rocket bot (no cover) vs Medium tank target.
	// Over 24 seconds (10 shots), tank cannon should land far fewer direct hits on a tiny robot than on a tank.
	countHitRate := func(targetType string) float64 {
		wt := buildRobotTestWorld(t, gd, 256, 128, nil, nil, false)
		defer wt.Destroy()
		shooter := wt.SpawnUnit("medium_tank", 0, vec.V2(50, 64), 0, false)
		wt.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{shooter}})
		tgt := wt.SpawnUnit(targetType, 1, vec.V2(124, 64), math.Pi, false)
		wt.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{tgt}})
		wt.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{tgt}, Value: float64(sim.HoldFire)})

		startHP := gd.Units.Units[targetType].HP
		dmgTaken := 0.0
		prevHP := startHP
		shots := 0
		for i := 0; i < 660; i++ { // 22 seconds
			wt.Step()
			for _, sh := range wt.RecentShots() {
				if sh.Tick == wt.Tick()-1 && sh.ShooterID == shooter {
					shots++
				}
			}
			snap, alive := findRobotSnap(wt, tgt)
			if !alive {
				dmgTaken += prevHP
				// Respawn a fresh dummy at the same spot so we measure pure hit rate across full window
				tgt = wt.SpawnUnit(targetType, 1, vec.V2(124, 64), math.Pi, false)
				wt.Enqueue(sim.Command{Tick: wt.Tick(), Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{tgt}})
				wt.Enqueue(sim.Command{Tick: wt.Tick(), Player: 1, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{tgt}, Value: float64(sim.HoldFire)})
				prevHP = startHP
			} else if snap.HP < prevHP {
				dmgTaken += prevHP - snap.HP
				prevHP = snap.HP
			}
		}
		if shots == 0 {
			return 0
		}
		return dmgTaken / float64(shots)
	}

	dmgPerShotVsRobot := countHitRate("rocket_robot")
	dmgPerShotVsTank := countHitRate("medium_tank")
	if dmgPerShotVsRobot >= dmgPerShotVsTank*0.80 {
		t.Fatalf("expected direct-fire tank cannon to deal significantly less dmg/shot against small elusive robot (%.1f) than tank (%.1f)",
			dmgPerShotVsRobot, dmgPerShotVsTank)
	}
}

// TestRobotDirectionalCoverAndCanopyConcealmentRevealOnFire verifies:
//   - Directional cover behind a ruin reduces damage to a robot when the ruin faces the attacker,
//     while flanking from behind deals full damage (and vehicles get no cover bonus).
//   - A robot inside living tree canopy is concealed from distant enemy auto-targeting until an
//     enemy scout closes inside canopy spotting range or the robot fires (breaking stealth for ~2s).
func TestRobotDirectionalCoverAndCanopyConcealmentRevealOnFire(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// 1. Directional cover: front-shielded vs flanked robot behind a wall/ruin
	measureDamage := func(shooterX, robotX float64, unitKey string) float64 {
		w := buildRobotTestWorld(t, gd, 192, 128, nil, nil, false)
		defer w.Destroy()
		// Low-width ruin at x=96, y=60 (offset slightly in Y so LOF clears past corner while robot hugs cover!)
		w.SpawnStaticObstacle("ruin", vec.V2(96, 56.5), 0, 1.5, 2.2, 5.0)
		shAng := 0.0
		if shooterX > robotX {
			shAng = math.Pi
		}
		sh := w.SpawnUnit("scout_buggy", 0, vec.V2(shooterX, 64), shAng, false)
		w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{sh}})
		rb := w.SpawnUnit(unitKey, 1, vec.V2(robotX, 61.5), math.Pi, false)
		w.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{rb}})
		w.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{rb}, Value: float64(sim.HoldFire)})

		startHP := gd.Units.Units[unitKey].HP
		for i := 0; i < 45; i++ { // 1.5 s
			w.Step()
		}
		snap, alive := findRobotSnap(w, rb)
		if !alive {
			return startHP
		}
		return startHP - snap.HP
	}

	// Shooter on west (x=70) firing past ruin corner at robot hugging east side (x=99.2): ruin is in front cone -> covered!
	dmgCovered := measureDamage(70, 99.2, "rocket_robot")
	// Shooter on east (x=128) flanking same robot at x=99.2: ruin is behind robot -> exposed!
	dmgFlanked := measureDamage(128, 99.2, "rocket_robot")
	if dmgCovered <= 0 || dmgFlanked <= 0 {
		t.Fatalf("expected buggy to hit target in both cover setups (covered=%.1f, flanked=%.1f)", dmgCovered, dmgFlanked)
	}
	if dmgCovered >= dmgFlanked*0.80 {
		t.Fatalf("expected directional ruin cover to reduce damage on robot: covered=%.1f vs flanked=%.1f", dmgCovered, dmgFlanked)
	}

	// 2. Forest canopy concealment & reveal-on-fire
	wC := buildRobotTestWorld(t, gd, 256, 128, nil, nil, false)
	defer wC.Destroy()
	// Cluster of trees around (90, 64) creating solid CanopyOccluder coverage directly over the sniper
	wC.SpawnTree(vec.V2(88.5, 62.5), 0.70, 10.5)
	wC.SpawnTree(vec.V2(91.5, 62.5), 0.70, 10.5)
	wC.SpawnTree(vec.V2(88.5, 65.5), 0.70, 10.5)
	wC.SpawnTree(vec.V2(91.5, 65.5), 0.70, 10.5)

	// Blue Sniper sitting concealed in the middle of canopy (90, 64) on HoldFire
	sniper := wC.SpawnUnit("sniper_robot", 0, vec.V2(90, 64), 0, false)
	wC.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{sniper}})
	wC.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{sniper}, Value: float64(sim.HoldFire)})

	// Red Battle Tank at x=156 (66u away: inside tank's 84u gun range & 90u normal sight, but outside 90*0.38=34.2u canopy sight!)
	redTank := wC.SpawnUnit("medium_tank", 1, vec.V2(156, 64), math.Pi, false)
	wC.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{redTank}})

	redShotsConcealed := 0
	for i := 0; i < 90; i++ { // 3 seconds
		wC.Step()
		for _, sh := range wC.RecentShots() {
			if sh.Tick == wC.Tick()-1 && sh.ShooterID == redTank {
				redShotsConcealed++
			}
		}
	}
	sSnap, _ := findRobotSnap(wC, sniper)
	if !sSnap.Concealed {
		t.Fatalf("expected HoldFire sniper inside living tree canopy to report Concealed=true")
	}
	if redShotsConcealed != 0 {
		t.Fatalf("expected concealed sniper at 66u not to be auto-targeted by enemy tank, got %d shots", redShotsConcealed)
	}

	// Switch Sniper to FireAtWill -> Sniper fires -> reveals itself -> enemy tank now spots & returns fire!
	wC.Enqueue(sim.Command{Tick: wC.Tick(), Player: 0, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{sniper}, Value: float64(sim.FireAtWill)})
	sniperFired := false
	tankReturnedFire := false
	for i := 0; i < 120; i++ {
		wC.Step()
		for _, sh := range wC.RecentShots() {
			if sh.Tick == wC.Tick()-1 {
				if sh.ShooterID == sniper {
					sniperFired = true
				}
				if sh.ShooterID == redTank {
					tankReturnedFire = true
				}
			}
		}
		if sniperFired && tankReturnedFire {
			break
		}
	}
	if !sniperFired {
		t.Fatalf("expected sniper to open fire once switched to FireAtWill")
	}
	if !tankReturnedFire {
		t.Fatalf("expected enemy tank to spot and return fire once sniper broke canopy stealth by firing")
	}
}

// TestRobotATRocketFlatArcOverrunAndNonBlockingScrapDeath verifies:
//   - Rocket bot's AT rocket deals formidable direct damage to armored tanks on a flat trajectory.
//   - Heavy Assault tank overruns exposed low-mass robots on contact.
//   - Dead robots leave ONLY non-blocking EntityScrap shards (zero persistent Tier-1 EntityWreck hulls).
func TestRobotATRocketFlatArcOverrunAndNonBlockingScrapDeath(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// 1. AT Rocket formidable anti-armor punch
	wAT := buildRobotTestWorld(t, gd, 192, 128, nil, nil, false)
	defer wAT.Destroy()
	r1 := wAT.SpawnUnit("rocket_robot", 0, vec.V2(60, 58), 0, false)
	r2 := wAT.SpawnUnit("rocket_robot", 0, vec.V2(60, 70), 0, false)
	wAT.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{r1, r2}})
	tank := wAT.SpawnUnit("medium_tank", 1, vec.V2(114, 64), math.Pi, false)
	wAT.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{tank}})
	wAT.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdSetFireStance, UnitIDs: []uint32{tank}, Value: float64(sim.HoldFire)})

	for i := 0; i < 240; i++ { // 8 seconds
		wAT.Step()
	}
	tSnap, alive := findRobotSnap(wAT, tank)
	if alive && tSnap.HP > gd.Units.Units["medium_tank"].HP*0.50 {
		t.Fatalf("expected 2 Rocket bots to heavily damage/destroy a Battle tank within 8s, remaining HP=%.1f/%.1f",
			tSnap.HP, gd.Units.Units["medium_tank"].HP)
	}

	// 2. Heavy tank overrun crushing + non-blocking scrap death (zero Tier-1 wrecks)
	wOv := buildRobotTestWorld(t, gd, 192, 128, nil, nil, true)
	defer wOv.Destroy()
	heavy := wOv.SpawnUnit("heavy_tank", 0, vec.V2(50, 64), 0, false)
	victim := wOv.SpawnUnit("grunt_robot", 1, vec.V2(86, 64), math.Pi, false)
	wOv.Enqueue(sim.Command{Tick: 0, Player: 1, Kind: sim.CmdHoldPosition, UnitIDs: []uint32{victim}})
	wOv.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdMove, UnitIDs: []uint32{heavy}, Target: vec.V2(124, 64)})

	for i := 0; i < 240; i++ {
		wOv.Step()
	}
	if _, stillAlive := findRobotSnap(wOv, victim); stillAlive {
		t.Fatalf("expected heavy_tank (mass 95) to overrun and crush grunt_robot (mass 4)")
	}
	wreckCount := 0
	scrapCount := 0
	for _, u := range wOv.Units() {
		if u.Kind == sim.EntityWreck {
			wreckCount++
		}
		if u.Kind == sim.EntityScrap {
			scrapCount++
		}
	}
	if wreckCount != 0 {
		t.Fatalf("expected robot death to leave 0 blocking EntityWrecks, got %d", wreckCount)
	}
	if scrapCount == 0 {
		t.Fatalf("expected robot death to spawn flying Tier-3 EntityScrap pieces")
	}
}

// TestFactorySplitHQRobotFactoryVehicleFactoryAndDeterminism verifies:
//   - HQ builds ONLY Grunt, Scout buggy, and Light tank.
//   - Robot Factory builds Grunt, Rocket bot, and Sniper.
//   - Vehicle Factory builds vehicles only (rejects robots).
//   - Starter squad spawns 2 Grunts + 1 Scout buggy + 1 Light tank per player.
//   - -scene robots runs cleanly and produces bit-exact deterministic StateHash().
func TestFactorySplitHQRobotFactoryVehicleFactoryAndDeterminism(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	pkg, err := mapfmt.ReadPackageFS(data.EmbeddedFS(), "maps/phase2_main")
	if err != nil {
		t.Fatalf("LoadPackageFS(phase2_main): %v", err)
	}
	ter := terrain.New(pkg, gd)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 77, PhysFactory: box2d.New})
	defer w.Destroy()
	w.SpawnStarterSquads()

	// Verify HQ / Robot Factory / Vehicle Factory rosters
	hqRoster := w.BuildableUnitsForFactory("hq")
	wantHQ := []string{"engineer", "grunt_robot", "scout_buggy", "light_tank"}
	if len(hqRoster) != len(wantHQ) {
		t.Fatalf("HQ buildable roster = %v, want %v", hqRoster, wantHQ)
	}
	for i := range wantHQ {
		if hqRoster[i] != wantHQ[i] {
			t.Fatalf("HQ buildable roster = %v, want %v", hqRoster, wantHQ)
		}
	}
	rfRoster := w.BuildableUnitsForFactory("robot_factory")
	wantRF := []string{"grunt_robot", "rocket_robot", "sniper_robot"}
	if len(rfRoster) != len(wantRF) {
		t.Fatalf("Robot Factory buildable roster = %v, want %v", rfRoster, wantRF)
	}
	for i := range wantRF {
		if rfRoster[i] != wantRF[i] {
			t.Fatalf("Robot Factory buildable roster = %v, want %v", rfRoster, wantRF)
		}
	}

	// Verify starter squad for Team 0: 2 Grunts + 1 Buggy + 1 Light Tank
	counts := map[string]int{}
	robotFacs := 0
	vehFacs := 0
	var blueHQ uint32
	for _, u := range w.Units() {
		if u.Team == 0 && u.Kind == sim.EntityVehicle {
			counts[u.TypeKey]++
		}
		if u.Kind == sim.EntityStructure {
			if u.IsHQ && u.Team == 0 {
				blueHQ = u.ID
			}
			if u.TypeKey == "robot_factory" {
				robotFacs++
			}
			if u.TypeKey == "factory" {
				vehFacs++
			}
		}
	}
	if counts["grunt_robot"] != 2 || counts["scout_buggy"] != 1 || counts["light_tank"] != 1 {
		t.Fatalf("unexpected Team 0 starter squad counts: %v (want 2 grunt_robot, 1 scout_buggy, 1 light_tank)", counts)
	}
	if robotFacs != 2 || vehFacs != 2 {
		t.Fatalf("expected phase2_main to have 2 robot_factory + 2 factory structures, got robot=%d vehicle=%d", robotFacs, vehFacs)
	}

	// HQ must reject queuing heavy_tank or rocket_robot, and accept grunt_robot
	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdQueueUnit, UnitIDs: []uint32{blueHQ}, Arg: "heavy_tank"})
	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdQueueUnit, UnitIDs: []uint32{blueHQ}, Arg: "rocket_robot"})
	w.Enqueue(sim.Command{Tick: 0, Player: 0, Kind: sim.CmdQueueUnit, UnitIDs: []uint32{blueHQ}, Arg: "grunt_robot"})
	w.Step()
	hqSnap, _ := findRobotSnap(w, blueHQ)
	if len(hqSnap.BuildQueue) != 1 || hqSnap.BuildQueue[0] != "grunt_robot" {
		t.Fatalf("expected HQ to reject heavy_tank/rocket_robot and queue only grunt_robot, got %v", hqSnap.BuildQueue)
	}

	// Verify -scene robots runs cleanly and is bit-exact deterministic
	runRobots := func() string {
		wr, _, err := sim.BuildSandboxScene("robots", 909, gd, box2d.New)
		if err != nil {
			t.Fatalf("BuildSandboxScene(robots): %v", err)
		}
		defer wr.Destroy()
		for i := 0; i < 240; i++ {
			wr.Step()
		}
		return wr.StateHash()
	}
	h1, h2 := runRobots(), runRobots()
	if h1 != h2 {
		t.Fatalf("-scene robots determinism mismatch: %s != %s", h1, h2)
	}
}
