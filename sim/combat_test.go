package sim_test

import (
	"math"
	"sort"
	"testing"

	"github.com/whisk/project-aa/data"
	"github.com/whisk/project-aa/mapfmt"
	"github.com/whisk/project-aa/sim"
	"github.com/whisk/project-aa/sim/combat"
	"github.com/whisk/project-aa/sim/phys/box2d"
	"github.com/whisk/project-aa/sim/terrain"
	"github.com/whisk/project-aa/vec"
)

// cloneGameDataWithTestFixtures returns a deep-copied GameData with stable synthetic units and
// weapons for Layer-1 combat mechanics tests. Because mechanics tests run against these fixtures
// rather than live balance numbers, frequent edits to units.json / weapons.json never cause false
// failures while engine regressions are still caught immediately.
func cloneGameDataWithTestFixtures(t *testing.T) *data.GameData {
	t.Helper()
	base, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	gd := *base
	gd.Weapons.Weapons = make(map[string]data.WeaponDef, len(base.Weapons.Weapons)+6)
	for k, v := range base.Weapons.Weapons {
		gd.Weapons.Weapons[k] = v
	}
	gd.Units.Units = make(map[string]data.UnitDef, len(base.Units.Units)+8)
	for k, v := range base.Units.Units {
		gd.Units.Units[k] = v
	}

	// Fixed mechanics-test global parameters (independent of live balance tuning)
	gd.Weapons.HighGroundRangeBonusPerUnit = 0.015
	gd.Weapons.HighGroundRangeBonusCap = 0.30
	gd.Weapons.Accuracy = data.AccuracyConfig{
		ZeroInMoveTolerance:  4.0,
		ZeroInFactorPerShot:  0.62,
		ZeroInMinMult:        0.14,
		MovingSpreadBonus:    0.65,
		ElevationSpreadRatio: 0.45,
	}

	stdSusp := data.SuspensionDef{Stiffness: 1.4, Damping: 0.38, Travel: 0.85}

	gd.Weapons.Weapons["test_direct_gun"] = data.WeaponDef{
		Kind:         "ballistic",
		Range:        70,
		Damage:       40,
		ReloadSec:    1.2,
		ShellSpeed:   140,
		SpreadRad:    0.050,
		BlastRadius:  5.0,
		BlastImpulse: 140,
	}
	gd.Weapons.Weapons["test_high_arc_gun"] = data.WeaponDef{
		Kind:         "artillery",
		Range:        150,
		MinRange:     35,
		Damage:       75,
		ReloadSec:    3.0,
		ShellSpeed:   105,
		HighArc:      true,
		SpreadRad:    0.050,
		BlastRadius:  4.5,
		BlastImpulse: 130,
	}
	gd.Weapons.Weapons["test_twin_sync_gun"] = data.WeaponDef{
		Kind:         "ballistic",
		Range:        90,
		Damage:       60,
		Salvo:        2,
		SalvoDelaySec: 0,
		ReloadSec:    2.5,
		ShellSpeed:   135,
		SpreadRad:    0.050,
		BlastRadius:  3.0,
		BlastImpulse: 120,
	}
	gd.Weapons.Weapons["test_twin_stagger_gun"] = data.WeaponDef{
		Kind:          "ballistic",
		Range:         90,
		Damage:        50,
		Salvo:         2,
		SalvoDelaySec: 0.45,
		ReloadSec:     2.8,
		ShellSpeed:    135,
		SpreadRad:     0.050,
		BlastRadius:   2.8,
		BlastImpulse:  110,
	}

	gd.Units.Units["test_direct"] = data.UnitDef{
		Name:       "Test Direct Tank",
		Class:      data.SizeM,
		Movement:   data.MovementGround,
		HP:         300,
		Mass:       16,
		Radius:     2.1,
		Speed:      12,
		Accel:      14,
		Brake:      28,
		TurnRate:   2.8,
		Sight:      80,
		Weapon:     "test_direct_gun",
		WadeDepth:  1.4,
		Suspension: stdSusp,
	}
	gd.Units.Units["test_high_arc"] = data.UnitDef{
		Name:            "Test Artillery",
		Class:           data.SizeM,
		Movement:        data.MovementGround,
		FireWhenStopped: true,
		HP:              200,
		Mass:            12,
		Radius:          2.0,
		Speed:           10,
		Accel:           12,
		Brake:           26,
		TurnRate:        2.4,
		Sight:           90,
		Weapon:          "test_high_arc_gun",
		WadeDepth:       1.2,
		Suspension:      stdSusp,
	}
	gd.Units.Units["test_twin_sync"] = data.UnitDef{
		Name:       "Test Twin Sync",
		Class:      data.SizeXL,
		Movement:   data.MovementGround,
		HP:         1200,
		Mass:       60,
		Radius:     3.2,
		Speed:      7,
		Accel:      8,
		Brake:      20,
		TurnRate:   1.5,
		Sight:      100,
		Weapon:     "test_twin_sync_gun",
		WadeDepth:  2.0,
		Suspension: stdSusp,
	}
	gd.Units.Units["test_twin_stagger"] = data.UnitDef{
		Name:       "Test Twin Stagger",
		Class:      data.SizeL,
		Movement:   data.MovementGround,
		HP:         900,
		Mass:       34,
		Radius:     2.8,
		Speed:      8.5,
		Accel:      10,
		Brake:      22,
		TurnRate:   1.9,
		Sight:      100,
		Weapon:     "test_twin_stagger_gun",
		WadeDepth:  1.8,
		Suspension: stdSusp,
	}
	gd.Units.Units["test_dummy"] = data.UnitDef{
		Name:       "Test Heavy Dummy",
		Class:      data.SizeL,
		Movement:   data.MovementGround,
		HP:         10000,
		Mass:       30,
		Radius:     2.6,
		Speed:      6,
		Accel:      8,
		Brake:      20,
		TurnRate:   1.5,
		Sight:      40,
		Weapon:     "",
		WadeDepth:  1.6,
		Suspension: stdSusp,
	}
	gd.Units.Units["test_fragile"] = data.UnitDef{
		Name:       "Test Fragile Target",
		Class:      data.SizeS,
		Movement:   data.MovementGround,
		HP:         30,
		Mass:       7,
		Radius:     1.6,
		Speed:      12,
		Accel:      16,
		Brake:      30,
		TurnRate:   3.2,
		Sight:      40,
		Weapon:     "",
		WadeDepth:  1.0,
		Suspension: stdSusp,
	}
	return &gd
}

// newTestTerrain builds a self-contained terrain of size w x h using heightFn(x, y) above baseH.
func newTestTerrain(w, h int, gd *data.GameData, heightFn func(x, y float64) float64) *terrain.Terrain {
	surfCols := (w + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	surfRows := (h + mapfmt.SurfaceCellSize - 1) / mapfmt.SurfaceCellSize
	wl := gd.Physics.WaterLevel
	if wl <= 0 {
		wl = 2.0
	}
	baseH := wl + 2.5
	pkg := &mapfmt.MapPackage{
		Meta: mapfmt.MapMeta{
			Name:       "test_combat",
			Width:      w,
			Height:     h,
			Biome:      "temperate",
			WaterLevel: wl,
		},
		Heights:  make([]float32, w*h),
		Surfaces: make([]uint8, surfCols*surfRows),
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			z := baseH
			if heightFn != nil {
				z += heightFn(float64(x), float64(y))
			}
			pkg.Heights[y*w+x] = float32(z)
		}
	}
	return terrain.New(pkg, gd)
}

func checkNoDoubleFire(t *testing.T, w *sim.World, gd *data.GameData, lastShotTick map[uint32]int64) {
	t.Helper()
	for _, sh := range w.RecentShots() {
		if sh.Tick != w.Tick()-1 {
			continue
		}
		if prev, ok := lastShotTick[sh.ShooterID]; ok && sh.Tick != prev {
			wDef := gd.Weapons.Weapons[sh.WeaponKey]
			minGapSec := wDef.ReloadSec
			if wDef.Salvo > 1 && wDef.SalvoDelaySec > 0 && wDef.SalvoDelaySec < minGapSec {
				minGapSec = wDef.SalvoDelaySec
			}
			minGap := int64(math.Floor(minGapSec*float64(gd.Physics.TickRate))) - 1
			if sh.Tick-prev < minGap {
				t.Fatalf("unit %d (%s) double-fired: prev tick %d, next tick %d (min gap %d)",
					sh.ShooterID, sh.WeaponKey, prev, sh.Tick, minGap)
			}
		}
		lastShotTick[sh.ShooterID] = sh.Tick
	}
}

// ============================================================================
// LAYER 1: ENGINE MECHANICS TESTS (synthetic fixtures, immune to JSON tuning)
// ============================================================================

// TestCombatMechanicsTurretAimRecoilFriendlyFireAndDeterminism verifies independent monotonic turret
// tracking at close range (no oscillation), barrel & physical chassis recoil, friendly-fire splash
// & blast knockback, 3-tier breakup on kill, turret calm hold + recenter, and bit-exact determinism.
func TestCombatMechanicsTurretAimRecoilFriendlyFireAndDeterminism(t *testing.T) {
	gd := cloneGameDataWithTestFixtures(t)
	ter := newTestTerrain(128, 128, gd, nil)

	runOnce := func() string {
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 909, PhysFactory: box2d.New})
		defer w.Destroy()

		// Shooter faces South (+pi/2); close enemy sits directly East (7.2u away) with a friendly
		// fragile unit standing right next to the enemy to verify splash + knockback.
		shooter := w.SpawnUnit("test_direct", 0, vec.V2(48, 64), math.Pi*0.5, false)
		enemy := w.SpawnUnit("test_fragile", 1, vec.V2(55.2, 64), math.Pi, false)
		ally := w.SpawnUnit("test_fragile", 0, vec.V2(54.0, 67.2), math.Pi, false)
		w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{shooter, ally}})
		w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{enemy}})

		allyStart := vec.V2(54.0, 67.2)
		prevTurret := math.Pi * 0.5
		prevSign := 0
		reversals := 0
		firedTick := -1
		killTick := -1
		turretAtKill := 0.0
		maxRecoil := 0.0
		recoilKickX := 0.0
		maxAllyShift := 0.0
		sawTurretTurn := false
		lastShot := make(map[uint32]int64)

		for tick := 0; tick < 210; tick++ {
			w.Step()
			checkNoDoubleFire(t, w, gd, lastShot)
			for _, sh := range w.RecentShots() {
				if sh.ShooterID == shooter && sh.Tick == w.Tick()-1 && firedTick < 0 {
					firedTick = tick
				}
			}

			var sSnap *sim.UnitSnapshot
			enemyAlive := false
			for _, u := range w.Units() {
				if u.ID == shooter {
					cp := u
					sSnap = &cp
				}
				if u.ID == enemy && u.Kind.IsVehicle() {
					enemyAlive = true
				}
				if u.ID == ally {
					if d := u.Pos.Dist(allyStart); d > maxAllyShift {
						maxAllyShift = d
					}
				}
			}
			if sSnap == nil {
				t.Fatalf("shooter vanished")
			}
			if math.Abs(sSnap.TurretAngle-sSnap.Angle) > 0.5 {
				sawTurretTurn = true
			}
			if sSnap.Recoil > maxRecoil {
				maxRecoil = sSnap.Recoil
			}
			if firedTick >= 0 && tick <= firedTick+4 {
				if shift := 48.0 - sSnap.Pos.X; shift > recoilKickX {
					recoilKickX = shift
				}
			}
			if firedTick < 0 {
				d := sSnap.TurretAngle - prevTurret
				for d > math.Pi {
					d -= 2 * math.Pi
				}
				for d < -math.Pi {
					d += 2 * math.Pi
				}
				if math.Abs(d) > 0.005 {
					sign := 1
					if d < 0 {
						sign = -1
					}
					if prevSign != 0 && sign != prevSign {
						reversals++
					}
					prevSign = sign
				}
			}
			prevTurret = sSnap.TurretAngle

			if !enemyAlive && killTick < 0 {
				killTick = tick
				turretAtKill = sSnap.TurretAngle
			}
			if killTick >= 0 && tick == killTick+25 {
				if drift := math.Abs(sSnap.TurretAngle - turretAtKill); drift > 0.15 {
					t.Fatalf("turret snapped back too hastily after kill: drifted %.2f rad in 0.8s", drift)
				}
			}
		}

		if !sawTurretTurn {
			t.Fatalf("expected independent turret rotation toward enemy")
		}
		if firedTick < 0 {
			t.Fatalf("shooter failed to fire at close-range target (possible oscillation deadlock)")
		}
		if reversals > 0 {
			t.Fatalf("expected monotonic turret aim without oscillation, got %d reversals", reversals)
		}
		if maxRecoil < 0.85 {
			t.Fatalf("expected gun barrel recoil stroke >= 0.85, got %.2f", maxRecoil)
		}
		if recoilKickX < 0.03 {
			t.Fatalf("expected physical backward chassis recoil kick >= 0.03u, got %.3fu", recoilKickX)
		}
		if killTick < 0 {
			t.Fatalf("expected shooter to destroy fragile enemy")
		}
		if maxAllyShift < 0.25 {
			t.Fatalf("expected blast knockback to shove nearby ally, maxShift=%.2fu", maxAllyShift)
		}

		allyDamagedOrWrecked := false
		wrecks := 0
		for _, u := range w.Units() {
			if u.ID == ally && (!u.Kind.IsVehicle() || u.HP < u.MaxHP-0.5) {
				allyDamagedOrWrecked = true
			}
			if u.Kind == sim.EntityWreck {
				wrecks++
			}
		}
		if !allyDamagedOrWrecked {
			t.Fatalf("expected friendly-fire blast splash to damage nearby ally")
		}
		if wrecks == 0 {
			t.Fatalf("expected gunfire kill to leave physical wreck debris")
		}

		// After hold timer (~3s total), turret should smoothly recenter toward hull angle
		for tick := 0; tick < 90; tick++ {
			w.Step()
		}
		for _, u := range w.Units() {
			if u.ID == shooter {
				if errAng := math.Abs(u.TurretAngle - u.Angle); errAng > 0.25 {
					t.Fatalf("expected turret to recenter after hold timer, err=%.2f rad", errAng)
				}
			}
		}
		return w.StateHash()
	}

	h1 := runOnce()
	h2 := runOnce()
	if h1 != h2 {
		t.Fatalf("combat determinism mismatch: %s != %s", h1, h2)
	}
}

// TestCombatMechanicsHillOcclusionHighGroundAndAttackGround verifies:
//  1. A 10.5u hill ridge blocks direct fire; CmdAttackGround force-fires into the hill without
//     double-firing while the covered enemy behind it takes 0 damage.
//  2. A unit on a +14u plateau outranges an identical valley unit placed between baseRange and
//     EffectiveRange, damaging it while taking zero return fire.
func TestCombatMechanicsHillOcclusionHighGroundAndAttackGround(t *testing.T) {
	gd := cloneGameDataWithTestFixtures(t)
	ter := newTestTerrain(256, 160, gd, func(x, y float64) float64 {
		h := 0.0
		// North lane (y~40): 10.5u hill crest at x=128
		hillD := math.Hypot((x-128.0)/10.0, (y-40.0)/18.0)
		if hillD < 1.25 {
			h = math.Max(h, 10.5*(1.0-vec.Smoothstep(0.22, 1.20, hillD)))
		}
		// South lane (y~120): +14u western plateau (x=20..76, y=94..146)
		mx := vec.Smoothstep(18, 22, x) * (1.0 - vec.Smoothstep(74, 78, x))
		my := vec.Smoothstep(92, 96, y) * (1.0 - vec.Smoothstep(144, 148, y))
		h = math.Max(h, 14.0*mx*my)
		return h
	})

	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 42, PhysFactory: box2d.New})
	defer w.Destroy()

	// North lane: 54u apart across 10.5u hill (well inside 70u range, but direct LOF blocked)
	hillShooter := w.SpawnUnit("test_direct", 0, vec.V2(101, 40), 0, false)
	hillCovered := w.SpawnUnit("test_dummy", 1, vec.V2(155, 40), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdAttackGround, Player: 0, UnitIDs: []uint32{hillShooter}, Target: vec.V2(155, 40)})
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{hillCovered}})

	// South lane: 78u apart (> 70u flat range, < 84.7u +14u high-ground range)
	hiBlue := w.SpawnUnit("test_direct", 0, vec.V2(70, 120), 0, false)
	loRed := w.SpawnUnit("test_direct", 1, vec.V2(148, 120), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{hiBlue}})
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{loRed}})

	hillBlasts := 0
	lastShot := make(map[uint32]int64)
	for tick := 0; tick < 300; tick++ {
		w.Step()
		checkNoDoubleFire(t, w, gd, lastShot)
		for _, b := range w.RecentBlasts() {
			if b.Tick == w.Tick()-1 && b.Pos.Y < 70 && b.Pos.X > 112 && b.Pos.X < 144 {
				hillBlasts++
			}
		}
	}

	snaps := make(map[uint32]sim.UnitSnapshot)
	for _, u := range w.Units() {
		snaps[u.ID] = u
	}
	if hillBlasts == 0 {
		t.Fatalf("expected CmdAttackGround shots to impact the central hill ridge")
	}
	if cov := snaps[hillCovered]; !cov.Kind.IsVehicle() || cov.HP < cov.MaxHP-0.1 {
		t.Fatalf("covered unit behind hill should take 0 damage, got hp=%.1f/%.1f", cov.HP, cov.MaxHP)
	}
	if hb := snaps[hiBlue]; !hb.Kind.IsVehicle() || hb.HP < hb.MaxHP-0.1 {
		t.Fatalf("high-ground unit should be untouched by outranged valley unit, got hp=%.1f/%.1f", hb.HP, hb.MaxHP)
	}
	if lr := snaps[loRed]; lr.Kind.IsVehicle() && lr.HP >= lr.MaxHP-1.0 {
		t.Fatalf("expected high-ground unit to outrange and damage valley unit (hp=%.1f/%.1f)", lr.HP, lr.MaxHP)
	}
}

// TestCombatMechanicsAccuracyMovingPenaltyAndZeroIn verifies:
//  1. First-shot ballistic dispersion is realistically non-zero.
//  2. A moving shooter suffers strictly higher spread than a standing shooter.
//  3. Stationary bracketing/zeroing-in cuts dispersion by >55% by shots 5-6.
func TestCombatMechanicsAccuracyMovingPenaltyAndZeroIn(t *testing.T) {
	gd := cloneGameDataWithTestFixtures(t)
	ter := newTestTerrain(160, 128, gd, nil)

	const numSeeds = 16
	var standEarlySum, standLateSum, moveEarlySum float64
	var standEarlyN, standLateN, moveEarlyN int

	for s := int64(1); s <= numSeeds; s++ {
		// 1. Standing shooter zeroing in over 6 shots against 10k-HP dummy
		wS := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 1000 + s*17, PhysFactory: box2d.New})
		sh := wS.SpawnUnit("test_direct", 0, vec.V2(22, 64), 0, false)
		tg := wS.SpawnUnit("test_dummy", 1, vec.V2(84, 64), math.Pi, false) // 62u (< 70u range)
		wS.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{sh}})
		wS.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tg}})

		shotNum := 0
		seen := make(map[uint32]bool)
		for tick := 0; tick < 300 && shotNum < 6; tick++ {
			wS.Step()
			for _, p := range wS.Projectiles() {
				if p.Team == 0 && !seen[p.ID] {
					seen[p.ID] = true
					shotNum++
					yawErr := math.Abs(p.Vel.Angle())
					if shotNum == 1 {
						standEarlySum += yawErr
						standEarlyN++
					} else if shotNum >= 5 {
						standLateSum += yawErr
						standLateN++
					}
				}
			}
		}
		wS.Destroy()

		// 2. Moving shooter driving east while firing at dummy ahead (shot 1 dispersion)
		wM := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 1000 + s*17, PhysFactory: box2d.New})
		shM := wM.SpawnUnit("test_direct", 0, vec.V2(22, 64), 0, false)
		tgM := wM.SpawnUnit("test_dummy", 1, vec.V2(108, 64), math.Pi, false) // starts outside 70u so unit accelerates to full speed first
		wM.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{shM}, Target: vec.V2(90, 64)})
		wM.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tgM}})
		gotMoveShot := false
		for tick := 0; tick < 180 && !gotMoveShot; tick++ {
			wM.Step()
			for _, p := range wM.Projectiles() {
				if p.Team == 0 {
					moveEarlySum += math.Abs(p.Vel.Angle())
					moveEarlyN++
					gotMoveShot = true
					break
				}
			}
		}
		wM.Destroy()
	}

	if standEarlyN < numSeeds || standLateN < numSeeds || moveEarlyN < numSeeds {
		t.Fatalf("insufficient samples: standEarly=%d standLate=%d moveEarly=%d (want %d)",
			standEarlyN, standLateN, moveEarlyN, numSeeds)
	}
	standEarly := standEarlySum / float64(standEarlyN)
	standLate := standLateSum / float64(standLateN)
	moveEarly := moveEarlySum / float64(moveEarlyN)

	if standEarly < 0.010 {
		t.Fatalf("expected non-zero first-shot dispersion, got %.5f rad", standEarly)
	}
	if moveEarly <= standEarly*1.15 {
		t.Fatalf("expected moving shooter spread (%.4f) to clearly exceed standing spread (%.4f)", moveEarly, standEarly)
	}
	if standLate >= standEarly*0.45 {
		t.Fatalf("expected static zeroing-in to cut spread by >55%% (early=%.4f, late=%.4f)", standEarly, standLate)
	}
}

// TestCombatMechanicsDualCannonParallelAndStaggered verifies both multi-barrel firing modes:
// simultaneous parallel salvo (salvoDelaySec=0) and staggered alternating barrels (salvoDelaySec>0).
func TestCombatMechanicsDualCannonParallelAndStaggered(t *testing.T) {
	gd := cloneGameDataWithTestFixtures(t)
	ter := newTestTerrain(140, 128, gd, nil)

	// 1. Simultaneous twin salvo -> strictly parallel velocity vectors from distinct barrels
	wSync := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 707, PhysFactory: box2d.New})
	sh := wSync.SpawnUnit("test_twin_sync", 0, vec.V2(24, 64), 0, false)
	tg := wSync.SpawnUnit("test_dummy", 1, vec.V2(94, 64), math.Pi, false)
	wSync.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{sh}})
	wSync.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tg}})

	foundParallel := false
	for tick := 0; tick < 60 && !foundParallel; tick++ {
		wSync.Step()
		var projs []sim.ProjectileSnapshot
		for _, p := range wSync.Projectiles() {
			if p.Team == 0 {
				projs = append(projs, p)
			}
		}
		if len(projs) == 2 {
			a, b := projs[0], projs[1]
			if a.Vel.Dist(b.Vel) > 1e-6 || math.Abs(a.VZ-b.VZ) > 1e-6 {
				t.Fatalf("simultaneous twin shells must fly strictly parallel: velA=%v/%f velB=%v/%f", a.Vel, a.VZ, b.Vel, b.VZ)
			}
			if a.StartPos.Dist(b.StartPos) < 0.5 {
				t.Fatalf("simultaneous twin shells must spawn from distinct barrels, sep=%.2fu", a.StartPos.Dist(b.StartPos))
			}
			foundParallel = true
		}
	}
	wSync.Destroy()
	if !foundParallel {
		t.Fatalf("test_twin_sync never fired its simultaneous 2-shell salvo")
	}

	// 2. Staggered twin cannons -> ~0.45s gap with independent Recoil/Recoil2
	wStag := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 708, PhysFactory: box2d.New})
	hv := wStag.SpawnUnit("test_twin_stagger", 0, vec.V2(24, 64), 0, false)
	tg2 := wStag.SpawnUnit("test_dummy", 1, vec.V2(94, 64), math.Pi, false)
	wStag.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{hv}})
	wStag.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tg2}})

	var shotTicks []int64
	sawLeftOnly := false
	sawRight := false
	for tick := 0; tick < 80 && len(shotTicks) < 2; tick++ {
		wStag.Step()
		for _, ev := range wStag.RecentShots() {
			if ev.ShooterID == hv && ev.Tick == wStag.Tick()-1 {
				shotTicks = append(shotTicks, ev.Tick)
			}
		}
		for _, u := range wStag.Units() {
			if u.ID == hv {
				if u.Recoil > 0.9 && u.Recoil2 < 0.1 {
					sawLeftOnly = true
				}
				if u.Recoil2 > 0.9 {
					sawRight = true
				}
			}
		}
	}
	wStag.Destroy()
	if len(shotTicks) < 2 {
		t.Fatalf("test_twin_stagger did not fire both barrels, shots=%v", shotTicks)
	}
	expectedGap := int64(math.Round(0.45 * float64(gd.Physics.TickRate)))
	if gap := shotTicks[1] - shotTicks[0]; gap < expectedGap-2 || gap > expectedGap+2 {
		t.Fatalf("expected ~%d ticks stagger, got %d ticks", expectedGap, gap)
	}
	if !sawLeftOnly || !sawRight {
		t.Fatalf("expected independent per-barrel recoil (leftOnly=%v right=%v)", sawLeftOnly, sawRight)
	}
}

// TestCombatMechanicsHighArcMinRangeAndFireWhenStopped verifies high-arc artillery clearance over
// tall hills, FireWhenStopped enforcement while moving, and MinRange no-fire + reverse backoff.
func TestCombatMechanicsHighArcMinRangeAndFireWhenStopped(t *testing.T) {
	gd := cloneGameDataWithTestFixtures(t)
	hillTer := newTestTerrain(220, 96, gd, func(x, y float64) float64 {
		d := math.Hypot((x-110.0)/10.0, (y-48.0)/18.0)
		if d < 1.25 {
			return 10.5 * (1.0 - vec.Smoothstep(0.22, 1.20, d))
		}
		return 0
	})

	// 1. High-arc lob over 10.5u hill ridge (74u across crest)
	wHill := sim.NewWorld(hillTer, gd, sim.WorldConfig{Seed: 801, PhysFactory: box2d.New})
	arty := wHill.SpawnUnit("test_high_arc", 0, vec.V2(72, 48), 0, false)
	tgt := wHill.SpawnUnit("test_dummy", 1, vec.V2(146, 48), math.Pi, false)
	wHill.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{arty}})
	wHill.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tgt}})

	maxApexZ := 0.0
	shots := 0
	for tick := 0; tick < 360; tick++ {
		wHill.Step()
		for _, sh := range wHill.RecentShots() {
			if sh.ShooterID == arty && sh.Tick == wHill.Tick()-1 {
				shots++
			}
		}
		for _, p := range wHill.Projectiles() {
			if p.Kind == "artillery" && p.Z > maxApexZ {
				maxApexZ = p.Z
			}
		}
	}
	var tgtHP, tgtMax float64
	for _, u := range wHill.Units() {
		if u.ID == tgt {
			tgtHP, tgtMax = u.HP, u.MaxHP
		}
	}
	wHill.Destroy()
	if shots < 2 {
		t.Fatalf("expected >=2 high-arc shots over hill, got %d", shots)
	}
	if maxApexZ < 18.0 || maxApexZ > 85.0 {
		t.Fatalf("expected readable high-arc apex in [18..85u], got %.1fu", maxApexZ)
	}
	if tgtHP >= tgtMax-1.0 {
		t.Fatalf("expected high-arc shells to clear hill and damage target behind it (hp=%.1f/%.1f)", tgtHP, tgtMax)
	}

	// 2. FireWhenStopped while moving + MinRange reverse backoff on flat ground
	flatTer := newTestTerrain(160, 96, gd, nil)
	wMove := sim.NewWorld(flatTer, gd, sim.WorldConfig{Seed: 802, PhysFactory: box2d.New})
	aMove := wMove.SpawnUnit("test_high_arc", 0, vec.V2(20, 48), 0, false)
	tFar := wMove.SpawnUnit("test_dummy", 1, vec.V2(120, 48), math.Pi, false)
	wMove.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{aMove}, Target: vec.V2(60, 48)})
	wMove.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tFar}})
	for tick := 0; tick < 90; tick++ {
		wMove.Step()
		moving := false
		for _, u := range wMove.Units() {
			if u.ID == aMove && u.Pos.Dist(u.PrevPos)*float64(gd.Physics.TickRate) > 1.0 {
				moving = true
			}
		}
		if moving {
			for _, sh := range wMove.RecentShots() {
				if sh.ShooterID == aMove && sh.Tick == wMove.Tick()-1 {
					t.Fatalf("FireWhenStopped violated at tick %d while moving", tick)
				}
			}
		}
	}
	wMove.Destroy()

	wMin := sim.NewWorld(flatTer, gd, sim.WorldConfig{Seed: 803, PhysFactory: box2d.New})
	aMin := wMin.SpawnUnit("test_high_arc", 0, vec.V2(60, 48), 0, false)
	tClose := wMin.SpawnUnit("test_dummy", 1, vec.V2(78, 48), math.Pi, false) // 18u < 35u minRange
	wMin.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{tClose}})
	for tick := 0; tick < 60; tick++ {
		wMin.Step()
		for _, sh := range wMin.RecentShots() {
			if sh.ShooterID == aMin && sh.Tick == wMin.Tick()-1 {
				t.Fatalf("fired at enemy inside MinRange at tick %d", tick)
			}
		}
	}
	for _, u := range wMin.Units() {
		if u.ID == aMin && u.Pos.X >= 58.5 {
			t.Fatalf("expected automatic reverse backoff from close enemy inside MinRange, stayed at x=%.1f", u.Pos.X)
		}
	}
	wMin.Destroy()
}

// TestCombatMechanicsAttackMoveEngagesAndResumes verifies CmdAttackMove pauses to destroy a
// guarding enemy and then resumes marching cleanly to the destination.
func TestCombatMechanicsAttackMoveEngagesAndResumes(t *testing.T) {
	gd := cloneGameDataWithTestFixtures(t)
	ter := newTestTerrain(140, 128, gd, nil)
	w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 412, PhysFactory: box2d.New})
	defer w.Destroy()

	b1 := w.SpawnUnit("test_direct", 0, vec.V2(22, 60), 0, false)
	b2 := w.SpawnUnit("test_direct", 0, vec.V2(22, 68), 0, false)
	guard := w.SpawnUnit("test_fragile", 1, vec.V2(64, 64), math.Pi, false)
	w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{guard}})

	goal := vec.V2(108, 64)
	w.Enqueue(sim.Command{Kind: sim.CmdAttackMove, Player: 0, UnitIDs: []uint32{b1, b2}, Target: goal})

	for tick := 0; tick < 480; tick++ {
		w.Step()
	}
	guardAlive := false
	arrived := 0
	for _, u := range w.Units() {
		if u.ID == guard && u.Kind.IsVehicle() {
			guardAlive = true
		}
		if (u.ID == b1 || u.ID == b2) && u.Kind.IsVehicle() && u.Pos.Dist(goal) <= 14.0 {
			arrived++
		}
	}
	if guardAlive {
		t.Fatalf("expected attack-moving units to destroy guard")
	}
	if arrived != 2 {
		t.Fatalf("expected both attack-moving units to resume and reach %v, got %d/2", goal, arrived)
	}
}

// ============================================================================
// LAYER 2: UNIVERSAL DATA-DRIVEN ROSTER & REACHABILITY SWEEPS (live JSON)
// ============================================================================

// TestRosterBallisticReachabilityAndWeaponContracts dynamically iterates over EVERY weapon and
// EVERY armed unit currently defined in data/files/weapons.json and units.json (zero hardcoded
// names or stats), verifying ballistic reachability and live firing contracts.
func TestRosterBallisticReachabilityAndWeaponContracts(t *testing.T) {
	liveGD, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	// Part A: Every weapon in weapons.json must have solvable ballistics across its entire range
	// (including +30% high-ground bonus) and valid salvo timing.
	wKeys := make([]string, 0, len(liveGD.Weapons.Weapons))
	for k := range liveGD.Weapons.Weapons {
		wKeys = append(wKeys, k)
	}
	sort.Strings(wKeys)

	for _, wKey := range wKeys {
		wDef := liveGD.Weapons.Weapons[wKey]
		g := combat.WeaponGravity(wDef, liveGD.Physics.Gravity, liveGD.Weapons)

		nearD := math.Max(wDef.MinRange+2.0, wDef.Range*0.25)
		midD := math.Max(wDef.MinRange+5.0, wDef.Range*0.65)
		hiRange := combat.EffectiveRange(wDef, 20.0, 0.0, liveGD.Weapons)

		checks := []struct {
			label    string
			dist     float64
			startZ   float64
			targetZ  float64
		}{
			{"near", nearD, 4.0, 2.0},
			{"mid", midD, 4.0, 2.0},
			{"maxRange", wDef.Range, 4.0, 2.0},
			{"highGroundMax", hiRange, 22.0, 2.0},
		}
		for _, c := range checks {
			if c.dist >= wDef.Range && c.label != "maxRange" && c.label != "highGroundMax" {
				continue
			}
			if _, ok := combat.SolveBallistic(vec.V2(0, 0), c.startZ, vec.V2(c.dist, 0), c.targetZ, vec.Vec2{}, wDef.ShellSpeed, g, wDef.HighArc); !ok {
				t.Errorf("weapon %q unsolvable at %s dist=%.1fu (shellSpeed=%.1f, range=%.1f, highArc=%v, g=%.1f)",
					wKey, c.label, c.dist, wDef.ShellSpeed, wDef.Range, wDef.HighArc, g)
			}
		}
		if wDef.Salvo > 1 && wDef.SalvoDelaySec > 0 {
			burstDur := float64(wDef.Salvo-1) * wDef.SalvoDelaySec
			if burstDur >= wDef.ReloadSec {
				t.Errorf("weapon %q staggered burst duration (%.2fs) must be < reloadSec (%.2fs)",
					wKey, burstDur, wDef.ReloadSec)
			}
		}
	}

	// Part B: Live firing contract for EVERY armed unit currently in units.json.
	// Clone liveGD only to add an unarmed 10k-HP dummy target; every live unit & weapon is untouched.
	testGD := *liveGD
	testGD.Units.Units = make(map[string]data.UnitDef, len(liveGD.Units.Units)+1)
	for k, v := range liveGD.Units.Units {
		testGD.Units.Units[k] = v
	}
	testGD.Units.Units["__contract_dummy"] = data.UnitDef{
		Name:       "Contract Dummy",
		Class:      data.SizeL,
		Movement:   data.MovementGround,
		HP:         10000,
		Mass:       30,
		Radius:     2.6,
		Speed:      4,
		Accel:      8,
		Brake:      20,
		TurnRate:   1.5,
		Sight:      40,
		WadeDepth:  1.6,
		Suspension: data.SuspensionDef{Stiffness: 1.4, Damping: 0.38, Travel: 0.8},
	}

	// Size the flat map generously for the longest-range weapon in live JSON
	maxRange := 120.0
	for _, wDef := range liveGD.Weapons.Weapons {
		if wDef.Range > maxRange {
			maxRange = wDef.Range
		}
	}
	mapW := int(math.Ceil(maxRange + 120.0))
	if mapW < 256 {
		mapW = 256
	}
	flatTer := newTestTerrain(mapW, 128, &testGD, nil)

	uKeys := make([]string, 0, len(liveGD.Units.Units))
	for k := range liveGD.Units.Units {
		uKeys = append(uKeys, k)
	}
	sort.Strings(uKeys)

	for _, uKey := range uKeys {
		uDef := liveGD.Units.Units[uKey]
		if uDef.Weapon == "" {
			continue
		}
		wDef := liveGD.Weapons.Weapons[uDef.Weapon]

		t.Run(uKey, func(t *testing.T) {
			// Place target comfortably inside [minRange .. range]
			dist := wDef.Range * 0.65
			if wDef.MinRange > 0 && dist < wDef.MinRange+14.0 {
				dist = math.Min(wDef.Range-4.0, wDef.MinRange+14.0)
			}
			if dist < uDef.Radius+6.0 {
				dist = uDef.Radius + 6.0
			}

			w := sim.NewWorld(flatTer, &testGD, sim.WorldConfig{Seed: 303, PhysFactory: box2d.New})
			defer w.Destroy()
			shooter := w.SpawnUnit(uKey, 0, vec.V2(48, 64), 0, false)
			dummy := w.SpawnUnit("__contract_dummy", 1, vec.V2(48+dist, 64), math.Pi, false)
			if !uDef.Static {
				w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{shooter}})
			}
			w.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{dummy}})

			// Simulate long enough for at least 2 shots + full shell flight time
			simSec := math.Max(4.5, wDef.ReloadSec*2.4+3.5)
			ticks := int(math.Ceil(simSec * float64(testGD.Physics.TickRate)))
			if ticks > 420 {
				ticks = 420
			}

			var shotTicks []int64
			lastShot := make(map[uint32]int64)
			checkedParallel := false
			for tick := 0; tick < ticks; tick++ {
				w.Step()
				checkNoDoubleFire(t, w, &testGD, lastShot)
				for _, sh := range w.RecentShots() {
					if sh.ShooterID == shooter && sh.Tick == w.Tick()-1 {
						shotTicks = append(shotTicks, sh.Tick)
					}
				}
				if wDef.Salvo > 1 && wDef.SalvoDelaySec == 0 && !checkedParallel {
					var projs []sim.ProjectileSnapshot
					for _, p := range w.Projectiles() {
						if p.Team == 0 {
							projs = append(projs, p)
						}
					}
					if len(projs) >= wDef.Salvo {
						for i := 1; i < wDef.Salvo; i++ {
							if projs[i].Vel.Dist(projs[0].Vel) > 1e-5 || math.Abs(projs[i].VZ-projs[0].VZ) > 1e-5 {
								t.Fatalf("unit %q simultaneous salvo shells not parallel", uKey)
							}
						}
						checkedParallel = true
					}
				}
			}

			if len(shotTicks) == 0 {
				t.Fatalf("unit %q (weapon %q) never fired at dummy %.1fu away", uKey, uDef.Weapon, dist)
			}
			if wDef.Salvo > 1 && wDef.SalvoDelaySec == 0 && !checkedParallel {
				t.Fatalf("unit %q simultaneous salvo=%d never spawned parallel shells", uKey, wDef.Salvo)
			}
			if wDef.Salvo > 1 && wDef.SalvoDelaySec > 0 && len(shotTicks) >= 2 {
				wantGap := int64(math.Round(wDef.SalvoDelaySec * float64(testGD.Physics.TickRate)))
				gotGap := shotTicks[1] - shotTicks[0]
				if gotGap < wantGap-2 || gotGap > wantGap+2 {
					t.Fatalf("unit %q staggered gap want ~%d ticks (%.2fs), got %d ticks", uKey, wantGap, wDef.SalvoDelaySec, gotGap)
				}
			}

			var dummyHP, dummyMax float64
			for _, u := range w.Units() {
				if u.ID == dummy {
					dummyHP, dummyMax = u.HP, u.MaxHP
				}
			}
			if dummyHP >= dummyMax-0.5 {
				t.Fatalf("unit %q fired %d shots at %.1fu but dealt 0 damage to dummy (hp=%.1f/%.1f)",
					uKey, len(shotTicks), dist, dummyHP, dummyMax)
			}

			// Automatic MinRange contract (for any unit whose weapon specifies minRange > 0)
			if wDef.MinRange > 0 {
				wMin := sim.NewWorld(flatTer, &testGD, sim.WorldConfig{Seed: 304, PhysFactory: box2d.New})
				defer wMin.Destroy()
				closeDist := math.Max(uDef.Radius+4.0, wDef.MinRange*0.5)
				sMin := wMin.SpawnUnit(uKey, 0, vec.V2(64, 64), 0, false)
				dMin := wMin.SpawnUnit("__contract_dummy", 1, vec.V2(64+closeDist, 64), math.Pi, false)
				wMin.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{dMin}})
				for tick := 0; tick < 60; tick++ {
					wMin.Step()
					for _, sh := range wMin.RecentShots() {
						if sh.ShooterID == sMin && sh.Tick == wMin.Tick()-1 {
							t.Fatalf("unit %q fired inside minRange (dist=%.1f < %.1f)", uKey, closeDist, wDef.MinRange)
						}
					}
				}
				if !uDef.Static {
					for _, u := range wMin.Units() {
						if u.ID == sMin && u.Pos.X >= 62.5 {
							t.Fatalf("mobile unit %q failed to back off from enemy inside minRange (x=%.1f)", uKey, u.Pos.X)
						}
					}
				}
			}

			// Automatic FireWhenStopped contract (for any mobile unit with fireWhenStopped=true)
			if uDef.FireWhenStopped && !uDef.Static {
				wMov := sim.NewWorld(flatTer, &testGD, sim.WorldConfig{Seed: 305, PhysFactory: box2d.New})
				defer wMov.Destroy()
				sMov := wMov.SpawnUnit(uKey, 0, vec.V2(24, 64), 0, false)
				dMov := wMov.SpawnUnit("__contract_dummy", 1, vec.V2(24+dist, 64), math.Pi, false)
				wMov.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{sMov}, Target: vec.V2(70, 64)})
				wMov.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{dMov}})
				for tick := 0; tick < 90; tick++ {
					wMov.Step()
					moving := false
					for _, u := range wMov.Units() {
						if u.ID == sMov && u.Pos.Dist(u.PrevPos)*float64(testGD.Physics.TickRate) > 1.0 {
							moving = true
						}
					}
					if moving {
						for _, sh := range wMov.RecentShots() {
							if sh.ShooterID == sMov && sh.Tick == wMov.Tick()-1 {
								t.Fatalf("unit %q violated FireWhenStopped while moving at tick %d", uKey, tick)
							}
						}
					}
				}
			}
		})
	}
}

// TestRosterAllCombatUnitsBrawlAndBallisticsSceneDeterminism runs a live mixed-roster battle using
// every armed mobile unit currently in units.json (plus the ballistics showcase scene) and verifies
// bit-exact determinism, zero NaNs, no double-firing, and real combat damage.
func TestRosterAllCombatUnitsBrawlAndBallisticsSceneDeterminism(t *testing.T) {
	gd, err := data.LoadFrozenFixture()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}

	var armedMobile []string
	for k, u := range gd.Units.Units {
		if u.Weapon != "" && !u.Static {
			armedMobile = append(armedMobile, k)
		}
	}
	sort.Strings(armedMobile)
	if len(armedMobile) == 0 {
		t.Fatalf("expected at least one armed mobile unit in units.json")
	}

	ter := newTestTerrain(256, 160, gd, nil)
	runBrawl := func() (string, int, float64) {
		w := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 1234, PhysFactory: box2d.New})
		defer w.Destroy()
		var blueIDs, redIDs []uint32
		totalMaxHP := 0.0
		for i, k := range armedMobile {
			y := 32.0 + float64(i)*14.0
			blueIDs = append(blueIDs, w.SpawnUnit(k, 0, vec.V2(68, y), 0, false))
			redIDs = append(redIDs, w.SpawnUnit(k, 1, vec.V2(188, y), math.Pi, false))
			totalMaxHP += gd.Units.Units[k].HP * 2.0
		}
		w.Enqueue(sim.Command{Kind: sim.CmdAttackMove, Player: 0, UnitIDs: blueIDs, Target: vec.V2(188, 80)})
		w.Enqueue(sim.Command{Kind: sim.CmdAttackMove, Player: 1, UnitIDs: redIDs, Target: vec.V2(68, 80)})

		shots := 0
		lastShot := make(map[uint32]int64)
		for tick := 0; tick < 240; tick++ {
			w.Step()
			checkNoDoubleFire(t, w, gd, lastShot)
			for _, sh := range w.RecentShots() {
				if sh.Tick == w.Tick()-1 {
					shots++
				}
			}
		}
		remHP := 0.0
		for _, u := range w.Units() {
			if math.IsNaN(u.Pos.X) || math.IsNaN(u.Pos.Y) || math.IsNaN(u.Z) || math.IsNaN(u.HP) {
				t.Fatalf("NaN state detected on unit %d (%s): %+v", u.ID, u.TypeKey, u)
			}
			if u.Kind.IsAlive() {
				remHP += u.HP
			}
		}
		return w.StateHash(), shots, totalMaxHP - remHP
	}

	h1, shots, dmg := runBrawl()
	h2, _, _ := runBrawl()
	if h1 != h2 {
		t.Fatalf("all-roster brawl determinism mismatch: %s != %s", h1, h2)
	}
	if shots == 0 || dmg <= 0 {
		t.Fatalf("expected active combat in all-roster brawl, got shots=%d dmg=%.1f", shots, dmg)
	}

	// Smoke-test -scene ballistics determinism + zero double-fire without hardcoding unit ranges
	runBallistics := func() string {
		w, _, _, err := sim.BuildBallisticsScene(42, gd, box2d.New)
		if err != nil {
			t.Fatalf("BuildBallisticsScene: %v", err)
		}
		defer w.Destroy()
		lastShot := make(map[uint32]int64)
		for tick := 0; tick < 180; tick++ {
			w.Step()
			checkNoDoubleFire(t, w, gd, lastShot)
		}
		return w.StateHash()
	}
	if bh1, bh2 := runBallistics(), runBallistics(); bh1 != bh2 {
		t.Fatalf("ballistics scene determinism mismatch: %s != %s", bh1, bh2)
	}
}

// TestSmartUnitsOverkillSpreadFrontPivotStancesAndLOFSidestep verifies the Phase 2 smart-unit
// mechanics: overkill-avoidance target spread, defensive front-facing hull pivot (with Hold Position
// strictly locked), Fire stances (HoldFire / ReturnFire), and lateral LOF sidestepping around cover.
func TestSmartUnitsOverkillSpreadFrontPivotStancesAndLOFSidestep(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	ter := newTestTerrain(256, 160, gd, nil)

	// 1. Overkill avoidance: 5 Blue Battle Tanks vs 3 soft Red Scout Buggies (each one-shottable by
	//    78-dmg Battle Tank cannon) must spread their opening volley across >= 2 distinct buggies
	//    instead of all 5 shells overkilling the single nearest buggy!
	w1 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 701, PhysFactory: box2d.New})
	defer w1.Destroy()
	for i := 0; i < 5; i++ {
		w1.SpawnUnit("medium_tank", 0, vec.V2(64, 52+float64(i)*12), 0, false)
	}
	var buggies [3]uint32
	for i := 0; i < 3; i++ {
		buggies[i] = w1.SpawnUnit("scout_buggy", 1, vec.V2(120, 62+float64(i)*14), math.Pi, false)
		w1.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{buggies[i]}})
		w1.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{buggies[i]}, Value: float64(sim.HoldFire)})
	}
	// Run 35 ticks (~1.15s): long enough for opening volley to fire and land, shorter than 2.4s reload!
	for tick := 0; tick < 35; tick++ {
		w1.Step()
	}
	damagedOrDead := 0
	for _, bid := range buggies {
		foundAliveFull := false
		for _, u := range w1.Units() {
			if u.ID == bid && u.Kind.IsAlive() && u.HP >= u.MaxHP-0.5 {
				foundAliveFull = true
			}
		}
		if !foundAliveFull {
			damagedOrDead++
		}
	}
	if damagedOrDead < 2 {
		t.Fatalf("expected overkill avoidance to spread opening volley across >= 2 buggies, only %d/3 hit", damagedOrDead)
	}

	// 2. Defensive front-facing hull pivot vs Hold Position locked facing (per user rule):
	//    Both Blue Battle Tanks start facing North (-Pi/2) while attacked from the East (+X).
	w2 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 702, PhysFactory: box2d.New})
	defer w2.Destroy()
	defTank := w2.SpawnUnit("medium_tank", 0, vec.V2(70, 52), -math.Pi*0.5, false)
	holdTank := w2.SpawnUnit("medium_tank", 0, vec.V2(70, 108), -math.Pi*0.5, false)
	w2.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{holdTank}})
	redEast1 := w2.SpawnUnit("medium_tank", 1, vec.V2(126, 52), math.Pi, false)
	redEast2 := w2.SpawnUnit("medium_tank", 1, vec.V2(126, 108), math.Pi, false)
	w2.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{redEast1, redEast2}})
	for tick := 0; tick < 45; tick++ {
		w2.Step()
	}
	var defAng, holdAng float64
	for _, u := range w2.Units() {
		if u.ID == defTank {
			defAng = u.Angle
		}
		if u.ID == holdTank {
			holdAng = u.Angle
		}
	}
	if math.Abs(defAng) > 0.35 {
		t.Fatalf("expected Defensive tank to pivot hull front toward East threat (angle ~0), got %.2f rad", defAng)
	}
	if math.Abs(holdAng-(-math.Pi*0.5)) > 0.12 {
		t.Fatalf("expected Hold Position tank to keep locked North facing (-1.57), got %.2f rad", holdAng)
	}

	// 3. Fire Stances: HoldFire never shoots automatically; ReturnFire holds fire until hit, then fires back!
	w3 := sim.NewWorld(ter, gd, sim.WorldConfig{Seed: 703, PhysFactory: box2d.New})
	defer w3.Destroy()
	hfBlue := w3.SpawnUnit("light_tank", 0, vec.V2(70, 52), 0, false)
	rfBlue := w3.SpawnUnit("light_tank", 0, vec.V2(70, 108), 0, false)
	w3.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{hfBlue}, Value: float64(sim.HoldFire)})
	w3.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{rfBlue}, Value: float64(sim.ReturnFire)})
	w3.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 0, UnitIDs: []uint32{hfBlue, rfBlue}})
	// Passive enemies first (HoldFire) -> neither Blue tank should fire!
	rPassive1 := w3.SpawnUnit("light_tank", 1, vec.V2(115, 52), math.Pi, false)
	rPassive2 := w3.SpawnUnit("light_tank", 1, vec.V2(115, 108), math.Pi, false)
	w3.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{rPassive1, rPassive2}})
	w3.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{rPassive1, rPassive2}, Value: float64(sim.HoldFire)})
	for tick := 0; tick < 45; tick++ {
		w3.Step()
		for _, sh := range w3.RecentShots() {
			if sh.ShooterID == hfBlue || sh.ShooterID == rfBlue {
				t.Fatalf("expected HoldFire/unprovoked ReturnFire tank not to fire, shooter=%d at tick %d", sh.ShooterID, tick)
			}
		}
	}
	// Now let both Red tanks open fire -> hfBlue MUST still hold fire, while rfBlue MUST return fire!
	w3.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{rPassive1, rPassive2}, Value: float64(sim.FireAtWill)})
	rfFiredBack := false
	for tick := 0; tick < 90; tick++ {
		w3.Step()
		for _, sh := range w3.RecentShots() {
			if sh.ShooterID == hfBlue {
				t.Fatalf("HoldFire tank fired even under attack at tick %d", tick)
			}
			if sh.ShooterID == rfBlue {
				rfFiredBack = true
			}
		}
	}
	if !rfFiredBack {
		t.Fatalf("expected ReturnFire tank to fire back after taking enemy hit")
	}

	// 4. LOF sidestep around a tall narrow rock pillar: Blue Light Tank blocked by a tall ridge pillar
	//    between it and a stationary Red Light Tank should sidestep laterally within its leash and open fire!
	terLOF := newTestTerrain(256, 160, gd, func(x, y float64) float64 {
		dx := x - 96.0
		dy := y - 80.0
		if dx*dx+dy*dy <= 36.0 { // 6u-radius tall rock spire right between (74,80) and (118,80)
			return 16.0
		}
		return 4.0
	})
	w4 := sim.NewWorld(terLOF, gd, sim.WorldConfig{Seed: 704, PhysFactory: box2d.New})
	defer w4.Destroy()
	bSidestep := w4.SpawnUnit("light_tank", 0, vec.V2(74, 80), 0, false)
	rBehind := w4.SpawnUnit("light_tank", 1, vec.V2(118, 80), math.Pi, false)
	w4.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{rBehind}})
	w4.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{rBehind}, Value: float64(sim.HoldFire)})
	sidestepShot := false
	for tick := 0; tick < 150; tick++ {
		w4.Step()
		for _, sh := range w4.RecentShots() {
			if sh.ShooterID == bSidestep {
				sidestepShot = true
				break
			}
		}
		if sidestepShot {
			break
		}
	}
	if !sidestepShot {
		t.Fatalf("expected LOF-blocked tank to sidestep around blocking building within leash and fire")
	}
}

// TestSmartUnitsLeashHighGroundOverridePersistentHoldAndDeterminism covers the remaining edge cases
// of Phase 2 smart units: Defensive 18u leash + return-to-post vs Aggressive pursuit, high-ground
// preference in LOF sidesteps, manual CmdAttack overriding HoldFire, persistent MoveHoldPosition
// across CmdMove, and bit-exact StateHash determinism under mixed stances.
func TestSmartUnitsLeashHighGroundOverridePersistentHoldAndDeterminism(t *testing.T) {
	gd, err := data.LoadEmbedded()
	if err != nil {
		t.Fatalf("LoadEmbedded: %v", err)
	}
	flatTer := newTestTerrain(256, 160, gd, nil)

	// 1. MoveDefensive 18u leash + return-to-post vs MoveAggressive free pursuit.
	//    Light tank range is 70u; place enemy at +82u (within 70+16 search window for Defensive,
	//    and +105u for Aggressive) so Defensive steps forward within its 18u leash, kills the
	//    enemy, and returns to guardPos, while Aggressive chases well past 18u.
	w1 := sim.NewWorld(flatTer, gd, sim.WorldConfig{Seed: 711, PhysFactory: box2d.New})
	defer w1.Destroy()
	defStart := vec.V2(50, 48)
	aggStart := vec.V2(50, 112)
	defID := w1.SpawnUnit("light_tank", 0, defStart, 0, false)
	aggID := w1.SpawnUnit("light_tank", 0, aggStart, 0, false)
	w1.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{aggID}, Value: float64(sim.MoveAggressive)})
	// Stationary HoldFire enemy scout buggies: Defensive enemy at +80u (needs ~12u step),
	// Aggressive enemy at +110u (needs ~40u chase, far beyond 18u leash!).
	eDef := w1.SpawnUnit("scout_buggy", 1, vec.V2(130, 48), math.Pi, false)
	eAgg := w1.SpawnUnit("scout_buggy", 1, vec.V2(160, 112), math.Pi, false)
	w1.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{eDef, eAgg}})
	w1.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{eDef, eAgg}, Value: float64(sim.HoldFire)})

	maxDefDrift := 0.0
	maxAggDrift := 0.0
	for tick := 0; tick < 360; tick++ {
		w1.Step()
		for _, u := range w1.Units() {
			if u.ID == defID {
				if d := u.Pos.Dist(defStart); d > maxDefDrift {
					maxDefDrift = d
				}
			} else if u.ID == aggID {
				if d := u.Pos.Dist(aggStart); d > maxAggDrift {
					maxAggDrift = d
				}
			}
		}
	}
	if maxDefDrift < 4.0 || maxDefDrift > 20.5 {
		t.Fatalf("expected Defensive tank to step out within ~18u leash, maxDrift=%.1f", maxDefDrift)
	}
	if maxAggDrift < 28.0 {
		t.Fatalf("expected Aggressive tank to pursue past 18u leash (>=28u), maxDrift=%.1f", maxAggDrift)
	}
	// After enemy is dead and >4s out of combat, Defensive tank should return near defStart
	var defFinal vec.Vec2
	for _, u := range w1.Units() {
		if u.ID == defID {
			defFinal = u.Pos
		}
	}
	if defFinal.Dist(defStart) > 6.5 {
		t.Fatalf("expected Defensive tank to return to guard post %v once clear, ended at %v (dist=%.1f)",
			defStart, defFinal, defFinal.Dist(defStart))
	}

	// 2. High-ground preference in LOF sidestep: symmetric tall pillar at (96,80), gentle hill (+4u)
	//    on the North side (y=68) vs flat ground on the South side (y=92). Tank should choose North!
	terHG := newTestTerrain(256, 160, gd, func(x, y float64) float64 {
		dx := x - 96.0
		dy := y - 80.0
		if dx*dx+dy*dy <= 36.0 {
			return 16.0
		}
		// Gentle traversable hill (max slope ~0.22 <= GentleMaxSlope) centered north at (74, 65)
		hx := (x - 74.0) / 22.0
		hy := (y - 65.0) / 18.0
		if r2 := hx*hx + hy*hy; r2 < 1.0 {
			u := 1.0 - r2
			return 4.0 + 2.8*u*u
		}
		return 4.0
	})
	w2 := sim.NewWorld(terHG, gd, sim.WorldConfig{Seed: 712, PhysFactory: box2d.New})
	defer w2.Destroy()
	bHG := w2.SpawnUnit("light_tank", 0, vec.V2(74, 80), 0, false)
	rHG := w2.SpawnUnit("light_tank", 1, vec.V2(118, 80), math.Pi, false)
	w2.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{rHG}})
	w2.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{rHG}, Value: float64(sim.HoldFire)})
	hgFired := false
	var hgPos vec.Vec2
	for tick := 0; tick < 140; tick++ {
		w2.Step()
		for _, sh := range w2.RecentShots() {
			if sh.ShooterID == bHG {
				hgFired = true
			}
		}
		if hgFired {
			for _, u := range w2.Units() {
				if u.ID == bHG {
					hgPos = u.Pos
				}
			}
			break
		}
	}
	if !hgFired {
		t.Fatalf("expected tank to sidestep onto high ground and fire")
	}
	if hgPos.Y >= 78.0 {
		t.Fatalf("expected LOF sidestep to prefer North high ground (y<78), moved to %v", hgPos)
	}

	// 3. Explicit CmdAttack overrides HoldFire stance.
	w3 := sim.NewWorld(flatTer, gd, sim.WorldConfig{Seed: 713, PhysFactory: box2d.New})
	defer w3.Destroy()
	bHF := w3.SpawnUnit("light_tank", 0, vec.V2(70, 80), 0, false)
	rTgt := w3.SpawnUnit("medium_tank", 1, vec.V2(115, 80), math.Pi, false)
	w3.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{bHF}, Value: float64(sim.HoldFire)})
	w3.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{rTgt}})
	w3.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 1, UnitIDs: []uint32{rTgt}, Value: float64(sim.HoldFire)})
	// Confirm silent for 30 ticks, then issue explicit CmdAttack -> must fire!
	for tick := 0; tick < 30; tick++ {
		w3.Step()
		for _, sh := range w3.RecentShots() {
			if sh.ShooterID == bHF {
				t.Fatalf("HoldFire tank fired before explicit CmdAttack at tick %d", tick)
			}
		}
	}
	w3.Enqueue(sim.Command{Kind: sim.CmdAttack, Player: 0, UnitIDs: []uint32{bHF}, TargetUnitID: rTgt, Target: vec.V2(115, 80)})
	manualFired := false
	for tick := 0; tick < 60; tick++ {
		w3.Step()
		for _, sh := range w3.RecentShots() {
			if sh.ShooterID == bHF {
				manualFired = true
				break
			}
		}
		if manualFired {
			break
		}
	}
	if !manualFired {
		t.Fatalf("expected explicit CmdAttack to override HoldFire stance and fire")
	}

	// 4. Persistent MoveHoldPosition after CmdMove: tank drives to ordered destination facing North,
	//    then locks its position & facing upon arrival even when shot from the East.
	w4 := sim.NewWorld(flatTer, gd, sim.WorldConfig{Seed: 714, PhysFactory: box2d.New})
	defer w4.Destroy()
	bHold := w4.SpawnUnit("medium_tank", 0, vec.V2(70, 100), -math.Pi*0.5, false)
	w4.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{bHold}, Value: float64(sim.MoveHoldPosition)})
	moveDest := vec.V2(70, 72)
	w4.Enqueue(sim.Command{Kind: sim.CmdMove, Player: 0, UnitIDs: []uint32{bHold}, Target: moveDest})
	for tick := 0; tick < 120; tick++ {
		w4.Step()
	}
	var arrivedPos vec.Vec2
	var arrivedAng float64
	var arrivedMoveStance sim.MoveStance
	for _, u := range w4.Units() {
		if u.ID == bHold {
			arrivedPos = u.Pos
			arrivedAng = u.Angle
			arrivedMoveStance = u.MoveStance
		}
	}
	if arrivedPos.Dist(moveDest) > 4.0 || arrivedMoveStance != sim.MoveHoldPosition {
		t.Fatalf("expected Hold-stance tank to move to %v and keep MoveHoldPosition, got pos=%v stance=%v",
			moveDest, arrivedPos, arrivedMoveStance)
	}
	// Spawn East enemy firing at bHold -> persistent Hold stance must keep locked facing!
	rFlank := w4.SpawnUnit("light_tank", 1, vec.V2(124, 72), math.Pi, false)
	w4.Enqueue(sim.Command{Kind: sim.CmdHoldPosition, Player: 1, UnitIDs: []uint32{rFlank}})
	for tick := 0; tick < 45; tick++ {
		w4.Step()
	}
	for _, u := range w4.Units() {
		if u.ID == bHold {
			angDelta := math.Abs(u.Angle - arrivedAng)
			if angDelta > 0.15 {
				t.Fatalf("expected persistent MoveHoldPosition tank to stay locked at %.2f rad after arrival, rotated to %.2f",
					arrivedAng, u.Angle)
			}
		}
	}

	// 5. Determinism under mixed stances + overkill spread + hull pivoting + LOF sidestep.
	runMixed := func() string {
		w := sim.NewWorld(terHG, gd, sim.WorldConfig{Seed: 715, PhysFactory: box2d.New})
		defer w.Destroy()
		w.SpawnUnit("medium_tank", 0, vec.V2(74, 80), -math.Pi*0.5, false)
		b2 := w.SpawnUnit("light_tank", 0, vec.V2(68, 56), -math.Pi*0.5, false)
		b3 := w.SpawnUnit("medium_tank", 0, vec.V2(68, 104), -math.Pi*0.5, false)
		w.Enqueue(sim.Command{Kind: sim.CmdSetMoveStance, Player: 0, UnitIDs: []uint32{b2}, Value: float64(sim.MoveAggressive)})
		w.Enqueue(sim.Command{Kind: sim.CmdSetFireStance, Player: 0, UnitIDs: []uint32{b3}, Value: float64(sim.ReturnFire)})
		w.SpawnUnit("scout_buggy", 1, vec.V2(118, 60), math.Pi, false)
		w.SpawnUnit("scout_buggy", 1, vec.V2(118, 80), math.Pi, false)
		w.SpawnUnit("light_tank", 1, vec.V2(118, 102), math.Pi, false)
		for tick := 0; tick < 150; tick++ {
			w.Step()
		}
		return w.StateHash()
	}
	if h1, h2 := runMixed(), runMixed(); h1 != h2 {
		t.Fatalf("mixed smart-unit stance determinism mismatch: %s != %s", h1, h2)
	}
}
