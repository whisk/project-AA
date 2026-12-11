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

func newBehaviorTestTerrain(gd *data.GameData, w, h int, flags []vec.Vec2, rockCenter *vec.Vec2, rockRadius float64) *terrain.Terrain {
	sw := w / mapfmt.SurfaceCellSize
	sh := h / mapfmt.SurfaceCellSize
	wl := gd.Physics.WaterLevel
	if wl <= 0 {
		wl = 2.0
	}
	baseH := wl + 2.5

	sectors := make([]mapfmt.SectorSpec, 0, len(flags)+1)
	if len(flags) == 0 {
		sectors = append(sectors, mapfmt.SectorSpec{
			ID: 0, Name: "open", HomePlayer: -1, HasFlag: false, CenterPos: vec.V2(float64(w)*0.5, float64(h)*0.5),
		})
	} else {
		for i, fp := range flags {
			sectors = append(sectors, mapfmt.SectorSpec{
				ID: i, Name: "flag_sec", HomePlayer: -1, HasFlag: true, FlagPos: fp, CenterPos: fp, Income: gd.Economy.SectorIncome,
			})
		}
	}

	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "behavior_test",
			Width:      w,
			Height:     h,
			Biome:      "temperate",
			WaterLevel: wl,
			Sectors:    sectors,
		},
		Heights:    make([]float32, w*h),
		Surfaces:   make([]uint8, sw*sh),
		SectorGrid: make([]int16, sw*sh),
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			ht := baseH
			if rockCenter != nil {
				dx := float64(x) - rockCenter.X
				dy := float64(y) - rockCenter.Y
				if dx*dx+dy*dy <= rockRadius*rockRadius {
					ht = baseH + 14.0
				}
			}
			pkg.Heights[y*w+x] = float32(ht)
		}
	}
	return terrain.New(pkg, gd)
}

func findSnap(w *sim.World, id uint32) (sim.UnitSnapshot, bool) {
	for _, u := range w.Units() {
		if u.ID == id && u.Kind.IsAlive() && u.HP > 0 {
			return u, true
		}
	}
	return sim.UnitSnapshot{}, false
}

func countShotsFromTick(w *sim.World, shooterID uint32, sinceTick int64) int {
	n := 0
	for _, sh := range w.RecentShots() {
		if sh.ShooterID == shooterID && sh.Tick >= sinceTick {
			n++
		}
	}
	return n
}

func loadBehaviorTestData(t *testing.T) *data.GameData {
	t.Helper()
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	return gd
}

// 1. HoldFire must never auto-attack an in-range enemy (even when shot at),
//    while an explicit CmdAttack still overrides HoldFire.
func TestBehavior_HoldFireDoesNotAutoAttack(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 224, 160, nil, nil, 0)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7001, PhysFactory: box2d.New})
	defer w.Destroy()

	blue := w.SpawnUnit("medium_tank", 0, vec.V2(80, 80), 0, false)
	red := w.SpawnUnit("light_tank", 1, vec.V2(125, 80), math.Pi, false)

	// Blue on HoldFire + Hold; Red fires at Blue
	w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{blue}, Value: float64(sim.HoldFire)})
	w.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{blue}, Value: float64(sim.MoveHold)})
	w.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 1, UnitIDs: []uint32{red}, Value: float64(sim.MoveHold)})

	redShots := 0
	for tick := 0; tick < 120; tick++ {
		w.Step()
		for _, sh := range w.RecentShots() {
			if sh.Tick == w.Tick()-1 {
				if sh.ShooterID == blue {
					t.Fatalf("HoldFire unit fired autonomously at tick %d", tick)
				}
				if sh.ShooterID == red {
					redShots++
				}
			}
		}
	}
	if redShots == 0 {
		t.Fatalf("expected enemy to fire at HoldFire unit so return-fire temptation was tested")
	}

	// Explicit CmdAttack must override HoldFire
	w.Enqueue(sim.Command{Kind: sim.CmdAttack, Player: 0, UnitIDs: []uint32{blue}, TargetUnitID: red, Target: vec.V2(125, 80)})
	overrideFired := false
	for tick := 0; tick < 120; tick++ {
		w.Step()
		if countShotsFromTick(w, blue, 120) > 0 {
			overrideFired = true
			break
		}
	}
	if !overrideFired {
		t.Fatalf("expected explicit CmdAttack to override HoldFire and fire at target")
	}
}

// 2. HoldFire unit under attack kites within Idle Leash on MoveManeuver,
//    and stays strictly in place on MoveHold.
func TestBehavior_HoldFireKitesWhenAttacked(t *testing.T) {
	gd := loadBehaviorTestData(t)
	leashX := gd.Units.EffectiveBaseLeash()
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, nil, 0)

	// Case A: HoldFire + MoveManeuver -> kites within Idle Leash without firing
	wA := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7002, PhysFactory: box2d.New})
	defer wA.Destroy()
	post := vec.V2(96, 80)
	blueA := wA.SpawnUnit("medium_tank", 0, post, 0, false)
	redA := wA.SpawnUnit("light_tank", 1, vec.V2(142, 80), math.Pi, false)
	wA.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{blueA}, Value: float64(sim.HoldFire)})
	wA.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 1, UnitIDs: []uint32{redA}, Value: float64(sim.MoveHold)})

	sawKite := false
	maxDisp := 0.0
	for tick := 0; tick < 180; tick++ {
		wA.Step()
		for _, sh := range wA.RecentShots() {
			if sh.Tick == wA.Tick()-1 && sh.ShooterID == blueA {
				t.Fatalf("HoldFire unit should not fire while kiting")
			}
		}
		if u, ok := findSnap(wA, blueA); ok {
			if u.Behavior == sim.BehaviorKiting {
				sawKite = true
			}
			if d := u.Pos.Dist(post); d > maxDisp {
				maxDisp = d
			}
		}
	}
	if !sawKite || maxDisp < 4.0 {
		t.Fatalf("expected HoldFire+MoveManeuver unit under attack to kite within leash: sawKite=%v maxDisp=%.1f", sawKite, maxDisp)
	}
	if maxDisp > leashX+4.5 {
		t.Fatalf("expected kiting unit to stay within Idle Leash (%.1f), drifted %.1f", leashX, maxDisp)
	}

	// Case B: HoldFire + MoveHold -> stays strictly at post
	wB := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7003, PhysFactory: box2d.New})
	defer wB.Destroy()
	blueB := wB.SpawnUnit("medium_tank", 0, post, 0, false)
	redB := wB.SpawnUnit("light_tank", 1, vec.V2(142, 80), math.Pi, false)
	wB.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{blueB}, Value: float64(sim.HoldFire)})
	wB.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{blueB}, Value: float64(sim.MoveHold)})
	wB.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 1, UnitIDs: []uint32{redB}, Value: float64(sim.MoveHold)})

	for tick := 0; tick < 120; tick++ {
		wB.Step()
	}
	uB, ok := findSnap(wB, blueB)
	if !ok {
		t.Fatalf("expected MoveHold unit to survive brief light-tank fire")
	}
	if d := uB.Pos.Dist(post); d > 1.5 {
		t.Fatalf("HoldFire+MoveHold unit should stay put, moved %.2fu", d)
	}
}

// 3. Idle unit captures a nearby unowned flag inside its Idle Leash and returns to guardPos;
//    MoveHold does not leave its post.
func TestBehavior_IdleCapturesNearbyFlagAndReturns(t *testing.T) {
	gd := loadBehaviorTestData(t)
	flagPos := vec.V2(128, 80)
	ter := newBehaviorTestTerrain(gd, 256, 160, []vec.Vec2{flagPos}, nil, 0)

	// Case A: MoveManeuver (leash X) within X of flag -> captures and returns to post
	leashX := gd.Units.EffectiveBaseLeash()
	wA := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7010, PhysFactory: box2d.New})
	defer wA.Destroy()
	postA := vec.V2(flagPos.X-leashX*0.72, 80)
	uA := wA.SpawnUnit("light_tank", 0, postA, 0, false)
	capturedTick := -1
	for tick := 0; tick < 360; tick++ {
		wA.Step()
		if capturedTick < 0 && wA.SectorOwner(0) == 0 {
			capturedTick = tick
		}
	}
	if capturedTick < 0 {
		t.Fatalf("MoveManeuver unit 16u from unowned flag failed to capture it")
	}
	snapA, _ := findSnap(wA, uA)
	if snapA.Pos.Dist(postA) > 4.5 {
		t.Fatalf("expected MoveManeuver unit to return to guardPos %v after capturing flag at tick %d, ended at %v (dist=%.1f)",
			postA, capturedTick, snapA.Pos, snapA.Pos.Dist(postA))
	}

	// Case B: MoveHold at 14u from flag -> does NOT leave post to capture
	wB := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7011, PhysFactory: box2d.New})
	defer wB.Destroy()
	postB := vec.V2(114, 80)
	uB := wB.SpawnUnit("light_tank", 0, postB, 0, false)
	wB.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{uB}})
	for tick := 0; tick < 180; tick++ {
		wB.Step()
	}
	if wB.SectorOwner(0) == 0 {
		t.Fatalf("MoveHold unit must not leave post to capture nearby flag")
	}
	snapB, _ := findSnap(wB, uB)
	if snapB.Pos.Dist(postB) > 1.0 {
		t.Fatalf("MoveHold unit drifted %.2fu from post", snapB.Pos.Dist(postB))
	}

	// Case C: Flag at 1.5*X (> Maneuver X, < Roam 2X): Maneuver stays put, Roam captures & returns
	postC := vec.V2(flagPos.X-leashX*1.5, 80)
	wC1 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7012, PhysFactory: box2d.New})
	defer wC1.Destroy()
	uC1 := wC1.SpawnUnit("light_tank", 0, postC, 0, false)
	for tick := 0; tick < 180; tick++ {
		wC1.Step()
	}
	if wC1.SectorOwner(0) == 0 {
		t.Fatalf("MoveManeuver unit should not capture flag %.1fu away (> %.1fu leash)", leashX*1.5, leashX)
	}
	if s, _ := findSnap(wC1, uC1); s.Pos.Dist(postC) > 2.0 {
		t.Fatalf("MoveManeuver unit left post for out-of-leash flag (dist=%.1f)", s.Pos.Dist(postC))
	}

	wC2 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7013, PhysFactory: box2d.New})
	defer wC2.Destroy()
	uC2 := wC2.SpawnUnit("light_tank", 0, postC, 0, false)
	wC2.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{uC2}, Value: float64(sim.MoveRoam)})
	for tick := 0; tick < 480; tick++ {
		wC2.Step()
	}
	if wC2.SectorOwner(0) != 0 {
		t.Fatalf("MoveRoam unit (leash %.1fu) failed to capture flag %.1fu away", leashX*2, leashX*1.5)
	}
	if s, _ := findSnap(wC2, uC2); s.Pos.Dist(postC) > 5.0 {
		t.Fatalf("MoveRoam unit failed to return to guardPos %v after flag capture, ended at %v (dist=%.1f)", postC, s.Pos, s.Pos.Dist(postC))
	}
}

// 4. MoveHold unit briefly yields aside to let a passing friendly vehicle through, then returns to guardPos.
func TestBehavior_HoldYieldsToPassingFriendlyAndReturns(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 224, 160, nil, nil, 0)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7020, PhysFactory: box2d.New})
	defer w.Destroy()

	holdPos := vec.V2(110, 80)
	holder := w.SpawnUnit("medium_tank", 0, holdPos, 0, false)
	passer := w.SpawnUnit("medium_tank", 0, vec.V2(96, 80), 0, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{holder}})
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{passer}, Target: vec.V2(142, 80)})

	sawYield := false
	maxLat := 0.0
	for tick := 0; tick < 360; tick++ {
		w.Step()
		if h, ok := findSnap(w, holder); ok {
			if h.Behavior == sim.BehaviorYielding {
				sawYield = true
			}
			if lat := math.Abs(h.Pos.Y - holdPos.Y); lat > maxLat {
				maxLat = lat
			}
		}
	}
	pSnap, _ := findSnap(w, passer)
	hSnap, _ := findSnap(w, holder)
	if !sawYield || maxLat < 2.0 {
		t.Fatalf("expected MoveHold unit to step aside for passing friendly: sawYield=%v maxLat=%.2f", sawYield, maxLat)
	}
	if pSnap.Pos.Dist(vec.V2(142, 80)) > 5.0 {
		t.Fatalf("expected passing friendly to reach destination cleanly, ended at %v", pSnap.Pos)
	}
	if hSnap.Pos.Dist(holdPos) > 3.5 {
		t.Fatalf("expected MoveHold unit to return to original guardPos %v after yielding, ended at %v (dist=%.2f)",
			holdPos, hSnap.Pos, hSnap.Pos.Dist(holdPos))
	}
}

// 5. Idle unit attacked by (or spotting) a visible enemy slightly outside range pursues via HPA*
//    around an intervening boulder within Idle Leash, engages, and returns once clear.
func TestBehavior_IdleEngagesVisibleEnemyOutsideRangeWithinLeash(t *testing.T) {
	gd := loadBehaviorTestData(t)
	// Place a rock spire directly between Blue and Red so pursuit must route around it cleanly.
	rock := vec.V2(106, 80)
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, &rock, 6.0)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7030, PhysFactory: box2d.New})
	defer w.Destroy()

	// light_tank weapon range is 70u, sight 100u, MoveManeuver idleLeash X.
	// Place a weaker enemy scout_buggy at 70 + 0.65*X away (outside range, comfortably inside 70 + X).
	leashX := gd.Units.EffectiveBaseLeash()
	post := vec.V2(80, 80)
	blue := w.SpawnUnit("light_tank", 0, post, 0, false)
	red := w.SpawnUnit("scout_buggy", 1, vec.V2(post.X+70+leashX*0.65, 80), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{red}})

	blueFired := false
	redKilledTick := -1
	for tick := 0; tick < 540; tick++ {
		w.Step()
		if !blueFired && countShotsFromTick(w, blue, 0) > 0 {
			blueFired = true
		}
		if redKilledTick < 0 {
			if _, alive := findSnap(w, red); !alive {
				redKilledTick = tick
			}
		}
	}
	if !blueFired || redKilledTick < 0 {
		bSnap, _ := findSnap(w, blue)
		t.Fatalf("expected idle light_tank to route around rock within leash and destroy out-of-range enemy: fired=%v killedTick=%d pos=%v",
			blueFired, redKilledTick, bSnap.Pos)
	}
	bSnap, _ := findSnap(w, blue)
	if bSnap.Pos.Dist(post) > 5.0 {
		t.Fatalf("expected light_tank to return to guardPos %v after destroying threat at tick %d, ended at %v (dist=%.1f)",
			post, redKilledTick, bSnap.Pos, bSnap.Pos.Dist(post))
	}
}

// 6. Idle leash boundary: MoveManeuver stops at X and ignores enemies beyond range+X;
//    MoveRoam advances up to 2X to engage enemies at range+1.5*X.
func TestBehavior_IdleRespectsLeashBoundary(t *testing.T) {
	gd := loadBehaviorTestData(t)
	leashX := gd.Units.EffectiveBaseLeash()
	ter := newBehaviorTestTerrain(gd, 320, 160, nil, nil, 0)
	post := vec.V2(80, 80)
	// light_tank range=70u. Place enemy scout_buggy at 70 + 1.5*X: beyond Maneuver (70+X), inside Roam (70+2X)!
	// Add a friendly forward scout so the enemy is inside shared team sight.
	enemyPos := vec.V2(post.X+70+leashX*1.5, 80)

	// Case A: MoveManeuver must NOT chase an unreachable enemy beyond range+X
	wM := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7040, PhysFactory: box2d.New})
	defer wM.Destroy()
	uM := wM.SpawnUnit("light_tank", 0, post, 0, false)
	scoutM := wM.SpawnUnit("scout_buggy", 0, vec.V2(140, 115), 0, false)
	eM := wM.SpawnUnit("scout_buggy", 1, enemyPos, math.Pi, false)
	wM.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{scoutM}})
	wM.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{scoutM}, Value: float64(sim.HoldFire)})
	wM.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{eM}})
	wM.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{eM}, Value: float64(sim.HoldFire)})

	for tick := 0; tick < 180; tick++ {
		wM.Step()
	}
	sM, _ := findSnap(wM, uM)
	if sM.Pos.Dist(post) > 3.0 {
		t.Fatalf("MoveManeuver unit should not pursue enemy beyond %.1fu leash, moved %.1fu", leashX, sM.Pos.Dist(post))
	}

	// Case B: MoveRoam (leash 2X) chases up to <=2X and engages the enemy at range+1.5*X
	wR := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7041, PhysFactory: box2d.New})
	defer wR.Destroy()
	uR := wR.SpawnUnit("light_tank", 0, post, 0, false)
	scoutR := wR.SpawnUnit("scout_buggy", 0, vec.V2(140, 115), 0, false)
	eR := wR.SpawnUnit("scout_buggy", 1, enemyPos, math.Pi, false)
	wR.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{uR}, Value: float64(sim.MoveRoam)})
	wR.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{scoutR}})
	wR.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{scoutR}, Value: float64(sim.HoldFire)})
	wR.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{eR}})
	wR.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{eR}, Value: float64(sim.HoldFire)})

	maxDisp := 0.0
	roamFired := false
	for tick := 0; tick < 320; tick++ {
		wR.Step()
		if !roamFired && countShotsFromTick(wR, uR, 0) > 0 {
			roamFired = true
		}
		if s, ok := findSnap(wR, uR); ok {
			if d := s.Pos.Dist(post); d > maxDisp {
				maxDisp = d
			}
		}
	}
	if !roamFired {
		t.Fatalf("MoveRoam unit (%.1fu leash) failed to advance and engage enemy at range+1.5X (maxDisp=%.1f)", leashX*2, maxDisp)
	}
	if maxDisp > leashX*2+4.0 {
		t.Fatalf("MoveRoam unit exceeded %.1fu Idle Leash (maxDisp=%.1f)", leashX*2, maxDisp)
	}
}

// 7. Artillery shelling from beyond sight (invisible) OR spotted by a forward scout yet beyond
//    weaponRange+idleLeash (out-of-reach) triggers BehaviorKiting inside Idle Leash and returns once safe.
func TestBehavior_UnseenOrOutOfReachArtilleryEvadesWithinLeashAndReturns(t *testing.T) {
	gd := loadBehaviorTestData(t)
	leashX := gd.Units.EffectiveBaseLeash()
	ter := newBehaviorTestTerrain(gd, 320, 160, nil, nil, 0)

	for _, withForwardScout := range []bool{false, true} {
		name := "unseen"
		if withForwardScout {
			name = "spotted_out_of_reach"
		}
		t.Run(name, func(t *testing.T) {
			w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7050, PhysFactory: box2d.New})
			defer w.Destroy()

			post := vec.V2(70, 80)
			tank := w.SpawnUnit("heavy_tank", 0, post, 0, false)
			// Enemy artillery at 150u away (in howitzer 170u range; outside heavy_tank 102u sight and 96+24=120u reach)
			artyPos := vec.V2(220, 80)
			arty := w.SpawnUnit("artillery", 1, artyPos, math.Pi, false)
			w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{arty}})
			// Enemy spotter so artillery can fire accurately
			redScout := w.SpawnUnit("scout_buggy", 1, vec.V2(140, 128), math.Pi, false)
			w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{redScout}})
			w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{redScout}, Value: float64(sim.HoldFire)})
			// Force-fire artillery directly at tank's post
			w.Enqueue(sim.Command{Kind: sim.CmdAttackGround, Player: 1, UnitIDs: []uint32{arty}, Target: post})

			if withForwardScout {
				// Friendly scout spots the enemy artillery, yet artillery is still beyond heavy_tank's range+leash!
				blueScout := w.SpawnUnit("scout_buggy", 0, vec.V2(190, 130), 0, false)
				w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{blueScout}})
				w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{blueScout}, Value: float64(sim.HoldFire)})
			}

			sawKite := false
			maxDisp := 0.0
			for tick := 0; tick < 360; tick++ {
				w.Step()
				if u, ok := findSnap(w, tank); ok {
					if u.Behavior == sim.BehaviorKiting {
						sawKite = true
					}
					if d := u.Pos.Dist(post); d > maxDisp {
						maxDisp = d
					}
				}
			}
			if !sawKite || maxDisp < 4.5 {
				t.Fatalf("%s: expected tank under unreachable artillery fire to evade via BehaviorKiting: sawKite=%v maxDisp=%.1f",
					name, sawKite, maxDisp)
			}
			if maxDisp > leashX+5.0 {
				t.Fatalf("%s: tank evaded outside Idle Leash (%.1f): maxDisp=%.1f", name, leashX, maxDisp)
			}

			// Stop artillery shelling -> tank must calmly return to guardPos
			w.Enqueue(sim.Command{Kind: sim.CmdStop, Player: 1, UnitIDs: []uint32{arty}})
			w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{arty}, Value: float64(sim.HoldFire)})
			for tick := 0; tick < 360; tick++ {
				w.Step()
			}
			finalSnap, ok := findSnap(w, tank)
			if !ok {
				t.Fatalf("%s: tank died unexpectedly", name)
			}
			if finalSnap.Pos.Dist(post) > 5.0 {
				t.Fatalf("%s: expected tank to return to guardPos %v after shelling stopped, ended at %v (dist=%.1f)",
					name, post, finalSnap.Pos, finalSnap.Pos.Dist(post))
			}
		})
	}
}

// 8. Lone overwhelmed scout buggy under fire from an armored tank kites away within Idle Leash.
func TestBehavior_OverwhelmedUnitKitesWithinLeash(t *testing.T) {
	gd := loadBehaviorTestData(t)
	leashX := gd.Units.EffectiveBaseLeash()
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, nil, 0)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7060, PhysFactory: box2d.New})
	defer w.Destroy()

	post := vec.V2(96, 80)
	buggy := w.SpawnUnit("scout_buggy", 0, post, 0, false)
	// Light tank (42 dmg, 1.8s reload) overwhelms a lone scout_buggy (0.10x anti-soft MG) while
	// leaving the 85 HP buggy alive after shot 1 so it has a full reload window to kite west.
	tank := w.SpawnUnit("light_tank", 1, vec.V2(146, 80), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tank}})

	sawKite := false
	retreatedWest := false
	maxDisp := 0.0
	for tick := 0; tick < 150; tick++ {
		w.Step()
		if b, ok := findSnap(w, buggy); ok {
			if b.Behavior == sim.BehaviorKiting {
				sawKite = true
			}
			if b.Pos.X < post.X-4.0 {
				retreatedWest = true
			}
			if d := b.Pos.Dist(post); d > maxDisp {
				maxDisp = d
			}
		} else {
			break
		}
	}
	if !sawKite || !retreatedWest {
		t.Fatalf("expected overwhelmed scout_buggy under heavy_tank fire to kite away within leash: sawKite=%v retreatedWest=%v maxDisp=%.1f",
			sawKite, retreatedWest, maxDisp)
	}
	if maxDisp > leashX+5.0 {
		t.Fatalf("expected scout_buggy kite to stay inside Idle Leash (%.1f), got %.1f", leashX, maxDisp)
	}
}

// 9. OrderMove on MoveManeuver prioritizes reaching the destination without stopping while firing on the move.
func TestBehavior_MoveReachesDestinationAndFiresOnMove(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, nil, 0)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7070, PhysFactory: box2d.New})
	defer w.Destroy()

	blue := w.SpawnUnit("medium_tank", 0, vec.V2(48, 80), 0, false)
	red := w.SpawnUnit("heavy_tank", 1, vec.V2(118, 108), -math.Pi*0.5, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{red}})
	w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{red}, Value: float64(sim.HoldFire)})

	dest := vec.V2(188, 80)
	w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{blue}, Target: dest})

	firedWhileMoving := false
	reachedTick := -1
	for tick := 0; tick < 540; tick++ {
		w.Step()
		b, ok := findSnap(w, blue)
		if !ok {
			t.Fatalf("moving tank died unexpectedly")
		}
		if b.Order.Kind == sim.OrderMove && countShotsFromTick(w, blue, 0) > 0 {
			firedWhileMoving = true
		}
		if reachedTick < 0 && b.Pos.Dist(dest) <= 4.5 {
			reachedTick = tick
			break
		}
	}
	if reachedTick < 0 {
		b, _ := findSnap(w, blue)
		t.Fatalf("OrderMove unit failed to reach destination %v, ended at %v", dest, b.Pos)
	}
	if !firedWhileMoving {
		t.Fatalf("expected OrderMove unit on FireAtWill to fire on the move while passing enemy")
	}
}

// 10. OrderMove on MoveRoam reaches destination while biasing laterally within Moving Leash (X=24u)
//     away from a stronger enemy on one flank (or closer to a weaker enemy).
func TestBehavior_MoveRoamBiasesPathWithinMovingLeash(t *testing.T) {
	gd := loadBehaviorTestData(t)
	leashX := gd.Units.EffectiveBaseLeash()
	ter := newBehaviorTestTerrain(gd, 288, 192, nil, nil, 0)

	start := vec.V2(48, 96)
	dest := vec.V2(216, 96)
	flankThreat := vec.V2(132, 120) // north (+Y) of the straight eastbound line

	// Stronger enemy on +Y flank: MoveRoam light_tank should bend SOUTH (-Y) away from heavy_tank yet reach dest!
	wAway := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7080, PhysFactory: box2d.New})
	defer wAway.Destroy()
	uAway := wAway.SpawnUnit("light_tank", 0, start, 0, false)
	heavy := wAway.SpawnUnit("heavy_tank", 1, flankThreat, -math.Pi*0.5, false)
	wAway.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{heavy}})
	wAway.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{heavy}, Value: float64(sim.HoldFire)})
	wAway.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{uAway}, Value: float64(sim.MoveRoam)})
	wAway.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{uAway}, Target: dest})

	minY := start.Y
	reachedAway := false
	for tick := 0; tick < 600; tick++ {
		wAway.Step()
		u, ok := findSnap(wAway, uAway)
		if !ok {
			break
		}
		if u.Pos.Y < minY {
			minY = u.Pos.Y
		}
		if u.Pos.Dist(dest) <= 5.0 {
			reachedAway = true
			break
		}
	}
	southDeflection := start.Y - minY
	if !reachedAway {
		t.Fatalf("MoveRoam unit weaving away from stronger enemy failed to reach destination")
	}
	if southDeflection < 2.5 {
		t.Fatalf("expected MoveRoam unit to weave south away from stronger +Y enemy, only deflected %.2fu", southDeflection)
	}
	if southDeflection > leashX+4.0 {
		t.Fatalf("expected MoveRoam corridor weave to stay within Moving Leash (%.1f), deflected %.2fu", leashX, southDeflection)
	}

	// Weaker enemy on +Y flank: MoveRoam heavy_tank should bend NORTH (+Y) toward light_tank yet reach dest!
	wToward := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7081, PhysFactory: box2d.New})
	defer wToward.Destroy()
	uToward := wToward.SpawnUnit("heavy_tank", 0, start, 0, false)
	weaker := wToward.SpawnUnit("light_tank", 1, vec.V2(132, 146), -math.Pi*0.5, false)
	wToward.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{weaker}})
	wToward.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{weaker}, Value: float64(sim.HoldFire)})
	wToward.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{uToward}, Value: float64(sim.MoveRoam)})
	wToward.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{uToward}, Target: dest})

	maxY := start.Y
	reachedToward := false
	for tick := 0; tick < 700; tick++ {
		wToward.Step()
		u, ok := findSnap(wToward, uToward)
		if !ok {
			break
		}
		if u.Pos.Y > maxY {
			maxY = u.Pos.Y
		}
		if u.Pos.Dist(dest) <= 5.5 {
			reachedToward = true
			break
		}
	}
	northDeflection := maxY - start.Y
	if !reachedToward {
		t.Fatalf("MoveRoam unit weaving toward weaker enemy failed to reach destination")
	}
	if northDeflection < 2.0 {
		t.Fatalf("expected MoveRoam unit to weave north closer to weaker +Y enemy, only deflected %.2fu", northDeflection)
	}
	if northDeflection > leashX+4.0 {
		t.Fatalf("expected MoveRoam corridor weave to stay within Moving Leash (%.1f), deflected %.2fu", leashX, northDeflection)
	}
}

// 11. OrderAttackMove engages even stronger enemies within range+leash, sidesteps blocked LOF,
//     resumes to destination after killing the threat, and honors HoldFire.
func TestBehavior_AttackMoveEngagesEvenStrongerAndResumes(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, nil, 0)

	// Case A: AttackMove engages even a stronger enemy off the direct line, then resumes to dest
	wA := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7090, PhysFactory: box2d.New})
	defer wA.Destroy()
	dest := vec.V2(204, 80)
	blue := wA.SpawnUnit("light_tank", 0, vec.V2(48, 80), 0, false)
	// Stronger Battle tank sitting stationary (HoldFire so light_tank can kill it and resume to dest)
	red := wA.SpawnUnit("medium_tank", 1, vec.V2(128, 108), math.Pi, false)
	wA.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{red}})
	wA.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{red}, Value: float64(sim.HoldFire)})
	wA.Enqueue(sim.Command{Kind: sim.CmdAttackMove, Player: 0, UnitIDs: []uint32{blue}, Target: dest})

	engaged := false
	redKilled := false
	reachedDest := false
	for tick := 0; tick < 1400; tick++ {
		wA.Step()
		b, ok := findSnap(wA, blue)
		if !ok {
			t.Fatalf("attack-moving unit died")
		}
		if b.Behavior == sim.BehaviorEngaging || b.Behavior == sim.BehaviorPursuing {
			engaged = true
		}
		if !redKilled {
			if _, alive := findSnap(wA, red); !alive {
				redKilled = true
			}
		} else if b.Pos.Dist(dest) <= 5.0 {
			reachedDest = true
			break
		}
	}
	if !engaged || !redKilled || !reachedDest {
		t.Fatalf("expected AttackMove to engage stronger enemy and resume to dest: engaged=%v redKilled=%v reachedDest=%v",
			engaged, redKilled, reachedDest)
	}

	// Case B: AttackMove + HoldFire does NOT auto-fire and proceeds straight to destination
	wB := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7091, PhysFactory: box2d.New})
	defer wB.Destroy()
	blueB := wB.SpawnUnit("light_tank", 0, vec.V2(48, 80), 0, false)
	redB := wB.SpawnUnit("scout_buggy", 1, vec.V2(128, 104), math.Pi, false)
	wB.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{redB}})
	wB.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{redB}, Value: float64(sim.HoldFire)})
	wB.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{blueB}, Value: float64(sim.HoldFire)})
	wB.Enqueue(sim.Command{Kind: sim.CmdAttackMove, Player: 0, UnitIDs: []uint32{blueB}, Target: dest})

	reachedB := false
	for tick := 0; tick < 540; tick++ {
		wB.Step()
		if countShotsFromTick(wB, blueB, 0) > 0 {
			t.Fatalf("AttackMove+HoldFire unit must not fire autonomously")
		}
		if b, ok := findSnap(wB, blueB); ok && b.Pos.Dist(dest) <= 5.0 {
			reachedB = true
			break
		}
	}
	if !reachedB {
		t.Fatalf("AttackMove+HoldFire unit failed to reach destination")
	}
}

// 12. CmdPatrol loops continuously across 2-point and Shift-queued 3-point circuits,
//     engages enemies spotted along the route, and resumes patrolling afterward.
func TestBehavior_PatrolLoopsEngagesAndResumes(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 256, 192, nil, nil, 0)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7100, PhysFactory: box2d.New})
	defer w.Destroy()

	pA := vec.V2(64, 72)
	pB := vec.V2(132, 72)
	pC := vec.V2(98, 118)
	blue := w.SpawnUnit("light_tank", 0, pA, 0, false)

	// Patrol A -> B -> C -> A (Shift-queued third point)
	w.Enqueue(sim.Command{Kind: sim.CmdPatrol, Player: 0, UnitIDs: []uint32{blue}, Target: pB})
	w.Enqueue(sim.Command{Kind: sim.CmdPatrol, Player: 0, UnitIDs: []uint32{blue}, Target: pC, Queue: true})

	// Enemy scout_buggy sitting near leg B->C; HoldFire so patrol unit kills it and finishes the loop
	red := w.SpawnUnit("scout_buggy", 1, vec.V2(126, 98), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{red}})
	w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{red}, Value: float64(sim.HoldFire)})

	visitedB, visitedC, returnedA, revisitedB := false, false, false, false
	redKilled := false
	for tick := 0; tick < 1600; tick++ {
		w.Step()
		b, ok := findSnap(w, blue)
		if !ok {
			t.Fatalf("patrol unit died unexpectedly")
		}
		if b.Order.Kind != sim.OrderPatrol {
			t.Fatalf("expected patrol unit to keep OrderPatrol continuously, got %v at tick %d", b.Order.Kind, tick)
		}
		if !redKilled {
			if _, alive := findSnap(w, red); !alive {
				redKilled = true
			}
		}
		if !visitedB && b.Pos.Dist(pB) < 7.0 {
			visitedB = true
		} else if visitedB && !visitedC && b.Pos.Dist(pC) < 7.0 {
			visitedC = true
		} else if visitedC && !returnedA && b.Pos.Dist(pA) < 7.0 {
			returnedA = true
		} else if returnedA && !revisitedB && b.Pos.Dist(pB) < 7.0 {
			revisitedB = true
			break
		}
	}
	if !redKilled {
		t.Fatalf("expected patrolling unit to engage and destroy enemy along patrol route")
	}
	if !visitedB || !visitedC || !returnedA || !revisitedB {
		t.Fatalf("expected 3-point patrol to loop continuously A->B->C->A->B: B=%v C=%v A=%v B2=%v",
			visitedB, visitedC, returnedA, revisitedB)
	}
}

// 13. Role traits:
//     - Tanks pivot heavy frontal armor toward flank threats.
//     - Scout buggy (FreeStrafe) does not lock into frontal hull pivoting.
//     - Artillery (StationaryFire) holds position while firing, and backs off via BehaviorKiting
//       when under attack and unable to fire back (or when enemy breaches MinRange).
func TestBehavior_TraitsTanksAngleFrontArtilleryHoldsAndBacksOff(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, nil, 0)

	// A. Tanks pivot frontal armor toward a south (+Y) threat; scout_buggy does not hull-lock
	for _, tk := range []string{"light_tank", "medium_tank", "heavy_tank"} {
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7110, PhysFactory: box2d.New})
		u := w.SpawnUnit(tk, 0, vec.V2(96, 80), 0, false) // facing east (0 rad)
		e := w.SpawnUnit("light_tank", 1, vec.V2(96, 128), -math.Pi*0.5, false)
		w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{e}})
		for tick := 0; tick < 90; tick++ {
			w.Step()
		}
		snap, ok := findSnap(w, u)
		w.Destroy()
		if !ok {
			t.Fatalf("%s died before pivoting", tk)
		}
		wantAng := math.Pi * 0.5
		errAng := math.Abs(math.Atan2(math.Sin(snap.Angle-wantAng), math.Cos(snap.Angle-wantAng)))
		if errAng > 0.35 {
			t.Fatalf("expected tank %q to pivot frontal armor toward +Y threat (want %.2f rad, got %.2f rad)", tk, wantAng, snap.Angle)
		}
	}

	// B. Scout buggy (FreeStrafe) stays free rather than pivoting hull to face flank target while engaging
	wBug := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7111, PhysFactory: box2d.New})
	defer wBug.Destroy()
	bug := wBug.SpawnUnit("scout_buggy", 0, vec.V2(96, 80), 0, false)
	eBug := wBug.SpawnUnit("scout_buggy", 1, vec.V2(96, 114), -math.Pi*0.5, false)
	wBug.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{eBug}})
	wBug.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{eBug}, Value: float64(sim.HoldFire)})
	for tick := 0; tick < 45; tick++ {
		wBug.Step()
	}
	if bSnap, ok := findSnap(wBug, bug); ok {
		if math.Abs(math.Atan2(math.Sin(bSnap.Angle), math.Cos(bSnap.Angle))) > 0.20 {
			t.Fatalf("expected FreeStrafe scout_buggy not to hull-pivot in place, angle=%.2f", bSnap.Angle)
		}
	}

	// C. Artillery holds still while firing at valid target, and backs off via BehaviorKiting
	//    when under attack while unable to shoot back (e.g. HoldFire or enemy inside MinRange).
	wArty := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7112, PhysFactory: box2d.New})
	defer wArty.Destroy()
	artyPost := vec.V2(64, 80)
	arty := wArty.SpawnUnit("artillery", 0, artyPost, 0, false)
	// Valid target at 110u away (between MinRange 35 and Range 170), spotted by friendly scout
	scout := wArty.SpawnUnit("scout_buggy", 0, vec.V2(130, 120), 0, false)
	wArty.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{scout}})
	wArty.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{scout}, Value: float64(sim.HoldFire)})
	target := wArty.SpawnUnit("heavy_tank", 1, vec.V2(174, 80), math.Pi, false)
	wArty.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{target}})
	wArty.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{target}, Value: float64(sim.HoldFire)})

	fired := false
	for tick := 0; tick < 90; tick++ {
		wArty.Step()
		if countShotsFromTick(wArty, arty, 0) > 0 {
			fired = true
		}
	}
	aSnap, _ := findSnap(wArty, arty)
	if !fired {
		t.Fatalf("expected artillery to fire at spotted in-range target")
	}
	if aSnap.Pos.Dist(artyPost) > 0.6 {
		t.Fatalf("StationaryFire artillery should hold position while firing, moved %.2fu", aSnap.Pos.Dist(artyPost))
	}

	// Now attack artillery from inside its MinRange -> must back off via BehaviorKiting!
	raider := wArty.SpawnUnit("scout_buggy", 1, vec.V2(84, 80), math.Pi, false)
	wArty.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{raider}})
	sawBackoff := false
	for tick := 0; tick < 90; tick++ {
		wArty.Step()
		if s, ok := findSnap(wArty, arty); ok && s.Behavior == sim.BehaviorKiting {
			sawBackoff = true
		}
	}
	aSnap2, _ := findSnap(wArty, arty)
	if !sawBackoff || aSnap2.Pos.X >= artyPost.X-2.0 {
		t.Fatalf("expected artillery breached inside MinRange to back off via BehaviorKiting: sawBackoff=%v pos=%v", sawBackoff, aSnap2.Pos)
	}
}

// 14. Bit-exact determinism: two identically configured worlds exercising stances, patrol,
//     flag capture, friendly yielding, kiting, and MoveRoam weave must match StateHash every tick.
func TestBehavior_Determinism(t *testing.T) {
	gd := loadBehaviorTestData(t)
	run := func() []string {
		ter := newBehaviorTestTerrain(gd, 256, 192, []vec.Vec2{vec.V2(128, 96)}, nil, 0)
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7120, PhysFactory: box2d.New})
		defer w.Destroy()

		uCap := w.SpawnUnit("light_tank", 0, vec.V2(112, 96), 0, false)
		uHold := w.SpawnUnit("medium_tank", 0, vec.V2(80, 56), 0, false)
		uPass := w.SpawnUnit("medium_tank", 0, vec.V2(66, 56), 0, false)
		uPatrol := w.SpawnUnit("light_tank", 0, vec.V2(60, 144), 0, false)
		uRoam := w.SpawnUnit("scout_buggy", 0, vec.V2(48, 120), 0, false)
		eTank := w.SpawnUnit("heavy_tank", 1, vec.V2(150, 144), math.Pi, false)

		_ = uCap
		w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{uHold}})
		w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{uPass}, Target: vec.V2(114, 56)})
		w.Enqueue(sim.Command{Kind: sim.CmdPatrol, Player: 0, UnitIDs: []uint32{uPatrol}, Target: vec.V2(118, 144)})
		w.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{uRoam}, Value: float64(sim.MoveRoam)})
		w.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{uRoam}, Target: vec.V2(204, 120)})
		w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{eTank}})

		hashes := make([]string, 240)
		for tick := 0; tick < len(hashes); tick++ {
			w.Step()
			hashes[tick] = w.StateHash()
		}
		return hashes
	}

	h1 := run()
	h2 := run()
	for i := range h1 {
		if h1[i] != h2[i] {
			t.Fatalf("determinism divergence at tick %d: %s != %s", i, h1[i], h2[i])
		}
	}
}

// 15. Range advantage: a longer-range unit stops outside a shorter-range enemy's weapon range
//     when advancing to engage, and reverses out of fire if starting too close inside the enemy's range.
func TestBehavior_OutrangesShorterRangeEnemyAndKeepsDistance(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 288, 160, nil, nil, 0)

	// Case A: Battle tank (84u) ordered to attack Light tank (70u) from 115u away
	// must stop outside 70u and destroy it without ever stepping into Light tank fire.
	wA := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7130, PhysFactory: box2d.New})
	defer wA.Destroy()
	med := wA.SpawnUnit("medium_tank", 0, vec.V2(55, 80), 0, false)
	ltPos := vec.V2(170, 80)
	lt := wA.SpawnUnit("light_tank", 1, ltPos, math.Pi, false)
	wA.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{lt}})
	wA.Enqueue(sim.Command{Kind: sim.CmdAttack, Player: 0, UnitIDs: []uint32{med}, TargetUnitID: lt, Target: ltPos})

	minDist := 1e9
	ltFired := false
	ltKilled := false
	for tick := 0; tick < 600; tick++ {
		wA.Step()
		if countShotsFromTick(wA, lt, 0) > 0 {
			ltFired = true
		}
		if m, ok := findSnap(wA, med); ok {
			if d := m.Pos.Dist(ltPos); d < minDist {
				minDist = d
			}
		}
		if _, alive := findSnap(wA, lt); !alive {
			ltKilled = true
			break
		}
	}
	if !ltKilled {
		t.Fatalf("expected Battle tank to destroy shorter-range Light tank from standoff range (minDist=%.1f)", minDist)
	}
	if minDist <= 70.5 || ltFired {
		t.Fatalf("expected Battle tank (84u) never to step into Light tank's 70u range: minDist=%.1f ltFired=%v", minDist, ltFired)
	}

	// Case B: Assault tank (96u) starting at 82u (inside Gun Turret's 90u range) backs off outside 90u while firing!
	wB := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7131, PhysFactory: box2d.New})
	defer wB.Destroy()
	heavy := wB.SpawnUnit("heavy_tank", 0, vec.V2(98, 80), 0, false)
	turPos := vec.V2(180, 80)
	tur := wB.SpawnUnit("gun_turret", 1, turPos, math.Pi, false)
	wB.Enqueue(sim.Command{Kind: sim.CmdAttack, Player: 0, UnitIDs: []uint32{heavy}, TargetUnitID: tur, Target: turPos})

	maxDist := 0.0
	for tick := 0; tick < 180; tick++ {
		wB.Step()
		if h, ok := findSnap(wB, heavy); ok {
			if d := h.Pos.Dist(turPos); d > maxDist {
				maxDist = d
			}
		}
	}
	if maxDist < 90.5 {
		t.Fatalf("expected Assault tank (96u) starting inside Gun Turret's 90u range to back off outside 90u, maxDist=%.1f", maxDist)
	}
}

// 16. Tank combat maneuvering: when two equal tanks fight each other on Maneuver, they actively
//     rock forward/backward AND shift slightly sideways during reload while keeping frontal armor
//     angled toward the enemy; MoveHold suppresses combat maneuvering completely.
func TestBehavior_TankCombatManeuverForthBackAndSide(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, nil, 0)

	// Case A: MoveManeuver tank duel -> periodic calm repositioning occurs over several check cycles
	// while keeping frontal armor protected toward the enemy.
	wA := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7140, PhysFactory: box2d.New})
	defer wA.Destroy()
	startB := vec.V2(90, 80)
	startR := vec.V2(174, 80) // 84u apart (near heavy_tank 86.4u standoff; 620 HP survives many scan cycles)
	blue := wA.SpawnUnit("heavy_tank", 0, startB, 0, false)
	red := wA.SpawnUnit("heavy_tank", 1, startR, math.Pi, false)

	type span struct{ minX, maxX, minY, maxY float64 }
	bSpan := span{startB.X, startB.X, startB.Y, startB.Y}
	rSpan := span{startR.X, startR.X, startR.Y, startR.Y}
	maxAngleErr := 0.0
	for tick := 0; tick < 600; tick++ {
		wA.Step()
		b, okB := findSnap(wA, blue)
		r, okR := findSnap(wA, red)
		if !okB || !okR {
			break
		}
		bSpan.minX = math.Min(bSpan.minX, b.Pos.X)
		bSpan.maxX = math.Max(bSpan.maxX, b.Pos.X)
		bSpan.minY = math.Min(bSpan.minY, b.Pos.Y)
		bSpan.maxY = math.Max(bSpan.maxY, b.Pos.Y)
		rSpan.minX = math.Min(rSpan.minX, r.Pos.X)
		rSpan.maxX = math.Max(rSpan.maxX, r.Pos.X)
		rSpan.minY = math.Min(rSpan.minY, r.Pos.Y)
		rSpan.maxY = math.Max(rSpan.maxY, r.Pos.Y)
		wantAng := r.Pos.Sub(b.Pos).Angle()
		errAng := math.Abs(math.Atan2(math.Sin(b.Angle-wantAng), math.Cos(b.Angle-wantAng)))
		if errAng > maxAngleErr {
			maxAngleErr = errAng
		}
	}
	radialSpan := math.Max(bSpan.maxX-bSpan.minX, rSpan.maxX-rSpan.minX)
	lateralSpan := math.Max(bSpan.maxY-bSpan.minY, rSpan.maxY-rSpan.minY)
	if radialSpan < 3.0 || lateralSpan < 1.2 {
		t.Fatalf("expected fighting tanks to periodically reposition forth/back and slightly sideways: radialSpan=%.2f lateralSpan=%.2f",
			radialSpan, lateralSpan)
	}
	// Front armor arc is ±60 deg (1.047 rad); repositioning should keep hull inside frontal arc
	if maxAngleErr > 0.85 {
		t.Fatalf("expected combat maneuvering tank to keep frontal armor facing enemy, maxAngleErr=%.2f rad", maxAngleErr)
	}

	// Case C: Better position nearby (gentle high-ground mound 7u away) -> tank deliberately moves up onto high ground!
	wHG := func() *terrain.Terrain {
		const W, H = 256, 160
		sw := W / mapfmt.SurfaceCellSize
		sh := H / mapfmt.SurfaceCellSize
		wl := gd.Physics.WaterLevel
		if wl <= 0 {
			wl = 2.0
		}
		baseH := wl + 2.5
		pkg := &mapfmt.MapPackage{
			Meta: mapfmt.MapMeta{
				Name: "hg_combat_test", Width: W, Height: H, Biome: "temperate", WaterLevel: wl,
				Sectors: []mapfmt.SectorSpec{{ID: 0, Name: "open", HomePlayer: -1, CenterPos: vec.V2(128, 80)}},
			},
			Heights: make([]float32, W*H), Surfaces: make([]uint8, sw*sh), SectorGrid: make([]int16, sw*sh),
		}
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				dx := float64(x) - 90.0
				dy := float64(y) - 74.0
				d := math.Hypot(dx, dy)
				ht := baseH
				if d < 10.0 {
					ht += 1.8 * math.Cos(d/10.0*math.Pi*0.5)
				}
				pkg.Heights[y*W+x] = float32(ht)
			}
		}
		return terrain.New(pkg, gd)
	}()
	wC := sim.NewWorld(wHG, gd, sim.WorldConfig{Seed: 7142, PhysFactory: box2d.New})
	defer wC.Destroy()
	bHG := wC.SpawnUnit("medium_tank", 0, vec.V2(96, 80), 0, false)
	rHG := wC.SpawnUnit("medium_tank", 1, vec.V2(166, 80), math.Pi, false)
	wC.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{rHG}})
	initSnap, _ := findSnap(wC, bHG)
	peakZ := initSnap.Z
	for tick := 0; tick < 210; tick++ {
		wC.Step()
		if s, ok := findSnap(wC, bHG); ok && s.Z > peakZ {
			peakZ = s.Z
		}
	}
	if peakZ < initSnap.Z+0.6 {
		t.Fatalf("expected fighting tank to claim nearby higher ground: initZ=%.2f peakZ=%.2f", initSnap.Z, peakZ)
	}

	// Case B: MoveHold tank does NOT maneuver during combat (allow tiny shell blast recoil, zero lateral/drive dance)
	wB := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7141, PhysFactory: box2d.New})
	defer wB.Destroy()
	holdBlue := wB.SpawnUnit("medium_tank", 0, startB, 0, false)
	holdRed := wB.SpawnUnit("medium_tank", 1, startR, math.Pi, false)
	wB.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{holdBlue}})
	wB.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{holdRed}})
	maxHoldMove := 0.0
	maxHoldLat := 0.0
	for tick := 0; tick < 180; tick++ {
		wB.Step()
		if b, ok := findSnap(wB, holdBlue); ok {
			if d := b.Pos.Dist(startB); d > maxHoldMove {
				maxHoldMove = d
			}
			if lat := math.Abs(b.Pos.Y - startB.Y); lat > maxHoldLat {
				maxHoldLat = lat
			}
		}
	}
	if maxHoldLat > 0.35 || maxHoldMove > 2.2 {
		t.Fatalf("MoveHold tank must not combat-dance, moved %.2fu (lat=%.2fu)", maxHoldMove, maxHoldLat)
	}
}

// 17. Directional armor property: only units with directionalArmor=true (tanks) take front/rear
//     facing damage multipliers; buggies and artillery take uniform 1.0x damage from front and rear.
func TestBehavior_DirectionalArmorOnlyOnTanks(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 224, 160, nil, nil, 0)

	// Verify data config flags match roster design
	for _, k := range []string{"light_tank", "medium_tank", "heavy_tank"} {
		if !gd.Units.Units[k].DirectionalArmor {
			t.Fatalf("expected %q to have directionalArmor=true", k)
		}
	}
	for _, k := range []string{"scout_buggy", "artillery", "gun_turret", "hq", "factory"} {
		if gd.Units.Units[k].DirectionalArmor {
			t.Fatalf("expected %q to have directionalArmor=false", k)
		}
	}

	measureFirstHitDamage := func(victimKey string, victimAngle float64) float64 {
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7150, PhysFactory: box2d.New})
		defer w.Destroy()
		shooter := w.SpawnUnit("light_tank", 0, vec.V2(80, 80), 0, false)
		victim := w.SpawnUnit(victimKey, 1, vec.V2(115, 80), victimAngle, false)
		w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{shooter}})
		w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{victim}})
		w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{victim}, Value: float64(sim.HoldFire)})
		initSnap, _ := findSnap(w, victim)
		for tick := 0; tick < 60; tick++ {
			w.Step()
			cur, ok := findSnap(w, victim)
			if !ok {
				return initSnap.MaxHP
			}
			if cur.HP < initSnap.MaxHP-0.1 {
				return initSnap.MaxHP - cur.HP
			}
		}
		t.Fatalf("shooter never hit %q", victimKey)
		return 0
	}

	// Tank (medium_tank): rear hit deals substantially more damage than front hit
	tankFront := measureFirstHitDamage("medium_tank", math.Pi)
	tankRear := measureFirstHitDamage("medium_tank", 0)
	if tankRear <= tankFront*1.8 {
		t.Fatalf("expected medium_tank rear hit (%.1f) >> front hit (%.1f)", tankRear, tankFront)
	}

	// Artillery & Scout buggy: front and rear hits deal identical uniform 1.0x damage
	for _, k := range []string{"artillery", "scout_buggy"} {
		f := measureFirstHitDamage(k, math.Pi)
		r := measureFirstHitDamage(k, 0)
		if math.Abs(f-r) > 2.0 {
			t.Fatalf("expected %q without directionalArmor to take uniform damage: front=%.1f rear=%.1f", k, f, r)
		}
	}
}

// 18. Outrange backoff filter: tanks do NOT back off from enemies that are very weak, too fast,
//     or deal negligible damage (e.g., scout buggy rushing a tank, or lone light tank vs heavy tank),
//     while still backing off against real shorter-range threats (e.g., Battle tank vs healthy Light tank).
func TestBehavior_NoOutrangeBackoffFromWeakFastOrLowDamageEnemy(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, nil, 0)

	// Case A: Battle tank vs Scout buggy at 40u (inside buggy 52u range) -> tank must NOT back off!
	wA := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7160, PhysFactory: box2d.New})
	defer wA.Destroy()
	postA := vec.V2(96, 80)
	tankA := wA.SpawnUnit("medium_tank", 0, postA, 0, false)
	buggy := wA.SpawnUnit("scout_buggy", 1, vec.V2(136, 80), math.Pi, false)
	wA.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{buggy}})

	minX := postA.X
	for tick := 0; tick < 90; tick++ {
		wA.Step()
		if s, ok := findSnap(wA, tankA); ok && s.Pos.X < minX {
			minX = s.Pos.X
		}
	}
	if postA.X-minX > 1.5 {
		t.Fatalf("Battle tank should not back off from weak/fast scout_buggy, reversed %.2fu", postA.X-minX)
	}

	// Case B: Assault tank (8.5 u/s, 620 HP) vs lone Light tank (11.5 u/s, 150 HP) at 60u ->
	// Light tank is both much faster (>1.25x) and much weaker (>2.8x power gap), so Assault tank holds & fights!
	wB := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7161, PhysFactory: box2d.New})
	defer wB.Destroy()
	postB := vec.V2(96, 80)
	heavy := wB.SpawnUnit("heavy_tank", 0, postB, 0, false)
	lt := wB.SpawnUnit("light_tank", 1, vec.V2(156, 80), math.Pi, false)
	wB.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{lt}})

	sawBackoffKite := false
	for tick := 0; tick < 90; tick++ {
		wB.Step()
		if s, ok := findSnap(wB, heavy); ok && s.Behavior == sim.BehaviorKiting {
			sawBackoffKite = true
		}
	}
	if sawBackoffKite {
		t.Fatalf("Assault tank should not enter BehaviorKiting to back off from lone fast/weak light_tank")
	}
}

// 19. Reverse speed cap: backing off / reversing is physically capped at EffectiveReverseSpeed (45% of forward speed).
func TestBehavior_ReverseSpeedIsCapped(t *testing.T) {
	gd := loadBehaviorTestData(t)
	ter := newBehaviorTestTerrain(gd, 256, 160, nil, nil, 0)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 7170, PhysFactory: box2d.New})
	defer w.Destroy()

	// Artillery (forward 8.2 u/s, reverse cap 3.69 u/s) reversing away from enemy inside MinRange (fires 0 shots, pure engine reverse)
	arty := w.SpawnUnit("artillery", 0, vec.V2(110, 80), 0, false)
	enemy := w.SpawnUnit("light_tank", 1, vec.V2(126, 80), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{enemy}})
	w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{enemy}, Value: float64(sim.HoldFire)})

	maxRevCap := gd.Units.Units["artillery"].EffectiveReverseSpeed()
	tickRate := float64(gd.Physics.TickRate)
	peakRevSpeed := 0.0
	for tick := 0; tick < 120; tick++ {
		w.Step()
		if a, ok := findSnap(w, arty); ok {
			stepDist := a.Pos.Dist(a.PrevPos)
			if a.Pos.X < a.PrevPos.X {
				spd := stepDist * tickRate
				if spd > peakRevSpeed {
					peakRevSpeed = spd
				}
			}
		}
	}
	if peakRevSpeed < 1.5 {
		t.Fatalf("expected artillery to reverse away from enemy inside MinRange, peakRevSpeed=%.2f", peakRevSpeed)
	}
	if peakRevSpeed > maxRevCap+0.35 {
		t.Fatalf("reverse speed %.2f u/s exceeded reverse cap %.2f u/s (forward %.2f)",
			peakRevSpeed, maxRevCap, gd.Units.Units["artillery"].Speed)
	}
}

// 20. Front-armor discipline (150° / ±75° front arc) & never choosing a worse (< 0.95) position:
//     - A tank already perched on a hilltop never maneuvers downhill onto a worse (< 0.95) position.
//     - A tank attacking Primary Target A while flanked by additional enemies keeps Target A strictly
//       inside its 150° (±75°) frontal arc rather than turning its side or back to Target A.
func TestBehavior_FrontArmorDisciplineAndNeverChoosesWorsePosition(t *testing.T) {
	gd := loadBehaviorTestData(t)

	// Part A: Tank already on a +2.4u hilltop at ideal standoff (~74u) must NOT step off the hill onto worse ground.
	hillTer := func() *terrain.Terrain {
		const W, H = 256, 160
		sw := W / mapfmt.SurfaceCellSize
		sh := H / mapfmt.SurfaceCellSize
		wl := gd.Physics.WaterLevel
		if wl <= 0 {
			wl = 2.0
		}
		baseH := wl + 2.5
		pkg := &mapfmt.MapPackage{
			Meta: mapfmt.MapMeta{
				Name: "hilltop_hold", Width: W, Height: H, Biome: "temperate", WaterLevel: wl,
				Sectors: []mapfmt.SectorSpec{{ID: 0, Name: "open", HomePlayer: -1, CenterPos: vec.V2(128, 80)}},
			},
			Heights: make([]float32, W*H), Surfaces: make([]uint8, sw*sh), SectorGrid: make([]int16, sw*sh),
		}
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				d := math.Hypot(float64(x)-92.0, float64(y)-80.0)
				ht := baseH
				if d < 9.0 {
					ht += 2.4 * math.Cos(d/9.0*math.Pi*0.5)
				}
				pkg.Heights[y*W+x] = float32(ht)
			}
		}
		return terrain.New(pkg, gd)
	}()
	wHill := sim.NewWorld(hillTer, gd, sim.WorldConfig{Seed: 7180, PhysFactory: box2d.New})
	defer wHill.Destroy()
	peakTank := wHill.SpawnUnit("medium_tank", 0, vec.V2(92, 80), 0, false)
	foe := wHill.SpawnUnit("heavy_tank", 1, vec.V2(166, 80), math.Pi, false)
	wHill.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{foe}})
	wHill.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{foe}, Value: float64(sim.HoldFire)})
	// Use CmdAttack against an armed threat while enemy holds fire so shell recoil doesn't push us off the peak
	wHill.Enqueue(sim.Command{Kind: sim.CmdAttack, Player: 0, UnitIDs: []uint32{peakTank}, TargetUnitID: foe, Target: vec.V2(166, 80)})

	initPeak, _ := findSnap(wHill, peakTank)
	minZ := initPeak.Z
	for tick := 0; tick < 300; tick++ {
		wHill.Step()
		if s, ok := findSnap(wHill, peakTank); ok && s.Z < minZ {
			minZ = s.Z
		}
	}
	if initPeak.Z-minZ > 0.45 {
		t.Fatalf("tank on hilltop stepped down onto worse (<0.95) ground: initZ=%.2f minZ=%.2f", initPeak.Z, minZ)
	}

	// Part B: Multi-enemy engagement — tank explicitly attacking Target A (East) while flanked from
	// Northeast (+55°) and South (-95°) never exposes side/rear (>75° = 1.309 rad) to Target A.
	flatTer := newBehaviorTestTerrain(gd, 256, 192, nil, nil, 0)
	wMulti := sim.NewWorld(flatTer, gd, sim.WorldConfig{Seed: 7181, PhysFactory: box2d.New})
	defer wMulti.Destroy()
	hero := wMulti.SpawnUnit("heavy_tank", 0, vec.V2(96, 96), 0, false)
	targetA := wMulti.SpawnUnit("heavy_tank", 1, vec.V2(166, 96), math.Pi, false)
	flankNE := wMulti.SpawnUnit("medium_tank", 1, vec.V2(138, 152), -math.Pi*0.65, false)
	flankS := wMulti.SpawnUnit("medium_tank", 1, vec.V2(90, 32), math.Pi*0.5, false)
	wMulti.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{targetA, flankNE, flankS}})
	wMulti.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{targetA, flankNE, flankS}, Value: float64(sim.HoldFire)})
	wMulti.Enqueue(sim.Command{Kind: sim.CmdAttack, Player: 0, UnitIDs: []uint32{hero}, TargetUnitID: targetA, Target: vec.V2(166, 96)})

	const frontHalfRad = 75.0 * math.Pi / 180.0
	for tick := 0; tick < 240; tick++ {
		wMulti.Step()
		h, okH := findSnap(wMulti, hero)
		a, okA := findSnap(wMulti, targetA)
		if !okH || !okA {
			break
		}
		if tick >= 25 { // after initial settle
			angToA := a.Pos.Sub(h.Pos).Angle()
			off := math.Abs(math.Atan2(math.Sin(angToA-h.Angle), math.Cos(angToA-h.Angle)))
			if off > frontHalfRad {
				t.Fatalf("tick %d: directionalArmor tank exposed side/rear to attacked target (off=%.1f deg > 75 deg)",
					tick, off*180.0/math.Pi)
			}
		}
	}
}

// 21. Non-directional-armor combat maneuvering (Scout Buggy):
//     - A buggy engaged in combat performs free 360° combat maneuvers (including lateral/broadside
//       movement and claiming nearby lateral high ground without pivoting front-on in place).
//     - MoveHold suppresses combat maneuvering completely.
//     - HoldFire suppresses combat maneuvering when idle, while an explicit CmdAttack still engages & maneuvers.
func TestBehavior_BuggyFree360CombatManeuver(t *testing.T) {
	gd := loadBehaviorTestData(t)

	// Part A: Buggy fighting another buggy with a lateral (+Y = 90° broadside!) high-ground mound 7u away
	// must strafe freely onto the lateral mound (proving 360° maneuvering without directional-armor cone lock)
	// and never hull-pivot toward the enemy while stationary before its first scan.
	latHillTer := func() *terrain.Terrain {
		const W, H = 224, 160
		sw := W / mapfmt.SurfaceCellSize
		sh := H / mapfmt.SurfaceCellSize
		wl := gd.Physics.WaterLevel
		if wl <= 0 {
			wl = 2.0
		}
		baseH := wl + 2.5
		pkg := &mapfmt.MapPackage{
			Meta: mapfmt.MapMeta{
				Name: "buggy_lat_hill", Width: W, Height: H, Biome: "temperate", WaterLevel: wl,
				Sectors: []mapfmt.SectorSpec{{ID: 0, Name: "open", HomePlayer: -1, CenterPos: vec.V2(112, 80)}},
			},
			Heights: make([]float32, W*H), Surfaces: make([]uint8, sw*sh), SectorGrid: make([]int16, sw*sh),
		}
		for y := 0; y < H; y++ {
			for x := 0; x < W; x++ {
				// Pure 90° broadside mound north (+Y) of the flat post at (90, 80) (post itself sits on flat ground!)
				d := math.Hypot(float64(x)-90.0, float64(y)-88.5)
				ht := baseH
				if d < 8.0 {
					ht += 2.0 * math.Cos(d/8.0*math.Pi*0.5)
				}
				pkg.Heights[y*W+x] = float32(ht)
			}
		}
		return terrain.New(pkg, gd)
	}()

	wA := sim.NewWorld(latHillTer, gd, sim.WorldConfig{Seed: 7190, PhysFactory: box2d.New})
	defer wA.Destroy()
	startB := vec.V2(90, 80)
	// Facing South (-Pi/2) while enemy buggy is East (0) — proving buggy does NOT pivot front-on in place!
	bug := wA.SpawnUnit("scout_buggy", 0, startB, -math.Pi*0.5, false)
	foe := wA.SpawnUnit("scout_buggy", 1, vec.V2(134, 80), math.Pi, false) // 44u away (in 52u range)
	wA.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{foe}})
	wA.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{foe}, Value: float64(sim.HoldFire)})

	// During the initial 20 ticks (before first scan), buggy must NOT hull-pivot toward East enemy
	for tick := 0; tick < 20; tick++ {
		wA.Step()
	}
	earlySnap, ok := findSnap(wA, bug)
	if !ok {
		t.Fatalf("buggy disappeared early")
	}
	if errAng := math.Abs(math.Atan2(math.Sin(earlySnap.Angle-(-math.Pi*0.5)), math.Cos(earlySnap.Angle-(-math.Pi*0.5)))); errAng > 0.15 {
		t.Fatalf("buggy without directionalArmor should not hull-pivot in place toward flank enemy, angle=%.2f", earlySnap.Angle)
	}

	// Over the next ticks (with high-HP enemy light_tank or fresh enemy buggy so combat lasts long enough for a scan),
	// let's make sure the buggy stays engaged and moves freely onto the 90° lateral mound!
	wB := sim.NewWorld(latHillTer, gd, sim.WorldConfig{Seed: 7191, PhysFactory: box2d.New})
	defer wB.Destroy()
	bugB := wB.SpawnUnit("scout_buggy", 0, startB, 0, false)
	// Armed HoldFire enemy tank at 44u: Wait — buggy_mg deals 0.10x to tanks, but enemy tank deals 23 DPS to buggy,
	// so enemyDealsMeaningfulDamage(bugB, foeB) is true and foeB survives >100 ticks so bugB maneuvers freely!
	foeB := wB.SpawnUnit("light_tank", 1, vec.V2(134, 80), math.Pi, false)
	wB.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{foeB}})
	wB.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{foeB}, Value: float64(sim.HoldFire)})

	initSnapB, _ := findSnap(wB, bugB)
	maxLatY := startB.Y
	peakZ := initSnapB.Z
	for tick := 0; tick < 180; tick++ {
		wB.Step()
		if s, ok := findSnap(wB, bugB); ok {
			if s.Pos.Y > maxLatY {
				maxLatY = s.Pos.Y
			}
			if s.Z > peakZ {
				peakZ = s.Z
			}
		}
	}
	if maxLatY-startB.Y < 4.0 || peakZ < initSnapB.Z+0.5 {
		t.Fatalf("expected engaged buggy to maneuver freely 90° laterally onto high ground: latDelta=%.2f initZ=%.2f peakZ=%.2f",
			maxLatY-startB.Y, initSnapB.Z, peakZ)
	}

	// Part B: MoveHold suppresses buggy combat maneuvers; HoldFire suppresses idle combat maneuvers,
	// while explicit CmdAttack overrides HoldFire and allows combat maneuvering.
	wHold := sim.NewWorld(latHillTer, gd, sim.WorldConfig{Seed: 7192, PhysFactory: box2d.New})
	defer wHold.Destroy()
	bugHold := wHold.SpawnUnit("scout_buggy", 0, startB, 0, false)
	foeHold := wHold.SpawnUnit("light_tank", 1, vec.V2(134, 80), math.Pi, false)
	wHold.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{bugHold}})
	wHold.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{foeHold}})
	wHold.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{foeHold}, Value: float64(sim.HoldFire)})
	for tick := 0; tick < 150; tick++ {
		wHold.Step()
	}
	if s, _ := findSnap(wHold, bugHold); s.Pos.Dist(startB) > 0.8 {
		t.Fatalf("MoveHold buggy must not combat-maneuver, moved %.2fu", s.Pos.Dist(startB))
	}

	wHF := sim.NewWorld(latHillTer, gd, sim.WorldConfig{Seed: 7193, PhysFactory: box2d.New})
	defer wHF.Destroy()
	bugHF := wHF.SpawnUnit("scout_buggy", 0, startB, 0, false)
	foeHF := wHF.SpawnUnit("light_tank", 1, vec.V2(134, 80), math.Pi, false)
	wHF.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{bugHF}, Value: float64(sim.HoldFire)})
	wHF.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{foeHF}})
	wHF.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{foeHF}, Value: float64(sim.HoldFire)})
	for tick := 0; tick < 120; tick++ {
		wHF.Step()
	}
	if s, _ := findSnap(wHF, bugHF); s.Pos.Dist(startB) > 0.8 {
		t.Fatalf("idle HoldFire buggy (not engaged) must not combat-maneuver, moved %.2fu", s.Pos.Dist(startB))
	}
	// Now give explicit CmdAttack -> buggy engages & maneuvers onto the 90° lateral high ground!
	wHF.Enqueue(sim.Command{Kind: sim.CmdAttack, Player: 0, UnitIDs: []uint32{bugHF}, TargetUnitID: foeHF, Target: vec.V2(134, 80)})
	maxYAfterCmd := startB.Y
	for tick := 0; tick < 180; tick++ {
		wHF.Step()
		if s, ok := findSnap(wHF, bugHF); ok && s.Pos.Y > maxYAfterCmd {
			maxYAfterCmd = s.Pos.Y
		}
	}
	if maxYAfterCmd-startB.Y < 4.0 {
		t.Fatalf("expected HoldFire buggy with explicit CmdAttack to engage and combat-maneuver laterally, latDelta=%.2f",
			maxYAfterCmd-startB.Y)
	}
}
